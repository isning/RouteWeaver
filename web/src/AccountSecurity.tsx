import { RotateCw } from "lucide-react";
import { SubscriptionFetchPrivacySettings } from "./SubscriptionFetchAlerts";
import { useSecurityRecovery, SecurityRecoveryNotice, type SecurityRecovery } from "./SecurityRecovery";
import { Metadata } from "@/ui-patterns/metadata";
import { PageSection } from "@/ui-patterns/page-layout";
import { Suspense, useLayoutEffect, useId, useRef, useState, type ReactNode } from "react";
import { PageBoundary } from "./PageBoundary";
import { LoadingState } from "@/ui-patterns/loading-state";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Shield, Users } from "lucide-react";
import { toast } from "sonner";
import { TaskDialog, useTaskReturnFocus } from "@/ui-patterns/task-overlays";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { Input } from "@/components/ui/input";
import { PasswordInput } from "@/ui-patterns/password-input";
import { AppField, AppForm, useForm, useWatch } from "@/ui-patterns/form";
import { ActionButton } from "@/ui-patterns/actions";
import { Notice } from "@/ui-patterns/notice";
import { useConfirm } from "@/ui-patterns/confirmations";
import { EmptyState, ErrorNotice, PageHeader, QueryState, Section, StatusBadge } from "./components";
import { APIError, list, post, request } from "./api";
import { dateLabel } from "./model";
import { useUnsavedChanges } from "./navigation";
import type { Session } from "./types";

