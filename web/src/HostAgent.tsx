import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Badge } from "@/components/ui/badge";
import { ActionButton } from "@/ui-patterns/actions";
import { ErrorNotice, Section, StatusBadge } from "./components";
import { Notice } from "@/ui-patterns/notice";
import { post, request } from "./api";
import { dateLabel } from "./model";
import type { AgentState, CoreInstance, HostRecord } from "./types";

export interface HostAgentState {
  nodeId: string;
  phase:
    | "unregistered"
    | "awaiting-agent"
    | "online"
    | "offline"
    | "expired"
    | "revoked";
  expiresAt?: string;
  lastSeen?: string;
  platform?: string;
  services?: Array<{
    id: string;
    adapterId: string;
    version: string;
    generation: string;
    phase: "awaiting-agent" | "starting" | "running" | "failed" | "stopped";
    error?: string;
    observedAt?: string;
  }>;
}
export const hostAgentPhases: Record<HostAgentState["phase"], string> = {
  unregistered: "未接入",
  "awaiting-agent": "等待连接",
  online: "已连接",
  offline: "连接已中断",
  expired: "凭据已到期",
  revoked: "已撤销",
};
const servicePhases: Record<
  NonNullable<HostAgentState["services"]>[number]["phase"],
  string
> = {
  "awaiting-agent": "等待 Agent",
  starting: "启动中",
  running: "运行中",
  failed: "启动失败",
  stopped: "已停止",
};
export interface AgentArtifactsCatalog {
  configuredOrigin?: string;
  targets: Array<{
    os: string;
    arch: string;
    binaries: Array<{ name: string; sha256: string; sizeBytes: number }>;
  }>;
}

function sanitizeSingleLine(value: string): string {
  return value.replace(/[\r\n\0]/g, "");
}

