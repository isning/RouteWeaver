// Package managedxray embeds the unchanged pinned upstream Xray module behind a
// policy-enforcing dispatcher. This is a distinct executable, not a stock-core
// configuration extension.
package managedxray

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"

	applog "github.com/xtls/xray-core/app/log"
	"github.com/xtls/xray-core/app/proxyman"
	"github.com/xtls/xray-core/common/geodata"
	xnet "github.com/xtls/xray-core/common/net"
	"github.com/xtls/xray-core/common/serial"
	"github.com/xtls/xray-core/core"
	"github.com/xtls/xray-core/infra/conf"
	"github.com/xtls/xray-core/proxy/freedom"
	xhttp "github.com/xtls/xray-core/proxy/http"
	"github.com/xtls/xray-core/proxy/shadowsocks"
	"github.com/xtls/xray-core/proxy/shadowsocks_2022"
	"github.com/xtls/xray-core/proxy/socks"
	"github.com/xtls/xray-core/proxy/trojan"
	"github.com/xtls/xray-core/proxy/vless"
	vlessinbound "github.com/xtls/xray-core/proxy/vless/inbound"
	"github.com/xtls/xray-core/proxy/vmess"
	vmessinbound "github.com/xtls/xray-core/proxy/vmess/inbound"
	"github.com/xtls/xray-core/transport/internet"
	xhttpupgrade "github.com/xtls/xray-core/transport/internet/httpupgrade"
	xreality "github.com/xtls/xray-core/transport/internet/reality"
	"github.com/xtls/xray-core/transport/internet/splithttp"
	xtcp "github.com/xtls/xray-core/transport/internet/tcp"
	xtls "github.com/xtls/xray-core/transport/internet/tls"
	xwebsocket "github.com/xtls/xray-core/transport/internet/websocket"
	"google.golang.org/protobuf/proto"
	"routeweaver/internal/entrypolicy"
)

const AdapterID = "routeweaver/managed-xray"
const Version = "26.10.31-rw1"
const CoreVersion = "26.10.31"
const PolicyFile = "entry-policy.json"
const maxJSONDepth = 128

