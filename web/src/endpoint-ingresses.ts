import type { EndpointIngress, ManagedEndpoint } from "./types";

export const DEFAULT_ENDPOINT_INGRESS_ID = "default";

export interface EffectiveEndpointIngress {
  id: string;
  name: string;
  builtin: boolean;
  host: string;
  port: number;
  tlsMode: "inherit" | "edge";
  serverName?: string;
  transportHost?: string;
}

export function isLoopbackListenHost(host?: string): boolean {
  const trimmed = (host || "").trim().toLowerCase();
  if (!trimmed) return false;
  return (
    trimmed === "localhost" ||
    trimmed === "::1" ||
    trimmed === "[::1]" ||
    trimmed === "127.0.0.1" ||
    trimmed.startsWith("127.")
  );
}

export function isWildcardListenHost(host?: string): boolean {
  const trimmed = (host || "").trim();
  return !trimmed || trimmed === "0.0.0.0" || trimmed === "::" || trimmed === "[::]";
}

export function defaultEndpointDialHost(
  listenHost?: string,
  serverAddress?: string,
): string {
  const trimmedListen = (listenHost || "").trim();
  const trimmedServer = (serverAddress || "").trim();
  if (!isWildcardListenHost(trimmedListen)) {
    if (
      isLoopbackListenHost(trimmedListen) &&
      trimmedServer !== "" &&
      !isLoopbackListenHost(trimmedServer)
    ) {
      return trimmedServer;
    }
    return trimmedListen;
  }
  return trimmedServer;
}

export function endpointHasDefaultIngress(
  endpoint: Pick<ManagedEndpoint, "disableDefaultIngress" | "connection">,
  serverAddress?: string,
): boolean {
  if (endpoint.disableDefaultIngress) return false;
  const trimmedServer = (serverAddress || "").trim();
  if (
    isLoopbackListenHost(endpoint.connection.host) &&
    trimmedServer !== "" &&
    !isLoopbackListenHost(trimmedServer)
  ) {
    return false;
  }
  return true;
}

export function listEffectiveEndpointIngresses(
  endpoint?: ManagedEndpoint,
  serverAddress?: string,
): EffectiveEndpointIngress[] {
  if (!endpoint) return [];
  const defaultHost = defaultEndpointDialHost(
    endpoint.connection.host,
    serverAddress,
  );
  const out: EffectiveEndpointIngress[] = [];
  if (endpointHasDefaultIngress(endpoint, serverAddress)) {
    out.push({
      id: DEFAULT_ENDPOINT_INGRESS_ID,
      name: "默认直连",
      builtin: true,
      host: defaultHost,
      port: endpoint.connection.port,
      tlsMode: "inherit",
    });
  }
  for (const ing of endpoint.ingresses || []) {
    const host = (ing.host || "").trim() || defaultHost;
    const port = ing.port && ing.port > 0 ? ing.port : endpoint.connection.port;
    const tlsMode: "inherit" | "edge" =
      ing.tlsMode === "edge" ? "edge" : "inherit";
    const name =
      (ing.name || "").trim() ||
      (host && port > 0 ? `${host}:${port}` : ing.id);
    out.push({
      id: ing.id,
      name,
      builtin: false,
      host,
      port,
      tlsMode,
      serverName: ing.serverName?.trim() || undefined,
      transportHost: ing.transportHost?.trim() || undefined,
    });
  }
  return out;
}

export function resolveDefaultIngressIdForSelection(
  ingresses: EffectiveEndpointIngress[],
  currentIngressId?: string,
): string {
  if (
    currentIngressId &&
    ingresses.some((item) => item.id === currentIngressId)
  ) {
    return currentIngressId;
  }
  if (ingresses.length === 1) {
    return ingresses[0].id;
  }
  const builtin = ingresses.find(
    (item) => item.id === DEFAULT_ENDPOINT_INGRESS_ID,
  );
  if (builtin) return builtin.id;
  return ingresses[0]?.id || "";
}

export function formatEffectiveIngressLabel(
  ing: EffectiveEndpointIngress,
): string {
  const addr = ing.host
    ? `${ing.host}:${ing.port}`
    : `未填写服务器地址:${ing.port}`;
  const tags: string[] = [];
  if (ing.tlsMode === "edge") tags.push("边缘 TLS");
  if (ing.transportHost) tags.push(`Host: ${ing.transportHost}`);
  const suffix = tags.length > 0 ? ` / ${tags.join(" / ")}` : "";
  if (ing.builtin) {
    return `默认直连 (${addr})`;
  }
  if (ing.name === `${ing.host}:${ing.port}` || ing.name === ing.host) {
    return `${addr}${suffix ? ` (${tags.join(" / ")})` : ""}`;
  }
  return `${ing.name} (${addr}${suffix})`;
}

export function endpointSupportsEdgeTLS(
  protocol?: string,
  hasReality?: boolean,
  hasShadowTls?: boolean,
): boolean {
  if (!protocol) return true;
  if (["hysteria", "hysteria2", "tuic"].includes(protocol)) return false;
  if (hasReality || hasShadowTls) return false;
  return true;
}

export function endpointSupportsTransportHost(
  transportType?: string,
  tcpHttpHeader?: boolean,
): boolean {
  if (!transportType) return false;
  if (["ws", "httpupgrade", "xhttp", "http"].includes(transportType)) {
    return true;
  }
  return transportType === "tcp" && Boolean(tcpHttpHeader);
}

export function sanitizeEndpointIngresses(
  rawList: EndpointIngress[] | undefined,
  allowEdgeTLS: boolean,
  allowTransportHost: boolean,
): EndpointIngress[] | undefined {
  if (!Array.isArray(rawList) || rawList.length === 0) return undefined;
  const cleaned = rawList
    .filter((item) => item && typeof item === "object")
    .map((item) => {
      const id = (item.id || "").trim();
      const name = (item.name || "").trim();
      const host = (item.host || "").trim();
      const portNum = item.port ? Number(item.port) : 0;
      const tlsMode =
        allowEdgeTLS && item.tlsMode === "edge" ? ("edge" as const) : undefined;
      const serverName = (item.serverName || "").trim();
      const transportHost = allowTransportHost
        ? (item.transportHost || "").trim()
        : "";
      return {
        id,
        ...(name ? { name } : {}),
        ...(host ? { host } : {}),
        ...(Number.isInteger(portNum) && portNum > 0 ? { port: portNum } : {}),
        ...(tlsMode ? { tlsMode } : {}),
        ...(serverName ? { serverName } : {}),
        ...(transportHost ? { transportHost } : {}),
      };
    })
    .filter((item) => item.id !== "");
  return cleaned.length > 0 ? cleaned : undefined;
}
