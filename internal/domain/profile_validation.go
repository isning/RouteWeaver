package domain

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math"
	"net"
	"net/netip"
	"net/url"
	"path"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"golang.org/x/crypto/ssh"
)

func ValidatePublicECHConfig(value string) error {
	if len(value) > base64.StdEncoding.EncodedLen(16386) {
		return fmt.Errorf("public ECH config is too large")
	}
	raw, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(raw) < 6 || int(binary.BigEndian.Uint16(raw)) != len(raw)-2 {
		return fmt.Errorf("invalid public ECH config list")
	}
	for records := raw[2:]; len(records) != 0; {
		if len(records) < 4 {
			return fmt.Errorf("invalid public ECH config record")
		}
		size := int(binary.BigEndian.Uint16(records[2:]))
		if size == 0 || size > len(records)-4 {
			return fmt.Errorf("invalid public ECH config record length")
		}
		records = records[4+size:]
	}
	return nil
}

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

// Bound the work triggered by untrusted OpenSSH bcrypt parameters before
// parsing a key during validation, import or export.
func validateSSHPrivateKey(key, passphrase string) error {
	if passphrase == "" {
		_, err := ssh.ParsePrivateKey([]byte(key))
		return err
	}
	block, _ := pem.Decode([]byte(key))
	if block != nil && block.Type == "OPENSSH PRIVATE KEY" {
		const magic = "openssh-key-v1\x00"
		var header struct {
			Cipher  string
			KDF     string
			Options string
			Rest    []byte `ssh:"rest"`
		}
		var bcrypt struct {
			Salt   string
			Rounds uint32
		}
		if !strings.HasPrefix(string(block.Bytes), magic) ||
			ssh.Unmarshal(block.Bytes[len(magic):], &header) != nil ||
			header.KDF != "bcrypt" || len(header.Options) > 256 ||
			ssh.Unmarshal([]byte(header.Options), &bcrypt) != nil || bcrypt.Rounds > 64 {
			return fmt.Errorf("unsupported SSH private key encryption parameters")
		}
	}
	_, err := ssh.ParsePrivateKeyWithPassphrase([]byte(key), []byte(passphrase))
	return err
}

var dnsHostPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)+$`)
var dnsKeywordPattern = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?(?:\.[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?)*$`)

var naiveHeaderName = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")

