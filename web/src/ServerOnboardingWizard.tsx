import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, Check, Copy, RotateCw, Terminal } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { ActionButton } from "@/ui-patterns/actions";
import { MultiChoice } from "@/ui-patterns/choice-select";
import { AppField, AppForm, useForm, useWatch } from "@/ui-patterns/form";
import { Notice } from "@/ui-patterns/notice";
import { PasswordInput } from "@/ui-patterns/password-input";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { PolicyDateInput } from "./PolicyDateInput";
import { CodePreview, ErrorNotice } from "./components";
import {
  hostAgentOneClickCommand,
  hostAgentPhases,
  hostAgentStartCommand,
  normalizeControlPlaneOrigin,
  useAgentArtifacts,
  useHostAgentState,
} from "./HostAgent";
import { post, saveRecord } from "./api";
import { dateLabel, newID } from "./model";
import { useUnsavedChanges } from "./navigation";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import type { HostRecord } from "./types";

const onboardingSteps = [
  "添加服务器",
  "部署主机 Agent",
  "配置核心与监听",
] as const;

type IssuedHostEnrollment = {
  scope: {
    nodeId: string;
    enrollmentEpoch: string;
  };
  token: string;
};

function useCopyState() {
  const [copiedKey, setCopiedKey] = useState<string | null>(null);
  const [copyError, setCopyError] = useState<string | null>(null);
  const active = useRef(true);
  const timer = useRef<number | null>(null);

  useEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
      if (timer.current !== null) {
        window.clearTimeout(timer.current);
        timer.current = null;
      }
    };
  }, []);

  const copy = async (key: string, text: string) => {
    setCopyError(null);
    try {
      if (!navigator.clipboard?.writeText) {
        throw new Error("clipboard unavailable");
      }
      await navigator.clipboard.writeText(text);
      if (!active.current) return;
      if (timer.current !== null) {
        window.clearTimeout(timer.current);
      }
      setCopiedKey(key);
      timer.current = window.setTimeout(() => {
        if (active.current) {
          setCopiedKey((current) => (current === key ? null : current));
        }
        timer.current = null;
      }, 2000);
    } catch {
      if (!active.current) return;
      setCopiedKey(null);
      setCopyError("无法写入剪贴板，请手动复制");
    }
  };

  return { copiedKey, copyError, copy };
}

