package domain

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

type DeploymentIdentity struct {
	NodeID          string `json:"nodeId"`
	InstanceID      string `json:"instanceId"`
	EnrollmentEpoch string `json:"enrollmentEpoch"`
	AdapterID       string `json:"adapterId"`
	CoreVersion     string `json:"coreVersion"`
	Generation      uint64 `json:"generation,string"`
	RevisionID      string `json:"revisionId"`
	OperationID     string `json:"operationId"`
	Digest          string `json:"digest"`
}

// PublishedManifest is written immutably for a queued target. A saved draft or
// the existence of this record alone never establishes applied credentials.
type PublishedManifest struct {
	PolicyExpiresAt time.Time          `json:"policyExpiresAt"`
	DeploymentID    string             `json:"deploymentId"`
	Fingerprint     string             `json:"fingerprint"`
	PathRevisions   map[string]string  `json:"pathRevisions,omitempty"`
	Identity        DeploymentIdentity `json:"identity"`
	Program         ServerProgram      `json:"program"`
	Programs        []ServerProgram    `json:"programs,omitempty"`
	Routes          []PublishedRoute   `json:"routes"`
}

// ListenerManifests projects a process revision into listener-scoped views.
func (m PublishedManifest) ListenerManifests() []PublishedManifest {
	if len(m.Programs) == 0 {
		return []PublishedManifest{m}
	}
	listeners := make([]PublishedManifest, 0, len(m.Programs))
	for _, program := range m.Programs {
		view := m
		view.Program = program
		view.Programs = nil
		listeners = append(listeners, view)
	}
	return listeners
}

func listenerHasFixedUserCredential(connection Connection) bool {
	return connection.UUID != "" || connection.Username != "" || connection.Password != "" && connection.Protocol != "snell"
}

// ValidateListenerCredentialOwnership rejects account credentials stored on a
// shared listener. SS2022 and Snell listener passwords are shared endpoint
// keys; user identity keys remain in principals.
func ValidateListenerCredentialOwnership(endpoint ManagedEndpoint) error {
	connection := endpoint.Connection
	if endpoint.Authentication != "principals" {
		if listenerHasFixedUserCredential(connection) {
			return fmt.Errorf("listener user credentials must be assigned to individual users")
		}
		return nil
	}
	if connection.Protocol == "shadowsocks" {
		if connection.UUID != "" || connection.Username != "" || connection.Password != "" && ShadowsocksUserKeySize(connection.Method) == 0 {
			return fmt.Errorf("listener user credentials must be assigned to individual users")
		}
		return nil
	}
	if connection.Protocol == "snell" {
		if connection.UUID != "" || connection.Username != "" || connection.Flow != "" {
			return fmt.Errorf("listener user credentials must be assigned to individual users")
		}
		return validatePrincipalListenerAuth(connection)
	}
	if connection.UUID != "" || connection.Username != "" || connection.Password != "" || connection.Flow != "" {
		return fmt.Errorf("listener user credentials must be assigned to individual users")
	}
	return nil
}

