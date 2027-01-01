package domain

import (
	"slices"
	"strings"
)

type OutboundMultiplexOptions struct {
	Brutal         *TCPBrutalOptions `json:"brutal,omitempty"`
	Enabled        bool              `json:"enabled"`
	Protocol       string            `json:"protocol,omitempty"`
	Padding        bool              `json:"padding,omitempty"`
	MaxConnections int               `json:"maxConnections,omitempty"`
	MinStreams     int               `json:"minStreams,omitempty"`
	MaxStreams     int               `json:"maxStreams,omitempty"`
}

// HysteriaOptions contains Hysteria v1 client settings. It is intentionally
// separate from Hysteria2 because the wire protocols and obfuscation models differ.
type HysteriaOptions struct {
	UpMbps             int      `json:"upMbps,omitempty"`
	DownMbps           int      `json:"downMbps,omitempty"`
	Obfs               string   `json:"obfs,omitempty"`
	Network            []string `json:"network,omitempty"`
	ServerPorts        []string `json:"serverPorts,omitempty"`
	HopIntervalSeconds int      `json:"hopIntervalSeconds,omitempty"`
}

// Connection is a resolved connection value. Credentials are only materialized
// for authorized export, never used as identity or included in diagnostics.
// SnellOptions uses the client wire version, with v4 clients connecting to v5 listeners.
type SnellOptions struct {
	UserKey  string `json:"userKey,omitempty"`
	Version  int    `json:"version"`
	Network  string `json:"network,omitempty"`
	Reuse    bool   `json:"reuse,omitempty"`
	ObfsMode string `json:"obfsMode,omitempty"`
	ObfsHost string `json:"obfsHost,omitempty"`
	Mode     string `json:"mode,omitempty"`
}

type Connection struct {
	Masque                        *MasqueOptions            `json:"masque,omitempty"`
	ShadowsocksPlugin             *ShadowsocksPluginOptions `json:"shadowsocksPlugin,omitempty"`
	ShadowTLS                     *ShadowTLSClient          `json:"shadowTls,omitempty"`
	ShadowTLSVersion              int                       `json:"shadowTlsVersion,omitempty"`
	NaiveHeaders                  map[string]string         `json:"naiveHeaders,omitempty"`
	NaiveConcurrency              uint32                    `json:"naiveConcurrency,omitempty"`
	NaiveReceiveWindow            uint32                    `json:"naiveReceiveWindow,omitempty"`
	NaiveQUICSessionReceiveWindow uint32                    `json:"naiveQuicSessionReceiveWindow,omitempty"`
	NaiveQUICCongestionControl    string                    `json:"naiveQuicCongestionControl,omitempty"`
	NaiveQUIC                     bool                      `json:"naiveQuic,omitempty"`
	Snell                         *SnellOptions             `json:"snell,omitempty"`
	SSHAlgorithms                 *SSHAlgorithms            `json:"sshAlgorithms,omitempty"`
	SSHPrivateKey                 string                    `json:"sshPrivateKey,omitempty"`
	SSHPrivateKeyPassphrase       string                    `json:"sshPrivateKeyPassphrase,omitempty"`
	SSHHostKey                    string                    `json:"sshHostKey,omitempty"`
	UDPOverTCPVersion             int                       `json:"udpOverTcpVersion,omitempty"`
	Multiplex                     *OutboundMultiplexOptions `json:"multiplex,omitempty"`
	TUIC                          *TUICOptions              `json:"tuic,omitempty"`
	Hysteria2                     *Hysteria2Options         `json:"hysteria2,omitempty"`
	Hysteria                      *HysteriaOptions          `json:"hysteria,omitempty"`
	Host                          string                    `json:"host"`
	Port                          int                       `json:"port"`
	Protocol                      string                    `json:"protocol"`
	Username                      string                    `json:"username,omitempty"`
	Password                      string                    `json:"password,omitempty"`
	Method                        string                    `json:"method,omitempty"`
	UUID                          string                    `json:"uuid,omitempty"`
	Flow                          string                    `json:"flow,omitempty"`
	TLS                           *TLSOptions               `json:"tls,omitempty"`
	Transport                     *TransportOptions         `json:"transport,omitempty"`
	VMessSecurity                 string                    `json:"vmessSecurity,omitempty"`
	PacketEncoding                string                    `json:"packetEncoding,omitempty"`
}

// ShadowsocksPluginOptions preserves the supported SIP003 HTTP obfuscation
// plugin used by Shadowsocks clients. Other plugin dialects are rejected.
type ShadowsocksPluginOptions struct {
	Type string `json:"type"`
	Mode string `json:"mode"`
	Host string `json:"host,omitempty"`
}

// MasqueOptions contains the CONNECT-IP request settings used by Xray's
// MASQUE outbound. Listener address pools are configured on ManagedEndpoint.
type MasqueOptions struct {
	Path      string            `json:"path,omitempty"`
	Authority string            `json:"authority,omitempty"`
	RemoteDNS []string          `json:"remoteDns,omitempty"`
	Headers   map[string]string `json:"headers,omitempty"`
}

