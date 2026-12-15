import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Code2, Rocket } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { APIError, post, request } from "./api";
import { CodePreview, ErrorNotice, QueryState, StatusBadge } from "./components";
import { newID } from "./model";
import { operationalInteger } from "./OperationalIntegerInput";
import type {
  CompiledPathChange,
  InstanceDeploymentPreview,
  InstanceDeploymentSummary,
} from "./types";

function instanceStatusBadge(status: InstanceDeploymentSummary["status"]) {
  switch (status) {
    case "up-to-date":
      return <StatusBadge tone="success">已生效</StatusBadge>;
    case "queued":
      return <StatusBadge tone="info">同步中</StatusBadge>;
    case "pending":
      return <StatusBadge tone="warning">待应用</StatusBadge>;
    case "apply_failed":
      return <StatusBadge tone="danger">应用失败</StatusBadge>;
    case "error":
      return <StatusBadge tone="danger">编译冲突</StatusBadge>;
    default:
      return <StatusBadge tone="neutral">未分配线路</StatusBadge>;
  }
}

type InstanceDeployResponse = {
  operationId: string;
  status: string;
  code?: string;
  detail?: string;
  confirmedCount?: number;
  failedInstances?: Record<string, string>;
  instances: { instanceId: string; generation: string; revisionId: string }[];
};

function isDeployAccepted(status?: string) {
  return (
    status === "publication-accepted" ||
    status === "applied" ||
    status === "confirmed"
  );
}

function pathChangeBadge(change: CompiledPathChange["change"]) {
  switch (change) {
    case "added":
      return <Badge variant="secondary">新增</Badge>;
    case "modified":
      return <Badge variant="secondary">变更</Badge>;
    case "removed":
      return <Badge variant="destructive">移除</Badge>;
    default:
      return <Badge variant="outline">未变</Badge>;
  }
}

