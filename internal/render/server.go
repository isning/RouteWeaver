package render

import (
	"bytes"
	"crypto/ecdh"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"maps"
	"math"
	"net"
	"net/netip"
	"path"
	"routeweaver/internal/domain"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
)

type ServerCapability struct {
	AdapterID               string   `json:"adapterId"`
	Versions                []string `json:"versions"`
	Protocols               []string `json:"protocols"`
	EgressProtocols         []string `json:"egressProtocols,omitempty"`
	MultiPrincipalProtocols []string `json:"multiPrincipalProtocols,omitempty"`
	ManagedAccess           bool     `json:"managedAccess"`
}
type ServerRenderer interface {
	ServerCapability() ServerCapability
	RenderServer(domain.ServerProgram) (any, error)
}
type ServerRegistry struct{ adapters map[string]ServerRenderer }

func NewServers(adapters ...ServerRenderer) *ServerRegistry {
	r := &ServerRegistry{adapters: map[string]ServerRenderer{}}
	for _, a := range adapters {
		if err := r.Register(a); err != nil {
			panic(err)
		}
	}
	return r
}
func (r *ServerRegistry) Register(a ServerRenderer) error {
	c := a.ServerCapability()
	if !validAdapterID(c.AdapterID) || len(c.Versions) == 0 {
		return fmt.Errorf("invalid server adapter descriptor")
	}
	if _, ok := r.adapters[c.AdapterID]; ok {
		return fmt.Errorf("server adapter already registered")
	}
	r.adapters[c.AdapterID] = a
	return nil
}
func DefaultServers() *ServerRegistry {
	return NewServers(ManagedXrayServer{}, ManagedSingBoxServer{})
}

// RenderForAccessDenial preserves legacy revocation rendering without admitting
// a new activation. Only the terminal-capacity preflight is skipped; all other
// validation remains identical. Callers must bind the artifacts to a denied
// desired policy. Agent activation independently enforces capacity regardless
// of where an artifact originated.
func RenderForAccessDenial(ir domain.ServerDeploymentIR) ([]domain.Artifact, error) {
	return NewServers(ManagedXrayServer{restrictionOnly: true}, ManagedSingBoxServer{restrictionOnly: true}).Render(ir)
}
func (r *ServerRegistry) Render(ir domain.ServerDeploymentIR) ([]domain.Artifact, error) {
	return r.renderDeployment(ir, true)
}

func (r *ServerRegistry) renderDeployment(ir domain.ServerDeploymentIR, includeCoreDNS bool) ([]domain.Artifact, error) {
	if ir.SchemaVersion != "1.0" || !domain.ValidID(ir.ID) || ir.TopologyRevision == "" || len(ir.Programs) == 0 {
		return nil, fmt.Errorf("invalid server deployment envelope")
	}
	artifacts := []domain.Artifact{}
	groups := map[string][]domain.ServerProgram{}
	listenerCores := map[string]string{}
	for i, p := range ir.Programs {
		if !domain.ValidID(p.Instance.ID) || !domain.ValidID(p.Instance.HostID) || p.Listener.InstanceID != p.Instance.ID || !domain.ValidID(p.Listener.ID) {
			return nil, fmt.Errorf("programs[%d]: invalid instance or listener identity", i)
		}
		if err := ValidateCoreSettings(p.Instance); err != nil {
			return nil, fmt.Errorf("programs[%d]: %w", i, err)
		}
		if core, exists := listenerCores[p.Listener.ID]; exists && core != p.Instance.ID {
			return nil, fmt.Errorf("listener %q is assigned to both core %q and core %q", p.Listener.ID, core, p.Instance.ID)
		}
		listenerCores[p.Listener.ID] = p.Instance.ID
		groups[p.Instance.ID] = append(groups[p.Instance.ID], p)
	}
	if len(groups) > 1 {
		if err := validateCrossCoreBindings(ir.Programs); err != nil {
			return nil, err
		}
	}
	seen := map[string]bool{}
	for i, p := range ir.Programs {
		if seen[p.Instance.ID] {
			continue
		}
		seen[p.Instance.ID] = true
		if len(groups[p.Instance.ID]) > 1 {
			group := ir
			group.Programs = groups[p.Instance.ID]
			parts, err := r.renderInstanceListeners(group)
			if err != nil {
				return nil, err
			}
			artifacts = append(artifacts, parts...)
			continue
		}
		if p.Listener.FallbackListenerID != "" {
			return nil, fmt.Errorf("fallback target listener %q requires a deployment containing both listeners on the same core", p.Listener.FallbackListenerID)
		}
		for _, fallback := range p.Listener.Fallbacks {
			if fallback.TargetListenerID != "" {
				return nil, fmt.Errorf("fallback target listener %q requires a deployment containing both listeners on the same core", fallback.TargetListenerID)
			}
		}
		a, ok := r.adapters[p.Instance.AdapterID]
		if !ok {
			return nil, fmt.Errorf("SERVER_TARGET_UNSUPPORTED: programs[%d]", i)
		}
		c := a.ServerCapability()
		if !has(c.Versions, p.Instance.Version) {
			return nil, fmt.Errorf("SERVER_VERSION_UNVERIFIED: programs[%d]", i)
		}
		if err := domain.ValidateDestinationPolicy(p.DestinationPolicy); err != nil {
			return nil, err
		}
		if err := domain.ValidateXrayFreedomOptions(p.XrayFreedom); err != nil {
			return nil, fmt.Errorf("programs[%d].xrayFreedom: %w", i, err)
		}
		if p.XrayFreedom != nil && (p.Instance.AdapterID != ServerAdapterManagedXray || p.Instance.Version != ManagedXrayVersion) {
			return nil, fmt.Errorf("XRAY_FREEDOM_OPTIONS_UNSUPPORTED: listener %q on %s %s", p.Listener.Name, p.Instance.AdapterID, p.Instance.Version)
		}
		if err := domain.ValidateCoreDirectOutboundOptions(p.DirectOutbound); err != nil {
			return nil, fmt.Errorf("programs[%d].directOutbound: %w", i, err)
		}
		if p.DirectOutbound != nil && !IsSingBoxServerAdapter(p.Instance.AdapterID) && !IsXrayServerAdapter(p.Instance.AdapterID) {
			return nil, fmt.Errorf("programs[%d].directOutbound: direct outbound socket options require managed sing-box or managed Xray", i)
		}
		if err := domain.ValidateServerListener(p); err != nil {
			return nil, fmt.Errorf("programs[%d].listener: %w", i, err)
		}
		if net.ParseIP(p.Listener.Connection.Host) == nil {
			return nil, fmt.Errorf("programs[%d]: listener must bind an explicit IP address", i)
		}
		if has([]string{"socks", "http", "mixed"}, p.Listener.Connection.Protocol) && p.Listener.Authentication != "principals" && p.Listener.Connection.Username == "" {
			return nil, fmt.Errorf("programs[%d]: %s listener requires authentication", i, p.Listener.Connection.Protocol)
		}
		if p.Listener.Connection.Transport != nil && p.Listener.Connection.Transport.Authority != "" {
			return nil, fmt.Errorf("GRPC_AUTHORITY_OUTBOUND_ONLY: listener authority is not enforced")
		}
		if !has(c.Protocols, p.Listener.Connection.Protocol) {
			return nil, fmt.Errorf("SERVER_PROTOCOL_UNSUPPORTED: programs[%d].listener", i)
		}
		principalSupported := has(c.MultiPrincipalProtocols, p.Listener.Connection.Protocol)
		if (len(p.Principals) > 0 || p.Listener.Authentication == "principals") && !principalSupported {
			return nil, fmt.Errorf("SERVER_PRINCIPALS_UNVERIFIED: programs[%d].listener", i)
		}
		var err error
		p, err = normalizeServerProgram(p)
		if err != nil {
			return nil, fmt.Errorf("programs[%d]: %w", i, err)
		}
		if err := ValidateListenerNetworkOptions(p.Listener, p.Instance); err != nil {
			return nil, err
		}
		if err := validateServerTLS(p); err != nil {
			return nil, fmt.Errorf("programs[%d].tls: %w", i, err)
		}
		for j, connector := range p.Connectors {
			if connector.Tailscale != nil || connector.Connection.Protocol == "tailscale" {
				if err := validateTailscaleConnector(connector, p.Instance); err != nil {
					return nil, fmt.Errorf("programs[%d].egress[%d]: %w", i, j, err)
				}
				continue
			}
			if connector.OpenConnect != nil || connector.Connection.Protocol == "openconnect" {
				if err := validateOpenConnectConnector(connector, p.Instance); err != nil {
					return nil, fmt.Errorf("programs[%d].egress[%d]: %w", i, j, err)
				}
				continue
			}
			if connector.OpenVPNDNS != nil && connector.OpenVPN == nil {
				return nil, fmt.Errorf("programs[%d].egress[%d]: OpenVPN DNS requires an OpenVPN client endpoint", i, j)
			}
			if connector.WireGuard != nil {
				if err := validateWireGuardConnector(connector, p.Instance); err != nil {
					return nil, fmt.Errorf("programs[%d].egress[%d]: %w", i, j, err)
				}
				continue
			}
			if connector.OpenVPN != nil || connector.Connection.Protocol == "openvpn" {
				if connector.OpenVPN == nil {
					return nil, fmt.Errorf("programs[%d].egress[%d]: OpenVPN requires endpoint settings", i, j)
				}
				if err := validateOpenVPNClientConnector(connector, p.Instance); err != nil {
					return nil, fmt.Errorf("programs[%d].egress[%d]: %w", i, j, err)
				}
				continue
			}
			e := connector.Connection
			if err := domain.ValidateConnection(e); err != nil {
				return nil, fmt.Errorf("programs[%d].egress[%d]: %w", i, j, err)
			}
			xrayCurrent := p.Instance.AdapterID == ServerAdapterManagedXray && p.Instance.Version == ManagedXrayVersion
			if e.Transport != nil && e.Transport.Type == "mkcp" && !xrayCurrent {
				return nil, fmt.Errorf("MKCP_TRANSPORT_TARGET_UNSUPPORTED: select managed Xray %s", ManagedXrayVersion)
			}
			if e.Transport != nil && e.Transport.XHTTPMultiplex != nil && !xrayCurrent {
				return nil, fmt.Errorf("XHTTP_MULTIPLEX_TARGET_UNSUPPORTED: select managed Xray %s", ManagedXrayVersion)
			}
			egressProtocols := c.EgressProtocols
			if len(egressProtocols) == 0 {
				egressProtocols = c.Protocols
			}
			if !has(egressProtocols, e.Protocol) {
				return nil, fmt.Errorf("SERVER_PROTOCOL_UNSUPPORTED: programs[%d].egress[%d]", i, j)
			}
		}
		config, err := a.RenderServer(p)
		if err != nil {
			return nil, err
		}
		if includeCoreDNS && IsXrayServerAdapter(p.Instance.AdapterID) && p.Instance.DNSUpstream.Address != "" {
			xrayConfig, ok := config.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid Xray configuration for DNS")
			}
			addXrayDNSUpstream(xrayConfig, p.Instance.DNSUpstream, p.Instance.DNSClientSubnet, p.Instance.DNSCacheDisabled, p.Instance.DNSCacheRefresh)
		}
		if len(p.Instance.DNSRoutes) > 0 {
			configMap, ok := config.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid core configuration for DNS rules")
			}
			if IsXrayServerAdapter(p.Instance.AdapterID) {
				addXrayDNSRoutes(configMap, p.Instance.DNSRoutes)
			} else {
				addSingBoxDNSRoutes(configMap, p.Instance.DNSRoutes)
			}
		}
		if len(p.Instance.DNSHosts) > 0 {
			switch p.Instance.AdapterID {
			case ServerAdapterManagedXray:
				configMap, ok := config.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("invalid Xray configuration for DNS host mappings")
				}
				addXrayDNSHostMappings(configMap, p.Instance.DNSHosts)
			case ServerAdapterManagedSingBox:
				configMap, ok := config.(map[string]any)
				if !ok {
					return nil, fmt.Errorf("invalid sing-box configuration for DNS host mappings")
				}
				addSingBoxDNSHostMappings(configMap, p.Instance.DNSHosts)
			}
		}
		if includeCoreDNS && p.Instance.NativeOverride != nil {
			configMap, ok := config.(map[string]any)
			if !ok {
				return nil, fmt.Errorf("invalid core configuration for native extension")
			}
			if IsSingBoxServerAdapter(p.Instance.AdapterID) {
				if err := applyServerSingBoxNative(configMap, []domain.ServerProgram{p}); err != nil {
					return nil, err
				}
			} else if p.Instance.AdapterID == ServerAdapterManagedXray {
				if err := applyServerXrayNative(configMap, []domain.ServerProgram{p}); err != nil {
					return nil, err
				}
			}
		}
		b, err := json.MarshalIndent(config, "", "  ")
		if err != nil {
			return nil, err
		}
		artifacts = append(artifacts, domain.Artifact{Path: p.Instance.ID + "/config.json", Content: string(b) + "\n"})
		if p.TLS != nil && p.TLS.CertificatePEM != "" {
			artifacts = append(artifacts, domain.Artifact{Path: p.Instance.ID + "/" + p.TLS.CertificatePath, Content: p.TLS.CertificatePEM}, domain.Artifact{Path: p.Instance.ID + "/" + p.TLS.KeyPath, Content: p.TLS.PrivateKeyPEM})
		}
		if extra, ok := a.(ServerArtifactRenderer); ok {
			parts, err := extra.ServerArtifacts(p)
			if err != nil {
				return nil, err
			}
			for _, part := range parts {
				part.Path = p.Instance.ID + "/" + part.Path
				artifacts = append(artifacts, part)
			}
		}
	}
	return artifacts, nil
}

func isFallbackUnixAddress(host string) bool {
	return strings.HasPrefix(host, "/") || strings.HasPrefix(host, "@")
}

func fallbackAddress(host string, port int) string {
	if isFallbackUnixAddress(host) {
		return host
	}
	if host == "" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, fmt.Sprint(port))
}

func validFallbackDestination(host string, port int, listener domain.ManagedEndpoint) bool {
	if isFallbackUnixAddress(host) {
		name := strings.TrimPrefix(strings.TrimPrefix(host, "@"), "@")
		return port == 0 && host != "/" && name != "" && !strings.ContainsAny(host, "\x00\r\n")
	}
	if port < 1 || port > 65535 {
		return false
	}
	ip := net.ParseIP(host)
	if port == listener.Connection.Port {
		if strings.EqualFold(strings.TrimSuffix(host, "."), "localhost") || strings.EqualFold(host, listener.Connection.Host) {
			return false
		}
		targetHost := host
		if targetHost == "" {
			targetHost = "127.0.0.1"
		}
		targetIP, targetErr := netip.ParseAddr(targetHost)
		bindIP, bindErr := netip.ParseAddr(listener.Connection.Host)
		if targetErr == nil && bindErr == nil {
			targetIP = targetIP.Unmap()
			if targetIP == bindIP.Unmap() || targetIP.IsLoopback() && bindIP.IsUnspecified() && (!listener.IPv6Only || targetIP.Is6()) {
				return false
			}
		}
	}
	if host == "" {
		return true
	}
	if ip != nil {
		return !ip.IsUnspecified()
	}
	return validASCIIDNSName(host)
}