var identifier = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]{0,127}$`)

type managedTLSOptions struct {
	pinned        bool
	allowInsecure bool
	echSockopt    bool
}

type managedTLSProbe struct {
	PinnedPeerCertSha256 json.RawMessage `json:"pinnedPeerCertSha256"`
	AllowInsecure        bool            `json:"allowInsecure"`
	ECHSockopt           json.RawMessage `json:"echSockopt"`
}

func (t *managedTLSOptions) UnmarshalJSON(raw []byte) error {
	trimmed := bytes.TrimSpace(raw)
	if bytes.Equal(trimmed, []byte("null")) {
		return nil
	}
	var probe managedTLSProbe
	if err := json.Unmarshal(trimmed, &probe); err != nil {
		return errors.New("invalid TLS settings")
	}
	if len(probe.PinnedPeerCertSha256) > 0 {
		t.pinned = true
	}
	if probe.AllowInsecure {
		t.allowInsecure = true
	}
	if len(probe.ECHSockopt) > 0 {
		t.echSockopt = true
	}
	return nil
}

// managedSocketOptions validates every sockopt occurrence strictly so native JSON
// object merging or duplicate keys cannot hide an unsafe option.
type managedSocketOptions struct {
	present     bool
	bad         bool
	badReason   string
	hasKey      bool
	dialerProxy string
}

var safeSocketKeys = map[string]bool{
	"mark":                 true,
	"tcpFastOpen":          true,
	"tcpKeepAliveIdle":     true,
	"tcpKeepAliveInterval": true,
	"tcpCongestion":        true,
	"tcpcongestion":        true,
	"tcpWindowClamp":       true,
	"tcpMaxSeg":            true,
	"tcpUserTimeout":       true,
	"v6only":               true,
	"V6Only":               true,
	"interface":            true,
	"domainStrategy":       true,
	"happyEyeballs":        true,
}

func (s *managedSocketOptions) UnmarshalJSON(raw []byte) error {
	if s.present {
		return errors.New("duplicate managed socket options")
	}
	s.present = true
	dec := json.NewDecoder(bytes.NewReader(raw))
	open, err := dec.Token()
	if err != nil || open != json.Delim('{') {
		return errors.New("unsupported managed socket options")
	}
	seen := map[string]bool{}
	for dec.More() {
		tok, err := dec.Token()
		if err != nil {
			return errors.New("invalid managed socket options")
		}
		key, ok := tok.(string)
		if !ok || seen[key] {
			return errors.New("duplicate or invalid managed socket option key")
		}
		seen[key] = true
		s.hasKey = true
		if key == "dialerProxy" {
			if err = dec.Decode(&s.dialerProxy); err != nil || !identifier.MatchString(s.dialerProxy) {
				return errors.New("invalid outbound dialerProxy tag")
			}
			continue
		}
		if !safeSocketKeys[key] {
			s.bad = true
			s.badReason = "unsupported managed socket option: " + key
			return errors.New(s.badReason)
		}
		if err = dec.Decode(new(any)); err != nil {
			return errors.New("invalid managed socket option value")
		}
	}
	if !s.hasKey {
		return errors.New("empty managed socket options")
	}
	closeTok, err := dec.Token()
	if err != nil || closeTok != json.Delim('}') || dec.Decode(new(any)) != io.EOF {
		return errors.New("invalid managed socket options")
	}
	return nil
}

type managedFinalMaskOptions struct {
	TCP []struct {
		Type string `json:"type"`
	} `json:"tcp"`
	UDP []struct {
		Type string `json:"type"`
	} `json:"udp"`
}

func (f managedFinalMaskOptions) validate() error {
	for _, mask := range f.TCP {
		if disallowedMaskType(mask.Type) {
			return errors.New("unsupported managed TCP finalmask type")
		}
	}
	for _, mask := range f.UDP {
		if disallowedMaskType(mask.Type) {
			return errors.New("unsupported managed UDP finalmask type")
		}
	}
	return nil
}

func disallowedMaskType(name string) bool {
	lower := strings.ToLower(strings.TrimSpace(name))
	return lower == "xdns" || lower == "xicmp" || lower == "realm"
}

type managedSplitHTTPOptions struct {
	DownloadSettings *managedStreamProfile    `json:"downloadSettings"`
	Extra            *managedSplitHTTPOptions `json:"extra"`
}

func (x *managedSplitHTTPOptions) validate(inbound bool, depth int) error {
	if x == nil {
		return nil
	}
	if depth > 4 {
		return errors.New("excessive xhttp extra nesting")
	}
	if x.DownloadSettings != nil {
		if inbound {
			return errors.New("inbound xhttp downloadSettings unsupported on managed path")
		}
		if err := x.DownloadSettings.validate(false, "", depth+1); err != nil {
			return err
		}
	}
	if x.Extra != nil {
		return x.Extra.validate(inbound, depth+1)
	}
	return nil
}

type managedProxyProtoTransport struct {
	AcceptProxyProtocol bool `json:"acceptProxyProtocol"`
}

type managedStreamProfile struct {
	Network     string                     `json:"network"`
	Method      string                     `json:"method"`
	Security    string                     `json:"security"`
	Sockopt     managedSocketOptions       `json:"sockopt"`
	TLS         managedTLSOptions          `json:"tlsSettings"`
	REALITY     managedREALITYOptions      `json:"realitySettings"`
	TCP         managedProxyProtoTransport `json:"tcpSettings"`
	Raw         managedProxyProtoTransport `json:"rawSettings"`
	WS          managedProxyProtoTransport `json:"wsSettings"`
	HTTPUpgrade managedProxyProtoTransport `json:"httpupgradeSettings"`
	XHTTP       *managedSplitHTTPOptions   `json:"xhttpSettings"`
	SplitHTTP   *managedSplitHTTPOptions   `json:"splithttpSettings"`
	FinalMask   managedFinalMaskOptions    `json:"finalmask"`
}

type managedREALITYOptions struct {
	Target json.RawMessage `json:"target"`
	Dest   json.RawMessage `json:"dest"`
}

func (r managedREALITYOptions) validate() error {
	for _, raw := range []json.RawMessage{r.Target, r.Dest} {
		if len(raw) == 0 {
			continue
		}
		var s string
		if json.Unmarshal(raw, &s) == nil {
			if strings.HasPrefix(s, "/") || strings.HasPrefix(s, "@") {
				return errors.New("REALITY Unix socket target unsupported")
			}
			continue
		}
		var obj struct {
			Address string `json:"address"`
		}
		if json.Unmarshal(raw, &obj) == nil {
			if strings.HasPrefix(obj.Address, "/") || strings.HasPrefix(obj.Address, "@") {
				return errors.New("REALITY Unix socket address unsupported")
			}
		}
	}
	return nil
}

func (s managedStreamProfile) effectiveNetwork() (string, error) {
	netName := strings.ToLower(strings.TrimSpace(s.Network))
	methodName := strings.ToLower(strings.TrimSpace(s.Method))
	if netName != "" && methodName != "" && netName != methodName {
		return "", errors.New("conflicting streamSettings network and method")
	}
	if netName == "" {
		netName = methodName
	}
	return netName, nil
}

func supportedTransportName(network string, inbound bool, protocol string) bool {
	switch network {
	case "", "raw", "tcp", "ws", "websocket", "httpupgrade", "xhttp", "splithttp", "grpc", "kcp", "mkcp":
		return true
	case "masque":
		return !inbound && protocol == "masque"
	default:
		return false
	}
}

func (s managedStreamProfile) validate(inbound bool, protocol string, depth int) error {
	if s.TLS.pinned {
		return errors.New("certificate pinning unsupported on managed path")
	}
	if s.TLS.allowInsecure {
		return errors.New("allowInsecure TLS unsupported on managed path")
	}
	if s.TLS.echSockopt {
		return errors.New("echSockopt unsupported on managed path")
	}
	network, err := s.effectiveNetwork()
	if err != nil {
		return err
	}
	if !supportedTransportName(network, inbound, protocol) {
		if inbound {
			return errors.New("unsupported managed entry transport")
		}
		return errors.New("unsupported managed egress transport")
	}
	security := strings.ToLower(strings.TrimSpace(s.Security))
	switch security {
	case "", "none", "tls", "reality":
	default:
		if inbound {
			return errors.New("unsupported entry security")
		}
		return errors.New("unsupported egress security")
	}
	if s.TCP.AcceptProxyProtocol || s.Raw.AcceptProxyProtocol || s.WS.AcceptProxyProtocol || s.HTTPUpgrade.AcceptProxyProtocol {
		return errors.New("acceptProxyProtocol unsupported on managed path")
	}
	if s.Sockopt.bad {
		return errors.New(s.Sockopt.badReason)
	}
	if inbound && s.Sockopt.dialerProxy != "" {
		return errors.New("dialerProxy unsupported on managed inbound")
	}
	if depth > 0 && s.Sockopt.dialerProxy != "" {
		return errors.New("dialerProxy unsupported in nested xhttp downloadSettings")
	}
	if err := s.REALITY.validate(); err != nil {
		return err
	}
	if err := s.FinalMask.validate(); err != nil {
		return err
	}
	if err := s.XHTTP.validate(inbound, depth); err != nil {
		return err
	}
	if err := s.SplitHTTP.validate(inbound, depth); err != nil {
		return err
	}
	return nil
}

func managedProxyProtocol(protocol string) bool {
	switch protocol {
	case "vless", "vmess", "trojan", "shadowsocks", "socks", "http", "wireguard", "masque":
		return true
	default:
		return false
	}
}

func validateManagedDetours(protocols, detours map[string]string) error {
	for tag, via := range detours {
		if !managedProxyProtocol(protocols[tag]) || !managedProxyProtocol(protocols[via]) {
			return errors.New("managed dialerProxy must reference a supported outbound proxy")
		}
	}
	done := map[string]bool{}
	for tag := range detours {
		path := map[string]bool{}
		for current := tag; current != "" && !done[current]; current = detours[current] {
			if path[current] {
				return errors.New("cyclic managed dialerProxy chain")
			}
			path[current] = true
		}
		for current := range path {
			done[current] = true
		}
	}
	return nil
}

func DecodeDescriptor(r io.Reader) (entrypolicy.Descriptor, error) {
	var d entrypolicy.Descriptor
	dec := json.NewDecoder(io.LimitReader(r, 1<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&d); err != nil {
		return d, errors.New("invalid policy descriptor")
	}
	if dec.Decode(new(any)) != io.EOF {
		return d, errors.New("trailing policy descriptor data")
	}
	return d, nil
}

// Validate preserves native JSON grammar and adds a fail-closed capability and
// authenticated-principal mapping check. A successfully parsed stock file alone
// never demonstrates managed enforcement.
func Validate(native []byte, d entrypolicy.Descriptor) error {
	r, err := New(native, d, validationAdmission{})
	if err != nil {
		return err
	}
	return r.Close()
}

type validationAdmission struct{}

func (validationAdmission) Acquire(context.Context, entrypolicy.AdmissionRequest) (entrypolicy.Lease, error) {
	return entrypolicy.Lease{}, errors.New("validation never admits traffic")
}
func (validationAdmission) Release(context.Context, string) error { return nil }

func collectAllowCIDRs(d entrypolicy.Descriptor) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(d.DestinationPolicy.AllowCIDRs))
	for _, cidr := range d.DestinationPolicy.AllowCIDRs {
		if !seen[cidr] {
			seen[cidr] = true
			out = append(out, cidr)
		}
	}
	for _, policy := range d.EntryDestinationPolicies {
		for _, cidr := range policy.AllowCIDRs {
			if !seen[cidr] {
				seen[cidr] = true
				out = append(out, cidr)
			}
		}
	}
	sort.Strings(out)
	return out
}

type rawConfigDocument struct {
	Log struct {
		Access string `json:"access"`
		Error  string `json:"error"`
	} `json:"log"`
	API       json.RawMessage `json:"api"`
	Reverse   json.RawMessage `json:"reverse"`
	FakeDNS   json.RawMessage `json:"fakedns"`
	Outbounds []struct {
		Tag           string          `json:"tag"`
		Protocol      string          `json:"protocol"`
		ProxySettings json.RawMessage `json:"proxySettings"`
		Settings      struct {
			Redirect string          `json:"redirect"`
			Reverse  json.RawMessage `json:"reverse"`
			VNext    []struct {
				Users []struct {
					Flow    string          `json:"flow"`
					Reverse json.RawMessage `json:"reverse"`
				} `json:"users"`
			} `json:"vnext"`
		} `json:"settings"`
		Stream managedStreamProfile `json:"streamSettings"`
	} `json:"outbounds"`
	Inbounds []rawInboundConfig `json:"inbounds"`
}

type rawInboundUser struct {
	ID       string          `json:"id"`
	Email    string          `json:"email"`
	Method   string          `json:"method"`
	Password string          `json:"password"`
	Flow     string          `json:"flow"`
	Reverse  json.RawMessage `json:"reverse"`
	Address  string          `json:"address"`
}

type rawInboundAccount struct {
	User string `json:"user"`
	Pass string `json:"pass"`
}

type rawInboundConfig struct {
	Tag      string `json:"tag"`
	Listen   string `json:"listen"`
	Protocol string `json:"protocol"`
	Settings struct {
		Decryption       string              `json:"decryption"`
		Flow             string              `json:"flow"`
		Method           string              `json:"method"`
		Password         string              `json:"password"`
		Network          string              `json:"network"`
		Auth             string              `json:"auth"`
		UDP              bool                `json:"udp"`
		AllowTransparent bool                `json:"allowTransparent"`
		Clients          []rawInboundUser    `json:"clients"`
		Users            []json.RawMessage   `json:"users"`
		Accounts         []rawInboundAccount `json:"accounts"`
		Fallbacks        []json.RawMessage   `json:"fallbacks"`
	} `json:"settings"`
	Stream   managedStreamProfile `json:"streamSettings"`
	Sniffing struct {
		Enabled      bool     `json:"enabled"`
		RouteOnly    bool     `json:"routeOnly"`
		MetadataOnly bool     `json:"metadataOnly"`
		DestOverride []string `json:"destOverride"`
	} `json:"sniffing"`
}

func validateDescriptorBindings(d entrypolicy.Descriptor) (map[string]entrypolicy.Binding, error) {
	if err := d.DestinationDNS.Validate(); err != nil {
		return nil, err
	}
	if err := ValidateDestinationPolicy(d.DestinationPolicy); err != nil {
		return nil, err
	}
	if len(d.Bindings) == 0 || len(d.Bindings) > 1000 {
		return nil, errors.New("invalid binding count")
	}
	if len(d.EntryDestinationPolicies) > 0 && len(d.DestinationPolicy.AllowCIDRs) > 0 {
		return nil, errors.New("process and entry destination policies are mutually exclusive")
	}
	entries := map[string]bool{}
	bindings := map[string]entrypolicy.Binding{}
	for _, b := range d.Bindings {
		for _, v := range []string{b.SubjectID, b.AccountID, b.RouteID, b.EntryID, b.InboundTag, b.CredentialVersion, b.PolicyRevision, b.CycleID} {
			if !identifier.MatchString(v) {
				return nil, errors.New("invalid policy binding identity")
			}
		}
		entries[b.EntryID] = true
		key := b.InboundTag + "\x00" + b.SubjectID
		if _, ok := bindings[key]; ok {
			return nil, errors.New("duplicate policy binding")
		}
		bindings[key] = b
	}
	if len(d.EntryDestinationPolicies) > 0 {
		if len(d.EntryDestinationPolicies) != len(entries) {
			return nil, errors.New("entry destination policies must cover all bound entries")
		}
		for entry, policy := range d.EntryDestinationPolicies {
			if !entries[entry] {
				return nil, errors.New("destination policy has no bound entry")
			}
			if err := ValidateDestinationPolicy(policy); err != nil {
				return nil, err
			}
		}
	}
	if err := entrypolicy.ValidateTerminalCapacity(d.Bindings); err != nil {
		return nil, err
	}
	return bindings, nil
}

func validateOutbounds(raw rawConfigDocument) error {
	protocols := map[string]string{}
	detours := map[string]string{}
	for _, out := range raw.Outbounds {
		switch out.Protocol {
		case "freedom", "blackhole", "socks", "http", "shadowsocks", "vless", "vmess", "trojan", "wireguard", "masque", "dns":
		default:
			return errors.New("unsupported managed egress protocol")
		}
		if err := out.Stream.validate(false, out.Protocol, 0); err != nil {
			return err
		}
		// proxySettings is an alternative native chaining mechanism. Reject it
		// rather than permit hidden edges to escape dialerProxy graph validation.
		if len(out.ProxySettings) != 0 {
			return errors.New("managed outbound proxySettings unsupported; use dialerProxy")
		}
		if out.Protocol == "freedom" && out.Settings.Redirect != "" {
			return errors.New("freedom redirect unsupported on managed path")
		}
		if out.Protocol == "vless" {
			if len(out.Settings.Reverse) > 0 {
				return errors.New("reverse egress unsupported on managed path")
			}
			for _, endpoint := range out.Settings.VNext {
				for _, user := range endpoint.Users {
					if len(user.Reverse) > 0 {
						return errors.New("reverse egress unsupported on managed path")
					}
				}
			}
		}
		if out.Tag != "" {
			if _, exists := protocols[out.Tag]; exists || !identifier.MatchString(out.Tag) {
				return errors.New("duplicate or invalid outbound tag")
			}
			protocols[out.Tag] = out.Protocol
		}
		if out.Stream.Sockopt.dialerProxy != "" {
			if out.Tag == "" {
				return errors.New("managed dialerProxy requires a named outbound")
			}
			detours[out.Tag] = out.Stream.Sockopt.dialerProxy
		}
	}
	return validateManagedDetours(protocols, detours)
}

func validateInboundSniffing(in rawInboundConfig) error {
	if !in.Sniffing.Enabled {
		return nil
	}
	if !in.Sniffing.RouteOnly || in.Sniffing.MetadataOnly {
		return errors.New("managed sniffing requires routeOnly without metadataOnly")
	}
	for _, item := range in.Sniffing.DestOverride {
		lower := strings.ToLower(strings.TrimSpace(item))
		if lower == "fakedns" || lower == "fakedns+others" {
			return errors.New("fakedns sniffing unsupported on managed path")
		}
	}
	return nil
}

func isValidVisionFlow(flow string) bool {
	return flow == "" || flow == "xtls-rprx-vision" || flow == "xtls-rprx-vision-udp443"
}

func isSS2022MultiUserCipher(method string) bool {
	switch strings.ToLower(method) {
	case "2022-blake3-aes-128-gcm", "2022-blake3-aes-256-gcm":
		return true
	default:
		return false
	}
}

func isLegacySSAEADCipher(method string) bool {
	switch strings.ToLower(method) {
	case "aes-128-gcm", "aead_aes_128_gcm",
		"aes-256-gcm", "aead_aes_256_gcm",
		"chacha20-poly1305", "aead_chacha20_poly1305", "chacha20-ietf-poly1305",
		"xchacha20-poly1305", "aead_xchacha20_poly1305", "xchacha20-ietf-poly1305":
		return true
	default:
		return false
	}
}

func validateInbound(in rawInboundConfig, bindings map[string]entrypolicy.Binding, seen map[string]bool) error {
	if strings.HasPrefix(in.Listen, "/") || strings.HasPrefix(in.Listen, "@") {
		return errors.New("Unix socket listeners are unsupported on managed path")
	}
	switch in.Protocol {
	case "vless", "vmess", "trojan", "shadowsocks", "socks", "http":
	default:
		return errors.New("unsupported managed inbound protocol")
	}
	if err := in.Stream.validate(true, in.Protocol, 0); err != nil {
		return err
	}
	if err := validateInboundSniffing(in); err != nil {
		return err
	}
	if len(in.Settings.Fallbacks) > 0 {
		return errors.New("inbound fallbacks unsupported on managed path")
	}

	identities := map[string]bool{}
	credentials := map[string]bool{}
	bindIdentity := func(subject, cred string) error {
		if subject == "" || identities[subject] {
			return errors.New("duplicate or missing managed authenticated identity")
		}
		identities[subject] = true
		if cred == "" || credentials[cred] {
			return errors.New("missing or duplicate native credential")
		}
		credentials[cred] = true
		key := in.Tag + "\x00" + subject
		if _, ok := bindings[key]; !ok || seen[key] {
			return errors.New("native authenticated identity has no unique policy mapping")
		}
		seen[key] = true
		return nil
	}

	switch in.Protocol {
	case "vless", "vmess", "trojan":
		if in.Protocol == "vless" {
			if in.Settings.Decryption == "" {
				return errors.New("managed VLESS requires decryption setting")
			}
			if !isValidVisionFlow(in.Settings.Flow) {
				return errors.New("unsupported VLESS inbound flow")
			}
		} else {
			if in.Settings.Decryption != "" || in.Settings.Flow != "" {
				return errors.New("invalid managed VMess or Trojan authentication settings")
			}
		}
		clients := in.Settings.Clients
		if len(clients) == 0 && len(in.Settings.Users) > 0 {
			for _, rawUser := range in.Settings.Users {
				var u rawInboundUser
				if err := json.Unmarshal(rawUser, &u); err != nil {
					return errors.New("invalid managed inbound user")
				}
				clients = append(clients, u)
			}
		} else if len(clients) > 0 && len(in.Settings.Users) > 0 {
			return errors.New("ambiguous inbound users and clients")
		}
		if len(clients) == 0 {
			return errors.New("managed inbound requires authenticated users")
		}
		for _, user := range clients {
			if len(user.Reverse) > 0 {
				return errors.New("reverse users are unsupported")
			}
			if in.Protocol == "vless" {
				if !isValidVisionFlow(user.Flow) {
					return errors.New("unsupported VLESS flow")
				}
			} else if user.Flow != "" {
				return errors.New("flow is unsupported for non-VLESS protocol")
			}
			var cred string
			if in.Protocol == "trojan" {
				if user.ID != "" {
					return errors.New("managed Trojan users require a unique password")
				}
				cred = user.Password
			} else {
				if user.Password != "" {
					return errors.New("managed VLESS and VMess users require UUID credentials")
				}
				cred = user.ID
			}
			if err := bindIdentity(user.Email, cred); err != nil {
				return err
			}
		}
	case "shadowsocks":
		if strings.ToLower(strings.TrimSpace(in.Settings.Network)) != "tcp" {
			return errors.New("managed Shadowsocks requires tcp network only")
		}
		if in.Settings.Flow != "" || len(in.Settings.Users) > 0 || len(in.Settings.Clients) == 0 {
			return errors.New("managed Shadowsocks requires per-principal clients")
		}
		ss2022 := isSS2022MultiUserCipher(in.Settings.Method)
		legacyAEAD := in.Settings.Method == "" || isLegacySSAEADCipher(in.Settings.Method)
		if ss2022 {
			if in.Settings.Password == "" {
				return errors.New("managed SS2022 inbound requires server password")
			}
		} else if legacyAEAD {
			if in.Settings.Password != "" {
				return errors.New("managed legacy Shadowsocks uses per-client credentials without server password")
			}
		} else {
			return errors.New("unsupported managed Shadowsocks cipher")
		}
		for _, user := range in.Settings.Clients {
			if user.Address != "" || user.ID != "" || len(user.Reverse) > 0 {
				return errors.New("unsupported managed Shadowsocks client option")
			}
			if ss2022 {
				if user.Method != "" {
					return errors.New("managed SS2022 client must not override server method")
				}
			} else if !isLegacySSAEADCipher(user.Method) {
				return errors.New("managed legacy Shadowsocks client requires valid AEAD method")
			}
			if err := bindIdentity(user.Email, user.Password); err != nil {
				return err
			}
		}
	case "socks":
		if in.Settings.Flow != "" || in.Settings.Auth != "password" || in.Settings.UDP || len(in.Settings.Users) > 0 || len(in.Settings.Accounts) == 0 {
			return errors.New("managed SOCKS requires password auth, udp=false, and accounts")
		}
		for _, acct := range in.Settings.Accounts {
			if acct.Pass == "" {
				return errors.New("managed SOCKS account requires password")
			}
			if err := bindIdentity(acct.User, acct.User+"\x00"+acct.Pass); err != nil {
				return err
			}
		}
	case "http":
		if in.Settings.Flow != "" || in.Settings.AllowTransparent || len(in.Settings.Users) > 0 || len(in.Settings.Accounts) == 0 {
			return errors.New("managed HTTP requires non-transparent accounts")
		}
		for _, acct := range in.Settings.Accounts {
			if acct.Pass == "" {
				return errors.New("managed HTTP account requires password")
			}
			if err := bindIdentity(acct.User, acct.User+"\x00"+acct.Pass); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateInbounds(raw rawConfigDocument, bindings map[string]entrypolicy.Binding) error {
	if len(raw.Inbounds) == 0 {
		return errors.New("no managed public entries")
	}
	seen := map[string]bool{}
	tags := map[string]bool{}
	for _, in := range raw.Inbounds {
		if tags[in.Tag] || !identifier.MatchString(in.Tag) {
			return errors.New("duplicate or invalid inbound tag")
		}
		tags[in.Tag] = true
		if err := validateInbound(in, bindings, seen); err != nil {
			return err
		}
	}
	if len(seen) != len(bindings) {
		return errors.New("policy binding has no native authenticated identity")
	}
	return nil
}

var (
	logConfigType                  = serial.GetMessageType((*applog.Config)(nil))
	receiverConfigType             = serial.GetMessageType((*proxyman.ReceiverConfig)(nil))
	senderConfigType               = serial.GetMessageType((*proxyman.SenderConfig)(nil))
	tlsConfigType                  = serial.GetMessageType((*xtls.Config)(nil))
	realityConfigType              = serial.GetMessageType((*xreality.Config)(nil))
	splithttpConfigType            = serial.GetMessageType((*splithttp.Config)(nil))
	tcpConfigType                  = serial.GetMessageType((*xtcp.Config)(nil))
	websocketConfigType            = serial.GetMessageType((*xwebsocket.Config)(nil))
	httpupgradeConfigType          = serial.GetMessageType((*xhttpupgrade.Config)(nil))
	freedomConfigType              = serial.GetMessageType((*freedom.Config)(nil))
	vlessInboundConfigType         = serial.GetMessageType((*vlessinbound.Config)(nil))
	vlessAccountType               = serial.GetMessageType((*vless.Account)(nil))
	vmessInboundConfigType         = serial.GetMessageType((*vmessinbound.Config)(nil))
	vmessAccountType               = serial.GetMessageType((*vmess.Account)(nil))
	trojanServerConfigType         = serial.GetMessageType((*trojan.ServerConfig)(nil))
	trojanAccountType              = serial.GetMessageType((*trojan.Account)(nil))
	shadowsocksServerConfigType    = serial.GetMessageType((*shadowsocks.ServerConfig)(nil))
	shadowsocksAccountType         = serial.GetMessageType((*shadowsocks.Account)(nil))
	shadowsocks2022MultiConfigType = serial.GetMessageType((*shadowsocks_2022.MultiUserServerConfig)(nil))
	shadowsocks2022AccountType     = serial.GetMessageType((*shadowsocks_2022.Account)(nil))
	socksServerConfigType          = serial.GetMessageType((*socks.ServerConfig)(nil))
	httpServerConfigType           = serial.GetMessageType((*xhttp.ServerConfig)(nil))
)

func isAllowedXrayLogTarget(target string) bool {
	switch target {
	case "", "none", "stdout", "stderr":
		return true
	default:
		return false
	}
}

func inspectCompiledInboundProxy(tag string, ps *serial.TypedMessage, bindings map[string]entrypolicy.Binding, seen map[string]bool) error {
	if ps == nil {
		return errors.New("missing compiled inbound proxy settings")
	}
	identities := map[string]bool{}
	credentials := map[string]bool{}
	bindIdentity := func(subject, cred string) error {
		if subject == "" || identities[subject] {
			return errors.New("duplicate or missing compiled authenticated identity")
		}
		identities[subject] = true
		if cred == "" || credentials[cred] {
			return errors.New("missing or duplicate compiled credential")
		}
		credentials[cred] = true
		key := tag + "\x00" + subject
		if _, ok := bindings[key]; !ok || seen[key] {
			return errors.New("compiled authenticated identity has no unique policy mapping")
		}
		seen[key] = true
		return nil
	}

	switch ps.Type {
	case vlessInboundConfigType:
		var cfg vlessinbound.Config
		if err := proto.Unmarshal(ps.Value, &cfg); err != nil {
			return err
		}
		if cfg.Decryption == "" {
			return errors.New("managed VLESS requires decryption setting")
		}
		if len(cfg.Fallbacks) > 0 {
			return errors.New("inbound fallbacks unsupported on managed path")
		}
		if len(cfg.Users) == 0 {
			return errors.New("managed inbound requires authenticated users")
		}
		for _, u := range cfg.Users {
			if u == nil || u.Account == nil || u.Account.Type != vlessAccountType {
				return errors.New("invalid compiled VLESS account")
			}
			var acct vless.Account
			if err := proto.Unmarshal(u.Account.Value, &acct); err != nil {
				return err
			}
			if acct.Reverse != nil {
				return errors.New("reverse users are unsupported")
			}
			if !isValidVisionFlow(acct.Flow) {
				return errors.New("unsupported VLESS flow")
			}
			if err := bindIdentity(u.Email, acct.Id); err != nil {
				return err
			}
		}
	case vmessInboundConfigType:
		var cfg vmessinbound.Config
		if err := proto.Unmarshal(ps.Value, &cfg); err != nil {
			return err
		}
		if len(cfg.User) == 0 {
			return errors.New("managed inbound requires authenticated users")
		}
		for _, u := range cfg.User {
			if u == nil || u.Account == nil || u.Account.Type != vmessAccountType {
				return errors.New("invalid compiled VMess account")
			}
			var acct vmess.Account
			if err := proto.Unmarshal(u.Account.Value, &acct); err != nil {
				return err
			}
			if err := bindIdentity(u.Email, acct.Id); err != nil {
				return err
			}
		}
	case trojanServerConfigType:
		var cfg trojan.ServerConfig
		if err := proto.Unmarshal(ps.Value, &cfg); err != nil {
			return err
		}
		if len(cfg.Fallbacks) > 0 {
			return errors.New("inbound fallbacks unsupported on managed path")
		}
		if len(cfg.Users) == 0 {
			return errors.New("managed inbound requires authenticated users")
		}
		for _, u := range cfg.Users {
			if u == nil || u.Account == nil || u.Account.Type != trojanAccountType {
				return errors.New("invalid compiled Trojan account")
			}
			var acct trojan.Account
			if err := proto.Unmarshal(u.Account.Value, &acct); err != nil {
				return err
			}
			if err := bindIdentity(u.Email, acct.Password); err != nil {
				return err
			}
		}
	case shadowsocksServerConfigType:
		var cfg shadowsocks.ServerConfig
		if err := proto.Unmarshal(ps.Value, &cfg); err != nil {
			return err
		}
		if len(cfg.Network) != 1 || cfg.Network[0] != xnet.Network_TCP {
			return errors.New("managed Shadowsocks requires tcp network only")
		}
		if len(cfg.Users) == 0 {
			return errors.New("managed Shadowsocks requires per-principal clients")
		}
		for _, u := range cfg.Users {
			if u == nil || u.Account == nil || u.Account.Type != shadowsocksAccountType {
				return errors.New("invalid compiled Shadowsocks account")
			}
			var acct shadowsocks.Account
			if err := proto.Unmarshal(u.Account.Value, &acct); err != nil {
				return err
			}
			switch acct.CipherType {
			case shadowsocks.CipherType_AES_128_GCM,
				shadowsocks.CipherType_AES_256_GCM,
				shadowsocks.CipherType_CHACHA20_POLY1305,
				shadowsocks.CipherType_XCHACHA20_POLY1305:
			default:
				return errors.New("managed legacy Shadowsocks client requires valid AEAD method")
			}
			if err := bindIdentity(u.Email, acct.Password); err != nil {
				return err
			}
		}
	case shadowsocks2022MultiConfigType:
		var cfg shadowsocks_2022.MultiUserServerConfig
		if err := proto.Unmarshal(ps.Value, &cfg); err != nil {
			return err
		}
		if len(cfg.Network) != 1 || cfg.Network[0] != xnet.Network_TCP {
			return errors.New("managed Shadowsocks requires tcp network only")
		}
		if !isSS2022MultiUserCipher(cfg.Method) || cfg.Key == "" {
			return errors.New("managed SS2022 inbound requires supported cipher and server key")
		}
		if len(cfg.Users) == 0 {
			return errors.New("managed Shadowsocks requires per-principal clients")
		}
		for _, u := range cfg.Users {
			if u == nil || u.Account == nil || u.Account.Type != shadowsocks2022AccountType {
				return errors.New("invalid compiled SS2022 account")
			}
			var acct shadowsocks_2022.Account
			if err := proto.Unmarshal(u.Account.Value, &acct); err != nil {
				return err
			}
			if err := bindIdentity(u.Email, acct.Key); err != nil {
				return err
			}
		}
	case socksServerConfigType:
		var cfg socks.ServerConfig
		if err := proto.Unmarshal(ps.Value, &cfg); err != nil {
			return err
		}
		if cfg.AuthType != socks.AuthType_PASSWORD || cfg.UdpEnabled || len(cfg.Accounts) == 0 {
			return errors.New("managed SOCKS requires password auth, udp=false, and accounts")
		}
		for user, pass := range cfg.Accounts {
			if pass == "" {
				return errors.New("managed SOCKS account requires password")
			}
			if err := bindIdentity(user, user+"\x00"+pass); err != nil {
				return err
			}
		}
	case httpServerConfigType:
		var cfg xhttp.ServerConfig
		if err := proto.Unmarshal(ps.Value, &cfg); err != nil {
			return err
		}
		if cfg.AllowTransparent || len(cfg.Accounts) == 0 {
			return errors.New("managed HTTP requires non-transparent accounts")
		}
		for user, pass := range cfg.Accounts {
			if pass == "" {
				return errors.New("managed HTTP account requires password")
			}
			if err := bindIdentity(user, user+"\x00"+pass); err != nil {
				return err
			}
		}
	default:
		return errors.New("unsupported compiled inbound proxy protocol")
	}
	return nil
}

func inspectStreamConfig(sc *internet.StreamConfig, inbound bool, protocol string, depth int) error {
	if sc == nil {
		return nil
	}
	if depth > 4 {
		return errors.New("excessive stream downloadSettings nesting")
	}
	netName := strings.ToLower(sc.ProtocolName)
	if !supportedTransportName(netName, inbound, protocol) {
		return errors.New("built stream transport unsupported on managed path")
	}
	for _, ts := range sc.TransportSettings {
		if ts == nil || ts.Settings == nil {
			continue
		}
		switch ts.Settings.Type {
		case tcpConfigType:
			var cfg xtcp.Config
			if err := proto.Unmarshal(ts.Settings.Value, &cfg); err != nil {
				return err
			}
			if cfg.AcceptProxyProtocol {
				return errors.New("acceptProxyProtocol unsupported on managed path")
			}
		case websocketConfigType:
			var cfg xwebsocket.Config
			if err := proto.Unmarshal(ts.Settings.Value, &cfg); err != nil {
				return err
			}
			if cfg.AcceptProxyProtocol {
				return errors.New("acceptProxyProtocol unsupported on managed path")
			}
		case httpupgradeConfigType:
			var cfg xhttpupgrade.Config
			if err := proto.Unmarshal(ts.Settings.Value, &cfg); err != nil {
				return err
			}
			if cfg.AcceptProxyProtocol {
				return errors.New("acceptProxyProtocol unsupported on managed path")
			}
		}
		if ts.Settings.Type == splithttpConfigType {
			var cfg splithttp.Config
			if err := proto.Unmarshal(ts.Settings.Value, &cfg); err != nil {
				return err
			}
			if cfg.DownloadSettings != nil {
				if inbound {
					return errors.New("inbound splithttp downloadSettings unsupported on managed path")
				}
				if err := inspectStreamConfig(cfg.DownloadSettings, false, protocol, depth+1); err != nil {
					return err
				}
			}
		}
	}
	switch sc.SecurityType {
	case "", tlsConfigType, realityConfigType:
	default:
		return errors.New("built stream security unsupported on managed path")
	}
	for _, sec := range sc.SecuritySettings {
		if sec == nil {
			continue
		}
		switch sec.Type {
		case tlsConfigType:
			var tc xtls.Config
			if err := proto.Unmarshal(sec.Value, &tc); err != nil {
				return err
			}
			if len(tc.PinnedPeerCertSha256) > 0 {
				return errors.New("certificate pinning unsupported on managed path")
			}
			if tc.EchSocketSettings != nil {
				return errors.New("echSockopt unsupported on managed path")
			}
		case realityConfigType:
			var rc xreality.Config
			if err := proto.Unmarshal(sec.Value, &rc); err != nil {
				return err
			}
			if strings.HasPrefix(rc.Dest, "/") || strings.HasPrefix(rc.Dest, "@") {
				return errors.New("REALITY Unix socket target unsupported")
			}
		default:
			return errors.New("built stream security unsupported on managed path")
		}
	}
	if ss := sc.SocketSettings; ss != nil {
		if ss.AcceptProxyProtocol || ss.TcpMptcp || ss.Tproxy != internet.SocketConfig_Off || len(ss.TrustedXForwardedFor) > 0 || len(ss.CustomSockopt) > 0 || ss.Penetrate || ss.AddressPortStrategy != internet.AddressPortStrategy_None {
			return errors.New("built socket options unsupported on managed path")
		}
		if inbound && ss.DialerProxy != "" {
			return errors.New("dialerProxy unsupported on managed inbound")
		}
		if depth > 0 && ss.DialerProxy != "" {
			return errors.New("dialerProxy unsupported in nested splithttp downloadSettings")
		}
		ss.TrustedXForwardedFor = nil
	}
	for _, mask := range append(append([]*serial.TypedMessage(nil), sc.Tcpmasks...), sc.Udpmasks...) {
		if mask == nil {
			continue
		}
		lower := strings.ToLower(mask.Type)
		if strings.Contains(lower, "xdns") || strings.Contains(lower, "xicmp") || strings.Contains(lower, "realm") {
			return errors.New("unsupported finalmask on managed path")
		}
	}
	return nil
}

// inspectAndSyncBuiltConfig enforces protobuf-level invariants after upstream JSON
// compilation and mirrors entrypolicy AllowCIDRs into freedom.FinalRules in memory.
// Upstream Xray 26.10.31 applies defaultBlockPrivateRule on freedom for proxy
// inbounds, so approved private/loopback CIDRs from entry-policy.json must be
// explicitly appended without mutating the operator's on-disk config.json.
func inspectAndSyncBuiltConfig(out *core.Config, allowCIDRs []string, bindings map[string]entrypolicy.Binding) error {
	if len(out.Inbound) == 0 {
		return errors.New("no compiled managed inbounds")
	}
	for _, app := range out.App {
		if app == nil || app.Type != logConfigType {
			continue
		}
		var lc applog.Config
		if err := proto.Unmarshal(app.Value, &lc); err != nil {
			return err
		}
		if !isAllowedXrayLogTarget(lc.AccessLogPath) || !isAllowedXrayLogTarget(lc.ErrorLogPath) {
			return errors.New("managed xray forbids file log targets")
		}
	}
	var cidrRules []*geodata.IPRule
	if len(allowCIDRs) > 0 {
		var err error
		cidrRules, err = geodata.ParseIPRules(allowCIDRs)
		if err != nil {
			return fmt.Errorf("invalid destination policy CIDRs for native freedom sync: %w", err)
		}
	}
	seenTags := map[string]bool{}
	seenBindings := map[string]bool{}
	for _, in := range out.Inbound {
		if seenTags[in.Tag] || !identifier.MatchString(in.Tag) {
			return errors.New("duplicate or invalid compiled inbound tag")
		}
		seenTags[in.Tag] = true
		if in.ReceiverSettings == nil || in.ReceiverSettings.Type != receiverConfigType {
			return errors.New("missing receiver configuration")
		}
		var rc proxyman.ReceiverConfig
		if err := proto.Unmarshal(in.ReceiverSettings.Value, &rc); err != nil {
			return err
		}
		if rc.ReceiveOriginalDestination {
			return errors.New("transparent original-destination receive unsupported")
		}
		if rc.Listen != nil {
			if _, ok := rc.Listen.Address.(*xnet.IPOrDomain_Domain); ok {
				return errors.New("Unix socket or domain listeners are unsupported on managed path")
			}
		}
		if rc.SniffingSettings != nil && rc.SniffingSettings.Enabled {
			if !rc.SniffingSettings.RouteOnly || rc.SniffingSettings.MetadataOnly {
				return errors.New("managed sniffing requires routeOnly without metadataOnly")
			}
			for _, protoName := range rc.SniffingSettings.DestinationOverride {
				lower := strings.ToLower(protoName)
				if lower == "fakedns" || lower == "fakedns+others" {
					return errors.New("fakedns sniffing unsupported on managed path")
				}
			}
		}
		if err := inspectStreamConfig(rc.StreamSettings, true, "", 0); err != nil {
			return err
		}
		in.ReceiverSettings = serial.ToTypedMessage(&rc)
		if err := inspectCompiledInboundProxy(in.Tag, in.ProxySettings, bindings, seenBindings); err != nil {
			return err
		}
	}
	if len(seenBindings) != len(bindings) {
		return errors.New("compiled inbound identities do not cover all policy bindings")
	}
	for _, outbound := range out.Outbound {
		protoTag := ""
		if outbound.ProxySettings != nil {
			if strings.Contains(strings.ToLower(outbound.ProxySettings.Type), "masque") {
				protoTag = "masque"
			}
			if outbound.ProxySettings.Type == freedomConfigType {
				var fc freedom.Config
				if err := proto.Unmarshal(outbound.ProxySettings.Value, &fc); err != nil {
					return err
				}
				if fc.DestinationOverride != nil {
					return errors.New("freedom redirect unsupported on managed path")
				}
				if len(cidrRules) > 0 {
					fc.FinalRules = append(fc.FinalRules, &freedom.FinalRuleConfig{
						Action: freedom.RuleAction_Allow,
						Ip:     cidrRules,
					})
					outbound.ProxySettings = serial.ToTypedMessage(&fc)
				}
			}
		}
		if outbound.SenderSettings != nil && outbound.SenderSettings.Type == senderConfigType {
			var sc proxyman.SenderConfig
			if err := proto.Unmarshal(outbound.SenderSettings.Value, &sc); err != nil {
				return err
			}
			if err := inspectStreamConfig(sc.StreamSettings, false, protoTag, 0); err != nil {
				return err
			}
			outbound.SenderSettings = serial.ToTypedMessage(&sc)
		}
	}
	return nil
}

func build(native []byte, d entrypolicy.Descriptor) (*core.Config, error) {
	if len(native) == 0 || len(native) > 8<<20 {
		return nil, errors.New("native config size out of bounds")
	}
	if core.Version() != CoreVersion || d.SchemaVersion != entrypolicy.SchemaVersion || d.AdapterID != AdapterID || d.RuntimeVersion != Version || d.CoreVersion != CoreVersion {
		return nil, errors.New("managed runtime or policy version mismatch")
	}
	bindings, err := validateDescriptorBindings(d)
	if err != nil {
		return nil, err
	}
	if err := validateNoDuplicateOrCaseVariantJSONKeys(native); err != nil {
		return nil, err
	}
	var raw rawConfigDocument
	dec := json.NewDecoder(bytes.NewReader(native))
	if err := dec.Decode(&raw); err != nil {
		return nil, errors.New("invalid native JSON")
	}
	if dec.Decode(new(any)) != io.EOF {
		return nil, errors.New("trailing native JSON data")
	}
	if !isAllowedXrayLogTarget(raw.Log.Access) || !isAllowedXrayLogTarget(raw.Log.Error) {
		return nil, errors.New("managed xray forbids file log targets")
	}
	if len(raw.API) > 0 || len(raw.Reverse) > 0 || len(raw.FakeDNS) > 0 {
		return nil, errors.New("dynamic inbound, reverse or fakedns APIs unsupported on managed path")
	}
	if err := validateOutbounds(raw); err != nil {
		return nil, err
	}
	if err := validateInbounds(raw, bindings); err != nil {
		return nil, err
	}
	var nativeConfig conf.Config
	if err := json.Unmarshal(native, &nativeConfig); err != nil {
		return nil, errors.New("invalid native config")
	}
	out, err := nativeConfig.Build()
	if err != nil {
		return nil, fmt.Errorf("native config rejected: %w", err)
	}
	if err := inspectAndSyncBuiltConfig(out, collectAllowCIDRs(d), bindings); err != nil {
		return nil, err
	}
	return out, nil
}

func validateNoDuplicateOrCaseVariantJSONKeys(raw []byte) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("invalid native JSON: %w", err)
	}
	if err := validateJSONToken(dec, tok, 0); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		return errors.New("trailing native JSON data")
	}
	return nil
}

func validateJSONToken(dec *json.Decoder, tok json.Token, depth int) error {
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		if depth >= maxJSONDepth {
			return errors.New("native JSON nesting depth exceeds limit")
		}
		seen := make(map[string]struct{})
		for dec.More() {
			kTok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("invalid native JSON: %w", err)
			}
			key, ok := kTok.(string)
			if !ok {
				return errors.New("invalid native JSON object key")
			}
			folded := foldJSONKey(key)
			if _, dup := seen[folded]; dup {
				return fmt.Errorf("duplicate or case-variant JSON key %q", key)
			}
			seen[folded] = struct{}{}
			vTok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("invalid native JSON: %w", err)
			}
			if err := validateJSONToken(dec, vTok, depth+1); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return fmt.Errorf("invalid native JSON: %w", err)
		}
	case '[':
		if depth >= maxJSONDepth {
			return errors.New("native JSON nesting depth exceeds limit")
		}
		for dec.More() {
			vTok, err := dec.Token()
			if err != nil {
				return fmt.Errorf("invalid native JSON: %w", err)
			}
			if err := validateJSONToken(dec, vTok, depth+1); err != nil {
				return err
			}
		}
		if _, err := dec.Token(); err != nil {
			return fmt.Errorf("invalid native JSON: %w", err)
		}
	}
	return nil
}

func foldJSONKey(key string) string {
	lower := strings.ToLower(key)
	if !strings.ContainsAny(lower, "ſK") {
		return lower
	}
	return strings.Map(func(r rune) rune {
		switch r {
		case 'ſ': // Latin small letter long s folds to 's' under strings.EqualFold
			return 's'
		case 'K': // Kelvin sign folds to 'k' under strings.EqualFold
			return 'k'
		default:
			return r
		}
	}, lower)
}
