import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight } from "lucide-react";
import { useEffect, useState } from "react";
import { toast } from "sonner";
import { request } from "./api";
import { useUnsavedChanges } from "./navigation";
import { ErrorNotice, Section } from "./components";
import { newID } from "./model";
import type {
  AgentState,
  CoreInstance,
  NodeRecord,
  ServerProgram,
} from "./types";

export type CoreOutboundConnector = NonNullable<ServerProgram["connectors"]>[number];

function connectorProtocolLabel(c: CoreOutboundConnector): string {
  if (c.wireGuard) return "WireGuard";
  if (c.openVpn) return "OpenVPN";
  if (c.openConnect) return "OpenConnect";
  if (c.tailscale) return "Tailscale";
  return (c.connection?.protocol || "proxy").toUpperCase();
}

function connectorAddressSummary(c: CoreOutboundConnector): string {
  if (c.wireGuard) {
    const first = c.wireGuard.peers?.[0]?.endpoint;
    return first || `${c.wireGuard.peers?.length || 0} 个对端`;
  }
  if (c.openVpn) {
    return c.connection?.host && c.connection?.port
      ? `${c.connection.host}:${c.connection.port}`
      : "OpenVPN";
  }
  if (c.openConnect) {
    return (
      c.openConnect.server ||
      (c.connection?.host && c.connection?.port
        ? `${c.connection.host}:${c.connection.port}`
        : "OpenConnect")
    );
  }
  if (c.tailscale) {
    return c.tailscale.hostname || "Tailnet";
  }
  if (c.connection?.host && c.connection?.port) {
    return `${c.connection.host}:${c.connection.port}`;
  }
  return "未设置地址";
}

export function nodeProtocolLabel(n: NodeRecord): string {
  if (n.outbound) return connectorProtocolLabel(n.outbound);
  return (n.protocol || "proxy").toUpperCase();
}

export function nodeAddressSummary(n: NodeRecord): string {
  if (n.outbound) return connectorAddressSummary(n.outbound);
  if (n.host && n.port) return `${n.host}:${n.port}`;
  return "未设置地址";
}

export function createTemplateNodeConnector(
  kind: "proxy" | "wireguard" | "openvpn" | "openconnect" | "tailscale",
): CoreOutboundConnector {
  const id = newID("node");
  if (kind === "wireguard") {
    return {
      id,
      name: "WireGuard 出站目标",
      connection: { protocol: "wireguard", host: "", port: 51820 },
      wireGuard: {
        privateKey: "",
        addresses: ["10.66.0.2/32"],
        peers: [{ endpoint: "", publicKey: "", allowedIPs: ["0.0.0.0/0", "::/0"] }],
      },
    };
  }
  if (kind === "openvpn") {
    return {
      id,
      name: "OpenVPN 出站目标",
      connection: { protocol: "openvpn", host: "", port: 1194 },
      openVpn: {
        mode: "tls",
        network: "udp",
      },
    };
  }
  if (kind === "openconnect") {
    return {
      id,
      name: "OpenConnect 出站目标",
      connection: { protocol: "openconnect", host: "", port: 443 },
      openConnect: { server: "" },
    };
  }
  if (kind === "tailscale") {
    return {
      id,
      name: "Tailscale 出站目标",
      connection: { protocol: "tailscale", host: "tailscale.internal", port: 41641 },
      tailscale: {
        hostname: "routeweaver-exit",
        acceptRoutes: true,
      },
    };
  }
  return {
    id,
    name: "外部代理目标",
    connection: {
      protocol: "socks",
      host: "",
      port: 1080,
    },
  };
}

export function buildNodeDialogProgram(
  connectors: CoreOutboundConnector[],
  targetCore?: CoreInstance,
): ServerProgram {
  const effectiveCore: CoreInstance = targetCore || {
    id: "global-node-editor",
    name: "全局外部出站目标",
    hostId: "global",
    adapterId: "routeweaver/managed-sing-box",
    version: "1.14.4-rw1",
  };
  return {
    instance: effectiveCore,
    listener: {
      id: "virtual_node_editor_listener",
      instanceId: effectiveCore.id,
      name: "全局外部出站目标",
      connection: { protocol: "vless", host: "0.0.0.0", port: 443 },
    },
    egress: [],
    rules: [],
    resources: [],
    defaultAction: { kind: "direct" },
    connectors,
  };
}