// ValidateCoreSettings checks settings shared by every listener on one core.
func ValidateCoreSettings(instance domain.CoreInstance) error {
	if err := validateCoreNTP(instance); err != nil {
		return err
	}
	if _, err := normalizeCoreDNSHostMappings(instance.DNSHosts); err != nil {
		return err
	}
	if len(instance.DNSHosts) > 0 {
		supported := IsSingBoxServerVersion(instance.AdapterID, instance.Version) ||
			IsXrayServerVersion(instance.AdapterID, instance.Version)
		if !supported {
			return fmt.Errorf("DNS_HOST_MAPPING_TARGET_UNSUPPORTED: domain mappings require a supported managed Xray or sing-box core")
		}
	}
	if instance.LogLevel != "" {
		var capability ServerCapability
		var levels []string
		switch instance.AdapterID {
		case ServerAdapterManagedSingBox:
			capability = (ManagedSingBoxServer{}).ServerCapability()
			levels = []string{"trace", "debug", "info", "warn", "error", "fatal", "panic", "none"}
		case ServerAdapterManagedXray:
			capability = (ManagedXrayServer{}).ServerCapability()
			levels = []string{"debug", "info", "warning", "error", "none"}
		}
		if !has(capability.Versions, instance.Version) || !has(levels, instance.LogLevel) {
			return fmt.Errorf("invalid log level for the selected core")
		}
	}
	xrayLogging := IsXrayServerVersion(instance.AdapterID, instance.Version)
	if instance.DisableAccessLog && !xrayLogging {
		return fmt.Errorf("disabling access logs requires a supported managed Xray version")
	}
	if instance.DisableAccessLog && instance.LogDNS {
		return fmt.Errorf("DNS query logging requires access logs")
	}
	if instance.LogDNS && !xrayLogging {
		return fmt.Errorf("DNS query logging requires a supported managed Xray version")
	}
	if instance.LogAddressMask != "" && (!xrayLogging || !has([]string{"half", "quarter", "full"}, instance.LogAddressMask)) {
		return fmt.Errorf("log address masking requires a supported managed Xray version and half, quarter or full masking")
	}
	if instance.LogTimestamp && !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
		return fmt.Errorf("log timestamps require a supported managed sing-box version")
	}
	if instance.DNSClientSubnet != "" {
		singBox := IsSingBoxServerVersion(instance.AdapterID, instance.Version)
		xray := IsXrayServerVersion(instance.AdapterID, instance.Version)
		if !singBox && !xray {
			return fmt.Errorf("DNS client subnet requires a supported managed sing-box or Xray version")
		}
		prefix, err := netip.ParsePrefix(instance.DNSClientSubnet)
		if err != nil || prefix != prefix.Masked() || prefix.Addr().Is4In6() {
			return fmt.Errorf("DNS client subnet must be a canonical IPv4 or IPv6 CIDR")
		}
		if xray && (instance.DNSUpstream.Address == "" || prefix.Addr().Is4() && prefix.Bits() != 24 ||
			prefix.Addr().Is6() && prefix.Bits() != 96) {
			return fmt.Errorf("Xray DNS client subnet requires a configured upstream and an IPv4 /24 or IPv6 /96")
		}
	}
	singBoxDNS := IsSingBoxServerVersion(instance.AdapterID, instance.Version)
	xrayDNS := IsXrayServerVersion(instance.AdapterID, instance.Version) && instance.DNSUpstream.Address != ""
	if (instance.DNSCacheCapacity != 0 || instance.DNSCacheDisableExpire) && !singBoxDNS {
		return fmt.Errorf("advanced DNS cache settings require a supported managed sing-box version")
	}
	if (instance.DNSCacheDisabled || instance.DNSCacheRefresh != (domain.CoreDNSCacheRefresh{})) && !singBoxDNS && !xrayDNS {
		return fmt.Errorf("DNS cache controls require managed sing-box or Xray with a configured upstream")
	}
	if refresh := instance.DNSCacheRefresh; refresh.Enabled && (instance.DNSCacheDisabled || instance.DNSCacheDisableExpire) ||
		!refresh.Enabled && refresh.StaleSeconds != 0 {
		return fmt.Errorf("background DNS refresh requires an expiring DNS cache, and stale duration requires background refresh")
	}
	if instance.DNSCacheDisabled && (instance.DNSCacheCapacity != 0 || instance.DNSCacheDisableExpire || instance.Cache.StoreDNS) {
		return fmt.Errorf("turn on DNS caching or clear its capacity, expiration and disk storage settings")
	}
	if instance.DNSCacheCapacity != 0 && instance.DNSCacheCapacity < 1024 {
		return fmt.Errorf("DNS cache capacity must be at least 1024 entries")
	}
	if err := validateCoreDNSUpstream(instance, instance.DNSUpstream); err != nil {
		return err
	}
	if len(instance.DNSRoutes) > 64 {
		return fmt.Errorf("DNS rules cannot exceed 64 entries")
	}
	if len(instance.DNSRoutes) > 0 {
		supported := IsSingBoxServerVersion(instance.AdapterID, instance.Version) ||
			IsXrayServerVersion(instance.AdapterID, instance.Version)
		if !supported {
			return fmt.Errorf("DNS routing rules require a supported managed sing-box or Xray version")
		}
	}
	seenDNSRoutes := map[string]bool{}
	for i, rule := range instance.DNSRoutes {
		keyDomain := strings.ToLower(strings.TrimSuffix(rule.Domain, "."))
		if rule.Match == "domain-regex" {
			if err := domain.ValidateMatch(domain.MatchExpression{Op: "domain-regex", Value: rule.Domain}, nil); err != nil {
				return fmt.Errorf("DNS rule %d requires a valid domain regular expression: %w", i+1, err)
			}
			keyDomain = rule.Domain
		} else if !has([]string{"domain", "domain-suffix", "domain-keyword"}, rule.Match) || !validASCIIDNSName(rule.Domain) {
			return fmt.Errorf("DNS rule %d requires an exact, suffix, keyword or regular-expression domain match", i+1)
		}
		key := rule.Match + "\x00" + keyDomain
		if seenDNSRoutes[key] {
			return fmt.Errorf("duplicate DNS rule %d", i+1)
		}
		seenDNSRoutes[key] = true
		if rule.Upstream.Address == "" {
			return fmt.Errorf("DNS rule %d requires an upstream", i+1)
		}
		if err := validateCoreDNSUpstream(instance, rule.Upstream); err != nil {
			return fmt.Errorf("DNS rule %d: %w", i+1, err)
		}
	}

	cache := instance.Cache
	if cache != (domain.CoreCacheOptions{}) {
		if !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
			return fmt.Errorf("cache settings require a supported managed sing-box version")
		}
		if cache.ID != "" && !domain.ValidID(cache.ID) {
			return fmt.Errorf("invalid cache identifier")
		}
		switch cache.Mode {
		case "enabled":
			if cache.StoreDNS && (instance.DNSCacheCapacity != 0 || instance.DNSCacheDisableExpire) {
				return fmt.Errorf("clear the memory DNS cache settings or turn off persistent DNS caching")
			}
		case "", "auto", "disabled":
			if cache.StoreDNS || cache.ID != "" {
				return fmt.Errorf("invalid cache mode or storage options")
			}
		default:
			return fmt.Errorf("invalid cache mode or storage options")
		}
	}
	return validateServerNativeCore(instance)
}

func normalizeCoreDNSHostMappings(input []domain.CoreDNSHostMapping) ([]domain.CoreDNSHostMapping, error) {
	if len(input) > 128 {
		return nil, fmt.Errorf("DNS_HOST_MAPPING_INVALID: at most 128 domain mappings are allowed")
	}
	out := make([]domain.CoreDNSHostMapping, 0, len(input))
	seen := make(map[string]bool, len(input))
	for _, mapping := range input {
		rawName := strings.TrimSpace(mapping.Domain)
		name := strings.TrimSuffix(rawName, ".")
		if name == "" || strings.HasSuffix(name, ".") || !validASCIIDNSName(name) {
			return nil, fmt.Errorf("DNS_HOST_MAPPING_INVALID: each mapping needs a valid exact domain name")
		}
		key := strings.ToLower(name)
		if seen[key] {
			return nil, fmt.Errorf("DNS_HOST_MAPPING_INVALID: domain %q is configured more than once", name)
		}
		seen[key] = true
		if len(mapping.Addresses) == 0 || len(mapping.Addresses) > 16 {
			return nil, fmt.Errorf("DNS_HOST_MAPPING_INVALID: domain %q needs 1 to 16 IP addresses", name)
		}
		addresses := make([]string, 0, len(mapping.Addresses))
		addressSet := map[string]bool{}
		for _, value := range mapping.Addresses {
			address, err := netip.ParseAddr(strings.TrimSpace(value))
			if err != nil || address.Is4In6() {
				return nil, fmt.Errorf("DNS_HOST_MAPPING_INVALID: domain %q accepts literal IPv4 or IPv6 addresses only", name)
			}
			address = address.Unmap()
			if addressSet[address.String()] {
				return nil, fmt.Errorf("DNS_HOST_MAPPING_INVALID: domain %q repeats an IP address", name)
			}
			addressSet[address.String()] = true
			addresses = append(addresses, address.String())
		}
		out = append(out, domain.CoreDNSHostMapping{Domain: key, Addresses: addresses})
	}
	slices.SortFunc(out, func(a, b domain.CoreDNSHostMapping) int { return strings.Compare(a.Domain, b.Domain) })
	return out, nil
}

func addXrayDNSHostMappings(config map[string]any, input []domain.CoreDNSHostMapping) {
	mappings, _ := normalizeCoreDNSHostMappings(input)
	dns, _ := config["dns"].(map[string]any)
	if dns == nil {
		dns = map[string]any{}
		config["dns"] = dns
	}
	hosts := map[string]any{}
	for _, mapping := range mappings {
		hosts[mapping.Domain] = mapping.Addresses
	}
	dns["hosts"] = hosts
}

func addSingBoxDNSHostMappings(config map[string]any, input []domain.CoreDNSHostMapping) {
	mappings, _ := normalizeCoreDNSHostMappings(input)
	dns := config["dns"].(map[string]any)
	predefined := make(map[string]any, len(mappings))
	rules := make([]any, 0, len(mappings))
	for _, mapping := range mappings {
		predefined[mapping.Domain] = mapping.Addresses
		rules = append(rules, map[string]any{
			"domain": []string{mapping.Domain}, "action": "route", "server": "rw-host-overrides",
		})
	}
	servers := dns["servers"].([]any)
	dns["servers"] = append(servers, map[string]any{"type": "hosts", "tag": "rw-host-overrides", "predefined": predefined})
	if existing, ok := dns["rules"].([]any); ok {
		rules = append(rules, existing...)
	}
	dns["rules"] = rules
}

func validateCoreDNSUpstream(instance domain.CoreInstance, upstream domain.CoreDNSUpstream) error {
	if upstream == (domain.CoreDNSUpstream{}) {
		return nil
	}
	singBox := IsSingBoxServerVersion(instance.AdapterID, instance.Version)
	xray := IsXrayServerVersion(instance.AdapterID, instance.Version)
	if !singBox && !xray {
		return fmt.Errorf("DNS upstream requires a supported managed sing-box or Xray version")
	}
	switch upstream.AddressFamily {
	case "", "ipv4", "ipv6":
	case "prefer-ipv4", "prefer-ipv6":
		if !singBox {
			return fmt.Errorf("DNS address family preference requires sing-box")
		}
	default:
		return fmt.Errorf("invalid DNS address family strategy")
	}
	if xray && !has([]string{"", "udp", "tcp", "https", "quic"}, upstream.Transport) {
		return fmt.Errorf("Xray DNS upstream supports UDP, TCP, HTTPS or QUIC")
	}
	if xray && upstream.ServerName != "" {
		return fmt.Errorf("Xray DNS over HTTPS/QUIC uses the configured IP address for TLS verification and does not support a separate server name")
	}
	if !has([]string{"", "udp", "tcp", "tls", "https", "quic", "http3"}, upstream.Transport) {
		return fmt.Errorf("DNS upstream transport must be UDP, TCP, TLS, HTTPS, QUIC or HTTP/3")
	}
	ip, err := netip.ParseAddr(upstream.Address)
	if err != nil || ip.Zone() != "" || ip.IsUnspecified() || ip.IsMulticast() || upstream.Port < 0 || upstream.Port > 65535 {
		return fmt.Errorf("DNS upstream requires a unicast IP address and a valid port")
	}
	if upstream.ServerName != "" && (!has([]string{"tls", "https", "quic", "http3"}, upstream.Transport) || !validASCIIDNSName(upstream.ServerName)) {
		return fmt.Errorf("DNS upstream server name must be a hostname and requires TLS")
	}
	if upstream.Path != "" && (!has([]string{"https", "http3"}, upstream.Transport) || !strings.HasPrefix(upstream.Path, "/") ||
		strings.HasPrefix(upstream.Path, "//") || strings.ContainsAny(upstream.Path, "?#\\ \r\n\t")) {
		return fmt.Errorf("DNS upstream path must be an absolute HTTPS request path")
	}
	return nil
}

func coreDNSUpstreamPort(upstream domain.CoreDNSUpstream) int {
	if upstream.Port != 0 {
		return upstream.Port
	}
	switch upstream.Transport {
	case "tls", "quic":
		return 853
	case "https", "http3":
		return 443
	default:
		return 53
	}
}

func validateCoreNTP(instance domain.CoreInstance) error {
	ntp := instance.NTP
	if ntp == (domain.CoreNTPOptions{}) {
		return nil
	}
	if !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
		return fmt.Errorf("NTP settings require a supported sing-box version")
	}
	if ntp.Server == "" || (net.ParseIP(ntp.Server) == nil && !validASCIIDNSName(ntp.Server)) {
		return fmt.Errorf("NTP server must be an IP address or hostname")
	}
	if ntp.Port < 0 || ntp.Port > 65535 || ntp.IntervalSeconds < 0 || ntp.IntervalSeconds > 86400 {
		return fmt.Errorf("NTP settings contain an invalid port or synchronization interval")
	}
	return nil
}

func validASCIIDNSName(host string) bool {
	if len(host) > 253 {
		return false
	}
	for _, label := range strings.Split(strings.TrimSuffix(host, "."), ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, c := range label {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '-') {
				return false
			}
		}
	}
	return true
}

func validateCABundle(bundle string) error {
	rest := bytes.TrimSpace([]byte(bundle))
	if len(rest) == 0 || len(rest) > 64*1024 {
		return fmt.Errorf("CA bundle must contain PEM certificates and be at most 64 KiB")
	}
	for len(rest) != 0 {
		const begin = "-----BEGIN CERTIFICATE-----"
		const end = "-----END CERTIFICATE-----"
		endIndex := bytes.Index(rest, []byte(end))
		if !bytes.HasPrefix(rest, []byte(begin)) || endIndex < len(begin) ||
			bytes.Contains(rest[len(begin):endIndex], []byte("-----BEGIN ")) {
			return fmt.Errorf("CA bundle must contain only PEM certificates")
		}
		endIndex += len(end)
		block, _ := pem.Decode(rest[:endIndex])
		if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
			return fmt.Errorf("CA bundle must contain only PEM certificates")
		}
		certificate, err := x509.ParseCertificate(block.Bytes)
		if err != nil || !certificate.IsCA || certificate.KeyUsage != 0 && certificate.KeyUsage&x509.KeyUsageCertSign == 0 {
			return fmt.Errorf("CA bundle contains an invalid CA certificate")
		}
		rest = bytes.TrimSpace(rest[endIndex:])
	}
	return nil
}

func listenerECHKeyBytes(value string) ([]byte, error) {
	key := bytes.TrimSpace([]byte(value))
	block, rest := pem.Decode(key)
	if len(key) > 16*1024 || block == nil || block.Type != "ECH KEYS" || len(block.Headers) != 0 ||
		len(block.Bytes) == 0 || len(bytes.TrimSpace(rest)) != 0 ||
		!bytes.HasPrefix(key, []byte("-----BEGIN ECH KEYS-----")) || bytes.Count(key, []byte("-----BEGIN ")) != 1 {
		return nil, fmt.Errorf("listener ECH requires one ECH KEYS PEM block up to 16 KiB")
	}
	// Each record contains a length-prefixed private key and ECHConfig.
	remaining := block.Bytes
	for len(remaining) != 0 {
		for range 2 {
			if len(remaining) < 2 {
				return nil, fmt.Errorf("listener ECH key has a truncated record")
			}
			length := int(binary.BigEndian.Uint16(remaining))
			if length == 0 || length > len(remaining)-2 {
				return nil, fmt.Errorf("listener ECH key has an invalid record length")
			}
			remaining = remaining[2+length:]
		}
	}
	return block.Bytes, nil
}

// ValidateListenerNetworkOptions checks that the target implements each socket option.
func ValidateListenerNetworkOptions(endpoint domain.ManagedEndpoint, instance domain.CoreInstance) error {
	return validateEndpointNetworkOptions(endpoint, instance, false)
}

func listenerSniffProtocols(endpoint domain.ManagedEndpoint) []string {
	if len(endpoint.SniffProtocols) != 0 {
		return endpoint.SniffProtocols
	}
	return []string{"http", "tls", "quic"}
}

func matchUsesApplicationProtocol(m domain.MatchExpression, proto string) bool {
	if m.Op == "application-protocol" && m.Value == proto {
		return true
	}
	for _, child := range m.Children {
		if matchUsesApplicationProtocol(child, proto) {
			return true
		}
	}
	return false
}

func singboxListenerSniffProtocols(p domain.ServerProgram) []string {
	if len(p.Listener.SniffProtocols) != 0 {
		return p.Listener.SniffProtocols
	}
	for _, r := range p.Rules {
		if matchUsesApplicationProtocol(r.Match, "bittorrent") {
			return []string{"http", "tls", "quic", "bittorrent"}
		}
	}
	return []string{"http", "tls", "quic"}
}