var sshAlgorithmName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9@._+-]{0,127}$`)

const (
	MaxNaiveReceiveWindow = 1<<31 - 1
	// Cronet can allocate one engine per concurrent tunnel.
	MaxNaiveConcurrency = 64
)

func ValidateConnection(c Connection) error {
	if c.ShadowsocksPlugin != nil {
		plugin := c.ShadowsocksPlugin
		if c.Protocol != "shadowsocks" || plugin.Type != "obfs-local" || plugin.Mode != "http" ||
			len(plugin.Host) > 253 || plugin.Host != "" && net.ParseIP(plugin.Host) == nil &&
			!dnsHostPattern.MatchString(strings.TrimSuffix(strings.ToLower(plugin.Host), ".")) {
			return fmt.Errorf("unsupported Shadowsocks plugin settings")
		}
	}
	if c.Protocol == "masque" {
		return validateMasqueConnection(c)
	}
	if c.Masque != nil {
		return fmt.Errorf("MASQUE options require the MASQUE protocol")
	}
	if c.Protocol == "openvpn" {
		return validateOpenVPNClientConnection(c)
	}
	if c.Protocol == "openconnect" {
		if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
			return err
		}
		if !reflect.DeepEqual(c, Connection{Protocol: "openconnect", Host: c.Host, Port: c.Port}) {
			return fmt.Errorf("OpenConnect credentials and TLS options belong to its endpoint settings")
		}
		return nil
	}
	if c.Protocol == "tailscale" {
		if !reflect.DeepEqual(c, Connection{Protocol: "tailscale"}) {
			return fmt.Errorf("Tailscale settings belong to its endpoint configuration")
		}
		return nil
	}
	if c.ShadowTLS != nil {
		if c.Protocol != "shadowsocks" {
			return fmt.Errorf("ShadowTLS wrapping requires a Shadowsocks client")
		}
		if err := ValidateConnection(c.ShadowTLS.Connection(c.Host, c.Port)); err != nil {
			return err
		}
	}
	if c.Protocol == "shadowtls" {
		if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
			return err
		}
		if c.ShadowTLSVersion < 1 || c.ShadowTLSVersion > 3 ||
			c.ShadowTLSVersion == 1 && c.Password != "" || c.ShadowTLSVersion > 1 && c.Password == "" ||
			strings.ContainsAny(c.Password, "\r\n\x00") {
			return fmt.Errorf("ShadowTLS requires version 1, 2 or 3 and a password only for versions 2 and 3")
		}
		if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || c.TLS.ECHConfig != "" ||
			c.TLS.Fingerprint != "" || c.TLS.CertFingerprint != "" || len(c.TLS.ALPN) != 0 || c.TLS.HasSingBoxAdvancedOptions() || strings.ContainsAny(c.TLS.ServerName, " /\r\n\x00") {
			return fmt.Errorf("ShadowTLS requires ordinary verified TLS")
		}
		plain := Connection{Protocol: c.Protocol, Host: c.Host, Port: c.Port, Password: c.Password,
			TLS: c.TLS, ShadowTLSVersion: c.ShadowTLSVersion}
		if !reflect.DeepEqual(c, plain) {
			return fmt.Errorf("ShadowTLS connection contains unrelated protocol options")
		}
		return nil
	}
	if c.ShadowTLSVersion != 0 {
		return fmt.Errorf("ShadowTLS version requires the ShadowTLS protocol")
	}
	if (c.NaiveQUIC || c.NaiveQUICCongestionControl != "" || len(c.NaiveHeaders) != 0 || c.NaiveConcurrency != 0 || c.NaiveReceiveWindow != 0 || c.NaiveQUICSessionReceiveWindow != 0) && c.Protocol != "naive" {
		return fmt.Errorf("Naive options require Naive protocol")
	}
	if c.Protocol == "naive" {
		seen := make(map[string]bool, len(c.NaiveHeaders))
		for name, value := range c.NaiveHeaders {
			key := strings.ToLower(name)
			if !naiveHeaderName.MatchString(name) || strings.HasPrefix(key, "-") || seen[key] ||
				strings.ContainsAny(value, "\r\n\x00") {
				return fmt.Errorf("invalid or duplicate Naive request header")
			}
			switch key {
			case "host", "padding", "proxy-authorization", "connection", "upgrade", "content-length", "transfer-encoding", "te", "trailer", "keep-alive", "proxy-connection":
				return fmt.Errorf("Naive request header is managed by the core")
			}
			seen[key] = true
		}
		if c.NaiveConcurrency > MaxNaiveConcurrency {
			return fmt.Errorf("Naive concurrency exceeds %d tunnels", MaxNaiveConcurrency)
		}
		if c.NaiveReceiveWindow > MaxNaiveReceiveWindow || c.NaiveQUICSessionReceiveWindow > MaxNaiveReceiveWindow {
			return fmt.Errorf("Naive receive window exceeds %d bytes", MaxNaiveReceiveWindow)
		}
		if c.NaiveQUICSessionReceiveWindow != 0 && !c.NaiveQUIC {
			return fmt.Errorf("Naive session receive window requires QUIC")
		}
		switch c.NaiveQUICCongestionControl {
		case "":
		case "bbr", "bbr2", "cubic", "reno":
			if !c.NaiveQUIC {
				return fmt.Errorf("Naive outbound congestion control requires QUIC")
			}
		default:
			return fmt.Errorf("invalid Naive outbound QUIC congestion control")
		}
		if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
			return err
		}
		if c.Username == "" || c.Password == "" || strings.ContainsAny(c.Username, ":\r\n\x00") ||
			strings.ContainsAny(c.Password, "\r\n\x00") {
			return fmt.Errorf("Naive requires a username and password")
		}
		if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || c.TLS.Fingerprint != "" ||
			len(c.TLS.ALPN) > 0 || c.TLS.HasSingBoxAdvancedOptions() || strings.ContainsAny(c.TLS.ServerName, " /\r\n\x00") {
			return fmt.Errorf("Naive requires ordinary verified TLS without custom ALPN or fingerprint")
		}
		if err := validateCertFingerprint(c.TLS.CertFingerprint); err != nil {
			return err
		}
		if c.TLS.ECHConfig != "" {
			name := c.TLS.ServerName
			if name == "" {
				name = c.Host
			}
			name = strings.TrimSuffix(strings.ToLower(name), ".")
			if len(name) > 253 || !dnsHostPattern.MatchString(name) || strings.HasSuffix(name, ".localhost") || net.ParseIP(name) != nil {
				return fmt.Errorf("Naive ECH requires a DNS server name")
			}
			if err := ValidatePublicECHConfig(c.TLS.ECHConfig); err != nil {
				return err
			}
		}
		if c.Method != "" || c.UUID != "" || c.Flow != "" || c.PacketEncoding != "" || c.VMessSecurity != "" ||
			c.Transport != nil || c.Hysteria2 != nil || c.TUIC != nil || c.Snell != nil || c.Multiplex != nil ||
			c.SSHAlgorithms != nil || c.SSHHostKey != "" ||
			c.SSHPrivateKey != "" || c.SSHPrivateKeyPassphrase != "" {
			return fmt.Errorf("Naive does not support other protocol options")
		}
		if c.UDPOverTCPVersion < 0 || c.UDPOverTCPVersion > 2 {
			return fmt.Errorf("Naive UDP-over-TCP requires version 1 or 2")
		}
		return nil
	}
	if c.Protocol == "snell" {
		if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
			return err
		}
		o := c.Snell
		if o == nil || (o.Version != 4 && o.Version != 6) || c.Password == "" || strings.ContainsRune(c.Password, 0) {
			return fmt.Errorf("Snell requires protocol version 4 or 6 and a pre-shared key")
		}
		if strings.ContainsRune(o.UserKey, 0) || len(o.UserKey) > 255 {
			return fmt.Errorf("invalid Snell user key")
		}
		if o.Network != "" && o.Network != "tcp" && o.Network != "udp" {
			return fmt.Errorf("invalid Snell network")
		}
		if o.Version == 6 {
			if len(c.Password) < 12 || len(c.Password) > 255 || o.ObfsMode != "" || o.ObfsHost != "" ||
				(o.Mode != "" && o.Mode != "default" && o.Mode != "unshaped" && o.Mode != "unsafe-raw") {
				return fmt.Errorf("invalid Snell v6 key or traffic mode")
			}
		} else if o.Mode != "" || (o.ObfsMode != "" && o.ObfsMode != "none" && o.ObfsMode != "http") ||
			(o.ObfsHost != "" && (o.ObfsMode != "http" || strings.ContainsAny(o.ObfsHost, " \t\r\n\x00"))) {
			return fmt.Errorf("invalid Snell v4 HTTP obfuscation")
		}
		if c.Username != "" || c.Method != "" || c.UUID != "" || c.Flow != "" || c.PacketEncoding != "" ||
			c.VMessSecurity != "" || c.TLS != nil || c.Transport != nil || c.Hysteria2 != nil || c.TUIC != nil ||
			c.Multiplex != nil || c.UDPOverTCPVersion != 0 || c.SSHAlgorithms != nil || c.SSHHostKey != "" ||
			c.SSHPrivateKey != "" || c.SSHPrivateKeyPassphrase != "" {
			return fmt.Errorf("Snell does not support other protocol options")
		}
		return nil
	}
	if c.Snell != nil {
		return fmt.Errorf("Snell options require Snell protocol")
	}
	if c.Protocol == "ssh" {
		if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
			return err
		}
		if c.Username == "" || (c.Password == "" && c.SSHPrivateKey == "") ||
			strings.ContainsRune(c.Username, 0) || strings.ContainsRune(c.Password, 0) {
			return fmt.Errorf("SSH requires a username and either a password or a private key")
		}
		if c.SSHPrivateKey != "" {
			if err := validateSSHPrivateKey(c.SSHPrivateKey, c.SSHPrivateKeyPassphrase); err != nil {
				return fmt.Errorf("invalid SSH private key or passphrase")
			}
		} else if c.SSHPrivateKeyPassphrase != "" {
			return fmt.Errorf("SSH passphrase requires a private key")
		}
		keys := c.SSHHostKeys()
		if len(keys) == 0 {
			return fmt.Errorf("SSH requires at least one OpenSSH public host key")
		}
		for _, line := range keys {
			fields := strings.Fields(line)
			if len(fields) < 2 || strings.ContainsAny(line, "\r\x00") {
				return fmt.Errorf("invalid OpenSSH public host key")
			}
			data, err := base64.StdEncoding.DecodeString(fields[1])
			if err != nil {
				return fmt.Errorf("invalid OpenSSH public host key")
			}
			key, err := ssh.ParsePublicKey(data)
			if err != nil || key.Type() != fields[0] {
				return fmt.Errorf("invalid OpenSSH public host key")
			}
		}
		if a := c.SSHAlgorithms; a != nil {
			for _, algorithms := range [][]string{a.HostKeyAlgorithms, a.Ciphers, a.MACs, a.KeyExchanges} {
				for _, algorithm := range algorithms {
					if !sshAlgorithmName.MatchString(algorithm) {
						return fmt.Errorf("invalid SSH algorithm name")
					}
				}
			}
			if v := a.ClientVersion; v != "" && (!strings.HasPrefix(v, "SSH-2.0-") || len(v) > 253 ||
				strings.ContainsFunc(v, func(r rune) bool { return r < 32 || r > 126 })) {
				return fmt.Errorf("invalid SSH client version")
			}
		}
		if c.Method != "" || c.UUID != "" || c.Flow != "" || c.PacketEncoding != "" || c.VMessSecurity != "" ||
			c.TLS != nil || c.Transport != nil || c.Hysteria2 != nil || c.TUIC != nil || c.Multiplex != nil || c.UDPOverTCPVersion != 0 {
			return fmt.Errorf("SSH does not support other protocol options")
		}
		return nil
	}
	if c.SSHAlgorithms != nil || c.SSHHostKey != "" || c.SSHPrivateKey != "" || c.SSHPrivateKeyPassphrase != "" {
		return fmt.Errorf("SSH key options require SSH protocol")
	}
	if c.UDPOverTCPVersion != 0 {
		if (c.UDPOverTCPVersion != 1 && c.UDPOverTCPVersion != 2) || (c.Protocol != "socks" && c.Protocol != "shadowsocks") {
			return fmt.Errorf("UDP-over-TCP requires SOCKS5 or Shadowsocks and version 1 or 2")
		}
		if c.Multiplex != nil {
			return fmt.Errorf("UDP-over-TCP conflicts with multiplex")
		}
	}
	if mux := c.Multiplex; mux != nil {
		if !mux.Enabled || c.Flow != "" || (c.Protocol != "vless" && c.Protocol != "vmess" && c.Protocol != "trojan" && c.Protocol != "shadowsocks") {
			return fmt.Errorf("outbound multiplex requires an enabled VLESS, VMess, Trojan or Shadowsocks connection without Flow")
		}
		switch mux.Protocol {
		case "", "smux", "yamux", "h2mux":
		default:
			return fmt.Errorf("unsupported multiplex protocol")
		}
		if brutal := mux.Brutal; brutal != nil {
			if c.Transport != nil && c.Transport.Type != "tcp" {
				return fmt.Errorf("outbound TCP Brutal requires TCP transport")
			}
			if !brutal.ValidBandwidth() {
				return fmt.Errorf("TCP Brutal bandwidth must be between 1 and 1000000 Mbps per direction")
			}
		}

		if mux.MaxStreams != 0 && (mux.MaxConnections != 0 || mux.MinStreams != 0) {
			return fmt.Errorf("maximum streams conflicts with maximum connections or minimum streams")
		}
		for _, value := range []int{mux.MaxConnections, mux.MinStreams, mux.MaxStreams} {
			if value < 0 || value > 65535 {
				return fmt.Errorf("multiplex limits must be between 0 and 65535")
			}
		}
	}
	if c.TLS != nil && c.TLS.ECHConfig != "" {
		if !c.TLS.Enabled || c.TLS.Reality != nil || (c.Protocol != "vless" && c.Protocol != "vmess" && c.Protocol != "trojan") {
			return fmt.Errorf("ECH config requires ordinary VLESS, VMess or Trojan TLS")
		}
		if err := ValidatePublicECHConfig(c.TLS.ECHConfig); err != nil {
			return err
		}
	}
	if c.Protocol != "hysteria" && c.Hysteria != nil {
		return fmt.Errorf("Hysteria v1 options require Hysteria protocol")
	}
	if c.Protocol == "hysteria" {
		if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
			return err
		}
		h := c.Hysteria
		if c.Password == "" || c.Username != "" || c.UUID != "" || c.Method != "" || c.Flow != "" || c.PacketEncoding != "" || c.VMessSecurity != "" || c.Transport != nil || c.Hysteria2 != nil || c.TUIC != nil {
			return fmt.Errorf("Hysteria v1 requires authentication and does not accept unrelated protocol options")
		}
		if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || c.TLS.HasSingBoxAdvancedOptions() || strings.ContainsAny(c.TLS.ServerName, " /\r\n\x00") {
			return fmt.Errorf("Hysteria v1 requires ordinary TLS")
		}
		if err := validateCertFingerprint(c.TLS.CertFingerprint); err != nil {
			return err
		}
		if h != nil {
			if h.UpMbps < 0 || h.DownMbps < 0 || h.UpMbps > 1_000_000 || h.DownMbps > 1_000_000 || len(h.Obfs) > 4096 || strings.ContainsAny(h.Obfs, "\r\n\x00") {
				return fmt.Errorf("invalid Hysteria v1 bandwidth or obfuscation")
			}
			if h.HopIntervalSeconds < 0 || h.HopIntervalSeconds > 86400 || (h.HopIntervalSeconds > 0 && len(h.ServerPorts) == 0) || len(h.ServerPorts) > 64 {
				return fmt.Errorf("Hysteria v1 hopping requires valid server ports and an interval up to 86400 seconds")
			}
			for _, network := range h.Network {
				if network != "tcp" && network != "udp" {
					return fmt.Errorf("Hysteria v1 network must be TCP or UDP")
				}
			}
			for _, item := range h.ServerPorts {
				parts := strings.Split(item, ":")
				if len(parts) > 2 {
					return fmt.Errorf("invalid Hysteria v1 server port range")
				}
				previous := 0
				for _, part := range parts {
					port, err := strconv.Atoi(part)
					if err != nil || strconv.Itoa(port) != part || port < 1 || port > 65535 || port < previous {
						return fmt.Errorf("invalid Hysteria v1 server port range")
					}
					previous = port
				}
			}
		}
		if len(c.TLS.ALPN) != 0 && (len(c.TLS.ALPN) != 1 || c.TLS.ALPN[0] != "h3") {
			return fmt.Errorf("Hysteria v1 requires h3 ALPN")
		}
		return nil
	}
	if c.Protocol != "tuic" && c.TUIC != nil {
		return fmt.Errorf("TUIC options require TUIC protocol")
	}
	if c.Protocol == "tuic" {
		if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
			return err
		}
		if !uuidPattern.MatchString(c.UUID) || c.Password == "" || c.Username != "" || c.Method != "" || c.Flow != "" || c.PacketEncoding != "" || c.VMessSecurity != "" || c.Transport != nil || c.Hysteria2 != nil {
			return fmt.Errorf("TUIC requires UUID and password without TCP transport options")
		}
		if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || c.TLS.Fingerprint != "" || c.TLS.HasSingBoxAdvancedOptions() || strings.ContainsAny(c.TLS.ServerName, " /\r\n") {
			return fmt.Errorf("TUIC requires ordinary verified TLS")
		}
		if err := validateCertFingerprint(c.TLS.CertFingerprint); err != nil {
			return err
		}
		for _, alpn := range c.TLS.ALPN {
			if len(alpn) == 0 || len(alpn) > 255 {
				return fmt.Errorf("invalid TUIC ALPN")
			}
		}
		if o := c.TUIC; o != nil {
			if o.CongestionControl != "" && o.CongestionControl != "cubic" && o.CongestionControl != "new_reno" && o.CongestionControl != "bbr" {
				return fmt.Errorf("invalid TUIC congestion control")
			}
			if o.UDPRelayMode != "" && o.UDPRelayMode != "native" && o.UDPRelayMode != "quic" {
				return fmt.Errorf("invalid TUIC UDP relay mode")
			}
			if !validQUICInitialPacketSize(o.InitialPacketSize) {
				return fmt.Errorf("TUIC initial packet size must be between 1200 and 1452 bytes")
			}
			if o.Network != "" && o.Network != "tcp" && o.Network != "udp" {
				return fmt.Errorf("invalid TUIC outbound network")
			}
			if o.Network == "tcp" && (o.UDPOverStream || o.UDPRelayMode != "") {
				return fmt.Errorf("TUIC UDP relay settings require UDP access")
			}
			if o.UDPOverStream && o.UDPRelayMode != "" {
				return fmt.Errorf("TUIC UDP over stream cannot be combined with a UDP relay mode")
			}
			if o.Heartbeat != "" {
				interval, err := time.ParseDuration(o.Heartbeat)
				if err != nil || interval <= 0 {
					return fmt.Errorf("TUIC heartbeat must be a positive duration")
				}
			}
		}
		return nil
	}

	if c.Protocol != "hysteria2" && c.Hysteria2 != nil {
		return fmt.Errorf("Hysteria2 options require Hysteria2 protocol")
	}
	if h := c.Hysteria2; h != nil {
		if err := validateHysteria2BBRProfile(h.BBRProfile); err != nil {
			return err
		}
		if !validQUICInitialPacketSize(h.InitialPacketSize) {
			return fmt.Errorf("Hysteria2 initial packet size must be between 1200 and 1452 bytes")
		}
		if h.Obfs != nil && ((h.Obfs.Type != "salamander" && h.Obfs.Type != "gecko") || h.Obfs.Password == "" || len(h.Obfs.Password) > 4096) {
			return fmt.Errorf("invalid Hysteria2 obfuscation")
		}
		if obfs := h.Obfs; obfs != nil && (obfs.MinPacketSize != 0 || obfs.MaxPacketSize != 0) {
			if obfs.Type != "gecko" {
				return fmt.Errorf("packet size settings require Hysteria2 Gecko obfuscation")
			}
			minimum, maximum := obfs.MinPacketSize, obfs.MaxPacketSize
			if minimum == 0 {
				minimum = 512
			}
			if maximum == 0 {
				maximum = 1200
			}
			if minimum < 1 || maximum < minimum || maximum > 2048 {
				return fmt.Errorf("Gecko packet sizes must satisfy 1 ≤ minimum ≤ maximum ≤ 2048")
			}
		}
		if h.UpMbps < 0 || h.DownMbps < 0 || h.UpMbps > 1000000 || h.DownMbps > 1000000 {
			return fmt.Errorf("invalid Hysteria2 bandwidth")
		}
		if h.HopIntervalSeconds < 0 || h.HopIntervalSeconds > 86400 || (h.HopIntervalSeconds > 0 && len(h.ServerPorts) == 0) {
			return fmt.Errorf("Hysteria2 hopping requires port ranges and interval up to 86400 seconds")
		}
		if len(h.ServerPorts) > 64 {
			return fmt.Errorf("too many Hysteria2 port ranges")
		}
		for _, item := range h.ServerPorts {
			parts := strings.Split(item, ":")
			if len(parts) > 2 {
				return fmt.Errorf("invalid Hysteria2 port range")
			}
			previous := 0
			for _, part := range parts {
				port, err := strconv.Atoi(part)
				if err != nil || strconv.Itoa(port) != part || port < 1 || port > 65535 || port < previous {
					return fmt.Errorf("invalid Hysteria2 port range")
				}
				previous = port
			}
		}
	}

	if c.Protocol == "hysteria2" {
		if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
			return err
		}
		if c.Password == "" || c.Username != "" || c.UUID != "" || c.Method != "" || c.Flow != "" || c.PacketEncoding != "" || c.VMessSecurity != "" || c.Transport != nil {
			return fmt.Errorf("Hysteria2 requires password and does not accept TCP transport or other protocol options")
		}
		if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || c.TLS.Fingerprint != "" || c.TLS.HasSingBoxAdvancedOptions() {
			return fmt.Errorf("Hysteria2 requires ordinary QUIC TLS without REALITY or uTLS fingerprint")
		}
		if strings.ContainsAny(c.TLS.ServerName, " /\r\n") {
			return fmt.Errorf("invalid TLS server name")
		}
		if len(c.TLS.ALPN) != 0 && (len(c.TLS.ALPN) != 1 || c.TLS.ALPN[0] != "h3") {
			return fmt.Errorf("Hysteria2 requires h3 ALPN")
		}
		return validateCertFingerprint(c.TLS.CertFingerprint)
	}
	if c.Protocol == "anytls" {
		if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
			return err
		}
		if c.Password == "" || c.Username != "" || c.UUID != "" || c.Method != "" || c.Flow != "" || c.PacketEncoding != "" || c.VMessSecurity != "" || c.Transport != nil {
			return fmt.Errorf("AnyTLS requires password without other protocol or transport options")
		}
		if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || c.TLS.Fingerprint != "" {
			return fmt.Errorf("AnyTLS requires ordinary TLS without REALITY or uTLS fingerprint")
		}
		if strings.ContainsAny(c.TLS.ServerName, " /\r\n") {
			return fmt.Errorf("invalid TLS server name")
		}
		for _, alpn := range c.TLS.ALPN {
			if len(alpn) == 0 || len(alpn) > 255 {
				return fmt.Errorf("invalid AnyTLS ALPN")
			}
		}
		if err := validateCertFingerprint(c.TLS.CertFingerprint); err != nil {
			return err
		}
		return validateOutboundTLSAdvanced(c)
	}
	if c.Protocol == "http" && c.TLS != nil {
		tls := c.TLS
		if !tls.Enabled || tls.Reality != nil || tls.Fingerprint != "" || len(tls.ALPN) > 0 || tls.ECHConfig != "" || strings.ContainsAny(tls.ServerName, " /\r\n\t") {
			return fmt.Errorf("HTTP proxy TLS accepts an optional server name and uses HTTP/1.1")
		}
		if err := validateCertFingerprint(tls.CertFingerprint); err != nil {
			return err
		}
		if err := validateOutboundTLSAdvanced(c); err != nil {
			return err
		}
		c.TLS = nil
	}
	if c.Protocol != "vmess" && c.VMessSecurity != "" {
		return fmt.Errorf("VMess security requires VMess protocol")
	}
	if c.Protocol != "vless" && c.Protocol != "trojan" && c.Protocol != "vmess" {
		if c.PacketEncoding != "" || c.UUID != "" || c.Flow != "" || c.TLS != nil || c.Transport != nil {
			return fmt.Errorf("protocol does not accept VLESS security or transport fields")
		}
		return ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: c.Protocol, Username: c.Username, Password: c.Password, Method: c.Method})
	}
	if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
		return err
	}
	if c.Protocol == "trojan" {
		if c.Password == "" || c.UUID != "" || c.Username != "" || c.Method != "" || c.Flow != "" || c.PacketEncoding != "" {
			return fmt.Errorf("Trojan requires password and no VLESS/cipher fields")
		}
		if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil {
			return fmt.Errorf("Trojan requires ordinary TLS")
		}
	} else if !uuidPattern.MatchString(c.UUID) || c.Username != "" || c.Password != "" || c.Method != "" {
		return fmt.Errorf("VLESS requires UUID and no password/cipher fields")
	}
	if c.Protocol == "vmess" {
		if c.Flow != "" || c.TLS != nil && c.TLS.Reality != nil {
			return fmt.Errorf("VMess does not support VLESS flow or REALITY")
		}
		switch c.VMessSecurity {
		case "", "auto", "aes-128-gcm", "chacha20-poly1305", "none", "zero":
		default:
			return fmt.Errorf("unsupported VMess security")
		}
	}
	if c.PacketEncoding != "" && c.PacketEncoding != "xudp" && c.PacketEncoding != "packetaddr" {
		return fmt.Errorf("unsupported packet encoding")
	}
	if c.Flow != "" && c.Flow != "xtls-rprx-vision" {
		return fmt.Errorf("unsupported VLESS flow")
	}
	transport := "tcp"
	if c.Transport != nil {
		t := c.Transport
		if err := ValidateFinalMask(t.FinalMask); err != nil {
			return err
		}
		if t.MaxEarlyData != 0 || t.EarlyDataHeaderName != "" {
			if t.Type != "ws" || t.MaxEarlyData < 1 || t.MaxEarlyData > 65535 {
				return fmt.Errorf("WebSocket early data requires a byte limit of 1–65535")
			}
			if t.EarlyDataHeaderName != "" {
				if err := validateTransportHeaders(map[string]string{t.EarlyDataHeaderName: ""}); err != nil {
					return err
				}
				for name := range t.Headers {
					if strings.EqualFold(name, t.EarlyDataHeaderName) {
						return fmt.Errorf("early data header conflicts with a custom header")
					}
				}
			}
		}
		if t.GRPCMultiMode && t.Type != "grpc" {
			return fmt.Errorf("gRPC multi mode requires gRPC transport")
		}
		if options := t.GRPCKeepalive; options != nil {
			if t.Type != "grpc" {
				return fmt.Errorf("gRPC keepalive requires gRPC transport")
			}
			if err := validateGRPCKeepalive(options); err != nil {
				return err
			}
		}
		if err := validateHTTPTimeouts(t); err != nil {
			return err
		}
		if t.Type != "http" && (len(t.HTTPHosts) > 0 || t.HTTPMethod != "") {
			return fmt.Errorf("HTTP host lists and request methods require HTTP transport")
		}
		if options := t.MKCP; options != nil {
			if t.Type != "mkcp" ||
				options.MTU != 0 && (options.MTU < 576 || options.MTU > 1460) ||
				options.TTIMilliseconds != 0 && (options.TTIMilliseconds < 10 || options.TTIMilliseconds > 100) ||
				options.UplinkMBps != nil && (*options.UplinkMBps < 0 || *options.UplinkMBps > 1<<16) ||
				options.DownlinkMBps != nil && (*options.DownlinkMBps < 0 || *options.DownlinkMBps > 1<<16) ||
				options.CwndMultiplier < 0 || options.CwndMultiplier > 16 ||
				options.MaxSendingWindow != 0 && (options.MaxSendingWindow < 1460 || options.MaxSendingWindow > 64<<20) {
				return fmt.Errorf("invalid mKCP transfer settings")
			}
		}
		if options := t.XHTTPMultiplex; options != nil {
			_, rangedConnections := options.Ranges["maxConnections"]
			_, rangedConcurrency := options.Ranges["maxConcurrency"]
			if t.Type != "xhttp" || (options.MaxConnections != 0 || rangedConnections) && (options.MaxConcurrency != 0 || rangedConcurrency) {
				return fmt.Errorf("XMUX requires XHTTP and only one connection or concurrency limit")
			}
			fixed := map[string]int{
				"maxConnections": options.MaxConnections, "maxConcurrency": options.MaxConcurrency,
				"maxReuseTimes": options.MaxReuseTimes, "maxRequests": options.MaxRequests,
				"maxReusableSeconds": options.MaxReusableSeconds,
			}
			for field, bounds := range options.Ranges {
				value, allowed := fixed[field]
				if !allowed || value != 0 || bounds.Min < 1 || bounds.Max < bounds.Min || int64(bounds.Max) > 2147483647 {
					return fmt.Errorf("invalid XMUX range for %s", field)
				}
			}
			for _, limit := range append([]int{options.KeepaliveSeconds}, options.MaxConnections, options.MaxConcurrency, options.MaxReuseTimes, options.MaxRequests, options.MaxReusableSeconds) {
				if limit < 0 || int64(limit) > 2147483647 {
					return fmt.Errorf("XMUX limit is out of range")
				}
			}
		}
		if options := t.XHTTPPaddingBytes; options != nil {
			if t.Type != "xhttp" || options.From < 0 || options.To < options.From || options.To > 1<<20 {
				return fmt.Errorf("XHTTP padding range must be between 0 and 1048576 bytes")
			}
		}
		if method := t.XHTTPUplinkHTTPMethod; method != "" {
			if t.Type != "xhttp" || len(method) > 16 || strings.IndexFunc(method, func(r rune) bool {
				return !((r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || strings.ContainsRune("!#$%&'*+-.^_`|~", r))
			}) >= 0 {
				return fmt.Errorf("XHTTP uplink method must be a valid HTTP method token of at most 16 characters")
			}
			if strings.EqualFold(method, "GET") && t.Mode != "packet-up" {
				return fmt.Errorf("XHTTP GET uplink method requires packet-up mode")
			}
		}
		for name, bounds := range map[string]*XHTTPRange{
			"max each POST bytes":      t.XHTTPMaxEachPostBytes,
			"minimum POST interval":    t.XHTTPMinPostsIntervalMs,
			"stream-up server seconds": t.XHTTPStreamUpServerSecs,
		} {
			if bounds != nil && (t.Type != "xhttp" || bounds.From < 0 || bounds.To < bounds.From || bounds.To > 1<<30) {
				return fmt.Errorf("invalid XHTTP %s range", name)
			}
		}
		if t.XHTTPMaxBufferedPosts < 0 || t.XHTTPMaxBufferedPosts > 1<<30 ||
			(t.Type != "xhttp" && (t.XHTTPMaxBufferedPosts != 0 || t.XHTTPNoGRPCHeader || t.XHTTPNoSSEHeader)) {
			return fmt.Errorf("invalid XHTTP buffering or header options")
		}
		paddingOptionsSet := t.XHTTPPaddingKey != "" || t.XHTTPPaddingHeader != "" || t.XHTTPPaddingPlacement != "" || t.XHTTPPaddingMethod != ""
		if t.Type != "xhttp" && (t.XHTTPPaddingObfsMode || paddingOptionsSet || t.XHTTPServerMaxHeaderBytes != 0) {
			return fmt.Errorf("XHTTP padding and server header options require XHTTP")
		}
		if !t.XHTTPPaddingObfsMode && paddingOptionsSet {
			return fmt.Errorf("XHTTP padding obfuscation settings require padding obfuscation mode")
		}
		if len(t.XHTTPPaddingKey) > 128 || strings.ContainsAny(t.XHTTPPaddingKey, "\r\n\x00") ||
			len(t.XHTTPPaddingHeader) > 128 || t.XHTTPPaddingHeader != "" && validateTransportHeaders(map[string]string{t.XHTTPPaddingHeader: ""}) != nil {
			return fmt.Errorf("invalid XHTTP padding key or header")
		}
		switch t.XHTTPPaddingPlacement {
		case "", "queryInHeader", "header", "cookie", "query":
		default:
			return fmt.Errorf("invalid XHTTP padding placement")
		}
		switch t.XHTTPPaddingMethod {
		case "", "repeat-x", "tokenish":
		default:
			return fmt.Errorf("invalid XHTTP padding method")
		}
		if t.XHTTPServerMaxHeaderBytes < 0 || t.XHTTPServerMaxHeaderBytes > 1<<30 {
			return fmt.Errorf("invalid XHTTP server maximum header size")
		}
		if t.Type != "xhttp" && (t.XHTTPSessionIDPlacement != "" || t.XHTTPSeqPlacement != "" ||
			t.XHTTPSessionIDTable != "" || t.XHTTPSessionIDKey != "" || t.XHTTPSeqKey != "" ||
			t.XHTTPUplinkDataPlacement != "" || t.XHTTPUplinkDataKey != "") {
			return fmt.Errorf("XHTTP session, sequence, and uplink options require XHTTP")
		}
		for label, placement := range map[string]string{"session ID": t.XHTTPSessionIDPlacement, "sequence": t.XHTTPSeqPlacement} {
			switch placement {
			case "", "path", "header", "cookie", "query":
			default:
				return fmt.Errorf("invalid XHTTP %s placement", label)
			}
		}
		if strings.ContainsAny(t.XHTTPSessionIDTable, "\r\n\x00") || len(t.XHTTPSessionIDTable) > 256 || strings.IndexFunc(t.XHTTPSessionIDTable, func(r rune) bool { return r > 127 }) >= 0 ||
			len(t.XHTTPSessionIDKey) > 128 || strings.ContainsAny(t.XHTTPSessionIDKey, "\r\n\x00") ||
			len(t.XHTTPSeqKey) > 128 || strings.ContainsAny(t.XHTTPSeqKey, "\r\n\x00") {
			return fmt.Errorf("invalid XHTTP session or sequence parameter")
		}
		if t.XHTTPSessionIDKey != "" && t.XHTTPSessionIDPlacement == "" || t.XHTTPSeqKey != "" && t.XHTTPSeqPlacement == "" {
			return fmt.Errorf("XHTTP custom parameter keys require an explicit placement")
		}
		if bounds := t.XHTTPSessionIDLength; bounds != nil && (t.Type != "xhttp" || t.XHTTPSessionIDTable == "" || bounds.From < 1 || bounds.To < bounds.From || bounds.To > 1<<20) {
			return fmt.Errorf("XHTTP session ID length requires a table and a positive valid range")
		}
		switch t.XHTTPUplinkDataPlacement {
		case "", "auto", "body", "header", "cookie":
		default:
			return fmt.Errorf("invalid XHTTP uplink data placement")
		}
		if (t.XHTTPUplinkDataPlacement == "header" || t.XHTTPUplinkDataPlacement == "cookie") && t.Mode != "packet-up" {
			return fmt.Errorf("XHTTP header and cookie uplink placement require packet-up mode")
		}
		if len(t.XHTTPUplinkDataKey) > 128 || strings.ContainsAny(t.XHTTPUplinkDataKey, "\r\n\x00") {
			return fmt.Errorf("invalid XHTTP uplink data key")
		}
		if t.XHTTPUplinkDataKey != "" && (t.XHTTPUplinkDataPlacement == "" || t.XHTTPUplinkDataPlacement == "body" || t.XHTTPUplinkDataPlacement == "auto") {
			return fmt.Errorf("XHTTP uplink data key requires header or cookie placement")
		}
		if t.XHTTPUplinkChunkSize < 0 || t.XHTTPUplinkChunkSize > 1<<30 || t.XHTTPUplinkChunkSize != 0 && (t.Type != "xhttp" || t.Mode != "packet-up") {
			return fmt.Errorf("XHTTP uplink chunk size requires packet-up mode")
		}
		transport = t.Type
		if (t.TCPHTTPPath != "" || t.TCPHTTPMethod != "" || t.TCPHTTPStatus != 0 || len(t.TCPHTTPResponseHeaders) != 0 || len(t.TCPHTTPRequestHeaderValues) != 0 || len(t.TCPHTTPResponseHeaderValues) != 0) && !t.TCPHTTPHeader {
			return fmt.Errorf("custom HTTP request or response requires the TCP HTTP header option")
		}
		if t.TCPHTTPHeader && t.Type != "tcp" {
			return fmt.Errorf("HTTP header authentication requires raw TCP transport")
		}
		if t.TCPHTTPPath != "" {
			parsed, err := url.ParseRequestURI(t.TCPHTTPPath)
			if err != nil || !strings.HasPrefix(t.TCPHTTPPath, "/") || (parsed.Path != t.TCPHTTPPath || parsed.EscapedPath() != t.TCPHTTPPath) || len(t.TCPHTTPPath) > 1024 {
				return fmt.Errorf("TCP HTTP request path must be a URI-safe absolute path without escapes or a query")
			}
		}
		switch t.TCPHTTPMethod {
		case "", "GET", "POST", "HEAD", "PUT", "OPTIONS", "PATCH", "DELETE":
		default:
			return fmt.Errorf("invalid TCP HTTP request method")
		}
		if status := t.TCPHTTPStatus; status != 0 && (status < 200 || status > 599) {
			return fmt.Errorf("TCP HTTP response status must be between 200 and 599")
		}
		if t.Type != "xhttp" && t.Mode != "" {
			return fmt.Errorf("transport mode requires XHTTP")
		}
		if err := validateTransportHeaderValuesWithHost(t.TCPHTTPResponseHeaders, t.TCPHTTPResponseHeaderValues, false); err != nil {
			return fmt.Errorf("TCP HTTP response headers: %w", err)
		}
		if err := validateTransportHeaderValuesWithHost(t.Headers, t.TCPHTTPRequestHeaderValues, t.Type == "tcp" && t.TCPHTTPHeader); err != nil {
			return err
		}
		if len(t.Authority) > 1024 || strings.ContainsAny(t.Authority, "/\\?#@") || strings.IndexFunc(t.Authority, func(r rune) bool { return r <= 32 || r >= 127 }) >= 0 {
			return fmt.Errorf("invalid gRPC authority")
		}
		switch t.Type {
		case "tcp":
			if t.Path != "" || t.Host != "" || t.ServiceName != "" || t.Authority != "" || (!t.TCPHTTPHeader && len(t.Headers) > 0) {
				return fmt.Errorf("TCP requires HTTP header mode for request headers and does not support gRPC fields")
			}
		case "xhttp":
			if t.Mode != "" && t.Mode != "auto" && t.Mode != "packet-up" && t.Mode != "stream-up" && t.Mode != "stream-one" {
				return fmt.Errorf("invalid XHTTP mode")
			}
			if t.ServiceName != "" || t.Authority != "" || strings.ContainsAny(t.Path, "\r\n") || strings.ContainsAny(t.Host, "\r\n/") {
				return fmt.Errorf("invalid XHTTP transport options")
			}
		case "http":
			if len(t.HTTPHosts) > 16 || (t.Host != "" && len(t.HTTPHosts) > 0) ||
				len(t.HTTPMethod) > 32 || strings.IndexFunc(t.HTTPMethod, func(r rune) bool { return r < 'A' || r > 'Z' }) >= 0 {
				return fmt.Errorf("invalid HTTP transport host list or request method")
			}
			for _, host := range t.HTTPHosts {
				if host == "" || strings.ContainsAny(host, " /\t\r\n") {
					return fmt.Errorf("invalid HTTP transport host")
				}
			}
			if t.ServiceName != "" || t.Authority != "" || strings.ContainsAny(t.Path, "\r\n") || strings.ContainsAny(t.Host, " /\t\r\n") {
				return fmt.Errorf("invalid HTTP transport fields")
			}
			if c.TLS != nil && c.TLS.Enabled && (c.TLS.Reality != nil ||
				len(c.TLS.ALPN) > 1 || len(c.TLS.ALPN) == 1 && c.TLS.ALPN[0] != "h2") {
				return fmt.Errorf("HTTP transport with TLS requires ordinary TLS and optional h2 ALPN")
			}
		case "ws", "httpupgrade":
			if t.ServiceName != "" || t.Authority != "" || strings.ContainsAny(t.Path, "\r\n") || strings.ContainsAny(t.Host, "\r\n/") {
				return fmt.Errorf("invalid HTTP transport fields")
			}
		case "mkcp":
			if t.Path != "" || t.Host != "" || t.ServiceName != "" || t.Authority != "" || len(t.Headers) > 0 {
				return fmt.Errorf("mKCP does not accept HTTP or gRPC transport fields")
			}
		case "quic":
			if t.Path != "" || t.Host != "" || t.ServiceName != "" || t.Authority != "" || len(t.Headers) > 0 {
				return fmt.Errorf("QUIC does not accept HTTP or gRPC transport fields")
			}
			if c.TLS == nil || !c.TLS.Enabled || c.TLS.Reality != nil || c.TLS.Fingerprint != "" ||
				len(c.TLS.ALPN) > 1 || len(c.TLS.ALPN) == 1 && c.TLS.ALPN[0] != "h3" {
				return fmt.Errorf("QUIC requires ordinary TLS with no client fingerprint and optional h3 ALPN")
			}
		case "grpc":
			if t.Path != "" || t.Host != "" || len(t.Headers) > 0 {
				return fmt.Errorf("gRPC transport accepts service name, not path or host")
			}
		default:
			return fmt.Errorf("unsupported VLESS transport")
		}
	}
	if c.Flow != "" && (transport != "tcp" || c.TLS == nil || !c.TLS.Enabled) {
		return fmt.Errorf("Vision flow requires TCP with TLS or REALITY")
	}
	if c.TLS != nil {
		t := c.TLS
		if !t.Enabled && (t.ServerName != "" || t.Fingerprint != "" || t.CertFingerprint != "" || len(t.ALPN) > 0 || t.Reality != nil || t.ECHConfig != "" || t.HasSingBoxAdvancedOptions()) {
			return fmt.Errorf("disabled TLS contains active security fields")
		}
		if t.CertFingerprint != "" {
			if t.Reality != nil {
				return fmt.Errorf("TLS certificate fingerprint cannot be combined with REALITY")
			}
			if err := validateCertFingerprint(t.CertFingerprint); err != nil {
				return err
			}
		}
		if strings.ContainsAny(t.ServerName, " /\r\n") {
			return fmt.Errorf("invalid TLS server name")
		}
		if t.Reality != nil {
			key, err := base64.RawURLEncoding.DecodeString(t.Reality.PublicKey)
			if err != nil || len(key) != 32 {
				return fmt.Errorf("REALITY public key must be 32 base64url bytes")
			}
			short, err := hex.DecodeString(t.Reality.ShortID)
			if err != nil || len(short) > 8 {
				return fmt.Errorf("REALITY short ID must be up to 8 hexadecimal bytes")
			}
			if t.Fingerprint == "" || t.ServerName == "" {
				return fmt.Errorf("REALITY requires explicit server name and fingerprint")
			}
		}
		if err := validateOutboundTLSAdvanced(c); err != nil {
			return err
		}
	}
	return nil
}

