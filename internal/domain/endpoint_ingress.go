package domain

import (
	"fmt"
	"net"
	"net/netip"
	"strings"
)

const (
	DefaultEndpointIngressID = "default"
	IngressTLSModeInherit    = "inherit"
	IngressTLSModeEdge       = "edge"
)

// EndpointIngress describes one dialable network entrance reaching a
// ManagedEndpoint (for example, direct server IP, a CDN/reverse-proxy domain
// terminating outer TLS, an IPv6 alias, or a private transit address).
// Both client entry (Hop 0) and inter-core transit (Hop i>=1) reference a
// target hop uniformly as an (endpointId, ingressId) 2-tuple.
type EndpointIngress struct {
	ID            string `json:"id"`
	Name          string `json:"name,omitempty"`
	Host          string `json:"host,omitempty"`
	Port          int    `json:"port,omitempty"`
	TLSMode       string `json:"tlsMode,omitempty"`
	ServerName    string `json:"serverName,omitempty"`
	TransportHost string `json:"transportHost,omitempty"`
}

// ResolvedEndpointIngress is the effective dialable projection of one
// EndpointIngress after resolving inherited Host/Port defaults.
type ResolvedEndpointIngress struct {
	ID            string `json:"id"`
	Name          string `json:"name"`
	Builtin       bool   `json:"builtin,omitempty"`
	Host          string `json:"host"`
	Port          int    `json:"port"`
	TLSMode       string `json:"tlsMode,omitempty"`
	ServerName    string `json:"serverName,omitempty"`
	TransportHost string `json:"transportHost,omitempty"`
}

// IsLoopbackListenHost reports whether host is localhost or a loopback IP.
func IsLoopbackListenHost(host string) bool {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" {
		return false
	}
	if strings.EqualFold(trimmed, "localhost") {
		return true
	}
	if addr, err := netip.ParseAddr(trimmed); err == nil {
		return addr.Unmap().IsLoopback()
	}
	return false
}

// IsWildcardListenHost reports whether host is empty or an unspecified bind address.
func IsWildcardListenHost(host string) bool {
	trimmed := strings.TrimSpace(host)
	if trimmed == "" || trimmed == "0.0.0.0" || trimmed == "::" {
		return true
	}
	if addr, err := netip.ParseAddr(trimmed); err == nil {
		return addr.IsUnspecified()
	}
	return false
}

// DefaultEndpointDialHost resolves the default dial host for a listener given
// its bind address and owning Host.Address.
func DefaultEndpointDialHost(listenHost, serverAddress string) string {
	trimmedListen := strings.TrimSpace(listenHost)
	trimmedServer := strings.TrimSpace(serverAddress)
	if !IsWildcardListenHost(trimmedListen) {
		if IsLoopbackListenHost(trimmedListen) && trimmedServer != "" && !IsLoopbackListenHost(trimmedServer) {
			return trimmedServer
		}
		return trimmedListen
	}
	return trimmedServer
}

// EndpointHasDefaultIngressWithServer reports whether the listener exposes its
// built-in "default" direct ingress. A listener bound to loopback on a
// non-loopback server (e.g. 127.0.0.1 behind Nginx/Cloudflare Tunnel on a VPS)
// suppresses the unreachable direct ingress automatically.
func EndpointHasDefaultIngressWithServer(endpoint ManagedEndpoint, serverAddress string) bool {
	if endpoint.DisableDefaultIngress {
		return false
	}
	if IsLoopbackListenHost(endpoint.Connection.Host) && strings.TrimSpace(serverAddress) != "" && !IsLoopbackListenHost(serverAddress) {
		return false
	}
	return true
}

func transportSupportsHTTPRequestHost(t *TransportOptions) bool {
	if t == nil {
		return false
	}
	switch t.Type {
	case "ws", "httpupgrade", "xhttp", "http":
		return true
	case "tcp":
		return t.TCPHTTPHeader
	default:
		return false
	}
}

