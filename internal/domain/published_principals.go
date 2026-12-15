package domain

import (
	"bytes"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/pem"
	"fmt"
	"net/netip"
	"strings"
)

// PublishedRoute is a stable service-facing identity for a managed server path.
// It is not a client chain and never contains transit authentication material.
type PublishedRoute struct {
	ID             string              `json:"id"`
	Name           string              `json:"name"`
	DeploymentID   string              `json:"deploymentId"`
	Path           RoutePath           `json:"path"`
	EndpointIDs    []string            `json:"endpointIds"`
	Hops           []PublishedRouteHop `json:"hops,omitempty"`
	EntryIngressID string              `json:"entryIngressId,omitempty"`
	PublicHost     string              `json:"publicHost"`
	PublicPort     int                 `json:"publicPort"`
}

// PrincipalCredential is deliberately separate from listener transport/security.
type PrincipalCredential struct {
	UUID     string `json:"uuid,omitempty"`
	Password string `json:"password,omitempty"`
	Username string `json:"username,omitempty"`
	Flow     string `json:"flow,omitempty"`
}

// PrincipalUsesUsername reports whether a user credential has a username.
func PrincipalUsesUsername(protocol string) bool {
	return protocol == "socks" || protocol == "http" || protocol == "mixed"
}

func PrincipalCredentialFields(protocol string) (uuid, password bool) {
	switch protocol {
	case "vless", "vmess":
		return true, false
	case "trojan", "hysteria", "hysteria2", "anytls", "socks", "http", "mixed", "shadowsocks", "snell":
		return false, true
	case "tuic":
		return true, true
	default:
		return false, false
	}
}

// ShadowsocksUserKeySize is the key size for the supported SS2022 identity-header ciphers.
func ShadowsocksUserKeySize(method string) int {
	switch method {
	case "2022-blake3-aes-128-gcm":
		return 16
	case "2022-blake3-aes-256-gcm":
		return 32
	default:
		return 0
	}
}

func validatePrincipalListenerAuth(c Connection) error {
	uuid, password := PrincipalCredentialFields(c.Protocol)
	if (!uuid && !password) || c.UUID != "" || c.Flow != "" || c.Username != "" {
		return fmt.Errorf("invalid principal listener authentication")
	}
	if c.Protocol == "snell" {
		if c.Snell == nil || c.Snell.UserKey != "" || c.Snell.Network != "" || c.Snell.Reuse || c.Snell.ObfsHost != "" {
			return fmt.Errorf("Snell listener requires an endpoint key and independent user credentials")
		}
		return ValidateConnection(c)
	}
	if c.Protocol == "shadowsocks" {
		if ShadowsocksUserKeySize(c.Method) == 0 || strings.Contains(c.Password, ":") {
			return fmt.Errorf("Shadowsocks user credentials require an SS2022 AES cipher and one endpoint key")
		}
		return ValidateConnection(c)
	}
	if c.Password != "" || c.Method != "" {
		return fmt.Errorf("listener authentication and principals are mutually exclusive")
	}
	return nil
}

// ConnectionWithPrincipalCredential projects a listener's client-dial settings
// with one account's credentials. It is shared by public delivery and managed
// transit bindings; callers must keep the credential bound to that account.
func ConnectionWithPrincipalCredential(c Connection, credential PrincipalCredential) (Connection, error) {
	uuid, password := PrincipalCredentialFields(c.Protocol)
	username := PrincipalUsesUsername(c.Protocol)
	if !uuid && !password {
		return Connection{}, fmt.Errorf("listener protocol %q does not support per-user credentials", c.Protocol)
	}
	if uuid != (credential.UUID != "") || password != (credential.Password != "") || username != (credential.Username != "") || (c.Protocol != "vless" && credential.Flow != "") {
		return Connection{}, fmt.Errorf("credential fields do not match listener protocol %q (UUID required=%t supplied=%t, password required=%t supplied=%t, username required=%t supplied=%t)", c.Protocol, uuid, credential.UUID != "", password, credential.Password != "", username, credential.Username != "")
	}
	if c.Protocol == "shadowsocks" {
		if err := validatePrincipalListenerAuth(c); err != nil {
			return Connection{}, err
		}
		if credential.Password == c.Password || strings.Contains(credential.Password, ":") {
			return Connection{}, fmt.Errorf("Shadowsocks requires a separate user key")
		}
		c.Password += ":" + credential.Password
	} else if c.Protocol == "snell" {
		if err := validatePrincipalListenerAuth(c); err != nil {
			return Connection{}, err
		}
		if credential.Password == c.Password {
			return Connection{}, fmt.Errorf("Snell requires a separate user key")
		}
		options := *c.Snell
		options.UserKey = credential.Password
		c.Snell = &options
	} else {
		c.UUID, c.Flow, c.Password, c.Username = credential.UUID, credential.Flow, credential.Password, credential.Username
	}
	return c, ValidateConnection(c)
}

