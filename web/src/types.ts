export interface NodeRecord extends Connection {
  id: string;
  name: string;
  region?: string;
  tags?: string[];
  coreId?: string;
  coreVersion?: string;
  status?: string;
  outbound?: NonNullable<ServerProgram["connectors"]>[number];
}
export interface UserRecord {
  id: string;
  name: string;
  enabled: boolean;
  quotaBytes: number;
  usedBytes: number;
  expiresAt?: string;
  serviceId?: string;
  onlineIPLimit?: number;
  rateLimitBps?: number;
  resetPolicy?: ResetPolicy;
}
export interface RouteRecord {
  id: string;
  name: string;
  hops: string[];
  engine: string;
  userIds: string[];
  nameTemplate?: string;
  rateMicros?: number;
}
export interface Artifact {
  path: string;
  content: string;
}
export interface Revision {
  id: string;
  routeId: string;
  engine: string;
  status: string;
  createdAt: string;
  artifacts: Artifact[];
  digest: string;
  nativeChecked?: boolean;
}
export interface Capability {
  id: string;
  name: string;
  protocols: string[];
  maxHops: number;
}
export interface State {
  publishedRoutes?: { id: string; name: string; status: string }[];
  nodeBoundRoutes?: Record<string, string[]>;
  nodes: NodeRecord[];
  users: UserRecord[];
  routes: RouteRecord[];
  revisions: Revision[];
  capabilities: Capability[];
  deploymentAvailable: boolean;
  services?: Service[];
  settings?: Record<string, unknown>;
}
export interface Validation {
  fingerprint?: string;
  valid: boolean;
  diagnostics: string[];
  artifacts: Artifact[];
  revision?: Revision;
  nativeChecked?: boolean;
}
export interface AdminAccount {
  id: string;
  name: string;
  username: string;
  role: string;
  mfaEnabled?: boolean;
  disabled: boolean;
  retired?: boolean;
  passwordChangeRequired?: boolean;
}
export interface Session {
  user: {
    id: string;
    name: string;
    username?: string;
    role: string;
    mfaEnabled?: boolean;
    passwordChangeRequired?: boolean;
  };
  csrfToken: string;
}
export interface ResetPolicy {
  mode: string;
  day?: number;
  days?: number;
  timezone?: string;
  anchor?: string;
}
export interface Service {
  id: string;
  name: string;
  quotaBytes: number;
  routeIds: string[];
  cycle: ResetPolicy;
  onlineIpLimit?: number;
  connectionLimit?: number;
  entryRateBps?: number;
}
export interface AccountQuotaForecast {
  reason?: string;
  available: boolean;
  asOf: string;
  windowStart?: string;
  windowEnd?: string;
  weightedBytes?: string;
  remainingBytes?: string;
  reservedBytes?: string;
  horizon?: string;
  estimatedExhaustionAt?: string;
  enoughUntilHorizon?: boolean;
}
export interface Overview {
  quotaForecast?: AccountQuotaForecast;
  accountingPending?: boolean;
  status: string;
  quotaBytes: number;
  remainingBytes?: number;
  service?: Service;
  user: UserRecord;
  entitlement?: {
    status?: string;
    serviceName?: string;
    expiresAt?: string;
    quotaBytes?: number;
    onlineIPLimit?: number;
    rateLimitBps?: number;
  };
  usage: { rawBytes: number; weightedBytes: number; providerBytes?: number };
  cycle?: { start?: string; nextReset?: string; timezone?: string };
  routes: { id: string; name: string; rateMicros?: number }[];
}
export interface WireGuardPeer {
  publicKey: string;
  preSharedKey?: string;
  endpoint: string;
  allowedIPs: string[];
  persistentKeepaliveSeconds?: number;
  reserved?: number[];
}

export interface WireGuardOptions {
  privateKey: string;
  addresses: string[];
  mtu?: number;
  peers: WireGuardPeer[];
}

export interface OpenVPNRemote {
  server: string;
  serverPort?: number;
  network?: string;
}

export interface OpenVPNClientOptions {
  bindAddressNoPort?: boolean;
  protectPath?: string;
  routingMark?: string;
  reuseAddr?: boolean;
  netns?: string;
  tcpMultiPath?: boolean;
  networkStrategy?: "default" | "fallback" | "hybrid";
  networkType?: string[];
  fallbackNetworkType?: string[];
  fallbackDelay?: string;
  domainResolver?: { server: string; timeout?: string; strategy?: string; disableCache?: boolean; disableOptimisticCache?: boolean; rewriteTtl?: number; clientSubnet?: string };
  udpMapping?: "endpoint_independent" | "address_dependent" | "address_and_port_dependent";
  udpFiltering?: "endpoint_independent" | "address_dependent" | "address_and_port_dependent";
  udpNatMax?: number;
  mode?: "tls" | "static_key";
  network?: "udp" | "udp4" | "udp6" | "tcp" | "tcp4" | "tcp6";
  name?: string;
  system?: boolean;
  mtu?: number;
  remoteRandom?: boolean;
  servers?: OpenVPNRemote[];
  address?: string[];
  peerAddress?: string;
  peerAddressIpv6?: string;
  topology?: "net30" | "p2p" | "subnet";
  authRetry?: "none" | "nointeract" | "interact";
  staticChallenge?: string;
  staticChallengeEcho?: boolean;
  staticKey?: string[];
  staticKeyPath?: string;
  keyDirection?: "server" | "client";
  tls?: {
    serverName?: string;
    serverNameType?: string;
    certificate?: string[];
    certificatePath?: string;
    clientCertificate?: string[];
    clientCertificatePath?: string;
    clientKey?: string[];
    clientKeyPath?: string;
    peerFingerprint?: string[];
    crlPath?: string;
    remoteCertificateKu?: string[];
    remoteCertificateEku?: string;
    remoteCertificateTls?: string;
    certificateProfile?: string;
    nsCertificateType?: string;
    versionMin?: string;
    versionMax?: string;
    cipher?: string;
    groups?: string;
    controlWrap?: { type?: "tls_auth" | "tls_crypt" | "tls_crypt_v2"; key?: string[]; keyPath?: string; direction?: "server" | "client"; forceCookie?: boolean };
  };
  cipher?: string;
  dataCiphers?: string[];
  dataCiphersFallback?: string;
  auth?: string;
  mssFix?: number;
  mssFixDisabled?: boolean;
  mssFixMode?: string;
  fragment?: number;
  replayWindow?: number;
  replayWindowTime?: string;
  compression?: string;
  compressionLzo?: string;
  allowCompression?: string;
  routeNoPull?: boolean;
  pullFilters?: { action: "accept" | "ignore" | "reject"; text: string }[];
  routes?: string[];
  routeGateway?: string;
  routeMetric?: number;
  redirectGateway?: boolean;
  redirectGatewayFlags?: string[];
  redirectPrivate?: boolean;
  blockIpv6?: boolean;
  pingInterval?: string;
  pingRestart?: string;
  pingRestartDisabled?: boolean;
  renegotiateInterval?: string;
  renegotiateDisabled?: boolean;
  renegotiateBytes?: number;
  renegotiatePackets?: number;
  tlsTimeout?: string;
  handshakeWindow?: string;
  explicitExitNotify?: number;
  udpTimeout?: string;
}