// ValidateManagedEndpoint validates listener inventory. Principal listeners
// cannot be exported as client connections without a particular principal.
func validateShadowTLSListener(endpoint ManagedEndpoint) error {
	shadow := endpoint.ShadowTLS
	if shadow == nil {
		return nil
	}
	if endpoint.Connection.Protocol != "shadowsocks" || endpoint.Connection.TLS != nil ||
		endpoint.UDP != nil || endpoint.CertificateID != "" || endpoint.Reality != nil {
		return fmt.Errorf("ShadowTLS wrapping requires a Shadowsocks listener without separate TLS or UDP socket settings")
	}
	switch shadow.WildcardSNI {
	case "", "off":
	case "authed", "all":
		if shadow.Version != 3 {
			return fmt.Errorf("ShadowTLS wildcard SNI requires version 3")
		}
	default:
		return fmt.Errorf("invalid ShadowTLS wildcard SNI mode")
	}
	host, port := shadow.HandshakeHost, shadow.HandshakePort
	if shadow.WildcardSNI == "all" && host == "" && port == 0 {
		host, port = "localhost", 443 // Validate the common version and credential fields.
	}
	opts := Connection{Protocol: "shadowtls", Host: host, Port: port,
		ShadowTLSVersion: shadow.Version, Password: shadow.Password, TLS: &TLSOptions{Enabled: true, ServerName: shadow.ServerName}}
	if err := ValidateConnection(opts); err != nil {
		return err
	}
	if len(shadow.HandshakeTargets) != 0 && shadow.Version == 1 {
		return fmt.Errorf("ShadowTLS SNI handshake targets require version 2 or 3")
	}
	seen := make(map[string]bool, len(shadow.HandshakeTargets))
	for _, target := range shadow.HandshakeTargets {
		name := strings.ToLower(target.ServerName)
		if len(name) > 253 || !dnsHostPattern.MatchString(name) || net.ParseIP(name) != nil || seen[name] {
			return fmt.Errorf("ShadowTLS handshake targets require unique DNS server names")
		}
		if err := ValidateNode(Node{ID: "handshake", Name: "handshake", Host: target.Host, Port: target.Port, Protocol: "socks"}); err != nil {
			return fmt.Errorf("ShadowTLS handshake target: %w", err)
		}
		seen[name] = true
	}
	if shadow.Strict && shadow.Version != 3 {
		return fmt.Errorf("ShadowTLS strict mode requires version 3")
	}
	return nil
}

func validateAnyTLSPaddingScheme(endpoint ManagedEndpoint) error {
	scheme := endpoint.AnyTLSPaddingScheme
	if len(scheme) == 0 {
		return nil
	}
	if endpoint.Connection.Protocol != "anytls" {
		return fmt.Errorf("padding scheme requires an AnyTLS listener")
	}
	if len(strings.Join(scheme, "\n")) > 65535 {
		return fmt.Errorf("AnyTLS padding scheme exceeds the protocol frame size")
	}
	seen := make(map[string]bool, len(scheme))
	for index, line := range scheme {
		invalid := fmt.Errorf("invalid AnyTLS padding scheme at line %d", index+1)
		key, value, ok := strings.Cut(line, "=")
		if !ok || seen[key] {
			return invalid
		}
		seen[key] = true
		if key == "stop" {
			if _, err := strconv.ParseUint(value, 10, 32); err != nil {
				return invalid
			}
			continue
		}
		packet, err := strconv.ParseUint(key, 10, 32)
		if err != nil || strconv.FormatUint(packet, 10) != key {
			return invalid
		}
		for _, part := range strings.Split(value, ",") {
			if part == "c" {
				continue
			}
			min, max, ok := strings.Cut(part, "-")
			low, lowErr := strconv.ParseUint(min, 10, 16)
			high, highErr := strconv.ParseUint(max, 10, 16)
			if !ok || lowErr != nil || highErr != nil || low == 0 || high == 0 || low > high {
				return invalid
			}
		}
	}
	if !seen["stop"] {
		return fmt.Errorf("AnyTLS padding scheme requires a stop value")
	}
	return nil
}

func validQUICInitialPacketSize(size int) bool {
	return size == 0 || size >= 1200 && size <= 1452
}

