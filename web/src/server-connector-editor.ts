import type { ServerProgram } from "./types";

type Connector = NonNullable<ServerProgram["connectors"]>[number];
export type ConnectorFields = { host: string; port: string; via: string };
const targets: Record<string, string[]> = {
  "routeweaver/managed-xray": ["26.10.31-rw1"],
  "routeweaver/managed-sing-box": ["1.14.4-rw1"],
};
const isSingBoxAdapter = (adapterId: string) =>
  adapterId === "routeweaver/managed-sing-box";

export function supportsWireGuardConnector(instance: ServerProgram["instance"]) {
  return targets[instance.adapterId]?.includes(instance.version) ?? false;
}

export function supportsOpenVPNConnector(instance: ServerProgram["instance"]) {
  return instance.adapterId === "routeweaver/managed-sing-box" && instance.version === "1.14.4-rw1";
}

export const supportsOpenConnectConnector = supportsOpenVPNConnector;
export const supportsTailscaleEndpoint = supportsOpenVPNConnector;

function isPlainTrojan(connector: Connector | undefined) {
  const connection = connector?.connection;
  return connection?.protocol === "trojan" && connection.tls?.enabled && !connection.tls.reality && !connection.tls.fingerprint &&
    (!connection.transport || connection.transport.type === "tcp");
}

export function connectorGraphError(connectors: Connector[], adapterId: string) {
  const ids = new Set<string>();
  for (const connector of connectors) {
    if (typeof connector.id !== "string" || !/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(connector.id) ||
      ["rw-direct", "rw-reject"].includes(connector.id) || ids.has(connector.id))
      return "连接器身份无效或重复，请在完整 JSON 中修正。";
    if (connector.via !== undefined && typeof connector.via !== "string")
      return "上游连接器引用格式无效，请在完整 JSON 中修正。";
    ids.add(connector.id);
  }
  const byId = new Map(connectors.map((connector) => [connector.id, connector]));
  const completed = new Set<string>();
  for (const connector of connectors) {
    if (connector.connection?.protocol === "openconnect" && connector.via) return "OpenConnect 当前只支持直接连接，请移除上游连接器。";
    const visited = new Set<string>();
    let current: Connector | undefined = connector;
    while (current) {
      if (completed.has(current.id)) break;
      if (visited.has(current.id)) return "经由关系形成循环，请选择其他上游连接器。";
      visited.add(current.id);
      if (!current.via) break;
      if (current.wireGuard) return "WireGuard 连接器需要直接拨号";
      const next: Connector | undefined = byId.get(current.via);
      if (!next) return "上游连接器不存在，请在完整 JSON 中修正引用。";
      if ([current.connection?.protocol, next.connection?.protocol].some(protocol => protocol === "hysteria2" || protocol === "tuic"))
        return "Hysteria2 目前只支持直接连接，不能用于连接器之间的中转。";
      if (next.connection?.protocol === "anytls")
        return "AnyTLS 不能作为其他连接器的上游。";
      if (current.connection?.protocol === "anytls") {
        const first = next.via ? byId.get(next.via) : undefined;
        const singleSocks = next.connection?.protocol === "socks" && !next.via;
        const vless = next.connection;
        const singleVless = vless?.protocol === "vless" && !next.via && !vless.flow && !vless.packetEncoding &&
          vless.tls?.enabled && !vless.tls.reality && !vless.tls.fingerprint && (!vless.transport || vless.transport.type === "tcp");
        const trojanPath = isPlainTrojan(next) && (!next.via || (isPlainTrojan(first) && !first?.via));
        if (!isSingBoxAdapter(adapterId) || (!singleSocks && !trojanPath && !singleVless))
          return "此中转组合不支持 AnyTLS，请更换上游连接器。";
      }
      current = next;
    }
    for (const id of visited) completed.add(id);
  }
  return undefined;
}

/** A bounded draft edit, never an application or compiler-validation result. */
export function connectorEditReason(program: ServerProgram, schemaVersion: string, id: string) {
  if (schemaVersion !== "1.0") return "此配置版本请使用完整 JSON 编辑。";
  if (!targets[program.instance.adapterId]?.includes(program.instance.version))
    return "此核心版本不支持连接器表单，请使用完整 JSON。";
  if (program.egress?.length) return "顺序出口请使用完整 JSON 编辑，不能与命名连接器混用。";
  const connectors = program.connectors || [];
  const graphReason = connectorGraphError(connectors, program.instance.adapterId);
  if (graphReason) return graphReason;
  const connector = connectors.find((item) => item.id === id);
  if (!connector) return "连接器不存在，请重新选择。";
  if (connector.wireGuard) return supportsWireGuardConnector(program.instance) ? undefined : "此核心版本不支持 WireGuard";
  if (connector.openVpn) return supportsOpenVPNConnector(program.instance) ? undefined : "此核心版本不支持 OpenVPN endpoint";
  if (connector.connection?.protocol === "openvpn") return "OpenVPN 连接器缺少 endpoint 参数，请在完整 JSON 中修复。";
  if (connector.connection?.protocol === "tailscale") return supportsTailscaleEndpoint(program.instance) && connector.tailscale ? undefined : "Tailscale endpoint 缺少设置或当前核心版本不支持。";
  if (connector.connection?.protocol === "openconnect") return supportsOpenConnectConnector(program.instance) && connector.openConnect ? undefined : "OpenConnect 连接器缺少设置或当前核心版本不支持。";
  if (!connector.connection || !["socks", "socks4", "socks4a", "snell", "ssh", "naive", "shadowtls", "http", "shadowsocks", "vless", "trojan", "vmess", "hysteria2", "anytls", "tuic"].includes(connector.connection.protocol))
    return "此协议尚不支持连接器表单，请使用完整 JSON。";
  if (connector.connection.protocol === "shadowtls" && !isSingBoxAdapter(program.instance.adapterId))
    return "ShadowTLS 需要 sing-box。";
  if (["hysteria2", "anytls", "tuic"].includes(connector.connection.protocol) &&
    !isSingBoxAdapter(program.instance.adapterId))
    return "Hysteria2 / AnyTLS 目前仅支持 sing-box。";
  return undefined;
}