export interface OpenConnectOptions {
  system?: boolean; name?: string; networkStrategy?: "default" | "fallback" | "hybrid"; networkType?: string[];
  fallbackNetworkType?: string[]; fallbackDelay?: string;
  domainResolver?: { server: string; timeout?: string; strategy?: string; disableCache?: boolean; disableOptimisticCache?: boolean; rewriteTtl?: number; clientSubnet?: string };
  udpTimeout?: string; udpMapping?: string; udpFiltering?: string; udpNatMax?: number;
  server: string; flavor?: "anyconnect" | "gp" | "fortinet" | "f5" | "pulse" | "nc";
  username?: string; password?: string; authGroup?: string; cookie?: string;
  token?: { mode: "totp" | "hotp" | "stoken" | "oidc"; secret?: string; pin?: string; password?: string; deviceId?: string; counter?: number };
  reportedOs?: string; userAgent?: string; version?: string; localHostname?: string;
  mobile?: { platformVersion?: string; deviceType?: string; deviceUniqueId?: string };
  fortinetHostCheck?: { hostcheck?: string; checkVirtualDesktop?: string };
  tncc?: { wrapperPath?: string; deviceId?: string; userAgent?: string; machineIdentificationEnabled?: boolean; certificates?: { certificate?: string[]; certificatePath?: string }[] };
  noUdp?: boolean; dtlsLocalPort?: number; compressionDisabled?: boolean; compressionMode?: "stateless" | "all";
  ipv6Disabled?: boolean; httpKeepaliveDisabled?: boolean; xmlPostDisabled?: boolean; externalAuthDisabled?: boolean;
  passwordAuthenticationDisabled?: boolean; tcpKeepAliveEnabled?: boolean; pfs?: boolean; mtu?: number; baseMtu?: number;
  dpdInterval?: string; reconnectTimeout?: string; trojanInterval?: string; queueLength?: number; allowInsecureCrypto?: boolean;
  tls?: { insecure?: boolean; serverName?: string; peerFingerprint?: string[]; systemTrustDisabled?: boolean; certificateAuthority?: string[];
    clientCertificate?: string[]; clientKey?: string[]; clientKeyPassword?: string; mcaCertificate?: string[]; mcaKey?: string[]; mcaKeyPassword?: string };
  formEntries?: { formId?: string; submissionKey?: string; name?: string; value?: string; promote?: boolean }[];
}
export interface TailscaleEndpointOptions {
  stateDirectory?: string; authKey?: string; controlUrl?: string; ephemeral?: boolean; hostname?: string;
  acceptRoutes?: boolean; exitNode?: string; exitNodeAllowLanAccess?: boolean; advertiseRoutes?: string[];
  advertiseExitNode?: boolean; advertiseTags?: string[]; listenPort?: number; relayServerPort?: number;
  relayServerStaticEndpoints?: string[]; systemInterface?: boolean; systemInterfaceName?: string;
  systemInterfaceMtu?: number; udpTimeout?: string; sshServer?: { enabled?: boolean; disablePty?: boolean; disableSftp?: boolean; disableForwarding?: boolean };
  taildropDirectory?: string;
  bindAddressNoPort?: boolean; protectPath?: string; routingMark?: string; reuseAddr?: boolean; netns?: string;
  tcpMultiPath?: boolean; networkStrategy?: "default" | "fallback" | "hybrid"; networkType?: string[];
  fallbackNetworkType?: string[]; fallbackDelay?: string;
  domainResolver?: { server: string; timeout?: string; strategy?: string; disableCache?: boolean; disableOptimisticCache?: boolean; rewriteTtl?: number; clientSubnet?: string };
}
export interface OpenVPNDNSOptions {
  enabled: boolean;
  useAsDefault?: boolean;
  acceptDefaultResolvers?: boolean;
  acceptSearchDomain?: boolean;
}