func validateEndpointNetworkOptions(endpoint domain.ManagedEndpoint, instance domain.CoreInstance, outbound bool) error {
	if name := endpoint.ListenInterface; name != "" {
		if !IsSingBoxServerAdapter(instance.AdapterID) || endpoint.ShadowTLS != nil {
			return fmt.Errorf("listener interface binding requires a directly bound sing-box listener")
		}
		ip, err := netip.ParseAddr(endpoint.Connection.Host)
		if err != nil || ip.Zone() != "" || ip.Is4In6() || ip.IsLoopback() || ip.IsMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("listener interface binding requires a non-loopback unicast listening IP")
		}
		if !validNetworkInterfaceName(name) {
			return fmt.Errorf("invalid listener interface name")
		}
	}
	if endpoint.ShadowTLS != nil && !IsSingBoxServerVersion(instance.AdapterID, instance.Version) {
		return fmt.Errorf("ShadowTLS listener requires a supported managed sing-box version")
	}
	if endpoint.Connection.UDPOverTCPVersion != 0 {
		return fmt.Errorf("UDP-over-TCP is an outbound connection option")
	}
	if endpoint.Connection.Multiplex != nil {
		return fmt.Errorf("listener multiplex must be configured on the listener")
	}
	if mux := endpoint.Multiplex; mux != nil {
		c := endpoint.Connection
		if !IsSingBoxServerAdapter(instance.AdapterID) || !has([]string{"vless", "vmess", "trojan", "shadowsocks"}, c.Protocol) {
			return fmt.Errorf("listener multiplex requires sing-box VLESS, VMess, Trojan or Shadowsocks")
		}
		if brutal := mux.Brutal; brutal != nil {
			if c.Transport != nil && c.Transport.Type != "tcp" {
				return fmt.Errorf("listener TCP Brutal requires a TCP transport")
			}
			if !brutal.ValidBandwidth() {
				return fmt.Errorf("TCP Brutal bandwidth must be between 1 and 1000000 Mbps per direction")
			}
		}
	}
	if endpoint.IPv6Only {
		ip := net.ParseIP(endpoint.Connection.Host)
		if !IsXrayServerAdapter(instance.AdapterID) || ip == nil || ip.To4() != nil {
			return fmt.Errorf("IPv6-only binding requires an Xray listener with an IPv6 address")
		}
	}
	if err := validateInboundTransportOptions(endpoint, instance); err != nil {
		return err
	}
	if err := validateEndpointSingBoxTLSAdvanced(endpoint, instance); err != nil {
		return err
	}
	if h := endpoint.Hysteria2; h != nil && (h.BrutalDebug || h.Masquerade != nil || h.Realm != nil) && !IsSingBoxServerAdapter(instance.AdapterID) {
		return fmt.Errorf("Hysteria2 debug, masquerade and realm options require sing-box")
	}
	if err := validateListenerFallbacks(endpoint, instance); err != nil {
		return err
	}
	if endpoint.TLSHandshakeTimeoutSeconds != 0 || endpoint.TLSSessionResumption || endpoint.TLSRejectUnknownSNI || endpoint.TLSMinVersion != "" || endpoint.TLSMaxVersion != "" || len(endpoint.TLSCipherSuites) != 0 || len(endpoint.TLSCurves) != 0 || endpoint.TLSClientCAPEM != "" || (endpoint.TLSClientAuth != "" && len(endpoint.TLSClientPublicKeySHA256) == 0) || endpoint.TLSECHKeyPEM != "" {
		c := endpoint.Connection
		if (!IsXrayServerAdapter(instance.AdapterID) && !IsSingBoxServerAdapter(instance.AdapterID)) ||
			c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || c.Protocol == "tuic" || c.Protocol == "hysteria" || c.Protocol == "hysteria2" ||
			c.Transport != nil && (c.Transport.Type == "quic" || c.Transport.Type == "mkcp") ||
			IsXrayServerAdapter(instance.AdapterID) && !has([]string{"http", "vless", "trojan", "vmess"}, c.Protocol) {
			return fmt.Errorf("LISTENER_TLS_OPTIONS_UNSUPPORTED: use ordinary TLS on an Xray or sing-box TCP listener")
		}
		if timeout := endpoint.TLSHandshakeTimeoutSeconds; timeout != 0 {
			if !IsSingBoxServerAdapter(instance.AdapterID) {
				return fmt.Errorf("listener TLS handshake timeout requires managed sing-box")
			}
			if timeout < 1 || timeout > 120 {
				return fmt.Errorf("listener TLS handshake timeout must be between 1 and 120 seconds")
			}
		}
		if endpoint.TLSSessionResumption && !IsXrayServerAdapter(instance.AdapterID) {
			return fmt.Errorf("TLS session resumption configuration requires Xray")
		}
		if endpoint.TLSRejectUnknownSNI && !IsXrayServerAdapter(instance.AdapterID) {
			return fmt.Errorf("rejecting unknown TLS server names requires Xray")
		}
		if endpoint.TLSClientCAPEM != "" || endpoint.TLSClientAuth != "" {
			switch endpoint.TLSClientAuth {
			case "", domain.TLSClientAuthRequired, domain.TLSClientAuthOptional:
			default:
				return fmt.Errorf("unsupported listener client certificate authentication mode")
			}
			if !IsSingBoxServerAdapter(instance.AdapterID) {
				return fmt.Errorf("listener client certificate authentication requires sing-box")
			}
			if err := validateCABundle(endpoint.TLSClientCAPEM); err != nil {
				return err
			}
		}
		if endpoint.TLSECHKeyPEM != "" {
			if endpoint.TLSMaxVersion != "" && endpoint.TLSMaxVersion != "1.3" {
				return fmt.Errorf("listener ECH requires a TLS version range that includes TLS 1.3")
			}
			if _, err := listenerECHKeyBytes(endpoint.TLSECHKeyPEM); err != nil {
				return err
			}
		}
		min, max, valid := tlsVersionRange(endpoint.TLSMinVersion, endpoint.TLSMaxVersion)
		if !valid {
			return fmt.Errorf("invalid listener TLS version range")
		}
		if len(endpoint.TLSCurves) != 0 {
			classical := []string{"P256", "P384", "P521", "X25519"}
			hybrid := []string{"X25519MLKEM768"}
			if IsXrayServerAdapter(instance.AdapterID) {
				hybrid = append(hybrid, "SecP256r1MLKEM768", "SecP384r1MLKEM1024")
			}
			seen := map[string]bool{}
			classicalSelected := false
			for _, curve := range endpoint.TLSCurves {
				isClassical := slices.Contains(classical, curve)
				if seen[curve] || !isClassical && !slices.Contains(hybrid, curve) {
					return fmt.Errorf("unsupported or duplicate listener TLS curve %q", curve)
				}
				seen[curve] = true
				classicalSelected = classicalSelected || isClassical
			}
			if !classicalSelected && max >= 0 && endpoint.TLSMaxVersion != "1.3" {
				return fmt.Errorf("selected listener TLS curves require TLS 1.3")
			}
		}
		if len(endpoint.TLSCipherSuites) != 0 {
			minimum, maximum := tls.VersionTLS12, tls.VersionTLS13
			if min >= 0 {
				minimum = tls.VersionTLS10 + min
			}
			if max >= 0 {
				maximum = tls.VersionTLS10 + max
			}
			supported := map[string]bool{}
			suites := tls.CipherSuites()
			if IsXrayServerAdapter(instance.AdapterID) {
				suites = append(suites, tls.InsecureCipherSuites()...)
			}
			for _, suite := range suites {
				supported[suite.Name] = slices.ContainsFunc(suite.SupportedVersions, func(version uint16) bool {
					return int(version) >= minimum && int(version) <= maximum && version < tls.VersionTLS13
				})
			}
			seen := map[string]bool{}
			for _, name := range endpoint.TLSCipherSuites {
				if !supported[name] || seen[name] {
					return fmt.Errorf("listener TLS cipher suite %q is unsupported by the core or version range, or is duplicated", name)
				}
				seen[name] = true
			}
		}
	}
	if err := validateListenerFallbacks(endpoint, instance); err != nil {
		return err
	}
	if len(endpoint.SniffProtocols) != 0 {
		if !endpoint.Sniff {
			return fmt.Errorf("listener sniff protocols require an active sniffing listener")
		}
		if len(endpoint.SniffProtocols) > 3 {
			return fmt.Errorf("too many listener sniff protocols")
		}
		seen := make(map[string]bool, len(endpoint.SniffProtocols))
		for _, protocol := range endpoint.SniffProtocols {
			if !has([]string{"http", "tls", "quic"}, protocol) || seen[protocol] {
				return fmt.Errorf("listener sniff protocols must be unique HTTP, TLS or QUIC values")
			}
			seen[protocol] = true
		}
	}
	if endpoint.Sniff && !IsXrayServerAdapter(instance.AdapterID) && !IsSingBoxServerAdapter(instance.AdapterID) {
		return fmt.Errorf("LISTENER_SNIFF_UNSUPPORTED: select Xray or sing-box")
	}
	if endpoint.Connection.Transport != nil && endpoint.Connection.Transport.Type == "mkcp" {
		if instance.AdapterID != ServerAdapterManagedXray || instance.Version != ManagedXrayVersion {
			return fmt.Errorf("MKCP_TRANSPORT_TARGET_UNSUPPORTED: select managed Xray %s", ManagedXrayVersion)
		}
		if endpoint.TCP != nil || endpoint.UDP != nil {
			return fmt.Errorf("MKCP_TRANSPORT_SOCKET_OPTIONS_UNSUPPORTED")
		}
	}
	if endpoint.Connection.Transport != nil && endpoint.Connection.Transport.Type == "quic" &&
		(endpoint.TCP != nil || endpoint.UDP != nil) {
		return fmt.Errorf("QUIC_TRANSPORT_SOCKET_OPTIONS_UNSUPPORTED")
	}
	if udp := endpoint.UDP; udp != nil {
		protocol := endpoint.Connection.Protocol
		if !IsSingBoxServerAdapter(instance.AdapterID) || !has([]string{"socks", "shadowsocks", "hysteria", "hysteria2", "tuic"}, protocol) {
			return fmt.Errorf("UDP socket options require a supported sing-box UDP listener")
		}
		if protocol == "socks" && udp.Fragment != nil {
			return fmt.Errorf("UDP fragmentation is not configurable on sing-box SOCKS listeners")
		}
		if udp.TimeoutSeconds < 0 || udp.TimeoutSeconds > 2147483647 {
			return fmt.Errorf("UDP timeout seconds must fit in a non-negative signed 32-bit integer")
		}
	}
	options := endpoint.TCP
	if options == nil {
		return nil
	}
	if !IsXrayServerAdapter(instance.AdapterID) && !IsSingBoxServerAdapter(instance.AdapterID) {
		return fmt.Errorf("TCP socket options require an Xray or sing-box core")
	}
	if endpoint.Connection.Protocol == "hysteria" || endpoint.Connection.Protocol == "hysteria2" || endpoint.Connection.Protocol == "tuic" ||
		endpoint.Connection.Transport != nil && endpoint.Connection.Transport.Type == "quic" {
		return fmt.Errorf("TCP socket options are unavailable for QUIC listeners")
	}
	if options.Congestion != "" || options.MaxSegmentSize != 0 || options.WindowClamp != 0 || options.UserTimeoutMillis != 0 {
		if !IsXrayServerAdapter(instance.AdapterID) {
			return fmt.Errorf("advanced TCP options require Xray")
		}
		if options.Congestion != "" && (len(options.Congestion) > 15 || strings.IndexFunc(options.Congestion, func(c rune) bool {
			return !(c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '_' || c == '-')
		}) >= 0) {
			return fmt.Errorf("invalid TCP congestion algorithm name")
		}
		if options.MaxSegmentSize != 0 && (options.MaxSegmentSize < 88 || options.MaxSegmentSize > 32767) {
			return fmt.Errorf("TCP MSS must be between 88 and 32767 bytes")
		}
		if options.WindowClamp != 0 && !outbound &&
			(instance.AdapterID != ServerAdapterManagedXray || instance.Version != ManagedXrayVersion) {
			return fmt.Errorf("listener TCP window clamp requires managed Xray %s", ManagedXrayVersion)
		}
		if options.WindowClamp < 0 || options.WindowClamp > 2147483647 {
			return fmt.Errorf("TCP window clamp must fit in a non-negative signed 32-bit integer")
		}
		if options.UserTimeoutMillis < 0 || options.UserTimeoutMillis > 2147483647 {
			return fmt.Errorf("TCP user timeout must fit in a non-negative signed 32-bit integer")
		}
	}
	if options.DisableKeepAlive {
		if options.KeepAliveIdleSeconds != 0 || options.KeepAliveIntervalSeconds != 0 {
			return fmt.Errorf("TCP keepalive timers require keepalive to be enabled")
		}
	}
	if options.KeepAliveIdleSeconds < 0 || options.KeepAliveIdleSeconds > 2147483647 ||
		options.KeepAliveIntervalSeconds < 0 || options.KeepAliveIntervalSeconds > 2147483647 {
		return fmt.Errorf("TCP keepalive seconds must fit in a non-negative signed 32-bit integer")
	}
	return nil
}

func ValidateEndpointReality(endpoint domain.ManagedEndpoint, instance domain.CoreInstance) error {
	if endpoint.Reality == nil {
		return nil
	}
	if !IsXrayServerAdapter(instance.AdapterID) && !IsSingBoxServerAdapter(instance.AdapterID) {
		return fmt.Errorf("this core does not support REALITY listeners")
	}
	if endpoint.Connection.TLS == nil || !endpoint.Connection.TLS.Enabled || endpoint.Connection.TLS.Reality == nil {
		return fmt.Errorf("REALITY server options require REALITY connection security")
	}
	target := domain.Connection{Protocol: "socks", Host: endpoint.Reality.HandshakeServer, Port: endpoint.Reality.HandshakePort}
	if err := domain.ValidateConnection(target); err != nil {
		return fmt.Errorf("invalid REALITY handshake target: %w", err)
	}
	if IsSingBoxServerAdapter(instance.AdapterID) && len(endpoint.Reality.ServerNames) != 1 {
		return fmt.Errorf("sing-box requires one REALITY server name")
	}
	if IsXrayServerAdapter(instance.AdapterID) {
		if err := validateXraySecurity(endpoint.Connection, true); err != nil {
			return err
		}
	}
	return validateServerTLS(domain.ServerProgram{Listener: endpoint, TLS: &domain.ServerTLSOptions{Reality: endpoint.Reality}})
}

func validateInboundTransportOptions(endpoint domain.ManagedEndpoint, instance domain.CoreInstance) error {
	t := endpoint.Connection.Transport
	if t == nil {
		return nil
	}
	if t.GRPCKeepalive != nil {
		return fmt.Errorf("GRPC_KEEPALIVE_OUTBOUND_ONLY")
	}
	if t.HTTPIdleTimeoutSeconds != 0 || t.HTTPPingTimeoutSeconds != 0 {
		return fmt.Errorf("HTTP_TRANSPORT_TIMEOUT_TARGET_UNSUPPORTED: listener timeouts are outbound-only on managed cores")
	}
	return nil
}

func validateEndpointSingBoxTLSAdvanced(endpoint domain.ManagedEndpoint, instance domain.CoreInstance) error {
	c := endpoint.Connection
	if c.TLS != nil && c.TLS.HasSingBoxAdvancedOptions() {
		return fmt.Errorf("outbound TLS tuning options belong on client connections or connectors, not listeners")
	}
	if endpoint.TLSKernelTX || endpoint.TLSKernelRX || len(endpoint.TLSClientPublicKeySHA256) > 0 || endpoint.HasTLSCertificateProvider() {
		if !IsSingBoxServerAdapter(instance.AdapterID) {
			return fmt.Errorf("LISTENER_TLS_OPTIONS_UNSUPPORTED: listener kTLS, public key pinning and certificate providers require sing-box")
		}
		if c.TLS == nil || !c.TLS.Enabled {
			return fmt.Errorf("LISTENER_TLS_OPTIONS_UNSUPPORTED: listener TLS options require enabled TLS")
		}
		if endpoint.TLSKernelTX || endpoint.TLSKernelRX {
			if c.Protocol == "hysteria" || c.Protocol == "hysteria2" || c.Protocol == "tuic" ||
				(c.Transport != nil && (c.Transport.Type == "quic" || c.Transport.Type == "mkcp" || c.Transport.Type == "xhttp")) {
				return fmt.Errorf("LISTENER_TLS_OPTIONS_UNSUPPORTED: kernel TLS requires a TCP-based listener")
			}
		}
		if (len(endpoint.TLSClientPublicKeySHA256) > 0 || endpoint.HasTLSCertificateProvider()) && (c.TLS.Reality != nil || endpoint.Reality != nil) {
			return fmt.Errorf("LISTENER_TLS_OPTIONS_UNSUPPORTED: client public key pins and certificate providers cannot be combined with REALITY")
		}
		if len(endpoint.TLSClientPublicKeySHA256) > 0 && endpoint.TLSClientCAPEM != "" {
			return fmt.Errorf("listener client certificate CA PEM and public key SHA-256 pins are mutually exclusive")
		}
		if len(endpoint.TLSClientPublicKeySHA256) > 0 {
			switch endpoint.TLSClientAuth {
			case "", domain.TLSClientAuthOptional, domain.TLSClientAuthRequired:
			default:
				return fmt.Errorf("unsupported listener client certificate authentication mode")
			}
		}
	}
	return nil
}

func validateListenerFallbacks(endpoint domain.ManagedEndpoint, instance domain.CoreInstance) error {
	if endpoint.FallbackPort == 0 && endpoint.FallbackHost == "" && endpoint.FallbackListenerID == "" && len(endpoint.Fallbacks) == 0 {
		return nil
	}
	c := endpoint.Connection
	if !IsSingBoxServerAdapter(instance.AdapterID) || c.Protocol != "trojan" {
		return fmt.Errorf("LISTENER_FALLBACK_UNSUPPORTED: managed fallback requires a managed sing-box Trojan listener")
	}
	if endpoint.FallbackListenerID != "" && (endpoint.FallbackHost != "" || endpoint.FallbackPort != 0) {
		return fmt.Errorf("choose either a fallback listener or a manual fallback address")
	}
	hasDefault := endpoint.FallbackListenerID != "" || endpoint.FallbackHost != "" || endpoint.FallbackPort != 0
	if !hasDefault && len(endpoint.Fallbacks) == 0 {
		return fmt.Errorf("fallback requires a default fallback destination or ALPN fallback rules")
	}
	if hasDefault && endpoint.FallbackListenerID == "" &&
		(endpoint.FallbackHost == "" || isFallbackUnixAddress(endpoint.FallbackHost) || !validFallbackDestination(endpoint.FallbackHost, endpoint.FallbackPort, endpoint)) {
		return fmt.Errorf("fallback requires a valid default fallback TCP destination distinct from the listener")
	}
	if len(endpoint.Fallbacks) > 32 {
		return fmt.Errorf("too many listener fallback rules")
	}
	if len(endpoint.Fallbacks) > 0 && (c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || endpoint.Reality != nil) {
		return fmt.Errorf("sing-box ALPN fallback rules require ordinary TLS to be enabled")
	}
	seenALPN := map[string]bool{}
	for i, rule := range endpoint.Fallbacks {
		if rule.ServerName != "" || rule.Path != "" {
			return fmt.Errorf("fallbacks[%d]: sing-box Trojan fallback supports ALPN rules with TCP destinations only", i)
		}
		if rule.ALPN == "" || seenALPN[rule.ALPN] || !has(c.TLS.ALPN, rule.ALPN) {
			return fmt.Errorf("fallbacks[%d]: ALPN must be unique and enabled on the listener", i)
		}
		seenALPN[rule.ALPN] = true
		if rule.TargetListenerID != "" && (rule.Host != "" || rule.Port != 0) {
			return fmt.Errorf("fallbacks[%d]: choose either a target listener or a manual fallback address", i)
		}
		if rule.TargetListenerID == "" && (rule.Host == "" || isFallbackUnixAddress(rule.Host) || !validFallbackDestination(rule.Host, rule.Port, endpoint)) {
			return fmt.Errorf("fallbacks[%d]: invalid fallback TCP destination", i)
		}
	}
	return nil
}

