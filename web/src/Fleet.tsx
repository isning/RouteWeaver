import {
  OperationalIntegerInput,
  operationalInteger,
} from "./OperationalIntegerInput";
import {
  ResourceToolbar,
  SearchField,
  ToolbarFilter,
} from "@/ui-patterns/resource-toolbar";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { useConfirm } from "@/ui-patterns/confirmations";
import { Notice } from "@/ui-patterns/notice";
import { TaskSheet } from "@/ui-patterns/task-overlays";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Check, Layers } from "lucide-react";
import {
  type ReactNode,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { list, post, request } from "./api";
import { useOptionalSessionAccess } from "./SessionBoundary";
import { useFleetCreation } from "./useFleetCreation";
import { FleetCreationRecovery } from "./FleetCreationRecovery";
import { fleetCreationStorageKey } from "./fleet-creation";
import {
  CodePreview,
  EmptyState,
  ErrorNotice,
  PageHeader,
  QueryState,
  Section,
  StatusBadge,
} from "./components";
import { DataTable } from "./DataTable";
import {
  fleetActionLabel,
  fleetStatus,
  fleetStatusTone,
  fleetStrategyIssue,
  stagesFor,
  strategyAssignments,
  type FleetAction,
  type FleetBatch,
  type FleetInput,
  type FleetPlan,
  type FleetStrategy,
  type FleetTarget,
} from "./fleet-model";
import { coreName, loadInfrastructure } from "./infrastructure-data";
import { dateLabel, newID } from "./model";
import { useUnsavedChanges } from "./navigation";
import { coreWorkspaceHash } from "./server-workspace";
import type { Infrastructure } from "./types";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
const base = "/admin/fleet-batches";
const emptyInventory: Infrastructure = { hosts: [], instances: [], endpoints: [], links: [], deployments: [] };
function serviceConsequence(
  input: Pick<FleetInput, "action" | "continuousService">,
): ReactNode {
  if (input.continuousService) {
    return (
      <ul className="list-disc space-y-1 pl-4">
        <li>授权与配置有效时继续续期；确认核心退出后，最多自动恢复 3 次，依次等待 5、10、20 秒。</li>
        <li>达到上限、结果未确认或权限变化时暂停，必须重新检查；不会自动恢复已撤销的权限。</li>
        <li>停止核心或提交未勾选持续运行的替代操作，会关闭原持续授权；仅退出 Agent 进程不等于关闭授权。</li>
      </ul>
    );
  }
  if (input.action === "stop") {
    return <p>执行停止时会关闭所选实例的持续授权，不会再自动恢复。</p>;
  }
  return (
    <ul className="list-disc space-y-1 pl-4">
      <li>本次不授予持续运行权限；执行时会关闭原有持续授权。</li>
      <li>现有核心仅保留当前有时限的运行授权，到期后停止。</li>
    </ul>
  );
}
function fleetAttemptFeedback(
  attempt: FleetTarget["attempts"][number],
): string {
  switch (attempt.code) {
    case "agent_platform_mismatch":
      return "发行包与服务器 Agent 平台不匹配，请重新预览并选择匹配的发行包。";
    case "review_required":
      return "当前计划需要重新检查。请重新预览后再安排执行。";
    case "authorization_or_configuration_changed":
      return "配置、凭据或账号权限已变化。请重新预览新批次。";
    case "enrollment_changed":
      return "该实例的节点授权已变化、过期或撤销。请检查授权后重新计划。";
    case "desired_superseded_review_required":
      // A previously queued attempt can become superseded; do not imply no write.
      return "此实例已有后续变更。请检查当前实例和批次状态。";
    case "previous_stage_no_longer_current":
      return "前一阶段的当前状态需要重新检查。请确认后再继续。";
    case "target_unsupported":
      return "此实例无法安全执行已检查的操作。请检查支持的能力和当前版本。";
    default:
      return attempt.detail || attempt.code || "";
  }
}
export function FleetPage({
  pendingDeploymentId,
}: {
  pendingDeploymentId?: string;
}) {
  const access = useOptionalSessionAccess();
  let creationRecord: "present" | "unavailable" | null = null;
  if (access?.snapshot.phase === "active" && access.snapshot.session?.user.role === "admin") {
    try {
      if (sessionStorage.getItem(fleetCreationStorageKey(access.snapshot.session.user.id)) !== null)
        creationRecord = "present";
    } catch { creationRecord = "unavailable"; }
  }
  const history = useQuery({
    queryKey: ["fleet-batches"],
    queryFn: () => list<FleetBatch>(base),
  });
  const infrastructure = useQuery({
    queryKey: ["infrastructure"],
    queryFn: loadInfrastructure,
  });
  const [creating, setCreating] = useState(false),
    [selected, setSelected] = useState<string | null>(null);
  const [search, setSearch] = useState("");
  const [status, setStatus] = useState<string>();
  const [page, setPage] = useState(1);
  const searchInput = useRef<HTMLInputElement>(null);
  const statusId = useId();
  const searchTerm = search.trim().toLowerCase();
  const visibleHistory = (history.data || []).filter(batch => {
    const path = infrastructure.data?.deployments.find(d => d.id === batch.deploymentId);
    return (status === undefined || batch.status === status) &&
      [fleetActionLabel[batch.action] || batch.action, path?.name, batch.deploymentId, batch.id]
        .some(value => value?.toLowerCase().includes(searchTerm));
  });
  useEffect(() => {
    setPage(current => Math.min(current, Math.max(1, Math.ceil(visibleHistory.length / 10))));
  }, [visibleHistory.length]);
  const clearFilters = () => {
    setSearch(""); setStatus(undefined); setPage(1); searchInput.current?.focus();
  };
  return (
    <>
      <PageHeader
        title="执行任务"
        action={
          <ActionButton
            disabled={!infrastructure.data}
            onClick={() => setCreating(true)}
            variant="default"
          >
            计划变更
          </ActionButton>
        }
      />
      {creationRecord && <Notice tone="warning"
        title={creationRecord === "present" ? "有批次创建结果待检查" : "无法读取本页批次创建记录"}
        action={<ActionButton variant="outline" onClick={() => setCreating(true)}>
          继续检查创建结果
        </ActionButton>}
      />}
      <Section variant="plain">
        <QueryState
          loading={history.isPending || infrastructure.isPending}
          paused={history.isPaused || infrastructure.isPaused}
          loadingLayout="table"
          error={history.error || infrastructure.error}
          retry={() => {
            history.refetch();
            infrastructure.refetch();
          }}
        >
          {!!history.data?.length && <ResourceToolbar label="查找执行任务"
            search={<SearchField ref={searchInput} type="search" aria-label="搜索执行任务"
              placeholder="搜索任务、转发路径或 ID" value={search}
              onValueChange={value => { setSearch(value); setPage(1); }} />}
            filters={<ToolbarFilter label="任务状态" controlId={statusId}>
              <ChoiceSelect id={statusId} aria-label="筛选任务状态" searchable={false}
                value={status === undefined ? "all" : `status:${status}`}
                options={[{ value: "all", label: "全部状态" }, ...Array.from(new Set([...(history.data?.map(batch => batch.status) || []), ...(status === undefined ? [] : [status])])).map(value => ({
                  value: `status:${value}`, label: fleetStatus(value),
                }))]}
                onValueChange={value => { setStatus(value?.startsWith("status:") ? value.slice(7) : undefined); setPage(1); }} />
            </ToolbarFilter>} />}
          {history.data?.length ? (
            <DataTable
              rowKey="id"
              rows={visibleHistory}
              page={page} onPageChange={setPage}
              count={{ total: history.data.length, unit: "个任务", filtered: !!searchTerm || status !== undefined }}
              empty={<EmptyState title="没有匹配的执行任务" action={
                <ActionButton variant="outline" onClick={clearFilters}>清除筛选</ActionButton>
              } />}
              minWidth={650}
              columns={[
                {
                  title: "任务",
                  render: (_, b) => (
                    <button
                      className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                      onClick={() => setSelected(b.id)}
                    >
                      {fleetActionLabel[b.action] || b.action}
                    </button>
                  ),
                },
                {
                  title: "转发路径",
                  render: (_, b) =>
                    infrastructure.data?.deployments.find(
                      (d) => d.id === b.deploymentId,
                    )?.name || b.deploymentId,
                },
                {
                  title: "范围",
                  render: (_, b) => (
                    <span className="inline-flex flex-wrap gap-x-3 gap-y-0.5 tabular-nums">
                      <span>{b.targets.length} 个实例</span>{" "}
                      <span className="text-muted-foreground">{b.affectedUsers} 位用户</span>
                    </span>
                  ),
                },
                {
                  title: "状态",
                  render: (_, b) => (
                    <StatusBadge tone={fleetStatusTone(b.status)}>{fleetStatus(b.status)}</StatusBadge>
                  ),
                },
                { title: "创建时间", render: (_, b) => dateLabel(b.createdAt) },
                {
                  title: "操作",
                  align: "right",
                  render: (_, b) => (
                    <ActionButton
                      onClick={() => setSelected(b.id)}
                      variant="outline"
                    >
                      查看进度
                    </ActionButton>
                  ),
                },
              ]}
            />
          ) : !creationRecord && (
            <EmptyState
              icon={<Layers aria-hidden="true" />}
              title="暂无批量变更"
              description={
                infrastructure.data && !infrastructure.data.instances.length
                  ? "需先在「服务器」中添加核心实例，再创建批量变更任务。"
                  : "按阶段批量执行多台核心实例的配置下发、重启或停止。"
              }
              points={[
                "分阶段推进变更，确认当前阶段正常后再继续下一阶段",
                "实例执行异常时自动暂停推进，支持仅对失败实例发起重试",
              ]}
              action={
                infrastructure.data && !infrastructure.data.instances.length ? (
                  <ActionButton variant="outline" asChild>
                    <a href="#servers">前往添加核心实例</a>
                  </ActionButton>
                ) : undefined
              }
            />
          )}
        </QueryState>
      </Section>
      {creating && (
        <FleetPlanForm
          inventory={infrastructure.data}
          pendingDeploymentId={pendingDeploymentId}
          history={history.data || []}
          onClose={() => { setCreating(false); history.refetch(); }}
          onCreated={(batch) => {
            setCreating(false);
            setSelected(batch.id);
            history.refetch();
          }}
        />
      )}
      {selected && (
        <FleetBatchDetail id={selected} onClose={() => setSelected(null)} returnFocusFallback={() => searchInput.current} />
      )}
    </>
  );
}
export function FleetPlanForm({
  inventory: currentInventory,
  history,
  initialDeploymentId = "",
  initialAction,
  initialTargetIds = [],
  pendingDeploymentId,
  onClose,
  onCreated,
}: {
  inventory: Infrastructure | undefined;
  history: FleetBatch[];
  initialDeploymentId?: string;
  initialAction?: FleetAction;
  initialTargetIds?: string[];
  pendingDeploymentId?: string;
  onClose: () => void;
  onCreated: (batch: FleetBatch) => void;
}) {
  // Missing inventory blocks new planning, never recovery of a saved request.
  const inventory = currentInventory ?? emptyInventory;
  const confirmPathChange = useConfirm();
  const client = useQueryClient();
  const access = useOptionalSessionAccess();
  const creation = useFleetCreation(access?.lifecycle);
  const [creationMode, setCreationMode] = useState<"create" | "lookup">("create");
  const autoExecuteStage1 = useRef(false);
  const [executingStage1, setExecutingStage1] = useState(false);
  const recoveryAction = useRef<HTMLButtonElement>(null);
  const pathSelect = useRef<HTMLButtonElement>(null);
  const [action, setAction] = useState<FleetAction>(
      initialAction || "configure",
    ),
    [deploymentId, setDeployment] = useState(initialDeploymentId);
  const [targetIds, setTargets] = useState<string[]>(initialTargetIds),
    [assignments, setAssignments] = useState<Record<string, number | string>>({});
  const [strategy, setStrategy] = useState<FleetStrategy>("together");
  // A new review never inherits an earlier batch's continuing authorization.
  const [continuousService, setContinuousService] = useState(false);
  const canContinue = action === "start" || action === "configure";
  const strategyIssue = fleetStrategyIssue(strategy, targetIds.length);
  const effectiveAssignments =
    strategy === "custom"
      ? assignments
      : strategyAssignments(targetIds, strategy);
  const [sourceBatchId, setSource] = useState<string>(),
    [leaseSeconds, setLease] = useState<number | string>(300);
  const [group, setGroup] = useState<string>(),
    [tags, setTags] = useState<string[]>([]),
    [search, setSearch] = useState("");
  const [instancePage, setInstancePage] = useState(1);
  const filterId = useId();
  const instanceSearch = useRef<HTMLInputElement>(null);
  const [review, setReview] = useState<{
      plan: FleetPlan;
      input: FleetInput;
      leaseSeconds: number;
    } | null>(null),
    [confirmed, setConfirmed] = useState(false),
    [dirty, setDirty] = useState(false);
  const directPending =
    action === "configure" &&
    !!pendingDeploymentId &&
    deploymentId === pendingDeploymentId;
  const pendingRef = useRef(pendingDeploymentId);
  pendingRef.current = pendingDeploymentId;
  const blocksConfigure = (input: FleetInput) =>
    input.action === "configure" &&
    !!pendingRef.current &&
    input.deploymentId === pendingRef.current;
  const revision = useRef(0);
  useEffect(() => {
    if (!directPending) return;
    revision.current++;
    setReview(null);
    setConfirmed(false);
  }, [directPending]);
  const feedbackId = useId();
  const form = useRef<HTMLDivElement>(null);
  const pendingStatus = useRef<HTMLDivElement>(null);
  const previewAction = useRef<HTMLButtonElement>(null);
  const createAction = useRef<HTMLButtonElement>(null);
  const focusBeforeCreate = useRef<HTMLElement | null>(null);
  const wasCreating = useRef(false);
  const abandonFrame = useRef<number | null>(null);
  const focusEpoch = useRef(0);
  const focusTask = useRef({ initialDeploymentId, initialAction });
  if (focusTask.current.initialDeploymentId !== initialDeploymentId || focusTask.current.initialAction !== initialAction)
    focusTask.current = { initialDeploymentId, initialAction };
  const cancelAbandonFocus = () => {
    focusEpoch.current++;
    if (abandonFrame.current !== null) cancelAnimationFrame(abandonFrame.current);
    abandonFrame.current = null;
  };
  useEffect(() => () => cancelAbandonFocus(), []);
  useUnsavedChanges(dirty && !creation.envelope);
  const touch = () => {
    cancelAbandonFocus();
    creation.resetFeedback();
    revision.current++;
    setReview(null);
    setConfirmed(false);
    setDirty(true);
  };
  const deployment = inventory.deployments.find((d) => d.id === deploymentId);
  const instances = inventory.instances.filter((i) =>
    deployment?.ir.programs.some((p) => p.instance.id === i.id),
  );
  const visible = instances.filter((i) => {
    const host = inventory.hosts.find((h) => h.id === i.hostId);
    return (
      (!group || host?.group === group) &&
      tags.every((tag) => host?.tags?.includes(tag)) &&
      `${coreName(i)} ${host?.name || ""}`
        .toLowerCase()
        .includes(search.trim().toLowerCase())
    );
  });
  useEffect(() => { setInstancePage(1); }, [search, group, tags, deploymentId]);
  useEffect(() => {
    setInstancePage(current => Math.min(current, Math.max(1, Math.ceil(visible.length / 8))));
  }, [visible.length]);
  const input = (): FleetInput => ({
    action,
    deploymentId,
    targetIds,
    stages: stagesFor(targetIds, Object.fromEntries(targetIds.map((id) => {
      const stage = operationalInteger(effectiveAssignments[id] ?? 1, 1, 20);
      if (stage === undefined) throw new Error("执行阶段须为 1–20 的整数，且不能留空。");
      return [id, stage];
    }))),
    ...(canContinue ? { continuousService } : {}),
    ...(action === "rollback" ? { sourceBatchId } : {}),
  });
  const inspect = useMutation({
    mutationFn: async (version: number) => {
      if (!currentInventory) throw new Error("当前实例与转发路径尚未载入，暂不能计划新批次。");
      if (blocksConfigure(input()))
        throw new Error("此转发路径有提交结果待处理，请先确认该次提交结果。");
      if (strategyIssue) throw new Error(strategyIssue);
      const parsedLease = operationalInteger(leaseSeconds, 30, 3600);
      if (parsedLease === undefined) throw new Error("策略有效秒数须为 30–3600 的整数，且不能留空。");
      const body = input();
      if (!deploymentId) throw new Error("请选择保存的转发路径。");
      if (
        targetIds.some(
          (id) => !instances.some((instance) => instance.id === id),
        )
      )
        throw new Error("所选实例已不属于此转发路径，请重新选择执行范围。");
      if (action === "rollback" && !sourceBatchId)
        throw new Error("请选择要回退到的历史配置。");
      const plan = await post<FleetPlan>(`${base}/preview`, body);
      if (
        (plan.continuousService === true) !==
        (body.continuousService === true)
      )
        throw new Error("服务未确认所选的持续运行模式，请刷新后重新预览。");
      return { version, input: body, leaseSeconds: parsedLease, plan };
    },
    onSuccess: (value) => {
      if (value.version === revision.current && !blocksConfigure(value.input))
        setReview(value);
    },
  });
  useEffect(() => {
    if (creation.reviewChanged) {
      setReview(null);
      setConfirmed(false);
    }
  }, [creation.reviewChanged]);
  const beforeCreationOperation = (mode: "create" | "lookup") => {
    cancelAbandonFocus();
    setCreationMode(mode);
    const focused = document.activeElement;
    focusBeforeCreate.current = focused instanceof HTMLElement ? focused : null;
  };
  useLayoutEffect(() => {
    const status = pendingStatus.current;
    if (creation.busy && !wasCreating.current) {
      const owner = focusBeforeCreate.current;
      // Inert may already have moved the owning control's focus to BODY.
      // Never take focus from Close or another independently focused element.
      if (
        owner?.isConnected &&
        (document.activeElement === owner ||
          document.activeElement === document.body)
      )
        status?.focus();
    } else if (
      !creation.busy &&
      wasCreating.current &&
      (creation.error || creation.result) &&
      status &&
      document.activeElement === status
    ) {
      // A conflict removes the old review; the next valid action is Preview.
      const target = creation.envelope || !creation.storageReady
        ? recoveryAction.current
        : creation.reviewChanged || !review ? previewAction.current : createAction.current;
      if (target?.isConnected && !target.disabled)
        target.focus({ preventScroll: true });
    }
    wasCreating.current = creation.busy;
    if (!creation.busy) focusBeforeCreate.current = null;
  }, [creation.busy, creation.error, creation.result, creation.envelope, creation.storageReady, creation.reviewChanged, review]);
  const { confirm: confirmDiscard } = useDiscardConfirmation("fleet-plan");
  const close = () => {
    if (creation.busy || executingStage1) return;
    cancelAbandonFocus();
    if (creation.envelope || (!creation.storageReady && creation.error) || !dirty) return onClose();
    confirmDiscard(
      {
        title: "放弃未创建的批量变更计划？",
        description: "当前计划尚未创建。",
        confirmLabel: "放弃计划",
        cancelLabel: "继续编辑",
      },
      () => onClose(),
    );
  };
  const abandonCreation = () => {
    const clear = creation.prepareClear();
    if (!clear) return;
    const oldTrigger = document.activeElement;
    confirmDiscard({
      title: "放弃检查这次创建？",
      description: "批次可能已创建。此操作只清除本页恢复记录，不会删除服务器上的批次。再次创建会生成另一个批次。",
      confirmLabel: "放弃恢复记录",
      cancelLabel: "继续检查",
    }, (stillCurrent) => {
      if (clear()) {
        touch();
        const token = focusEpoch.current, version = revision.current, task = focusTask.current, scope = form.current;
        const session = access?.lifecycle.getSnapshot();
        abandonFrame.current = requestAnimationFrame(() => {
          if (token !== focusEpoch.current) return;
          abandonFrame.current = null;
          const now = access?.lifecycle.getSnapshot();
          const target = previewAction.current;
          // Closing the decision has already released focus. This optional
          // handoff must not override a newer control, task or session owner.
          if (!stillCurrent() || version !== revision.current || task !== focusTask.current ||
            scope !== form.current || now?.phase !== "active" ||
            now.generation !== session?.generation || now.accountEpoch !== session?.accountEpoch ||
            now.session?.user.id !== session?.session?.user.id ||
            (document.activeElement !== document.body && document.activeElement !== oldTrigger) ||
            !target?.isConnected || target.disabled || target.closest("[hidden],[inert]")) return;
          target.focus({ preventScroll: true });
        });
      }
    });
  };
  const continueCreation = () => {
    const batch = creation.result;
    const clear = creation.prepareClear();
    if (!batch || (initialDeploymentId && batch.deploymentId !== initialDeploymentId)) return;
    if (clear?.()) onCreated(batch);
  };
  useEffect(() => {
    if (!autoExecuteStage1.current || !creation.result || creation.busy) return;
    const batch = creation.result;
    if (initialDeploymentId && batch.deploymentId !== initialDeploymentId) {
      autoExecuteStage1.current = false;
      return;
    }
    const clear = creation.prepareClear();
    if (!clear) return;
    autoExecuteStage1.current = false;
    if (!clear()) return;
    setExecutingStage1(true);
    void post<FleetBatch>(`${base}/${batch.id}/execute`, {
      requestId: newID("fleet-request"),
      stage: 0,
    })
      .then((executed) => {
        client.setQueryData(["fleet-batch", executed.id], executed);
        client.invalidateQueries({ queryKey: ["fleet-batches"] });
        client.invalidateQueries({ queryKey: ["instance-state"] });
        onCreated(executed);
      })
      .catch(() => {
        client.invalidateQueries({ queryKey: ["fleet-batches"] });
        onCreated(batch);
      })
      .finally(() => {
        setExecutingStage1(false);
      });
  }, [creation.result, creation.busy, creation, client, initialDeploymentId, onCreated]);
  const currentInspection = inspect.variables === revision.current;
  const previewPending = currentInspection && inspect.isPending;
  const createError = !creation.envelope && creation.storageReady && creation.error
    ? new Error(creation.error) : null;
  const previewError = (currentInspection ? inspect.error : null) || (!review ? createError : null);
  return (
    <TaskSheet
      bodyProps={{ className: "space-y-5" }}
      title={
        creation.envelope ? "检查批次创建结果" : initialDeploymentId
          ? `${deployment?.name || initialDeploymentId}的${initialAction ? fleetActionLabel[initialAction] : "计划变更"}`
          : "计划批量变更"
      }
      open
      onOpenChange={(next) => {
        if (!next) close();
      }}
      size="xl"
    >
      {creation.envelope && <FleetCreationRecovery
        creation={creation} inventory={inventory} contextualDeploymentId={initialDeploymentId}
        actionRef={recoveryAction} beforeOperation={beforeCreationOperation}
        onContinue={continueCreation} onAbandon={abandonCreation}
      />}
      {!creation.envelope && !creation.storageReady && creation.error && (
        <Notice tone="warning" title={creation.error} action={
          <ActionButton ref={recoveryAction} variant="outline" onClick={creation.retryStorage}>重试读取创建记录</ActionButton>
        } />
      )}
      {!creation.envelope && !currentInventory && (
        <Notice tone="warning" title="当前实例与转发路径尚未载入，暂不能计划新批次。" />
      )}
      <div ref={form} hidden={!!creation.envelope || !currentInventory} inert={creation.busy || executingStage1 || !!creation.envelope || !currentInventory} className="space-y-5">
        <ol
          aria-label="批量变更步骤"
          className="grid grid-cols-2 gap-3 border-b pb-4 text-xs sm:text-sm"
        >
          {[
            { num: 1, title: "选择操作与目标" },
            { num: 2, title: "检查差异与阶段" },
          ].map((item) => {
            const active = item.num === (review ? 2 : 1);
            const completed = item.num === 1 && !!review;
            return (
              <li
                key={item.num}
                aria-current={active ? "step" : undefined}
                className={
                  active || completed
                    ? "flex items-center gap-2 font-medium text-foreground"
                    : "flex items-center gap-2 text-muted-foreground"
                }
              >
                <span
                  aria-hidden="true"
                  className={`flex size-6 shrink-0 items-center justify-center rounded-full text-xs ${
                    completed
                      ? "bg-success text-success-foreground"
                      : active
                        ? "bg-primary text-primary-foreground"
                        : "border bg-background"
                  }`}
                >
                  {completed ? <Check className="size-3.5" /> : item.num}
                </span>
                <span>{item.title}</span>
              </li>
            );
          })}
        </ol>
        {!review && (
        <div className="space-y-5">
        {directPending && (
          <Notice
            tone="warning"
            title="此转发路径有提交结果待处理"
            action={
              <ActionButton variant="outline" asChild>
                <a href="#routes">
                  确认该次提交结果
                </a>
              </ActionButton>
            }
          />
        )}
        <div className="form-grid grid gap-4 sm:grid-cols-2">
          {initialAction ? (
            <div className="standalone-label grid gap-2 text-sm font-medium">
              操作<strong>{fleetActionLabel[initialAction]}</strong>
            </div>
          ) : (
            <label className="standalone-label grid gap-2 text-sm font-medium">
              操作
              <ChoiceSelect
                aria-label="批量操作"
                value={action}
                options={Object.entries(fleetActionLabel).map(
                  ([value, label]) => ({
                    value,
                    label,
                    disabled:
                      value === "configure" &&
                      !!pendingDeploymentId &&
                      deploymentId === pendingDeploymentId,
                  }),
                )}
                onValueChange={(value) => {
                  touch();
                  setContinuousService(false);
                  if (value) setAction(value as FleetAction);
                }}
              />
            </label>
          )}
          {initialDeploymentId ? (
            <div className="standalone-label grid gap-2 text-sm font-medium">
              转发路径<strong>{deployment?.name || initialDeploymentId}</strong>
              <p className="muted text-sm text-muted-foreground">
                变更计划仅包含这条路径中的所选实例，保留其他路径。
              </p>
            </div>
          ) : (
            <label className="standalone-label grid gap-2 text-sm font-medium">
              已保存的转发路径
              <ChoiceSelect
                aria-label="批量变更转发路径"
                ref={pathSelect}
                value={deploymentId || undefined}
                options={inventory.deployments.map((d) => ({
                  value: d.id,
                  label: d.name,
                }))}
                onValueChange={(value) => {
                  const nextPath = value ?? "";
                  if (nextPath === deploymentId) return;
                  const replacePath = () => {
                    touch();
                    setContinuousService(false);
                    setDeployment(nextPath);
                    setTargets([]);
                    setAssignments({});
                    setSource(undefined);
                  };
                  if (
                    targetIds.length ||
                    Object.keys(assignments).length ||
                    sourceBatchId ||
                    continuousService ||
                    review
                  ) {
                    confirmPathChange({
                      title: "更换转发路径？",
                      description: (
                        <div className="space-y-2">
                          <p>
                            更换后将重新选择实例与执行阶段，并重新检查持续运行设置。
                          </p>
                          {sourceBatchId && <p>历史配置将重新选择。</p>}
                          {review && <p>更换后需重新预览影响与差异。</p>}
                          <p>
                            当前：
                            {deployment?.name || deploymentId || "尚未选择"}
                          </p>
                          <p>
                            更换为：
                            {inventory.deployments.find(
                              (item) => item.id === nextPath,
                            )?.name ||
                              nextPath ||
                              "尚未选择"}
                          </p>
                        </div>
                      ),
                      confirmLabel: "更换路径",
                      cancelLabel: "保留当前路径",
                      restoreFocus: false,
                      onConfirm: replacePath,
                      onClosed: () => pathSelect.current?.focus(),
                    });
                  } else replacePath();
                }}
              />
            </label>
          )}
        </div>
        {action === "rollback" && (
          <>
            <label className="standalone-label grid gap-2 text-sm font-medium">
              历史配置
              <ChoiceSelect
                aria-label="回退到历史配置"
                value={sourceBatchId}
                options={history
                  .filter(
                    (b) =>
                      b.deploymentId === deploymentId &&
                      b.action !== "stop" &&
                      targetIds.every((id) =>
                        b.targets.some(
                          (t) =>
                            t.instanceId === id && t.status === "succeeded",
                        ),
                      ),
                  )
                  .map((b) => ({
                    value: b.id,
                    label: (
                      <span className="grid gap-1">
                        <span>{fleetActionLabel[b.action]}</span>{" "}
                        <span className="text-xs font-normal text-muted-foreground">
                          {dateLabel(b.createdAt)}
                        </span>
                      </span>
                    ),
                  }))}
                onValueChange={(value) => {
                  touch();
                  setSource(value);
                }}
              />
            </label>
            <p className="muted text-sm text-muted-foreground">
              回退历史配置，不恢复历史账号授权、凭据或过期策略；当前权限会重新检查。
            </p>
          </>
        )}
        {canContinue && (
          <div className="space-y-2 rounded-lg border p-4">
            <label className="flex items-start gap-2 text-sm font-medium">
              <Checkbox
                checked={continuousService}
                onCheckedChange={(checked) => {
                  touch();
                  setContinuousService(checked === true);
                }}
              />
              持续运行并有限自动恢复
            </label>
            <p className="text-sm text-muted-foreground">
              授权与配置有效期间自动续期；确认核心异常退出后可按上限自动重启。不勾选则仅授予单次短期运行租约。
            </p>
          </div>
        )}
        {action === "stop" && (
          <Notice tone="warning" title="停止会中断经过这些实例的连接">
            {
              "停止操作会关闭这些实例的持续运行授权；线路在重新检查、执行启动并确认完成前不可用。"
            }
          </Notice>
        )}
        <Section
          title="选择执行范围"
          description={
            deployment && instances.length
              ? "同一阶段一起提交，后续阶段必须等待前一阶段全部确认成功。"
              : undefined
          }
        >
          {!deployment ? (
            <p className="text-sm text-muted-foreground">
              {deploymentId
                ? "所选转发路径已不在当前列表中，请重新检查路径。"
                : inventory.deployments.length
                  ? "先选择已保存的转发路径。"
                  : "暂无已保存的转发路径。在转发路径中保存配置后，可在此安排实例变更。"}
            </p>
          ) : !instances.length ? (
            <p className="text-sm text-muted-foreground">
              此转发路径暂无可选实例。检查路径中的实例配置后，可在此安排变更。
            </p>
          ) : (
            <>
              <label className="standalone-label grid gap-2 text-sm font-medium">
                执行顺序
                <ChoiceSelect
                  aria-label="执行顺序"
                  value={strategy}
                  options={[
                    {
                      value: "together",
                      label: "一起执行",
                      description: "同时提交所选实例",
                    },
                    {
                      value: "sequential",
                      label: "逐个执行",
                      description: "每次确认一个实例",
                    },
                    {
                      value: "canary",
                      label: "先试一个",
                      description: "成功后执行其余实例",
                    },
                    {
                      value: "custom",
                      label: "自定义分组",
                      description: "为实例指定阶段",
                    },
                  ]}
                  onValueChange={(value) => {
                    touch();
                    if (value === "custom")
                      setAssignments(effectiveAssignments);
                    if (value) setStrategy(value);
                  }}
                />
              </label>
              <p className="muted text-sm text-muted-foreground">
                按勾选顺序分配阶段；创建后仍需逐阶段确认执行。
              </p>
              {strategyIssue && <Notice tone="warning" title={strategyIssue} />}
              <ResourceToolbar
                label="筛选执行范围"
                search={
                  <SearchField
                    aria-label="筛选批量变更实例"
                    ref={instanceSearch}
                    placeholder="按服务器或实例名称筛选"
                    value={search}
                    onValueChange={setSearch}
                  />
                }
                filters={
                  <>
                    <ToolbarFilter
                      label="服务器分组"
                      controlId={`${filterId}-group`}
                    >
                      <ChoiceSelect
                        id={`${filterId}-group`}
                        clearable
                        aria-label="筛选服务器分组"
                        placeholder="所有分组"
                        value={group}
                        options={[
                          ...new Set(
                            inventory.hosts
                              .map((h) => h.group)
                              .filter((value): value is string =>
                                Boolean(value),
                              ),
                          ),
                        ].map((value) => ({ value, label: value }))}
                        onValueChange={setGroup}
                      />
                    </ToolbarFilter>
                    <ToolbarFilter
                      label="服务器标签"
                      controlId={`${filterId}-tags`}
                    >
                      <MultiChoice
                        id={`${filterId}-tags`}
                        aria-label="筛选服务器标签"
                        placeholder="所有标签"
                        value={tags}
                        options={[
                          ...new Set(
                            inventory.hosts.flatMap((h) => h.tags || []),
                          ),
                        ].map((value) => ({ value, label: value }))}
                        onValueChange={setTags}
                      />
                    </ToolbarFilter>
                  </>
                }
              />
              <div className={"flex flex-wrap items-center gap-2"}>
                <span>已选择 {targetIds.length} 个实例</span>
                <ActionButton
                  disabled={!visible.length}
                  onClick={() => {
                    touch();
                    setTargets([
                      ...new Set([...targetIds, ...visible.map((i) => i.id)]),
                    ]);
                  }}
                  variant="outline"
                  size="sm"
                >
                  选择筛选结果
                </ActionButton>
                <ActionButton
                  disabled={!targetIds.length}
                  onClick={() => {
                    touch();
                    setTargets([]);
                  }}
                  variant="outline"
                  size="sm"
                >
                  清空选择
                </ActionButton>
              </div>
              <DataTable
                rowKey="id"
                rows={visible}
                page={instancePage} onPageChange={setInstancePage}
                empty={
                  <div className="space-y-3 py-2">
                    <p>没有匹配的实例</p>
                    <ActionButton
                      variant="outline"
                      onClick={() => {
                        setSearch("");
                        setGroup(undefined);
                        setTags([]);
                        instanceSearch.current?.focus();
                      }}
                    >
                      清除筛选
                    </ActionButton>
                  </div>
                }
                count={{
                  total: instances.length,
                  unit: "个可选实例",
                  filtered: !!search.trim() || !!group || tags.length > 0,
                }}
                minWidth={520}
                pageSize={8}
                columns={[
                  {
                    title: "选择",
                    width: 60,
                    render: (_, i) => (
                      <Checkbox
                        aria-label={`选择实例 ${coreName(i)}`}
                        checked={targetIds.includes(i.id)}
                        onCheckedChange={(checked) =>
                          ((e) => {
                            touch();
                            setTargets(
                              e.target.checked
                                ? [...targetIds, i.id]
                                : targetIds.filter((id) => id !== i.id),
                            );
                          })({ target: { checked: checked === true } })
                        }
                      />
                    ),
                  },
                  {
                    title: "实例 / 服务器",
                    render: (_, i) => (
                      <>
                        <strong>{coreName(i)}</strong>
                        <p className="muted text-sm text-muted-foreground">
                          <span className="block">
                            {
                              inventory.hosts.find((h) => h.id === i.hostId)
                                ?.name
                            }
                          </span>{" "}
                          <span className="block">版本 {i.version}</span>
                        </p>
                      </>
                    ),
                  },
                  {
                    title: "阶段",
                    render: (_, i) =>
                      strategy !== "custom" ? (
                        targetIds.includes(i.id) ? (
                          `第 ${effectiveAssignments[i.id]} 阶段`
                        ) : (
                          "未选择"
                        )
                      ) : (
                        <OperationalIntegerInput
                          aria-label={`${coreName(i)} 的执行阶段`}
                          min={1}
                          max={20}
                          disabled={!targetIds.includes(i.id)}
                          value={assignments[i.id] ?? 1}
                          onInputText={(raw) => {
                            touch();
                            setAssignments({ ...assignments, [i.id]: raw });
                          }}
                        />
                      ),
                  },
                ]}
              />
            </>
          )}
        </Section>
        <Accordion type="multiple" defaultValue={[]} className="w-full">
          {[
            {
              key: "policy",
              label: "\u6267\u884C\u7B56\u7565\u6709\u6548\u671F",
              children: (
                <label className="standalone-label grid gap-2 text-sm font-medium">
                  有效秒数
                  <OperationalIntegerInput
                    aria-label="批量变更策略有效秒数"
                    min={30}
                    max={3600}
                    value={leaseSeconds}
                    onInputText={(raw) => {
                      touch();
                      setLease(raw);
                    }}
                  />
                  <span className="muted text-sm text-muted-foreground">
                    这是节点执行策略的短期授权；用户服务沿用原到期时间。
                  </span>
                </label>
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
        <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4 mt-6">
          <ActionButton onClick={close} variant="outline">
            取消
          </ActionButton>
          <ActionButton
            ref={previewAction}
            aria-label="预览影响与差异"
            aria-describedby={
              previewError ? `${feedbackId}-preview` : undefined
            }
            aria-busy={previewPending}
            pending={previewPending}
            disabled={
              directPending ||
              !deploymentId ||
              !targetIds.length ||
              !!strategyIssue
            }
            onClick={() => {
              cancelAbandonFocus();
              creation.resetFeedback();
              revision.current++;
              setReview(null);
              setConfirmed(false);
              inspect.mutate(revision.current);
            }}
            variant="default"
          >
            预览影响与差异
          </ActionButton>
        </div>
        {previewError && (
          <div id={`${feedbackId}-preview`}>
            <ErrorNotice error={previewError} />
          </div>
        )}
        </div>
        )}
        {review && (
          <Section title="变更检查">
            <p>
              <span className="block">
                转发路径：{deployment?.name || review.input.deploymentId}
              </span>{" "}
              <span className="block">
                {fleetActionLabel[review.input.action]}
              </span>
            </p>
            <p>
              <span className="block">{review.plan.targets.length} 个实例</span>{" "}
              <span className="block">
                {review.plan.affectedUsers} 位用户受影响
              </span>
            </p>
            <p>
              {action === "stop"
                ? "所选核心将停止，经过它们的线路暂时不可用。"
                : "所选核心将重启，现有连接可能中断；前一阶段全部确认成功后才会进入下一阶段。"}
            </p>
            {review.input.continuousService ? (
              <Notice tone="info" title="持续运行授权">
                {serviceConsequence(review.input)}
              </Notice>
            ) : (
              <div className="space-y-1.5 text-sm leading-relaxed text-muted-foreground">
                {serviceConsequence(review.input)}
              </div>
            )}
            {review.plan.diagnostics?.map((d, i) => (
              <Notice key={i} tone="warning" title={d} />
            ))}
            <FleetTargets targets={review.plan.targets} />
            <label className="flex items-start gap-2 text-sm leading-relaxed">
              <Checkbox
                checked={confirmed}
                onCheckedChange={(checked) =>
                  ((e) => setConfirmed(e.target.checked))({
                    target: { checked: checked === true },
                  })
                }
              />
              我已确认实例、阶段与影响范围
            </label>
            <div className="form-footer flex flex-wrap items-center justify-between gap-2 border-t pt-4 mt-6">
              <ActionButton
                variant="outline"
                disabled={creation.busy || executingStage1}
                onClick={() => {
                  setReview(null);
                  setConfirmed(false);
                }}
              >
                返回修改
              </ActionButton>
              <div className="flex flex-wrap items-center gap-2">
                <ActionButton
                  disabled={directPending || !confirmed || !review.plan.supported || !creation.available || creation.blocked || executingStage1}
                  ref={createAction}
                  aria-label="仅创建计划"
                  aria-describedby={
                    createError ? `${feedbackId}-create` : undefined
                  }
                  aria-busy={creation.busy && !autoExecuteStage1.current}
                  pending={creation.busy && !autoExecuteStage1.current}
                  onClick={() => {
                    if (!currentInventory || !review || blocksConfigure(review.input)) return;
                    autoExecuteStage1.current = false;
                    beforeCreationOperation("create");
                    void creation.start({ ...review.input,
                      expectedFingerprint: review.plan.fingerprint, leaseSeconds: review.leaseSeconds });
                  }}
                  variant="outline"
                >
                  仅创建计划
                </ActionButton>
                <ActionButton
                  disabled={directPending || !confirmed || !review.plan.supported || !creation.available || creation.blocked || executingStage1}
                  aria-label="创建并执行第 1 阶段"
                  aria-describedby={
                    createError ? `${feedbackId}-create` : undefined
                  }
                  aria-busy={(creation.busy && autoExecuteStage1.current) || executingStage1}
                  pending={(creation.busy && autoExecuteStage1.current) || executingStage1}
                  onClick={() => {
                    if (!currentInventory || !review || blocksConfigure(review.input)) return;
                    autoExecuteStage1.current = true;
                    beforeCreationOperation("create");
                    void creation.start({ ...review.input,
                      expectedFingerprint: review.plan.fingerprint, leaseSeconds: review.leaseSeconds });
                  }}
                  variant="default"
                >
                  创建并执行第 1 阶段
                </ActionButton>
              </div>
            </div>
            {createError && (
              <div id={`${feedbackId}-create`}>
                <ErrorNotice error={createError} />
              </div>
            )}
            <p className="muted text-sm text-muted-foreground">
              选择「仅创建计划」后可在批次详情中逐阶段确认；选择「创建并执行第 1 阶段」将创建计划并立即下发第 1 阶段。
            </p>
          </Section>
        )}
      </div>
      <div
        ref={pendingStatus}
        role="status"
        aria-atomic="true"
        tabIndex={creation.busy ? 0 : -1}
        style={creation.busy ? { paddingBlock: 8 } : undefined}
      >
        {creation.busy && <p>{creationMode === "lookup" ? "正在查询批次创建结果…" : "正在创建待执行批次…"}</p>}
      </div>
    </TaskSheet>
  );
}
function FleetTargets({
  targets,
  selected,
  onSelect,
  onRetryTarget,
  retryDisabled = false,
}: {
  targets: FleetTarget[];
  selected?: string[];
  onSelect?: (ids: string[]) => void;
  onRetryTarget?: (instanceId: string) => void;
  retryDisabled?: boolean;
}) {
  return (
    <DataTable
      rowKey="instanceId"
      rows={targets}
      minWidth={610}
      pageSize={0}
      expandedRow={(t) => (
        <div className="space-y-3 break-words text-sm">
          {t.affectedRouteIds?.length ? (
            <div className="space-y-1">
              <p className="font-medium">受影响线路</p>
              <ul aria-label="受影响线路" className="list-disc space-y-1 pl-5">
                {t.affectedRouteIds.map(id => <li key={id}>{t.affectedRouteNames?.[id] || id}</li>)}
              </ul>
            </div>
          ) : <p>无受影响线路</p>}
          <p>变更文件：{t.changes?.join("、") || "无文件内容变化"}</p>
          {t.configDiff?.map((diff) => (
            <details
              key={diff.path}
              className="rounded-lg border bg-muted/20 p-3 [&_summary]:cursor-pointer [&_summary]:font-medium [&_summary]:break-all [&_summary]:mb-3"
            >
              <summary>{diff.path}</summary>
              <div className="form-grid grid gap-4 sm:grid-cols-2">
                <div>
                  <h4 className="text-sm font-medium">变更前</h4>
                  <CodePreview content={diff.before || "（无）"} />
                </div>
                <div>
                  <h4 className="text-sm font-medium">变更后</h4>
                  <CodePreview content={diff.after || "（移除）"} />
                </div>
              </div>
            </details>
          ))}
          {t.diagnostics?.map((d, i) => (
            <Notice key={i} tone="warning" title={d} />
          ))}
          {t.attempts?.map((a) => (
            <p key={a.number}>
              <span className="block font-medium">
                第 {a.number} 次 {fleetStatus(a.status)}
              </span>{" "}
              <span className="block">{fleetAttemptFeedback(a)}</span>{" "}
              <span className="block text-muted-foreground">
                {dateLabel(a.observedAt || a.queuedAt)}
              </span>
            </p>
          ))}
        </div>
      )}
      columns={[
        ...(onSelect
          ? [
              {
                title: "重试",
                width: 60,
                render: (_: unknown, t: FleetTarget) => (
                  <Checkbox
                    aria-label={`选择重试 ${t.name || t.instanceId}`}
                    checked={selected?.includes(t.instanceId)}
                    disabled={t.status !== "failed"}
                    onCheckedChange={(checked) =>
                      ((e) =>
                        onSelect(
                          e.target.checked
                            ? [...(selected || []), t.instanceId]
                            : (selected || []).filter(
                                (id) => id !== t.instanceId,
                              ),
                        ))({ target: { checked: checked === true } })
                    }
                  />
                ),
              },
            ]
          : []),
        {
          title: "实例",
          render: (_, t) => (
            <>
              <a
                href={t.nodeId ? coreWorkspaceHash(t.nodeId, t.instanceId, "#fleet") : "#servers"}
                className="font-semibold text-primary underline-offset-4 hover:underline"
              >
                {t.name || t.instanceId}
              </a>
              <p className="muted text-sm text-muted-foreground">
                {t.adapterId?.replace("routeweaver/", "")}{" "}
                {t.currentVersion && t.currentVersion !== t.coreVersion
                  ? `${t.currentVersion} → ${t.coreVersion}`
                  : t.coreVersion}
              </p>
              {t.releasePlatform && (
                <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-2 gap-y-1 text-xs text-muted-foreground">
                  <dt>Agent 平台</dt>
                  <dd className="break-all">{t.agentPlatform || "未上报"}</dd>
                  <dt>发行包平台</dt>
                  <dd className="break-all">{t.releasePlatform}</dd>
                </dl>
              )}
            </>
          ),
        },
        { title: "阶段", render: (_, t) => t.stage + 1 },
        { title: "影响用户", accessor: "affectedUsers" },
        {
          title: "状态",
          render: (_, t) => (
            <div className="flex flex-wrap items-center gap-2">
              <StatusBadge tone={t.agentPlatform && t.releasePlatform && t.agentPlatform !== t.releasePlatform || !t.supported ? "warning" : fleetStatusTone(t.status)}>
                {t.agentPlatform && t.releasePlatform && t.agentPlatform !== t.releasePlatform
                  ? "平台不匹配"
                  : t.supported ? fleetStatus(t.status) : "不支持此操作"}
              </StatusBadge>
              {onRetryTarget && t.status === "failed" && (
                <ActionButton
                  size="sm"
                  variant="outline"
                  disabled={retryDisabled}
                  aria-label={`重试 ${t.name || t.instanceId}`}
                  onClick={() => onRetryTarget(t.instanceId)}
                >
                  重试
                </ActionButton>
              )}
            </div>
          ),
        },
      ]}
    />
  );
}
// Only queued/pending are evidence of a submitted operation. Keep terminal,
// unknown and future statuses distinct, including mixed stages.
function stageFeedback(targets: FleetTarget[]): string {
  if (targets.every((target) => target.status === "succeeded"))
    return "本阶段已完成";
  const messages: string[] = [];
  if (
    targets.some(
      (target) => !target.supported || target.status === "unsupported",
    )
  )
    messages.push("有实例不支持此操作，请查看目标详情。");
  if (targets.some((target) => target.status === "failed"))
    messages.push("有实例失败，请在上方选择失败目标后重试");
  if (targets.some((target) => target.status === "superseded"))
    messages.push("有实例已被后续变更替代，请检查当前配置。");
  if (targets.some((target) => target.status === "unknown"))
    messages.push("有实例结果未确认，请先查看实际运行状态。");
  if (
    targets.some(
      (target) =>
        ![
          "planned",
          "queued",
          "pending",
          "succeeded",
          "failed",
          "unsupported",
          "superseded",
          "unknown",
        ].includes(target.status),
    )
  )
    messages.push("有实例状态无法识别，请刷新进度并检查实际运行状态。");
  if (targets.some((target) => ["queued", "pending"].includes(target.status)))
    messages.push("有实例已提交，等待节点确认。");
  if (targets.some((target) => target.status === "planned"))
    messages.push(
      targets.every((target) => target.status === "planned") &&
        messages.length === 0
        ? "等待前序阶段全部确认成功后才能执行"
        : "仍有实例尚未执行。",
    );
  return messages.join(" ");
}

export function FleetBatchDetail({
  id,
  onClose,
  returnFocusFallback,
}: {
  id: string;
  onClose: () => void;
  returnFocusFallback?: () => HTMLElement | null;
}) {
  const client = useQueryClient(),
    confirm = useConfirm();
  const query = useQuery({
    queryKey: ["fleet-batch", id],
    queryFn: ({ signal }) => request<FleetBatch>(`${base}/${id}`, { signal }),
    refetchInterval: (q) => (q.state.data?.status === "pending" ? 5000 : false),
  });
  const [selected, setSelected] = useState<string[]>([]);
  const [operation, setOperation] = useState<{
    endpoint: string;
    body: {
      requestId: string;
      stage?: number;
      targetIds?: string[];
    };
  } | null>(null);
  const execute = useMutation({
    mutationFn: (op: NonNullable<typeof operation>) =>
      post<FleetBatch>(`${base}/${id}/${op.endpoint}`, op.body),
    onSuccess: async (value) => {
      // Older progress reads must not replace this confirmed mutation result.
      await client.cancelQueries({ queryKey: ["fleet-batch", id], exact: true });
      client.setQueryData(["fleet-batch", id], value);
      client.invalidateQueries({ queryKey: ["fleet-batches"] });
      client.invalidateQueries({ queryKey: ["instance-state"] });
      setSelected([]);
      setOperation(null);
    },
    onError: () => query.refetch(),
  });
  const batch = query.data;
  const progressReady =
    query.isSuccess &&
    !query.isPending &&
    !query.isError &&
    !query.isPaused &&
    !execute.isPending;
  const failedTargetIds = (batch?.targets || [])
    .filter((t) => t.status === "failed")
    .map((t) => t.instanceId);
  const begin = (stage?: number, explicitTargetIds?: string[]) => {
    if (!progressReady || execute.isPending) return;
    const retry = stage === undefined;
    const sourceIds = explicitTargetIds ?? selected;
    const targetIds = sourceIds.filter((id) =>
      batch?.targets.some((t) => t.instanceId === id && t.status === "failed"),
    );
    if (retry && targetIds.length === 0) return;
    const op = {
      endpoint: retry ? "retry" : "execute",
      body: {
        requestId: newID("fleet-request"),
        ...(retry ? { targetIds } : { stage }),
      },
    };
    const targets = (batch?.targets || []).filter((target) =>
      retry ? targetIds.includes(target.instanceId) : target.stage === stage,
    );
    const nameCounts = new Map<string, number>();
    for (const target of targets) {
      const name = target.name || target.instanceId;
      nameCounts.set(name, (nameCounts.get(name) || 0) + 1);
    }
    confirm({
      title: retry
        ? `重试 ${targetIds.length} 个失败实例？`
        : `执行第 ${stage! + 1} 阶段？`,
      description: (
        <div className="space-y-3">
          <p>
            {batch?.action === "stop"
              ? "所选实例将停止，相关连接会中断。"
              : "所选实例将重启并应用已检查的配置，当前连接可能中断。成功实例不会重复执行。"}
          </p>
          {batch && (
            <div className="space-y-1.5">
              {serviceConsequence(batch)}
            </div>
          )}
          <div className="space-y-1">
            <p>本次目标</p>
            <ul aria-label="本次目标" className="list-disc space-y-1 pl-5 wrap-anywhere">
              {targets.map((target) => {
                const name = target.name || target.instanceId;
                return <li key={target.instanceId}>{name}{(nameCounts.get(name) || 0) > 1 ? `（${target.instanceId}）` : ""}</li>;
              })}
            </ul>
          </div>
        </div>
      ),
      confirmLabel: retry ? "确认重试" : "确认执行",
      cancelLabel: "取消",
      onConfirm: () => {
        // A confirmation keeps its opening closure. Read the current cache before
        // authorizing a new request, including refreshes completed while it was open.
        const current = client.getQueryState<FleetBatch>(["fleet-batch", id]);
        if (current?.status !== "success" || current.fetchStatus === "paused" || current.data !== batch) {
          throw new Error("批次进度尚未检查。请取消，刷新进度后重新确认。");
        }
        setOperation(op);
        return execute.mutateAsync(op).catch(() => {});
      },
    });
  };
  return (
    <TaskSheet
      returnFocusFallback={returnFocusFallback}
      bodyProps={{ className: "space-y-5" }}
      title="批量变更进度"
      open
      onOpenChange={(next) => {
        if (!next)
          (() => {
            if (!execute.isPending) onClose();
          })();
      }}
      size="xl"
    >
      <ErrorNotice error={execute.error} />
      {batch && (query.isError || query.isPaused) && (
        <Notice tone={query.isError ? "warning" : "info"}>
          {query.isPaused
            ? "等待网络连接，以下为上次读取的批次进度。暂不能开始新的执行或目标重试。"
            : "批次进度刷新失败，以下为上次读取的记录。请刷新进度后再开始新的执行或目标重试。"}
        </Notice>
      )}
      <QueryState
        loading={query.isPending}
        paused={query.isPaused}
        loadingLayout="summary"
        error={batch ? null : query.error}
        retry={() => query.refetch()}
      >
        {batch && (
          <>
            <div className="section-heading flex flex-wrap items-start justify-between gap-3 mb-4">
              <div>
                <h2 className="text-base font-semibold tracking-tight">
                  {fleetActionLabel[batch.action]}
                </h2>
                <p>
                  <span className="block">{dateLabel(batch.createdAt)}</span>{" "}
                  <span className="block">
                    {batch.affectedUsers} 位用户受影响
                  </span>
                </p>
              </div>
              <StatusBadge tone={fleetStatusTone(batch.status)}>{fleetStatus(batch.status)}</StatusBadge>
            </div>
            <p className="mb-4 text-sm text-muted-foreground">
              {batch.continuousService
                ? "本批次包含持续运行授权。当前授权与恢复状态可在实例详情查看。"
                : "本批次不授予持续运行权限。"}
            </p>
            <FleetTargets
              targets={batch.targets}
              selected={selected}
              onSelect={setSelected}
              onRetryTarget={(instanceId) => begin(undefined, [instanceId])}
              retryDisabled={execute.isPending || !progressReady}
            />
            <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4 mt-6">
              <ActionButton onClick={() => query.refetch()} variant="outline">
                刷新进度
              </ActionButton>
              {failedTargetIds.length > 0 && (
                <ActionButton
                  disabled={execute.isPending || !progressReady}
                  onClick={() => begin(undefined, failedTargetIds)}
                  variant="default"
                >
                  重试全部失败实例
                </ActionButton>
              )}
              <ActionButton
                disabled={
                  !selected.some((id) =>
                    batch.targets.some(
                      (t) => t.instanceId === id && t.status === "failed",
                    ),
                  ) || execute.isPending || !progressReady
                }
                onClick={() => begin()}
                variant="outline"
              >
                重试所选失败目标
              </ActionButton>
            </div>
            {operation && (execute.isError || execute.isPending) && (
              <ActionButton
                pending={execute.isPending}
                keepFocusableWhilePending
                onClick={() => execute.mutate(operation)}
                variant="outline"
              >
                重新提交同一请求
              </ActionButton>
            )}
            <Section title="分阶段执行" variant="plain">
              <div className="stage-actions grid gap-3">
                {[...new Set(batch.targets.map((t) => t.stage))]
                  .sort((a, b) => a - b)
                  .map((stage) => {
                    const targets = batch.targets.filter(
                        (t) => t.stage === stage,
                      ),
                      ready =
                        targets.every(
                          (t) => t.supported && t.status === "planned",
                        ) &&
                        batch.targets
                          .filter((t) => t.stage < stage)
                          .every((t) => t.status === "succeeded");
                    return (
                      <div
                        className="subscription-row flex flex-wrap items-center justify-between gap-3 rounded-lg border bg-card p-4"
                        key={stage}
                      >
                        <div>
                          <strong>
                            第 {stage + 1} 阶段
                            <span className="ml-3 font-normal text-muted-foreground">
                              {targets.length} 个实例
                            </span>
                          </strong>
                          <p className="muted text-sm text-muted-foreground">
                            {
                              targets.filter((t) => t.status === "succeeded")
                                .length
                            }{" "}
                            个已确认完成
                          </p>
                          {!ready && (
                            <p className="muted text-sm text-muted-foreground">
                              {stageFeedback(targets)}
                            </p>
                          )}
                        </div>
                        <ActionButton
                          disabled={!ready || execute.isPending || !progressReady}
                          onClick={() => begin(stage)}
                          variant="default"
                        >
                          执行第 {stage + 1} 阶段
                        </ActionButton>
                      </div>
                    );
                  })}
              </div>
            </Section>
            <p className="muted text-sm text-muted-foreground">
              等待确认或结果不明的实例不会自动重试。请先查看对应实例的实际运行状态。
              <a href="#servers" className="ml-1 text-primary underline-offset-4 hover:underline">
                查看服务器与实例状态
              </a>
            </p>
          </>
        )}
      </QueryState>
    </TaskSheet>
  );
}
