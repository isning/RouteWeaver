import { ResourceToolbar, SearchField, ToolbarFilter } from "@/ui-patterns/resource-toolbar";
import { DiagnosticProviderInteger } from "./diagnostic-provider-integer";
import { exactDraftInteger } from "./draft-integer";
import { FieldSet, FieldLegend } from "@/components/ui/field";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import { toast } from "sonner";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import { useConfirm } from "@/ui-patterns/confirmations";
import { AppField, AppForm, useForm, useWatch } from "@/ui-patterns/form";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog, TaskSheet } from "@/ui-patterns/task-overlays";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Activity, Globe } from "lucide-react";
import { useEffect, useId, useLayoutEffect, useRef, useState, type ComponentProps } from "react";
import { deleteRecord, list, post } from "./api";
import { EmptyState, ErrorNotice, InlineEmpty, QueryState, Section } from "./components";
import { DataTable } from "./DataTable";
import {
  diagnosticActive,
  diagnosticKindLabel,
  diagnosticStatus,
  type AvailableDiagnosticPath,
  type DiagnosticJob,
  type DiagnosticKind,
  type DiagnosticTarget,
} from "./diagnostics-model";
import { bytesLabel, dateLabel, newID } from "./model";
import { useUnsavedChanges } from "./navigation";
import type { CoreInstance, HostRecord } from "./types";
import { useDiagnosticRequest } from "./useDiagnosticRequest";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
const base = "/admin/diagnostic-jobs";
// A refreshed list may omit a newly accepted job. Keep its confirmed receipt,
// and never replace it with another request that happens to reuse the same ID.
function sameDiagnosticRequest(a: DiagnosticJob, b: DiagnosticJob) {
  return a.id === b.id && a.targetId === b.targetId && a.instanceId === b.instanceId &&
    a.scope.nodeId === b.scope.nodeId && a.scope.instanceId === b.scope.instanceId &&
    a.scope.enrollmentEpoch === b.scope.enrollmentEpoch &&
    a.kind === b.kind && a.maxBytes === b.maxBytes && a.timeoutSeconds === b.timeoutSeconds &&
    (a.pathMode || "node_direct") === (b.pathMode || "node_direct") &&
    a.publishedRouteId === b.publishedRouteId && a.requestedAt === b.requestedAt &&
    a.target.id === b.target.id && a.target.nodeId === b.target.nodeId && a.target.url === b.target.url;
}
export function DiagnosticsPanel({
  host,
  instances,
}: {
  host: HostRecord;
  instances: CoreInstance[];
}) {
  const client = useQueryClient();
  const [receipt, setReceipt] = useState<DiagnosticJob | null>(null);
  const targets = useQuery({
    queryKey: ["diagnostic-targets"],
    queryFn: () => list<DiagnosticTarget>("/admin/diagnostic-targets"),
  });
  const jobs = useQuery({
    queryKey: ["diagnostic-jobs"],
    queryFn: () => list<DiagnosticJob>(base),
    refetchInterval: (q) => {
      const localReceipt = receipt?.scope.nodeId === host.id ? receipt : null;
      const activeReceipt = localReceipt && diagnosticActive(localReceipt.status);
      const activeRows = q.state.data?.some((job) =>
        job.scope.nodeId === host.id && diagnosticActive(job.status) &&
        (!localReceipt || diagnosticActive(localReceipt.status) || !sameDiagnosticRequest(job, localReceipt)));
      return activeReceipt || activeRows ? 5000 : false;
    },
  });
  const refreshJobs = async () => {
    // refetch alone cannot supersede an initial read with no cached data.
    // Cancel its query owner first, so even a late transport response is ignored.
    await client.cancelQueries({ queryKey: ["diagnostic-jobs"], exact: true });
    return jobs.refetch();
  };
  const [creating, setCreating] = useState(false),
    [adding, setAdding] = useState(false),
    [selected, setSelected] = useState<string | null>(null);
  const confirmTargetDelete = useConfirm();
  const [targetDeleteError, setTargetDeleteError] = useState<Error | null>(null);
  const removeTarget = useMutation({
    mutationFn: (id: string) => deleteRecord("admin/diagnostic-targets", id),
    onSuccess: () => {
      setTargetDeleteError(null);
      client.invalidateQueries({ queryKey: ["diagnostic-targets"] });
      toast.success("测试目标已删除");
    },
    onError: (err) => setTargetDeleteError(err instanceof Error ? err : new Error("删除测试目标失败")),
  });
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState<string>();
  const [page, setPage] = useState(1);
  const searchInput = useRef<HTMLInputElement>(null);
  const statusId = useId();
  const receiptListBoundary = useRef<{ data: DiagnosticJob[] | undefined; updatedAt: number }>({ data: undefined, updatedAt: 0 });
  const retainReceipt = (job: DiagnosticJob) => {
    const cached = client.getQueryState<DiagnosticJob[]>(["diagnostic-jobs"]);
    receiptListBoundary.current = { data: cached?.data, updatedAt: cached?.dataUpdatedAt || 0 };
    // A terminal poll may finish while a cancellation POST is in flight.
    // Keep that outcome rather than replacing it with its older acknowledgement.
    const completed = cached?.data?.find((known) => sameDiagnosticRequest(known, job) &&
      ["succeeded", "failed", "cancelled", "not_run"].includes(known.status));
    setReceipt((previous) =>
      previous && sameDiagnosticRequest(previous, job) &&
        ["succeeded", "failed", "cancelled", "not_run"].includes(previous.status)
        ? previous : completed || job);
  };
  const availableTargets = (targets.data || []).filter(
    (t) => t.nodeId === host.id,
  );
  const availableInstances = instances.filter((i) => i.hostId === host.id);
  const listedRows = (jobs.data || []).filter((j) => j.scope.nodeId === host.id);
  const scopedReceipt = receipt?.scope.nodeId === host.id ? receipt : null;
  // Acceptance/reconciliation is newer evidence than the list cached at that
  // moment. Structural sharing can preserve data identity on a successful read,
  // so use both the completed-read timestamp and the captured data identity.
  const listReadAfterReceipt = jobs.dataUpdatedAt > receiptListBoundary.current.updatedAt ||
    jobs.data !== receiptListBoundary.current.data;
  const refreshedReceipt = scopedReceipt && listReadAfterReceipt && listedRows.find((job) =>
    sameDiagnosticRequest(job, scopedReceipt) &&
    // A cancellation acknowledgement cannot regress to queued/running while
    // waiting for a terminal observation, even if the read completes later.
    (scopedReceipt.status !== "cancel_requested" || !["queued", "running"].includes(job.status)) &&
    // The API supplies no ordered observation version. A final result must not
    // become an active job again merely because another list response arrives.
    (!["succeeded", "failed", "cancelled", "not_run"].includes(scopedReceipt.status) || job.status === scopedReceipt.status));
  useEffect(() => {
    if (refreshedReceipt && refreshedReceipt !== receipt) setReceipt(refreshedReceipt);
  }, [refreshedReceipt, receipt]);
  const rows = scopedReceipt
    ? [...listedRows.filter((job) => job.id !== scopedReceipt.id), refreshedReceipt || scopedReceipt]
    : listedRows;
  const selectedJob = rows.find((j) => j.id === selected);
  const retainedReceipt = selected === scopedReceipt?.id && !refreshedReceipt;
  const searchTerm = search.trim().toLowerCase();
  // Discover only after authoritative rows and accepted receipts are merged.
  // Keep selectedJob above based on that full collection, not these visible rows.
  const visibleRows = rows.filter(job => (status === undefined || job.status === status) &&
    [job.target.name, diagnosticKindLabel[job.kind] || job.kind,
      job.pathMode === "managed_route" ? "已应用线路路径" : "服务器直连",
      job.result?.code ?? "",
      job.result?.httpStatus == null ? "" : `HTTP ${job.result.httpStatus}`]
      .some(value => value.toLowerCase().includes(searchTerm)));
  useEffect(() => {
    setPage(current => Math.min(current, Math.max(1, Math.ceil(visibleRows.length / 5))));
  }, [visibleRows.length]);
  const clearFilters = () => {
    setSearch(""); setStatus(undefined); setPage(1); searchInput.current?.focus();
  };
  return (
    <>
      <Section
        className="embedded-section space-y-4"
        variant="plain"
        title="节点连接诊断"
        extra={
          <ActionButton
            onClick={() => setCreating(true)}
            variant="outline"
          >
            新建测试
          </ActionButton>
        }
      >
        <QueryState
          loading={jobs.isPending || targets.isPending}
          paused={jobs.isPaused || targets.isPaused}
          loadingLayout="table"
          error={jobs.error || targets.error}
          retry={() => {
            jobs.refetch();
            targets.refetch();
          }}
        >
          {!availableTargets.length && (
            <EmptyState
              icon={<Globe aria-hidden="true" />}
              title="尚未添加测试目标"
              description="先添加允许探测的 HTTPS 地址，再从服务器测试连通性或吞吐速率。"
              action={
                <ActionButton onClick={() => setAdding(true)} variant="outline">
                  添加测试目标
                </ActionButton>
              }
            />
          )}
          {!!rows.length && <ResourceToolbar label="查找测试记录"
            search={<SearchField ref={searchInput} type="search" aria-label="搜索测试记录"
              placeholder="搜索目标、路径或错误代码" value={search}
              onValueChange={value => { setSearch(value); setPage(1); }} />}
            filters={<ToolbarFilter label="测试状态" controlId={statusId}>
              <ChoiceSelect id={statusId} aria-label="筛选测试状态" searchable={false}
                value={status === undefined ? "all" : `status:${status}`}
                options={[{ value: "all", label: "全部状态" },
                  ...Array.from(new Set([...rows.map(job => job.status), ...(status === undefined ? [] : [status])]))
                    .map(value => ({ value: `status:${value}`, label: diagnosticStatus(value) }))]}
                onValueChange={value => { setStatus(value?.startsWith("status:") ? value.slice(7) : undefined); setPage(1); }} />
            </ToolbarFilter>} />}
          {!!rows.length && (
            <DataTable
              rowKey="id"
              rows={visibleRows}
              page={page} onPageChange={setPage}
              count={{ total: rows.length, unit: "条测试记录", filtered: !!searchTerm || status !== undefined }}
              empty={<EmptyState title="没有匹配的测试记录" action={
                <ActionButton variant="outline" onClick={clearFilters}>清除筛选</ActionButton>
              } />}
              compact
              minWidth={440}
              pageSize={5}
              columns={[
                {
                  title: "测试",
                  render: (_, j) => (
                    <>
                      <strong>
                        <span className="block">
                          {diagnosticKindLabel[j.kind]}
                        </span>{" "}
                        <span className="block font-normal">
                          {j.target.name}
                        </span>
                      </strong>
                      <p className="muted text-sm text-muted-foreground">
                        {j.pathMode === "managed_route"
                          ? "已应用线路路径"
                          : "服务器直连"}
                        <span className="block">
                          {dateLabel(j.requestedAt)}
                        </span>
                      </p>
                    </>
                  ),
                },
                {
                  title: "结果",
                  render: (_, j) => (
                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <Badge variant="secondary">{diagnosticStatus(j.status)}</Badge>
                      {j.status === "succeeded" && j.result?.status === "succeeded" && (
                        <span className="whitespace-nowrap text-sm text-muted-foreground tabular-nums">
                          {j.kind === "connectivity"
                            ? `${j.result.durationMs} ms`
                            : j.result.bytesPerSecond != null && `${bytesLabel(Math.round(j.result.bytesPerSecond))}/s`}
                        </span>
                      )}
                      {j.status === "failed" && j.result?.status === "failed" && j.result.httpStatus != null && (
                        <span className="whitespace-nowrap text-sm text-muted-foreground tabular-nums">
                          HTTP {j.result.httpStatus}
                        </span>
                      )}
                    </div>
                  ),
                },
                {
                  title: "操作",
                  align: "right",
                  render: (_, j) => (
                    <ActionButton
                      onClick={() => setSelected(j.id)}
                      aria-label="查看测试结果"
                      variant="outline"
                      size="sm"
                    >
                      详情
                    </ActionButton>
                  ),
                },
              ]}
            />
          )}
          {!!availableTargets.length && !rows.length && (
            <EmptyState
              icon={<Activity aria-hidden="true" />}
              title="暂无测试记录"
              description="选择测试目标发起探测后，可查看延迟、吞吐速率与流量消耗。"
              action={
                <ActionButton onClick={() => setCreating(true)} variant="default">
                  新建测试
                </ActionButton>
              }
            />
          )}
          <Accordion type="multiple" defaultValue={[]} className="w-full">
            {[
              {
                key: "targets",
                label: (
                  <span className="flex flex-wrap gap-3">
                    <span>授权测试目标</span>{" "}
                    <span className="text-muted-foreground">
                      {availableTargets.length}
                    </span>
                  </span>
                ),
                children: (
                  <>
                    <ErrorNotice error={targetDeleteError} />
                    <ul className="simple-list space-y-2.5 text-sm">
                      {availableTargets.map((t) => (
                        <li
                          key={t.id}
                          className="flex flex-wrap items-start justify-between gap-3 rounded-lg border bg-card/60 px-3.5 py-2.5 transition-colors hover:border-foreground/15"
                        >
                          <div className="min-w-0 space-y-1">
                            <strong className="block font-medium text-foreground">{t.name}</strong>
                            <p className="muted break-all font-mono text-xs text-muted-foreground">
                              {t.url}
                            </p>
                            <small className="block">
                              <span className="flex flex-wrap gap-1.5 pt-0.5">
                                {t.methods.map((m) => (
                                  <Badge key={m} variant="secondary" className="h-5 px-1.5 text-[11px] font-normal">
                                    {diagnosticKindLabel[m]}
                                  </Badge>
                                ))}
                              </span>
                            </small>
                          </div>
                          <ActionButton
                            variant="ghost"
                            size="sm"
                            className="shrink-0 text-destructive hover:bg-destructive/10 hover:text-destructive"
                            aria-label={`删除测试目标 ${t.name}`}
                            disabled={removeTarget.isPending}
                            onClick={() =>
                              confirmTargetDelete({
                                title: `删除测试目标「${t.name}」？`,
                                description: "删除后将无法再选用此目标发起新测试，既有历史测试记录仍会保留。",
                                confirmLabel: "删除目标",
                                cancelLabel: "取消",
                                destructive: true,
                                onConfirm: async () => {
                                  await removeTarget.mutateAsync(t.id);
                                },
                              })
                            }
                          >
                            删除
                          </ActionButton>
                        </li>
                      ))}
                    </ul>
                    <ActionButton
                      onClick={() => setAdding(true)}
                      variant="outline"
                    >
                      添加测试目标
                    </ActionButton>
                    <p className="muted text-sm text-muted-foreground">
                      目标地址固定保存。更换地址请添加新目标，既有测试记录保留。
                    </p>
                  </>
                ),
              },
            ].map((item) => (
              <AccordionItem key={String(item.key)} value={String(item.key)}>
                <AccordionTrigger>{item.label}</AccordionTrigger>
                <AccordionContent>
                  <div className="space-y-4">{item.children}</div>
                </AccordionContent>
              </AccordionItem>
            ))}
          </Accordion>
        </QueryState>
      </Section>
      {adding && (
        <DiagnosticTargetForm host={host} onClose={() => setAdding(false)} />
      )}
      {creating && (
        <DiagnosticStartForm
          targets={availableTargets}
          instances={availableInstances}
          onClose={() => setCreating(false)}
          onCreated={(job) => {
            retainReceipt(job);
            client.invalidateQueries({ queryKey: ["diagnostic-jobs"] });
            setCreating(false);
            setSelected(job.id);
          }}
        />
      )}
      <TaskSheet
        returnFocusFallback={() => searchInput.current}
        bodyProps={{ className: "space-y-5" }}
        title="测试详情"
        open={!!selected}
        onOpenChange={(next) => {
          if (!next) (() => setSelected(null))();
        }}
        size="md"
      >
        {selectedJob && (jobs.isError || jobs.isPaused || jobs.isFetching || retainedReceipt) && <Notice tone={jobs.isError ? "warning" : "info"} role="status">
          {jobs.isError ? "测试状态刷新失败，以下保留上次确认的记录。"
            : jobs.isPaused ? "等待网络连接，以下保留上次确认的记录。"
            : jobs.isFetching ? "正在刷新最新测试状态。以下保留上次确认的记录。"
            : "最新列表尚未确认该次测试的状态，以下保留上次确认的记录。请刷新查看结果。"}
        </Notice>}
        {selected && !selectedJob && (
          <EmptyState
            title="暂时无法显示此测试"
            description={jobs.isFetching ? "正在刷新测试状态，请稍候或重新刷新。"
              : jobs.isPaused ? "等待网络连接，暂时无法加载测试状态。"
              : jobs.isError ? "读取测试状态失败，请刷新结果重试。"
              : "当前列表中未找到此测试，不能据此判断测试已结束。请刷新查看结果。"}
            action={<ActionButton variant="outline" onClick={() => { void refreshJobs(); }}>刷新结果</ActionButton>}
          />
        )}
        {selectedJob && (
          <DiagnosticResult key={selectedJob.id} job={selectedJob} onCancelled={retainReceipt} refresh={() => { void refreshJobs(); }} />
        )}
      </TaskSheet>
    </>
  );
}
export function DiagnosticResult({
  job,
  refresh,
  onCancelled,
}: {
  job: DiagnosticJob;
  refresh: () => void;
  onCancelled?: (job: DiagnosticJob) => void;
}) {
  const confirm = useConfirm();
  const cancel = useMutation({
    mutationFn: async (requested: DiagnosticJob) => {
      const accepted = await post<DiagnosticJob>(`${base}/${requested.id}/cancel`, {});
      if (!sameDiagnosticRequest(accepted, requested)) {
        throw new Error("取消响应与当前测试不匹配。请刷新查看结果。");
      }
      return accepted;
    },
    onSuccess: (accepted) => {
      onCancelled?.(accepted);
      refresh();
    },
  });
  const result = job.result;
  return (
    <>
      <ErrorNotice error={cancel.error} />
      <div className="section-heading flex flex-wrap items-start justify-between gap-3 mb-4">
        <h3 className="text-sm font-semibold">
          <span className="block">{diagnosticKindLabel[job.kind]}</span>{" "}
          <span className="mt-1 block font-normal text-muted-foreground">
            {job.target.name}
          </span>
        </h3>
        <Badge variant="secondary">{diagnosticStatus(job.status)}</Badge>
      </div>
      <p className="inline-note break-words rounded-md bg-muted p-3 text-sm text-muted-foreground">
        测试路径：
        {job.pathMode === "managed_route"
          ? "入口核心 → 已配置中转/出口 → 测试目标"
          : "服务器 → 测试目标（直连出站）"}
      </p>
      {job.pathMode === "managed_route" && (
        <p className="muted text-sm leading-relaxed text-muted-foreground">
          本次仅测试服务器间已应用的连接路径，不包含公开入口 TLS 与客户端接入认证。测试流量不扣减用户套餐额度，但途经各台服务器的网卡与供应商实际流量仍会增加。
        </p>
      )}
      <p className="break-all text-sm">
        <span className="block">
          传输方向：
          {job.kind === "download" ? "目标 → 服务器" : "服务器 → 目标"}
        </span>{" "}
        <span className="block">{job.target.url}</span>
      </p>
      <p>
        <span className="block">提交于 {dateLabel(job.requestedAt)}</span>{" "}
        <span className="block">最长 {job.timeoutSeconds} 秒</span>
      </p>
      {job.kind === "connectivity" && result?.status === "succeeded" && (
        <div className="observation-metric space-y-1 [&_strong]:block [&_strong]:text-xl">
          <span>请求耗时</span>
          <strong>{result.durationMs} ms</strong>
        </div>
      )}
      {result?.status === "succeeded" && result.bytesPerSecond != null && (
        <div className="observation-metric space-y-1 [&_strong]:block [&_strong]:text-xl">
          <span>测试传输速率</span>
          <strong>{bytesLabel(Math.round(result.bytesPerSecond))}/s</strong>
        </div>
      )}
      {result?.costKnown ? (
        <p>
          实际传输数据：发送 {bytesLabel(result.bytesSent)}，接收{" "}
          {bytesLabel(result.bytesReceived)}。
        </p>
      ) : (
        <p>
          {diagnosticActive(job.status)
            ? "测试计量尚未返回。"
            : "未收到完整计量，不能认定没有产生流量。"}
        </p>
      )}
      {job.kind === "upload" && result?.status === "succeeded" && (
        <p className="muted text-sm text-muted-foreground">
          上传结果确认本地请求发送和目标响应完成，不代表接收端已持久保存内容。
        </p>
      )}
      {result && (result.action || (result.status === "failed" && result.code)) && (
        <Notice
          tone={result.status === "failed" ? "error" : result.status === "succeeded" ? "info" : "warning"}
          title={result.action || diagnosticStatus(result.status)}
        >
          {result.status === "failed" && (
            <span className="flex flex-wrap gap-x-3 gap-y-1">
              {result.code && <code>{result.code}</code>}
              {result.httpStatus != null && <span>HTTP {result.httpStatus}</span>}
            </span>
          )}
        </Notice>
      )}
      <p className="muted text-sm leading-relaxed text-muted-foreground">
        {job.kind === "connectivity"
          ? "连通性测试仅发送 HEAD 请求，不下载测试正文。"
          : `单次测试数据上限为 ${bytesLabel(job.estimatedMaxBytes)}。`}
        此处仅统计单端测试数据量（不含中转转发产生的多机累计流量及协议加密开销），不等同于供应商账单流量。
      </p>
      <div className={"flex flex-wrap items-center gap-2"}>
        <ActionButton onClick={refresh} variant="outline">
          刷新结果
        </ActionButton>
        {diagnosticActive(job.status) && job.status !== "cancel_requested" && (
          <ActionButton
            pending={cancel.isPending}
            onClick={() =>
              confirm({
                title: `取消对「${job.target.name}」的${diagnosticKindLabel[job.kind]}？`,
                description:
                  "节点收到后停止剩余测试。已经产生的流量不会撤销，取消请求不等于已停止。",
                confirmLabel: "请求取消",
                cancelLabel: "继续测试",
                onConfirm: () => cancel.mutateAsync(job).catch(() => {}),
              })
            }
            variant="destructive"
          >
            取消测试
          </ActionButton>
        )}
      </div>
      <Accordion type="multiple" defaultValue={[]} className="w-full">
        {[
          {
            key: "technical",
            label: "\u6267\u884C\u8BB0\u5F55",
            children: (
              <>
                <p>任务：{job.id}</p>
                <p>实例：{job.instanceId}</p>
                {job.managedPath && (
                  <>
                    <p>线路：{job.managedPath.routeId}</p>
                    <p>
                      路径：
                      {job.managedPath.hops
                        .map((h) => h.endpointId)
                        .join(" \u2192 ")}
                    </p>
                    <p>部署：{job.managedPath.deploymentId}</p>
                    <p>固定版本：{job.managedPath.fingerprint}</p>
                  </>
                )}
                {result && (
                  <>
                    <p>
                      <span className="block">阶段：{result.phase}</span>{" "}
                      <span className="block">结果代码：{result.code}</span>
                    </p>
                    {!["dispatch", "recovery"].includes(result.phase) && (
                      <>
                        <p>
                          <span className="block">
                            开始 {dateLabel(result.startedAt)}
                          </span>{" "}
                          <span className="block">
                            结束 {dateLabel(result.finishedAt)}
                          </span>
                        </p>
                        <p>
                          持续 {result.durationMs} 毫秒
                          {result.httpStatus ? (
                            <span className="block">
                              HTTP {result.httpStatus}
                            </span>
                          ) : (
                            ""
                          )}
                        </p>
                      </>
                    )}
                  </>
                )}
              </>
            ),
          },
        ].map((item) => (
          <AccordionItem key={String(item.key)} value={String(item.key)}>
            <AccordionTrigger>{item.label}</AccordionTrigger>
            <AccordionContent>
              <div className="space-y-4">{item.children}</div>
            </AccordionContent>
          </AccordionItem>
        ))}
      </Accordion>
    </>
  );
}
function DiagnosticTargetForm({
  host,
  onClose,
}: {
  host: HostRecord;
  onClose: () => void;
}) {
  const [id] = useState(() => newID("probe-target"));
  const submitErrorFocusOwner = useRef({ active: true });
  useLayoutEffect(() => {
    const owner = submitErrorFocusOwner.current;
    owner.active = true;
    return () => { owner.active = false; };
  }, []);
  const [dirty, setDirty] = useState(false);
  useUnsavedChanges(dirty);
  const client = useQueryClient();
  const save = useMutation({
    mutationFn: (values: any) =>
      post<DiagnosticTarget>("/admin/diagnostic-targets", {
        id,
        nodeId: host.id,
        name: values.name,
        url: values.url,
        methods: values.methods,
      }),
    onSuccess: () => {
      client.invalidateQueries({ queryKey: ["diagnostic-targets"] });
      onClose();
    },
  });
  const { confirm: confirmDiscard } =
    useDiscardConfirmation("Diagnostics-editor");
  const close = () => {
    if (save.isPending) return;
    if (!dirty) return onClose();
    confirmDiscard(
      {
        title: "放弃未保存的测试目标？",
        description: "当前输入尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => onClose(),
    );
  };
  return (
    <TaskDialog
      bodyProps={{ className: "space-y-5" }}
      title="添加授权测试目标"
      open
      pending={save.isPending}
      footer={null}
      onOpenChange={(next) => {
        if (!next) close();
      }}
    >
      <AppForm
        submitErrorFocusOwner={submitErrorFocusOwner.current}
        initialValues={{ name: "", url: "", methods: ["connectivity"] }}
        disabled={save.isPending}
        onValuesChange={() => setDirty(true)}
        onFinish={(values) => {
          if (submitErrorFocusOwner.current.active) save.mutate(values);
        }}
      >
        <ErrorNotice error={save.error} />
        <AppField name="name" label="目标名称" rules={[{ required: true }]}>
          <Input maxLength={128} />
        </AppField>
        <AppField
          name="url"
          label="HTTPS 测试地址"
          rules={[
            { required: true },
            {
              validator: (_, value) => {
                try {
                  const url = new URL(value);
                  if (
                    url.protocol !== "https:" ||
                    url.username ||
                    url.password ||
                    url.search ||
                    url.hash
                  )
                    throw new Error();
                  return Promise.resolve();
                } catch {
                  return Promise.reject(
                    new Error("使用不含凭据、查询参数或片段的 HTTPS 地址"),
                  );
                }
              },
            },
          ]}
        >
          <Input placeholder="https://your-test-host.example/test" />
        </AppField>
        <AppField
          name="methods"
          label="目标支持的测试"
          rules={[{ required: true }]}
        >
          <DiagnosticMethods />
        </AppField>
        <p className="muted text-sm text-muted-foreground">
          只添加你有权用于测试的公开地址。下载目标需支持精确
          Range；上传必须使用专用诊断上传端点，PUT
          可能覆盖该地址的内容，不应填写文件或业务资源地址。不会发送账号凭据。
        </p>
        <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4 mt-6">
          <ActionButton onClick={close} variant="outline">
            取消
          </ActionButton>
          <ActionButton
            type="submit"
            pending={save.isPending}
            variant="default"
          >
            保存测试目标
          </ActionButton>
        </div>
      </AppForm>
    </TaskDialog>
  );
}
type DiagnosticStartProps = {
  targets: DiagnosticTarget[];
  instances: CoreInstance[];
  onClose: () => void;
  onCreated: (job: DiagnosticJob) => void;
};
export function DiagnosticStartForm(props: DiagnosticStartProps) {
  const [task, setTask] = useState(0);
  return <DiagnosticStartEditor key={task} {...props} onAbandoned={() => setTask((value) => value + 1)} />;
}
function DiagnosticStartEditor({
  targets,
  instances,
  onClose,
  onCreated,
  onAbandoned,
}: DiagnosticStartProps & { onAbandoned: () => void }) {
  const retired = useRef(false);
  const [form] = useForm();
  const confirm = useConfirm();
  const recovery = useDiagnosticRequest(onCreated);
  const [id, setId] = useState(() => newID("probe"));
  const currentRequestId = useRef(id);
  const replaceRequestId = (resetConfirm = false) => {
    const next = newID("probe");
    // Revoke captured callbacks before React commits the replacement form.
    currentRequestId.current = next;
    form.setFieldValue("diagnosticRequestId", next);
    if (resetConfirm) form.setFieldValue("confirmed", false);
    setId(next);
  };
  const [dirty, setDirty] = useState(false);
  useUnsavedChanges(dirty && !recovery.envelope);
  const targetId = useWatch("targetId", form),
    kind = useWatch("kind", form) as DiagnosticKind | undefined;
  const pathMode = useWatch("pathMode", form) || "node_direct";
  const routeId = useWatch("publishedRouteId", form);
  const paths = useQuery({
    queryKey: ["diagnostic-paths"],
    queryFn: () => list<AvailableDiagnosticPath>("/admin/diagnostic-paths"),
    enabled: pathMode === "managed_route",
    staleTime: 0,
    refetchOnWindowFocus: false,
  });
  const availablePaths = (paths.data || []).filter((path) =>
    instances.some(
      (instance) =>
        instance.id === path.instanceId && instance.hostId === path.nodeId,
    ),
  );
  const selectedPath = availablePaths.find(
    (path) => path.publishedRouteId === routeId,
  );
  const target = targets.find((t) => t.id === targetId);
  const requiresConfirmation = kind === "upload" || kind === "download";
  const submit = (values: any) => {
    // Validation can finish after a local abandonment or another edit. Check
    // both the callback owner and the values owner; require explicit consent
    // only for upload (PUT) or payload download tests, not read-only HEAD checks.
    const needsConfirm = values.kind === "upload" || values.kind === "download";
    if (retired.current || id !== currentRequestId.current ||
      values.diagnosticRequestId !== currentRequestId.current ||
      (needsConfirm && (values.confirmed !== true || form.getFieldValue("confirmed") !== true))) return;
    const timeoutSeconds = exactDraftInteger(String(values.timeoutSeconds ?? ""), 30);
    const maxKiB = values.kind === "connectivity" ? 0
      : exactDraftInteger(String(values.maxKiB ?? ""), 16384);
    if (timeoutSeconds === undefined || maxKiB === undefined) return;
    return recovery.start({
        id,
        targetId: values.targetId,
        instanceId:
          values.pathMode === "managed_route"
            ? selectedPath!.instanceId
            : values.instanceId,
        pathMode: values.pathMode,
        ...(values.pathMode === "managed_route"
          ? { publishedRouteId: values.publishedRouteId }
          : {}),
        kind: values.kind,
        maxBytes: maxKiB * 1024,
        timeoutSeconds,
      });
  };
  const { confirm: confirmDiscard } =
    useDiscardConfirmation("Diagnostics-editor");
  const close = () => {
    if (recovery.busy) return;
    if (recovery.envelope || recovery.corrupt || !dirty) return onClose();
    confirmDiscard(
      {
        title: "放弃当前测试设置？",
        description: "当前输入尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => onClose(),
    );
  };
  const confirmRecordDiscard = () => {
    const discard = recovery.prepareDiscard();
    const pending = recovery.envelope?.request;
    const targetName = pending
      ? targets.find((item) => item.id === pending.targetId)?.name
      : undefined;
    confirm({
      title: pending ? "清除测试提交记录？" : "清除无法读取的测试提交记录？",
      description: pending ? (
        <div className="space-y-2">
          <p>
            {`测试请求 ${pending.id}，目标 ${targetName ? `${targetName}（${pending.targetId}）` : pending.targetId}。原测试可能仍在运行或已产生流量。`}
          </p>
          <ul className="list-disc space-y-1 pl-4">
            <li>清除后不会取消原测试，但无法再从当前窗口查看该次提交，且表单设置会重置。</li>
            <li>重新提交可能重复产生流量。</li>
          </ul>
        </div>
      ) : (
        <div className="space-y-2">
          <p>这不会取消原测试，但会重置此窗口的测试设置。</p>
          <ul className="list-disc space-y-1 pl-4">
            <li>原测试可能已产生流量，重新提交可能重复产生流量。</li>
            <li>请先检查节点测试记录。</li>
          </ul>
        </div>
      ),
      confirmLabel: "清除本页记录",
      cancelLabel: "保留记录",
      destructive: true,
      onConfirm: () => {
        if (!discard()) return;
        // Retire synchronously, then replace the entire form instance. Old
        // validation cannot obtain a newer callback from the replacement form.
        retired.current = true;
        onAbandoned();
      },
    });
  };
  if (recovery.envelope || recovery.corrupt || recovery.unavailable) return (
    <TaskDialog title="查看测试提交" open pending={recovery.busy} footer={null}
      onOpenChange={(next) => { if (!next) close(); }} bodyProps={{ className: "space-y-5" }}>
      <Notice tone="warning" title={recovery.corrupt || recovery.unavailable ? "本页测试提交记录无法读取" : "测试提交结果未确认"}>
        {recovery.unavailable ? "恢复浏览器会话存储后重新读取本页记录，再决定是否提交。" : recovery.corrupt
          ? "原测试可能已提交并产生流量。清除本页记录不会取消原测试，重新提交可能重复产生流量。"
          : "原测试可能已提交并产生流量。关闭此窗口不会取消测试；查看提交仅读取原测试记录。"}
      </Notice>
      {recovery.error && <Notice tone="error" title={recovery.error} />}
      {recovery.envelope && (
        <p className="break-all text-sm">测试请求：{recovery.envelope.request.id}</p>
      )}
      <div className="flex flex-wrap items-center gap-2">
        {recovery.envelope && (
          <ActionButton disabled={!recovery.available} pending={recovery.busy} onClick={recovery.reconcile}>查看上次测试提交</ActionButton>
        )}
        {recovery.unavailable && <ActionButton disabled={!recovery.available} onClick={recovery.retryStorage}>重新读取本页记录</ActionButton>}
        {(recovery.corrupt || recovery.envelope) && (
          <ActionButton variant="destructive" disabled={!recovery.available || recovery.busy} onClick={confirmRecordDiscard}>
            {recovery.corrupt ? "清除无法读取的记录" : "清除本页提交记录"}
          </ActionButton>
        )}
        <ActionButton variant="outline" disabled={recovery.busy} onClick={close}>关闭</ActionButton>
      </div>
    </TaskDialog>
  );
  return (
    <TaskDialog
      bodyProps={{ className: "space-y-5" }}
      title="新建连接测试"
      size="lg"
      open
      pending={recovery.busy}
      footer={null}
      onOpenChange={(next) => {
        if (!next) close();
      }}
    >
      <AppForm
        form={form}
        disabled={recovery.busy}
        initialValues={{
          diagnosticRequestId: id,
          pathMode: "node_direct",
          timeoutSeconds: 10,
          maxKiB: 1024,
        }}
        onValuesChange={(changed) => {
          setDirty(true);
          if (!("confirmed" in changed)) {
            const affectsScope =
              "targetId" in changed ||
              "kind" in changed ||
              "maxKiB" in changed ||
              "pathMode" in changed ||
              "publishedRouteId" in changed;
            replaceRequestId(affectsScope);
            if ("targetId" in changed) form.setFieldValue("kind", undefined);
            if ("pathMode" in changed)
              form.setFieldValue("publishedRouteId", undefined);
          }
        }}
        onFinish={submit}
      >
        <AppField name="diagnosticRequestId" hidden>
          <Input type="hidden" />
        </AppField>
        {recovery.error && <Notice tone="error" title={recovery.error} />}
        <FieldSet className="min-w-0">
          <FieldLegend variant="label">执行路径</FieldLegend>
          <AppField
            name="pathMode"
            label="测试路径方式"
            trigger="onValueChange"
          >
            <ChoiceSelect
              options={[
                { value: "node_direct", label: "服务器直连出站" },
                { value: "managed_route", label: "已应用线路的中转与出口" },
              ]}
            />
          </AppField>
          {pathMode === "node_direct" ? (
            <AppField
              name="instanceId"
              label="执行实例"
              rules={[{ required: true }]}
              trigger="onValueChange"
            >
              <ChoiceSelect
                options={instances.map((i) => ({
                  value: i.id,
                  label: i.name || i.adapterId,
                }))}
              />
            </AppField>
          ) : (
            <>
              <QueryState
                loading={pathMode === "managed_route" && paths.isPending}
                paused={paths.isPaused}
                loadingLayout="form"
                error={paths.error}
                retry={() => paths.refetch()}
              >
                <AppField
                  name="publishedRouteId"
                  label="已应用线路"
                  rules={[
                    { required: true },
                    {
                      validator: (_, value) =>
                        availablePaths.some(
                          (path) => path.publishedRouteId === value,
                        )
                          ? Promise.resolve()
                          : Promise.reject(
                              new Error("请选择当前可测试的已应用线路"),
                            ),
                    },
                  ]}
                  trigger="onValueChange"
                >
                  <ChoiceSelect
                    options={availablePaths.map((path) => ({
                      value: path.publishedRouteId,
                      label: (
                        <Metadata>
                          <MetadataItem>{path.name}</MetadataItem>
                          <MetadataItem className="text-muted-foreground">
                            {path.managedPath.hops.length} 跳
                          </MetadataItem>
                        </Metadata>
                      ),
                    }))}
                  />
                </AppField>
                {!paths.isLoading && !paths.error && !availablePaths.length && (
                  <InlineEmpty className="text-center">
                    此入口暂无可测试的已应用线路。请先应用线路配置，并确认路径上各台服务器的 Agent 均在线且正常上报。
                  </InlineEmpty>
                )}
              </QueryState>
              <ActionButton
                onClick={() => {
                  void paths.refetch();
                }}
                variant="outline"
                size="sm"
              >
                刷新可测试线路
              </ActionButton>
              <p className="muted text-sm text-muted-foreground">
                从入口核心经过已配置中转与出口访问目标，不测试公开入口 TLS 或客户端接入认证。测试期间若已应用的路径配置发生变更，本次结果不会记为成功。
              </p>
            </>
          )}
        </FieldSet>
        <FieldSet className="min-w-0 border-t pt-4">
          <FieldLegend variant="label">目标与测试上限</FieldLegend>
          <AppField
            name="targetId"
            label="授权目标"
            rules={[{ required: true }]}
            trigger="onValueChange"
          >
            <ChoiceSelect
              options={targets.map((t) => ({ value: t.id, label: t.name }))}
            />
          </AppField>
          {target && (
            <p className="inline-note break-words rounded-md bg-muted p-3 text-sm text-muted-foreground">
              测试路径：
              {pathMode === "managed_route"
                ? "入口核心 → 已配置中转/出口 → "
                : "服务器 → "}
              {target.url}
              {pathMode === "node_direct" ? "（直连出站）" : ""}
            </p>
          )}
          <AppField
            name="kind"
            label="测试方式"
            rules={[{ required: true }]}
            trigger="onValueChange"
          >
            <ChoiceSelect
              disabled={!target}
              options={(target?.methods || []).map((value) => ({
                value,
                label: diagnosticKindLabel[value],
              }))}
            />
          </AppField>
          <div className="form-grid grid gap-4 sm:grid-cols-2">
            <AppField
              name="timeoutSeconds"
              label="最长持续秒数"
              trigger="onRawChange"
              rules={[{ validator: (_, value) =>
                exactDraftInteger(String(value ?? ""), 30) === undefined
                  ? Promise.reject(new Error("请输入 1–30 之间的整数"))
                  : Promise.resolve(),
              }]}
            >
              <DiagnosticProviderInteger max={30} />
            </AppField>
            {kind && kind !== "connectivity" && (
              <AppField
                name="maxKiB"
                label="最大载荷（KiB）"
                trigger="onRawChange"
                rules={[{ validator: (_, value) =>
                  exactDraftInteger(String(value ?? ""), 16384) === undefined
                    ? Promise.reject(new Error("请输入 1–16384 之间的整数"))
                    : Promise.resolve(),
                }]}
              >
                <DiagnosticProviderInteger max={16384} />
              </AppField>
            )}
          </div>
        </FieldSet>
        <div className="space-y-1.5 rounded-lg border bg-muted/30 p-3 text-sm leading-relaxed text-muted-foreground">
          <p>
            {kind === "connectivity"
              ? "连通性测试仅发送 HEAD 请求，不下载测试正文，但仍会产生少量协议流量。"
              : "上传或下载会消耗实际网络流量；上传测试另允许最多 16 KiB 的响应正文。"}
          </p>
          <p>数据量上限仅按单端测试内容计算，不含途经各台服务器的协议与加密开销，不等同于供应商账单流量。</p>
          {pathMode === "managed_route" && (
            <p>测试流量不扣减用户套餐额度，但途经各台服务器的网卡与供应商实际流量仍会增加。</p>
          )}
        </div>
        {kind === "upload" && (
          <Notice tone="warning" title="上传将向此地址发送 PUT">
            {
              "PUT \u53EF\u80FD\u66FF\u6362\u76EE\u6807\u5185\u5BB9\u3002\u8BF7\u786E\u8BA4\u8FD9\u662F\u6388\u6743\u7684\u4E13\u7528\u8BCA\u65AD\u4E0A\u4F20\u7AEF\u70B9\uFF0C\u4E0D\u662F\u6587\u4EF6\u6216\u4E1A\u52A1\u8D44\u6E90\u5730\u5740\u3002"
            }
          </Notice>
        )}
        {requiresConfirmation && (
          <AppField
            name="confirmed"
            rules={[
              {
                validator: (_, value) =>
                  value
                    ? Promise.resolve()
                    : Promise.reject(new Error("请确认测试目标与流量上限")),
              },
            ]}
            trigger="onCheckedChange"
            valuePropName="checked"
            label={<>我确认目标与测试上限，提交后由节点执行</>}
          >
            <Checkbox />
          </AppField>
        )}
        <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4 mt-6">
          <ActionButton onClick={close} variant="outline">
            取消
          </ActionButton>
          <ActionButton
            type="submit"
            pending={recovery.busy}
            disabled={
              !recovery.available || (pathMode === "managed_route" &&
              (paths.isFetching || !!paths.error || !selectedPath))
            }
            variant="default"
          >
            提交测试
          </ActionButton>
        </div>
      </AppForm>
    </TaskDialog>
  );
}
function DiagnosticMethods({
  value = [],
  onChange,
  id,
  disabled,
  "aria-invalid": invalid,
  "aria-describedby": describedBy,
  "aria-labelledby": labelledBy,
}: {
  value?: string[];
  onChange?: (value: string[]) => void;
  id?: string;
} & Pick<ComponentProps<typeof Checkbox>, "disabled" | "aria-invalid" | "aria-describedby" | "aria-labelledby">) {
  return (
    <div id={id} role="group" aria-labelledby={labelledBy} className="space-y-3">
      {[
        { value: "connectivity", label: "HEAD 连通性" },
        { value: "download", label: "Range 下载" },
        { value: "upload", label: "PUT 上传（可能覆盖目标内容）" },
      ].map((option) => (
        <label key={option.value} className="flex items-center gap-2 text-sm">
          <Checkbox
            disabled={disabled}
            aria-invalid={invalid}
            aria-describedby={describedBy}
            checked={value.includes(option.value)}
            onCheckedChange={(checked) =>
              onChange?.(
                checked
                  ? [...value, option.value]
                  : value.filter((item) => item !== option.value),
              )
            }
          />
          {option.label}
        </label>
      ))}
    </div>
  );
}
