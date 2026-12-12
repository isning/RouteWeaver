import { useState, type FormEvent, type ReactNode } from "react";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import type { Connection, OpenVPNClientOptions, OpenVPNDNSOptions } from "./types";

const list = (value: string) => value.split(/[\s,]+/).filter(Boolean);

export function OpenVPNConnectorFields({
  initialConnection, initialOptions, initialDNS, formId, onChange, onSubmit, children,
}: {
  initialConnection: Connection;
  initialOptions: OpenVPNClientOptions;
  initialDNS?: OpenVPNDNSOptions;
  formId: string;
  onChange: () => void;
  onSubmit: (connection: Connection, options: OpenVPNClientOptions, dns?: OpenVPNDNSOptions) => void;
  children?: ReactNode;
}) {
  const [host, setHost] = useState(initialConnection.host || "");
  const [port, setPort] = useState(String(initialConnection.port || 1194));
  const [username, setUsername] = useState(initialConnection.username || "");
  const [password, setPassword] = useState(initialConnection.password || "");
  const [mode, setMode] = useState(initialOptions.mode || "tls");
  const [network, setNetwork] = useState(initialOptions.network || "udp");
  const [tlsName, setTlsName] = useState(initialOptions.tls?.serverName || "");
  const [peerFingerprint, setPeerFingerprint] = useState((initialOptions.tls?.peerFingerprint || []).join(", "));
  const [caCertificate, setCaCertificate] = useState((initialOptions.tls?.certificate || []).join("\n"));
  const [staticKey, setStaticKey] = useState((initialOptions.staticKey || []).join("\n"));
  const [keyDirection, setKeyDirection] = useState(initialOptions.keyDirection || "client");
  const [address, setAddress] = useState((initialOptions.address || []).join(", "));
  const [topology, setTopology] = useState(initialOptions.topology || "subnet");
  const [remoteServers, setRemoteServers] = useState((initialOptions.servers || []).map(server => `${server.server} ${server.serverPort || ""} ${server.network || ""}`.trim()).join("\n"));
  const [cipher, setCipher] = useState(initialOptions.cipher || "");
  const [dataCiphers, setDataCiphers] = useState((initialOptions.dataCiphers || []).join(", "));
  const [auth, setAuth] = useState(initialOptions.auth || "");
  const [routeNoPull, setRouteNoPull] = useState(!!initialOptions.routeNoPull);
  const [dnsEnabled, setDnsEnabled] = useState(!!initialDNS?.enabled);
  const [dnsDefault, setDnsDefault] = useState(!!initialDNS?.useAsDefault);
  const [acceptDefaultResolvers, setAcceptDefaultResolvers] = useState(initialDNS?.acceptDefaultResolvers ?? true);
  const [acceptSearchDomain, setAcceptSearchDomain] = useState(initialDNS?.acceptSearchDomain ?? true);
  const [error, setError] = useState("");
  const [advanced, setAdvanced] = useState<OpenVPNClientOptions>(() => structuredClone(initialOptions));
  const patchOption = <K extends keyof OpenVPNClientOptions,>(key: K, value: OpenVPNClientOptions[K]) =>
    setAdvanced(current => ({ ...current, [key]: value }));
  const patchTLS = (key: keyof NonNullable<OpenVPNClientOptions["tls"]>, value: unknown) =>
    setAdvanced(current => ({ ...current, tls: { ...current.tls, [key]: value } }));
  const patchWrap = (key: "type" | "key" | "keyPath" | "direction", value: unknown) =>
    setAdvanced(current => ({ ...current, tls: { ...current.tls, controlWrap: { ...current.tls?.controlWrap, [key]: value } } }));
  const patchResolver = (key: "server" | "timeout" | "strategy" | "disableCache" | "disableOptimisticCache" | "rewriteTtl" | "clientSubnet", value: unknown) =>
    setAdvanced(current => ({ ...current, domainResolver: { server: current.domainResolver?.server || "rw-system-dns", ...current.domainResolver, [key]: value } }));
  const numberField = (value: number | undefined) => value == null ? "" : String(value);
  const parseNumber = (value: string) => value === "" ? undefined : Number(value);
  return <form id={formId} className="space-y-4" onChange={onChange} onSubmit={(event: FormEvent) => {
    event.preventDefault();
    if (mode === "tls" && !peerFingerprint.trim() && !caCertificate.trim()) { setError("请填写 CA 证书或对端证书指纹"); return; }
    if (mode === "static_key" && !staticKey.trim()) { setError("静态密钥模式需要填写密钥"); return; }
    if ((username && !password) || (!username && password)) { setError("用户名和密码需要同时填写"); return; }
    if (dnsEnabled && dnsDefault && !acceptDefaultResolvers) { setError("设为默认 DNS 时，需要接受服务端推送的 DNS 服务器。"); return; }
    const remoteEntries = remoteServers.split(/\r?\n/).filter(line => line.trim()).map(line => line.trim().split(/\s+/));
    if (remoteEntries.some(([server, portValue, serverNetwork]) => !server || !/^\d+$/.test(portValue || "") || Number(portValue) < 1 || Number(portValue) > 65535 || (serverNetwork && !["udp", "udp4", "udp6", "tcp", "tcp4", "tcp6"].includes(serverNetwork)))) {
      setError("备用服务器请按“地址 端口 [网络类型]”填写，每行一项。"); return;
    }
    setError("");
    onSubmit({ protocol: "openvpn", host: host.trim(), port: Number(port), username: username || undefined, password: password || undefined }, {
      ...advanced,
      mode, network, topology, address: list(address), routeNoPull: routeNoPull || undefined,
      servers: remoteEntries.length ? remoteEntries.map(([server, serverPort, serverNetwork]) => {
        return { server, serverPort: Number(serverPort), network: serverNetwork || undefined };
      }) : undefined,
      cipher: cipher.trim() || undefined, dataCiphers: list(dataCiphers), auth: auth.trim() || undefined,
      keyDirection: mode === "static_key" ? keyDirection : undefined,
      staticKey: mode === "static_key" ? [staticKey.trim()] : undefined,
      tls: mode === "tls" ? { ...advanced.tls, serverName: tlsName.trim() || undefined, certificate: caCertificate.trim() ? caCertificate.trim().split(/\r?\n/) : undefined, peerFingerprint: list(peerFingerprint), controlWrap: advanced.tls?.controlWrap } : undefined,
    }, dnsEnabled ? { enabled: true, useAsDefault: dnsDefault || undefined, acceptDefaultResolvers, acceptSearchDomain } : undefined);
  }}>
    {children}
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    <div className="grid gap-3 sm:grid-cols-2">
      <label className="grid gap-2 text-sm">服务器地址<Input value={host} required autoComplete="url" onChange={event => setHost(event.target.value)} /></label>
      <label className="grid gap-2 text-sm">端口<Input value={port} required type="number" min={1} max={65535} onChange={event => setPort(event.target.value)} /></label>
    </div>
    <div className="grid gap-3 sm:grid-cols-2">
      <label className="grid gap-2 text-sm">连接名称<Input value={advanced.name || ""} onChange={event => patchOption("name", event.target.value || undefined)} /></label>
      <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.system} onCheckedChange={value => patchOption("system", value)} />使用系统网络栈</label>
    </div>
    <div className="grid gap-3 sm:grid-cols-2">
      <label className="grid gap-2 text-sm">用户名<Input value={username} autoComplete="username" onChange={event => setUsername(event.target.value)} /></label>
      <label className="grid gap-2 text-sm">密码<Input value={password} type="password" autoComplete="new-password" onChange={event => setPassword(event.target.value)} /></label>
    </div>
    <div className="grid gap-3 sm:grid-cols-2">
      <label className="grid gap-2 text-sm">安全模式<ChoiceSelect value={mode} options={[{ value: "tls", label: "TLS" }, { value: "static_key", label: "静态密钥" }]} onValueChange={value => { if (value === "tls" || value === "static_key") { setMode(value); onChange(); } }} /></label>
      <label className="grid gap-2 text-sm">网络<ChoiceSelect value={network} options={["udp", "udp4", "udp6", "tcp", "tcp4", "tcp6"].map(value => ({ value, label: value.toUpperCase() }))} onValueChange={value => { if (value) { setNetwork(value as typeof network); onChange(); } }} /></label>
    </div>
    {mode === "tls" && <div className="rounded-lg border bg-muted/20 p-4">
      <FieldSet className="min-w-0 gap-3">
        <FieldLegend variant="label" className="mb-0 font-medium">TLS 验证</FieldLegend>
        <label className="grid gap-2 text-sm">服务器名称<Input value={tlsName} placeholder={host || "vpn.example"} onChange={event => setTlsName(event.target.value)} /></label>
        <label className="grid gap-2 text-sm">证书指纹<Input value={peerFingerprint} placeholder="SHA-256 指纹" onChange={event => setPeerFingerprint(event.target.value)} /></label>
        <label className="grid gap-2 text-sm">CA 证书<Textarea value={caCertificate} rows={5} spellCheck={false} onChange={event => setCaCertificate(event.target.value)} /></label>
      </FieldSet>
    </div>}
    {mode === "static_key" && <div className="rounded-lg border bg-muted/20 p-4">
      <FieldSet className="min-w-0 gap-3">
        <FieldLegend variant="label" className="mb-0 font-medium">静态密钥</FieldLegend>
        <label className="grid gap-2 text-sm">密钥内容<Textarea value={staticKey} rows={6} spellCheck={false} required onChange={event => setStaticKey(event.target.value)} /></label>
        <label className="grid gap-2 text-sm">密钥方向<ChoiceSelect value={keyDirection} options={[{ value: "client", label: "客户端" }, { value: "server", label: "服务端" }]} onValueChange={value => { if (value === "client" || value === "server") { setKeyDirection(value); onChange(); } }} /></label>
      </FieldSet>
    </div>}
    <div className="rounded-lg border bg-muted/20 p-4">
      <FieldSet className="min-w-0 gap-3">
        <FieldLegend variant="label" className="mb-0 font-medium">隧道与路由</FieldLegend>
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="grid gap-2 text-sm">隧道地址<Input value={address} placeholder="10.8.0.2/24" onChange={event => setAddress(event.target.value)} /></label>
          <label className="grid gap-2 text-sm">拓扑<ChoiceSelect value={topology} options={["subnet", "net30", "p2p"].map(value => ({ value, label: value }))} onValueChange={value => { if (value === "subnet" || value === "net30" || value === "p2p") { setTopology(value); onChange(); } }} /></label>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="grid gap-2 text-sm">对端 IPv4 地址<Input value={advanced.peerAddress || ""} onChange={event => patchOption("peerAddress", event.target.value || undefined)} /></label>
          <label className="grid gap-2 text-sm">对端 IPv6 地址<Input value={advanced.peerAddressIpv6 || ""} onChange={event => patchOption("peerAddressIpv6", event.target.value || undefined)} /></label>
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="grid gap-2 text-sm">数据加密算法<Input value={dataCiphers} placeholder="AES-256-GCM, CHACHA20-POLY1305" onChange={event => setDataCiphers(event.target.value)} /></label>
          <label className="grid gap-2 text-sm">兼容加密算法<Input value={cipher} onChange={event => setCipher(event.target.value)} /></label>
        </div>
        <label className="grid gap-2 text-sm">数据加密回退算法<Input value={advanced.dataCiphersFallback || ""} onChange={event => patchOption("dataCiphersFallback", event.target.value || undefined)} /></label>
        <label className="grid gap-2 text-sm">数据认证算法<Input value={auth} onChange={event => setAuth(event.target.value)} /></label>
        <label className="flex items-center gap-3 text-sm"><Switch checked={routeNoPull} onCheckedChange={checked => { setRouteNoPull(checked); onChange(); }} />忽略服务端推送的路由</label>
      </FieldSet>
    </div>
    <Accordion type="single" collapsible className="rounded-lg border px-4">
      <AccordionItem value="openvpn-network" className="border-b-0">
        <AccordionTrigger>高级网络选项</AccordionTrigger>
        <AccordionContent className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">网络策略<ChoiceSelect value={advanced.networkStrategy || ""} clearable placeholder="核心默认" options={["default", "fallback", "hybrid"].map(value => ({ value, label: value }))} onValueChange={value => patchOption("networkStrategy", value as OpenVPNClientOptions["networkStrategy"])} /></label>
            <label className="grid gap-2 text-sm">回退延迟<Input value={advanced.fallbackDelay || ""} placeholder="300ms" onChange={event => patchOption("fallbackDelay", event.target.value || undefined)} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">网络类型<Input value={(advanced.networkType || []).join(", ")} placeholder="wifi, cellular" onChange={event => patchOption("networkType", list(event.target.value))} /></label>
            <label className="grid gap-2 text-sm">回退网络类型<Input value={(advanced.fallbackNetworkType || []).join(", ")} onChange={event => patchOption("fallbackNetworkType", list(event.target.value))} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">路由标记<Input value={advanced.routingMark || ""} inputMode="numeric" onChange={event => patchOption("routingMark", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">网络命名空间<Input value={advanced.netns || ""} onChange={event => patchOption("netns", event.target.value || undefined)} /></label>
          </div>
          <label className="grid gap-2 text-sm">Protect 路径<Input value={advanced.protectPath || ""} onChange={event => patchOption("protectPath", event.target.value || undefined)} /></label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.remoteRandom} onCheckedChange={value => patchOption("remoteRandom", value)} />随机选择备用服务器</label>
          <label className="grid gap-2 text-sm">备用服务器<Textarea rows={3} value={remoteServers} placeholder="每行：地址 端口 [udp/tcp 等网络类型]" onChange={event => setRemoteServers(event.target.value)} /></label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">域名解析器标签<Input value={advanced.domainResolver?.server || ""} placeholder="rw-system-dns" onChange={event => setAdvanced(current => ({ ...current, domainResolver: event.target.value ? { ...current.domainResolver, server: event.target.value } : undefined }))} /></label>
            <label className="grid gap-2 text-sm">解析策略<ChoiceSelect value={advanced.domainResolver?.strategy || ""} clearable placeholder="核心默认" options={["prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only"].map(value => ({ value, label: value }))} onValueChange={value => setAdvanced(current => ({ ...current, domainResolver: value ? { ...current.domainResolver, server: current.domainResolver?.server || "rw-system-dns", strategy: value } : current.domainResolver ? { ...current.domainResolver, strategy: undefined } : undefined }))} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">解析超时<Input value={advanced.domainResolver?.timeout || ""} placeholder="1s" onChange={event => patchResolver("timeout", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">改写 TTL（秒）<Input type="number" min={0} value={numberField(advanced.domainResolver?.rewriteTtl)} onChange={event => patchResolver("rewriteTtl", parseNumber(event.target.value))} /></label>
          </div>
          <label className="grid gap-2 text-sm">客户端子网<Input value={advanced.domainResolver?.clientSubnet || ""} placeholder="192.0.2.0/24" onChange={event => patchResolver("clientSubnet", event.target.value || undefined)} /></label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.domainResolver?.disableCache} onCheckedChange={value => patchResolver("disableCache", value)} />禁用解析缓存</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.domainResolver?.disableOptimisticCache} onCheckedChange={value => patchResolver("disableOptimisticCache", value)} />关闭过期记录预先应答</label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">UDP 映射<Input value={advanced.udpMapping || ""} placeholder="endpoint_independent" onChange={event => patchOption("udpMapping", event.target.value as OpenVPNClientOptions["udpMapping"] || undefined)} /></label>
            <label className="grid gap-2 text-sm">UDP 过滤<Input value={advanced.udpFiltering || ""} placeholder="endpoint_independent" onChange={event => patchOption("udpFiltering", event.target.value as OpenVPNClientOptions["udpFiltering"] || undefined)} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">最大 NAT 映射数<Input type="number" min={0} value={numberField(advanced.udpNatMax)} onChange={event => patchOption("udpNatMax", parseNumber(event.target.value))} /></label>
            <label className="grid gap-2 text-sm">MTU<Input type="number" min={0} value={numberField(advanced.mtu)} onChange={event => patchOption("mtu", parseNumber(event.target.value))} /></label>
          </div>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.bindAddressNoPort} onCheckedChange={value => patchOption("bindAddressNoPort", value)} />绑定地址时不指定端口</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.reuseAddr} onCheckedChange={value => patchOption("reuseAddr", value)} />复用本地地址</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.tcpMultiPath} onCheckedChange={value => patchOption("tcpMultiPath", value)} />启用 TCP 多路径</label>
        </AccordionContent>
      </AccordionItem>
      {mode === "tls" && <AccordionItem value="openvpn-tls">
        <AccordionTrigger>TLS 与控制通道</AccordionTrigger>
        <AccordionContent className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">服务器名称匹配方式<ChoiceSelect value={advanced.tls?.serverNameType || ""} clearable placeholder="name" options={["subject", "name", "name-prefix"].map(value => ({ value, label: value }))} onValueChange={value => patchTLS("serverNameType", value || undefined)} /></label>
            <label className="grid gap-2 text-sm">证书配置<ChoiceSelect value={advanced.tls?.certificateProfile || ""} clearable placeholder="核心默认" options={["legacy", "preferred", "insecure", "suiteb"].map(value => ({ value, label: value }))} onValueChange={value => patchTLS("certificateProfile", value || undefined)} /></label>
          </div>
          <label className="grid gap-2 text-sm">客户端证书路径<Input value={advanced.tls?.clientCertificatePath || ""} onChange={event => patchTLS("clientCertificatePath", event.target.value || undefined)} /></label>
          <label className="grid gap-2 text-sm">CA 证书文件路径<Input value={advanced.tls?.certificatePath || ""} onChange={event => patchTLS("certificatePath", event.target.value || undefined)} /></label>
          <label className="grid gap-2 text-sm">客户端证书 PEM<Textarea value={(advanced.tls?.clientCertificate || []).join("\n")} rows={4} spellCheck={false} onChange={event => patchTLS("clientCertificate", event.target.value ? event.target.value.split(/\r?\n/) : undefined)} /></label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">客户端私钥路径<Input value={advanced.tls?.clientKeyPath || ""} onChange={event => patchTLS("clientKeyPath", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">证书吊销列表路径<Input value={advanced.tls?.crlPath || ""} onChange={event => patchTLS("crlPath", event.target.value || undefined)} /></label>
          </div>
          <label className="grid gap-2 text-sm">客户端私钥 PEM<Textarea value={(advanced.tls?.clientKey || []).join("\n")} rows={4} spellCheck={false} onChange={event => patchTLS("clientKey", event.target.value ? event.target.value.split(/\r?\n/) : undefined)} /></label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">最低 TLS 版本<ChoiceSelect value={advanced.tls?.versionMin || ""} clearable placeholder="核心默认" options={["1.0", "1.1", "1.2", "1.3"].map(value => ({ value, label: value }))} onValueChange={value => patchTLS("versionMin", value || undefined)} /></label>
            <label className="grid gap-2 text-sm">最高 TLS 版本<ChoiceSelect value={advanced.tls?.versionMax || ""} clearable placeholder="核心默认" options={["1.0", "1.1", "1.2", "1.3"].map(value => ({ value, label: value }))} onValueChange={value => patchTLS("versionMax", value || undefined)} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">远端证书 KU<Input value={(advanced.tls?.remoteCertificateKu || []).join(", ")} onChange={event => patchTLS("remoteCertificateKu", list(event.target.value))} /></label>
            <label className="grid gap-2 text-sm">远端证书 EKU<Input value={advanced.tls?.remoteCertificateEku || ""} onChange={event => patchTLS("remoteCertificateEku", event.target.value || undefined)} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">远端证书用途<ChoiceSelect value={advanced.tls?.remoteCertificateTls || ""} clearable placeholder="核心默认" options={["server", "client", "none"].map(value => ({ value, label: value }))} onValueChange={value => patchTLS("remoteCertificateTls", value || undefined)} /></label>
            <label className="grid gap-2 text-sm">Netscape 证书类型<ChoiceSelect value={advanced.tls?.nsCertificateType || ""} clearable placeholder="核心默认" options={["server", "client"].map(value => ({ value, label: value }))} onValueChange={value => patchTLS("nsCertificateType", value || undefined)} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">TLS 密码套件<Input value={advanced.tls?.cipher || ""} onChange={event => patchTLS("cipher", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">TLS Groups<Input value={advanced.tls?.groups || ""} onChange={event => patchTLS("groups", event.target.value || undefined)} /></label>
          </div>
          <label className="grid gap-2 text-sm">控制信道保护<ChoiceSelect value={advanced.tls?.controlWrap?.type || ""} clearable placeholder="不使用" options={["tls_auth", "tls_crypt", "tls_crypt_v2"].map(value => ({ value, label: value }))} onValueChange={value => patchWrap("type", value || undefined)} /></label>
          <label className="grid gap-2 text-sm">控制信道密钥路径<Input value={advanced.tls?.controlWrap?.keyPath || ""} onChange={event => patchWrap("keyPath", event.target.value || undefined)} /></label>
          <label className="grid gap-2 text-sm">控制信道密钥<Textarea value={(advanced.tls?.controlWrap?.key || []).join("\n")} rows={4} spellCheck={false} onChange={event => patchWrap("key", event.target.value ? event.target.value.split(/\r?\n/) : undefined)} /></label>
          <label className="grid gap-2 text-sm">控制信道密钥方向<ChoiceSelect value={advanced.tls?.controlWrap?.direction || ""} clearable placeholder="核心默认" options={["client", "server"].map(value => ({ value, label: value }))} onValueChange={value => patchWrap("direction", value || undefined)} /></label>
        </AccordionContent>
      </AccordionItem>}
      <AccordionItem value="openvpn-session" className="border-b-0">
        <AccordionTrigger>会话、认证与路由策略</AccordionTrigger>
        <AccordionContent className="space-y-4">
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">认证重试<ChoiceSelect value={advanced.authRetry || ""} clearable placeholder="核心默认" options={["none", "nointeract", "interact"].map(value => ({ value, label: value }))} onValueChange={value => patchOption("authRetry", value as OpenVPNClientOptions["authRetry"] || undefined)} /></label>
            <label className="grid gap-2 text-sm">静态挑战<Input value={advanced.staticChallenge || ""} onChange={event => patchOption("staticChallenge", event.target.value || undefined)} /></label>
          </div>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.staticChallengeEcho} onCheckedChange={value => patchOption("staticChallengeEcho", value)} />回显静态挑战</label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">压缩模式<ChoiceSelect value={advanced.compression || ""} clearable placeholder="不压缩" options={["none", "no", "lz4", "lz4-v2", "stub", "stub-v2", "disabled", "off"].map(value => ({ value, label: value }))} onValueChange={value => patchOption("compression", value || undefined)} /></label>
            <label className="grid gap-2 text-sm">LZO 压缩<ChoiceSelect value={advanced.compressionLzo || ""} clearable placeholder="不使用" options={["none", "no", "yes", "adaptive", "asym", "disabled", "off"].map(value => ({ value, label: value }))} onValueChange={value => patchOption("compressionLzo", value || undefined)} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">允许服务端压缩<ChoiceSelect value={advanced.allowCompression || ""} clearable placeholder="不允许" options={["no", "asym", "yes"].map(value => ({ value, label: value }))} onValueChange={value => patchOption("allowCompression", value || undefined)} /></label>
            <label className="grid gap-2 text-sm">MSS Fix<Input type="number" min={0} value={numberField(advanced.mssFix)} onChange={event => patchOption("mssFix", parseNumber(event.target.value))} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">分片大小<Input type="number" min={0} value={numberField(advanced.fragment)} onChange={event => patchOption("fragment", parseNumber(event.target.value))} /></label>
            <label className="grid gap-2 text-sm">重放窗口<Input type="number" min={0} value={numberField(advanced.replayWindow)} onChange={event => patchOption("replayWindow", parseNumber(event.target.value))} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">重放窗口时间<Input value={advanced.replayWindowTime || ""} placeholder="15s" onChange={event => patchOption("replayWindowTime", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">MSS Fix 模式<Input value={advanced.mssFixMode || ""} onChange={event => patchOption("mssFixMode", event.target.value || undefined)} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">Ping 间隔<Input value={advanced.pingInterval || ""} placeholder="30s" onChange={event => patchOption("pingInterval", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">Ping 重连超时<Input value={advanced.pingRestart || ""} placeholder="120s" onChange={event => patchOption("pingRestart", event.target.value || undefined)} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">TLS 重协商间隔<Input value={advanced.renegotiateInterval || ""} placeholder="1h" onChange={event => patchOption("renegotiateInterval", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">TLS 超时<Input value={advanced.tlsTimeout || ""} onChange={event => patchOption("tlsTimeout", event.target.value || undefined)} /></label>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">握手窗口<Input value={advanced.handshakeWindow || ""} placeholder="1m" onChange={event => patchOption("handshakeWindow", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">UDP 超时<Input value={advanced.udpTimeout || ""} onChange={event => patchOption("udpTimeout", event.target.value || undefined)} /></label>
          </div>
          <label className="grid gap-2 text-sm">显式退出通知<Input type="number" min={0} value={numberField(advanced.explicitExitNotify)} onChange={event => patchOption("explicitExitNotify", parseNumber(event.target.value))} /><span className="text-xs font-normal text-muted-foreground">UDP 断开时向服务端发送通知的次数，填 0 关闭</span></label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">重协商字节数<Input type="number" min={0} value={numberField(advanced.renegotiateBytes)} onChange={event => patchOption("renegotiateBytes", parseNumber(event.target.value))} /></label>
            <label className="grid gap-2 text-sm">重协商包数<Input type="number" min={0} value={numberField(advanced.renegotiatePackets)} onChange={event => patchOption("renegotiatePackets", parseNumber(event.target.value))} /></label>
          </div>
          <label className="grid gap-2 text-sm">静态密钥路径<Input value={advanced.staticKeyPath || ""} onChange={event => patchOption("staticKeyPath", event.target.value || undefined)} /></label>
          <label className="grid gap-2 text-sm">拉取过滤规则<Textarea rows={4} value={(advanced.pullFilters || []).map(filter => `${filter.action}:${filter.text}`).join("\n")} onChange={event => patchOption("pullFilters", event.target.value.split(/\r?\n/).filter(Boolean).map(line => { const splitAt = line.indexOf(":"); return { action: (splitAt < 0 ? "accept" : line.slice(0, splitAt)) as "accept" | "ignore" | "reject", text: splitAt < 0 ? line : line.slice(splitAt + 1) }; }))} /><span className="text-xs font-normal text-muted-foreground">每行一条，格式为 accept:前缀、ignore:前缀 或 reject:前缀</span></label>
          <label className="grid gap-2 text-sm">附加路由（CIDR，每行一条）<Textarea rows={3} value={(advanced.routes || []).join("\n")} onChange={event => patchOption("routes", event.target.value.split(/\r?\n/).filter(Boolean))} /></label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">路由网关<Input value={advanced.routeGateway || ""} onChange={event => patchOption("routeGateway", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">路由 metric<Input type="number" value={numberField(advanced.routeMetric)} onChange={event => patchOption("routeMetric", parseNumber(event.target.value))} /></label>
          </div>
          <label className="grid gap-2 text-sm">重定向网关标志<Input value={(advanced.redirectGatewayFlags || []).join(", ")} onChange={event => patchOption("redirectGatewayFlags", list(event.target.value))} /></label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.redirectGateway} onCheckedChange={value => patchOption("redirectGateway", value)} />重定向全部流量</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.redirectPrivate} onCheckedChange={value => patchOption("redirectPrivate", value)} />应用私有网络重定向</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.blockIpv6} onCheckedChange={value => patchOption("blockIpv6", value)} />阻止 IPv6 流量</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.mssFixDisabled} onCheckedChange={value => patchOption("mssFixDisabled", value)} />关闭 MSS Fix</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.renegotiateDisabled} onCheckedChange={value => patchOption("renegotiateDisabled", value)} />关闭 TLS 重协商</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!advanced.pingRestartDisabled} onCheckedChange={value => patchOption("pingRestartDisabled", value)} />关闭 Ping 重连</label>
        </AccordionContent>
      </AccordionItem>
    </Accordion>
    <div className="rounded-lg border bg-muted/20 p-4">
      <FieldSet className="min-w-0 gap-3">
        <FieldLegend variant="label" className="mb-0 font-medium">推送 DNS</FieldLegend>
        <label className="flex items-center gap-3 text-sm"><Switch checked={dnsEnabled} onCheckedChange={checked => { setDnsEnabled(checked); onChange(); }} />接收 VPN 推送的 DNS</label>
        {dnsEnabled && <>
          <label className="flex items-center gap-3 text-sm"><Switch checked={dnsDefault} onCheckedChange={checked => { setDnsDefault(checked); onChange(); }} />作为核心默认 DNS</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={acceptDefaultResolvers} onCheckedChange={checked => { setAcceptDefaultResolvers(checked); onChange(); }} />接受服务端推送的 DNS 服务器</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={acceptSearchDomain} onCheckedChange={checked => { setAcceptSearchDomain(checked); onChange(); }} />接受服务端推送的搜索域</label>
          {dnsDefault && !acceptDefaultResolvers && <p role="alert" className="text-sm text-destructive">设为默认 DNS 时，需要接受服务端推送的 DNS 服务器。</p>}
        </>}
      </FieldSet>
    </div>
  </form>;
}
