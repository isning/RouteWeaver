package domain

import "fmt"

// A physical host, running instance, and listening endpoint are different identities.
type Host struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Address string   `json:"address"`
	Group   string   `json:"group,omitempty"`
	Tags    []string `json:"tags,omitempty"`
}

const (
	ServerAdapterManagedXray    = "routeweaver/managed-xray"
	ServerAdapterManagedSingBox = "routeweaver/managed-sing-box"
)

// IsManagedServerAdapter reports whether adapterID identifies an active
// admission-enforcing runtime executable.
func IsManagedServerAdapter(adapterID string) bool {
	return adapterID == ServerAdapterManagedXray || adapterID == ServerAdapterManagedSingBox
}

// NativeServerOverride attaches bounded schema-validated sing-box JSON on top
// of a structured core instance configuration.
type NativeServerOverride struct {
	SchemaVersion string `json:"schemaVersion"`
	RuleMode      string `json:"ruleMode,omitempty"`
	Content       string `json:"content,omitempty"`
	Redacted      bool   `json:"redacted,omitempty"`
}

type CoreInstance struct {
	ID                    string                     `json:"id"`
	Name                  string                     `json:"name,omitempty"`
	HostID                string                     `json:"hostId"`
	AdapterID             string                     `json:"adapterId"`
	Version               string                     `json:"version"`
	NTP                   CoreNTPOptions             `json:"ntp,omitzero"`
	Cache                 CoreCacheOptions           `json:"cache,omitzero"`
	DNSClientSubnet       string                     `json:"dnsClientSubnet,omitempty"`
	DNSCacheRefresh       CoreDNSCacheRefresh        `json:"dnsCacheRefresh,omitzero"`
	DNSCacheDisabled      bool                       `json:"dnsCacheDisabled,omitempty"`
	DNSCacheDisableExpire bool                       `json:"dnsCacheDisableExpire,omitempty"`
	DNSCacheCapacity      uint32                     `json:"dnsCacheCapacity,omitempty"`
	DNSUpstream           CoreDNSUpstream            `json:"dnsUpstream,omitzero"`
	DNSRoutes             []CoreDNSRoute             `json:"dnsRoutes,omitempty"`
	DNSHosts              []CoreDNSHostMapping       `json:"dnsHosts,omitempty"`
	LogLevel              string                     `json:"logLevel,omitempty"`
	LogTimestamp          bool                       `json:"logTimestamp,omitempty"`
	LogAddressMask        string                     `json:"logAddressMask,omitempty"`
	DisableAccessLog      bool                       `json:"disableAccessLog,omitempty"`
	LogDNS                bool                       `json:"logDNS,omitempty"`
	NativeOverride        *NativeServerOverride      `json:"nativeOverride,omitempty"`
	DestinationPolicy     *DestinationPolicy         `json:"destinationPolicy,omitempty"`
	XrayFreedom           *XrayFreedomOptions        `json:"xrayFreedom,omitempty"`
	DirectOutbound        *CoreDirectOutboundOptions `json:"directOutbound,omitempty"`
}

// CoreDirectOutboundOptions configures host-bound socket parameters on a
// CoreInstance's local direct outbound ("rw-direct"), such as interface
// binding, Linux fwmark / routing mark, and local source IP.
type CoreDirectOutboundOptions struct {
	BindInterface string `json:"bindInterface,omitempty"`
	RoutingMark   uint32 `json:"routingMark,omitempty"`
	SourceAddress string `json:"sourceAddress,omitempty"`
}
type CoreDNSCacheRefresh struct {
	Enabled      bool   `json:"enabled,omitempty"`
	StaleSeconds uint32 `json:"staleSeconds,omitempty"`
}

type CoreDNSUpstream struct {
	Address       string `json:"address,omitempty"`
	Port          int    `json:"port,omitempty"`
	Transport     string `json:"transport,omitempty"`
	ServerName    string `json:"serverName,omitempty"`
	Path          string `json:"path,omitempty"`
	AddressFamily string `json:"addressFamily,omitempty"`
}

// CoreDNSRoute sends matching queries to a dedicated upstream. The instance's
// DNSUpstream remains the fallback for queries that do not match a rule.
type CoreDNSRoute struct {
	Match    string          `json:"match"` // domain, domain-suffix, domain-keyword, or domain-regex
	Domain   string          `json:"domain"`
	Upstream CoreDNSUpstream `json:"upstream"`
}

// CoreDNSHostMapping pins one domain to literal addresses in the core resolver.
// It is shared by listeners on the same core and is never a public DNS service.
type CoreDNSHostMapping struct {
	Domain    string   `json:"domain"`
	Addresses []string `json:"addresses"`
}

type CoreNTPOptions struct {
	Server          string `json:"server,omitempty"`
	Port            int    `json:"port,omitempty"`
	IntervalSeconds int    `json:"intervalSeconds,omitempty"`
}

type CoreCacheOptions struct {
	Mode     string `json:"mode,omitempty"`
	StoreDNS bool   `json:"storeDNS,omitempty"`
	ID       string `json:"id,omitempty"`
}

type ListenerTCPOptions struct {
	Congestion               string `json:"congestion,omitempty"`
	MaxSegmentSize           int    `json:"maxSegmentSize,omitempty"`
	WindowClamp              int    `json:"windowClamp,omitempty"`
	UserTimeoutMillis        int    `json:"userTimeoutMillis,omitempty"`
	DisableKeepAlive         bool   `json:"disableKeepAlive,omitempty"`
	FastOpen                 *bool  `json:"fastOpen,omitempty"`
	KeepAliveIdleSeconds     int    `json:"keepAliveIdleSeconds,omitempty"`
	KeepAliveIntervalSeconds int    `json:"keepAliveIntervalSeconds,omitempty"`
}