type Props = {
  session: Session;
  onSessionChanged: (session: Session) => void;
  onSignedOut: () => void;
  mfaSettings?: ReactNode;
};
function securityError(error: Error | null) {
  if (
    error instanceof APIError &&
    error.status === 403 &&
    error.message === "invalid credentials"
  )
    return new Error("当前密码或验证码不正确，请核对后重试。");
  if (
    error instanceof APIError &&
    error.message === "local browser session required"
  )
    return new Error(
      "请使用账号密码登录后管理账号安全；管理员令牌不能执行此操作。",
    );
  return error;
}
type ActiveSession = { id: string; expiresAt: string; current: boolean };
const passwordRule = {
  validator: (_rule: unknown, value: string) => {
    const bytes = new TextEncoder().encode(value || "").length;
    return bytes >= 12 && bytes <= 72
      ? Promise.resolve()
      : Promise.reject(
          new Error(bytes < 12 ? "密码过短，请增加长度" : "密码过长，请缩短后重试"),
        );
  },
};
function Reauthentication({
  mfa,
  prefix = "",
}: {
  mfa?: boolean;
  prefix?: string;
}) {
  return (
    <>
      <AppField
        name="currentPassword"
        label={`${prefix}当前密码`}
        rules={[{ required: true }]}
      >
        <PasswordInput autoComplete="current-password" revealLabel={prefix === "验证" ? "退出其他会话的验证密码" : `${prefix}当前密码`} />
      </AppField>
      {mfa && (
        <AppField
          name="totp"
          label={
            prefix === "验证" ? "退出其他会话的验证码" : `${prefix}验证器验证码`
          }
          description="使用尚未用于登录或其他操作的新验证码。"
          rules={[
            { required: true },
            { pattern: /^\d{6}$/, message: "输入六位验证码" },
          ]}
        >
          <Input
            inputMode="numeric"
            autoComplete="one-time-code"
            maxLength={6}
          />
        </AppField>
      )}
    </>
  );
}
export function AccountSecurityPage(props: Props) {
  return <AccountSecurityTask key={props.session.user.id} {...props} />;
}
function AccountSecurityTask({
  session,
  onSessionChanged,
  onSignedOut,
  mfaSettings,
}: Props) {
  const client = useQueryClient();
  const recovery = useSecurityRecovery(session.user.id);
  const sectionID = useId();
  const confirm = useConfirm();
  const sessionRefresh = useRef<HTMLButtonElement>(null);
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);
  const [form] = useForm();
  const [revokeForm] = useForm();
  const [dirty, setDirty] = useState(false);
  const [revokeDirty, setRevokeDirty] = useState(false);
  const submitting = useRef(false);
  const sessions = useQuery({
    queryKey: ["account-sessions", session.user.id],
    queryFn: () => list<ActiveSession>("/auth/sessions"),
  });
  const changePassword = useMutation({
    mutationFn: (values: {
      currentPassword: string;
      newPassword: string;
      totp?: string;
    }) => recovery.run("password", session.user.id,
      () => post<Session>("/auth/password", values),
      (next) => Boolean(next?.user?.id === session.user.id && typeof next.csrfToken === "string" && next.csrfToken)),
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onError: () => {
      if (!active.current) return;
      // Only uncertain writes discard the secret draft; definite validation errors retain it.
      if (recovery.hasRecord()) {
        form.resetFields(); setDirty(false);
      }
    },
    onSuccess: (next) => {
      if (!active.current) return;
      form.resetFields();
      setDirty(false);
      // The session owner adopts the rotated credentials and refreshes private
      // queries only after committing the new transport generation.
      if (!recovery.shared) onSessionChanged(next);
      toast.success("密码已修改，其他会话已退出");
    },
    onSettled: (_data, _error, values) => {
      if (typeof values === "object") {
        for (const key of Object.keys(values)) Reflect.set(values, key, "");
      }
      submitting.current = false;
    },
  });
  const revokeOthers = useMutation({
    mutationFn: (values: { currentPassword: string; totp?: string }) =>
      recovery.run("revoke-others", session.user.id,
        () => post<{ ok: boolean }>("/auth/sessions/revoke-others", values), (result) => result?.ok === true),
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onError: () => {
      if (active.current && recovery.hasRecord()) { revokeForm.resetFields(); setRevokeDirty(false); }
    },
    onSuccess: () => {
      if (!active.current) return;
      revokeForm.resetFields();
      setRevokeDirty(false);
      client.invalidateQueries({ queryKey: ["account-sessions"] });
      toast.success("其他会话已退出");
    },
    onSettled: (_data, _error, values) => {
      if (typeof values === "object") {
        for (const key of Object.keys(values)) Reflect.set(values, key, "");
      }
      submitting.current = false;
    },
  });
  const revoke = useMutation({
    mutationFn: (id: string) =>
      recovery.run("revoke-session", id, () => request<{ current: boolean }>(
        `/auth/sessions/${encodeURIComponent(id)}`,
        { method: "DELETE" },
      ), (result) => typeof result?.current === "boolean"),
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onSuccess: (result) => {
      if (!active.current) return;
      if (result.current) onSignedOut();
      else {
        client.invalidateQueries({ queryKey: ["account-sessions"] });
        toast.success("会话已退出");
      }
    },
    onSettled: (_data, _error, values) => {
      if (typeof values === "object") {
        for (const key of Object.keys(values)) Reflect.set(values, key, "");
      }
      submitting.current = false;
    },
  });
  const pending =
    changePassword.isPending || revokeOthers.isPending || revoke.isPending;
  const blocked = pending || recovery.blocked;
  useUnsavedChanges(dirty || revokeDirty || pending);
  return (
    <div className="mx-auto w-full min-w-0 max-w-[96rem] space-y-6">
      <PageHeader title="账号安全" />
      <div className="max-w-4xl space-y-6">
      <SecurityRecoveryNotice recovery={recovery} pending={pending} />
      {session.user.passwordChangeRequired && (
        <Notice tone="warning" title="请先更换临时密码">
          管理员已重置当前账号密码，完成密码更新后方可继续访问订阅与控制台。
        </Notice>
      )}
      <PageSection id={`${sectionID}-account-password`} label="修改密码设置">
      <Section title="修改密码">
        <AppForm
          form={form}
          className="max-w-xl"
          disabled={blocked}
          onValuesChange={() => setDirty(true)}
          onFinish={(values) => {
            if (!active.current || submitting.current || blocked) return;
            submitting.current = true;
            changePassword.mutate({
              currentPassword: values.currentPassword,
              newPassword: values.newPassword,
              ...(values.totp ? { totp: values.totp } : {}),
            });
          }}
        >
          <ErrorNotice error={securityError(changePassword.error)} />
          <Reauthentication mfa={session.user.mfaEnabled} />
          <AppField
            name="newPassword"
            label="新密码"
            description="12–72 字节，建议混合使用字母、数字和符号"
            rules={[{ required: true }, passwordRule]}
          >
            <PasswordInput autoComplete="new-password" revealLabel="新密码" />
          </AppField>
          <AppField
            name="confirmation"
            label="确认新密码"
            dependencies={["newPassword"]}
            rules={[
              { required: true },
              {
                validator: (_rule, value) =>
                  value === form.getFieldValue("newPassword")
                    ? Promise.resolve()
                    : Promise.reject(new Error("两次输入的新密码不一致")),
              },
            ]}
          >
            <PasswordInput autoComplete="new-password" revealLabel="确认新密码" />
          </AppField>
          <p className="text-sm text-muted-foreground">
            修改后保留当前会话，其他会话立即失效。已下载的连接凭据不会因此从节点撤销。
          </p>
          <ActionButton
            type="submit"
            pending={changePassword.isPending}
            disabled={recovery.blocked || pending && !changePassword.isPending}
          >
            修改密码
          </ActionButton>
        </AppForm>
      </Section>
      </PageSection>
      <PageSection id={`${sectionID}-account-sessions`} label="登录会话设置">
      <Section
        title="登录会话"
        extra={
          <ActionButton
            variant="outline"
            ref={sessionRefresh}
            onClick={() => sessions.refetch()}
            disabled={blocked}
            aria-label="刷新会话"
            title="刷新会话"
            leadingIcon={<RotateCw aria-hidden="true" />}
          />
        }
      >
        <ErrorNotice error={revoke.error} />
        <QueryState
          loading={sessions.isPending} paused={sessions.isPaused} loadingLayout="table"
          error={securityError(sessions.error)}
          retry={() => sessions.refetch()}
        >
          {sessions.data?.length === 0 && (
            <EmptyState
              icon={<Shield aria-hidden="true" />}
              title="没有有效会话。"
              description="当前没有处于登录状态的浏览器会话。"
            />
          )}
          {Boolean(sessions.data?.length) && <ul className="-mx-5 divide-y border-y sm:-mx-6">
            {sessions.data?.map((entry, index) => (
              <li
                key={entry.id}
                className="flex flex-wrap items-center justify-between gap-3 px-5 py-4 sm:px-6"
              >
                <div className="min-w-0 space-y-1">
                  <strong className="text-sm">
                    {entry.current ? "当前会话" : `其他会话 ${index + 1}`}
                  </strong>
                  <p className="text-sm text-muted-foreground">
                    到期时间：{dateLabel(entry.expiresAt)}
                  </p>
                  <details className="text-xs text-muted-foreground">
                    <summary>会话标识</summary>
                    <span className="break-all">{entry.id}</span>
                  </details>
                </div>
                <ActionButton
                  variant="outline"
                  disabled={blocked}
                  onClick={() => {
                    let exitedCurrent = entry.current;
                    confirm({
                      title: entry.current
                        ? "退出当前会话？"
                        : "退出所选会话？",
                      description: entry.current
                        ? "当前页面将返回登录。未保存的输入将丢失。"
                        : `此会话将立即失效，保留其他会话。到期时间：${dateLabel(entry.expiresAt)}。会话标识：${entry.id}`,
                      confirmLabel: "退出会话",
                      cancelLabel: "保留",
                      destructive: true,
                      returnFocusOnSuccess: () => active.current && !exitedCurrent ? sessionRefresh.current : null,
                      onConfirm: async () => {
                        if (!active.current || submitting.current || recovery.blocked) return;
                        submitting.current = true;
                        const result = await revoke.mutateAsync(entry.id);
                        exitedCurrent = result.current;
                      },
                    });
                  }}
                >
                  {entry.current ? "退出当前会话" : "退出此会话"}
                </ActionButton>
              </li>
            ))}
          </ul>}
        </QueryState>
        <AppForm
          form={revokeForm}
          disabled={blocked}
          className="-mx-5 -mb-5 mt-5 space-y-4 border-t bg-muted/30 px-5 py-5 sm:-mx-6 sm:px-6 [&>*]:max-w-xl"
          onValuesChange={() => setRevokeDirty(true)}
          onFinish={(values) => {
            if (!active.current || blocked || submitting.current) return;
            submitting.current = true;
            revokeOthers.mutate(values);
          }}
        >
          <h3 className="text-sm font-medium">退出其他所有会话</h3>
          <ErrorNotice error={securityError(revokeOthers.error)} />
          <Reauthentication mfa={session.user.mfaEnabled} prefix="验证" />
          <p className="text-sm text-muted-foreground">
            其他浏览器会话将立即失效，当前会话保留；不会撤销已下载的连接凭据。
          </p>
          <ActionButton
            type="submit"
            variant="outline"
            pending={revokeOthers.isPending}
            disabled={recovery.blocked || pending && !revokeOthers.isPending}
          >
            退出其他所有会话
          </ActionButton>
        </AppForm>
      </Section>
      </PageSection>
      {!session.user.passwordChangeRequired && (
        <PageSection id={`${sectionID}-account-privacy`} label="订阅隐私设置">
          <Section title="订阅隐私">
            <div className="flex flex-wrap items-center justify-between gap-3">
              <p className="text-sm text-muted-foreground">新 IP 提醒会记录拉取订阅时的来源 IP，并在站内提醒新出现的地址。</p>
              <SubscriptionFetchPrivacySettings disabled={blocked} />
            </div>
          </Section>
        </PageSection>
      )}
      {session.user.role === "admin" &&
        !session.user.passwordChangeRequired && (
          <PageSection id={`${sectionID}-account-recovery`} label="账号恢复与退役设置">
            <AccountRecovery session={session} recovery={recovery} />
          </PageSection>
        )}
      {mfaSettings && (
        <PageSection id={`${sectionID}-account-mfa`} label="管理员二次验证设置">
          <PageBoundary>
            <Suspense
              fallback={
                <LoadingState layout="form" label="正在加载二次验证设置" />
              }
            >
              {mfaSettings}
            </Suspense>
          </PageBoundary>
        </PageSection>
      )}
      </div>
    </div>
  );
}

