import { SettingsGroup } from "./ui-patterns/settings-group";
import { PageSection } from "@/ui-patterns/page-layout";
import { BackupCapacity } from "./BackupCapacity";
import { PasswordInput } from "@/ui-patterns/password-input";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { DataTable } from "./DataTable";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { Notice } from "@/ui-patterns/notice";
import { ActionButton } from "@/ui-patterns/actions";
import { toast } from "sonner";
import { useForm, AppField, AppForm } from "@/ui-patterns/form";
import { Download as DownloadOutlined, Upload as UploadOutlined } from "lucide-react";
import { revealFocusedPolicyModalControl } from "./drawer-control-visibility";
import { useEffect, useId, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { BackupRestoreError, postArchive, put, request, requestFile, restoreArchive, type BackupRestoreResult, } from "./api";
import { ErrorNotice } from "./components";
import { bytesLabel, dateLabel } from "./model";
interface BackupPreview {
    manifest: {
        format: string;
        version: number;
        schemaVersion: number;
        createdAt: string;
        records: number;
        identities: number;
        tokens: number;
        counters: number;
        containsSecrets: boolean;
    };
    digest: string;
    counts: Record<string, number>;
    impact: {
        mode: string;
        replacesLiveStore: boolean;
        includesSecrets: boolean;
        requiresRestart: boolean;
    };
    restoreAvailable: boolean;
}
const backupKindLabels = new Map<string, string>([
    ["records", "记录"],
    ["users", "用户"],
    ["sources", "来源"],
    ["collections", "集合"],
    ["profiles", "分流配置"],
    ["outputs", "客户端订阅"],
]);
const restoreConfirmationPhrase = "恢复到新数据库";
type ScheduleSettings = { paused: boolean; intervalMinutes: number };

const intervalPresets = [
  { label: "每 6 小时", minutes: 360 },
  { label: "每 12 小时", minutes: 720 },
  { label: "每天", minutes: 1440 },
  { label: "每 3 天", minutes: 4320 },
  { label: "每周", minutes: 10080 },
] as const;

function formatIntervalHint(minutes: number) {
  if (!minutes) return "沿用调度进程默认周期";
  if (minutes % 1440 === 0) return `每 ${minutes / 1440} 天`;
  if (minutes % 60 === 0) return `每 ${minutes / 60} 小时`;
  return `每 ${minutes} 分钟`;
}

function BackupScheduleSettings({ settings }: { settings: ScheduleSettings }) {
  const [paused, setPaused] = useState(settings.paused);
  const [interval, setInterval] = useState(String(settings.intervalMinutes || ""));
  const minutes = Number(interval);
  const valid = Number.isInteger(minutes) && minutes >= 0 && minutes <= 44640;
  const client = useQueryClient();
  const save = useMutation({
    mutationFn: () => put<ScheduleSettings>("/admin/backups/schedule", { paused, intervalMinutes: minutes }),
    onSuccess: () => {
      void client.invalidateQueries({ queryKey: ["backup-schedule"] });
      toast.success("备份计划已保存");
    },
  });
  return (
    <div className="grid gap-3 pt-2 border-t">
      <label className="flex items-center justify-between gap-3 text-sm">
        暂停定时备份
        <Switch checked={paused} onCheckedChange={setPaused} disabled={save.isPending} />
      </label>
      <div className="grid gap-2">
        <label className="grid gap-2 text-sm">
          <span>备份周期（分钟）</span>
          <Input value={interval} inputMode="numeric" onChange={event => setInterval(event.target.value)}
            placeholder="沿用调度进程设置" aria-invalid={!valid || undefined} disabled={save.isPending} />
        </label>
        <div className="flex flex-wrap items-center gap-1.5" role="group" aria-label="快捷周期预设">
          {intervalPresets.map((preset) => (
            <ActionButton
              key={preset.minutes}
              type="button"
              size="sm"
              variant={minutes === preset.minutes ? "default" : "outline"}
              disabled={save.isPending}
              onClick={() => setInterval(String(preset.minutes))}
            >
              {preset.label}
            </ActionButton>
          ))}
        </div>
        {valid && (
          <p className="text-xs text-muted-foreground">
            当前设定：{formatIntervalHint(minutes)}
          </p>
        )}
      </div>
      <ErrorNotice error={save.error} />
      <ActionButton className="justify-self-start" variant="outline" pending={save.isPending}
        disabled={!valid || (settings.paused === paused && settings.intervalMinutes === minutes)}
        onClick={() => save.mutate()}>
        保存备份计划
      </ActionButton>
    </div>
  );
}

export function BackupScheduleProgress() {
  const status = useQuery({
    queryKey: ["backup-schedule"],
    queryFn: () => request<{ configured: boolean; pending?: string; complete?: string; settings?: ScheduleSettings; lastAttempt?: { finishedAt: string; outcome: "delivered" | "failed" } }>("/admin/backups/schedule"),
    refetchInterval: 60_000,
    retry: false,
  });
  if (!status.data?.configured && !status.isError) return null;
  return (
    <SettingsGroup title="定时备份进度">
      <div className="space-y-3 px-5 pb-5 sm:px-6">
        {status.isError ? (
          <>
            <ErrorNotice error={status.error} />
            <ActionButton variant="outline" onClick={() => status.refetch()}>重试</ActionButton>
          </>
        ) : (
          <dl className="grid gap-2 text-sm sm:grid-cols-[max-content_1fr] sm:gap-x-4">
            <dt className="text-muted-foreground">最近成功的备份周期</dt>
            <dd>{status.data?.complete ? dateLabel(status.data.complete) : "暂无"}</dd>
            {status.data?.lastAttempt && <>
              <dt className="text-muted-foreground">最近一次尝试</dt>
              <dd>{status.data.lastAttempt.outcome === "failed" ? "失败" : "已发送"}，{dateLabel(status.data.lastAttempt.finishedAt)}</dd>
            </>}
            {status.data?.pending && <>
              <dt className="text-muted-foreground">待发送周期</dt>
              <dd>{dateLabel(status.data.pending)}</dd>
            </>}
          </dl>
        )}
        {status.data?.settings && !status.isError &&
          <BackupScheduleSettings key={JSON.stringify(status.data.settings)} settings={status.data.settings} />}
      </div>
    </SettingsGroup>
  );
}

export function BackupSettings() {
  const sectionID = useId();
    const fileInputID = useId();
    const fileDescriptionID = useId();
    const uploadDescriptionID = useId();
    const fileInput = useRef<HTMLInputElement | null>(null);
    const fileTrigger = useRef<HTMLButtonElement | null>(null);
    const restorePasswordInput = useRef<HTMLInputElement | null>(null);
    const inspectTrigger = useRef<HTMLButtonElement | null>(null);
    const revision = useRef(0);
    const activeInspection = useRef<number | null>(null);
    const inspectionSubmission = useRef<{
        version: number;
        password: string;
        file: File;
    } | null>(null);
    const [createOpen, setCreateOpen] = useState(false);
    const exportTask = useRef<object | null>(null);
    const exportFormTask = useRef<object | null>(null);
    const nextExport = useRef(0);
    const activeExport = useRef<number | null>(null);
    const exportSubmission = useRef<{ id: number; password: string } | null>(null);
    const [form] = useForm();
    const [file, setFile] = useState<File | null>(null);
    const [password, setPassword] = useState("");
    const [confirmation, setConfirmation] = useState("");
    const [preview, setPreview] = useState<BackupPreview | null>(null);
    const [inspectionError, setInspectionError] = useState<Error | null>(null);
    const [fileError, setFileError] = useState<Error | null>(null);
    const [result, setResult] = useState<BackupRestoreResult | null>(null);
    const nextAttempt = useRef(0);
    const activeAttempt = useRef<number | null>(null);
    // One transient submission snapshot; credentials never enter mutation cache.
    const submission = useRef<{
        id: number;
        password: string;
        digest: string;
        confirmation: string;
        file: File;
    } | null>(null);
    const [unresolved, setUnresolved] = useState<{
        id: number;
        target?: string;
    } | null>(null);
    const [reviewed, setReviewed] = useState<{
        id: number;
        target?: string;
    } | null>(null);
    const [restoreError, setRestoreError] = useState<Error | null>(null);
    useEffect(() => () => {
        exportTask.current = null;
        exportFormTask.current = null;
        activeExport.current = null;
        exportSubmission.current = null;
        activeAttempt.current = null;
        submission.current = null;
        activeInspection.current = null;
        inspectionSubmission.current = null;
    }, []);
    const message = toast;
    const create = useMutation({
        retry: false,
        mutationFn: ({ id }: { id: number }) => {
            const snapshot = exportSubmission.current;
            exportSubmission.current = null;
            if (!snapshot || snapshot.id !== id || activeExport.current !== id || !exportTask.current)
                throw new Error("备份创建任务已结束，未发送请求。");
            return requestFile("/admin/backups", { password: snapshot.password });
        },
        onSuccess: (blob, { id }) => {
            if (activeExport.current !== id || !exportTask.current)
                return;
            const url = URL.createObjectURL(blob);
            const link = document.createElement("a");
            link.href = url;
            link.download = `routeweaver-${new Date().toISOString().slice(0, 10)}.age`;
            document.body.appendChild(link);
            link.click();
            link.remove();
            setTimeout(() => URL.revokeObjectURL(url), 1000);
            form.resetFields();
            exportTask.current = null;
            exportFormTask.current = null;
            setCreateOpen(false);
            message.success("加密备份已准备好，请保管好文件和密码");
        },
        onSettled: (_value, _error, { id }) => {
            if (activeExport.current === id)
                activeExport.current = null;
        },
    });
    const closeExport = () => {
        if (activeExport.current !== null || create.isPending)
            return;
        exportTask.current = null;
        exportFormTask.current = null;
        setCreateOpen(false);
        form.resetFields();
    };
    const inspect = useMutation({
        mutationFn: async ({ version }: {
            version: number;
        }) => {
            const snapshot = inspectionSubmission.current;
            inspectionSubmission.current = null;
            if (!snapshot ||
                snapshot.version !== version ||
                activeInspection.current !== version) {
                throw new Error("备份校验已失效，未发送请求。");
            }
            return {
                value: await postArchive<BackupPreview>("/admin/backups/preview", { password: snapshot.password }, snapshot.file),
                version,
            };
        },
        onSuccess: ({ value, version }) => {
            if (version !== revision.current || activeInspection.current !== version)
                return;
            setPreview(value);
            setResult(null);
        },
        onError: (error, { version }) => {
            if (version !== revision.current || activeInspection.current !== version)
                return;
            setInspectionError(error);
        },
        onSettled: (_value, _error, { version }) => {
            if (activeInspection.current === version)
                activeInspection.current = null;
        },
    });
    const restore = useMutation({
        retry: false,
        mutationFn: ({ id }: {
            id: number;
            version: number;
        }) => {
            const snapshot = submission.current;
            submission.current = null;
            if (!snapshot || snapshot.id !== id || activeAttempt.current !== id) {
                throw new Error("恢复提交已失效，未发送请求。");
            }
            return restoreArchive({
                password: snapshot.password,
                digest: snapshot.digest,
                confirmation: snapshot.confirmation,
            }, snapshot.file);
        },
        onSuccess: (value, attempt) => {
            if (activeAttempt.current !== attempt.id)
                return;
            activeAttempt.current = null;
            // An authoritative target belongs to the attempt, not the current draft.
            setResult(value);
            setRestoreError(null);
            if (attempt.version !== revision.current)
                return;
            setPassword("");
            setFile(null);
            if (fileInput.current)
                fileInput.current.value = "";
            setPreview(null);
            setConfirmation("");
        },
        onError: (error, attempt) => {
            if (activeAttempt.current !== attempt.id)
                return;
            activeAttempt.current = null;
            const knownFailure = error instanceof BackupRestoreError &&
                error.outcome === "not_published";
            setRestoreError(knownFailure ? error : null);
            if (!knownFailure) {
                setUnresolved({
                    id: attempt.id,
                    target: error instanceof BackupRestoreError ? error.target : undefined,
                });
                setConfirmation("");
            }
        },
    });
    const beginRestore = () => {
        if (activeAttempt.current !== null ||
            activeInspection.current !== null ||
            !preview ||
            !file ||
            confirmation !== restoreConfirmationPhrase ||
            unresolved)
            return;
        const id = ++nextAttempt.current;
        activeAttempt.current = id;
        setRestoreError(null);
        setResult(null);
        submission.current = {
            id,
            password,
            digest: preview.digest,
            confirmation: "RESTORE TO NEW STORE",
            file,
        };
        restore.mutate({ id, version: revision.current });
    };
    const selectFile = (value: File | undefined) => {
        if (activeAttempt.current !== null)
            return;
        revision.current++;
        setInspectionError(null);
        setPreview(null);
        setResult(null);
        setConfirmation("");
        setFileError(null);
        setFile(value || null);
        if (value && value.size > 1024 ** 3) {
            setFileError(new Error("备份文件超过 1 GiB，无法在当前上传上限内校验。"));
        }
    };
    return (<div className="grid gap-6" role="region" aria-label="备份与恢复">
      <PageSection id={`${sectionID}-backup-export`} label="完整加密备份设置">
      <SettingsGroup title="完整加密备份" description="加密下载账号、配置、历史及恢复凭据。">
        <div className="px-5 pb-5 sm:px-6"><BackupCapacity primaryAction={
          <ActionButton leadingIcon={<DownloadOutlined aria-hidden="true"/>} onClick={() => {
            create.reset();
            form.resetFields();
            exportTask.current = {};
            exportFormTask.current = null;
            setCreateOpen(true);
        }} variant="default">
            创建加密备份
          </ActionButton>
        } /></div>
      </SettingsGroup>
      </PageSection>
      <BackupScheduleProgress />
      <PageSection id={`${sectionID}-backup-restore`} label="恢复备份设置">
      <SettingsGroup title="恢复备份" description="按步骤校验并恢复到独立的新数据库，保留当前数据；服务切换需另行操作。">
        <div className="settings-form backup-restore-form w-full max-w-[41rem] space-y-5 px-5 pb-5 sm:px-6">
          <ErrorNotice error={fileError || inspectionError}/>
          <ErrorNotice error={restoreError}/>
          {unresolved && (<Notice tone="warning" title="恢复结果尚未确认">{<>
                  <p>
                    新数据库可能已创建。再次恢复前，请确认上次操作已结束，并检查恢复目录。
                  </p>
                  {unresolved.target && (<p className="[overflow-wrap:anywhere]">
                      待检查目标：{unresolved.target}
                    </p>)}
                  <ActionButton className="h-auto max-w-full whitespace-normal" disabled={restore.isPending} onClick={(event) => {
                    if (activeAttempt.current !== null)
                        return;
                    revision.current++;
                    setInspectionError(null);
                    setReviewed(unresolved);
                    setUnresolved(null);
                    setPreview(null);
                    setConfirmation("");
                    if (event.currentTarget.ownerDocument.activeElement === event.currentTarget) {
                        const next = !file || fileError ? fileTrigger.current :
                            !password || inspectTrigger.current?.disabled ? restorePasswordInput.current : inspectTrigger.current;
                        next?.focus();
                    }
                }} variant="outline">
                    已检查，允许再次恢复
                  </ActionButton>
                </>}</Notice>)}
          {reviewed && (<details className="my-4 space-y-3 rounded-lg border p-3 text-sm">
              <summary className="cursor-pointer font-medium">此前恢复的人工检查记录</summary>
              <p>
                你已确认上次操作结束，并检查了恢复目录；恢复结果未经系统确认。
              </p>
              {reviewed.target && (<p className="[overflow-wrap:anywhere]">
                  此前检查的目标：{reviewed.target}
                </p>)}
            </details>)}
          {result && (<Notice className="mb-5" tone="success" title="已恢复到新数据库，尚未启用">{`目标：${result.target}。由运维人员停止服务后选择该数据库启动；当前服务未切换。`}</Notice>)}

          <ol className="space-y-4">
            <li className="space-y-4 rounded-lg border p-4">
              <div className="flex items-center gap-2.5">
                <span className="inline-flex size-6 shrink-0 items-center justify-center rounded-full bg-primary text-xs font-semibold text-primary-foreground">
                  1
                </span>
                <h3 className="text-sm font-semibold text-foreground">选择并校验</h3>
              </div>
              <div className="standalone-label grid gap-2 text-sm font-medium">
                <label htmlFor={fileInputID}>加密备份文件</label>
                <input id={fileInputID} ref={fileInput} type="file" hidden accept=".age,application/octet-stream" aria-label="选择加密备份" aria-describedby={fileDescriptionID} disabled={restore.isPending} onChange={(e) => selectFile(e.target.files?.[0])}/>
                <ActionButton ref={fileTrigger} className="backup-file-trigger w-full sm:w-auto sm:justify-self-start" disabled={restore.isPending} aria-controls={fileInputID} aria-describedby={fileDescriptionID} onClick={() => fileInput.current?.click()} variant="outline">
                  选择备份文件
                </ActionButton>
                <span id={fileDescriptionID} className="grid min-w-0 gap-1 [overflow-wrap:anywhere]">
                  {file ? <><span>{file.name}</span>{" "}<span className="text-sm text-muted-foreground">{bytesLabel(file.size)}</span></> : "未选择文件"}
                </span>
              </div>
              <label className="standalone-label grid gap-2 text-sm font-medium">
                备份密码
                <PasswordInput ref={restorePasswordInput} value={password} disabled={restore.isPending} autoComplete="off" onChange={(e) => {
                if (activeAttempt.current !== null)
                    return;
                revision.current++;
                setInspectionError(null);
                setPassword(e.target.value);
                setPreview(null);
                setConfirmation("");
            }}/>
              </label>
              <p id={uploadDescriptionID} className="text-sm text-muted-foreground">
                选择文件不会上传；校验时会将备份文件和密码发送到当前控制平面。
              </p>
              <div className="flex flex-wrap items-center gap-2">
                <ActionButton ref={inspectTrigger} leadingIcon={<UploadOutlined aria-hidden="true"/>} aria-describedby={uploadDescriptionID} aria-label="校验备份并查看影响" aria-busy={inspect.isPending} pending={inspect.isPending} disabled={!file || !!fileError || !password || restore.isPending} onClick={() => {
                  if (activeAttempt.current !== null ||
                      activeInspection.current !== null ||
                      !file ||
                      !password ||
                      fileError)
                      return;
                  setInspectionError(null);
                  setPreview(null);
                  setConfirmation("");
                  const version = ++revision.current;
                  activeInspection.current = version;
                  inspectionSubmission.current = { version, password, file };
                  restore.reset();
                  setRestoreError(null);
                  inspect.mutate({ version });
              }} variant="outline">
                  校验备份并查看影响
                </ActionButton>
                {(file || password) && (<ActionButton disabled={restore.isPending} onClick={(event) => {
                      if (activeAttempt.current !== null)
                          return;
                      revision.current++;
                      setInspectionError(null);
                      setPassword("");
                      setFile(null);
                      setPreview(null);
                      setConfirmation("");
                      setFileError(null);
                      activeInspection.current = null;
                      inspectionSubmission.current = null;
                      inspect.reset();
                      restore.reset();
                      setRestoreError(null);
                      if (fileInput.current)
                          fileInput.current.value = "";
                      if (event.currentTarget.ownerDocument.activeElement === event.currentTarget)
                          fileTrigger.current?.focus();
                  }} variant="ghost">
                    清空备份输入
                  </ActionButton>)}
              </div>
            </li>

            <li className={`space-y-4 rounded-lg border p-4 ${preview ? "" : "bg-muted/20"}`}>
              <div className="flex items-center gap-2.5">
                <span className={`inline-flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold ${preview ? "bg-primary text-primary-foreground" : "bg-muted text-muted-foreground"}`}>
                  2
                </span>
                <h3 className="text-sm font-semibold text-foreground">确认差异</h3>
              </div>
              {preview ? (
                <div className="backup-preview space-y-4">
                  <p role="status" className="text-sm font-medium text-success">文件校验通过</p>
                  <div className="key-value flex flex-wrap justify-between gap-x-6 gap-y-1 text-sm">
                    <span>备份时间</span>
                    <strong>{dateLabel(preview.manifest.createdAt)}</strong>
                  </div>
                  <details className="space-y-3 rounded-lg border p-3 text-sm" open>
                    <summary className="cursor-pointer font-medium">备份详情</summary>
                    <div className="key-value flex flex-wrap justify-between gap-x-6 gap-y-1 text-sm">
                      <span>数据版本</span>
                      <strong>{preview.manifest.schemaVersion}</strong>
                    </div>
                    <DataTable rowKey="kind" rows={Object.entries(preview.counts).map(([kind, count]) => ({ kind, count }))} columns={[
                      {
                          title: "内容",
                          accessor: "kind",
                          render: (kind: string) => backupKindLabels.get(kind) ?? kind,
                      },
                      { title: "记录数", accessor: "count" },
                    ]} pageSize={0} compact/>
                  </details>
                  {!preview.restoreAvailable && (
                    <Notice tone="warning" title="当前环境未开放恢复写入">
                      备份已验证，可以由运维人员在配置好的恢复目录执行下一步。
                    </Notice>
                  )}
                </div>
              ) : (
                <p className="text-sm text-muted-foreground">
                  完成步骤 1 校验后，将在此展示备份时间、数据版本与包含的记录数摘要。
                </p>
              )}
            </li>

            <li className={`space-y-4 rounded-lg border p-4 ${preview?.restoreAvailable ? "" : "bg-muted/20"}`}>
              <div className="flex items-center gap-2.5">
                <span className={`inline-flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-semibold ${preview?.restoreAvailable ? "bg-primary text-primary-foreground" : "bg-muted text-muted-foreground"}`}>
                  3
                </span>
                <h3 className="text-sm font-semibold text-foreground">执行恢复</h3>
              </div>
              {preview?.restoreAvailable ? (
                <div className="space-y-4">
                  <p className="text-sm text-muted-foreground">
                    备份包含当时的账号、二次验证、会话与订阅凭据。启用前，请检查备份后撤销过的权限和凭据。
                  </p>
                  <label className="standalone-label grid gap-2 text-sm font-medium">
                    {`输入“${restoreConfirmationPhrase}”以确认`}
                    <Input value={confirmation} disabled={restore.isPending} onChange={(e) => {
                      if (activeAttempt.current !== null)
                          return;
                      setConfirmation(e.target.value);
                    }} autoComplete="off"/>
                  </label>
                  <ActionButton disabled={confirmation !== restoreConfirmationPhrase ||
                    inspect.isPending ||
                    !!unresolved} aria-label="恢复到新数据库" aria-busy={restore.isPending} pending={restore.isPending} onClick={beginRestore} variant="default">
                    恢复到新数据库
                  </ActionButton>
                </div>
              ) : (
                <p className="text-sm text-muted-foreground">
                  {preview ? "当前环境未开放写入恢复，无法在此执行。" : "请先完成备份校验并确认内容差异。"}
                </p>
              )}
            </li>
          </ol>
        </div>
      </SettingsGroup>
      </PageSection>
      <TaskDialog title="创建加密备份" open={createOpen} footer={null} onOpenChange={open => {
            if (!open)
                closeExport();
        }} pending={!(!create.isPending)} contentProps={{ onFocusCapture: revealFocusedPolicyModalControl }}>
        <AppForm form={form} disabled={create.isPending} clearOnDestroy
          submitErrorFocusOwner={exportTask.current}
          onSubmitCapture={() => { exportFormTask.current = exportTask.current; }}
          onFinish={(values) => {
            const task = exportFormTask.current;
            exportFormTask.current = null;
            if (!task || task !== exportTask.current || activeExport.current !== null)
                return;
            const id = ++nextExport.current;
            activeExport.current = id;
            // The query cache receives only an attempt ID, never either password.
            exportSubmission.current = { id, password: values.password };
            create.mutate({ id });
          }}>
          <ErrorNotice error={create.error}/>
          <AppField name="password" label="设置备份密码" rules={[
            {
                required: true,
                min: 12,
                message: "请使用至少 12 个字符的独立密码",
            },
        ]}>
            <PasswordInput revealLabel="备份密码" autoComplete="new-password" maxLength={1024}/>
          </AppField>
          <AppField name="confirm" label="再次输入密码" dependencies={["password"]} rules={[
            { required: true },
            ({ getFieldValue }) => ({
                validator: (_, value) => value === getFieldValue("password")
                    ? Promise.resolve()
                    : Promise.reject(new Error("两次输入的密码不一致")),
            }),
        ]}>
            <PasswordInput revealLabel="再次输入的密码" autoComplete="new-password"/>
          </AppField>
          <p className="muted max-w-prose text-sm leading-relaxed text-pretty text-muted-foreground">
            备份包含账号与订阅凭据，仅下载到你的设备，不发送到第三方。请将文件与密码分开保管；忘记密码无法恢复。
          </p>
          <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4">
            <ActionButton disabled={create.isPending} onClick={closeExport} variant="outline">
              取消
            </ActionButton>
            <ActionButton type="submit" aria-label="加密并下载" aria-busy={create.isPending} pending={create.isPending} variant="default">
              加密并下载
            </ActionButton>
          </div>
        </AppForm>
      </TaskDialog>
    </div>);
}