func validateGRPCKeepalive(options *GRPCKeepaliveOptions) error {
	if options == nil {
		return nil
	}
	if options.IdleSeconds < 10 || options.IdleSeconds > 86400 || options.TimeoutSeconds < 0 || options.TimeoutSeconds > 86400 {
		return fmt.Errorf("gRPC keepalive requires an idle interval of 10–86400 seconds and an optional timeout up to 86400 seconds")
	}
	return nil
}

func validateHTTPTimeouts(t *TransportOptions) error {
	if t == nil {
		return nil
	}
	if t.HTTPIdleTimeoutSeconds < 0 || t.HTTPIdleTimeoutSeconds > 86400 ||
		t.HTTPPingTimeoutSeconds < 0 || t.HTTPPingTimeoutSeconds > 86400 {
		return fmt.Errorf("HTTP transport timeouts must be between 0 and 86400 seconds")
	}
	if (t.HTTPIdleTimeoutSeconds != 0 || t.HTTPPingTimeoutSeconds != 0) && t.Type != "http" {
		return fmt.Errorf("HTTP transport timeouts require HTTP transport")
	}
	return nil
}

func validateOutboundTLSAdvanced(c Connection) error {
	t := c.TLS
	if t == nil || !t.HasSingBoxAdvancedOptions() {
		return nil
	}
	if !t.Enabled {
		return fmt.Errorf("disabled TLS contains active security fields")
	}
	if c.Transport != nil && (c.Transport.Type == "quic" || c.Transport.Type == "mkcp" || c.Transport.Type == "xhttp") {
		return fmt.Errorf("sing-box TLS advanced options require a TCP-based transport")
	}
	if t.FragmentFallbackDelay != "" {
		if !t.Fragment {
			return fmt.Errorf("TLS fragment fallback delay requires TLS fragment")
		}
		delay, err := time.ParseDuration(t.FragmentFallbackDelay)
		if err != nil || delay <= 0 {
			return fmt.Errorf("TLS fragment fallback delay must be a positive duration")
		}
	}
	if t.SpoofMethod != "" && t.Spoof == "" {
		return fmt.Errorf("TLS ClientHello spoof method requires a spoof server name")
	}
	if t.Spoof != "" || t.SpoofMethod != "" {
		if t.Reality != nil {
			return fmt.Errorf("TLS ClientHello spoof is unsupported with REALITY")
		}
		switch t.SpoofMethod {
		case "", "wrong-sequence", "wrong-checksum", "wrong-ack", "wrong-md5", "wrong-timestamp":
		default:
			return fmt.Errorf("unsupported TLS ClientHello spoof method")
		}
		if len(t.Spoof) > 253 || strings.TrimSpace(t.Spoof) != t.Spoof || strings.ContainsAny(t.Spoof, " /\t\r\n\x00:?#[]@") || net.ParseIP(t.Spoof) != nil {
			return fmt.Errorf("TLS ClientHello spoof must be a valid DNS hostname")
		}
		if normalized := strings.TrimSuffix(strings.ToLower(t.Spoof), "."); normalized == "" || !dnsKeywordPattern.MatchString(normalized) {
			return fmt.Errorf("TLS ClientHello spoof must be a valid DNS hostname")
		}
		effectiveSNI := t.ServerName
		if effectiveSNI == "" {
			effectiveSNI = c.Host
		}
		if effectiveSNI == "" || net.ParseIP(effectiveSNI) != nil {
			return fmt.Errorf("TLS ClientHello spoof requires a non-IP TLS server name")
		}
		if strings.EqualFold(t.Spoof, effectiveSNI) {
			return fmt.Errorf("TLS ClientHello spoof must differ from server name")
		}
	}
	return nil
}