type Account = Session["user"] & {
  username: string;
  disabled: boolean;
  retired: boolean;
};
type SecurityAction =
  "disable" | "enable" | "retire" | "reset-password" | "reset-mfa";
const actions: Record<SecurityAction, { label: string; consequence: ReactNode }> =
  {
    disable: {
      label: "停用账号",
      consequence: (
        <div className="space-y-1.5">
          <p>立即阻止登录和订阅链接交付，并退出目标账号的所有登录会话。</p>
          <ul className="list-disc space-y-1 pl-4">
            <li>托管入口将拒绝新连接与续期，已有连接可能在续期被拒绝或租约到期时结束。</li>
            <li>保留数据和服务授权配置；非托管节点上的已下载凭据仍需另行撤销。</li>
          </ul>
        </div>
      ),
    },
    enable: {
      label: "恢复账号",
      consequence: (
        <div className="space-y-1.5">
          <p>解除账号停用限制，账号需重新登录。</p>
          <p>服务授权沿用原配置，已停用的服务保持停用。</p>
        </div>
      ),
    },
    retire: {
      label: "永久退役账号",
      consequence: (
        <div className="space-y-1.5">
          <p>永久阻止登录和订阅链接交付，并退出所有登录会话。</p>
          <ul className="list-disc space-y-1 pl-4">
            <li>托管入口将拒绝新连接与续期，已有连接可能在续期被拒绝或租约到期时结束。</li>
            <li>账号不能重新启用，历史数据保留；非托管节点上的已下载凭据仍需另行撤销。</li>
          </ul>
        </div>
      ),
    },
    "reset-password": {
      label: "重置账号密码",
      consequence: (
        <div className="space-y-1.5">
          <p>退出目标账号的所有会话，对方下次登录必须更换临时密码。</p>
          <ul className="list-disc space-y-1 pl-4">
            <li>请通过你确认安全的渠道单独交付临时密码。</li>
            <li>此操作不会发送消息，也不会解除账号停用或二次验证。</li>
          </ul>
        </div>
      ),
    },
    "reset-mfa": {
      label: "重置二次验证",
      consequence: (
        <div className="space-y-1.5">
          <p>移除目标账号的二次验证并退出所有会话，密码保持不变。</p>
          <p>请先核实账号持有人的身份，再让对方重新设置验证器。</p>
        </div>
      ),
    },
  };
