import { ActionButton } from "@/ui-patterns/actions";
import type {
  ActionRef,
  Infrastructure,
  MatchExpression,
  ServerProgram,
} from "./types";
const compactListenerLimit = 4;
/** A program is one listener's policy, not one hop in the programs array. */
export function ServerForwarding({
  programs,
  inventory,
  compact = false,
  onRefreshListener,
}: {
  programs: ServerProgram[];
  inventory: Infrastructure;
  compact?: boolean;
  onRefreshListener?: (endpointId: string) => void;
}) {
  // A list cell previews the first listeners; the detail view lists all of them.
  const visible = compact ? programs.slice(0, compactListenerLimit) : programs;
  const hidden = programs.length - visible.length;
  return (
    <div
      className={
        compact
          ? "server-forwarding grid min-w-0 max-w-full whitespace-normal [overflow-wrap:anywhere] gap-3 [&>section]:min-w-0 [&_dl]:grid [&_dl]:gap-0.5 [&_dl>div]:min-w-0 [&_dt]:text-muted-foreground [&_dd]:min-w-0 [&_dd]:max-w-full [&_dd]:[overflow-wrap:anywhere]"
          : "server-forwarding grid min-w-0 max-w-full [overflow-wrap:anywhere] gap-4 [&>section]:min-w-0 [&>section]:border-b [&>section]:py-4 [&>section:last-child]:border-0 [&_dl]:grid [&_dl]:gap-3 [&_dl>div]:grid [&_dl>div]:gap-1 sm:[&_dl>div]:grid-cols-[minmax(100px,1fr)_minmax(0,2fr)] sm:[&_dl>div]:gap-4 [&_dt]:text-muted-foreground [&_dd]:min-w-0 [&_dd]:max-w-full [&_dd]:[overflow-wrap:anywhere]"
      }
    >
      {visible.map((program, programIndex) => (
        <section
          key={typeof program.listener?.id === "string" && program.listener.id ? `${program.listener.id}:${programIndex}` : `listener:${programIndex}`}
          aria-label={`${program.listener.name}的转发`}
        >
          <div
            className={
              compact
                ? "server-forwarding-heading mb-1 flex flex-wrap items-baseline gap-x-2 gap-y-0.5"
                : "server-forwarding-heading mb-4 flex flex-wrap items-center justify-between gap-3"
            }
          >
            <strong className={compact ? "text-xs font-medium" : undefined}>
              {program.listener.name}
            </strong>
            <small
              className={compact ? "text-xs text-muted-foreground" : undefined}
            >
              {inventory.hosts.find(
                (host) => host.id === program.instance.hostId,
              )?.name || "服务器不可用"}
              {!compact && (
                <span className="block">
                  {program.instance.name ||
                    program.instance.adapterId.replace("routeweaver/", "")}
                </span>
              )}
            </small>
            {onRefreshListener && (
              <ActionButton
                className="listener-refresh-action flex flex-wrap gap-2"
                aria-label={`检查监听更新 ${program.listener.name}`}
                onClick={() => onRefreshListener(program.listener.id)}
                variant="link"
              >
                检查监听更新
              </ActionButton>
            )}
          </div>
          {compact ? (
            <CompactForwarding program={program} />
          ) : (
            <dl>
              {(program.principals || []).map((principal, index) => (
                <div key={`${principal.accountId}:${principal.routeId}:${index}`}>
                  <dt>
                    <span className="block">用户入口 {principal.accountId}</span>{" "}
                    <span className="block">线路 {principal.routeId}</span>
                  </dt>
                  <dd>{actionLabel(program, principal.action)}</dd>
                </div>
              ))}
              {(program.rules || []).map((rule, index) => (
                <div key={typeof rule?.id === "string" && rule.id ? `rule:${index}:${rule.id}` : `rule:${index}`}>
                  <dt>
                    <span className="block">规则 {index + 1}</span>{" "}
                    <span className="block">{matchLabel(rule.match)}</span>
                  </dt>
                  <dd>{actionLabel(program, rule.action)}</dd>
                </div>
              ))}
              <div>
                <dt>
                  {program.rules?.length || program.principals?.length
                    ? "其余流量"
                    : "默认流量"}
                </dt>
                <dd>{defaultLabel(program)}</dd>
              </div>
            </dl>
          )}
          {!compact && !!program.connectors?.length && (
            <details className="server-forwarding-connectors mt-4 rounded-lg border bg-muted/20 p-3 text-sm [&_summary]:cursor-pointer [&_summary]:font-medium [&_summary]:text-muted-foreground [&_dl]:mt-3">
              <summary>
                连接器设置
                <span className="ml-3 text-muted-foreground">
                  {program.connectors.length} 个
                </span>
              </summary>
              <dl>
                {program.connectors.map((connector) => (
                  <div key={connector.id}>
                    <dt>{connector.id}</dt>
                    <dd>{connectorPath(program, connector.id)}</dd>
                  </div>
                ))}
              </dl>
            </details>
          )}
        </section>
      ))}
      {hidden > 0 && (
        <p className="text-xs text-muted-foreground">另有 {hidden} 个监听，打开转发路径查看</p>
      )}
    </div>
  );
}
/**
 * One line per branch in a list cell: grouped user entries, rule count and
 * the fallback. Account and route identifiers stay in the detail view.
 */
