package httpapi

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"net/netip"
	"reflect"
	"routeweaver/internal/auth"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
	"strings"
	"time"
)

type deploymentCopyAddress struct {
	Host string `json:"host"`
	Port int    `json:"port"`
}

type deploymentCopyConnector struct {
	Host               string   `json:"host"`
	Port               int      `json:"port"`
	BindInterface      string   `json:"bindInterface,omitempty"`
	SourceAddress      string   `json:"sourceAddress,omitempty"`
	WireGuardEndpoints []string `json:"wireGuardEndpoints,omitempty"`
}

type deploymentCopyUpstreams struct {
	Egress          []deploymentCopyAddress            `json:"egress"`
	Connectors      map[string]deploymentCopyConnector `json:"connectors"`
	DefaultFallback *deploymentCopyAddress             `json:"defaultFallback,omitempty"`
	Fallbacks       []deploymentCopyAddress            `json:"fallbacks,omitempty"`
}

type deploymentCopyTarget struct {
	HostID             string                             `json:"hostId"`
	ListenerPorts      map[string]int                     `json:"listenerPorts"`
	ListenerInterfaces map[string]string                  `json:"listenerInterfaces,omitempty" doc:"Target interface names keyed by source listener ID for listeners with interface binding."`
	ListenerAddresses  map[string]string                  `json:"listenerAddresses,omitempty" doc:"Target listen IPs keyed by source listener ID. Required across hosts for listeners bound to a specific non-loopback address."`
	Upstreams          map[string]deploymentCopyUpstreams `json:"upstreams,omitempty"`
	DNSUpstream        *deploymentCopyAddress             `json:"dnsUpstream,omitempty" doc:"Optional replacement address and port for the existing core DNS upstream. Zero port uses the transport default."`
	NTPUpstream        *deploymentCopyAddress             `json:"ntpUpstream,omitempty" doc:"Optional replacement address and port for the existing core NTP server. Zero port uses the default."`
	UseSystemDNS       bool                               `json:"useSystemDNS,omitempty" doc:"Use the target system resolver instead of the source DNS upstream."`
	UseSystemTime      bool                               `json:"useSystemTime,omitempty" doc:"Use the target system clock instead of the source NTP server."`
}

type deploymentCopyRequest struct {
	ID            string                `json:"id"`
	RevisionToken string                `json:"revisionToken"`
	Target        *deploymentCopyTarget `json:"target,omitempty"`
}

