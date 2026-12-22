import { EmptyState } from "./components";
import { useActionTarget } from "./useActionTarget";
import { useConfirm } from "@/ui-patterns/confirmations";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { Notice } from "@/ui-patterns/notice";
import { ResourceToolbar, SearchField, QuickFilters } from "@/ui-patterns/resource-toolbar";
import { ActionButton } from "@/ui-patterns/actions";
import { useForm, useWatch, AppField, AppForm } from "@/ui-patterns/form";
import { toast } from "sonner";
import { FileText, Plus, Search, RefreshCw, Pencil, Trash2 } from "lucide-react";
import { invalidateOutputInputs } from "./output-comparison";
import { DataTable, TableRowActions, RowActionMenu } from "./DataTable";
import {
  hasAcceptedRuleVersion,
  hasRuleLocation,
  primaryRuleFormat,
  ruleResourceReference,
} from "./rule-file-model";
import { RuleFileImport } from "./RuleFileImport";
import { useUnsavedChanges } from "./navigation";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { revealFocusedPolicyModalControl as revealFocusedModalAction } from "./drawer-control-visibility";
import { useId, useLayoutEffect, useRef, useState, type ComponentProps } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { APIError, list, post, request, saveRecord } from "./api";
import { useOptionalSessionAccess } from "./SessionBoundary";
import type { RuleResource, RuleResourceFormat } from "./types";
import { bytesLabel, newID } from "./model";
import {
  ErrorNotice,
  type ErrorNoticeFocusHandle,
  PageHeader,
  QueryState,
  Section,
} from "./components";

interface Inspection {
  digest: string;
  format: "mihomo-yaml" | "sing-box-source";
  formatVersion: number;
  bytes: number;
  entries: number;
  inspection: string;
  nativeChecked: false;
}

const FORMAT_OPTIONS = [
  { value: "mrs", label: "Mihomo MRS (.mrs)" },
  { value: "srs", label: "sing-box SRS (.srs)" },
  { value: "surge-list", label: "Surge / Loon / QX 规则集 (.list)" },
  { value: "mihomo-yaml", label: "Mihomo YAML" },
  { value: "mihomo-text", label: "Mihomo 文本" },
  { value: "sing-box-source", label: "sing-box JSON" },
] as const;

const DIGEST_PATTERN = /^(sha256:)?[a-fA-F0-9]{64}$/;
const HTTPS_URL_PATTERN = /^https:\/\/[^\s]+$/;

function isSingBoxFormat(format: string): boolean {
  return format === "srs" || format === "sing-box-source";
}

function isMihomoFormat(format: string): boolean {
  return format === "mrs" || format === "mihomo-yaml" || format === "mihomo-text" || format === "surge-list";
}

function isInspectableFormat(format: string): boolean {
  return format === "mihomo-yaml" || format === "sing-box-source";
}

function validInspection(value: unknown, format: unknown): value is Inspection {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const result = value as Partial<Inspection>;
  return (
    (format === "mihomo-yaml" || format === "sing-box-source") &&
    result.format === format &&
    typeof result.digest === "string" &&
    [64, 71].includes(result.digest.length) &&
    DIGEST_PATTERN.test(result.digest) &&
    typeof result.formatVersion === "number" &&
    Number.isSafeInteger(result.formatVersion) &&
    (format === "sing-box-source"
      ? result.formatVersion >= 1 && result.formatVersion <= 5
      : result.formatVersion === 0) &&
    typeof result.bytes === "number" &&
    Number.isSafeInteger(result.bytes) &&
    result.bytes > 0 &&
    result.bytes <= 8 * 1024 * 1024 &&
    typeof result.entries === "number" &&
    Number.isSafeInteger(result.entries) &&
    result.entries >= 0 &&
    result.entries <= 100000 &&
    typeof result.inspection === "string" &&
    result.inspection.trim() !== "" &&
    result.nativeChecked === false
  );
}

type FormatDraft = Omit<RuleResourceFormat, "formatVersion"> & {
  formatVersion?: number | string;
};

type ResourceDraft = Omit<RuleResource, "intervalSeconds" | "formats"> & {
  intervalSeconds?: number | string;
  formats: FormatDraft[];
};

function defaultFormatEntry(format = "mihomo-yaml"): FormatDraft {
  return {
    format,
    location: "remote",
    url: "",
    revision: "1",
    digest: "",
    ...(isSingBoxFormat(format) ? { formatVersion: 3 } : { behavior: format === "surge-list" ? "classical" : "domain" }),
  };
}

function nextUnusedFormat(existing: FormatDraft[]): string {
  const used = new Set(existing.map((f) => f.format));
  const preferred = ["srs", "surge-list", "mrs", "mihomo-yaml", "sing-box-source", "mihomo-text"];
  return preferred.find((fmt) => !used.has(fmt)) ?? "srs";
}

const INTERVAL_PRESETS = [
  { value: "21600", label: "每 6 小时" },
  { value: "86400", label: "每天" },
  { value: "604800", label: "每周" },
  { value: "custom", label: "自定义" },
] as const;

type IntervalPreset = (typeof INTERVAL_PRESETS)[number]["value"];

function intervalPresetFor(seconds: unknown): IntervalPreset {
  const num = Number(seconds);
  if (num === 21600) return "21600";
  if (num === 86400) return "86400";
  if (num === 604800) return "604800";
  return "custom";
}

function slugifyResourceId(name: string, fallbackId: string): string {
  const ascii = name
    .normalize("NFKD")
    .replace(/[^a-zA-Z0-9_-]+/g, "-")
    .replace(/-+/g, "-")
    .replace(/^[-_]+|[-_]+$/g, "")
    .toLowerCase()
    .slice(0, 64);
  if (ascii && /^[a-zA-Z0-9]/.test(ascii)) return ascii;
  return fallbackId;
}

