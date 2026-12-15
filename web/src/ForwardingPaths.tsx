import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { useConfirm } from "@/ui-patterns/confirmations";
import { Notice } from "@/ui-patterns/notice";
import {
  QuickFilters,
  ResourceToolbar,
  SearchField,
} from "@/ui-patterns/resource-toolbar";
import { TaskDialog, TaskPage } from "@/ui-patterns/task-overlays";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowDown,
  ArrowRight,
  ArrowUp,
  ChevronDown,
  Code2,
  Pencil,
  Plus,
  Rocket,
  Save,
  SlidersHorizontal,
  Trash2,
  Users,
} from "lucide-react";
import { useEffect, useMemo, useRef, useState } from "react";
import { toast } from "sonner";
import { DataTable, TableRowActions } from "./DataTable";
import {
  buildNodeDialogProgram,
  createTemplateNodeConnector,
  nodeFromConnector,
  nodeProtocolLabel,
} from "./CoreOutboundsSection";
import { RouteApplyDialog } from "./RouteApplyDialog";
import { ServerConnectorConnectionDialog } from "./ServerConnectorConnectionDialog";
import { ServerEndpointSelect } from "./ServerEndpointSelect";
import { list, post, request } from "./api";
import {
  CodePreview,
  EmptyState,
  ErrorNotice,
  PageHeader,
  QueryState,
  Section,
  StatusBadge,
} from "./components";
import { loadInfrastructure } from "./infrastructure-data";
import { endpointIntent } from "./infrastructure-model";
import {
  DEFAULT_ENDPOINT_INGRESS_ID,
  defaultEndpointDialHost,
  endpointHasDefaultIngress,
  endpointSupportsEdgeTLS,
  endpointSupportsTransportHost,
  formatEffectiveIngressLabel,
  listEffectiveEndpointIngresses,
  resolveDefaultIngressIdForSelection,
  sanitizeEndpointIngresses,
} from "./endpoint-ingresses";
import { dateLabel, newID } from "./model";
import { useUnsavedChanges } from "./navigation";
import { operationalInteger } from "./OperationalIntegerInput";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { useWorkspaceViewEntry } from "./useWorkspaceViewEntry";
import { WORKSPACE_NAVIGATION_EVENT } from "./workspace-history";
import type {
  CoreInstance,
  EndpointIngress,
  ForwardingPathRecord,
  HostRecord,
  Infrastructure,
  InstanceDeploymentSummary,
  ManagedEndpoint,
  NodeRecord,
  Rule,
  ServerProgram,
  State,
} from "./types";

interface DraftHop {
  kind: "managed" | "connector";
  endpointId?: string;
  ingressId?: string;
  connectorId?: string;
}

interface DraftExitRule {
  id: string;
  op: "domain-suffix" | "domain" | "ip-cidr" | "geosite" | "geoip";
  value: string;
  actionValue: string; // "direct" | "reject" | "forward:<outboundId>"
}

interface PreservedExitRule {
  afterSimpleCount: number;
  rule: Rule;
}

const PRESERVED_ACTION_VALUE = "__preserved__";

interface PathDraft {
  id: string;
  revisionToken?: string;
  isNew: boolean;
  name: string;
  enabled: boolean;
  exposure: "public" | "internal";
  hops: DraftHop[];
  exitActionValue: string; // "direct" | "reject" | "forward:<outboundId>" | "__preserved__"
  preservedDefaultAction?: Rule["action"];
  exitRules: DraftExitRule[];
  preservedExitRules: PreservedExitRule[];
  source?: ForwardingPathRecord;
}

function draftComparableSnapshot(d: PathDraft): string {
  return JSON.stringify({
    name: d.name,
    enabled: d.enabled,
    exposure: d.exposure,
    hops: d.hops,
    exitActionValue: d.exitActionValue,
    exitRules: d.exitRules,
  });
}

function emptyPathDraft(): PathDraft {
  return {
    id: newID("path"),
    isNew: true,
    name: "",
    enabled: true,
    exposure: "public",
    hops: [{ kind: "managed", endpointId: "", ingressId: "" }],
    exitActionValue: "direct",
    exitRules: [],
    preservedExitRules: [],
  };
}

function isSimpleDraftAction(action?: Rule["action"]): boolean {
  if (!action?.kind || action.kind === "direct" || action.kind === "reject") {
    return true;
  }
  return action.kind === "forward" && Boolean(action.ref);
}

function isSimpleDraftRule(r: Rule): boolean {
  return Boolean(
    r.match &&
      ["domain-suffix", "domain", "ip-cidr", "geosite", "geoip"].includes(
        r.match.op,
      ) &&
      typeof r.match.value === "string" &&
      (!r.match.children || r.match.children.length === 0) &&
      isSimpleDraftAction(r.action),
  );
}

function actionToValue(action?: { kind?: string; ref?: string }): string {
  if (!action?.kind || action.kind === "direct") return "direct";
  if (action.kind === "reject") return "reject";
  if (action.kind === "forward" && action.ref) return `forward:${action.ref}`;
  return PRESERVED_ACTION_VALUE;
}

function valueToAction(
  value: string,
  preserved?: Rule["action"],
): Rule["action"] {
  if (value === PRESERVED_ACTION_VALUE && preserved) {
    return preserved;
  }
  if (value === "reject") return { kind: "reject" };
  if (value.startsWith("forward:")) {
    const ref = value.slice("forward:".length);
    if (ref) return { kind: "forward", ref };
  }
  return { kind: "direct" };
}

function draftFromRecord(record: ForwardingPathRecord): PathDraft {
  const lastHop = record.hops[record.hops.length - 1];
  const exitRules: DraftExitRule[] = [];
  const preservedExitRules: PreservedExitRule[] = [];
  for (const r of lastHop?.rules || []) {
    if (isSimpleDraftRule(r)) {
      exitRules.push({
        id: r.id || newID("rule"),
        op: r.match.op as DraftExitRule["op"],
        value: r.match.value || "",
        actionValue: actionToValue(r.action),
      });
    } else {
      preservedExitRules.push({
        afterSimpleCount: exitRules.length,
        rule: structuredClone(r),
      });
    }
  }
  const hasPreservedDefault = Boolean(
    lastHop?.defaultAction && !isSimpleDraftAction(lastHop.defaultAction),
  );
  return {
    id: record.id,
    revisionToken: record.revisionToken,
    isNew: false,
    name: record.name,
    enabled: record.enabled,
    exposure: record.exposure || "public",
    hops: record.hops.map((h) => ({
      kind: h.kind,
      endpointId: h.endpointId,
      ingressId: h.ingressId,
      connectorId: h.connectorId,
    })),
    exitActionValue: hasPreservedDefault
      ? PRESERVED_ACTION_VALUE
      : actionToValue(lastHop?.defaultAction),
    preservedDefaultAction: hasPreservedDefault
      ? structuredClone(lastHop?.defaultAction)
      : undefined,
    exitRules,
    preservedExitRules,
    source: record,
  };
}

function pathStatusBadge(record: ForwardingPathRecord) {
  if (!record.enabled) {
    return (
      <StatusBadge tone={record.pendingChanges ? "warning" : "neutral"}>
        {record.pendingChanges ? "已停用（待应用移除）" : "已停用"}
      </StatusBadge>
    );
  }
  if (record.diagnostics.length > 0) {
    return <StatusBadge tone="danger">配置异常</StatusBadge>;
  }
  if (record.status === "effective" && !record.pendingChanges) {
    return <StatusBadge tone="success">运行中</StatusBadge>;
  }
  if (record.status === "effective" && record.pendingChanges) {
    return <StatusBadge tone="warning">运行中（有未下发变更）</StatusBadge>;
  }
  if (record.status === "queued") {
    return <StatusBadge tone="info">同步中</StatusBadge>;
  }
  return <StatusBadge tone="warning">待应用</StatusBadge>;
}

function HopChainSummary({
  record,
  nodes,
}: {
  record: ForwardingPathRecord;
  nodes: NodeRecord[];
}) {
  if (!record.hops.length) {
    return <span className="text-sm text-muted-foreground">未配置端点</span>;
  }
  const exitHop = record.hops[record.hops.length - 1];
  let exitLabel = "直连出站";
  if (exitHop.defaultAction?.kind === "reject") {
    exitLabel = "拒绝其余流量";
  } else if (exitHop.defaultAction?.kind === "forward" && exitHop.defaultAction.ref) {
    const found = nodes.find((n) => n.id === exitHop.defaultAction?.ref);
    exitLabel = found?.name || exitHop.defaultAction.ref;
  } else if (exitHop.defaultAction?.kind && exitHop.defaultAction.kind !== "direct") {
    exitLabel = exitHop.defaultAction.ref
      ? `${exitHop.defaultAction.kind}: ${exitHop.defaultAction.ref}`
      : exitHop.defaultAction.kind;
  }
  return (
    <div className="flex flex-wrap items-center gap-1.5 text-sm">
      {record.hops.map((hop, idx) => (
        <span
          key={`${hop.endpointId || hop.connectorId || idx}-${idx}`}
          className="inline-flex items-center gap-1.5"
        >
          {idx > 0 && (
            <ArrowRight
              className="size-3.5 text-muted-foreground"
              aria-hidden="true"
            />
          )}
          <span className="inline-flex items-center gap-1.5 rounded-md border bg-muted/40 px-2 py-0.5 text-xs">
            <span className="font-medium">
              {hop.serverName || (hop.kind === "connector" ? "外部上游" : "未知服务器")}
            </span>
            {hop.endpointName && (
              <span className="text-muted-foreground">/ {hop.endpointName}</span>
            )}
            {hop.ingressId &&
              hop.ingressId !== DEFAULT_ENDPOINT_INGRESS_ID &&
              hop.ingressName && (
                <span className="text-muted-foreground">({hop.ingressName})</span>
              )}
            {hop.protocol && (
              <span className="font-mono text-[11px] text-muted-foreground uppercase">
                {hop.protocol}
              </span>
            )}
          </span>
        </span>
      ))}
      <ArrowRight
        className="size-3.5 text-muted-foreground"
        aria-hidden="true"
      />
      <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
        <span className={exitHop.defaultAction?.kind === "forward" ? "font-medium text-foreground" : undefined}>
          {exitLabel}
        </span>
        {exitHop.ruleCount > 0 && (
          <Badge variant="outline" className="text-[10px]">
            {exitHop.ruleCount} 条规则
          </Badge>
        )}
      </span>
    </div>
  );
}

