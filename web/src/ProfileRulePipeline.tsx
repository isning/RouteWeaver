import { useMemo, useState, type ReactNode } from "react";
import {
  ArrowDown,
  ArrowUp,
  ChevronUp,
  ClipboardPaste,
  FileText,
  GripVertical,
  Pencil,
  Plus,
  Search,
  Sparkles,
  Trash2,
  X,
} from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, type Choice } from "@/ui-patterns/choice-select";
import { MatchEditor } from "./ProfileMatchEditor";
import type { ActionRef, MatchExpression, RuleResource } from "./types";

export interface DraftRule {
  id: string;
  match: MatchExpression;
  action: ActionRef | null;
}

export interface ParsedQuickRule {
  match: MatchExpression;
  label: string;
}

const OP_LABELS: Record<string, { label: string; tone: "ruleset" | "domain" | "ip" | "logic" | "other" }> = {
  resource: { label: "规则文件", tone: "ruleset" },
  "domain-suffix": { label: "域名后缀", tone: "domain" },
  domain: { label: "完整域名", tone: "domain" },
  "domain-keyword": { label: "域名包含关键字", tone: "domain" },
  "domain-regex": { label: "域名正则表达式", tone: "domain" },
  "ip-cidr": { label: "IP 网段", tone: "ip" },
  "source-ip-cidr": { label: "来源 IP 网段", tone: "ip" },
  "source-ip-private": { label: "来源 IP 非公网", tone: "ip" },
  "destination-ip-private": { label: "目标 IP 非公网", tone: "ip" },
  "ip-is-private": { label: "目标 IP 非公网", tone: "ip" },
  "interface-address": { label: "网卡地址", tone: "ip" },
  "ip-version": { label: "目标 IP 版本", tone: "ip" },
  geoip: { label: "GeoIP 分类", tone: "ip" },
  geosite: { label: "GeoSite 分类", tone: "domain" },
  "destination-port": { label: "目标端口", tone: "other" },
  "source-port": { label: "来源端口", tone: "other" },
  inbound: { label: "入口", tone: "other" },
  network: { label: "传输协议", tone: "other" },
  "network-icmp": { label: "ICMP 网络", tone: "other" },
  "application-protocol": { label: "识别到的协议", tone: "other" },
  "http-header": { label: "HTTP 请求属性", tone: "other" },
  protocol: { label: "识别到的协议", tone: "other" },
  and: { label: "全部满足（AND）", tone: "logic" },
  or: { label: "任一满足（OR）", tone: "logic" },
  not: { label: "不匹配（NOT）", tone: "logic" },
};

const TONE_CLASSES: Record<string, string> = {
  ruleset: "border-primary/40 text-primary bg-primary/5",
  domain: "border-border text-foreground/80 bg-muted/50",
  ip: "border-border text-foreground/80 bg-muted/50",
  logic: "border-foreground/20 text-foreground bg-muted/70",
  other: "border-border text-muted-foreground bg-muted/40",
};

const RULESET_HINTS: Array<{ match: RegExp; samples: string[] }> = [
  { match: /openai/i, samples: ["openai.com", "chatgpt.com", "oaistatic.com", "oaiusercontent.com"] },
  { match: /gemini/i, samples: ["gemini.google.com", "generativelanguage.googleapis.com", "aistudio.google.com"] },
  { match: /claude|anthropic/i, samples: ["claude.ai", "anthropic.com"] },
  { match: /copilot/i, samples: ["copilot.github.com", "githubcopilot.com", "copilot.microsoft.com"] },
  { match: /perplexity/i, samples: ["perplexity.ai"] },
  { match: /grok|xai/i, samples: ["x.ai", "grok.com"] },
  { match: /priv.*domain|private.*domain/i, samples: ["localhost", ".local", ".lan"] },
  { match: /priv.*ip|private.*ip/i, samples: ["192.168.", "10.", "127.", "172.16."] },
  { match: /cn.*domain|geosite.*cn/i, samples: [".cn", "baidu.com", "qq.com", "taobao.com", "bilibili.com", "zhihu.com"] },
  { match: /cn.*ip|geoip.*cn/i, samples: ["114.114.", "223.5.", "119.29."] },
];

