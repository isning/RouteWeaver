import { useId, useRef } from "react";
import { useQuery } from "@tanstack/react-query";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { request } from "./api";
import type { MatchExpression, ServerProgram } from "./types";
import {
  conditionDepthLimit, conditionEditable, conditionInputError, conditionTreeDepth,
  hasStructuredConditions, getLeafConditionOptions, isGeoCondition, selectableConditionResources,
  understoodConditionTree,
} from "./server-condition-model";
export { conditionEditable, conditionInputError } from "./server-condition-model";

type Props = {
  program: ServerProgram;
  schemaVersion: string;
  match: MatchExpression;
  label: string;
  onChange: (match: MatchExpression) => void;
};

type XrayGeoCatalog = { geoip: string[]; geosite: string[]; geositeAttributes: Record<string, string[]> };

export function ServerConditionEditor(props: Props) {
  const root = useRef<HTMLDivElement>(null);
  return <div ref={root} tabIndex={-1} role="group" aria-label={`${props.label}编辑器`} className="min-w-0">
    <ConditionNode {...props} depth={0} focusAfterRemove={() => root.current?.focus()} />
  </div>;
}
function ConditionNode({ program, schemaVersion, match, label, onChange, depth, onRemove, focusAfterRemove }: Props & {
  depth: number;
  onRemove?: () => void;
  focusAfterRemove: () => void;
}) {
  const id = useId();
  const geoCatalog = useQuery({
    queryKey: ["xray-geodata-catalog"],
    queryFn: () => request<XrayGeoCatalog>("/admin/server-geodata/catalog"),
    enabled: program.instance.adapterId === "routeweaver/managed-xray" && isGeoCondition(match.op),
    staleTime: 5 * 60_000,
  });
  const { confirm, confirming } = useDiscardConfirmation(label);
  const latest = useRef({ match, program, onRemove, onChange });
  latest.current = { match, program, onRemove, onChange };
  if (depth > conditionDepthLimit || !conditionEditable(program, schemaVersion, match)) {
    return <div className="min-w-0 rounded-md border p-3"><p className="text-sm font-medium">{label}</p><p className="text-sm text-muted-foreground">{match.op === "interface-address" ? "此条件仅支持 sing-box；当前核心不支持。原设置会保留。" : "此条件保留原样，请在完整 JSON 中修改。"}</p></div>;
  }
  const structured = hasStructuredConditions(program);
  const supportsResources = program.instance.adapterId === "routeweaver/managed-sing-box";
  const group = ["and", "or", "not"].includes(match.op);
  const children = match.children || [];
  const removable = understoodConditionTree(match);
  const resources = selectableConditionResources(program);
  const error = group ? (!children.length ? "请为分组添加条件。" : match.op === "not" && children.length !== 1 ? "取反必须包含一个条件，请在完整 JSON 中修复。" : undefined) : conditionInputError(program, schemaVersion, match);
  const canWrap = structured && depth + conditionTreeDepth(match) < conditionDepthLimit;
  const change = (next: MatchExpression) => onChange(next);
  const remove = (unwrap: boolean) => confirm({
    title: `${label}${unwrap ? "移除分组" : "删除条件"}`,
    description: unwrap ? (match.op === "not" ? "移除取反后，将直接匹配其中的条件。" : "移除分组，保留其中的条件。") : "删除此条件及其子条件，会改变规则匹配范围。",
    confirmLabel: unwrap ? "移除分组" : "删除条件", cancelLabel: "取消",
  }, (stillCurrent) => {
    if (!stillCurrent() || latest.current.match !== match || latest.current.program !== program) return;
    focusAfterRemove();
    if (unwrap) latest.current.onChange(children[0]);
    else latest.current.onRemove?.();
  });
  const add = (op: string) => change({ ...match, children: [...children, { op, value: op === "resource" ? resources[0].id : op === "server-principal" ? program.principals?.[0]?.subjectId || "" : "" }] });
  const leafOptions = [...getLeafConditionOptions(program).map(option => ({ ...option, disabled: option.value === "application-protocol" && !program.listener.sniff })), ...(supportsResources ? [{ value: "resource", label: "规则资源", disabled: resources.length === 0 && match.op !== "resource" }] : [])];
  return <fieldset className={depth < 2 ? "min-w-0 space-y-3 rounded-md border p-2 sm:p-3" : "min-w-0 space-y-3 border-0 p-0"}>
    <legend className="max-w-full break-words px-1 text-sm font-medium">{label}</legend>
    {group ? <>
      {match.op === "not" ? <p className="text-sm">不满足以下条件</p> : <ChoiceSelect
        aria-label={`${label}组合方式`} value={match.op}
        options={[{ value: "and", label: "满足全部条件" }, { value: "or", label: "满足任一条件" }]}
        onValueChange={(op) => { if (op === "and" || op === "or") change({ ...match, op }); }} />}
      {children.map((child, index) => <ConditionNode key={index} program={program} schemaVersion={schemaVersion}
        match={child} depth={depth + 1} focusAfterRemove={focusAfterRemove} label={`${label}子条件 ${index + 1}`}
        onChange={(next) => change({ ...match, children: children.map((current, at) => at === index ? next : current) })}
        onRemove={match.op !== "not" && children.length > 1 ? () => change({ ...match, children: children.filter((_, at) => at !== index) }) : undefined} />)}
      {depth < conditionDepthLimit && (match.op !== "not" || children.length === 0) && <div className="flex flex-wrap gap-2">
        <ActionButton type="button" variant="outline" aria-label={`${label}添加域名条件`} onClick={() => add("domain")}>添加条件</ActionButton>
        {supportsResources && resources.length > 0 && <ActionButton type="button" variant="outline" aria-label={`${label}添加资源条件`} onClick={() => add("resource")}>添加资源条件</ActionButton>}
      </div>}
    </> : <div className="grid min-w-0 gap-3 sm:grid-cols-2">
      <ChoiceSelect aria-label={`${label}类型`} value={match.op} options={leafOptions}
        onValueChange={(op) => {
          if (!op || op === match.op || !leafOptions.some((option) => option.value === op && !option.disabled)) return;
          // Leaf type changes are explicit. Never silently carry a resource ID as a domain.
          const value = op === "resource" ? resources[0]?.id : op === "server-principal" ? program.principals?.[0]?.subjectId || "" : op === "ip-version" ? "4" : (["resource", "ip-version", "server-principal"].includes(match.op) || isGeoCondition(match.op) || isGeoCondition(op)) ? "" : match.value;
          if (value !== undefined) change({ ...match, op, value });
        }} />
      {match.op === "resource" ? <ChoiceSelect aria-label={`${label}资源`} aria-invalid={!!error} aria-describedby={error ? `${id}-error` : undefined}
        value={match.value || ""} options={[
          ...(!resources.some((resource) => resource.id === match.value) ? [{ value: match.value || "", label: `不可用资源：${match.value || "未选择"}`, disabled: true }] : []),
          ...resources.map((resource) => ({ value: resource.id, label: resource.name || resource.id, description: resource.name ? resource.id : undefined })),
        ]} onValueChange={(value) => { if (value !== undefined && resources.some((resource) => resource.id === value)) change({ ...match, value }); }} /> : ["network", "application-protocol", "ip-version"].includes(match.op) ? <ChoiceSelect
          aria-label={`${label}值`} aria-invalid={!!error} aria-describedby={error ? `${id}-error` : undefined}
          placeholder={match.op === "ip-version" ? "选择 IP 版本" : "选择协议"} value={match.value}
          options={(match.op === "ip-version" ? ["4", "6"] : match.op === "network" ? ["tcp", "udp"] : ["http", "tls", "quic"]).map(value => ({ value, label: match.op === "ip-version" ? `IPv${value}` : value.toUpperCase() }))}
          onValueChange={(value) => { if (value) change({ ...match, value }); }} /> : match.op === "server-principal" ? <ChoiceSelect
          aria-label={`${label}用户`} aria-invalid={!!error} aria-describedby={error ? `${id}-error` : undefined}
          placeholder="选择用户账号" value={match.value}
          options={[
            ...(!(program.principals || []).some((principal) => principal.subjectId === match.value) ? [{ value: match.value || "", label: "用户不在此监听授权中", disabled: true }] : []),
            ...(program.principals || []).map((principal) => ({ value: principal.subjectId, label: principal.accountId || principal.subjectId })),
          ]} onValueChange={(value) => { if (value && program.principals?.some((principal) => principal.subjectId === value)) change({ ...match, value }); }} /> : isGeoCondition(match.op) && program.instance.adapterId === "routeweaver/managed-xray" ? <div className="grid min-w-0 gap-2">
          <Input aria-label={`${label}值`} aria-invalid={!!error} aria-describedby={error ? `${id}-error` : undefined}
            placeholder={match.op === "geoip" ? "例如 private 或 !private" : "例如 google@cn"}
            value={match.value || ""} onChange={(event) => change({ ...match, value: event.target.value })} />
          {geoCatalog.data && <ChoiceSelect aria-label={`${label}浏览可用分类`} selectedLabel="浏览当前可用分类" value={undefined} options={[
            ...(match.op === "geoip" ? geoCatalog.data.geoip.flatMap(code => [
              { value: code, label: code },
              { value: `!${code}`, label: `排除 ${code}` },
            ]) : geoCatalog.data.geosite.flatMap(code => [
              { value: code, label: code },
              ...(geoCatalog.data.geositeAttributes[code] || []).map(attribute => ({ value: `${code}@${attribute}`, label: `${code}@${attribute}` })),
            ])),
          ]} onValueChange={(value) => { if (value) change({ ...match, value }); }} />}
          {geoCatalog.isError && <p role="status" className="text-xs text-muted-foreground">分类列表不可用，可直接填写代码</p>}
        </div> : <Input
          aria-label={`${label}值`} aria-invalid={!!error} aria-describedby={error ? `${id}-error` : undefined}
          placeholder={match.op === "interface-address" ? "eth0=192.0.2.0/24" : match.op === "vless-route" ? "例如 1、14 或 100-200" : match.op === "geoip" ? "例如 private 或 !private" : match.op === "geosite" ? "例如 google@cn" : match.op === "domain-keyword" ? "例如 video" : match.op === "domain-regex" ? "例如 ^([a-z0-9-]+\\.)?example\\.com$" : undefined}
          value={match.value || ""} onChange={(event) => change({ ...match, value: event.target.value })} />}
    </div>}
    {isGeoCondition(match.op) && program.instance.adapterId === "routeweaver/managed-sing-box" && <p className="text-xs text-muted-foreground">服务器从 GitHub 下载 MetaCubeX SRS 规则集。</p>}
    {match.op === "interface-address" && <p className="text-xs text-muted-foreground">匹配指定网卡上配置的地址范围。</p>}
    {match.op === "local-ip-cidr" && <p className="text-xs text-muted-foreground">匹配连接到达的本地监听 IP；UDP 按监听绑定地址匹配。</p>}
    {match.op === "vless-route" && <p className="text-xs text-muted-foreground">匹配 VLESS UUID 第 7–8 字节携带的路由号；客户端需自行设置该编号。</p>}
    {match.op === "server-principal" && <p className="text-xs text-muted-foreground">只匹配此监听已授权用户的连接，可与域名、网段和端口条件组合。</p>}
    {error && <p id={`${id}-error`} role="alert" className="text-sm text-destructive">{error}</p>}
    <div className="flex flex-wrap gap-2">
      {canWrap && ["and", "or", "not"].map((op) => <ActionButton key={op} type="button" variant="outline"
        aria-label={`${label}${op === "not" ? "取反" : op === "and" ? "组合全部条件" : "组合任一条件"}`}
        onClick={() => change({ op, children: [match] })}>{op === "not" ? "取反" : op === "and" ? "组合全部条件" : "组合任一条件"}</ActionButton>)}
      {group && children.length === 1 && removable && <ActionButton type="button" variant="outline" aria-label={`${label}移除分组`} disabled={confirming} onClick={() => remove(true)}>移除分组</ActionButton>}
      {onRemove && removable && <ActionButton type="button" variant="outline" aria-label={`${label}删除条件`} disabled={confirming} onClick={() => remove(false)}>删除条件</ActionButton>}
    </div>
  </fieldset>;
}
