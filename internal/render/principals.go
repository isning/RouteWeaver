package render

import (
	"encoding/json"
	"fmt"
	"routeweaver/internal/domain"
	"routeweaver/internal/entrypolicy"
	"strings"
)

const (
	ServerAdapterManagedXray    = domain.ServerAdapterManagedXray
	ManagedXrayVersion          = "26.10.31-rw1"
	ManagedXrayCoreVersion      = "26.10.31"
	ServerAdapterManagedSingBox = domain.ServerAdapterManagedSingBox
	ManagedSingBoxVersion       = "1.14.4-rw1"
	ManagedSingBoxCoreVersion   = "1.14.4"
)

// IsManagedServerAdapter reports whether adapterID identifies an active
// admission-enforcing server runtime.
func IsManagedServerAdapter(adapterID string) bool {
	return domain.IsManagedServerAdapter(adapterID)
}

// IsManagedServerTarget reports whether adapterID and version identify a
// verified active admission-enforcing runtime build.
func IsManagedServerTarget(adapterID, version string) bool {
	return (adapterID == ServerAdapterManagedXray && version == ManagedXrayVersion) ||
		(adapterID == ServerAdapterManagedSingBox && version == ManagedSingBoxVersion)
}

// IsSingBoxServerAdapter reports whether adapterID identifies the managed sing-box core.
func IsSingBoxServerAdapter(adapterID string) bool {
	return adapterID == ServerAdapterManagedSingBox
}

// IsSingBoxServerVersion reports whether (adapterID, version) is a verified
// managed sing-box server target.
func IsSingBoxServerVersion(adapterID, version string) bool {
	return adapterID == ServerAdapterManagedSingBox && version == ManagedSingBoxVersion
}

// IsXrayServerAdapter reports whether adapterID identifies the managed Xray core.
func IsXrayServerAdapter(adapterID string) bool {
	return adapterID == ServerAdapterManagedXray
}

// IsXrayServerVersion reports whether (adapterID, version) is a verified
// managed Xray server target.
func IsXrayServerVersion(adapterID, version string) bool {
	return adapterID == ServerAdapterManagedXray && version == ManagedXrayVersion
}

// ServerArtifactRenderer is optional so a future managed adapter can add private
// runtime policy without teaching the registry about a particular core family.
type ServerArtifactRenderer interface {
	ServerArtifacts(domain.ServerProgram) ([]domain.Artifact, error)
}

type ManagedXrayServer struct{ restrictionOnly bool }

func (ManagedXrayServer) ServerCapability() ServerCapability {
	return ServerCapability{
		AdapterID:               ServerAdapterManagedXray,
		Versions:                []string{ManagedXrayVersion},
		Protocols:               []string{"vless", "vmess", "trojan", "shadowsocks", "socks", "http"},
		EgressProtocols:         []string{"socks", "http", "shadowsocks", "vless", "vmess", "trojan", "wireguard", "masque"},
		MultiPrincipalProtocols: []string{"vless", "vmess", "trojan", "shadowsocks", "socks", "http"},
		ManagedAccess:           true,
	}
}

func isDisallowedManagedFinalMask(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "xdns" || lower == "xicmp" || lower == "realm"
}

func validateManagedFinalMask(mask *domain.FinalMaskOptions) error {
	if mask == nil {
		return nil
	}
	for _, item := range mask.TCP {
		if isDisallowedManagedFinalMask(item.Type) {
			return fmt.Errorf("FINALMASK_TARGET_UNSUPPORTED: managed Xray rejects %q finalmask", item.Type)
		}
	}
	for _, item := range mask.UDP {
		if isDisallowedManagedFinalMask(item.Type) {
			return fmt.Errorf("FINALMASK_TARGET_UNSUPPORTED: managed Xray rejects %q finalmask", item.Type)
		}
	}
	return nil
}

