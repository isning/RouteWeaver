import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ActionButton } from "@/ui-patterns/actions";
import { SettingsGroup, SettingsRow } from "@/ui-patterns/settings-group";
import { post, request } from "./api";
import { ErrorNotice, QueryState } from "./components";
import { dateLabel } from "./model";

interface IPMetadataStatus {
  available: boolean;
  sources: { kind: string; databaseType: string; builtAt: string }[] | null;
  refreshAvailable: boolean;
  refresh?: { phase: "idle" | "queued" | "checking" | "completed" | "failed"; checkedAt?: string };
}

const path = "/admin/ip-metadata";
const key = ["ip-metadata-status"];
const isChecking = (status?: IPMetadataStatus) =>
  status?.refresh?.phase === "queued" || status?.refresh?.phase === "checking";

export function IPMetadataSettings() {
  const client = useQueryClient();
  const [previousCheck, setPreviousCheck] = useState<string | null>();
  const waitingForCheck = (status?: IPMetadataStatus) =>
    previousCheck !== undefined && (!status?.refresh?.checkedAt || status.refresh.checkedAt === previousCheck);
  const query = useQuery({
    queryKey: key,
    queryFn: () => request<IPMetadataStatus>(path),
    refetchInterval: ({ state }) => isChecking(state.data) || waitingForCheck(state.data) ? 2000 : false,
  });
  const refresh = useMutation({
    mutationFn: () => post(path + "/refresh", {}),
    onSuccess: () => client.invalidateQueries({ queryKey: key }),
    onError: () => setPreviousCheck(undefined),
  });
  const status = query.data;
  const pending = refresh.isPending || isChecking(status) || waitingForCheck(status);
  const message = pending ? "正在检查更新"
    : status?.refresh?.phase === "completed" ? "更新检查完成"
    : status?.refresh?.phase === "failed" ? "更新检查失败"
    : undefined;

  return <SettingsGroup title="IP 元数据库">
    <QueryState loading={query.isPending} paused={query.isPaused} loadingLayout="field"
      error={status ? null : query.error} retry={() => query.refetch()}>
      {status && <dl>
        <SettingsRow label="数据状态" action={status.refreshAvailable && (
          <ActionButton variant="outline" pending={pending} onClick={() => {
            setPreviousCheck(status.refresh?.checkedAt ?? null);
            refresh.mutate();
          }}>检查更新</ActionButton>
        )}>
          {status.available ? "可用" : "暂无可用数据"}
        </SettingsRow>
        {status.sources?.map((source) => (
          <SettingsRow key={source.kind} label={source.kind === "country" ? "地区数据库" : source.kind === "asn" ? "网络数据库" : source.kind}
            description={`构建时间 ${dateLabel(source.builtAt)}`}>
            {source.databaseType}
          </SettingsRow>
        ))}
        {message && <SettingsRow label="更新检查">
          <span role="status">{message}</span>
          {!pending && status.refresh?.checkedAt && <span className="block text-xs text-muted-foreground">{dateLabel(status.refresh.checkedAt)}</span>}
        </SettingsRow>}
      </dl>}
      {(refresh.error || (status && query.error)) && <div className="px-5 pb-5 sm:px-6">
        <ErrorNotice error={refresh.error || query.error} />
      </div>}
    </QueryState>
  </SettingsGroup>;
}