func validateHysteria2ListenerOptions(endpoint ManagedEndpoint) error {
	o := endpoint.Hysteria2
	if o == nil {
		return nil
	}
	if endpoint.Connection.Protocol != "hysteria2" {
		return fmt.Errorf("Hysteria2 listener options require Hysteria2 protocol")
	}
	if err := validateHysteria2BBRProfile(o.BBRProfile); err != nil {
		return err
	}
	if m := o.Masquerade; m != nil {
		switch m.Type {
		case "file":
			if len(m.Directory) == 0 || len(m.Directory) > 4096 || strings.TrimSpace(m.Directory) != m.Directory || strings.ContainsAny(m.Directory, "\r\n\x00") {
				return fmt.Errorf("Hysteria2 file masquerade requires a valid directory path")
			}
			if m.URL != "" || m.RewriteHost || m.StatusCode != 0 || len(m.Headers) != 0 || m.Content != "" {
				return fmt.Errorf("Hysteria2 file masquerade does not accept proxy or string fields")
			}
		case "proxy":
			parsed, err := url.Parse(m.URL)
			if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || strings.ContainsAny(m.URL, "\r\n\x00") {
				return fmt.Errorf("Hysteria2 proxy masquerade requires an HTTP or HTTPS URL")
			}
			if m.Directory != "" || m.StatusCode != 0 || len(m.Headers) != 0 || m.Content != "" {
				return fmt.Errorf("Hysteria2 proxy masquerade does not accept file or string fields")
			}
		case "string":
			if m.Directory != "" || m.URL != "" || m.RewriteHost {
				return fmt.Errorf("Hysteria2 string masquerade does not accept file or proxy fields")
			}
			if m.StatusCode != 0 && (m.StatusCode < 100 || m.StatusCode > 599) {
				return fmt.Errorf("Hysteria2 string masquerade status code must be between 100 and 599")
			}
			if len(m.Headers) > 32 {
				return fmt.Errorf("Hysteria2 string masquerade has too many response headers")
			}
			seenHeaders := map[string]bool{}
			headerSize := 0
			for key, value := range m.Headers {
				lower := strings.ToLower(key)
				if key == "" || !naiveHeaderName.MatchString(key) || seenHeaders[lower] || strings.ContainsAny(value, "\r\n\x00") {
					return fmt.Errorf("Hysteria2 string masquerade contains an invalid or duplicate response header")
				}
				seenHeaders[lower] = true
				headerSize += len(key) + len(value)
			}
			if headerSize > 8192 {
				return fmt.Errorf("Hysteria2 string masquerade response headers exceed size limit")
			}
		default:
			return fmt.Errorf("Hysteria2 masquerade type must be file, proxy or string")
		}
	}
	if r := o.Realm; r != nil {
		parsed, err := url.Parse(r.ServerURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || strings.ContainsAny(r.ServerURL, "\r\n\x00") {
			return fmt.Errorf("Hysteria2 realm requires a valid HTTP or HTTPS server URL")
		}
		if strings.ContainsAny(r.Token, "\r\n\x00") || len(r.RealmID) > 256 || strings.ContainsAny(r.RealmID, "\r\n\x00") {
			return fmt.Errorf("Hysteria2 realm token or identifier contains invalid characters")
		}
		if r.IPVersion != 0 && r.IPVersion != 4 && r.IPVersion != 6 {
			return fmt.Errorf("Hysteria2 realm IP version must be 0, 4 or 6")
		}
		if listenAddr, err := netip.ParseAddr(endpoint.Connection.Host); err == nil {
			unmapped := listenAddr.Unmap()
			if r.IPVersion == 6 && unmapped.Is4() || r.IPVersion == 4 && unmapped.Is6() && !unmapped.IsUnspecified() {
				return fmt.Errorf("Hysteria2 realm IP version conflicts with listener bind address")
			}
		}
		if len(r.STUNServers) > 32 {
			return fmt.Errorf("Hysteria2 realm accepts at most 32 STUN servers")
		}
		for _, stunServer := range r.STUNServers {
			if stunServer == "" || len(stunServer) > 256 || strings.TrimSpace(stunServer) != stunServer || strings.ContainsAny(stunServer, " \t\r\n\x00") {
				return fmt.Errorf("Hysteria2 realm STUN server entry is invalid")
			}
		}
		if pm := r.PortMapping; pm != nil {
			if !pm.Enabled && (pm.Timeout != "" || pm.Lifetime != "") {
				return fmt.Errorf("Hysteria2 realm port mapping durations require port mapping to be enabled")
			}
			for _, dur := range []string{pm.Timeout, pm.Lifetime} {
				if dur == "" {
					continue
				}
				d, err := time.ParseDuration(dur)
				if err != nil || d <= 0 {
					return fmt.Errorf("Hysteria2 realm port mapping timeout and lifetime must be positive durations")
				}
			}
		}
		if len(r.HTTPClient) > 128 || strings.TrimSpace(r.HTTPClient) != r.HTTPClient || strings.ContainsAny(r.HTTPClient, " \t\r\n\x00") {
			return fmt.Errorf("Hysteria2 realm HTTP client reference is invalid")
		}
		if res := r.STUNDomainResolver; res != nil {
			if res.Server == "" || len(res.Server) > 128 || strings.TrimSpace(res.Server) != res.Server || strings.ContainsAny(res.Server, " \t\r\n\x00") {
				return fmt.Errorf("Hysteria2 realm STUN domain resolver requires a DNS server tag")
			}
			switch res.Strategy {
			case "", "as_is", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only":
			default:
				return fmt.Errorf("Hysteria2 realm STUN domain resolver strategy is unsupported")
			}
			if res.Timeout != "" {
				d, err := time.ParseDuration(res.Timeout)
				if err != nil || d <= 0 {
					return fmt.Errorf("Hysteria2 realm STUN domain resolver timeout must be a positive duration")
				}
			}
			if res.ClientSubnet != "" {
				prefix, err := netip.ParsePrefix(res.ClientSubnet)
				if err != nil || prefix != prefix.Masked() {
					return fmt.Errorf("Hysteria2 realm STUN domain resolver client subnet must be a canonical CIDR")
				}
			}
		}
	}
	return nil
}

var singBoxTagPattern = regexp.MustCompile(`^[a-zA-Z0-9._-]{1,128}$`)

func validateACMEDomainList(domains []string) error {
	if len(domains) == 0 || len(domains) > 32 {
		return fmt.Errorf("certificate provider requires between 1 and 32 domains")
	}
	seen := map[string]bool{}
	for _, domainName := range domains {
		lower := strings.TrimSuffix(strings.ToLower(domainName), ".")
		isWildcard := strings.HasPrefix(lower, "*.")
		candidate := strings.TrimPrefix(lower, "*.")
		if domainName == "" || len(lower) > 253 || strings.TrimSpace(domainName) != domainName ||
			strings.ContainsAny(domainName, " /\t\r\n\x00:?#[]@") || net.ParseIP(candidate) != nil ||
			(isWildcard && !strings.Contains(candidate, ".")) ||
			!dnsKeywordPattern.MatchString(candidate) || seen[lower] {
			return fmt.Errorf("certificate provider domain %q must be a unique valid DNS hostname", domainName)
		}
		seen[lower] = true
	}
	return nil
}

func validateInboundTLSAdvancedOptions(endpoint ManagedEndpoint) error {
	c := endpoint.Connection
	if c.TLS != nil && c.TLS.HasSingBoxAdvancedOptions() {
		return fmt.Errorf("outbound TLS tuning options belong on client connections, not listeners")
	}
	if endpoint.TLSKernelTX || endpoint.TLSKernelRX {
		if c.TLS == nil || !c.TLS.Enabled ||
			c.Protocol == "hysteria" || c.Protocol == "hysteria2" || c.Protocol == "tuic" ||
			(c.Transport != nil && (c.Transport.Type == "quic" || c.Transport.Type == "mkcp" || c.Transport.Type == "xhttp")) {
			return fmt.Errorf("listener kernel TLS requires a TCP-based TLS listener")
		}
	}
	if len(endpoint.TLSClientPublicKeySHA256) > 0 {
		if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil {
			return fmt.Errorf("listener client certificate SHA-256 pinning requires ordinary TLS")
		}
		if endpoint.TLSClientCAPEM != "" {
			return fmt.Errorf("listener client certificate CA PEM and public key SHA-256 pins are mutually exclusive")
		}
		if len(endpoint.TLSClientPublicKeySHA256) > 32 {
			return fmt.Errorf("at most 32 listener client certificate SHA-256 pins may be configured")
		}
		switch endpoint.TLSClientAuth {
		case "", TLSClientAuthOptional, TLSClientAuthRequired:
		default:
			return fmt.Errorf("unsupported listener client certificate authentication mode")
		}
		seen := map[string]bool{}
		for _, pin := range endpoint.TLSClientPublicKeySHA256 {
			decoded, err := base64.StdEncoding.Strict().DecodeString(pin)
			if err != nil || len(decoded) != sha256.Size || base64.StdEncoding.EncodeToString(decoded) != pin || seen[pin] {
				return fmt.Errorf("listener client certificate pins must be unique base64-encoded 32-byte SHA-256 values")
			}
			seen[pin] = true
		}
	}
	if !endpoint.HasTLSCertificateProvider() {
		return nil
	}
	if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil {
		return fmt.Errorf("TLS certificate provider requires ordinary listener TLS")
	}
	if endpoint.TLSCertificateProvider != "" && endpoint.TLSCertificateProviderConfig != nil {
		return fmt.Errorf("choose either a shared certificate provider tag or an inline certificate provider configuration")
	}
	if endpoint.CertificateID != "" {
		return fmt.Errorf("TLS certificate provider and static platform certificate are mutually exclusive")
	}
	if endpoint.TLSCertificateProvider != "" {
		if !singBoxTagPattern.MatchString(endpoint.TLSCertificateProvider) {
			return fmt.Errorf("invalid TLS certificate provider tag")
		}
		return nil
	}
	cfg := endpoint.TLSCertificateProviderConfig
	if len(cfg.HTTPClient) > 128 || strings.TrimSpace(cfg.HTTPClient) != cfg.HTTPClient || strings.ContainsAny(cfg.HTTPClient, " \t\r\n\x00") {
		return fmt.Errorf("invalid TLS certificate provider HTTP client reference")
	}
	for _, s := range []string{cfg.DataDirectory, cfg.DefaultServerName, cfg.Email, cfg.Provider, cfg.AccountKey, cfg.Profile, cfg.APIToken, cfg.OriginCAKey, cfg.Endpoint} {
		if strings.ContainsAny(s, "\r\n\x00") {
			return fmt.Errorf("TLS certificate provider settings contain invalid control characters")
		}
	}
	switch cfg.Type {
	case "acme":
		if cfg.APIToken != "" || cfg.OriginCAKey != "" || cfg.RequestType != "" || cfg.RequestedValidity != 0 || cfg.Endpoint != "" {
			return fmt.Errorf("ACME certificate provider does not accept Cloudflare Origin CA or Tailscale fields")
		}
		if err := validateACMEDomainList(cfg.Domain); err != nil {
			return err
		}
		switch cfg.KeyType {
		case "", "ed25519", "p256", "p384", "rsa2048", "rsa4096":
		default:
			return fmt.Errorf("unsupported ACME key type")
		}
		if cfg.AlternativeHTTPPort < 0 || cfg.AlternativeHTTPPort > 65535 || cfg.AlternativeTLSPort < 0 || cfg.AlternativeTLSPort > 65535 {
			return fmt.Errorf("ACME alternative challenge ports must be between 0 and 65535")
		}
		if eab := cfg.ExternalAccount; eab != nil {
			if eab.KeyID == "" || eab.MACKey == "" || strings.TrimSpace(eab.KeyID) != eab.KeyID || strings.ContainsAny(eab.KeyID+eab.MACKey, "\r\n\x00") {
				return fmt.Errorf("ACME external account requires non-empty key ID and MAC key")
			}
		}
		if dns01 := cfg.DNS01Challenge; dns01 != nil {
			for _, dur := range []string{dns01.TTL, dns01.PropagationDelay, dns01.PropagationTimeout} {
				if dur == "" {
					continue
				}
				d, err := time.ParseDuration(dur)
				if err != nil || d <= 0 {
					return fmt.Errorf("ACME DNS-01 challenge durations must be positive")
				}
			}
			for _, r := range dns01.Resolvers {
				if r == "" || strings.TrimSpace(r) != r || strings.ContainsAny(r, " \t\r\n\x00") {
					return fmt.Errorf("ACME DNS-01 resolver entry is invalid")
				}
			}
			for _, s := range []string{dns01.OverrideDomain, dns01.AccessKeyID, dns01.AccessKeySecret, dns01.RegionID, dns01.SecurityToken, dns01.APIToken, dns01.ZoneToken, dns01.Username, dns01.Password, dns01.Subdomain, dns01.ServerURL} {
				if strings.ContainsAny(s, "\r\n\x00") {
					return fmt.Errorf("ACME DNS-01 settings contain invalid control characters")
				}
			}
			hasAli := dns01.AccessKeyID != "" || dns01.AccessKeySecret != "" || dns01.RegionID != "" || dns01.SecurityToken != ""
			hasCF := dns01.APIToken != "" || dns01.ZoneToken != ""
			hasACMEDNS := dns01.Username != "" || dns01.Password != "" || dns01.Subdomain != "" || dns01.ServerURL != ""
			switch dns01.Provider {
			case "alidns":
				if dns01.AccessKeyID == "" || dns01.AccessKeySecret == "" || hasCF || hasACMEDNS {
					return fmt.Errorf("ACME AliDNS challenge requires access key credentials without other provider fields")
				}
			case "cloudflare":
				if dns01.APIToken == "" || hasAli || hasACMEDNS {
					return fmt.Errorf("ACME Cloudflare DNS-01 challenge requires an API token without other provider fields")
				}
			case "acmedns":
				parsed, err := url.Parse(dns01.ServerURL)
				if dns01.Username == "" || dns01.Password == "" || dns01.Subdomain == "" || err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || hasAli || hasCF {
					return fmt.Errorf("ACME-DNS challenge requires credentials, subdomain and server URL without other provider fields")
				}
			default:
				return fmt.Errorf("ACME DNS-01 challenge provider must be alidns, cloudflare or acmedns")
			}
		}
		return nil
	case "cloudflare-origin-ca":
		if cfg.DefaultServerName != "" || cfg.Email != "" || cfg.Provider != "" || cfg.AccountKey != "" ||
			cfg.DisableHTTPChallenge || cfg.DisableTLSALPNChallenge || cfg.AlternativeHTTPPort != 0 ||
			cfg.AlternativeTLSPort != 0 || cfg.ExternalAccount != nil || cfg.DNS01Challenge != nil ||
			cfg.KeyType != "" || cfg.Profile != "" || cfg.Endpoint != "" {
			return fmt.Errorf("Cloudflare Origin CA provider does not accept ACME or Tailscale fields")
		}
		if err := validateACMEDomainList(cfg.Domain); err != nil {
			return err
		}
		if cfg.APIToken == "" && cfg.OriginCAKey == "" {
			return fmt.Errorf("Cloudflare Origin CA provider requires an API token or Origin CA key")
		}
		if cfg.RequestType != "" && cfg.RequestType != "origin-rsa" && cfg.RequestType != "origin-ecc" {
			return fmt.Errorf("Cloudflare Origin CA request type must be origin-rsa or origin-ecc")
		}
		switch cfg.RequestedValidity {
		case 0, 7, 30, 90, 365, 730, 1095, 5475:
		default:
			return fmt.Errorf("unsupported Cloudflare Origin CA requested validity")
		}
		return nil
	case "tailscale":
		if len(cfg.Domain) > 0 || cfg.DataDirectory != "" || cfg.DefaultServerName != "" || cfg.Email != "" ||
			cfg.Provider != "" || cfg.AccountKey != "" || cfg.DisableHTTPChallenge || cfg.DisableTLSALPNChallenge ||
			cfg.AlternativeHTTPPort != 0 || cfg.AlternativeTLSPort != 0 || cfg.ExternalAccount != nil ||
			cfg.DNS01Challenge != nil || cfg.KeyType != "" || cfg.Profile != "" || cfg.APIToken != "" ||
			cfg.OriginCAKey != "" || cfg.RequestType != "" || cfg.RequestedValidity != 0 || cfg.HTTPClient != "" {
			return fmt.Errorf("Tailscale certificate provider accepts only the Tailscale endpoint tag")
		}
		if !singBoxTagPattern.MatchString(cfg.Endpoint) {
			return fmt.Errorf("Tailscale certificate provider requires a valid endpoint tag")
		}
		return nil
	default:
		return fmt.Errorf("TLS certificate provider type must be acme, cloudflare-origin-ca or tailscale")
	}
}

func validateHysteriaListenerOptions(endpoint ManagedEndpoint) error {
	o := endpoint.Hysteria
	if o == nil {
		return nil
	}
	if endpoint.Connection.Protocol != "hysteria" {
		return fmt.Errorf("Hysteria listener options require Hysteria v1 protocol")
	}
	if o.IdleTimeoutSeconds < 0 || o.IdleTimeoutSeconds > 86400 || o.KeepAlivePeriodSeconds < 0 || o.KeepAlivePeriodSeconds > 86400 ||
		o.StreamReceiveWindow < 0 || o.StreamReceiveWindow > 1<<30 || o.ConnectionReceiveWindow < 0 || o.ConnectionReceiveWindow > 1<<30 ||
		o.MaxConcurrentStreams < 0 || o.MaxConcurrentStreams > 65535 || !validQUICInitialPacketSize(o.InitialPacketSize) {
		return fmt.Errorf("invalid Hysteria v1 listener limits")
	}
	return nil
}

func validateHysteria2BBRProfile(profile string) error {
	switch profile {
	case "", "standard", "conservative", "aggressive":
		return nil
	default:
		return fmt.Errorf("invalid Hysteria2 BBR profile")
	}
}

func validateTUICListenerOptions(endpoint ManagedEndpoint) error {
	options := endpoint.TUIC
	if options == nil {
		return nil
	}
	if endpoint.Connection.Protocol != "tuic" {
		return fmt.Errorf("TUIC listener options require TUIC protocol")
	}
	if !validQUICInitialPacketSize(options.InitialPacketSize) {
		return fmt.Errorf("TUIC initial packet size must be between 1200 and 1452 bytes")
	}
	for _, setting := range []struct{ name, value string }{
		{"authentication timeout", options.AuthTimeout},
		{"heartbeat", options.Heartbeat},
	} {
		if setting.value == "" {
			continue
		}
		duration, err := time.ParseDuration(setting.value)
		if err != nil || duration <= 0 {
			return fmt.Errorf("TUIC %s must be a positive duration", setting.name)
		}
	}
	return nil
}

func validateManagedEndpointNonCredentialOptions(endpoint ManagedEndpoint) error {
	if err := validateAnyTLSPaddingScheme(endpoint); err != nil {
		return err
	}
	if err := validateHysteria2ListenerOptions(endpoint); err != nil {
		return err
	}
	if err := validateInboundTLSAdvancedOptions(endpoint); err != nil {
		return err
	}
	if err := validateHysteriaListenerOptions(endpoint); err != nil {
		return err
	}
	if err := validateTUICListenerOptions(endpoint); err != nil {
		return err
	}
	if err := validateShadowTLSListener(endpoint); err != nil {
		return err
	}
	if err := validateEndpointIngresses(endpoint); err != nil {
		return err
	}
	if o := endpoint.Connection.Snell; o != nil && (o.Network != "" || o.Reuse || o.ObfsHost != "") {
		return fmt.Errorf("Snell network, reuse and obfuscation host are outbound settings")
	}
	if endpoint.Connection.UDPOverTCPVersion != 0 {
		return fmt.Errorf("UDP-over-TCP is an outbound connection option")
	}
	if endpoint.Connection.Multiplex != nil {
		return fmt.Errorf("listener multiplex belongs on the listener, not its connection")
	}
	return ValidateListenerTransport(endpoint.Connection)
}

func ValidateManagedEndpoint(endpoint ManagedEndpoint) error {
	if err := ValidateListenerCredentialOwnership(endpoint); err != nil {
		return err
	}
	if err := validateManagedEndpointNonCredentialOptions(endpoint); err != nil {
		return err
	}
	if endpoint.Authentication == "" {
		if endpoint.Connection.Protocol == "hysteria" {
			return fmt.Errorf("Hysteria v1 listeners require per-user credentials")
		}
		if endpoint.Connection.Protocol == "snell" {
			return fmt.Errorf("%s listeners require independent user credentials", endpoint.Connection.Protocol)
		}
		if endpoint.Connection.Protocol == "shadowsocks" && strings.Contains(endpoint.Connection.Password, ":") {
			return fmt.Errorf("Shadowsocks listeners require one endpoint key")
		}
		return ValidateConnection(endpoint.Connection)
	}
	if endpoint.Authentication != "principals" {
		return fmt.Errorf("unsupported endpoint authentication model")
	}
	c := endpoint.Connection
	if err := validatePrincipalListenerAuth(c); err != nil || c.Protocol == "shadowsocks" || c.Protocol == "snell" {
		return err
	}
	uuid, password := PrincipalCredentialFields(c.Protocol)
	sample := PrincipalCredential{}
	if uuid {
		sample.UUID = "00000000-0000-4000-8000-000000000000"
	}
	if password {
		sample.Password = "validation-only"
	}
	if PrincipalUsesUsername(c.Protocol) {
		sample.Username = "validation-only"
	}
	_, err := ConnectionWithPrincipalCredential(c, sample)
	return err
}

// ResolvePublishedPrincipal checks an immutable manifest, never a mutable
// draft. The caller must independently prove that the exact manifest Identity
// is currently observed on every endpoint in the returned route.
// ErrPublishedPrincipalNotInManifest distinguishes a valid manifest that does
// not yet contain the requested credential from an invalid manifest/connection.
var ErrPublishedPrincipalNotInManifest = errors.New("credential principal is not in the applied revision")

func ResolvePublishedPrincipal(manifest PublishedManifest, subject, account, routeID, version string) (Connection, PublishedRoute, error) {
	var route PublishedRoute
	for _, v := range manifest.Routes {
		if v.ID == routeID {
			route = v
			break
		}
	}
	var entry *ServerProgram
	for _, listener := range manifest.ListenerManifests() {
		if listener.Program.Listener.ID == route.Path.Entry {
			if entry != nil {
				return Connection{}, route, fmt.Errorf("applied route entry is ambiguous")
			}
			entry = &listener.Program
		}
	}
	ownerMatch := route.DeploymentID == manifest.DeploymentID
	if len(manifest.PathRevisions) > 0 {
		ownerMatch = manifest.PathRevisions[route.ID] != ""
	}
	if route.ID == "" || !ownerMatch || entry == nil {
		return Connection{}, route, fmt.Errorf("applied route entry mismatch")
	}
	for _, principal := range entry.Principals {
		if principal.SubjectID == subject && principal.AccountID == account && principal.RouteID == routeID && principal.CredentialVersion == version {
			programs := manifest.Programs
			if len(programs) == 0 {
				programs = []ServerProgram{manifest.Program}
			}
			c, err := PublicPrincipalConnectionForPrograms(route, entry.Listener, programs, principal)
			return c, route, err
		}
	}
	return Connection{}, route, ErrPublishedPrincipalNotInManifest
}

// DestinationPolicy controls user-requested final destinations, not the
// administrator's connector dial addresses. Missing policy denies private and
// special targets. Exceptions are explicit CIDRs, never a global off switch.
