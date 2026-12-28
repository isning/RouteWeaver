import { ItemCount } from "@/ui-patterns/item-count";
import { ResourceToolbar, SearchField, ToolbarFilter } from "@/ui-patterns/resource-toolbar";
import { NumericInput } from "@/ui-patterns/numeric-input";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import { Tabs, TabsContent, TabsTrigger } from "@/components/ui/tabs";
import { DataTable, TableRowActions } from "./DataTable";
import { Input } from "@/components/ui/input";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { ActionButton } from "@/ui-patterns/actions";
import { toast } from "sonner";
import { useForm, useWatch, AppField, AppForm } from "@/ui-patterns/form";
import { useUnsavedChanges } from "./navigation";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { revealFocusedPolicyModalControl } from "./drawer-control-visibility";
import { useEffect, useId, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { APIError, list, post } from "./api";
import { Gauge } from "lucide-react";
import { EmptyState, ErrorNotice, QueryState, Section, StatusBadge } from "./components";
import { newID } from "./model";
import type { RouteRecord } from "./types";

interface Rate {
  id: string;
  routeId: string;
  micros: number;
  effectiveAt: string;
}

class UnverifiedRateReceipt extends Error {}

const LEASE_HEADROOM_MS = 35_000;
const MINUTE_MS = 60_000;

function toLocalDatetimeInputValue(ms: number): string {
  const d = new Date(ms);
  return new Date(ms - d.getTimezoneOffset() * MINUTE_MS).toISOString().slice(0, 16);
}

function defaultRateEffectiveAt(rates: Rate[], routeId?: string, nowMs = Date.now()): string {
  let candidateMs = Math.ceil((nowMs + LEASE_HEADROOM_MS) / MINUTE_MS) * MINUTE_MS;
  if (routeId) {
    const occupiedMinutes = new Set<number>();
    for (const rate of rates) {
      if (rate.routeId !== routeId) continue;
      const parsed = Date.parse(rate.effectiveAt);
      if (Number.isFinite(parsed)) {
        occupiedMinutes.add(Math.floor(parsed / MINUTE_MS) * MINUTE_MS);
      }
    }
    while (occupiedMinutes.has(candidateMs)) {
      candidateMs += MINUTE_MS;
    }
  }
  return toLocalDatetimeInputValue(candidateMs);
}

function localDateLabel(value?: string) {
  if (!value || value.startsWith("0001")) return "未设置";
  const d = new Date(value);
  if (Number.isNaN(d.getTime())) return "未设置";
  return new Intl.DateTimeFormat("zh-CN", {
    year: "numeric",
    month: "2-digit",
    day: "2-digit",
    hour: "2-digit",
    minute: "2-digit",
    hour12: false,
  }).format(d);
}

// Keep decimal intent until it is proven to be an integer number of micros.
// The existing API contract is 0–1000×, with 1,000,000 micros per unit.
function rateMicros(raw: string): number {
  const match = /^([+-]?)(?:(\d+)(?:\.(\d*))?|\.(\d+))(?:[eE]([+-]?\d+))?$/.exec(raw);
  if (!match) throw new Error("请输入有效倍率");
  const fraction = match[3] ?? match[4] ?? "";
  const digits = ((match[2] ?? "") + fraction).replace(/^0+/, "");
  if (!digits) return 0;
  if (match[1] === "-") throw new Error("倍率范围为 0–1000");
  const significant = digits.replace(/0+$/, "");
  const shift = Number(match[5] ?? 0) - fraction.length + 6 + digits.length - significant.length;
  if (shift < 0) {
    throw new Error("倍率最多支持 6 位小数，请调整后保存");
  }
  // Bound expansion before constructing or converting the integer. Huge
  // exponents cannot allocate huge strings or silently underflow to zero.
  if (!Number.isSafeInteger(shift) || significant.length + shift > 10) {
    throw new Error("倍率范围为 0–1000");
  }
  const micros = Number(significant + "0".repeat(shift));
  if (micros > 1_000_000_000) throw new Error("倍率范围为 0–1000");
  return micros;
}

export function RateSettings({ routes }: { routes: RouteRecord[] }) {
  const [savedRates, setSavedRates] = useState<Rate[]>([]);
  const query = useQuery({
    queryKey: ["rates"],
    queryFn: () => list<Rate>("/rates"),
  });
  // Versions are immutable. An independent list read cannot undo a matching
  // committed receipt, even when that read fails or omits the new version.
  const rates = [...(query.data || [])];
  for (const saved of savedRates) {
    if (!rates.some((rate) => rate.id === saved.id)) rates.push(saved);
  }
  const [activeTab, setActiveTab] = useState<"overview" | "history">("overview");
  const [overviewSearch, setOverviewSearch] = useState("");
  const [overviewPage, setOverviewPage] = useState(1);
  const [search, setSearch] = useState("");
  const [routeFilter, setRouteFilter] = useState<string>();
  const [page, setPage] = useState(1);
  const searchInput = useRef<HTMLInputElement>(null);
  const overviewSearchInput = useRef<HTMLInputElement>(null);
  const routeFilterId = useId();
  const searchTerm = search.trim().toLocaleLowerCase();
  const overviewTerm = overviewSearch.trim().toLocaleLowerCase();

  // Use one visible identity across history, filters and the adjustment picker.
  // Include retained/missing references so a literal name cannot impersonate
  // another route's fallback ID or its disambiguated caption.
  const routeIds = Array.from(
    new Set([
      ...routes.map((route) => route.id),
      ...rates.map((rate) => rate.routeId),
      ...(routeFilter === undefined ? [] : [routeFilter]),
    ]),
  );
  const routeNames = new Map(
    routeIds.map((id) => [id, routes.find((route) => route.id === id)?.name || id]),
  );
  const identities = new Map<string, Set<string>>();
  const identityCaptions = new Set<string>();
  for (const [id, name] of routeNames) {
    const ids = identities.get(name) || new Set<string>();
    ids.add(id);
    identities.set(name, ids);
    identityCaptions.add(`${name}，线路标识：${id}`);
  }
  const routeLabel = (id: string) => {
    const name = routeNames.get(id) || id;
    return (identities.get(name)?.size || 0) > 1 || identityCaptions.has(name)
      ? `${name}，线路标识：${id}`
      : name;
  };

  const [boundaryRevision, setBoundaryRevision] = useState(0);
  const renderedAt = Date.now();
  const nextBoundary = rates.reduce((nearest, rate) => {
    const at = Date.parse(rate.effectiveAt);
    return Number.isFinite(at) && at > renderedAt ? Math.min(nearest, at) : nearest;
  }, Infinity);
  useEffect(() => {
    if (!Number.isFinite(nextBoundary)) return;
    // Select from the same clock snapshot as the labels. If a boundary passes
    // before this effect, queue an immediate refresh rather than dropping it.
    // This only refreshes local labels, without observing backend enforcement.
    const timer = setTimeout(
      () => setBoundaryRevision((value) => value + 1),
      Math.min(Math.max(0, nextBoundary - Date.now()), 2_147_483_647),
    );
    return () => clearTimeout(timer);
  }, [nextBoundary, boundaryRevision]);

  // Compute active and next pending rate per route.
  const ratesByRoute = new Map<string, Rate[]>();
  for (const rate of rates) {
    const listForRoute = ratesByRoute.get(rate.routeId) || [];
    listForRoute.push(rate);
    ratesByRoute.set(rate.routeId, listForRoute);
  }
  const activeRateByRoute = new Map<string, Rate>();
  const pendingRateByRoute = new Map<string, Rate>();
  for (const [rid, routeRates] of ratesByRoute) {
    const sorted = [...routeRates].sort(
      (a, b) => Date.parse(a.effectiveAt) - Date.parse(b.effectiveAt),
    );
    let active: Rate | undefined;
    let pending: Rate | undefined;
    for (const item of sorted) {
      const at = Date.parse(item.effectiveAt);
      if (!Number.isFinite(at)) continue;
      if (at <= renderedAt) {
        active = item;
      } else if (!pending) {
        pending = item;
      }
    }
    if (active) activeRateByRoute.set(rid, active);
    if (pending) pendingRateByRoute.set(rid, pending);
  }

  const overviewRouteIds = Array.from(
    new Set([...routes.map((r) => r.id), ...rates.map((r) => r.routeId)]),
  );
  const overviewRows = overviewRouteIds
    .map((rid) => ({
      routeId: rid,
      label: routeLabel(rid),
      active: activeRateByRoute.get(rid) ?? null,
      pending: pendingRateByRoute.get(rid) ?? null,
      existsInCatalog: routes.some((r) => r.id === rid),
    }))
    .filter((row) => !overviewTerm || row.label.toLocaleLowerCase().includes(overviewTerm));

  useEffect(() => {
    setOverviewPage((current) =>
      Math.min(current, Math.max(1, Math.ceil(overviewRows.length / 10))),
    );
  }, [overviewRows.length]);

  // Filter the confirmed union, never just the last list response.
  const visibleRates = rates.filter(
    (rate) =>
      (routeFilter === undefined || rate.routeId === routeFilter) &&
      routeLabel(rate.routeId).toLocaleLowerCase().includes(searchTerm),
  );
  useEffect(() => {
    if (query.data !== undefined || savedRates.length)
      setPage((current) =>
        Math.min(current, Math.max(1, Math.ceil(visibleRates.length / 6))),
      );
  }, [query.data, savedRates.length, visibleRates.length]);

  const clearFilters = () => {
    setSearch("");
    setRouteFilter(undefined);
    setPage(1);
    searchInput.current?.focus();
  };
  const clearOverviewSearch = () => {
    setOverviewSearch("");
    setOverviewPage(1);
    overviewSearchInput.current?.focus();
  };

  const [open, setOpen] = useState(false);
  const [form] = useForm();
  const client = useQueryClient();
  const message = toast;
  const factorText = useRef("1");
  const [factor, setFactor] = useState("1");
  let exampleFactor: number | null = null;
  try {
    exampleFactor = rateMicros(factor) / 1_000_000;
  } catch {
    // Invalid drafts have no billable example; field validation gives the reason.
  }
  const values = useWatch([], { form, preserve: true });
  const [baseline, setBaseline] = useState<Record<string, unknown> | null>(null);
  const [editorKey, setEditorKey] = useState(0);
  const { confirm, confirming } = useDiscardConfirmation(`rate-${editorKey}`);
  const draft = values ?? form.getFieldsValue(true);
  const changed =
    open &&
    baseline !== null &&
    (factor !== String(baseline.factor) ||
      ["routeId", "factor", "effectiveAt"].some((key) => draft[key] !== baseline[key]));

  useEffect(() => {
    if (!open || !baseline || !draft?.routeId) return;
    if (draft.effectiveAt !== baseline.effectiveAt) return;
    const nextEffectiveAt = defaultRateEffectiveAt(rates, String(draft.routeId));
    if (nextEffectiveAt > String(draft.effectiveAt)) {
      form.setFieldsValue({ effectiveAt: nextEffectiveAt });
    }
  }, [open, baseline, draft?.routeId, draft?.effectiveAt, form, rates]);

  const mutation = useMutation({
    mutationFn: async (values: {
      routeId: string;
      factor: string;
      effectiveAt: string;
    }) => {
      const submitted: Rate = {
        id: newID("rate"),
        routeId: values.routeId,
        micros: rateMicros(values.factor),
        effectiveAt: new Date(values.effectiveAt).toISOString(),
      };
      let saved: Rate;
      try {
        saved = await post<Rate>("/rates", submitted);
      } catch (error) {
        if (error instanceof APIError) {
          if (error.status === 400 || error.status === 409) {
            if (
              error.message ===
              "rate boundary overlaps an issued byte budget; schedule after its expiry or settle active presences first"
            ) {
              throw new APIError(
                "开始时间早于当前活跃连接的流量租约到期时间（约 30 秒），请将开始时间设为至少 1 分钟后重试。",
                error.status,
                error.details,
                error.retryAfterSeconds,
              );
            }
            if (error.message === "duplicate effective boundary") {
              throw new APIError(
                "该线路在此开始时间已存在倍率记录，请选择其他开始时间。",
                error.status,
                error.details,
                error.retryAfterSeconds,
              );
            }
            if (error.message === "rate revisions are immutable") {
              throw new APIError(
                "已保存的倍率版本不可修改，请直接新建更晚生效的倍率记录。",
                error.status,
                error.details,
                error.retryAfterSeconds,
              );
            }
            if (
              error.status === 409 ||
              error.message === "invalid rate revision" ||
              error.message === "invalid JSON request" ||
              error.message === "request must contain one JSON value"
            ) {
              throw error;
            }
          }
          if ([401, 403, 404, 422, 429].includes(error.status)) {
            throw error;
          }
        }
        throw new UnverifiedRateReceipt("保存结果无法确认，请检查倍率记录，避免重复保存。");
      }
      if (
        !saved ||
        saved.id !== submitted.id ||
        saved.routeId !== submitted.routeId ||
        saved.micros !== submitted.micros ||
        Date.parse(saved.effectiveAt) !== Date.parse(submitted.effectiveAt)
      ) {
        throw new UnverifiedRateReceipt("保存结果无法确认，请检查倍率记录，避免重复保存。");
      }
      return saved;
    },
    onSuccess: (saved) => {
      setSavedRates((current) => [
        ...current.filter((rate) => rate.id !== saved.id),
        saved,
      ]);
      client.invalidateQueries({ queryKey: ["rates"] });
      client.invalidateQueries({ queryKey: ["overview"] });
      setOpen(false);
      setBaseline(null);
      message.success("线路倍率版本已保存");
    },
  });

  const needsReceiptCheck = mutation.error instanceof UnverifiedRateReceipt;
  useUnsavedChanges(
    open && (changed || mutation.isPending || needsReceiptCheck),
    needsReceiptCheck
      ? "倍率保存结果尚未检查。离开不会撤销已提交的保存，请返回倍率记录检查，避免重复保存。"
      : undefined,
  );

  const openAdjustDialog = (prefillRouteId?: string, prefillFactor = 1) => {
    if (mutation.isPending || confirming) return;
    setEditorKey((key) => key + 1);
    form.resetFields();
    const initialFactorStr = String(prefillFactor);
    factorText.current = initialFactorStr;
    setFactor(initialFactorStr);
    form.setFieldsValue({
      ...(prefillRouteId ? { routeId: prefillRouteId } : {}),
      factor: prefillFactor,
      effectiveAt: defaultRateEffectiveAt(rates, prefillRouteId),
    });
    setBaseline(form.getFieldsValue(true));
    mutation.reset();
    setOpen(true);
  };

  const close = () => {
    if (mutation.isPending || confirming) return;
    const discard = () => {
      setOpen(false);
      setBaseline(null);
    };
    if (needsReceiptCheck) {
      void query.refetch();
      return discard();
    }
    if (!changed) return discard();
    confirm(
      {
        title: "放弃未保存的倍率调整？",
        description: "当前线路、倍率与开始时间尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
        contentProps: { onFocusCapture: revealFocusedPolicyModalControl },
      },
      discard,
    );
  };

  return (
    <Section
      title="线路扣量倍率"
      variant="plain"
      description={
        <>
          <p>无论直连还是经过中转节点转发，每条线路只按一个总倍率折算额度，途经节点不会重复计费。</p>
          <p>新倍率仅对生效时间之后的流量生效，此前已记账的用量不会重新计算。</p>
        </>
      }
      extra={
        <ActionButton onClick={() => openAdjustDialog()} variant="outline">
          调整倍率
        </ActionButton>
      }
    >
      {query.error && rates.length > 0 && (
        <QueryState error={query.error} retry={() => query.refetch()}>
          {null}
        </QueryState>
      )}
      <QueryState
        loading={query.isPending && rates.length === 0}
        paused={query.isPaused}
        loadingLayout="table"
        error={rates.length === 0 ? query.error : null}
        retry={() => query.refetch()}
      >
        <Tabs
          value={activeTab}
          onValueChange={(value) => {
            if (value === "overview" || value === "history") setActiveTab(value);
          }}
          className="space-y-4"
        >
          <div className="border-b">
            <ScrollableTabsList aria-label="线路倍率视图" variant="line" className="gap-2.5 px-0 sm:gap-5">
              <TabsTrigger value="overview">各线路当前倍率总览</TabsTrigger>
              <TabsTrigger value="history">历史倍率记录</TabsTrigger>
            </ScrollableTabsList>
          </div>

          <TabsContent value="overview" className="mt-0 space-y-4">
            {overviewRouteIds.length ? (
              <>
                <ResourceToolbar
                  label="查找线路倍率"
                  search={
                    <SearchField
                      ref={overviewSearchInput}
                      type="search"
                      aria-label="搜索线路"
                      placeholder="搜索线路"
                      value={overviewSearch}
                      onValueChange={(value) => {
                        setOverviewSearch(value);
                        setOverviewPage(1);
                      }}
                    />
                  }
                />
                <DataTable
                  rowKey="routeId"
                  page={overviewPage}
                  onPageChange={setOverviewPage}
                  count={{
                    total: overviewRouteIds.length,
                    unit: "条线路",
                    filtered: !!overviewTerm,
                  }}
                  rows={overviewRows}
                  columns={[
                    {
                      title: "线路",
                      render: (_, row) => row.label,
                    },
                    {
                      title: "当前倍率",
                      render: (_, row) => (
                        <span className="inline-flex items-center gap-2 tabular-nums">
                          <span className="font-medium">
                            {row.active ? `${row.active.micros / 1_000_000}×` : "1×"}
                          </span>
                          {!row.active && (
                            <span className="text-xs text-muted-foreground">默认</span>
                          )}
                        </span>
                      ),
                    },
                    {
                      title: "生效时间（本机时区）",
                      render: (_, row) =>
                        row.active ? localDateLabel(row.active.effectiveAt) : "默认生效",
                    },
                    {
                      title: "待生效调整",
                      render: (_, row) =>
                        row.pending ? (
                          <div className="flex flex-wrap items-center gap-1.5">
                            <StatusBadge tone="info">待生效</StatusBadge>
                            <span className="text-sm font-medium tabular-nums">
                              {row.pending.micros / 1_000_000}×
                            </span>
                            <span className="text-xs tabular-nums text-muted-foreground">
                              {localDateLabel(row.pending.effectiveAt)}
                            </span>
                          </div>
                        ) : (
                          <span className="text-xs text-muted-foreground">无</span>
                        ),
                    },
                    {
                      title: "操作",
                      align: "right",
                      render: (_, row) => (
                        <TableRowActions name={row.label}>
                          <ActionButton
                            variant="ghost"
                            disabled={!row.existsInCatalog}
                            onClick={() =>
                              openAdjustDialog(
                                row.routeId,
                                row.active ? row.active.micros / 1_000_000 : 1,
                              )
                            }
                          >
                            调整倍率
                          </ActionButton>
                        </TableRowActions>
                      ),
                    },
                  ]}
                  pageSize={10}
                  empty={
                    <EmptyState
                      title="没有匹配的线路"
                      action={
                        <ActionButton variant="outline" onClick={clearOverviewSearch}>
                          清除搜索
                        </ActionButton>
                      }
                    />
                  }
                />
              </>
            ) : (
              <EmptyState
                icon={<Gauge aria-hidden="true" />}
                title="暂无公开线路"
                description="发布公开线路后，未单独设置倍率的线路默认按 1×（实际流量 1:1）扣减额度。"
              />
            )}
          </TabsContent>

          <TabsContent value="history" className="mt-0 space-y-4">
            {rates.length ? (
              <>
                <ResourceToolbar
                  label="查找倍率记录"
                  search={
                    <SearchField
                      ref={searchInput}
                      type="search"
                      aria-label="搜索倍率记录"
                      placeholder="搜索线路"
                      value={search}
                      onValueChange={(value) => {
                        setSearch(value);
                        setPage(1);
                      }}
                    />
                  }
                  filters={
                    <ToolbarFilter label="线路" controlId={routeFilterId}>
                      <ChoiceSelect
                        id={routeFilterId}
                        aria-label="筛选倍率线路"
                        value={routeFilter === undefined ? "all" : `route:${routeFilter}`}
                        options={[
                          { value: "all", label: "全部线路" },
                          ...Array.from(
                            new Set([
                              ...rates.map((rate) => rate.routeId),
                              ...(routeFilter === undefined ? [] : [routeFilter]),
                            ]),
                          ).map((id) => ({ value: `route:${id}`, label: routeLabel(id) })),
                        ]}
                        onValueChange={(value) => {
                          setRouteFilter(value?.startsWith("route:") ? value.slice(6) : undefined);
                          setPage(1);
                        }}
                      />
                    </ToolbarFilter>
                  }
                />
                <DataTable
                  rowKey="id"
                  page={page}
                  onPageChange={setPage}
                  summary={
                    <ItemCount
                      scope={query.data === undefined ? "loaded" : "total"}
                      total={rates.length}
                      matched={
                        searchTerm || routeFilter !== undefined
                          ? visibleRates.length
                          : undefined
                      }
                      unit="条倍率记录"
                    />
                  }
                  rows={[...visibleRates].sort(
                    (a, b) => Date.parse(b.effectiveAt) - Date.parse(a.effectiveAt),
                  )}
                  columns={[
                    {
                      title: "线路",
                      render: (_, r) => routeLabel(r.routeId),
                    },
                    { title: "倍率", render: (_, r) => `${r.micros / 1_000_000}×` },
                    {
                      title: "生效时间（本机时区）",
                      render: (_, r) => localDateLabel(r.effectiveAt),
                    },
                    {
                      title: "状态",
                      render: (_, r) => {
                        const at = Date.parse(r.effectiveAt);
                        if (Number.isFinite(at) && at > renderedAt) {
                          return <StatusBadge tone="info">待生效</StatusBadge>;
                        }
                        if (activeRateByRoute.get(r.routeId)?.id === r.id) {
                          return <StatusBadge tone="success">生效中</StatusBadge>;
                        }
                        return <StatusBadge tone="neutral">已过期</StatusBadge>;
                      },
                    },
                  ]}
                  pageSize={6}
                  empty={
                    <EmptyState
                      title="没有匹配的倍率记录"
                      action={
                        <ActionButton variant="outline" onClick={clearFilters}>
                          清除筛选
                        </ActionButton>
                      }
                    />
                  }
                />
              </>
            ) : searchTerm || routeFilter !== undefined ? (
              <EmptyState
                title="没有匹配的倍率记录"
                action={
                  <ActionButton variant="outline" onClick={clearFilters}>
                    清除筛选
                  </ActionButton>
                }
              />
            ) : (
              <EmptyState
                icon={<Gauge aria-hidden="true" />}
                title="暂无倍率调整记录"
                description="未单独设置倍率的线路默认按 1×（即实际流量 1:1）扣减额度"
              />
            )}
          </TabsContent>
        </Tabs>
      </QueryState>
      <TaskDialog
        title="调整线路扣量倍率"
        pending={mutation.isPending}
        open={open}
        footer={null}
        onOpenChange={(open) => {
          if (!open) close();
        }}
        contentProps={{ onFocusCapture: revealFocusedPolicyModalControl }}
      >
        <AppForm
          form={form}
          disabled={mutation.isPending}
          onFinish={(values) => {
            if (!mutation.isPending && !confirming && !needsReceiptCheck) {
              mutation.mutate({ ...values, factor: factorText.current });
            }
          }}
        >
          <ErrorNotice error={mutation.error} />
          <AppField
            name="routeId"
            label="线路"
            rules={[{ required: true }]}
            trigger="onValueChange"
          >
            <ChoiceSelect
              options={routes.map((r) => ({ value: r.id, label: routeLabel(r.id) }))}
            />
          </AppField>
          <AppField
            name="factor"
            label="整条线路倍率（×）"
            rules={[
              { required: true },
              {
                validator: async () => {
                  if (factorText.current) rateMicros(factorText.current);
                },
              },
            ]}
            trigger="onValueChange"
            validateTrigger="onInputText"
          >
            <NumericInput
              min={0}
              max={1000}
              onInputText={(raw) => {
                factorText.current = raw;
                setFactor(raw);
              }}
            />
          </AppField>
          <p className="rounded-lg border bg-muted/50 p-3 text-sm">
            {exampleFactor === null
              ? "请填写有效倍率后查看扣量示例。"
              : `使用 1 GB 实际流量，扣除 ${exampleFactor} GB 额度。`}
          </p>
          <AppField
            name="effectiveAt"
            label="开始时间（本机时区）"
            rules={[{ required: true }]}
          >
            <Input type="datetime-local" />
          </AppField>
          <p className="muted text-sm leading-relaxed text-muted-foreground">
            保存后会新增一条按时间生效的倍率记录且不可直接修改；如需再次调整，请新建一条更晚生效的记录，已记账流量不受影响。
          </p>
          <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4">
            <ActionButton
              disabled={mutation.isPending}
              onClick={close}
              variant="outline"
            >
              {needsReceiptCheck ? "关闭并检查记录" : "取消"}
            </ActionButton>
            <ActionButton
              type="submit"
              disabled={needsReceiptCheck}
              pending={mutation.isPending}
              variant="default"
            >
              保存倍率版本
            </ActionButton>
          </div>
        </AppForm>
      </TaskDialog>
    </Section>
  );
}