// ServerPrincipal binds an opaque authenticated native identity to control-plane
// identities. Only administrator operations may create this mapping; no client
// supplied routing or account label is trusted by the managed runtime.
type ServerPrincipal struct {
	SubjectID         string              `json:"subjectId"`
	AccountID         string              `json:"accountId"`
	RouteID           string              `json:"routeId"`
	CredentialVersion string              `json:"credentialVersion"`
	Credential        PrincipalCredential `json:"credential"`
	Action            ActionRef           `json:"action"`
	PolicyRevision    string              `json:"policyRevision,omitempty"`
	CycleID           string              `json:"cycleId,omitempty"`
	TransitRelay      bool                `json:"transitRelay,omitempty"`
}

// ValidateServerListener keeps listener and user authentication separate.
// SS2022 uses the endpoint key as part of its per-user authentication.
// ManagedSingBoxVersion is the verified managed sing-box core version.
const ManagedSingBoxVersion = "1.14.4-rw1"

func ValidateServerListener(p ServerProgram) error {
	if p.Listener.Connection.Protocol == "hysteria" {
		if p.Instance.AdapterID != ServerAdapterManagedSingBox || p.Instance.Version != ManagedSingBoxVersion {
			return fmt.Errorf("Hysteria v1 listener requires a verified managed sing-box core")
		}
		if p.Listener.Authentication != "principals" {
			return fmt.Errorf("Hysteria v1 listener requires per-user credentials")
		}
		if !p.Listener.HasTLSCertificateProvider() && (p.TLS == nil || p.TLS.Reality != nil || p.TLS.CertificatePath == "" || p.TLS.KeyPath == "") {
			return fmt.Errorf("Hysteria v1 listener requires a platform TLS certificate")
		}
		if h := p.Listener.Connection.Hysteria; h != nil && (len(h.Network) > 0 || len(h.ServerPorts) > 0 || h.HopIntervalSeconds > 0) {
			return fmt.Errorf("Hysteria v1 network selection and port hopping are outbound-only")
		}
	}
	if err := validateManagedEndpointNonCredentialOptions(p.Listener); err != nil {
		return err
	}
	if p.Listener.ShadowTLS != nil && len(p.Principals) != 0 && p.Listener.Authentication != "principals" {
		return fmt.Errorf("ShadowTLS users require principal authentication")
	}
	c := p.Listener.Connection
	if c.TUIC != nil && c.TUIC.UDPRelayMode != "" {
		return fmt.Errorf("TUIC_RELAY_MODE_OUTBOUND_ONLY")
	}
	if h := c.Hysteria2; h != nil && (len(h.ServerPorts) > 0 || h.HopIntervalSeconds > 0) {
		return fmt.Errorf("HYSTERIA2_HOPPING_OUTBOUND_ONLY: listener uses a fixed port")
	}
	if p.Listener.Authentication != "" && p.Listener.Authentication != "principals" {
		return fmt.Errorf("unsupported listener authentication model")
	}
	if p.Listener.Authentication != "principals" && listenerHasFixedUserCredential(p.Listener.Connection) {
		return fmt.Errorf("listener user credentials must be assigned to individual users")
	}
	if len(p.Principals) > 1000 {
		return fmt.Errorf("principal count exceeds verified limit")
	}
	if len(p.Principals) == 0 {
		return ValidateManagedEndpoint(p.Listener)
	}
	if err := validatePrincipalListenerAuth(c); err != nil {
		return err
	}
	subjects, credentials := map[string]bool{}, map[string]bool{}
	for i, principal := range p.Principals {
		for _, id := range []string{principal.SubjectID, principal.AccountID, principal.RouteID, principal.CredentialVersion} {
			if !ValidID(id) {
				return fmt.Errorf("principals[%d]: stable identity required", i)
			}
		}
		kind, key := "uuid", strings.ToLower(principal.Credential.UUID)
		if key == "" {
			kind, key = "password", principal.Credential.Password
		}
		if PrincipalUsesUsername(c.Protocol) {
			kind, key = "username", principal.Credential.Username
		}
		key = kind + ":" + key
		if subjects[principal.SubjectID] || credentials[key] {
			return fmt.Errorf("principal subject or credential duplicated")
		}
		subjects[principal.SubjectID], credentials[key] = true, true
		if _, err := ConnectionWithPrincipalCredential(c, principal.Credential); err != nil {
			return fmt.Errorf("principals[%d]: %w", i, err)
		}
	}
	return nil
}