function AccountRecovery({ session, recovery }: { session: Session; recovery: SecurityRecovery }) {
  const accounts = useQuery({
    queryKey: ["security-accounts"],
    queryFn: () => list<Account>("/admin/accounts"),
  });
  const [target, setTarget] = useState<Account | null>(null);
  const accountIdentity = useRef(new Map<string, HTMLElement>());
  const recoveryHeading = useRef<HTMLDivElement>(null);
  return (
    <div ref={recoveryHeading} tabIndex={-1} role="group" aria-label="账号恢复与退役"
      className="rounded-lg outline-none focus-visible:ring-2 focus-visible:ring-ring">
    <Section
      title="账号恢复与退役"
      description={
        <>
          <p>此处管理账号的登录密码、会话与启停状态；流量额度与线路权限请前往「用户」管理。</p>
          <p>停用或永久注销账号后，用户将立即无法登录与更新订阅，历史审计与用量记录仍会保留。</p>
        </>
      }
    >
      <QueryState
        loading={accounts.isPending} paused={accounts.isPaused} loadingLayout="table"
        error={securityError(accounts.error)}
        retry={() => accounts.refetch()}
      >
        {accounts.data?.length === 0 && (
          <EmptyState
            icon={<Users aria-hidden="true" />}
            title="没有账号记录。"
            description="尚无已注册的平台账号。"
          />
        )}
        {Boolean(accounts.data?.length) && <ul className="-mx-5 -mb-5 divide-y border-t sm:-mx-6">
          {accounts.data?.map((account) => (
            <li
              key={account.id}
              aria-label={account.name}
              className="flex flex-wrap items-center justify-between gap-3 px-5 py-4 sm:px-6"
            >
              <div className="min-w-0 space-y-1">
                <strong tabIndex={-1}
                  ref={element => { if (element) accountIdentity.current.set(account.id, element); else accountIdentity.current.delete(account.id); }}
                  className="break-words rounded-sm text-sm outline-none focus-visible:ring-2 focus-visible:ring-ring">{account.name}</strong>
                <Metadata className="break-all text-sm text-muted-foreground">
                  <span>{account.username}</span>
                  <span>{account.role === "admin" ? "管理员" : "个人账号"}</span>
                </Metadata>
                <StatusBadge tone={account.retired ? "neutral" : account.disabled || account.passwordChangeRequired ? "warning" : "success"}>
                  {account.retired
                    ? "已永久退役"
                    : account.disabled
                      ? "已停用"
                      : account.passwordChangeRequired
                        ? "须更换密码"
                        : "可登录"}
                </StatusBadge>
                {account.id === session.user.id && (
                  <p className="text-xs text-muted-foreground">
                    当前账号，请使用上方安全设置。
                  </p>
                )}
              </div>
              <ActionButton
                variant="outline"
                aria-label={`管理 ${account.name}`}
                disabled={recovery.blocked || account.id === session.user.id || account.retired}
                onClick={() => setTarget(account)}
              >
                管理账号
              </ActionButton>
            </li>
          ))}
        </ul>}
      </QueryState>
      {target && (
        <AccountRecoveryTask
          key={target.id}
          target={target}
          actor={session.user}
          recovery={recovery}
          returnFocusIdentity={() => accountIdentity.current.get(target.id) || recoveryHeading.current}
          onClose={() => setTarget(null)}
        />
      )}
    </Section>
    </div>
  );
}
function AccountRecoveryTask({
  target,
  actor,
  recovery,
  onClose,
  returnFocusIdentity,
}: {
  target: Account;
  actor: Session["user"];
  recovery: SecurityRecovery;
  onClose: () => void;
  returnFocusIdentity: () => HTMLElement | null;
}) {
  const [form] = useForm();
  const formId = useId();
  const completed = useRef(false);
  const opener = useTaskReturnFocus();
  const action: SecurityAction =
    useWatch("action", form) || (target.disabled ? "enable" : "disable");
  const [dirty, setDirty] = useState(false);
  const { confirm, confirming } = useDiscardConfirmation(target.id);
  const active = useRef(true),
    submitting = useRef(false);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);
  const client = useQueryClient();
  const save = useMutation({
    mutationFn: (value: {
      action: SecurityAction;
      reason: string;
      currentPassword: string;
      totp?: string;
      newPassword?: string;
    }) =>
      recovery.run(value.action, target.id, () => post<Account>(
        `/admin/accounts/${encodeURIComponent(target.id)}/security`,
        value,
      ), (result) => result?.id === target.id),
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onError: () => {
      if (active.current && recovery.hasRecord()) {
        form.setFieldsValue({ currentPassword: "", totp: "", newPassword: "" });
      }
    },
    onSuccess: () => {
      if (!active.current) return;
      client.invalidateQueries({ queryKey: ["admin-state"] });
      client.invalidateQueries({ queryKey: ["security-accounts"] });
      client.invalidateQueries({ queryKey: ["admin-state-users"] });
      client.invalidateQueries({ queryKey: ["announcement-users"] });
      form.resetFields();
      setDirty(false);
      toast.success("账号安全设置已更新");
      completed.current = true;
      onClose();
    },
    onSettled: (_data, _error, values) => {
      if (typeof values === "object") {
        for (const key of Object.keys(values)) Reflect.set(values, key, "");
      }
      submitting.current = false;
    },
  });
  useUnsavedChanges(dirty || save.isPending);
  const close = () => {
    if (save.isPending || submitting.current || confirming) return;
    if (!dirty) return onClose();
    confirm(
      {
        title: "放弃未提交的账号操作？",
        description: recovery.hasRecord() ? "上一次操作结果尚未确认；关闭弹窗后仍可在「账号安全」页核对当前状态。" : "当前输入尚未提交，放弃后不会对目标账号产生任何更改。",
        confirmLabel: "放弃输入",
        cancelLabel: "继续编辑",
      },
      () => {
        if (active.current) onClose();
      },
    );
  };
  const options: SecurityAction[] = [
    target.disabled ? "enable" : "disable",
    "reset-password",
    ...(target.mfaEnabled ? ["reset-mfa" as const] : []),
    "retire",
  ];
  return (
    <TaskDialog
      scrollMode="auto"
      open
      returnFocusFallback={returnFocusIdentity}
      returnFocusDestination={() => completed.current || !opener?.isConnected ||
        opener.matches(":disabled,[aria-disabled='true']")
          ? returnFocusIdentity() : opener}
      title={`管理 ${target.name} 的账号`}
      description={`登录名：${target.username}`}
      onOpenChange={(open) => {
        if (!open) close();
      }}
      pending={save.isPending}
      footer={
        <div className="w-full space-y-3">
          <div className="text-sm leading-relaxed text-muted-foreground">
            {actions[action].consequence}
          </div>
          <div className="flex flex-wrap justify-end gap-2">
            <ActionButton variant="outline" onClick={close}>
              取消
            </ActionButton>
            <ActionButton
              type="submit"
              form={formId}
              variant={action === "enable" ? "default" : "destructive"}
              pending={save.isPending}
              disabled={recovery.blocked}
            >
              {actions[action].label}
            </ActionButton>
          </div>
        </div>
      }
    >
      <AppForm
        id={formId}
        form={form}
        initialValues={{ action }}
        disabled={save.isPending || recovery.blocked}
        onValuesChange={() => setDirty(true)}
        onFinish={(values) => {
          if (!active.current || submitting.current || recovery.blocked) return;
          submitting.current = true;
          save.mutate({
            action,
            reason: values.reason,
            currentPassword: values.currentPassword,
            ...(values.totp ? { totp: values.totp } : {}),
            ...(action === "reset-password"
              ? { newPassword: values.newPassword }
              : {}),
          });
        }}
      >
        <SecurityRecoveryNotice recovery={recovery} pending={save.isPending} />
        <ErrorNotice error={securityError(save.error)} />
        <AppField name="action" label="账号操作" trigger="onValueChange">
          <ChoiceSelect
            options={options.map((value) => ({
              value,
              label: actions[value].label,
            }))}
          />
        </AppField>
        {action === "reset-password" && (
          <AppField
            name="newPassword"
            label="临时密码"
            description="12–72 字节，建议混合使用字母、数字和符号"
            rules={[{ required: true }, passwordRule]}
          >
            <PasswordInput autoComplete="new-password" revealLabel="临时密码" />
          </AppField>
        )}
        {action === "retire" && (
          <AppField
            name="confirmTarget"
            label="输入登录名以确认永久退役"
            rules={[
              { required: true },
              {
                validator: (_rule, value) =>
                  value === target.username
                    ? Promise.resolve()
                    : Promise.reject(new Error("登录名不匹配")),
              },
            ]}
          >
            <Input autoComplete="off" />
          </AppField>
        )}
        <AppField
          name="reason"
          label="操作原因"
          rules={[
            { required: true },
            {
              validator: (_rule, value) => {
                const bytes = new TextEncoder().encode(
                  (value || "").trim(),
                ).length;
                return bytes >= 3 && bytes <= 500
                  ? Promise.resolve()
                  : Promise.reject(
                      new Error("操作原因须为 3–500 个 UTF-8 字节"),
                    );
              },
            },
          ]}
        >
          <Input autoComplete="off" />
        </AppField>
        <Reauthentication mfa={actor.mfaEnabled} prefix="管理员" />
      </AppForm>
    </TaskDialog>
  );
}
