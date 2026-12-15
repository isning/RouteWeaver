import type { SourceApplyRecovery } from "./SourceApplyButton";
import { TaskSheet } from "@/ui-patterns/task-overlays";
import { PageNavigation } from "@/ui-patterns/page-navigation";
import { ActionButton } from "@/ui-patterns/actions";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import { Notice } from "@/ui-patterns/notice";
import {
  sourceHasFailure,
  sourceIssueText,
  sourceStatusUnknown,
} from "./source-failure";
import { invalidateOutputInputs } from "./output-comparison";
import { useLayoutEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { APIError, post, request } from "./api";
import { diagnosticText } from "./model";
import { useUnsavedChanges } from "./navigation";
import type { Source, SourceApplicationResult, SourceChange } from "./types";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import {
  sourceAcceptanceReceipt,
  sourceChangeFields,
  type SourceAcceptanceReceipt,
} from "./SourceUpdateContinuation";
const kinds: Record<string, string> = {
  collection: "集合",
  profile: "客户端配置",
  group: "分组",
  default: "默认流量",
  rule: "分流规则",
  subscription: "已发布订阅",
};
const extractionLimits = [
  {
    code: "connection-extraction",
    text: "完整配置中的其他设置不会随节点导入。",
  },
  {
    code: "non-connection-outbound",
    text: "已跳过内置直连、拦截和策略分组，仅提取连接选项。",
  },
  {
    code: "non-connection-endpoint",
    text: "已跳过不支持的端点类型，仅提取可作为连接选项的条目。",
  },
  {
    code: "non-connection-xray-outbound",
    text: "已跳过 Xray 直连、拦截或其他非代理出站，仅提取可作为连接选项的条目。",
  },
];
function ImportDiagnostics({
  diagnostics = [],
}: {
  diagnostics: Source["diagnostics"];
}) {
  const groups = extractionLimits
    .map((limit) => ({
      ...limit,
      items: diagnostics.filter(
        (item) => typeof item === "object" && item.code === limit.code,
      ),
    }))
    .filter((group) => group.items.length);
  const other = diagnostics.filter(
    (item) =>
      typeof item === "string" ||
      !extractionLimits.some((limit) => limit.code === item.code),
  );
  const indexOf = (item: (typeof diagnostics)[number]) =>
    typeof item === "object" &&
    "index" in item &&
    typeof item.index === "number" &&
    item.index > 0
      ? item.index
      : undefined;
  return (
    <>
      {groups.length > 0 && (
        <Notice tone="warning" title="仅导入连接选项">
          {
            <ul className="source-import-limits list-disc space-y-2 pl-5 text-sm">
              {groups.map((group) => {
                const indexes = group.items.flatMap(
                  (item) => indexOf(item) ?? [],
                );
                const sections = [...new Set(group.items.flatMap((item) =>
                  typeof item === "object" && Array.isArray(item.sections)
                    ? item.sections.filter((section): section is string => typeof section === "string")
                    : [],
                ))];
                return (
                  <li key={group.code}>
                    <span>{group.text}</span>
                    {sections.length > 0 && (
                      <div>未迁移：{sections.join("、")}</div>
                    )}
                    {group.items.length > 1 && (
                      <span>（{group.items.length} 条提示）</span>
                    )}
                    {indexes.length > 0 && (
                      <div>原始条目：第 {indexes.join("、")} 项</div>
                    )}
                  </li>
                );
              })}
            </ul>
          }
        </Notice>
      )}
      {other.map((item, index) => (
        <Notice key={index} tone="warning" title="导入需注意">
          {
            <>
              {indexOf(item) ? `第 ${indexOf(item)} 项：` : ""}
              {diagnosticText(item)}
            </>
          }
        </Notice>
      ))}
    </>
  );
}
function Changes({ title, items }: { title: string; items: SourceChange[] }) {
  const [page, setPage] = useState(1);
  const currentPage = Math.min(page, Math.max(1, Math.ceil(items.length / 12)));
  if (!items.length) return null;
  return (
    <section className="source-change-section my-6 space-y-3 [&>h3]:text-sm [&>h3]:font-medium">
      <h3 className="flex flex-wrap items-baseline gap-2">
        <span>{title}</span>{" "}
        <span className="text-muted-foreground">{items.length}</span>
      </h3>
      <ul className="source-change-list divide-y overflow-hidden rounded-lg border [&>li]:flex [&>li]:flex-wrap [&>li]:items-center [&>li]:justify-between [&>li]:gap-2 [&>li]:px-4 [&>li]:py-3 [&>li]:wrap-anywhere">
        {items.slice((currentPage - 1) * 12, currentPage * 12).map((item) => (
          <li key={item.id}>
            <span className="source-change-identity flex min-w-0 flex-col gap-1">
              <span>{item.name}</span>
              {item.beforeConnection && (
                <small className="muted text-sm text-muted-foreground">
                  {item.beforeConnection}
                </small>
              )}
              {item.afterConnection &&
                item.afterConnection !== item.beforeConnection && (
                  <small className="muted text-sm text-muted-foreground">
                    {item.beforeConnection ? "→ " : ""}
                    {item.afterConnection}
                  </small>
                )}
            </span>
            {item.fields?.length ? (
              <span className="source-change-fields flex flex-wrap gap-1">
                {item.fields.map((field) => (
                  <Badge key={field} variant="secondary">
                    {sourceChangeFields[field] || "连接设置"}
                  </Badge>
                ))}
              </span>
            ) : null}
          </li>
        ))}
      </ul>
      {items.length > 12 && (
        <PageNavigation
          page={currentPage}
          pageSize={12}
          total={items.length}
          onPageChange={setPage}
        />
      )}
    </section>
  );
}
interface SourceUpdateReviewProps {
  source: Source | null;
  recovery?: SourceApplyRecovery;
  onClose: (source?: Source) => void;
  onAccepted?: (receipt: SourceAcceptanceReceipt, source: Source) => void;
  onRejected?: (source: Source) => void;
  /** Explicit use of a read-back accepted snapshot, never an acceptance receipt. */
  onUseCurrent?: (source: Source) => void;
}
export function SourceUpdateReview(props: SourceUpdateReviewProps) {
  return props.source ? (
    <SourceReviewSession
      key={`${props.source.id}/${props.source.revision}/${props.source.candidate?.id}`}
      {...props}
      source={props.source}
    />
  ) : null;
}
function SourceReviewSession({
  source: initial,
  recovery,
  onClose,
  onAccepted,
  onRejected,
  onUseCurrent,
}: Omit<SourceUpdateReviewProps, "source"> & {
  source: Source;
}) {
  const client = useQueryClient();
  const message = toast;
  const [source, setSource] = useState(initial);
  const [identityMapping, setIdentityMapping] = useState<Record<string, string>>({});
  const [needsVerification, setNeedsVerification] = useState(
    !!recovery || !initial.candidate,
  );
  const [needsRefresh, setNeedsRefresh] = useState(false);
  const [operationError, setOperationError] = useState<Error | null>(
    recovery?.error ?? null,
  );
  const [appliedSummary, setAppliedSummary] = useState<{
    source: Source;
    affectedSubscriptions: Array<{ id: string; name: string; profileName?: string }>;
  } | null>(null);
  const alive = useRef(true);
  const running = useRef(false);
  const summary = useRef<HTMLDivElement>(null);
  const attempted = useRef<{
    id: string;
    revision?: string;
    conflict: boolean;
  } | null>(
    recovery
      ? {
          id: recovery.candidateId,
          revision: recovery.sourceRevision,
          conflict: recovery.conflict,
        }
      : null,
  );
  useLayoutEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
    };
  }, []);
  const invalidate = () => {
    for (const key of [
      "sources",
      "collections",
      "profiles",
      "outputs",
      "overview",
    ])
      client.invalidateQueries({ queryKey: [key] });
  };
  const validResult = <T extends Source>(value: T) => {
    if (!value || value.id !== initial.id || !value.revision)
      throw new Error("来源返回的状态不完整，请查看当前状态。");
    return value;
  };
  const decision = useMutation({
    onMutate: (action) => {
      if (action === "accept") invalidateOutputInputs(client);
    },
    mutationFn: async (action: "accept" | "reject") => {
      const reviewed = source;
      attempted.current = {
        id: reviewed.candidate!.id,
        revision: reviewed.revision,
        conflict: false,
      };
      const result = validResult(
        await post<SourceApplicationResult>(
          action === "accept"
            ? `/me/sources/${encodeURIComponent(reviewed.id)}/apply`
            : `/me/sources/${encodeURIComponent(reviewed.id)}/candidate/reject`,
          {
            candidateId: reviewed.candidate!.id,
            sourceRevision: reviewed.revision,
            ...(action === "accept" && Object.keys(identityMapping).length
              ? { identityMapping: Object.fromEntries(Object.entries(identityMapping).map(([incoming, previous]) => [incoming, previous === "new" ? "" : previous])) }
              : {}),
          },
        ),
      );
      if (
        result.candidate ||
        (action === "accept" && (!result.enabled || !result.snapshot))
      )
        throw new Error("来源的当前状态需要检查。");
      const affectedSubscriptions =
        action === "accept"
          ? (reviewed.candidate?.affected || [])
              .filter((item) => item.kind === "subscription")
              .map((item) => ({
                id: item.id,
                name: item.name,
                profileName: item.profileName,
              }))
          : [];
      return {
        source: result,
        receipt:
          action === "accept"
            ? sourceAcceptanceReceipt(reviewed, result)
            : null,
        affectedSubscriptions,
      };
    },
    onSuccess: ({ source: result, receipt, affectedSubscriptions }, action) => {
      invalidate();
      if (!alive.current) return;
      if (action === "accept") {
        setSource(result);
        if (affectedSubscriptions.length > 0) {
          setAppliedSummary({ source: result, affectedSubscriptions });
        }
        if (receipt && onAccepted) {
          onAccepted(receipt, result);
          return;
        }
        message.success("来源已更新，已发布订阅未改变");
        if (affectedSubscriptions.length === 0) onClose(result);
        return;
      }
      if (action === "reject" && onRejected) onRejected(result);
      else {
        message.success(
          result.snapshot
            ? "已保留原有选项"
            : "未导入候选选项，来源输入仍已保存",
        );
        onClose(result);
      }
    },
    onError: (error) => {
      if (!alive.current) return;
      if (attempted.current)
        attempted.current.conflict =
          error instanceof APIError && error.status === 409;
      setNeedsVerification(true);
      setOperationError(error);
    },
    onSettled: (_data, _error, action) => {
      if (action === "accept") invalidateOutputInputs(client);
      running.current = false;
    },
  });
  const inspect = useMutation({
    onMutate: (action) => {
      if (action === "refresh") invalidateOutputInputs(client);
    },
    mutationFn: async (action: "verify" | "refresh") =>
      validResult(
        await (action === "verify"
          ? request<Source>(`/me/sources/${encodeURIComponent(source.id)}`)
          : post<Source>(
              `/me/sources/${encodeURIComponent(source.id)}/refresh`,
            )),
      ),
    onSuccess: (result, action) => {
      invalidate();
      if (!alive.current) return;
      if (result.candidate?.id !== source.candidate?.id) setIdentityMapping({});
      setSource(result);
      setNeedsVerification(false);
      setOperationError(null);
      setNeedsRefresh(
        action === "verify" &&
          !!attempted.current?.conflict &&
          attempted.current.id === result.candidate?.id &&
          attempted.current.revision === result.revision,
      );
      decision.reset();
    },
    onError: (error, action) => {
      if (!alive.current) return;
      setOperationError(error);
      const retained =
        error instanceof APIError && error.status === 422
          ? (
              error.details as {
                source?: Source;
              }
            )?.source
          : undefined;
      if (retained?.id === source.id && retained.revision) {
        if (retained.candidate?.id !== source.candidate?.id) setIdentityMapping({});
        setSource(retained);
        setNeedsVerification(false);
        setNeedsRefresh(false);
      } else if (action === "refresh") setNeedsVerification(true);
    },
    onSettled: (_data, _error, action) => {
      if (action === "refresh") invalidateOutputInputs(client);
      running.current = false;
    },
  });
  const busy = decision.isPending || inspect.isPending;
  useUnsavedChanges(busy);
  const candidate = source.candidate;
  const conflicts = candidate?.identityConflicts ?? [];
  const identityMappingComplete = conflicts.every((conflict) =>
    conflict.incoming.every((entry) => !!identityMapping[entry.id]),
  ) && (() => {
    const previousIDs = Object.values(identityMapping).filter((value) => value !== "new");
    return new Set(previousIDs).size === previousIDs.length;
  })();
  const firstImport = !source.snapshot;
  const canUseCurrent =
    source.enabled && !!source.snapshot && !candidate && !needsVerification;
  const focusSummary = () => summary.current?.focus();
  useLayoutEffect(() => {
    focusSummary();
    // A read-back can replace the pressed action within the same pointer
    // gesture. Restore the summary after that DOM transition settles.
    const owner = summary.current;
    const frame = requestAnimationFrame(() => {
      // Only recover focus lost when the pressed action disappeared. A user
      // may already have chosen Verify (or another live control) before this
      // frame; the previous transition must not take that newer focus away.
      if (owner !== summary.current || !owner?.isConnected) return;
      const focused = document.activeElement;
      if (focused === document.body || focused === document.documentElement)
        owner.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, [source.revision, source.candidate?.id, needsVerification, needsRefresh]);
  const decide = (action: "accept" | "reject", detail: number) => {
    if (
      detail > 1 ||
      running.current ||
      !candidate ||
      needsVerification ||
      needsRefresh
    )
      return;
    running.current = true;
    setOperationError(null);
    decision.mutate(action);
  };
  const inspectSource = (action: "verify" | "refresh", detail: number) => {
    if (detail > 1 || running.current) return;
    running.current = true;
    setOperationError(null);
    inspect.mutate(action);
  };
  const stale = attempted.current?.conflict;
  return (
    <TaskSheet
      title={
        candidate ? (firstImport ? "查看导入变化" : "查看变化") : "检查来源状态"
      }
      open
      footer={
        <div
          className="form-footer flex flex-wrap items-center justify-end gap-2"
          onKeyDownCapture={(event) => {
            if (event.repeat && (event.key === "Enter" || event.key === " "))
              event.preventDefault();
          }}
        >
          {appliedSummary ? (
            <>
              <ActionButton
                key="close-applied"
                variant="outline"
                onClick={() => onClose(appliedSummary.source)}
              >
                完成
              </ActionButton>
              <ActionButton key="sync-affected-subscriptions" variant="default" asChild>
                <a
                  href="#subscriptions"
                  onClick={() => onClose(appliedSummary.source)}
                >
                  前往同步受影响的订阅（{appliedSummary.affectedSubscriptions.length}）
                </a>
              </ActionButton>
            </>
          ) : candidate ? (
            <>
              <ActionButton
                key="defer-candidate"
                disabled={busy}
                onClick={() => onClose(source)}
                variant="ghost"
              >
                稍后处理
              </ActionButton>
              <ActionButton
                key="reject-candidate"
                aria-label="忽略本次更新"
                disabled={busy || needsVerification || needsRefresh}
                onClick={(event) => decide("reject", event.detail)}
                variant="outline"
              >
                忽略本次更新
              </ActionButton>
              <ActionButton
                key="accept-candidate"
                aria-label="应用更新"
                aria-busy={
                  decision.isPending && decision.variables === "accept"
                }
                disabled={busy || needsVerification || needsRefresh || !identityMappingComplete}
                onClick={(event) => decide("accept", event.detail)}
                variant="default"
                pending={
                  !!(decision.isPending && decision.variables === "accept")
                }
              >
                应用更新
              </ActionButton>
            </>
          ) : (
            <>
              <ActionButton
                key="return-current"
                disabled={busy}
                onClick={() => onClose(source)}
                variant="outline"
              >
                {onUseCurrent ? "返回草稿" : "返回来源"}
              </ActionButton>
              {onUseCurrent && canUseCurrent && (
                <ActionButton
                  key="use-current"
                  aria-label="使用当前节点"
                  disabled={busy}
                  onClick={(event) => {
                    if (event.detail <= 1 && !running.current)
                      onUseCurrent(source);
                  }}
                  variant="default"
                >
                  使用当前节点
                </ActionButton>
              )}
            </>
          )}
        </div>
      }
      onOpenChange={(nextOpen) => {
        if (!nextOpen)
          (() => {
            if (!running.current) onClose(source);
          })();
      }}
      onReady={() =>
        ((open) => {
          if (open) focusSummary();
        })(true)
      }
      onClosed={() =>
        ((open) => {
          if (open) focusSummary();
        })(false)
      }
      size="lg"
    >
      <div
        ref={summary}
        tabIndex={-1}
        aria-label="来源检查摘要"
        className="source-review-summary rounded-sm focus-visible:outline-2 focus-visible:outline-offset-4 focus-visible:outline-ring"
      >
        <p className="source-update-intro mb-6 flex min-w-0 flex-col gap-2 rounded-lg border bg-muted/30 p-4 wrap-anywhere [&>span]:text-sm [&>span]:text-muted-foreground">
          <strong>{source.name}</strong>
          <span>
            {candidate
              ? firstImport
                ? `${candidate.diff.afterCount} 个待导入节点`
                : `${candidate.diff.beforeCount} 个节点 → ${candidate.diff.afterCount} 个节点`
              : source.snapshot
                ? `${source.snapshot.endpoints.length} 个当前节点`
                : "尚无可用节点"}
          </span>
        </p>
        {appliedSummary ? (
          <Notice tone="success" title="来源更新已应用">
            <p>
              来源节点快照已更新。有 {appliedSummary.affectedSubscriptions.length} 份已发布订阅引用了此来源，当前仍保留原版本，可前往「我的订阅」检查并同步。
            </p>
          </Notice>
        ) : !candidate ? (
          <p role="status">当前没有待检查内容</p>
        ) : null}
      </div>
      {needsVerification && (
        <Notice
          tone="warning"
          title={
            stale
              ? "来源或相关选择已变化"
              : attempted.current
                ? "尚未确认这次选择的结果"
                : "先检查当前来源状态"
          }
          action={
            <ActionButton
              aria-label="查看当前状态"
              aria-busy={inspect.isPending}
              onClick={(event) => inspectSource("verify", event.detail)}
              variant="outline"
              pending={!!inspect.isPending}
            >
              查看当前状态
            </ActionButton>
          }
        >
          {"本次仅检查已保存的来源状态。获取最新订阅内容需另行刷新来源。"}
        </Notice>
      )}
      {needsRefresh && (
        <Notice
          tone="warning"
          title="待检查内容尚未更新"
          action={
            <ActionButton
              aria-label="重新获取来源"
              aria-busy={inspect.isPending}
              onClick={(event) => inspectSource("refresh", event.detail)}
              variant="outline"
              pending={!!inspect.isPending}
            >
              重新获取来源
            </ActionButton>
          }
        >
          {"相关选择已变化。重新获取来源后，请检查新的内容。"}
        </Notice>
      )}
      {operationError && (
        <Notice
          className="form-error my-3"
          tone="error"
          title={operationError.message}
        />
      )}
      {sourceIssueText(source) && !candidate && (
        <Notice
          tone="warning"
          title={
            sourceStatusUnknown(source)
              ? "来源状态待确认"
              : "最近一次导入未完成"
          }
        >
          {
            <>
              {sourceIssueText(source)}
              {source.snapshot && sourceHasFailure(source) && (
                <p>导入失败时保留之前的节点，可修正输入后重试。</p>
              )}
            </>
          }
        </Notice>
      )}
      {!source.enabled && (
        <Notice tone="warning" title="来源已暂停">
          {"启用来源后，其中同步的节点才会恢复可用。"}
        </Notice>
      )}
      {candidate && (
        <>
          {conflicts.length > 0 && (
            <section aria-label="确认节点对应关系" className="my-6 space-y-4 rounded-lg border p-4">
              <div>
                <h3 className="font-medium">确认节点对应关系</h3>
                <p className="mt-1 text-sm text-muted-foreground">部分节点的连接信息同时发生变化，无法自动判断是否为原节点。请逐项选择对应的原节点，或将其作为新节点导入。</p>
              </div>
              {conflicts.flatMap((conflict) => conflict.incoming.map((entry) => (
                <label key={entry.id} className="grid min-w-0 gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(12rem,1fr)] sm:items-center">
                  <span className="min-w-0 truncate text-sm">{entry.name || "未命名节点"}</span>
                  <Select value={identityMapping[entry.id] ?? ""} onValueChange={(value) => setIdentityMapping((current) => ({ ...current, [entry.id]: value }))}>
                    <SelectTrigger aria-label={`选择「${entry.name || "未命名节点"}」对应的原节点`}><SelectValue placeholder="选择原节点" /></SelectTrigger>
                    <SelectContent>
                      {conflict.previous.map((previous) => <SelectItem key={previous.id} value={previous.id}>{previous.name || "未命名节点"}</SelectItem>)}
                      <SelectItem value="new">作为新节点</SelectItem>
                    </SelectContent>
                  </Select>
                </label>
              )))}
            </section>
          )}
          {candidate.diff.afterCount === 0 && (
            <Notice tone="warning" title="此来源现在不含连接选项">
              {firstImport
                ? "未解析出可导入的节点。"
                : "确认后将清空此来源下的全部节点，引用这些节点的分流策略需重新指定。"}
            </Notice>
          )}
          <Changes title="移除" items={candidate.diff.removed} />
          <Changes title="连接变更" items={candidate.diff.connectionChanged} />
          <Changes title="新增" items={candidate.diff.added} />
          <Changes
            title="名称变更"
            items={candidate.diff.renamed.map((item) => ({
              ...item,
              fields: undefined,
            }))}
          />
          {candidate.diff.reordered && (
            <p className="muted text-sm text-muted-foreground">
              来源中的节点顺序已调整。
            </p>
          )}
          <ImportDiagnostics diagnostics={candidate.diagnostics} />
          {candidate.affected.length > 0 && (
            <section className="source-change-section my-6 space-y-3 [&>h3]:text-sm [&>h3]:font-medium">
              <h3>受影响的配置引用</h3>
              <ul className="source-change-list divide-y overflow-hidden rounded-lg border [&>li]:flex [&>li]:flex-wrap [&>li]:items-center [&>li]:justify-between [&>li]:gap-2 [&>li]:px-4 [&>li]:py-3 [&>li]:wrap-anywhere">
                {candidate.affected.map((item, index) => (
                  <li key={`${item.kind}-${item.id}-${index}`}>
                    <span>
                      {item.name}
                      {item.profileName && (
                        <small className="muted block text-sm text-muted-foreground">
                          {item.profileName}
                        </small>
                      )}
                    </span>
                    <Badge variant="secondary">
                      {kinds[item.kind] || "相关配置"}
                    </Badge>
                  </li>
                ))}
              </ul>
            </section>
          )}
          <div className="source-update-consequence mt-6 space-y-2 rounded-lg border bg-muted/30 p-4 text-sm leading-relaxed">
            <p>
              {firstImport
                ? "应用后，这些选项可用于配置和预览。"
                : "应用后，配置和预览将使用新选项。"}
            </p>
            <p>现有草稿保留当前选择，已发布订阅保留原版本。</p>
            {firstImport && (
              <p>忽略更新或稍后处理时，已保存的来源输入仍会保留。</p>
            )}
          </div>

        </>
      )}
    </TaskSheet>
  );
}