export interface Connection {
  masque?: { path?: string; authority?: string; remoteDns?: string[]; headers?: Record<string, string>; headerRows?: { name: string; value: string }[] };
  naiveQuic?: boolean;
  shadowTlsVersion?: number;
  naiveHeaders?: Record<string, string>;
  naiveConcurrency?: number;
  naiveReceiveWindow?: number;
  naiveQuicSessionReceiveWindow?: number;
  naiveQuicCongestionControl?: string;
  snell?: {
    version: number;
    userKey?: string;
    network?: "tcp" | "udp";
    reuse?: boolean;
    obfsMode?: "none" | "http";
    obfsHost?: string;
    mode?: "default" | "unshaped" | "unsafe-raw";
  };
  sshHostKey?: string;
  sshAlgorithms?: {
    hostKeyAlgorithms?: string[];
    ciphers?: string[];
    macs?: string[];
    keyExchanges?: string[];
    clientVersion?: string;
  };
  sshPrivateKey?: string;
  sshPrivateKeyPassphrase?: string;
  tuic?: { congestionControl?: string; udpRelayMode?: string; network?: "tcp" | "udp"; initialPacketSize?: number; disablePathMtuDiscovery?: boolean; udpOverStream?: boolean; zeroRttHandshake?: boolean; heartbeat?: string };
  hysteria2?: {
    bbrProfile?: "standard" | "conservative" | "aggressive";
    initialPacketSize?: number;
    disablePathMtuDiscovery?: boolean;
    obfs?: { type: string; password: string; minPacketSize?: number; maxPacketSize?: number };
    upMbps?: number;
    downMbps?: number;
    serverPorts?: string[];
    hopIntervalSeconds?: number;
  };
  hysteria?: {
    upMbps?: number;
    downMbps?: number;
    obfs?: string;
    network?: ("tcp" | "udp")[];
    serverPorts?: string[];
    hopIntervalSeconds?: number;
  };
  host: string;
  port: number;
  protocol: string;
  username?: string;
  password?: string;
  method?: string;
  uuid?: string;
  flow?: string;
  packetEncoding?: string;
  vmessSecurity?: string;
  udpOverTcpVersion?: number;
  multiplex?: { enabled: boolean; protocol?: string; padding?: boolean; maxConnections?: number; minStreams?: number; maxStreams?: number; brutal?: { upMbps: number; downMbps: number } };
  tls?: {
    echConfig?: string;
    enabled: boolean;
    serverName?: string;
    fingerprint?: string;
    alpn?: string[];
    reality?: { publicKey: string; shortId: string };
    fragment?: boolean;
    fragmentFallbackDelay?: string;
    recordFragment?: boolean;
    kernelTx?: boolean;
    kernelRx?: boolean;
    spoof?: string;
    spoofMethod?: string;
  };
  transport?: {
    finalMask?: { tcp?: { type: string; settings?: Record<string, unknown> }[]; udp?: { type: string; settings?: Record<string, unknown> }[]; quicParams?: Record<string, unknown> };
    finalMaskDraft?: string;
    tcpHttpHeader?: boolean;
    tcpHttpPath?: string;
    tcpHttpMethod?: string;
    tcpHttpStatus?: number;
    tcpHttpRequestHeaderValues?: Record<string, string[]>;
    tcpHttpResponseHeaderValues?: Record<string, string[]>;
    tcpHttpResponseHeaders?: Record<string, string>;
    xhttpMultiplex?: {
      ranges?: Record<string, { min?: number; max?: number }>;
      maxConnections?: number;
      maxConcurrency?: number;
      maxReuseTimes?: number;
      maxRequests?: number;
      maxReusableSeconds?: number;
      keepaliveSeconds?: number;
    };
    xhttpPaddingBytes?: { from: number; to: number };
    xhttpUplinkHttpMethod?: string;
    xhttpMaxEachPostBytes?: { from: number; to: number };
    xhttpMinPostsIntervalMs?: { from: number; to: number };
    xhttpStreamUpServerSecs?: { from: number; to: number };
    xhttpMaxBufferedPosts?: number;
    xhttpNoGrpcHeader?: boolean;
    xhttpNoSseHeader?: boolean;
    xhttpPaddingObfsMode?: boolean;
    xhttpPaddingKey?: string;
    xhttpPaddingHeader?: string;
    xhttpPaddingPlacement?: "queryInHeader" | "header" | "cookie" | "query";
    xhttpPaddingMethod?: "repeat-x" | "tokenish";
    xhttpServerMaxHeaderBytes?: number;
    xhttpSessionIDPlacement?: "path" | "header" | "cookie" | "query";
    xhttpSessionIDKey?: string;
    xhttpSessionIDTable?: string;
    xhttpSessionIDLength?: { from: number; to: number };
    xhttpSeqPlacement?: "path" | "header" | "cookie" | "query";
    xhttpSeqKey?: string;
    xhttpUplinkDataPlacement?: "auto" | "body" | "header" | "cookie";
    xhttpUplinkDataKey?: string;
    xhttpUplinkChunkSize?: number;
    mkcp?: {
      mtu?: number;
      ttiMilliseconds?: number;
      uplinkMBps?: number;
      downlinkMBps?: number;
      cwndMultiplier?: number;
      maxSendingWindow?: number;
    };
    httpHosts?: string[];
    httpMethod?: string;
    httpIdleTimeoutSeconds?: number;
    httpPingTimeoutSeconds?: number;
    grpcMultiMode?: boolean;
    grpcKeepalive?: { idleSeconds?: number; timeoutSeconds?: number; permitWithoutStream?: boolean };
    mode?: string;
    maxEarlyData?: number;
    earlyDataHeaderName?: string;
    type: string;
    path?: string;
    host?: string;
    serviceName?: string;
    headers?: Record<string, string>;
    authority?: string;
  };
}
export interface ClientNode {
  id: string;
  name: string;
  ownerId?: string;
  origin?: string;
  connection: Connection;
  wireGuard?: WireGuardOptions;
  openVpn?: OpenVPNClientOptions;
  openVpnDns?: OpenVPNDNSOptions;
  region?: string;
  tags?: string[];
  provenance?: { sourceId: string; snapshotId: string; endpointId: string }[];
}
export interface EndpointFilter {
  namePattern?: string;
  protocol?: string;
  region?: string;
  tags?: string[];
  sourceId?: string;
}
export interface PipelineStep {
  id: string;
  kind: string;
  enabled: boolean;
  filter?: EndpointFilter;
  template?: string;
  sortBy?: string;
  descending?: boolean;
  override?: { region?: string; tags?: string[]; host?: string; port?: number };
}
export interface SourceChange {
  beforeConnection?: string;
  afterConnection?: string;
  id: string;
  name: string;
  fields?: string[];
}
export interface SourceCandidate {
  id: string;
  createdAt: string;
  diff: {
    added: SourceChange[];
    removed: SourceChange[];
    connectionChanged: SourceChange[];
    renamed: SourceChange[];
    beforeCount: number;
    afterCount: number;
    reordered?: boolean;
  };
  affected: {
    kind: string;
    id: string;
    name: string;
    profileName?: string;
    reason: string;
  }[];
  diagnostics?: Array<string | { message?: string; code?: string; sections?: string[] }>;
  identityConflicts?: {
    previous: { id: string; name: string }[];
    incoming: { id: string; name: string }[];
  }[];
}
export interface SourceApplyEvent {
  id: string;
  appliedAt: string;
  mode: "auto" | "manual";
  beforeCount: number;
  afterCount: number;
  added: number;
  removed: number;
  connectionChanged: number;
  renamed: number;
  reordered: boolean;
}
export interface Source {
  applyMode?: "auto" | "manual";
  refreshIntervalSeconds?: number;
  userAgent?: string;
  applyHistory?: SourceApplyEvent[];
  revision?: string;
  candidate?: SourceCandidate;
  refreshStatus?: string;
  checkedAt?: string;
  id: string;
  name: string;
  kind: string;
  content?: string;
  url?: string;
  ownerId?: string;
  enabled: boolean;
  endpoints?: ClientNode[];
  snapshot?: { snapshotId?: string; ownerId?: string; endpoints: ClientNode[] };
  nodeCount?: number;
  updatedAt?: string;
  lastSuccessAt?: string;
  diagnostics?: Array<
    string | { message?: string; code?: string; line?: number; sections?: string[] }
  >;
  lastError?: string;
  /** Server-owned, optional classification; unknown/legacy values use safe copy. */
  lastErrorCode?: string;
  format?: string;
  acceptPartial?: boolean;
}
/** Present only in a successful explicit application response, never source storage. */
export interface SourceApplicationResult extends Source {
  application?: {
    candidateId: string;
    /** The newly committed source revision, not the submitted pending revision. */
    sourceRevision: string;
    affected: SourceCandidate["affected"];
  };
}
export interface Collection {
  revisionToken?: string;
  id: string;
  name: string;
  ownerId?: string;
  sources: { sourceId: string; steps: PipelineStep[] }[];
  steps: PipelineStep[];
}
export interface ActionRef {
  kind: string;
  ref?: string;
}
export interface Group {
  id: string;
  name: string;
  kind: string;
  members: ActionRef[];
  dynamic?: EndpointFilter;
  emptyFallback?: string;
  icon?: string;
  testUrl?: string;
  intervalSeconds?: number;
  toleranceMs?: number;
  strategy?: string;
  xrayFallbackEndpointId?: string;
  xrayLeastLoad?: XrayLeastLoadSettings;
}
export interface MatchExpression {
  op: string;
  value?: string;
  name?: string;
  children?: MatchExpression[];
}
export interface Rule {
  id: string;
  match: MatchExpression;
  action: ActionRef;
  noResolve?: boolean;
}
export interface RuleResourceFormat {
  format: string;
  formatVersion?: number;
  behavior?: string;
  location: string;
  path?: string;
  url?: string;
  revision: string;
  digest: string;
  acceptedVersion?: string;
  sizeBytes?: number;
}
export interface RuleResource {
  revisionToken?: string;
  canRefresh?: boolean;
  acceptedAt?: string;
  refreshStatus?: string;
  lastRefreshError?: string;
  inspection?: string;
  id: string;
  name?: string;
  ownerId?: string;
  visibility?: string;
  updatePolicy: string;
  intervalSeconds?: number;
  downloadVia?: ActionRef;
  formats: RuleResourceFormat[];
  downloadHTTP?: {
    headers?: Record<string, string[]>;
    engine?: "go" | "apple";
    tls?: {
      disableSNI?: boolean;
      serverName?: string;
      insecureSkipVerify?: boolean;
      alpn?: string[];
      minVersion?: "1.0" | "1.1" | "1.2" | "1.3";
      maxVersion?: "1.0" | "1.1" | "1.2" | "1.3";
      certificate?: string;
      certificatePath?: string;
      certificatePublicKeySha256?: string[];
      clientCertificate?: string;
      clientCertificatePath?: string;
      clientKey?: string;
      clientKeyPath?: string;
      utlsFingerprint?: string;
      ech?: {
        config?: string;
        configPath?: string;
        queryServerName?: string;
      };
    };
    version?: 1 | 2 | 3;
    disableVersionFallback?: boolean;
    bindInterface?: string;
    networkNamespace?: string;
    protectPath?: string;
    ipv4BindAddress?: string;
    ipv6BindAddress?: string;
    bindAddressNoPort?: boolean;
    routingMark?: number;
    reuseAddress?: boolean;
    tcpFastOpen?: boolean;
    tcpMultiPath?: boolean;
    disableTcpKeepAlive?: boolean;
    tcpKeepAliveSeconds?: number;
    tcpKeepAliveIntervalSeconds?: number;
    udpFragment?: boolean;
    connectTimeoutSeconds?: number;
    networkStrategy?: "default" | "fallback" | "hybrid";
    networkType?: string[];
    fallbackNetworkType?: string[];
    fallbackDelaySeconds?: number;
    domainResolver?: string;
    idleTimeoutSeconds?: number;
    keepAlivePeriodSeconds?: number;
    streamReceiveWindowBytes?: number;
    connectionReceiveWindowBytes?: number;
    maxConcurrentStreams?: number;
    initialPacketSize?: number;
    disablePathMtuDiscovery?: boolean;
  };
}
export interface SniffOptions {
  forceDNSMapping?: boolean;
  parsePureIP?: boolean;
  overrideDestination?: boolean;
  skipDomain?: string[];
  forceDomain?: string[];
}
export interface ClientInbound {
  id: string;
  type: "mixed" | "http" | "socks" | "tun";
  tag?: string;
  listen?: string;
  port?: number;
  sniff?: boolean;
  setSystemProxy?: boolean;
  httpProxy?: boolean;
  tun?: Runtime["tun"];
}
export interface Runtime {
  inbounds?: ClientInbound[];
  mixedPort?: number;
  bindAddress?: string;
  allowLan?: boolean;
  mode?: "rule" | "global" | "direct";
  logLevel?: "debug" | "info" | "warn" | "warning" | "error" | "silent";
  ipv6?: boolean;
  unifiedDelay?: boolean;
  tcpConcurrent?: boolean;
  globalClientFingerprint?: "chrome" | "firefox" | "safari" | "ios" | "android" | "edge" | "360" | "qq" | "random";
  findProcessMode?: "strict" | "always" | "off";
  storeSelected?: boolean;
  storeFakeIP?: boolean;
  dns?: {
    servers: { id: string; type: string; address: string; port?: number; path?: string; serverName?: string; verifyName?: string }[];
    final: string;
    bootstrap?: string;
    direct?: string;
    fallback?: string[];
    respectRules?: boolean;
    mode?: "redir-host" | "fake-ip";
    fakeIPRange?: string;
    fakeIPFilter?: string[];
    strategy?: "prefer-ipv4" | "prefer-ipv6" | "ipv4-only" | "ipv6-only";
    ipv6?: boolean;
    useHosts?: boolean;
    useSystemHosts?: boolean;
    rules?: { match: "domain" | "domain-suffix" | "domain-keyword" | "domain-regex"; domain: string; server?: string; addresses?: string[] }[];
  };
  sniff?: boolean;
  sniffOptions?: SniffOptions;
  tun?: {
    enabled: boolean;
    addresses?: string[];
    autoRoute: boolean;
    stack?: "system" | "gvisor" | "mixed";
    mtu?: number;
    autoDetectInterface?: boolean;
    strictRoute?: boolean;
    dnsHijack?: string[];
    endpointIndependentNat?: boolean;
  };
  tailscale?: {
    enabled: boolean;
    name?: string;
    groupName?: string;
    groupIcon?: string;
    authKey?: string;
    controlUrl?: string;
    hostname?: string;
    stateDirectory?: string;
    ephemeral?: boolean;
    acceptRoutes?: boolean;
    exitNode?: string;
    exitNodeAllowLanAccess?: boolean;
    magicDnsSuffixes?: string[];
    preferDirect?: boolean;
  };
}
export interface NativeClientOverride {
  schemaVersion: "1" | "2";
  namespace: "routeweaver/native-client";
  target?: { adapterId: string; version: string };
  format: "json" | "yaml" | "text";
  ruleMode: "prepend" | "append" | "replace";
  content: string;
}
export interface NativeServerOverride {
  schemaVersion: "1";
  ruleMode?: "prepend" | "append" | "replace";
  content?: string;
  redacted?: boolean;
}
export interface NativeOverrideReview {
  target: { adapterId: string; version: string };
  ruleMode: NativeClientOverride["ruleMode"];
  changedPaths: string[];
  replacedPaths: string[];
  nonportable: true;
  validation:
    | "bounded-schema-and-references"
    | "upstream-json-schema-and-references"
    | "text-sections-and-rules"
    | (string & {});
}
export interface StickyOptions {
  regionMode?: "sticky" | "url-test" | "";
  landingGroups?: boolean;
  landingIncludeIn?: string[];
}