function EndpointQuickAdjustDialog({
  endpoint,
  host,
  open,
  onClose,
  onSaved,
}: {
  endpoint: ManagedEndpoint | null;
  host?: HostRecord;
  open: boolean;
  onClose: () => void;
  onSaved: () => void;
}) {
  const [revealed, setRevealed] = useState<ManagedEndpoint | null>(null);
  const [revealState, setRevealState] = useState<"loading" | "ready" | "error">("loading");
  const [revealError, setRevealError] = useState<Error | null>(null);
  const [revealRetry, setRevealRetry] = useState(0);
  const [name, setName] = useState(endpoint?.name || "");
  const [port, setPort] = useState(endpoint ? String(endpoint.connection.port) : "");
  const [sni, setSni] = useState(endpoint?.connection.tls?.serverName || "");
  const [ingresses, setIngresses] = useState<EndpointIngress[]>(
    endpoint?.ingresses ? structuredClone(endpoint.ingresses) : [],
  );
  const [ingressPortInputs, setIngressPortInputs] = useState<Record<string, string>>({});
  const [disableDefaultIngress, setDisableDefaultIngress] = useState(
    Boolean(endpoint?.disableDefaultIngress),
  );
  const [error, setError] = useState<Error | null>(null);
  const [saving, setSaving] = useState(false);
  const [dirty, setDirty] = useState(false);
  const { confirm: confirmQuickDiscard, confirming: quickConfirming } = useDiscardConfirmation(
    `quick-adjust:${endpoint?.id || "none"}`,
  );
  useUnsavedChanges(open && !!endpoint && (dirty || saving));

  const requestClose = () => {
    if (saving || quickConfirming) return;
    if (dirty) {
      confirmQuickDiscard(
        {
          title: "放弃端点调整？",
          description: "尚未保存的端口与接入入口修改将被丢弃。",
          confirmLabel: "放弃修改",
          cancelLabel: "继续编辑",
        },
        () => {
          setDirty(false);
          onClose();
        },
      );
      return;
    }
    onClose();
  };

  useEffect(() => {
    if (!open || !endpoint) return;
    let active = true;
    setRevealed(null);
    setRevealState("loading");
    setRevealError(null);
    setDirty(false);
    setName(endpoint.name);
    setPort(String(endpoint.connection.port));
    setSni(endpoint.connection.tls?.serverName || "");
    setIngresses(endpoint.ingresses ? structuredClone(endpoint.ingresses) : []);
    setIngressPortInputs(
      Object.fromEntries(
        (endpoint.ingresses || []).map((item) => [
          item.id,
          item.port ? String(item.port) : "",
        ]),
      ),
    );
    setDisableDefaultIngress(Boolean(endpoint.disableDefaultIngress));
    setError(null);
    void request<ManagedEndpoint>(
      `/managed-endpoints/${encodeURIComponent(endpoint.id)}/reveal`,
    )
      .then((full) => {
        if (!active) return;
        setRevealed(full);
        setName(full.name);
        setPort(String(full.connection.port));
        setSni(full.connection.tls?.serverName || "");
        setIngresses(full.ingresses ? structuredClone(full.ingresses) : []);
        setIngressPortInputs(
          Object.fromEntries(
            (full.ingresses || []).map((item) => [
              item.id,
              item.port ? String(item.port) : "",
            ]),
          ),
        );
        setDisableDefaultIngress(Boolean(full.disableDefaultIngress));
        setDirty(false);
        setRevealState("ready");
      })
      .catch((err: unknown) => {
        if (!active) return;
        setRevealError(err instanceof Error ? err : new Error("读取端点完整配置失败"));
        setRevealState("error");
      });
    return () => {
      active = false;
    };
  }, [open, endpoint?.id, revealRetry]);

  const base = revealed || endpoint;
  const allowEdge = endpointSupportsEdgeTLS(
    base?.connection.protocol,
    Boolean(base?.connection.tls?.reality || base?.realityServer),
    Boolean(base?.shadowTls),
  );
  const allowHostHeader = endpointSupportsTransportHost(
    base?.connection.transport?.type,
    base?.connection.transport?.tcpHttpHeader,
  );
  const parsedPortNum = operationalInteger(port.trim(), 1, 65535);
  const defaultDialHost = defaultEndpointDialHost(
    base?.connection.host,
    host?.address,
  );
  const hasBuiltinDefault = base
    ? endpointHasDefaultIngress(
        {
          disableDefaultIngress,
          connection: {
            ...base.connection,
            port: parsedPortNum ?? base.connection.port,
          },
        },
        host?.address,
      )
    : true;

  const handleSave = async () => {
    if (!revealed || saving) return;
    setError(null);
    if (!name.trim()) {
      setError(new Error("请输入端点名称。"));
      return;
    }
    if (parsedPortNum === undefined) {
      setError(new Error("端口必须在 1 到 65535 之间。"));
      return;
    }
    const validatedIngresses: EndpointIngress[] = [];
    for (let i = 0; i < ingresses.length; i++) {
      const item = ingresses[i];
      const rawPort = (
        ingressPortInputs[item.id] ?? (item.port ? String(item.port) : "")
      ).trim();
      if (!rawPort) {
        validatedIngresses.push({ ...item, port: undefined });
        continue;
      }
      const parsedIngressPort = operationalInteger(rawPort, 1, 65535);
      if (parsedIngressPort === undefined) {
        setError(
          new Error(`自定义入口 #${i + 1} 的连接端口必须是 1 到 65535 的整数。`),
        );
        return;
      }
      validatedIngresses.push({ ...item, port: parsedIngressPort });
    }
    const cleanedIngresses = sanitizeEndpointIngresses(
      validatedIngresses,
      allowEdge,
      allowHostHeader,
    );
    const nextDisableDefault =
      disableDefaultIngress && Boolean(cleanedIngresses && cleanedIngresses.length > 0);
    setSaving(true);
    try {
      const updated = endpointIntent({
        ...revealed,
        name: name.trim(),
        ingresses: cleanedIngresses,
        disableDefaultIngress: nextDisableDefault ? true : undefined,
        connection: {
          ...revealed.connection,
          port: parsedPortNum,
          tls: revealed.connection.tls
            ? {
                ...revealed.connection.tls,
                serverName: sni.trim() || undefined,
              }
            : sni.trim()
              ? { enabled: true, serverName: sni.trim() }
              : undefined,
        },
      });
      await request(`/managed-endpoints/${encodeURIComponent(revealed.id)}`, {
        method: "PUT",
        body: JSON.stringify(updated),
      });
      toast.success("端点与接入入口配置已更新，确认应用后将同步下发至共享核心。");
      setDirty(false);
      onSaved();
      onClose();
    } catch (err) {
      setError(err as Error);
    } finally {
      setSaving(false);
    }
  };

  return (
    <TaskDialog
      open={open && !!endpoint}
      pending={saving || quickConfirming}
      onOpenChange={(next) => {
        if (!next) requestClose();
      }}
      size="lg"
      title={endpoint ? `调整端点：${endpoint.name}` : "调整端点"}
      description="调整此端点的监听端口或对外/中转接入入口（如 CDN 域名、边缘 TLS 或多 IP 入口）；完整协议与证书参数可在「服务器」页中管理。"
      footer={
        <>
          <ActionButton variant="outline" onClick={requestClose} disabled={saving || quickConfirming}>
            取消
          </ActionButton>
          <ActionButton
            pending={saving}
            disabled={revealState !== "ready" || saving || quickConfirming}
            onClick={() => void handleSave()}
          >
            保存端点配置
          </ActionButton>
        </>
      }
    >
      <div className="space-y-4">
        {revealState === "loading" && (
          <Notice tone="info" title="正在读取端点完整配置，加载完成后可保存。" />
        )}
        {revealState === "error" && (
          <Notice
            tone="error"
            title={revealError?.message || "读取端点完整配置失败"}
            action={
              <ActionButton
                variant="outline"
                size="sm"
                onClick={() => setRevealRetry((n) => n + 1)}
              >
                重试加载
              </ActionButton>
            }
          />
        )}
        <ErrorNotice error={error} />
        <fieldset
          disabled={revealState !== "ready" || saving || quickConfirming}
          onChangeCapture={() => setDirty(true)}
          className="min-w-0 space-y-4"
        >
        <div className="space-y-1.5">
          <label className="text-sm font-medium" htmlFor="quick-ep-name">
            端点名称
          </label>
          <Input
            id="quick-ep-name"
            value={name}
            onChange={(e) => setName(e.target.value)}
            placeholder="例如 US 1 Reality"
          />
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <div className="space-y-1.5">
            <label className="text-sm font-medium" htmlFor="quick-ep-port">
              监听端口
            </label>
            <Input
              id="quick-ep-port"
              inputMode="numeric"
              value={port}
              onChange={(e) => setPort(e.target.value)}
            />
          </div>
          <div className="space-y-1.5">
            <label className="text-sm font-medium" htmlFor="quick-ep-sni">
              TLS / Reality Server Name（可选）
            </label>
            <Input
              id="quick-ep-sni"
              value={sni}
              onChange={(e) => setSni(e.target.value)}
              placeholder="例如 example.com"
            />
          </div>
        </div>

        <div className="space-y-3 rounded-lg border bg-muted/20 p-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <p className="text-sm font-medium">接入入口（Ingress）</p>
              <p className="text-xs text-muted-foreground">
                {hasBuiltinDefault
                  ? `默认直连入口：${defaultDialHost || "跟随服务器地址"}:${parsedPortNum ?? (base?.connection.port || "")}`
                  : disableDefaultIngress
                    ? "已禁用默认直连入口，仅允许通过自定义入口接入"
                    : "回环监听已自动隐藏公网直连入口，请添加自定义接入入口"}
              </p>
            </div>
            <ActionButton
              size="sm"
              variant="outline"
              leadingIcon={<Plus className="size-3.5" aria-hidden="true" />}
              onClick={() => {
                setDirty(true);
                setIngresses((prev) => [
                  ...prev,
                  { id: newID("ing"), tlsMode: "inherit" },
                ]);
              }}
            >
              添加接入入口
            </ActionButton>
          </div>
          {ingresses.map((ing, idx) => {
            const isEdge = allowEdge && ing.tlsMode === "edge";
            const canSni =
              isEdge ||
              Boolean(base?.connection.tls?.enabled) ||
              Boolean(base?.shadowTls);
            return (
              <div key={ing.id} className="space-y-2.5 rounded-md border bg-card p-3">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs font-medium">自定义入口 #{idx + 1}</span>
                  <ActionButton
                    variant="ghost"
                    size="sm"
                    onClick={() => {
                      setDirty(true);
                      setIngresses((prev) => {
                        const next = prev.filter((_, i) => i !== idx);
                        if (next.length === 0) setDisableDefaultIngress(false);
                        return next;
                      });
                    }}
                  >
                    移除
                  </ActionButton>
                </div>
                <div className="grid gap-2.5 sm:grid-cols-2">
                  <div className="space-y-1">
                    <label className="text-xs font-medium">入口名称</label>
                    <Input
                      aria-label={`自定义入口 ${idx + 1} 名称`}
                      value={ing.name || ""}
                      onChange={(e) =>
                        setIngresses((prev) =>
                          prev.map((item, i) =>
                            i === idx ? { ...item, name: e.target.value } : item,
                          ),
                        )
                      }
                      placeholder="例如 Cloudflare CDN"
                    />
                  </div>
                  <div className="space-y-1">
                    <label className="text-xs font-medium">连接地址（域名或 IP）</label>
                    <Input
                      aria-label={`自定义入口 ${idx + 1} 连接地址`}
                      value={ing.host || ""}
                      onChange={(e) =>
                        setIngresses((prev) =>
                          prev.map((item, i) =>
                            i === idx ? { ...item, host: e.target.value } : item,
                          ),
                        )
                      }
                      placeholder={defaultDialHost ? `留空跟随 ${defaultDialHost}` : "留空跟随服务器"}
                    />
                  </div>
                  <div className="space-y-1">
                    <label className="text-xs font-medium">连接端口</label>
                    <Input
                      aria-label={`自定义入口 ${idx + 1} 连接端口`}
                      inputMode="numeric"
                      value={ingressPortInputs[ing.id] ?? (ing.port ? String(ing.port) : "")}
                      onChange={(e) => {
                        const raw = e.target.value;
                        setIngressPortInputs((prev) => ({
                          ...prev,
                          [ing.id]: raw,
                        }));
                        const parsed = operationalInteger(raw.trim(), 1, 65535);
                        setIngresses((prev) =>
                          prev.map((item, i) =>
                            i === idx
                              ? { ...item, port: parsed }
                              : item,
                          ),
                        );
                      }}
                      placeholder={`留空跟随 ${port || "监听端口"}`}
                    />
                  </div>
                  {allowEdge && (
                    <div className="space-y-1">
                      <label className="text-xs font-medium">外层 TLS 模式</label>
                      <ChoiceSelect
                        aria-label={`自定义入口 ${idx + 1} 外层 TLS 模式`}
                        searchable={false}
                        value={ing.tlsMode || "inherit"}
                        onValueChange={(v) => {
                          setDirty(true);
                          setIngresses((prev) =>
                            prev.map((item, i) =>
                              i === idx
                                ? { ...item, tlsMode: (v || "inherit") as "inherit" | "edge" }
                                : item,
                            ),
                          );
                        }}
                        options={[
                          { value: "inherit", label: "跟随监听端点 TLS" },
                          { value: "edge", label: "边缘反代 / CDN 终结 TLS" },
                        ]}
                      />
                    </div>
                  )}
                  {canSni && (
                    <div className="space-y-1">
                      <label className="text-xs font-medium">客户端 SNI 覆写（可选）</label>
                      <Input
                        aria-label={`自定义入口 ${idx + 1} SNI`}
                        value={ing.serverName || ""}
                        onChange={(e) =>
                          setIngresses((prev) =>
                            prev.map((item, i) =>
                              i === idx ? { ...item, serverName: e.target.value } : item,
                            ),
                          )
                        }
                        placeholder="留空默认跟随连接域名"
                      />
                    </div>
                  )}
                  {allowHostHeader && (
                    <div className="space-y-1">
                      <label className="text-xs font-medium">传输层 Host 头覆写（可选）</label>
                      <Input
                        aria-label={`自定义入口 ${idx + 1} Host 头`}
                        value={ing.transportHost || ""}
                        onChange={(e) =>
                          setIngresses((prev) =>
                            prev.map((item, i) =>
                              i === idx ? { ...item, transportHost: e.target.value } : item,
                            ),
                          )
                        }
                        placeholder="留空保持默认"
                      />
                    </div>
                  )}
                </div>
              </div>
            );
          })}
          {ingresses.length > 0 && (
            <div className="flex items-center gap-2 pt-1">
              <Checkbox
                id="quick-ep-disable-default"
                checked={disableDefaultIngress}
                onCheckedChange={(checked) => {
                  setDirty(true);
                  setDisableDefaultIngress(checked === true);
                }}
              />
              <label htmlFor="quick-ep-disable-default" className="text-xs">
                禁用默认直连入口（仅允许通过自定义接入入口连接）
              </label>
            </div>
          )}
        </div>
        </fieldset>

        {endpoint && (
          <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
            <span>协议：<code>{endpoint.connection.protocol}</code></span>
            <span>认证方式：<code>{endpoint.authentication || "legacy"}</code></span>
            <a className="underline underline-offset-2" href="#servers">
              前往服务器页调整完整参数
            </a>
          </div>
        )}
      </div>
    </TaskDialog>
  );
}