type ListenerUDPOptions struct {
	Fragment       *bool `json:"fragment,omitempty"`
	TimeoutSeconds int   `json:"timeoutSeconds,omitempty"`
}

type ListenerFallback struct {
	TargetListenerID string `json:"targetListenerId,omitempty"`
	Host             string `json:"host,omitempty"`
	ServerName       string `json:"serverName,omitempty"`
	ALPN             string `json:"alpn,omitempty"`
	Path             string `json:"path,omitempty"`
	Port             int    `json:"port"`
}

const TLSClientAuthOptional = "verify-if-given"
const TLSClientAuthRequired = "require-and-verify"

type ListenerMultiplexOptions struct {
	Padding bool              `json:"padding,omitempty"`
	Brutal  *TCPBrutalOptions `json:"brutal,omitempty"`
}

type TCPBrutalOptions struct {
	UpMbps   int `json:"upMbps"`
	DownMbps int `json:"downMbps"`
}

func (o TCPBrutalOptions) ValidBandwidth() bool {
	return o.UpMbps >= 1 && o.UpMbps <= 1000000 && o.DownMbps >= 1 && o.DownMbps <= 1000000
}

type ShadowTLSHandshakeTarget struct {
	ServerName string `json:"serverName"`
	Host       string `json:"host"`
	Port       int    `json:"port"`
}

// ShadowTLSListener wraps one Shadowsocks listener in a TCP transport.
type ShadowTLSListener struct {
	WildcardSNI      string                     `json:"wildcardSni,omitempty"`
	HandshakeTargets []ShadowTLSHandshakeTarget `json:"handshakeTargets,omitempty"`
	ServerName       string                     `json:"serverName,omitempty"`
	Version          int                        `json:"version"`
	Password         string                     `json:"password,omitempty"`
	HandshakeHost    string                     `json:"handshakeHost"`
	HandshakePort    int                        `json:"handshakePort"`
	Strict           bool                       `json:"strict,omitempty"`
}

type TUICListenerOptions struct {
	AuthTimeout             string `json:"authTimeout,omitempty"`
	Heartbeat               string `json:"heartbeat,omitempty"`
	ZeroRTTHandshake        bool   `json:"zeroRttHandshake,omitempty"`
	InitialPacketSize       int    `json:"initialPacketSize,omitempty"`
	DisablePathMTUDiscovery bool   `json:"disablePathMtuDiscovery,omitempty"`
}

type Hysteria2MasqueradeOptions struct {
	Type        string            `json:"type"`
	Directory   string            `json:"directory,omitempty"`
	URL         string            `json:"url,omitempty"`
	RewriteHost bool              `json:"rewriteHost,omitempty"`
	StatusCode  int               `json:"statusCode,omitempty"`
	Headers     map[string]string `json:"headers,omitempty"`
	Content     string            `json:"content,omitempty"`
}

type Hysteria2RealmPortMapping struct {
	Enabled  bool   `json:"enabled"`
	Timeout  string `json:"timeout,omitempty"`
	Lifetime string `json:"lifetime,omitempty"`
}

type Hysteria2InboundRealm struct {
	ServerURL          string                     `json:"serverUrl"`
	Token              string                     `json:"token,omitempty"`
	RealmID            string                     `json:"realmId,omitempty"`
	STUNServers        []string                   `json:"stunServers,omitempty"`
	IPVersion          int                        `json:"ipVersion,omitempty"`
	PortMapping        *Hysteria2RealmPortMapping `json:"portMapping,omitempty"`
	HTTPClient         string                     `json:"httpClient,omitempty"`
	STUNDomainResolver *OpenVPNDomainResolver     `json:"stunDomainResolver,omitempty"`
}

type Hysteria2ListenerOptions struct {
	IgnoreClientBandwidth bool                        `json:"ignoreClientBandwidth,omitempty"`
	BBRProfile            string                      `json:"bbrProfile,omitempty"`
	BrutalDebug           bool                        `json:"brutalDebug,omitempty"`
	Masquerade            *Hysteria2MasqueradeOptions `json:"masquerade,omitempty"`
	Realm                 *Hysteria2InboundRealm      `json:"realm,omitempty"`
}

type ACMEExternalAccountOptions struct {
	KeyID  string `json:"keyId"`
	MACKey string `json:"macKey"`
}

type ACMEDNS01ChallengeOptions struct {
	Provider           string   `json:"provider"`
	TTL                string   `json:"ttl,omitempty"`
	PropagationDelay   string   `json:"propagationDelay,omitempty"`
	PropagationTimeout string   `json:"propagationTimeout,omitempty"`
	Resolvers          []string `json:"resolvers,omitempty"`
	OverrideDomain     string   `json:"overrideDomain,omitempty"`
	AccessKeyID        string   `json:"accessKeyId,omitempty"`
	AccessKeySecret    string   `json:"accessKeySecret,omitempty"`
	RegionID           string   `json:"regionId,omitempty"`
	SecurityToken      string   `json:"securityToken,omitempty"`
	APIToken           string   `json:"apiToken,omitempty"`
	ZoneToken          string   `json:"zoneToken,omitempty"`
	Username           string   `json:"username,omitempty"`
	Password           string   `json:"password,omitempty"`
	Subdomain          string   `json:"subdomain,omitempty"`
	ServerURL          string   `json:"serverUrl,omitempty"`
}