func validateEndpointIngresses(endpoint ManagedEndpoint) error {
	if len(endpoint.Ingresses) > 32 {
		return fmt.Errorf("at most 32 custom endpoint ingresses may be configured")
	}
	if endpoint.DisableDefaultIngress && len(endpoint.Ingresses) == 0 {
		return fmt.Errorf("disabling the default endpoint ingress requires at least one custom ingress")
	}
	seen := make(map[string]bool, len(endpoint.Ingresses))
	c := endpoint.Connection
	for idx, ing := range endpoint.Ingresses {
		if !ValidID(ing.ID) {
			return fmt.Errorf("ingresses[%d]: valid ingress id required", idx)
		}
		if ing.ID == DefaultEndpointIngressID {
			return fmt.Errorf("ingresses[%d]: ingress id %q is reserved for the built-in default ingress", idx, DefaultEndpointIngressID)
		}
		if seen[ing.ID] {
			return fmt.Errorf("ingresses[%d]: duplicate ingress id %q", idx, ing.ID)
		}
		seen[ing.ID] = true

		if len(ing.Name) > 128 || strings.ContainsAny(ing.Name, "\r\n\x00") {
			return fmt.Errorf("ingresses[%d]: invalid ingress name", idx)
		}
		if ing.Host != "" {
			if strings.TrimSpace(ing.Host) != ing.Host || IsWildcardListenHost(ing.Host) {
				return fmt.Errorf("ingresses[%d]: ingress host must be a specific hostname or IP address", idx)
			}
			if err := ValidateConnection(Connection{Protocol: "socks", Host: ing.Host, Port: 443}); err != nil {
				return fmt.Errorf("ingresses[%d]: invalid ingress host: %w", idx, err)
			}
		}
		if ing.Port < 0 || ing.Port > 65535 {
			return fmt.Errorf("ingresses[%d]: ingress port must be between 1 and 65535 (or 0 to inherit)", idx)
		}
		switch ing.TLSMode {
		case "", IngressTLSModeInherit:
		case IngressTLSModeEdge:
			switch c.Protocol {
			case "vless", "vmess", "trojan", "http", "anytls", "naive":
			default:
				return fmt.Errorf("ingresses[%d]: edge TLS termination is not supported for %s listeners", idx, c.Protocol)
			}
			if (c.TLS != nil && c.TLS.Reality != nil) || endpoint.Reality != nil {
				return fmt.Errorf("ingresses[%d]: edge TLS termination cannot wrap a REALITY listener", idx)
			}
			if endpoint.ShadowTLS != nil {
				return fmt.Errorf("ingresses[%d]: edge TLS termination cannot wrap a ShadowTLS listener", idx)
			}
		default:
			return fmt.Errorf("ingresses[%d]: unsupported ingress tlsMode %q", idx, ing.TLSMode)
		}
		if ing.ServerName != "" {
			if len(ing.ServerName) > 253 || strings.TrimSpace(ing.ServerName) != ing.ServerName || strings.ContainsAny(ing.ServerName, " /\t\r\n\x00:?#[]@") {
				return fmt.Errorf("ingresses[%d]: invalid ingress serverName", idx)
			}
			if ing.TLSMode != IngressTLSModeEdge && (c.TLS == nil || !c.TLS.Enabled) && endpoint.ShadowTLS == nil {
				return fmt.Errorf("ingresses[%d]: serverName override requires listener TLS or edge TLS mode", idx)
			}
		}
		if ing.TransportHost != "" {
			if len(ing.TransportHost) > 253 || strings.TrimSpace(ing.TransportHost) != ing.TransportHost || strings.ContainsAny(ing.TransportHost, " /\t\r\n\x00") {
				return fmt.Errorf("ingresses[%d]: invalid ingress transportHost", idx)
			}
			if !transportSupportsHTTPRequestHost(c.Transport) {
				return fmt.Errorf("ingresses[%d]: transportHost override requires an HTTP-based transport (ws, httpupgrade, xhttp, http)", idx)
			}
		}
	}
	return nil
}