export function parseQuickRuleInput(raw: string): ParsedQuickRule | null {
  const s = raw.trim();
  if (!s || s.startsWith("#")) return null;
  const csv = s.replace(/^-\s*/, "");
  if (/^DOMAIN-SUFFIX,/i.test(csv)) {
    const v = csv.split(",")[1]?.trim() || "";
    return v ? { match: { op: "domain-suffix", value: v }, label: "域名后缀" } : null;
  }
  if (/^DOMAIN,/i.test(csv)) {
    const v = csv.split(",")[1]?.trim() || "";
    return v ? { match: { op: "domain", value: v }, label: "完整域名" } : null;
  }
  if (/^DOMAIN-KEYWORD,/i.test(csv)) {
    const v = csv.split(",")[1]?.trim() || "";
    return v ? { match: { op: "domain-keyword", value: v }, label: "关键字" } : null;
  }
  if (/^IP-CIDR6?,/i.test(csv)) {
    const v = csv.split(",")[1]?.trim() || "";
    return v ? { match: { op: "ip-cidr", value: v }, label: "IP 网段" } : null;
  }
  if (/^\*\./.test(csv)) {
    const v = csv.slice(2).trim();
    return v ? { match: { op: "domain-suffix", value: v }, label: "域名后缀" } : null;
  }
  if (/^\d{1,3}(\.\d{1,3}){3}(\/\d{1,2})?$/.test(csv)) {
    const v = csv.includes("/") ? csv : `${csv}/32`;
    return { match: { op: "ip-cidr", value: v }, label: "IP 网段" };
  }
  if (/^[0-9a-f:]+:[0-9a-f:]+\/\d{1,3}$/i.test(csv)) {
    return { match: { op: "ip-cidr", value: csv }, label: "IP 网段" };
  }
  return { match: { op: "domain-suffix", value: csv }, label: "域名后缀" };
}

function ipv4ToInt(ip: string): number | null {
  const parts = ip.split(".");
  if (parts.length !== 4) return null;
  let n = 0;
  for (const p of parts) {
    if (!/^\d+$/.test(p)) return null;
    const v = Number(p);
    if (v < 0 || v > 255) return null;
    n = (n << 8) | v;
  }
  return n >>> 0;
}

function ipv4InCIDR(ip: string, cidr: string): boolean {
  const [net, bitsStr] = cidr.split("/");
  const ipNum = ipv4ToInt(ip);
  const netNum = ipv4ToInt(net || "");
  if (ipNum === null || netNum === null) return false;
  const bits = bitsStr === undefined ? 32 : Number(bitsStr);
  if (!Number.isInteger(bits) || bits < 0 || bits > 32) return false;
  const mask = bits === 0 ? 0 : (~0 << (32 - bits)) >>> 0;
  return (ipNum & mask) === (netNum & mask);
}

export function evaluateMatchExpression(
  expr: MatchExpression,
  query: string,
  resources: RuleResource[],
  depth = 0,
): boolean {
  const q = query.trim().toLowerCase();
  if (!q || !expr || typeof expr.op !== "string" || depth > 8) return false;
  const val = typeof expr.value === "string" ? expr.value : "";
  const children = Array.isArray(expr.children) ? expr.children : [];
  switch (expr.op) {
    case "domain":
      return q === val.toLowerCase();
    case "domain-suffix": {
      const v = val.toLowerCase().replace(/^\./, "");
      return !!v && (q === v || q.endsWith(`.${v}`));
    }
    case "domain-keyword": {
      const v = val.toLowerCase();
      return !!v && q.includes(v);
    }
    case "domain-regex": {
      if (!val) return false;
      try {
        return new RegExp(val, "i").test(q);
      } catch {
        return false;
      }
    }
    case "ip-cidr":
    case "source-ip-cidr": {
      if (!val) return false;
      if (val.includes(".") && q.includes(".")) return ipv4InCIDR(q, val);
      return q.startsWith(val.split("/")[0].toLowerCase());
    }
    case "ip-is-private":
    case "destination-ip-private":
    case "source-ip-private":
      return (
        ipv4InCIDR(q, "10.0.0.0/8") ||
        ipv4InCIDR(q, "172.16.0.0/12") ||
        ipv4InCIDR(q, "192.168.0.0/16") ||
        ipv4InCIDR(q, "127.0.0.0/8")
      );
    case "resource": {
      const res = resources.find((r) => r.id === val);
      const key = `${val} ${res?.name || ""} ${(res?.formats || []).map((f) => f.url || "").join(" ")}`;
      for (const hint of RULESET_HINTS) {
        if (hint.match.test(key)) {
          return hint.samples.some((s) => {
            if (s.startsWith(".")) return q.endsWith(s);
            if (s.endsWith(".")) return q.startsWith(s);
            return q === s || q.endsWith(`.${s}`);
          });
        }
      }
      return false;
    }
    case "and":
      return (
        children.length > 0 &&
        children.every((c) => evaluateMatchExpression(c, q, resources, depth + 1))
      );
    case "or":
      return (
        children.length > 0 &&
        children.some((c) => evaluateMatchExpression(c, q, resources, depth + 1))
      );
    case "not":
      return (
        children.length > 0 &&
        !evaluateMatchExpression(children[0], q, resources, depth + 1)
      );
    default:
      return false;
  }
}

