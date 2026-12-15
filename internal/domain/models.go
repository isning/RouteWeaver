// Package domain contains core-neutral configuration contracts. No core SDK or persistence imports belong here.
package domain

import (
	"encoding/base64"
	"fmt"
	"net/netip"
	"regexp"
	"strings"
	"time"
)

type Node struct {
	TUIC           *TUICOptions      `json:"tuic,omitempty"`
	Hysteria2      *Hysteria2Options `json:"hysteria2,omitempty"`
	CoreID         string            `json:"coreId,omitempty"`
	CoreVersion    string            `json:"coreVersion,omitempty"`
	Status         string            `json:"status"`
	ID             string            `json:"id"`
	Name           string            `json:"name"`
	Host           string            `json:"host"`
	Port           int               `json:"port"`
	Protocol       string            `json:"protocol"`
	Username       string            `json:"username,omitempty"`
	Password       string            `json:"password,omitempty"`
	Method         string            `json:"method,omitempty"`
	Region         string            `json:"region,omitempty"`
	Tags           []string          `json:"tags,omitempty"`
	UUID           string            `json:"uuid,omitempty"`
	Flow           string            `json:"flow,omitempty"`
	VMessSecurity  string            `json:"vmessSecurity,omitempty"`
	PacketEncoding string            `json:"packetEncoding,omitempty"`
	TLS            *TLSOptions       `json:"tls,omitempty"`
	Transport      *TransportOptions `json:"transport,omitempty"`
	Outbound       *ServerConnector  `json:"outbound,omitempty"`
}
type User struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Email      string `json:"email,omitempty"`
	Enabled    bool   `json:"enabled"`
	QuotaBytes int64  `json:"quotaBytes"`
	UsedBytes  int64  `json:"usedBytes"`
}
type Route struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Hops         []string `json:"hops"`
	Engine       string   `json:"engine"`
	UserIDs      []string `json:"userIds"`
	NameTemplate string   `json:"nameTemplate,omitempty"`
}
type Artifact struct {
	Path     string `json:"path"`
	Content  string `json:"content"`
	Encoding string `json:"encoding,omitempty"`
}
type Revision struct {
	NativeChecked bool       `json:"nativeChecked"`
	ID            string     `json:"id"`
	RouteID       string     `json:"routeId"`
	Engine        string     `json:"engine"`
	Status        string     `json:"status"`
	CreatedAt     time.Time  `json:"createdAt"`
	Artifacts     []Artifact `json:"artifacts"`
	Digest        string     `json:"digest"`
}
type Capability struct {
	ID        string   `json:"id"`
	Name      string   `json:"name"`
	Protocols []string `json:"protocols"`
	MaxHops   int      `json:"maxHops"` // zero means no adapter-imposed structural limit
}

