import { post } from "./api";
import { WireGuardConnectorFields } from "./WireGuardConnectorFields";
import { OpenVPNConnectorFields } from "./OpenVPNConnectorFields";
import { OpenConnectConnectorFields } from "./OpenConnectConnectorFields";
import { TailscaleConnectorFields } from "./TailscaleConnectorFields";
import type { ConnectorDialOptions } from "./ConnectorDialOptionsFields";
import { useId, useLayoutEffect, useRef, useState } from "react";
import { AppField, AppForm, useForm, useWatch } from "@/ui-patterns/form";
import { ActionButton } from "@/ui-patterns/actions";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { ConnectionFields } from "./ConnectionFields";
import { connectorEditReason, connectorGraphError } from "./server-connector-editor";
import { prepareConnectorConnection, connectorConnectionShapeReason, type ConnectorConnectionDraft } from "./server-connector-connection";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { useUnsavedChanges } from "./navigation";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { NumericInput } from "@/ui-patterns/numeric-input";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import type { ManagedEndpoint, ServerProgram, WireGuardOptions } from "./types";

const connectorTLSVersions = ["1.0", "1.1", "1.2", "1.3"].map(value => ({ value, label: `TLS ${value}` }));

/** Mount for one connector task. The parent must block its save/check/mode changes while open. */
export function ServerConnectorConnectionDialog({ program, schemaVersion, connectorId, onApply, onClose, onEditingChange, isNew = false, mode = "connector" }: {
  program: ServerProgram;
  schemaVersion: string;
  connectorId: string;
  onApply: (nextProgram: ServerProgram) => boolean | Promise<boolean>;
  onClose: () => void;
  onEditingChange: (editing: boolean) => void;
  isNew?: boolean;
  mode?: "connector" | "outbound";
}) {
  const outboundMode = mode === "outbound";
  const [form] = useForm<{ name?: string; via?: string; connection: ConnectorConnectionDraft; tcp?: ManagedEndpoint["tcp"]; tcpMultiPath?: boolean; sourceAddress?: string; ipv4BindAddress?: string; ipv6BindAddress?: string; bindInterface?: string; connectTimeoutSeconds?: number; routingMark?: number; networkNamespace?: string; protectPath?: string; domainResolver?: NonNullable<ServerProgram["connectors"]>[number]["domainResolver"]; udpFragment?: boolean; bindAddressNoPort?: boolean; reuseAddress?: boolean; tlsSessionResumption?: boolean; tlsCaPem?: string; tlsHandshakeTimeoutSeconds?: number; tlsMinVersion?: string; tlsMaxVersion?: string }>();
  const formId = useId();
  const source = useRef({ program, schemaVersion, connectorId });
  const original = source.current.program.connectors?.find((item) => item.id === source.current.connectorId);
  const [outboundName, setOutboundName] = useState(original?.name || "");
  const [initial] = useState(() => ({
    name: original?.name || "",
    via: original?.via || "",
    connection: structuredClone(original?.connection) as ConnectorConnectionDraft,
    tcp: structuredClone(original?.tcp),
    tcpMultiPath: original?.tcpMultiPath,
    sourceAddress: original?.sourceAddress,
    ipv4BindAddress: original?.ipv4BindAddress || (original?.sourceAddress && !original.sourceAddress.includes(":") ? original.sourceAddress : undefined),
    ipv6BindAddress: original?.ipv6BindAddress || (original?.sourceAddress?.includes(":") ? original.sourceAddress : undefined),
    bindInterface: original?.bindInterface,
    connectTimeoutSeconds: original?.connectTimeoutSeconds,
    routingMark: original?.routingMark,
    networkNamespace: original?.networkNamespace,
    protectPath: original?.protectPath,
    domainResolver: original?.domainResolver,
    udpFragment: original?.udpFragment,
    bindAddressNoPort: original?.bindAddressNoPort,
    reuseAddress: original?.reuseAddress,
    tlsSessionResumption: original?.tlsSessionResumption,
    tlsCaPem: original?.tlsCaPem,
    tlsHandshakeTimeoutSeconds: original?.tlsHandshakeTimeoutSeconds,
    tlsMinVersion: original?.tlsMinVersion,
    tlsMaxVersion: original?.tlsMaxVersion,
  }));
  const xray = program.instance.adapterId === "routeweaver/managed-xray";
  const singBox = program.instance.adapterId === "routeweaver/managed-sing-box";
  const connectionDraft = useWatch("connection", { form, preserve: true }) as ConnectorConnectionDraft | undefined;
  const watchedVia = useWatch("via", { form, preserve: true }) as string | undefined;
  const currentVia = outboundMode ? ((watchedVia ?? initial.via)?.trim() || undefined) : original?.via;
  const supportsRoutingMark = (xray || singBox) && !currentVia &&
    !original?.wireGuard && !original?.openVpn && !original?.tailscale && !original?.openConnect &&
    !["wireguard", "openvpn", "tailscale", "openconnect", "cloudflared"].includes(connectionDraft?.protocol || "");
  const handshakeTimeout = useWatch("tlsHandshakeTimeoutSeconds", { form, preserve: true });
  const tlsMin = useWatch("tlsMinVersion", { form, preserve: true });
  const tlsMax = useWatch("tlsMaxVersion", { form, preserve: true });
  const sessionResumption = useWatch("tlsSessionResumption", { form, preserve: true });
  const udpFragment = useWatch("udpFragment", { form, preserve: true });
  const tlsCA = useWatch("tlsCaPem", { form, preserve: true });
  const supportsNativeTLSOptions = (connection: ConnectorConnectionDraft | undefined) =>
    (xray || singBox) && connection?.tls?.enabled && !connection.tls.reality && !connection.tls.fingerprint &&
    (!connection.transport?.type || connection.transport.type === "tcp") &&
    ["vless", "vmess", "trojan", "http"].includes(connection.protocol || "");
  const supportsUDPFragment = (connection?: ConnectorConnectionDraft, via = currentVia) =>
    singBox && !via && !connection?.udpOverTcpVersion &&
    ["shadowsocks", "hysteria2", "tuic"].includes(connection?.protocol || "");
  const editableTCP = (xray || singBox) && (!currentVia || !!original?.tcp);
  const editableSourceAddress = program.instance.adapterId === "routeweaver/managed-xray" && (!currentVia || !!original?.sourceAddress);
  const currentConnection = connectionDraft ?? initial.connection;
  const siblingOutbounds = (program.connectors || []).filter((item) => item.id !== connectorId);
  const hasTrailingConnectorOptions =
    (outboundMode && siblingOutbounds.length > 0) ||
    supportsNativeTLSOptions(currentConnection) ||
    !!tlsMin ||
    !!tlsMax ||
    !!sessionResumption ||
    !!initial.tlsSessionResumption ||
    !!tlsCA ||
    !!initial.tlsCaPem ||
    !!handshakeTimeout ||
    !!initial.tlsHandshakeTimeoutSeconds ||
    (singBox && !currentVia) ||
    !!original?.connectTimeoutSeconds ||
    supportsRoutingMark ||
    !!original?.routingMark ||
    supportsUDPFragment(currentConnection) ||
    udpFragment != null ||
    editableSourceAddress ||
    !!initial.ipv4BindAddress ||
    !!initial.ipv6BindAddress ||
    !!initial.protectPath ||
    !!initial.domainResolver ||
    !!original?.bindInterface;
  const [dirty, setDirty] = useState(false);
  const [error, setError] = useState("");
  const [applying, setApplying] = useState(false);
  const applyingRef = useRef(false);
  const [importedWireGuard, setImportedWireGuard] = useState<WireGuardOptions>();
  const [importPending, setImportPending] = useState(false);
  const importWireGuard = async (file: File, format: "xray" | "sing-box") => {
    if (file.size > 128 * 1024) { setError("配置文件大小不能超过 128 KiB"); return; }
    setImportPending(true);
    setError("");
    try {
      const imported = await post<WireGuardOptions>("/server-deployments/wireguard/import", { content: await file.text(), format });
      if (active.current && !stale()) {
        if (xray) {
          const reserved = (peer: WireGuardOptions["peers"][number]) => (peer.reserved ?? [0, 0, 0]).join(",");
          if (imported.peers.some(peer => reserved(peer) !== reserved(imported.peers[0]))) {
            setError("Xray 要求所有 Peer 使用相同的保留字节");
            return;
          }
        }
        setImportedWireGuard(imported);
        setDirty(true);
      }
    } catch (failure) {
      if (active.current) setError(failure instanceof Error ? failure.message : "无法导入 WireGuard 设置");
    } finally {
      if (active.current) setImportPending(false);
    }
  };
  const active = useRef(true);
  const current = useRef({ program, schemaVersion, connectorId, onApply, onClose });
  current.current = { program, schemaVersion, connectorId, onApply, onClose };
  const editingCallback = useRef(onEditingChange);
  editingCallback.current = onEditingChange;
  const { confirm, confirming } = useDiscardConfirmation(`${program.instance.id}:${program.listener.id}:${connectorId}`);
  useUnsavedChanges(dirty);
  useLayoutEffect(() => {
    active.current = true;
    editingCallback.current(true);
    return () => { active.current = false; editingCallback.current(false); };
  }, []);
  const stale = () => current.current.program !== source.current.program || current.current.schemaVersion !== source.current.schemaVersion || current.current.connectorId !== source.current.connectorId;
  const directTlsUnavailableReason = original?.via || program.connectors?.some(item => item.via === connectorId)
    ? "此连接器参与链式中转，请先移除中转关系后再选择 Hysteria2。" : undefined;
  const anytlsUnavailableReason = connectorGraphError((program.connectors || []).map(item => item.id === connectorId
    ? { ...item, connection: { ...item.connection, protocol: "anytls" } } : item), program.instance.adapterId);
  const reason = connectorEditReason(program, schemaVersion, connectorId) ||
    connectorConnectionShapeReason(original?.connection);
  const applyProgram = async (nextProgram: ServerProgram) => {
    if (!active.current || applyingRef.current) return;
    applyingRef.current = true;
    setApplying(true);
    setError("");
    try {
      const ok = await current.current.onApply(nextProgram);
      if (!active.current) return;
      if (!ok) {
        setError(outboundMode ? "保存出站失败，请检查配置后重试。" : "连接器已改变，未覆盖当前草稿。请关闭后重新打开。");
        return;
      }
      active.current = false;
      current.current.onClose();
    } catch (failure) {
      if (active.current) {
        setError(failure instanceof Error ? failure.message : (outboundMode ? "保存出站失败，请检查配置后重试。" : "应用连接参数失败。"));
      }
    } finally {
      applyingRef.current = false;
      if (active.current) setApplying(false);
    }
  };
  const close = () => {
    if (!active.current || confirming || applyingRef.current) return;
    if (dirty) confirm({ title: "放弃连接参数修改？", description: "尚未采用的连接参数将被丢弃，策略草稿保持不变。", confirmLabel: "放弃修改", cancelLabel: "继续编辑" }, () => {
      active.current = false;
      current.current.onClose();
    });
    else { active.current = false; current.current.onClose(); }
  };
  const accept = (connection: NonNullable<ReturnType<typeof prepareConnectorConnection>["connection"]>) => {
    if (!active.current || stale()) { setError("策略草稿已改变，请关闭后重新打开连接参数，避免覆盖新修改。"); return; }
    const { name: formName, via: formVia, tcp: tcpDraft, tcpMultiPath, sourceAddress: sourceInput, ipv4BindAddress: ipv4Input, ipv6BindAddress: ipv6Input, bindInterface: interfaceInput, connectTimeoutSeconds, routingMark, networkNamespace: namespaceInput, protectPath: protectPathInput, domainResolver: resolverInput, udpFragment, bindAddressNoPort, reuseAddress, tlsSessionResumption, tlsCaPem: tlsCAInput, tlsHandshakeTimeoutSeconds, tlsMinVersion, tlsMaxVersion } = form.getFieldsValue(true);
    const effectiveName = outboundMode ? (formName?.trim() || undefined) : original?.name;
    const effectiveVia = outboundMode ? (formVia?.trim() || undefined) : original?.via;
    const tlsCaPem = tlsCAInput?.trim() || undefined;
    if (tlsHandshakeTimeoutSeconds && (!singBox || !supportsNativeTLSOptions(connection))) {
      setError("TLS 握手超时仅适用于使用普通 TCP TLS 的 sing-box 连接器。");
      return;
    }
    if ((tlsSessionResumption || tlsCaPem || tlsMinVersion || tlsMaxVersion) && (!supportsNativeTLSOptions(connection) || (tlsSessionResumption && !xray))) {
      setError("高级 TLS 设置适用于普通 TCP TLS，客户端指纹须留空。TLS 会话恢复仅支持 Xray。");
      return;
    }
    const sourceAddress = (xray ? sourceInput : undefined)?.trim() || undefined;
    const ipv4BindAddress = (singBox ? ipv4Input : undefined)?.trim() || undefined;
    const ipv6BindAddress = (singBox ? ipv6Input : undefined)?.trim() || undefined;
    const bindInterface = interfaceInput?.trim() || undefined;
    const networkNamespace = namespaceInput?.trim() || undefined;
    const protectPath = (singBox ? protectPathInput : undefined)?.trim() || undefined;
    const resolverConfigured = resolverInput && (resolverInput.server || resolverInput.strategy || resolverInput.timeout || resolverInput.disableCache ||
      resolverInput.disableOptimisticCache || resolverInput.rewriteTtl !== undefined || resolverInput.clientSubnet);
    const resolver = resolverConfigured && resolverInput
      ? { ...resolverInput, server: resolverInput.server || "rw-system-dns" } : undefined;
    if (namespaceInput && (networkNamespace !== namespaceInput || namespaceInput.length > 256 || /[\x00\r\n]/.test(namespaceInput))) {
      setError("网络命名空间名称或路径无效。"); return;
    }
    if (networkNamespace && (!singBox || effectiveVia || ["wireguard", "openvpn", "tailscale", "openconnect", "cloudflared"].includes(connection.protocol || ""))) {
      setError("网络命名空间仅适用于 sing-box 直接连接器。"); return;
    }
    if (protectPath && (!singBox || effectiveVia || !protectPath.startsWith("/") || /[\x00\r\n]/.test(protectPath))) {
      setError("Protect socket 路径仅适用于 sing-box 直接连接器，且必须是有效绝对路径。"); return;
    }
    if (resolver && (!singBox || effectiveVia || resolver.server !== "rw-system-dns")) {
      setError("域名解析器须选择此核心已配置的系统 DNS，并用于 sing-box 直接连接器。"); return;
    }
    if ((ipv4BindAddress || ipv6BindAddress) && (!singBox || effectiveVia)) {
      setError("IPv4/IPv6 绑定地址仅适用于 sing-box 直接连接器。"); return;
    }
    if (bindAddressNoPort && (!singBox || effectiveVia || !(sourceAddress || ipv4BindAddress || ipv6BindAddress))) {
      setError("延迟分配本地端口仅适用于绑定源 IP 的直接 sing-box 拨号。"); return;
    }
    if (reuseAddress && (!singBox || effectiveVia)) {
      setError("复用本地地址仅适用于直接 sing-box 拨号。"); return;
    }
    if (udpFragment != null && !supportsUDPFragment(connection, effectiveVia)) { setError("当前连接器不支持 UDP 分片，请清除分片设置"); return; }
    if (tcpMultiPath && (!singBox || effectiveVia)) { setError("Multipath TCP 仅适用于 sing-box 直接连接器。"); return; }
    if (connectTimeoutSeconds && (!singBox || effectiveVia)) { setError("连接超时仅适用于 sing-box 直接拨号，请清空超时或移除上游"); return; }
    if (routingMark && (!singBox && !xray || effectiveVia)) { setError("路由标记仅适用于 Xray 或 sing-box 的直接拨号，请清空标记或移除上游。"); return; }
    if (bindInterface && effectiveVia) { setError("网卡绑定仅适用于直接拨号，请清空网卡名称或移除上游。"); return; }
    if (sourceAddress && effectiveVia) { setError("源 IP 地址仅适用于直接拨号，请清空地址或移除上游。"); return; }
    const tcp = tcpDraft && Object.entries(tcpDraft).some(([key, value]) => key === "fastOpen" ? value !== undefined : Boolean(value)) ? tcpDraft : undefined;
    if (tcp && (effectiveVia || connection.transport?.type === "mkcp" || connection.transport?.type === "quic" || connection.naiveQuic || ["hysteria2", "tuic"].includes(connection.protocol))) {
      setError("TCP 拨号设置仅适用于直接发起的 TCP 连接，请清空这些设置或调整传输。");
      return;
    }
    if (tcp?.disableKeepAlive && (tcp.keepAliveIdleSeconds || tcp.keepAliveIntervalSeconds)) {
      setError("关闭 Keepalive 时请清空空闲时间和探测间隔。");
      return;
    }
    const nextProgram = { ...program, connectors: program.connectors!.map((item) => item.id === connectorId ? { ...item, name: effectiveName, via: effectiveVia, connection, tcp, tcpMultiPath: tcpMultiPath || undefined, sourceAddress, ipv4BindAddress, ipv6BindAddress, bindInterface, connectTimeoutSeconds: connectTimeoutSeconds || undefined, routingMark: routingMark || undefined, networkNamespace, protectPath, domainResolver: resolver, udpFragment, bindAddressNoPort: bindAddressNoPort || undefined, reuseAddress: reuseAddress || undefined, tlsSessionResumption: tlsSessionResumption || undefined, tlsCaPem, tlsHandshakeTimeoutSeconds: tlsHandshakeTimeoutSeconds || undefined, tlsMinVersion: tlsMinVersion || undefined, tlsMaxVersion: tlsMaxVersion || undefined } : item) };
    if (connection.protocol === "shadowtls" &&
      [nextProgram.defaultAction, ...(nextProgram.rules || []).map(rule => rule.action),
        ...(nextProgram.principals || []).map(principal => principal.action)]
        .some(action => action?.kind === "forward" && action.ref === connectorId)) {
      setError("此连接器仍被选作转发出口。请先修改引用它的去向。");
      return;
    }
    const graphReason = connectorGraphError(nextProgram.connectors, program.instance.adapterId);
    if (graphReason) { setError(graphReason); return; }
    void applyProgram(nextProgram);
  };
  const submitText = outboundMode ? "保存出站" : (isNew ? "添加到草稿" : "采用连接参数");
  const nameField = outboundMode ? (
    <div className="space-y-1.5">
      <label className="text-sm font-medium" htmlFor={`${formId}-outbound-name`}>出站名称</label>
      <Input id={`${formId}-outbound-name`} value={outboundName} onChange={(e) => { setOutboundName(e.target.value); setDirty(true); }} placeholder="例如 美国家宽 SOCKS5 / Cloudflare WARP" />
    </div>
  ) : null;
  if (original?.wireGuard) return <TaskDialog open size="lg" scrollMode="auto" bodyProps={{ className: "space-y-5" }} title={outboundMode ? (isNew ? "添加 WireGuard 出站" : "编辑 WireGuard 出站") : (isNew ? "新增 WireGuard" : "编辑 WireGuard")}
    onOpenChange={open => { if (!open && !importPending && !applying) close(); }} pending={confirming || importPending || applying}
    footer={<div className="flex flex-wrap justify-end gap-2">
      <ActionButton variant="outline" onClick={close} disabled={confirming || importPending || applying}>取消</ActionButton>
      <ActionButton type="submit" form={formId} pending={applying} disabled={confirming || importPending || applying || stale()}>{submitText}</ActionButton>
    </div>}>
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    {nameField}
    {isNew && !dirty && <div className="grid gap-3 sm:grid-cols-2">
      {(["xray", "sing-box"] as const).map(format => <label className="grid gap-2 text-sm" key={format}>
        {format === "xray" ? "导入 Xray 出站" : "导入 sing-box endpoint"}
        <Input type="file" accept=".json" disabled={importPending} onChange={event => {
          const file = event.target.files?.[0];
          if (file) void importWireGuard(file, format);
          event.target.value = "";
        }} />
      </label>)}
    </div>}
    <fieldset disabled={importPending} className="min-w-0">
    <WireGuardConnectorFields key={importedWireGuard ? "imported" : "initial"} initial={importedWireGuard ?? original.wireGuard} formId={formId} reservedMode={xray ? "shared" : "peer"} onChange={() => setDirty(true)} onSubmit={wireGuard => {
      if (!active.current || stale() || importPending) return;
      if (!wireGuard.privateKey || !wireGuard.addresses.length || !wireGuard.peers.length) {
        setError("请填写私钥、接口地址和至少一个 Peer");
        return;
      }
      const next = { ...program, connectors: program.connectors!.map(item => item.id === connectorId ? { ...item, name: outboundMode ? (outboundName.trim() || undefined) : item.name, wireGuard } : item) };
      void applyProgram(next);
    }} />
    </fieldset>
  </TaskDialog>;
  if (original?.tailscale || original?.connection.protocol === "tailscale") return <TaskDialog open size="lg" scrollMode="auto" bodyProps={{ className: "space-y-5" }} title={outboundMode ? (isNew ? "添加 Tailscale 出站" : "编辑 Tailscale 出站") : (isNew ? "新增 Tailscale endpoint" : "编辑 Tailscale endpoint")}
    onOpenChange={open => { if (!open && !applying) close(); }} pending={confirming || applying}
    footer={<div className="flex flex-wrap justify-end gap-2">
      <ActionButton variant="outline" onClick={close} disabled={confirming || applying}>取消</ActionButton>
      <ActionButton type="submit" form={formId} pending={applying} disabled={confirming || applying || stale()}>{outboundMode ? "保存出站" : (isNew ? "添加到草稿" : "采用连接设置")}</ActionButton>
    </div>}>
    {isNew && <p className="text-sm text-muted-foreground">使用当前核心实例独立的 Tailscale 节点身份；认证密钥用于将此服务器加入 Tailnet。</p>}
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    {nameField}
    <TailscaleConnectorFields formId={formId} initial={original.tailscale || {}}
      initialDial={{ tcp: original.tcp, sourceAddress: original.sourceAddress, bindInterface: original.bindInterface, connectTimeoutSeconds: original.connectTimeoutSeconds, udpFragment: original.udpFragment }}
      dnsResolvers={[{ value: "rw-system-dns", label: "系统 DNS" }, ...(program.connectors || []).filter(item => item.openVpnDns?.enabled).map(item => ({ value: `rw-openvpn-dns-${item.id}`, label: `OpenVPN DNS（${item.id}）` }))]}
      onChange={() => { setDirty(true); setError(""); }} onSubmit={(connection, tailscale, dial) => {
      if (!active.current || stale()) { setError("策略草稿已改变，请关闭后重新打开 endpoint 设置。"); return; }
      const next = { ...program, connectors: program.connectors!.map(item => item.id === connectorId ? {
        ...item, name: outboundMode ? (outboundName.trim() || undefined) : item.name, connection, tailscale, ...dial,
      } : item) };
      const graphReason = connectorGraphError(next.connectors, program.instance.adapterId);
      if (graphReason) { setError(graphReason); return; }
      void applyProgram(next);
    }} />
  </TaskDialog>;
  if (original?.openConnect || original?.connection.protocol === "openconnect") return <TaskDialog open size="lg" scrollMode="auto" bodyProps={{ className: "space-y-5" }} title={outboundMode ? (isNew ? "添加 OpenConnect 出站" : "编辑 OpenConnect 出站") : (isNew ? "新增 OpenConnect" : "编辑 OpenConnect")}
    onOpenChange={open => { if (!open && !applying) close(); }} pending={confirming || applying}
    footer={<div className="flex flex-wrap justify-end gap-2">
      <ActionButton variant="outline" onClick={close} disabled={confirming || applying}>取消</ActionButton>
      <ActionButton type="submit" form={formId} pending={applying} disabled={confirming || applying || stale()}>{submitText}</ActionButton>
    </div>}>
    {!outboundMode && isNew && <p className="text-sm text-muted-foreground">添加后不会自动更改默认去向；请在规则或默认去向中选择此连接器。</p>}
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    {nameField}
    <OpenConnectConnectorFields formId={formId} initial={original.openConnect || { server: "" }} connection={original.connection}
      initialDial={{ tcp: original.tcp, sourceAddress: original.sourceAddress, bindInterface: original.bindInterface, connectTimeoutSeconds: original.connectTimeoutSeconds, udpFragment: original.udpFragment, tcpMultiPath: original.tcpMultiPath }}
      onChange={() => { setDirty(true); setError(""); }} onSubmit={(connection, openConnect, dial: ConnectorDialOptions) => {
        if (!active.current || stale()) { setError("策略草稿已改变，请关闭后重新打开连接参数。"); return; }
        if (!connection.host || !Number.isInteger(connection.port) || connection.port < 1 || connection.port > 65535) {
          setError("请填写有效的 HTTPS 服务器地址和端口。"); return;
        }
        if (!!openConnect.username !== !!openConnect.password) { setError("用户名和密码需要同时填写。"); return; }
        const next = { ...program, connectors: program.connectors!.map(item => item.id === connectorId ? {
          ...item, name: outboundMode ? (outboundName.trim() || undefined) : item.name, connection, openConnect, ...dial,
        } : item) };
        const graphReason = connectorGraphError(next.connectors, program.instance.adapterId);
        if (graphReason) { setError(graphReason); return; }
        void applyProgram(next);
      }} />
  </TaskDialog>;
  if (original?.openVpn) return <TaskDialog open size="lg" scrollMode="auto" bodyProps={{ className: "space-y-5" }} title={outboundMode ? (isNew ? "添加 OpenVPN 出站" : "编辑 OpenVPN 出站") : (isNew ? "新增 OpenVPN" : "编辑 OpenVPN")}
    onOpenChange={open => { if (!open && !applying) close(); }} pending={confirming || applying}
    footer={<div className="flex flex-wrap justify-end gap-2">
      <ActionButton variant="outline" onClick={close} disabled={confirming || applying}>取消</ActionButton>
      <ActionButton type="submit" form={formId} pending={applying} disabled={confirming || applying || stale()}>{submitText}</ActionButton>
    </div>}>
    {!outboundMode && isNew && <p className="text-sm text-muted-foreground">新增后不会自动更改默认去向；请在规则或默认去向中选择此连接器，再保存并检查配置。</p>}
    {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
    {nameField}
    <OpenVPNConnectorFields formId={formId} initialConnection={original.connection} initialOptions={original.openVpn} initialDNS={original.openVpnDns}
      onChange={() => { setDirty(true); setError(""); }} onSubmit={(connection, openVpn, openVpnDns) => {
        if (!active.current || stale()) { setError("策略草稿已改变，请关闭后重新打开连接参数。"); return; }
        if (!connection.host || !Number.isInteger(connection.port) || connection.port < 1 || connection.port > 65535) {
          setError("请填写有效的服务器地址和端口。"); return;
        }
        const next = { ...program, connectors: program.connectors!.map(item => item.id === connectorId ? { ...item, name: outboundMode ? (outboundName.trim() || undefined) : item.name, connection, openVpn, openVpnDns, tcp: undefined, sourceAddress: undefined, bindInterface: undefined, connectTimeoutSeconds: undefined, udpFragment: undefined, tlsSessionResumption: undefined, tlsCaPem: undefined, tlsHandshakeTimeoutSeconds: undefined, tlsMinVersion: undefined, tlsMaxVersion: undefined } : item) };
        const graphReason = connectorGraphError(next.connectors, program.instance.adapterId);
        if (graphReason) { setError(graphReason); return; }
        void applyProgram(next);
      }} />
  </TaskDialog>;
  const hasExistingAdvancedDial = Boolean(
    initial.via ||
    initial.tlsMinVersion ||
    initial.tlsMaxVersion ||
    initial.tlsSessionResumption ||
    initial.tlsCaPem ||
    initial.tlsHandshakeTimeoutSeconds ||
    initial.connectTimeoutSeconds ||
    initial.routingMark ||
    initial.udpFragment != null ||
    initial.sourceAddress ||
    initial.ipv4BindAddress ||
    initial.ipv6BindAddress ||
    initial.bindInterface ||
    initial.protectPath ||
    initial.domainResolver ||
    initial.tcpMultiPath ||
    initial.bindAddressNoPort ||
    initial.reuseAddress ||
    initial.networkNamespace ||
    (initial.tcp && Object.values(initial.tcp).some((v) => v !== undefined && v !== false && v !== "")),
  );
  return <TaskDialog open size="lg" scrollMode="auto" bodyProps={{ className: "space-y-5" }} title={outboundMode ? (isNew ? "添加出站" : "编辑出站") : (isNew ? "新增连接器" : "编辑连接参数")} onOpenChange={(open) => { if (!open && !applying) close(); }} pending={confirming || applying}
    footer={<div className="flex flex-wrap justify-end gap-2">
      <ActionButton variant="outline" onClick={close} disabled={confirming || applying}>取消</ActionButton>
      <ActionButton type="submit" form={formId} pending={applying} disabled={!!reason || confirming || applying || stale()}>{submitText}</ActionButton>
    </div>}>
    {!outboundMode && (
      <div className="space-y-1 rounded-lg border bg-muted/30 px-4 py-3">
        <p className="break-all text-sm font-medium">连接器 {connectorId}</p>
        <p className="text-xs text-muted-foreground">{isNew ? "添加后不会自动更改任何默认去向或规则；请选择需要使用此连接器的去向，再保存草稿。" : "采用后会修改所有引用此连接器的规则所使用的连接；保存草稿不会自动应用到核心。"}</p>
      </div>
    )}
    {(reason || error || stale()) && <p role="alert" className="text-sm text-destructive">{reason || error || "策略草稿已改变，请关闭后重新打开连接参数。"}</p>}
    {!reason && original && <AppForm form={form} id={formId} initialValues={initial} disabled={confirming || applying}
      onValuesChange={() => { setDirty(true); setError(""); }}
      onFinish={() => {
        if (!active.current || confirming || applying || stale()) return;
        const draft = form.getFieldsValue(true).connection;
        const connectionDraft = xray && draft?.transport?.type === "ws"
          ? { ...draft, transport: { ...draft.transport, earlyDataHeaderName: draft.transport.maxEarlyData ? "Sec-WebSocket-Protocol" : undefined } }
          : draft;
        const prepared = prepareConnectorConnection(original.connection, connectionDraft);
        if (prepared.error || !prepared.connection) { setError(prepared.error || "请检查连接参数。"); return; }
        const connection = prepared.connection;
        if (["hysteria2", "anytls", "tuic"].includes(connection.protocol) && !singBox) {
          setError("Hysteria2 / AnyTLS 目前仅支持 sing-box。"); return;
        }
        if (prepared.removedFields.length) confirm({ title: "移除不适用的连接参数？", description: `本次协议、安全或传输切换将移除：${prepared.removedFields.join("、")}。其他参数保留。`, confirmLabel: "移除并采用", cancelLabel: "返回编辑" }, () => accept(connection));
        else accept(connection);
      }}>
      {outboundMode && (
        <div className="pb-4">
          <AppField name="name" label="出站名称">
            <Input placeholder="例如 美国家宽 SOCKS5 / 解锁节点" />
          </AppField>
        </div>
      )}
      <ConnectionFields sectioned={!outboundMode} showAddressLegend={!outboundMode} collapseMultiplex={outboundMode} targetCore={program.instance.adapterId.replace(/^routeweaver\//, "")} targetVersion={program.instance.version} directTlsUnavailableReason={directTlsUnavailableReason} anytlsUnavailableReason={anytlsUnavailableReason} anytlsConnector shadowTLSConnector />
      {(() => {
        const trailingContent = hasTrailingConnectorOptions ? (
          <>
            {outboundMode && siblingOutbounds.length > 0 && (
              <AppField name="via" label="经由其他出站（链式拨号，可选）" trigger="onValueChange">
                <ChoiceSelect clearable placeholder="直接拨号（不经由其他出站）" options={siblingOutbounds.map((item) => ({ value: item.id, label: item.name ? `${item.name} (${item.id})` : item.id }))} />
              </AppField>
            )}
      {(supportsNativeTLSOptions(currentConnection) || tlsMin || tlsMax) && (
        <div className="grid gap-3 sm:grid-cols-2">
          <AppField name="tlsMinVersion" label="最低 TLS 版本" trigger="onValueChange">
            <ChoiceSelect clearable placeholder="核心默认" options={connectorTLSVersions} />
          </AppField>
          <AppField name="tlsMaxVersion" label="最高 TLS 版本" trigger="onValueChange" dependencies={["tlsMinVersion"]}
            rules={[{ validator: async (_, value) => {
              const minVer = form.getFieldValue("tlsMinVersion");
              if (minVer && value && minVer > value) throw new Error("最高 TLS 版本须大于或等于最低版本");
            } }]}>
            <ChoiceSelect clearable placeholder="核心默认" options={connectorTLSVersions} />
          </AppField>
        </div>
      )}
      {((xray && supportsNativeTLSOptions(currentConnection)) || sessionResumption || initial.tlsSessionResumption) && (
        <AppField name="tlsSessionResumption" label="TLS 会话恢复" description="使用 Xray 原生 TLS 握手，客户端指纹须留空"
          valuePropName="checked" trigger="onCheckedChange">
          <Switch />
        </AppField>
      )}
      {(supportsNativeTLSOptions(currentConnection) || tlsCA || initial.tlsCaPem) && (
        <AppField name="tlsCaPem" label="上游 CA 证书（PEM）" description="填写后仅信任此 CA">
          <Textarea rows={4} spellCheck={false} placeholder="-----BEGIN CERTIFICATE-----" />
        </AppField>
      )}
      {((singBox && supportsNativeTLSOptions(currentConnection)) || handshakeTimeout || initial.tlsHandshakeTimeoutSeconds) && (
        <AppField name="tlsHandshakeTimeoutSeconds" label="TLS 握手超时（秒）" trigger="onValueChange"
          rules={[{ type: "integer", min: 1, max: 120 }]}>
          <NumericInput min={1} max={120} placeholder="核心默认" />
        </AppField>
      )}
      {(singBox && !currentVia || !!original?.connectTimeoutSeconds) && (
        <AppField name="connectTimeoutSeconds" label="连接超时（秒）" trigger="onValueChange"
          rules={[{ type: "integer", min: 0, max: 2147483647 }]}>
          <NumericInput min={0} max={2147483647} placeholder="核心默认" />
        </AppField>
      )}
      {(supportsRoutingMark || !!original?.routingMark) && (
        <AppField name="routingMark" label="Linux 路由标记" description="仅 Linux 出站有效；需要系统允许设置 SO_MARK。0 表示不设置。" trigger="onValueChange"
          rules={[{ type: "integer", min: 0, max: 4294967295 }]}>
          <NumericInput min={0} max={4294967295} placeholder="不设置" />
        </AppField>
      )}
      {(supportsUDPFragment(currentConnection) || udpFragment != null) && (
        <AppField name="udpFragment" label="UDP 分片" trigger="onValueChange"
          getValueProps={(value?: boolean) => ({ value: value == null ? undefined : String(value) })}
          getValueFromEvent={(value?: string) => value === undefined ? undefined : value === "true"}>
          <ChoiceSelect clearable placeholder="核心默认" options={[
            { value: "true", label: "启用" }, { value: "false", label: "关闭" },
          ]} />
        </AppField>
      )}
      {editableSourceAddress && (
        <AppField name="sourceAddress" label="源 IP 地址" description="填写拨号服务器上的本机地址">
          <Input placeholder="由系统选择" />
        </AppField>
      )}
      {(singBox && !currentVia || !!initial.ipv4BindAddress || !!initial.ipv6BindAddress) && <div className="rounded-lg border bg-muted/20 p-4">
        <FieldSet className="min-w-0 gap-3">
          <FieldLegend variant="label" className="mb-0 font-medium">地址族绑定</FieldLegend>
          <div className="grid gap-3 sm:grid-cols-2">
            <AppField name="ipv4BindAddress" label="IPv4 源地址"><Input placeholder="由系统选择" /></AppField>
            <AppField name="ipv6BindAddress" label="IPv6 源地址"><Input placeholder="由系统选择" /></AppField>
          </div>
        </FieldSet>
      </div>}
      {(singBox && !currentVia || !!initial.protectPath || !!initial.domainResolver) && <div className="rounded-lg border bg-muted/20 p-4">
        <FieldSet className="min-w-0 gap-3">
          <FieldLegend variant="label" className="mb-0 font-medium">DNS 与套接字</FieldLegend>
          <div className="grid gap-3 sm:grid-cols-2">
            <AppField name={["domainResolver", "server"]} label="服务器地址 DNS" description="解析此连接器对端域名时使用的核心 DNS" trigger="onValueChange">
              <ChoiceSelect clearable placeholder="核心系统 DNS" options={[{ value: "rw-system-dns", label: "核心系统 DNS" }]} />
            </AppField>
            <AppField name={["domainResolver", "strategy"]} label="地址解析策略" trigger="onValueChange">
              <ChoiceSelect clearable placeholder="默认" options={["as_is", "prefer_ipv4", "prefer_ipv6", "ipv4_only", "ipv6_only"].map(value => ({ value, label: value }))} />
            </AppField>
            <AppField name={["domainResolver", "timeout"]} label="DNS 查询超时">
              <Input placeholder="核心默认" />
            </AppField>
            <AppField name={["domainResolver", "rewriteTtl"]} label="改写 DNS TTL（秒）" trigger="onValueChange" rules={[{ type: "integer", min: 0, max: 2147483647 }]}>
              <NumericInput min={0} max={2147483647} placeholder="不改写" />
            </AppField>
            <AppField name={["domainResolver", "clientSubnet"]} label="客户端子网（CIDR）">
              <Input placeholder="例如 192.0.2.0/24" />
            </AppField>
            <AppField name={["domainResolver", "disableCache"]} label="关闭 DNS 缓存" valuePropName="checked" trigger="onCheckedChange">
              <Switch />
            </AppField>
            <AppField name={["domainResolver", "disableOptimisticCache"]} label="关闭过期记录预先应答" valuePropName="checked" trigger="onCheckedChange">
              <Switch />
            </AppField>
            <AppField name="protectPath" label="Protect socket 路径" description="目标服务器上的绝对路径">
              <Input placeholder="例如 /run/routeweaver/protect.sock" />
            </AppField>
          </div>
        </FieldSet>
      </div>}
      {singBox && (!currentVia || !!original?.bindInterface) && (
        <AppField name="bindInterface" label="绑定网卡" description="填写拨号服务器上的网卡名称，目标须使用非回环单播 IP"
          rules={[{ validator: async (_, value?: string) => {
            const name = value?.trim();
            if (name && (new TextEncoder().encode(name).length > 15 || name === "." || name === ".." ||
              /[/:\p{White_Space}\p{Cc}]/u.test(name))) {
              throw new Error("请输入有效的网卡名称（如 eth0）");
            }
          } }]}>
          <Input placeholder="由系统选择" />
        </AppField>
      )}
          </>
        ) : null;
        const tcpFields = editableTCP ? (
          <>
              {xray && (<>
                <AppField name={["tcp", "congestion"]} label="拥塞控制算法"
                  rules={[{ pattern: /^[a-z0-9_-]{1,15}$/, message: "请输入有效的内核算法名称" }]}>
                  <Input placeholder="例如 cubic" />
                </AppField>
                <div className="grid gap-3 sm:grid-cols-2">
                  <AppField name={["tcp", "maxSegmentSize"]} label="最大报文段（字节）" trigger="onValueChange"
                    rules={[{ type: "integer", min: 88, max: 32767 }]}>
                    <NumericInput min={88} max={32767} placeholder="核心默认" />
                  </AppField>
                  <AppField name={["tcp", "windowClamp"]} label="接收窗口上限（字节）" trigger="onValueChange"
                    rules={[{ type: "integer", min: 0, max: 2147483647 }]}>
                    <NumericInput min={0} max={2147483647} placeholder="核心默认" />
                  </AppField>
                  <AppField name={["tcp", "userTimeoutMillis"]} label="TCP 用户超时（毫秒）" trigger="onValueChange"
                    rules={[{ type: "integer", min: 0, max: 2147483647 }]}>
                    <NumericInput min={0} max={2147483647} placeholder="核心默认" />
                  </AppField>
                </div>
              </>)}
              <AppField name={["tcp", "fastOpen"]} label="TCP Fast Open" trigger="onValueChange"
                getValueProps={(value?: boolean) => ({ value: value == null ? undefined : String(value) })}
                getValueFromEvent={(value?: string) => value === undefined ? undefined : value === "true"}>
                <ChoiceSelect clearable placeholder="核心默认" options={[
                  { value: "true", label: "启用" }, { value: "false", label: "关闭" },
                ]} />
              </AppField>
              {(singBox && !currentVia || initial.tcpMultiPath) && (
                <AppField name="tcpMultiPath" label="Multipath TCP" description="需要 sing-box 直接拨号，且服务器内核与网络路径支持。" valuePropName="checked" trigger="onCheckedChange">
                  <Switch />
                </AppField>
              )}

              <AppField name={["tcp", "disableKeepAlive"]} label="关闭 TCP Keepalive" valuePropName="checked" trigger="onCheckedChange">
                <Switch />
              </AppField>
              <div className="grid gap-3 sm:grid-cols-2">
                <AppField name={["tcp", "keepAliveIdleSeconds"]} label="Keepalive 空闲时间（秒）" trigger="onValueChange"
                  rules={[{ type: "integer", min: 0, max: 2147483647 }]}>
                  <NumericInput min={0} max={2147483647} placeholder="核心默认" />
                </AppField>
                <AppField name={["tcp", "keepAliveIntervalSeconds"]} label="Keepalive 探测间隔（秒）" trigger="onValueChange"
                  rules={[{ type: "integer", min: 0, max: 2147483647 }]}>
                  <NumericInput min={0} max={2147483647} placeholder="核心默认" />
                </AppField>
              </div>
              {(singBox && !currentVia || initial.bindAddressNoPort || initial.reuseAddress) && <>
                <AppField name="bindAddressNoPort" label="延迟分配本地端口" description="绑定源 IP 时不预留源端口；仅 Linux sing-box 支持。" valuePropName="checked" trigger="onCheckedChange">
                  <Switch />
                </AppField>
                <AppField name="reuseAddress" label="复用本地地址" valuePropName="checked" trigger="onCheckedChange">
                  <Switch />
                </AppField>
              </>}
              {(singBox && !currentVia || initial.networkNamespace) && <AppField name="networkNamespace" label="网络命名空间" description="仅 Linux 支持，填写名称或路径" rules={[{ max: 256, message: "最多输入 256 个字符" }, { pattern: /^[^\x00\r\n]*$/, message: "不能包含换行或空字符" }]}>
                <Input placeholder="当前网络命名空间" />
              </AppField>}
          </>
        ) : null;
        if (outboundMode) {
          if (!trailingContent && !tcpFields) return null;
          return (
            <div className="mt-4 border-t pt-3">
              <Accordion
                type="single"
                collapsible
                defaultValue={hasExistingAdvancedDial ? "dial-advanced" : undefined}
              >
                <AccordionItem value="dial-advanced" className="border-b-0">
                  <AccordionTrigger className="py-2 text-sm font-medium text-muted-foreground hover:text-foreground">
                    高级拨号与网络选项{hasExistingAdvancedDial ? "（已配置）" : "（超时 / 绑卡 / DNS / TCP）"}
                  </AccordionTrigger>
                  <AccordionContent forceMount className="space-y-4 pt-2">
                    {trailingContent}
                    {tcpFields && (
                      <div className="space-y-3 border-t pt-4">
                        <p className="text-xs font-semibold text-muted-foreground">TCP 拨号设置</p>
                        {tcpFields}
                      </div>
                    )}
                  </AccordionContent>
                </AccordionItem>
              </Accordion>
            </div>
          );
        }
        return (
          <>
            {trailingContent && <div className="space-y-4 rounded-lg border bg-card p-5 sm:p-6">{trailingContent}</div>}
            {tcpFields && (
              <div className="rounded-lg border bg-card px-5 py-2 sm:px-6">
                <Accordion type="single" collapsible>
                  <AccordionItem value="tcp" className="border-b-0">
                    <AccordionTrigger>TCP 拨号设置</AccordionTrigger>
                    <AccordionContent forceMount className="space-y-3">
                      {tcpFields}
                    </AccordionContent>
                  </AccordionItem>
                </Accordion>
              </div>
            )}
          </>
        );
      })()}
    </AppForm>}
  </TaskDialog>;
}