type TLSCertificateProviderConfig struct {
	Type                    string                      `json:"type"`
	Domain                  []string                    `json:"domain,omitempty"`
	DataDirectory           string                      `json:"dataDirectory,omitempty"`
	DefaultServerName       string                      `json:"defaultServerName,omitempty"`
	Email                   string                      `json:"email,omitempty"`
	Provider                string                      `json:"provider,omitempty"`
	AccountKey              string                      `json:"accountKey,omitempty"`
	DisableHTTPChallenge    bool                        `json:"disableHttpChallenge,omitempty"`
	DisableTLSALPNChallenge bool                        `json:"disableTlsAlpnChallenge,omitempty"`
	AlternativeHTTPPort     int                         `json:"alternativeHttpPort,omitempty"`
	AlternativeTLSPort      int                         `json:"alternativeTlsPort,omitempty"`
	ExternalAccount         *ACMEExternalAccountOptions `json:"externalAccount,omitempty"`
	DNS01Challenge          *ACMEDNS01ChallengeOptions  `json:"dns01Challenge,omitempty"`
	KeyType                 string                      `json:"keyType,omitempty"`
	Profile                 string                      `json:"profile,omitempty"`
	APIToken                string                      `json:"apiToken,omitempty"`
	OriginCAKey             string                      `json:"originCaKey,omitempty"`
	RequestType             string                      `json:"requestType,omitempty"`
	RequestedValidity       int                         `json:"requestedValidity,omitempty"`
	Endpoint                string                      `json:"endpoint,omitempty"`
	HTTPClient              string                      `json:"httpClient,omitempty"`
}

// HysteriaListenerOptions contains server-only controls; per-user auth remains
// in the principal manifest and certificate material remains on ServerTLSOptions.
type HysteriaListenerOptions struct {
	IdleTimeoutSeconds      int  `json:"idleTimeoutSeconds,omitempty"`
	KeepAlivePeriodSeconds  int  `json:"keepAlivePeriodSeconds,omitempty"`
	StreamReceiveWindow     int  `json:"streamReceiveWindow,omitempty"`
	ConnectionReceiveWindow int  `json:"connectionReceiveWindow,omitempty"`
	MaxConcurrentStreams    int  `json:"maxConcurrentStreams,omitempty"`
	InitialPacketSize       int  `json:"initialPacketSize,omitempty"`
	DisablePathMTUDiscovery bool `json:"disablePathMtuDiscovery,omitempty"`
}

type ManagedEndpoint struct {
	Hysteria2                    *Hysteria2ListenerOptions     `json:"hysteria2,omitempty"`
	Hysteria                     *HysteriaListenerOptions      `json:"hysteria,omitempty"`
	AnyTLSPaddingScheme          []string                      `json:"anytlsPaddingScheme,omitempty"`
	TUIC                         *TUICListenerOptions          `json:"tuic,omitempty"`
	ShadowTLS                    *ShadowTLSListener            `json:"shadowTls,omitempty"`
	Multiplex                    *ListenerMultiplexOptions     `json:"multiplex,omitempty"`
	ListenInterface              string                        `json:"listenInterface,omitempty"`
	IPv6Only                     bool                          `json:"ipv6Only,omitempty"`
	TLSECHKeyPEM                 string                        `json:"tlsEchKeyPem,omitempty"`
	TLSHandshakeTimeoutSeconds   int                           `json:"tlsHandshakeTimeoutSeconds,omitempty"`
	TLSClientAuth                string                        `json:"tlsClientAuth,omitempty"`
	TLSClientCAPEM               string                        `json:"tlsClientCaPem,omitempty"`
	TLSClientPublicKeySHA256     []string                      `json:"tlsClientPublicKeySha256,omitempty"`
	TLSKernelTX                  bool                          `json:"tlsKernelTx,omitempty"`
	TLSKernelRX                  bool                          `json:"tlsKernelRx,omitempty"`
	TLSCertificateProvider       string                        `json:"tlsCertificateProvider,omitempty"`
	TLSCertificateProviderConfig *TLSCertificateProviderConfig `json:"tlsCertificateProviderConfig,omitempty"`
	TLSCurves                    []string                      `json:"tlsCurves,omitempty"`
	TLSSessionResumption         bool                          `json:"tlsSessionResumption,omitempty"`
	TLSRejectUnknownSNI          bool                          `json:"tlsRejectUnknownSni,omitempty"`
	TLSCipherSuites              []string                      `json:"tlsCipherSuites,omitempty"`
	TLSMinVersion                string                        `json:"tlsMinVersion,omitempty"`
	TLSMaxVersion                string                        `json:"tlsMaxVersion,omitempty"`
	FallbackHost                 string                        `json:"fallbackHost,omitempty"`
	FallbackListenerID           string                        `json:"fallbackListenerId,omitempty"`
	Fallbacks                    []ListenerFallback            `json:"fallbacks,omitempty"`
	FallbackPort                 int                           `json:"fallbackPort,omitempty"`
	Sniff                        bool                          `json:"sniff,omitempty"`
	SniffProtocols               []string                      `json:"sniffProtocols,omitempty"`
	UDP                          *ListenerUDPOptions           `json:"udp,omitempty"`
	TCP                          *ListenerTCPOptions           `json:"tcp,omitempty"`
	Reality                      *ServerRealityOptions         `json:"realityServer,omitempty"`
	CertificateID                string                        `json:"certificateId,omitempty"`
	Authentication               string                        `json:"authentication,omitempty"`
	DisableDefaultIngress        bool                          `json:"disableDefaultIngress,omitempty"`
	Ingresses                    []EndpointIngress             `json:"ingresses,omitempty"`
	ID                           string                        `json:"id"`
	InstanceID                   string                        `json:"instanceId"`
	Name                         string                        `json:"name"`
	Connection                   Connection                    `json:"connection"`
}

