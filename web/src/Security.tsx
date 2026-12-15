import { SettingsGroup } from "./ui-patterns/settings-group";
import { SecurityRecoveryNotice, useSecurityRecovery } from "./SecurityRecovery";
import { PasswordInput } from "@/ui-patterns/password-input";
import { QRCodeSVG as QRCode } from "qrcode.react";
import { ActionButton } from "@/ui-patterns/actions";
import { Input } from "@/components/ui/input";
import { InputOTP, InputOTPGroup, InputOTPSlot } from "@/components/ui/input-otp";
import { Notice } from "@/ui-patterns/notice";
import { useForm, AppField, AppForm } from "@/ui-patterns/form";
import { Check, Copy, ShieldCheck as SafetyCertificateOutlined } from "lucide-react";
import { useLayoutEffect, useRef, useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { toast } from "sonner";
import { APIError, post } from "./api";
import type { Session } from "./types";
import { useSessionAccess } from "./SessionBoundary";
import { ErrorNotice, QueryState } from "./components";

function enrollmentError(error: Error | null) {
  if (!(error instanceof APIError)) return error;
  const messages: Record<string, string> = {
    "400:invalid credentials": "当前账号或密码未通过验证，请检查后重试。",
    "403:invalid credentials": "当前密码或验证码不正确，请检查后重试。",
    "400:MFA already enabled": "此账号已启用两步验证，请刷新页面查看当前状态。",
    "400:MFA enrollment expired, already completed, or invalid code":
      "设置可能已过期、已完成，或验证码不正确。请检查验证码；仍无法启用时，刷新页面确认状态后再决定是否重新设置。",
    "403:local browser session required": "请使用账号密码登录后管理两步验证。",
    "403:local administrator session required": "请使用账号密码登录后管理两步验证。",
    "429:too many MFA attempts; retry later": "两步验证尝试次数过多，请稍后再试。",
  };
  const message = messages[`${error.status}:${error.message}`];
  return message ? new Error(message) : error;
}

function TotpOTP(props: Omit<React.ComponentProps<typeof InputOTP>, "maxLength" | "render" | "children">) {
  return (
    <InputOTP {...props} maxLength={6} pattern="^[0-9]*$" inputMode="numeric" autoComplete="one-time-code">
      <InputOTPGroup>
        {Array.from({ length: 6 }, (_, index) => (
          <InputOTPSlot key={index} index={index} className="h-10 w-10" />
        ))}
      </InputOTPGroup>
    </InputOTP>
  );
}

export function SecuritySettings({ recoveryNotice = true }: { recoveryNotice?: boolean }) {
  const { snapshot } = useSessionAccess();
  return <MFASetupTask key={`${snapshot.accountEpoch}:${snapshot.generation}`} recoveryNotice={recoveryNotice} />;
}

function MFASetupTask({ recoveryNotice }: { recoveryNotice: boolean }) {
  const { lifecycle, snapshot } = useSessionAccess();
  const recovery = useSecurityRecovery(snapshot.session?.user.id ?? "");
  const active = useRef(true);
  const submitting = useRef(false);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);
  const session = {
    data: snapshot.session,
    isLoading: snapshot.phase === "checking",
    error: snapshot.error,
    refetch: lifecycle.check,
  };
  const [setup, setSetup] = useState<{
    secret: string;
    uri: string;
  } | null>(null);
  const [disabling, setDisabling] = useState(false);
  const [copiedSecret, setCopiedSecret] = useState(false);
  const [enableUncertain, setEnableUncertain] = useState(false);
  const uncertainEnable = useRef(false);
  const [passwordForm] = useForm();
  const [codeForm] = useForm();
  const [disableForm] = useForm();

  const prepare = useMutation({
    mutationFn: async (values: { password: string }) => {
      try {
        if (!active.current) throw new Error("设置页面已关闭，本次尚未提交。");
        const value = await recovery.run(
          "mfa-setup",
          snapshot.session!.user.id,
          () => post<{ secret: string; uri: string }>("/auth/mfa/setup", values),
          (value) =>
            typeof value?.secret === "string" &&
            Boolean(value.secret.trim()) &&
            typeof value?.uri === "string" &&
            Boolean(value.uri.trim()),
          "未收到完整的验证器设置。请先查看当前状态，再决定是否重新设置。",
        );
        if (active.current) {
          setSetup({ secret: value.secret, uri: value.uri });
          passwordForm.resetFields();
        }
      } finally {
        values.password = "";
      }
    },
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onSettled: () => {
      submitting.current = false;
    },
  });

  const enable = useMutation({
    mutationFn: async (values: { code: string }) => {
      try {
        if (!active.current) throw new Error("设置页面已关闭，本次尚未提交。");
        try {
          const expectedRole = snapshot.session?.user.role;
          await recovery.run(
            "mfa-enable",
            snapshot.session!.user.id,
            () => post<Session>("/auth/mfa/enable", values),
            (value) =>
              typeof value?.user?.id === "string" &&
              Boolean(value.user.id) &&
              value.user.id === snapshot.session?.user.id &&
              value.user.role === expectedRole &&
              value.user.mfaEnabled === true &&
              typeof value.csrfToken === "string" &&
              Boolean(value.csrfToken.trim()),
            "启用结果尚未确认。请先查看当前登录状态，不要重复提交。",
          );
        } catch (error) {
          if (
            recovery.hasRecord() &&
            !(error instanceof APIError && [400, 401, 403, 429].includes(error.status))
          ) {
            if (active.current) {
              uncertainEnable.current = true;
              setEnableUncertain(true);
              codeForm.resetFields();
            }
            throw new Error("启用结果尚未确认。请先查看当前登录状态，不要重复提交。");
          }
          throw error;
        }
      } finally {
        values.code = "";
      }
    },
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onSuccess: () => {
      if (!active.current) return;
      setSetup(null);
      codeForm.resetFields();
      prepare.reset();
    },
    onSettled: () => {
      submitting.current = false;
    },
  });

  const disable = useMutation({
    mutationFn: async (values: { currentPassword: string; totp: string }) => {
      try {
        if (!active.current) throw new Error("设置页面已关闭，本次尚未提交。");
        const expectedRole = snapshot.session?.user.role;
        return await recovery.run(
          "mfa-disable",
          snapshot.session!.user.id,
          () => post<Session>("/auth/mfa/disable", values),
          (value) =>
            typeof value?.user?.id === "string" &&
            value.user.id === snapshot.session?.user.id &&
            value.user.role === expectedRole &&
            value.user.mfaEnabled === false &&
            typeof value.csrfToken === "string" &&
            Boolean(value.csrfToken.trim()),
          "关闭两步验证的结果尚未确认。请先查看当前状态，不要重复提交。",
        );
      } finally {
        values.currentPassword = "";
        values.totp = "";
      }
    },
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onError: () => {
      if (active.current && recovery.hasRecord()) {
        disableForm.resetFields();
      }
    },
    onSuccess: (next) => {
      if (!active.current) return;
      disableForm.resetFields();
      setDisabling(false);
      if (!recovery.shared) {
        lifecycle.accept(next);
        lifecycle.changed();
      }
      toast.success("两步验证已关闭，其他会话已退出");
    },
    onSettled: () => {
      submitting.current = false;
    },
  });

  const dismissSetup = () => {
    if (!active.current || submitting.current) return;
    setSetup(null);
    codeForm.resetFields();
    passwordForm.resetFields();
    prepare.reset();
    enable.reset();
    uncertainEnable.current = false;
    setEnableUncertain(false);
  };

  return (
    <SettingsGroup title="两步验证">
      <div className="space-y-5 px-5 pb-5 sm:px-6">
        {recoveryNotice && <SecurityRecoveryNotice recovery={recovery} />}
        <QueryState loading={session.isLoading} error={session.error} retry={() => session.refetch()}>
          {session.data?.user.mfaEnabled === true ? (
            <div className="space-y-4">
              <div className="security-enabled flex flex-wrap items-center justify-between gap-3 rounded-md border border-success/25 bg-success/[0.05] p-4">
                <div className="flex items-start gap-3 [&>svg]:mt-0.5 [&>svg]:shrink-0 [&>svg]:text-success">
                  <SafetyCertificateOutlined aria-hidden="true" />
                  <div>
                    <h3 className="text-sm font-medium">两步验证已启用</h3>
                    <p className="mt-1 text-sm text-muted-foreground">
                      登录与修改敏感信息时需输入验证器应用中的 6 位动态验证码。
                    </p>
                  </div>
                </div>
                {!disabling && (
                  <ActionButton
                    variant="outline"
                    size="sm"
                    disabled={recovery.blocked || disable.isPending}
                    onClick={() => {
                      disable.reset();
                      disableForm.resetFields();
                      setDisabling(true);
                    }}
                  >
                    关闭两步验证
                  </ActionButton>
                )}
              </div>
              {disabling && (
                <AppForm
                  form={disableForm}
                  disabled={disable.isPending || recovery.blocked}
                  className="max-w-md space-y-4 rounded-lg border bg-muted/20 p-4"
                  onFinish={(v) => {
                    if (!active.current || submitting.current || recovery.blocked) return;
                    submitting.current = true;
                    disable.mutate({
                      currentPassword: v.currentPassword,
                      totp: v.totp,
                    });
                  }}
                >
                  <h4 className="text-sm font-medium">验证身份以关闭两步验证</h4>
                  <ErrorNotice error={enrollmentError(disable.error)} />
                  <AppField name="currentPassword" label="验证当前密码（关闭两步验证）" rules={[{ required: true }]}>
                    <PasswordInput autoComplete="current-password" revealLabel="关闭两步验证的验证密码" />
                  </AppField>
                  <AppField
                    name="totp"
                    label="验证器 6 位验证码"
                    description="请输入尚未使用过的新动态验证码。"
                    rules={[
                      { required: true },
                      { pattern: /^\d{6}$/, message: "请输入六位数字验证码" },
                    ]}
                  >
                    <TotpOTP />
                  </AppField>
                  <p className="text-xs text-muted-foreground">
                    关闭后将保留当前会话并退出其他登录会话；如需更换验证器设备，可在关闭后重新绑定。
                  </p>
                  <div className="flex flex-wrap items-center gap-2">
                    <ActionButton
                      type="submit"
                      variant="destructive"
                      pending={disable.isPending}
                      disabled={recovery.blocked}
                    >
                      确认关闭两步验证
                    </ActionButton>
                    <ActionButton
                      variant="ghost"
                      disabled={disable.isPending}
                      onClick={() => {
                        disableForm.resetFields();
                        disable.reset();
                        setDisabling(false);
                      }}
                    >
                      取消
                    </ActionButton>
                  </div>
                </AppForm>
              )}
            </div>
          ) : setup ? (
            <>
              <Notice tone="info" title="使用验证器扫描二维码">
                本次设置需在生成后 10 分钟内完成。完成下方验证后才会启用；请妥善保存验证器的安全备份。
              </Notice>
              <div className="qr-container my-5 grid w-fit justify-items-start gap-3 rounded-lg border bg-white p-4 text-black">
                <QRCode value={setup.uri} size={190} />
              </div>
              <details className="space-y-3 rounded-lg border p-4">
                <summary className="muted cursor-pointer text-sm text-muted-foreground">无法扫码？手动输入密钥</summary>
                <div className="mt-3 flex flex-wrap items-center gap-2">
                  <Input
                    aria-label="验证器设置密钥"
                    value={setup.secret}
                    readOnly
                    autoComplete="off"
                    className="min-w-0 flex-1 font-mono"
                  />
                  <ActionButton
                    variant="outline"
                    size="sm"
                    leadingIcon={
                      copiedSecret ? (
                        <Check className="size-3.5" aria-hidden="true" />
                      ) : (
                        <Copy className="size-3.5" aria-hidden="true" />
                      )
                    }
                    onClick={async () => {
                      try {
                        await navigator.clipboard.writeText(setup.secret);
                        setCopiedSecret(true);
                        toast.success("已复制密钥");
                        window.setTimeout(() => setCopiedSecret(false), 2000);
                      } catch {
                        toast.error("复制失败，请手动选中复制");
                      }
                    }}
                  >
                    {copiedSecret ? "已复制" : "复制密钥"}
                  </ActionButton>
                </div>
              </details>
              <p className="mt-4 text-sm text-muted-foreground">
                关闭只清除此页的设置密钥和输入，不会撤销已提交的启用操作。
              </p>
              <AppForm
                disabled={enable.isPending || enableUncertain || recovery.blocked}
                form={codeForm}
                className="mt-6 max-w-sm"
                onFinish={(v) => {
                  if (!active.current || submitting.current || uncertainEnable.current || recovery.blocked) return;
                  submitting.current = true;
                  enable.mutate({ code: v.code });
                }}
              >
                <ErrorNotice error={enrollmentError(enable.error)} />
                <AppField
                  name="code"
                  label="验证器验证码"
                  rules={[
                    { required: true },
                    { pattern: /^\d{6}$/, message: "请输入六位数字验证码" },
                  ]}
                >
                  <TotpOTP />
                </AppField>
                <p className="text-sm text-muted-foreground">启用后将更新当前登录状态，并退出其他登录会话。</p>
                <div className="flex flex-wrap items-center gap-2">
                  <ActionButton
                    type="submit"
                    pending={enable.isPending}
                    disabled={enableUncertain || recovery.blocked}
                    variant="default"
                  >
                    验证并启用
                  </ActionButton>
                  <ActionButton disabled={enable.isPending} onClick={dismissSetup} variant="ghost">
                    关闭设置
                  </ActionButton>
                </div>
              </AppForm>
            </>
          ) : (
            <AppForm
              disabled={prepare.isPending || recovery.blocked}
              form={passwordForm}
              className="settings-form max-w-md space-y-5"
              onFinish={(v) => {
                if (!active.current || submitting.current || recovery.blocked) return;
                submitting.current = true;
                prepare.mutate({ password: v.password });
              }}
            >
              <p className="text-sm text-muted-foreground">
                绑定 TOTP 验证器应用（如 Google Authenticator、1Password、Bitwarden），为你的账号开启两步验证保护。
              </p>
              <ErrorNotice error={enrollmentError(prepare.error)} />
              <AppField name="password" label="验证当前账号密码" rules={[{ required: true }]}>
                <PasswordInput autoComplete="current-password" revealLabel="两步验证设置的验证密码" />
              </AppField>
              <ActionButton type="submit" pending={prepare.isPending} disabled={recovery.blocked} variant="default">
                设置两步验证
              </ActionButton>
            </AppForm>
          )}
        </QueryState>
      </div>
    </SettingsGroup>
  );
}
