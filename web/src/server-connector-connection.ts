import { normalizeProtocolOptions } from "./connection-protocol-options";
import { operationalInteger } from "./OperationalIntegerInput";
import type { Connection } from "./types";

type RecordValue = Record<string, unknown>;
export type ConnectorConnectionDraft = Omit<Connection, "port"> & { port: number | string };
const connectionKeys = ["shadowTlsVersion", "naiveQuic", "naiveQuicCongestionControl", "naiveHeaders", "naiveHeaderRows", "naiveConcurrency", "naiveReceiveWindow", "naiveQuicSessionReceiveWindow", "snell", "host", "port", "protocol", "username", "password", "method", "uuid", "flow", "packetEncoding", "vmessSecurity", "tls", "transport", "hysteria2", "tuic", "multiplex", "udpOverTcpVersion", "sshHostKey", "sshPrivateKey", "sshPrivateKeyPassphrase", "sshAlgorithms"];
const tlsKeys = ["enabled", "serverName", "fingerprint", "alpn", "reality", "echConfig", "fragment", "fragmentFallbackDelay", "recordFragment", "kernelTx", "kernelRx", "spoof", "spoofMethod"];
const tlsAdvancedKeys = ["fragment", "fragmentFallbackDelay", "recordFragment", "kernelTx", "kernelRx", "spoof", "spoofMethod"] as const;
const fieldLabels: Record<string, string> = { uuid: "UUID", flow: "VLESS 流控", packetEncoding: "数据包编码", tls: "TLS 参数", transport: "传输参数", path: "传输路径", host: "传输 Host", serviceName: "gRPC 服务名", headers: "请求头", authority: "gRPC authority", httpIdleTimeoutSeconds: "HTTP 空闲超时", httpPingTimeoutSeconds: "HTTP 探测超时", fragment: "TLS 分片", fragmentFallbackDelay: "TLS 分片回退延迟", recordFragment: "TLS 记录层分片", kernelTx: "kTLS TX", kernelRx: "kTLS RX", spoof: "TLS 伪装域名", spoofMethod: "TLS 伪装模式" };
const rawHTTPKeys = ["tcpHttpHeader", "tcpHttpPath", "tcpHttpMethod", "tcpHttpRequestHeaderValues"];
const transportKeys = ["type", "path", "host", "serviceName", "headers", ...rawHTTPKeys, "authority", "mode", "headerRows", "rawHTTPHeaderRows", "maxEarlyData", "earlyDataHeaderName", "grpcKeepalive", "grpcMultiMode", "httpHosts", "httpMethod", "httpIdleTimeoutSeconds", "httpPingTimeoutSeconds", "mkcp", "xhttpMultiplex", "xhttpPaddingBytes", "xhttpUplinkHttpMethod", "xhttpMaxEachPostBytes", "xhttpMinPostsIntervalMs", "xhttpStreamUpServerSecs", "xhttpMaxBufferedPosts", "xhttpNoGrpcHeader", "xhttpNoSseHeader", "xhttpPaddingObfsMode", "xhttpPaddingKey", "xhttpPaddingHeader", "xhttpPaddingPlacement", "xhttpPaddingMethod", "xhttpServerMaxHeaderBytes", "xhttpSessionIDPlacement", "xhttpSessionIDKey", "xhttpSessionIDTable", "xhttpSessionIDLength", "xhttpSeqPlacement", "xhttpSeqKey", "xhttpUplinkDataPlacement", "xhttpUplinkDataKey", "xhttpUplinkChunkSize"];
function isRecord(value: unknown): value is Record<string, unknown> {
  return !!value && typeof value === "object" && !Array.isArray(value);
}
function connectionShapeReason(value: unknown, allowHeaderRows: boolean): string | undefined {
  const reason = "安全或传输参数的结构不能由此表单无损编辑，请在完整 JSON 中检查。";
  if (!isRecord(value)) return reason;
  const strings = (record: Record<string, unknown>, keys: string[]) => keys.every((key) => record[key] === undefined || typeof record[key] === "string");
  if (value.naiveHeaders !== undefined && (!isRecord(value.naiveHeaders) || Object.values(value.naiveHeaders).some(item => typeof item !== "string"))) return reason;
  if (value.naiveHeaderRows !== undefined && (!allowHeaderRows || !Array.isArray(value.naiveHeaderRows) ||
    value.naiveHeaderRows.some(row => !isRecord(row) || typeof row.name !== "string" || (row.value !== undefined && typeof row.value !== "string")))) return reason;
  if (value.sshAlgorithms !== undefined) {
    if (!isRecord(value.sshAlgorithms) || !strings(value.sshAlgorithms, ["clientVersion"])) return reason;
    for (const key of ["hostKeyAlgorithms", "ciphers", "macs", "keyExchanges"]) {
      const list = value.sshAlgorithms[key];
      if (list !== undefined && (!Array.isArray(list) || list.some(item => typeof item !== "string"))) return reason;
    }
  }
  if (value.hysteria2 !== undefined) {
    if (!isRecord(value.hysteria2)) return reason;
    const h=value.hysteria2;
    if (h.obfs!==undefined && (!isRecord(h.obfs) || !strings(h.obfs,["type","password"]))) return reason;
    if (h.serverPorts!==undefined && (!Array.isArray(h.serverPorts) || h.serverPorts.some(v=>typeof v!=="string"))) return reason;
  }
  if (value.tuic!==undefined && (!isRecord(value.tuic) || !strings(value.tuic,["congestionControl","udpRelayMode"]))) return reason;
  if (value.multiplex !== undefined) {
    if (!isRecord(value.multiplex) || typeof value.multiplex.enabled !== "boolean" ||
        !strings(value.multiplex, ["protocol"]) ||
        Object.keys(value.multiplex).some(key => !["enabled", "protocol", "padding", "maxConnections", "minStreams", "maxStreams", "brutal"].includes(key)))
      return reason;
    const brutal = value.multiplex.brutal;
    if (brutal !== undefined && (!isRecord(brutal) || Object.keys(brutal).some(key => !["upMbps", "downMbps"].includes(key))))
      return reason;
  }
  if (value.tls !== undefined) {
    if (!isRecord(value.tls)) return reason;
    const tls = value.tls;
    if ((tls.enabled !== undefined && typeof tls.enabled !== "boolean") || !strings(tls, ["serverName", "fingerprint", "echConfig"])) return reason;
    if (tls.alpn !== undefined && (!Array.isArray(tls.alpn) || tls.alpn.some((item) => typeof item !== "string"))) return reason;
    if (tls.reality !== undefined && (!isRecord(tls.reality) || !strings(tls.reality, ["publicKey", "shortId"]))) return reason;
  }
  if (value.transport !== undefined) {
    if (!isRecord(value.transport)) return reason;
    const transport = value.transport;
    if (!strings(transport, ["type", "path", "host", "serviceName", "authority", "mode"])) return reason;
    if (!strings(transport, ["tcpHttpPath", "tcpHttpMethod"]) ||
      (transport.tcpHttpHeader !== undefined && typeof transport.tcpHttpHeader !== "boolean")) return reason;
    if (transport.tcpHttpRequestHeaderValues !== undefined && (!isRecord(transport.tcpHttpRequestHeaderValues) ||
      Object.values(transport.tcpHttpRequestHeaderValues).some((values) => !Array.isArray(values) || values.some(value => typeof value !== "string")))) return reason;
    if (transport.grpcMultiMode !== undefined && typeof transport.grpcMultiMode !== "boolean") return reason;
    if (transport.headers !== undefined && (!isRecord(transport.headers) || Object.values(transport.headers).some((header) => typeof header !== "string"))) return reason;
    for (const key of ["headerRows", "rawHTTPHeaderRows"]) {
      if (!Object.prototype.hasOwnProperty.call(transport, key)) continue;
      if (!allowHeaderRows) return "连接器含有与请求头表单冲突的扩展参数，请在完整 JSON 中编辑。";
      const rows = transport[key];
      if (!Array.isArray(rows) || rows.some((row) => !isRecord(row) || typeof row.name !== "string" || typeof row.value !== "string")) return reason;
    }
  }
  return undefined;
}