function validHost(host: string) {
  if (typeof host !== "string" || !host || /[\s/\\@?#\[\]]/.test(host)) return false;
  if (!host.includes(":")) return true;
  // URL's IPv6 parser validates the literal; do not replace it with normalized output.
  try { return new URL(`http://[${host}]/`).hostname.startsWith("["); }
  catch { return false; }
}

function connectorDialConflict(connector: Connector | undefined, via: string) {
  if (!via) return undefined;
  if (connector?.bindInterface) return "绑定网卡仅适用于直连，请先清除网卡设置";
  if (connector?.sourceAddress) return "源 IP 地址仅适用于直连，请先清除源 IP 设置";
  if (connector?.connectTimeoutSeconds) return "连接超时仅适用于直连，请先清除连接超时设置";
  if (connector?.udpFragment != null) return "UDP 分片仅适用于直连，请先清除分片设置";
  if (connector?.tcp) return "TCP 拨号设置仅适用于直连，请先清除 TCP 拨号设置";
  return undefined;
}

export function updateServerConnector(
  program: ServerProgram,
  schemaVersion: string,
  id: string,
  fields: ConnectorFields,
): { program?: ServerProgram; error?: string } {
  const reason = connectorEditReason(program, schemaVersion, id);
  if (reason) return { error: reason };
  const dialConflict = connectorDialConflict(program.connectors!.find(item => item.id === id), fields.via);
  if (dialConflict) return { error: dialConflict };
  if (!validHost(fields.host)) return { error: "请输入主机名或 IP 地址，不含网址、空格或端口。" };
  if (!/^[0-9]+$/.test(fields.port) || Number(fields.port) < 1 || Number(fields.port) > 65535)
    return { error: "端口必须是 1 至 65535 的整数。" };
  const connectors = program.connectors!.map((connector) => {
    if (connector.id !== id) return connector;
    const next = { ...connector, connection: { ...connector.connection, host: fields.host, port: Number(fields.port) } };
    // Preserve an explicitly empty saved via unless the user changes it.
    if (fields.via !== (connector.via || "")) {
      if (fields.via) next.via = fields.via;
      else delete next.via;
    }
    return next;
  });
  const error = connectorGraphError(connectors, program.instance.adapterId);
  return error ? { error } : { program: { ...program, connectors } };
}

/** Invalid typed hosts remain in the parent's draft so navigation/save guards see them. */
export function connectorInputError(program: ServerProgram, schemaVersion: string) {
  for (const connector of program.connectors || []) {
    if (
      connector.wireGuard ||
      connector.tailscale ||
      connector.connection?.protocol === "tailscale"
    )
      continue;
    if (
      !connectorEditReason(program, schemaVersion, connector.id) &&
      !validHost(connector.connection?.host ?? "")
    )
      return "连接器地址必须是主机名或 IP 地址，不含网址、空格或端口。";
  }
  return undefined;
}

export function updateServerConnectorVia(program: ServerProgram, schemaVersion: string, id: string, via: string): { program?: ServerProgram; error?: string } {
  const reason = connectorEditReason(program, schemaVersion, id);
  if (reason) return { error: reason };
  const dialConflict = connectorDialConflict(program.connectors!.find(item => item.id === id), via);
  if (dialConflict) return { error: dialConflict };
  const connectors = program.connectors!.map((connector) => {
    if (connector.id !== id || via === (connector.via || "")) return connector;
    const next = { ...connector };
    if (via) next.via = via;
    else delete next.via;
    return next;
  });
  const error = connectorGraphError(connectors, program.instance.adapterId);
  return error ? { error } : { program: { ...program, connectors } };
}

/** Candidates depending on this connector cannot become its upstream. */
export function connectorViaChoices(program: ServerProgram, id: string) {
  const dependents = new Map<string, string[]>();
  for (const connector of program.connectors || []) {
    if (connector.via) dependents.set(connector.via, [...(dependents.get(connector.via) || []), connector.id]);
  }
  const blocked = new Set<string>([id]);
  const queue = [id];
  for (let index = 0; index < queue.length; index++) {
    for (const dependent of dependents.get(queue[index]) || []) {
      if (!blocked.has(dependent)) { blocked.add(dependent); queue.push(dependent); }
    }
  }
  const selected = program.connectors?.find(item => item.id === id);
  return (program.connectors || []).map((connector) => {
    const reason = selected?.connection?.protocol === "openconnect" ? "OpenConnect 当前只支持直接连接" : connectorDialConflict(selected, connector.id) || (blocked.has(connector.id) ? "会形成连接器循环" : connectorGraphError(
      (program.connectors || []).map(item => item.id === id ? { ...item, via: connector.id } : item), program.instance.adapterId));
    return { value: connector.id, label: connector.id, disabled: !!reason, description: reason };
  });
}