export function RouteApplyDialog({
  instanceIds,
  open,
  onClose,
  onApplied,
}: {
  instanceIds: string[];
  open: boolean;
  onClose: () => void;
  onApplied: () => void;
}) {
  const [leaseSeconds, setLeaseSeconds] = useState("300");
  const [deployError, setDeployError] = useState<Error | null>(null);
  const [deployResult, setDeployResult] = useState<InstanceDeployResponse | null>(null);

  const previewsQuery = useQuery({
    queryKey: ["instance-deployment-previews", instanceIds],
    enabled: open && instanceIds.length > 0,
    queryFn: () =>
      Promise.all(
        instanceIds.map((id) =>
          request<InstanceDeploymentPreview>(
            `/instance-deployments/${encodeURIComponent(id)}/preview`,
          ),
        ),
      ),
  });

  const previews = previewsQuery.data || [];
  const actionablePreviews = previews.filter((p) => p.listenerCount > 0);
  const hasErrors = actionablePreviews.some(
    (p) => p.status === "error" || !p.fingerprint || !p.enrolled,
  );
  const fingerprintKey = actionablePreviews
    .map((p) => `${p.instanceId}:${p.fingerprint || ""}`)
    .sort()
    .join("|");
  const parsedLease = operationalInteger(leaseSeconds.trim(), 30, 3600);
  const operationKey = `${fingerprintKey}|${parsedLease ?? leaseSeconds.trim()}`;
  const operationIdRef = useRef<{ key: string; id: string } | null>(null);

  useEffect(() => {
    if (!open) {
      setDeployError(null);
      setDeployResult(null);
      operationIdRef.current = null;
    }
  }, [open]);

  useEffect(() => {
    if (operationIdRef.current && operationIdRef.current.key !== operationKey) {
      operationIdRef.current = null;
    }
  }, [operationKey]);

  const deployMutation = useMutation({
    mutationFn: async () => {
      const lease = operationalInteger(leaseSeconds.trim(), 30, 3600);
      if (lease === undefined) {
        throw new Error("策略租约时长需在 30 到 3600 秒之间。");
      }
      const expectedFingerprints: Record<string, string> = {};
      for (const p of actionablePreviews) {
        if (!p.fingerprint) {
          throw new Error(`核心 ${p.instanceName} 缺少有效编译指纹，无法应用。`);
        }
        expectedFingerprints[p.instanceId] = p.fingerprint;
      }
      if (Object.keys(expectedFingerprints).length === 0) {
        throw new Error("当前没有可应用到核心实例的启用线路。");
      }
      const key = `${fingerprintKey}|${lease}`;
      if (!operationIdRef.current || operationIdRef.current.key !== key) {
        operationIdRef.current = { key, id: newID("deploy") };
      }
      return post<InstanceDeployResponse>("/instance-deployments/deploy", {
        operationId: operationIdRef.current.id,
        leaseSeconds: lease,
        accessAllowed: true,
        quotaCertain: true,
        expectedFingerprints,
      });
    },
    onSuccess: (res) => {
      setDeployError(null);
      setDeployResult(res);
      if (isDeployAccepted(res.status)) {
        const totalCount = res.instances?.length ?? 0;
        const confirmedCount = res.confirmedCount ?? 0;
        const failedEntries = Object.entries(res.failedInstances ?? {});
        const failedCount = failedEntries.length;
        const pendingCount = Math.max(0, totalCount - confirmedCount - failedCount);
        if (failedCount > 0) {
          const summary =
            pendingCount > 0
              ? `配置已下发：${confirmedCount} 个已同步，${pendingCount} 个仍在同步中，${failedCount} 个失败。`
              : `配置已下发：${confirmedCount} 个已同步，${failedCount} 个失败。`;
          toast.error(summary);
        } else if (confirmedCount < totalCount) {
          toast.info(`配置已下发：${confirmedCount} 个已同步，${pendingCount} 个仍在同步中。`);
        } else {
          toast.success(`配置已下发并同步至 ${totalCount} 个核心实例`);
        }
        onApplied();
      } else {
        setDeployError(new Error(res.detail || "配置应用被拒绝"));
      }
    },
    onError: (err) => {
      if (
        err instanceof APIError &&
        typeof err.details === "object" &&
        err.details !== null &&
        "code" in err.details &&
        (err.details as { code?: string }).code === "PUBLICATION_OPERATION_REUSED"
      ) {
        operationIdRef.current = null;
      }
      setDeployError(err as Error);
    },
  });

  const handleClose = () => {
    if (deployMutation.isPending) return;
    setDeployError(null);
    setDeployResult(null);
    operationIdRef.current = null;
    onClose();
  };

  const acceptedDeployResult =
    deployResult && isDeployAccepted(deployResult.status) ? deployResult : null;
  const deployTotalCount = acceptedDeployResult?.instances?.length ?? 0;
  const deployConfirmedCount = acceptedDeployResult?.confirmedCount ?? 0;
  const deployFailedEntries = Object.entries(acceptedDeployResult?.failedInstances ?? {});
  const deployFailedCount = deployFailedEntries.length;
  const deployPendingCount = Math.max(
    0,
    deployTotalCount - deployConfirmedCount - deployFailedCount,
  );
  const deployNonFailedInstances = acceptedDeployResult
    ? (acceptedDeployResult.instances ?? []).filter(
        (inst) => !(acceptedDeployResult.failedInstances && inst.instanceId in acceptedDeployResult.failedInstances),
      )
    : [];

  return (
    <TaskDialog
      open={open}
      pending={deployMutation.isPending}
      onOpenChange={(next) => {
        if (!next) handleClose();
      }}
      title={`确认应用配置（${instanceIds.length} 个核心实例）`}
      description="系统会自动汇总受影响核心实例上的所有启用线路并整体渲染为单份配置，确认后直接下发并同步至核心实例。"
      footer={
        <>
          <ActionButton
            variant="outline"
            onClick={handleClose}
            disabled={deployMutation.isPending}
          >
            关闭
          </ActionButton>
          {!acceptedDeployResult ? (
            <ActionButton
              pending={deployMutation.isPending}
              disabled={
                previewsQuery.isLoading ||
                hasErrors ||
                actionablePreviews.length === 0
              }
              leadingIcon={<Rocket className="size-4" aria-hidden="true" />}
              onClick={() => deployMutation.mutate()}
            >
              {deployMutation.isPending
                ? "正在下发并同步至核心实例…"
                : `确认应用至 ${actionablePreviews.length || instanceIds.length} 个核心`}
            </ActionButton>
          ) : null}
        </>
      }
    >
      <div className="space-y-5">
        <ErrorNotice error={deployError} />

        {acceptedDeployResult && (
          <Notice
            tone={
              deployFailedCount > 0
                ? "error"
                : deployConfirmedCount < deployTotalCount
                  ? "info"
                  : "success"
            }
            title={
              deployFailedCount > 0
                ? deployPendingCount > 0
                  ? `配置已下发：${deployConfirmedCount} 个核心实例已同步，${deployPendingCount} 个仍在同步中，${deployFailedCount} 个失败`
                  : `配置已下发：${deployConfirmedCount} 个核心实例已同步，${deployFailedCount} 个失败`
                : deployConfirmedCount < deployTotalCount
                  ? `配置已下发：${deployConfirmedCount} 个核心实例已同步，${deployPendingCount} 个仍在同步中`
                  : `配置已下发并同步至 ${deployTotalCount} 个核心实例`
            }
          >
            {deployFailedEntries.length > 0 && (
              <ul className="mt-1 space-y-1 text-xs text-destructive">
                {deployFailedEntries.map(([id, reason]) => (
                  <li key={`failed-${id}`}>
                    <Metadata>
                      <MetadataItem>核心 <code>{id}</code></MetadataItem>
                      <MetadataItem>失败{reason ? `：${reason}` : ""}</MetadataItem>
                    </Metadata>
                  </li>
                ))}
              </ul>
            )}
            {deployNonFailedInstances.length > 0 && (
              <ul className="mt-1 space-y-1 text-xs">
                {deployNonFailedInstances.map((inst) => (
                  <li key={inst.instanceId}>
                    <Metadata>
                      <MetadataItem>核心 <code>{inst.instanceId}</code></MetadataItem>
                      <MetadataItem>第 {inst.generation} 代</MetadataItem>
                      <MetadataItem>修订 <code>{inst.revisionId}</code></MetadataItem>
                    </Metadata>
                  </li>
                ))}
              </ul>
            )}
          </Notice>
        )}

        <QueryState
          loading={previewsQuery.isLoading}
          paused={previewsQuery.isPaused}
          error={previewsQuery.error as Error | null}
          retry={() => {
            void previewsQuery.refetch();
          }}
        >
          <div className="space-y-4">
            {previews.map((rawPreview) => {
              const p = {
                ...rawPreview,
                paths: rawPreview.paths ?? [],
                diagnostics: rawPreview.diagnostics ?? [],
                cohostedUnchangedPaths: rawPreview.cohostedUnchangedPaths ?? [],
                diff: rawPreview.diff ?? [],
                artifacts: rawPreview.artifacts ?? [],
                listeners: rawPreview.listeners ?? [],
              };
              return (
              <div key={p.instanceId} className="space-y-3 rounded-lg border p-4">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <div className="space-y-0.5">
                    <h3 className="text-sm font-semibold">
                      {p.hostName}（{p.instanceName}）
                    </h3>
                    <Metadata className="text-xs text-muted-foreground">
                      <MetadataItem>
                        {p.adapterId.replace("routeweaver/", "")} {p.version}
                      </MetadataItem>
                      <MetadataItem>
                        共编译 {p.listenerCount} 个监听（{p.paths.length} 条共享线路）
                      </MetadataItem>
                    </Metadata>
                  </div>
                  {instanceStatusBadge(p.status)}
                </div>

                {!p.enrolled && (
                  <Notice tone="error" title="核心实例尚未接入有效 Agent">
                    请先在「服务器」页完成该核心的 Agent 接入或续期后再应用。
                  </Notice>
                )}

                {p.status === "apply_failed" && (p.errorDetail || p.observedCode) && (
                  <Notice tone="error" title={`上次应用失败${p.observedCode ? ` (${p.observedCode})` : ""}`}>
                    {p.errorDetail ? (
                      <code className="block whitespace-pre-wrap break-all text-xs">
                        {p.errorDetail}
                      </code>
                    ) : (
                      "实例上报应用失败，请检查节点日志或重试应用。"
                    )}
                  </Notice>
                )}
                {p.diagnostics.length > 0 && (
                  <Notice tone="error" title="编译诊断错误">
                    <ul className="list-disc pl-4 text-xs">
                      {p.diagnostics.map((d, i) => (
                        <li key={i}>{d}</li>
                      ))}
                    </ul>
                  </Notice>
                )}

                {p.cohostedUnchangedPaths.length > 0 && (
                  <Notice tone="warning" title="共享核心实例影响范围">
                    以下未变更的线路共享同一核心进程，应用重载时会随核心短暂重连：
                    {p.cohostedUnchangedPaths.map((cp) => cp.name).join("、")}
                  </Notice>
                )}

                {p.paths.length > 0 && (
                  <div className="flex flex-wrap gap-1.5">
                    {p.paths.map((cp) => (
                      <span
                        key={cp.pathId}
                        className="inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs"
                      >
                        <span>{cp.name}</span>
                        {pathChangeBadge(cp.change)}
                      </span>
                    ))}
                  </div>
                )}

                {(p.diff.length > 0 || p.artifacts.length > 0) && (
                  <Accordion type="multiple" className="rounded-md border px-3">
                    {p.diff.length > 0 && (
                      <AccordionItem value="diff">
                        <AccordionTrigger className="py-2.5 text-xs font-medium">
                          查看配置差异（{p.diff.length} 个变更文件）
                        </AccordionTrigger>
                        <AccordionContent className="space-y-3 pt-1">
                          {p.diff.map((d) => (
                            <div key={d.path} className="space-y-1.5">
                              <p className="font-mono text-xs font-medium">{d.path}</p>
                              <CodePreview
                                label={`${d.path}（新编译结果，已脱敏）`}
                                content={d.after || "(已移除)"}
                              />
                            </div>
                          ))}
                        </AccordionContent>
                      </AccordionItem>
                    )}

                    <AccordionItem value="debug" className="border-b-0">
                      <AccordionTrigger className="py-2.5 text-xs font-medium">
                        <span className="inline-flex items-center gap-1.5">
                          <Code2 className="size-3.5" aria-hidden="true" />
                          查看底层渲染配置与监听映射（调试用）
                        </span>
                      </AccordionTrigger>
                      <AccordionContent className="space-y-3 pt-1">
                        {p.listeners.length > 0 && (
                          <div className="overflow-x-auto rounded-md border">
                            <table className="w-full text-left text-xs">
                              <thead className="border-b bg-muted/40">
                                <tr>
                                  <th className="px-2.5 py-1.5">所属线路</th>
                                  <th className="px-2.5 py-1.5">监听</th>
                                  <th className="px-2.5 py-1.5">协议与地址</th>
                                  <th className="px-2.5 py-1.5">账号/规则/连接器</th>
                                </tr>
                              </thead>
                              <tbody className="divide-y">
                                {p.listeners.map((l) => (
                                  <tr key={l.listenerId}>
                                    <td className="px-2.5 py-1.5 font-medium">
                                      {l.pathName}
                                    </td>
                                    <td className="px-2.5 py-1.5">
                                      {l.listenerName}{" "}
                                      <code className="text-muted-foreground">
                                        {l.listenerId}
                                      </code>
                                    </td>
                                    <td className="px-2.5 py-1.5 font-mono">
                                      {l.protocol} {l.listenHost}:{l.port}
                                    </td>
                                    <td className="px-2.5 py-1.5">
                                      <Metadata>
                                        <MetadataItem>{l.principalCount} 账号</MetadataItem>
                                        <MetadataItem>{l.ruleCount} 规则</MetadataItem>
                                        <MetadataItem>{l.connectorCount} 连接器</MetadataItem>
                                      </Metadata>
                                    </td>
                                  </tr>
                                ))}
                              </tbody>
                            </table>
                          </div>
                        )}
                        {p.artifacts.map((art) => (
                          <CodePreview
                            key={art.path}
                            label={`${art.path}（已脱敏）`}
                            content={art.content}
                          />
                        ))}
                      </AccordionContent>
                    </AccordionItem>
                  </Accordion>
                )}
              </div>
              );
            })}

            {previews.length > 0 && actionablePreviews.length === 0 && (
              <Notice tone="info" title="当前核心实例没有可应用的启用线路">
                所有关联线路均已停用或移除（监听数为 0），无需下发新配置。如需停止核心进程，请前往「执行任务」执行停止操作。
              </Notice>
            )}

            {actionablePreviews.length > 0 &&
              !acceptedDeployResult && (
                <Accordion type="single" collapsible className="rounded-lg border px-4">
                  <AccordionItem value="advanced-deploy" className="border-b-0">
                    <AccordionTrigger className="py-3 text-sm font-medium">
                      高级下发参数
                    </AccordionTrigger>
                    <AccordionContent className="space-y-2 pb-4">
                      <div className="grid gap-3 sm:grid-cols-2">
                        <div className="space-y-1.5">
                          <label className="text-sm font-medium" htmlFor="deploy-lease">
                            策略租约时长（秒，30–3600）
                          </label>
                          <Input
                            id="deploy-lease"
                            inputMode="numeric"
                            value={leaseSeconds}
                            onChange={(e) => setLeaseSeconds(e.target.value)}
                          />
                        </div>
                      </div>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        控制节点向控制台续期授权的窗口（默认 300 秒）。Agent 在线时会自动续期，不会在 300 秒后断开正在运行的长连接代理。
                      </p>
                    </AccordionContent>
                  </AccordionItem>
                </Accordion>
              )}
          </div>
        </QueryState>
      </div>
    </TaskDialog>
  );
}