export interface ProfileIR {
  stickyOptions?: StickyOptions;
  schemaVersion: string;
  id: string;
  name: string;
  ownerId: string;
  revision: string;
  endpoints: ClientNode[];
  groups: Group[];
  rules: Rule[];
  resources: RuleResource[];
  defaultAction: ActionRef;
  runtime: Runtime;
  nativeOverride?: NativeClientOverride;
  nativeOverrides?: Record<string, NativeClientOverride>;
}
export interface Profile {
  revisionToken?: string;
  id: string;
  name: string;
  target: { adapterId: string; version: string };
  mode?: string;
  sourceIds?: string[];
  platformEntryIds?: string[];
  collectionId?: string;
  ir: ProfileIR;
  updatedAt?: string;
  revision?: number;
}
export type NodeChanges =
  | { version: 1; state: "unavailable" }
  | {
      version: 1;
      state: "available";
      beforeCount: number;
      afterCount: number;
      addedCount: number;
      removedCount: number;
      modifiedCount: number;
      affectedNodeCount: number;
      orderChanged: boolean;
      omittedRowCount: number;
      rows: {
        kind: "added" | "removed" | "modified";
        label: string;
        beforeLabel?: string;
        nameChanged?: boolean;
        settingsChanged?: boolean;
      }[];
    };

