import { useState, type FormEvent } from "react";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Checkbox } from "@/components/ui/checkbox";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { ActionButton } from "@/ui-patterns/actions";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import { ConnectorDialOptionsFields, type ConnectorDialOptions } from "./ConnectorDialOptionsFields";
import type { Connection, OpenConnectOptions } from "./types";

export function OpenConnectConnectorFields({ initial, initialDial, connection, formId, onChange, onSubmit }: {
  initial: OpenConnectOptions; initialDial: ConnectorDialOptions; connection: Connection; formId: string; onChange: () => void;
  onSubmit: (connection: Connection, options: OpenConnectOptions, dial: ConnectorDialOptions) => void;
}) {
  const [dial, setDial] = useState<ConnectorDialOptions>(() => structuredClone(initialDial));
  const [server, setServer] = useState(initial.server || "");
  const [flavor, setFlavor] = useState(initial.flavor || "anyconnect");
  const [username, setUsername] = useState(initial.username || "");
  const [password, setPassword] = useState(initial.password || "");
  const [authGroup, setAuthGroup] = useState(initial.authGroup || "");
  const [cookie, setCookie] = useState(initial.cookie || "");
  const [ca, setCa] = useState((initial.tls?.certificateAuthority || []).join("\n"));
  const [serverName, setServerName] = useState(initial.tls?.serverName || "");
  const [insecure, setInsecure] = useState(!!initial.tls?.insecure);
  const [noUdp, setNoUdp] = useState(!!initial.noUdp);
  const [compressionDisabled, setCompressionDisabled] = useState(!!initial.compressionDisabled);
  const [ipv6Disabled, setIpv6Disabled] = useState(!!initial.ipv6Disabled);
  const [keepalive, setKeepalive] = useState(!!initial.tcpKeepAliveEnabled);
  const [pfs, setPfs] = useState(!!initial.pfs);
  const [mtu, setMtu] = useState(initial.mtu ? String(initial.mtu) : "");
  const [dpd, setDpd] = useState(initial.dpdInterval || "");
  const [tokenMode, setTokenMode] = useState(initial.token?.mode || "totp");
  const [tokenSecret, setTokenSecret] = useState(initial.token?.secret || "");
  const [tokenPin, setTokenPin] = useState(initial.token?.pin || "");
  const [tokenPassword, setTokenPassword] = useState(initial.token?.password || "");
  const [tokenDeviceId, setTokenDeviceId] = useState(initial.token?.deviceId || "");
  const [tokenCounter, setTokenCounter] = useState(initial.token?.counter ? String(initial.token.counter) : "");
  const [reportedOs, setReportedOs] = useState(initial.reportedOs || "");
  const [userAgent, setUserAgent] = useState(initial.userAgent || "");
  const [version, setVersion] = useState(initial.version || "");
  const [localHostname, setLocalHostname] = useState(initial.localHostname || "");
  const [peerFingerprint, setPeerFingerprint] = useState((initial.tls?.peerFingerprint || []).join("\n"));
  const [clientCertificate, setClientCertificate] = useState((initial.tls?.clientCertificate || []).join("\n"));
  const [clientKey, setClientKey] = useState((initial.tls?.clientKey || []).join("\n"));
  const [httpKeepaliveDisabled, setHttpKeepaliveDisabled] = useState(!!initial.httpKeepaliveDisabled);
  const [xmlPostDisabled, setXmlPostDisabled] = useState(!!initial.xmlPostDisabled);
  const [externalAuthDisabled, setExternalAuthDisabled] = useState(!!initial.externalAuthDisabled);
  const [passwordAuthenticationDisabled, setPasswordAuthenticationDisabled] = useState(!!initial.passwordAuthenticationDisabled);
  const [udpTimeout, setUdpTimeout] = useState(initial.udpTimeout || "");
  const [compressionMode, setCompressionMode] = useState(initial.compressionMode || "");
  const [systemTrustDisabled, setSystemTrustDisabled] = useState(!!initial.tls?.systemTrustDisabled);
  const [dtlsLocalPort, setDtlsLocalPort] = useState(initial.dtlsLocalPort ? String(initial.dtlsLocalPort) : "");
  const [baseMtu, setBaseMtu] = useState(initial.baseMtu ? String(initial.baseMtu) : "");
  const [mobilePlatformVersion, setMobilePlatformVersion] = useState(initial.mobile?.platformVersion || "");
  const [mobileDeviceType, setMobileDeviceType] = useState(initial.mobile?.deviceType || "");
  const [mobileDeviceUniqueId, setMobileDeviceUniqueId] = useState(initial.mobile?.deviceUniqueId || "");
  const [fortinetHostcheck, setFortinetHostcheck] = useState(initial.fortinetHostCheck?.hostcheck || "");
  const [fortinetVirtualDesktop, setFortinetVirtualDesktop] = useState(initial.fortinetHostCheck?.checkVirtualDesktop || "");
  const [reconnectTimeout, setReconnectTimeout] = useState(initial.reconnectTimeout || "");
  const [trojanInterval, setTrojanInterval] = useState(initial.trojanInterval || "");
  const [queueLength, setQueueLength] = useState(initial.queueLength ? String(initial.queueLength) : "");
  const [udpMapping, setUdpMapping] = useState(initial.udpMapping || "");
  const [udpFiltering, setUdpFiltering] = useState(initial.udpFiltering || "");
  const [udpNatMax, setUdpNatMax] = useState(initial.udpNatMax ? String(initial.udpNatMax) : "");
  const [allowInsecureCrypto, setAllowInsecureCrypto] = useState(!!initial.allowInsecureCrypto);
  const [systemInterface, setSystemInterface] = useState(!!initial.system);
  const [interfaceName, setInterfaceName] = useState(initial.name || "");
  const [networkStrategy, setNetworkStrategy] = useState(initial.networkStrategy || "");
  const [networkType, setNetworkType] = useState(initial.networkType || []);
  const [fallbackNetworkType, setFallbackNetworkType] = useState(initial.fallbackNetworkType || []);
  const [fallbackDelay, setFallbackDelay] = useState(initial.fallbackDelay || "");
  const [resolverServer, setResolverServer] = useState(initial.domainResolver?.server || "");
  const [resolverTimeout, setResolverTimeout] = useState(initial.domainResolver?.timeout || "");
  const [resolverStrategy, setResolverStrategy] = useState(initial.domainResolver?.strategy || "");
  const [resolverDisableCache, setResolverDisableCache] = useState(!!initial.domainResolver?.disableCache);
  const [resolverDisableOptimisticCache, setResolverDisableOptimisticCache] = useState(!!initial.domainResolver?.disableOptimisticCache);
  const [resolverRewriteTtl, setResolverRewriteTtl] = useState(initial.domainResolver?.rewriteTtl ? String(initial.domainResolver.rewriteTtl) : "");
  const [resolverClientSubnet, setResolverClientSubnet] = useState(initial.domainResolver?.clientSubnet || "");
  const [clientKeyPassword, setClientKeyPassword] = useState(initial.tls?.clientKeyPassword || "");
  const [mcaCertificate, setMcaCertificate] = useState((initial.tls?.mcaCertificate || []).join("\n"));
  const [mcaKey, setMcaKey] = useState((initial.tls?.mcaKey || []).join("\n"));
  const [mcaKeyPassword, setMcaKeyPassword] = useState(initial.tls?.mcaKeyPassword || "");
  const [tnccDeviceId, setTnccDeviceId] = useState(initial.tncc?.deviceId || "");
  const [tnccUserAgent, setTnccUserAgent] = useState(initial.tncc?.userAgent || "");
  const [tnccMachineIdentification, setTnccMachineIdentification] = useState(!!initial.tncc?.machineIdentificationEnabled);
  const [tnccCertificate, setTnccCertificate] = useState((initial.tncc?.certificates?.[0]?.certificate || []).join("\n"));
  const [formEntries, setFormEntries] = useState<NonNullable<OpenConnectOptions["formEntries"]>>(() => structuredClone(initial.formEntries || []));
  const [validationError, setValidationError] = useState("");
  const patch = <T,>(setter: (value: T) => void, value: T) => { setter(value); onChange(); };
  const toggleNetwork = (selected: string[], setter: (value: string[]) => void, value: string, checked: boolean) =>
    patch(setter, checked ? [...selected, value] : selected.filter(item => item !== value));
  const patchFormEntry = (index: number, change: Partial<NonNullable<OpenConnectOptions["formEntries"]>[number]>) => {
    setFormEntries(current => current.map((entry, currentIndex) => currentIndex === index ? { ...entry, ...change } : entry));
    onChange();
  };
  function submit(event: FormEvent) {
    event.preventDefault();
    let parsed: URL;
    try { parsed = new URL(server.includes("://") ? server : `https://${server}`); }
    catch { setValidationError("请输入有效的服务器地址。"); return; }
    if (parsed.protocol !== "https:" || !parsed.hostname || parsed.username || parsed.password || parsed.search || parsed.hash) {
      setValidationError("OpenConnect 服务器需要 HTTPS 地址，且不能包含账号、密码、查询参数或片段。"); return;
    }
    if (!!username !== !!password) { setValidationError("用户名和密码需要同时填写。"); return; }
    if (!!clientCertificate !== !!clientKey) { setValidationError("客户端证书和私钥需要同时填写。"); return; }
    if (!!mcaCertificate !== !!mcaKey) { setValidationError("MCA 证书和私钥需要同时填写。"); return; }
    const mobileValues = [mobilePlatformVersion, mobileDeviceType, mobileDeviceUniqueId];
    if (mobileValues.some(Boolean) && mobileValues.some(value => !value)) { setValidationError("移动客户端身份需要填写系统版本、设备型号和设备标识。"); return; }
    if (tnccCertificate && !tnccMachineIdentification) { setValidationError("使用 TNCC 设备证书时，需要启用设备识别。"); return; }
    const activeFormEntries = formEntries.filter(entry => entry.formId || entry.submissionKey || entry.name || entry.value || entry.promote);
    if (activeFormEntries.some(entry => !entry.submissionKey && (!entry.formId || !entry.name))) { setValidationError("自定义认证字段需要填写提交键，或同时填写表单 ID 和字段名称。"); return; }
    if (activeFormEntries.some(entry => entry.promote && entry.value)) { setValidationError("交互式认证字段不能同时填写固定值。"); return; }
    if (networkStrategy && (dial.bindInterface || dial.sourceAddress || dial.tcp?.fastOpen != null)) { setValidationError("网络选择策略不能与网卡绑定、来源地址或 TCP Fast Open 同时配置。"); return; }
    setValidationError("");
    const options: OpenConnectOptions = {
      ...initial, server, flavor: flavor as OpenConnectOptions["flavor"], username: username || undefined,
      password: password || undefined, authGroup: authGroup || undefined, cookie: cookie || undefined,
      noUdp, compressionDisabled, ipv6Disabled, tcpKeepAliveEnabled: keepalive, pfs,
      mtu: mtu ? Number(mtu) : undefined, dpdInterval: dpd || undefined,
      token: tokenSecret ? { ...initial.token, mode: tokenMode as NonNullable<OpenConnectOptions["token"]>["mode"], secret: tokenSecret, pin: tokenPin || undefined,
        password: tokenPassword || undefined, deviceId: tokenDeviceId || undefined, counter: tokenCounter ? Number(tokenCounter) : undefined } : undefined,
      reportedOs: reportedOs || undefined, userAgent: userAgent || undefined, version: version || undefined,
      localHostname: localHostname || undefined, httpKeepaliveDisabled, xmlPostDisabled, externalAuthDisabled,
      passwordAuthenticationDisabled, udpTimeout: udpTimeout || undefined,
      system: systemInterface, name: systemInterface ? interfaceName || undefined : undefined,
      networkStrategy: networkStrategy as OpenConnectOptions["networkStrategy"] || undefined,
      networkType: networkType.length ? networkType : undefined,
      fallbackNetworkType: fallbackNetworkType.length ? fallbackNetworkType : undefined,
      fallbackDelay: fallbackDelay || undefined,
      domainResolver: resolverServer ? {
        server: resolverServer, timeout: resolverTimeout || undefined,
        strategy: resolverStrategy || undefined, disableCache: resolverDisableCache || undefined,
        disableOptimisticCache: resolverDisableOptimisticCache || undefined,
        rewriteTtl: resolverRewriteTtl ? Number(resolverRewriteTtl) : undefined,
        clientSubnet: resolverClientSubnet || undefined,
      } : undefined,
      reconnectTimeout: reconnectTimeout || undefined, trojanInterval: trojanInterval || undefined,
      queueLength: queueLength ? Number(queueLength) : undefined, udpMapping: udpMapping || undefined,
      udpFiltering: udpFiltering || undefined, udpNatMax: udpNatMax ? Number(udpNatMax) : undefined,
      allowInsecureCrypto,
      dtlsLocalPort: dtlsLocalPort ? Number(dtlsLocalPort) : undefined,
      baseMtu: baseMtu ? Number(baseMtu) : undefined,
      compressionMode: compressionMode as OpenConnectOptions["compressionMode"] || undefined,
      tls: { ...initial.tls, serverName: serverName || undefined, insecure, certificateAuthority: ca ? ca.split(/\r?\n/) : undefined,
        peerFingerprint: peerFingerprint ? peerFingerprint.split(/\r?\n/) : undefined,
        clientCertificate: clientCertificate ? clientCertificate.split(/\r?\n/) : undefined,
        clientKey: clientKey ? clientKey.split(/\r?\n/) : undefined, clientKeyPassword: clientKeyPassword || undefined,
        mcaCertificate: mcaCertificate ? mcaCertificate.split(/\r?\n/) : undefined,
        mcaKey: mcaKey ? mcaKey.split(/\r?\n/) : undefined, mcaKeyPassword: mcaKeyPassword || undefined,
        systemTrustDisabled },
      mobile: mobileValues.every(Boolean) ? { platformVersion: mobilePlatformVersion, deviceType: mobileDeviceType, deviceUniqueId: mobileDeviceUniqueId } : undefined,
      fortinetHostCheck: fortinetHostcheck || fortinetVirtualDesktop ? { hostcheck: fortinetHostcheck || undefined, checkVirtualDesktop: fortinetVirtualDesktop || undefined } : undefined,
      tncc: tnccDeviceId || tnccUserAgent || tnccMachineIdentification || tnccCertificate ? {
        ...initial.tncc, deviceId: tnccDeviceId || undefined, userAgent: tnccUserAgent || undefined,
        machineIdentificationEnabled: tnccMachineIdentification,
        certificates: tnccCertificate ? [{ certificate: tnccCertificate.split(/\r?\n/) }] : undefined,
      } : undefined,
      formEntries: activeFormEntries.length ? activeFormEntries : undefined,
    };
    const port = parsed.port ? Number(parsed.port) : 443;
    onSubmit({ protocol: "openconnect", host: parsed.hostname, port }, options, dial);
  }
  return <form id={formId} onSubmit={submit} className="space-y-4">
    {validationError && <p role="alert" className="text-sm text-destructive">{validationError}</p>}
    <label className="grid gap-2 text-sm">VPN 服务器地址<Input required value={server} placeholder="https://vpn.example.com/" onChange={event => { setValidationError(""); patch(setServer, event.target.value); }} /></label>
    <div className="grid gap-3 sm:grid-cols-2">
      <label className="grid gap-2 text-sm">协议类型<ChoiceSelect value={flavor} options={["anyconnect", "gp", "fortinet", "f5", "pulse", "nc"].map(value => ({ value, label: value }))} onValueChange={value => value && patch(setFlavor, value as NonNullable<OpenConnectOptions["flavor"]>)} /></label>
      <label className="grid gap-2 text-sm">认证组<Input value={authGroup} onChange={event => patch(setAuthGroup, event.target.value)} /></label>
      <label className="grid gap-2 text-sm">用户名<Input autoComplete="username" value={username} onChange={event => patch(setUsername, event.target.value)} /></label>
      <label className="grid gap-2 text-sm">密码<Input type="password" autoComplete="current-password" value={password} onChange={event => patch(setPassword, event.target.value)} /></label>
    </div>
    <label className="grid gap-2 text-sm">会话 Cookie<Input type="password" value={cookie} onChange={event => patch(setCookie, event.target.value)} /></label>
    <div className="rounded-lg border bg-muted/20 p-4">
      <FieldSet className="min-w-0 gap-3">
        <FieldLegend variant="label" className="mb-0 font-medium">动态口令</FieldLegend>
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="grid gap-2 text-sm">口令类型<ChoiceSelect value={tokenMode} options={["totp", "hotp", "stoken", "oidc"].map(value => ({ value, label: value.toUpperCase() }))} onValueChange={value => value && patch(setTokenMode, value as NonNullable<OpenConnectOptions["token"]>["mode"])} /></label>
          <label className="grid gap-2 text-sm">口令密钥<Input type="password" autoComplete="off" value={tokenSecret} onChange={event => patch(setTokenSecret, event.target.value)} /></label>
          <label className="grid gap-2 text-sm">PIN<Input type="password" autoComplete="off" value={tokenPin} onChange={event => patch(setTokenPin, event.target.value)} /></label>
          <label className="grid gap-2 text-sm">口令密码<Input type="password" autoComplete="off" value={tokenPassword} onChange={event => patch(setTokenPassword, event.target.value)} /></label>
          <label className="grid gap-2 text-sm">设备 ID<Input value={tokenDeviceId} onChange={event => patch(setTokenDeviceId, event.target.value)} /></label>
          {tokenMode === "hotp" && <label className="grid gap-2 text-sm">HOTP 计数器<Input type="number" min={0} value={tokenCounter} onChange={event => patch(setTokenCounter, event.target.value)} /></label>}
        </div>
      </FieldSet>
    </div>
    <div className="rounded-lg border bg-muted/20 p-4">
      <FieldSet className="min-w-0 gap-3">
        <FieldLegend variant="label" className="mb-0 font-medium">TLS</FieldLegend>
        <label className="grid gap-2 text-sm">服务器名称<Input value={serverName} placeholder="默认使用服务器域名" onChange={event => patch(setServerName, event.target.value)} /></label>
        <label className="grid gap-2 text-sm">自定义 CA 证书<Textarea rows={4} spellCheck={false} value={ca} placeholder="粘贴 PEM 证书" onChange={event => patch(setCa, event.target.value)} /></label>
        <label className="grid gap-2 text-sm">证书指纹（每行一个）<Textarea rows={2} spellCheck={false} value={peerFingerprint} onChange={event => patch(setPeerFingerprint, event.target.value)} /></label>
        <label className="grid gap-2 text-sm">客户端证书 PEM<Textarea rows={4} spellCheck={false} value={clientCertificate} onChange={event => patch(setClientCertificate, event.target.value)} /></label>
        <label className="grid gap-2 text-sm">客户端私钥 PEM<Textarea rows={4} spellCheck={false} value={clientKey} onChange={event => patch(setClientKey, event.target.value)} /></label>
        <label className="grid gap-2 text-sm">客户端私钥密码<Input type="password" autoComplete="new-password" value={clientKeyPassword} onChange={event => patch(setClientKeyPassword, event.target.value)} /></label>
        <label className="grid gap-2 text-sm">MCA 证书 PEM<Textarea rows={4} spellCheck={false} value={mcaCertificate} onChange={event => patch(setMcaCertificate, event.target.value)} /></label>
        <label className="grid gap-2 text-sm">MCA 私钥 PEM<Textarea rows={4} spellCheck={false} value={mcaKey} onChange={event => patch(setMcaKey, event.target.value)} /></label>
        <label className="grid gap-2 text-sm">MCA 私钥密码<Input type="password" autoComplete="new-password" value={mcaKeyPassword} onChange={event => patch(setMcaKeyPassword, event.target.value)} /></label>
        <label className="flex items-center gap-3 text-sm"><Switch checked={insecure} onCheckedChange={value => patch(setInsecure, value)} />跳过证书验证</label>
        <label className="flex items-center gap-3 text-sm"><Switch checked={systemTrustDisabled} onCheckedChange={value => patch(setSystemTrustDisabled, value)} />不使用系统 CA</label>
      </FieldSet>
    </div>
    <div className="rounded-lg border bg-muted/20 p-4">
      <FieldSet className="min-w-0 gap-3">
        <FieldLegend variant="label" className="mb-0 font-medium">连接选项</FieldLegend>
        <label className="flex items-center gap-3 text-sm"><Switch checked={noUdp} onCheckedChange={value => patch(setNoUdp, value)} />禁用 DTLS</label>
        <label className="flex items-center gap-3 text-sm"><Switch checked={compressionDisabled} onCheckedChange={value => patch(setCompressionDisabled, value)} />禁用压缩</label>
        <label className="flex items-center gap-3 text-sm"><Switch checked={ipv6Disabled} onCheckedChange={value => patch(setIpv6Disabled, value)} />禁用 IPv6</label>
        <label className="flex items-center gap-3 text-sm"><Switch checked={keepalive} onCheckedChange={value => patch(setKeepalive, value)} />启用 TCP Keepalive</label>
        <label className="flex items-center gap-3 text-sm"><Switch checked={pfs} onCheckedChange={value => patch(setPfs, value)} />启用 PFS</label>
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="grid gap-2 text-sm">MTU<Input type="number" min={576} max={65535} value={mtu} onChange={event => patch(setMtu, event.target.value)} /></label>
          <label className="grid gap-2 text-sm">DPD 间隔<Input value={dpd} placeholder="30s" onChange={event => patch(setDpd, event.target.value)} /></label>
        </div>
      </FieldSet>
    </div>
    <Accordion type="single" collapsible className="rounded-lg border px-4">
      <AccordionItem value="openconnect-advanced" className="border-b-0">
        <AccordionTrigger>更多连接参数</AccordionTrigger>
        <AccordionContent className="space-y-4">
          <label className="flex items-center gap-3 text-sm"><Switch checked={systemInterface} onCheckedChange={value => patch(setSystemInterface, value)} />创建系统隧道接口</label>
          <p className="text-sm text-muted-foreground">需要 Agent 所在服务器提供 TUN 设备和网络管理权限；关闭时使用核心内部网络栈。</p>
          {systemInterface && <label className="grid gap-2 text-sm">系统接口名称<Input value={interfaceName} placeholder="核心自动分配" onChange={event => patch(setInterfaceName, event.target.value)} /></label>}
          <div className="rounded-lg border bg-muted/20 p-4">
            <FieldSet className="min-w-0 gap-3">
              <FieldLegend variant="label" className="mb-0 font-medium">网络选择</FieldLegend>
              <label className="grid gap-2 text-sm">网络策略<ChoiceSelect value={networkStrategy || undefined} clearable placeholder="系统默认" options={["default", "fallback", "hybrid"].map(value => ({ value, label: value }))} onValueChange={value => patch(setNetworkStrategy, value || "")} /></label>
              <div className="grid gap-3 sm:grid-cols-2">
                <fieldset className="min-w-0 space-y-2"><legend className="text-sm">首选网络</legend>{(["cellular", "ethernet", "other", "wifi"] as const).map(value => <label key={value} className="flex items-center gap-2 text-sm"><Checkbox aria-label={`首选网络 ${value}`} checked={networkType.includes(value)} onCheckedChange={checked => toggleNetwork(networkType, setNetworkType, value, checked === true)} />{value}</label>)}</fieldset>
                <fieldset className="min-w-0 space-y-2"><legend className="text-sm">回退网络</legend>{(["cellular", "ethernet", "other", "wifi"] as const).map(value => <label key={value} className="flex items-center gap-2 text-sm"><Checkbox aria-label={`回退网络 ${value}`} checked={fallbackNetworkType.includes(value)} onCheckedChange={checked => toggleNetwork(fallbackNetworkType, setFallbackNetworkType, value, checked === true)} />{value}</label>)}</fieldset>
              </div>
              <label className="grid gap-2 text-sm">回退等待时间<Input value={fallbackDelay} placeholder="300ms" onChange={event => patch(setFallbackDelay, event.target.value)} /></label>
            </FieldSet>
          </div>
          <ConnectorDialOptionsFields value={dial} onChange={value => { setDial(value); onChange(); }} />
          <div className="rounded-lg border bg-muted/20 p-4">
            <FieldSet className="min-w-0 gap-3">
              <FieldLegend variant="label" className="mb-0 font-medium">域名解析</FieldLegend>
              <div className="grid gap-3 sm:grid-cols-2">
                <label className="grid gap-2 text-sm">DNS 服务器标签<Input value={resolverServer} onChange={event => patch(setResolverServer, event.target.value)} /></label>
                <label className="grid gap-2 text-sm">查询超时<Input value={resolverTimeout} placeholder="5s" onChange={event => patch(setResolverTimeout, event.target.value)} /></label>
                <label className="grid gap-2 text-sm">地址选择策略<ChoiceSelect value={resolverStrategy || undefined} clearable placeholder="默认" options={["as_is", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only"].map(value => ({ value, label: value }))} onValueChange={value => patch(setResolverStrategy, value || "")} /></label>
                <label className="grid gap-2 text-sm">客户端子网<Input value={resolverClientSubnet} placeholder="192.0.2.0/24" onChange={event => patch(setResolverClientSubnet, event.target.value)} /></label>
                <label className="grid gap-2 text-sm">重写 TTL（秒）<Input type="number" min={0} max={4294967295} value={resolverRewriteTtl} onChange={event => patch(setResolverRewriteTtl, event.target.value)} /></label>
              </div>
              <label className="flex items-center gap-3 text-sm"><Switch checked={resolverDisableCache} onCheckedChange={value => patch(setResolverDisableCache, value)} />禁用缓存</label>
              <label className="flex items-center gap-3 text-sm"><Switch checked={resolverDisableOptimisticCache} onCheckedChange={value => patch(setResolverDisableOptimisticCache, value)} />关闭过期记录预先应答</label>
            </FieldSet>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">客户端系统<Input value={reportedOs} onChange={event => patch(setReportedOs, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">客户端版本<Input value={version} onChange={event => patch(setVersion, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">客户端名称<Input value={userAgent} onChange={event => patch(setUserAgent, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">本机名称<Input value={localHostname} onChange={event => patch(setLocalHostname, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">DTLS 本地端口<Input type="number" min={0} max={65535} value={dtlsLocalPort} onChange={event => patch(setDtlsLocalPort, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">基础 MTU<Input type="number" min={576} max={65535} value={baseMtu} onChange={event => patch(setBaseMtu, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">UDP 超时<Input value={udpTimeout} placeholder="5m" onChange={event => patch(setUdpTimeout, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">压缩模式<ChoiceSelect value={compressionMode || undefined} clearable placeholder="核心默认" options={["stateless", "all"].map(value => ({ value, label: value }))} onValueChange={value => patch(setCompressionMode, value || "")} /></label>
            <label className="grid gap-2 text-sm">重新连接超时<Input value={reconnectTimeout} placeholder="300s" onChange={event => patch(setReconnectTimeout, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">HIP / TNCC 检查间隔<Input value={trojanInterval} onChange={event => patch(setTrojanInterval, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">隧道收发队列长度<Input type="number" min={0} max={1048576} value={queueLength} onChange={event => patch(setQueueLength, event.target.value)} /></label>
            <label className="grid gap-2 text-sm">UDP 映射策略<ChoiceSelect value={udpMapping || undefined} clearable placeholder="核心默认" options={["endpoint_independent", "address_dependent", "address_and_port_dependent"].map(value => ({ value, label: value }))} onValueChange={value => patch(setUdpMapping, value || "")} /></label>
            <label className="grid gap-2 text-sm">UDP 过滤策略<ChoiceSelect value={udpFiltering || undefined} clearable placeholder="核心默认" options={["endpoint_independent", "address_dependent", "address_and_port_dependent"].map(value => ({ value, label: value }))} onValueChange={value => patch(setUdpFiltering, value || "")} /></label>
            <label className="grid gap-2 text-sm">UDP NAT 最大映射数<Input type="number" min={0} max={4294967295} value={udpNatMax} onChange={event => patch(setUdpNatMax, event.target.value)} /></label>
          </div>
          <label className="flex items-center gap-3 text-sm"><Switch checked={allowInsecureCrypto} onCheckedChange={value => patch(setAllowInsecureCrypto, value)} />允许旧版 TLS / DTLS 加密算法</label>
          <div className="rounded-lg border bg-muted/20 p-4">
            <FieldSet className="min-w-0 gap-3">
              <FieldLegend variant="label" className="mb-0 font-medium">移动客户端身份</FieldLegend>
              <div className="grid gap-3 sm:grid-cols-2">
                <label className="grid gap-2 text-sm">移动客户端系统版本<Input aria-label="移动客户端系统版本" value={mobilePlatformVersion} onChange={event => patch(setMobilePlatformVersion, event.target.value)} /></label>
                <label className="grid gap-2 text-sm">移动设备型号<Input aria-label="移动设备型号" value={mobileDeviceType} onChange={event => patch(setMobileDeviceType, event.target.value)} /></label>
                <label className="grid gap-2 text-sm">移动设备标识<Input aria-label="移动设备标识" value={mobileDeviceUniqueId} onChange={event => patch(setMobileDeviceUniqueId, event.target.value)} /></label>
              </div>
            </FieldSet>
          </div>
          <div className="rounded-lg border bg-muted/20 p-4">
            <FieldSet className="min-w-0 gap-3">
              <FieldLegend variant="label" className="mb-0 font-medium">Fortinet 设备检查</FieldLegend>
              <label className="grid gap-2 text-sm">Fortinet 主机检查结果<Input aria-label="Fortinet 主机检查结果" value={fortinetHostcheck} onChange={event => patch(setFortinetHostcheck, event.target.value)} /></label>
              <label className="grid gap-2 text-sm">虚拟桌面检查结果<Input value={fortinetVirtualDesktop} onChange={event => patch(setFortinetVirtualDesktop, event.target.value)} /></label>
            </FieldSet>
          </div>
          <div className="rounded-lg border bg-muted/20 p-4">
            <FieldSet className="min-w-0 gap-3">
              <FieldLegend variant="label" className="mb-0 font-medium">Network Connect TNCC 设备检查</FieldLegend>
              <div className="grid gap-3 sm:grid-cols-2">
                <label className="grid gap-2 text-sm">设备 ID<Input value={tnccDeviceId} onChange={event => patch(setTnccDeviceId, event.target.value)} /></label>
                <label className="grid gap-2 text-sm">TNCC 客户端名称<Input value={tnccUserAgent} onChange={event => patch(setTnccUserAgent, event.target.value)} /></label>
              </div>
              <label className="flex items-center gap-3 text-sm"><Switch checked={tnccMachineIdentification} onCheckedChange={value => patch(setTnccMachineIdentification, value)} />启用内建设备识别</label>
              <label className="grid gap-2 text-sm">设备证书 PEM<Textarea rows={4} spellCheck={false} value={tnccCertificate} onChange={event => patch(setTnccCertificate, event.target.value)} /></label>
            </FieldSet>
          </div>
          <label className="flex items-center gap-3 text-sm"><Switch checked={httpKeepaliveDisabled} onCheckedChange={value => patch(setHttpKeepaliveDisabled, value)} />禁用 HTTP Keepalive</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={xmlPostDisabled} onCheckedChange={value => patch(setXmlPostDisabled, value)} />禁用 XML POST</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={externalAuthDisabled} onCheckedChange={value => patch(setExternalAuthDisabled, value)} />禁用外部认证</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={passwordAuthenticationDisabled} onCheckedChange={value => patch(setPasswordAuthenticationDisabled, value)} />禁用密码认证</label>
          <div className="rounded-lg border bg-muted/20 p-4">
            <FieldSet className="min-w-0 gap-3">
              <FieldLegend variant="label" className="mb-0 font-medium">自定义认证字段</FieldLegend>
              <p className="text-sm text-muted-foreground">用于服务器要求的额外字段，例如验证码。固定值会随配置保存。</p>
              {formEntries.map((entry, index) => <div key={index} className="grid gap-3 rounded-md bg-muted/30 p-3 sm:grid-cols-2">
                <label className="grid gap-2 text-sm">提交键<Input aria-label={`认证字段 ${index + 1} 提交键`} value={entry.submissionKey || ""} onChange={event => patchFormEntry(index, { submissionKey: event.target.value || undefined })} /></label>
                <label className="grid gap-2 text-sm">表单 ID<Input aria-label={`认证字段 ${index + 1} 表单 ID`} value={entry.formId || ""} onChange={event => patchFormEntry(index, { formId: event.target.value || undefined })} /></label>
                <label className="grid gap-2 text-sm">字段名称<Input aria-label={`认证字段 ${index + 1} 字段名称`} value={entry.name || ""} onChange={event => patchFormEntry(index, { name: event.target.value || undefined })} /></label>
                <label className="grid gap-2 text-sm">固定值<Input aria-label={`认证字段 ${index + 1} 值`} type="password" autoComplete="new-password" value={entry.value || ""} disabled={!!entry.promote} onChange={event => patchFormEntry(index, { value: event.target.value || undefined })} /></label>
                <label className="flex items-center gap-3 text-sm sm:col-span-2"><Switch checked={!!entry.promote} onCheckedChange={value => patchFormEntry(index, { promote: value, value: value ? undefined : entry.value })} />登录时交互输入</label>
                <ActionButton type="button" variant="outline" className="sm:col-span-2 sm:justify-self-start" onClick={() => { setFormEntries(current => current.filter((_, currentIndex) => currentIndex !== index)); onChange(); }}>移除认证字段</ActionButton>
              </div>)}
              <div><ActionButton type="button" variant="outline" onClick={() => { setFormEntries(current => [...current, {}]); onChange(); }}>添加认证字段</ActionButton></div>
            </FieldSet>
          </div>
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  </form>;
}