/** Shared post-issuance one-click deploy command, token, start command, and live agent status panel. */
export function AgentDeploymentGuide({
  hostId,
  scope,
  token,
  tokenId,
}: {
  hostId: string;
  scope: {
    nodeId: string;
    enrollmentEpoch: string;
  };
  token: string;
  tokenId: string;
}) {
  const originId = useId();
  const sudoId = useId();
  const { copiedKey, copyError, copy } = useCopyState();
  const stateQuery = useHostAgentState(hostId, {
    enabled: true,
    refetchInterval: (q) => (q.state.data?.phase === "online" ? false : 3000),
  });
  const artifactsQuery = useAgentArtifacts(true);
  const browserOrigin =
    typeof window !== "undefined" && window.location?.origin
      ? window.location.origin
      : "";
  const [originDraft, setOriginDraft] = useState(browserOrigin);
  const [originEdited, setOriginEdited] = useState(false);
  const [useSudo, setUseSudo] = useState(true);

  useEffect(() => {
    const configured = artifactsQuery.data?.configuredOrigin;
    if (!originEdited && configured) {
      setOriginDraft(configured);
    }
  }, [artifactsQuery.data?.configuredOrigin, originEdited]);

  const effectiveOrigin = originDraft.trim() || browserOrigin;
  const originStatus = normalizeControlPlaneOrigin(effectiveOrigin);
  const oneClickCommand = hostAgentOneClickCommand({
    scope,
    token,
    controlPlaneOrigin: effectiveOrigin,
    useSudo,
  });
  const command = hostAgentStartCommand(
    scope,
    originStatus.ok ? originStatus.origin : undefined,
  );
  const phase = stateQuery.data?.phase;
  const targets = artifactsQuery.data?.targets ?? [];
  const artifactsReady = targets.length > 0;

  return (
    <div className="divide-y [&>*]:py-5 [&>*:first-child]:pt-0 [&>*:last-child]:pb-0">
      {copyError && (
        <p role="alert" className="text-xs font-medium text-destructive">
          {copyError}
        </p>
      )}

      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <Terminal aria-hidden="true" className="size-4 text-primary" />
            <p className="text-sm font-medium text-foreground">
              1. 一键安装并启动服务
            </p>
          </div>
          <div className="flex flex-wrap items-center gap-3">
            {targets.map((target) => (
              <Badge
                key={`${target.os}/${target.arch}`}
                variant="secondary"
                className="font-mono text-[11px] font-normal"
              >
                {target.os}/{target.arch}
              </Badge>
            ))}
            <div className="flex items-center gap-2">
              <label
                htmlFor={sudoId}
                className="cursor-pointer text-xs text-muted-foreground"
              >
                使用 sudo
              </label>
              <Switch
                id={sudoId}
                checked={useSudo}
                onCheckedChange={setUseSudo}
              />
            </div>
          </div>
        </div>

        <div className="grid gap-1.5">
          <label
            htmlFor={originId}
            className="text-xs font-medium text-muted-foreground"
          >
            控制台接入地址（目标服务器需能访问此地址）
          </label>
          <Input
            id={originId}
            value={originDraft}
            onChange={(event) => {
              setOriginEdited(true);
              setOriginDraft(event.target.value);
            }}
            placeholder="https://panel.example.com"
            className="font-mono text-xs"
            autoComplete="off"
          />
          {!originStatus.ok && (
            <p role="alert" className="text-xs text-warning">
              {originStatus.reason}
            </p>
          )}
        </div>

        {artifactsQuery.isSuccess && !artifactsReady && (
          <Notice tone="info" title="服务器需手动放置节点程序">
            当前控制台未提供自动下载安装包（可通过 <code className="font-mono">--agent-dist-dir</code> 指定目录）；若目标服务器尚未放置 <code className="font-mono">routeweaver-node-agent</code>、<code className="font-mono">routeweaver-xray</code> 与 <code className="font-mono">routeweaver-sing-box</code>，请先复制后再执行下方命令。
          </Notice>
        )}

        <CodePreview
          label="Shell (POSIX sh)"
          ariaLabel="一键安装并启动命令"
          content={oneClickCommand}
          wrap
          copyLabel="复制一键命令"
          copied={copiedKey === "oneclick"}
          onCopy={() => void copy("oneclick", oneClickCommand)}
        />
        <p className="text-xs leading-relaxed text-muted-foreground">
          执行后将自动创建权限为 <code className="font-mono">600</code> 的 <code className="font-mono">/etc/routeweaver/agent.token</code>、校验 SHA-256 安装 <code className="font-mono">/usr/local/bin/routeweaver-*</code>，并配置启动 <code className="font-mono">routeweaver-agent.service</code>。
        </p>
      </div>

      <div className="space-y-3">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-sm font-medium">2. 手动凭据与前台命令（备选）</p>
          <ActionButton
            type="button"
            variant="outline"
            size="sm"
            leadingIcon={
              copiedKey === "token" ? (
                <Check aria-hidden="true" className="size-3.5" />
              ) : (
                <Copy aria-hidden="true" className="size-3.5" />
              )
            }
            onClick={() => void copy("token", token)}
          >
            {copiedKey === "token" ? "已复制" : "复制令牌"}
          </ActionButton>
        </div>
        <p className="text-xs leading-relaxed text-muted-foreground">
          适用于非 systemd 容器或手动放置程序的场景：保存令牌至 <code className="font-mono">/etc/routeweaver/agent.token</code>（权限 600）后运行下方前台命令。
        </p>
        <div className="grid gap-1.5 text-sm font-medium">
          <label htmlFor={tokenId}>接入令牌</label>
          <PasswordInput
            id={tokenId}
            revealLabel="接入令牌"
            value={token}
            readOnly
            autoComplete="off"
          />
        </div>
        <CodePreview
          label="前台启动命令"
          ariaLabel="Agent 前台启动命令"
          content={command}
          wrap
          copyLabel="复制启动命令"
          copied={copiedKey === "command"}
          onCopy={() => void copy("command", command)}
        />
      </div>

      <div className="space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-sm font-medium">3. 连接状态</p>
          {stateQuery.isError ? (
            <ActionButton
              type="button"
              variant="outline"
              size="sm"
              onClick={() => void stateQuery.refetch()}
            >
              重试
            </ActionButton>
          ) : (
            <ActionButton
              type="button"
              variant="outline"
              size="sm"
              leadingIcon={<RotateCw aria-hidden="true" className="size-3.5" />}
              pending={stateQuery.isFetching}
              keepFocusableWhilePending
              onClick={() => void stateQuery.refetch()}
            >
              刷新状态
            </ActionButton>
          )}
        </div>
        {stateQuery.isError ? (
          <p role="status" className="text-xs text-destructive">
            {stateQuery.error instanceof Error
              ? stateQuery.error.message
              : "无法读取服务器 Agent 状态，请重试"}
          </p>
        ) : stateQuery.isPending ? (
          <p role="status" className="text-xs text-muted-foreground">
            正在查询服务器 Agent 连接状态…
          </p>
        ) : phase === "online" ? (
          <div role="status" className="flex flex-wrap items-center gap-2 text-xs">
            <span
              aria-hidden="true"
              className="size-2 rounded-full bg-success"
            />
            <span className="font-medium text-foreground">Agent 已连接</span>
            {stateQuery.data?.platform && (
              <Badge variant="outline" className="font-mono text-[11px]">
                {stateQuery.data.platform}
              </Badge>
            )}
            {stateQuery.data?.lastSeen && (
              <span className="text-muted-foreground">
                上次连接 {dateLabel(stateQuery.data.lastSeen)}
              </span>
            )}
          </div>
        ) : phase === "offline" || phase === "expired" || phase === "revoked" ? (
          <div role="status" className="flex flex-wrap items-center gap-2 text-xs">
            <span
              aria-hidden="true"
              className="size-2 rounded-full bg-warning"
            />
            <span className="font-medium text-foreground">
              {hostAgentPhases[phase]}
            </span>
          </div>
        ) : (
          <div role="status" className="flex flex-wrap items-center gap-2 text-xs">
            <span
              aria-hidden="true"
              className="size-2 animate-pulse rounded-full bg-warning motion-reduce:animate-none"
            />
            <span className="text-muted-foreground">
              正在等待服务器 Agent 连接
            </span>
          </div>
        )}
      </div>
    </div>
  );
}

