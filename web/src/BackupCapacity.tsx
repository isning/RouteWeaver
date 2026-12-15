import type { ReactNode } from "react";
import { useMutation } from "@tanstack/react-query";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { ActionButton } from "@/ui-patterns/actions";
import { Notice } from "@/ui-patterns/notice";
import { ErrorNotice, StatusBadge } from "./components";
import { request } from "./api";
import { bytesLabel, dateLabel } from "./model";

type Count = { count: number; limit: number; atLeast: boolean; warning: boolean; exceeded: boolean };
export type HistoryCapacity = {
  checkedAt: string;
  notificationRebuildChunkRows?: number;
  backupRows: Count;
  backupRecordPlaintextBytes: Count;
  backupLargestRecordBytes: Count;
  notificationLedgerRows: Count;
  notificationLargestLedgerCiphertextBytes: Count;
  notificationLedgerCiphertextBytes: Count;
  archiveByteLimit: number;
  archiveBytes: number | null;
  databaseFileBytes: number | null;
  filesystemAvailableBytes: number | null;
  warningPercent: number;
};

export function BackupCapacity({ primaryAction }: { primaryAction?: ReactNode }) {
  const check = useMutation({ mutationFn: () => request<HistoryCapacity>("/admin/backups/capacity") });
  const value = check.isSuccess ? check.data : undefined;
  const warning =
    value &&
    [
      value.backupRows,
      value.backupRecordPlaintextBytes,
      value.backupLargestRecordBytes,
      value.notificationLedgerRows,
      value.notificationLargestLedgerCiphertextBytes,
      value.notificationLedgerCiphertextBytes,
    ].some((v) => v.warning);
  const count = (v: Count) => `${v.atLeast ? "至少 " : ""}${v.count.toLocaleString()} / ${v.limit.toLocaleString()}`;

  return (
    <div className="space-y-4">
      <div role="group" aria-label="备份操作" className="flex flex-wrap items-center gap-2">
        {primaryAction}
        <ActionButton variant="outline" onClick={() => check.mutate()} pending={check.isPending}>
          检查历史容量
        </ActionButton>
      </div>
      {check.isError && <ErrorNotice error={check.error} />}
      {value && (
        <div className="space-y-4 text-sm" aria-live="polite">
          <div className="rounded-lg border bg-muted/20 p-4 space-y-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <span className="font-medium text-foreground">容量健康总览</span>
                <StatusBadge tone={warning ? "warning" : "success"}>
                  {warning ? `接近上限（≥${value.warningPercent}%）` : "容量正常"}
                </StatusBadge>
              </div>
              <span className="text-xs text-muted-foreground">
                检查时间：{dateLabel(value.checkedAt)}
              </span>
            </div>
            <dl className="grid gap-3 sm:grid-cols-3">
              <div className="rounded-md border bg-background/80 px-3 py-2">
                <dt className="text-xs text-muted-foreground">数据库与日志文件</dt>
                <dd className="mt-1 font-medium tabular-nums">
                  {value.databaseFileBytes == null ? "未知" : bytesLabel(value.databaseFileBytes)}
                </dd>
              </div>
              <div className="rounded-md border bg-background/80 px-3 py-2">
                <dt className="text-xs text-muted-foreground">文件系统可用空间</dt>
                <dd className="mt-1 font-medium tabular-nums">
                  {value.filesystemAvailableBytes == null ? "未知" : bytesLabel(value.filesystemAvailableBytes)}
                </dd>
              </div>
              <div className="rounded-md border bg-background/80 px-3 py-2">
                <dt className="text-xs text-muted-foreground">完整备份记录数</dt>
                <dd className="mt-1 font-medium tabular-nums">{count(value.backupRows)}</dd>
              </div>
            </dl>
          </div>

          {warning && (
            <Notice tone="warning" title={`历史容量已达到 ${value.warningPercent}% 提醒线`}>
              <p>暂停扩容，请尽快创建并验证完整备份，检查磁盘余量与历史保存方案：</p>
              <ul className="list-disc pl-4 space-y-1">
                <li>超过归档或单条记录上限会阻止备份或重建；通知账本总量则分步处理。</li>
                <li>备份仅创建副本，当前数据库保持原样。</li>
              </ul>
            </Notice>
          )}

          <Accordion type="multiple" defaultValue={[]} className="rounded-lg border px-4">
            <AccordionItem value="ledger-metrics" className="border-b-0">
              <AccordionTrigger className="text-sm font-medium">
                详细容量与底层账本指标
              </AccordionTrigger>
              <AccordionContent className="space-y-3 pt-1">
                <dl className="grid gap-2 sm:grid-cols-2">
                  <div>
                    <dt className="text-xs text-muted-foreground">通知重建账本总行数</dt>
                    <dd className="tabular-nums">{count(value.notificationLedgerRows)}</dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">通知重建密文总量</dt>
                    <dd className="tabular-nums">
                      {value.notificationLedgerCiphertextBytes.atLeast ? "至少 " : ""}
                      {bytesLabel(value.notificationLedgerCiphertextBytes.count)} /{" "}
                      {bytesLabel(value.notificationLedgerCiphertextBytes.limit)}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">已存记录正文（参考值）</dt>
                    <dd className="tabular-nums">
                      {value.backupRecordPlaintextBytes.atLeast ? "至少 " : ""}
                      {bytesLabel(value.backupRecordPlaintextBytes.count)} /{" "}
                      {bytesLabel(value.backupRecordPlaintextBytes.limit)}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">最大记录正文</dt>
                    <dd className="tabular-nums">
                      {value.backupLargestRecordBytes.atLeast ? "至少 " : ""}
                      {bytesLabel(value.backupLargestRecordBytes.count)} /{" "}
                      {bytesLabel(value.backupLargestRecordBytes.limit)}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">通知冷重建最大密文记录</dt>
                    <dd className="tabular-nums">
                      {value.notificationLargestLedgerCiphertextBytes.atLeast ? "至少 " : ""}
                      {bytesLabel(value.notificationLargestLedgerCiphertextBytes.count)} /{" "}
                      {bytesLabel(value.notificationLargestLedgerCiphertextBytes.limit)}
                    </dd>
                  </div>
                  <div>
                    <dt className="text-xs text-muted-foreground">完整归档大小</dt>
                    <dd className="tabular-nums">尚未生成；上限 {bytesLabel(value.archiveByteLimit)}</dd>
                  </div>
                </dl>
                {value.notificationRebuildChunkRows != null && (
                  <p className="text-xs text-muted-foreground">
                    通知用量按每步最多 {value.notificationRebuildChunkRows.toLocaleString()} 条重建。账本总量超出单步预算会增加所需步骤，完成前用量仍未知。
                  </p>
                )}
                <div className="space-y-1 text-xs leading-relaxed text-muted-foreground">
                  <p>记录数与正文大小不保证归档可创建，请另查备份临时目录与恢复目标的空间。</p>
                  <p>本检查仅查看容量，保留现有服务状态与历史数据。</p>
                </div>
              </AccordionContent>
            </AccordionItem>
          </Accordion>
        </div>
      )}
    </div>
  );
}