const DefaultMasquePath = "/.well-known/masque/ip/{target}/{ipproto}/"

func validateMasquePath(path string) error {
	if path == "" {
		return nil
	}
	if !strings.HasPrefix(path, "/") || len(path) > 1024 || strings.ContainsAny(path, "?#\\\x00") ||
		strings.IndexFunc(path, func(r rune) bool { return r <= 32 || r == 127 }) >= 0 ||
		strings.Count(path, "{target}") != 1 || strings.Count(path, "{ipproto}") != 1 {
		return fmt.Errorf("MASQUE path must be an absolute URI template containing {target} and {ipproto}")
	}
	return nil
}

func PublicPrincipalConnection(route PublishedRoute, listener ManagedEndpoint, principal ServerPrincipal) (Connection, error) {
	return publicPrincipalConnection(route, listener, nil, nil, nil, principal)
}

// PublicPrincipalConnectionForPrograms projects the child listener's protocol,
// transport and user credential while advertising the TLS configuration of its
// Xray TLS fallback ingress. The private certificate material remains on the
// server program and is never copied into a client connection.
func PublicPrincipalConnectionForPrograms(route PublishedRoute, listener ManagedEndpoint, programs []ServerProgram, principal ServerPrincipal) (Connection, error) {
	var ingress *ManagedEndpoint
	var ingressRule *ListenerFallback
	for i := range programs {
		candidate := programs[i].Listener
		defaultMatch := candidate.FallbackListenerID == listener.ID
		var matchingRules []ListenerFallback
		if !defaultMatch {
			for _, fallback := range candidate.Fallbacks {
				if fallback.TargetListenerID == listener.ID {
					matchingRules = append(matchingRules, fallback)
				}
			}
		}
		if !defaultMatch && len(matchingRules) == 0 {
			continue
		}
		if len(matchingRules) > 1 {
			return Connection{}, fmt.Errorf("published listener has multiple fallback selectors and cannot be represented by one client connection")
		}
		if ingress != nil {
			return Connection{}, fmt.Errorf("published listener has more than one TLS fallback ingress")
		}
		if candidate.Connection.TLS == nil || !candidate.Connection.TLS.Enabled || candidate.Connection.TLS.Reality != nil ||
			(candidate.Connection.Protocol != "vless" && candidate.Connection.Protocol != "trojan") ||
			(candidate.Connection.Transport != nil && candidate.Connection.Transport.Type != "tcp") {
			return Connection{}, fmt.Errorf("fallback ingress must be a TCP TLS VLESS or Trojan listener")
		}
		copy := candidate
		ingress = &copy
		if len(matchingRules) == 1 {
			rule := matchingRules[0]
			ingressRule = &rule
		}
	}
	var serverTLS *ServerTLSOptions
	targetID := listener.ID
	if ingress != nil {
		targetID = ingress.ID
	}
	for i := range programs {
		if programs[i].Listener.ID == targetID {
			serverTLS = programs[i].TLS
			break
		}
	}
	return publicPrincipalConnection(route, listener, ingress, ingressRule, serverTLS, principal)
}