func validateServerTLS(p domain.ServerProgram) error {
	c := p.Listener.Connection
	if p.Listener.HasTLSCertificateProvider() {
		if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || p.Listener.Reality != nil {
			return fmt.Errorf("TLS certificate provider requires ordinary listener TLS")
		}
		if p.TLS != nil {
			return fmt.Errorf("TLS certificate provider and static certificate or REALITY material are mutually exclusive")
		}
		return nil
	}
	if c.TLS == nil || !c.TLS.Enabled {
		if p.TLS != nil {
			return fmt.Errorf("server key material supplied without TLS listener")
		}
		return nil
	}
	if p.TLS == nil {
		return fmt.Errorf("TLS listener needs server certificate or REALITY material")
	}
	if p.TLS.Reality == nil {
		if (p.TLS.CertificatePEM == "") != (p.TLS.PrivateKeyPEM == "") {
			return fmt.Errorf("certificate and private key PEM must be supplied together")
		}
		if p.TLS.CertificatePath == p.TLS.KeyPath || p.TLS.CertificatePath == "config.json" || p.TLS.KeyPath == "config.json" || p.TLS.CertificatePath == "entry-policy.json" || p.TLS.KeyPath == "entry-policy.json" {
			return fmt.Errorf("TLS material paths collide with each other or reserved runtime files")
		}
		if p.TLS.CertificatePEM != "" {
			if len(p.TLS.CertificatePEM) > 1<<20 || len(p.TLS.PrivateKeyPEM) > 1<<20 {
				return fmt.Errorf("TLS material too large")
			}
			if _, err := tls.X509KeyPair([]byte(p.TLS.CertificatePEM), []byte(p.TLS.PrivateKeyPEM)); err != nil {
				return fmt.Errorf("TLS certificate and private key do not form a valid matching pair")
			}
		}

		if c.TLS.Reality != nil {
			return fmt.Errorf("REALITY client parameters need REALITY server material")
		}
		for _, s := range []string{p.TLS.CertificatePath, p.TLS.KeyPath} {
			if s == "" || s == "." || s == ".." || path.IsAbs(s) || strings.Contains(s, "\\") || path.Clean(s) != s || strings.HasPrefix(s, "../") {
				return fmt.Errorf("TLS certificate/key paths must be safe relative paths")
			}
		}
		return nil
	}
	r := p.TLS.Reality
	if r.MaxTimeDifferenceMS < 0 || r.MaxTimeDifferenceMS > math.MaxInt64/int64(time.Millisecond) {
		return fmt.Errorf("invalid REALITY maximum time difference")
	}
	key, err := base64.RawURLEncoding.DecodeString(r.PrivateKey)
	if err != nil || len(key) != 32 {
		return fmt.Errorf("invalid REALITY server key")
	}
	if r.HandshakeServer == "" || r.HandshakePort < 1 || r.HandshakePort > 65535 || len(r.ShortIDs) == 0 || len(r.ServerNames) == 0 {
		return fmt.Errorf("explicit REALITY handshake, short IDs and names required")
	}
	for _, id := range r.ShortIDs {
		b, err := hex.DecodeString(id)
		if err != nil || len(b) > 8 {
			return fmt.Errorf("invalid REALITY short ID")
		}
	}
	if p.TLS.CertificatePath != "" || p.TLS.KeyPath != "" || p.TLS.CertificatePEM != "" || p.TLS.PrivateKeyPEM != "" {
		return fmt.Errorf("certificate and REALITY modes are mutually exclusive")
	}
	return validateRealityPair(c.TLS, r, key)
}

// The same listener also supplies client/subscription and transit parameters.
// Accept only parameters that authenticate against the declared server material.
func validateRealityPair(client *domain.TLSOptions, server *domain.ServerRealityOptions, privateKey []byte) error {
	if client.Reality == nil {
		return fmt.Errorf("REALITY server material needs matching client parameters")
	}
	key, err := ecdh.X25519().NewPrivateKey(privateKey)
	if err != nil {
		return fmt.Errorf("invalid REALITY server key")
	}
	publicKey, err := base64.RawURLEncoding.DecodeString(client.Reality.PublicKey)
	if err != nil || !bytes.Equal(publicKey, key.PublicKey().Bytes()) {
		return fmt.Errorf("REALITY client public key does not match server private key")
	}
	if !slices.Contains(server.ServerNames, client.ServerName) {
		return fmt.Errorf("REALITY client server name is not accepted by server")
	}
	// Both pinned cores decode short IDs into zero-padded eight-byte values.
	short, err := hex.DecodeString(client.Reality.ShortID)
	if err != nil || len(short) > 8 {
		return fmt.Errorf("invalid REALITY client short ID")
	}
	var advertised [8]byte
	copy(advertised[:], short)
	for _, value := range server.ShortIDs {
		decoded, err := hex.DecodeString(value)
		if err != nil || len(decoded) > 8 {
			continue
		}
		var accepted [8]byte
		copy(accepted[:], decoded)
		if advertised == accepted {
			return nil
		}
	}
	return fmt.Errorf("REALITY client short ID is not accepted by server")
}

// SupportsXraySS2022Principals reports whether managed Xray supports SS2022 principals.
func SupportsXraySS2022Principals(version string) bool {
	return version == ManagedXrayVersion
}

func xrayDNSStrategy(upstream domain.CoreDNSUpstream) string {
	switch upstream.AddressFamily {
	case "ipv4":
		return "UseIPv4"
	case "ipv6":
		return "UseIPv6"
	default:
		return "UseIP"
	}
}

func addXrayDNSUpstream(config map[string]any, upstream domain.CoreDNSUpstream, clientSubnet string, disableCache bool, refresh domain.CoreDNSCacheRefresh) {
	const queryTag = "rw:dns-upstream"
	address, port := xrayDNSAddress(upstream)
	dns := map[string]any{"tag": queryTag, "queryStrategy": xrayDNSStrategy(upstream), "servers": []any{map[string]any{"address": address, "port": port}}}
	if clientSubnet != "" {
		clientIP, _, _ := strings.Cut(clientSubnet, "/")
		dns["clientIp"] = clientIP
	}
	if disableCache {
		dns["disableCache"] = true
	}
	if refresh.Enabled {
		dns["serveStale"] = true
		if refresh.StaleSeconds != 0 {
			dns["serveExpiredTTL"] = refresh.StaleSeconds
		}
	}
	config["dns"] = dns
	config["outbounds"] = append(config["outbounds"].([]any), map[string]any{"tag": queryTag, "protocol": "freedom"})
	routing := config["routing"].(map[string]any)
	rule := map[string]any{"type": "field", "inboundTag": []string{queryTag}, "outboundTag": queryTag}
	routing["rules"] = append([]any{rule}, routing["rules"].([]any)...)
}

func xrayDNSAddress(upstream domain.CoreDNSUpstream) (string, int) {
	port := coreDNSUpstreamPort(upstream)
	address := upstream.Address
	switch upstream.Transport {
	case "tcp":
		address = "tcp://" + net.JoinHostPort(address, fmt.Sprint(port))
	case "quic":
		address = "quic+local://" + net.JoinHostPort(address, fmt.Sprint(port))
	case "https":
		path := upstream.Path
		if path == "" {
			path = "/dns-query"
		}
		address = "https+local://" + net.JoinHostPort(address, fmt.Sprint(port)) + path
	}
	return address, port
}

func coreDNSRouteMatcher(match, domainName string) (string, string) {
	switch match {
	case "domain":
		return "domain", "full:" + strings.TrimSuffix(strings.ToLower(domainName), ".")
	case "domain-suffix":
		return "domain_suffix", "domain:" + strings.TrimSuffix(strings.ToLower(domainName), ".")
	case "domain-keyword":
		return "domain_keyword", "keyword:" + strings.ToLower(domainName)
	case "domain-regex":
		return "domain_regex", domainName
	default:
		return "", ""
	}
}

func singBoxDNSRouteMatcher(match, domainName string) (string, string) {
	field, value := coreDNSRouteMatcher(match, domainName)
	if match == "domain-regex" {
		return field, value
	}
	return field, strings.TrimSuffix(strings.ToLower(domainName), ".")
}

func addXrayDNSRoutes(config map[string]any, routes []domain.CoreDNSRoute) {
	dns, _ := config["dns"].(map[string]any)
	if dns == nil {
		dns = map[string]any{"servers": []any{}}
		config["dns"] = dns
	}
	// Xray sends built-in DNS queries through routing. Give those requests a
	// stable inbound tag and direct outbound so multi-listener's unmatched
	// traffic guard cannot blackhole the resolver's own upstream queries.
	const dnsTag, outboundTag = "rw:dns-routes", "rw-dns-routes-out"
	if _, exists := dns["tag"]; !exists {
		dns["tag"] = dnsTag
		outbounds, _ := config["outbounds"].([]any)
		config["outbounds"] = append(outbounds, map[string]any{"tag": outboundTag, "protocol": "freedom"})
		routing, _ := config["routing"].(map[string]any)
		if routing == nil {
			routing = map[string]any{}
			config["routing"] = routing
		}
		rules, _ := routing["rules"].([]any)
		routing["rules"] = append([]any{map[string]any{"type": "field", "inboundTag": []string{dnsTag}, "outboundTag": outboundTag}}, rules...)
	}
	// A matching domain rule is an explicit resolver choice. Do not let a
	// failed or unexpected answer fall through to another resolver.
	dns["disableFallbackIfMatch"] = true
	servers, _ := dns["servers"].([]any)
	for _, route := range routes {
		address, port := xrayDNSAddress(route.Upstream)
		_, matcher := coreDNSRouteMatcher(route.Match, route.Domain)
		if route.Match == "domain-regex" {
			matcher = "regexp:" + route.Domain
		}
		servers = append(servers, map[string]any{"address": address, "port": port, "domains": []string{matcher}})
	}
	dns["servers"] = servers
}

func addSingBoxDNSRoutes(config map[string]any, routes []domain.CoreDNSRoute) {
	dns, _ := config["dns"].(map[string]any)
	if dns == nil {
		return
	}
	servers, _ := dns["servers"].([]any)
	rules, _ := dns["rules"].([]any)
	routeRules := make([]any, 0, len(routes))
	for i, route := range routes {
		transport := route.Upstream.Transport
		if transport == "" {
			transport = "udp"
		}
		tag := fmt.Sprintf("rw-dns-route-%d", i+1)
		server := map[string]any{"type": transport, "tag": tag, "server": route.Upstream.Address}
		if transport == "http3" {
			server["type"] = "h3"
		}
		if route.Upstream.Port != 0 {
			server["server_port"] = route.Upstream.Port
		}
		if has([]string{"tls", "https", "quic", "http3"}, transport) {
			serverName := route.Upstream.ServerName
			if serverName == "" {
				serverName = route.Upstream.Address
			}
			server["tls"] = map[string]any{"enabled": true, "server_name": strings.TrimSuffix(serverName, ".")}
		}
		if route.Upstream.Path != "" {
			server["path"] = route.Upstream.Path
		}
		servers = append(servers, server)
		field, value := singBoxDNSRouteMatcher(route.Match, route.Domain)
		routeRules = append(routeRules, map[string]any{field: []string{value}, "action": "route", "server": tag})
	}
	// Keep explicit local host mappings and FakeIP rules ahead of policy routes.
	combined := make([]any, 0, len(rules)+len(routeRules))
	combined = append(combined, routeRules...)
	combined = append(combined, rules...)
	dns["servers"], dns["rules"] = servers, combined
}

func xrayLogConfig(instance domain.CoreInstance) map[string]any {
	level := instance.LogLevel
	if level == "" {
		level = "warning"
	}
	config := map[string]any{"loglevel": level}
	if instance.DisableAccessLog {
		config["access"] = "none"
	}
	if instance.LogDNS {
		config["dnsLog"] = true
	}
	if instance.LogAddressMask != "" {
		config["maskAddress"] = instance.LogAddressMask
	}
	return config
}

func addXrayTCPOptions(sockopt map[string]any, options *domain.ListenerTCPOptions) {
	if options != nil {
		if options.Congestion != "" {
			sockopt["tcpcongestion"] = options.Congestion
		}
		if options.MaxSegmentSize != 0 {
			sockopt["tcpMaxSeg"] = options.MaxSegmentSize
		}
		if options.WindowClamp != 0 {
			sockopt["tcpWindowClamp"] = options.WindowClamp
		}
		if options.UserTimeoutMillis != 0 {
			sockopt["tcpUserTimeout"] = options.UserTimeoutMillis
		}
		if options.FastOpen != nil {
			sockopt["tcpFastOpen"] = *options.FastOpen
		}
		if options.DisableKeepAlive {
			sockopt["tcpKeepAliveIdle"] = -1
		} else if options.KeepAliveIdleSeconds != 0 {
			sockopt["tcpKeepAliveIdle"] = options.KeepAliveIdleSeconds
		}
		if options.KeepAliveIntervalSeconds != 0 {
			sockopt["tcpKeepAliveInterval"] = options.KeepAliveIntervalSeconds
		}
	}
}

func tlsVersionRange(minimum, maximum string) (int, int, bool) {
	versions := []string{"1.0", "1.1", "1.2", "1.3"}
	min, max := slices.Index(versions, minimum), slices.Index(versions, maximum)
	return min, max, (minimum == "" || min >= 0) && (maximum == "" || max >= 0) && (max < 0 || min <= max)
}