func (e ManagedEndpoint) HasTLSCertificateProvider() bool {
	return e.TLSCertificateProvider != "" || e.TLSCertificateProviderConfig != nil
}

func (e ManagedEndpoint) RequiresTLSClientCertificate() bool {
	return (e.TLSClientCAPEM != "" || len(e.TLSClientPublicKeySHA256) > 0) && e.TLSClientAuth != TLSClientAuthOptional
}

type Link struct {
	ID   string `json:"id"`
	From string `json:"from"`
	To   string `json:"to"`
}
type RouteGraph struct {
	Endpoints []ManagedEndpoint `json:"endpoints"`
	Links     []Link            `json:"links"`
}
type RoutePath struct {
	ID    string   `json:"id"`
	Entry string   `json:"entry"`
	Exit  string   `json:"exit"`
	Links []string `json:"links"`
}

// ResolvePath validates all inventory references and follows exactly the
// selected simple path. Alternative reverse links may coexist in inventory;
// only a selected route that repeats an endpoint is a forwarding loop.
func ResolvePath(g RouteGraph, p RoutePath) ([]ManagedEndpoint, error) {
	endpoints := map[string]ManagedEndpoint{}
	edges := map[string]Link{}
	for _, e := range g.Endpoints {
		if !ValidID(e.ID) || endpoints[e.ID].ID != "" {
			return nil, fmt.Errorf("endpoint identity invalid or repeated")
		}
		endpoints[e.ID] = e
	}
	for _, l := range g.Links {
		if !ValidID(l.ID) || edges[l.ID].ID != "" {
			return nil, fmt.Errorf("link identity invalid or repeated")
		}
		if endpoints[l.From].ID == "" || endpoints[l.To].ID == "" {
			return nil, fmt.Errorf("link %s references missing endpoint", l.ID)
		}
		edges[l.ID] = l
	}
	if !ValidID(p.ID) || endpoints[p.Entry].ID == "" || endpoints[p.Exit].ID == "" {
		return nil, fmt.Errorf("route identity, entry and exit required")
	}
	current := p.Entry
	seen := map[string]bool{current: true}
	result := []ManagedEndpoint{endpoints[current]}
	for _, id := range p.Links {
		l, ok := edges[id]
		if !ok || l.From != current {
			return nil, fmt.Errorf("route link %s is missing or disconnected", id)
		}
		current = l.To
		if seen[current] {
			return nil, fmt.Errorf("selected route contains cycle at %s", current)
		}
		seen[current] = true
		result = append(result, endpoints[current])
	}
	if current != p.Exit {
		return nil, fmt.Errorf("route does not reach explicit exit")
	}
	return result, nil
}

// ServerDeploymentIR cannot be built by the client renderer. A
// program supports one listener with explicit principals or legacy authentication and named connector policies per
// instance, with an adapter for legacy ordered egress. It does not execute deployment.
type ServerProgram struct {
	DestinationPolicy *DestinationPolicy         `json:"destinationPolicy,omitempty"`
	XrayFreedom       *XrayFreedomOptions        `json:"xrayFreedom,omitempty"`
	DirectOutbound    *CoreDirectOutboundOptions `json:"directOutbound,omitempty"`
	Principals        []ServerPrincipal          `json:"principals,omitempty"`
	Instance          CoreInstance               `json:"instance"`
	Listener          ManagedEndpoint            `json:"listener"`
	Egress            []Connection               `json:"egress"`
	Rules             []PolicyRule               `json:"rules"`
	Resources         []RuleResource             `json:"resources"`
	Balancers         []ServerBalancer           `json:"balancers,omitempty"`
	TLS               *ServerTLSOptions          `json:"tls,omitempty"`
	DefaultAction     ActionRef                  `json:"defaultAction,omitempty"`
	Connectors        []ServerConnector          `json:"connectors,omitempty"`
}

// XrayFreedomOptions configures Xray's final direct (freedom) outbound for
// this listener. These settings are deliberately not shared across listeners.
type XrayFreedomOptions struct {
	ProxyProtocol  int    `json:"proxyProtocol,omitempty"`
	DomainStrategy string `json:"domainStrategy,omitempty"`
}
type ServerDeploymentIR struct {
	SchemaVersion    string          `json:"schemaVersion"`
	ID               string          `json:"id"`
	TopologyRevision string          `json:"topologyRevision"`
	Programs         []ServerProgram `json:"programs"`
}

// ServerTLSOptions is deliberately absent from client profile IR. Secret paths
// are scoped to the target's restricted resource package, not a host secret store.
type ServerTLSOptions struct {
	CertificatePEM  string                `json:"certificatePem,omitempty"`
	PrivateKeyPEM   string                `json:"privateKeyPem,omitempty"`
	CertificatePath string                `json:"certificatePath,omitempty"`
	KeyPath         string                `json:"keyPath,omitempty"`
	Reality         *ServerRealityOptions `json:"reality,omitempty"`
}
type ServerRealityOptions struct {
	MaxTimeDifferenceMS int64    `json:"maxTimeDifferenceMs,omitempty"`
	PrivateKey          string   `json:"privateKey"`
	HandshakeServer     string   `json:"handshakeServer"`
	HandshakePort       int      `json:"handshakePort"`
	ShortIDs            []string `json:"shortIds"`
	ServerNames         []string `json:"serverNames"`
}