export function nodeFromConnector(
  connector: CoreOutboundConnector,
  existing?: NodeRecord,
): NodeRecord {
  const protocol = connector.wireGuard
    ? "wireguard"
    : connector.openVpn
      ? "openvpn"
      : connector.openConnect
        ? "openconnect"
        : connector.tailscale
          ? "tailscale"
          : connector.connection?.protocol || "socks";
  let host = connector.connection?.host || "";
  let port = connector.connection?.port || 0;
  if (connector.wireGuard?.peers?.[0]?.endpoint) {
    const ep = connector.wireGuard.peers[0].endpoint;
    const idx = ep.lastIndexOf(":");
    if (idx > 0) {
      host = ep.slice(0, idx).replace(/^\[|\]$/g, "");
      port = Number(ep.slice(idx + 1)) || 51820;
    }
  } else if (connector.openVpn) {
    host = connector.connection?.host || "";
    port = connector.connection?.port || 1194;
  } else if (connector.openConnect) {
    host = connector.openConnect.server || connector.connection?.host || "";
    port = connector.connection?.port || 443;
  } else if (connector.tailscale) {
    host = connector.tailscale.hostname || "tailscale.internal";
    port = 41641;
  }
  const cleanName = connector.name?.trim() || existing?.name || connector.id;
  return {
    ...(existing || {}),
    id: connector.id,
    name: cleanName,
    protocol,
    host,
    port,
    outbound: { ...connector, id: connector.id, name: cleanName },
  };
}

const xrayDomainStrategies = [
  { value: "", label: "跟随核心默认" },
  { value: "AsIs", label: "AsIs（原样发送域名）" },
  { value: "UseIP", label: "UseIP（先解析 IP 再直连）" },
  { value: "UseIPv4", label: "UseIPv4（优先 IPv4）" },
  { value: "UseIPv6", label: "UseIPv6（优先 IPv6）" },
  { value: "UseIPv4v6", label: "UseIPv4v6（IPv4 回退 IPv6）" },
  { value: "UseIPv6v4", label: "UseIPv6v4（IPv6 回退 IPv4）" },
  { value: "ForceIP", label: "ForceIP（强制解析 IP）" },
  { value: "ForceIPv4", label: "ForceIPv4（仅 IPv4）" },
  { value: "ForceIPv6", label: "ForceIPv6（仅 IPv6）" },
];

const xrayProxyProtocolOptions = [
  { value: "0", label: "关闭（默认）" },
  { value: "1", label: "PROXY Protocol v1" },
  { value: "2", label: "PROXY Protocol v2" },
];