func (m ManagedXrayServer) RenderServer(p domain.ServerProgram) (any, error) {
	if len(p.Principals) > 1000 {
		return nil, fmt.Errorf("invalid managed binding count")
	}
	if err := domain.ValidateListenerTransport(p.Listener.Connection); err != nil {
		return nil, err
	}
	c := p.Listener.Connection
	capability := (ManagedXrayServer{}).ServerCapability()
	if len(p.Principals) == 0 || !has(capability.Protocols, c.Protocol) || p.Listener.Authentication != "principals" {
		return nil, fmt.Errorf("MANAGED_PRINCIPALS_REQUIRED: authenticated Xray principals required")
	}
	if c.Transport != nil {
		if err := validateManagedFinalMask(c.Transport.FinalMask); err != nil {
			return nil, err
		}
	}
	if c.PacketEncoding != "" {
		return nil, fmt.Errorf("MANAGED_TRANSPORT_UNVERIFIED: explicit packet encoding is unsupported on managed Xray")
	}
	if c.Flow != "" {
		return nil, fmt.Errorf("MANAGED_FLOW_UNVERIFIED: listener flow must be configured per principal")
	}
	if p.Listener.FallbackPort != 0 || p.Listener.FallbackHost != "" || p.Listener.FallbackListenerID != "" || len(p.Listener.Fallbacks) > 0 {
		return nil, fmt.Errorf("LISTENER_FALLBACK_UNSUPPORTED: fallbacks are unsupported on managed Xray")
	}
	if c.Protocol == "shadowsocks" && domain.ShadowsocksUserKeySize(c.Method) == 0 {
		return nil, fmt.Errorf("MANAGED_SHADOWSOCKS_UNSUPPORTED: managed Xray Shadowsocks requires SS2022 AES-128-GCM or AES-256-GCM")
	}
	connections := append([]domain.Connection(nil), p.Egress...)
	for _, connector := range p.Connectors {
		if connector.WireGuard != nil {
			continue
		}
		if err := validateServerConnectorDial(connector, p.Instance); err != nil {
			return nil, err
		}
		connections = append(connections, connector.Connection)
	}
	for _, connection := range connections {
		if !has(capability.EgressProtocols, connection.Protocol) {
			return nil, fmt.Errorf("MANAGED_EGRESS_PROTOCOL_UNSUPPORTED: unsupported egress protocol %q on managed Xray", connection.Protocol)
		}
		if connection.PacketEncoding != "" {
			return nil, fmt.Errorf("XRAY_PACKET_ENCODING_UNVERIFIED: explicit packet encoding cannot be omitted")
		}
		if connection.TLS != nil && connection.TLS.HasSingBoxAdvancedOptions() {
			return nil, fmt.Errorf("TLS_ADVANCED_TARGET_UNSUPPORTED: managed Xray does not support sing-box TLS tuning")
		}
		if connection.Transport != nil {
			if err := validateManagedFinalMask(connection.Transport.FinalMask); err != nil {
				return nil, err
			}
		}
	}
	for _, principal := range p.Principals {
		if principal.Credential.Flow != "" && (c.Protocol != "vless" ||
			(principal.Credential.Flow != "xtls-rprx-vision" && principal.Credential.Flow != "xtls-rprx-vision-udp443")) {
			return nil, fmt.Errorf("MANAGED_FLOW_UNVERIFIED: managed Xray supports only Vision flows on VLESS principals")
		}
		if !domain.ValidID(principal.PolicyRevision) || !domain.ValidID(principal.CycleID) {
			return nil, fmt.Errorf("MANAGED_ACCOUNTING_IDENTITY_REQUIRED: policy revision and cycle identity required")
		}
		if domain.PrincipalUsesUsername(c.Protocol) && principal.Credential.Username != principal.SubjectID {
			return nil, fmt.Errorf("MANAGED_PRINCIPAL_IDENTITY_MISMATCH: username must match managed subject identity")
		}
	}
	if !m.restrictionOnly {
		if err := entrypolicy.ValidateTerminalCapacity(managedPrincipalBindings(p)); err != nil {
			return nil, err
		}
	}
	return renderXrayServer(p)
}
func managedDestinationDNS(upstream domain.CoreDNSUpstream) entrypolicy.DestinationDNS {
	return entrypolicy.DestinationDNS{
		Address: upstream.Address, Port: upstream.Port, Transport: upstream.Transport, AddressFamily: upstream.AddressFamily,
	}
}