// ServerConnector has a stable identity and optional upstream connector. It is
// administrator intent, never included in a ClientProfileIR.
type ServerConnector struct {
	ID                         string                    `json:"id"`
	Name                       string                    `json:"name,omitempty"`
	Connection                 Connection                `json:"connection"`
	WireGuard                  *WireGuardOptions         `json:"wireGuard,omitempty"`
	OpenVPN                    *OpenVPNClientOptions     `json:"openVpn,omitempty"`
	OpenVPNDNS                 *OpenVPNDNSOptions        `json:"openVpnDns,omitempty"`
	OpenConnect                *OpenConnectOptions       `json:"openConnect,omitempty"`
	Tailscale                  *TailscaleEndpointOptions `json:"tailscale,omitempty"`
	TLSMinVersion              string                    `json:"tlsMinVersion,omitempty"`
	TLSMaxVersion              string                    `json:"tlsMaxVersion,omitempty"`
	TLSHandshakeTimeoutSeconds int                       `json:"tlsHandshakeTimeoutSeconds,omitempty"`
	TLSCAPEM                   string                    `json:"tlsCaPem,omitempty"`
	TLSSessionResumption       bool                      `json:"tlsSessionResumption,omitempty"`
	Via                        string                    `json:"via,omitempty"`
	TCP                        *ListenerTCPOptions       `json:"tcp,omitempty"`
	SourceAddress              string                    `json:"sourceAddress,omitempty"`
	IPv4BindAddress            string                    `json:"ipv4BindAddress,omitempty"`
	IPv6BindAddress            string                    `json:"ipv6BindAddress,omitempty"`
	BindInterface              string                    `json:"bindInterface,omitempty"`
	ConnectTimeoutSeconds      int                       `json:"connectTimeoutSeconds,omitempty"`
	RoutingMark                uint32                    `json:"routingMark,omitempty"`
	NetworkNamespace           string                    `json:"networkNamespace,omitempty"`
	ProtectPath                string                    `json:"protectPath,omitempty"`
	DomainResolver             *OpenVPNDomainResolver    `json:"domainResolver,omitempty"`
	UDPFragment                *bool                     `json:"udpFragment,omitempty"`
	BindAddressNoPort          bool                      `json:"bindAddressNoPort,omitempty"`
	ReuseAddress               bool                      `json:"reuseAddress,omitempty"`
}

// ServerBalancer selects among named server connectors using active health probes.
// Members refer to stable connector IDs and never to display names.
type ServerBalancer struct {
	ID              string                 `json:"id"`
	Name            string                 `json:"name"`
	Kind            string                 `json:"kind"`
	Strategy        string                 `json:"strategy,omitempty"`
	XrayLeastLoad   *XrayLeastLoad         `json:"xrayLeastLoad,omitempty"`
	ConnectorIDs    []string               `json:"connectorIds"`
	Sources         []ServerBalancerSource `json:"sources,omitempty"`
	FallbackID      string                 `json:"fallbackId,omitempty"`
	ProbeURL        string                 `json:"probeUrl,omitempty"`
	IntervalSeconds int                    `json:"intervalSeconds,omitempty"`
	ToleranceMS     int                    `json:"toleranceMs,omitempty"`
}

// ServerBalancerSource records an owner-authorized snapshot used to populate a
// server-side health group. Credentials are copied into the deployment's
// connectors; the raw source URL/content is not. FollowUpdates opts into
// refreshing an open draft when a newer accepted snapshot is observed.
type ServerBalancerSource struct {
	OwnerID       string          `json:"ownerId,omitempty"`
	SourceID      string          `json:"sourceId"`
	SnapshotID    string          `json:"snapshotId"`
	ConnectorIDs  []string        `json:"connectorIds"`
	Filter        *EndpointFilter `json:"filter,omitempty"`
	FollowUpdates bool            `json:"followUpdates,omitempty"`
}

// TailscaleEndpointOptions describes a sing-box managed userspace Tailscale
// node attached to a server core. The auth key joins the core's node identity;
// it is not an end-user credential.
type TailscaleEndpointOptions struct {
	StateDirectory             string                 `json:"stateDirectory,omitempty"`
	AuthKey                    string                 `json:"authKey,omitempty"`
	ControlURL                 string                 `json:"controlUrl,omitempty"`
	Ephemeral                  bool                   `json:"ephemeral,omitempty"`
	Hostname                   string                 `json:"hostname,omitempty"`
	AcceptRoutes               bool                   `json:"acceptRoutes,omitempty"`
	ExitNode                   string                 `json:"exitNode,omitempty"`
	ExitNodeAllowLANAccess     bool                   `json:"exitNodeAllowLanAccess,omitempty"`
	AdvertiseRoutes            []string               `json:"advertiseRoutes,omitempty"`
	AdvertiseExitNode          bool                   `json:"advertiseExitNode,omitempty"`
	AdvertiseTags              []string               `json:"advertiseTags,omitempty"`
	ListenPort                 int                    `json:"listenPort,omitempty"`
	RelayServerPort            int                    `json:"relayServerPort,omitempty"`
	RelayServerStaticEndpoints []string               `json:"relayServerStaticEndpoints,omitempty"`
	SystemInterface            bool                   `json:"systemInterface,omitempty"`
	SystemInterfaceName        string                 `json:"systemInterfaceName,omitempty"`
	SystemInterfaceMTU         uint32                 `json:"systemInterfaceMtu,omitempty"`
	UDPTimeout                 string                 `json:"udpTimeout,omitempty"`
	SSHServer                  *TailscaleSSHOptions   `json:"sshServer,omitempty"`
	TaildropDirectory          string                 `json:"taildropDirectory,omitempty"`
	BindAddressNoPort          bool                   `json:"bindAddressNoPort,omitempty"`
	ProtectPath                string                 `json:"protectPath,omitempty"`
	RoutingMark                string                 `json:"routingMark,omitempty"`
	ReuseAddr                  bool                   `json:"reuseAddr,omitempty"`
	NetworkNamespace           string                 `json:"netns,omitempty"`
	NetworkStrategy            string                 `json:"networkStrategy,omitempty"`
	NetworkType                []string               `json:"networkType,omitempty"`
	FallbackNetworkType        []string               `json:"fallbackNetworkType,omitempty"`
	FallbackDelay              string                 `json:"fallbackDelay,omitempty"`
	DomainResolver             *OpenVPNDomainResolver `json:"domainResolver,omitempty"`
}