function quoteShellSingle(value: string): string {
  return `'${sanitizeSingleLine(value).replace(/'/g, `'\\''`)}'`;
}

export function normalizeControlPlaneOrigin(raw: string):
  | { ok: true; origin: string; loopbackHttp: boolean }
  | { ok: false; reason: string } {
  const cleaned = sanitizeSingleLine(raw).trim().replace(/\/+$/, "");
  if (!cleaned) {
    return { ok: false, reason: "请填写控制台访问地址" };
  }
  let parsed: URL;
  try {
    parsed = new URL(cleaned);
  } catch {
    return {
      ok: false,
      reason: "控制台地址格式无效，请使用类似 https://panel.example.com 的完整地址",
    };
  }
  if (parsed.username || parsed.password || parsed.pathname !== "/" || parsed.search || parsed.hash) {
    return {
      ok: false,
      reason: "控制台地址只需填写协议、主机和端口，不要包含路径或参数",
    };
  }
  if (parsed.protocol === "https:") {
    return { ok: true, origin: parsed.origin, loopbackHttp: false };
  }
  if (
    parsed.protocol === "http:" &&
    ["127.0.0.1", "localhost", "[::1]", "::1"].includes(parsed.hostname)
  ) {
    return { ok: true, origin: parsed.origin, loopbackHttp: true };
  }
  return {
    ok: false,
    reason: "非回环地址必须使用 HTTPS 协议，防止接入令牌与配置明文传输",
  };
}

/** Build the exact CLI invocation for a newly enrolled host agent epoch. */
export function hostAgentStartCommand(
  scope: {
    nodeId: string;
    enrollmentEpoch: string;
  },
  controlPlaneOrigin?: string,
) {
  const normalized =
    controlPlaneOrigin !== undefined
      ? normalizeControlPlaneOrigin(controlPlaneOrigin)
      : null;
  const originArg = normalized?.ok
    ? quoteShellSingle(normalized.origin)
    : '"$ROUTEWEAVER_CONTROL_PLANE"';
  const loopbackFlag =
    normalized?.ok && normalized.loopbackHttp ? " --allow-loopback-http" : "";
  return `routeweaver-node-agent --mode host --service --node-id '${scope.nodeId}' --enrollment-epoch '${scope.enrollmentEpoch}' --control-plane ${originArg} --token-file /etc/routeweaver/agent.token --state-dir /var/lib/routeweaver/agent/${scope.enrollmentEpoch} --managed-xray-binary /usr/local/bin/routeweaver-xray --managed-sing-box-binary /usr/local/bin/routeweaver-sing-box --max-policy-lease 15m --allow-local-process --observe-node${loopbackFlag}`;
}

/** Build a one-click shell command that saves the scoped token, installs verified binaries, and starts systemd. */
export function hostAgentOneClickCommand({
  scope,
  token,
  controlPlaneOrigin,
  useSudo = true,
}: {
  scope: { nodeId: string; enrollmentEpoch: string };
  token: string;
  controlPlaneOrigin: string;
  useSudo?: boolean;
}) {
  const normalized = normalizeControlPlaneOrigin(controlPlaneOrigin);
  const origin = normalized.ok ? normalized.origin : "https://your-control-plane.example";
  const loopbackFlag =
    normalized.ok && normalized.loopbackHttp ? " --allow-loopback-http" : "";
  const prefix = useSudo ? "sudo " : "";
  const body = `umask 077 && install -d -m 755 /etc/routeweaver && printf "%s\\n" "$4" > /etc/routeweaver/agent.token && chmod 600 /etc/routeweaver/agent.token && curl -fsSL -H "Authorization: Bearer $4" -H "X-RouteWeaver-Node: $2" -H "X-RouteWeaver-Enrollment: $3" "$1/api/agent/hosts/$2/install.sh" | sh -s -- --control-plane "$1"${loopbackFlag}`;
  return `${prefix}sh -c ${quoteShellSingle(body)} _ ${quoteShellSingle(origin)} ${quoteShellSingle(scope.nodeId)} ${quoteShellSingle(scope.enrollmentEpoch)} ${quoteShellSingle(token)}`;
}

export function useAgentArtifacts(enabled = true) {
  return useQuery({
    queryKey: ["agent-artifacts"],
    enabled,
    staleTime: 60_000,
    retry: false,
    queryFn: async () => {
      const raw = await request<Partial<AgentArtifactsCatalog>>("/agent/artifacts");
      return {
        configuredOrigin:
          typeof raw?.configuredOrigin === "string" && raw.configuredOrigin
            ? raw.configuredOrigin
            : undefined,
        targets: Array.isArray(raw?.targets) ? raw.targets : [],
      } satisfies AgentArtifactsCatalog;
    },
  });
}
export function useHostAgentState(
  id: string,
  options?: { enabled?: boolean; refetchInterval?: number | false },
) {
  return useQuery({
    queryKey: ["host-agent", id],
    enabled: (options?.enabled ?? true) && Boolean(id),
    queryFn: async () => {
      const value = await request<HostAgentState>(
        `/agent/hosts/${encodeURIComponent(id)}/state`,
      );
      if (
        value.nodeId !== id ||
        !Object.prototype.hasOwnProperty.call(hostAgentPhases, value.phase)
      )
        throw new Error("无法确认服务器 Agent 状态，请重试");
      return value;
    },
    refetchInterval: options?.refetchInterval ?? 10000,
  });
}
export function HostAgentPanel({
  host,
  onConnect,
  disabled = false,
}: {
  host: HostRecord;
  onConnect: () => void;
  disabled?: boolean;
}) {
  const query = useHostAgentState(host.id);
  return (
    <Section
      className="rounded-lg"
      title="服务器 Agent"
      extra={
        <ActionButton
          onClick={onConnect}
          disabled={disabled || query.isPending || query.isError}
          variant="outline"
          size="sm"
        >
          {query.data && query.data.phase !== "unregistered"
            ? "重新接入 Agent"
            : "接入 Agent"}
        </ActionButton>
      }
    >
      {query.isPending ? (
        <p role="status" className="text-sm text-muted-foreground">
          正在读取 Agent 状态
        </p>
      ) : query.isError ? (
        <>
          <ErrorNotice error={query.error} />
          <ActionButton onClick={() => query.refetch()} variant="outline" size="sm">
            重试
          </ActionButton>
        </>
      ) : (
        query.data && (
          <div className="space-y-2.5">
            <div className="flex flex-wrap items-center gap-2">
              <Badge
                variant="outline"
                className="gap-1.5 font-normal"
              >
                <span
                  aria-hidden="true"
                  className={`size-1.5 rounded-full ${
                    query.data.phase === "online"
                      ? "bg-success"
                      : query.data.phase === "unregistered"
                        ? "bg-muted-foreground/50"
                        : "bg-warning"
                  }`}
                />
                {hostAgentPhases[query.data.phase]}
              </Badge>
              {query.data.platform && (
                <Badge variant="outline" className="font-mono text-[11px]">{query.data.platform}</Badge>
              )}
              {query.data.lastSeen && (
                <span className="text-xs text-muted-foreground">
                  上次连接 {dateLabel(query.data.lastSeen)}
                </span>
              )}
            </div>
            {(query.data.services ?? []).length === 0 && (
              query.data.phase === "unregistered" ? (
                <p className="text-xs leading-relaxed text-muted-foreground">
                  接入主机 Agent 后，可下发配置并采集资源与网卡流量。
                </p>
              ) : query.data.phase === "awaiting-agent" ? (
                <p className="text-xs leading-relaxed text-muted-foreground">
                  凭据已签发，正在等待服务器上的 Agent 完成首次连接。
                </p>
              ) : null
            )}
            {(query.data.services ?? []).length > 0 && (
              <div
                className="space-y-2 border-t pt-3"
                aria-label="服务器服务状态"
              >
                {(query.data.services ?? []).map((service) => (
                  <div
                    key={service.id}
                    className="flex min-w-0 flex-wrap items-center gap-2 text-sm"
                  >
                    <span className="min-w-0 font-medium">{service.id}</span>
                    <StatusBadge
                      tone={
                        service.phase === "running"
                          ? "success"
                          : service.phase === "failed"
                            ? "danger"
                            : "neutral"
                      }
                    >
                      {servicePhases[service.phase]}
                    </StatusBadge>
                    {service.error && (
                      <p
                        className="basis-full break-words text-destructive"
                        role="status"
                      >
                        {service.error}
                      </p>
                    )}
                  </div>
                ))}
              </div>
            )}
          </div>
        )
      )}
    </Section>
  );
}