export type SemanticCategory<T> =
  | {
      state: "unavailable";
      reason:
        | "baseline-missing"
        | "unsupported"
        | "size-limit"
        | "invalid-snapshot"
        | "redaction-unavailable";
    }
  | {
      state: "available";
      beforeCount: number;
      afterCount: number;
      changedCount: number;
      rows: T[];
      omittedRowCount: number;
    };
export interface SafeRef {
  kind: "endpoint" | "group" | "direct";
  ref?: string;
  label?: string;
}
export interface Uses {
  scope: "direct";
  state: "available" | "partial" | "unavailable";
  default: boolean;
  rules: { id: string; index: number }[];
  groups: SafeRef[];
  omittedRuleCount: number;
  omittedGroupCount: number;
}
export interface GroupValue {
  label: string;
  selection: "manual" | "url-test" | "fallback" | "load-balance";
  strategy?: "consistent-hashing" | "round-robin" | "sticky-sessions" | "least-load";
  memberCount: number;
}
export interface GroupChange {
  id: string;
  kind: "added" | "removed" | "modified";
  before?: GroupValue;
  after?: GroupValue;
  nameChanged: boolean;
  strategyChanged: boolean;
  parametersChanged: boolean;
  membersAdded: SafeRef[];
  membersRemoved: SafeRef[];
  omittedAddedMemberCount: number;
  omittedRemovedMemberCount: number;
  memberOrderChanged: boolean;
  usesBefore: Uses;
  usesAfter: Uses;
}
export interface NodeChange {
  id: string;
  kind: "added" | "removed" | "modified";
  beforeLabel?: string;
  afterLabel?: string;
  nameChanged: boolean;
  settingsChanged: boolean;
  changedCategories: (
    | "endpoint"
    | "protocol"
    | "authentication"
    | "security"
    | "transport"
    | "protocol-options"
    | "other"
  )[];
  usesBefore: Uses;
  usesAfter: Uses;
}
export interface SemanticChanges {
  version: 1;
  renderedConfigurationChanged: boolean;
  groups: SemanticCategory<GroupChange>;
  nodes: SemanticCategory<NodeChange>;
}

export interface Preview {
  resources?: RuleResource[];
  semanticChanges?: SemanticChanges;
  nodeChanges?: NodeChanges;
  platformEntryRefresh?: { version: 1; count: number };
  publicationEffect?: { version: 1; link: "preserve" | "replace" };
  routingSummary?: RoutingSummary;
  publishedRoutingSummary?: RoutingSummary;
  routingIntent?: FrozenRoutingIntent;
  publishedRoutingIntent?: FrozenRoutingIntent;
  previewDigest?: string;
  outputId?: string;
  previewScope?: "output-update" | "profile-draft" | "new-output";
  nativeOverride?: NativeOverrideReview;
  valid?: boolean;
  endpoints?: ClientNode[];
  stages?: {
    name?: string;
    stage?: string;
    scope?: string;
    sourceId?: string;
    stepId?: string;
    comparison?: "step-input" | "snapshot";
    addedIds?: string[];
    removedIds?: string[];
    changedIds?: string[];
    endpoints: ClientNode[];
    diagnostics?: string[];
  }[];
  diagnostics?: string[];
  artifacts?: Artifact[];
  content?: string;
  nodeCount?: number;
}
export type OutputCreation = Pick<
  Output,
  "id" | "name" | "profileId" | "target" | "mode"
>;
export interface RoutingSummary {
  version: 1;
  kind: "basic" | "advanced" | "native-override" | "nodes-only";
  chatGPT?: { endpointId: string; label: string };
  default?: { endpointId: string; label: string };
  advanced?: {
    defaultAction: {
      kind: "group" | "endpoint" | "direct" | "reject";
      label?: string;
    };
    ruleCount: number;
    groupCount: number;
    nodeCount: number;
  };
}
export interface OutputStatus extends Output {
  routingIntent?: FrozenRoutingIntent;
  draftComparison: DraftComparison;
}
export interface DraftComparison {
  state: "unchanged" | "changed" | "unavailable";
  reason?: "missing-action-reference";
  location?: "default" | "group" | "rule";
}
// Explicit owner check only. This is not a private policy/detail or access DTO.
export interface OutputComparison {
  id: string;
  profileId: string;
  target: { adapterId: string; version: string };
  mode: string;
  status: string;
  revision?: string;
  draftComparison: DraftComparison;
}

// Private, publication-frozen detail: returned by owner review/status only,
// never inferred from a current Profile or included in ordinary Output metadata.
export interface FrozenRoutingAction {
  kind: "group" | "endpoint" | "direct" | "reject";
  ref?: string;
  label?: string;
}
export interface FrozenRoutingRule {
  id: string;
  match: {
    state: "exact" | "omitted";
    expression?: MatchExpression;
    reason?: "sensitive" | "size-limit";
  };
  action: FrozenRoutingAction;
}
export interface FrozenRoutingIntent {
  version: 1;
  kind: "portable" | "native-override" | "nodes-only";
  defaultAction?: FrozenRoutingAction;
  ruleCount?: number;
  rules?: FrozenRoutingRule[];
  omittedRuleCount?: number;
  resources?: { id: string; label: string }[];
}
export interface Output {
  trafficAttribution?: "independent-managed" | "unattributed";
  accessRevision?: string;
  revision?: string;
  routingSummary?: RoutingSummary;
  creationReviewDigest?: string;
  delivery?: "feed" | "bundle";
  deviceLimit?: number;
  registeredDevices?: number;
  downloadPath?: string;
  bundlePath?: string;
  id: string;
  name: string;
  profileId: string;
  target: { adapterId: string; version: string };
  mode: string;
  status: string;
  url?: string;
  feedPath?: string;
  createdAt?: string;
  updatedAt?: string;
  publishedAt?: string;
}

export interface Entitlement {
  userId: string;
  serviceId?: string;
  startsAt: string;
  expiresAt?: string;
  cycle: ResetPolicy;
  quotaOverride?: number | null;
  paused?: boolean;
  routeIdsOverride?: string[] | null;
  onlineIpLimitOverride?: number | null;
  connectionLimitOverride?: number | null;
  entryRateBpsOverride?: number | null;
}