function summarizeMatch(
  expr: MatchExpression,
  resources: RuleResource[],
  depth = 0,
): string {
  if (!expr || typeof expr.op !== "string" || !(expr.op in OP_LABELS)) {
    return "高级/自定义条件（点击查看）";
  }
  if (depth > 8) return "嵌套条件…";
  const val = typeof expr.value === "string" ? expr.value : "";
  const children = Array.isArray(expr.children) ? expr.children : [];
  if (expr.op === "resource") {
    const res = resources.find((r) => r.id === val);
    if (res) return res.name || res.id;
    return val || "未选择规则文件";
  }
  if (expr.op === "domain-suffix") {
    return val ? `*.${val.replace(/^\./, "")}` : "未填写域名后缀";
  }
  if (expr.op === "and" || expr.op === "or") {
    if (!Array.isArray(expr.children)) return "组合条件格式异常（点击查看）";
    const parts = children.map((c) => summarizeMatch(c, resources, depth + 1));
    const sep = expr.op === "and" ? " 且 " : " 或 ";
    return parts.length ? parts.join(sep) : "未添加子条件";
  }
  if (expr.op === "not") {
    const first = children[0];
    return first ? `非 (${summarizeMatch(first, resources, depth + 1)})` : "未设置取反条件";
  }
  if (
    expr.op === "source-ip-private" ||
    expr.op === "destination-ip-private" ||
    expr.op === "ip-is-private"
  ) {
    return "非公网私有 IP";
  }
  return val || "未填写匹配值";
}

function isMatchIncomplete(m?: MatchExpression, depth = 0): boolean {
  if (!m || typeof m.op !== "string" || depth > 8) return true;
  if (!(m.op in OP_LABELS)) return false;
  if (
    m.op === "source-ip-private" ||
    m.op === "destination-ip-private" ||
    m.op === "ip-is-private" ||
    m.op === "network-icmp"
  )
    return false;
  if (m.op === "and" || m.op === "or" || m.op === "not") {
    if (!Array.isArray(m.children) || !m.children.length) return true;
    return m.children.some((child) => isMatchIncomplete(child, depth + 1));
  }
  return typeof m.value !== "string" || !m.value.trim();
}

function isRuleEmpty(rule: DraftRule): boolean {
  return isMatchIncomplete(rule.match);
}

function destinationCategory(action: ActionRef | null): "direct" | "reject" | "proxy" | "unset" {
  if (!action) return "unset";
  if (action.kind === "direct") return "direct";
  if (action.kind === "reject") return "reject";
  return "proxy";
}

const PRESET_PACKS: Array<{
  id: string;
  label: string;
  rules: Array<{ match: MatchExpression; preferKind: "direct" | "reject" | "default" }>;
}> = [
  {
    id: "lan-direct",
    label: "+ 局域网直连",
    rules: [
      { match: { op: "ip-cidr", value: "192.168.0.0/16" }, preferKind: "direct" },
      { match: { op: "ip-cidr", value: "10.0.0.0/8" }, preferKind: "direct" },
      { match: { op: "ip-cidr", value: "172.16.0.0/12" }, preferKind: "direct" },
    ],
  },
  {
    id: "tailscale",
    label: "+ Tailscale 内网",
    rules: [
      { match: { op: "ip-cidr", value: "100.64.0.0/10" }, preferKind: "direct" },
      { match: { op: "domain-suffix", value: "ts.net" }, preferKind: "direct" },
    ],
  },
  {
    id: "ms-copilot",
    label: "+ Microsoft Copilot",
    rules: [
      { match: { op: "domain-suffix", value: "copilot.microsoft.com" }, preferKind: "default" },
      { match: { op: "domain", value: "edgeservices.bing.com" }, preferKind: "default" },
    ],
  },
  {
    id: "cursor-ai",
    label: "+ Cursor / Claude",
    rules: [
      { match: { op: "domain-suffix", value: "cursor.sh" }, preferKind: "default" },
      { match: { op: "domain-suffix", value: "anthropic.com" }, preferKind: "default" },
    ],
  },
];

export interface ProfileRulePipelineProps {
  rules: DraftRule[];
  defaultAction: ActionRef;
  defaultActionLabel: string;
  resources: RuleResource[];
  profileResources: RuleResource[];
  targetAdapterID: string;
  tunEnabled: boolean;
  sniffEnabled: boolean;
  customInboundOptions?: Array<{ value: string; label: string }>;
  ruleActionOptions: Choice[];
  actionValue: (action: ActionRef) => string;
  parseAction: (value: string) => ActionRef;
  actionDisplayLabel: (action: ActionRef) => string;
  actionControlID: (target: { kind: "rule"; id: string }) => string;
  destinationErrors: ReadonlySet<string>;
  retainedActionValues: ReadonlySet<string>;
  newID: (prefix: string) => string;
  onEnableSniff?: () => void;
  onUpdateRules: (nextRules: DraftRule[], addedResources?: RuleResource[]) => void;
  onSelectRuleAction: (index: number, action: ActionRef) => void;
  onOpenGroupTask: (rule: DraftRule, index: number) => void;
  renderActionDetails: (rule: DraftRule, index: number) => ReactNode;
}

