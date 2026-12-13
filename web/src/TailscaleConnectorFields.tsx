import { useState, type FormEvent } from "react";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { ConnectorDialOptionsFields, type ConnectorDialOptions } from "./ConnectorDialOptionsFields";
import type { Connection, TailscaleEndpointOptions } from "./types";

const lines = (text: string) => text.split(/\r?\n/).map(value => value.trim()).filter(Boolean);

export function TailscaleConnectorFields({ initial, initialDial, dnsResolvers, formId, onChange, onSubmit }: {
  initial: TailscaleEndpointOptions; dnsResolvers: { value: string; label: string }[]; formId: string; onChange: () => void;
  initialDial: ConnectorDialOptions;
  onSubmit: (connection: Connection, options: TailscaleEndpointOptions, dial: ConnectorDialOptions) => void;
}) {
  const [options, setOptions] = useState<TailscaleEndpointOptions>(() => structuredClone(initial));
  const [dial, setDial] = useState<ConnectorDialOptions>(() => structuredClone(initialDial));
  const [routeText, setRouteText] = useState((initial.advertiseRoutes || []).join("\n"));
  const [tagText, setTagText] = useState((initial.advertiseTags || []).join("\n"));
  const [relayText, setRelayText] = useState((initial.relayServerStaticEndpoints || []).join("\n"));
  const [networkTypes, setNetworkTypes] = useState((initial.networkType || []).join(", "));
  const [fallbackTypes, setFallbackTypes] = useState((initial.fallbackNetworkType || []).join(", "));
  const [error, setError] = useState("");
  const patch = <K extends keyof TailscaleEndpointOptions>(key: K, value: TailscaleEndpointOptions[K]) => {
    setOptions(current => ({ ...current, [key]: value }));
    setError("");
    onChange();
  };
  function submit(event: FormEvent) {
    event.preventDefault();
    const advertisedRoutes = lines(routeText);
    if (advertisedRoutes.some(route => !/^\S+\/\d{1,3}$/.test(route))) { setError("通告路由请按 CIDR 格式逐行填写。"); return; }
    const advertisedTags = lines(tagText);
    if (advertisedTags.some(tag => !tag.startsWith("tag:"))) { setError("每个 ACL 标签都要以 tag: 开头。"); return; }
    if (options.controlUrl && !options.controlUrl.startsWith("https://")) { setError("控制服务器地址必须使用 HTTPS。"); return; }
    if (options.networkStrategy && (dial.bindInterface || dial.sourceAddress || dial.tcp?.fastOpen != null)) { setError("网络选择策略不能与网卡绑定、来源地址或 TCP Fast Open 同时配置。"); return; }
    onSubmit({ protocol: "tailscale", host: "", port: 0 }, { ...options, advertiseRoutes: advertisedRoutes, advertiseTags: advertisedTags, relayServerStaticEndpoints: lines(relayText) }, dial);
  }
  return <form id={formId} onSubmit={submit} className="space-y-4">
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    <label className="grid gap-2 text-sm">设备名称<Input value={options.hostname || ""} placeholder="由 Tailscale 自动分配" onChange={event => patch("hostname", event.target.value || undefined)} /></label>
    <label className="grid gap-2 text-sm">认证密钥<Input type="password" autoComplete="new-password" value={options.authKey || ""} onChange={event => patch("authKey", event.target.value || undefined)} /></label>
    <label className="grid gap-2 text-sm">控制服务器地址<Input value={options.controlUrl || ""} placeholder="默认 Tailscale 控制服务" onChange={event => patch("controlUrl", event.target.value || undefined)} /></label>
    <div className="grid gap-3 sm:grid-cols-2">
      <label className="grid gap-2 text-sm">退出节点<Input value={options.exitNode || ""} placeholder="Tailnet 节点名或 IP" onChange={event => patch("exitNode", event.target.value || undefined)} /></label>
      <label className="grid gap-2 text-sm">监听端口<Input type="number" min={0} max={65535} value={options.listenPort ?? ""} onChange={event => patch("listenPort", event.target.value === "" ? undefined : Number(event.target.value))} /></label>
    </div>
    <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.acceptRoutes} onCheckedChange={value => patch("acceptRoutes", value)} />接收 Tailnet 路由</label>
    <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.exitNodeAllowLanAccess} onCheckedChange={value => patch("exitNodeAllowLanAccess", value)} />使用退出节点时保留局域网访问</label>
    <div className="rounded-lg border bg-muted/20 p-4">
      <FieldSet className="min-w-0 gap-3">
        <FieldLegend variant="label" className="mb-0 font-medium">向 Tailnet 通告</FieldLegend>
        <label className="grid gap-2 text-sm">子网路由（每行一个 CIDR）<Textarea rows={4} value={routeText} placeholder="192.168.1.0/24" onChange={event => { setRouteText(event.target.value); onChange(); }} /></label>
        <label className="grid gap-2 text-sm">ACL 标签（每行一个）<Textarea rows={3} value={tagText} placeholder="tag:server" onChange={event => { setTagText(event.target.value); onChange(); }} /></label>
        <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.advertiseExitNode} onCheckedChange={value => patch("advertiseExitNode", value)} />将此节点作为退出节点通告</label>
      </FieldSet>
    </div>
    <Accordion type="single" collapsible className="rounded-lg border px-4">
      <AccordionItem value="tailscale-advanced" className="border-b-0">
        <AccordionTrigger>高级选项</AccordionTrigger>
        <AccordionContent className="space-y-4">
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.ephemeral} onCheckedChange={value => patch("ephemeral", value)} />使用临时节点身份</label>
          <label className="grid gap-2 text-sm">状态目录（相对核心目录）<Input value={options.stateDirectory || ""} placeholder="由核心默认管理" onChange={event => patch("stateDirectory", event.target.value || undefined)} /></label>
          <label className="grid gap-2 text-sm">Taildrop 目录（相对核心目录）<Input value={options.taildropDirectory || ""} onChange={event => patch("taildropDirectory", event.target.value || undefined)} /></label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">DERP 中继端口<Input type="number" min={0} max={65535} value={options.relayServerPort ?? ""} onChange={event => patch("relayServerPort", event.target.value === "" ? undefined : Number(event.target.value))} /></label>
            <label className="grid gap-2 text-sm">系统接口 MTU<Input type="number" min={0} max={1048576} value={options.systemInterfaceMtu ?? ""} onChange={event => patch("systemInterfaceMtu", event.target.value === "" ? undefined : Number(event.target.value))} /></label>
          </div>
          <label className="grid gap-2 text-sm">DERP 静态地址（每行一个 host:port）<Textarea rows={3} value={relayText} onChange={event => { setRelayText(event.target.value); onChange(); }} /></label>
          <label className="grid gap-2 text-sm">系统接口名称<Input value={options.systemInterfaceName || ""} onChange={event => patch("systemInterfaceName", event.target.value || undefined)} /></label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.systemInterface} onCheckedChange={value => patch("systemInterface", value)} />创建系统网络接口</label>
          <label className="grid gap-2 text-sm">UDP 超时<Input value={options.udpTimeout || ""} placeholder="5m" onChange={event => patch("udpTimeout", event.target.value || undefined)} /></label>
          <label className="grid gap-2 text-sm">网络选择策略<ChoiceSelect value={options.networkStrategy || ""} clearable placeholder="核心默认" options={["default", "fallback", "hybrid"].map(value => ({ value, label: value }))} onValueChange={value => patch("networkStrategy", value as TailscaleEndpointOptions["networkStrategy"])} /></label>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">网络类型<Input value={networkTypes} placeholder="wifi, ethernet" onChange={event => { setNetworkTypes(event.target.value); patch("networkType", lines(event.target.value).flatMap(value => value.split(",").map(item => item.trim()).filter(Boolean))); }} /></label>
            <label className="grid gap-2 text-sm">回退网络类型<Input value={fallbackTypes} onChange={event => { setFallbackTypes(event.target.value); patch("fallbackNetworkType", lines(event.target.value).flatMap(value => value.split(",").map(item => item.trim()).filter(Boolean))); }} /></label>
          </div>
          <label className="grid gap-2 text-sm">回退延迟<Input value={options.fallbackDelay || ""} placeholder="300ms" onChange={event => patch("fallbackDelay", event.target.value || undefined)} /></label>
          <div className="space-y-3 rounded-md bg-muted/30 p-3">
            <p className="text-sm font-medium">控制服务器 DNS</p>
            <label className="grid gap-2 text-sm">DNS 服务器<ChoiceSelect value={options.domainResolver?.server || ""} clearable placeholder="核心系统 DNS" options={[...dnsResolvers, ...(options.domainResolver?.server && !dnsResolvers.some(option => option.value === options.domainResolver?.server) ? [{ value: options.domainResolver.server, label: options.domainResolver.server }] : [])]} onValueChange={value => patch("domainResolver", value ? { ...options.domainResolver, server: value } : undefined)} /></label>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="grid gap-2 text-sm">DNS 解析策略<ChoiceSelect value={options.domainResolver?.strategy || ""} clearable placeholder="默认" options={["as_is", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only"].map(value => ({ value, label: value }))} onValueChange={value => patch("domainResolver", options.domainResolver ? { ...options.domainResolver, strategy: value || undefined } : value ? { server: "rw-system-dns", strategy: value } : undefined)} /></label>
              <label className="grid gap-2 text-sm">DNS 超时<Input value={options.domainResolver?.timeout || ""} placeholder="1s" onChange={event => patch("domainResolver", options.domainResolver ? { ...options.domainResolver, timeout: event.target.value || undefined } : event.target.value ? { server: "rw-system-dns", timeout: event.target.value } : undefined)} /></label>
              <label className="grid gap-2 text-sm">改写 DNS TTL（秒）<Input type="number" min={0} max={2147483647} value={options.domainResolver?.rewriteTtl ?? ""} onChange={event => patch("domainResolver", options.domainResolver ? { ...options.domainResolver, rewriteTtl: event.target.value === "" ? undefined : Number(event.target.value) } : event.target.value === "" ? undefined : { server: "rw-system-dns", rewriteTtl: Number(event.target.value) })} /></label>
              <label className="grid gap-2 text-sm">客户端子网（CIDR）<Input value={options.domainResolver?.clientSubnet || ""} placeholder="192.0.2.0/24" onChange={event => patch("domainResolver", options.domainResolver ? { ...options.domainResolver, clientSubnet: event.target.value || undefined } : event.target.value ? { server: "rw-system-dns", clientSubnet: event.target.value } : undefined)} /></label>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.domainResolver?.disableCache} onCheckedChange={value => patch("domainResolver", { server: options.domainResolver?.server || "rw-system-dns", ...options.domainResolver, disableCache: value })} />关闭此解析器缓存</label>
              <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.domainResolver?.disableOptimisticCache} onCheckedChange={value => patch("domainResolver", { server: options.domainResolver?.server || "rw-system-dns", ...options.domainResolver, disableOptimisticCache: value })} />关闭过期记录预先应答</label>
            </div>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <label className="grid gap-2 text-sm">路由标记<Input value={options.routingMark || ""} inputMode="numeric" onChange={event => patch("routingMark", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">网络命名空间标签<Input value={options.netns || ""} onChange={event => patch("netns", event.target.value || undefined)} /></label>
            <label className="grid gap-2 text-sm">Protect socket 路径<Input value={options.protectPath || ""} onChange={event => patch("protectPath", event.target.value || undefined)} /></label>
          </div>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.bindAddressNoPort} onCheckedChange={value => patch("bindAddressNoPort", value)} />绑定源地址时不指定端口</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.reuseAddr} onCheckedChange={value => patch("reuseAddr", value)} />复用本地地址</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.tcpMultiPath} onCheckedChange={value => patch("tcpMultiPath", value)} />启用 TCP 多路径</label>
          <label className="flex items-center gap-3 text-sm"><Switch checked={!!options.sshServer?.enabled} onCheckedChange={value => patch("sshServer", { ...options.sshServer, enabled: value })} />启用 Tailscale SSH</label>
          <ConnectorDialOptionsFields value={dial} showTcpMultiPath={false} onChange={value => { setDial(value); onChange(); }} />
          {options.sshServer?.enabled && <div className="space-y-3 rounded-md bg-muted/30 p-3">
            {(["disablePty", "disableSftp", "disableForwarding"] as const).map(key => <label key={key} className="flex items-center gap-3 text-sm"><Switch checked={!!options.sshServer?.[key]} onCheckedChange={value => patch("sshServer", { ...options.sshServer, [key]: value })} />{key === "disablePty" ? "禁用终端" : key === "disableSftp" ? "禁用 SFTP" : "禁用端口转发"}</label>)}
          </div>}
        </AccordionContent>
      </AccordionItem>
    </Accordion>
  </form>;
}