export interface HostRecord {
  id: string;
  name: string;
  address: string;
  group?: string;
  tags?: string[];
}
export interface CoreInstance {
  id: string;
  name?: string;
  hostId: string;
  adapterId: string;
  version: string;
  ntp?: { server: string; port?: number; intervalSeconds?: number };
  cache?: { mode: "enabled" | "disabled" | "auto"; storeDNS?: boolean; storeFakeIP?: boolean; id?: string };
  fakeIP?: { domainSuffix: string; ipv4Range?: string; ipv6Range?: string };
  dnsCacheCapacity?: number;
  dnsClientSubnet?: string;
  dnsCacheRefresh?: { enabled?: boolean; staleSeconds?: number };
  dnsCacheDisabled?: boolean;
  dnsCacheDisableExpire?: boolean;
  dnsUpstream?: { address: string; port?: number; transport?: "udp" | "tcp" | "tls" | "https" | "quic" | "http3"; serverName?: string; path?: string; addressFamily?: "ipv4" | "ipv6" | "prefer-ipv4" | "prefer-ipv6" };
  dnsRoutes?: { match: "domain" | "domain-suffix" | "domain-keyword" | "domain-regex"; domain: string; upstream: NonNullable<CoreInstance["dnsUpstream"]> }[];
  dnsHosts?: CoreDNSHostMapping[];
  logLevel?: "trace" | "debug" | "info" | "warn" | "warning" | "error" | "fatal" | "panic" | "none";
  logTimestamp?: boolean;
  disableAccessLog?: boolean;
  logDNS?: boolean;
  logAddressMask?: string;
  nativeOverride?: NativeServerOverride;
  destinationPolicy?: ServerProgram["destinationPolicy"];
  xrayFreedom?: ServerProgram["xrayFreedom"];
  directOutbound?: ServerProgram["directOutbound"];
}
export interface CoreDNSHostMapping {
  domain: string;
  addresses: string[];
}
export interface CloudflaredDialer {
  dns?: {
    strategy?: string;
    timeoutSeconds?: number;
    disableCache?: boolean;
    disableOptimisticCache?: boolean;
    rewriteTtl?: number;
    clientSubnet?: string;
  };
  bindAddressNoPort?: boolean;
  routingMark?: number;
  reuseAddress?: boolean;
  tcpFastOpen?: boolean;
  tcpMultiPath?: boolean;
  disableTcpKeepAlive?: boolean;
  tcpKeepAliveSeconds?: number;
  tcpKeepAliveIntervalSeconds?: number;
  udpFragment?: boolean;
  detour?: string;
  bindInterface?: string;
  ipv4BindAddress?: string;
  ipv6BindAddress?: string;
  connectTimeoutSeconds?: number;
}

export interface Hysteria2MasqueradeOptions {
  type: string;
  directory?: string;
  url?: string;
  rewriteHost?: boolean;
  statusCode?: number;
  headers?: Record<string, string>;
  content?: string;
}

export interface Hysteria2RealmPortMapping {
  enabled: boolean;
  timeout?: string;
  lifetime?: string;
}

export interface Hysteria2InboundRealm {
  serverUrl: string;
  token?: string;
  realmId?: string;
  stunServers?: string[];
  ipVersion?: number;
  portMapping?: Hysteria2RealmPortMapping;
  httpClient?: string;
  stunDomainResolver?: { server: string; timeout?: string; strategy?: string; disableCache?: boolean; disableOptimisticCache?: boolean; rewriteTtl?: number; clientSubnet?: string };
}

export interface Hysteria2ListenerOptions {
  ignoreClientBandwidth?: boolean;
  bbrProfile?: "standard" | "conservative" | "aggressive";
  brutalDebug?: boolean;
  masquerade?: Hysteria2MasqueradeOptions;
  realm?: Hysteria2InboundRealm;
}

export interface ShadowsocksDestination {
  name: string;
  password: string;
  server: string;
  serverPort: number;
}

export interface ShadowsocksListenerOptions {
  managed?: boolean;
  destinations?: ShadowsocksDestination[];
}

export interface ACMEExternalAccountOptions {
  keyId: string;
  macKey: string;
}

export interface ACMEDNS01ChallengeOptions {
  provider: string;
  ttl?: string;
  propagationDelay?: string;
  propagationTimeout?: string;
  resolvers?: string[];
  overrideDomain?: string;
  accessKeyId?: string;
  accessKeySecret?: string;
  regionId?: string;
  securityToken?: string;
  apiToken?: string;
  zoneToken?: string;
  username?: string;
  password?: string;
  subdomain?: string;
  serverUrl?: string;
}

export interface TLSCertificateProviderConfig {
  type: string;
  domain?: string[];
  dataDirectory?: string;
  defaultServerName?: string;
  email?: string;
  provider?: string;
  accountKey?: string;
  disableHttpChallenge?: boolean;
  disableTlsAlpnChallenge?: boolean;
  alternativeHttpPort?: number;
  alternativeTlsPort?: number;
  externalAccount?: ACMEExternalAccountOptions;
  dns01Challenge?: ACMEDNS01ChallengeOptions;
  keyType?: string;
  profile?: string;
  apiToken?: string;
  originCaKey?: string;
  requestType?: string;
  requestedValidity?: number;
  endpoint?: string;
  httpClient?: string;
}

export interface ServerTUNHTTPProxyOptions {
  enabled: boolean;
  server?: string;
  serverPort?: number;
  bypassDomain?: string[];
  matchDomain?: string[];
}

export interface ServerTUNPlatformOptions {
  httpProxy?: ServerTUNHTTPProxyOptions;
}

export interface ServerTUNOptions {
  interfaceName: string;
  netns?: string;
  addresses: string[];
  mtu?: number;
  dnsMode?: string;
  dnsAddress?: string[];
  stack?: "system" | "gvisor" | "mixed";
  autoRoute?: boolean;
  iproute2TableIndex?: number;
  iproute2RuleIndex?: number;
  autoRedirect?: boolean;
  autoRedirectInputMark?: string;
  autoRedirectOutputMark?: string;
  autoRedirectResetMark?: string;
  autoRedirectNfqueue?: number;
  autoRedirectIproute2FallbackRuleIndex?: number;
  excludeMptcp?: boolean;
  loopbackAddress?: string[];
  strictRoute?: boolean;
  routeCidrs?: string[];
  routeAddressSet?: string[];
  excludeCidrs?: string[];
  routeExcludeAddressSet?: string[];
  includeInterface?: string[];
  excludeInterface?: string[];
  includeUid?: number[];
  includeUidRange?: string[];
  excludeUid?: number[];
  excludeUidRange?: string[];
  includeAndroidUser?: number[];
  includePackage?: string[];
  excludePackage?: string[];
  includeMacAddress?: string[];
  excludeMacAddress?: string[];
  udpTimeout?: string;
  udpMapping?: string;
  udpFiltering?: string;
  udpNatMax?: number;
  platform?: ServerTUNPlatformOptions;
}

export interface EndpointBoundRoute {
  id: string;
  name: string;
  enabled: boolean;
  hopCount: number;
  hopIndex: number;
  exitLabel: string;
}

export interface EndpointIngress {
  id: string;
  name?: string;
  host?: string;
  port?: number;
  tlsMode?: "inherit" | "edge";
  serverName?: string;
  transportHost?: string;
}

