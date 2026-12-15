import { ServerConditionEditor, conditionEditable, conditionInputError } from "./ServerConditionEditor";
import { useState, type ReactNode } from "react";
import { ArrowDown, ArrowUp, ChevronDown, Plus, RefreshCw, Trash2 } from "lucide-react";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { cn } from "@/lib/utils";
import { isGeoCondition, understoodConditionTree } from "./server-condition-model";
import { connectorAddReason } from "./server-connector-collection";
import { supportsOpenConnectConnector, supportsOpenVPNConnector, supportsTailscaleEndpoint, supportsWireGuardConnector } from "./server-connector-editor";
import { ServerConnectorEditor } from "./ServerConnectorEditor";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { CommaSeparatedInput } from "@/ui-patterns/comma-separated-input";
import { Input } from "@/components/ui/input";
import { Checkbox } from "@/components/ui/checkbox";
import {
  actionLabel,
  connectorPath,
  defaultLabel,
  matchLabel,
} from "./ServerForwarding";
import type { ActionRef, EndpointFilter, Infrastructure, MatchExpression, Rule, ServerBalancer, ServerProgram, Source } from "./types";

// This is a bounded editing surface, not a replacement for server validation.
// Keep the saved target identity: inventory upgrades do not upgrade a draft.
const actionTargets: Record<string, string[]> = {
  "routeweaver/managed-xray": ["26.10.31-rw1"],
  "routeweaver/managed-sing-box": ["1.14.4-rw1"],
};

export function programEditReason(program: ServerProgram, schemaVersion: string) {
  if (schemaVersion !== "1.0")
    return "此配置版本不能用策略表单修改，请使用完整 JSON。";
  if (
    !actionTargets[program.instance.adapterId]?.includes(
      program.instance.version,
    )
  )
    return "此核心版本不在策略表单的支持范围，请使用完整 JSON 并检查配置。";
  if (program.egress?.length && program.connectors?.length)
    return "同时存在顺序出口和命名连接器，请先在完整 JSON 中解决冲突。";
  if (program.egress?.length)
    return "此监听使用顺序出口；请在完整 JSON 中修改，保留原出口顺序。";
  return undefined;
}

function unknownAction(action: ActionRef | undefined, allowImplicit = false) {
  return !action
    ? !allowImplicit
    : typeof action !== "object" ||
        Array.isArray(action) ||
        typeof action.kind !== "string" ||
        (action.ref !== undefined && typeof action.ref !== "string") ||
        Object.keys(action).some((key) => !["kind", "ref"].includes(key)) ||
        ![
          ...(allowImplicit ? [""] : []),
          "direct",
          "reject",
          "forward",
          "balancer",
        ].includes(action.kind) ||
        (!['forward', 'balancer'].includes(action.kind) && !!action.ref);
}

function balancerReason(program: ServerProgram, id: string) {
  if (!id) return "健康检查组缺少标识";
  const groups = program.balancers || [];
  return groups.filter((group) => group.id === id).length === 1 ? undefined : "健康检查组不存在或标识重复";
}
const balancerConnectors = (program: ServerProgram) => (program.connectors || []).filter((item) => item.connection.protocol !== "shadowtls" && !item.wireGuard && !item.tailscale && !item.openVpn && !item.openConnect);

function defaultEditReason(program: ServerProgram, schemaVersion: string) {
  const reason = programEditReason(program, schemaVersion);
  if (reason) return reason;
  if (unknownAction(program.defaultAction, true))
    return "默认处理包含此表单无法解释的设置，请使用完整 JSON。";
  if (program.defaultAction?.kind === "balancer" && balancerReason(program, program.defaultAction.ref || ""))
    return balancerReason(program, program.defaultAction.ref || "");
  return undefined;
}

const leafConditions = ["domain", "domain-suffix", "domain-keyword", "domain-regex", "ip-cidr", "source-ip-cidr", "local-ip-cidr", "vless-route", "server-principal", "destination-port", "source-port", "network", "application-protocol"];
const usesXrayRules = (program: ServerProgram) =>
  program.instance.adapterId === "routeweaver/managed-xray";
function conditionLimit(program: ServerProgram, rule: Rule) {
  if (rule.match && isGeoCondition(rule.match.op)) return ["routeweaver/managed-xray", "routeweaver/managed-sing-box"].includes(program.instance.adapterId)
    ? undefined : "此核心不支持 Geo 分类";
  if (["and", "or", "not"].includes(rule.match?.op)) return usesXrayRules(program)
    ? undefined : program.instance.adapterId === "routeweaver/managed-sing-box" ? undefined : "此核心不支持组合条件";
  return usesXrayRules(program) && !leafConditions.includes(rule.match?.op)
    ? "此 Xray 核心不支持该条件，检查不会通过。"
    : undefined;
}
function ruleEditReason(
  program: ServerProgram,
  schemaVersion: string,
  rule: Rule,
) {
  const scope = programEditReason(program, schemaVersion);
  if (scope) return scope;
  if (
    typeof rule.id !== "string" ||
    !/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(rule.id) ||
    program.rules.filter((other) => other.id === rule.id).length !== 1
  )
    return "规则身份缺失或重复，请先在完整 JSON 中修复。";
  const limit = conditionLimit(program, rule);
  if (limit) return limit;
  if (!conditionEditable(program, schemaVersion, rule.match))
    return ["and", "or", "not", "resource"].includes(rule.match?.op)
      ? "该条件尚未提供去向表单，请在完整 JSON 中修改。"
      : "此表单无法解释该条件，请在完整 JSON 中检查。";
  if (!understoodConditionTree(rule.match)) return "条件包含扩展设置，去向请在完整 JSON 中修改。";
  const inputError = conditionInputError(program, schemaVersion, rule.match);
  if (inputError) return inputError;
  if (unknownAction(rule.action))
    return "此处理方式尚无表单支持，请在完整 JSON 中修改。";
  if (rule.action.kind === "balancer" && balancerReason(program, rule.action.ref || ""))
    return balancerReason(program, rule.action.ref || "");
  return undefined;
}

// Unknown match fields are deliberately not rewritten. Invalid values remain
// editable, so clearing an input does not strand the user in a read-only row.
export function canEditRuleCondition(program: ServerProgram, schemaVersion: string, rule: Rule) {
  return !programEditReason(program, schemaVersion) &&
    typeof rule.id === "string" && /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(rule.id) &&
    program.rules.filter((other) => other.id === rule.id).length === 1 &&
    conditionEditable(program, schemaVersion, rule.match);
}