func (m ManagedXrayServer) ServerArtifacts(p domain.ServerProgram) ([]domain.Artifact, error) {
	if len(p.Principals) > 1000 {
		return nil, fmt.Errorf("invalid managed binding count")
	}
	bindings := managedPrincipalBindings(p)
	if !m.restrictionOnly {
		if err := entrypolicy.ValidateTerminalCapacity(bindings); err != nil {
			return nil, err
		}
	}
	descriptor := entrypolicy.Descriptor{SchemaVersion: entrypolicy.SchemaVersion, AdapterID: ServerAdapterManagedXray, RuntimeVersion: ManagedXrayVersion, CoreVersion: ManagedXrayCoreVersion, Bindings: bindings, DestinationDNS: managedDestinationDNS(p.Instance.DNSUpstream)}
	if p.DestinationPolicy != nil {
		descriptor.DestinationPolicy = entrypolicy.DestinationPolicy{AllowCIDRs: append([]string(nil), p.DestinationPolicy.AllowCIDRs...)}
	}
	raw, err := json.MarshalIndent(descriptor, "", "  ")
	if err != nil {
		return nil, err
	}
	return []domain.Artifact{{Path: "entry-policy.json", Content: string(raw) + "\n"}}, nil
}
func managedPrincipalBindings(p domain.ServerProgram) []entrypolicy.Binding {
	bindings := make([]entrypolicy.Binding, 0, len(p.Principals))
	for _, v := range p.Principals {
		bindings = append(bindings, entrypolicy.Binding{SubjectID: v.SubjectID, AccountID: v.AccountID, RouteID: v.RouteID, EntryID: p.Listener.ID, InboundTag: p.Listener.ID, CredentialVersion: v.CredentialVersion, PolicyRevision: v.PolicyRevision, CycleID: v.CycleID, TransitRelay: v.TransitRelay})
	}
	return bindings
}

// ManagedSingBoxServer renders configurations and private admission descriptors
// for the active-enforcing routeweaver/managed-sing-box runtime.
type ManagedSingBoxServer struct{ restrictionOnly bool }

func (ManagedSingBoxServer) ServerCapability() ServerCapability {
	return ServerCapability{
		AdapterID:               ServerAdapterManagedSingBox,
		Versions:                []string{ManagedSingBoxVersion},
		Protocols:               []string{"vless", "vmess", "trojan", "shadowsocks", "hysteria", "hysteria2", "anytls", "tuic", "socks", "http", "mixed", "snell"},
		EgressProtocols:         []string{"socks", "socks4", "socks4a", "ssh", "naive", "shadowtls", "snell", "http", "shadowsocks", "vless", "trojan", "vmess", "hysteria", "hysteria2", "anytls", "tuic", "openconnect", "tailscale"},
		MultiPrincipalProtocols: []string{"vless", "vmess", "trojan", "shadowsocks", "hysteria", "hysteria2", "anytls", "tuic", "socks", "http", "mixed", "snell"},
		ManagedAccess:           true,
	}
}