export interface ManagedEndpoint {
  boundRoute?: EndpointBoundRoute;
  boundRoutes?: EndpointBoundRoute[];
  disableDefaultIngress?: boolean;
  ingresses?: EndpointIngress[];
  masque?: { addresses: string[]; mtu?: number; path?: string };
  tun?: ServerTUNOptions;
  transparentProxy?: { network: "tcp" | "udp" | "tcp,udp" };
  portForward?: { host: string; port: number; network: "tcp" | "udp" | "tcp,udp" };
  cloudflared?: {
    controlDialer?: CloudflaredDialer;
    tunnelDialer?: CloudflaredDialer;
    token: string;
    protocol?: "auto" | "quic" | "http2";
    edgeIpVersion?: number;
    haConnections?: number;
    postQuantum?: boolean;
    datagramVersion?: "v2" | "v3";
    gracePeriodSeconds?: number;
    region?: string;
  };
  shadowTls?: {
    version: number;
    serverName?: string;
    password?: string;
    handshakeHost: string;
    handshakePort: number;
    wildcardSni?: "off" | "authed" | "all";
    handshakeTargets?: { serverName: string; host: string; port: number }[];
    strict?: boolean;
  };
  multiplex?: { padding?: boolean; brutal?: { upMbps: number; downMbps: number } };
  listenInterface?: string;
  ipv6Only?: boolean;
  tlsEchKeyPem?: string;
  tlsHandshakeTimeoutSeconds?: number;
  tlsClientAuth?: "require-and-verify" | "verify-if-given";
  tlsClientCaPem?: string;
  tlsClientPublicKeySha256?: string[];
  tlsKernelTx?: boolean;
  tlsKernelRx?: boolean;
  tlsCertificateProvider?: string;
  tlsCertificateProviderConfig?: TLSCertificateProviderConfig;
  tlsCurves?: string[];
  tlsCipherSuites?: string[];
  tlsSessionResumption?: boolean;
  tlsRejectUnknownSni?: boolean;
  tlsMinVersion?: string;
  tlsMaxVersion?: string;
  fallbackHost?: string;
  fallbackPort?: number;
  fallbackListenerId?: string;
  fallbackProxyVersion?: number;
  fallbacks?: { targetListenerId?: string; serverName?: string; alpn?: string; path?: string; port?: number; proxyVersion?: number; host?: string }[];
  anytlsPaddingScheme?: string[];
  hysteria2?: Hysteria2ListenerOptions;
  shadowsocks?: ShadowsocksListenerOptions;
  hysteria?: { idleTimeoutSeconds?: number; keepAlivePeriodSeconds?: number; streamReceiveWindow?: number; connectionReceiveWindow?: number; maxConcurrentStreams?: number; initialPacketSize?: number; disablePathMtuDiscovery?: boolean };
  tuic?: { authTimeout?: string; heartbeat?: string; zeroRttHandshake?: boolean; initialPacketSize?: number; disablePathMtuDiscovery?: boolean };
  udp?: { fragment?: boolean; timeoutSeconds?: number };
  acceptProxyProtocol?: boolean;
  sniff?: boolean;
  sniffProtocols?: string[];
  tcp?: { congestion?: string; maxSegmentSize?: number; windowClamp?: number; userTimeoutMillis?: number; fastOpen?: boolean; disableKeepAlive?: boolean; keepAliveIdleSeconds?: number; keepAliveIntervalSeconds?: number };
  realityServer?: NonNullable<ServerTLS["reality"]>;
  certificateId?: string;
  revisionToken?: string;
  authentication?: string;
  id: string;
  instanceId: string;
  name: string;
  connection: Connection;
}
export interface ManagedLink {
  id: string;
  from: string;
  to: string;
}
export interface ServerTLS {
  certificatePem?: string;
  privateKeyPem?: string;
  certificatePath?: string;
  keyPath?: string;
  reality?: {
    privateKey: string;
    maxTimeDifferenceMs?: number;
    handshakeServer: string;
    handshakePort: number;
    shortIds: string[];
    serverNames: string[];
  };
}
export interface ServerProgram {
  destinationPolicy?: { allowCidrs: string[] };
  xrayFreedom?: { redirectHost?: string; redirectPort?: number; proxyProtocol?: number; domainStrategy?: string };
  directOutbound?: { bindInterface?: string; routingMark?: number; sourceAddress?: string };
  principals?: {
    subjectId: string;
    accountId: string;
    routeId: string;
    credentialVersion: string;
    credential: { uuid?: string; flow?: string; password?: string; username?: string };
    action: { kind: string; ref?: string };
    policyRevision?: string;
    cycleId?: string;
  }[];
  instance: CoreInstance;
  listener: ManagedEndpoint;
  egress: Connection[];
  rules: Rule[];
  resources: RuleResource[];
  balancers?: ServerBalancer[];
  tls?: ServerTLS;
  defaultAction?: ActionRef;
  connectors?: { id: string; name?: string; connection: Connection; wireGuard?: WireGuardOptions; openVpn?: OpenVPNClientOptions; openVpnDns?: OpenVPNDNSOptions; openConnect?: OpenConnectOptions; tailscale?: TailscaleEndpointOptions; via?: string; tcp?: ManagedEndpoint["tcp"]; sourceAddress?: string; ipv4BindAddress?: string; ipv6BindAddress?: string; bindInterface?: string; connectTimeoutSeconds?: number; routingMark?: number; networkNamespace?: string; protectPath?: string; domainResolver?: { server: string; timeout?: string; strategy?: string; disableCache?: boolean; disableOptimisticCache?: boolean; rewriteTtl?: number; clientSubnet?: string }; udpFragment?: boolean; bindAddressNoPort?: boolean; reuseAddress?: boolean; tcpMultiPath?: boolean; tlsSessionResumption?: boolean; tlsCaPem?: string; tlsHandshakeTimeoutSeconds?: number; tlsMinVersion?: string; tlsMaxVersion?: string }[];
}
export interface ServerBalancer {
  id: string;
  name: string;
  kind: "url-test";
  strategy?: "leastPing" | "leastLoad";
  xrayLeastLoad?: XrayLeastLoadSettings;
  connectorIds: string[];
  sources?: { ownerId?: string; sourceId: string; snapshotId: string; connectorIds: string[]; filter?: EndpointFilter; followUpdates?: boolean }[];
  fallbackId?: string;
  probeUrl?: string;
  intervalSeconds?: number;
  toleranceMs?: number;
}
export interface XrayLeastLoadSettings {
  expected?: number;
  maxRttMs?: number;
  failureTolerance?: number;
  baselinesMs?: number[];
  costs?: { match: string; regexp?: boolean; value: number }[];
}
export interface ServerDeployment {
  revisionToken?: string;
  id: string;
  name: string;
  status: string;
  diagnostics: string[];
  updatedAt?: string;
  ir: {
    schemaVersion: string;
    id: string;
    topologyRevision: string;
    programs: ServerProgram[];
  };
}
type TrafficCounters = Record<string, { uploadBytes: string; downloadBytes: string }>;
type TrafficUserLabels = Record<string, { accountName?: string; listenerId?: string; listenerName?: string }>;
type TrafficOutboundLabels = Record<string, { kind: string; name?: string; listenerName?: string }>;