type SSHAlgorithms struct {
	HostKeyAlgorithms []string `json:"hostKeyAlgorithms,omitempty"`
	Ciphers           []string `json:"ciphers,omitempty"`
	MACs              []string `json:"macs,omitempty"`
	KeyExchanges      []string `json:"keyExchanges,omitempty"`
	ClientVersion     string   `json:"clientVersion,omitempty"`
}

// SSHHostKeys returns the pinned OpenSSH public keys in their configured order.
func (c Connection) SSHHostKeys() []string {
	var keys []string
	for _, line := range strings.Split(c.SSHHostKey, "\n") {
		if line = strings.TrimSpace(line); line != "" {
			keys = append(keys, line)
		}
	}
	return keys
}

type SourceRef struct {
	SourceName string `json:"sourceName,omitempty"`
	SourceID   string `json:"sourceId"`
	SnapshotID string `json:"snapshotId"`
	EndpointID string `json:"endpointId"`
}

type ClientEndpoint struct {
	ID      string `json:"id"`
	Name    string `json:"name"`
	OwnerID string `json:"ownerId"`
	// Origin is imported or platform-entry. Internal transit endpoints are never client input.
	Origin     string                `json:"origin"`
	Connection Connection            `json:"connection"`
	WireGuard  *WireGuardOptions     `json:"wireGuard,omitempty"`
	OpenVPN    *OpenVPNClientOptions `json:"openVpn,omitempty"`
	OpenVPNDNS *OpenVPNDNSOptions    `json:"openVpnDns,omitempty"`
	Provenance []SourceRef           `json:"provenance,omitempty"`
	Region     string                `json:"region,omitempty"`
	Tags       []string              `json:"tags,omitempty"`
}

type SourceSnapshot struct {
	SourceName string           `json:"sourceName,omitempty"`
	SourceID   string           `json:"sourceId"`
	SnapshotID string           `json:"snapshotId"`
	OwnerID    string           `json:"ownerId"`
	Endpoints  []ClientEndpoint `json:"endpoints"`
}