var idPattern = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$`)

func ValidID(s string) bool { return idPattern.MatchString(s) }
func ValidateNode(n Node) error {
	if !ValidID(n.ID) || strings.TrimSpace(n.Name) == "" {
		return fmt.Errorf("node id and name required")
	}
	if n.Outbound != nil {
		sc := n.ToServerConnector()
		if sc.Via == n.ID {
			return fmt.Errorf("outbound via cannot reference itself")
		}
		special := 0
		if sc.WireGuard != nil {
			special++
		}
		if sc.OpenVPN != nil {
			special++
		}
		if sc.OpenConnect != nil {
			special++
		}
		if sc.Tailscale != nil {
			special++
		}
		if special > 1 {
			return fmt.Errorf("outbound cannot combine multiple tunnel endpoint configurations")
		}
		if sc.OpenVPNDNS != nil && sc.OpenVPN == nil {
			return fmt.Errorf("OpenVPN DNS options require OpenVPN settings")
		}
		if sc.WireGuard != nil {
			if sc.Connection.Protocol != "" && sc.Connection.Protocol != "wireguard" {
				return fmt.Errorf("WireGuard settings require WireGuard protocol")
			}
			return ValidateWireGuard(*sc.WireGuard)
		}
		if sc.OpenVPN != nil || sc.Connection.Protocol == "openvpn" {
			if sc.OpenVPN == nil || sc.Connection.Protocol != "openvpn" {
				return fmt.Errorf("OpenVPN outbound requires OpenVPN protocol and settings")
			}
			return ValidateClientEndpointConnection(ClientEndpoint{
				Connection: sc.Connection,
				OpenVPN:    sc.OpenVPN,
				OpenVPNDNS: sc.OpenVPNDNS,
			})
		}
		if sc.OpenConnect != nil || sc.Connection.Protocol == "openconnect" {
			if sc.OpenConnect == nil || sc.Connection.Protocol != "openconnect" {
				return fmt.Errorf("OpenConnect outbound requires OpenConnect protocol and settings")
			}
			if err := ValidateConnection(sc.Connection); err != nil {
				return err
			}
			if sc.OpenConnect.Server == "" {
				return fmt.Errorf("OpenConnect server URL required")
			}
			if sc.OpenConnect.AllowInsecureCrypto || sc.OpenConnect.TLS.Insecure {
				return fmt.Errorf("OpenConnect insecure TLS and crypto options are unsupported")
			}
			return nil
		}
		if sc.Tailscale != nil || sc.Connection.Protocol == "tailscale" {
			if sc.Tailscale == nil || sc.Connection.Protocol != "tailscale" {
				return fmt.Errorf("Tailscale outbound requires Tailscale protocol and settings")
			}
			return ValidateConnection(sc.Connection)
		}
		return ValidateConnection(sc.Connection)
	}
	if n.Port < 1 || n.Port > 65535 {
		return fmt.Errorf("port must be 1–65535")
	}
	if !validNodeHost(n.Host) {
		return fmt.Errorf("host must be a hostname or IP, not a URL")
	}
	if n.Protocol != "hysteria2" && n.Hysteria2 != nil {
		return fmt.Errorf("Hysteria2 options require Hysteria2 protocol")
	}
	if n.Protocol != "tuic" && n.TUIC != nil {
		return fmt.Errorf("TUIC options require TUIC protocol")
	}
	if n.Protocol == "http" && n.TLS != nil {
		return ValidateConnection(n.ConnectionValue())
	}
	if n.Protocol != "tuic" && n.Protocol != "vless" && n.Protocol != "trojan" && n.Protocol != "vmess" && n.Protocol != "hysteria2" && n.Protocol != "anytls" && (n.VMessSecurity != "" || n.UUID != "" || n.Flow != "" || n.PacketEncoding != "" || n.TLS != nil || n.Transport != nil) {
		return fmt.Errorf("protocol does not accept VLESS security or transport fields")
	}
	switch n.Protocol {
	case "vless", "trojan", "vmess", "hysteria2", "anytls", "tuic":
		return ValidateConnection(n.ConnectionValue())
	case "socks4", "socks4a":
		if n.Password != "" || n.Method != "" || strings.ContainsRune(n.Username, 0) {
			return fmt.Errorf("SOCKS4 accepts only a user ID")
		}
	case "socks", "http", "mixed":
		if n.Method != "" {
			return fmt.Errorf("%s does not accept a cipher method", n.Protocol)
		}
		if (n.Username == "") != (n.Password == "") {
			return fmt.Errorf("%s username and password must be supplied together", n.Protocol)
		}
		if n.Protocol != "socks" && strings.ContainsAny(n.Username, ":\r\n\x00") {
			return fmt.Errorf("HTTP proxy username contains an invalid character")
		}
		if strings.ContainsAny(n.Username, "\r\n\x00") || strings.ContainsAny(n.Password, "\r\n\x00") {
			return fmt.Errorf("%s credentials contain an invalid character", n.Protocol)
		}
	case "shadowsocks":
		if n.Username != "" {
			return fmt.Errorf("Shadowsocks does not accept a username")
		}
		if n.Password == "" {
			return fmt.Errorf("Shadowsocks password required")
		}
		switch n.Method {
		case "aes-128-gcm", "aes-256-gcm", "chacha20-ietf-poly1305":
		case "2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm", "2022-blake3-chacha20-poly1305":
			keys := strings.Split(n.Password, ":")
			if len(keys) > 2 || (len(keys) == 2 && ShadowsocksUserKeySize(n.Method) == 0) {
				return fmt.Errorf("unsupported Shadowsocks key chain")
			}
			size := 32
			if n.Method == "2022-blake3-aes-128-gcm" {
				size = 16
			}
			for _, value := range keys {
				key, err := base64.StdEncoding.Strict().DecodeString(value)
				if err != nil || len(key) != size || base64.StdEncoding.EncodeToString(key) != value {
					return fmt.Errorf("Shadowsocks 2022 requires a base64-encoded %d-byte key", size)
				}
			}
		default:
			return fmt.Errorf("unsupported Shadowsocks cipher")
		}
	default:
		return fmt.Errorf("unsupported protocol %q", n.Protocol)
	}
	return nil
}
func validNodeHost(host string) bool {
	if host == "" || strings.ContainsAny(host, "/\\?#@[],;") ||
		strings.IndexFunc(host, func(r rune) bool { return r <= 0x20 || r == 0x7f }) >= 0 {
		return false
	}
	if strings.Contains(host, ":") {
		addr, err := netip.ParseAddr(host)
		if err != nil || addr.Zone() != "" {
			return false
		}
	}
	return true
}

func ValidateRoute(r Route, nodes []Node) error {
	if !ValidID(r.ID) || strings.TrimSpace(r.Name) == "" {
		return fmt.Errorf("route id and name required")
	}
	if len(r.Hops) < 1 {
		return fmt.Errorf("routes require at least one endpoint")
	}
	seen := map[string]bool{}
	index := map[string]Node{}
	for _, n := range nodes {
		if _, ok := index[n.ID]; ok {
			return fmt.Errorf("duplicate endpoint identity %s", n.ID)
		}
		index[n.ID] = n
	}
	for _, id := range r.Hops {
		if seen[id] {
			return fmt.Errorf("route contains cycle at %s", id)
		}
		seen[id] = true
		n, ok := index[id]
		if !ok {
			return fmt.Errorf("node %s does not exist", id)
		}
		if err := ValidateNode(n); err != nil {
			return fmt.Errorf("node %s: %w", id, err)
		}
	}
	return nil
}
func SubscriptionName(r Route, nodes []Node) (string, error) {
	name := r.NameTemplate
	if name == "" {
		name = "{route} · {region}"
	}
	region := "unknown"
	for _, n := range nodes {
		if len(r.Hops) > 0 && n.ID == r.Hops[len(r.Hops)-1] && n.Region != "" {
			region = n.Region
		}
	}
	name = strings.NewReplacer("{route}", r.Name, "{region}", region, "{engine}", r.Engine, "{id}", r.ID).Replace(name)
	if strings.ContainsAny(name, "{}\n\r") {
		return "", fmt.Errorf("name template has unknown placeholders or newlines")
	}
	if len(name) > 200 {
		return "", fmt.Errorf("subscription name too long")
	}
	return name, nil
}

// ConnectionValue adapts the legacy conflated Node DTO without promoting it to
// a host/core-instance identity in the new domain model.
func (n Node) ConnectionValue() Connection {
	return Connection{Host: n.Host, Port: n.Port, Protocol: n.Protocol, Username: n.Username, Password: n.Password, Method: n.Method, UUID: n.UUID, Flow: n.Flow, PacketEncoding: n.PacketEncoding, VMessSecurity: n.VMessSecurity, TLS: n.TLS, Transport: n.Transport, Hysteria2: n.Hysteria2, TUIC: n.TUIC}
}

// ToServerConnector adapts a global external endpoint Node into a ServerConnector
// that any managed core can materialize as an outbound when referenced by a route.
func (n Node) ToServerConnector() ServerConnector {
	if n.Outbound != nil {
		sc := *n.Outbound
		sc.ID = n.ID
		if strings.TrimSpace(n.Name) != "" {
			sc.Name = n.Name
		}
		return sc
	}
	return ServerConnector{
		ID:         n.ID,
		Name:       n.Name,
		Connection: n.ConnectionValue(),
	}
}