func publicPrincipalConnection(route PublishedRoute, listener ManagedEndpoint, ingress *ManagedEndpoint, ingressRule *ListenerFallback, serverTLS *ServerTLSOptions, principal ServerPrincipal) (Connection, error) {
	if err := validateShadowTLSListener(listener); err != nil {
		return Connection{}, err
	}
	if listener.RequiresTLSClientCertificate() {
		return Connection{}, fmt.Errorf("published routes do not support listener client certificate authentication")
	}
	if ingress != nil && ingress.RequiresTLSClientCertificate() {
		return Connection{}, fmt.Errorf("published routes do not support fallback ingress client certificate authentication")
	}
	if err := ValidateListenerTransport(listener.Connection); err != nil {
		return Connection{}, err
	}
	if route.Path.Entry != listener.ID || principal.RouteID != route.ID {
		return Connection{}, fmt.Errorf("principal and published entry do not match")
	}
	var entryIngress *ResolvedEndpointIngress
	if route.EntryIngressID != "" && route.EntryIngressID != DefaultEndpointIngressID {
		var matched *EndpointIngress
		for i := range listener.Ingresses {
			if listener.Ingresses[i].ID == route.EntryIngressID {
				matched = &listener.Ingresses[i]
				break
			}
		}
		if matched == nil {
			return Connection{}, fmt.Errorf("published route entry ingress %q is missing from listener %q", route.EntryIngressID, listener.ID)
		}
		mode := matched.TLSMode
		if mode == "" {
			mode = IngressTLSModeInherit
		}
		entryIngress = &ResolvedEndpointIngress{
			ID:            matched.ID,
			Name:          matched.Name,
			Host:          route.PublicHost,
			Port:          route.PublicPort,
			TLSMode:       mode,
			ServerName:    matched.ServerName,
			TransportHost: matched.TransportHost,
		}
	}
	securityConnection := listener.Connection
	if ingress != nil {
		securityConnection.TLS = ingress.Connection.TLS
	}
	if entryIngress != nil {
		securityConnection = ApplyEndpointIngressToConnection(securityConnection, *entryIngress)
	}
	if PrincipalUsesUsername(listener.Connection.Protocol) && (securityConnection.TLS == nil || !securityConnection.TLS.Enabled) {
		address, err := netip.ParseAddr(route.PublicHost)
		if err != nil || !(address.IsPrivate() || address.IsLoopback()) {
			return Connection{}, fmt.Errorf("Unencrypted proxy credentials require a private or loopback entry address")
		}
	}
	if err := ValidatePublishedEntrySecurity(route, securityConnection); err != nil {
		return Connection{}, err
	}
	c := listener.Connection
	if ingress != nil {
		tlsOptions := *ingress.Connection.TLS
		if ingressRule != nil {
			if ingressRule.ServerName != "" {
				tlsOptions.ServerName = ingressRule.ServerName
			}
			if ingressRule.ALPN != "" || ingressRule.Path != "" {
				alpn := ingressRule.ALPN
				if alpn == "" {
					alpn = "http/1.1"
				}
				tlsOptions.ALPN = []string{alpn}
			}
		}
		c.TLS = &tlsOptions
	}
	if ingressRule != nil && ingressRule.Path != "" {
		switch {
		case c.Transport != nil && (c.Transport.Type == "ws" || c.Transport.Type == "httpupgrade"):
			transport := *c.Transport
			transport.Path = ingressRule.Path
			c.Transport = &transport
		case c.Transport != nil && c.Transport.Type == "tcp" && c.Transport.TCPHTTPHeader:
			transport := *c.Transport
			transport.TCPHTTPPath = ingressRule.Path
			c.Transport = &transport
		default:
			return Connection{}, fmt.Errorf("fallback path selector cannot be represented by the child listener transport")
		}
	}
	if entryIngress != nil {
		c = ApplyEndpointIngressToConnection(c, *entryIngress)
	}
	// The public connection uses this principal, plus the SS2022 endpoint key
	// when required by the client protocol. It never includes transit or TLS keys.
	c.Host, c.Port = route.PublicHost, route.PublicPort
	if c.Transport != nil && (c.Transport.TCPHTTPStatus != 0 || len(c.Transport.TCPHTTPResponseHeaders) != 0 || len(c.Transport.TCPHTTPResponseHeaderValues) != 0) {
		transport := *c.Transport
		transport.TCPHTTPStatus = 0
		transport.TCPHTTPResponseHeaders = nil
		transport.TCPHTTPResponseHeaderValues = nil
		c.Transport = &transport
	}
	echKeyPEM := listener.TLSECHKeyPEM
	if ingress != nil {
		echKeyPEM = ingress.TLSECHKeyPEM
	}
	if serverTLS != nil && serverTLS.CertificatePEM != "" && serverTLS.Reality == nil &&
		c.TLS != nil && c.TLS.Enabled && c.TLS.Reality == nil && c.TLS.CertFingerprint == "" &&
		(entryIngress == nil || entryIngress.TLSMode == "" || entryIngress.TLSMode == IngressTLSModeInherit) {
		if fp := SelfSignedCertSHA256(serverTLS.CertificatePEM); fp != "" {
			options := *c.TLS
			options.CertFingerprint = fp
			c.TLS = &options
		}
	}
	if echKeyPEM != "" && (c.Protocol == "vless" || c.Protocol == "vmess" || c.Protocol == "trojan" || c.Protocol == "naive") &&
		(entryIngress == nil || entryIngress.TLSMode == "" || entryIngress.TLSMode == IngressTLSModeInherit) {
		config, err := publicListenerECHConfig(echKeyPEM)
		if err != nil {
			return Connection{}, err
		}
		if c.TLS == nil {
			return Connection{}, fmt.Errorf("published ECH requires TLS")
		}
		options := *c.TLS
		options.ECHConfig = config
		c.TLS = &options
	}
	c.Username = ""
	if c.Protocol == "mixed" {
		c.Protocol = "http"
	}
	connection, err := ConnectionWithPrincipalCredential(c, principal.Credential)
	if err != nil {
		return Connection{}, err
	}
	if shadow := listener.ShadowTLS; shadow != nil {
		if listener.Authentication != "principals" {
			return Connection{}, fmt.Errorf("published ShadowTLS requires independent Shadowsocks 2022 credentials")
		}
		name := shadow.ServerName
		if entryIngress != nil && entryIngress.ServerName != "" {
			name = entryIngress.ServerName
		}
		if name == "" {
			name = shadow.HandshakeHost
		}
		if name == "" {
			return Connection{}, fmt.Errorf("published ShadowTLS with no default handshake target requires a server name")
		}
		connection.ShadowTLS = &ShadowTLSClient{Version: shadow.Version, Password: shadow.Password, ServerName: name}
		connection.UDPOverTCPVersion = 2
		return connection, ValidateConnection(connection)
	}
	return connection, nil
}