type TailscaleSSHOptions struct {
	Enabled           bool `json:"enabled,omitempty"`
	DisablePTY        bool `json:"disablePty,omitempty"`
	DisableSFTP       bool `json:"disableSftp,omitempty"`
	DisableForwarding bool `json:"disableForwarding,omitempty"`
}

// OpenConnectOptions is the typed sing-box OpenConnect endpoint contract.
// Secret-bearing fields are redacted by the HTTP projection layer.
type OpenConnectOptions struct {
	System                         bool                          `json:"system,omitempty"`
	Name                           string                        `json:"name,omitempty"`
	NetworkStrategy                string                        `json:"networkStrategy,omitempty"`
	NetworkType                    []string                      `json:"networkType,omitempty"`
	FallbackNetworkType            []string                      `json:"fallbackNetworkType,omitempty"`
	FallbackDelay                  string                        `json:"fallbackDelay,omitempty"`
	DomainResolver                 *OpenVPNDomainResolver        `json:"domainResolver,omitempty"`
	UDPTimeout                     string                        `json:"udpTimeout,omitempty"`
	UDPMapping                     string                        `json:"udpMapping,omitempty"`
	UDPFiltering                   string                        `json:"udpFiltering,omitempty"`
	UDPNATMax                      uint32                        `json:"udpNatMax,omitempty"`
	Server                         string                        `json:"server"`
	Flavor                         string                        `json:"flavor,omitempty"`
	Username                       string                        `json:"username,omitempty"`
	Password                       string                        `json:"password,omitempty"`
	AuthGroup                      string                        `json:"authGroup,omitempty"`
	Cookie                         string                        `json:"cookie,omitempty"`
	Token                          *OpenConnectTokenOptions      `json:"token,omitempty"`
	ReportedOS                     string                        `json:"reportedOs,omitempty"`
	UserAgent                      string                        `json:"userAgent,omitempty"`
	Version                        string                        `json:"version,omitempty"`
	LocalHostname                  string                        `json:"localHostname,omitempty"`
	Mobile                         *OpenConnectMobileOptions     `json:"mobile,omitempty"`
	CSD                            *OpenConnectCommandOptions    `json:"csd,omitempty"`
	HIP                            *OpenConnectCommandOptions    `json:"hip,omitempty"`
	TNCC                           *OpenConnectTNCCOptions       `json:"tncc,omitempty"`
	FortinetHostCheck              *OpenConnectFortinetHostCheck `json:"fortinetHostCheck,omitempty"`
	NoUDP                          bool                          `json:"noUdp,omitempty"`
	DTLSLocalPort                  int                           `json:"dtlsLocalPort,omitempty"`
	CompressionDisabled            bool                          `json:"compressionDisabled,omitempty"`
	CompressionMode                string                        `json:"compressionMode,omitempty"`
	IPv6Disabled                   bool                          `json:"ipv6Disabled,omitempty"`
	HTTPKeepAliveDisabled          bool                          `json:"httpKeepaliveDisabled,omitempty"`
	XMLPostDisabled                bool                          `json:"xmlPostDisabled,omitempty"`
	ExternalAuthDisabled           bool                          `json:"externalAuthDisabled,omitempty"`
	PasswordAuthenticationDisabled bool                          `json:"passwordAuthenticationDisabled,omitempty"`
	TCPKeepAliveEnabled            bool                          `json:"tcpKeepAliveEnabled,omitempty"`
	PFS                            bool                          `json:"pfs,omitempty"`
	MTU                            int                           `json:"mtu,omitempty"`
	BaseMTU                        int                           `json:"baseMtu,omitempty"`
	DPDInterval                    string                        `json:"dpdInterval,omitempty"`
	ReconnectTimeout               string                        `json:"reconnectTimeout,omitempty"`
	TrojanInterval                 string                        `json:"trojanInterval,omitempty"`
	QueueLength                    int                           `json:"queueLength,omitempty"`
	AllowInsecureCrypto            bool                          `json:"allowInsecureCrypto,omitempty"`
	TLS                            OpenConnectTLSOptions         `json:"tls,omitempty"`
	FormEntries                    []OpenConnectFormEntry        `json:"formEntries,omitempty"`
}