/** Unified 3-step onboarding wizard rendered inline for empty inventory or in a dialog thereafter. */
export function ServerOnboardingWizard({
  mode,
  open = true,
  onClose,
  onHostRegistered,
  onOpenHost,
}: {
  mode: "inline" | "dialog";
  open?: boolean;
  onClose?: () => void;
  onHostRegistered: (host: HostRecord) => void;
  onOpenHost: (host: HostRecord, nextAction: "overview" | "add-core") => void;
}) {
  const client = useQueryClient();
  const hostFormId = useId();
  const enrollFormId = useId();
  const tokenId = useId();

  const [step, setStep] = useState<1 | 2 | 3>(1);
  const [createdHost, setCreatedHost] = useState<HostRecord | null>(null);
  const [issued, setIssued] = useState<IssuedHostEnrollment | null>(null);

  const [hostForm] = useForm();
  const [enrollForm] = useForm();
  const [hostBaseline, setHostBaseline] = useState("");
  const hostValues = useWatch([], { form: hostForm, preserve: true });
  const [dateOpen, setDateOpen] = useState(false);
  const [datePending, setDatePending] = useState(false);

  const draftHostIdRef = useRef(newID("host"));
  const hostFocusOwnerRef = useRef({});
  const enrollFocusOwnerRef = useRef({});
  const activeRef = useRef(true);
  const enrollSubmittingRef = useRef(false);

  useLayoutEffect(() => {
    activeRef.current = true;
    return () => {
      activeRef.current = false;
    };
  }, []);

  useEffect(() => {
    if (!open || step !== 1) return;
    hostForm.resetFields();
    hostForm.setFieldsValue({});
    setHostBaseline(JSON.stringify(hostForm.getFieldsValue(true)));
  }, [open, step, hostForm]);

  useLayoutEffect(() => {
    if (!open || step !== 2 || !createdHost || issued) return;
    enrollForm.setFieldsValue({
      expiresAt: new Date(Date.now() + 7 * 86400000).toISOString(),
    });
  }, [open, step, createdHost, issued, enrollForm]);

  const { confirm, confirming } = useDiscardConfirmation(
    mode === "dialog"
      ? "server-onboarding-wizard-dialog"
      : "server-onboarding-wizard-inline",
  );

  const hostMutation = useMutation({
    mutationFn: (fields: Record<string, unknown>) => {
      const value = { ...fields, id: draftHostIdRef.current };
      return saveRecord<HostRecord>("hosts", value, true);
    },
    retry: false,
    networkMode: "always",
    onSuccess: (saved) => {
      if (!activeRef.current) return;
      client.invalidateQueries({ queryKey: ["infrastructure"] });
      onHostRegistered(saved);
      setCreatedHost(saved);
      setStep(2);
    },
  });

  const enrollMutation = useMutation({
    mutationFn: async (values: { expiresAt: string; nodeId: string }) => {
      const response = await post<IssuedHostEnrollment>(
        "/agent/hosts/enrollments",
        values,
      );
      if (activeRef.current) setIssued(response);
    },
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onSettled: () => {
      if (activeRef.current) enrollSubmittingRef.current = false;
    },
  });

  const dirtyHostDraft =
    open &&
    step === 1 &&
    hostBaseline !== "" &&
    JSON.stringify(hostValues || {}) !== hostBaseline;
  const enrollmentPending = enrollMutation.isPending || !!issued;

  useUnsavedChanges(
    open && (dirtyHostDraft || enrollmentPending),
    enrollmentPending
      ? enrollMutation.isPending
        ? "接入凭据正在创建。离开不会取消操作，旧凭据可能已失效；新令牌返回后将无法在此页查看。"
        : "离开将清除此页显示的接入令牌，请先保存到对应服务器。"
      : undefined,
  );

  const agentQuery = useHostAgentState(createdHost?.id ?? "", {
    enabled: Boolean(open && createdHost && (issued || step === 3)),
    refetchInterval: (q) =>
      open && step === 2 && issued && q.state.data?.phase !== "online"
        ? 3000
        : false,
  });
  const agentOnline = agentQuery.data?.phase === "online";
  const agentPhase =
    agentQuery.data?.phase ?? (issued ? "awaiting-agent" : "unregistered");
  const busy = hostMutation.isPending || enrollMutation.isPending || confirming;
  const submitting = hostMutation.isPending || enrollMutation.isPending;

  const finishToHost = (nextAction: "overview" | "add-core") => {
    if (!createdHost || busy) return;
    setIssued(null);
    activeRef.current = false;
    client.invalidateQueries({ queryKey: ["host-agent", createdHost.id] });
    onOpenHost(createdHost, nextAction);
  };

  const handleClose = () => {
    if (
      mode !== "dialog" ||
      !activeRef.current ||
      hostMutation.isPending ||
      enrollMutation.isPending ||
      confirming
    ) {
      return;
    }
    if (dirtyHostDraft) {
      confirm(
        {
          title: "放弃尚未保存的配置修改？",
          description: "当前填写的服务器配置尚未保存。",
          confirmLabel: "放弃修改",
          cancelLabel: "继续编辑",
        },
        () => {
          activeRef.current = false;
          onClose?.();
        },
      );
      return;
    }
    setIssued(null);
    activeRef.current = false;
    onClose?.();
  };

  const stepper = (
    <ol
      aria-label="服务器接入流程"
      className="grid grid-cols-3 gap-3 text-xs sm:text-sm"
    >
      {onboardingSteps.map((title, index) => {
        const stepNumber = (index + 1) as 1 | 2 | 3;
        const completed = step > stepNumber;
        const active = step === stepNumber;
        return (
          <li
            key={title}
            aria-current={active ? "step" : undefined}
            className={
              active || completed
                ? "font-medium text-foreground"
                : "text-muted-foreground"
            }
          >
            <span
              aria-hidden="true"
              className={`mb-2 flex size-6 items-center justify-center rounded-full text-xs ${
                completed
                  ? "bg-success text-success-foreground"
                  : active
                    ? "bg-primary text-primary-foreground"
                    : "border bg-background"
              }`}
            >
              {completed ? <Check className="size-3.5" /> : stepNumber}
            </span>
            {title}
          </li>
        );
      })}
    </ol>
  );

  const stepBody = (
    <>
      {step === 1 && (
        <AppForm
          id={hostFormId}
          form={hostForm}
          submitErrorFocusOwner={open && step === 1 ? hostFocusOwnerRef.current : null}
          disabled={hostMutation.isPending || confirming}
          onFinish={(values) => {
            if (!activeRef.current || hostMutation.isPending || confirming) {
              return;
            }
            hostMutation.mutate(values);
          }}
        >
          <ErrorNotice error={hostMutation.error} />
          <AppField
            name="name"
            label="服务器名称"
            rules={[{ required: true }]}
          >
            <Input placeholder="例如：FRA 01" />
          </AppField>
          <AppField
            name="address"
            label="服务器连接地址"
            rules={[{ required: true, message: "请输入服务器的 IP 或域名" }]}
          >
            <Input placeholder="fra.example.com" />
          </AppField>
          <p className="text-sm text-muted-foreground">
            供中转服务器或默认对外线路连接此服务器时使用，不同于核心监听 IP。
          </p>
          <div className="grid gap-4 sm:grid-cols-2">
            <AppField name="group" label="服务器分组">
              <Input placeholder="例如：生产入口" maxLength={64} />
            </AppField>
            <AppField
              name="tags"
              label="标签"
              trigger="onValueChange"
              rules={[
                { type: "array", max: 32, message: "最多添加 32 个标签" },
              ]}
            >
              <MultiChoice
                options={[]}
                placeholder="用于筛选批量变更范围"
                creatable
              />
            </AppField>
          </div>
        </AppForm>
      )}

      {step === 2 && createdHost && (
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border bg-muted/30 px-4 py-3 text-sm">
            <div className="min-w-0 space-y-0.5">
              <p className="font-medium text-foreground">{createdHost.name}</p>
              <p className="break-all font-mono text-xs text-muted-foreground">
                {createdHost.address}
              </p>
            </div>
            <Badge variant="secondary" className="font-normal">
              已保存
            </Badge>
          </div>

          {!issued ? (
            <AppForm<{ expiresAt: string }>
              id={enrollFormId}
              form={enrollForm}
              submitErrorFocusOwner={open && step === 2 && !issued ? enrollFocusOwnerRef.current : null}
              disabled={enrollMutation.isPending}
              onFinish={(values) => {
                if (
                  !activeRef.current ||
                  enrollSubmittingRef.current ||
                  issued ||
                  dateOpen ||
                  datePending
                ) {
                  return;
                }
                enrollSubmittingRef.current = true;
                enrollMutation.mutate({
                  expiresAt: values.expiresAt,
                  nodeId: createdHost.id,
                });
              }}
            >
              <ErrorNotice error={enrollMutation.error} />
              <p className="text-sm text-muted-foreground">
                为「{createdHost.name}」签发一次性主机接入凭据，随后在服务器保存令牌并启动 Agent。
              </p>
              <AppField
                name="expiresAt"
                label="凭据到期时间"
                rules={[{ required: true }]}
              >
                <PolicyDateInput
                  allowClear={false}
                  onOpenChange={setDateOpen}
                  onPendingChange={setDatePending}
                />
              </AppField>
            </AppForm>
          ) : (
            <div className="space-y-4">
              <Notice tone="success" title="接入凭据已创建">
                每台服务器只需接入一次 Agent，后续添加核心无需重新接入
              </Notice>
              <AgentDeploymentGuide
                hostId={createdHost.id}
                scope={issued.scope}
                token={issued.token}
                tokenId={tokenId}
              />
              <p className="text-xs text-muted-foreground">
                继续或离开后将清除此页显示的接入令牌，请先保存到对应服务器。
              </p>
            </div>
          )}
        </div>
      )}

      {step === 3 && createdHost && (
        <div className="space-y-4">
          <div className="divide-y rounded-lg border bg-card">
            <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-sm">
              <span className="text-muted-foreground">服务器</span>
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium text-foreground">
                  {createdHost.name}
                </span>
                <span className="font-mono text-xs text-muted-foreground">
                  {createdHost.address}
                </span>
                <Badge variant="secondary" className="font-normal">
                  已保存
                </Badge>
              </div>
            </div>
            <div className="flex flex-wrap items-center justify-between gap-3 px-4 py-3 text-sm">
              <span className="text-muted-foreground">主机 Agent</span>
              <div className="flex flex-wrap items-center gap-2">
                <Badge variant="outline" className="gap-1.5 font-normal">
                  <span
                    aria-hidden="true"
                    className={`size-1.5 rounded-full ${
                      agentPhase === "online"
                        ? "bg-success"
                        : agentPhase === "unregistered"
                          ? "bg-muted-foreground/50"
                          : "bg-warning"
                    }`}
                  />
                  {hostAgentPhases[agentPhase]}
                </Badge>
                {agentQuery.data?.platform && (
                  <Badge variant="outline" className="font-mono text-[11px]">
                    {agentQuery.data.platform}
                  </Badge>
                )}
              </div>
            </div>
          </div>

          <p className="text-sm leading-relaxed text-muted-foreground">
            {agentOnline
              ? "主机 Agent 已就绪。可立即添加受管核心（受管 sing-box 或受管 Xray），下发配置并创建监听端点。"
              : "服务器已保存并签发接入凭据。可先添加受管核心实例草稿，待主机 Agent 连接上线后下发应用。"}
          </p>
        </div>
      )}
    </>
  );

  const footer =
    step === 1 ? (
      <div
        className={`flex w-full flex-wrap items-center gap-2 ${
          mode === "dialog" ? "justify-end" : "justify-end"
        }`}
      >
        {mode === "dialog" && (
          <ActionButton
            type="button"
            variant="outline"
            disabled={busy}
            onClick={handleClose}
          >
            取消
          </ActionButton>
        )}
        <ActionButton
          type="submit"
          form={hostFormId}
          variant="default"
          pending={hostMutation.isPending}
          disabled={confirming}
        >
          保存并继续
          <ArrowRight aria-hidden="true" className="size-4" />
        </ActionButton>
      </div>
    ) : step === 2 ? (
      !issued ? (
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <ActionButton
            type="button"
            variant="ghost"
            disabled={enrollMutation.isPending}
            onClick={() => finishToHost("overview")}
          >
            稍后接入，进入服务器
          </ActionButton>
          <ActionButton
            type="submit"
            form={enrollFormId}
            variant="default"
            disabled={dateOpen || datePending}
            pending={enrollMutation.isPending}
          >
            创建接入凭据
          </ActionButton>
        </div>
      ) : (
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <ActionButton
            type="button"
            variant="outline"
            onClick={() => finishToHost("overview")}
          >
            {agentOnline ? "进入服务器概览" : "暂不等待，进入服务器"}
          </ActionButton>
          <ActionButton
            type="button"
            variant="default"
            onClick={() => {
              setIssued(null);
              setStep(3);
            }}
          >
            {agentOnline ? "下一步：配置核心" : "继续下一步"}
          </ActionButton>
        </div>
      )
    ) : (
      <div className="flex w-full flex-wrap items-center justify-between gap-2">
        <ActionButton
          type="button"
          variant="outline"
          onClick={() => finishToHost("overview")}
        >
          进入服务器概览
        </ActionButton>
        <ActionButton
          type="button"
          variant="default"
          onClick={() => finishToHost("add-core")}
        >
          添加第一个核心
        </ActionButton>
      </div>
    );

  if (mode === "inline") {
    return (
      <section
        aria-label="接入首台服务器"
        className="overflow-hidden rounded-lg border bg-card text-left"
      >
        <div className="border-b bg-muted/30 px-5 py-5 sm:px-8">
          {stepper}
        </div>
        <div className="space-y-6 p-5 sm:p-8">
          <h2 className="text-xl font-semibold tracking-tight">
            {step === 1
              ? "添加首台服务器"
              : step === 2
                ? "部署主机 Agent"
                : "配置核心与监听"}
          </h2>
          {stepBody}
          <div className="border-t pt-5">{footer}</div>
        </div>
      </section>
    );
  }

  return (
    <TaskDialog
      open={open}
      title="添加服务器"
      size="lg"
      pending={submitting}
      bodyProps={{ className: "space-y-5" }}
      onOpenChange={(next) => {
        if (!next) handleClose();
      }}
      footer={footer}
    >
      <div className="border-b pb-4">{stepper}</div>
      {stepBody}
    </TaskDialog>
  );
}