export function ProfileRulePipeline({
  rules,
  defaultAction,
  defaultActionLabel,
  resources,
  profileResources,
  targetAdapterID,
  tunEnabled,
  sniffEnabled,
  customInboundOptions,
  ruleActionOptions,
  actionValue,
  parseAction,
  actionDisplayLabel,
  actionControlID,
  destinationErrors,
  retainedActionValues,
  newID,
  onEnableSniff,
  onUpdateRules,
  onSelectRuleAction,
  onOpenGroupTask,
  renderActionDetails,
}: ProfileRulePipelineProps) {
  const [expandedIDs, setExpandedIDs] = useState<Set<string>>(() => new Set());
  const [collapsedIDs, setCollapsedIDs] = useState<Set<string>>(() => new Set());
  const [simQuery, setSimQuery] = useState("");
  const [quickInput, setQuickInput] = useState("");
  const [quickDestValue, setQuickDestValue] = useState<string>(() => actionValue(defaultAction));
  const [filterCat, setFilterCat] = useState<"all" | "direct" | "proxy" | "reject">("all");
  const [showPresets, setShowPresets] = useState(false);
  const [showBatch, setShowBatch] = useState(false);
  const [batchText, setBatchText] = useState("");
  const [dragIndex, setDragIndex] = useState<number | null>(null);
  const [dragOverIndex, setDragOverIndex] = useState<number | null>(null);

  const mergedResources = useMemo(() => {
    const byId = new Map<string, RuleResource>();
    for (const r of profileResources) byId.set(r.id, r);
    for (const r of resources) byId.set(r.id, r);
    return Array.from(byId.values());
  }, [profileResources, resources]);

  const parsedQuick = useMemo(() => parseQuickRuleInput(quickInput), [quickInput]);

  const matchedIndex = useMemo(() => {
    if (!simQuery.trim()) return -1;
    return rules.findIndex((r) => evaluateMatchExpression(r.match, simQuery, mergedResources));
  }, [rules, simQuery, mergedResources]);

  const defaultExpanded = rules.length <= 4;

  const isRuleExpanded = (rule: DraftRule) => {
    if (collapsedIDs.has(rule.id)) return false;
    if (expandedIDs.has(rule.id)) return true;
    return defaultExpanded || isRuleEmpty(rule);
  };

  const toggleExpand = (rule: DraftRule) => {
    const currently = isRuleExpanded(rule);
    if (currently) {
      setExpandedIDs((prev) => {
        const next = new Set(prev);
        next.delete(rule.id);
        return next;
      });
      setCollapsedIDs((prev) => new Set(prev).add(rule.id));
    } else {
      setCollapsedIDs((prev) => {
        const next = new Set(prev);
        next.delete(rule.id);
        return next;
      });
      setExpandedIDs((prev) => new Set(prev).add(rule.id));
    }
  };

  const addEmptyRule = (op: "domain-suffix" | "resource") => {
    const id = newID("rule");
    const nextRule: DraftRule = {
      id,
      match: { op, value: "" },
      action: null,
    };
    setCollapsedIDs((prev) => {
      const next = new Set(prev);
      next.delete(id);
      return next;
    });
    setExpandedIDs((prev) => new Set(prev).add(id));
    onUpdateRules([...rules, nextRule]);
  };

  const handleQuickAdd = () => {
    if (!parsedQuick) return;
    const action = quickDestValue ? parseAction(quickDestValue) : defaultAction;
    const nextRule: DraftRule = {
      id: newID("rule"),
      match: parsedQuick.match,
      action,
    };
    onUpdateRules([nextRule, ...rules]);
    setQuickInput("");
  };

  const handleApplyPreset = (packId: string) => {
    const pack = PRESET_PACKS.find((p) => p.id === packId);
    if (!pack) return;
    const toAdd: DraftRule[] = [];
    for (const item of pack.rules) {
      const exists = rules.some(
        (r) => r.match.op === item.match.op && r.match.value === item.match.value,
      );
      if (exists) continue;
      const action: ActionRef =
        item.preferKind === "direct"
          ? { kind: "direct" }
          : item.preferKind === "reject"
            ? { kind: "reject" }
            : defaultAction;
      toAdd.push({ id: newID("rule"), match: item.match, action });
    }
    if (toAdd.length) {
      onUpdateRules([...toAdd, ...rules]);
    }
  };

  const handleBatchApply = () => {
    const lines = batchText.split(/\r?\n/);
    const action = quickDestValue ? parseAction(quickDestValue) : defaultAction;
    const toAdd: DraftRule[] = [];
    for (const line of lines) {
      const parsed = parseQuickRuleInput(line);
      if (!parsed) continue;
      const dup =
        rules.some((r) => r.match.op === parsed.match.op && r.match.value === parsed.match.value) ||
        toAdd.some((r) => r.match.op === parsed.match.op && r.match.value === parsed.match.value);
      if (!dup) {
        toAdd.push({ id: newID("rule"), match: parsed.match, action });
      }
    }
    if (toAdd.length) {
      onUpdateRules([...toAdd, ...rules]);
      setBatchText("");
      setShowBatch(false);
    }
  };

  const moveRule = (from: number, to: number) => {
    if (from === to || from < 0 || to < 0 || from >= rules.length || to >= rules.length) return;
    const copy = [...rules];
    const [moved] = copy.splice(from, 1);
    copy.splice(to, 0, moved);
    onUpdateRules(copy);
  };

  const counts = useMemo(() => {
    let direct = 0;
    let proxy = 0;
    let reject = 0;
    for (const r of rules) {
      const c = destinationCategory(r.action);
      if (c === "direct") direct++;
      else if (c === "reject") reject++;
      else proxy++;
    }
    return { all: rules.length, direct, proxy, reject };
  }, [rules]);

  return (
    <div className="space-y-3">
      {/* Top Action Toolbar */}
      <div className="profile-rules-toolbar flex flex-wrap items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          {!!rules.length && (
            <p className="text-sm font-medium text-muted-foreground">
              共 {rules.length} 条规则
            </p>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <ActionButton
            className="whitespace-nowrap"
            leadingIcon={<Sparkles aria-hidden="true" className="size-4" />}
            onClick={() => setShowPresets((v) => !v)}
            variant={showPresets ? "secondary" : "outline"}
          >
            常用场景
          </ActionButton>
          <ActionButton
            className="whitespace-nowrap"
            leadingIcon={<ClipboardPaste aria-hidden="true" className="size-4" />}
            onClick={() => setShowBatch((v) => !v)}
            variant={showBatch ? "secondary" : "outline"}
          >
            批量粘贴
          </ActionButton>
          <ActionButton
            className="whitespace-nowrap"
            leadingIcon={<Plus aria-hidden="true" />}
            onClick={() => addEmptyRule("domain-suffix")}
            variant="outline"
          >
            添加规则
          </ActionButton>
          <ActionButton
            className="whitespace-nowrap"
            leadingIcon={<FileText aria-hidden="true" className="size-4" />}
            onClick={() => addEmptyRule("resource")}
            variant="outline"
          >
            按规则文件分流
          </ActionButton>
        </div>
      </div>

      {/* Smart Quick-Add Bar + Optional Presets / Batch Paste */}
      <div className="space-y-2.5">
        <div className="flex flex-wrap items-center gap-2">
          <div className="relative min-w-[240px] flex-1">
            <Input
              aria-label="快速添加规则"
              className="pr-20 font-mono text-xs placeholder:font-sans placeholder:text-sm"
              placeholder="快速添加：输入域名、*.后缀、IP/CIDR 或 DOMAIN-SUFFIX,... 回车添加"
              value={quickInput}
              onChange={(e) => setQuickInput(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  handleQuickAdd();
                }
              }}
            />
            <span className="pointer-events-none absolute right-2.5 top-1/2 -translate-y-1/2 rounded bg-muted px-1.5 py-0.5 text-[10px] font-medium whitespace-nowrap text-muted-foreground">
              {parsedQuick ? parsedQuick.label : "自动识别"}
            </span>
          </div>
          <div className="w-full sm:w-64 shrink-0">
            <ChoiceSelect
              aria-label="快速添加的流量去向"
              className="[&>span]:truncate [&>span]:whitespace-nowrap"
              value={quickDestValue}
              searchable
              options={ruleActionOptions}
              onValueChange={(v) => {
                if (v !== undefined) setQuickDestValue(v);
              }}
            />
          </div>
          <ActionButton
            className="whitespace-nowrap shrink-0"
            leadingIcon={<Plus aria-hidden="true" />}
            disabled={!parsedQuick}
            onClick={handleQuickAdd}
          >
            添加
          </ActionButton>
        </div>

        {showPresets && (
          <div className="flex flex-wrap items-center gap-1.5 border-t border-dashed pt-2.5">
            <span className="mr-1 text-xs whitespace-nowrap text-muted-foreground">点击添加：</span>
            {PRESET_PACKS.map((pack) => (
              <Button
                key={pack.id}
                type="button"
                variant="outline"
                size="sm"
                className="h-8 rounded-md px-3 text-xs whitespace-nowrap"
                onClick={() => handleApplyPreset(pack.id)}
              >
                {pack.label}
              </Button>
            ))}
          </div>
        )}

        {showBatch && (
          <div className="space-y-2 border-t border-dashed pt-2.5">
            <Textarea
              aria-label="批量粘贴分流规则"
              className="min-h-[84px] font-mono text-xs"
              placeholder={"每行一条，支持 Clash 语法或纯域名 / IP：\nDOMAIN-SUFFIX,cursor.sh\nDOMAIN,api.anthropic.com\n100.64.0.0/10\n*.ts.net"}
              value={batchText}
              onChange={(e) => setBatchText(e.target.value)}
            />
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-muted-foreground">
              <span>每行一条，自动去重并按上方所选流量去向添加</span>
              <ActionButton
                className="whitespace-nowrap"
                disabled={!batchText.trim()}
                onClick={handleBatchApply}
              >
                批量添加
              </ActionButton>
            </div>
          </div>
        )}
      </div>

      {/* Live Hit-Test Simulator + Destination Filter Pills */}
      {!!rules.length && (
        <div className="flex flex-col gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <div className="relative min-w-[220px] flex-1">
              <Search aria-hidden="true" className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground" />
              <Input
                aria-label="实时命中测试"
                className="pl-8 pr-8 font-mono text-xs placeholder:font-sans placeholder:text-sm"
                placeholder="实时命中测试：输入域名或 IP（如 api.openai.com、192.168.1.1）"
                value={simQuery}
                onChange={(e) => setSimQuery(e.target.value)}
              />
              {simQuery && (
                <button
                  type="button"
                  aria-label="清除命中测试"
                  className="absolute right-2 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                  onClick={() => setSimQuery("")}
                >
                  <X className="size-3.5" />
                </button>
              )}
            </div>
            <div className="flex flex-wrap items-center gap-1" role="group" aria-label="按去向筛选规则">
              {(
                [
                  ["all", `全部 (${counts.all})`],
                  ["direct", `直连 (${counts.direct})`],
                  ["proxy", `代理 (${counts.proxy})`],
                  ...(counts.reject > 0 ? [["reject", `拒绝 (${counts.reject})`]] : []),
                ] as Array<["all" | "direct" | "proxy" | "reject", string]>
              ).map(([key, label]) => (
                <Button
                  key={key}
                  type="button"
                  size="sm"
                  variant={filterCat === key ? "secondary" : "ghost"}
                  className="h-8 shrink-0 rounded-md px-3 text-xs whitespace-nowrap"
                  onClick={() => setFilterCat(key)}
                >
                  {label}
                </Button>
              ))}
            </div>
          </div>

          {simQuery.trim() && (
            <div
              role="status"
              className="flex flex-wrap items-center justify-between gap-2 rounded-lg border border-primary/40 bg-primary/5 px-3 py-1.5 text-xs"
            >
              {matchedIndex >= 0 ? (
                <>
                  <span>
                    测试 <code className="font-mono font-medium">{simQuery.trim()}</code> → 命中{" "}
                    <strong>第 {matchedIndex + 1} 条</strong>（
                    {summarizeMatch(rules[matchedIndex].match, mergedResources)}）
                  </span>
                  <strong className="text-primary">
                    →{" "}
                    {rules[matchedIndex].action
                      ? actionDisplayLabel(rules[matchedIndex].action!)
                      : "未选择去向"}
                  </strong>
                </>
              ) : (
                <>
                  <span>
                    测试 <code className="font-mono font-medium">{simQuery.trim()}</code>{" "}
                    → 未命中显式规则，回落至 <strong>默认流量</strong>
                  </span>
                  <strong className="text-primary">→ {defaultActionLabel}</strong>
                </>
              )}
            </div>
          )}
        </div>
      )}

      {/* Rule Pipeline List */}
      {!!rules.length && (
        <div className="@container/rules mb-4 overflow-hidden rounded-lg border bg-card">
          <div
            aria-hidden="true"
            className="hidden grid-cols-[20px_28px_minmax(0,1.4fr)_minmax(240px,1fr)_160px] gap-3 bg-muted/50 px-3 py-2 text-xs font-medium text-muted-foreground @min-[860px]/rules:grid"
          >
            <span />
            <span>#</span>
            <span>匹配条件</span>
            <span>流量去向</span>
            <span className="text-right">操作</span>
          </div>

          {rules.map((rule, index) => {
            const cat = destinationCategory(rule.action);
            if (filterCat !== "all") {
              if (filterCat === "direct" && cat !== "direct") return null;
              if (filterCat === "reject" && cat !== "reject") return null;
              if (filterCat === "proxy" && (cat === "direct" || cat === "reject")) return null;
            }

            const isMatched = simQuery.trim() !== "" && index === matchedIndex;
            const isDimmed = simQuery.trim() !== "" && index !== matchedIndex;
            const hasDestError = rule.action === null && destinationErrors.has(rule.id);
            const isExpanded = isRuleExpanded(rule);
            const opMeta =
              rule.match && typeof rule.match.op === "string" && rule.match.op in OP_LABELS
                ? OP_LABELS[rule.match.op]
                : { label: "自定义条件", tone: "other" as const };

            return (
              <div
                key={rule.id}
                draggable
                onDragStart={(e) => {
                  setDragIndex(index);
                  e.dataTransfer.effectAllowed = "move";
                }}
                onDragOver={(e) => {
                  e.preventDefault();
                  if (dragIndex !== null && dragIndex !== index) setDragOverIndex(index);
                }}
                onDragLeave={() => {
                  if (dragOverIndex === index) setDragOverIndex(null);
                }}
                onDrop={(e) => {
                  e.preventDefault();
                  if (dragIndex !== null && dragIndex !== index) {
                    moveRule(dragIndex, index);
                  }
                  setDragIndex(null);
                  setDragOverIndex(null);
                }}
                onDragEnd={() => {
                  setDragIndex(null);
                  setDragOverIndex(null);
                }}
                className={[
                  "rule-card border-t first:border-t-0 transition-opacity",
                  isMatched ? "bg-success/[0.07] shadow-[inset_3px_0_0_var(--success)]" : "",
                  isDimmed ? "opacity-45" : "",
                  dragOverIndex === index ? "border-t-2 border-t-primary" : "",
                ]
                  .filter(Boolean)
                  .join(" ")}
              >
                {/* Compact Pipeline Summary Row */}
                <div className="grid gap-3 px-3 py-2.5 @min-[860px]/rules:grid-cols-[20px_28px_minmax(0,1.4fr)_minmax(240px,1fr)_160px] @min-[860px]/rules:items-center">
                  <span
                    aria-hidden="true"
                    title="拖拽调整优先级"
                    className="hidden cursor-grab items-center justify-center text-muted-foreground/60 hover:text-foreground @min-[860px]/rules:flex"
                  >
                    <GripVertical className="size-4" />
                  </span>

                  <span
                    aria-hidden="true"
                    className="hidden font-mono text-xs tabular-nums text-muted-foreground @min-[860px]/rules:block"
                  >
                    {String(index + 1).padStart(2, "0")}
                  </span>

                  {/* Match summary button */}
                  <button
                    type="button"
                    onClick={() => toggleExpand(rule)}
                    aria-expanded={isExpanded}
                    className="flex min-w-0 items-center gap-2 rounded-md py-1 text-left hover:bg-muted/40 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <span
                      aria-hidden="true"
                      className="flex size-5 shrink-0 items-center justify-center rounded-full bg-muted text-[11px] font-medium @min-[860px]/rules:hidden"
                    >
                      {index + 1}
                    </span>
                    <Badge
                      variant="outline"
                      className={`shrink-0 px-1.5 py-0 text-[11px] font-medium whitespace-nowrap ${TONE_CLASSES[opMeta.tone]}`}
                    >
                      {opMeta.label}
                    </Badge>
                    <span
                      className={
                        rule.match?.op === "resource"
                          ? "truncate text-sm font-medium text-foreground"
                          : "truncate font-mono text-xs text-foreground"
                      }
                    >
                      {summarizeMatch(rule.match, mergedResources)}
                    </span>
                    {rule.match?.op === "resource" && (() => {
                      const res = mergedResources.find((r) => r.id === rule.match.value);
                      if (!res) return null;
                      const formats = (res.formats || []).map((f) => f.format).filter(Boolean);
                      return formats.map((fmt) => (
                        <Badge
                          key={fmt}
                          variant="secondary"
                          className="h-5 shrink-0 px-1.5 py-0 font-mono text-[10px] uppercase text-muted-foreground"
                        >
                          {fmt}
                        </Badge>
                      ));
                    })()}
                    {isMatched && (
                      <Badge variant="success" className="shrink-0 px-1.5 py-0 text-[10px] whitespace-nowrap">
                        命中
                      </Badge>
                    )}
                  </button>

                  {/* Inline Destination Selector */}
                  <div className="min-w-0">
                    <label
                      className="rule-action grid min-w-0 gap-1.5 text-sm font-medium"
                      id={actionControlID({ kind: "rule", id: rule.id })}
                    >
                      <span className="@min-[860px]/rules:sr-only">流量去向</span>
                      <ChoiceSelect
                        aria-label={`规则 ${index + 1} 的流量去向`}
                        className="[&>span]:truncate [&>span]:whitespace-nowrap"
                        aria-invalid={hasDestError}
                        placeholder="选择去向"
                        aria-describedby={
                          hasDestError
                            ? `${actionControlID({ kind: "rule", id: rule.id })}-required`
                            : rule.action !== null &&
                                retainedActionValues.has(actionValue(rule.action))
                              ? `${actionControlID({ kind: "rule", id: rule.id })}-references`
                              : undefined
                        }
                        value={rule.action === null ? undefined : actionValue(rule.action)}
                        selectedLabel={
                          rule.action === null ? undefined : actionDisplayLabel(rule.action)
                        }
                        searchable
                        options={ruleActionOptions}
                        onValueChange={(value) => {
                          if (value === undefined) return;
                          onSelectRuleAction(index, parseAction(value));
                        }}
                      />
                      {rule.action?.kind === "hijack-dns" && targetAdapterID !== "sing-box" && (
                        <span className="text-xs text-destructive" role="status">
                          此动作仅支持 sing-box；当前目标不能接管 DNS 请求
                        </span>
                      )}
                    </label>
                    {hasDestError && (
                      <span
                        className="profile-field-error text-xs text-destructive"
                        id={`${actionControlID({ kind: "rule", id: rule.id })}-required`}
                      >
                        请选择此规则的流量去向
                      </span>
                    )}
                    {renderActionDetails(rule, index)}
                  </div>

                  {/* Row Actions */}
                  <div className="step-top flex items-center justify-end gap-1">
                    <strong className="sr-only">规则 {index + 1} 匹配条件</strong>
                    <ActionButton
                      className="h-9 w-9 min-h-9 min-w-9 p-0"
                      aria-label={`上移规则 ${index + 1}`}
                      leadingIcon={<ArrowUp aria-hidden="true" />}
                      disabled={index === 0}
                      onClick={() => moveRule(index, index - 1)}
                      variant="ghost"
                      size="sm"
                    />
                    <ActionButton
                      className="h-9 w-9 min-h-9 min-w-9 p-0"
                      aria-label={`下移规则 ${index + 1}`}
                      leadingIcon={<ArrowDown aria-hidden="true" />}
                      disabled={index === rules.length - 1}
                      onClick={() => moveRule(index, index + 1)}
                      variant="ghost"
                      size="sm"
                    />
                    <ActionButton
                      className="h-9 w-9 min-h-9 min-w-9 p-0"
                      aria-label={isExpanded ? `收起规则 ${index + 1}` : `编辑规则 ${index + 1}`}
                      leadingIcon={<Pencil aria-hidden="true" className="size-3.5" />}
                      onClick={() => toggleExpand(rule)}
                      variant={isExpanded ? "secondary" : "ghost"}
                      size="sm"
                    />
                    <ActionButton
                      className="h-9 w-9 min-h-9 min-w-9 p-0"
                      aria-label={`删除规则 ${index + 1}`}
                      leadingIcon={<Trash2 aria-hidden="true" />}
                      onClick={() => {
                        onUpdateRules(rules.filter((_, i) => i !== index));
                        setExpandedIDs((prev) => {
                          const next = new Set(prev);
                          next.delete(rule.id);
                          return next;
                        });
                      }}
                      variant="ghost"
                      size="sm"
                    />
                  </div>
                </div>

                {/* Expanded Inline Editor Drawer (with MatchEditor + AND/OR/NOT + Candidate Group button) */}
                {isExpanded && (
                  <div className="border-t border-dashed bg-muted/20 px-4 py-3 space-y-3 @min-[860px]/rules:pl-14">
                    <div className="min-w-0 [&_[role=combobox]>span]:truncate [&_[role=combobox]>span]:whitespace-nowrap [&>.match-editor]:space-y-2 [&>.match-editor>.match-add]:mt-0 @min-[800px]/rules:[&>.match-editor>.match-scalar-line]:grid @min-[800px]/rules:[&>.match-editor>.match-scalar-line]:grid-cols-[minmax(188px,0.35fr)_104px_minmax(0,1fr)_36px]">
                      <MatchEditor
                        value={rule.match}
                        targetAdapterID={targetAdapterID}
                        tunEnabled={tunEnabled}
                        customInboundOptions={customInboundOptions}
                        onEnableSniff={sniffEnabled ? undefined : onEnableSniff}
                        resources={resources}
                        onChange={(match, selectedResource) => {
                          setExpandedIDs((prev) =>
                            prev.has(rule.id) ? prev : new Set(prev).add(rule.id),
                          );
                          onUpdateRules(
                            rules.map((r, i) => (i === index ? { ...r, match } : r)),
                            selectedResource ? [selectedResource] : undefined,
                          );
                        }}
                      />
                    </div>
                    <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-2">
                      <ActionButton
                        className="profile-candidate-action flex max-w-full flex-wrap items-center gap-2 whitespace-nowrap"
                        aria-label={`规则 ${index + 1}：使用多个候选连接…`}
                        onClick={() => onOpenGroupTask(rule, index)}
                        variant="outline"
                        size="sm"
                      >
                        使用多个候选连接…
                      </ActionButton>
                      {!isRuleEmpty(rule) && (
                        <ActionButton
                          className="whitespace-nowrap"
                          leadingIcon={<ChevronUp aria-hidden="true" className="size-4" />}
                          variant="outline"
                          size="sm"
                          onClick={() => toggleExpand(rule)}
                        >
                          收起
                        </ActionButton>
                      )}
                    </div>
                  </div>
                )}
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