func (h *server) copyServerDeployment(w http.ResponseWriter, r *http.Request) {
	const kind = "server-deployments"
	id := chi.URLParam(r, "id")
	var input deploymentCopyRequest
	if !decode(w, r, &input) {
		return
	}
	if !domain.ValidID(input.ID) || input.ID == id {
		fail(w, 400, "a new deployment ID is required")
		return
	}
	var original json.RawMessage
	if err := h.s.Get(kind, id, &original); err != nil {
		storeError(w, err)
		return
	}
	if !sameReviewToken(input.RevisionToken, h.recordRevision(kind, id, original)) {
		storeError(w, store.ErrConflict)
		return
	}
	var draft ServerDeployment
	if err := strictSupported(original, &draft); err != nil {
		fail(w, 422, err.Error())
		return
	}
	for i := range draft.IR.Programs {
		program := &draft.IR.Programs[i]
		if len(program.Principals) != 0 && input.Target == nil {
			fail(w, 409, "含有用户凭据的配置只能复制到新核心")
			return
		}
		if input.Target != nil {
			program.Principals = nil
		}
	}
	draft.ID, draft.IR.ID = input.ID, input.ID
	draft.IR.TopologyRevision = input.ID
	draft.Name += " 副本"
	draft.Status = "draft"
	draft.UpdatedAt = time.Now().UTC()
	compares := []store.RecordCompare{{Kind: kind, ID: id, Expected: original}, {Kind: kind, ID: draft.ID}}
	var writes []store.RecordWrite
	var sets []store.RecordSetCompare
	if input.Target != nil {
		var hostRaw json.RawMessage
		if err := h.s.Get("hosts", input.Target.HostID, &hostRaw); err != nil {
			storeError(w, err)
			return
		}
		inventory, err := copyDeploymentInventory(&draft, *input.Target)
		if err != nil {
			fail(w, 422, err.Error())
			return
		}
		bindings, inventorySets, err := h.checkCopiedHostBindings(draft.IR.Programs, input.Target.HostID)
		if err != nil {
			var conflict *copiedBindingConflict
			if errors.As(err, &conflict) {
				fail(w, 409, conflict.Error())
				return
			}
			storeError(w, err)
			return
		}
		compares = append(compares, bindings...)
		sets = inventorySets
		compares = append(compares, store.RecordCompare{Kind: "hosts", ID: input.Target.HostID, Expected: hostRaw})
		for _, record := range inventory {
			compares = append(compares, store.RecordCompare{Kind: record.Kind, ID: record.ID})
		}
		writes = append(writes, inventory...)
	}
	auditID, err := auth.Token()
	if err != nil {
		storeError(w, err)
		return
	}
	audit := store.AuditEvent{ID: auditID, ActorID: current(r).Account.ID, Action: "server-deployment.copied", TargetID: draft.ID, At: draft.UpdatedAt}
	if err := h.s.CompareSetsAndPutRecords(
		compares, sets,
		append(writes, store.RecordWrite{Kind: kind, ID: draft.ID, Value: draft}, store.RecordWrite{Kind: "audit", ID: auditID, Value: audit}),
	); err != nil {
		storeError(w, err)
		return
	}
	raw, _ := json.Marshal(draft)
	writeJSON(w, 201, h.revisionView(kind, draft.ID, raw, false))
}

func (h *server) checkCopiedHostBindings(programs []domain.ServerProgram, hostID string) ([]store.RecordCompare, []store.RecordSetCompare, error) {
	const coresKind, endpointsKind = "core-instances", "managed-endpoints"
	cores, err := h.s.List(coresKind)
	if err != nil {
		return nil, nil, err
	}
	endpoints, err := h.s.List(endpointsKind)
	if err != nil {
		return nil, nil, err
	}
	sets := []store.RecordSetCompare{{Kind: coresKind}, {Kind: endpointsKind}}
	var compares []store.RecordCompare
	hostCores := make(map[string]domain.CoreInstance)
	for _, raw := range cores {
		var core domain.CoreInstance
		if err := json.Unmarshal(raw, &core); err != nil {
			return nil, nil, err
		}
		sets[0].IDs = append(sets[0].IDs, core.ID)
		compares = append(compares, store.RecordCompare{Kind: coresKind, ID: core.ID, Expected: raw})
		if core.HostID == hostID {
			hostCores[core.ID] = core
		}
	}
	for _, raw := range endpoints {
		var endpoint domain.ManagedEndpoint
		if err := json.Unmarshal(raw, &endpoint); err != nil {
			return nil, nil, err
		}
		sets[1].IDs = append(sets[1].IDs, endpoint.ID)
		compares = append(compares, store.RecordCompare{Kind: endpointsKind, ID: endpoint.ID, Expected: raw})
		if core, ok := hostCores[endpoint.InstanceID]; ok {
			existing := domain.ServerProgram{Instance: core, Listener: endpoint}
			for _, program := range programs {
				if render.ServerListenerBindingsOverlap(program, existing) {
					return nil, nil, &copiedBindingConflict{listener: program.Listener.Name, other: endpoint.Name, port: endpoint.Connection.Port}
				}
			}
		}
	}
	return compares, sets, nil
}

type copiedBindingConflict struct {
	listener, other string
	port            int
}

func (e *copiedBindingConflict) Error() string {
	return fmt.Sprintf("「%s」的端口 %d 已被目标服务器上的「%s」使用", e.listener, e.port, e.other)
}