function PathPrincipalsDialog({
  pathRecord,
  initialAccountId,
  open,
  onClose,
  onChanged,
  onApplyNow,
}: {
  pathRecord: ForwardingPathRecord | null;
  initialAccountId?: string;
  open: boolean;
  onClose: () => void;
  onChanged: () => void;
  onApplyNow: (instanceIds: string[]) => void;
}) {
  const [accountId, setAccountId] = useState(initialAccountId || "");
  const [error, setError] = useState<Error | null>(null);
  const [busy, setBusy] = useState(false);

  useEffect(() => {
    setError(null);
    if (open) {
      setAccountId(initialAccountId || "");
    }
  }, [open, initialAccountId]);

  const stateQuery = useQuery({
    queryKey: ["admin-state-users"],
    queryFn: () => request<State>("/state"),
    enabled: open,
  });

  const users = stateQuery.data?.users || [];
  const userChoices = users.map((u) => ({
    value: u.id,
    label: u.name ? `${u.name} (${u.id})` : u.id,
  }));

  const provision = async () => {
    if (!pathRecord || !accountId) {
      setError(new Error("请选择要分配入口的账号。"));
      return;
    }
    setError(null);
    setBusy(true);
    try {
      await post(`/forwarding-paths/${encodeURIComponent(pathRecord.id)}/principals`, {
        accountId,
        credentialVersion: newID("cred"),
      });
      toast.success("已为账号生成此线路的独立入口凭证；点击「应用配置」即可生效。");
      setAccountId("");
      onChanged();
    } catch (err) {
      setError(err as Error);
    } finally {
      setBusy(false);
    }
  };

  const entryPrincipals = pathRecord?.hops[0]?.principals || [];

  return (
    <TaskDialog
      open={open && !!pathRecord}
      pending={busy}
      onOpenChange={(next) => {
        if (!next && !busy) onClose();
      }}
      title={pathRecord ? `用户入口：${pathRecord.name}` : "配置用户入口"}
      description="为已授权使用此线路的账号签发独立凭证与多跳中转凭据；签发后确认应用即可下发生效。"
      footer={
        <>
          <ActionButton variant="outline" onClick={onClose} disabled={busy}>
            关闭
          </ActionButton>
          {pathRecord && pathRecord.instanceIds.length > 0 && (
            <ActionButton
              disabled={busy}
              leadingIcon={<Rocket className="size-4" aria-hidden="true" />}
              onClick={() => {
                if (busy) return;
                const ids = pathRecord.instanceIds;
                onClose();
                onApplyNow(ids);
              }}
            >
              确认并应用配置
            </ActionButton>
          )}
        </>
      }
    >
      <div className="space-y-4">
        <ErrorNotice error={error} />
        <div className="flex flex-wrap items-end gap-2">
          <div className="min-w-48 flex-1 space-y-1.5">
            <label className="text-sm font-medium" htmlFor="path-principal-account">
              选择用户账号
            </label>
            <ChoiceSelect
              id="path-principal-account"
              aria-label="选择用户账号"
              disabled={busy}
              value={accountId || undefined}
              onValueChange={(v) => setAccountId(v || "")}
              options={userChoices}
              placeholder="选择已授权此线路的账号"
            />
          </div>
          <ActionButton
            pending={busy}
            disabled={busy}
            onClick={() => void provision()}
            leadingIcon={<Plus className="size-4" aria-hidden="true" />}
          >
            签发入口凭证
          </ActionButton>
        </div>

        <div className="space-y-2">
          <h3 className="text-sm font-medium">
            当前已签发账号（{entryPrincipals.length}）
          </h3>
          {entryPrincipals.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              暂无已签发账号。请先在「服务方案」或「用户」中授权此线路，再在此签发凭证。
            </p>
          ) : (
            <ul className="divide-y rounded-md border">
              {entryPrincipals.map((pr) => {
                const matchedUser = users.find((u) => u.id === pr.accountId);
                return (
                <li
                  key={`${pr.subjectId}-${pr.credentialVersion}`}
                  className="flex flex-wrap items-center justify-between gap-2 px-3 py-2 text-sm"
                >
                  <div className="min-w-0">
                    <span className="font-medium">
                      {matchedUser?.name
                        ? `${matchedUser.name} (${pr.accountId})`
                        : pr.accountId}
                    </span>
                    <span className="ml-2 text-xs text-muted-foreground">
                      版本 {pr.credentialVersion}
                    </span>
                  </div>
                  <Badge variant="outline" className="font-mono text-[11px]">
                    {pr.subjectId.slice(0, 14)}
                  </Badge>
                </li>
                );
              })}
            </ul>
          )}
        </div>
      </div>
    </TaskDialog>
  );
}