type OpenConnectTokenOptions struct {
	Mode       string `json:"mode,omitempty"`
	Secret     string `json:"secret,omitempty"`
	SecretPath string `json:"secretPath,omitempty"`
	PIN        string `json:"pin,omitempty"`
	Password   string `json:"password,omitempty"`
	DeviceID   string `json:"deviceId,omitempty"`
	Counter    uint64 `json:"counter,omitempty"`
}
type OpenConnectMobileOptions struct {
	PlatformVersion string `json:"platformVersion,omitempty"`
	DeviceType      string `json:"deviceType,omitempty"`
	DeviceUniqueID  string `json:"deviceUniqueId,omitempty"`
}
type OpenConnectCommandOptions struct {
	WrapperPath string `json:"wrapperPath,omitempty"`
}
type OpenConnectTNCCOptions struct {
	WrapperPath                  string                       `json:"wrapperPath,omitempty"`
	DeviceID                     string                       `json:"deviceId,omitempty"`
	UserAgent                    string                       `json:"userAgent,omitempty"`
	MachineIdentificationEnabled bool                         `json:"machineIdentificationEnabled,omitempty"`
	Certificates                 []OpenConnectTNCCCertificate `json:"certificates,omitempty"`
}
type OpenConnectTNCCCertificate struct {
	Certificate     []string `json:"certificate,omitempty"`
	CertificatePath string   `json:"certificatePath,omitempty"`
}
type OpenConnectFortinetHostCheck struct {
	HostCheck           string `json:"hostcheck,omitempty"`
	CheckVirtualDesktop string `json:"checkVirtualDesktop,omitempty"`
}
type OpenConnectTLSOptions struct {
	Insecure                 bool     `json:"insecure,omitempty"`
	ServerName               string   `json:"serverName,omitempty"`
	PeerFingerprint          []string `json:"peerFingerprint,omitempty"`
	SystemTrustDisabled      bool     `json:"systemTrustDisabled,omitempty"`
	CertificateAuthority     []string `json:"certificateAuthority,omitempty"`
	CertificateAuthorityPath string   `json:"certificateAuthorityPath,omitempty"`
	ClientCertificate        []string `json:"clientCertificate,omitempty"`
	ClientCertificatePath    string   `json:"clientCertificatePath,omitempty"`
	ClientKey                []string `json:"clientKey,omitempty"`
	ClientKeyPath            string   `json:"clientKeyPath,omitempty"`
	ClientKeyPassword        string   `json:"clientKeyPassword,omitempty"`
	MCACertificate           []string `json:"mcaCertificate,omitempty"`
	MCACertificatePath       string   `json:"mcaCertificatePath,omitempty"`
	MCAKey                   []string `json:"mcaKey,omitempty"`
	MCAKeyPath               string   `json:"mcaKeyPath,omitempty"`
	MCAKeyPassword           string   `json:"mcaKeyPassword,omitempty"`
}
type OpenConnectFormEntry struct {
	FormID        string `json:"formId,omitempty"`
	SubmissionKey string `json:"submissionKey,omitempty"`
	Name          string `json:"name,omitempty"`
	Value         string `json:"value,omitempty"`
	Promote       bool   `json:"promote,omitempty"`
}

// OpenVPNClientOptions contains sing-box OpenVPN endpoint settings that are
// distinct from the connector's server address and per-connector credentials.
// It is intentionally typed so unsupported schema fields cannot pass through.
type OpenVPNClientOptions struct {
	BindAddressNoPort    *bool                  `json:"bindAddressNoPort,omitempty"`
	ProtectPath          string                 `json:"protectPath,omitempty"`
	RoutingMark          string                 `json:"routingMark,omitempty"`
	ReuseAddr            *bool                  `json:"reuseAddr,omitempty"`
	NetworkNamespace     string                 `json:"netns,omitempty"`
	TCPMultiPath         *bool                  `json:"tcpMultiPath,omitempty"`
	NetworkStrategy      string                 `json:"networkStrategy,omitempty"`
	NetworkType          []string               `json:"networkType,omitempty"`
	FallbackNetworkType  []string               `json:"fallbackNetworkType,omitempty"`
	FallbackDelay        string                 `json:"fallbackDelay,omitempty"`
	DomainResolver       *OpenVPNDomainResolver `json:"domainResolver,omitempty"`
	UDPMapping           string                 `json:"udpMapping,omitempty"`
	UDPFiltering         string                 `json:"udpFiltering,omitempty"`
	UDPNATMax            *uint32                `json:"udpNatMax,omitempty"`
	Mode                 string                 `json:"mode,omitempty"`
	Network              string                 `json:"network,omitempty"`
	Name                 string                 `json:"name,omitempty"`
	System               *bool                  `json:"system,omitempty"`
	MTU                  *uint32                `json:"mtu,omitempty"`
	RemoteRandom         *bool                  `json:"remoteRandom,omitempty"`
	Servers              []OpenVPNRemote        `json:"servers,omitempty"`
	Address              []string               `json:"address,omitempty"`
	PeerAddress          string                 `json:"peerAddress,omitempty"`
	PeerAddressIPv6      string                 `json:"peerAddressIpv6,omitempty"`
	Topology             string                 `json:"topology,omitempty"`
	AuthRetry            string                 `json:"authRetry,omitempty"`
	StaticChallenge      string                 `json:"staticChallenge,omitempty"`
	StaticChallengeEcho  *bool                  `json:"staticChallengeEcho,omitempty"`
	StaticKey            []string               `json:"staticKey,omitempty"`
	StaticKeyPath        string                 `json:"staticKeyPath,omitempty"`
	KeyDirection         string                 `json:"keyDirection,omitempty"`
	TLS                  *OpenVPNClientTLS      `json:"tls,omitempty"`
	Cipher               string                 `json:"cipher,omitempty"`
	DataCiphers          []string               `json:"dataCiphers,omitempty"`
	DataCiphersFallback  string                 `json:"dataCiphersFallback,omitempty"`
	Auth                 string                 `json:"auth,omitempty"`
	MSSFix               *uint32                `json:"mssFix,omitempty"`
	MSSFixDisabled       *bool                  `json:"mssFixDisabled,omitempty"`
	MSSFixMode           string                 `json:"mssFixMode,omitempty"`
	Fragment             *uint32                `json:"fragment,omitempty"`
	ReplayWindow         *uint32                `json:"replayWindow,omitempty"`
	ReplayWindowTime     string                 `json:"replayWindowTime,omitempty"`
	Compression          string                 `json:"compression,omitempty"`
	CompressionLZO       string                 `json:"compressionLzo,omitempty"`
	AllowCompression     string                 `json:"allowCompression,omitempty"`
	RouteNoPull          *bool                  `json:"routeNoPull,omitempty"`
	PullFilters          []OpenVPNPullFilter    `json:"pullFilters,omitempty"`
	Routes               []string               `json:"routes,omitempty"`
	RouteGateway         string                 `json:"routeGateway,omitempty"`
	RouteMetric          *int                   `json:"routeMetric,omitempty"`
	RedirectGateway      *bool                  `json:"redirectGateway,omitempty"`
	RedirectGatewayFlags []string               `json:"redirectGatewayFlags,omitempty"`
	RedirectPrivate      *bool                  `json:"redirectPrivate,omitempty"`
	BlockIPv6            *bool                  `json:"blockIpv6,omitempty"`
	PingInterval         string                 `json:"pingInterval,omitempty"`
	PingRestart          string                 `json:"pingRestart,omitempty"`
	PingRestartDisabled  *bool                  `json:"pingRestartDisabled,omitempty"`
	RenegotiateInterval  string                 `json:"renegotiateInterval,omitempty"`
	RenegotiateDisabled  *bool                  `json:"renegotiateDisabled,omitempty"`
	RenegotiateBytes     *uint64                `json:"renegotiateBytes,omitempty"`
	RenegotiatePackets   *uint64                `json:"renegotiatePackets,omitempty"`
	TLSTimeout           string                 `json:"tlsTimeout,omitempty"`
	HandshakeWindow      string                 `json:"handshakeWindow,omitempty"`
	ExplicitExitNotify   *uint32                `json:"explicitExitNotify,omitempty"`
	UDPTimeout           string                 `json:"udpTimeout,omitempty"`
}