// ListEffectiveEndpointIngresses returns all dialable ingresses of endpoint in
// deterministic order (built-in "default" first when enabled, followed by custom ingresses).
func ListEffectiveEndpointIngresses(endpoint ManagedEndpoint, serverAddress string) []ResolvedEndpointIngress {
	defaultHost := DefaultEndpointDialHost(endpoint.Connection.Host, serverAddress)
	out := make([]ResolvedEndpointIngress, 0, 1+len(endpoint.Ingresses))
	if EndpointHasDefaultIngressWithServer(endpoint, serverAddress) {
		out = append(out, ResolvedEndpointIngress{
			ID:      DefaultEndpointIngressID,
			Name:    "默认直连",
			Builtin: true,
			Host:    defaultHost,
			Port:    endpoint.Connection.Port,
			TLSMode: IngressTLSModeInherit,
		})
	}
	for _, ing := range endpoint.Ingresses {
		host := strings.TrimSpace(ing.Host)
		if host == "" {
			host = defaultHost
		}
		port := ing.Port
		if port == 0 {
			port = endpoint.Connection.Port
		}
		mode := ing.TLSMode
		if mode == "" {
			mode = IngressTLSModeInherit
		}
		name := strings.TrimSpace(ing.Name)
		if name == "" {
			if host != "" && port > 0 {
				name = fmt.Sprintf("%s:%d", host, port)
			} else {
				name = ing.ID
			}
		}
		out = append(out, ResolvedEndpointIngress{
			ID:            ing.ID,
			Name:          name,
			Builtin:       false,
			Host:          host,
			Port:          port,
			TLSMode:       mode,
			ServerName:    ing.ServerName,
			TransportHost: ing.TransportHost,
		})
	}
	return out
}

// ResolveEndpointIngress selects the effective ingress for (endpoint, ingressID).
// When ingressID is empty, it selects "default" if available, or auto-selects
// the sole custom ingress when exactly one effective ingress exists.
func ResolveEndpointIngress(endpoint ManagedEndpoint, serverAddress string, ingressID string) (ResolvedEndpointIngress, error) {
	epLabel := strings.TrimSpace(endpoint.Name)
	if epLabel == "" {
		epLabel = endpoint.ID
	}
	list := ListEffectiveEndpointIngresses(endpoint, serverAddress)
	if len(list) == 0 {
		return ResolvedEndpointIngress{}, fmt.Errorf("监听端点「%s」没有可用的接入入口（绑定本地回环或禁用默认直连时，请先为端点添加自定义接入入口）", epLabel)
	}
	trimmedID := strings.TrimSpace(ingressID)
	var selected *ResolvedEndpointIngress
	if trimmedID == "" {
		if list[0].ID == DefaultEndpointIngressID || len(list) == 1 {
			selected = &list[0]
		} else {
			return ResolvedEndpointIngress{}, fmt.Errorf("监听端点「%s」配置了多个自定义接入入口，请明确选择其中一个接入入口", epLabel)
		}
	} else {
		for i := range list {
			if list[i].ID == trimmedID {
				selected = &list[i]
				break
			}
		}
		if selected == nil {
			return ResolvedEndpointIngress{}, fmt.Errorf("监听端点「%s」不存在所选接入入口 %q", epLabel, trimmedID)
		}
	}
	if strings.TrimSpace(selected.Host) == "" {
		return ResolvedEndpointIngress{}, fmt.Errorf("监听端点「%s」的接入入口「%s」缺少有效连接地址，请先填写服务器地址或入口地址", epLabel, selected.Name)
	}
	if selected.Port < 1 || selected.Port > 65535 {
		return ResolvedEndpointIngress{}, fmt.Errorf("监听端点「%s」的接入入口「%s」缺少有效端口", epLabel, selected.Name)
	}
	return *selected, nil
}