func validateMasqueTLSALPN(tls *TLSOptions) error {
	if tls == nil || !tls.Enabled || tls.Reality != nil || tls.Fingerprint != "" || tls.ECHConfig != "" || tls.HasSingBoxAdvancedOptions() {
		return fmt.Errorf("MASQUE requires ordinary TLS without REALITY or a client fingerprint")
	}
	if err := validateCertFingerprint(tls.CertFingerprint); err != nil {
		return err
	}
	if tls.ServerName != "" {
		name := strings.TrimSuffix(strings.ToLower(tls.ServerName), ".")
		if len(name) > 253 || strings.ContainsAny(tls.ServerName, " \t\r\n\x00:/?#@[]") ||
			(net.ParseIP(name) == nil && !dnsKeywordPattern.MatchString(name)) {
			return fmt.Errorf("MASQUE TLS server name must be a DNS hostname or IP address")
		}
	}
	seen := map[string]bool{}
	for _, alpn := range tls.ALPN {
		if alpn != "h2" && alpn != "h3" || seen[alpn] {
			return fmt.Errorf("MASQUE supports h2 and/or h3 ALPN only")
		}
		seen[alpn] = true
	}
	return nil
}

func validateMasqueConnection(c Connection) error {
	if err := ValidateNode(Node{ID: "connection", Name: "connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
		return err
	}
	if c.Username == "" || c.Password == "" || strings.ContainsAny(c.Username, ":\r\n\x00") || strings.ContainsAny(c.Password, "\r\n\x00") {
		return fmt.Errorf("MASQUE requires a per-user username and password")
	}
	if err := validateMasqueTLSALPN(c.TLS); err != nil {
		return err
	}
	options := c.Masque
	if options != nil {
		if err := validateMasquePath(options.Path); err != nil {
			return err
		}
		if len(options.RemoteDNS) > 16 || len(options.Headers) > 64 {
			return fmt.Errorf("MASQUE has too many DNS servers or request headers")
		}
		for _, address := range options.RemoteDNS {
			if net.ParseIP(address) == nil {
				return fmt.Errorf("MASQUE remote DNS entries must be IP addresses")
			}
		}
		if options.Authority != "" && (len(options.Authority) > 1024 || strings.ContainsAny(options.Authority, "/\\?#@\r\n\x00") || strings.IndexFunc(options.Authority, func(r rune) bool { return r <= 32 || r == 127 }) >= 0) {
			return fmt.Errorf("invalid MASQUE authority")
		}
		seenHeaders := make(map[string]bool, len(options.Headers))
		for name, value := range options.Headers {
			key := strings.ToLower(name)
			if seenHeaders[key] {
				return fmt.Errorf("duplicate MASQUE request header")
			}
			seenHeaders[key] = true
			if !naiveHeaderName.MatchString(name) || strings.ContainsAny(value, "\r\n\x00") || len(value) > 4096 ||
				key == "host" || key == "capsule-protocol" || key == "authorization" || key == "proxy-authorization" || key == "user-agent" && value != "chrome" && value != "firefox" && value != "safari" && value != "edge" && value != "curl" && value != "golang" {
				return fmt.Errorf("invalid or reserved MASQUE request header")
			}
		}
	}
	plain := Connection{Host: c.Host, Port: c.Port, Protocol: c.Protocol, Username: c.Username, Password: c.Password, TLS: c.TLS, Masque: options}
	if !reflect.DeepEqual(c, plain) {
		return fmt.Errorf("MASQUE connection contains unrelated protocol settings")
	}
	return nil
}

// ValidateFinalMask checks the current Xray mask vocabulary and bounds the
// polymorphic settings object. Direction-specific restrictions are checked by
// client-endpoint and listener validation.
func ValidateFinalMask(options *FinalMaskOptions) error {
	if options == nil {
		return nil
	}
	if len(options.TCP) > 16 || len(options.UDP) > 16 || len(options.QUICParams) > 32 {
		return fmt.Errorf("FinalMask contains too many options")
	}
	for _, item := range options.TCP {
		if item.Type != "fragment" && item.Type != "sudoku" && item.Type != "header-custom" && item.Type != "xmc" && item.Type != "filter" {
			return fmt.Errorf("unsupported FinalMask TCP mask %q", item.Type)
		}
		if len(item.Settings) > 32 {
			return fmt.Errorf("FinalMask TCP settings contain too many fields")
		}
		if err := validateFinalMaskMap(item.Settings); err != nil {
			return fmt.Errorf("invalid FinalMask TCP settings: %w", err)
		}
	}
	for _, item := range options.UDP {
		switch item.Type {
		case "salamander", "mkcp-legacy", "header-custom", "xdns", "xicmp", "noise", "sudoku", "realm", "udphop", "filter":
		default:
			return fmt.Errorf("unsupported FinalMask UDP mask %q", item.Type)
		}
		if len(item.Settings) > 32 {
			return fmt.Errorf("FinalMask UDP settings contain too many fields")
		}
		if err := validateFinalMaskMap(item.Settings); err != nil {
			return fmt.Errorf("invalid FinalMask UDP settings: %w", err)
		}
	}
	allowed := map[string]bool{"congestion": true, "bbrProfile": true, "debug": true, "brutalUp": true, "brutalDown": true, "brutalDisableLossCompensation": true, "udpHop": true, "initStreamReceiveWindow": true, "maxStreamReceiveWindow": true, "initConnectionReceiveWindow": true, "maxConnectionReceiveWindow": true, "maxIdleTimeout": true, "keepAlivePeriod": true, "disablePathMTUDiscovery": true, "disableChromeParrot": true, "disableGSO": true, "maxIncomingStreams": true, "disableStatelessReset": true}
	for key := range options.QUICParams {
		if !allowed[key] {
			return fmt.Errorf("unsupported FinalMask QUIC parameter %q", key)
		}
	}
	if err := validateFinalMaskMap(options.QUICParams); err != nil {
		return fmt.Errorf("invalid FinalMask QUIC parameters: %w", err)
	}
	return nil
}

func validateFinalMaskMap(m map[string]any) error {
	if len(m) == 0 {
		return nil
	}
	nodes := 0
	return validateFinalMaskValue(m, 0, &nodes)
}

func validateFinalMaskValue(v any, depth int, nodes *int) error {
	*nodes++
	if depth > 8 || *nodes > 256 {
		return fmt.Errorf("settings exceed maximum nesting depth or size")
	}
	switch val := v.(type) {
	case bool:
		return nil
	case string:
		if len(val) > 4096 || strings.ContainsRune(val, 0) {
			return fmt.Errorf("invalid string value")
		}
		return nil
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, json.Number:
		return nil
	case float32:
		if math.IsNaN(float64(val)) || math.IsInf(float64(val), 0) {
			return fmt.Errorf("non-finite numeric value")
		}
		return nil
	case float64:
		if math.IsNaN(val) || math.IsInf(val, 0) {
			return fmt.Errorf("non-finite numeric value")
		}
		return nil
	case []string:
		if len(val) > 64 {
			return fmt.Errorf("list exceeds maximum length")
		}
		for _, item := range val {
			if err := validateFinalMaskValue(item, depth+1, nodes); err != nil {
				return err
			}
		}
		return nil
	case []any:
		if len(val) > 64 {
			return fmt.Errorf("list exceeds maximum length")
		}
		for _, item := range val {
			if err := validateFinalMaskValue(item, depth+1, nodes); err != nil {
				return err
			}
		}
		return nil
	case map[string]any:
		if len(val) > 32 {
			return fmt.Errorf("object exceeds maximum field count")
		}
		for k, item := range val {
			if k == "" || len(k) > 128 || strings.ContainsRune(k, 0) {
				return fmt.Errorf("invalid setting key")
			}
			if err := validateFinalMaskValue(item, depth+1, nodes); err != nil {
				return err
			}
		}
		return nil
	default:
		return fmt.Errorf("unsupported setting value type %T", v)
	}
}

func ValidateFilter(f EndpointFilter) error {
	if f.NamePattern != "" {
		if len(f.NamePattern) > 256 {
			return fmt.Errorf("name regular expression exceeds 256 bytes")
		}
		if _, err := regexp.Compile(f.NamePattern); err != nil {
			return fmt.Errorf("invalid name regular expression")
		}
	}
	return nil
}
func MatchesEndpoint(e ClientEndpoint, f EndpointFilter) bool {
	if f.NamePattern != "" {
		if len(f.NamePattern) > 256 {
			return false
		}
		r, err := regexp.Compile(f.NamePattern)
		if err != nil || !r.MatchString(e.Name) {
			return false
		}
	}
	if f.Protocol != "" && f.Protocol != e.Connection.Protocol || f.Region != "" && f.Region != e.Region {
		return false
	}
	for _, tag := range f.Tags {
		found := false
		for _, v := range e.Tags {
			if v == tag {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	if f.SourceID != "" {
		found := false
		for _, p := range e.Provenance {
			if p.SourceID == f.SourceID {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// ProfileActionLocation identifies the editable action by stable identity, not
// its current list position. A default action has no ID.
type ProfileActionLocation struct {
	Kind string
	ID   string
}

// MissingActionReferenceError is intentionally limited to valid action IDs
// absent from this profile. Other validation failures retain their own errors.
type MissingActionReferenceError struct {
	Reference ActionRef
	Location  ProfileActionLocation
}

func (e *MissingActionReferenceError) Error() string {
	return e.Reference.Kind + " reference missing"
}

func ValidateClientProfile(p ClientProfileIR) error {
	if p.SchemaVersion != "1.0" {
		return fmt.Errorf("schemaVersion: unsupported client IR version")
	}
	if !ValidID(p.ID) || !ValidID(p.OwnerID) || strings.TrimSpace(p.Name) == "" || p.Revision == "" {
		return fmt.Errorf("profile identity, owner, name and revision required")
	}
	if err := ValidateStickyOptions(p.StickyOptions); err != nil {
		return err
	}
	p = ExpandStickyGroups(p)
	endpoints := map[string]bool{}
	groups := map[string]PolicyGroup{}
	resources := map[string]bool{}
	names := []NamedIdentity{}
	for i, e := range p.Endpoints {
		if e.OwnerID != p.OwnerID {
			return fmt.Errorf("endpoints[%d]: owner mismatch", i)
		}
		if e.Origin != "imported" && e.Origin != "platform-entry" {
			return fmt.Errorf("endpoints[%d]: internal or unknown origin cannot be exported", i)
		}
		if err := ValidateClientEndpointConnection(e); err != nil {
			return fmt.Errorf("endpoints[%d]: %w", i, err)
		}
		endpoints[e.ID] = true
		names = append(names, NamedIdentity{e.ID, e.Name})
	}
	for _, g := range p.Groups {
		groups[g.ID] = g
		names = append(names, NamedIdentity{g.ID, g.Name})
	}
	if RuntimeHasEnabledTailscale(p.Runtime) {
		names = append(names,
			NamedIdentity{RuntimeTailscaleNodeID, p.Runtime.Tailscale.EffectiveEndpointName()},
			NamedIdentity{RuntimeTailscaleGroupID, p.Runtime.Tailscale.EffectiveGroupName()},
		)
	}
	if _, err := StableNames(names); err != nil {
		return err
	}
	for i, r := range p.Resources {
		if !ValidID(r.ID) || resources[r.ID] {
			return fmt.Errorf("resources[%d]: invalid or duplicate identity", i)
		}
		resources[r.ID] = true
		if r.OwnerID != "" && r.OwnerID != p.OwnerID {
			return fmt.Errorf("resources[%d]: owner mismatch", i)
		}
		resourceRecord := r
		resourceRecord.DownloadVia = nil
		resourceRecord.DownloadHTTP = nil
		if err := ValidateRuleResource(resourceRecord); err != nil {
			return fmt.Errorf("resources[%d]: %w", i, err)
		}
		if err := validateRuleDownloadHTTP(p, r); err != nil {
			return fmt.Errorf("resources[%d].downloadHTTP: %w", i, err)
		}
	}
	validateAction := func(a ActionRef, location ProfileActionLocation) error {
		switch a.Kind {
		case "endpoint":
			if !endpoints[a.Ref] {
				if !ValidID(a.Ref) {
					return fmt.Errorf("endpoint reference missing")
				}
				return &MissingActionReferenceError{Reference: a, Location: location}
			}
		case "group":
			if _, ok := groups[a.Ref]; !ok {
				if !ValidID(a.Ref) {
					return fmt.Errorf("group reference missing")
				}
				return &MissingActionReferenceError{Reference: a, Location: location}
			}
		case "direct", "reject":
			if a.Ref != "" {
				return fmt.Errorf("built-in action must not have reference")
			}
		case "hijack-dns":
			if a.Ref != "" || location.Kind != "rule" {
				return fmt.Errorf("DNS hijack is a reference-free rule action")
			}
		default:
			return fmt.Errorf("unknown action kind")
		}
		return nil
	}
	for i, resource := range p.Resources {
		if resource.DownloadVia != nil && !resource.HasLocation("remote") {
			return fmt.Errorf("resources[%d].downloadVia: local resources do not need a download route", i)
		}
		if resource.DownloadVia != nil && resource.DownloadVia.Kind == "reject" {
			return fmt.Errorf("resources[%d].downloadVia: rejecting a resource download is not allowed", i)
		}
		if resource.DownloadVia != nil {
			if err := validateAction(*resource.DownloadVia, ProfileActionLocation{Kind: "resource", ID: resource.ID}); err != nil {
				return fmt.Errorf("resources[%d].downloadVia: %w", i, err)
			}
		}
	}
	for i, g := range p.Groups {
		switch g.Kind {
		case "manual", "url-test", "fallback", "load-balance":
		default:
			return fmt.Errorf("groups[%d]: unknown strategy", i)
		}
		if g.Dynamic != nil {
			if err := ValidateFilter(*g.Dynamic); err != nil {
				return fmt.Errorf("groups[%d].dynamic: %w", i, err)
			}
		}
		if g.EmptyFallback != "" && g.EmptyFallback != "direct" && g.EmptyFallback != "omit" {
			return fmt.Errorf("groups[%d].emptyFallback: unsupported empty fallback %q", i, g.EmptyFallback)
		}
		if g.Icon != "" {
			if strings.ContainsAny(g.Icon, " \t\r\n") {
				return fmt.Errorf("groups[%d].icon: invalid whitespace in icon URI", i)
			}
			u, err := url.Parse(g.Icon)
			if err != nil || ((u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "data") || ((u.Scheme == "https" || u.Scheme == "http") && u.Host == "")) {
				return fmt.Errorf("groups[%d].icon: must be an http(s) URL or data URI", i)
			}
		}
		members := ResolveGroupMembers(g, p.Endpoints)
		if len(members) == 0 && g.EmptyFallback != "omit" {
			return fmt.Errorf("groups[%d]: no members after selection", i)
		}
		for _, m := range members {
			if m.Kind == "reject" {
				return fmt.Errorf("groups[%d]: reject is not a connection member", i)
			}
			if err := validateAction(m, ProfileActionLocation{Kind: "group", ID: g.ID}); err != nil {
				return fmt.Errorf("groups[%d]: %w", i, err)
			}
		}
		if g.Kind != "manual" {
			u, err := url.Parse(g.TestURL)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
				return fmt.Errorf("groups[%d]: explicit HTTPS test URL required", i)
			}
			if g.IntervalSeconds < 1 {
				return fmt.Errorf("groups[%d]: positive test interval required", i)
			}
		}
		if g.ToleranceMS < 0 || g.ToleranceMS > 65535 {
			return fmt.Errorf("groups[%d]: tolerance out of range", i)
		}
		if g.XrayFallbackEndpointID != "" {
			if g.Kind != "url-test" && g.Kind != "load-balance" {
				return fmt.Errorf("groups[%d].xrayFallbackEndpointId: requires an Xray health-tested group", i)
			}
			if g.Dynamic != nil {
				return fmt.Errorf("groups[%d].xrayFallbackEndpointId: automatic membership cannot guarantee the fallback is outside the group", i)
			}
			if !endpoints[g.XrayFallbackEndpointID] {
				return fmt.Errorf("groups[%d].xrayFallbackEndpointId: endpoint reference missing", i)
			}
			for _, member := range ResolveGroupMembers(g, p.Endpoints) {
				if member.Kind == "endpoint" && member.Ref == g.XrayFallbackEndpointID {
					return fmt.Errorf("groups[%d].xrayFallbackEndpointId: fallback endpoint must be outside the tested members", i)
				}
			}
		}
		if g.Kind == "load-balance" && g.Strategy != "consistent-hashing" && g.Strategy != "round-robin" && g.Strategy != "sticky-sessions" && g.Strategy != "least-load" {
			return fmt.Errorf("groups[%d]: explicit supported balancing strategy required", i)
		}
		if g.XrayLeastLoad != nil {
			if g.Kind != "load-balance" || g.Strategy != "least-load" {
				return fmt.Errorf("groups[%d].xrayLeastLoad: settings require the Xray least-load strategy", i)
			}
			if err := ValidateXrayLeastLoadSettings(g.XrayLeastLoad); err != nil {
				return fmt.Errorf("groups[%d].xrayLeastLoad: %w", i, err)
			}
		}
	}
	state := map[string]int{}
	var visit func(string) error
	visit = func(id string) error {
		if state[id] == 1 {
			return fmt.Errorf("group cycle at %s", id)
		}
		if state[id] == 2 {
			return nil
		}
		state[id] = 1
		for _, a := range groups[id].Members {
			if a.Kind == "group" {
				if err := visit(a.Ref); err != nil {
					return err
				}
			}
		}
		state[id] = 2
		return nil
	}
	for _, g := range p.Groups {
		if err := visit(g.ID); err != nil {
			return err
		}
	}
	if err := validateAction(p.DefaultAction, ProfileActionLocation{Kind: "default"}); err != nil {
		return fmt.Errorf("defaultAction: %w", err)
	}
	if err := validateRuntime(p.Runtime); err != nil {
		return err
	}
	customInboundTags := map[string]bool{}
	for _, inb := range p.Runtime.Inbounds {
		customInboundTags[inb.EffectiveTag()] = true
	}
	ruleIDs := map[string]bool{}
	for i, r := range p.Rules {
		if !ValidID(r.ID) || ruleIDs[r.ID] {
			return fmt.Errorf("rules[%d]: invalid or duplicate identity", i)
		}
		ruleIDs[r.ID] = true
		if err := validateAction(r.Action, ProfileActionLocation{Kind: "rule", ID: r.ID}); err != nil {
			return fmt.Errorf("rules[%d].action: %w", i, err)
		}
		if err := validateMatchWithInbounds(r.Match, resources, customInboundTags, 0); err != nil {
			return fmt.Errorf("rules[%d].match: %w", i, err)
		}
		if r.NoResolve && r.Match.Op != "ip-cidr" && r.Match.Op != "source-ip-cidr" && r.Match.Op != "geoip" && r.Match.Op != "resource" {
			return fmt.Errorf("rules[%d].noResolve: only IP or rule-set conditions support no-resolve", i)
		}
		if matchUsesServerPrincipal(r.Match) {
			return fmt.Errorf("rules[%d].match: server principal conditions are only valid in server policies", i)
		}
		if matchUsesTUNInbound(r.Match) && !RuntimeHasEnabledTUN(p.Runtime) {
			return fmt.Errorf("rules[%d].match: TUN inbound condition requires an enabled TUN", i)
		}
	}
	return nil
}

// ValidateXrayLeastLoadSettings checks fields shared by client and server
// Xray leastLoad balancing. Outbound identity matching is validated by the
// owning profile or server program.
func ValidateXrayLeastLoadSettings(settings *XrayLeastLoad) error {
	if settings == nil {
		return nil
	}
	if settings.Expected < 0 || settings.Expected > 100 || settings.MaxRTTMS < 0 || settings.MaxRTTMS > 600000 ||
		math.IsNaN(settings.FailureTolerance) || settings.FailureTolerance < 0 || settings.FailureTolerance > 1 || len(settings.BaselinesMS) > 16 || len(settings.Costs) > 128 {
		return fmt.Errorf("setting out of range")
	}
	for _, baseline := range settings.BaselinesMS {
		if baseline < 1 || baseline > 600000 {
			return fmt.Errorf("baseline out of range")
		}
	}
	for i, cost := range settings.Costs {
		_, regexErr := regexp.Compile(cost.Match)
		if cost.Match == "" || len(cost.Match) > 256 || math.IsNaN(cost.Value) || cost.Value <= 0 || cost.Value > 1000 || cost.Regexp && regexErr != nil {
			return fmt.Errorf("cost %d has invalid match or weight", i)
		}
	}
	return nil
}

func matchUsesServerPrincipal(match MatchExpression) bool {
	if match.Op == "server-principal" {
		return true
	}
	for _, child := range match.Children {
		if matchUsesServerPrincipal(child) {
			return true
		}
	}
	return false
}

func matchUsesTUNInbound(match MatchExpression) bool {
	if match.Op == "inbound" && match.Value == "tun" {
		return true
	}
	for _, child := range match.Children {
		if matchUsesTUNInbound(child) {
			return true
		}
	}
	return false
}

// ValidateClientEndpointConnection validates endpoint data shared by source
// processing and profile compilation. Protocol-specific options are validated
// by the selected renderer, which knows the target core and version.
func ValidateClientEndpointConnection(endpoint ClientEndpoint) error {
	connection := endpoint.Connection
	if connection.Protocol == "wireguard" {
		if endpoint.WireGuard == nil || endpoint.OpenVPN != nil || endpoint.OpenVPNDNS != nil ||
			!reflect.DeepEqual(connection, Connection{Protocol: "wireguard", Host: connection.Host, Port: connection.Port}) {
			return fmt.Errorf("WireGuard requires dedicated tunnel settings")
		}
		if err := ValidateConnection(Connection{Protocol: "socks", Host: connection.Host, Port: connection.Port}); err != nil {
			return err
		}
		if len(endpoint.WireGuard.Peers) == 0 || endpoint.WireGuard.Peers[0].Endpoint != net.JoinHostPort(connection.Host, strconv.Itoa(connection.Port)) {
			return fmt.Errorf("WireGuard connection location must match its first peer")
		}
		return ValidateWireGuard(*endpoint.WireGuard)
	}
	if endpoint.WireGuard != nil {
		return fmt.Errorf("WireGuard settings require a WireGuard connection")
	}
	if connection.Transport != nil && connection.Transport.FinalMask != nil {
		for _, mask := range connection.Transport.FinalMask.TCP {
			if mask.Type == "filter" {
				return fmt.Errorf("FinalMask filter is listener-only")
			}
		}
		for _, mask := range connection.Transport.FinalMask.UDP {
			if mask.Type == "filter" {
				return fmt.Errorf("FinalMask filter is listener-only")
			}
		}
	}
	if connection.Protocol != "openvpn" {
		if endpoint.OpenVPN != nil || endpoint.OpenVPNDNS != nil {
			return fmt.Errorf("OpenVPN settings require an OpenVPN connection")
		}
		if t := connection.Transport; t != nil && t.Type == "xhttp" && (t.XHTTPStreamUpServerSecs != nil || t.XHTTPMaxBufferedPosts != 0 || t.XHTTPNoSSEHeader || t.XHTTPServerMaxHeaderBytes != 0) {
			return fmt.Errorf("XHTTP server-only options cannot be set on a client endpoint")
		}
		return ValidateConnection(connection)
	}
	if err := ValidateConnection(Connection{Protocol: "socks", Host: connection.Host, Port: connection.Port}); err != nil {
		return err
	}
	plain := Connection{Protocol: "openvpn", Host: connection.Host, Port: connection.Port, Username: connection.Username, Password: connection.Password}
	if !reflect.DeepEqual(connection, plain) || (connection.Username == "") != (connection.Password == "") || endpoint.OpenVPN == nil {
		return fmt.Errorf("OpenVPN requires endpoint settings and matching credentials")
	}
	if strings.ContainsAny(connection.Username, ":\r\n\x00") || strings.ContainsAny(connection.Password, "\r\n\x00") {
		return fmt.Errorf("OpenVPN credentials contain invalid characters")
	}
	if dns := endpoint.OpenVPNDNS; dns != nil {
		if !dns.Enabled && (dns.UseAsDefault || dns.AcceptDefaultResolvers != nil || dns.AcceptSearchDomain != nil) {
			return fmt.Errorf("OpenVPN DNS options require pushed DNS to be enabled")
		}
		if dns.UseAsDefault && (dns.AcceptDefaultResolvers == nil || !*dns.AcceptDefaultResolvers) {
			return fmt.Errorf("OpenVPN default DNS requires accepting pushed default resolvers")
		}
	}
	return nil
}

func ResolveGroupMembers(g PolicyGroup, endpoints []ClientEndpoint) []ActionRef {
	out := append([]ActionRef{}, g.Members...)
	seen := map[ActionRef]bool{}
	unique := out[:0]
	for _, m := range out {
		if !seen[m] {
			seen[m] = true
			unique = append(unique, m)
		}
	}
	out = unique
	if g.Dynamic != nil {
		for _, e := range endpoints {
			m := ActionRef{Kind: "endpoint", Ref: e.ID}
			if MatchesEndpoint(e, *g.Dynamic) && !seen[m] {
				seen[m] = true
				out = append(out, m)
			}
		}
	}
	if len(out) == 0 && g.EmptyFallback == "direct" {
		out = append(out, ActionRef{Kind: "direct"})
	}
	return out
}

// PruneOmittedGroups removes PolicyGroups configured with EmptyFallback=="omit"
// that resolve to zero members (transitively across parent groups) and strips
// references to omitted groups from surviving groups, rules, resources, and
// DefaultAction — matching Sub-Store-style dynamic regional group pruning.
func PruneOmittedGroups(p ClientProfileIR) ClientProfileIR {
	omitted := map[string]bool{}
	for {
		changed := false
		for _, g := range p.Groups {
			if omitted[g.ID] || g.EmptyFallback != "omit" {
				continue
			}
			resolved := ResolveGroupMembers(g, p.Endpoints)
			live := 0
			for _, m := range resolved {
				if m.Kind == "group" && omitted[m.Ref] {
					continue
				}
				live++
			}
			if live == 0 {
				omitted[g.ID] = true
				changed = true
			}
		}
		if !changed {
			break
		}
	}
	if len(omitted) == 0 {
		return p
	}
	fallbackDefault := p.DefaultAction
	if fallbackDefault.Kind == "group" && omitted[fallbackDefault.Ref] {
		fallbackDefault = ActionRef{Kind: "direct"}
	}
	p.DefaultAction = fallbackDefault

	keptGroups := make([]PolicyGroup, 0, len(p.Groups)-len(omitted))
	for _, g := range p.Groups {
		if omitted[g.ID] {
			continue
		}
		if len(g.Members) > 0 {
			nextMembers := make([]ActionRef, 0, len(g.Members))
			for _, m := range g.Members {
				if m.Kind == "group" && omitted[m.Ref] {
					continue
				}
				nextMembers = append(nextMembers, m)
			}
			g.Members = nextMembers
		}
		if len(ResolveGroupMembers(g, p.Endpoints)) == 0 {
			g.Members = []ActionRef{{Kind: "direct"}}
		}
		keptGroups = append(keptGroups, g)
	}
	p.Groups = keptGroups

	if len(p.Rules) > 0 {
		nextRules := make([]PolicyRule, len(p.Rules))
		for i, r := range p.Rules {
			if r.Action.Kind == "group" && omitted[r.Action.Ref] {
				r.Action = fallbackDefault
			}
			nextRules[i] = r
		}
		p.Rules = nextRules
	}
	if len(p.Resources) > 0 {
		nextRes := make([]RuleResource, len(p.Resources))
		for i, res := range p.Resources {
			if res.DownloadVia != nil && res.DownloadVia.Kind == "group" && omitted[res.DownloadVia.Ref] {
				res.DownloadVia = nil
			}
			nextRes[i] = res
		}
		p.Resources = nextRes
	}
	return p
}

func validateMatch(m MatchExpression, resources map[string]bool, depth int) error {
	return validateMatchWithInbounds(m, resources, nil, depth)
}

func validateMatchWithInbounds(m MatchExpression, resources map[string]bool, customInboundTags map[string]bool, depth int) error {
	if depth > 128 {
		return fmt.Errorf("expression exceeds safety depth limit")
	}
	if m.Op != "http-header" && m.Name != "" {
		return fmt.Errorf("match name is only valid for HTTP header matches")
	}
	switch m.Op {
	case "and", "or", "not":
		if m.Value != "" || len(m.Children) == 0 || m.Op == "not" && len(m.Children) != 1 {
			return fmt.Errorf("invalid boolean expression")
		}
		for _, child := range m.Children {
			if err := validateMatchWithInbounds(child, resources, customInboundTags, depth+1); err != nil {
				return err
			}
		}
	case "domain", "domain-suffix":
		if len(m.Children) != 0 || m.Value == "" || strings.ContainsAny(m.Value, " ,\t\r\n/:()[]") {
			return fmt.Errorf("invalid domain match")
		}
	case "domain-keyword":
		if len(m.Children) != 0 || m.Value == "" || len(m.Value) > 255 || strings.ContainsAny(m.Value, ",\t\r\n ") {
			return fmt.Errorf("invalid domain keyword match")
		}
	case "domain-regex":
		if len(m.Children) != 0 || m.Value == "" || len(m.Value) > 512 || strings.ContainsAny(m.Value, ",\t\r\n") {
			return fmt.Errorf("invalid domain regex match")
		}
		if _, err := regexp.Compile(m.Value); err != nil {
			return fmt.Errorf("invalid domain regex match: %w", err)
		}
	case "geoip", "geosite":
		if len(m.Children) != 0 || len(m.Value) > 80 {
			return fmt.Errorf("invalid geodata rule category")
		}
		if m.Op == "geoip" {
			if !ValidID(strings.TrimPrefix(m.Value, "!")) {
				return fmt.Errorf("invalid GeoIP category")
			}
		} else {
			for _, part := range strings.Split(m.Value, "@") {
				if !ValidID(part) {
					return fmt.Errorf("invalid GeoSite category or attribute")
				}
			}
		}
	case "ip-cidr", "source-ip-cidr", "local-ip-cidr":
		if len(m.Children) != 0 {
			return fmt.Errorf("leaf match has children")
		}
		if _, err := netip.ParsePrefix(m.Value); err != nil {
			return fmt.Errorf("invalid IP prefix")
		}
	case "interface-address":
		name, prefix, ok := strings.Cut(m.Value, "=")
		if len(m.Children) != 0 || !ok || name == "" || len(name) > 128 || strings.TrimSpace(name) != name || strings.ContainsAny(name, "=/\\") || strings.IndexFunc(name, unicode.IsControl) >= 0 {
			return fmt.Errorf("interface address match must use interface-name=IP-prefix")
		}
		if _, err := netip.ParsePrefix(prefix); err != nil {
			return fmt.Errorf("interface address match requires an IP prefix")
		}
	case "inbound":
		if len(m.Children) != 0 || (m.Value != "mixed" && m.Value != "tun" && !customInboundTags[m.Value]) {
			return fmt.Errorf("inbound match must select mixed, tun, or a configured custom inbound tag")
		}
	case "ip-version":
		if len(m.Children) != 0 || (m.Value != "4" && m.Value != "6") {
			return fmt.Errorf("IP version match must be 4 or 6")
		}
	case "source-ip-private", "destination-ip-private":
		if len(m.Children) != 0 || m.Value != "" {
			return fmt.Errorf("source IP private match takes no value or children")
		}
	case "application-protocol":
		if len(m.Children) != 0 || (m.Value != "http" && m.Value != "tls" && m.Value != "quic" && m.Value != "bittorrent") {
			return fmt.Errorf("application protocol match must be http, tls, quic or bittorrent")
		}
	case "http-header":
		validName := m.Name == ":method" || m.Name == ":path"
		if !validName {
			validName = m.Name != "" && len(m.Name) <= 128 && strings.TrimSpace(m.Name) == m.Name && strings.IndexFunc(m.Name, func(r rune) bool { return unicode.IsControl(r) || strings.ContainsRune("()<>@,;:\\\"/[]?={} \t", r) }) < 0
		}
		if len(m.Children) != 0 || !validName || m.Value == "" || len(m.Value) > 512 || strings.IndexFunc(m.Value, unicode.IsControl) >= 0 {
			return fmt.Errorf("HTTP header match requires a valid header name and non-empty text")
		}
	case "network":
		if len(m.Children) != 0 || (m.Value != "tcp" && m.Value != "udp") {
			return fmt.Errorf("network match must be tcp or udp")
		}
	case "network-icmp":
		if len(m.Children) != 0 || m.Value != "" {
			return fmt.Errorf("ICMP network match takes no value or children")
		}
	case "destination-port", "source-port":
		if len(m.Children) != 0 || !validPortList(m.Value) {
			return fmt.Errorf("invalid port, range or port list")
		}
	case "vless-route":
		if len(m.Children) != 0 || !validNumberRangeList(m.Value, 0, 65535) {
			return fmt.Errorf("invalid VLESS route number or range")
		}
	case "server-principal":
		if len(m.Children) != 0 || !ValidID(m.Value) {
			return fmt.Errorf("invalid server principal match")
		}
	case "resource":
		if len(m.Children) != 0 || !resources[m.Value] {
			return fmt.Errorf("rule resource reference missing")
		}
	default:
		return fmt.Errorf("unknown match operator")
	}
	return nil
}

func validPortList(value string) bool {
	if strings.Count(value, ",") >= 64 {
		return false
	}
	for _, part := range strings.Split(value, ",") {
		if !validDestinationPort(part) {
			return false
		}
	}
	return true
}

func validNumberRangeList(value string, minimum, maximum uint64) bool {
	if value == "" || strings.Count(value, ",") >= 64 {
		return false
	}
	for _, part := range strings.Split(value, ",") {
		first, last, ranged := strings.Cut(part, "-")
		low, err := strconv.ParseUint(first, 10, 16)
		if err != nil || low < minimum || low > maximum || strconv.FormatUint(low, 10) != first {
			return false
		}
		if ranged {
			high, err := strconv.ParseUint(last, 10, 16)
			if err != nil || high < low || high > maximum || strconv.FormatUint(high, 10) != last {
				return false
			}
		}
	}
	return true
}

func validDestinationPort(value string) bool {
	first, last, ranged := strings.Cut(value, "-")
	start, err := strconv.ParseUint(first, 10, 16)
	if err != nil || start == 0 || strconv.FormatUint(start, 10) != first {
		return false
	}
	if !ranged {
		return true
	}
	end, err := strconv.ParseUint(last, 10, 16)
	return err == nil && end >= start && strconv.FormatUint(end, 10) == last
}

var digestPattern = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

func ValidateRuleResource(r RuleResource) error {
	if r.DownloadVia != nil || r.DownloadHTTP != nil {
		return fmt.Errorf("resource manifests cannot contain profile-specific download settings")
	}
	if r.Visibility != "" && r.Visibility != "private" && r.Visibility != "public" {
		return fmt.Errorf("resource visibility must be public or private")
	}
	if r.UpdatePolicy != "pinned" && r.UpdatePolicy != "follow" {
		return fmt.Errorf("resource update policy required")
	}
	if len(r.Formats) == 0 {
		return fmt.Errorf("resource requires at least one format")
	}
	if len(r.Formats) > 8 {
		return fmt.Errorf("resource formats exceed maximum of 8")
	}
	seenFormats := map[string]bool{}
	for i, f := range r.Formats {
		switch f.Format {
		case "sing-box-source", "srs":
			if f.FormatVersion < 0 || f.FormatVersion > 5 {
				return fmt.Errorf("resource formats[%d] has unsupported sing-box formatVersion %d", i, f.FormatVersion)
			}
			if f.Behavior != "" && f.Behavior != "domain" && f.Behavior != "ipcidr" && f.Behavior != "classical" {
				return fmt.Errorf("resource formats[%d] has unsupported behavior %q", i, f.Behavior)
			}
		case "mihomo-yaml", "mihomo-text", "surge-list":
			if f.Behavior != "" && f.Behavior != "domain" && f.Behavior != "ipcidr" && f.Behavior != "classical" {
				return fmt.Errorf("resource formats[%d] mihomo format has unsupported behavior %q", i, f.Behavior)
			}
		case "mrs":
			if f.Behavior == "classical" || (f.Behavior != "" && f.Behavior != "domain" && f.Behavior != "ipcidr") {
				return fmt.Errorf("resource formats[%d] mrs behavior must be domain or ipcidr", i)
			}
		default:
			return fmt.Errorf("resource formats[%d] has unsupported format %q", i, f.Format)
		}
		if seenFormats[f.Format] {
			return fmt.Errorf("resource formats[%d] duplicates format %q", i, f.Format)
		}
		seenFormats[f.Format] = true
		if strings.ContainsAny(f.Revision, "\r\n\x00") {
			return fmt.Errorf("resource formats[%d] revision contains invalid characters", i)
		}
		if f.Location == "remote" && r.UpdatePolicy == "follow" {
			if f.Digest != "" && !digestPattern.MatchString(f.Digest) {
				return fmt.Errorf("resource formats[%d] digest must be a valid SHA-256 hex string", i)
			}
		} else if f.Revision == "" || !digestPattern.MatchString(f.Digest) {
			return fmt.Errorf("resource formats[%d] revision and accepted SHA-256 digest required", i)
		}
		switch f.Location {
		case "local":
			if f.Path == "" || f.Path == "." || f.Path == ".." || strings.Contains(f.Path, "\\") || path.IsAbs(f.Path) || path.Clean(f.Path) != f.Path || strings.HasPrefix(f.Path, "../") || f.URL != "" {
				return fmt.Errorf("resource formats[%d] path must be a safe relative path", i)
			}
		case "remote":
			u, err := url.Parse(f.URL)
			if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.Fragment != "" || f.Path != "" {
				return fmt.Errorf("resource formats[%d] requires an HTTPS URL without credentials or fragment", i)
			}
			if r.UpdatePolicy == "pinned" {
				return fmt.Errorf("pinned resources require local packaged files; remote clients cannot enforce digest")
			}
			if r.IntervalSeconds < 1 {
				return fmt.Errorf("remote resource requires positive update interval")
			}
		default:
			return fmt.Errorf("resource formats[%d] location must be local or remote", i)
		}
	}
	return nil
}

func validateRuleDownloadHTTP(profile ClientProfileIR, resource RuleResource) error {
	h := resource.DownloadHTTP
	if h == nil {
		return nil
	}
	if !resource.HasLocation("remote") {
		return fmt.Errorf("HTTP client options apply only to remote rule files")
	}
	if h.TLS != nil {
		for _, f := range resource.Formats {
			if f.Location == "remote" {
				if err := validateRuleDownloadTLS(f.URL, h.TLS, h.Engine); err != nil {
					return fmt.Errorf("invalid download TLS options: %w", err)
				}
			}
		}
	}
	if err := validateTransportHeaderValues(nil, h.Headers); err != nil {
		return fmt.Errorf("invalid custom download headers: %w", err)
	}
	if h.Engine != "" && h.Engine != "go" && h.Engine != "apple" {
		return fmt.Errorf("download HTTP engine must be go or apple")
	}
	if h.Version < 0 || h.Version > 3 {
		return fmt.Errorf("HTTP version must be automatic, HTTP/1.1, HTTP/2 or HTTP/3")
	}
	if h.DisableVersionFallback && h.Version == 0 {
		return fmt.Errorf("choose an HTTP version before disabling version fallback")
	}
	if len(h.BindInterface) > 128 || strings.ContainsAny(h.BindInterface, "\x00\r\n") {
		return fmt.Errorf("interface name is invalid")
	}
	if len(h.NetworkNamespace) > 256 || strings.TrimSpace(h.NetworkNamespace) != h.NetworkNamespace || strings.ContainsAny(h.NetworkNamespace, "\x00\r\n") {
		return fmt.Errorf("network namespace name or path is invalid")
	}
	if len(h.ProtectPath) > 1024 || strings.TrimSpace(h.ProtectPath) != h.ProtectPath || strings.ContainsAny(h.ProtectPath, "\x00\r\n") {
		return fmt.Errorf("platform protection path is invalid")
	}
	if h.IPv4BindAddress != "" {
		ip := net.ParseIP(h.IPv4BindAddress)
		if ip == nil || ip.To4() == nil {
			return fmt.Errorf("IPv4 bind address must be an IPv4 address")
		}
	}
	if h.IPv6BindAddress != "" {
		ip := net.ParseIP(h.IPv6BindAddress)
		if ip == nil || ip.To4() != nil {
			return fmt.Errorf("IPv6 bind address must be an IPv6 address")
		}
	}
	if h.ConnectTimeoutSeconds < 0 || h.ConnectTimeoutSeconds > 300 {
		return fmt.Errorf("connect timeout must be omitted for the core default or between 1 and 300 seconds")
	}
	if err := validateHTTPClientSeconds("TCP keep-alive", h.TCPKeepAliveSeconds); err != nil {
		return err
	}
	if err := validateHTTPClientSeconds("TCP keep-alive interval", h.TCPKeepAliveIntervalSeconds); err != nil {
		return err
	}
	if err := validateHTTPClientSeconds("fallback delay", h.FallbackDelaySeconds); err != nil {
		return err
	}
	if err := validateHTTPClientSeconds("HTTP idle timeout", h.IdleTimeoutSeconds); err != nil {
		return err
	}
	if err := validateHTTPClientSeconds("HTTP keep-alive period", h.KeepAlivePeriodSeconds); err != nil {
		return err
	}
	if h.DisableTCPKeepAlive && (h.TCPKeepAliveSeconds != 0 || h.TCPKeepAliveIntervalSeconds != 0) {
		return fmt.Errorf("TCP keep-alive durations conflict with disabled TCP keep-alive")
	}
	if h.NetworkStrategy != "" && h.NetworkStrategy != "default" && h.NetworkStrategy != "fallback" && h.NetworkStrategy != "hybrid" {
		return fmt.Errorf("network strategy must be default, fallback or hybrid")
	}
	if len(h.NetworkType) > 4 || len(h.FallbackNetworkType) > 4 {
		return fmt.Errorf("at most four network types may be selected")
	}
	for _, list := range [][]string{h.NetworkType, h.FallbackNetworkType} {
		seen := map[string]bool{}
		for _, network := range list {
			if network != "cellular" && network != "ethernet" && network != "other" && network != "wifi" || seen[network] {
				return fmt.Errorf("network types must be unique cellular, ethernet, other or wifi values")
			}
			seen[network] = true
		}
	}
	if len(h.FallbackNetworkType) > 0 && h.NetworkStrategy != "fallback" && h.NetworkStrategy != "hybrid" {
		return fmt.Errorf("fallback network types require fallback or hybrid network strategy")
	}
	if h.FallbackDelaySeconds > 0 && h.NetworkStrategy != "fallback" && h.NetworkStrategy != "hybrid" {
		return fmt.Errorf("fallback delay requires fallback or hybrid network strategy")
	}
	if (h.NetworkStrategy != "" && h.NetworkStrategy != "default" || len(h.NetworkType) > 0 || len(h.FallbackNetworkType) > 0 || h.FallbackDelaySeconds > 0) &&
		(h.BindInterface != "" || h.IPv4BindAddress != "" || h.IPv6BindAddress != "") {
		return fmt.Errorf("network strategy conflicts with explicit interface or bind addresses")
	}
	if h.DomainResolver != "" {
		found := h.DomainResolver == "rw-system-dns" && profile.Runtime.DNS == nil
		if profile.Runtime.DNS != nil {
			for _, server := range profile.Runtime.DNS.Servers {
				found = found || server.ID == h.DomainResolver
			}
		}
		if !found {
			return fmt.Errorf("domain resolver must reference a configured DNS server")
		}
	}
	if h.Version == 1 && hasHTTP2Options(h) || h.Version != 3 && hasHTTP3Options(h) {
		return fmt.Errorf("selected HTTP version does not support these HTTP/2 or HTTP/3 options")
	}
	if h.UDPFragment && h.Version != 3 {
		return fmt.Errorf("UDP fragmentation is available only with HTTP/3")
	}
	if h.StreamReceiveWindowBytes > (1<<32)-1 || h.ConnectionReceiveWindowBytes > (1<<32)-1 {
		return fmt.Errorf("HTTP/2 receive windows must not exceed 4294967295 bytes")
	}
	if h.MaxConcurrentStreams < 0 || h.MaxConcurrentStreams > 2147483647 {
		return fmt.Errorf("maximum concurrent streams is out of range")
	}
	if h.InitialPacketSize != 0 && (h.InitialPacketSize < 1200 || h.InitialPacketSize > 65527) {
		return fmt.Errorf("QUIC initial packet size must be between 1200 and 65527 bytes")
	}
	if reflect.DeepEqual(*h, RuleDownloadHTTP{}) {
		return fmt.Errorf("at least one HTTP client option must be selected")
	}
	return nil
}

func validateRuleDownloadTLS(rawURL string, options *RuleDownloadTLS, engine string) error {
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" {
		return fmt.Errorf("TLS options apply only to HTTPS rule files")
	}
	if options.InsecureSkipVerify {
		return fmt.Errorf("insecure TLS verification skip is not supported")
	}
	if options.ServerName != "" {
		name := strings.TrimSuffix(strings.ToLower(options.ServerName), ".")
		if len(name) > 253 || strings.ContainsAny(options.ServerName, " \t\r\n\x00:/?#@[]") ||
			(net.ParseIP(name) == nil && !dnsKeywordPattern.MatchString(name)) {
			return fmt.Errorf("server name must be a DNS hostname or IP address")
		}
	}
	if len(options.ALPN) > 16 {
		return fmt.Errorf("at most 16 ALPN protocols may be selected")
	}
	seenALPN := map[string]bool{}
	for _, protocol := range options.ALPN {
		if protocol == "" || len(protocol) > 255 || strings.ContainsAny(protocol, "\x00\r\n") || seenALPN[protocol] {
			return fmt.Errorf("ALPN protocols must be non-empty, unique values of at most 255 bytes")
		}
		seenALPN[protocol] = true
	}
	versions := map[string]int{"1.0": 10, "1.1": 11, "1.2": 12, "1.3": 13}
	min, max := 0, 99
	if options.MinVersion != "" {
		var ok bool
		min, ok = versions[options.MinVersion]
		if !ok {
			return fmt.Errorf("minimum TLS version must be 1.0, 1.1, 1.2 or 1.3")
		}
	}
	if options.MaxVersion != "" {
		var ok bool
		max, ok = versions[options.MaxVersion]
		if !ok {
			return fmt.Errorf("maximum TLS version must be 1.0, 1.1, 1.2 or 1.3")
		}
	}
	if min > max {
		return fmt.Errorf("minimum TLS version cannot exceed maximum TLS version")
	}
	if options.UTLSFingerprint != "" {
		fingerprints := map[string]bool{
			"chrome_psk": true, "chrome_psk_shuffle": true, "chrome_padding_psk_shuffle": true,
			"chrome_pq": true, "chrome_pq_psk": true, "chrome": true, "firefox": true,
			"edge": true, "safari": true, "360": true, "qq": true, "ios": true,
			"android": true, "random": true, "randomized": true,
		}
		if !fingerprints[strings.ToLower(options.UTLSFingerprint)] {
			return fmt.Errorf("uTLS fingerprint is not supported by sing-box")
		}
		if engine == "apple" {
			return fmt.Errorf("uTLS fingerprints require the Go HTTP engine")
		}
	}
	if engine == "apple" && (options.DisableSNI || options.ClientCertificate != "" || options.ClientCertificatePath != "" || options.ClientKey != "" || options.ClientKeyPath != "" || options.ECH != nil) {
		return fmt.Errorf("Apple HTTP engine does not support disabling SNI, client certificates or ECH")
	}
	if options.Certificate != "" {
		if len(options.Certificate) > 256*1024 {
			return fmt.Errorf("custom certificate bundle exceeds 256 KiB")
		}
		remaining := []byte(options.Certificate)
		count := 0
		for len(strings.TrimSpace(string(remaining))) > 0 {
			block, rest := pem.Decode(remaining)
			if block == nil || block.Type != "CERTIFICATE" || len(block.Headers) != 0 {
				return fmt.Errorf("custom certificate must contain PEM-encoded certificates")
			}
			if _, err := x509.ParseCertificate(block.Bytes); err != nil {
				return fmt.Errorf("custom certificate is invalid")
			}
			count++
			remaining = rest
		}
		if count == 0 || count > 16 {
			return fmt.Errorf("custom certificate bundle must contain 1 to 16 certificates")
		}
	}
	if len(options.CertificatePath) > 4096 || strings.TrimSpace(options.CertificatePath) != options.CertificatePath || strings.ContainsAny(options.CertificatePath, "\x00\r\n") {
		return fmt.Errorf("custom certificate path is invalid")
	}
	if (options.ClientCertificate != "" || options.ClientKey != "") &&
		(options.ClientCertificatePath != "" || options.ClientKeyPath != "") {
		return fmt.Errorf("choose inline client certificate and key or their file paths")
	}
	if (options.ClientCertificate == "") != (options.ClientKey == "") ||
		(options.ClientCertificatePath == "") != (options.ClientKeyPath == "") {
		return fmt.Errorf("client certificate and private key must be configured as a pair")
	}
	if options.ClientCertificate != "" {
		if len(options.ClientCertificate) > 256*1024 || len(options.ClientKey) > 256*1024 {
			return fmt.Errorf("inline client certificate or key exceeds 256 KiB")
		}
		if _, err := tls.X509KeyPair([]byte(options.ClientCertificate), []byte(options.ClientKey)); err != nil {
			return fmt.Errorf("client certificate and private key do not form a valid pair")
		}
	}
	for _, path := range []string{options.ClientCertificatePath, options.ClientKeyPath} {
		if len(path) > 4096 || strings.TrimSpace(path) != path || strings.ContainsAny(path, "\x00\r\n") {
			return fmt.Errorf("client certificate or key path is invalid")
		}
	}
	if ech := options.ECH; ech != nil {
		if options.MinVersion != "" && options.MinVersion != "1.3" || options.MaxVersion != "" && options.MaxVersion != "1.3" {
			return fmt.Errorf("ECH requires TLS 1.3")
		}
		if (ech.Config == "") == (ech.ConfigPath == "") {
			return fmt.Errorf("ECH requires exactly one public config or config path")
		}
		if ech.Config != "" {
			if err := ValidatePublicECHConfig(ech.Config); err != nil {
				return fmt.Errorf("invalid public ECH config: %w", err)
			}
		}
		if len(ech.ConfigPath) > 4096 || strings.TrimSpace(ech.ConfigPath) != ech.ConfigPath || strings.ContainsAny(ech.ConfigPath, "\x00\r\n") {
			return fmt.Errorf("ECH config path is invalid")
		}
		if ech.QueryServerName != "" {
			name := strings.TrimSuffix(strings.ToLower(ech.QueryServerName), ".")
			if len(name) > 253 || strings.ContainsAny(ech.QueryServerName, " \t\r\n\x00:/?#@[]") ||
				!dnsKeywordPattern.MatchString(name) || net.ParseIP(name) != nil {
				return fmt.Errorf("ECH query server name must be a DNS hostname")
			}
		}
		if reflect.DeepEqual(*ech, RuleDownloadECH{}) {
			return fmt.Errorf("ECH requires a config or config path")
		}
	}
	if len(options.CertificatePublicKeySHA256) > 16 {
		return fmt.Errorf("at most 16 certificate public key pins may be selected")
	}
	if len(options.CertificatePublicKeySHA256) > 0 && (options.Certificate != "" || options.CertificatePath != "") {
		return fmt.Errorf("certificate public key pins cannot be combined with a custom certificate or certificate path")
	}
	seenPins := map[string]bool{}
	for _, pin := range options.CertificatePublicKeySHA256 {
		decoded, err := base64.StdEncoding.Strict().DecodeString(pin)
		key := pin
		if err != nil || len(decoded) != sha256.Size || seenPins[key] {
			return fmt.Errorf("certificate public key pins must be unique base64-encoded 32-byte SHA-256 values")
		}
		seenPins[key] = true
	}
	if reflect.DeepEqual(*options, RuleDownloadTLS{}) {
		return fmt.Errorf("at least one TLS option must be selected")
	}
	return nil
}

func validateHTTPClientSeconds(name string, seconds int) error {
	if seconds < 0 || seconds > 86400 {
		return fmt.Errorf("%s must be omitted for the core default or between 1 and 86400 seconds", name)
	}
	return nil
}

func hasHTTP2Options(h *RuleDownloadHTTP) bool {
	return h.IdleTimeoutSeconds > 0 || h.KeepAlivePeriodSeconds > 0 || h.StreamReceiveWindowBytes > 0 ||
		h.ConnectionReceiveWindowBytes > 0 || h.MaxConcurrentStreams > 0
}

func hasHTTP3Options(h *RuleDownloadHTTP) bool {
	return h.InitialPacketSize > 0 || h.DisablePathMTUDiscovery
}

func validateRuntime(r ClientRuntime) error {
	if r.MixedPort < 0 || r.MixedPort > 65535 {
		return fmt.Errorf("runtime.mixedPort: invalid port")
	}
	if r.BindAddress != "" && r.BindAddress != "*" && net.ParseIP(r.BindAddress) == nil {
		return fmt.Errorf("runtime.bindAddress: must be an IP address or *")
	}
	switch r.Mode {
	case "", "rule", "global", "direct":
	default:
		return fmt.Errorf("runtime.mode: unsupported mode")
	}
	switch r.LogLevel {
	case "", "debug", "info", "warn", "warning", "error", "silent":
	default:
		return fmt.Errorf("runtime.logLevel: unsupported log level")
	}
	switch r.GlobalClientFingerprint {
	case "", "chrome", "firefox", "safari", "ios", "android", "edge", "360", "qq", "random":
	default:
		return fmt.Errorf("runtime.globalClientFingerprint: unsupported fingerprint")
	}
	switch r.FindProcessMode {
	case "", "strict", "always", "off":
	default:
		return fmt.Errorf("runtime.findProcessMode: unsupported findProcessMode")
	}
	if r.DNS != nil {
		seen := map[string]bool{}
		for _, s := range r.DNS.Servers {
			if !ValidID(s.ID) || seen[s.ID] || net.ParseIP(s.Address) == nil || s.Port < 0 || s.Port > 65535 {
				return fmt.Errorf("runtime.dns: invalid resolver identity, IP or port")
			}
			if s.ServerName != "" && s.VerifyName != "" {
				return fmt.Errorf("runtime.dns: choose either a TLS server name or a verification-only name")
			}
			name := s.ServerName
			if name == "" {
				name = s.VerifyName
			}
			if name != "" {
				if s.Type != "tls" && s.Type != "https" && s.Type != "quic" && s.Type != "http3" {
					return fmt.Errorf("runtime.dns: certificate name requires TLS, HTTPS, QUIC or HTTP/3")
				}
				if len(name) > 253 || !dnsHostPattern.MatchString(strings.ToLower(name)) || net.ParseIP(name) != nil {
					return fmt.Errorf("runtime.dns: certificate name must be a DNS hostname")
				}
			}
			if s.Path != "" {
				if (s.Type != "https" && s.Type != "http3") || !strings.HasPrefix(s.Path, "/") || strings.HasPrefix(s.Path, "//") ||
					strings.ContainsAny(s.Path, "?#\\ \r\n\t") {
					return fmt.Errorf("runtime.dns: resolver path must be an absolute HTTPS request path")
				}
				if _, err := url.ParseRequestURI(s.Path); err != nil {
					return fmt.Errorf("runtime.dns: malformed HTTPS request path")
				}
			}
			seen[s.ID] = true
			switch s.Type {
			case "udp", "tcp", "tls", "https", "quic", "http3":
			default:
				return fmt.Errorf("runtime.dns: unsupported resolver type")
			}
		}
		if !seen[r.DNS.Final] {
			return fmt.Errorf("runtime.dns: final resolver missing")
		}
		if r.DNS.Bootstrap != "" && !seen[r.DNS.Bootstrap] {
			return fmt.Errorf("runtime.dns: bootstrap resolver missing")
		}
		if r.DNS.Direct != "" && !seen[r.DNS.Direct] {
			return fmt.Errorf("runtime.dns: direct resolver missing")
		}
		for _, fb := range r.DNS.Fallback {
			if !seen[fb] {
				return fmt.Errorf("runtime.dns: fallback resolver %q missing", fb)
			}
		}
		if r.DNS.RespectRules && r.DNS.Bootstrap == "" {
			return fmt.Errorf("runtime.dns: respectRules requires a bootstrap resolver")
		}
		switch r.DNS.Mode {
		case "", "redir-host", "fake-ip":
		default:
			return fmt.Errorf("runtime.dns: unsupported mode")
		}
		if r.DNS.FakeIPRange != "" {
			if _, err := netip.ParsePrefix(r.DNS.FakeIPRange); err != nil {
				return fmt.Errorf("runtime.dns: invalid fakeIPRange CIDR")
			}
		}
		switch r.DNS.Strategy {
		case "", "prefer-ipv4", "prefer-ipv6", "ipv4-only", "ipv6-only":
		default:
			return fmt.Errorf("runtime.dns: unsupported strategy")
		}
		seenRules := map[string]bool{}
		for i, rule := range r.DNS.Rules {
			if rule.Match != "domain" && rule.Match != "domain-suffix" && rule.Match != "domain-keyword" && rule.Match != "domain-regex" {
				return fmt.Errorf("runtime.dns.rules[%d]: unsupported domain match", i)
			}
			domainName := strings.ToLower(strings.TrimSuffix(rule.Domain, "."))
			keyValue := domainName
			if rule.Match == "domain-regex" {
				if err := ValidateMatch(MatchExpression{Op: "domain-regex", Value: rule.Domain}, nil); err != nil {
					return fmt.Errorf("runtime.dns.rules[%d]: %w", i, err)
				}
				keyValue = rule.Domain
			} else {
				validDomain := dnsHostPattern.MatchString(domainName)
				if rule.Match == "domain-keyword" {
					validDomain = dnsKeywordPattern.MatchString(domainName)
				}
				if len(domainName) > 253 || !validDomain || net.ParseIP(domainName) != nil {
					return fmt.Errorf("runtime.dns.rules[%d]: invalid domain", i)
				}
			}
			key := rule.Match + ":" + keyValue
			if seenRules[key] {
				return fmt.Errorf("runtime.dns.rules[%d]: duplicate domain rule", i)
			}
			if rule.Addresses != nil {
				if rule.Match != "domain" || rule.Server != "" || len(rule.Addresses) == 0 || len(rule.Addresses) > 16 {
					return fmt.Errorf("runtime.dns.rules[%d]: static answers require an exact domain and cannot select a resolver", i)
				}
				seenAddresses := map[string]bool{}
				for _, address := range rule.Addresses {
					ip := net.ParseIP(address)
					if ip == nil || seenAddresses[ip.String()] {
						return fmt.Errorf("runtime.dns.rules[%d]: invalid or duplicate static IP answer", i)
					}
					seenAddresses[ip.String()] = true
				}
			} else if rule.Server == "" || !seen[rule.Server] {
				return fmt.Errorf("runtime.dns.rules[%d]: resolver missing", i)
			}
			seenRules[key] = true
		}
	}
	if r.TUN != nil && r.TUN.Enabled {
		if err := validateTUNIntent("runtime.tun", *r.TUN); err != nil {
			return err
		}
	}
	if r.Tailscale != nil {
		if err := validateClientTailscaleIntent("runtime.tailscale", *r.Tailscale); err != nil {
			return err
		}
	}
	if len(r.Inbounds) > 16 {
		return fmt.Errorf("runtime.inbounds: at most 16 custom inbounds are supported")
	}
	seenInboundIDs := map[string]bool{}
	seenInboundTags := map[string]bool{}
	if r.MixedPort > 0 {
		seenInboundTags["rw-mixed"] = true
	}
	if r.TUN != nil && r.TUN.Enabled {
		seenInboundTags["rw-tun"] = true
	}
	for i, inb := range r.Inbounds {
		prefix := fmt.Sprintf("runtime.inbounds[%d]", i)
		if !ValidID(inb.ID) || seenInboundIDs[inb.ID] {
			return fmt.Errorf("%s: invalid or duplicate inbound identity", prefix)
		}
		seenInboundIDs[inb.ID] = true
		tag := strings.TrimSpace(inb.Tag)
		if tag == "" {
			tag = "rw-in-" + inb.ID
		}
		if len(tag) > 128 || strings.ContainsAny(tag, ",\r\n\t") {
			return fmt.Errorf("%s.tag: invalid inbound tag", prefix)
		}
		if seenInboundTags[tag] {
			return fmt.Errorf("%s.tag: duplicate inbound tag %q", prefix, tag)
		}
		seenInboundTags[tag] = true
		switch inb.Type {
		case "mixed", "http", "socks":
			if inb.Port < 1 || inb.Port > 65535 {
				return fmt.Errorf("%s.port: must be between 1 and 65535", prefix)
			}
			if inb.Listen != "" && inb.Listen != "*" && net.ParseIP(inb.Listen) == nil {
				return fmt.Errorf("%s.listen: must be an IP address or *", prefix)
			}
			if inb.TUN != nil {
				return fmt.Errorf("%s.tun: TUN options apply only to tun inbounds", prefix)
			}
			if inb.SetSystemProxy != nil && inb.Type == "socks" {
				return fmt.Errorf("%s.setSystemProxy: system proxy applies only to mixed or http inbounds", prefix)
			}
		case "tun":
			if inb.Port != 0 || inb.Listen != "" {
				return fmt.Errorf("%s: tun inbound cannot specify listen address or port", prefix)
			}
			tunCfg := TUNIntent{Enabled: true, Addresses: []string{"172.19.0.1/30"}, AutoRoute: true}
			if inb.TUN != nil {
				tunCfg = *inb.TUN
				tunCfg.Enabled = true
			}
			if err := validateTUNIntent(prefix+".tun", tunCfg); err != nil {
				return err
			}
		default:
			return fmt.Errorf("%s.type: unsupported inbound type %q", prefix, inb.Type)
		}
	}
	return nil
}

func validateTUNIntent(prefix string, t TUNIntent) error {
	if len(t.Addresses) == 0 {
		return fmt.Errorf("%s: explicit interface addresses required", prefix)
	}
	for _, address := range t.Addresses {
		if _, err := netip.ParsePrefix(address); err != nil {
			return fmt.Errorf("%s: invalid interface address", prefix)
		}
	}
	switch t.Stack {
	case "", "system", "gvisor", "mixed":
	default:
		return fmt.Errorf("%s: unsupported stack", prefix)
	}
	if t.MTU != 0 && (t.MTU < 576 || t.MTU > 65535) {
		return fmt.Errorf("%s: mtu must be between 576 and 65535", prefix)
	}
	return nil
}

func validateClientTailscaleIntent(prefix string, t ClientTailscaleIntent) error {
	for _, s := range []string{t.Name, t.GroupName, t.AuthKey, t.Hostname, t.ExitNode} {
		if len(s) > 512 || strings.IndexFunc(s, unicode.IsControl) >= 0 {
			return fmt.Errorf("%s: invalid control characters or length", prefix)
		}
	}
	if t.EffectiveEndpointName() == t.EffectiveGroupName() {
		return fmt.Errorf("%s: endpoint name and group name must be distinct", prefix)
	}
	if t.GroupIcon != "" {
		if strings.ContainsAny(t.GroupIcon, " \t\r\n") {
			return fmt.Errorf("%s.groupIcon: invalid whitespace in icon URI", prefix)
		}
		u, err := url.Parse(t.GroupIcon)
		if err != nil || ((u.Scheme != "https" && u.Scheme != "http" && u.Scheme != "data") || ((u.Scheme == "https" || u.Scheme == "http") && u.Host == "")) {
			return fmt.Errorf("%s.groupIcon: must be an http(s) URL or data URI", prefix)
		}
	}
	if t.ControlURL != "" {
		u, err := url.Parse(t.ControlURL)
		if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
			return fmt.Errorf("%s.controlUrl: must be an HTTPS URL without credentials, query, or fragment", prefix)
		}
	}
	if t.Hostname != "" && (strings.ContainsAny(t.Hostname, " /\\\t\r\n\x00") || len(t.Hostname) > 253) {
		return fmt.Errorf("%s.hostname: invalid hostname", prefix)
	}
	if t.ExitNode != "" && strings.ContainsAny(t.ExitNode, " /\\\t\r\n\x00") {
		return fmt.Errorf("%s.exitNode: invalid exit node", prefix)
	}
	if t.StateDirectory != "" {
		clean := path.Clean(t.StateDirectory)
		if path.IsAbs(t.StateDirectory) || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.ContainsAny(t.StateDirectory, "\\\x00\r\n") {
			return fmt.Errorf("%s.stateDirectory: must be a clean relative directory", prefix)
		}
	}
	if len(t.MagicDNSSuffixes) > 32 {
		return fmt.Errorf("%s.magicDnsSuffixes: at most 32 suffixes are supported", prefix)
	}
	for _, raw := range t.MagicDNSSuffixes {
		s := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		s = strings.TrimPrefix(s, "+.")
		s = strings.TrimPrefix(s, "*.")
		s = strings.TrimPrefix(s, ".")
		if s == "" || len(s) > 253 || !dnsHostPattern.MatchString(s) {
			return fmt.Errorf("%s.magicDnsSuffixes: invalid domain suffix %q", prefix, raw)
		}
	}
	return nil
}

// ValidateMatch is shared by server and client scopes. Their action validators
// remain separate so a client cannot acquire server forwarding authority.
func ValidateMatch(m MatchExpression, resources []RuleResource) error {
	ids := map[string]bool{}
	for _, r := range resources {
		ids[r.ID] = true
	}
	return validateMatch(m, ids, 0)
}

// Headers remain typed intent, never an arbitrary native configuration patch.
// Host has one authoritative field and values may contain credentials.
func validateTransportHeaders(headers map[string]string) error {
	return validateTransportHeaderValues(headers, nil)
}

func validateTransportHeaderValues(headers map[string]string, alternatives map[string][]string) error {
	return validateTransportHeaderValuesWithHost(headers, alternatives, false)
}

func validateTransportHeaderValuesWithHost(headers map[string]string, alternatives map[string][]string, allowHost bool) error {
	if len(headers) != 0 && len(alternatives) != 0 {
		return fmt.Errorf("use either single-value or multiple-value transport headers")
	}
	if len(headers)+len(alternatives) > 32 {
		return fmt.Errorf("too many transport headers")
	}
	seen := map[string]bool{}
	size := 0
	if len(headers) != 0 {
		alternatives = make(map[string][]string, len(headers))
		for key, value := range headers {
			alternatives[key] = []string{value}
		}
	}
	for key, values := range alternatives {
		lower := strings.ToLower(key)
		if key == "" || (!allowHost && lower == "host") || seen[lower] {
			return fmt.Errorf("ambiguous transport header name")
		}
		switch lower {
		case "connection", "upgrade", "sec-websocket-key", "sec-websocket-version", "sec-websocket-extensions", "content-length", "transfer-encoding", "trailer":
			return fmt.Errorf("TRANSPORT_HEADER_RESERVED: core-owned handshake or framing header cannot be overridden")
		}
		seen[lower] = true
		for _, c := range key {
			if !(c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.ContainsRune("!#$%&'*+-.^_`|~", c)) {
				return fmt.Errorf("invalid transport header name")
			}
		}
		if len(values) == 0 || len(values) > 32 {
			return fmt.Errorf("transport header requires 1–32 values")
		}
		for _, value := range values {
			for _, c := range value {
				if c == '\r' || c == '\n' || c == 0 || c == 127 || c < 32 && c != '\t' {
					return fmt.Errorf("invalid transport header value")
				}
			}
			size += len(key) + len(value)
		}
		if size > 8192 {
			return fmt.Errorf("transport headers exceed size limit")
		}
	}
	return nil
}

func validateOpenVPNClientConnection(c Connection) error {
	if err := ValidateNode(Node{ID: "openvpn-connection", Name: "openvpn-connection", Host: c.Host, Port: c.Port, Protocol: "socks"}); err != nil {
		return err
	}
	if c.Username == "" || c.Password == "" || strings.ContainsAny(c.Username+c.Password, "\r\n\x00") || strings.Contains(c.Username, ":") {
		return fmt.Errorf("OpenVPN connection requires a username and password pair")
	}
	plain := Connection{Protocol: "openvpn", Host: c.Host, Port: c.Port, Username: c.Username, Password: c.Password}
	if !reflect.DeepEqual(c, plain) {
		return fmt.Errorf("OpenVPN connection contains unsupported connection options")
	}
	return nil
}

func validateCertFingerprint(fp string) error {
	if fp == "" {
		return nil
	}
	if len(fp) != 64 {
		return fmt.Errorf("TLS certificate fingerprint must be a 64-character SHA-256 hex digest")
	}
	if _, err := hex.DecodeString(fp); err != nil {
		return fmt.Errorf("TLS certificate fingerprint must be valid hex")
	}
	return nil
}