type EndpointFilter struct {
	NamePattern string   `json:"namePattern,omitempty"`
	Protocol    string   `json:"protocol,omitempty"`
	Region      string   `json:"region,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	SourceID    string   `json:"sourceId,omitempty"`
}

type EndpointOverride struct {
	Region *string   `json:"region,omitempty"`
	Tags   *[]string `json:"tags,omitempty"`
	Host   *string   `json:"host,omitempty"`
	Port   *int      `json:"port,omitempty"`
}

type ProcessingStep struct {
	ID      string `json:"id"`
	Enabled bool   `json:"enabled"`
	// keep, drop, rename, sort, deduplicate, override.
	Kind       string           `json:"kind"`
	Filter     EndpointFilter   `json:"filter,omitempty"`
	Template   string           `json:"template,omitempty"`
	SortBy     string           `json:"sortBy,omitempty"`
	Descending bool             `json:"descending,omitempty"`
	Override   EndpointOverride `json:"override,omitempty"`
}

type CollectionSource struct {
	SourceID string           `json:"sourceId"`
	Steps    []ProcessingStep `json:"steps"`
}

type Collection struct {
	ID      string             `json:"id"`
	Name    string             `json:"name"`
	OwnerID string             `json:"ownerId"`
	Sources []CollectionSource `json:"sources"`
	Steps   []ProcessingStep   `json:"steps"`
}

// ActionRef uses stable IDs, never display names. Kind is endpoint, group,
// direct, reject, or the sing-box rule-only hijack-dns action. Built-in
// actions must have an empty Ref.
type ActionRef struct {
	Kind string `json:"kind"`
	Ref  string `json:"ref,omitempty"`
}

type PolicyGroup struct {
	ID                     string          `json:"id"`
	Name                   string          `json:"name"`
	Kind                   string          `json:"kind"` // manual, url-test, fallback, load-balance
	Members                []ActionRef     `json:"members"`
	Dynamic                *EndpointFilter `json:"dynamic,omitempty"`
	EmptyFallback          string          `json:"emptyFallback,omitempty"` // "", "direct", "omit"
	Icon                   string          `json:"icon,omitempty"`
	TestURL                string          `json:"testUrl,omitempty"`
	IntervalSeconds        int             `json:"intervalSeconds,omitempty"`
	ToleranceMS            int             `json:"toleranceMs,omitempty"`
	Strategy               string          `json:"strategy,omitempty"`
	XrayLeastLoad          *XrayLeastLoad  `json:"xrayLeastLoad,omitempty"`
	XrayFallbackEndpointID string          `json:"xrayFallbackEndpointId,omitempty"`
}

// XrayLeastLoad contains Xray-only leastLoad strategy settings. Durations are
// stored as milliseconds in the control-plane model and rendered as durations.
type XrayLeastLoad struct {
	Expected         int                 `json:"expected,omitempty"`
	MaxRTTMS         int                 `json:"maxRttMs,omitempty"`
	FailureTolerance float64             `json:"failureTolerance,omitempty"`
	BaselinesMS      []int               `json:"baselinesMs,omitempty"`
	Costs            []XrayLeastLoadCost `json:"costs,omitempty"`
}

type XrayLeastLoadCost struct {
	Match  string  `json:"match"`
	Regexp bool    `json:"regexp,omitempty"`
	Value  float64 `json:"value"`
}

// MatchExpression has one operator. Boolean children are ordered; leaf values
// are never approximated by an adapter. resource uses a stable RuleResource ID.
type MatchExpression struct {
	Op       string            `json:"op"` // domain, domain-suffix, inbound, ip-cidr, vless-route, resource, and, or, not
	Value    string            `json:"value,omitempty"`
	Name     string            `json:"name,omitempty"` // HTTP header name for Xray http-header matches
	Children []MatchExpression `json:"children,omitempty"`
}

type PolicyRule struct {
	ID        string          `json:"id"`
	Match     MatchExpression `json:"match"`
	Action    ActionRef       `json:"action"`
	NoResolve bool            `json:"noResolve,omitempty"`
}

// RuleResourceFormat describes one concrete client file representation of a
// logical RuleResource (for example, Mihomo .mrs and sing-box .srs as equal
// first-class peers).
type RuleResourceFormat struct {
	Format          string `json:"format"` // sing-box-source, srs, mihomo-yaml, mihomo-text, mrs, surge-list
	FormatVersion   int    `json:"formatVersion,omitempty"`
	Behavior        string `json:"behavior,omitempty"` // domain, ipcidr, classical for Mihomo
	Location        string `json:"location"`           // local or remote
	Path            string `json:"path,omitempty"`
	URL             string `json:"url,omitempty"`
	Revision        string `json:"revision"`
	Digest          string `json:"digest"`
	AcceptedVersion string `json:"acceptedVersion,omitempty"` // server-accepted immutable file version
	SizeBytes       int64  `json:"sizeBytes,omitempty"`
}

// RuleResource is a logical external rule set that natively holds one or more
// concrete client format representations in Formats. Digest identifies accepted
// bytes in the control plane. Pinned resources must use bundled local files.
type RuleResource struct {
	ID              string               `json:"id"`
	Name            string               `json:"name,omitempty"`
	OwnerID         string               `json:"ownerId,omitempty"`    // record ownership, independent of delivery visibility
	Visibility      string               `json:"visibility,omitempty"` // public or private; omitted means private
	UpdatePolicy    string               `json:"updatePolicy"`         // pinned or follow
	IntervalSeconds int                  `json:"intervalSeconds,omitempty"`
	DownloadVia     *ActionRef           `json:"downloadVia,omitempty"`
	DownloadHTTP    *RuleDownloadHTTP    `json:"downloadHTTP,omitempty"`
	Formats         []RuleResourceFormat `json:"formats"`
}

// PrimaryFormat returns the first format entry of r, or a zero value if empty.
func (r RuleResource) PrimaryFormat() RuleResourceFormat {
	if len(r.Formats) == 0 {
		return RuleResourceFormat{}
	}
	return r.Formats[0]
}

// HasLocation reports whether any format entry in r uses the given location ("local" or "remote").
func (r RuleResource) HasLocation(location string) bool {
	for _, f := range r.Formats {
		if f.Location == location {
			return true
		}
	}
	return false
}

// HasAcceptedVersion reports whether any format entry in r carries a server-accepted immutable version.
func (r RuleResource) HasAcceptedVersion() bool {
	for _, f := range r.Formats {
		if f.AcceptedVersion != "" {
			return true
		}
	}
	return false
}

// FormatByKind returns the format entry matching the given format name, if present.
func (r RuleResource) FormatByKind(format string) (RuleResourceFormat, bool) {
	for _, f := range r.Formats {
		if f.Format == format {
			return f, true
		}
	}
	return RuleResourceFormat{}, false
}

// ResolveFormat selects the best matching format entry for supportedFormats
// (respecting the adapter's preference order in supportedFormats).
func (r RuleResource) ResolveFormat(supportedFormats []string) (RuleResourceFormat, bool) {
	for _, want := range supportedFormats {
		for _, f := range r.Formats {
			if f.Format == want {
				selected := f
				if selected.FormatVersion == 0 && (selected.Format == "srs" || selected.Format == "sing-box-source") {
					selected.FormatVersion = 3
				}
				return selected, true
			}
		}
	}
	return RuleResourceFormat{}, false
}

// ResolveForFormats returns a copy of r narrowed to the single format entry
// selected for supportedFormats.
func (r RuleResource) ResolveForFormats(supportedFormats []string) (RuleResource, bool) {
	selected, ok := r.ResolveFormat(supportedFormats)
	if !ok {
		return r, false
	}
	resolved := r
	resolved.Formats = []RuleResourceFormat{selected}
	return resolved, true
}

// RuleDownloadHTTP configures the sing-box HTTP client used only for a
// profile's remote rule-set download. It is deliberately separate from the
// shared rule-resource manifest and from traffic outbounds.
type RuleDownloadHTTP struct {
	Headers                      map[string][]string `json:"headers,omitempty"`
	Engine                       string              `json:"engine,omitempty"`
	TLS                          *RuleDownloadTLS    `json:"tls,omitempty"`
	Version                      int                 `json:"version,omitempty"`
	DisableVersionFallback       bool                `json:"disableVersionFallback,omitempty"`
	BindInterface                string              `json:"bindInterface,omitempty"`
	NetworkNamespace             string              `json:"networkNamespace,omitempty"`
	ProtectPath                  string              `json:"protectPath,omitempty"`
	IPv4BindAddress              string              `json:"ipv4BindAddress,omitempty"`
	IPv6BindAddress              string              `json:"ipv6BindAddress,omitempty"`
	BindAddressNoPort            bool                `json:"bindAddressNoPort,omitempty"`
	RoutingMark                  uint32              `json:"routingMark,omitempty"`
	ReuseAddress                 bool                `json:"reuseAddress,omitempty"`
	TCPFastOpen                  bool                `json:"tcpFastOpen,omitempty"`
	TCPMultiPath                 bool                `json:"tcpMultiPath,omitempty"`
	DisableTCPKeepAlive          bool                `json:"disableTcpKeepAlive,omitempty"`
	TCPKeepAliveSeconds          int                 `json:"tcpKeepAliveSeconds,omitempty"`
	TCPKeepAliveIntervalSeconds  int                 `json:"tcpKeepAliveIntervalSeconds,omitempty"`
	UDPFragment                  bool                `json:"udpFragment,omitempty"`
	ConnectTimeoutSeconds        int                 `json:"connectTimeoutSeconds,omitempty"`
	NetworkStrategy              string              `json:"networkStrategy,omitempty"`
	NetworkType                  []string            `json:"networkType,omitempty"`
	FallbackNetworkType          []string            `json:"fallbackNetworkType,omitempty"`
	FallbackDelaySeconds         int                 `json:"fallbackDelaySeconds,omitempty"`
	DomainResolver               string              `json:"domainResolver,omitempty"`
	IdleTimeoutSeconds           int                 `json:"idleTimeoutSeconds,omitempty"`
	KeepAlivePeriodSeconds       int                 `json:"keepAlivePeriodSeconds,omitempty"`
	StreamReceiveWindowBytes     uint64              `json:"streamReceiveWindowBytes,omitempty"`
	ConnectionReceiveWindowBytes uint64              `json:"connectionReceiveWindowBytes,omitempty"`
	MaxConcurrentStreams         int                 `json:"maxConcurrentStreams,omitempty"`
	InitialPacketSize            int                 `json:"initialPacketSize,omitempty"`
	DisablePathMTUDiscovery      bool                `json:"disablePathMtuDiscovery,omitempty"`
}

// RuleDownloadTLS contains TLS settings for HTTPS rule downloads. Inline
// client identities are delivered with the profile; path fields resolve on
// the device running the client core.
type RuleDownloadTLS struct {
	DisableSNI                 bool             `json:"disableSNI,omitempty"`
	ServerName                 string           `json:"serverName,omitempty"`
	InsecureSkipVerify         bool             `json:"insecureSkipVerify,omitempty"`
	ALPN                       []string         `json:"alpn,omitempty"`
	MinVersion                 string           `json:"minVersion,omitempty"`
	MaxVersion                 string           `json:"maxVersion,omitempty"`
	Certificate                string           `json:"certificate,omitempty"`
	CertificatePath            string           `json:"certificatePath,omitempty"`
	CertificatePublicKeySHA256 []string         `json:"certificatePublicKeySha256,omitempty"`
	ClientCertificate          string           `json:"clientCertificate,omitempty"`
	ClientCertificatePath      string           `json:"clientCertificatePath,omitempty"`
	ClientKey                  string           `json:"clientKey,omitempty"`
	ClientKeyPath              string           `json:"clientKeyPath,omitempty"`
	UTLSFingerprint            string           `json:"utlsFingerprint,omitempty"`
	ECH                        *RuleDownloadECH `json:"ech,omitempty"`
}

// RuleDownloadECH configures encrypted ClientHello for HTTPS rule downloads.
type RuleDownloadECH struct {
	Config          string `json:"config,omitempty"`
	ConfigPath      string `json:"configPath,omitempty"`
	QueryServerName string `json:"queryServerName,omitempty"`
}

type DNSResolver struct {
	ID         string `json:"id"`
	Type       string `json:"type"`    // udp, tcp, tls, https, quic, http3
	Address    string `json:"address"` // IP literal; avoids resolver bootstrap ambiguity
	Port       int    `json:"port,omitempty"`
	Path       string `json:"path,omitempty"`
	ServerName string `json:"serverName,omitempty"`
	VerifyName string `json:"verifyName,omitempty"`
}
type DNSIntent struct {
	Servers        []DNSResolver `json:"servers"`
	Final          string        `json:"final"`
	Bootstrap      string        `json:"bootstrap,omitempty"`
	Direct         string        `json:"direct,omitempty"`
	Fallback       []string      `json:"fallback,omitempty"`
	RespectRules   bool          `json:"respectRules,omitempty"`
	Mode           string        `json:"mode,omitempty"`
	FakeIPRange    string        `json:"fakeIPRange,omitempty"`
	FakeIPFilter   []string      `json:"fakeIPFilter,omitempty"`
	Strategy       string        `json:"strategy,omitempty"`
	IPv6           *bool         `json:"ipv6,omitempty"`
	UseHosts       *bool         `json:"useHosts,omitempty"`
	UseSystemHosts *bool         `json:"useSystemHosts,omitempty"`
	Rules          []DNSRule     `json:"rules,omitempty"`
}

// DNSRule selects a resolver using a supported domain matcher.
type DNSRule struct {
	Match     string   `json:"match"` // domain, domain-suffix, domain-keyword, or bounded domain-regex
	Domain    string   `json:"domain"`
	Server    string   `json:"server,omitempty"`
	Addresses []string `json:"addresses,omitempty"` // static A/AAAA answers for exact-domain rules
}

// OrderedDNSRules applies the most specific match first for adapters with
// ordered DNS rules; native adapters with independent match specificity may
// ignore this order without changing the selected resolver.
func OrderedDNSRules(rules []DNSRule) []DNSRule {
	ordered := slices.Clone(rules)
	slices.SortStableFunc(ordered, func(a, b DNSRule) int {
		if a.Match != b.Match {
			rank := func(match string) int {
				switch match {
				case "domain":
					return 0
				case "domain-suffix":
					return 1
				case "domain-keyword":
					return 2
				case "domain-regex":
					return 3
				default:
					return 3
				}
			}
			return rank(a.Match) - rank(b.Match)
		}
		aDomain := strings.ToLower(strings.TrimSuffix(a.Domain, "."))
		bDomain := strings.ToLower(strings.TrimSuffix(b.Domain, "."))
		if len(aDomain) > len(bDomain) {
			return -1
		}
		if len(aDomain) < len(bDomain) {
			return 1
		}
		return 0
	})
	return ordered
}

type SniffOptions struct {
	ForceDNSMapping     *bool    `json:"forceDNSMapping,omitempty"`
	ParsePureIP         *bool    `json:"parsePureIP,omitempty"`
	OverrideDestination *bool    `json:"overrideDestination,omitempty"`
	SkipDomain          []string `json:"skipDomain,omitempty"`
	ForceDomain         []string `json:"forceDomain,omitempty"`
}
type TUNIntent struct {
	Enabled                bool     `json:"enabled"`
	Addresses              []string `json:"addresses,omitempty"`
	AutoRoute              bool     `json:"autoRoute"`
	Stack                  string   `json:"stack,omitempty"`
	MTU                    int      `json:"mtu,omitempty"`
	AutoDetectInterface    *bool    `json:"autoDetectInterface,omitempty"`
	StrictRoute            *bool    `json:"strictRoute,omitempty"`
	DNSHijack              []string `json:"dnsHijack,omitempty"`
	EndpointIndependentNat *bool    `json:"endpointIndependentNat,omitempty"`
}
type ClientInbound struct {
	ID             string     `json:"id"`
	Type           string     `json:"type"` // mixed, http, socks, tun
	Tag            string     `json:"tag,omitempty"`
	Listen         string     `json:"listen,omitempty"`
	Port           int        `json:"port,omitempty"`
	Sniff          *bool      `json:"sniff,omitempty"`
	SetSystemProxy *bool      `json:"setSystemProxy,omitempty"`
	HTTPProxy      *bool      `json:"httpProxy,omitempty"`
	TUN            *TUNIntent `json:"tun,omitempty"`
}

func (inb ClientInbound) EffectiveTag() string {
	if t := strings.TrimSpace(inb.Tag); t != "" {
		return t
	}
	return "rw-in-" + inb.ID
}

const (
	RuntimeTailscaleNodeID  = "rw-runtime-tailscale-node"
	RuntimeTailscaleGroupID = "rw-runtime-tailscale-group"
)

type ClientTailscaleIntent struct {
	Enabled                bool     `json:"enabled"`
	Name                   string   `json:"name,omitempty"`
	GroupName              string   `json:"groupName,omitempty"`
	GroupIcon              string   `json:"groupIcon,omitempty"`
	AuthKey                string   `json:"authKey,omitempty"`
	ControlURL             string   `json:"controlUrl,omitempty"`
	Hostname               string   `json:"hostname,omitempty"`
	StateDirectory         string   `json:"stateDirectory,omitempty"`
	Ephemeral              bool     `json:"ephemeral,omitempty"`
	AcceptRoutes           bool     `json:"acceptRoutes,omitempty"`
	ExitNode               string   `json:"exitNode,omitempty"`
	ExitNodeAllowLANAccess bool     `json:"exitNodeAllowLanAccess,omitempty"`
	MagicDNSSuffixes       []string `json:"magicDnsSuffixes,omitempty"`
	PreferDirect           bool     `json:"preferDirect,omitempty"`
}

func (t ClientTailscaleIntent) EffectiveEndpointName() string {
	if n := strings.TrimSpace(t.Name); n != "" {
		return n
	}
	return "Tailscale-组网"
}

func (t ClientTailscaleIntent) EffectiveGroupName() string {
	if n := strings.TrimSpace(t.GroupName); n != "" {
		return n
	}
	return "Tailscale 内网"
}

func (t ClientTailscaleIntent) EffectiveMagicDNSSuffixes() []string {
	if len(t.MagicDNSSuffixes) == 0 {
		return []string{"ts.net"}
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(t.MagicDNSSuffixes))
	for _, raw := range t.MagicDNSSuffixes {
		s := strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
		s = strings.TrimPrefix(s, "+.")
		s = strings.TrimPrefix(s, "*.")
		s = strings.TrimPrefix(s, ".")
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	if len(out) == 0 {
		return []string{"ts.net"}
	}
	return out
}

func RuntimeHasEnabledTailscale(r ClientRuntime) bool {
	return r.Tailscale != nil && r.Tailscale.Enabled
}

func RuntimeHasEnabledTUN(r ClientRuntime) bool {
	if r.TUN != nil && r.TUN.Enabled {
		return true
	}
	for _, inb := range r.Inbounds {
		if inb.Type == "tun" && (inb.TUN == nil || inb.TUN.Enabled) {
			return true
		}
	}
	return false
}

func RuntimeHasAnySniff(r ClientRuntime) bool {
	if r.Sniff {
		return true
	}
	for _, inb := range r.Inbounds {
		if inb.Sniff != nil && *inb.Sniff {
			return true
		}
	}
	return false
}

type ClientRuntime struct {
	Inbounds                []ClientInbound        `json:"inbounds,omitempty"`
	MixedPort               int                    `json:"mixedPort,omitempty"`
	BindAddress             string                 `json:"bindAddress,omitempty"`
	AllowLan                *bool                  `json:"allowLan,omitempty"`
	Mode                    string                 `json:"mode,omitempty"`
	LogLevel                string                 `json:"logLevel,omitempty"`
	IPv6                    *bool                  `json:"ipv6,omitempty"`
	UnifiedDelay            *bool                  `json:"unifiedDelay,omitempty"`
	TCPConcurrent           *bool                  `json:"tcpConcurrent,omitempty"`
	GlobalClientFingerprint string                 `json:"globalClientFingerprint,omitempty"`
	FindProcessMode         string                 `json:"findProcessMode,omitempty"`
	StoreSelected           *bool                  `json:"storeSelected,omitempty"`
	StoreFakeIP             *bool                  `json:"storeFakeIP,omitempty"`
	DNS                     *DNSIntent             `json:"dns,omitempty"`
	Sniff                   bool                   `json:"sniff"`
	SniffOptions            *SniffOptions          `json:"sniffOptions,omitempty"`
	TUN                     *TUNIntent             `json:"tun,omitempty"`
	Tailscale               *ClientTailscaleIntent `json:"tailscale,omitempty"`
}
type StickyOptions struct {
	// RegionMode controls regional group failover behavior:
	// "" preserves declared group kind, "sticky" sets regional groups to fallback
	// (sticks to active exit IP, fails over within region only on outage), and
	// "url-test" sets regional groups to lowest-latency url-test.
	RegionMode string `json:"regionMode,omitempty"`
	// LandingGroups synthesizes per-landing-host url-test groups (toleranceMs: 50)
	// so multi-protocol / multi-relay routes sharing one exit IP switch transports
	// seamlessly without changing egress IP.
	LandingGroups bool `json:"landingGroups,omitempty"`
	// LandingIncludeIn lists selector group IDs (e.g. proxy and AI groups) that
	// expose synthesized landing-host sticky groups for manual pinning.
	LandingIncludeIn []string `json:"landingIncludeIn,omitempty"`
}

type ClientProfileIR struct {
	StickyOptions   *StickyOptions                   `json:"stickyOptions,omitempty"`
	NativeOverride  *NativeClientOverride            `json:"nativeOverride,omitempty"`
	NativeOverrides map[string]*NativeClientOverride `json:"nativeOverrides,omitempty"`
	SchemaVersion   string                           `json:"schemaVersion"`
	ID              string                           `json:"id"`
	Name            string                           `json:"name"`
	OwnerID         string                           `json:"ownerId"`
	Revision        string                           `json:"revision"`
	Endpoints       []ClientEndpoint                 `json:"endpoints"`
	Groups          []PolicyGroup                    `json:"groups"`
	Rules           []PolicyRule                     `json:"rules"`
	Resources       []RuleResource                   `json:"resources"`
	DefaultAction   ActionRef                        `json:"defaultAction"`
	Runtime         ClientRuntime                    `json:"runtime"`
	NameAllocations map[string]NameAllocation        `json:"nameAllocations,omitempty"`
}

// TLSOptions contains client-side verification and camouflage intent only.
// Server key/certificate material belongs to the separate server program.
type ShadowTLSClient struct {
	Version    int    `json:"version"`
	Password   string `json:"password,omitempty"`
	ServerName string `json:"serverName,omitempty"`
}

func (s ShadowTLSClient) Connection(host string, port int) Connection {
	return Connection{Protocol: "shadowtls", Host: host, Port: port, ShadowTLSVersion: s.Version,
		Password: s.Password, TLS: &TLSOptions{Enabled: true, ServerName: s.ServerName}}
}

type TLSOptions struct {
	ECHConfig             string          `json:"echConfig,omitempty"`
	Enabled               bool            `json:"enabled"`
	ServerName            string          `json:"serverName,omitempty"`
	Fingerprint           string          `json:"fingerprint,omitempty"`
	CertFingerprint       string          `json:"certFingerprint,omitempty"`
	ALPN                  []string        `json:"alpn,omitempty"`
	Reality               *RealityOptions `json:"reality,omitempty"`
	Fragment              bool            `json:"fragment,omitempty"`
	FragmentFallbackDelay string          `json:"fragmentFallbackDelay,omitempty"`
	RecordFragment        bool            `json:"recordFragment,omitempty"`
	KernelTX              bool            `json:"kernelTx,omitempty"`
	KernelRX              bool            `json:"kernelRx,omitempty"`
	Spoof                 string          `json:"spoof,omitempty"`
	SpoofMethod           string          `json:"spoofMethod,omitempty"`
}

// HasSingBoxAdvancedOptions reports whether any sing-box outbound TLS tuning
// field (fragmentation, record fragmentation, kTLS or ClientHello spoof) is set.
func (o TLSOptions) HasSingBoxAdvancedOptions() bool {
	return o.Fragment || o.FragmentFallbackDelay != "" || o.RecordFragment ||
		o.KernelTX || o.KernelRX || o.Spoof != "" || o.SpoofMethod != ""
}

type RealityOptions struct {
	PublicKey string `json:"publicKey"`
	ShortID   string `json:"shortId"`
}
type GRPCKeepaliveOptions struct {
	IdleSeconds         int  `json:"idleSeconds"`
	TimeoutSeconds      int  `json:"timeoutSeconds,omitempty"`
	PermitWithoutStream bool `json:"permitWithoutStream,omitempty"`
}

type MKCPOptions struct {
	MTU              int  `json:"mtu,omitempty"`
	TTIMilliseconds  int  `json:"ttiMilliseconds,omitempty"`
	UplinkMBps       *int `json:"uplinkMBps,omitempty"`
	DownlinkMBps     *int `json:"downlinkMBps,omitempty"`
	CwndMultiplier   int  `json:"cwndMultiplier,omitempty"`
	MaxSendingWindow int  `json:"maxSendingWindow,omitempty"`
}

type XHTTPMultiplexRange struct {
	Min int `json:"min"`
	Max int `json:"max"`
}

// XHTTPRange represents an inclusive Xray XHTTP range setting.
type XHTTPRange struct {
	From int `json:"from"`
	To   int `json:"to"`
}

type XHTTPMultiplexOptions struct {
	Ranges             map[string]XHTTPMultiplexRange `json:"ranges,omitempty"`
	MaxConnections     int                            `json:"maxConnections,omitempty"`
	MaxConcurrency     int                            `json:"maxConcurrency,omitempty"`
	MaxReuseTimes      int                            `json:"maxReuseTimes,omitempty"`
	MaxRequests        int                            `json:"maxRequests,omitempty"`
	MaxReusableSeconds int                            `json:"maxReusableSeconds,omitempty"`
	KeepaliveSeconds   int                            `json:"keepaliveSeconds,omitempty"`
}

// FinalMaskOptions carries the Xray FinalMask transport wrapper without
// flattening its mask-specific settings. The settings maps match Xray's
// polymorphic JSON schema and are validated by mask type.
type FinalMaskOptions struct {
	TCP        []FinalMaskMask `json:"tcp,omitempty"`
	UDP        []FinalMaskMask `json:"udp,omitempty"`
	QUICParams map[string]any  `json:"quicParams,omitempty"`
}

type FinalMaskMask struct {
	Type     string         `json:"type"`
	Settings map[string]any `json:"settings,omitempty"`
}

type TransportOptions struct {
	FinalMask                   *FinalMaskOptions      `json:"finalMask,omitempty"`
	TCPHTTPRequestHeaderValues  map[string][]string    `json:"tcpHttpRequestHeaderValues,omitempty"`
	TCPHTTPResponseHeaderValues map[string][]string    `json:"tcpHttpResponseHeaderValues,omitempty"`
	TCPHTTPResponseHeaders      map[string]string      `json:"tcpHttpResponseHeaders,omitempty"`
	TCPHTTPPath                 string                 `json:"tcpHttpPath,omitempty"`
	TCPHTTPMethod               string                 `json:"tcpHttpMethod,omitempty"`
	TCPHTTPStatus               int                    `json:"tcpHttpStatus,omitempty"`
	TCPHTTPHeader               bool                   `json:"tcpHttpHeader,omitempty"`
	XHTTPMultiplex              *XHTTPMultiplexOptions `json:"xhttpMultiplex,omitempty"`
	XHTTPPaddingBytes           *XHTTPRange            `json:"xhttpPaddingBytes,omitempty"`
	XHTTPUplinkHTTPMethod       string                 `json:"xhttpUplinkHttpMethod,omitempty"`
	XHTTPMaxEachPostBytes       *XHTTPRange            `json:"xhttpMaxEachPostBytes,omitempty"`
	XHTTPMinPostsIntervalMs     *XHTTPRange            `json:"xhttpMinPostsIntervalMs,omitempty"`
	XHTTPStreamUpServerSecs     *XHTTPRange            `json:"xhttpStreamUpServerSecs,omitempty"`
	XHTTPMaxBufferedPosts       int                    `json:"xhttpMaxBufferedPosts,omitempty"`
	XHTTPNoGRPCHeader           bool                   `json:"xhttpNoGrpcHeader,omitempty"`
	XHTTPNoSSEHeader            bool                   `json:"xhttpNoSseHeader,omitempty"`
	XHTTPPaddingObfsMode        bool                   `json:"xhttpPaddingObfsMode,omitempty"`
	XHTTPPaddingKey             string                 `json:"xhttpPaddingKey,omitempty"`
	XHTTPPaddingHeader          string                 `json:"xhttpPaddingHeader,omitempty"`
	XHTTPPaddingPlacement       string                 `json:"xhttpPaddingPlacement,omitempty"`
	XHTTPPaddingMethod          string                 `json:"xhttpPaddingMethod,omitempty"`
	XHTTPServerMaxHeaderBytes   int                    `json:"xhttpServerMaxHeaderBytes,omitempty"`
	XHTTPSessionIDPlacement     string                 `json:"xhttpSessionIDPlacement,omitempty"`
	XHTTPSessionIDKey           string                 `json:"xhttpSessionIDKey,omitempty"`
	XHTTPSessionIDTable         string                 `json:"xhttpSessionIDTable,omitempty"`
	XHTTPSessionIDLength        *XHTTPRange            `json:"xhttpSessionIDLength,omitempty"`
	XHTTPSeqPlacement           string                 `json:"xhttpSeqPlacement,omitempty"`
	XHTTPSeqKey                 string                 `json:"xhttpSeqKey,omitempty"`
	XHTTPUplinkDataPlacement    string                 `json:"xhttpUplinkDataPlacement,omitempty"`
	XHTTPUplinkDataKey          string                 `json:"xhttpUplinkDataKey,omitempty"`
	XHTTPUplinkChunkSize        int                    `json:"xhttpUplinkChunkSize,omitempty"`
	MKCP                        *MKCPOptions           `json:"mkcp,omitempty"`
	HTTPHosts                   []string               `json:"httpHosts,omitempty"`
	HTTPMethod                  string                 `json:"httpMethod,omitempty"`
	HTTPIdleTimeoutSeconds      int                    `json:"httpIdleTimeoutSeconds,omitempty"`
	HTTPPingTimeoutSeconds      int                    `json:"httpPingTimeoutSeconds,omitempty"`
	GRPCMultiMode               bool                   `json:"grpcMultiMode,omitempty"`
	GRPCKeepalive               *GRPCKeepaliveOptions  `json:"grpcKeepalive,omitempty"`
	MaxEarlyData                int                    `json:"maxEarlyData,omitempty"`
	EarlyDataHeaderName         string                 `json:"earlyDataHeaderName,omitempty"`
	Mode                        string                 `json:"mode,omitempty"`
	Headers                     map[string]string      `json:"headers,omitempty"`
	Authority                   string                 `json:"authority,omitempty"`
	Type                        string                 `json:"type"`
	Path                        string                 `json:"path,omitempty"`
	Host                        string                 `json:"host,omitempty"`
	ServiceName                 string                 `json:"serviceName,omitempty"`
}

// Hysteria2Options preserves QUIC-specific settings independently of TCP transports.
type Hysteria2Options struct {
	BBRProfile              string              `json:"bbrProfile,omitempty"`
	InitialPacketSize       int                 `json:"initialPacketSize,omitempty"`
	DisablePathMTUDiscovery bool                `json:"disablePathMtuDiscovery,omitempty"`
	Obfs                    *ObfuscationOptions `json:"obfs,omitempty"`
	UpMbps                  int                 `json:"upMbps,omitempty"`
	DownMbps                int                 `json:"downMbps,omitempty"`
	ServerPorts             []string            `json:"serverPorts,omitempty"`
	HopIntervalSeconds      int                 `json:"hopIntervalSeconds,omitempty"`
}
type ObfuscationOptions struct {
	Type          string `json:"type"`
	Password      string `json:"password"`
	MinPacketSize int    `json:"minPacketSize,omitempty"`
	MaxPacketSize int    `json:"maxPacketSize,omitempty"`
}

type TUICOptions struct {
	InitialPacketSize       int    `json:"initialPacketSize,omitempty"`
	DisablePathMTUDiscovery bool   `json:"disablePathMtuDiscovery,omitempty"`
	CongestionControl       string `json:"congestionControl,omitempty"`
	UDPRelayMode            string `json:"udpRelayMode,omitempty"`
	Network                 string `json:"network,omitempty"`
	UDPOverStream           bool   `json:"udpOverStream,omitempty"`
	ZeroRTTHandshake        bool   `json:"zeroRttHandshake,omitempty"`
	Heartbeat               string `json:"heartbeat,omitempty"`
}

func (p ClientProfileIR) HasAnyNativeOverride() bool {
	return p.NativeOverride != nil || len(p.NativeOverrides) > 0
}