// Each upstream must be explicitly assigned a destination for the copy.
func copyDeploymentInventory(draft *ServerDeployment, target deploymentCopyTarget) ([]store.RecordWrite, error) {
	programs := draft.IR.Programs
	if len(programs) == 0 || len(target.ListenerPorts) != len(programs) {
		return nil, fmt.Errorf("请为每个监听填写新端口")
	}
	listenerIDs := make(map[string]string, len(programs))
	for _, program := range programs {
		oldID := program.Listener.ID
		if !domain.ValidID(oldID) {
			return nil, fmt.Errorf("源配置包含无效监听标识")
		}
		listenerIDs[oldID] = "endpoint_" + auth.Digest(draft.ID + "\x00" + oldID)[:32]
	}
	source := programs[0].Instance
	instance := source
	instance.ID = "core_" + auth.Digest(draft.ID + "\x00" + source.ID)[:32]
	instance.HostID = target.HostID
	if target.UseSystemDNS {
		if target.DNSUpstream != nil {
			return nil, fmt.Errorf("请在系统 DNS 和自定义 DNS 上游之间选择一项")
		}
		instance.DNSUpstream = domain.CoreDNSUpstream{}
		if instance.AdapterID == render.ServerAdapterManagedXray {
			instance.DNSClientSubnet = ""
			instance.DNSCacheDisabled = false
			instance.DNSCacheRefresh = domain.CoreDNSCacheRefresh{}
		}
	} else if upstream := target.DNSUpstream; upstream != nil {
		if source.DNSUpstream.Address == "" {
			return nil, fmt.Errorf("源核心未配置自定义 DNS 上游")
		}
		if strings.TrimSpace(upstream.Host) == "" {
			return nil, fmt.Errorf("请填写目标 DNS 上游地址")
		}
		instance.DNSUpstream.Address = strings.TrimSpace(upstream.Host)
		instance.DNSUpstream.Port = upstream.Port
	}
	if target.UseSystemTime {
		if target.NTPUpstream != nil {
			return nil, fmt.Errorf("请在系统时间和自定义 NTP 上游之间选择一项")
		}
		instance.NTP = domain.CoreNTPOptions{}
	} else if upstream := target.NTPUpstream; upstream != nil {
		if source.NTP.Server == "" {
			return nil, fmt.Errorf("源核心未配置 NTP 服务器")
		}
		instance.NTP.Server = strings.TrimSpace(upstream.Host)
		if instance.NTP.Server == "" {
			return nil, fmt.Errorf("请填写目标 NTP 上游地址")
		}
		instance.NTP.Port = upstream.Port
	}
	if instance.Name != "" {
		instance.Name += " 副本"
	}
	records := []store.RecordWrite{{Kind: "core-instances", ID: instance.ID, Value: instance}}
	for i := range programs {
		p := &programs[i]
		listener := p.Listener
		if !reflect.DeepEqual(p.Instance, source) {
			return nil, fmt.Errorf("复制到新核心要求所有监听属于同一核心")
		}
		if listener.Authentication != "principals" || listener.ShadowTLS != nil || listener.Reality != nil || (p.TLS != nil && p.TLS.Reality != nil) || listener.TLSECHKeyPEM != "" {
			return nil, fmt.Errorf("复制到新核心要求使用独立用户凭据，且未配置 ShadowTLS、REALITY 或 ECH")
		}
		address, provided := target.ListenerAddresses[listener.ID]
		if ip, err := netip.ParseAddr(listener.Connection.Host); target.HostID != source.HostID &&
			(err != nil || (!ip.Unmap().IsLoopback() && !ip.Unmap().IsUnspecified())) &&
			strings.TrimSpace(address) == "" {
			return nil, fmt.Errorf("请为监听 %s 填写目标服务器的监听 IP", listener.Name)
		}
		if provided {
			listener.Connection.Host = strings.TrimSpace(address)
		}
		upstreams := target.Upstreams[listener.ID]
		if err := rebindCopiedUpstreams(p, upstreams); err != nil {
			return nil, err
		}
		manualDefaultFallback := listener.FallbackListenerID == "" && (listener.FallbackPort != 0 || listener.FallbackHost != "")
		manualFallbackCount := 0
		for _, fallback := range listener.Fallbacks {
			if fallback.TargetListenerID == "" {
				manualFallbackCount++
			}
		}
		if (upstreams.DefaultFallback != nil) != manualDefaultFallback || len(upstreams.Fallbacks) != manualFallbackCount {
			return nil, fmt.Errorf("请核对监听 %s 的所有回落目标", listener.Name)
		}
		if upstreams.DefaultFallback != nil {
			listener.FallbackHost = strings.TrimSpace(upstreams.DefaultFallback.Host)
			listener.FallbackPort = upstreams.DefaultFallback.Port
			if listener.FallbackHost == "" && listener.FallbackPort == 0 {
				return nil, fmt.Errorf("监听 %s 的默认回落目标不能为空", listener.Name)
			}
		}
		fallbackAddressIndex := 0
		for index := range listener.Fallbacks {
			fallback := &listener.Fallbacks[index]
			if fallback.TargetListenerID != "" {
				mapped, ok := listenerIDs[fallback.TargetListenerID]
				if !ok {
					return nil, fmt.Errorf("监听 %s 的回落引用不属于源配置", listener.Name)
				}
				fallback.TargetListenerID = mapped
				continue
			}
			address := upstreams.Fallbacks[fallbackAddressIndex]
			fallbackAddressIndex++
			fallback.Host = strings.TrimSpace(address.Host)
			fallback.Port = address.Port
		}
		if listener.FallbackListenerID != "" {
			mapped, ok := listenerIDs[listener.FallbackListenerID]
			if !ok {
				return nil, fmt.Errorf("监听 %s 的默认回落引用不属于源配置", listener.Name)
			}
			listener.FallbackListenerID = mapped
		}
		port := target.ListenerPorts[listener.ID]
		if port < 1 || port > 65535 {
			return nil, fmt.Errorf("监听 %s 的新端口须为 1 至 65535", listener.Name)
		}
		if name, provided := target.ListenerInterfaces[listener.ID]; listener.ListenInterface != "" {
			name = strings.TrimSpace(name)
			if !provided || name == "" {
				return nil, fmt.Errorf("请为监听 %s 填写目标服务器的网卡名称", listener.Name)
			}
			listener.ListenInterface = name
		} else if provided {
			return nil, fmt.Errorf("监听 %s 无需指定目标网卡", listener.Name)
		}
		listener.ID = listenerIDs[listener.ID]
		listener.InstanceID = instance.ID
		listener.Connection.Port = port
		if err := domain.ValidateManagedEndpoint(listener); err != nil {
			return nil, err
		}
		if err := validateProtocolEndpointTarget(listener, instance); err != nil {
			return nil, err
		}
		p.Instance, p.Listener = instance, listener
		records = append(records, store.RecordWrite{Kind: "managed-endpoints", ID: listener.ID, Value: listener})
	}
	for id := range target.ListenerInterfaces {
		if _, exists := target.ListenerPorts[id]; !exists {
			return nil, fmt.Errorf("监听 %s 不属于源配置", id)
		}
	}
	for id := range target.ListenerAddresses {
		if _, exists := target.ListenerPorts[id]; !exists {
			return nil, fmt.Errorf("监听 %s 不属于源配置", id)
		}
	}
	for id := range target.Upstreams {
		if _, exists := target.ListenerPorts[id]; !exists {
			return nil, fmt.Errorf("监听 %s 不属于源配置", id)
		}
	}
	if err := serverTLSPlatformDiagnostic(draft.IR); err != nil {
		return nil, err
	}
	draft.Diagnostics = []string{}
	preflight := draft.IR
	if render.IsManagedServerAdapter(instance.AdapterID) {
		// Validate every inactive listener with temporary bindings. These
		// principals and the rendered artifacts never leave this preflight.
		preflight.Programs = append([]domain.ServerProgram(nil), draft.IR.Programs...)
		for index := range preflight.Programs {
			program := &preflight.Programs[index]
			credential := domain.PrincipalCredential{}
			needsUUID, needsPassword := domain.PrincipalCredentialFields(program.Listener.Connection.Protocol)
			if needsUUID {
				credential.UUID = fmt.Sprintf("00000000-0000-4000-8000-%012x", index+1)
			}
			if needsPassword {
				if size := domain.ShadowsocksUserKeySize(program.Listener.Connection.Method); program.Listener.Connection.Protocol == "shadowsocks" && size > 0 {
					credential.Password = base64.StdEncoding.EncodeToString(make([]byte, size))
				} else {
					credential.Password = "copy-preflight-password"
				}
			}
			if domain.PrincipalUsesUsername(program.Listener.Connection.Protocol) {
				credential.Username = program.Listener.ID
			}
			program.Principals = []domain.ServerPrincipal{{
				SubjectID: program.Listener.ID, AccountID: "copy-preflight", RouteID: "copy-preflight",
				CredentialVersion: "copy-preflight", PolicyRevision: draft.IR.TopologyRevision, CycleID: "copy-preflight",
				Credential: credential,
				Action:     domain.ActionRef{Kind: "direct"},
			}}
		}
		draft.Diagnostics = []string{"请先为副本签发用户凭据"}
	}
	if _, err := render.DefaultServers().Render(preflight); err != nil {
		return nil, err
	}
	return records, nil
}

