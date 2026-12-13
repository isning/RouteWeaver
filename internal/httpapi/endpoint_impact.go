package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/go-chi/chi/v5"
	"net/http"
	"reflect"
	"routeweaver/internal/domain"
	"routeweaver/internal/render"
	"routeweaver/internal/store"
	"slices"
)

type endpointImpactItem struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}
type endpointImpactTarget struct {
	Name         string `json:"name"`
	InstanceID   string `json:"instanceId"`
	InstanceName string `json:"instanceName"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Protocol     string `json:"protocol"`
}
type endpointImpact struct {
	Proposed      endpointImpactTarget `json:"proposed"`
	Endpoint      endpointImpactItem   `json:"endpoint"`
	ChangedFields []string             `json:"changedFields"`
	Deployments   []endpointImpactItem `json:"deployments"`
	Routes        []endpointImpactItem `json:"routes"`
	Links         []endpointImpactItem `json:"links"`
	ReviewToken   string               `json:"reviewToken"`
}
type endpointImpactProof struct {
	compares []store.RecordCompare
	sets     []store.RecordSetCompare
}

func (p *endpointImpactProof) read(s *store.Store, kind, id string, value any) error {
	var raw json.RawMessage
	if err := s.Get(kind, id, &raw); err != nil {
		return err
	}
	if err := strictSupported(raw, value); err != nil {
		return err
	}
	p.compares = append(p.compares, store.RecordCompare{Kind: kind, ID: id, Expected: raw})
	return nil
}
func (p *endpointImpactProof) list(s *store.Store, kind string, visit func(json.RawMessage) error) error {
	records, err := s.List(kind)
	if err != nil {
		return err
	}
	set := store.RecordSetCompare{Kind: kind, IDs: []string{}}
	for _, raw := range records {
		var identity struct {
			ID string `json:"id"`
		}
		if err = json.Unmarshal(raw, &identity); err != nil {
			return err
		}
		if !domain.ValidID(identity.ID) {
			return errors.New("cannot review inventory identity")
		}
		set.IDs = append(set.IDs, identity.ID)
		p.compares = append(p.compares, store.RecordCompare{Kind: kind, ID: identity.ID, Expected: raw})
		if err = visit(raw); err != nil {
			return err
		}
	}
	p.sets = append(p.sets, set)
	return nil
}

// The review captures the dependency sets as well as their values. Membership
// changes and secret-only edits invalidate consent at the same write transaction.
// Only labels/identities leave this function; copied connection values are not
// guessed to be identity references and no routing/application state is changed.
func (h *server) endpointImpactReview(v domain.ManagedEndpoint, revision string) (endpointImpact, endpointImpactProof, error) {
	view := endpointImpact{ChangedFields: []string{}, Deployments: []endpointImpactItem{}, Routes: []endpointImpactItem{}, Links: []endpointImpactItem{}}
	proof := endpointImpactProof{}
	var old domain.ManagedEndpoint
	if err := proof.read(h.s, "managed-endpoints", v.ID, &old); err != nil {
		return view, proof, err
	}
	if !sameReviewToken(revision, h.recordRevision("managed-endpoints", v.ID, proof.compares[0].Expected)) {
		return view, proof, store.ErrConflict
	}
	if v.Name == "" {
		return view, proof, badRequestError(errors.New("endpoint name required"))
	}
	if err := domain.ValidateManagedEndpoint(v); err != nil {
		return view, proof, badRequestError(err)
	}
	var instance domain.CoreInstance
	if err := proof.read(h.s, "core-instances", v.InstanceID, &instance); err != nil {
		return view, proof, err
	}
	if err := validateProtocolEndpointTarget(v, instance); err != nil {
		return view, proof, badRequestError(err)
	}
	if err := validateFallbackListenerReferences(&proof, h.s, v, instance); err != nil {
		return view, proof, err
	}
	if err := render.ValidateListenerNetworkOptions(v, instance); err != nil {
		return view, proof, badRequestError(err)
	}
	if err := render.ValidateEndpointReality(v, instance); err != nil {
		return view, proof, badRequestError(err)
	}
	view.Endpoint = endpointImpactItem{ID: old.ID, Name: old.Name}
	view.Proposed = endpointImpactTarget{Name: v.Name, InstanceID: instance.ID, InstanceName: instance.Name, Host: v.Connection.Host, Port: v.Connection.Port, Protocol: v.Connection.Protocol}
	if old.Name != v.Name {
		view.ChangedFields = append(view.ChangedFields, "名称")
	}
	if old.InstanceID != v.InstanceID {
		view.ChangedFields = append(view.ChangedFields, "核心实例")
	}
	if old.Authentication != v.Authentication {
		view.ChangedFields = append(view.ChangedFields, "认证模式")
	}
	if !reflect.DeepEqual(old.UDP, v.UDP) {
		view.ChangedFields = append(view.ChangedFields, "网络监听设置")
	}
	if !slices.Equal(old.AnyTLSPaddingScheme, v.AnyTLSPaddingScheme) {
		view.ChangedFields = append(view.ChangedFields, "AnyTLS 填充方案")
	}
	if !reflect.DeepEqual(old.Hysteria2, v.Hysteria2) {
		view.ChangedFields = append(view.ChangedFields, "Hysteria2 监听设置")
	}
	if !reflect.DeepEqual(old.Hysteria, v.Hysteria) {
		view.ChangedFields = append(view.ChangedFields, "Hysteria v1 监听设置")
	}
	if !reflect.DeepEqual(old.TUIC, v.TUIC) {
		view.ChangedFields = append(view.ChangedFields, "TUIC 监听设置")
	}
	if !reflect.DeepEqual(old.ShadowTLS, v.ShadowTLS) {
		view.ChangedFields = append(view.ChangedFields, "ShadowTLS")
	}
	if !reflect.DeepEqual(old.Multiplex, v.Multiplex) {
		view.ChangedFields = append(view.ChangedFields, "多路复用")
	}
	if old.ListenInterface != v.ListenInterface {
		view.ChangedFields = append(view.ChangedFields, "绑定网卡")
	}
	if old.IPv6Only != v.IPv6Only {
		view.ChangedFields = append(view.ChangedFields, "仅监听 IPv6")
	}
	if old.TLSECHKeyPEM != v.TLSECHKeyPEM {
		view.ChangedFields = append(view.ChangedFields, "TLS ECH")
	}
	if old.TLSClientCAPEM != v.TLSClientCAPEM || old.TLSClientAuth != v.TLSClientAuth {
		view.ChangedFields = append(view.ChangedFields, "TLS 客户端证书验证")
	}
	if (len(old.TLSClientPublicKeySHA256) > 0 || len(v.TLSClientPublicKeySHA256) > 0) && !reflect.DeepEqual(old.TLSClientPublicKeySHA256, v.TLSClientPublicKeySHA256) {
		view.ChangedFields = append(view.ChangedFields, "TLS 客户端公钥固定")
	}
	if old.TLSKernelTX != v.TLSKernelTX || old.TLSKernelRX != v.TLSKernelRX {
		view.ChangedFields = append(view.ChangedFields, "TLS 内核加速")
	}
	if old.TLSCertificateProvider != v.TLSCertificateProvider || !reflect.DeepEqual(old.TLSCertificateProviderConfig, v.TLSCertificateProviderConfig) {
		view.ChangedFields = append(view.ChangedFields, "TLS 动态证书提供方")
	}
	if !slices.Equal(old.TLSCurves, v.TLSCurves) {
		view.ChangedFields = append(view.ChangedFields, "TLS 握手曲线")
	}
	if !slices.Equal(old.TLSCipherSuites, v.TLSCipherSuites) {
		view.ChangedFields = append(view.ChangedFields, "TLS 密码套件")
	}
	if old.TLSHandshakeTimeoutSeconds != v.TLSHandshakeTimeoutSeconds {
		view.ChangedFields = append(view.ChangedFields, "TLS 握手超时")
	}
	if old.TLSSessionResumption != v.TLSSessionResumption {
		view.ChangedFields = append(view.ChangedFields, "TLS 会话恢复")
	}
	if old.TLSRejectUnknownSNI != v.TLSRejectUnknownSNI {
		view.ChangedFields = append(view.ChangedFields, "拒绝未知 SNI")
	}
	if old.TLSMinVersion != v.TLSMinVersion || old.TLSMaxVersion != v.TLSMaxVersion {
		view.ChangedFields = append(view.ChangedFields, "TLS 版本范围")
	}
	if old.Sniff != v.Sniff || !slices.Equal(old.SniffProtocols, v.SniffProtocols) {
		view.ChangedFields = append(view.ChangedFields, "流量识别")
	}
	if old.FallbackHost != v.FallbackHost || old.FallbackPort != v.FallbackPort || old.FallbackListenerID != v.FallbackListenerID || !reflect.DeepEqual(old.Fallbacks, v.Fallbacks) {
		view.ChangedFields = append(view.ChangedFields, "回落设置")
	}
	if !reflect.DeepEqual(old.TCP, v.TCP) {
		view.ChangedFields = append(view.ChangedFields, "TCP 设置")
	}
	oldReality, newReality := old.Reality, v.Reality
	if oldReality != nil && newReality != nil && oldReality.MaxTimeDifferenceMS != newReality.MaxTimeDifferenceMS {
		view.ChangedFields = append(view.ChangedFields, "REALITY 最大时差")
		oldWithoutClock := *oldReality
		oldWithoutClock.MaxTimeDifferenceMS = newReality.MaxTimeDifferenceMS
		oldReality = &oldWithoutClock
	}
	if !reflect.DeepEqual(oldReality, newReality) {
		view.ChangedFields = append(view.ChangedFields, "REALITY 服务端参数")
	}
	if old.CertificateID != v.CertificateID {
		view.ChangedFields = append(view.ChangedFields, "平台证书")
	}
	if old.DisableDefaultIngress != v.DisableDefaultIngress || !reflect.DeepEqual(old.Ingresses, v.Ingresses) {
		view.ChangedFields = append(view.ChangedFields, "接入入口")
	}
	if !reflect.DeepEqual(old.Connection, v.Connection) {
		view.ChangedFields = append(view.ChangedFields, "连接参数（含受保护字段）")
	}
	links := map[string]bool{}
	err := proof.list(h.s, "links", func(raw json.RawMessage) error {
		var link domain.Link
		if err := strictSupported(raw, &link); err != nil {
			return err
		}
		if link.From == v.ID || link.To == v.ID {
			links[link.ID] = true
			view.Links = append(view.Links, endpointImpactItem{ID: link.ID, Name: link.ID})
		}
		return nil
	})
	if err != nil {
		return view, proof, err
	}
	deployments := map[string]bool{}
	err = proof.list(h.s, "server-deployments", func(raw json.RawMessage) error {
		var deployment ServerDeployment
		if err := strictSupported(raw, &deployment); err != nil {
			return err
		}
		for _, program := range deployment.IR.Programs {
			if program.Listener.ID == v.ID {
				deployments[deployment.ID] = true
				view.Deployments = append(view.Deployments, endpointImpactItem{ID: deployment.ID, Name: deployment.Name})
				break
			}
		}
		return nil
	})
	if err != nil {
		return view, proof, err
	}
	err = proof.list(h.s, "published-routes", func(raw json.RawMessage) error {
		var route domain.PublishedRoute
		if err := strictSupported(raw, &route); err != nil {
			return err
		}
		affected := deployments[route.DeploymentID] || route.Path.Entry == v.ID || route.Path.Exit == v.ID
		for _, id := range route.EndpointIDs {
			affected = affected || id == v.ID
		}
		for _, id := range route.Path.Links {
			affected = affected || links[id]
		}
		if affected {
			view.Routes = append(view.Routes, endpointImpactItem{ID: route.ID, Name: route.Name})
		}
		return nil
	})
	if err != nil {
		return view, proof, err
	}
	err = proof.list(h.s, "forwarding-paths", func(raw json.RawMessage) error {
		var fp domain.ForwardingPath
		if err := json.Unmarshal(raw, &fp); err != nil {
			return err
		}
		for _, id := range fp.ManagedEndpointIDs() {
			if id == v.ID {
				seen := false
				for _, existing := range view.Routes {
					if existing.ID == fp.ID {
						seen = true
						break
					}
				}
				if !seen {
					view.Routes = append(view.Routes, endpointImpactItem{ID: fp.ID, Name: fp.Name})
				}
				break
			}
		}
		return nil
	})
	if err != nil {
		return view, proof, err
	}
	view.ReviewToken, err = h.s.ReviewToken("managed-endpoint-impact/"+v.ID, struct {
		Draft   domain.ManagedEndpoint
		Records []store.RecordCompare
		Sets    []store.RecordSetCompare
	}{v, proof.compares, proof.sets})
	return view, proof, err
}
func (h *server) previewEndpointImpact(w http.ResponseWriter, r *http.Request) {
	var v domain.ManagedEndpoint
	if !decode(w, r, &v) {
		return
	}
	if !domain.ValidID(v.ID) || v.ID != chi.URLParam(r, "id") {
		fail(w, 400, "valid matching endpoint id required")
		return
	}
	view, _, err := h.endpointImpactReview(v, r.Header.Get("If-Match"))
	if errors.Is(err, store.ErrConflict) {
		fail(w, http.StatusConflict, "端点已更新，请重新打开端点后核对修改。当前输入仍保留。")
		return
	}
	if err != nil {
		storeError(w, err)
		return
	}
	writeJSON(w, 200, view)
}
func (h *server) saveReviewedEndpoint(r *http.Request, v domain.ManagedEndpoint, auditCompare store.RecordCompare, auditWrite store.RecordWrite) error {
	if r.Method == http.MethodPost {
		proof := endpointImpactProof{compares: []store.RecordCompare{{Kind: "managed-endpoints", ID: v.ID}}}
		if err := domain.ValidateManagedEndpoint(v); err != nil {
			return err
		}
		var instance domain.CoreInstance
		if err := proof.read(h.s, "core-instances", v.InstanceID, &instance); err != nil {
			return err
		}
		if err := validateProtocolEndpointTarget(v, instance); err != nil {
			return err
		}
		if err := validateFallbackListenerReferences(&proof, h.s, v, instance); err != nil {
			return err
		}
		if err := render.ValidateListenerNetworkOptions(v, instance); err != nil {
			return err
		}
		if err := render.ValidateEndpointReality(v, instance); err != nil {
			return err
		}
		writes := []store.RecordWrite{{Kind: "managed-endpoints", ID: v.ID, Value: v}}
		if auditWrite.Kind != "" {
			proof.compares = append(proof.compares, auditCompare)
			writes = append(writes, auditWrite)
		}
		return h.s.CompareSetsAndPutRecords(proof.compares, proof.sets, writes)
	}
	view, proof, err := h.endpointImpactReview(v, r.Header.Get("If-Match"))
	if err != nil {
		return err
	}
	if !sameReviewToken(r.Header.Get("X-Endpoint-Impact"), view.ReviewToken) {
		return store.ErrConflict
	}
	writes := []store.RecordWrite{{Kind: "managed-endpoints", ID: v.ID, Value: v}}
	if auditWrite.Kind != "" {
		proof.compares = append(proof.compares, auditCompare)
		writes = append(writes, auditWrite)
	}
	return h.s.CompareSetsAndPutRecords(proof.compares, proof.sets, writes)
}

func validateFallbackListenerReferences(proof *endpointImpactProof, s *store.Store, listener domain.ManagedEndpoint, instance domain.CoreInstance) error {
	ids := []string{listener.FallbackListenerID}
	for _, fallback := range listener.Fallbacks {
		ids = append(ids, fallback.TargetListenerID)
	}
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		if id == listener.ID {
			return badRequestError(errors.New("回落目标不能指向当前监听"))
		}
		var target domain.ManagedEndpoint
		if err := proof.read(s, "managed-endpoints", id, &target); err != nil {
			if errors.Is(err, store.ErrNotFound) {
				return badRequestError(fmt.Errorf("回落目标监听 %q 不存在: %w", id, err))
			}
			return err
		}
		if target.InstanceID != listener.InstanceID {
			return badRequestError(fmt.Errorf("回落目标监听 %q 必须属于同一核心", id))
		}
		var targetInstance domain.CoreInstance
		if err := proof.read(s, "core-instances", target.InstanceID, &targetInstance); err != nil {
			return err
		}
		if targetInstance.HostID != instance.HostID || targetInstance.ID != instance.ID {
			return badRequestError(fmt.Errorf("回落目标监听 %q 必须属于同一核心和服务器", id))
		}
		if target.Connection.Port < 1 || target.Connection.Port > 65535 || target.Connection.Transport != nil && (target.Connection.Transport.Type == "quic" || target.Connection.Transport.Type == "mkcp") {
			return badRequestError(fmt.Errorf("回落目标监听 %q 必须使用 TCP", id))
		}
	}
	// Also list all managed-endpoints (adding them to proof) and ensure no other
	// listener referencing listener.ID as a fallback target becomes invalid after
	// listener's new InstanceID, HostID, port, or transport is applied.
	return proof.list(s, "managed-endpoints", func(raw json.RawMessage) error {
		var other domain.ManagedEndpoint
		if err := strictSupported(raw, &other); err != nil {
			return err
		}
		if other.ID == listener.ID {
			return nil
		}
		refsListener := other.FallbackListenerID == listener.ID
		if !refsListener {
			for _, fb := range other.Fallbacks {
				if fb.TargetListenerID == listener.ID {
					refsListener = true
					break
				}
			}
		}
		if !refsListener {
			return nil
		}
		if other.InstanceID != listener.InstanceID {
			return badRequestError(fmt.Errorf("监听 %q 将当前监听作为回落目标，必须属于同一核心", other.ID))
		}
		var otherInstance domain.CoreInstance
		if err := proof.read(s, "core-instances", other.InstanceID, &otherInstance); err != nil {
			return err
		}
		if otherInstance.HostID != instance.HostID || otherInstance.ID != instance.ID {
			return badRequestError(fmt.Errorf("监听 %q 将当前监听作为回落目标，必须属于同一核心和服务器", other.ID))
		}
		if listener.Connection.Port < 1 || listener.Connection.Port > 65535 || (listener.Connection.Transport != nil && (listener.Connection.Transport.Type == "quic" || listener.Connection.Transport.Type == "mkcp")) {
			return badRequestError(fmt.Errorf("监听 %q 将当前监听作为回落目标，当前监听必须使用 TCP", other.ID))
		}
		return nil
	})
}