function CompactForwarding({ program }: { program: ServerProgram }) {
  const groups = principalGroups(program);
  const rules = program.rules || [];
  const fallback = defaultLabel(program);
  const routes = new Set(groups.map((group) => group.routeId));
  // Collapse only when nothing would be lost: one route, one outcome, no rules.
  const uniform =
    !rules.length &&
    routes.size === 1 &&
    groups.every((group) => group.label === fallback);
  const entries = (count: number, accounts: string[]) =>
    count === 1 ? `用户入口 ${accounts[0]}` : `${count} 个用户入口`;
  const rows: { key: string; term: string; detail?: string; value: string }[] = [];
  if (uniform) {
    const accounts = groups.flatMap((group) => group.accounts);
    rows.push({ key: "all", term: entries(accounts.length, accounts), detail: `线路 ${groups[0].routeId}`, value: fallback });
  } else {
    for (const group of groups)
      rows.push({
        key: group.key,
        term: entries(group.accounts.length, group.accounts),
        detail: `线路 ${group.routeId}`,
        value: group.label,
      });
    rules.forEach((rule, index) =>
      rows.push({
        key: typeof rule?.id === "string" && rule.id ? `rule:${index}:${rule.id}` : `rule:${index}`,
        term: `规则 ${index + 1}`,
        detail: matchLabel(rule.match),
        value: actionLabel(program, rule.action),
      }),
    );
    rows.push({
      key: "default",
      term: groups.length || rules.length ? "其余流量" : "",
      value: fallback,
    });
  }
  return (
    <dl className="text-xs leading-relaxed">
      {rows.map((row) => (
        <div key={row.key} className="flex flex-wrap items-baseline gap-x-1.5">
          <dt className={row.term ? "flex flex-wrap gap-x-1.5" : "sr-only"}>
            <span>{row.term || "默认流量"}</span>
            {row.detail && <span>{row.detail}</span>}
          </dt>
          <dd className="font-medium text-foreground">{row.value}</dd>
        </div>
      ))}
    </dl>
  );
}
function principalGroups(program: ServerProgram) {
  const groups = new Map<string, { key: string; routeId: string; label: string; accounts: string[] }>();
  for (const principal of program.principals || []) {
    const label = actionLabel(program, principal.action);
    const key = `${principal.routeId}\u0000${label}`;
    const group = groups.get(key) ?? { key, routeId: principal.routeId, label, accounts: [] };
    group.accounts.push(principal.accountId);
    groups.set(key, group);
  }
  return [...groups.values()];
}
function destination(connection?: { host: string; port: number }) {
  if (
    !connection ||
    typeof connection.host !== "string" ||
    !connection.host ||
    !Number.isFinite(connection.port)
  )
    return "目标地址未设置";
  const host = connection.host.includes(":")
    ? `[${connection.host}]`
    : connection.host;
  return `${host}:${connection.port}`;
}
function connectors(program: ServerProgram): NonNullable<ServerProgram["connectors"]> {
  return program.connectors?.length
    ? program.connectors
    : (program.egress || []).map((connection, index) => ({
        id: `egress-${index + 1}`,
        connection,
        via: index ? `egress-${index}` : undefined,
      }));
}
export function connectorPath(
  program: ServerProgram,
  id: string,
  visited = new Set<string>(),
): string {
  if (visited.size > 128) return "连接器路径过于复杂，摘要未展开";
  if (visited.has(id)) return `连接器循环：${id}`;
  const connector = connectors(program).find((item) => item.id === id);
  if (!connector) return `连接器不可用：${id || "未指定"}`;
  const next = new Set(visited).add(id);
  const target = connector.wireGuard ? `WireGuard 连接器 ${connector.id}` : connector.tailscale ? `Tailscale 连接器 ${connector.id}` : destination(connector.connection);
  return connector.via
    ? `${connectorPath(program, connector.via, next)} → ${target}`
    : target;
}
export function actionLabel(program: ServerProgram, action?: ActionRef) {
  if (program.egress?.length && program.connectors?.length)
    return "转发设置冲突：同时配置了两种出口";
  if (action?.kind === "reject") return "拒绝连接";
  if (action?.kind === "direct") return "直连";
  if (action?.kind === "forward")
    return `转发至 ${connectorPath(program, action.ref || "")}`;
  if (action?.kind === "balancer")
    return `按健康状态选择 ${program.balancers?.find((item) => item.id === action.ref)?.name || action.ref || "不可用的组"}`;
  return action?.kind ? `未识别的处理方式：${action.kind}` : "未设置处理方式";
}
export function defaultLabel(program: ServerProgram) {
  if (program.defaultAction?.kind)
    return actionLabel(program, program.defaultAction);
  if (program.defaultAction?.ref) return "未设置默认处理";
  if (program.egress?.length)
    return actionLabel(program, {
      kind: "forward",
      ref: `egress-${program.egress.length}`,
    });
  if (program.connectors?.length) return "未设置默认处理";
  return "直连";
}
export function matchLabel(match?: MatchExpression, depth = 0): string {
  // Match validation has the same safety limit in domain/profile_validation.go.
  if (depth > 128) return "条件过于复杂，摘要未展开";
  if (!match) return "未识别条件：未指定";
  const value = match.value || "未指定";
  const children = Array.isArray(match.children) ? match.children : [];
  const childLabels = () =>
    children.length
      ? children.map((child) => matchLabel(child, depth + 1))
      : ["条件未设置"];
  switch (match.op) {
    case "domain":
      return `域名 ${value}`;
    case "domain-suffix":
      return `域名后缀 ${value}`;
    case "domain-keyword":
      return `域名包含关键字 ${value}`;
    case "domain-regex":
      return `域名正则 ${value}`;
    case "application-protocol":
      return `识别到的协议 ${value.toUpperCase()}`;
    case "network":
      return `传输协议 ${value.toUpperCase()}`;
    case "source-port":
      return `来源端口 ${value}`;
    case "destination-port":
      return `目标端口 ${value}`;
    case "source-ip-cidr":
      return `来源 IP 网段 ${value}`;
    case "ip-cidr":
      return `IP 网段 ${value}`;
    case "ip-version":
      return `目标 IPv${value}`;
    case "interface-address":
      return `网卡地址 ${value}`;
    case "local-ip-cidr":
      return `本机 IP 网段 ${value}`;
    case "vless-route":
      return `VLESS 路由 ${value}`;
    case "server-principal":
      return `用户入口 ${value}`;
    case "geoip":
      return `GeoIP 分类 ${value}`;
    case "geosite":
      return `GeoSite 分类 ${value}`;
    case "resource":
      return `规则资源 ${value}`;
    case "and":
      return `(${childLabels().join(" 且 ")})`;
    case "or":
      return `(${childLabels().join(" 或 ")})`;
    case "not":
      return `不匹配 (${childLabels().join("，")})`;
    default:
      return `未识别条件：${match.op || "未指定"}`;
  }
}