func validateServerConnectorDial(connector domain.ServerConnector, instance domain.CoreInstance) error {
	if connector.IPv4BindAddress != "" || connector.IPv6BindAddress != "" || connector.ProtectPath != "" || connector.DomainResolver != nil {
		if !IsSingBoxServerAdapter(instance.AdapterID) {
			return fmt.Errorf("connector address-family binding, socket protection, and DNS resolver options require managed sing-box")
		}
		if connector.Via != "" {
			return fmt.Errorf("connector address-family binding, socket protection, and DNS resolver options require a direct dial")
		}
		if connector.WireGuard != nil || connector.OpenVPN != nil || connector.Tailscale != nil || connector.OpenConnect != nil ||
			connector.Connection.Protocol == "wireguard" || connector.Connection.Protocol == "openvpn" ||
			connector.Connection.Protocol == "tailscale" || connector.Connection.Protocol == "openconnect" {
			return fmt.Errorf("connector address-family binding, socket protection, and DNS resolver options are unsupported by this endpoint type")
		}
	}
	for _, item := range []struct {
		label, value string
		ipv4         bool
	}{
		{"IPv4 bind address", connector.IPv4BindAddress, true}, {"IPv6 bind address", connector.IPv6BindAddress, false},
	} {
		if item.value == "" {
			continue
		}
		address, err := netip.ParseAddr(item.value)
		if err != nil || address.Zone() != "" || address.IsUnspecified() || address.IsMulticast() || address.Is4In6() || address.Is4() != item.ipv4 {
			return fmt.Errorf("connector %s requires an unscoped unicast address of the matching family", item.label)
		}
	}
	if connector.SourceAddress != "" {
		legacy, err := netip.ParseAddr(connector.SourceAddress)
		if err == nil && ((legacy.Is4() && connector.IPv4BindAddress != "") || (legacy.Is6() && connector.IPv6BindAddress != "")) {
			return fmt.Errorf("connector source address duplicates its address-family bind address")
		}
	}
	if connector.ProtectPath != "" && (len(connector.ProtectPath) > 4096 || strings.TrimSpace(connector.ProtectPath) != connector.ProtectPath || !path.IsAbs(connector.ProtectPath) || strings.ContainsAny(connector.ProtectPath, "\x00\r\n")) {
		return fmt.Errorf("connector protect socket path must be an absolute path without control characters")
	}
	if resolver := connector.DomainResolver; resolver != nil {
		if resolver.Server == "" {
			return fmt.Errorf("connector domain resolver requires a DNS server")
		}
		if resolver.Server != "rw-system-dns" {
			return fmt.Errorf("connector domain resolver must reference a configured DNS server")
		}
		if resolver.Timeout != "" && (!validDuration(resolver.Timeout) || resolver.Timeout == "0s") {
			return fmt.Errorf("connector domain resolver timeout must be a positive duration")
		}
		if resolver.Strategy != "" && !has([]string{"as_is", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only"}, resolver.Strategy) {
			return fmt.Errorf("connector domain resolver strategy is unsupported")
		}
		if resolver.ClientSubnet != "" {
			prefix, err := netip.ParsePrefix(resolver.ClientSubnet)
			if err != nil || prefix != prefix.Masked() {
				return fmt.Errorf("connector domain resolver client subnet must be a canonical CIDR")
			}
		}
	}
	if namespace := connector.NetworkNamespace; namespace != "" {
		if !IsSingBoxServerAdapter(instance.AdapterID) {
			return fmt.Errorf("connector network namespace requires managed sing-box")
		}
		if connector.Via != "" {
			return fmt.Errorf("connector network namespace requires a direct dial")
		}
		if len(namespace) > 256 || strings.TrimSpace(namespace) != namespace || strings.ContainsAny(namespace, "\x00\r\n") {
			return fmt.Errorf("connector network namespace name or path is invalid")
		}
		if connector.WireGuard != nil || connector.OpenVPN != nil || connector.Tailscale != nil || connector.OpenConnect != nil || connector.Connection.Protocol == "wireguard" || connector.Connection.Protocol == "openvpn" || connector.Connection.Protocol == "tailscale" || connector.Connection.Protocol == "openconnect" {
			return fmt.Errorf("connector network namespace is unsupported by this endpoint type")
		}
	}
	if connector.BindAddressNoPort || connector.ReuseAddress {
		if !IsSingBoxServerAdapter(instance.AdapterID) {
			return fmt.Errorf("connector local bind reuse options require managed sing-box")
		}
		if connector.Via != "" {
			return fmt.Errorf("connector local bind reuse options require a direct dial")
		}
		if connector.BindAddressNoPort && connector.SourceAddress == "" && connector.IPv4BindAddress == "" && connector.IPv6BindAddress == "" {
			return fmt.Errorf("bind address without port requires a source IP address")
		}
		if connector.WireGuard != nil || connector.OpenVPN != nil || connector.Tailscale != nil || connector.OpenConnect != nil ||
			connector.Connection.Protocol == "wireguard" || connector.Connection.Protocol == "openvpn" ||
			connector.Connection.Protocol == "tailscale" || connector.Connection.Protocol == "openconnect" {
			return fmt.Errorf("connector local bind reuse options are unsupported by this endpoint type")
		}
	}
	if connector.RoutingMark != 0 {
		if !IsSingBoxServerAdapter(instance.AdapterID) && !IsXrayServerAdapter(instance.AdapterID) {
			return fmt.Errorf("connector routing mark requires Xray or sing-box")
		}
		if connector.Via != "" {
			return fmt.Errorf("connector routing mark requires a direct dial")
		}
		if connector.WireGuard != nil || connector.OpenVPN != nil || connector.Tailscale != nil || connector.OpenConnect != nil {
			return fmt.Errorf("connector routing mark is not supported by this endpoint type; use its protocol-specific dial settings")
		}
	}
	timeout := connector.TLSHandshakeTimeoutSeconds
	if timeout < 0 || timeout > 120 {
		return fmt.Errorf("connector TLS handshake timeout must be between 1 and 120 seconds")
	}
	if timeout != 0 && !IsSingBoxServerAdapter(instance.AdapterID) {
		return fmt.Errorf("connector TLS handshake timeout requires managed sing-box")
	}
	if _, _, valid := tlsVersionRange(connector.TLSMinVersion, connector.TLSMaxVersion); !valid {
		return fmt.Errorf("invalid connector TLS version range")
	}
	if connector.TLSSessionResumption || connector.TLSCAPEM != "" || timeout != 0 ||
		connector.TLSMinVersion != "" || connector.TLSMaxVersion != "" {
		connection := connector.Connection
		if (!IsXrayServerAdapter(instance.AdapterID) && !IsSingBoxServerAdapter(instance.AdapterID)) ||
			(connector.TLSSessionResumption && !IsXrayServerAdapter(instance.AdapterID)) ||
			connection.TLS == nil || !connection.TLS.Enabled ||
			connection.TLS.Reality != nil || connection.TLS.Fingerprint != "" ||
			(connection.Transport != nil && connection.Transport.Type != "" && connection.Transport.Type != "tcp") ||
			!has([]string{"vless", "vmess", "trojan", "http"}, connection.Protocol) {
			return fmt.Errorf("connector TLS options require a supported managed core with ordinary TCP TLS and no fingerprint override")
		}
	}
	if connector.TLSCAPEM != "" {
		if err := validateCABundle(connector.TLSCAPEM); err != nil {
			return fmt.Errorf("upstream TLS: %w", err)
		}
	}
	if connector.UDPFragment != nil {
		c := connector.Connection
		if !IsSingBoxServerAdapter(instance.AdapterID) || connector.Via != "" || c.UDPOverTCPVersion != 0 ||
			(!has([]string{"shadowsocks", "hysteria", "hysteria2", "tuic"}, c.Protocol) && c.Protocol != "openconnect" && c.Protocol != "tailscale") {
			return fmt.Errorf("connector UDP fragmentation requires a direct sing-box UDP-capable endpoint")
		}
	}
	if timeout := connector.ConnectTimeoutSeconds; timeout != 0 {
		if !IsSingBoxServerAdapter(instance.AdapterID) || connector.Via != "" {
			return fmt.Errorf("connector connect timeout requires a direct managed sing-box dial")
		}
		if timeout < 0 || timeout > 2147483647 {
			return fmt.Errorf("connector connect timeout must be a positive signed 32-bit number of seconds")
		}
	}
	if connector.TCP == nil && connector.SourceAddress == "" && connector.IPv4BindAddress == "" && connector.IPv6BindAddress == "" && connector.BindInterface == "" {
		return nil
	}
	if connector.TCP != nil && connector.Connection.NaiveQUIC {
		return fmt.Errorf("TCP socket options are unavailable for Naive QUIC connectors")
	}
	if (connector.SourceAddress != "" || connector.IPv4BindAddress != "" || connector.IPv6BindAddress != "") && !IsXrayServerAdapter(instance.AdapterID) && !IsSingBoxServerAdapter(instance.AdapterID) {
		return fmt.Errorf("connector source address requires Xray or sing-box")
	}
	if connector.Via != "" {
		return fmt.Errorf("connector TCP options and source address or interface binding require a direct network dial")
	}
	if name := connector.BindInterface; name != "" {
		if !IsSingBoxServerAdapter(instance.AdapterID) {
			return fmt.Errorf("connector interface binding requires managed sing-box")
		}
		if target, err := netip.ParseAddr(connector.Connection.Host); err == nil {
			if target.Zone() != "" || target.Is4In6() || target.IsLoopback() || target.IsMulticast() || target.IsUnspecified() {
				return fmt.Errorf("connector interface binding requires a non-loopback unicast server IP")
			}
		} else if connector.Connection.Protocol != "openconnect" && connector.Connection.Protocol != "tailscale" {
			return fmt.Errorf("connector interface binding requires a non-loopback unicast server IP")
		}
		if !validNetworkInterfaceName(name) {
			return fmt.Errorf("invalid connector interface name")
		}
	}
	if connector.SourceAddress != "" {
		source, err := netip.ParseAddr(connector.SourceAddress)
		if err != nil || source.Zone() != "" || source.IsUnspecified() || source.IsMulticast() || source.Is4In6() {
			return fmt.Errorf("connector source address requires an unscoped unicast IP")
		}
		if target, err := netip.ParseAddr(connector.Connection.Host); err == nil && target.Unmap().Is4() != source.Is4() {
			return fmt.Errorf("connector source and server IP address families differ")
		}
	}
	if connector.SourceAddress != "" || connector.IPv4BindAddress != "" || connector.IPv6BindAddress != "" {
		for _, bindAddress := range []string{connector.SourceAddress, connector.IPv4BindAddress, connector.IPv6BindAddress} {
			if bindAddress == "" {
				continue
			}
			source, _ := netip.ParseAddr(bindAddress)
			if target, err := netip.ParseAddr(connector.Connection.Host); err == nil && target.Unmap().Is4() != source.Is4() {
				return fmt.Errorf("connector source and server IP address families differ")
			}
		}
	}
	return validateEndpointNetworkOptions(domain.ManagedEndpoint{Connection: connector.Connection, TCP: connector.TCP}, instance, true)
}

func validateEndpointNetworkStrategyDialConflict(strategy string, connector domain.ServerConnector) error {
	if strategy != "" && (connector.BindInterface != "" || connector.SourceAddress != "" || connector.TCP != nil && connector.TCP.FastOpen != nil) {
		return fmt.Errorf("network strategy conflicts with interface binding, source address, and TCP Fast Open")
	}
	return nil
}

func validNetworkInterfaceName(name string) bool {
	return len(name) <= 15 && name != "." && name != ".." && strings.IndexFunc(name, func(r rune) bool {
		return r == '/' || r == ':' || unicode.IsSpace(r) || unicode.IsControl(r)
	}) < 0
}

func renderXrayServer(p domain.ServerProgram) (any, error) {
	if !has((ManagedXrayServer{}).ServerCapability().Protocols, p.Listener.Connection.Protocol) {
		return nil, fmt.Errorf("SERVER_PROTOCOL_UNSUPPORTED: Xray listener")
	}
	if err := validateXraySecurity(p.Listener.Connection, true); err != nil {
		return nil, err
	}
	if err := domain.ValidateListenerTransport(p.Listener.Connection); err != nil {
		return nil, err
	}
	if err := validateInboundTransportOptions(p.Listener, p.Instance); err != nil {
		return nil, err
	}
	if err := validateEndpointSingBoxTLSAdvanced(p.Listener, p.Instance); err != nil {
		return nil, err
	}
	c := p.Listener.Connection
	inbound := map[string]any{"tag": p.Listener.ID, "listen": c.Host, "port": c.Port, "protocol": c.Protocol}
	switch c.Protocol {
	case "http", "socks":
		accounts := []any{map[string]any{"user": c.Username, "pass": c.Password}}
		if p.Listener.Authentication == "principals" || len(p.Principals) > 0 {
			accounts = make([]any, 0, len(p.Principals))
			for _, principal := range p.Principals {
				accounts = append(accounts, map[string]any{"user": principal.Credential.Username, "pass": principal.Credential.Password})
			}
		}
		settings := map[string]any{"accounts": accounts}
		if c.Protocol == "socks" {
			settings["auth"] = "password"
			settings["udp"] = false
		}
		inbound["settings"] = settings
	case "shadowsocks":
		settings := map[string]any{"method": c.Method, "password": c.Password, "network": "tcp"}
		if len(p.Principals) > 0 {
			settings["clients"] = nativePrincipalUsers(p, true)
		}
		inbound["settings"] = settings
	case "vless", "trojan", "vmess":
		user := map[string]any{"id": c.UUID}
		if c.Protocol == "trojan" {
			user = map[string]any{"password": c.Password}
		}
		if c.Flow != "" {
			user["flow"] = c.Flow
		}
		users := []any{user}
		if len(p.Principals) > 0 || p.Listener.Authentication == "principals" {
			users = nativePrincipalUsers(p, true)
		}
		inbound["settings"] = map[string]any{"clients": users}
		if c.Protocol == "vless" {
			inbound["settings"].(map[string]any)["decryption"] = "none"
		}
	}
	if c.Protocol == "http" || c.Protocol == "vless" || c.Protocol == "trojan" || c.Protocol == "vmess" {
		stream := xrayStream(c)
		if c.TLS != nil && c.TLS.Enabled {
			if p.TLS != nil && p.TLS.Reality != nil {
				r := p.TLS.Reality
				stream["security"] = "reality"
				settings := map[string]any{"target": net.JoinHostPort(r.HandshakeServer, fmt.Sprint(r.HandshakePort)), "serverNames": r.ServerNames, "privateKey": r.PrivateKey, "shortIds": r.ShortIDs}
				if r.MaxTimeDifferenceMS != 0 {
					settings["maxTimeDiff"] = r.MaxTimeDifferenceMS
				}
				stream["realitySettings"] = settings
				delete(stream, "tlsSettings")
			} else {
				stream["security"] = "tls"
				settings := map[string]any{"certificates": []any{map[string]any{"certificateFile": p.TLS.CertificatePath, "keyFile": p.TLS.KeyPath}}}
				if p.Listener.TLSSessionResumption {
					settings["enableSessionResumption"] = true
				}
				if p.Listener.TLSRejectUnknownSNI {
					settings["rejectUnknownSni"] = true
				}
				if p.Listener.TLSMinVersion != "" {
					settings["minVersion"] = p.Listener.TLSMinVersion
				}
				if p.Listener.TLSMaxVersion != "" {
					settings["maxVersion"] = p.Listener.TLSMaxVersion
				}
				if len(p.Listener.TLSCipherSuites) != 0 {
					settings["cipherSuites"] = strings.Join(p.Listener.TLSCipherSuites, ":")
				}
				if len(p.Listener.TLSCurves) != 0 {
					curves := slices.Clone(p.Listener.TLSCurves)
					for i, curve := range curves {
						if strings.HasPrefix(curve, "P") {
							curves[i] = "Curve" + curve
						}
					}
					settings["curvePreferences"] = curves
				}
				if p.Listener.TLSECHKeyPEM != "" {
					key, err := listenerECHKeyBytes(p.Listener.TLSECHKeyPEM)
					if err != nil {
						return nil, err
					}
					settings["echServerKeys"] = base64.StdEncoding.EncodeToString(key)
				}
				stream["tlsSettings"] = settings
				if len(c.TLS.ALPN) > 0 {
					stream["tlsSettings"].(map[string]any)["alpn"] = c.TLS.ALPN
				}
				delete(stream, "realitySettings")
			}
		}
		inbound["streamSettings"] = stream
	}
	if p.Listener.TCP != nil || p.Listener.IPv6Only {
		sockopt := map[string]any{}
		if p.Listener.IPv6Only {
			sockopt["V6Only"] = true
		}
		addXrayTCPOptions(sockopt, p.Listener.TCP)
		if len(sockopt) != 0 {
			stream, ok := inbound["streamSettings"].(map[string]any)
			if !ok {
				stream = xrayStream(c)
				inbound["streamSettings"] = stream
			}
			stream["sockopt"] = sockopt
		}
	}
	outs := []any{}
	names := connectorNames(p)
	for _, connector := range p.Connectors {
		if connector.WireGuard != nil {
			if err := validateWireGuardConnector(connector, p.Instance); err != nil {
				return nil, err
			}
			outs = append(outs, wireGuardXray(connector))
			continue
		}
		e := connector.Connection
		if err := validateOutboundTarget(e, "xray"); err != nil {
			return nil, err
		}
		out := xrayConnection(e, connector.ID)
		if err := validateServerConnectorDial(connector, p.Instance); err != nil {
			return nil, fmt.Errorf("connector %s: %w", connector.ID, err)
		}
		if connector.SourceAddress != "" {
			out["sendThrough"] = connector.SourceAddress
		}
		if connector.TLSSessionResumption || connector.TLSCAPEM != "" || connector.TLSMinVersion != "" || connector.TLSMaxVersion != "" {
			settings := out["streamSettings"].(map[string]any)["tlsSettings"].(map[string]any)
			if connector.TLSSessionResumption {
				settings["enableSessionResumption"] = true
			}
			if connector.TLSMinVersion != "" {
				settings["minVersion"] = connector.TLSMinVersion
			}
			if connector.TLSMaxVersion != "" {
				settings["maxVersion"] = connector.TLSMaxVersion
			}
			if connector.TLSCAPEM != "" {
				settings["disableSystemRoot"] = true
				settings["certificates"] = []map[string]any{{
					"usage": "verify", "certificate": strings.Split(strings.TrimSpace(connector.TLSCAPEM), "\n"),
				}}
			}
			// Xray defaults to uTLS when fingerprint is empty. Its native TLS
			// selector keeps normal certificate verification and the session cache.
			settings["fingerprint"] = "unsafe"
		}
		sockopt := map[string]any{}
		addXrayTCPOptions(sockopt, connector.TCP)
		if connector.RoutingMark != 0 {
			sockopt["mark"] = int64(connector.RoutingMark)
		}
		if connector.Via != "" {
			sockopt["dialerProxy"] = connector.Via
		}
		if len(sockopt) != 0 {
			stream, ok := out["streamSettings"].(map[string]any)
			if !ok {
				stream = map[string]any{}
				out["streamSettings"] = stream
			}
			stream["sockopt"] = sockopt
		}
		outs = append(outs, out)
	}
	directSettings := map[string]any{}
	if p.XrayFreedom != nil && p.XrayFreedom.ProxyProtocol != 0 {
		directSettings["proxyProtocol"] = p.XrayFreedom.ProxyProtocol
	}
	if IsXrayServerAdapter(p.Instance.AdapterID) && (p.XrayFreedom == nil || p.XrayFreedom.DomainStrategy == "") && (p.Instance.DNSUpstream.Address != "" || len(p.Instance.DNSHosts) > 0) {
		directSettings["domainStrategy"] = xrayDNSStrategy(p.Instance.DNSUpstream)
	}
	directOutbound := map[string]any{"tag": "rw-direct", "protocol": "freedom", "settings": directSettings}
	directSockopt := map[string]any{}
	if p.XrayFreedom != nil && p.XrayFreedom.DomainStrategy != "" {
		directSockopt["domainStrategy"] = p.XrayFreedom.DomainStrategy
	}
	if p.DirectOutbound != nil {
		if p.DirectOutbound.SourceAddress != "" {
			directOutbound["sendThrough"] = p.DirectOutbound.SourceAddress
		}
		if p.DirectOutbound.BindInterface != "" {
			directSockopt["interface"] = p.DirectOutbound.BindInterface
		}
		if p.DirectOutbound.RoutingMark != 0 {
			directSockopt["mark"] = int64(p.DirectOutbound.RoutingMark)
		}
	}
	if len(directSockopt) > 0 {
		directOutbound["streamSettings"] = map[string]any{"sockopt": directSockopt}
	}
	outs = append(outs, directOutbound, map[string]any{"tag": "rw-reject", "protocol": "blackhole", "settings": map[string]any{}})
	if len(p.Resources) > 0 {
		return nil, fmt.Errorf("XRAY_RULE_RESOURCE_UNSUPPORTED: DAT resources need a separate proven adapter; no file is flattened")
	}
	if p.Listener.Sniff {
		inbound["sniffing"] = map[string]any{"enabled": true, "routeOnly": true, "destOverride": listenerSniffProtocols(p.Listener)}
	}
	listenerRules := make([]any, 0, len(p.Rules))
	principalPolicyRules := make([]any, 0, len(p.Rules))
	var hasListenerReject bool
	for _, r := range p.Rules {
		match := r.Match
		if containsMatchOperator(match, "server-principal") {
			resolved, err := resolveServerPrincipalMatch(p, match)
			if err != nil {
				return nil, err
			}
			match = resolved
		}
		matches, err := xrayPolicyMatches(match)
		if err != nil {
			return nil, err
		}
		for _, rule := range matches {
			rule["type"] = "field"
			rule["inboundTag"] = []string{p.Listener.ID}
			xrayServerAction(rule, r.Action, names)
			if containsMatchOperator(r.Match, "server-principal") {
				principalPolicyRules = append(principalPolicyRules, rule)
			} else {
				listenerRules = append(listenerRules, rule)
			}
		}
		if !containsMatchOperator(r.Match, "server-principal") {
			hasListenerReject = hasListenerReject || r.Action.Kind == "reject"
		}
	}
	rules := append([]any(nil), principalPolicyRules...)
	allowRulesUnderReject := p.DefaultAction.Kind == "reject" && slices.ContainsFunc(p.Rules, func(rule domain.PolicyRule) bool {
		return containsMatchOperator(rule.Match, "vless-route")
	})
	for _, entry := range principalRules(p, true) {
		userRule := entry.(map[string]any)
		if allowRulesUnderReject && userRule["outboundTag"] == "rw-reject" {
			// A reject-default listener can grant narrowly matched traffic to an
			// authenticated user. Keep the per-user reject as the fallback while
			// allowing explicit listener rules (for example VLESS route ranges)
			// to decide whether this request is admitted.
			for _, entry := range listenerRules {
				rule := maps.Clone(entry.(map[string]any))
				rule["user"] = userRule["user"]
				rules = append(rules, rule)
			}
			continue
		}
		// Listener rules decide whether the destination may pass, while
		// the principal retains its assigned outbound for permitted traffic.
		if hasListenerReject && userRule["outboundTag"] != "rw-reject" {
			for _, entry := range listenerRules {
				rule := maps.Clone(entry.(map[string]any))
				rule["user"] = userRule["user"]
				if rule["outboundTag"] != "rw-reject" {
					delete(rule, "outboundTag")
					delete(rule, "balancerTag")
					if tag, ok := userRule["outboundTag"]; ok {
						rule["outboundTag"] = tag
					}
					if tag, ok := userRule["balancerTag"]; ok {
						rule["balancerTag"] = tag
					}
				}
				rules = append(rules, rule)
			}
		}
		rules = append(rules, userRule)
	}
	rules = append(rules, listenerRules...)
	defaultRule := map[string]any{"type": "field", "inboundTag": []string{p.Listener.ID}}
	xrayServerAction(defaultRule, p.DefaultAction, names)
	rules = append(rules, defaultRule)
	inbounds := []any{inbound}
	if (domain.PrincipalUsesUsername(c.Protocol) || c.Protocol == "shadowsocks") && p.Listener.Authentication == "principals" && len(p.Principals) == 0 {
		inbounds = []any{}
	}
	routing := map[string]any{"rules": rules}
	if len(p.Balancers) != 0 {
		balancers, selectors, burstSelectors := make([]any, 0, len(p.Balancers)), map[string]bool{}, map[string]bool{}
		probeURL, interval := "https://www.gstatic.com/generate_204", "1m"
		probeIntervalSeconds := 60
		for _, group := range p.Balancers {
			selector := append([]string(nil), group.ConnectorIDs...)
			for _, id := range selector {
				selectors[id] = true
				if group.Strategy == "leastLoad" {
					burstSelectors[id] = true
				}
			}
			entry := map[string]any{"tag": serverBalancerTag(group.ID), "selector": selector, "strategy": xrayServerBalancerStrategy(group)}
			if group.FallbackID != "" {
				entry["fallbackTag"] = group.FallbackID
			}
			balancers = append(balancers, entry)
			if group.ProbeURL != "" {
				probeURL = group.ProbeURL
			}
			if group.IntervalSeconds != 0 {
				interval = fmt.Sprintf("%ds", group.IntervalSeconds)
				probeIntervalSeconds = group.IntervalSeconds
			}
		}
		if err := validateXrayBalancerProbes(p.Balancers); err != nil {
			return nil, err
		}
		subjectSelector := make([]string, 0, len(selectors))
		for id := range selectors {
			subjectSelector = append(subjectSelector, id)
		}
		slices.Sort(subjectSelector)
		routing["balancers"] = balancers
		routing["domainStrategy"] = "AsIs"
		result := map[string]any{"log": xrayLogConfig(p.Instance), "inbounds": inbounds, "outbounds": outs, "routing": routing}
		if len(burstSelectors) > 0 {
			// Xray registers both observatory and burstObservatory under the same
			// extension.ObservatoryType key, so emitting ordinary observatory alongside
			// burstObservatory shadows leastLoad statistics. burstObservatory supplies
			// both Alive/Delay (for leastPing) and HealthPing (for leastLoad).
			result["burstObservatory"] = map[string]any{
				"subjectSelector": subjectSelector,
				"pingConfig": map[string]any{
					"destination": probeURL,
					"interval":    fmt.Sprintf("%ds", max(probeIntervalSeconds, 10)),
					"sampling":    2,
					"timeout":     "5s",
					"httpMethod":  "HEAD",
				},
			}
		} else {
			result["observatory"] = map[string]any{"subjectSelector": subjectSelector, "probeUrl": probeURL, "probeInterval": interval}
		}
		return result, nil
	}
	return map[string]any{"log": xrayLogConfig(p.Instance), "inbounds": inbounds, "outbounds": outs, "routing": routing}, nil
}

func xrayConnection(c domain.Connection, tag string) map[string]any {
	o := map[string]any{"tag": tag, "protocol": c.Protocol}
	if c.Protocol == "masque" {
		options := c.Masque
		if options == nil {
			options = &domain.MasqueOptions{}
		}
		settings := map[string]any{"address": c.Host, "port": c.Port}
		if len(options.RemoteDNS) > 0 {
			settings["remoteDNS"] = options.RemoteDNS
		}
		o["settings"] = settings
		stream := xrayStream(c)
		stream["network"] = "masque"
		masqueSettings := map[string]any{"user": c.Username, "pass": c.Password}
		if options.Authority != "" {
			masqueSettings["host"] = options.Authority
		}
		path := options.Path
		if path == "" {
			path = domain.DefaultMasquePath
		}
		masqueSettings["path"] = path
		if len(options.Headers) > 0 {
			masqueSettings["headers"] = options.Headers
		}
		stream["masqueSettings"] = masqueSettings
		o["streamSettings"] = stream
	} else if c.Protocol == "trojan" {
		o["settings"] = map[string]any{"address": c.Host, "port": c.Port, "password": c.Password}
		o["streamSettings"] = xrayStream(c)
	} else if c.Protocol == "vmess" {
		o["settings"] = map[string]any{"vnext": []any{map[string]any{"address": c.Host, "port": c.Port, "users": []any{map[string]any{"id": c.UUID, "security": vmessSecurity(c)}}}}}
		o["streamSettings"] = xrayStream(c)
	} else if c.Protocol == "vless" {
		settings := map[string]any{"address": c.Host, "port": c.Port, "id": c.UUID, "encryption": "none"}
		if c.Flow != "" {
			settings["flow"] = c.Flow
		}
		o["settings"] = settings
		o["streamSettings"] = xrayStream(c)
	} else {
		server := map[string]any{"address": c.Host, "port": c.Port}
		if domain.PrincipalUsesUsername(c.Protocol) && c.Username != "" {
			server["users"] = []any{map[string]any{"user": c.Username, "pass": c.Password}}
		}
		if c.Protocol == "shadowsocks" {
			server["method"] = c.Method
			server["password"] = c.Password
		}
		o["settings"] = map[string]any{"servers": []any{server}}
		if c.Protocol == "http" && c.TLS != nil {
			o["streamSettings"] = xrayStream(c)
		}
	}
	return o
}
func xrayRawHTTPHeaders(headers map[string]string) map[string][]string {
	native := make(map[string][]string, len(headers))
	for name, value := range headers {
		native[name] = []string{value}
	}
	return native
}

func xrayStream(c domain.Connection) map[string]any {
	s := map[string]any{"network": "raw", "security": "none"}
	if c.Transport != nil {
		t := c.Transport
		if t.FinalMask != nil {
			s["finalmask"] = t.FinalMask
		}
		switch t.Type {
		case "tcp":
			if t.TCPHTTPHeader {
				header := map[string]any{"type": "http"}
				request := map[string]any{}
				if t.TCPHTTPPath != "" {
					request["path"] = []string{t.TCPHTTPPath}
				}
				if t.TCPHTTPMethod != "" {
					request["method"] = t.TCPHTTPMethod
				}
				if len(t.TCPHTTPRequestHeaderValues) != 0 {
					request["headers"] = t.TCPHTTPRequestHeaderValues
				} else if len(t.Headers) != 0 {
					request["headers"] = xrayRawHTTPHeaders(t.Headers)
				}
				if len(request) != 0 {
					header["request"] = request
				}
				response := map[string]any{}
				if t.TCPHTTPStatus != 0 {
					response["status"] = strconv.Itoa(t.TCPHTTPStatus)
				}
				if len(t.TCPHTTPResponseHeaderValues) != 0 {
					response["headers"] = t.TCPHTTPResponseHeaderValues
				} else if len(t.TCPHTTPResponseHeaders) != 0 {
					response["headers"] = xrayRawHTTPHeaders(t.TCPHTTPResponseHeaders)
				}
				if len(response) != 0 {
					header["response"] = response
				}
				s["rawSettings"] = map[string]any{"header": header}
			}
		case "mkcp":
			s["network"] = "mkcp"
			settings := map[string]any{}
			if options := t.MKCP; options != nil {
				for name, value := range map[string]int{
					"mtu": options.MTU, "tti": options.TTIMilliseconds,
					"cwndMultiplier": options.CwndMultiplier, "maxSendingWindow": options.MaxSendingWindow,
				} {
					if value != 0 {
						settings[name] = value
					}
				}
				if options.UplinkMBps != nil {
					settings["uplinkCapacity"] = *options.UplinkMBps
				}
				if options.DownlinkMBps != nil {
					settings["downlinkCapacity"] = *options.DownlinkMBps
				}
			}
			s["kcpSettings"] = settings
		case "xhttp":
			s["network"] = "xhttp"
			settings := map[string]any{"path": t.Path, "host": t.Host}
			if t.Mode != "" {
				settings["mode"] = t.Mode
			}
			if padding := t.XHTTPPaddingBytes; padding != nil {
				settings["xPaddingBytes"] = xrayXHTTPRange(padding)
			}
			if t.XHTTPPaddingObfsMode {
				settings["xPaddingObfsMode"] = true
				if t.XHTTPPaddingKey != "" {
					settings["xPaddingKey"] = t.XHTTPPaddingKey
				}
				if t.XHTTPPaddingHeader != "" {
					settings["xPaddingHeader"] = t.XHTTPPaddingHeader
				}
				if t.XHTTPPaddingPlacement != "" {
					settings["xPaddingPlacement"] = t.XHTTPPaddingPlacement
				}
				if t.XHTTPPaddingMethod != "" {
					settings["xPaddingMethod"] = t.XHTTPPaddingMethod
				}
			}
			if t.XHTTPServerMaxHeaderBytes != 0 {
				settings["serverMaxHeaderBytes"] = t.XHTTPServerMaxHeaderBytes
			}
			if t.XHTTPUplinkHTTPMethod != "" {
				settings["uplinkHTTPMethod"] = t.XHTTPUplinkHTTPMethod
			}
			for key, value := range map[string]string{
				"sessionIDPlacement": t.XHTTPSessionIDPlacement, "sessionIDKey": t.XHTTPSessionIDKey,
				"sessionIDTable": t.XHTTPSessionIDTable, "seqPlacement": t.XHTTPSeqPlacement,
				"seqKey": t.XHTTPSeqKey, "uplinkDataPlacement": t.XHTTPUplinkDataPlacement,
				"uplinkDataKey": t.XHTTPUplinkDataKey,
			} {
				if value != "" {
					settings[key] = value
				}
			}
			if t.XHTTPSessionIDLength != nil {
				settings["sessionIDLength"] = xrayXHTTPRange(t.XHTTPSessionIDLength)
			}
			if t.XHTTPUplinkChunkSize != 0 {
				settings["uplinkChunkSize"] = t.XHTTPUplinkChunkSize
			}
			if len(t.Headers) > 0 {
				settings["headers"] = t.Headers
			}
			for name, bounds := range map[string]*domain.XHTTPRange{
				"scMaxEachPostBytes":   t.XHTTPMaxEachPostBytes,
				"scMinPostsIntervalMs": t.XHTTPMinPostsIntervalMs,
				"scStreamUpServerSecs": t.XHTTPStreamUpServerSecs,
			} {
				if bounds != nil {
					settings[name] = xrayXHTTPRange(bounds)
				}
			}
			if t.XHTTPMaxBufferedPosts != 0 {
				settings["scMaxBufferedPosts"] = t.XHTTPMaxBufferedPosts
			}
			if t.XHTTPNoGRPCHeader {
				settings["noGRPCHeader"] = true
			}
			if t.XHTTPNoSSEHeader {
				settings["noSSEHeader"] = true
			}
			if options := t.XHTTPMultiplex; options != nil {
				xmux := map[string]any{}
				for name, value := range map[string]int{
					"maxConnections": options.MaxConnections, "maxConcurrency": options.MaxConcurrency,
					"cMaxReuseTimes": options.MaxReuseTimes, "hMaxRequestTimes": options.MaxRequests,
					"hMaxReusableSecs": options.MaxReusableSeconds, "hKeepAlivePeriod": options.KeepaliveSeconds,
				} {
					if value != 0 {
						xmux[name] = value
					}
				}
				for field, key := range map[string]string{
					"maxConnections": "maxConnections", "maxConcurrency": "maxConcurrency",
					"maxReuseTimes": "cMaxReuseTimes", "maxRequests": "hMaxRequestTimes",
					"maxReusableSeconds": "hMaxReusableSecs",
				} {
					if bounds, ok := options.Ranges[field]; ok {
						xmux[key] = fmt.Sprintf("%d-%d", bounds.Min, bounds.Max)
					}
				}
				if len(xmux) != 0 {
					settings["xmux"] = xmux
				}
			}
			s["xhttpSettings"] = settings
		case "ws":
			s["network"] = "ws"
			wsPath, _ := xrayWebSocketPath(t)
			s["wsSettings"] = map[string]any{"path": wsPath, "host": t.Host}
			if len(t.Headers) > 0 {
				s["wsSettings"].(map[string]any)["headers"] = transportHeaders(t, false)
			}
		case "grpc":
			s["network"] = "grpc"
			settings := map[string]any{"serviceName": t.ServiceName}
			if t.GRPCMultiMode {
				settings["multiMode"] = true
			}
			if t.Authority != "" {
				settings["authority"] = t.Authority
			}
			if options := t.GRPCKeepalive; options != nil {
				settings["idle_timeout"] = options.IdleSeconds
				if options.TimeoutSeconds != 0 {
					settings["health_check_timeout"] = options.TimeoutSeconds
				}
				if options.PermitWithoutStream {
					settings["permit_without_stream"] = true
				}
			}
			s["grpcSettings"] = settings
		case "httpupgrade":
			s["network"] = "httpupgrade"
			s["httpupgradeSettings"] = map[string]any{"path": t.Path, "host": t.Host}
			if len(t.Headers) > 0 {
				s["httpupgradeSettings"].(map[string]any)["headers"] = transportHeaders(t, false)
			}
		}
	}
	if c.TLS != nil && c.TLS.Enabled {
		t := c.TLS
		settings := map[string]any{}
		if t.ServerName != "" {
			settings["serverName"] = t.ServerName
		}
		if t.Fingerprint != "" {
			settings["fingerprint"] = t.Fingerprint
		}
		if len(t.ALPN) > 0 {
			settings["alpn"] = t.ALPN
		}
		s["security"] = "tls"
		if t.Reality != nil {
			s["security"] = "reality"
			settings["password"] = t.Reality.PublicKey
			settings["shortId"] = t.Reality.ShortID
			s["realitySettings"] = settings
		} else {
			if t.ECHConfig != "" {
				settings["echConfigList"] = t.ECHConfig
			}
			s["tlsSettings"] = settings
		}
	}
	return s
}

func xrayXHTTPRange(bounds *domain.XHTTPRange) any {
	if bounds.From == bounds.To {
		return bounds.From
	}
	return strconv.Itoa(bounds.From) + "-" + strconv.Itoa(bounds.To)
}

// sshConnectorKeyPath scopes private files to the listener because connectors
// can reuse their IDs across listeners of a single core instance.
func sshConnectorKeyPath(listenerID, connectorID string) string {
	return "ssh-keys/" + listenerID + "/" + connectorID + ".pem"
}

func singBoxSSHServerArtifacts(p domain.ServerProgram) ([]domain.Artifact, error) {
	var artifacts []domain.Artifact
	for _, connector := range p.Connectors {
		if connector.Connection.Protocol == "ssh" && connector.Connection.SSHPrivateKey != "" {
			path := sshConnectorKeyPath(p.Listener.ID, connector.ID)
			if p.TLS != nil && (path == p.TLS.CertificatePath || path == p.TLS.KeyPath) {
				return nil, fmt.Errorf("SSH key artifact conflicts with listener TLS material")
			}
			artifacts = append(artifacts, domain.Artifact{Path: path, Content: connector.Connection.SSHPrivateKey})
		}
	}
	return artifacts, nil
}

func addSingBoxTCPOptions(config map[string]any, options *domain.ListenerTCPOptions) {
	if options != nil {
		if options.DisableKeepAlive {
			config["disable_tcp_keep_alive"] = true
		}
		if options.FastOpen != nil {
			config["tcp_fast_open"] = *options.FastOpen
		}
		if options.KeepAliveIdleSeconds != 0 {
			config["tcp_keep_alive"] = fmt.Sprintf("%ds", options.KeepAliveIdleSeconds)
		}
		if options.KeepAliveIntervalSeconds != 0 {
			config["tcp_keep_alive_interval"] = fmt.Sprintf("%ds", options.KeepAliveIntervalSeconds)
		}
	}
}

func renderSingBoxCertificateProvider(cfg *domain.TLSCertificateProviderConfig) map[string]any {
	out := map[string]any{"type": cfg.Type}
	switch cfg.Type {
	case "acme":
		out["domain"] = cfg.Domain
		for key, value := range map[string]string{
			"data_directory":      cfg.DataDirectory,
			"default_server_name": cfg.DefaultServerName,
			"email":               cfg.Email,
			"provider":            cfg.Provider,
			"account_key":         cfg.AccountKey,
			"key_type":            cfg.KeyType,
			"profile":             cfg.Profile,
			"http_client":         cfg.HTTPClient,
		} {
			if value != "" {
				out[key] = value
			}
		}
		if cfg.DisableHTTPChallenge {
			out["disable_http_challenge"] = true
		}
		if cfg.DisableTLSALPNChallenge {
			out["disable_tls_alpn_challenge"] = true
		}
		if cfg.AlternativeHTTPPort != 0 {
			out["alternative_http_port"] = cfg.AlternativeHTTPPort
		}
		if cfg.AlternativeTLSPort != 0 {
			out["alternative_tls_port"] = cfg.AlternativeTLSPort
		}
		if eab := cfg.ExternalAccount; eab != nil {
			out["external_account"] = map[string]any{"key_id": eab.KeyID, "mac_key": eab.MACKey}
		}
		if d := cfg.DNS01Challenge; d != nil {
			challenge := map[string]any{"provider": d.Provider}
			for key, value := range map[string]string{
				"ttl":                 d.TTL,
				"propagation_delay":   d.PropagationDelay,
				"propagation_timeout": d.PropagationTimeout,
				"override_domain":     d.OverrideDomain,
			} {
				if value != "" {
					challenge[key] = value
				}
			}
			if len(d.Resolvers) > 0 {
				challenge["resolvers"] = d.Resolvers
			}
			switch d.Provider {
			case "alidns":
				challenge["access_key_id"] = d.AccessKeyID
				challenge["access_key_secret"] = d.AccessKeySecret
				if d.RegionID != "" {
					challenge["region_id"] = d.RegionID
				}
				if d.SecurityToken != "" {
					challenge["security_token"] = d.SecurityToken
				}
			case "cloudflare":
				challenge["api_token"] = d.APIToken
				if d.ZoneToken != "" {
					challenge["zone_token"] = d.ZoneToken
				}
			case "acmedns":
				challenge["username"] = d.Username
				challenge["password"] = d.Password
				challenge["subdomain"] = d.Subdomain
				challenge["server_url"] = d.ServerURL
			}
			out["dns01_challenge"] = challenge
		}
	case "cloudflare-origin-ca":
		out["domain"] = cfg.Domain
		for key, value := range map[string]string{
			"data_directory": cfg.DataDirectory,
			"api_token":      cfg.APIToken,
			"origin_ca_key":  cfg.OriginCAKey,
			"request_type":   cfg.RequestType,
			"http_client":    cfg.HTTPClient,
		} {
			if value != "" {
				out[key] = value
			}
		}
		if cfg.RequestedValidity != 0 {
			out["requested_validity"] = cfg.RequestedValidity
		}
	case "tailscale":
		out["endpoint"] = cfg.Endpoint
	}
	return out
}

func renderSingBoxServer(p domain.ServerProgram) (any, error) {
	p, err := lowerServerGeodata(p)
	if err != nil {
		return nil, err
	}
	for _, rule := range p.Rules {
		if containsMatchOperator(rule.Match, "network-icmp") {
			return nil, fmt.Errorf("NETWORK_ICMP_TARGET_UNSUPPORTED: ICMP matching is only available for sing-box client profiles")
		}
	}
	if transport := p.Listener.Connection.Transport; transport != nil && transport.FinalMask != nil {
		return nil, fmt.Errorf("FINALMASK_TARGET_UNSUPPORTED: Xray required")
	}
	if transport := p.Listener.Connection.Transport; transport != nil && transport.GRPCMultiMode {
		return nil, fmt.Errorf("GRPC_MULTI_MODE_UNSUPPORTED: select Xray")
	}
	if transport := p.Listener.Connection.Transport; transport != nil && transport.TCPHTTPHeader {
		return nil, fmt.Errorf("raw TCP HTTP header requires managed Xray")
	}
	if p.Listener.Connection.Transport != nil && p.Listener.Connection.Transport.Type == "xhttp" {
		return nil, fmt.Errorf("XHTTP_TARGET_UNSUPPORTED: Xray required")
	}
	if err := domain.ValidateServerListener(p); err != nil && (p.Listener.ShadowTLS != nil || p.Listener.HasTLSCertificateProvider() || len(p.Listener.TLSClientPublicKeySHA256) > 0 || p.Listener.TLSKernelTX || p.Listener.TLSKernelRX || p.Listener.Connection.Protocol == "snell" || p.Listener.Connection.Protocol == "hysteria" || p.Listener.Connection.Protocol == "hysteria2" || p.Listener.Connection.Protocol == "anytls" || p.Listener.Connection.Protocol == "tuic") {
		return nil, err
	}
	if err := validateListenerFallbacks(p.Listener, p.Instance); err != nil {
		return nil, err
	}
	if err := validateDirectTLSConnectors(p); err != nil {
		return nil, err
	}
	if err := domain.ValidateListenerTransport(p.Listener.Connection); err != nil {
		return nil, err
	}
	if err := validateInboundTransportOptions(p.Listener, p.Instance); err != nil {
		return nil, err
	}
	if err := validateEndpointSingBoxTLSAdvanced(p.Listener, p.Instance); err != nil {
		return nil, err
	}
	if p.Listener.Connection.Transport != nil && p.Listener.Connection.Transport.Authority != "" {
		return nil, fmt.Errorf("GRPC_AUTHORITY_UNSUPPORTED: listener")
	}
	for _, c := range p.Connectors {
		if c.Tailscale != nil || c.Connection.Protocol == "tailscale" {
			if err := validateTailscaleConnector(c, p.Instance); err != nil {
				return nil, err
			}
			continue
		}
		if c.OpenConnect != nil || c.Connection.Protocol == "openconnect" {
			if err := validateOpenConnectConnector(c, p.Instance); err != nil {
				return nil, err
			}
			continue
		}
		if c.OpenVPNDNS != nil && c.OpenVPN == nil {
			return nil, fmt.Errorf("OpenVPN DNS requires an OpenVPN client endpoint")
		}
		if c.WireGuard != nil {
			if err := validateWireGuardConnector(c, p.Instance); err != nil {
				return nil, err
			}
			continue
		}
		if c.OpenVPN != nil || c.Connection.Protocol == "openvpn" {
			if err := validateOpenVPNClientConnector(c, p.Instance); err != nil {
				return nil, err
			}
			continue
		}
		if err := validateServerConnectorDial(c, p.Instance); err != nil {
			return nil, fmt.Errorf("connector %s: %w", c.ID, err)
		}
		if c.Connection.Protocol == "shadowtls" {
			if err := domain.ValidateConnection(c.Connection); err != nil {
				return nil, err
			}
			continue
		}
		if err := validateOutboundTarget(c.Connection, "sing-box"); err != nil {
			return nil, err
		}
	}
	for _, c := range p.Egress {
		if c.Transport != nil && c.Transport.GRPCMultiMode {
			return nil, fmt.Errorf("GRPC_MULTI_MODE_UNSUPPORTED: select Xray")
		}
		if c.Transport != nil && c.Transport.Authority != "" {
			return nil, fmt.Errorf("GRPC_AUTHORITY_UNSUPPORTED: egress")
		}
	}

	c := p.Listener.Connection
	inbound := map[string]any{"type": c.Protocol, "tag": p.Listener.ID, "listen": c.Host, "listen_port": c.Port}
	if p.Listener.ListenInterface != "" {
		inbound["bind_interface"] = p.Listener.ListenInterface
	}
	if mux := p.Listener.Multiplex; mux != nil {
		options := map[string]any{"enabled": true, "padding": mux.Padding}
		if brutal := mux.Brutal; brutal != nil {
			options["brutal"] = map[string]any{"enabled": true, "up_mbps": brutal.UpMbps, "down_mbps": brutal.DownMbps}
		}
		inbound["multiplex"] = options
	}
	addSingBoxTCPOptions(inbound, p.Listener.TCP)
	if options := p.Listener.UDP; options != nil {
		if options.Fragment != nil {
			inbound["udp_fragment"] = *options.Fragment
		}
		if options.TimeoutSeconds != 0 {
			inbound["udp_timeout"] = fmt.Sprintf("%ds", options.TimeoutSeconds)
		}
	}
	switch c.Protocol {
	case "socks", "http", "mixed":
		if p.Listener.Authentication == "principals" || len(p.Principals) > 0 {
			users := make([]any, 0, len(p.Principals))
			for _, principal := range p.Principals {
				users = append(users, map[string]any{"username": principal.Credential.Username, "password": principal.Credential.Password})
			}
			inbound["users"] = users
		} else {
			inbound["users"] = []any{map[string]any{"username": c.Username, "password": c.Password}}
		}
	case "snell":
		version := c.Snell.Version
		if version == 4 {
			version = 5
		}
		inbound["version"], inbound["psk"] = version, c.Password
		var users []any
		for _, user := range p.Principals {
			users = append(users, map[string]any{"name": user.SubjectID, "userkey": user.Credential.Password})
		}
		inbound["users"] = users
		if c.Snell.ObfsMode != "" {
			inbound["obfs_mode"] = c.Snell.ObfsMode
		}
		if c.Snell.Mode != "" {
			inbound["mode"] = c.Snell.Mode
		}
	case "shadowsocks":
		inbound["method"] = c.Method
		if c.Password != "" {
			inbound["password"] = c.Password
		}
		if p.Listener.Authentication == "principals" || len(p.Principals) > 0 {
			inbound["users"] = nativePrincipalUsers(p, false)
		}
	case "vless", "trojan", "vmess", "hysteria", "hysteria2", "anytls", "tuic":
		user := map[string]any{"name": p.Listener.ID, "uuid": c.UUID}
		if c.Protocol == "trojan" || c.Protocol == "hysteria" || c.Protocol == "hysteria2" || c.Protocol == "anytls" || c.Protocol == "tuic" {
			user = map[string]any{"name": p.Listener.ID, "password": c.Password}
		}
		if c.Protocol == "hysteria" {
			if c.Hysteria != nil {
				if c.Hysteria.Obfs != "" {
					inbound["obfs"] = c.Hysteria.Obfs
				}
				if c.Hysteria.UpMbps > 0 {
					inbound["up_mbps"] = c.Hysteria.UpMbps
				}
				if c.Hysteria.DownMbps > 0 {
					inbound["down_mbps"] = c.Hysteria.DownMbps
				}
			}
			if options := p.Listener.Hysteria; options != nil {
				if options.IdleTimeoutSeconds > 0 {
					inbound["idle_timeout"] = fmt.Sprintf("%ds", options.IdleTimeoutSeconds)
				}
				if options.KeepAlivePeriodSeconds > 0 {
					inbound["keep_alive_period"] = fmt.Sprintf("%ds", options.KeepAlivePeriodSeconds)
				}
				if options.StreamReceiveWindow > 0 {
					inbound["stream_receive_window"] = options.StreamReceiveWindow
				}
				if options.ConnectionReceiveWindow > 0 {
					inbound["connection_receive_window"] = options.ConnectionReceiveWindow
				}
				if options.MaxConcurrentStreams > 0 {
					inbound["max_concurrent_streams"] = options.MaxConcurrentStreams
				}
				applySingBoxQUICPackets(inbound, options.InitialPacketSize, options.DisablePathMTUDiscovery)
			}
		}
		if c.Flow != "" {
			user["flow"] = c.Flow
		}
		users := []any{user}
		if len(p.Principals) > 0 || p.Listener.Authentication == "principals" {
			users = nativePrincipalUsers(p, false)
		}
		if c.Protocol == "tuic" {
			user["uuid"] = c.UUID
			if options := p.Listener.TUIC; options != nil {
				if options.AuthTimeout != "" {
					inbound["auth_timeout"] = options.AuthTimeout
				}
				if options.Heartbeat != "" {
					inbound["heartbeat"] = options.Heartbeat
				}
				inbound["zero_rtt_handshake"] = options.ZeroRTTHandshake
				applySingBoxQUICPackets(inbound, options.InitialPacketSize, options.DisablePathMTUDiscovery)
			}
			if o := c.TUIC; o != nil {
				if o.Network != "" || o.UDPRelayMode != "" || o.UDPOverStream || o.ZeroRTTHandshake || o.Heartbeat != "" || o.InitialPacketSize != 0 || o.DisablePathMTUDiscovery {
					return nil, fmt.Errorf("TUIC_RELAY_MODE_OUTBOUND_ONLY: configure listener heartbeat, 0-RTT and QUIC packet options separately")
				}
				if o.CongestionControl != "" {
					inbound["congestion_control"] = o.CongestionControl
				}
			}
		}
		inbound["users"] = users
		if c.Protocol == "trojan" {
			if p.Listener.FallbackHost != "" && p.Listener.FallbackPort != 0 {
				inbound["fallback"] = map[string]any{
					"server":      p.Listener.FallbackHost,
					"server_port": p.Listener.FallbackPort,
				}
			}
			if len(p.Listener.Fallbacks) > 0 {
				alpnFallbacks := make(map[string]any, len(p.Listener.Fallbacks))
				for _, rule := range p.Listener.Fallbacks {
					alpnFallbacks[rule.ALPN] = map[string]any{
						"server":      rule.Host,
						"server_port": rule.Port,
					}
				}
				inbound["fallback_for_alpn"] = alpnFallbacks
			}
		}
		if h := p.Listener.Hysteria2; h != nil {
			if h.IgnoreClientBandwidth {
				inbound["ignore_client_bandwidth"] = true
			}
			if h.BBRProfile != "" {
				inbound["bbr_profile"] = h.BBRProfile
			}
			if h.BrutalDebug {
				inbound["brutal_debug"] = true
			}
			if m := h.Masquerade; m != nil {
				masq := map[string]any{"type": m.Type}
				switch m.Type {
				case "file":
					masq["directory"] = m.Directory
				case "proxy":
					masq["url"] = m.URL
					if m.RewriteHost {
						masq["rewrite_host"] = true
					}
				case "string":
					if m.StatusCode != 0 {
						masq["status_code"] = m.StatusCode
					}
					if len(m.Headers) != 0 {
						masq["headers"] = m.Headers
					}
					masq["content"] = m.Content
				}
				inbound["masquerade"] = masq
			}
			if r := h.Realm; r != nil {
				realm := map[string]any{"server_url": r.ServerURL, "realm_id": r.RealmID}
				if r.Token != "" {
					realm["token"] = r.Token
				}
				if len(r.STUNServers) != 0 {
					realm["stun_servers"] = r.STUNServers
				}
				if r.IPVersion != 0 {
					realm["ip_version"] = r.IPVersion
				}
				if r.PortMapping != nil && r.PortMapping.Enabled {
					pm := map[string]any{"enabled": true}
					if r.PortMapping.Timeout != "" {
						pm["timeout"] = r.PortMapping.Timeout
					}
					if r.PortMapping.Lifetime != "" {
						pm["lifetime"] = r.PortMapping.Lifetime
					}
					realm["port_mapping"] = pm
				}
				if r.HTTPClient != "" {
					realm["http_client"] = r.HTTPClient
				}
				if r.STUNDomainResolver != nil {
					if data, err := json.Marshal(r.STUNDomainResolver); err == nil {
						var resolver any
						if json.Unmarshal(data, &resolver) == nil {
							realm["stun_domain_resolver"] = singBoxSnakeCase(resolver)
						}
					}
				}
				inbound["realm"] = realm
			}
		}
		if c.Protocol == "anytls" && len(p.Listener.AnyTLSPaddingScheme) != 0 {
			inbound["padding_scheme"] = p.Listener.AnyTLSPaddingScheme
		}
		if h := c.Hysteria2; h != nil {
			applySingBoxQUICPackets(inbound, h.InitialPacketSize, h.DisablePathMTUDiscovery)
			if h.BBRProfile != "" {
				return nil, fmt.Errorf("configure Hysteria2 BBR profile in the listener settings")
			}
			if len(h.ServerPorts) > 0 || h.HopIntervalSeconds > 0 {
				return nil, fmt.Errorf("HYSTERIA2_HOPPING_OUTBOUND_ONLY: configure listener ports separately")
			}
			if h.Obfs != nil {
				inbound["obfs"] = singboxHysteriaObfuscation(h.Obfs)
			}
			if h.UpMbps > 0 {
				inbound["up_mbps"] = h.UpMbps
			}
			if h.DownMbps > 0 {
				inbound["down_mbps"] = h.DownMbps
			}
		}
		out := singboxConnection(c, "unused")
		if tr, ok := out["transport"]; ok {
			if c.Transport != nil && c.Transport.Type == "ws" {
				delete(tr.(map[string]any), "headers")
			}
			inbound["transport"] = tr
		}
	}
	if c.TLS != nil && c.TLS.Enabled {
		tls := map[string]any{"enabled": true}
		if len(c.TLS.ALPN) > 0 {
			tls["alpn"] = c.TLS.ALPN
		}
		if p.Listener.TLSKernelTX {
			tls["kernel_tx"] = true
		}
		if p.Listener.TLSKernelRX {
			tls["kernel_rx"] = true
		}
		if p.TLS != nil && p.TLS.Reality != nil {
			r := p.TLS.Reality
			if len(r.ServerNames) != 1 {
				return nil, fmt.Errorf("SINGBOX_REALITY_NAMES_UNSUPPORTED: exactly one handshake server name required")
			}
			tls["server_name"] = r.ServerNames[0]
			reality := map[string]any{"enabled": true, "handshake": map[string]any{"server": r.HandshakeServer, "server_port": r.HandshakePort}, "private_key": r.PrivateKey, "short_id": r.ShortIDs}
			if r.MaxTimeDifferenceMS != 0 {
				reality["max_time_difference"] = strconv.FormatInt(r.MaxTimeDifferenceMS, 10) + "ms"
			}
			tls["reality"] = reality
		} else {
			if p.Listener.TLSMinVersion != "" {
				tls["min_version"] = p.Listener.TLSMinVersion
			}
			if p.Listener.TLSMaxVersion != "" {
				tls["max_version"] = p.Listener.TLSMaxVersion
			}
			if len(p.Listener.TLSCipherSuites) != 0 {
				tls["cipher_suites"] = p.Listener.TLSCipherSuites
			}
			if len(p.Listener.TLSCurves) != 0 {
				tls["curve_preferences"] = p.Listener.TLSCurves
			}
			if p.Listener.TLSHandshakeTimeoutSeconds != 0 {
				tls["handshake_timeout"] = fmt.Sprintf("%ds", p.Listener.TLSHandshakeTimeoutSeconds)
			}
			if p.Listener.TLSClientCAPEM != "" {
				mode := p.Listener.TLSClientAuth
				if mode == "" {
					mode = domain.TLSClientAuthRequired
				}
				tls["client_authentication"] = mode
				tls["client_certificate"] = strings.Split(strings.TrimSpace(p.Listener.TLSClientCAPEM), "\n")
			} else if len(p.Listener.TLSClientPublicKeySHA256) > 0 {
				mode := p.Listener.TLSClientAuth
				if mode == "" {
					mode = domain.TLSClientAuthRequired
				}
				tls["client_authentication"] = mode
				tls["client_certificate_public_key_sha256"] = p.Listener.TLSClientPublicKeySHA256
			}
			if p.Listener.TLSECHKeyPEM != "" {
				tls["ech"] = map[string]any{
					"enabled": true, "key": strings.Split(strings.TrimSpace(p.Listener.TLSECHKeyPEM), "\n"),
				}
			}
			if p.Listener.TLSCertificateProvider != "" {
				tls["certificate_provider"] = p.Listener.TLSCertificateProvider
			} else if p.Listener.TLSCertificateProviderConfig != nil {
				tls["certificate_provider"] = renderSingBoxCertificateProvider(p.Listener.TLSCertificateProviderConfig)
			} else if p.TLS != nil {
				tls["certificate_path"] = p.TLS.CertificatePath
				tls["key_path"] = p.TLS.KeyPath
			} else {
				return nil, fmt.Errorf("TLS listener needs server certificate or certificate provider")
			}
		}
		inbound["tls"] = tls
	}
	outs := []any{}
	names := connectorNames(p)
	var endpoints []any
	var openVPNServers []any
	openVPNDefaultDNS := ""
	for _, connector := range p.Connectors {
		if connector.Tailscale != nil || connector.Connection.Protocol == "tailscale" {
			endpoint, err := tailscaleSingBox(connector)
			if err != nil {
				return nil, err
			}
			endpoints = append(endpoints, endpoint)
			continue
		}
		if connector.OpenConnect != nil || connector.Connection.Protocol == "openconnect" {
			endpoint, err := openConnectSingBox(connector)
			if err != nil {
				return nil, err
			}
			endpoints = append(endpoints, endpoint)
			continue
		}
		if connector.WireGuard != nil {
			endpoints = append(endpoints, wireGuardSingBox(connector))
			continue
		}
		if connector.OpenVPN != nil {
			endpoint, err := openVPNClientSingBox(connector)
			if err != nil {
				return nil, err
			}
			endpoints = append(endpoints, endpoint)
			if connector.OpenVPNDNS != nil && connector.OpenVPNDNS.Enabled {
				tag := "rw-openvpn-dns-" + connector.ID
				server := map[string]any{"type": "openvpn", "tag": tag, "endpoint": connector.ID}
				if connector.OpenVPNDNS.AcceptDefaultResolvers != nil {
					server["accept_default_resolvers"] = *connector.OpenVPNDNS.AcceptDefaultResolvers
				}
				if connector.OpenVPNDNS.AcceptSearchDomain != nil {
					server["accept_search_domain"] = *connector.OpenVPNDNS.AcceptSearchDomain
				}
				openVPNServers = append(openVPNServers, server)
				if connector.OpenVPNDNS.UseAsDefault {
					if openVPNDefaultDNS != "" && openVPNDefaultDNS != tag {
						return nil, fmt.Errorf("only one OpenVPN endpoint can be the default DNS resolver")
					}
					openVPNDefaultDNS = tag
				}
			}
			continue
		}
		out := singboxConnection(connector.Connection, connector.ID)
		if connector.TLSMinVersion != "" {
			out["tls"].(map[string]any)["min_version"] = connector.TLSMinVersion
		}
		if connector.TLSMaxVersion != "" {
			out["tls"].(map[string]any)["max_version"] = connector.TLSMaxVersion
		}
		if connector.TLSHandshakeTimeoutSeconds != 0 {
			out["tls"].(map[string]any)["handshake_timeout"] = fmt.Sprintf("%ds", connector.TLSHandshakeTimeoutSeconds)
		}
		if connector.TLSCAPEM != "" {
			out["tls"].(map[string]any)["certificate"] = strings.Split(strings.TrimSpace(connector.TLSCAPEM), "\n")
		}
		addSingBoxTCPOptions(out, connector.TCP)
		if connector.RoutingMark != 0 {
			out["routing_mark"] = connector.RoutingMark
		}
		if connector.UDPFragment != nil {
			out["udp_fragment"] = *connector.UDPFragment
		}
		if connector.ConnectTimeoutSeconds != 0 {
			out["connect_timeout"] = fmt.Sprintf("%ds", connector.ConnectTimeoutSeconds)
		}
		if connector.BindInterface != "" {
			out["bind_interface"] = connector.BindInterface
		}
		if connector.IPv4BindAddress != "" {
			out["inet4_bind_address"] = connector.IPv4BindAddress
		}
		if connector.IPv6BindAddress != "" {
			out["inet6_bind_address"] = connector.IPv6BindAddress
		}
		if connector.SourceAddress != "" {
			field, strategy := "inet6_bind_address", "ipv6_only"
			if netip.MustParseAddr(connector.SourceAddress).Is4() {
				field, strategy = "inet4_bind_address", "ipv4_only"
			}
			if out[field] == nil {
				out[field] = connector.SourceAddress
			}
			if _, err := netip.ParseAddr(connector.Connection.Host); err != nil {
				if out["domain_resolver"] == nil {
					out["domain_resolver"] = map[string]string{"server": "rw-system-dns", "strategy": strategy}
				}
			}
		}
		if connector.ProtectPath != "" {
			out["protect_path"] = connector.ProtectPath
		}
		if connector.DomainResolver != nil {
			data, err := json.Marshal(connector.DomainResolver)
			if err != nil {
				return nil, fmt.Errorf("connector domain resolver: %w", err)
			}
			var resolver any
			if err := json.Unmarshal(data, &resolver); err != nil {
				return nil, fmt.Errorf("connector domain resolver: %w", err)
			}
			out["domain_resolver"] = singBoxSnakeCase(resolver)
		}
		if connector.BindAddressNoPort {
			out["bind_address_no_port"] = true
		}
		if connector.ReuseAddress {
			out["reuse_addr"] = true
		}
		if connector.NetworkNamespace != "" {
			out["netns"] = connector.NetworkNamespace
		}
		if connector.Connection.Protocol == "ssh" && connector.Connection.SSHPrivateKey != "" {
			delete(out, "private_key")
			out["private_key_path"] = sshConnectorKeyPath(p.Listener.ID, connector.ID)
		}
		if connector.Via != "" {
			out["detour"] = connector.Via
		}
		outs = append(outs, out)
	}
	for _, group := range p.Balancers {
		members := append([]string(nil), group.ConnectorIDs...)
		interval := group.IntervalSeconds
		if interval == 0 {
			interval = 180
		}
		probeURL := group.ProbeURL
		if probeURL == "" {
			probeURL = "https://www.gstatic.com/generate_204"
		}
		balancer := map[string]any{"type": "urltest", "tag": serverBalancerTag(group.ID), "outbounds": members,
			"url": probeURL, "interval": fmt.Sprintf("%ds", interval), "tolerance": group.ToleranceMS}
		outs = append(outs, balancer)
	}
	direct := map[string]any{"type": "direct", "tag": "rw-direct"}
	if p.DirectOutbound != nil {
		if p.DirectOutbound.BindInterface != "" {
			direct["bind_interface"] = p.DirectOutbound.BindInterface
		}
		if p.DirectOutbound.RoutingMark != 0 {
			direct["routing_mark"] = p.DirectOutbound.RoutingMark
		}
		if p.DirectOutbound.SourceAddress != "" {
			if netip.MustParseAddr(p.DirectOutbound.SourceAddress).Is4() {
				direct["inet4_bind_address"] = p.DirectOutbound.SourceAddress
			} else {
				direct["inet6_bind_address"] = p.DirectOutbound.SourceAddress
			}
		}
	}
	outs = append(outs, direct)
	inactive := (domain.PrincipalUsesUsername(c.Protocol) || c.Protocol == "shadowsocks" || c.Protocol == "snell") && p.Listener.Authentication == "principals" && len(p.Principals) == 0
	rules := []any{}
	if p.Listener.Sniff && !inactive {
		rules = append(rules, map[string]any{"inbound": []string{p.Listener.ID}, "action": "sniff", "sniffer": singboxListenerSniffProtocols(p)})
	}
	for _, r := range p.Rules {
		if !containsMatchOperator(r.Match, "server-principal") {
			continue
		}
		match, err := resolveServerPrincipalMatch(p, r.Match)
		if err != nil {
			return nil, err
		}
		rule := singboxMatch(match)
		if rule["type"] == "logical" && rule["mode"] == "and" {
			if nested, ok := rule["rules"].([]any); ok {
				rule["rules"] = append([]any{map[string]any{"inbound": []string{p.Listener.ID}}}, nested...)
			}
		} else if rule["type"] == "logical" || rule["invert"] == true {
			rule = map[string]any{"type": "logical", "mode": "and", "rules": []any{
				map[string]any{"inbound": []string{p.Listener.ID}},
				rule,
			}}
		} else {
			rule["inbound"] = []string{p.Listener.ID}
		}
		singBoxServerAction(rule, r.Action, names)
		rules = append(rules, rule)
	}
	if slices.ContainsFunc(p.Rules, func(rule domain.PolicyRule) bool {
		return !containsMatchOperator(rule.Match, "server-principal") && rule.Action.Kind == "reject"
	}) {
		for _, principal := range p.Principals {
			if principal.Action.Kind == "reject" {
				continue
			}
			user := principal.SubjectID
			if domain.PrincipalUsesUsername(c.Protocol) {
				user = principal.Credential.Username
			}
			for _, listenerRule := range p.Rules {
				if containsMatchOperator(listenerRule.Match, "server-principal") {
					continue
				}
				rule := map[string]any{"type": "logical", "mode": "and", "rules": []any{
					map[string]any{"inbound": []string{p.Listener.ID}},
					map[string]any{"auth_user": []string{user}},
					singboxMatch(listenerRule.Match),
				}}
				action := principal.Action
				if listenerRule.Action.Kind == "reject" {
					action = listenerRule.Action
				}
				singBoxServerAction(rule, action, names)
				rules = append(rules, rule)
			}
		}
	}
	rules = append(rules, principalRules(p, false)...)
	for _, r := range p.Rules {
		if containsMatchOperator(r.Match, "server-principal") {
			continue
		}
		rule := singboxMatch(r.Match)
		singBoxServerAction(rule, r.Action, names)
		rules = append(rules, rule)
	}
	final := singBoxServerOutbound(p.DefaultAction, names)
	if p.DefaultAction.Kind == "reject" {
		rules = append(rules, map[string]any{"action": "reject"})
		final = "rw-direct"
	}
	sets, remote, err := singboxRuleSets(p.Resources)
	if err != nil {
		return nil, err
	}
	route := map[string]any{"final": final, "rules": rules, "default_domain_resolver": "rw-system-dns"}
	if len(sets) > 0 {
		route["rule_set"] = sets
	}
	inbounds := []any{inbound}
	if shadow := p.Listener.ShadowTLS; shadow != nil {
		outer := map[string]any{"type": "shadowtls", "tag": p.Listener.ID + "~shadowtls",
			"version": shadow.Version, "detour": p.Listener.ID,
			"listen": c.Host, "listen_port": c.Port}
		if shadow.HandshakeHost != "" {
			outer["handshake"] = map[string]any{"server": shadow.HandshakeHost, "server_port": shadow.HandshakePort}
		}
		if shadow.WildcardSNI != "" && shadow.WildcardSNI != "off" {
			outer["wildcard_sni"] = shadow.WildcardSNI
		}
		if len(shadow.HandshakeTargets) != 0 {
			targets := make(map[string]any, len(shadow.HandshakeTargets))
			for _, target := range shadow.HandshakeTargets {
				targets[strings.ToLower(target.ServerName)] = map[string]any{"server": target.Host, "server_port": target.Port}
			}
			outer["handshake_for_server_name"] = targets
		}
		for _, field := range []string{"disable_tcp_keep_alive", "tcp_fast_open", "tcp_keep_alive", "tcp_keep_alive_interval"} {
			if value, ok := inbound[field]; ok {
				outer[field] = value
				delete(inbound, field)
			}
		}
		switch shadow.Version {
		case 2:
			outer["password"] = shadow.Password
		case 3:
			outer["users"] = []any{map[string]any{"name": p.Listener.ID, "password": shadow.Password}}
			if shadow.Strict {
				outer["strict_mode"] = true
			}
		}
		inbound["listen"], inbound["listen_port"], inbound["network"] = "127.0.0.1", 0, "tcp"
		inbounds = []any{outer, inbound}
	}
	if inactive {
		// Without users, sing-box can accept anonymous traffic or the shared Shadowsocks key.
		inbounds = []any{}
	}
	dns := map[string]any{"servers": []any{map[string]any{"type": "local", "tag": "rw-system-dns"}}, "final": "rw-system-dns"}
	dns["servers"] = append(dns["servers"].([]any), openVPNServers...)
	if openVPNDefaultDNS != "" {
		dns["final"] = openVPNDefaultDNS
	}
	config := map[string]any{"log": map[string]any{"level": "warn"}, "inbounds": inbounds, "outbounds": outs, "dns": dns, "route": route}
	if len(endpoints) > 0 {
		config["endpoints"] = endpoints
	}
	log := config["log"].(map[string]any)
	if p.Instance.LogLevel == "none" {
		log["disabled"] = true
	} else if p.Instance.LogLevel != "" {
		log["level"] = p.Instance.LogLevel
	}
	if p.Instance.LogTimestamp {
		log["timestamp"] = true
	}
	if p.Instance.DNSClientSubnet != "" {
		config["dns"].(map[string]any)["client_subnet"] = p.Instance.DNSClientSubnet
	}
	if refresh := p.Instance.DNSCacheRefresh; refresh.Enabled {
		options := map[string]any{"enabled": true}
		if refresh.StaleSeconds != 0 {
			options["timeout"] = fmt.Sprintf("%ds", refresh.StaleSeconds)
		}
		config["dns"].(map[string]any)["optimistic"] = options
	}
	if p.Instance.DNSCacheDisabled {
		config["dns"].(map[string]any)["disable_cache"] = true
	}
	if p.Instance.DNSCacheDisableExpire {
		config["dns"].(map[string]any)["disable_expire"] = true
	}
	if p.Instance.DNSCacheCapacity != 0 {
		config["dns"].(map[string]any)["cache_capacity"] = p.Instance.DNSCacheCapacity
	}
	if upstream := p.Instance.DNSUpstream; upstream.Address != "" {
		transport := upstream.Transport
		if transport == "" {
			transport = "udp"
		}
		server := map[string]any{"type": transport, "tag": "rw-system-dns", "server": upstream.Address}
		if transport == "http3" {
			server["type"] = "h3"
		}
		if upstream.Port != 0 {
			server["server_port"] = upstream.Port
		}
		if has([]string{"tls", "https", "quic", "http3"}, transport) {
			tlsOptions := map[string]any{"enabled": true, "server_name": upstream.Address}
			if upstream.ServerName != "" {
				tlsOptions["server_name"] = strings.TrimSuffix(upstream.ServerName, ".")
			}
			server["tls"] = tlsOptions
		}
		if upstream.Path != "" {
			server["path"] = upstream.Path
		}
		dns := config["dns"].(map[string]any)
		servers := dns["servers"].([]any)
		replaced := false
		for index, existing := range servers {
			if current, ok := existing.(map[string]any); ok && current["tag"] == "rw-system-dns" {
				servers[index] = server
				replaced = true
				break
			}
		}
		if !replaced {
			servers = append(servers, server)
		}
		dns["servers"] = servers
		switch upstream.AddressFamily {
		case "ipv4", "ipv6":
			dns["strategy"] = upstream.AddressFamily + "_only"
		case "prefer-ipv4", "prefer-ipv6":
			dns["strategy"] = strings.Replace(upstream.AddressFamily, "-", "_", 1)
		}
	}
	cache := p.Instance.Cache
	if cache.Mode == "enabled" || (cache.Mode == "" || cache.Mode == "auto") && remote {
		file := map[string]any{"enabled": true}
		if cache.StoreDNS {
			file["store_dns"] = true
		}
		if cache.ID != "" {
			file["cache_id"] = cache.ID
		}
		config["experimental"] = map[string]any{"cache_file": file}
	}
	if ntp := p.Instance.NTP; ntp.Server != "" {
		options := map[string]any{"enabled": true, "server": ntp.Server}
		if ntp.Port != 0 {
			options["server_port"] = ntp.Port
		}
		if ntp.IntervalSeconds != 0 {
			options["interval"] = fmt.Sprintf("%ds", ntp.IntervalSeconds)
		}
		config["ntp"] = options
	}
	return config, nil
}