export function ForwardingPathsPage() {
  const qc = useQueryClient();
  const confirm = useConfirm();
  const [search, setSearch] = useState("");
  const [filter, setFilter] = useState<"all" | "public" | "internal" | "pending">("all");
  const [draft, setDraft] = useState<PathDraft | null>(null);
  const [draftBaseline, setDraftBaseline] = useState("");
  const [saveError, setSaveError] = useState<Error | null>(null);
  const [adjustEndpoint, setAdjustEndpoint] = useState<ManagedEndpoint | null>(null);
  const [principalsTargetId, setPrincipalsTargetId] = useState<string | null>(null);
  const [principalsInitialAccountId, setPrincipalsInitialAccountId] = useState("");
  const [navHash, setNavHash] = useState(() => location.hash);
  const replaceView = useWorkspaceViewEntry(setNavHash);
  const [applyInstanceIds, setApplyInstanceIds] = useState<string[] | null>(null);
  const [inlineOutboundDialog, setInlineOutboundDialog] = useState<{
    program: ServerProgram;
    connectorId: string;
  } | null>(null);
  const editorOpenerRef = useRef<HTMLElement | null>(null);
  const consumedEntryParam = useRef<string | null>(null);
  const consumedLineParam = useRef<string | null>(null);
  const openDraftEditor = (next: PathDraft, opener?: HTMLElement | null) => {
    editorOpenerRef.current = opener ?? null;
    setSaveError(null);
    setDraftBaseline(draftComparableSnapshot(next));
    setDraft(next);
  };
  const closeDraftEditorAndRestoreFocus = () => {
    const opener = editorOpenerRef.current;
    editorOpenerRef.current = null;
    setDraft(null);
    setDraftBaseline("");
    setSaveError(null);
    requestAnimationFrame(() => {
      if (opener?.isConnected && !opener.closest("[hidden], [inert]")) {
        opener.focus({ preventScroll: true });
      }
    });
  };
  const discardConfirmation = useDiscardConfirmation(draft?.id || "closed");
  const isDraftDirty = Boolean(
    draft && draftComparableSnapshot(draft) !== draftBaseline,
  );
  const pathsQuery = useQuery({
    queryKey: ["forwarding-paths"],
    queryFn: () => list<ForwardingPathRecord>("/forwarding-paths"),
  });
  const infraQuery = useQuery({
    queryKey: ["infrastructure"],
    queryFn: loadInfrastructure,
  });
  const instanceDeploymentsQuery = useQuery({
    queryKey: ["instance-deployments"],
    queryFn: () => list<InstanceDeploymentSummary>("/instance-deployments"),
  });
  const nodesQuery = useQuery({
    queryKey: ["nodes"],
    queryFn: () => list<NodeRecord>("/nodes"),
  });

  const paths = pathsQuery.data || [];
  const principalsTarget = useMemo(
    () =>
      principalsTargetId
        ? paths.find((p) => p.id === principalsTargetId) ?? null
        : null,
    [paths, principalsTargetId],
  );
  const nodes = nodesQuery.data || [];
  const inventory: Infrastructure = infraQuery.data || {
    hosts: [],
    instances: [],
    endpoints: [],
    links: [],
    deployments: [],
  };
  const instanceDeployments = instanceDeploymentsQuery.data || [];
  useEffect(() => {
    const syncHash = () => setNavHash(location.hash);
    window.addEventListener(WORKSPACE_NAVIGATION_EVENT, syncHash);
    window.addEventListener("hashchange", syncHash);
    return () => {
      window.removeEventListener(WORKSPACE_NAVIGATION_EVENT, syncHash);
      window.removeEventListener("hashchange", syncHash);
    };
  }, []);

  // Support deep link from Server page: #published-routes?entryEndpoint=<id>
  useEffect(() => {
    const queryPart = navHash.split("?")[1];
    if (!queryPart) {
      consumedEntryParam.current = null;
      return;
    }
    if (!inventory.endpoints.length) return;
    const params = new URLSearchParams(queryPart);
    const entryEndpoint = params.get("entryEndpoint");
    if (!entryEndpoint) {
      consumedEntryParam.current = null;
      return;
    }
    if (consumedEntryParam.current === entryEndpoint) return;
    const ep = inventory.endpoints.find((e) => e.id === entryEndpoint);
    if (!ep) return;
    consumedEntryParam.current = entryEndpoint;
    const inst = inventory.instances.find((c) => c.id === ep.instanceId);
    const host = inventory.hosts.find((h) => h.id === inst?.hostId);
    const defaultIngressId = resolveDefaultIngressIdForSelection(
      listEffectiveEndpointIngresses(ep, host?.address),
    );
    params.delete("entryEndpoint");
    const nextHash = `#published-routes${params.size ? `?${params}` : ""}`;
    openDraftEditor({
      id: newID("path"),
      isNew: true,
      name: ep.name,
      enabled: true,
      exposure: "public",
      hops: [{ kind: "managed", endpointId: ep.id, ingressId: defaultIngressId }],
      exitActionValue: "direct",
      exitRules: [],
      preservedExitRules: [],
    });
    if (replaceView(nextHash)) {
      setNavHash(nextHash);
    }
  }, [navHash, inventory.endpoints, inventory.instances, inventory.hosts, replaceView]);

  // Support deep link from UserEntries / PolicyUserEntryTask: #published-routes?line=<pathId>&user=<accountId>
  useEffect(() => {
    const queryPart = navHash.split("?")[1];
    if (!queryPart) {
      consumedLineParam.current = null;
      return;
    }
    if (!paths.length) return;
    const params = new URLSearchParams(queryPart);
    const line = params.get("line");
    const user = params.get("user") || "";
    if (!line) {
      consumedLineParam.current = null;
      return;
    }
    const key = `${line}\u0000${user}`;
    if (consumedLineParam.current === key) return;
    const target = paths.find((p) => p.id === line);
    if (!target) return;
    consumedLineParam.current = key;
    params.delete("line");
    params.delete("user");
    const nextHash = `#published-routes${params.size ? `?${params}` : ""}`;
    setPrincipalsInitialAccountId(user);
    setPrincipalsTargetId(target.id);
    if (replaceView(nextHash)) {
      setNavHash(nextHash);
    }
  }, [navHash, paths, replaceView]);

  const pendingInstances = useMemo(
    () => instanceDeployments.filter((d) => d.status === "pending" || d.status === "error"),
    [instanceDeployments],
  );
  const failedInstances = useMemo(
    () => instanceDeployments.filter((d) => d.status === "apply_failed"),
    [instanceDeployments],
  );
  const activeInstanceIds = useMemo(
    () =>
      instanceDeployments
        .filter((d) => d.listenerCount > 0)
        .map((d) => d.instanceId),
    [instanceDeployments],
  );

  const claimedCountByOtherPath = useMemo(() => {
    const counts = new Map<string, number>();
    for (const p of paths) {
      if (!p.enabled || (draft && p.id === draft.id)) continue;
      for (const hop of p.hops) {
        if (hop.kind === "managed" && hop.endpointId) {
          counts.set(hop.endpointId, (counts.get(hop.endpointId) || 0) + 1);
        }
      }
    }
    return counts;
  }, [paths, draft]);

  const sharedEndpointMeta = useMemo(() => {
    const meta = new Map<string, string>();
    for (const [id, count] of claimedCountByOtherPath.entries()) {
      if (count > 0) {
        meta.set(id, `已关联 ${count} 条线路`);
      }
    }
    return meta;
  }, [claimedCountByOtherPath]);

  const invalidateAll = () => {
    void qc.invalidateQueries({ queryKey: ["forwarding-paths"] });
    void qc.invalidateQueries({ queryKey: ["instance-deployments"] });
    void qc.invalidateQueries({ queryKey: ["instance-deployment-previews"] });
    void qc.invalidateQueries({ queryKey: ["published-routes"] });
    void qc.invalidateQueries({ queryKey: ["platform-entries"] });
    void qc.invalidateQueries({ queryKey: ["overview"] });
    void qc.invalidateQueries({ queryKey: ["infrastructure"] });
  };

  const hostForEndpoint = (ep?: ManagedEndpoint): HostRecord | undefined => {
    if (!ep) return undefined;
    const inst = inventory.instances.find((c) => c.id === ep.instanceId);
    return inst ? inventory.hosts.find((h) => h.id === inst.hostId) : undefined;
  };

  const saveMutation = useMutation({
    mutationFn: async ({
      current,
      applyAfter,
    }: {
      current: PathDraft;
      applyAfter: boolean;
    }) => {
      if (!current.name.trim()) {
        throw new Error("请输入线路名称。");
      }
      if (current.hops.length === 0) {
        throw new Error("请至少选择一个入口监听端点。");
      }
      const hasIncompleteHop = current.hops.some(
        (h) =>
          (h.kind === "managed" && !h.endpointId) ||
          (h.kind === "connector" && !h.connectorId),
      );
      if (hasIncompleteHop) {
        throw new Error(
          current.hops.length === 1
            ? "请至少选择一个入口监听端点。"
            : "请为每一跳选择监听端点，或移除空白跳。",
        );
      }
      if (current.exitRules.some((r) => !r.value.trim())) {
        throw new Error("请填写所有分流规则的匹配值，或删除空白规则。");
      }
      const cleanedHops = current.hops;
      const resolvedExitAction = valueToAction(
        current.exitActionValue,
        current.preservedDefaultAction,
      );
      const resolvedHops = cleanedHops.map((h, idx) => {
        const isExit = idx === cleanedHops.length - 1;
        if (h.kind === "managed") {
          const ep = inventory.endpoints.find((e) => e.id === h.endpointId);
          const epHost = hostForEndpoint(ep);
          const effective = listEffectiveEndpointIngresses(ep, epHost?.address);
          if (ep && effective.length === 0) {
            throw new Error(
              `端点「${ep.name}」没有可用的接入入口，请先点击「调整端点」添加自定义接入入口。`,
            );
          }
          const resolvedIngressId = resolveDefaultIngressIdForSelection(
            effective,
            h.ingressId,
          );
          return {
            kind: h.kind,
            endpointId: h.endpointId,
            ingressId: resolvedIngressId || undefined,
            defaultAction: isExit ? resolvedExitAction : undefined,
          };
        }
        return {
          kind: h.kind,
          connectorId: h.connectorId,
          defaultAction: isExit ? resolvedExitAction : undefined,
        };
      });
      const simpleExitRules: Rule[] = current.exitRules.map((r) => ({
        id: r.id,
        match: { op: r.op, value: r.value.trim() },
        action: valueToAction(r.actionValue),
      }));
      const exitRulesPayload: Rule[] = [];
      let preservedCursor = 0;
      for (let i = 0; i <= simpleExitRules.length; i++) {
        while (
          preservedCursor < current.preservedExitRules.length &&
          current.preservedExitRules[preservedCursor].afterSimpleCount <= i
        ) {
          exitRulesPayload.push(current.preservedExitRules[preservedCursor].rule);
          preservedCursor++;
        }
        if (i < simpleExitRules.length) {
          exitRulesPayload.push(simpleExitRules[i]);
        }
      }
      const payload = {
        id: current.id,
        name: current.name.trim(),
        enabled: current.enabled,
        exposure: current.exposure,
        hops: resolvedHops.map((h, idx) => ({
          ...h,
          rules:
            idx === resolvedHops.length - 1 && exitRulesPayload.length > 0
              ? exitRulesPayload
              : undefined,
        })),
        preserveExistingSecrets: !current.isNew,
      };
      const url = current.isNew
        ? "/forwarding-paths"
        : `/forwarding-paths/${encodeURIComponent(current.id)}`;
      const saved = await request<ForwardingPathRecord>(url, {
        method: current.isNew ? "POST" : "PUT",
        body: JSON.stringify(payload),
      });
      return { saved, applyAfter, previousInstanceIds: current.source?.instanceIds || [] };
    },
    onSuccess: ({ saved, applyAfter, previousInstanceIds }) => {
      discardConfirmation.close();
      closeDraftEditorAndRestoreFocus();
      invalidateAll();
      const targetInstanceIds =
        saved.instanceIds.length > 0
          ? saved.instanceIds
          : Array.from(
              new Set([
                ...previousInstanceIds,
                ...pendingInstances.map((i) => i.instanceId),
              ]),
            );
      if (applyAfter && targetInstanceIds.length > 0) {
        setApplyInstanceIds(targetInstanceIds);
      } else if (applyAfter) {
        toast.success(
          saved.enabled
            ? "线路已保存，当前尚无需要下发的核心实例。"
            : "线路已停用并保存；当前没有仍在承载启用监听的核心实例需要重新下发。",
        );
      } else {
        toast.success("线路已保存，点击「应用配置」即可编译并下发至受影响核心。");
      }
    },
    onError: (err) => {
      setSaveError(err as Error);
    },
  });

  useUnsavedChanges(
    Boolean(draft) && (isDraftDirty || saveMutation.isPending),
    saveMutation.isPending
      ? "线路正在保存，离开不会取消已发送的请求。请返回后检查保存结果。"
      : undefined,
    () => discardConfirmation.close(),
  );

  const requestCloseDraftEditor = () => {
    if (saveMutation.isPending) return;
    if (!isDraftDirty) {
      closeDraftEditorAndRestoreFocus();
      return;
    }
    discardConfirmation.confirm(
      {
        title: "放弃未保存的线路修改？",
        description: "当前线路编辑尚未保存。你可以继续编辑，或放弃这次修改。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => {
        closeDraftEditorAndRestoreFocus();
      },
    );
  };

  const deleteMutation = useMutation({
    mutationFn: (record: ForwardingPathRecord) =>
      request(`/forwarding-paths/${encodeURIComponent(record.id)}`, {
        method: "DELETE",
      }).then(() => record),
    onSuccess: (record) => {
      invalidateAll();
      if (record.instanceIds.length > 0) {
        toast.success("线路已删除；请点击「应用配置」从核心移除旧监听。");
      } else {
        toast.success("线路已删除。");
      }
    },
    onError: (err) => {
      toast.error((err as Error).message || "删除失败");
    },
  });

  const filtered = useMemo(() => {
    const q = search.trim().toLowerCase();
    return paths.filter((p) => {
      if (filter === "public" && p.exposure !== "public") return false;
      if (filter === "internal" && p.exposure !== "internal") return false;
      if (filter === "pending" && !p.pendingChanges) return false;
      if (!q) return true;
      const hay = [
        p.name,
        p.id,
        p.publicHost || "",
        ...p.hops.flatMap((h) => [
          h.serverName || "",
          h.endpointName || "",
          h.ingressName || "",
          h.dialHost || "",
          h.protocol || "",
        ]),
      ]
        .join(" ")
        .toLowerCase();
      return hay.includes(q);
    });
  }, [paths, search, filter]);

  const handleDelete = (record: ForwardingPathRecord) => {
    confirm({
      title: `删除线路「${record.name}」？`,
      description:
        "删除后将不再把该线路编入核心实例配置。确认应用配置后，运行中的核心将自动移除对应监听。",
      confirmLabel: "删除线路",
      destructive: true,
      onConfirm: () => deleteMutation.mutateAsync(record),
    });
  };

  const draftEditorView = draft ? (() => {
    const selectedEndpointIds = new Set(
      draft.hops.map((h) => h.endpointId).filter(Boolean) as string[],
    );
    const allowedIdsForIndex = (idx: number) =>
      inventory.endpoints
        .filter((ep) => {
          const currentId = draft.hops[idx]?.endpointId;
          if (ep.id === currentId) return true;
          if (selectedEndpointIds.has(ep.id)) return false;
          if (
            draft.enabled &&
            (claimedCountByOtherPath.get(ep.id) || 0) > 0 &&
            ep.authentication !== "principals"
          ) {
            return false;
          }
          return true;
        })
        .map((ep) => ep.id);

    const updateHop = (idx: number, endpointId: string) => {
      setDraft((prev) => {
        if (!prev) return prev;
        const ep = inventory.endpoints.find((e) => e.id === endpointId);
        const effective = listEffectiveEndpointIngresses(
          ep,
          hostForEndpoint(ep)?.address,
        );
        const nextIngressId = resolveDefaultIngressIdForSelection(effective);
        const nextHops = prev.hops.map((h, i) =>
          i === idx ? { ...h, endpointId, ingressId: nextIngressId } : h,
        );
        return { ...prev, hops: nextHops };
      });
    };

    const updateHopIngress = (idx: number, ingressId: string) => {
      setDraft((prev) => {
        if (!prev) return prev;
        const nextHops = prev.hops.map((h, i) =>
          i === idx ? { ...h, ingressId } : h,
        );
        return { ...prev, hops: nextHops };
      });
    };

    const moveHop = (idx: number, delta: -1 | 1) => {
      setDraft((prev) => {
        if (!prev) return prev;
        const target = idx + delta;
        if (target < 0 || target >= prev.hops.length) return prev;
        const next = [...prev.hops];
        const [item] = next.splice(idx, 1);
        next.splice(target, 0, item);
        return { ...prev, hops: next };
      });
    };

    return (
      <TaskPage
        open
        pending={saveMutation.isPending}
        title={draft.isNew ? "新建线路" : `编辑线路：${draft.name}`}
        description="选择服务器上的端点组合为单跳或中转线路。多条线路自动共享同一核心实例进程，确认应用时自动编译下发。"
        onOpenChange={(next) => {
          if (!next) {
            requestCloseDraftEditor();
          }
        }}
        footer={
          <>
            <ActionButton
              variant="outline"
              disabled={saveMutation.isPending}
              pending={
                saveMutation.isPending &&
                saveMutation.variables?.applyAfter === false
              }
              leadingIcon={<Save className="size-4" aria-hidden="true" />}
              onClick={() => saveMutation.mutate({ current: draft, applyAfter: false })}
            >
              仅保存
            </ActionButton>
            <ActionButton
              disabled={saveMutation.isPending}
              pending={
                saveMutation.isPending &&
                saveMutation.variables?.applyAfter === true
              }
              leadingIcon={<Rocket className="size-4" aria-hidden="true" />}
              onClick={() => saveMutation.mutate({ current: draft, applyAfter: true })}
            >
              保存并应用
            </ActionButton>
          </>
        }
      >
        <div className="space-y-6" inert={saveMutation.isPending}>
          <ErrorNotice error={saveError} />

          <Section title="基本信息">
            <div className="grid gap-4 sm:grid-cols-2">
              <div className="space-y-1.5">
                <label className="text-sm font-medium" htmlFor="fp-name">
                  线路名称
                </label>
                <Input
                  id="fp-name"
                  disabled={saveMutation.isPending}
                  value={draft.name}
                  onChange={(e) => setDraft({ ...draft, name: e.target.value })}
                  placeholder="例如 DE→US 1 VLESS Reality"
                />
              </div>
              <div className="space-y-1.5">
                <label className="text-sm font-medium" htmlFor="fp-exposure">
                  开放范围
                </label>
                <ChoiceSelect
                  id="fp-exposure"
                  aria-label="开放范围"
                  disabled={saveMutation.isPending}
                  value={draft.exposure}
                  onValueChange={(v) =>
                    setDraft({ ...draft, exposure: (v || "public") as "public" | "internal" })
                  }
                  options={[
                    { value: "public", label: "对外开放给终端用户（纳入订阅与线路）" },
                    { value: "internal", label: "仅服务端内部转发（不对用户开放）" },
                  ]}
                />
              </div>
            </div>

            <div className="flex items-center gap-2 pt-1">
              <Checkbox
                id="fp-enabled"
                checked={draft.enabled}
                onCheckedChange={(checked) =>
                  setDraft({ ...draft, enabled: checked === true })
                }
              />
              <label htmlFor="fp-enabled" className="text-sm">
                启用此线路（停用后下次应用将从共享核心实例中移除对应监听）
              </label>
            </div>
          </Section>

          <Section
            title="端点组合"
            description="为每一跳选择监听端点及对应的连接地址 / CDN 入口。客户端连接与节点间中转拨号会自动使用所选入口地址；若端点配置了多个 CDN 或边缘入口，可在对应跳中按需切换。"
            extra={
              <ActionButton
                variant="outline"
                size="sm"
                disabled={saveMutation.isPending}
                leadingIcon={<Plus className="size-4" aria-hidden="true" />}
                onClick={() =>
                  setDraft({
                    ...draft,
                    hops: [...draft.hops, { kind: "managed", endpointId: "", ingressId: "" }],
                  })
                }
              >
                添加中转跳
              </ActionButton>
            }
          >
            <div
              role="region"
              aria-label="链路拓扑预览"
              className="mb-3 flex flex-wrap items-center gap-1.5 rounded-lg border bg-muted/30 px-3 py-2.5 text-xs"
            >
              <span className="inline-flex items-center rounded-md border bg-background px-2 py-0.5 font-medium text-foreground">
                客户端
              </span>
              {draft.hops.map((hop, idx) => {
                const ep = inventory.endpoints.find((e) => e.id === hop.endpointId);
                const epHost = hostForEndpoint(ep);
                const roleTag =
                  draft.hops.length === 1
                    ? "入口 / 出口"
                    : idx === 0
                      ? "入口"
                      : idx === draft.hops.length - 1
                        ? "出口"
                        : "中转";
                const nodeLabel = ep
                  ? epHost?.name
                    ? `${epHost.name} / ${ep.name}`
                    : ep.name
                  : "待选择";
                return (
                  <span key={`topo-${idx}`} className="inline-flex items-center gap-1.5">
                    <span aria-hidden="true" className="text-muted-foreground">→</span>
                    <span
                      className={`inline-flex items-center gap-1 rounded-md border px-2 py-0.5 ${
                        ep
                          ? "bg-card text-foreground"
                          : "border-dashed bg-background text-muted-foreground"
                      }`}
                    >
                      <span className="font-medium text-primary">{roleTag}</span>
                      <span className="max-w-[12rem] truncate">{nodeLabel}</span>
                    </span>
                  </span>
                );
              })}
            </div>
            <div className="space-y-3">
              {draft.hops.map((hop, idx) => {
                const ep = inventory.endpoints.find((e) => e.id === hop.endpointId);
                const epHost = hostForEndpoint(ep);
                const effectiveIngresses = listEffectiveEndpointIngresses(
                  ep,
                  epHost?.address,
                );
                const selectedIngressId = resolveDefaultIngressIdForSelection(
                  effectiveIngresses,
                  hop.ingressId,
                );
                const roleLabel =
                  idx === 0
                    ? "入口端点"
                    : idx === draft.hops.length - 1
                      ? `出口端点（第 ${idx + 1} 跳）`
                      : `中转端点（第 ${idx + 1} 跳）`;
                return (
                  <div key={idx} className="space-y-3 rounded-lg border bg-card p-4">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-sm font-medium">{roleLabel}</span>
                      <div className="flex items-center gap-1">
                        {ep && (
                          <ActionButton
                            variant="outline"
                            size="sm"
                            leadingIcon={
                              <SlidersHorizontal className="size-3.5" aria-hidden="true" />
                            }
                            onClick={() => setAdjustEndpoint(ep)}
                          >
                            调整端点
                          </ActionButton>
                        )}
                        <ActionButton
                          variant="ghost"
                          size="icon-sm"
                          aria-label={`上移第 ${idx + 1} 跳`}
                          disabled={idx === 0 || saveMutation.isPending}
                          onClick={() => moveHop(idx, -1)}
                        >
                          <ArrowUp className="size-4" aria-hidden="true" />
                        </ActionButton>
                        <ActionButton
                          variant="ghost"
                          size="icon-sm"
                          aria-label={`下移第 ${idx + 1} 跳`}
                          disabled={idx === draft.hops.length - 1 || saveMutation.isPending}
                          onClick={() => moveHop(idx, 1)}
                        >
                          <ArrowDown className="size-4" aria-hidden="true" />
                        </ActionButton>
                        {draft.hops.length > 1 && (
                          <ActionButton
                            variant="ghost"
                            size="icon-sm"
                            disabled={saveMutation.isPending}
                            aria-label={`移除第 ${idx + 1} 跳`}
                            onClick={() =>
                              setDraft({
                                ...draft,
                                hops: draft.hops.filter((_, i) => i !== idx),
                              })
                            }
                          >
                            <Trash2 className="size-4" aria-hidden="true" />
                          </ActionButton>
                        )}
                      </div>
                    </div>
                    <ServerEndpointSelect
                      inventory={inventory}
                      value={hop.endpointId}
                      label={roleLabel}
                      allowedIds={allowedIdsForIndex(idx)}
                      metaByEndpointId={sharedEndpointMeta}
                      unavailableReason="同一线路中的端点不可重复选择；未启用多用户凭据的端点仅限单条启用线路独占"
                      onChange={(id) => updateHop(idx, id)}
                      onPendingChange={() => {}}
                    />
                    {ep && effectiveIngresses.length >= 2 && (
                      <div className="grid gap-1.5 pt-1">
                        <label
                          htmlFor={`hop-${idx}-ingress`}
                          className="text-sm font-medium"
                        >
                          连接地址 / CDN 入口
                        </label>
                        <ChoiceSelect
                          id={`hop-${idx}-ingress`}
                          aria-label={`${roleLabel}接入入口`}
                          searchable={false}
                          value={selectedIngressId}
                          options={effectiveIngresses.map((item) => ({
                            value: item.id,
                            label: formatEffectiveIngressLabel(item),
                          }))}
                          onValueChange={(next) => {
                            if (next) updateHopIngress(idx, next);
                          }}
                        />
                      </div>
                    )}
                    {ep && effectiveIngresses.length === 1 && (
                      <p className="text-xs text-muted-foreground">
                        {idx === 0 && draft.exposure === "public"
                          ? "对外接入入口"
                          : "本跳接入入口"}
                        ：{formatEffectiveIngressLabel(effectiveIngresses[0])}
                      </p>
                    )}
                    {ep && effectiveIngresses.length === 0 && (
                      <div className="flex flex-wrap items-center justify-between gap-2 rounded-md border border-destructive/40 bg-destructive/5 px-3 py-2 text-xs text-destructive">
                        <span>
                          此端点绑定回环地址或已禁用默认直连，尚未配置外部接入入口。
                        </span>
                        <ActionButton
                          size="sm"
                          variant="outline"
                          onClick={() => setAdjustEndpoint(ep)}
                        >
                          添加接入入口
                        </ActionButton>
                      </div>
                    )}
                    {idx < draft.hops.length - 1 && (
                      <p className="text-xs text-muted-foreground">
                        ↓ 中转出站将自动配置并指向下一跳所选接入入口
                      </p>
                    )}
                  </div>
                );
              })}
            </div>
          </Section>

          {(() => {
            const lastHop = draft.hops[draft.hops.length - 1];
            const exitEP = inventory.endpoints.find((e) => e.id === lastHop?.endpointId);
            const exitCore = exitEP
              ? inventory.instances.find((c) => c.id === exitEP.instanceId)
              : undefined;
            const exitHost = exitCore
              ? inventory.hosts.find((h) => h.id === exitCore.hostId)
              : undefined;
            const exitActionOptions = [
              ...(draft.preservedDefaultAction
                ? [
                    {
                      value: PRESERVED_ACTION_VALUE,
                      label: `保留现有高级出站动作（${draft.preservedDefaultAction.kind}${draft.preservedDefaultAction.ref ? `: ${draft.preservedDefaultAction.ref}` : ""}）`,
                    },
                  ]
                : []),
              { value: "direct", label: "直连出站（默认）" },
              ...nodes.map((n) => ({
                value: `forward:${n.id}`,
                label: `外部出站目标：${n.name}（${nodeProtocolLabel(n)}）`,
              })),
              { value: "reject", label: "拒绝其余流量（仅允许下方分流规则匹配）" },
            ];
            const ruleActionOptions = exitActionOptions.filter(
              (opt) => opt.value !== PRESERVED_ACTION_VALUE,
            );
            const openInlineAddNode = (
              kind: "proxy" | "wireguard" | "openvpn" | "openconnect" | "tailscale",
            ) => {
              const fresh = createTemplateNodeConnector(kind);
              setInlineOutboundDialog({
                connectorId: fresh.id,
                program: buildNodeDialogProgram([fresh], exitCore),
              });
            };
            return (
              <Section
                title="出口目标与分流"
                description={
                  exitCore
                    ? `决定流量到达末跳「${exitHost?.name ? `${exitHost.name} / ` : ""}${exitCore.name || exitCore.id}」后的最终去向；链式节点间中转出站会自动物化。`
                    : "先在上方选择端点后，可指定最终落地目标（直连或任意全局外部出站目标）与分流规则。"
                }
                extra={
                  <DropdownMenu>
                    <DropdownMenuTrigger asChild>
                      <ActionButton
                        size="sm"
                        variant="outline"
                        leadingIcon={<Plus className="size-3.5" aria-hidden="true" />}
                      >
                        新增外部出站目标
                        <ChevronDown className="size-3.5" aria-hidden="true" />
                      </ActionButton>
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end">
                      <DropdownMenuItem onSelect={() => openInlineAddNode("proxy")}>
                        外部代理节点（SOCKS5 / HTTP / VLESS 等）
                      </DropdownMenuItem>
                      <DropdownMenuItem onSelect={() => openInlineAddNode("wireguard")}>
                        WireGuard / WARP
                      </DropdownMenuItem>
                      <DropdownMenuItem onSelect={() => openInlineAddNode("openvpn")}>
                        OpenVPN
                      </DropdownMenuItem>
                      <DropdownMenuItem onSelect={() => openInlineAddNode("openconnect")}>
                        OpenConnect
                      </DropdownMenuItem>
                      <DropdownMenuItem onSelect={() => openInlineAddNode("tailscale")}>
                        Tailscale
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                }
              >
                <div className="space-y-4">
                  {nodesQuery.isError && (
                    <ErrorNotice error={nodesQuery.error as Error} />
                  )}
                  <div className="space-y-1.5">
                    <label className="text-sm font-medium" htmlFor="fp-default-exit">
                      默认出站方式
                    </label>
                    <ChoiceSelect
                      id="fp-default-exit"
                      aria-label="默认出站方式"
                      disabled={saveMutation.isPending}
                      value={draft.exitActionValue}
                      onValueChange={(v) =>
                        setDraft({ ...draft, exitActionValue: v || "direct" })
                      }
                      options={exitActionOptions}
                    />
                    {nodes.length === 0 && (
                      <p className="text-xs text-muted-foreground">
                        如需落地到第三方代理、住宅 IP 或 WireGuard / OpenVPN / Tailscale，可点击右上角「新增外部出站目标」或前往「连接端点」全局资源池统一维护。
                      </p>
                    )}
                  </div>
                  <Accordion type="single" collapsible className="rounded-md border px-3">
                    <AccordionItem value="exit-rules" className="border-b-0">
                      <AccordionTrigger className="py-2.5 text-xs font-medium">
                        分流规则（可选{draft.exitRules.length + draft.preservedExitRules.length > 0 ? `，共 ${draft.exitRules.length + draft.preservedExitRules.length} 条` : ""}）
                      </AccordionTrigger>
                      <AccordionContent className="space-y-3 pt-1">
                        <p className="text-xs text-muted-foreground">
                          按顺序匹配目标域名或网段；未命中的流量将按上方「默认出站方式」转发。
                        </p>
                        {draft.preservedExitRules.length > 0 && (
                          <p className="text-xs text-muted-foreground">
                            当前线路包含 {draft.preservedExitRules.length} 条高级组合规则，保存时将按原有顺序完整保留。
                          </p>
                        )}
                        {draft.exitRules.map((rule, rIdx) => (
                          <div
                            key={rule.id}
                            className="grid gap-2 rounded-md border p-3 sm:grid-cols-[9rem_minmax(0,1fr)_12rem_auto] sm:items-center"
                          >
                            <ChoiceSelect
                              aria-label={`规则 ${rIdx + 1} 匹配类型`}
                              value={rule.op}
                              onValueChange={(v) =>
                                setDraft({
                                  ...draft,
                                  exitRules: draft.exitRules.map((item, i) =>
                                    i === rIdx
                                      ? { ...item, op: (v || "domain-suffix") as DraftExitRule["op"] }
                                      : item,
                                  ),
                                })
                              }
                              options={[
                                { value: "domain-suffix", label: "域名后缀" },
                                { value: "domain", label: "完整域名" },
                                { value: "ip-cidr", label: "IP 网段" },
                                { value: "geosite", label: "GeoSite" },
                                { value: "geoip", label: "GeoIP" },
                              ]}
                            />
                            <Input
                              aria-label={`规则 ${rIdx + 1} 匹配值`}
                              value={rule.value}
                              onChange={(e) =>
                                setDraft({
                                  ...draft,
                                  exitRules: draft.exitRules.map((item, i) =>
                                    i === rIdx ? { ...item, value: e.target.value } : item,
                                  ),
                                })
                              }
                              placeholder="如 openai.com / 1.1.1.0/24"
                            />
                            <ChoiceSelect
                              aria-label={`规则 ${rIdx + 1} 去向`}
                              disabled={saveMutation.isPending}
                              value={rule.actionValue}
                              onValueChange={(v) =>
                                setDraft({
                                  ...draft,
                                  exitRules: draft.exitRules.map((item, i) =>
                                    i === rIdx ? { ...item, actionValue: v || "direct" } : item,
                                  ),
                                })
                              }
                              options={ruleActionOptions}
                            />
                            <ActionButton
                              variant="ghost"
                              size="icon-sm"
                              disabled={saveMutation.isPending}
                              aria-label={`删除规则 ${rIdx + 1}`}
                              onClick={() =>
                                setDraft({
                                  ...draft,
                                  exitRules: draft.exitRules.filter((_, i) => i !== rIdx),
                                  preservedExitRules: draft.preservedExitRules.map((item) =>
                                    item.afterSimpleCount > rIdx
                                      ? { ...item, afterSimpleCount: item.afterSimpleCount - 1 }
                                      : item,
                                  ),
                                })
                              }
                            >
                              <Trash2 className="size-4" aria-hidden="true" />
                            </ActionButton>
                          </div>
                        ))}
                        <ActionButton
                          size="sm"
                          variant="outline"
                          disabled={saveMutation.isPending}
                          leadingIcon={<Plus className="size-3.5" aria-hidden="true" />}
                          onClick={() =>
                            setDraft({
                              ...draft,
                              exitRules: [
                                ...draft.exitRules,
                                {
                                  id: newID("rule"),
                                  op: "domain-suffix",
                                  value: "",
                                  actionValue: "direct",
                                },
                              ],
                            })
                          }
                        >
                          添加分流规则
                        </ActionButton>
                      </AccordionContent>
                    </AccordionItem>
                  </Accordion>
                </div>
              </Section>
            );
          })()}
          {draft.source && (
            <Section variant="plain">
              <Accordion
                type="single"
                collapsible
                className="rounded-lg border bg-card px-4"
              >
                <AccordionItem value="debug" className="border-b-0">
                  <AccordionTrigger className="text-sm font-medium">
                    查看底层详情（调试用）
                  </AccordionTrigger>
                  <AccordionContent className="space-y-3 pt-2">
                    <div className="grid gap-2 text-xs text-muted-foreground sm:grid-cols-2">
                      <div>
                        线路标识：<code>{draft.source.id}</code>
                      </div>
                      <div>
                        线路修订指纹：<code>{draft.source.pathRevision || "未计算"}</code>
                      </div>
                      <div>
                        涉及核心实例：
                        <code>{draft.source.instanceIds.join(", ") || "无"}</code>
                      </div>
                      <div>
                        已签发用户入口数：<code>{draft.source.principalCount}</code>
                      </div>
                    </div>
                    <CodePreview
                      label="线路底层结构（已脱敏）"
                      content={JSON.stringify(draft.source, null, 2)}
                    />
                  </AccordionContent>
                </AccordionItem>
              </Accordion>
            </Section>
          )}
        </div>

        <EndpointQuickAdjustDialog
          key={adjustEndpoint?.id || "none"}
          endpoint={adjustEndpoint}
          host={hostForEndpoint(adjustEndpoint || undefined)}
          open={!!adjustEndpoint}
          onClose={() => setAdjustEndpoint(null)}
          onSaved={invalidateAll}
        />

        {inlineOutboundDialog && (
          <ServerConnectorConnectionDialog
            key={inlineOutboundDialog.connectorId}
            mode="outbound"
            program={inlineOutboundDialog.program}
            schemaVersion="1.0"
            connectorId={inlineOutboundDialog.connectorId}
            isNew
            onEditingChange={() => {}}
            onClose={() => setInlineOutboundDialog(null)}
            onApply={async (nextProgram) => {
              const created = (nextProgram.connectors || []).find(
                (c) => c.id === inlineOutboundDialog.connectorId,
              );
              if (!created) return false;
              const payload = nodeFromConnector(created);
              try {
                const saved = await request<NodeRecord>("/nodes", {
                  method: "POST",
                  body: JSON.stringify(payload),
                });
                void qc.invalidateQueries({ queryKey: ["nodes"] });
                void qc.invalidateQueries({ queryKey: ["admin-state"] });
                setDraft((prev) =>
                  prev ? { ...prev, exitActionValue: `forward:${saved.id}` } : prev,
                );
                toast.success(`已添加连接端点「${saved.name}」，并设为当前线路出口目标。`);
                return true;
              } catch (err) {
                setSaveError(err as Error);
                throw err;
              }
            }}
          />
        )}
      </TaskPage>
    );
  })() : null;

  return (
    <>
      {draftEditorView}
      <div
        hidden={Boolean(draft)}
        aria-hidden={Boolean(draft) || undefined}
        className="space-y-6"
      >
      <PageHeader
        title="线路"
        description="面向终端用户消费的独立线路。在服务器添加端点后在此组合为直连或中转链路；多条线路共享同一核心实例，确认应用后自动编译下发。"
        action={
          <div className="flex flex-wrap items-center gap-2">
            {pendingInstances.length > 0 ? (
              <ActionButton
                variant="outline"
                leadingIcon={<Rocket className="size-4" aria-hidden="true" />}
                onClick={() =>
                  setApplyInstanceIds(pendingInstances.map((i) => i.instanceId))
                }
              >
                应用配置 ({pendingInstances.length})
              </ActionButton>
            ) : activeInstanceIds.length > 0 ? (
              <ActionButton
                variant="outline"
                leadingIcon={<Code2 className="size-4" aria-hidden="true" />}
                onClick={() => setApplyInstanceIds(activeInstanceIds)}
              >
                查看渲染配置
              </ActionButton>
            ) : null}
            <ActionButton
              leadingIcon={<Plus className="size-4" aria-hidden="true" />}
              onClick={(event) => {
                openDraftEditor(emptyPathDraft(), event.currentTarget);
              }}
            >
              新建线路
            </ActionButton>
          </div>
        }
      />

      {(pendingInstances.length > 0 || failedInstances.length > 0) && (() => {
        const attentionInstanceIds = Array.from(
          new Set([
            ...failedInstances.map((i) => i.instanceId),
            ...pendingInstances.map((i) => i.instanceId),
          ]),
        );
        const hasError =
          failedInstances.length > 0 ||
          pendingInstances.some((i) => i.status === "error");
        const parts: string[] = [];
        if (pendingInstances.length > 0) {
          parts.push(`${pendingInstances.length} 个实例待应用`);
        }
        if (failedInstances.length > 0) {
          parts.push(`${failedInstances.length} 个应用失败`);
        }
        return (
          <Notice
            tone={hasError ? "error" : "warning"}
            title={parts.join(" · ")}
            action={
              <ActionButton
                variant="outline"
                size="sm"
                onClick={() => setApplyInstanceIds(attentionInstanceIds)}
              >
                {failedInstances.length > 0 ? "查看详情并应用" : "立即确认应用"}
              </ActionButton>
            }
          />
        );
      })()}

      <QueryState
        loading={pathsQuery.isLoading || infraQuery.isLoading}
        loadingLayout="table"
        error={(pathsQuery.error || infraQuery.error) as Error | null}
        retry={() => {
          void pathsQuery.refetch();
          void infraQuery.refetch();
        }}
      >
        <Section variant="plain">
          {paths.length > 0 && (
            <ResourceToolbar
              label="查找线路"
              search={
                <SearchField
                  type="search"
                  aria-label="搜索线路"
                  placeholder="搜索线路名称、服务器、端点或公网地址"
                  value={search}
                  onValueChange={setSearch}
                />
              }
              filters={
                <QuickFilters
                  label="按线路状态筛选"
                  value={filter}
                  onValueChange={(v) => setFilter(v as typeof filter)}
                  options={[
                    { value: "all", label: `全部 (${paths.length})` },
                    {
                      value: "public",
                      label: `对外开放 (${paths.filter((p) => p.exposure === "public").length})`,
                    },
                    {
                      value: "internal",
                      label: `仅内部 (${paths.filter((p) => p.exposure === "internal").length})`,
                    },
                    {
                      value: "pending",
                      label: `待应用 (${paths.filter((p) => p.pendingChanges).length})`,
                    },
                  ]}
                />
              }
            />
          )}

          <DataTable
            rows={filtered}
            rowKey={(r) => r.id}
            count={{
              total: paths.length,
              unit: "条线路",
              filtered: !!search.trim() || filter !== "all",
            }}
            empty={
              <EmptyState
                title="暂无线路"
                description="先在「服务器」添加端点，再在此组合直连或中转线路；多条线路可共享同一核心实例。"
              />
            }
            columns={[
              {
                title: "线路",
                render: (_, r) => (
                  <div className="space-y-1">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{r.name}</span>
                      <Badge variant="outline" className="text-[11px]">
                        {r.exposure === "public" ? "对外开放" : "仅内部"}
                      </Badge>
                    </div>
                    {r.diagnostics.length > 0 && (
                      <p className="text-xs text-destructive">{r.diagnostics[0]}</p>
                    )}
                  </div>
                ),
              },
              {
                title: "端点链路",
                render: (_, r) => <HopChainSummary record={r} nodes={nodes} />,
              },
              {
                title: "对外地址",
                render: (_, r) =>
                  r.exposure === "public" && r.publicHost ? (
                    <span className="font-mono text-xs">
                      {r.publicHost}:{r.publicPort}
                    </span>
                  ) : (
                    <span className="text-xs text-muted-foreground">仅服务端内部</span>
                  ),
              },
              {
                title: "用户入口",
                render: (_, r) =>
                  r.exposure === "public" ? (
                    <ActionButton
                      variant="ghost"
                      size="sm"
                      leadingIcon={<Users className="size-3.5" aria-hidden="true" />}
                      onClick={() => {
                        setPrincipalsInitialAccountId("");
                        setPrincipalsTargetId(r.id);
                      }}
                    >
                      {r.principalCount} 个账号
                    </ActionButton>
                  ) : (
                    <span className="text-xs text-muted-foreground">—</span>
                  ),
              },
              {
                title: "状态",
                render: (_, r) => pathStatusBadge(r),
              },
              {
                title: "更新时间",
                render: (_, r) => (r.updatedAt ? dateLabel(r.updatedAt) : "—"),
              },
              {
                title: "操作",
                align: "right",
                render: (_, r) => (
                  <TableRowActions name={r.name}>
                    <ActionButton
                      variant="ghost"
                      size="sm"
                      leadingIcon={<Pencil className="size-3.5" aria-hidden="true" />}
                      onClick={(event) => {
                        openDraftEditor(draftFromRecord(r), event.currentTarget);
                      }}
                    >
                      编辑
                    </ActionButton>
                    <ActionButton
                      variant="ghost"
                      size="icon-sm"
                      aria-label={`删除线路 ${r.name}`}
                      onClick={() => handleDelete(r)}
                    >
                      <Trash2 className="size-4" aria-hidden="true" />
                    </ActionButton>
                  </TableRowActions>
                ),
              },
            ]}
          />
        </Section>
      </QueryState>

      <PathPrincipalsDialog
        key={`${principalsTargetId ?? "closed"}:${principalsInitialAccountId}`}
        pathRecord={principalsTarget}
        initialAccountId={principalsInitialAccountId}
        open={!!principalsTarget}
        onClose={() => {
          setPrincipalsTargetId(null);
          setPrincipalsInitialAccountId("");
        }}
        onChanged={invalidateAll}
        onApplyNow={(ids) => setApplyInstanceIds(ids)}
      />

      <RouteApplyDialog
        instanceIds={applyInstanceIds || []}
        open={!!applyInstanceIds && applyInstanceIds.length > 0}
        onClose={() => setApplyInstanceIds(null)}
        onApplied={invalidateAll}
      />
      </div>
    </>
  );
}