type OpenVPNRemote struct {
	Server     string `json:"server"`
	ServerPort int    `json:"serverPort,omitempty"`
	Network    string `json:"network,omitempty"`
}

type OpenVPNPullFilter struct {
	Action string `json:"action"`
	Text   string `json:"text"`
}

type OpenVPNClientTLS struct {
	ServerName            string              `json:"serverName,omitempty"`
	ServerNameType        string              `json:"serverNameType,omitempty"`
	Certificate           []string            `json:"certificate,omitempty"`
	CertificatePath       string              `json:"certificatePath,omitempty"`
	ClientCertificate     []string            `json:"clientCertificate,omitempty"`
	ClientCertificatePath string              `json:"clientCertificatePath,omitempty"`
	ClientKey             []string            `json:"clientKey,omitempty"`
	ClientKeyPath         string              `json:"clientKeyPath,omitempty"`
	PeerFingerprint       []string            `json:"peerFingerprint,omitempty"`
	CRLPath               string              `json:"crlPath,omitempty"`
	RemoteCertificateKU   []string            `json:"remoteCertificateKu,omitempty"`
	RemoteCertificateEKU  string              `json:"remoteCertificateEku,omitempty"`
	RemoteCertificateTLS  string              `json:"remoteCertificateTls,omitempty"`
	CertificateProfile    string              `json:"certificateProfile,omitempty"`
	NSCertificateType     string              `json:"nsCertificateType,omitempty"`
	VersionMin            string              `json:"versionMin,omitempty"`
	VersionMax            string              `json:"versionMax,omitempty"`
	Cipher                string              `json:"cipher,omitempty"`
	Groups                string              `json:"groups,omitempty"`
	ControlWrap           *OpenVPNControlWrap `json:"controlWrap,omitempty"`
}

type OpenVPNControlWrap struct {
	Type        string   `json:"type,omitempty"`
	Key         []string `json:"key,omitempty"`
	KeyPath     string   `json:"keyPath,omitempty"`
	Direction   string   `json:"direction,omitempty"`
	ForceCookie *bool    `json:"forceCookie,omitempty"`
}

type OpenVPNDomainResolver struct {
	Server                 string  `json:"server"`
	Timeout                string  `json:"timeout,omitempty"`
	Strategy               string  `json:"strategy,omitempty"`
	DisableCache           *bool   `json:"disableCache,omitempty"`
	DisableOptimisticCache *bool   `json:"disableOptimisticCache,omitempty"`
	RewriteTTL             *uint32 `json:"rewriteTtl,omitempty"`
	ClientSubnet           string  `json:"clientSubnet,omitempty"`
}

type OpenVPNDNSOptions struct {
	Enabled                bool  `json:"enabled"`
	UseAsDefault           bool  `json:"useAsDefault,omitempty"`
	AcceptDefaultResolvers *bool `json:"acceptDefaultResolvers,omitempty"`
	AcceptSearchDomain     *bool `json:"acceptSearchDomain,omitempty"`
}