/** Read-only gate for source shapes that ConnectionFields would otherwise coerce. */
export function connectorConnectionShapeReason(connection: unknown): string | undefined {
  return connectionShapeReason(connection, false);
}

function unknownKeys(value: object | undefined, keys: string[]) {
  return !!value && Object.keys(value).some((key) => !keys.includes(key));
}

function preserveUnknown<T extends object>(original: object | undefined, draft: T, known: string[]): T {
  const next = { ...draft };
  for (const [key, value] of Object.entries(original || {})) {
    if (!known.includes(key)) Object.defineProperty(next, key, { value, enumerable: true, configurable: true, writable: true });
  }
  return next;
}

/** Converts only explicit form decisions, preserving untouched nested metadata. */
export function prepareConnectorConnection(original: Connection, draft: ConnectorConnectionDraft): {
  connection?: Connection;
  removedFields: string[];
  error?: string;
} {
  const removedFields: string[] = [];
  const fail = (error: string) => ({ error, removedFields: [] });
  const shapeReason = connectorConnectionShapeReason(original) || connectionShapeReason(draft, true);
  if (shapeReason) return fail(shapeReason);
  const port = operationalInteger(draft.port, 1, 65535);
  if (port === undefined) return fail("端口范围为 1–65535，且必须是整数。");
  if (typeof draft.host !== "string" || !draft.host || /[\s/\\@?#\[\]]/.test(draft.host)) return fail("地址必须是主机名或 IP，不能是网址。");
  if (draft.host.includes(":")) {
    try { new URL(`http://[${draft.host}]/`); } catch { return fail("请输入有效的 IP 地址，不要附加端口。"); }
  }
  if (!["socks", "socks4", "socks4a", "snell", "ssh", "naive", "shadowtls", "http", "shadowsocks", "vless", "vmess", "trojan", "hysteria2", "anytls", "tuic", "openconnect"].includes(draft.protocol)) return fail("此协议请使用完整 JSON 编辑。");
  const next = preserveUnknown(original, { ...original, ...draft, port }, connectionKeys) as Connection;
  if (next.tls) {
    next.tls = preserveUnknown(original.tls, next.tls, tlsKeys);
    if (next.tls.reality) next.tls.reality = preserveUnknown(original.tls?.reality, next.tls.reality, ["publicKey", "shortId"]);
  }
  if (next.transport) next.transport = preserveUnknown(original.transport, next.transport, transportKeys);
  const remove = (object: object, key: string, label: string) => {
    const record = object as RecordValue;
    if (key !== "headerRows" && key !== "rawHTTPHeaderRows" && record[key] !== undefined && record[key] !== "") removedFields.push(label);
    delete record[key];
  };
  const protocolChanged = original.protocol !== draft.protocol;
  const transportChanged = (original.transport?.type || "tcp") !== (next.transport?.type || "tcp");
  const unknownSecurity = unknownKeys(original.tls, tlsKeys) || unknownKeys(original.tls?.reality, ["publicKey", "shortId"]);
  const tlsDisabled = original.tls?.enabled && Object.prototype.hasOwnProperty.call(draft, "tls") && !draft.tls?.enabled;
  const tlsRemoved = !!original.tls && !next.tls;
  const transportRemoved = !!original.transport && !next.transport;
  if (tlsRemoved && unknownSecurity) return fail("TLS 含有扩展参数，无法安全移除；请使用完整 JSON。");
  if (transportRemoved && unknownKeys(original.transport, transportKeys)) return fail("传输设置含有扩展参数，无法安全移除；请使用完整 JSON。");
  if (tlsRemoved) removedFields.push("TLS 参数");
  if (transportRemoved) removedFields.push("传输参数");
  if (protocolChanged && unknownKeys(original, connectionKeys)) return fail("连接中含有扩展参数，无法安全切换协议；请在完整 JSON 中处理这些参数。");
  if (transportChanged && unknownKeys(original.transport, transportKeys)) return fail("传输设置含有扩展参数，无法安全切换传输方式；请使用完整 JSON。");
  if (tlsDisabled && unknownSecurity) return fail("TLS 含有扩展参数，无法安全关闭；请使用完整 JSON。");
  // SecurityModePicker intentionally clears REALITY when switching to ordinary TLS.
  if (original.tls?.reality && !next.tls?.reality) {
    if (unknownKeys(original.tls.reality, ["publicKey", "shortId"])) return fail("REALITY 含有扩展参数，无法安全移除；请使用完整 JSON。");
    removedFields.push("REALITY 参数");
  }
  if (protocolChanged) {
    if (next.protocol !== "shadowtls") remove(next, "shadowTlsVersion", "ShadowTLS 版本");
    if (next.protocol === "shadowtls") {
      remove(next, "method", "加密方法");
      remove(next, "username", "用户名");
      remove(next, "multiplex", "多路复用");
      remove(next, "udpOverTcpVersion", "UDP over TCP");
      if (next.tls) {
        remove(next.tls, "fingerprint", "客户端指纹");
        remove(next.tls, "alpn", "ALPN");
        remove(next.tls, "reality", "REALITY 参数");
      }
    }
    if (next.protocol !== "naive") {
      remove(next, "naiveQuic", "Naive QUIC");
      remove(next, "naiveQuicCongestionControl", "Naive 拥塞控制");
      remove(next, "naiveHeaders", "Naive 额外请求头");
      remove(next, "naiveConcurrency", "Naive 并发隧道数");
      remove(next, "naiveReceiveWindow", "Naive 接收窗口");
      remove(next, "naiveQuicSessionReceiveWindow", "Naive QUIC 会话接收窗口");
    }
    if (next.protocol !== "snell") remove(next, "snell", "Snell 参数");
    if (next.protocol !== "ssh") {
      remove(next, "sshAlgorithms", "SSH 高级选项");
      remove(next, "sshHostKey", "SSH 主机公钥");
      remove(next, "sshPrivateKey", "SSH 私钥");
      remove(next, "sshPrivateKeyPassphrase", "SSH 私钥口令");
    }
    if (next.protocol !== "hysteria2") remove(next, "hysteria2", "Hysteria2 参数");
    if (next.protocol !== "tuic") remove(next, "tuic", "TUIC 参数");
    if (next.tls && !["naive", "vless", "vmess", "trojan"].includes(next.protocol)) remove(next.tls, "echConfig", "ECH 公开配置");
    const secured = ["vless", "vmess", "trojan", "hysteria2", "anytls", "tuic"].includes(next.protocol);
    if (!secured) {
      if (unknownSecurity || unknownKeys(next.transport, transportKeys)) return fail("安全或传输设置含有扩展参数，无法安全切换此协议；请使用完整 JSON。");
      for (const key of ["uuid", "flow", "packetEncoding", ...(["http", "naive", "shadowtls"].includes(next.protocol) ? [] : ["tls"]), "transport"]) remove(next, key, fieldLabels[key] || key);
    } else {
      remove(next, "username", "用户名"); remove(next, "method", "加密方法");
      if (!["trojan", "hysteria2", "anytls", "tuic"].includes(next.protocol)) remove(next, "password", "密码");
      if (next.protocol !== "vless") { remove(next, "flow", "VLESS 流控"); remove(next, "packetEncoding", "数据包编码"); }
      if (["trojan", "hysteria2", "anytls"].includes(next.protocol)) remove(next, "uuid", "UUID");
      if (next.protocol !== "vless" && next.tls?.reality) {
        if (unknownKeys(next.tls.reality, ["publicKey", "shortId"])) return fail("REALITY 含有扩展参数，无法安全切换协议；请使用完整 JSON。");
        remove(next.tls, "reality", "REALITY 参数");
      }
    }
    if (["socks", "socks4", "socks4a", "shadowsocks", "ssh", "snell", "naive", "shadowtls", "hysteria", "hysteria2", "tuic", "masque"].includes(next.protocol) && next.tls) {
      for (const key of tlsAdvancedKeys) remove(next.tls, key, fieldLabels[key]);
    }
    if (next.protocol !== "vmess") remove(next, "vmessSecurity", "VMess 加密");
    if (["socks", "socks4", "socks4a", "ssh", "http"].includes(next.protocol)) remove(next, "method", "加密方法");
    if (["socks4", "socks4a"].includes(next.protocol)) remove(next, "password", "密码");
    if (next.protocol === "shadowsocks") remove(next, "username", "用户名");
  }
  if (tlsDisabled && next.tls) remove(next, "tls", "TLS 参数");
  if (!original.tls?.reality && next.tls?.reality) {
    remove(next.tls, "spoof", fieldLabels.spoof);
    remove(next.tls, "spoofMethod", fieldLabels.spoofMethod);
  }
  if (transportChanged && next.transport) {
    const allowed = next.transport.type === "tcp" ? ["type", ...rawHTTPKeys, "headers", "rawHTTPHeaderRows"] : next.transport.type === "quic" ? ["type"] : next.transport.type === "mkcp" ? ["type", "mkcp"] : next.transport.type === "xhttp" ? ["type", "path", "host", "mode", "headers", "headerRows", "xhttpMultiplex", "xhttpPaddingBytes", "xhttpUplinkHttpMethod", "xhttpMaxEachPostBytes", "xhttpMinPostsIntervalMs", "xhttpStreamUpServerSecs", "xhttpMaxBufferedPosts", "xhttpNoGrpcHeader", "xhttpNoSseHeader", "xhttpPaddingObfsMode", "xhttpPaddingKey", "xhttpPaddingHeader", "xhttpPaddingPlacement", "xhttpPaddingMethod", "xhttpServerMaxHeaderBytes", "xhttpSessionIDPlacement", "xhttpSessionIDKey", "xhttpSessionIDTable", "xhttpSessionIDLength", "xhttpSeqPlacement", "xhttpSeqKey", "xhttpUplinkDataPlacement", "xhttpUplinkDataKey", "xhttpUplinkChunkSize"] : next.transport.type === "grpc" ? ["type", "serviceName", "authority", "grpcKeepalive", "grpcMultiMode"] : ["type", "path", "host", "headers", "headerRows", ...(next.transport.type === "ws" ? ["maxEarlyData", "earlyDataHeaderName"] : []), ...(next.transport.type === "http" ? ["httpHosts", "httpMethod", "httpIdleTimeoutSeconds", "httpPingTimeoutSeconds"] : [])];
    for (const key of transportKeys) if (!allowed.includes(key)) remove(next.transport, key, fieldLabels[key] || key);
    if (["quic", "mkcp", "xhttp"].includes(next.transport.type) && next.tls) {
      for (const key of tlsAdvancedKeys) remove(next.tls, key, fieldLabels[key]);
    }
  }
  // Header rows are UI state, not a transport extension or exported credential store.
  type HeaderRow = { name: string; value: string };
  const transport = next.transport as (NonNullable<Connection["transport"]> & { headerRows?: HeaderRow[]; rawHTTPHeaderRows?: HeaderRow[] }) | undefined;
  const rawHTTP = transport?.type === "tcp" && transport.tcpHttpHeader;
  if (transport?.type === "tcp" && !rawHTTP) {
    delete transport.tcpHttpHeader;
    for (const key of [...rawHTTPKeys.slice(1), "headers", "headerRows", "rawHTTPHeaderRows"]) remove(transport, key, fieldLabels[key] || "TCP Raw HTTP 设置");
  }
  const headerRows = rawHTTP ? transport?.rawHTTPHeaderRows : transport?.headerRows;
  if (transport && headerRows) {
    const headers: Record<string, string> = {};
    for (const row of headerRows) {
      if (!row.name || row.name.trim() !== row.name || /[\r\n]/.test(row.name) || (rawHTTP ? /\r/.test(row.value) : /[\r\n]/.test(row.value)) || Object.keys(headers).some((key) => key.toLowerCase() === row.name.toLowerCase()))
        return fail("请求头名称不能留空、重复或包含空格边界与换行。");
      Object.defineProperty(headers, row.name, { value: row.value, enumerable: true, configurable: true, writable: true });
    }
    if (rawHTTP) delete transport.tcpHttpRequestHeaderValues;
    if (rawHTTP && Object.values(headers).some(value => value.includes("\n"))) {
      transport.tcpHttpRequestHeaderValues = Object.fromEntries(Object.entries(headers).map(([name, value]) => [name, value.split("\n")]));
      delete transport.headers;
    } else if (Object.keys(headers).length || original.transport?.headers !== undefined) {
      transport.headers = headers;
    } else delete transport.headers;
  }
  if (transport) {
    delete transport.headerRows;
    delete transport.rawHTTPHeaderRows;
  }
  const keepalive = next.transport?.grpcKeepalive;
  if (next.transport && keepalive && !keepalive.idleSeconds && !keepalive.timeoutSeconds && !keepalive.permitWithoutStream) {
    delete next.transport.grpcKeepalive;
  }
  return { connection: normalizeProtocolOptions(next), removedFields: [...new Set(removedFields)] };
}