export function canEditRuleList(program: ServerProgram, schemaVersion: string) {
  return !programEditReason(program, schemaVersion) && !!program.defaultAction?.kind &&
    !unknownAction(program.defaultAction) &&
    (program.defaultAction.kind !== "forward" || !connectorReason(program, program.defaultAction.ref || "")) &&
    (program.defaultAction.kind !== "balancer" || !balancerReason(program, program.defaultAction.ref || "")) &&
    (program.rules == null || (Array.isArray(program.rules) && program.rules.every((rule) =>
      canEditRuleCondition(program, schemaVersion, rule) && understoodConditionTree(rule.match) && !unknownAction(rule.action) &&
      (rule.action.kind !== "forward" || !connectorReason(program, rule.action.ref || "")) &&
      (rule.action.kind !== "balancer" || !balancerReason(program, rule.action.ref || "")) &&
      Object.keys(rule).every((key) => ["id", "match", "action"].includes(key)))));
}

export function ruleConditionError(program: ServerProgram, schemaVersion: string, match: MatchExpression) {
  return conditionInputError(program, schemaVersion, match);
}

function connectorReason(program: ServerProgram, id: string) {
  if (!id) return "连接器引用缺失，需先修复";
  const seen = new Set<string>();
  let current: string | undefined = id;
  while (current) {
    if (
      !/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(current) ||
      ["rw-direct", "rw-reject"].includes(current)
    )
      return "连接器身份无效或为保留名称，需先修复";
    if (seen.has(current)) return "连接器存在循环，需先修复";
    if (seen.size >= 128) return "连接器路径过深，需在完整 JSON 中检查";
    seen.add(current);
    const matches = (program.connectors || []).filter(
      (connector) => connector.id === current,
    );
    if (matches.length !== 1) return "连接器引用缺失或身份重复，需先修复";
    const connector = matches[0];
    if (connector.wireGuard || connector.tailscale) return undefined;
    if (current === id && connector.connection?.protocol === "shadowtls") return "仅可作为上游连接器";
    if (
      !connector.connection?.host ||
      !Number.isInteger(connector.connection.port) ||
      connector.connection.port < 1 ||
      connector.connection.port > 65535
    )
      return "连接器目标地址不完整，需先修复";
    current = connector.via;
  }
  return undefined;
}

function DefaultDestination({
  program,
  label,
  schemaVersion,
  onChange,
}: {
  program: ServerProgram;
  label: string;
  schemaVersion: string;
  onChange: (action: ActionRef) => void;
}) {
  const reason = defaultEditReason(program, schemaVersion);
  if (reason)
    return (
      <div className="space-y-2">
        <p>{defaultLabel(program)}</p>
        {reason !== programEditReason(program, schemaVersion) && (
          <p className="text-sm text-muted-foreground">{reason}</p>
        )}
      </div>
    );
  return (
    <div className="space-y-2">
      <ServerActionSelect
        program={program}
        action={program.defaultAction}
        label={`${label} 默认去向`}
        onChange={onChange}
      />
      {!!program.rules?.length && (
        <p className="text-sm text-muted-foreground">
          未命中条件规则的流量使用此去向。
        </p>
      )}
    </div>
  );
}

function ServerActionSelect({
  program,
  action,
  label,
  onChange,
}: {
  program: ServerProgram;
  action?: ActionRef;
  label: string;
  onChange: (action: ActionRef) => void;
}) {
  const explicit = !!action?.kind;
  const value = explicit
    ? action.kind === "forward"
      ? `connector:${action.ref || ""}`
      : action.kind === "balancer"
        ? `balancer:${action.ref || ""}`
      : action.kind
    : "implicit";
  const connectors = program.connectors || [];
  const options = [
    ...(!explicit
      ? [
          {
            value: "implicit",
            label: connectors.length ? "未设置默认去向" : "未显式设置（直连）",
            disabled: true,
          },
        ]
      : []),
    { value: "direct", label: "直连" },
    { value: "reject", label: "拒绝连接" },
    ...connectors
      .filter(
        (connector, index) =>
          connectors.findIndex((other) => other.id === connector.id) === index,
      )
      .map((connector) => {
        const reason = connectorReason(program, connector.id);
        return {
          value: `connector:${connector.id}`,
          label: `转发至连接器 ${connector.id}`,
          "aria-label": `转发至连接器 ${connector.id}`,
          description: reason || connectorPath(program, connector.id),
          disabled: !!reason,
        };
      }),
    ...(program.balancers || []).map((group) => ({ value: `balancer:${group.id}`, label: `自动选择：${group.name}`, description: `${group.connectorIds.length} 个连接器` })),
    ...(action?.kind === "forward" &&
    !connectors.some((connector) => connector.id === action.ref)
      ? [
          {
            value,
            label: `连接器不可用：${action.ref || "未指定"}`,
            disabled: true,
          },
        ]
      : []),
    ...(action?.kind === "balancer" && !program.balancers?.some((group) => group.id === action.ref)
      ? [{ value, label: `健康检查组不可用：${action.ref || "未指定"}`, disabled: true }]
      : []),
  ];
  const selectedIssue =
    action?.kind === "forward"
      ? connectorReason(program, action.ref || "")
      : action?.kind === "balancer"
        ? balancerReason(program, action.ref || "")
      : undefined;
  return (
    <div className="space-y-2">
      <ChoiceSelect
        aria-label={label}
        value={value}
        options={options}
        onValueChange={(next) => {
          if (!next || next === value || next === "implicit") return;
          if (next === "direct" || next === "reject") onChange({ kind: next });
          else if (next.startsWith("connector:")) {
            const ref = next.slice("connector:".length);
            if (
              connectors.some((connector) => connector.id === ref) &&
              !connectorReason(program, ref)
            )
              onChange({ kind: "forward", ref });
          }
          else if (next.startsWith("balancer:")) {
            const ref = next.slice("balancer:".length);
            if (!balancerReason(program, ref)) onChange({ kind: "balancer", ref });
          }
        }}
      />
      {selectedIssue && (
        <p className="text-sm text-destructive">{selectedIssue}</p>
      )}
    </div>
  );
}

