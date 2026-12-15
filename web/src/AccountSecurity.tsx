import { LogOut, RotateCw, Shield, ShieldCheck } from "lucide-react";
import { SubscriptionFetchPrivacySettings } from "./SubscriptionFetchAlerts";
import {
  useSecurityRecovery,
  SecurityRecoveryNotice,
  type SecurityRecovery,
} from "./SecurityRecovery";
import { PageSection } from "@/ui-patterns/page-layout";
import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import {
  Suspense,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { PageBoundary } from "./PageBoundary";
import { LoadingState } from "@/ui-patterns/loading-state";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { TaskDialog, useTaskReturnFocus } from "@/ui-patterns/task-overlays";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import {
  InputOTP,
  InputOTPGroup,
  InputOTPSlot,
} from "@/components/ui/input-otp";
import { Tabs, TabsContent, TabsTrigger } from "@/components/ui/tabs";
import { PasswordInput } from "@/ui-patterns/password-input";
import { AppField, AppForm, useForm, useWatch } from "@/ui-patterns/form";
import { ActionButton } from "@/ui-patterns/actions";
import { Notice } from "@/ui-patterns/notice";
import { useConfirm } from "@/ui-patterns/confirmations";
import {
  EmptyState,
  ErrorNotice,
  PageHeader,
  QueryState,
  Section,
  StatusBadge,
} from "./components";
import { APIError, list, post, request } from "./api";
import { dateLabel } from "./model";
import { useUnsavedChanges } from "./navigation";
import type { AdminAccount, Session } from "./types";

type Props = {
  session: Session;
  onSessionChanged: (session: Session) => void;
  onSignedOut: () => void;
  mfaSettings?: ReactNode;
};

export function accountSecurityError(error: Error | null) {
  if (
    error instanceof APIError &&
    error.status === 403 &&
    error.message === "invalid credentials"
  )
    return new Error("当前密码或验证码不正确，请检查后重试。");
  if (
    error instanceof APIError &&
    error.status === 409 &&
    error.message === "username unavailable"
  )
    return new Error("该登录用户名已被占用，请更换后重试。");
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

export const accountPasswordRule = {
  validator: (_rule: unknown, value: string) => {
    const bytes = new TextEncoder().encode(value || "").length;
    return bytes >= 12 && bytes <= 72
      ? Promise.resolve()
      : Promise.reject(
          new Error(
            bytes < 12 ? "密码过短，至少需要 12 位字符" : "密码过长，请控制在 72 字符（字节）以内",
          ),
        );
  },
};

export const accountUsernameRule = {
  validator: (_rule: unknown, value: string) => {
    if (!value) return Promise.resolve();
    return !/\s/u.test(value) && /^[a-z0-9][a-z0-9_.@+-]{2,127}$/.test(value)
      ? Promise.resolve()
      : Promise.reject(
          new Error(
            "登录名须为 3–128 位，以小写英文字母或数字开头，仅支持小写字母、数字及 _ . @ + -",
          ),
        );
  },
};

export const accountDisplayNameRule = {
  validator: (_rule: unknown, value: string) => {
    const trimmed = (value || "").trim();
    const bytes = new TextEncoder().encode(trimmed).length;
    return bytes >= 1 && bytes <= 128 && !/[\r\n\0]/.test(trimmed)
      ? Promise.resolve()
      : Promise.reject(new Error("显示名称不能为空，且长度须在 128 字符（中文约 42 字）以内"));
  },
};

function TotpOTP({
  value,
  onChange,
  ...props
}: {
  id?: string;
  value?: string;
  onChange?: (value: string) => void;
  disabled?: boolean;
  "aria-invalid"?: boolean | "true" | "false";
  "aria-describedby"?: string;
}) {
  return (
    <InputOTP
      maxLength={6}
      pattern="^[0-9]*$"
      inputMode="numeric"
      autoComplete="one-time-code"
      value={value ?? ""}
      onChange={(next) => onChange?.(next)}
      {...props}
    >
      <InputOTPGroup>
        <InputOTPSlot index={0} />
        <InputOTPSlot index={1} />
        <InputOTPSlot index={2} />
        <InputOTPSlot index={3} />
        <InputOTPSlot index={4} />
        <InputOTPSlot index={5} />
      </InputOTPGroup>
    </InputOTP>
  );
}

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
        <PasswordInput
          autoComplete="current-password"
          revealLabel={
            prefix === "验证" ? "退出其他会话的验证密码" : `${prefix}当前密码`
          }
        />
      </AppField>
      {mfa && (
        <AppField
          name="totp"
          label={
            prefix === "验证"
              ? "退出其他会话的验证码"
              : `${prefix}验证器验证码`
          }
          description="使用尚未用于登录或其他操作的新验证码。"
          rules={[
            { required: true },
            { pattern: /^\d{6}$/, message: "输入六位验证码" },
          ]}
        >
          <TotpOTP />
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
  const revokeFormId = useId();
  const confirm = useConfirm();
  const sessionRefresh = useRef<HTMLButtonElement>(null);
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);

  const [activeTab, setActiveTab] = useState<"profile" | "auth" | "sessions">(
    "profile",
  );
  const [revokeDialogOpen, setRevokeDialogOpen] = useState(false);

  const [profileForm] = useForm();
  const [form] = useForm();
  const [revokeForm] = useForm();
  const [profileDirty, setProfileDirty] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [revokeDirty, setRevokeDirty] = useState(false);
  const submitting = useRef(false);

  const initialUsername = session.user.username ?? "";
  const [profileDraft, setProfileDraft] = useState({
    name: session.user.name ?? "",
    username: initialUsername,
  });
  useEffect(() => {
    if (!profileDirty) {
      const nextName = session.user.name ?? "";
      const nextUsername = session.user.username ?? "";
      profileForm.setFieldsValue({
        profileName: nextName,
        profileUsername: nextUsername,
        profilePassword: "",
        profileTotp: "",
      });
      setProfileDraft({ name: nextName, username: nextUsername });
    }
  }, [
    profileDirty,
    profileForm,
    session.user.name,
    session.user.username,
  ]);

  const hasKnownUsername =
    typeof session.user.username === "string" &&
    session.user.username.length > 0;
  const effectiveUsernameDraft = profileDraft.username.trim();
  const changingUsername = hasKnownUsername
    ? effectiveUsernameDraft !== "" &&
      effectiveUsernameDraft !== session.user.username
    : effectiveUsernameDraft !== "";
  const changingDisplayName =
    profileDraft.name.trim() !== (session.user.name ?? "");
  const profileHasChanges = changingDisplayName || changingUsername;

  const sessions = useQuery({
    queryKey: ["account-sessions", session.user.id],
    queryFn: () => list<ActiveSession>("/auth/sessions"),
    enabled: !session.user.passwordChangeRequired,
  });

  const updateProfile = useMutation({
    mutationFn: (values: {
      name: string;
      username: string;
      currentPassword?: string;
      totp?: string;
    }) => post<Session>("/auth/profile", values),
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onError: () => {
      if (active.current && recovery.hasRecord()) {
        profileForm.setFieldsValue({ profilePassword: "", profileTotp: "" });
        setProfileDirty(false);
      }
    },
    onSuccess: (next) => {
      if (!active.current) return;
      profileForm.setFieldsValue({
        profileName: next.user.name,
        profileUsername: next.user.username ?? "",
        profilePassword: "",
        profileTotp: "",
      });
      setProfileDraft({
        name: next.user.name,
        username: next.user.username ?? "",
      });
      setProfileDirty(false);
      void client.invalidateQueries({ queryKey: ["admin-state"] });
      void client.invalidateQueries({ queryKey: ["security-accounts"] });
      void client.invalidateQueries({ queryKey: ["overview"] });
      if (!recovery.shared) onSessionChanged(next);
      toast.success("个人资料已更新");
    },
    onSettled: (_data, _error, values) => {
      if (typeof values === "object" && values !== null) {
        if ("currentPassword" in values) values.currentPassword = "";
        if ("totp" in values) values.totp = "";
      }
      submitting.current = false;
    },
  });

  const changePassword = useMutation({
    mutationFn: (values: {
      currentPassword: string;
      newPassword: string;
      totp?: string;
    }) =>
      recovery.run(
        "password",
        session.user.id,
        () => post<Session>("/auth/password", values),
        (next) =>
          Boolean(
            next?.user?.id === session.user.id &&
              typeof next.csrfToken === "string" &&
              next.csrfToken,
          ),
      ),
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onError: () => {
      if (!active.current) return;
      if (recovery.hasRecord()) {
        form.resetFields();
        setDirty(false);
      }
    },
    onSuccess: (next) => {
      if (!active.current) return;
      form.resetFields();
      setDirty(false);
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
      recovery.run(
        "revoke-others",
        session.user.id,
        () => post<{ ok: boolean }>("/auth/sessions/revoke-others", values),
        (result) => result?.ok === true,
      ),
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onError: () => {
      if (active.current && recovery.hasRecord()) {
        revokeForm.resetFields();
        setRevokeDirty(false);
      }
    },
    onSuccess: () => {
      if (!active.current) return;
      revokeForm.resetFields();
      setRevokeDirty(false);
      setRevokeDialogOpen(false);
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
      recovery.run(
        "revoke-session",
        id,
        () =>
          request<{ current: boolean }>(
            `/auth/sessions/${encodeURIComponent(id)}`,
            { method: "DELETE" },
          ),
        (result) => typeof result?.current === "boolean",
      ),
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
    updateProfile.isPending ||
    changePassword.isPending ||
    revokeOthers.isPending ||
    revoke.isPending;
  const blocked = pending || recovery.blocked;
  useUnsavedChanges(
    (profileDirty && profileHasChanges) || dirty || revokeDirty || pending,
  );

  const passwordSection = (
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
          <ErrorNotice error={accountSecurityError(changePassword.error)} />
          <Reauthentication mfa={session.user.mfaEnabled} />
          <AppField
            name="newPassword"
            label="新密码"
            description="12–72 位字符（UTF-8 字节），建议混合使用字母、数字和符号"
            rules={[{ required: true }, accountPasswordRule]}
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
            <PasswordInput
              autoComplete="new-password"
              revealLabel="确认新密码"
            />
          </AppField>
          <p className="text-sm text-muted-foreground">
            修改后保留当前会话，其他会话立即失效。已下载的连接凭据不会因此从节点撤销。
          </p>
          <ActionButton
            type="submit"
            pending={changePassword.isPending}
            disabled={
              recovery.blocked || (pending && !changePassword.isPending)
            }
          >
            修改密码
          </ActionButton>
        </AppForm>
      </Section>
    </PageSection>
  );

  const closeRevokeDialog = () => {
    if (revokeOthers.isPending || submitting.current) return;
    setRevokeDialogOpen(false);
    revokeForm.resetFields();
    revokeOthers.reset();
    setRevokeDirty(false);
  };

  return (
    <div className="mx-auto w-full min-w-0 max-w-[96rem] space-y-6">
      <PageHeader
        title="账号安全"
        description={
          session.user.passwordChangeRequired
            ? "请先更新临时密码，再继续使用控制台与订阅服务。"
            : "管理你自己的个人资料、登录用户名、密码、两步验证与活跃会话。"
        }
      />
      <div className="max-w-4xl space-y-6">
        <SecurityRecoveryNotice recovery={recovery} pending={pending} />

        {session.user.passwordChangeRequired ? (
          <>
            <Notice tone="warning" title="请先更换临时密码">
              管理员已重置当前账号密码，完成密码更新后方可继续访问订阅与控制台。
            </Notice>
            {passwordSection}
          </>
        ) : (
          <Tabs
            className="gap-5"
            value={activeTab}
            onValueChange={(next) =>
              setActiveTab(next as "profile" | "auth" | "sessions")
            }
          >
            <div className="border-b">
              <ScrollableTabsList variant="line" className="gap-5 px-0">
                <TabsTrigger value="profile">基本资料</TabsTrigger>
                <TabsTrigger value="auth">登录与两步验证</TabsTrigger>
                <TabsTrigger value="sessions">活跃会话与隐私</TabsTrigger>
              </ScrollableTabsList>
            </div>

            <TabsContent
              value="profile"
              forceMount
              hidden={activeTab !== "profile"}
              className="mt-0 min-w-0 space-y-6"
            >
              <PageSection
                id={`${sectionID}-account-profile`}
                label="个人资料与登录身份"
              >
                <Section title="个人资料与登录身份">
                  <div className="mb-5 flex flex-wrap items-center justify-between gap-3 rounded-lg border bg-muted/25 px-4 py-3.5">
                    <div className="flex min-w-0 items-center gap-3">
                      <div
                        aria-hidden="true"
                        className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-primary/10 text-base font-semibold text-primary"
                      >
                        {(session.user.name || "?").slice(0, 1)}
                      </div>
                      <div className="min-w-0">
                        <div className="flex flex-wrap items-center gap-2">
                          <strong className="truncate text-sm font-semibold">
                            {session.user.name}
                          </strong>
                          <Badge
                            variant="secondary"
                            className="text-xs font-normal"
                          >
                            {session.user.role === "admin"
                              ? "管理员"
                              : "个人账号"}
                          </Badge>
                        </div>
                        {session.user.username && (
                          <p className="truncate font-mono text-xs text-muted-foreground">
                            @{session.user.username}
                          </p>
                        )}
                      </div>
                    </div>
                    <StatusBadge
                      tone={session.user.mfaEnabled ? "success" : "neutral"}
                    >
                      {session.user.mfaEnabled ? (
                        <span className="inline-flex items-center gap-1">
                          <ShieldCheck
                            className="size-3.5"
                            aria-hidden="true"
                          />
                          两步验证已开启
                        </span>
                      ) : (
                        "未开启两步验证"
                      )}
                    </StatusBadge>
                  </div>

                  <AppForm
                    form={profileForm}
                    className="max-w-xl"
                    initialValues={{
                      profileName: session.user.name ?? "",
                      profileUsername: initialUsername,
                      profilePassword: "",
                      profileTotp: "",
                    }}
                    disabled={blocked}
                    onValuesChange={(_changed, all) => {
                      setProfileDirty(true);
                      setProfileDraft({
                        name: String(all.profileName ?? ""),
                        username: String(all.profileUsername ?? ""),
                      });
                    }}
                    onFinish={(values) => {
                      if (
                        !active.current ||
                        submitting.current ||
                        blocked ||
                        !profileHasChanges
                      )
                        return;
                      submitting.current = true;
                      updateProfile.mutate({
                        name: String(values.profileName ?? "").trim(),
                        username: String(values.profileUsername ?? "").trim(),
                        ...(changingUsername
                          ? {
                              currentPassword: values.profilePassword,
                              ...(values.profileTotp
                                ? { totp: values.profileTotp }
                                : {}),
                            }
                          : {}),
                      });
                    }}
                  >
                    <ErrorNotice
                      error={accountSecurityError(updateProfile.error)}
                    />
                    <div className="grid gap-4 sm:grid-cols-2">
                      <AppField
                        name="profileName"
                        label="显示名称"
                        rules={[
                          { required: true, message: "请输入显示名称" },
                          accountDisplayNameRule,
                        ]}
                      >
                        <Input autoComplete="name" placeholder="你的显示名称" />
                      </AppField>
                      <AppField
                        name="profileUsername"
                        label="登录用户名"
                        description="3–128 位小写字母、数字及 _ . @ + -"
                        rules={[
                          { required: true, message: "请输入登录用户名" },
                          accountUsernameRule,
                        ]}
                      >
                        <Input
                          autoComplete="username"
                          className="font-mono"
                          placeholder="用于密码登录的账号名"
                        />
                      </AppField>
                    </div>

                    {changingUsername && (
                      <div className="space-y-4 rounded-lg border bg-muted/20 p-4">
                        <p className="text-xs leading-relaxed text-muted-foreground">
                          你正在修改登录用户名，请验证当前密码以确认身份（修改后下次登录请使用新登录名）。
                        </p>
                        <AppField
                          name="profilePassword"
                          label="验证当前密码（修改登录名）"
                          rules={[
                            {
                              required: true,
                              message: "请输入当前密码以确认修改登录名",
                            },
                          ]}
                        >
                          <PasswordInput
                            autoComplete="current-password"
                            revealLabel="修改登录名的验证密码"
                          />
                        </AppField>
                        {session.user.mfaEnabled && (
                          <AppField
                            name="profileTotp"
                            label="两步验证码（修改登录名）"
                            description="请输入验证器中尚未使用过的 6 位验证码。"
                            rules={[
                              { required: true, message: "请输入 6 位验证码" },
                              { pattern: /^\d{6}$/, message: "输入六位验证码" },
                            ]}
                          >
                            <TotpOTP />
                          </AppField>
                        )}
                      </div>
                    )}

                    <div className="flex flex-wrap items-center gap-2">
                      <ActionButton
                        type="submit"
                        pending={updateProfile.isPending}
                        disabled={
                          !profileHasChanges ||
                          recovery.blocked ||
                          (pending && !updateProfile.isPending)
                        }
                      >
                        保存资料
                      </ActionButton>
                      {profileDirty && profileHasChanges && (
                        <ActionButton
                          type="button"
                          variant="ghost"
                          disabled={blocked}
                          onClick={() => {
                            profileForm.setFieldsValue({
                              profileName: session.user.name ?? "",
                              profileUsername: initialUsername,
                              profilePassword: "",
                              profileTotp: "",
                            });
                            setProfileDraft({
                              name: session.user.name ?? "",
                              username: initialUsername,
                            });
                            updateProfile.reset();
                            setProfileDirty(false);
                          }}
                        >
                          还原修改
                        </ActionButton>
                      )}
                    </div>
                  </AppForm>
                </Section>
              </PageSection>
            </TabsContent>

            <TabsContent
              value="auth"
              forceMount
              hidden={activeTab !== "auth"}
              className="mt-0 min-w-0 space-y-6"
            >
              {mfaSettings && (
                <PageSection
                  id={`${sectionID}-account-mfa`}
                  label="两步验证设置"
                >
                  <PageBoundary>
                    <Suspense
                      fallback={
                        <LoadingState
                          layout="form"
                          label="正在加载两步验证设置"
                        />
                      }
                    >
                      {mfaSettings}
                    </Suspense>
                  </PageBoundary>
                </PageSection>
              )}
              {passwordSection}
            </TabsContent>

            <TabsContent
              value="sessions"
              forceMount
              hidden={activeTab !== "sessions"}
              className="mt-0 min-w-0 space-y-6"
            >
              <PageSection
                id={`${sectionID}-account-sessions`}
                label="登录会话设置"
              >
                <Section
                  title="登录会话"
                  extra={
                    <div className="flex flex-wrap items-center gap-2">
                      <ActionButton
                        variant="outline"
                        size="sm"
                        disabled={blocked}
                        leadingIcon={<LogOut aria-hidden="true" />}
                        onClick={() => {
                          revokeForm.resetFields();
                          revokeOthers.reset();
                          setRevokeDirty(false);
                          setRevokeDialogOpen(true);
                        }}
                      >
                        退出其他所有会话
                      </ActionButton>
                      <ActionButton
                        variant="outline"
                        size="sm"
                        ref={sessionRefresh}
                        onClick={() => sessions.refetch()}
                        disabled={blocked}
                        pending={sessions.isFetching}
                        aria-label="刷新会话"
                        title="刷新会话"
                        leadingIcon={<RotateCw aria-hidden="true" />}
                      />
                    </div>
                  }
                >
                  <ErrorNotice error={revoke.error} />
                  <QueryState
                    loading={sessions.isPending}
                    paused={sessions.isPaused}
                    loadingLayout="table"
                    error={accountSecurityError(sessions.error)}
                    retry={() => sessions.refetch()}
                  >
                    {sessions.data?.length === 0 && (
                      <EmptyState
                        icon={<Shield aria-hidden="true" />}
                        title="没有有效会话。"
                        description="当前没有处于登录状态的浏览器会话。"
                      />
                    )}
                    {Boolean(sessions.data?.length) && (
                      <ul className="-mx-5 divide-y border-y sm:-mx-6">
                        {sessions.data?.map((entry, index) => (
                          <li
                            key={entry.id}
                            className="flex flex-wrap items-center justify-between gap-3 px-5 py-4 sm:px-6"
                          >
                            <div className="min-w-0 space-y-1">
                              <strong className="text-sm">
                                {entry.current
                                  ? "当前会话"
                                  : `其他会话 ${index + 1}`}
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
                                  returnFocusOnSuccess: () =>
                                    active.current && !exitedCurrent
                                      ? sessionRefresh.current
                                      : null,
                                  onConfirm: async () => {
                                    if (
                                      !active.current ||
                                      submitting.current ||
                                      recovery.blocked
                                    )
                                      return;
                                    submitting.current = true;
                                    const result = await revoke.mutateAsync(
                                      entry.id,
                                    );
                                    exitedCurrent = result.current;
                                  },
                                });
                              }}
                            >
                              {entry.current ? "退出当前会话" : "退出此会话"}
                            </ActionButton>
                          </li>
                        ))}
                      </ul>
                    )}
                  </QueryState>
                </Section>
              </PageSection>

              <PageSection
                id={`${sectionID}-account-privacy`}
                label="订阅隐私设置"
              >
                <Section title="订阅隐私">
                  <div className="flex flex-wrap items-center justify-between gap-3">
                    <p className="text-sm text-muted-foreground">
                      新 IP 提醒会记录拉取订阅时的来源 IP，并在站内提醒新出现的地址。
                    </p>
                    <SubscriptionFetchPrivacySettings disabled={blocked} />
                  </div>
                </Section>
              </PageSection>
            </TabsContent>
          </Tabs>
        )}
      </div>

      <TaskDialog
        open={revokeDialogOpen}
        title="退出其他所有会话"
        description="其他浏览器会话将立即失效，当前会话保留；不会撤销已下载的连接凭据。"
        onOpenChange={(open) => {
          if (!open) closeRevokeDialog();
        }}
        pending={revokeOthers.isPending}
        footer={
          <div className="flex flex-wrap justify-end gap-2">
            <ActionButton
              variant="outline"
              disabled={revokeOthers.isPending}
              onClick={closeRevokeDialog}
            >
              取消
            </ActionButton>
            <ActionButton
              type="submit"
              form={revokeFormId}
              variant="destructive"
              pending={revokeOthers.isPending}
              disabled={
                recovery.blocked || (pending && !revokeOthers.isPending)
              }
            >
              确认退出其他会话
            </ActionButton>
          </div>
        }
      >
        <AppForm
          id={revokeFormId}
          form={revokeForm}
          disabled={blocked}
          onValuesChange={() => setRevokeDirty(true)}
          onFinish={(values) => {
            if (!active.current || blocked || submitting.current) return;
            submitting.current = true;
            revokeOthers.mutate(values);
          }}
        >
          <ErrorNotice error={accountSecurityError(revokeOthers.error)} />
          <Reauthentication mfa={session.user.mfaEnabled} prefix="验证" />
        </AppForm>
      </TaskDialog>
    </div>
  );
}

export type AdminSecurityActionKind =
  | "disable"
  | "enable"
  | "reset-password"
  | "reset-mfa"
  | "delete";

const adminActions: Record<
  AdminSecurityActionKind,
  { label: string; consequence: ReactNode }
> = {
  disable: {
    label: "停用账号",
    consequence: (
      <div className="space-y-1.5">
        <p>立即阻止登录和订阅分发，并退出目标账号的所有登录会话。</p>
        <ul className="list-disc space-y-1 pl-4">
          <li>
            托管入口将拒绝新连接与续期，已有连接可能在续期被拒绝或租约到期时结束。
          </li>
          <li>
            保留数据和服务授权配置；非托管节点上的已下载凭据仍需另行撤销。
          </li>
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
  "reset-password": {
    label: "重置账号密码",
    consequence: (
      <div className="space-y-1.5">
        <p>退出目标账号的所有会话，对方下次登录必须更换临时密码。</p>
        <ul className="list-disc space-y-1 pl-4">
          <li>请通过你确认安全的渠道单独发送临时密码。</li>
          <li>此操作不会发送消息，也不会解除账号停用或两步验证。</li>
        </ul>
      </div>
    ),
  },
  "reset-mfa": {
    label: "重置两步验证",
    consequence: (
      <div className="space-y-1.5">
        <p>移除目标账号的两步验证并退出所有会话，密码保持不变。</p>
        <p>请先核实账号持有人的身份，再让对方重新设置验证器。</p>
      </div>
    ),
  },
  delete: {
    label: "删除账号",
    consequence: (
      <div className="space-y-1.5">
        <p>
          彻底删除该账号及其用户配额、登录会话、订阅链接、用户组归属、服务授权与托管节点入口凭据。
        </p>
        <ul className="list-disc space-y-1 pl-4">
          <li>
            不会保留任何“已退役”残留记录，登录用户名将立即释放，相关受管节点会同步下发移除凭据后的新配置。
          </li>
          <li>此操作不可撤销；非托管节点上的静态凭据仍需在外部自行更换。</li>
        </ul>
      </div>
    ),
  },
};

export function AccountSecurityDialog({
  target,
  actor,
  recovery,
  initialAction,
  onClose,
  returnFocusIdentity,
}: {
  target: AdminAccount;
  actor: Session["user"];
  recovery: SecurityRecovery;
  initialAction?: AdminSecurityActionKind;
  onClose: () => void;
  returnFocusIdentity: (completedAction?: AdminSecurityActionKind | null) => HTMLElement | null;
}) {
  const [form] = useForm();
  const formId = useId();
  const completed = useRef(false);
  const completedAction = useRef<AdminSecurityActionKind | null>(null);
  const opener = useTaskReturnFocus();
  const defaultAction: AdminSecurityActionKind = target.retired
    ? "delete"
    : initialAction || (target.disabled ? "enable" : "disable");
  const action: AdminSecurityActionKind =
    useWatch("action", form) || defaultAction;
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
      action: AdminSecurityActionKind;
      reason: string;
      currentPassword: string;
      totp?: string;
      newPassword?: string;
    }) =>
      recovery.run(
        value.action,
        target.id,
        () =>
          post<{ id: string; deleted?: boolean }>(
            `/admin/accounts/${encodeURIComponent(target.id)}/security`,
            value,
          ),
        (result) =>
          result?.id === target.id &&
          (value.action !== "delete" || result.deleted === true),
      ),
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onError: () => {
      if (active.current && recovery.hasRecord()) {
        form.setFieldsValue({ currentPassword: "", totp: "", newPassword: "" });
      }
    },
    onSuccess: (_res, submitted) => {
      if (!active.current) return;
      if (submitted.action === "delete") {
        client.setQueryData(["security-accounts"], (prev: unknown) => {
          if (Array.isArray(prev)) {
            return prev.filter((item) => (item as AdminAccount)?.id !== target.id);
          }
          if (prev && typeof prev === "object" && "accounts" in prev) {
            const record = prev as { available: boolean; accounts: AdminAccount[] };
            return {
              ...record,
              accounts: (record.accounts || []).filter((item) => item.id !== target.id),
            };
          }
          return prev;
        });
        client.setQueryData(["admin-state"], (prev: unknown) => {
          if (prev && typeof prev === "object" && "users" in prev) {
            const record = prev as { users?: { id: string }[] };
            return {
              ...record,
              users: (record.users || []).filter((item) => item.id !== target.id),
            };
          }
          return prev;
        });
      }
      client.invalidateQueries({ queryKey: ["admin-state"] });
      client.invalidateQueries({ queryKey: ["security-accounts"] });
      client.invalidateQueries({ queryKey: ["admin-state-users"] });
      client.invalidateQueries({ queryKey: ["user-groups"] });
      client.invalidateQueries({ queryKey: ["announcement-users"] });
      form.resetFields();
      setDirty(false);
      toast.success(
        submitted.action === "delete"
          ? "账号及关联数据已彻底删除"
          : "账号安全设置已更新",
      );
      completed.current = true;
      completedAction.current = submitted.action;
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
        description: recovery.hasRecord()
          ? "上一次操作结果尚未确认；关闭弹窗后仍可在当前页面查看状态提醒。"
          : "当前输入尚未提交，放弃后不会对目标账号产生任何更改。",
        confirmLabel: "放弃输入",
        cancelLabel: "继续编辑",
      },
      () => {
        if (active.current) onClose();
      },
    );
  };
  const options: AdminSecurityActionKind[] = target.retired
    ? ["delete"]
    : [
        target.disabled ? "enable" : "disable",
        "reset-password",
        ...(target.mfaEnabled ? (["reset-mfa"] as const) : []),
        "delete",
      ];
  return (
    <TaskDialog
      scrollMode="auto"
      open
      returnFocusFallback={() => returnFocusIdentity(completedAction.current)}
      returnFocusDestination={() =>
        completed.current ||
        !opener?.isConnected ||
        opener.matches(":disabled,[aria-disabled='true']")
          ? returnFocusIdentity(completedAction.current)
          : opener
      }
      title={`管理 ${target.name} 的账号`}
      description={`登录名：${target.username}`}
      onOpenChange={(open) => {
        if (!open) close();
      }}
      pending={save.isPending}
      footer={
        <div className="flex w-full flex-wrap justify-end gap-2">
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
            {adminActions[action].label}
          </ActionButton>
        </div>
      }
    >
      <AppForm
        id={formId}
        form={form}
        initialValues={{ action: defaultAction }}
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
        <ErrorNotice error={accountSecurityError(save.error)} />
        <AppField name="action" label="账号操作" trigger="onValueChange">
          <ChoiceSelect
            options={options.map((value) => ({
              value,
              label: adminActions[value].label,
            }))}
          />
        </AppField>
        <Notice tone={action === "enable" ? "info" : "warning"}>
          {adminActions[action].consequence}
        </Notice>
        {action === "reset-password" && (
          <AppField
            name="newPassword"
            label="临时密码"
            description="12–72 位字符（UTF-8 字节），建议混合使用字母、数字和符号"
            rules={[{ required: true }, accountPasswordRule]}
          >
            <PasswordInput
              autoComplete="new-password"
              revealLabel="临时密码"
            />
          </AppField>
        )}
        {action === "delete" && (
          <AppField
            name="confirmTarget"
            label="输入登录名以确认删除账号"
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
            <Input autoComplete="off" className="font-mono" />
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
                      new Error("操作原因请填写 3–500 个字符（中文约 160 字以内）"),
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