func rebindCopiedUpstreams(program *domain.ServerProgram, upstreams deploymentCopyUpstreams) error {
	if len(upstreams.Egress) != len(program.Egress) || len(upstreams.Connectors) != len(program.Connectors) {
		return fmt.Errorf("请核对监听 %s 的所有出站地址", program.Listener.Name)
	}
	assign := func(conn *domain.Connection, address deploymentCopyAddress) error {
		if strings.TrimSpace(address.Host) == "" || address.Port < 1 || address.Port > 65535 {
			return fmt.Errorf("监听 %s 的出站地址或端口无效", program.Listener.Name)
		}
		conn.Host, conn.Port = strings.TrimSpace(address.Host), address.Port
		return nil
	}
	for i := range program.Egress {
		if err := assign(&program.Egress[i], upstreams.Egress[i]); err != nil {
			return err
		}
	}
	for i := range program.Connectors {
		connector := &program.Connectors[i]
		replacement := upstreams.Connectors[connector.ID]
		if connector.WireGuard != nil {
			options := *connector.WireGuard
			if len(replacement.WireGuardEndpoints) != len(options.Peers) || replacement.Host != "" || replacement.Port != 0 || replacement.BindInterface != "" || replacement.SourceAddress != "" {
				return fmt.Errorf("请核对监听 %s 的 WireGuard 连接器 %s 的所有对端地址", program.Listener.Name, connector.ID)
			}
			options.Peers = append([]domain.WireGuardPeer(nil), options.Peers...)
			for i, endpoint := range replacement.WireGuardEndpoints {
				options.Peers[i].Endpoint = strings.TrimSpace(endpoint)
			}
			if err := domain.ValidateWireGuard(options); err != nil {
				return fmt.Errorf("WireGuard 连接器 %s: %w", connector.ID, err)
			}
			connector.WireGuard = &options
			continue
		}
		if len(replacement.WireGuardEndpoints) != 0 {
			return fmt.Errorf("连接器 %s 不是 WireGuard", connector.ID)
		}
		if err := assign(&connector.Connection, deploymentCopyAddress{Host: replacement.Host, Port: replacement.Port}); err != nil {
			return err
		}
		bindInterface, sourceAddress := strings.TrimSpace(replacement.BindInterface), strings.TrimSpace(replacement.SourceAddress)
		if (connector.BindInterface != "") != (bindInterface != "") {
			return fmt.Errorf("请为监听 %s 的连接器 %s 确认目标网卡绑定", program.Listener.Name, connector.ID)
		}
		if (connector.SourceAddress != "") != (sourceAddress != "") {
			return fmt.Errorf("请为监听 %s 的连接器 %s 确认目标源 IP 地址", program.Listener.Name, connector.ID)
		}
		connector.BindInterface, connector.SourceAddress = bindInterface, sourceAddress
	}
	return nil
}