/** Patch only the chosen action. Never turn policy programs into a chain. */
export function ServerPolicyEditor({
  programs,
  schemaVersion,
  inventory,
  onDefaultActionChange,
  onRuleActionChange,
  onRuleConditionChange,
  onConnectorsChange,
  onBalancersChange,
  sourceOptions = [],
  sourceOptionsLoading = false,
  sourceOptionsError,
  onRetrySourceOptions,
  onImportSource,
  onOpenUserEntry,
  onRuleListChange,
  onOpenConnectorConnection,
  onAddConnector,
  onRemoveConnector,
  onRefreshListener,
  onEditJSON,
  note,
}: {
  programs: ServerProgram[];
  schemaVersion: string;
  inventory: Infrastructure;
  onDefaultActionChange: (index: number, action: ActionRef) => void;
  onRuleActionChange: (
    programIndex: number,
    ruleID: string,
    action: ActionRef,
  ) => void;
  onRuleConditionChange: (programIndex: number, ruleID: string, match: MatchExpression) => void;
  onConnectorsChange: (programIndex: number, source: ServerProgram, next: ServerProgram) => void;
  onBalancersChange: (programIndex: number, balancers: ServerBalancer[]) => void;
  sourceOptions?: Source[];
  sourceOptionsLoading?: boolean;
  sourceOptionsError?: string;
  onRetrySourceOptions?: () => void;
  onImportSource?: (programIndex: number, listenerID: string, balancerID: string, sourceID: string, filter?: EndpointFilter) => void;
  onOpenUserEntry: (programIndex: number, principalIndex: number, focusLabel: string) => void;
  onRuleListChange: (programIndex: number, operation: "add" | "up" | "down" | "remove", ruleID?: string) => void;
  onOpenConnectorConnection: (programIndex: number, connectorId: string, focusLabel: string) => void;
  onAddConnector: (programIndex: number, focusLabel: string, kind?: "wireguard" | "openvpn" | "openconnect" | "tailscale") => void;
  onRemoveConnector: (programIndex: number, connectorId: string) => void;
  onRefreshListener: (endpointId: string) => void;
  onEditJSON: () => void;
  /** Path-level explanation shown under the section heading. */
  note?: string;
}) {
  const [sourceFilters, setSourceFilters] = useState<Record<string, EndpointFilter>>({});
  const [selected, setSelected] = useState(0);
  const [principalsExpanded, setPrincipalsExpanded] = useState(new Set<string>());
  const programViews = programs.map((program, programIndex) => {
    const listenerName = program.listener.name?.trim() || "未命名监听";
    const coreName =
      program.instance.name?.trim() ||
      program.instance.adapterId.replace("routeweaver/", "");
    const duplicateListener = programs.some(
      (other, index) =>
        index !== programIndex &&
        other.listener.name?.trim() === program.listener.name?.trim(),
    );
    // Open technical identity only when names cannot tell two targets apart.
    // Several listeners on one named core are not ambiguous.
    const needsIdentity =
      !program.listener.name?.trim() ||
      !program.instance.name?.trim() ||
      programs.some(
        (other, index) =>
          index !== programIndex &&
          (other.listener.name?.trim() === program.listener.name?.trim() ||
            (other.instance.id !== program.instance.id &&
              other.instance.name?.trim() === program.instance.name?.trim())),
      );
    const identityLabel =
      !program.listener.name?.trim() || duplicateListener
        ? `${listenerName}，核心 ${coreName}，核心标识 ${program.instance.id}，监听标识 ${program.listener.id}`
        : listenerName;
    return {
      program,
      programIndex,
      listenerName,
      coreName,
      needsIdentity,
      identityLabel,
    };
  });
  const safeSelected = Math.min(selected, Math.max(programViews.length - 1, 0));
  // Group the listener list by server so a fleet reads like its inventory.
  const serverGroups: { host: string; views: (typeof programViews[number] & { viewIndex: number })[] }[] = [];
  programViews.forEach((view, viewIndex) => {
    const host = inventory.hosts.find((item) => item.id === view.program.instance.hostId)?.name || "服务器不可用";
    const group = serverGroups.find((item) => item.host === host);
    if (group) group.views.push({ ...view, viewIndex });
    else serverGroups.push({ host, views: [{ ...view, viewIndex }] });
  });
  const outcomeSummary = (program: ServerProgram) =>
    program.rules?.length
      ? `${program.rules.length} 条规则`
      : program.principals?.some((principal) => principal.action?.kind && actionLabel(program, principal.action) !== defaultLabel(program))
        ? "按账号转发"
        : defaultLabel(program);
  const renderDetail = ({
    program,
    programIndex,
    listenerName,
    coreName,
    needsIdentity,
    identityLabel,
  }: typeof programViews[number]) => {
    const editReason = programEditReason(program, schemaVersion);
    const hostName = inventory.hosts.find((host) => host.id === program.instance.hostId)?.name || "服务器不可用";
    const principals = program.principals || [];
    const key = `${program.instance.id}:${program.listener.id}`;
    const principalsCollapsible = principals.length > principalPreview;
    const principalsOpen = !principalsCollapsible || principalsExpanded.has(key);
    const canBalance = balancerConnectors(program).length >= 2;
    // Accounts may carry their own outcome (for example a per-line relay).
    // Only outcomes that differ from the fallback need their own row.
    const routedPrincipals = principals.filter((principal) => principal.action?.kind && actionLabel(program, principal.action) !== defaultLabel(program));
    const accountOutcomes = [...new Set(routedPrincipals.map((principal) => actionLabel(program, principal.action)))];
    // Connectors that only account outcomes reference are line plumbing; keep
    // them editable but out of the main list.
    const policyRefs = new Set<string>([
      ...(program.rules || []).flatMap((rule) => rule.action?.kind === "forward" && rule.action.ref ? [rule.action.ref] : []),
      ...(program.defaultAction?.kind === "forward" && program.defaultAction.ref ? [program.defaultAction.ref] : []),
      ...(program.balancers || []).flatMap((group) => [...group.connectorIds, ...(group.fallbackId ? [group.fallbackId] : [])]),
      ...(program.connectors || []).flatMap((connector) => connector.via ? [connector.via] : []),
    ]);
    const accountOnly = new Set((program.connectors || [])
      .filter((connector) => !policyRefs.has(connector.id) && principals.some((principal) => principal.action?.kind === "forward" && principal.action.ref === connector.id))
      .map((connector) => connector.id));
    const mainConnectorCount = (program.connectors?.length || 0) - accountOnly.size;
    const rulesEditable = canEditRuleList(program, schemaVersion);
    return (
      <section
        key={`${program.instance.id}:${program.listener.id}:${programIndex}`}
        aria-label={`${identityLabel}的策略设置`}
        className="min-w-0 [overflow-wrap:anywhere]"
      >
        <header className="flex min-w-0 items-start gap-3 border-b px-5 py-4">
          <div className="min-w-0 flex-1 space-y-1">
            <h3 className="text-base font-semibold tracking-tight">{listenerName}</h3>
            <p className="flex flex-wrap gap-x-3 text-sm text-muted-foreground">
              <span>{hostName}</span>
              <span>{coreName}</span>
              <span><span className="font-mono">{program.listener.connection?.protocol || "未知协议"}</span> 端口 {program.listener.connection?.port ?? "未设置"}</span>
            </p>
          </div>
          <ActionButton
            variant="ghost"
            size="icon-sm"
            title="检查监听更新"
            className="text-muted-foreground hover:text-foreground"
            onClick={() => onRefreshListener(program.listener.id)}
            aria-label={`检查监听更新 ${identityLabel}`}
          >
            <RefreshCw aria-hidden="true" />
          </ActionButton>
        </header>
        {editReason && (
          <p className="border-b bg-muted/30 px-5 py-3 text-sm text-muted-foreground">{editReason}</p>
        )}
        <div className="divide-y">
          <section aria-label={`${identityLabel}的条件规则`} className="min-w-0">
            <SectionHeading
              title="流量去向"
              description={program.rules?.length
                ? rulesEditable ? "从上到下匹配，第一条命中的规则决定去向" : "此规则列表包含未支持的设置。新增、删除与调整顺序请使用完整 JSON。"
                : undefined}
              action={rulesEditable && <ActionButton variant="outline" size="sm" leadingIcon={<Plus aria-hidden="true" />} data-rule-add-program={programIndex} aria-label={`${identityLabel} 新增规则`} onClick={() => onRuleListChange(programIndex, "add")}>新增规则</ActionButton>}
            />
            <ol className="min-w-0 divide-y border-t">
              {(program.rules || []).map((rule, index) => (
                <li
                  key={`${rule.id}:${index}`}
                  data-rule-program={programIndex}
                  data-rule-id={rule.id}
                  className={ruleRow}
                >
                  <span className="pt-2 text-xs font-medium tabular-nums text-muted-foreground">规则 {index + 1}</span>
                  <div className="min-w-0 space-y-1">
                    {canEditRuleCondition(program, schemaVersion, rule) ? (
                      <ServerConditionEditor
                        program={program}
                        schemaVersion={schemaVersion}
                        match={rule.match}
                        label={`${identityLabel} 规则 ${index + 1} 条件`}
                        onChange={(match) => onRuleConditionChange(programIndex, rule.id, match)}
                      />
                    ) : <span className="block pt-2 text-sm">{matchLabel(rule.match)}</span>}
                    {conditionLimit(program, rule) &&
                      conditionLimit(program, rule) !== ruleEditReason(program, schemaVersion, rule) && (
                        <p className="text-sm text-destructive">{conditionLimit(program, rule)}</p>
                      )}
                  </div>
                  <div className="min-w-0 space-y-1">
                    {ruleEditReason(program, schemaVersion, rule) ? (
                      <>
                        <span className="block pt-2 text-sm">{actionLabel(program, rule.action)}</span>
                        {ruleEditReason(program, schemaVersion, rule) !== editReason && (
                          <p className="text-sm text-muted-foreground">{ruleEditReason(program, schemaVersion, rule)}</p>
                        )}
                      </>
                    ) : (
                      <>
                        <ServerActionSelect
                          program={program}
                          action={rule.action}
                          label={`${identityLabel} 规则 ${index + 1} 去向`}
                          onChange={(action) => onRuleActionChange(programIndex, rule.id, action)}
                        />
                        {rule.action.kind === "forward" && (
                          <p className="text-xs text-muted-foreground">{actionLabel(program, rule.action)}</p>
                        )}
                      </>
                    )}
                  </div>
                  <div className="flex items-center gap-0.5 md:justify-end">
                    {rulesEditable && <>
                      <ActionButton variant="ghost" size="icon-sm" title="上移" disabled={index === 0} aria-label={`${identityLabel} 规则 ${index + 1} 上移`} onClick={() => onRuleListChange(programIndex, "up", rule.id)}><ArrowUp aria-hidden="true" /></ActionButton>
                      <ActionButton variant="ghost" size="icon-sm" title="下移" disabled={index === program.rules.length - 1} aria-label={`${identityLabel} 规则 ${index + 1} 下移`} onClick={() => onRuleListChange(programIndex, "down", rule.id)}><ArrowDown aria-hidden="true" /></ActionButton>
                      <ActionButton variant="ghost" size="icon-sm" title="删除规则" className="text-muted-foreground hover:text-destructive" aria-label={`${identityLabel} 删除规则 ${index + 1}`} onClick={() => onRuleListChange(programIndex, "remove", rule.id)}><Trash2 aria-hidden="true" /></ActionButton>
                    </>}
                  </div>
                </li>
              ))}
              {routedPrincipals.length > 0 && (
                <li className={ruleRow}>
                  <span className="pt-2 text-xs font-medium text-muted-foreground">账号</span>
                  <span className="pt-2 text-sm">{routedPrincipals.length} 个账号的流量</span>
                  <span className="pt-2 text-sm">{accountOutcomes.length === 1 ? accountOutcomes[0] : `按账号转发到 ${accountOutcomes.length} 个去向`}</span>
                  <span className="pt-2 text-xs text-muted-foreground md:text-right">在用户入口中查看</span>
                </li>
              )}
              <li className={cn(ruleRow, "bg-muted/20")}>
                <span className="pt-2 text-xs font-medium text-muted-foreground">{program.rules?.length || routedPrincipals.length ? "其余" : "全部"}</span>
                <span className="pt-2 text-sm text-muted-foreground">{program.rules?.length || routedPrincipals.length ? "未命中以上条件的流量" : "此监听的所有流量"}</span>
                <section aria-label={`${identityLabel}的默认去向`} className="min-w-0">
                  <DefaultDestination
                    program={program}
                    label={identityLabel}
                    schemaVersion={schemaVersion}
                    onChange={(action) => onDefaultActionChange(programIndex, action)}
                  />
                </section>
                <span aria-hidden="true" />
              </li>
            </ol>
          </section>
          <section aria-label={`${identityLabel}的连接器`} className="min-w-0 pb-4">
            <SectionHeading
              title="上游代理"
              description="规则可以把流量转发到这些代理"
              action={!editReason && <div className="flex flex-wrap gap-2">
                <ActionButton data-connector-add-program={programIndex} variant="outline" size="sm" leadingIcon={<Plus aria-hidden="true" />} disabled={!!connectorAddReason(program, schemaVersion)} aria-label={`${identityLabel} 新增连接器`} onClick={() => onAddConnector(programIndex, `${identityLabel} 新增连接器`)}>新增连接器</ActionButton>
                {extraConnectorKinds(program).length > 0 && (
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <ActionButton variant="outline" size="sm" disabled={!!connectorAddReason(program, schemaVersion)} aria-label={`${identityLabel} 更多连接器类型`}>
                        其他类型
                        <ChevronDown aria-hidden="true" />
                      </ActionButton>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      {extraConnectorKinds(program).map((item) => (
                        <DropdownMenuItem
                          key={item.kind}
                          aria-label={`${identityLabel} ${item.action}`}
                          onSelect={() => onAddConnector(programIndex, `${identityLabel} 新增连接器`, item.kind)}
                        >
                          {item.label}
                        </DropdownMenuItem>
                      ))}
                    </DropdownMenuContent>
                  </DropdownMenu>
                )}
              </div>}
            />
            <div className="min-w-0 space-y-3 px-5">
              {!editReason && connectorAddReason(program, schemaVersion) && <p className="text-sm text-muted-foreground">{connectorAddReason(program, schemaVersion)}</p>}
              {!editReason ? <>
                {(mainConnectorCount > 0 || !accountOnly.size) && <ServerConnectorEditor
                  program={program}
                  schemaVersion={schemaVersion}
                  label={identityLabel}
                  include={accountOnly.size ? (id) => !accountOnly.has(id) : undefined}
                  onChange={(next) => onConnectorsChange(programIndex, program, next)}
                  onEditConnection={(id, focusLabel) => onOpenConnectorConnection(programIndex, id, focusLabel)}
                  onRemove={(id) => onRemoveConnector(programIndex, id)}
                />}
                {accountOnly.size > 0 && (
                  <details className="group/relay rounded-md border">
                    <summary className="flex cursor-pointer items-center justify-between gap-3 px-3 py-2.5 text-sm hover:bg-muted/40">
                      <span>
                        <span className="font-medium">账号中转代理</span>
                        <span className="ml-2 text-muted-foreground">{accountOnly.size} 个，仅被用户入口使用，由线路生成</span>
                      </span>
                      <ChevronDown aria-hidden="true" className="size-4 shrink-0 text-muted-foreground transition-transform group-open/relay:rotate-180 motion-reduce:transition-none" />
                    </summary>
                    <div className="border-t p-3">
                      <ServerConnectorEditor
                        program={program}
                        schemaVersion={schemaVersion}
                        label={identityLabel}
                        include={(id) => accountOnly.has(id)}
                        footnote={false}
                        onChange={(next) => onConnectorsChange(programIndex, program, next)}
                        onEditConnection={(id, focusLabel) => onOpenConnectorConnection(programIndex, id, focusLabel)}
                        onRemove={(id) => onRemoveConnector(programIndex, id)}
                      />
                    </div>
                  </details>
                )}
              </> : <p className="text-sm text-muted-foreground">{program.egress?.length ? `使用 ${program.egress.length} 个顺序出口。` : program.connectors?.length ? "连接器仅供查看。" : "未添加上游代理"}</p>}
              {!!program.connectors?.some((connector) => connector.via) && <details className="text-sm">
                <summary className="cursor-pointer text-muted-foreground hover:text-foreground">连接器路径</summary>
                <ul className="space-y-2 pt-2">
                  {program.connectors.map((connector, index) => <li key={`${connector.id}:${index}`}>
                    <p>{connector.id}：{connectorPath(program, connector.id)}</p>
                    <p className="text-muted-foreground">{connector.via ? `经由连接器 ${connector.via}` : "无上游连接器"}</p>
                  </li>)}
                </ul>
              </details>}
              {(canBalance || !!program.balancers?.length) && (
                <section aria-label={`${identityLabel}的健康检查与出站选择`} className="min-w-0 space-y-3 pt-2">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <h5 className="text-sm font-medium">自动选择</h5>
                      <p className="text-xs text-muted-foreground">按健康检查在多个代理之间选择延迟较低的一个</p>
                    </div>
                    {!editReason && <ActionButton variant="outline" size="sm" leadingIcon={<Plus aria-hidden="true" />} disabled={!canBalance} aria-label={`${identityLabel} 添加健康检查组`} onClick={() => {
                  const connectors = balancerConnectors(program);
                  if (connectors.length < 2) return;
                  const id = `health-${globalThis.crypto?.randomUUID?.().replaceAll("-", "").slice(0, 12) || Date.now().toString(36)}`;
                  onBalancersChange(programIndex, [...(program.balancers || []), { id, name: "自动选择", kind: "url-test", connectorIds: connectors.slice(0, 2).map((item) => item.id), intervalSeconds: program.instance.adapterId === "routeweaver/managed-xray" ? 60 : 180, toleranceMs: program.instance.adapterId === "routeweaver/managed-sing-box" ? 50 : 0 }]);
                }}>添加自动选择组</ActionButton>}
                  </div>
                  {program.balancers?.length ? program.balancers.map((group) => {
                const update = (patch: Partial<ServerBalancer>) => onBalancersChange(programIndex, program.balancers!.map((item) => item.id === group.id ? { ...item, ...patch } : item));
                const leastLoad = group.xrayLeastLoad || {};
                const updateLeastLoad = (patch: Partial<NonNullable<ServerBalancer["xrayLeastLoad"]>>) => update({ xrayLeastLoad: { ...leastLoad, ...patch } });
                const groupConnectors = balancerConnectors(program).filter((connector) => group.connectorIds.includes(connector.id));
                const sourceFilter = sourceFilters[group.id] || {};
                const hasSourceFilter = !!(sourceFilter.protocol || sourceFilter.region || sourceFilter.namePattern || sourceFilter.tags?.length);
                const updateSourceFilter = (patch: Partial<EndpointFilter>) => setSourceFilters((current) => ({
                  ...current,
                  [group.id]: { ...current[group.id], ...patch },
                }));
                return <fieldset key={group.id} className="grid min-w-0 gap-3 rounded-md border bg-card p-4 sm:grid-cols-2" aria-label={`健康检查组 ${group.name}`}>
                  <label className="grid gap-1 text-sm">组名<Input aria-label="健康检查组名称" value={group.name} onChange={(event) => update({ name: event.target.value })} /></label>
                  <label className="grid gap-1 text-sm">测速地址<Input aria-label="健康检查地址" value={group.probeUrl || ""} placeholder="https://www.gstatic.com/generate_204" onChange={(event) => update({ probeUrl: event.target.value || undefined })} /></label>
                  <label className="grid gap-1 text-sm">检查间隔（秒）<Input aria-label="健康检查间隔" type="number" min={10} max={3600} value={group.intervalSeconds || 180} onChange={(event) => update({ intervalSeconds: Number(event.target.value) })} /></label>
                  {program.instance.adapterId === "routeweaver/managed-sing-box" && <label className="grid gap-1 text-sm">切换容差（毫秒）<Input aria-label="延迟切换容差" type="number" min={0} max={2000} value={group.toleranceMs || 0} onChange={(event) => update({ toleranceMs: Number(event.target.value) })} /></label>}
                  {program.instance.adapterId === "routeweaver/managed-xray" && <label className="grid gap-1 text-sm">Xray 选择策略<ChoiceSelect aria-label="Xray 选择策略" value={group.strategy || "leastPing"} options={[{ value: "leastPing", label: "最低延迟" }, { value: "leastLoad", label: "稳定性优先" }]} onValueChange={(value) => update({ strategy: value as "leastPing" | "leastLoad", xrayLeastLoad: value === "leastLoad" ? group.xrayLeastLoad || {} : undefined })} /></label>}
                  {program.instance.adapterId === "routeweaver/managed-xray" && (group.strategy || "leastPing") === "leastLoad" && <section className="grid min-w-0 gap-3 border-t pt-3 sm:col-span-2" aria-label="Xray 稳定性策略设置">
                    <p className="text-sm text-muted-foreground">根据探测延迟波动筛选稳定线路；可限制最大延迟、保留线路数并调整线路权重。</p>
                    <div className="grid min-w-0 gap-3 sm:grid-cols-3">
                      <label className="grid gap-1 text-sm">最多选择线路数<Input aria-label="leastLoad 最多线路数" type="number" min={0} max={100} value={leastLoad.expected ?? ""} onChange={(event) => updateLeastLoad({ expected: event.target.value === "" ? undefined : Number(event.target.value) })} /></label>
                      <label className="grid gap-1 text-sm">最大延迟（毫秒）<Input aria-label="leastLoad 最大延迟" type="number" min={0} max={600000} value={leastLoad.maxRttMs ?? ""} onChange={(event) => updateLeastLoad({ maxRttMs: event.target.value === "" ? undefined : Number(event.target.value) })} /></label>
                      <label className="grid gap-1 text-sm">可接受失败率（0–1）<Input aria-label="leastLoad 可接受失败率" type="number" min={0} max={1} step={0.01} value={leastLoad.failureTolerance ?? ""} onChange={(event) => updateLeastLoad({ failureTolerance: event.target.value === "" ? undefined : Number(event.target.value) })} /></label>
                    </div>
                    <div className="grid gap-2">
                      <span className="text-sm font-medium">延迟波动基线（毫秒）</span>
                      {leastLoad.baselinesMs?.map((baseline, index) => <div key={`${group.id}-baseline-${index}`} className="flex items-center gap-2">
                        <Input aria-label={`leastLoad 波动基线 ${index + 1}`} type="number" min={1} max={600000} value={baseline} onChange={(event) => updateLeastLoad({ baselinesMs: leastLoad.baselinesMs!.map((value, itemIndex) => itemIndex === index ? Number(event.target.value) : value) })} />
                        <ActionButton variant="outline" aria-label={`删除波动基线 ${index + 1}`} onClick={() => updateLeastLoad({ baselinesMs: leastLoad.baselinesMs!.filter((_, itemIndex) => itemIndex !== index) })}>删除</ActionButton>
                      </div>)}
                      <ActionButton variant="outline" onClick={() => updateLeastLoad({ baselinesMs: [...(leastLoad.baselinesMs || []), 100] })}>添加波动基线</ActionButton>
                    </div>
                    <div className="grid gap-2">
                      <span className="text-sm font-medium">线路权重</span>
                      {groupConnectors.map((connector) => {
                        const cost = leastLoad.costs?.find((item) => !item.regexp && item.match === connector.id);
                        return <label key={connector.id} className="grid gap-1 text-sm sm:grid-cols-[minmax(0,1fr)_10rem] sm:items-center">
                          <span>{connector.name || connector.id}</span>
                          <Input aria-label={`leastLoad 权重 ${connector.name || connector.id}`} type="number" min={0.01} max={1000} step={0.1} placeholder="核心默认值" value={cost?.value ?? ""} onChange={(event) => {
                            const costs = (leastLoad.costs || []).filter((item) => item.regexp || item.match !== connector.id);
                            if (event.target.value !== "") costs.push({ match: connector.id, value: Number(event.target.value) });
                            updateLeastLoad({ costs });
                          }} />
                        </label>;
                      })}
                      <p className="text-xs text-muted-foreground">权重越大，线路越少被选中。</p>
                    </div>
                  </section>}
                  <div className="grid gap-2 sm:col-span-2">
                    <span className="text-sm font-medium">参与探测的连接器</span>
                    {balancerConnectors(program).map((connector) => <label key={connector.id} className="flex items-center gap-2 text-sm"><Checkbox checked={group.connectorIds.includes(connector.id)} onCheckedChange={(checked) => update({ connectorIds: checked === true ? [...new Set([...group.connectorIds, connector.id])] : group.connectorIds.filter((id) => id !== connector.id) })} />{connector.name || connector.id}</label>)}
                  </div>
                  <div className="grid gap-2 sm:col-span-2">
                    <h5 className="text-sm font-medium">订阅来源节点</h5>
                    {group.sources?.length ? <ul className="space-y-1 text-sm text-muted-foreground">
                      {group.sources.map((source) => {
                        const ownedSource = source.ownerId ? sourceOptions.find((item) => item.id === source.sourceId && item.ownerId === source.ownerId) : undefined;
                        const latest = ownedSource?.snapshot?.snapshotId;
const filterSummary = source.filter ? [source.filter.protocol, source.filter.region, source.filter.namePattern ? `名称匹配 ${source.filter.namePattern}` : undefined, source.filter.tags?.length ? `标签 ${source.filter.tags.join("、")}` : undefined].filter(Boolean).join("，") : "全部可用节点";
                        return <li key={`${source.ownerId || "legacy"}:${source.sourceId}`}>
{ownedSource?.name || source.sourceId}，{source.connectorIds.length} 个节点，{filterSummary}，快照 {source.snapshotId}
                          {!source.ownerId ? <span className="text-muted-foreground">（旧记录未保存来源账号）</span> : null}
                          {latest && latest !== source.snapshotId ? <span className="text-warning">（有新快照）</span> : null}
                          {source.ownerId && ownedSource ? <label className="flex items-center gap-2 text-foreground">
                            <Checkbox
                              checked={source.followUpdates === true}
                              aria-label={`自动跟进订阅来源 ${ownedSource.name || source.sourceId}`}
                              onCheckedChange={(checked) => onBalancersChange(programIndex, (program.balancers || []).map((item) => item.id !== group.id ? item : {
                                ...item,
                                sources: item.sources?.map((candidate) => candidate.ownerId === source.ownerId && candidate.sourceId === source.sourceId
                                  ? { ...candidate, followUpdates: checked === true }
                                  : candidate),
                              }))}
                            />自动跟进已接受的更新
                          </label> : null}
                          {source.followUpdates && ownedSource ? <span className="block text-xs">来源接受新快照后会更新已保存草稿；检查并发布后才会应用。</span> : null}
                          {latest && latest !== source.snapshotId && ownedSource ? <ActionButton
                            variant="outline"
                            size="sm"
                            aria-label={`更新订阅来源 ${ownedSource.name || source.sourceId}`}
                            onClick={() => onImportSource?.(programIndex, program.listener.id, group.id, source.sourceId, source.filter)}
                          >更新快照</ActionButton> : null}
                        </li>;
                      })}
                    </ul> : <p className="text-sm text-muted-foreground">尚未导入订阅节点。</p>}
                    <div className="flex flex-wrap items-center gap-2">
                      <label className="grid gap-1 text-sm">节点协议<ChoiceSelect
                        aria-label={`订阅节点协议筛选 ${group.name}`}
                        value={sourceFilter.protocol || "all"}
                        options={[{ value: "all", label: "全部协议" }, ...["vless", "vmess", "trojan", "shadowsocks", "socks", "http", "hysteria2", "tuic", "anytls"].map((protocol) => ({ value: protocol, label: protocol }))]}
                        onValueChange={(value) => updateSourceFilter({ protocol: value === "all" ? undefined : value })}
                      /></label>
                      <label className="grid gap-1 text-sm">地区<Input aria-label={`订阅节点地区筛选 ${group.name}`} placeholder="全部地区" value={sourceFilter.region || ""} onChange={(event) => updateSourceFilter({ region: event.target.value || undefined })} /></label>
                      <label className="grid gap-1 text-sm">名称正则<Input aria-label={`订阅节点名称筛选 ${group.name}`} placeholder="留空包含全部名称" value={sourceFilter.namePattern || ""} onChange={(event) => updateSourceFilter({ namePattern: event.target.value || undefined })} /></label>
                      <label className="grid gap-1 text-sm">标签（逗号分隔）<CommaSeparatedInput aria-label={`订阅节点标签筛选 ${group.name}`} placeholder="必须同时包含这些标签" value={sourceFilter.tags || []} onValuesChange={(tags) => updateSourceFilter({ tags })} /></label>
                      <ChoiceSelect
                        aria-label={`选择订阅来源 ${group.name}`}
                        value={undefined}
                        placeholder="选择来源并导入节点"
                        options={sourceOptions.filter((item) => item.enabled && item.snapshot?.snapshotId).map((item) => ({ value: item.id, label: `${item.name}（${item.snapshot?.endpoints.length || 0} 个节点）` }))}
                        onValueChange={(sourceID) => {
                          if (sourceID && onImportSource) {
                            const existingFilter = group.sources?.find((item) => item.sourceId === sourceID && item.ownerId === sourceOptions.find((option) => option.id === sourceID)?.ownerId)?.filter;
                            const selectedFilter = hasSourceFilter ? sourceFilter : existingFilter;
                            onImportSource(programIndex, program.listener.id, group.id, sourceID, selectedFilter);
                          }
                        }}
                      />
                    </div>
                    {sourceOptionsLoading && <p role="status" className="text-sm text-muted-foreground">正在读取订阅来源</p>}
                    {sourceOptionsError && <div className="flex flex-wrap items-center gap-2 text-sm text-destructive"><span>无法读取订阅来源：{sourceOptionsError}</span><ActionButton variant="outline" onClick={onRetrySourceOptions}>重试</ActionButton></div>}
                    {!sourceOptionsLoading && !sourceOptionsError && sourceOptions.filter((item) => item.enabled && item.snapshot?.snapshotId).length === 0 && <p className="text-sm text-muted-foreground">当前账号没有已启用且已接收的订阅来源。</p>}
                    <ul className="list-disc space-y-1 pl-4 text-xs leading-relaxed text-muted-foreground">
                      <li>筛选条件同时生效，并会随已接受的新快照重新计算。</li>
                      <li>导入的连接凭据只进入部署草稿，检查并发布后才影响核心；来源 URL 和原始订阅内容不会复制。</li>
                    </ul>
                  </div>
                  {program.instance.adapterId === "routeweaver/managed-xray" && <label className="grid gap-1 text-sm">全部不可用时转向<ChoiceSelect aria-label="健康检查备用连接器" value={group.fallbackId || "none"} options={[{ value: "none", label: "不指定" }, ...balancerConnectors(program).filter((item) => !group.connectorIds.includes(item.id)).map((item) => ({ value: item.id, label: item.id }))]} onValueChange={(value) => update({ fallbackId: value === "none" ? undefined : value })} /></label>}
                  <div className="flex items-end"><ActionButton variant="outline" onClick={() => onBalancersChange(programIndex, program.balancers!.filter((item) => item.id !== group.id))}>删除健康检查组</ActionButton></div>
                </fieldset>;
              }) : null}
                </section>
              )}
            </div>
          </section>
          <section aria-label={`${identityLabel}的用户入口`} className="min-w-0 pb-4">
            <SectionHeading
              title="用户入口"
              description={principals.length ? `${principals.length} 个账号通过此监听连接，账号与授权在用户和线路中管理` : "暂无账号使用此监听"}
              action={principalsCollapsible && (
                <ActionButton
                  variant="outline"
                  size="sm"
                  aria-expanded={principalsOpen}
                  onClick={() => setPrincipalsExpanded((current) => {
                    const next = new Set(current);
                    if (next.has(key)) next.delete(key); else next.add(key);
                    return next;
                  })}
                >
                  {principalsOpen ? "收起" : `查看 ${principals.length} 个账号`}
                </ActionButton>
              )}
            />
            {principals.length > 0 && principalsOpen && (
              <ul className="mx-5 divide-y rounded-md border text-sm">
                {principals.map((principal, index) => (
                  <li
                    key={`${principal.subjectId}:${index}`}
                    className="grid min-w-0 items-center gap-x-4 gap-y-1 px-3 py-2 sm:grid-cols-[minmax(0,1.3fr)_minmax(0,1fr)_auto_auto]"
                  >
                    <span className="truncate" title={principal.accountId}>账号 {principal.accountId}</span>
                    <span className="truncate text-muted-foreground" title={principal.routeId}>线路 {principal.routeId}</span>
                    <span>{actionLabel(program, principal.action)}</span>
                    <ActionButton variant="ghost" size="sm"
                      aria-label={`检查入口来源 ${identityLabel} 用户入口 ${index + 1}`}
                      onClick={() => onOpenUserEntry(programIndex, index, `检查入口来源 ${identityLabel} 用户入口 ${index + 1}`)}>
                      检查来源
                    </ActionButton>
                  </li>
                ))}
              </ul>
            )}
          </section>
          {!!program.resources?.length && (
            <section aria-label={`${identityLabel}的规则资源`} className="min-w-0 pb-4">
              <SectionHeading title="规则资源" description="规则引用的域名或 IP 列表；位置与版本在完整 JSON 中维护" />
              <ul className="mx-5 divide-y rounded-md border text-sm">
                {program.resources.map((resource, index) => (
                  <li key={`${resource.id}:${index}`} className="flex flex-wrap items-baseline justify-between gap-2 px-3 py-2">
                    <span className="font-medium">{resource.name || resource.id}</span>
                    <span className="text-xs text-muted-foreground">
                      {(resource.formats || []).map((f) => `${f.format}${f.formatVersion ? ` 版本 ${f.formatVersion}` : ""}`).join(" / ")}
                    </span>
                  </li>
                ))}
              </ul>
              {usesXrayRules(program) && (
                <p className="px-5 pt-2 text-sm text-destructive">此 Xray 核心不支持规则资源，检查不会通过。</p>
              )}
            </section>
          )}
          <details open={needsIdentity} aria-label="技术信息" className="group/tech px-5 py-3 text-xs">
            <summary className="cursor-pointer text-muted-foreground hover:text-foreground">技术信息</summary>
            <dl className="mt-3 grid gap-x-6 gap-y-2 sm:grid-cols-3">
              <div>
                <dt className="text-muted-foreground">核心标识</dt>
                <dd className="font-mono">{program.instance.id}</dd>
              </div>
              <div>
                <dt className="text-muted-foreground">监听标识</dt>
                <dd className="font-mono">{program.listener.id}</dd>
              </div>
              <div>
                <dt className="text-muted-foreground">核心类型</dt>
                <dd className="font-mono">{program.instance.adapterId}</dd>
              </div>
              {!!program.rules?.length && <div className="sm:col-span-3">
                <dt className="text-muted-foreground">规则标识</dt>
                <dd className="font-mono">{program.rules.map((rule, index) => `${index + 1}. ${rule.id}`).join("  ")}</dd>
              </div>}
              {program.resources?.map((resource, index) => (
                <div key={`${resource.id}:${index}`} className="sm:col-span-3">
                  <dt className="text-muted-foreground">资源 {resource.name || resource.id}</dt>
                  <dd className="font-mono">{resource.id}  快照 {resource.formats?.[0]?.revision || "未指定"}</dd>
                </div>
              ))}
            </dl>
          </details>
        </div>
      </section>
    );
  };
  return (
    <div className="min-w-0">
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-b px-5 py-4">
        <div className="min-w-0 space-y-1">
          <h2 className="text-base font-semibold tracking-tight">
            监听与转发
            <span className="ml-2 text-sm font-normal text-muted-foreground">{programs.length} 个监听</span>
          </h2>
          {note && <p className="text-sm text-muted-foreground">{note}</p>}
        </div>
        <ActionButton onClick={onEditJSON} variant="outline" size="sm">
          编辑转发设置
        </ActionButton>
      </div>
      {programViews.length > 1 ? (
        <div className="grid min-w-0 lg:grid-cols-[16rem_minmax(0,1fr)]">
          <nav aria-label="监听列表" className="max-h-80 overflow-y-auto border-b py-2 lg:max-h-none lg:border-r lg:border-b-0">
            {serverGroups.map((group) => (
              <div key={group.host} className="py-1">
                <p className="px-4 pt-1 pb-1 text-xs font-medium text-muted-foreground">{group.host}</p>
                <ul>
                  {group.views.map((view) => {
                    const current = view.viewIndex === safeSelected;
                    return (
                      <li key={view.viewIndex}>
                        <button
                          type="button"
                          aria-label={view.identityLabel}
                          aria-current={current ? "true" : undefined}
                          onClick={() => setSelected(view.viewIndex)}
                          className={cn(
                            "flex w-full min-w-0 items-center gap-2 border-l-2 border-transparent px-4 py-2 text-left outline-none transition-colors hover:bg-muted/60 focus-visible:bg-muted/60 focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring motion-reduce:transition-none",
                            current && "border-l-primary bg-accent hover:bg-accent",
                          )}
                        >
                          <span className="min-w-0 flex-1">
                            <span className={cn("block truncate text-sm", current ? "font-semibold text-foreground" : "font-medium")}>{view.listenerName}</span>
                            <span className="block truncate font-mono text-xs text-muted-foreground">{view.program.listener.connection?.protocol || "未知协议"} {view.program.listener.connection?.port ?? ""}</span>
                          </span>
                          <span className="max-w-24 shrink-0 truncate text-xs text-muted-foreground">{outcomeSummary(view.program)}</span>
                        </button>
                      </li>
                    );
                  })}
                </ul>
              </div>
            ))}
          </nav>
          {renderDetail(programViews[safeSelected])}
        </div>
      ) : programViews[0] ? renderDetail(programViews[0]) : (
        <p className="px-5 py-4 text-sm text-muted-foreground">此转发路径还没有监听</p>
      )}
    </div>
  );
}