export interface AgentState {
  instanceId: string;
  materializedListeners?: CompiledListenerDebugView[];
  materializedOutbounds?: MaterializedOutboundView[];
  coreTrafficListenerLabels?: Record<string, string>;
  xrayTrafficLabels?: TrafficUserLabels;
  singBoxUserTrafficLabels?: TrafficUserLabels;
  singBoxListenerTrafficLabels?: Record<string, string>;
  xrayOutboundLabels?: TrafficOutboundLabels;
  singBoxOutboundTrafficLabels?: TrafficOutboundLabels;
  balancerLabels?: Record<string, string>;
  balancerTargetLabels?: Record<string, string>;
  serviceIntent?: {
    id: string;
    running: boolean;
    status: string;
    automaticAttempts: number;
    nextAttemptAt?: string;
    leaseExpiresAt: string;
  };
  phase: string;
  desired?: {
    generation: string;
    revisionId: string;
    operationId: string;
    digest: string;
  };
  state?: {
    coreTraffic?: { observedAt: string; uploadBytes: string; downloadBytes: string; activeConnections: number; connectionsByListener?: Record<string, number>; activeTrafficByListener?: Record<string, { uploadBytes: string; downloadBytes: string }>; sourceAddressesByListener?: Record<string, string[]> };
    xrayTraffic?: {
      observedAt: string;
      totals: TrafficCounters;
      outbounds?: TrafficCounters;
      onlineUsers?: Record<string, { ip: string; lastSeen: string }[]>;
      onlineObservedAt?: string;
    };
    singBoxUserTraffic?: {
      observedAt: string;
      users?: TrafficCounters;
      listeners?: TrafficCounters;
      outbounds?: TrafficCounters;
    };
    xrayBalancers?: {
      observedAt: string;
      balancers: Record<string, { override?: string; selected?: string[] }>;
    };
    singBoxBalancers?: {
      observedAt: string;
      balancers: Record<string, string>;
    };
    installation?: {releaseId:string;adapterId:string;version:string;platform:string;executableSHA256:string};
    phase: string;
    code?: string;
    nativeChecked: boolean;
    errorDetail?: string;
    recoveryRequired: boolean;
    accessDecision?: string;
    observed?: {
      known: boolean;
      observedAt: string;
      generation: string;
      evidence: string;
    };
  };
}
export interface Infrastructure {
  hosts: HostRecord[];
  instances: CoreInstance[];
  endpoints: ManagedEndpoint[];
  links: ManagedLink[];
  deployments: ServerDeployment[];
}
export interface PlatformEntry {
  staticPrincipal?: boolean;
  id: string;
  name: string;
  routeId: string;
  credentialVersion: string;
  status:
    | "effective"
    | "pending-deployment"
    | "configured-unverified"
    | "revoked"
    | (string & {});
}

export interface RoutePathSummary {
  hops: {
    kind?: "managed" | "connector";
    endpointId?: string;
    connectorId?: string;
    programEndpointId?: string;
    name?: string;
    metadataState: "snapshot" | "unavailable";
  }[];
}

export interface PublishedRouteHop {
  kind: "managed" | "connector";
  endpointId?: string;
  connectorId?: string;
}

export interface PublishedRoute {
  revisionToken?: string;
  id: string;
  name: string;
  deploymentId: string;
  endpointIds: string[];
  hops?: PublishedRouteHop[];
  publicHost: string;
  publicPort: number;
  status: string;
  diagnostics: string[];
  fingerprint?: string;
  pendingChanges?: boolean;
  savedPath?: RoutePathSummary;
  effective?: {
    publicHost: string;
    publicPort: number;
    endpointIds: string[];
    hops?: PublishedRouteHop[];
    fingerprint: string;
    path?: RoutePathSummary;
  } | null;
  path?: {
    id: string;
    entry: string;
    exit: string;
    links: string[];
  };
}

export type TemplateRoutingReviewSide =
  | { state: "available"; intent: FrozenRoutingIntent }
  | { state: "unavailable"; reason: "render-failed" | "size-limit" };
export interface TemplateRoutingReview {
  version: 1;
  scope: "profile-routing";
  current: TemplateRoutingReviewSide;
  candidate: TemplateRoutingReviewSide;
}

export interface ForwardingPathPrincipalSummary {
  subjectId: string;
  accountId: string;
  routeId: string;
  credentialVersion: string;
  action?: ActionRef;
}

export interface ForwardingPathHopView {
  kind: "managed" | "connector";
  endpointId?: string;
  ingressId?: string;
  ingressName?: string;
  dialHost?: string;
  dialPort?: number;
  connectorId?: string;
  serverId?: string;
  serverName?: string;
  serverAddress?: string;
  instanceId?: string;
  instanceName?: string;
  adapterId?: string;
  endpointName?: string;
  protocol?: string;
  listenHost?: string;
  port?: number;
  authentication?: string;
  defaultAction?: ActionRef;
  rules?: Rule[];
  resources?: RuleResource[];
  connectors?: ServerProgram["connectors"];
  balancers?: ServerBalancer[];
  destinationPolicy?: ServerProgram["destinationPolicy"];
  xrayFreedom?: ServerProgram["xrayFreedom"];
  hasTls?: boolean;
  ruleCount: number;
  connectorCount: number;
  principalCount: number;
  principals?: ForwardingPathPrincipalSummary[];
}

export interface ForwardingPathRecord {
  revisionToken?: string;
  id: string;
  name: string;
  enabled: boolean;
  publicHost?: string;
  publicPort?: number;
  hops: ForwardingPathHopView[];
  instanceIds: string[];
  status: "disabled" | "draft" | "pending" | "queued" | "effective";
  pendingChanges: boolean;
  principalCount: number;
  pathRevision?: string;
  diagnostics: string[];
  updatedAt?: string;
}

export interface CompiledPathChange {
  pathId: string;
  name: string;
  change: "added" | "modified" | "unchanged" | "removed";
  listenerIds?: string[];
  revision?: string;
  appliedRevision?: string;
  principalCount: number;
}

export interface InstanceDeploymentSummary {
  instanceId: string;
  instanceName: string;
  hostId: string;
  hostName: string;
  hostAddress: string;
  adapterId: string;
  version: string;
  deploymentId: string;
  status: "unconfigured" | "error" | "pending" | "queued" | "up-to-date" | "apply_failed";
  enrolled: boolean;
  observedPhase?: string;
  observedCode?: string;
  errorDetail?: string;
  observedGeneration?: string;
  desiredGeneration?: string;
  observedAt?: string;
  paths: CompiledPathChange[];
  listenerCount: number;
  pendingPathCount: number;
  diffCount: number;
  diagnostics: string[];
  fingerprint?: string;
}

export interface CompiledListenerDebugView {
  listenerId: string;
  listenerName: string;
  pathId: string;
  pathName: string;
  protocol: string;
  listenHost: string;
  port: number;
  principalCount: number;
  ruleCount: number;
  connectorCount: number;
  defaultActionKind?: string;
  defaultActionRef?: string;
  defaultActionLabel?: string;
}

export interface MaterializedOutboundView {
  id: string;
  name: string;
  kind: "transit" | "external" | "direct";
  protocol: string;
  address: string;
  sourcePathId?: string;
  sourcePathName?: string;
  listenerName?: string;
  via?: string;
}

export interface InstanceDeploymentPreview extends InstanceDeploymentSummary {
  artifacts: Artifact[];
  diff: { path: string; before?: string; after?: string }[];
  listeners: CompiledListenerDebugView[];
  outbounds?: MaterializedOutboundView[];
  cohostedUnchangedPaths: CompiledPathChange[];
  pathRevisions: Record<string, string>;
  irSummary?: unknown;
}