// ApplyEndpointIngressToConnection projects a listener Connection into a
// client/outbound dial Connection using the resolved EndpointIngress overrides.
func ApplyEndpointIngressToConnection(base Connection, ing ResolvedEndpointIngress) Connection {
	c := base
	if ing.Host != "" {
		c.Host = ing.Host
	}
	if ing.Port > 0 {
		c.Port = ing.Port
	}
	if c.Transport != nil && (c.Transport.TCPHTTPStatus != 0 || len(c.Transport.TCPHTTPResponseHeaders) != 0 || len(c.Transport.TCPHTTPResponseHeaderValues) != 0) {
		tr := *c.Transport
		tr.TCPHTTPStatus = 0
		tr.TCPHTTPResponseHeaders = nil
		tr.TCPHTTPResponseHeaderValues = nil
		c.Transport = &tr
	}
	if ing.TLSMode == IngressTLSModeEdge {
		tlsOpts := TLSOptions{Enabled: true}
		if c.TLS != nil {
			tlsOpts.ALPN = append([]string(nil), c.TLS.ALPN...)
			tlsOpts.Fingerprint = c.TLS.Fingerprint
		}
		sni := strings.TrimSpace(ing.ServerName)
		if sni == "" && c.Host != "" && net.ParseIP(c.Host) == nil {
			sni = c.Host
		}
		tlsOpts.ServerName = sni
		c.TLS = &tlsOpts
	} else if ing.ServerName != "" && c.TLS != nil && c.TLS.Enabled {
		tlsOpts := *c.TLS
		tlsOpts.ServerName = ing.ServerName
		c.TLS = &tlsOpts
	}
	if ing.TransportHost != "" && c.Transport != nil {
		tr := *c.Transport
		if tr.Type == "tcp" && tr.TCPHTTPHeader {
			tr.Host = ""
			if len(tr.Headers) > 0 {
				headers := make(map[string]string, len(tr.Headers)+1)
				hostUpdated := false
				for k, v := range tr.Headers {
					if strings.EqualFold(k, "Host") {
						headers[k] = ing.TransportHost
						hostUpdated = true
					} else {
						headers[k] = v
					}
				}
				if !hostUpdated {
					headers["Host"] = ing.TransportHost
				}
				tr.Headers = headers
			} else {
				headerValues := make(map[string][]string, len(tr.TCPHTTPRequestHeaderValues)+1)
				hostUpdated := false
				for k, v := range tr.TCPHTTPRequestHeaderValues {
					if strings.EqualFold(k, "Host") {
						headerValues[k] = []string{ing.TransportHost}
						hostUpdated = true
					} else {
						headerValues[k] = append([]string(nil), v...)
					}
				}
				if !hostUpdated {
					headerValues["Host"] = []string{ing.TransportHost}
				}
				tr.TCPHTTPRequestHeaderValues = headerValues
			}
		} else {
			if len(tr.HTTPHosts) > 0 {
				tr.HTTPHosts = []string{ing.TransportHost}
				tr.Host = ""
			} else {
				tr.Host = ing.TransportHost
			}
			if len(tr.Headers) > 0 {
				headers := make(map[string]string, len(tr.Headers))
				for k, v := range tr.Headers {
					if strings.EqualFold(k, "Host") {
						headers[k] = ing.TransportHost
					} else {
						headers[k] = v
					}
				}
				tr.Headers = headers
			}
			if len(tr.TCPHTTPRequestHeaderValues) > 0 {
				headerValues := make(map[string][]string, len(tr.TCPHTTPRequestHeaderValues))
				for k, v := range tr.TCPHTTPRequestHeaderValues {
					if strings.EqualFold(k, "Host") {
						headerValues[k] = []string{ing.TransportHost}
					} else {
						headerValues[k] = append([]string(nil), v...)
					}
				}
				tr.TCPHTTPRequestHeaderValues = headerValues
			}
		}
		c.Transport = &tr
	}
	return c
}

// ResolveEndpointIngressConnection resolves (endpoint, serverAddress, ingressID)
// into a ready-to-dial client/transit Connection and its ResolvedEndpointIngress.
func ResolveEndpointIngressConnection(endpoint ManagedEndpoint, serverAddress string, ingressID string) (Connection, ResolvedEndpointIngress, error) {
	resolved, err := ResolveEndpointIngress(endpoint, serverAddress, ingressID)
	if err != nil {
		return Connection{}, ResolvedEndpointIngress{}, err
	}
	return ApplyEndpointIngressToConnection(endpoint.Connection, resolved), resolved, nil
}