func publicListenerECHConfig(keyPEM string) (string, error) {
	block, rest := pem.Decode([]byte(keyPEM))
	if block == nil || block.Type != "ECH KEYS" || len(bytes.TrimSpace(rest)) != 0 {
		return "", fmt.Errorf("invalid listener ECH key")
	}
	remaining := block.Bytes
	list := make([]byte, 2)
	for len(remaining) != 0 {
		fields := [2][]byte{}
		for i := range fields {
			if len(remaining) < 2 {
				return "", fmt.Errorf("truncated listener ECH record")
			}
			size := int(binary.BigEndian.Uint16(remaining))
			if size == 0 || size > len(remaining)-2 {
				return "", fmt.Errorf("invalid listener ECH record length")
			}
			fields[i] = remaining[2 : 2+size]
			remaining = remaining[2+size:]
		}
		list = append(list, fields[1]...)
	}
	if len(list) <= 2 || len(list) > 16386 {
		return "", fmt.Errorf("invalid public ECH config size")
	}
	binary.BigEndian.PutUint16(list, uint16(len(list)-2))
	return base64.StdEncoding.EncodeToString(list), nil
}

// DeploymentIdentity is the immutable, secret-free deployment fence. Its JSON
// fields match the control protocol without making domain depend on transport.

// SelfSignedCertSHA256 returns the lowercase hex SHA-256 fingerprint of the
// leaf certificate in certPEM when that certificate is self-signed. Returns ""
// for CA-signed certificates or invalid PEM.
func SelfSignedCertSHA256(certPEM string) string {
	block, _ := pem.Decode([]byte(certPEM))
	if block == nil {
		return ""
	}
	leaf, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return ""
	}
	if leaf.Issuer.String() != leaf.Subject.String() {
		return ""
	}
	if err := leaf.CheckSignatureFrom(leaf); err != nil {
		return ""
	}
	sum := sha256.Sum256(leaf.Raw)
	return hex.EncodeToString(sum[:])
}