function inferFormatFromUrl(url: string): string | undefined {
  const clean = url.trim().split(/[?#]/)[0].toLowerCase();
  if (clean.endsWith(".mrs")) return "mrs";
  if (clean.endsWith(".srs")) return "srs";
  if (clean.endsWith(".yaml") || clean.endsWith(".yml")) return "mihomo-yaml";
  if (clean.endsWith(".json")) return "sing-box-source";
  if (clean.endsWith(".list")) return "surge-list";
  if (clean.endsWith(".txt")) return "mihomo-text";
  return undefined;
}

// Check decimal text before Number conversion: a fractional tail must not round
// into an integer. Bounds are the existing resource editor bounds.
function resourceInteger(value: unknown, min: number, max: number): number | undefined {
  if (typeof value === "number")
    return Number.isSafeInteger(value) && value >= min && value <= max ? value : undefined;
  if (typeof value !== "string" || value.length > 1024) return undefined;
  const match = /^[+-]?(?:(\d+)(?:\.(\d*))?|\.(\d+))(?:[eE]([+-]?\d+))?$/.exec(value);
  if (!match || match[0] !== value || value.startsWith("-")) return undefined;
  const fraction = match[2] ?? match[3] ?? "";
  let digits = ((match[1] ?? "") + fraction).replace(/^0+/, "");
  if (!digits) return undefined;
  const exponentText = (match[4] ?? "0").replace(/^[+-]?0*/, "");
  if (exponentText.length > 4) return undefined;
  const exponent = Number(match[4] ?? 0);
  if (Math.abs(exponent) > 1024) return undefined;
  const shift = exponent - fraction.length;
  if (!Number.isSafeInteger(shift)) return undefined;
  if (shift < 0) {
    const cut = digits.length + shift;
    if (cut <= 0 || /[^0]/.test(digits.slice(cut))) return undefined;
    digits = digits.slice(0, cut);
  } else {
    if (digits.length + shift > String(max).length) return undefined;
    digits += "0".repeat(shift);
  }
  const parsed = Number(digits);
  return Number.isSafeInteger(parsed) && parsed >= min && parsed <= max ? parsed : undefined;
}

function ResourceIntegerInput({
  value,
  onValueChange,
  min,
  max,
  ...props
}: Omit<ComponentProps<typeof Input>, "value" | "onChange" | "min" | "max"> & {
  value?: number | string;
  onValueChange?: (raw: string) => void;
  min: number;
  max: number;
}) {
  const text = String(value ?? "");
  const numeric =
    text.length <= 1024 && /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(text)
      ? Number(text)
      : undefined;
  const stepValue = Number.isFinite(numeric) ? numeric : undefined;
  return (
    <Input
      {...props}
      type="text"
      role="spinbutton"
      inputMode="numeric"
      value={value ?? ""}
      aria-valuemin={min}
      aria-valuemax={max}
      aria-valuenow={stepValue}
      onChange={(event) => onValueChange?.(event.target.value)}
      onKeyDown={(event) => {
        props.onKeyDown?.(event);
        if (
          event.defaultPrevented ||
          props.disabled ||
          props.readOnly ||
          (event.key !== "ArrowUp" && event.key !== "ArrowDown")
        )
          return;
        event.preventDefault();
        onValueChange?.(
          String(
            Math.max(
              min,
              Math.min(max, (stepValue ?? 0) + (event.key === "ArrowUp" ? 1 : -1)),
            ),
          ),
        );
      }}
    />
  );
}

const integerRule = (min: number, max: number) => ({
  validator: (_rule: unknown, value: unknown) =>
    resourceInteger(value, min, max) === undefined
      ? Promise.reject(new Error(`请输入 ${min} 到 ${max} 之间的整数`))
      : Promise.resolve(),
});

// Empty optional controls and absent initial values paint the same draft.
const draftSnapshot = (values: object) =>
  JSON.stringify(
    Object.entries(values)
      .filter(([, value]) => value !== undefined && value !== null && value !== "")
      .sort(([left], [right]) => left.localeCompare(right)),
  );

export function ResourcesPage() {
  const formId = useId();
  const refreshFailureId = (resource: RuleResource) =>
    hasAcceptedRuleVersion(resource) && resource.refreshStatus === "failed"
      ? `${formId}-refresh-${encodeURIComponent(resource.id)}`
      : undefined;
  const confirmRefresh = useConfirm();
  const [refreshDecisionOpen, setRefreshDecisionOpen] = useState(false);
  const client = useQueryClient();
  const message = toast;
  const session = useOptionalSessionAccess()?.snapshot.session;
  const hasSession = Boolean(session);
  const isAdmin = session?.user.role === "admin";
  const [editorTargetScope, setEditorTargetScope] = useState<"personal" | "shared">("personal");
  const query = useQuery({
    queryKey: ["resources"],
    queryFn: () => list<RuleResource>("/me/resources"),
    refetchOnMount: "always",
  });
  const sharedQuery = useQuery({
    queryKey: ["shared-resources"],
    queryFn: () => list<RuleResource>("/shared-resources"),
    enabled: hasSession,
    refetchOnMount: "always",
  });
  const deleteShared = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    mutationFn: (id: string) =>
      request(`/admin/shared-resources/${encodeURIComponent(id)}`, {
        method: "DELETE",
      }),
    onSettled: () => {
      invalidateOutputInputs(client);
      client.invalidateQueries({ queryKey: ["shared-resources"] });
    },
    onSuccess: () => message.success("已删除平台共享规则资源"),
  });
  const [resourceFilter, setResourceFilter] = useState<"all" | "personal" | "shared" | "failed">("all");
  const personalIds = new Set((query.data ?? []).map((r) => r.id));
  type UnifiedResource = RuleResource & { _scope: "personal" | "shared"; _overridesShared?: boolean };
  const sharedIds = new Set((sharedQuery.data ?? []).map((r) => r.id));
  const personalItems: UnifiedResource[] = (query.data ?? []).map((r) => ({
    ...r,
    _scope: "personal",
    _overridesShared: sharedIds.has(r.id),
  }));
  const sharedItems: UnifiedResource[] = (sharedQuery.data ?? [])
    .filter((r) => !personalIds.has(r.id))
    .map((r) => ({ ...r, _scope: "shared" }));
  const allUnifiedResources: UnifiedResource[] = [...personalItems, ...sharedItems];
  const failedResources = personalItems.filter(
    (resource) => resource.refreshStatus === "failed",
  );
  const [search, setSearch] = useState("");
  const searchInput = useRef<HTMLInputElement>(null);
  const [page, setPage] = useState(1);
  const searchTerm = search.trim().toLocaleLowerCase();
  const scopedResources =
    resourceFilter === "failed"
      ? failedResources
      : resourceFilter === "personal"
        ? personalItems
        : resourceFilter === "shared"
          ? sharedItems
          : allUnifiedResources;
  const visibleResources = scopedResources.filter(
    (resource) =>
      !searchTerm ||
      [
        resource.name,
        resource.id,
        ...(resource.formats || []).flatMap((f) => [f.format, f.url]),
      ].some((value) => value?.toLocaleLowerCase().includes(searchTerm)),
  );
  useLayoutEffect(() => {
    if (query.data !== undefined)
      setPage((current) =>
        Math.min(current, Math.max(1, Math.ceil(visibleResources.length / 10))),
      );
  }, [visibleResources.length, query.data]);
  const inventoryKnown = query.data !== undefined;
  const inventoryReady = query.isSuccess && query.fetchStatus === "idle";
  const [current, setCurrent] = useState<RuleResource | null>(null);
  const [open, setOpen] = useState(false);
  const [idManuallyEdited, setIdManuallyEdited] = useState(false);
  const fallbackSlugId = useRef(newID("resource"));
  const [intervalPreset, setIntervalPreset] = useState<IntervalPreset>("86400");
  const [importing, setImporting] = useState<{
    identity: string;
    initial?: RuleResource;
  } | null>(null);
  const startImport = (initial?: RuleResource) => {
    if (initial && !inventoryReady) return;
    setImporting({ identity: newID("resource-task"), initial });
  };
  const refresh = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    mutationFn: (id: string) => post(`/me/resources/${id}/refresh`),
    onSettled: () => {
      invalidateOutputInputs(client);
      client.invalidateQueries({ queryKey: ["resources"] });
      client.invalidateQueries({ queryKey: ["shared-resources"] });
    },
    onSuccess: () => message.success("已重新拉取并保存规则文件"),
  });
  const [form] = useForm<ResourceDraft>();
  // Subscribe for rendering; watcher notifications may trail the live store.
  useWatch([], { form, preserve: true });
  const [baseline, setBaseline] = useState("");
  const [editorIdentity, setEditorIdentity] = useState("closed");
  const editorTask = useRef<object | null>(null);
  const submitting = useRef<object | null>(null);
  const submitButton = useRef<HTMLButtonElement>(null);
  const errorFocus = useRef<ErrorNoticeFocusHandle>(null);
  const failureFocus = useRef<{
    error: Error;
    task: object;
    focusOwner: Element | null;
  } | null>(null);
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
      editorTask.current = null;
      inspectionRequest.current?.abort();
      inspectionRequest.current = null;
    };
  }, []);
  const hasChanges = () =>
    open && baseline !== "" && draftSnapshot(form.getFieldsValue(true)) !== baseline;
  const changed = hasChanges();
  const { confirm, confirming } = useDiscardConfirmation(editorIdentity);
  const [inspections, setInspections] = useState<Record<number, Inspection>>({});
  const inspectionRequest = useRef<AbortController | null>(null);
  const [inspectingIdx, setInspectingIdx] = useState<number | null>(null);
  const [inspectionError, setInspectionError] = useState<Error | null>(null);
  const [formatValidationError, setFormatValidationError] = useState<string | null>(null);
  const inspecting = inspectingIdx !== null;
  const cancelInspection = () => {
    inspectionRequest.current?.abort();
    inspectionRequest.current = null;
    setInspectingIdx(null);
    setInspectionError(null);
  };
  const formats: FormatDraft[] =
    (useWatch("formats", { form, preserve: true }) as FormatDraft[] | undefined) ?? [];

  const updateFormats = (
    next: FormatDraft[] | ((current: FormatDraft[]) => FormatDraft[]),
  ) => {
    setFormatValidationError(null);
    const live =
      (form.getFieldValue("formats") as FormatDraft[] | undefined) ?? formats;
    const resolved = typeof next === "function" ? next(live) : next;
    form.setFieldsValue({ formats: resolved });
  };

  const mutation = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    onSettled: (_saved, _error, { task }) => {
      if (submitting.current === task) submitting.current = null;
      invalidateOutputInputs(client);
    },
    mutationFn: ({
      value,
      isNew,
      scope,
    }: {
      value: RuleResource;
      isNew: boolean;
      scope: "personal" | "shared";
      task: object;
    }) =>
      scope === "shared"
        ? saveRecord("admin/shared-resources", value, isNew)
        : saveRecord("me/resources", value, isNew),
    onError: (error, { task }) => {
      if (active.current && editorTask.current === task)
        failureFocus.current = { error, task, focusOwner: submitButton.current };
    },
    onSuccess: (_saved, { task }) => {
      client.invalidateQueries({ queryKey: ["resources"] });
      if (!active.current || editorTask.current !== task) return;
      editorTask.current = null;
      setOpen(false);
      setBaseline("");
      setEditorIdentity("closed");
      message.success("规则资源已保存");
    },
  });

  const privateAddressFailure =
    !mutation.error &&
    inspectionError instanceof APIError &&
    inspectionError.status === 422 &&
    inspectionError.message === "resource address is not public";

  useLayoutEffect(() => {
    const failure = failureFocus.current;
    if (!failure || mutation.isPending || inspecting) return;
    failureFocus.current = null;
    if (
      !active.current ||
      !open ||
      editorTask.current !== failure.task ||
      failure.error !== (mutation.error || inspectionError) ||
      (failure.error instanceof APIError && [401, 403].includes(failure.error.status))
    )
      return;
    const dialog = submitButton.current?.closest('[role="dialog"]');
    if (
      !document.hasFocus() ||
      document.visibilityState !== "visible" ||
      document.activeElement !== failure.focusOwner ||
      !dialog ||
      document.activeElement?.closest('[role="dialog"],[role="alertdialog"]') !== dialog
    )
      return;
    errorFocus.current?.focus();
  }, [mutation.error, mutation.isPending, inspectionError, inspecting, open]);

  useUnsavedChanges(changed || (open && mutation.isPending));

  const inspectFormat = async (idx: number) => {
    const task = editorTask.current;
    if (!active.current || !task || inspectionRequest.current || submitting.current) return;
    const currentFormats = (form.getFieldValue("formats") as FormatDraft[] | undefined) ?? [];
    const target = currentFormats[idx];
    if (!target) return;
    const url = (target.url || "").trim();
    if (!HTTPS_URL_PATTERN.test(url)) {
      setFormatValidationError(`第 ${idx + 1} 项格式需要填写不含凭据的 HTTPS 地址后再读取`);
      return;
    }
    const controller = new AbortController();
    const focusOwner = document.activeElement;
    inspectionRequest.current = controller;
    setInspectingIdx(idx);
    setInspectionError(null);
    setFormatValidationError(null);
    setInspections((prev) => {
      const next = { ...prev };
      delete next[idx];
      return next;
    });
    const source = { url, format: target.format };
    const ownsRequest = () =>
      active.current &&
      editorTask.current === task &&
      inspectionRequest.current === controller;
    try {
      const value = await request<unknown>("/me/resources/inspect", {
        method: "POST",
        body: JSON.stringify(source),
        signal: controller.signal,
      });
      if (!ownsRequest()) return;
      if (!validInspection(value, source.format))
        throw new Error("无法确认规则文件检查结果。原有输入已保留，请重新读取文件。");
      setInspections((prev) => ({ ...prev, [idx]: value }));
      const latestFormats = ((form.getFieldValue("formats") as FormatDraft[] | undefined) ?? []).map(
        (item, i) =>
          i === idx
            ? {
                ...item,
                digest: value.digest,
                ...(isSingBoxFormat(item.format) ? { formatVersion: value.formatVersion } : {}),
              }
            : item,
      );
      form.setFieldsValue({ formats: latestFormats });
    } catch (error) {
      if (ownsRequest() && error instanceof Error) {
        failureFocus.current = { error, task, focusOwner };
        setInspectionError(error);
      }
    } finally {
      if (ownsRequest()) {
        inspectionRequest.current = null;
        setInspectingIdx(null);
      }
    }
  };

  const edit = (
    resource?: RuleResource,
    opts?: { scope?: "personal" | "shared"; asOverride?: boolean },
  ) => {
    const scope = opts?.scope ?? "personal";
    if (resource && scope === "personal" && !opts?.asOverride && !inventoryReady) return;
    if (
      scope === "personal" &&
      !opts?.asOverride &&
      (hasAcceptedRuleVersion(resource) || hasRuleLocation(resource, "local"))
    ) {
      startImport(resource);
      return;
    }
    editorTask.current = {};
    setEditorTargetScope(scope);
    setEditorIdentity(newID("resource-task"));
    cancelInspection();
    setFormatValidationError(null);
    setCurrent(opts?.asOverride ? null : resource || null);
    const freshFallbackId = resource?.id || newID("resource");
    fallbackSlugId.current = freshFallbackId;
    setIdManuallyEdited(!!resource);
    setIntervalPreset(
      resource ? intervalPresetFor(resource.intervalSeconds) : "86400",
    );
    form.resetFields();
    form.setFieldsValue(
      resource
        ? {
            ...resource,
            visibility: "public",
            formats:
              resource.formats?.length > 0
                ? resource.formats.map((f) => ({ ...f }))
                : [defaultFormatEntry()],
          }
        : {
            id: freshFallbackId,
            visibility: "public",
            updatePolicy: "follow",
            intervalSeconds: 86400,
            formats: [defaultFormatEntry()],
          },
    );
    setBaseline(draftSnapshot(form.getFieldsValue(true)));
    setInspections({});
    mutation.reset();
    setOpen(true);
  };

  useActionTarget(
    "resources",
    "resource",
    query.data,
    inventoryReady && !open && !importing && !refresh.isPending,
    (resource) => {
      edit(resource);
    },
  );

  const close = () => {
    if (submitting.current || mutation.isPending || confirming) return;
    const task = editorTask.current;
    const finish = () => {
      if (!active.current || !task || editorTask.current !== task) return;
      cancelInspection();
      setFormatValidationError(null);
      editorTask.current = null;
      setOpen(false);
      setBaseline("");
      setEditorIdentity("closed");
    };
    if (!hasChanges()) return finish();
    confirm(
      {
        title: "放弃未保存的规则资源修改？",
        description: "当前填写的公开引用尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
        contentProps: { onFocusCapture: revealFocusedModalAction },
      },
      finish,
    );
  };

  return (
    <>
      <PageHeader
        title="规则资源"
        description="统一管理可在多条分流策略中复用的远程规则集（.mrs / .srs / .list）与离线规则文件。"
        action={
          <div className="flex flex-wrap items-center gap-2">
            <ActionButton onClick={() => startImport()} variant="outline">
              导入规则文件
            </ActionButton>
            {isAdmin && (
              <ActionButton
                onClick={() => edit(undefined, { scope: "shared" })}
                variant="outline"
              >
                添加共享规则
              </ActionButton>
            )}
            <ActionButton
              leadingIcon={<Plus aria-hidden="true" />}
              onClick={() => edit()}
              variant="default"
            >
              添加公开引用
            </ActionButton>
          </div>
        }
      />
      <ErrorNotice error={refreshDecisionOpen ? null : refresh.error} />
      {inventoryKnown && query.isError && (
        <Notice
          tone="error"
          title="暂时无法加载规则资源"
          action={
            <ActionButton
              onClick={() => void query.refetch({ cancelRefetch: false })}
              pending={query.isFetching}
              keepFocusableWhilePending
              variant="outline"
            >
              重试规则资源
            </ActionButton>
          }
        >
          <p>{query.error.message}</p>
          <p>显示上次读取的规则资源，请重试以检查最新状态。</p>
        </Notice>
      )}
      {inventoryKnown && (query.isFetching || query.isPaused) && (
        <p role="status" className="text-sm text-muted-foreground">
          {query.isPaused ? "等待网络连接后刷新规则资源。" : "正在刷新规则资源…"}
        </p>
      )}
      <QueryState
        loading={query.isPending}
        paused={query.isPaused}
        loadingLayout="table"
        error={inventoryKnown ? null : query.error}
        retry={() => query.refetch()}
      >
        <Section variant="plain">
          {allUnifiedResources.length > 0 && (
            <ResourceToolbar
              label="规则资源列表工具栏"
              search={
                <SearchField
                  ref={searchInput}
                  type="search"
                  aria-label="搜索规则资源"
                  placeholder="搜索名称、ID、格式或 URL"
                  value={search}
                  onValueChange={(value) => {
                    setSearch(value);
                    setPage(1);
                  }}
                />
              }
              filters={
                <QuickFilters
                  label="筛选规则资源"
                  value={resourceFilter}
                  onValueChange={(value) => {
                    setResourceFilter(value);
                    setPage(1);
                  }}
                  options={[
                    { value: "all", label: "全部", count: allUnifiedResources.length },
                    ...(sharedItems.length > 0 || personalItems.length > 0
                      ? sharedItems.length > 0
                        ? [
                            { value: "personal" as const, label: "个人规则", count: personalItems.length },
                            { value: "shared" as const, label: "平台共享", count: sharedItems.length },
                          ]
                        : []
                      : []),
                    { value: "failed", label: "刷新失败", count: failedResources.length },
                  ]}
                />
              }
            />
          )}
          {!allUnifiedResources.length ? (
            inventoryReady ? (
              <EmptyState
                icon={<FileText aria-hidden="true" />}
                title="暂无规则资源"
                description="维护可在多条分流规则中复用的域名、IP 网段与复合规则集。"
                points={[
                  "导入规则文件：校验并保存为私有副本，随订阅配置包导出供客户端离线读取",
                  "添加公开引用：保存公开 HTTPS 规则集链接，由客户端按周期自行更新",
                ]}
              />
            ) : null
          ) : !visibleResources.length ? (
            inventoryReady ? (
              <EmptyState
                title={
                  searchTerm
                    ? "没有符合条件的规则资源"
                    : resourceFilter === "personal"
                      ? "暂无个人自定义规则资源"
                      : "没有刷新失败的规则资源"
                }
                action={
                  <ActionButton
                    variant="outline"
                    onClick={() => {
                      setResourceFilter("all");
                      setSearch("");
                      setPage(1);
                      searchInput.current?.focus();
                    }}
                  >
                    {searchTerm ? "清除筛选" : "查看全部"}
                  </ActionButton>
                }
              />
            ) : null
          ) : (
            <DataTable
              page={page}
              onPageChange={setPage}
              count={{
                total: allUnifiedResources.length,
                unit: "项规则资源",
                filtered: !!searchTerm || resourceFilter !== "all",
              }}
              rowKey={(r) => `${r._scope}:${r.id}`}
              rows={visibleResources}
              className="[&_tbody_td]:align-top"
              columns={[
                {
                  title: "资源",
                  render: (_, r) => {
                    const primaryUrl = r.formats?.find((f) => f.url)?.url;
                    const canOpen = r._scope === "personal" ? inventoryReady : isAdmin;
                    return (
                      <div className="min-w-0 space-y-1">
                        <div className="flex flex-wrap items-center gap-2">
                          {canOpen ? (
                            <button
                              type="button"
                              className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none hover:text-primary focus-visible:ring-2 focus-visible:ring-ring"
                              onClick={() =>
                                edit(r, { scope: r._scope })
                              }
                            >
                              {r.name || r.id}
                            </button>
                          ) : (
                            <span className="text-sm font-medium text-foreground">
                              {r.name || r.id}
                            </span>
                          )}
                          <span className="font-mono text-xs text-muted-foreground">
                            {r.id}
                          </span>
                          {r._scope === "shared" ? (
                            <Badge variant="secondary" className="text-[11px] font-normal">
                              平台共享
                            </Badge>
                          ) : r._overridesShared ? (
                            <Badge variant="outline" className="border-primary/30 bg-primary/5 text-[11px] font-normal text-primary">
                              个人覆盖
                            </Badge>
                          ) : null}
                        </div>
                        {primaryUrl && (
                          <p className="max-w-md truncate font-mono text-xs text-muted-foreground" title={primaryUrl}>
                            {primaryUrl}
                          </p>
                        )}
                      </div>
                    );
                  },
                },
                {
                  title: "支持格式",
                  render: (_, r) => (
                    <div className="flex flex-wrap items-center gap-1.5">
                      {(r.formats || []).map((f) => (
                        <Badge
                          key={f.format}
                          variant="outline"
                          className="font-mono text-[11px] uppercase"
                          title={f.url || f.path || f.format}
                        >
                          {f.format}
                        </Badge>
                      ))}
                    </div>
                  ),
                },
                {
                  title: "更新策略",
                  className: "hidden sm:table-cell",
                  render: (_, r) =>
                    r.updatePolicy === "pinned" ? "固定版本" : "跟随更新",
                },
                {
                  title: "加载方式",
                  className: "hidden md:table-cell min-w-48",
                  render: (_, r) =>
                    hasAcceptedRuleVersion(r) ? (
                      <div className="max-w-80 whitespace-normal wrap-anywhere">
                        <Badge variant="secondary">随配置打包</Badge>
                        <small className="ml-2 text-xs text-muted-foreground">
                          {bytesLabel(primaryRuleFormat(r)?.sizeBytes)}
                        </small>
                        {r.refreshStatus === "failed" && (
                          <p
                            id={refreshFailureId(r)}
                            className="mt-1.5 text-destructive"
                          >
                            <span className="font-medium">刷新失败</span>
                            ，已保留旧版文件。新发布前请重试或替换。
                          </p>
                        )}
                      </div>
                    ) : (
                      <Badge variant="secondary">公开远程引用</Badge>
                    ),
                },
                {
                  title: "操作",
                  align: "right",
                  render: (_, r) =>
                    r._scope === "shared" ? (
                      <TableRowActions name={r.name || r.id}>
                        <ActionButton
                          variant="ghost"
                          size="sm"
                          onClick={() =>
                            edit(r, { scope: "personal", asOverride: true })
                          }
                        >
                          自定义覆盖
                        </ActionButton>
                        {isAdmin && (
                          <RowActionMenu
                            name={r.name || r.id}
                            disabled={deleteShared.isPending}
                            actions={[
                              {
                                label: "编辑共享规则",
                                icon: <Pencil aria-hidden="true" />,
                                run: () => edit(r, { scope: "shared" }),
                              },
                              {
                                label: "删除共享规则",
                                icon: <Trash2 aria-hidden="true" />,
                                disabled: deleteShared.isPending,
                                run: () =>
                                  confirmRefresh({
                                    title: `删除平台共享规则资源「${r.name || r.id}」？`,
                                    description:
                                      "删除后，依赖此槽位的分流模板将无法自动绑定该共享规则。",
                                    confirmLabel: "删除",
                                    cancelLabel: "取消",
                                    onConfirm: () => deleteShared.mutateAsync(r.id),
                                  }),
                              },
                            ]}
                          />
                        )}
                      </TableRowActions>
                    ) : (
                      <TableRowActions name={r.name || r.id}>
                        {refreshFailureId(r) && (
                          <span
                            aria-hidden="true"
                            className="hidden basis-full text-right text-xs font-medium text-destructive group-data-[overflow=true]/table:block"
                          >
                            刷新失败
                          </span>
                        )}
                        <ActionButton
                          onClick={() => edit(r)}
                          disabled={!inventoryReady}
                          variant="ghost"
                          leadingIcon={<Pencil aria-hidden="true" />}
                          aria-describedby={refreshFailureId(r)}
                        >
                          {hasAcceptedRuleVersion(r) ? "替换文件" : "编辑"}
                        </ActionButton>
                        {r.canRefresh && (
                          <RowActionMenu
                            name={r.name || r.id}
                            disabled={!inventoryReady}
                            actions={[
                              {
                                label: "刷新文件",
                                icon: <RefreshCw aria-hidden="true" />,
                                describedBy: refreshFailureId(r),
                                disabled:
                                  refresh.isPending && refresh.variables === r.id,
                                run: () => {
                                  if (!inventoryReady) return;
                                  setRefreshDecisionOpen(true);
                                  confirmRefresh({
                                    title: `重新拉取并保存「${r.name || r.id}」的远程规则文件？`,
                                    description:
                                      "固定版本会检查原校验值；失败保留原文件，并阻止基于失败刷新状态的新发布。已发布配置包不改变。",
                                    confirmLabel: "拉取并保存",
                                    cancelLabel: "取消",
                                    onConfirm: () => refresh.mutateAsync(r.id),
                                    onClosed: () => setRefreshDecisionOpen(false),
                                  });
                                },
                              },
                            ]}
                          />
                        )}
                      </TableRowActions>
                    ),
                },
              ]}
              minWidth={560}
            />
          )}
        </Section>
      </QueryState>
      {importing && (
        <RuleFileImport
          key={importing.identity}
          initial={importing.initial}
          onClose={() =>
            setImporting((current) => (current === importing ? null : current))
          }
        />
      )}
      <TaskDialog
        title={editorTargetScope === "shared" ? (current ? "编辑平台共享规则" : "添加平台共享规则") : current ? "编辑公开规则引用" : "添加公开规则引用"}
        open={open}
        footer={
          <div className="space-y-3">
            <p
              id={`${formId}-delivery-disclosure`}
              className="text-sm text-muted-foreground"
            >
              客户端拉取订阅时将直接访问此远程地址。请仅引用公开且不含敏感信息的规则集。
            </p>
            <div className="form-footer flex flex-wrap items-center justify-end gap-2">
              <ActionButton
                onClick={close}
                disabled={mutation.isPending || !open}
                variant="outline"
              >
                取消
              </ActionButton>
              <ActionButton
                ref={submitButton}
                keepFocusableWhilePending
                type="submit"
                form={formId}
                disabled={!open || inspecting}
                aria-label="保存公开引用"
                aria-describedby={`${formId}-delivery-disclosure`}
                aria-busy={mutation.isPending}
                variant="default"
                pending={!!mutation.isPending}
              >
                保存公开引用
              </ActionButton>
            </div>
          </div>
        }
        onOpenChange={(nextOpen) => {
          if (!nextOpen) close();
        }}
        pending={mutation.isPending}
        size="lg"
      >
        <AppForm
          className="space-y-5"
          form={form}
          submitErrorFocusOwner={open ? editorTask.current : null}
          id={formId}
          name={formId}
          disabled={mutation.isPending}
          onFinish={(v) => {
            const task = editorTask.current;
            if (
              !active.current ||
              !open ||
              !task ||
              submitting.current ||
              mutation.isPending ||
              confirming ||
              inspectionRequest.current
            )
              return;
            const intervalSeconds = resourceInteger(
              v.intervalSeconds,
              60,
              2592000,
            );
            if (intervalSeconds === undefined) return;

            const rawFormats: FormatDraft[] =
              (v.formats as FormatDraft[] | undefined) ??
              (form.getFieldValue("formats") as FormatDraft[] | undefined) ??
              [];
            if (rawFormats.length === 0) {
              setFormatValidationError("请至少保留一种规则格式");
              return;
            }
            const updatePolicy =
              v.updatePolicy ||
              form.getFieldValue("updatePolicy") ||
              current?.updatePolicy ||
              "follow";
            const seen = new Set<string>();
            const normalizedFormats: RuleResourceFormat[] = [];
            for (let i = 0; i < rawFormats.length; i++) {
              const item = rawFormats[i];
              if (!item.format) {
                setFormatValidationError(`第 ${i + 1} 项缺少文件格式`);
                return;
              }
              if (seen.has(item.format)) {
                setFormatValidationError(`格式 ${item.format} 重复，请保留唯一项`);
                return;
              }
              seen.add(item.format);
              const url = (item.url || "").trim();
              if (!HTTPS_URL_PATTERN.test(url)) {
                setFormatValidationError(`第 ${i + 1} 项（${item.format}）需要填写不含凭据的 HTTPS 地址`);
                return;
              }
              const rawRevision = (item.revision || "").trim();
              const revision =
                rawRevision || (updatePolicy === "follow" ? "follow" : "");
              if (!revision) {
                setFormatValidationError(`第 ${i + 1} 项（${item.format}）需要填写版本标识`);
                return;
              }
              const rawDigest = (item.digest || "").trim();
              if ((updatePolicy !== "follow" || rawDigest !== "") && !DIGEST_PATTERN.test(rawDigest)) {
                setFormatValidationError(
                  `第 ${i + 1} 项（${item.format}）需要 64 位十六进制 SHA-256 校验值`,
                );
                return;
              }
              const digest = rawDigest
                ? rawDigest.toLowerCase().startsWith("sha256:")
                  ? rawDigest.toLowerCase()
                  : `sha256:${rawDigest.toLowerCase()}`
                : "";
              let formatVersion: number | undefined;
              if (isSingBoxFormat(item.format)) {
                formatVersion = resourceInteger(item.formatVersion, 1, 5);
                if (formatVersion === undefined) {
                  setFormatValidationError(
                    `第 ${i + 1} 项（${item.format}）的 sing-box 规则格式版本需为 1 到 5 的整数`,
                  );
                  return;
                }
              }
              normalizedFormats.push({
                format: item.format,
                location: "remote",
                url,
                revision,
                digest,
                ...(isSingBoxFormat(item.format) ? { formatVersion } : {}),
                ...(isMihomoFormat(item.format) && item.behavior
                  ? {
                      behavior:
                        item.format === "mrs" && item.behavior === "classical"
                          ? "domain"
                          : item.behavior,
                    }
                  : {}),
              });
            }

            setFormatValidationError(null);
            const value = ruleResourceReference({
              ...current,
              id: current?.id || v.id || form.getFieldValue("id"),
              name: v.name,
              visibility: "public",
              updatePolicy: v.updatePolicy || "follow",
              intervalSeconds,
              formats: normalizedFormats,
            });
            submitting.current = task;
            const submit = submitButton.current;
            if (
              submit?.form?.contains(document.activeElement) &&
              !submit.closest('[inert], [aria-hidden="true"]')
            )
              submit.focus();
            mutation.mutate({
              value: structuredClone(value),
              isNew: !current,
              scope: editorTargetScope,
              task,
            });
          }}
        >
          <button
            type="submit"
            hidden
            tabIndex={-1}
            aria-hidden="true"
            disabled={mutation.isPending || inspecting || !open}
          />
          <ErrorNotice
            error={
              mutation.error ||
              inspectionError ||
              (formatValidationError ? new Error(formatValidationError) : null)
            }
            focusRef={errorFocus}
            presentation={
              privateAddressFailure
                ? {
                    title: "无法读取此规则文件地址",
                    recovery:
                      "该地址不是允许读取的公开地址。当前输入已保留。请改用公开 HTTPS 地址，或取消后选择“导入规则文件”上传本地文件。",
                    detailsLabel: "查看检查详情",
                  }
                : undefined
            }
          />
          <div className="form-grid grid gap-4 sm:grid-cols-2 [&>label]:grid [&>label]:gap-2 [&>label]:text-sm">
            <AppField
              name="name"
              label="资源名称"
              rules={[{ required: true, message: "给规则资源起一个名称" }]}
            >
              <Input
                placeholder="例如：常用网站规则"
                onChange={(event) => {
                  const nextName = event.target.value;
                  form.setFieldValue("name", nextName);
                  if (!current && !idManuallyEdited) {
                    form.setFieldValue(
                      "id",
                      slugifyResourceId(nextName, fallbackSlugId.current),
                    );
                  }
                }}
              />
            </AppField>
            <AppField
              name="id"
              label="资源标识"
              description={!current ? "根据名称自动生成，也可手动修改" : undefined}
              rules={[
                { required: true, message: "请输入资源标识" },
                {
                  pattern: /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/,
                  message: "仅支持字母、数字、下划线与连字符",
                },
              ]}
            >
              <Input
                placeholder="例如：geo-cn"
                disabled={!!current || mutation.isPending}
                onChange={(event) => {
                  setIdManuallyEdited(true);
                  form.setFieldValue("id", event.target.value);
                }}
              />
            </AppField>
            <AppField
              name="updatePolicy"
              label="更新策略"
              trigger="onValueChange"
            >
              <ChoiceSelect
                options={[
                  { value: "follow", label: "跟随远程更新" },
                  { value: "pinned", label: "固定版本" },
                ]}
              />
            </AppField>
            <div className="grid gap-2">
              <AppField
                name="intervalSeconds"
                label="客户端更新间隔（秒）"
                description="单位为秒（60–2592000），也可点击下方快捷周期填入"
                required
                rules={[integerRule(60, 2592000)]}
                trigger="onValueChange"
              >
                <ResourceIntegerInput min={60} max={2592000} />
              </AppField>
              <div className="flex flex-wrap items-center gap-1.5">
                {INTERVAL_PRESETS.filter((p) => p.value !== "custom").map((preset) => (
                  <button
                    key={preset.value}
                    type="button"
                    onClick={() => {
                      setIntervalPreset(preset.value);
                      form.setFieldValue("intervalSeconds", Number(preset.value));
                    }}
                    className={`rounded-md border px-2.5 py-1 text-xs transition-colors ${String(form.getFieldValue("intervalSeconds") ?? "") === preset.value || intervalPreset === preset.value ? "border-primary/40 bg-primary/10 font-medium text-primary" : "bg-background text-muted-foreground hover:bg-muted/50"}`}
                  >
                    {preset.label}
                  </button>
                ))}
              </div>
            </div>
          </div>

          <div className="space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h3 className="text-sm font-medium">规则格式与来源</h3>
                <p className="text-xs text-muted-foreground">
                  同一规则资源可原生提供多种客户端格式（如 Mihomo .mrs 与 sing-box .srs），渲染时按目标客户端自动匹配。
                </p>
              </div>
              <ActionButton
                size="sm"
                variant="outline"
                className="h-8 min-h-8 whitespace-nowrap"
                disabled={formats.length >= FORMAT_OPTIONS.length || mutation.isPending}
                leadingIcon={<Plus aria-hidden="true" className="size-3.5" />}
                onClick={() => {
                  updateFormats((prev) => [
                    ...prev,
                    defaultFormatEntry(nextUnusedFormat(prev)),
                  ]);
                }}
              >
                添加格式
              </ActionButton>
            </div>

            <div className="space-y-3">
              {formats.map((entry, idx) => {
                const entryInspection = inspections[idx];
                const isInspectingThis = inspectingIdx === idx;
                return (
                  <div
                    key={idx}
                    className="space-y-3 rounded-lg border bg-muted/20 p-3"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <span className="text-xs font-medium text-muted-foreground">
                        格式 #{idx + 1}
                      </span>
                      {formats.length > 1 && (
                        <ActionButton
                          aria-label={`移除格式 ${idx + 1}`}
                          variant="ghost"
                          size="sm"
                          className="h-7 min-h-7 px-2 text-xs text-muted-foreground hover:text-destructive"
                          leadingIcon={<Trash2 aria-hidden="true" className="size-3.5" />}
                          disabled={mutation.isPending || inspecting}
                          onClick={() => {
                            cancelInspection();
                            setInspections({});
                            updateFormats((prev) => prev.filter((_, i) => i !== idx));
                          }}
                        >
                          移除
                        </ActionButton>
                      )}
                    </div>

                    <div className="grid gap-3 sm:grid-cols-2">
                      <label className="grid gap-1.5 text-sm">
                        <span className="font-medium">文件格式</span>
                        <ChoiceSelect
                          aria-label={`格式 ${idx + 1} 文件格式`}
                          value={entry.format}
                          options={FORMAT_OPTIONS.map((opt) => ({
                            value: opt.value,
                            label: opt.label,
                          }))}
                          onValueChange={(nextFmt) => {
                            if (!nextFmt) return;
                            cancelInspection();
                            setInspections((prev) => {
                              const copy = { ...prev };
                              delete copy[idx];
                              return copy;
                            });
                            updateFormats((prev) =>
                              prev.map((item, i) =>
                                i === idx
                                  ? {
                                      ...item,
                                      format: nextFmt,
                                      digest: "",
                                      formatVersion: isSingBoxFormat(nextFmt)
                                        ? item.formatVersion || 3
                                        : undefined,
                                      behavior: isMihomoFormat(nextFmt)
                                        ? nextFmt === "mrs" &&
                                          item.behavior === "classical"
                                          ? "domain"
                                          : item.behavior || "domain"
                                        : undefined,
                                    }
                                  : item,
                              ),
                            );
                          }}
                        />
                      </label>

                      {isMihomoFormat(entry.format) ? (
                        <label className="grid gap-1.5 text-sm">
                          <span className="font-medium">匹配内容</span>
                          <ChoiceSelect
                            aria-label={`格式 ${idx + 1} 匹配内容`}
                            value={entry.behavior || "domain"}
                            options={
                              entry.format === "mrs"
                                ? [
                                    { value: "domain", label: "域名" },
                                    { value: "ipcidr", label: "IP 网段" },
                                  ]
                                : [
                                    { value: "domain", label: "域名" },
                                    { value: "ipcidr", label: "IP 网段" },
                                    { value: "classical", label: "复合规则" },
                                  ]
                            }
                            onValueChange={(behavior) => {
                              if (!behavior) return;
                              updateFormats((prev) =>
                                prev.map((item, i) =>
                                  i === idx ? { ...item, behavior } : item,
                                ),
                              );
                            }}
                          />
                        </label>
                      ) : (
                        <label className="grid gap-1.5 text-sm">
                          <span className="font-medium">sing-box 规则格式版本</span>
                          <ResourceIntegerInput
                            aria-label={`格式 ${idx + 1} sing-box 规则格式版本`}
                            min={1}
                            max={5}
                            value={entry.formatVersion ?? 3}
                            onValueChange={(raw) => {
                              cancelInspection();
                              updateFormats((prev) =>
                                prev.map((item, i) =>
                                  i === idx ? { ...item, formatVersion: raw } : item,
                                ),
                              );
                            }}
                          />
                        </label>
                      )}
                    </div>

                    <label className="grid gap-1.5 text-sm">
                      <span className="font-medium">规则文件 URL</span>
                      <Input
                        aria-label={`格式 ${idx + 1} 规则文件 URL`}
                        placeholder="https://…"
                        autoComplete="off"
                        className="font-mono text-xs"
                        value={entry.url ?? ""}
                        onChange={(e) => {
                          const nextUrl = e.target.value;
                          const inferred = inferFormatFromUrl(nextUrl);
                          cancelInspection();
                          setInspections((prev) => {
                            const copy = { ...prev };
                            delete copy[idx];
                            return copy;
                          });
                          updateFormats((prev) =>
                            prev.map((item, i) => {
                              if (i !== idx) return item;
                              if (inferred && inferred !== item.format) {
                                return {
                                  ...item,
                                  url: nextUrl,
                                  digest: "",
                                  format: inferred,
                                  formatVersion: isSingBoxFormat(inferred)
                                    ? item.formatVersion || 3
                                    : undefined,
                                  behavior: isMihomoFormat(inferred)
                                    ? inferred === "mrs" && item.behavior === "classical"
                                      ? "domain"
                                      : item.behavior || "domain"
                                    : undefined,
                                };
                              }
                              return { ...item, url: nextUrl, digest: "" };
                            }),
                          );
                        }}
                      />
                    </label>

                    {isInspectableFormat(entry.format) && (
                      <div className="flex flex-wrap items-center gap-2">
                        <ActionButton
                          leadingIcon={<Search aria-hidden="true" />}
                          onClick={() => void inspectFormat(idx)}
                          variant="outline"
                          size="sm"
                          pending={isInspectingThis}
                          disabled={inspecting && !isInspectingThis}
                          keepFocusableWhilePending
                        >
                          读取文件并计算校验值
                        </ActionButton>
                        {entryInspection && (
                          <span role="status" className="text-xs text-muted-foreground">
                            已读取 {entryInspection.entries} 条记录，共{" "}
                            {bytesLabel(entryInspection.bytes)}。
                          </span>
                        )}
                      </div>
                    )}

                    <details className="rounded-md border bg-background/60 px-3 py-2">
                      <summary className="cursor-pointer text-xs font-medium text-muted-foreground select-none">
                        高级：版本标识与 SHA-256 校验（远程跟随更新时可选）
                      </summary>
                      <div className="mt-2.5 grid gap-3 sm:grid-cols-[140px_minmax(0,1fr)]">
                        <label className="grid gap-1.5 text-sm">
                          <span className="font-medium">版本标识</span>
                          <Input
                            aria-label={`格式 ${idx + 1} 版本标识`}
                            placeholder="默认 follow"
                            value={entry.revision ?? ""}
                            onChange={(e) => {
                              updateFormats((prev) =>
                                prev.map((item, i) =>
                                  i === idx ? { ...item, revision: e.target.value } : item,
                                ),
                              );
                            }}
                          />
                        </label>
                        <label className="grid gap-1.5 text-sm">
                          <span className="font-medium">SHA-256 校验值</span>
                          <Input
                            aria-label={`格式 ${idx + 1} SHA-256 校验值`}
                            placeholder="留空则跳过静态校验；或填写 64 位十六进制"
                            className="font-mono text-xs"
                            value={entry.digest ?? ""}
                            onChange={(e) => {
                              cancelInspection();
                              updateFormats((prev) =>
                                prev.map((item, i) =>
                                  i === idx ? { ...item, digest: e.target.value } : item,
                                ),
                              );
                            }}
                          />
                        </label>
                      </div>
                    </details>
                  </div>
                );
              })}
            </div>
          </div>
        </AppForm>
      </TaskDialog>
    </>
  );
}