export function CoreMaterializedOutboundsSection({
  instance,
  disabled = false,
}: {
  instance: CoreInstance;
  disabled?: boolean;
}) {
  const qc = useQueryClient();
  const isXray = instance.adapterId === "routeweaver/managed-xray";
  const [error, setError] = useState<Error | null>(null);

  // Share the exact instance-state query already fetched by InstanceObservation
  // so viewing a core instance never triggers extra unapproved HTTP requests.
  const stateQuery = useQuery({
    queryKey: ["instance-state", instance.id],
    queryFn: () => request<AgentState>(`/agent/instances/${encodeURIComponent(instance.id)}/state`),
  });

  const [policyDirty, setPolicyDirty] = useState(false);
  const [privateAllowCIDRs, setPrivateAllowCIDRs] = useState(
    (instance.destinationPolicy?.allowCidrs || []).join("\n"),
  );
  const [bindInterface, setBindInterface] = useState(
    instance.directOutbound?.bindInterface || "",
  );
  const [routingMark, setRoutingMark] = useState(
    instance.directOutbound?.routingMark ? String(instance.directOutbound.routingMark) : "",
  );
  const [sourceAddress, setSourceAddress] = useState(
    instance.directOutbound?.sourceAddress || "",
  );
  const [freedomDomainStrategy, setFreedomDomainStrategy] = useState(
    instance.xrayFreedom?.domainStrategy || "",
  );
  const [freedomProxyProtocol, setFreedomProxyProtocol] = useState(
    instance.xrayFreedom?.proxyProtocol ? String(instance.xrayFreedom.proxyProtocol) : "0",
  );

  useEffect(() => {
    setPolicyDirty(false);
    setPrivateAllowCIDRs((instance.destinationPolicy?.allowCidrs || []).join("\n"));
    setBindInterface(instance.directOutbound?.bindInterface || "");
    setRoutingMark(
      instance.directOutbound?.routingMark ? String(instance.directOutbound.routingMark) : "",
    );
    setSourceAddress(instance.directOutbound?.sourceAddress || "");
    setFreedomDomainStrategy(instance.xrayFreedom?.domainStrategy || "");
    setFreedomProxyProtocol(
      instance.xrayFreedom?.proxyProtocol ? String(instance.xrayFreedom.proxyProtocol) : "0",
    );
  }, [
    instance.id,
    instance.destinationPolicy,
    instance.directOutbound,
    instance.xrayFreedom,
  ]);

  const saveCoreMutation = useMutation({
    mutationFn: async (next: CoreInstance) =>
      request<CoreInstance>(`/core-instances/${encodeURIComponent(instance.id)}`, {
        method: "PUT",
        body: JSON.stringify(next),
      }),
    onSuccess: () => {
      setError(null);
      void qc.invalidateQueries({ queryKey: ["infrastructure"] });
      void qc.invalidateQueries({ queryKey: ["instance-deployments"] });
      void qc.invalidateQueries({ queryKey: ["instance-state", instance.id] });
      void qc.invalidateQueries({ queryKey: ["forwarding-paths"] });
    },
    onError: (err) => setError(err as Error),
  });

  useUnsavedChanges(policyDirty || saveCoreMutation.isPending);

  const saveDirectPolicy = async () => {
    setError(null);
    const cidrs = privateAllowCIDRs
      .split(/[\n,]+/)
      .map((s) => s.trim())
      .filter(Boolean);
    const trimmedMark = routingMark.trim();
    let parsedMark = 0;
    if (trimmedMark !== "") {
      parsedMark = Number(trimmedMark);
      if (!Number.isInteger(parsedMark) || parsedMark < 0 || parsedMark > 2147483647) {
        setError(new Error("路由标记（fwmark）必须为 0 到 2147483647 之间的整数。"));
        return;
      }
    }
    const cleanIface = bindInterface.trim();
    const cleanSource = sourceAddress.trim();
    const hasDirectOutbound = cleanIface !== "" || parsedMark > 0 || cleanSource !== "";
    const ppNum = Number(freedomProxyProtocol) || 0;
    const cleanStrategy = freedomDomainStrategy.trim();
    const hasFreedom = isXray && (cleanStrategy !== "" || (ppNum >= 1 && ppNum <= 2));

    try {
      await saveCoreMutation.mutateAsync({
        ...instance,
        destinationPolicy: cidrs.length > 0 ? { allowCidrs: cidrs } : undefined,
        directOutbound: hasDirectOutbound
          ? {
              ...(cleanIface ? { bindInterface: cleanIface } : {}),
              ...(parsedMark > 0 ? { routingMark: parsedMark } : {}),
              ...(cleanSource ? { sourceAddress: cleanSource } : {}),
            }
          : undefined,
        xrayFreedom: hasFreedom
          ? {
              ...(cleanStrategy ? { domainStrategy: cleanStrategy } : {}),
              ...(ppNum >= 1 && ppNum <= 2 ? { proxyProtocol: ppNum } : {}),
            }
          : undefined,
      });
      setPolicyDirty(false);
      toast.success("本机直连出站策略已保存；在「线路」中确认应用后生效。");
    } catch {
      // Handled by saveCoreMutation.onError
    }
  };

  const listeners = stateQuery.data?.materializedListeners || [];
  const outbounds = stateQuery.data?.materializedOutbounds || [];

  return (
    <Section
      title="物化出站与分流（只读）"
      description="核心的出站与入站绑定均由「线路」自动物化生成；此处只读展示当前各条线路物化到此核心的拓扑关系，并维护本机直连底层参数。"
      extra={
        <div className="flex flex-wrap gap-2">
          <ActionButton asChild variant="outline" size="sm">
            <a href="#published-routes">前往线路编排</a>
          </ActionButton>
          <ActionButton asChild variant="outline" size="sm">
            <a href="#nodes">外部出站目标</a>
          </ActionButton>
        </div>
      }
    >
      <ErrorNotice error={error} />

      <div className="space-y-4">
        {listeners.length > 0 ? (
          <div className="space-y-2">
            <h3 className="text-xs font-medium text-muted-foreground">入站 → 出站物化绑定</h3>
            <div className="divide-y rounded-lg border">
              {listeners.map((l, idx) => (
                <div
                  key={`${l.listenerId}:${l.pathId || idx}`}
                  className="flex flex-wrap items-center justify-between gap-2 px-4 py-2.5 text-sm"
                >
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium text-foreground">{l.listenerName}</span>
                    <Badge variant="secondary" className="font-mono text-[11px]">
                      {l.protocol}:{l.port}
                    </Badge>
                    <ArrowRight className="size-3.5 text-muted-foreground" aria-hidden="true" />
                    <span className="text-foreground">
                      {l.defaultActionLabel || "直连"}
                    </span>
                    {l.ruleCount > 0 && (
                      <Badge variant="outline" className="text-[11px]">
                        +{l.ruleCount} 条分流规则
                      </Badge>
                    )}
                    {l.principalCount > 0 && (
                      <Badge variant="outline" className="text-[11px] font-normal">
                        {l.principalCount} 用户
                      </Badge>
                    )}
                  </div>
                  {l.pathName && (
                    <Badge variant="outline" className="text-[11px] font-normal">
                      来源线路：{l.pathName}
                    </Badge>
                  )}
                </div>
              ))}
            </div>
          </div>
        ) : !stateQuery.isPending ? (
          <div className="rounded-lg border border-dashed px-4 py-4 text-sm text-muted-foreground">
            当前核心尚未被任何启用的线路物化。在「线路」中引用此核心上的监听端点后，中转出站、外部目标出站与路由绑定将自动生成并展示于此。
          </div>
        ) : null}

        {outbounds.length > 0 && (
          <div className="space-y-2">
            <h3 className="text-xs font-medium text-muted-foreground">
              自动物化的上游出站（{outbounds.length}）
            </h3>
            <div className="divide-y rounded-lg border">
              {outbounds.map((item) => (
                <div
                  key={`${item.sourcePathId || ""}:${item.id}`}
                  className="flex flex-wrap items-center justify-between gap-3 px-4 py-2.5 text-sm"
                >
                  <div className="min-w-0 space-y-0.5">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium text-foreground">{item.name}</span>
                      <Badge variant="secondary" className="font-mono text-[11px]">
                        {item.protocol.toUpperCase()}
                      </Badge>
                      <Badge variant="outline" className="text-[11px] font-normal">
                        {item.kind === "transit" ? "链式自动中转" : "外部出站目标"}
                      </Badge>
                      {item.via && (
                        <Badge variant="outline" className="text-[11px]">
                          经由 {item.via}
                        </Badge>
                      )}
                    </div>
                    <p className="font-mono text-xs text-muted-foreground">
                      {item.address || "—"}
                    </p>
                  </div>
                  {item.sourcePathName && (
                    <span className="text-xs text-muted-foreground">
                      来自线路「{item.sourcePathName}」
                    </span>
                  )}
                </div>
              ))}
            </div>
          </div>
        )}
      </div>

      <Accordion type="single" collapsible className="mt-4 rounded-lg border px-4">
        <AccordionItem value="direct-policy" className="border-b-0">
          <AccordionTrigger className="py-3 text-sm font-medium hover:no-underline">
            本机直连出站策略（私有网段访问、绑网卡、路由标记与核心直连参数）
          </AccordionTrigger>
          <AccordionContent className="space-y-4 pb-4">
            <p className="text-xs text-muted-foreground">
              仅控制与当前宿主机网络环境绑定的本机直连（rw-direct）参数。默认拒绝访问内网私有网段，仅在下方显式放行的 CIDR 允许直连。
            </p>
            <div className="space-y-1.5">
              <label className="text-xs font-medium" htmlFor={`core-cidrs-${instance.id}`}>
                允许直连访问的私有 CIDR（每行一个）
              </label>
              <Textarea
                id={`core-cidrs-${instance.id}`}
                rows={3}
                disabled={disabled}
                value={privateAllowCIDRs}
                onChange={(e) => {
                  setPrivateAllowCIDRs(e.target.value);
                  setPolicyDirty(true);
                }}
                placeholder="10.0.0.0/8"
              />
            </div>

            <div className="grid gap-3 border-t pt-3 sm:grid-cols-3">
              <div className="space-y-1.5">
                <label className="text-xs font-medium" htmlFor={`core-iface-${instance.id}`}>
                  出站绑定网卡
                </label>
                <Input
                  id={`core-iface-${instance.id}`}
                  disabled={disabled}
                  value={bindInterface}
                  onChange={(e) => {
                    setBindInterface(e.target.value);
                    setPolicyDirty(true);
                  }}
                  placeholder="系统默认，如 eth0"
                />
              </div>
              <div className="space-y-1.5">
                <label className="text-xs font-medium" htmlFor={`core-mark-${instance.id}`}>
                  路由标记（fwmark）
                </label>
                <Input
                  id={`core-mark-${instance.id}`}
                  inputMode="numeric"
                  disabled={disabled}
                  value={routingMark}
                  onChange={(e) => {
                    setRoutingMark(e.target.value);
                    setPolicyDirty(true);
                  }}
                  placeholder="留空不设置，如 255"
                />
              </div>
              <div className="space-y-1.5">
                <label className="text-xs font-medium" htmlFor={`core-src-${instance.id}`}>
                  本机出站源 IP
                </label>
                <Input
                  id={`core-src-${instance.id}`}
                  disabled={disabled}
                  value={sourceAddress}
                  onChange={(e) => {
                    setSourceAddress(e.target.value);
                    setPolicyDirty(true);
                  }}
                  placeholder="系统自动选择"
                />
              </div>
            </div>

            {isXray && (
              <div className="grid gap-3 border-t pt-3 sm:grid-cols-2">
                <div className="space-y-1.5">
                  <label className="text-xs font-medium">Xray Freedom 域名解析策略</label>
                  <ChoiceSelect
                    aria-label="Xray Freedom 域名解析策略"
                    disabled={disabled}
                    value={freedomDomainStrategy}
                    options={xrayDomainStrategies}
                    onValueChange={(v) => {
                      setFreedomDomainStrategy(v || "");
                      setPolicyDirty(true);
                    }}
                  />
                </div>
                <div className="space-y-1.5">
                  <label className="text-xs font-medium">Xray Freedom PROXY Protocol</label>
                  <ChoiceSelect
                    aria-label="Xray Freedom PROXY Protocol"
                    disabled={disabled}
                    value={freedomProxyProtocol}
                    options={xrayProxyProtocolOptions}
                    onValueChange={(v) => {
                      setFreedomProxyProtocol(v || "0");
                      setPolicyDirty(true);
                    }}
                  />
                </div>
              </div>
            )}

            <div className="flex justify-end">
              <ActionButton
                size="sm"
                disabled={disabled || !policyDirty}
                pending={saveCoreMutation.isPending}
                onClick={() => void saveDirectPolicy()}
              >
                保存直连策略
              </ActionButton>
            </div>
          </AccordionContent>
        </AccordionItem>
      </Accordion>
    </Section>
  );
}