const principalPreview = 6;
function extraConnectorKinds(program: ServerProgram) {
  return [
    supportsWireGuardConnector(program.instance) && { kind: "wireguard" as const, label: "WireGuard", action: "新增 WireGuard" },
    supportsOpenVPNConnector(program.instance) && { kind: "openvpn" as const, label: "OpenVPN", action: "新增 OpenVPN" },
    supportsOpenConnectConnector(program.instance) && { kind: "openconnect" as const, label: "OpenConnect", action: "新增 OpenConnect" },
    supportsTailscaleEndpoint(program.instance) && { kind: "tailscale" as const, label: "Tailscale", action: "新增 Tailscale endpoint" },
  ].filter((item): item is { kind: "wireguard" | "openvpn" | "openconnect" | "tailscale"; label: string; action: string } => !!item);
}
const ruleRow = "grid min-w-0 gap-2 px-5 py-3 md:grid-cols-[3.5rem_minmax(0,1fr)_minmax(11rem,15rem)_6.5rem] md:items-start md:gap-4";

function SectionHeading({ title, description, action }: { title: string; description?: string; action?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-start justify-between gap-x-4 gap-y-2 px-5 pt-4 pb-3">
      <div className="min-w-0 space-y-0.5">
        <h4 className="text-sm font-semibold">{title}</h4>
        {description && <p className="text-xs text-muted-foreground">{description}</p>}
      </div>
      {action}
    </div>
  );
}