func (m ManagedSingBoxServer) RenderServer(p domain.ServerProgram) (any, error) {
	if len(p.Principals) > 1000 {
		return nil, fmt.Errorf("invalid managed binding count")
	}
	if err := domain.ValidateListenerTransport(p.Listener.Connection); err != nil {
		return nil, err
	}
	c := p.Listener.Connection
	capability := (ManagedSingBoxServer{}).ServerCapability()
	if len(p.Principals) == 0 || !has(capability.Protocols, c.Protocol) || p.Listener.Authentication != "principals" {
		return nil, fmt.Errorf("MANAGED_PRINCIPALS_REQUIRED: authenticated sing-box principals required")
	}
	// HTTP/gRPC v2ray transports and mux-wrapped HTTPUpgrade/WS honor X-Forwarded-For
	// instead of keeping a direct physical peer socket; reject them fail-closed.
	if c.Transport != nil && (c.Transport.Type == "http" || c.Transport.Type == "grpc") {
		return nil, fmt.Errorf("MANAGED_TRANSPORT_UNVERIFIED: managed sing-box rejects X-Forwarded-For spoofable HTTP and gRPC ingress transports")
	}
	if c.Transport != nil && (c.Transport.Type == "ws" || c.Transport.Type == "httpupgrade") && p.Listener.Multiplex != nil {
		return nil, fmt.Errorf("MANAGED_TRANSPORT_UNVERIFIED: managed sing-box cannot combine multiplex with WebSocket or HTTPUpgrade ingress")
	}
	for _, principal := range p.Principals {
		if !domain.ValidID(principal.PolicyRevision) || !domain.ValidID(principal.CycleID) {
			return nil, fmt.Errorf("MANAGED_ACCOUNTING_IDENTITY_REQUIRED: policy revision and cycle identity required")
		}
		if domain.PrincipalUsesUsername(c.Protocol) && principal.Credential.Username != principal.SubjectID {
			return nil, fmt.Errorf("MANAGED_PRINCIPAL_IDENTITY_MISMATCH: username must match managed subject identity")
		}
	}
	if !m.restrictionOnly {
		if err := entrypolicy.ValidateTerminalCapacity(managedPrincipalBindings(p)); err != nil {
			return nil, err
		}
	}
	return renderSingBoxServer(p)
}

func (m ManagedSingBoxServer) ServerArtifacts(p domain.ServerProgram) ([]domain.Artifact, error) {
	if len(p.Principals) > 1000 {
		return nil, fmt.Errorf("invalid managed binding count")
	}
	bindings := managedPrincipalBindings(p)
	if !m.restrictionOnly {
		if err := entrypolicy.ValidateTerminalCapacity(bindings); err != nil {
			return nil, err
		}
	}
	descriptor := entrypolicy.Descriptor{
		SchemaVersion:  entrypolicy.SchemaVersion,
		AdapterID:      ServerAdapterManagedSingBox,
		RuntimeVersion: ManagedSingBoxVersion,
		CoreVersion:    ManagedSingBoxCoreVersion,
		Bindings:       bindings,
		DestinationDNS: managedDestinationDNS(p.Instance.DNSUpstream),
	}
	if p.DestinationPolicy != nil {
		descriptor.DestinationPolicy = entrypolicy.DestinationPolicy{AllowCIDRs: append([]string(nil), p.DestinationPolicy.AllowCIDRs...)}
	}
	raw, err := json.MarshalIndent(descriptor, "", "  ")
	if err != nil {
		return nil, err
	}
	artifacts, err := singBoxSSHServerArtifacts(p)
	if err != nil {
		return nil, err
	}
	return append(artifacts, domain.Artifact{Path: "entry-policy.json", Content: string(raw) + "\n"}), nil
}
func nativePrincipalUsers(p domain.ServerProgram, xray bool) []any {
	users := []any{}
	for _, v := range p.Principals {
		user := map[string]any{"name": v.SubjectID}
		if xray {
			user = map[string]any{"email": v.SubjectID}
		}
		if v.Credential.UUID != "" {
			field := "uuid"
			if xray {
				field = "id"
			}
			user[field] = v.Credential.UUID
		}
		if v.Credential.Password != "" {
			if p.Listener.Connection.Protocol == "hysteria" {
				user["auth_str"] = v.Credential.Password
			} else {
				user["password"] = v.Credential.Password
			}
		}
		if v.Credential.Flow != "" {
			user["flow"] = v.Credential.Flow
		}
		users = append(users, user)
	}
	return users
}
func principalRules(p domain.ServerProgram, xray bool) []any {
	rules := []any{}
	names := connectorNames(p)
	for _, v := range p.Principals {
		name := v.SubjectID
		if domain.PrincipalUsesUsername(p.Listener.Connection.Protocol) {
			name = v.Credential.Username
		}
		if xray {
			rule := map[string]any{"type": "field", "inboundTag": []string{p.Listener.ID}, "user": []string{name}}
			xrayServerAction(rule, v.Action, names)
			rules = append(rules, rule)
		} else {
			rule := map[string]any{"inbound": []string{p.Listener.ID}, "auth_user": []string{name}}
			singBoxServerAction(rule, v.Action, names)
			rules = append(rules, rule)
		}
	}
	return rules
}
