import { useId, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { SettingsGroup } from "@/ui-patterns/settings-group";
import { APIError, put, request } from "./api";
import { ErrorNotice, QueryState } from "./components";
import { useUnsavedChanges } from "./navigation";

type DeliverySettings = {
  refreshHours: number;
  supportURL?: string;
  profilePageURL?: string;
  builtInProfilePage?: boolean;
  detectClientFormat?: boolean;
  xrayClientPattern?: string;
  mihomoClientPattern?: string;
  singBoxClientPattern?: string;
  rawLinksClientPattern?: string;
  base64ClientPattern?: string;
  profileTitle?: string;
  announcement?: string;
  responseHeaders?: Record<string, string>;
  gzipCompression?: boolean;
  revision: number;
};
type DeliveryField = Exclude<keyof DeliverySettings, "revision">;
const path = "/admin/subscription-delivery";
const key = ["subscription-delivery"];

export function SubscriptionDeliverySettings() {
  const [draftToggles, setDraftToggles] = useState<{
    detectClientFormat?: boolean;
    builtInProfilePage?: boolean;
  }>({});
  const query = useQuery({
    queryKey: key,
    queryFn: () => request<DeliverySettings>(path),
    refetchOnWindowFocus: false,
  });
  const showClientPatterns =
    draftToggles.detectClientFormat ?? !!query.data?.detectClientFormat;
  const useBuiltInProfilePage =
    draftToggles.builtInProfilePage ?? !!query.data?.builtInProfilePage;
  return (
    <SettingsGroup title="订阅交付">
      <QueryState loading={query.isPending} paused={query.isPaused} loadingLayout="field" error={query.data ? null : query.error} retry={() => query.refetch()}>
        {query.data && (
          <div className="space-y-6 px-5 pb-5 sm:px-6">
            <ErrorNotice error={query.error} />
            <div className="space-y-1">
              <h3 className="text-xs font-medium tracking-wide text-muted-foreground">展示与刷新</h3>
              <div className="divide-y">
                <DeliveryFieldForm field="refreshHours" label="建议刷新间隔（小时）" action="保存刷新间隔" saved="刷新间隔已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                <DeliveryFieldForm field="profileTitle" label="订阅显示标题" action="保存显示标题" saved="显示标题已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                <DeliveryFieldForm field="announcement" label="订阅公告" action="保存公告" saved="订阅公告已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                <DeliveryFieldForm field="supportURL" label="支持链接" action="保存支持链接" saved="支持链接已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                <ResponseHeadersField settings={query.data} refresh={query.refetch} disabled={!!query.error} />
              </div>
            </div>
            <div className="space-y-1 border-t pt-5">
              <h3 className="text-xs font-medium tracking-wide text-muted-foreground">压缩与客户端识别</h3>
              <div className="divide-y">
                <DeliveryFieldForm field="gzipCompression" label="压缩订阅响应" action="保存压缩设置" saved="压缩设置已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                <DeliveryFieldForm
                  field="detectClientFormat"
                  label="自动识别客户端格式"
                  description="为 Mihomo、sing-box 和 v2rayN 提供兼容的订阅格式"
                  action="保存格式识别设置"
                  saved="格式识别设置已保存"
                  settings={query.data}
                  refresh={query.refetch}
                  disabled={!!query.error}
                  onToggleDraftChange={(checked) =>
                    setDraftToggles((current) => ({ ...current, detectClientFormat: checked }))
                  }
                />
                <div className="divide-y bg-muted/30 px-4" hidden={!showClientPatterns}>
                  <p className="py-3 text-xs text-muted-foreground">使用正则表达式匹配客户端 User-Agent。</p>
                  <DeliveryFieldForm field="xrayClientPattern" label="Xray JSON 客户端匹配" description="留空关闭自动选择" action="保存客户端匹配" saved="客户端匹配已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                  <DeliveryFieldForm field="mihomoClientPattern" label="Mihomo 客户端匹配" description="留空仅使用内建识别" action="保存 Mihomo 匹配" saved="Mihomo 匹配已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                  <DeliveryFieldForm field="singBoxClientPattern" label="sing-box 客户端匹配" description="留空仅使用内建识别" action="保存 sing-box 匹配" saved="sing-box 匹配已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                  <DeliveryFieldForm field="rawLinksClientPattern" label="纯文本节点列表客户端匹配" description="留空关闭自动匹配" action="保存纯文本匹配" saved="纯文本匹配已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                  <DeliveryFieldForm field="base64ClientPattern" label="Base64 客户端匹配" description="留空关闭自动匹配" action="保存 Base64 匹配" saved="Base64 匹配已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                </div>
              </div>
            </div>
            <div className="space-y-1 border-t pt-5">
              <h3 className="text-xs font-medium tracking-wide text-muted-foreground">订阅说明页</h3>
              <div className="divide-y">
                <DeliveryFieldForm
                  field="builtInProfilePage"
                  label="使用内建订阅说明页"
                  action="保存说明页设置"
                  saved="说明页设置已保存"
                  settings={query.data}
                  refresh={query.refetch}
                  disabled={!!query.error}
                  onToggleDraftChange={(checked) =>
                    setDraftToggles((current) => ({ ...current, builtInProfilePage: checked }))
                  }
                />
                <div className="bg-muted/30 px-4" hidden={useBuiltInProfilePage}>
                  <DeliveryFieldForm field="profilePageURL" label="订阅说明页链接" action="保存说明页链接" saved="说明页链接已保存" settings={query.data} refresh={query.refetch} disabled={!!query.error} />
                </div>
              </div>
            </div>
          </div>
        )}
      </QueryState>
    </SettingsGroup>
  );
}

/** Console setting row: label and consequence on the left, the control and its
 * own save on the right. The save appears only when the value has changed. */
function SettingField({ id, label, description, control, action, children, onSubmit }: {
  id: string;
  label: string;
  description?: ReactNode;
  control: ReactNode;
  action?: ReactNode;
  children?: ReactNode;
  onSubmit: () => void;
}) {
  return (
    <form
      className="delivery-setting grid min-w-0 gap-x-8 gap-y-2 py-4 sm:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]"
      onSubmit={(event) => { event.preventDefault(); onSubmit(); }}
    >
      <div className="min-w-0 space-y-1 sm:pt-2">
        <label htmlFor={id} className="text-sm font-medium">{label}</label>
        {description && <p className="text-xs leading-relaxed text-muted-foreground">{description}</p>}
      </div>
      <div className="min-w-0 space-y-2">
        <div className="flex min-w-0 flex-wrap items-start gap-2">
          <div className="min-w-0 flex-1">{control}</div>
          {action}
        </div>
        {children}
      </div>
    </form>
  );
}

function formatResponseHeaders(headers?: Record<string, string>) {
  return Object.entries(headers ?? {}).sort(([a], [b]) => a.localeCompare(b)).map(([name, value]) => `${name}: ${value}`).join("\n");
}

function parseResponseHeaders(value: string): Record<string, string> | null {
  const headers: Record<string, string> = {};
  const names = new Set<string>();
  for (const line of value.split("\n")) {
    if (!line.trim()) continue;
    const separator = line.indexOf(":");
    if (separator <= 0) return null;
    const name = line.slice(0, separator).trim();
    const headerValue = line.slice(separator + 1).trim();
    if (!/^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(name) || /[\r\n\u0000-\u001f\u007f]/.test(headerValue) || names.has(name.toLowerCase())) return null;
    names.add(name.toLowerCase());
    headers[name] = headerValue;
  }
  return headers;
}

function ResponseHeadersField({ settings, refresh, disabled }: {
  settings: DeliverySettings;
  refresh: () => Promise<unknown>;
  disabled: boolean;
}) {
  const client = useQueryClient();
  const [draft, setDraft] = useState<{ value: string; revision: number } | null>(null);
  const baseline = formatResponseHeaders(settings.responseHeaders);
  const value = draft?.value ?? baseline;
  const parsed = parseResponseHeaders(value);
  const dirty = draft !== null && value !== baseline;
  const save = useMutation({
    mutationFn: (input: { headers: Record<string, string>; revision: number }) =>
      put<DeliverySettings>(path, { responseHeaders: input.headers, revision: input.revision }),
    onSuccess: async (next) => {
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData<DeliverySettings>(key, (current) => current && current.revision > next.revision ? current : next);
      setDraft(null);
    },
    onError: async (error) => {
      if (error instanceof APIError && error.status === 409) {
        await refresh();
        setDraft((current) => current && { ...current, revision: client.getQueryData<DeliverySettings>(key)?.revision ?? current.revision });
      }
    },
  });
  useUnsavedChanges(dirty || save.isPending);
  const change = (next: string) => {
    setDraft({ value: next, revision: draft?.revision ?? settings.revision });
    save.reset();
  };
  const id = useId();
  return (
    <SettingField
      id={id}
      label="自定义响应头"
      description="每行填写一个“名称: 值”。平台生成的订阅信息与缓存响应头由系统管理。"
      control={<Textarea id={id} value={value} rows={3} className="font-mono text-xs" disabled={save.isPending || disabled} placeholder="X-Subscription-Source: RouteWeaver" aria-invalid={dirty && !parsed || undefined} onChange={(event) => change(event.target.value)} />}
      action={(dirty || save.isPending) && <ActionButton type="submit" pending={save.isPending} disabled={!parsed || !dirty || disabled}>保存响应头</ActionButton>}
      onSubmit={() => { if (draft && parsed && dirty && !save.isPending && !disabled) save.mutate({ headers: parsed, revision: draft.revision }); }}
    >
      {!parsed && <p className="text-sm text-destructive">请检查响应头格式、重复名称及换行</p>}
      <ErrorNotice error={save.error instanceof APIError && save.error.status === 409 ? new Error("订阅设置已被修改，请核对后再保存") : save.error instanceof APIError && save.error.status === 400 ? new Error("响应头名称或内容无效，或与系统管理的响应头冲突") : save.error} />
      {save.isSuccess && <p role="status" className="text-sm text-muted-foreground">响应头已保存</p>}
    </SettingField>
  );
}

function DeliveryFieldForm({ field, label, description, action, saved, settings, refresh, disabled, onToggleDraftChange }: {
  field: DeliveryField;
  label: string;
  description?: string;
  action: string;
  saved: string;
  settings: DeliverySettings;
  refresh: () => Promise<unknown>;
  disabled: boolean;
  onToggleDraftChange?: (value: boolean | undefined) => void;
}) {
  const client = useQueryClient();
  const id = useId();
  const [draft, setDraft] = useState<{ value: string; revision: number } | null>(null);
  const toggle = field === "builtInProfilePage" || field === "detectClientFormat" || field === "gzipCompression";
  const announcement = field === "announcement";
  const title = field === "profileTitle";
  const pattern = field.endsWith("ClientPattern");
  const baseline = String(settings[field] ?? (toggle ? false : ""));
  const value = draft?.value ?? baseline;
  const interval = field === "refreshHours";
  const hours = Number(value);
  const valid = !interval || /^\d+$/.test(value) && hours >= 1 && hours <= 2147483647;
  const submitted = interval ? hours : toggle ? value === "true" : value.trim();
  const dirty = draft !== null && (!valid || String(submitted) !== baseline);
  const save = useMutation({
    mutationFn: (input: { value: string | number | boolean; revision: number }) =>
      put<DeliverySettings>(path, { [field]: input.value, revision: input.revision }),
    onSuccess: async (next) => {
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData<DeliverySettings>(key, (current) => current && current.revision > next.revision ? current : next);
      setDraft(null);
      onToggleDraftChange?.(undefined);
    },
    onError: async (error) => {
      if (error instanceof APIError && error.status === 409) {
        await refresh();
        setDraft((current) => current && { ...current, revision: client.getQueryData<DeliverySettings>(key)?.revision ?? current.revision });
      }
    },
  });
  useUnsavedChanges(dirty || save.isPending);
  const error = save.error instanceof APIError && save.error.status === 409
    ? new Error("订阅设置已被修改，请核对后再保存")
      : save.error instanceof APIError && save.error.status === 400 && !interval && !toggle
      ? new Error(pattern ? "请输入有效的正则表达式，或留空" : title || announcement ? "内容过长或含有无效字符，请修改后再保存" : "请输入完整的 HTTP 或 HTTPS 链接，或留空")
      : save.error;
  const change = (next: string) => {
    setDraft({ value: next, revision: draft?.revision ?? settings.revision });
    if (toggle) onToggleDraftChange?.(next === "true");
    save.reset();
  };
  const control = toggle
    ? <div className="flex min-h-9 items-center sm:justify-end"><Switch id={id} checked={value === "true"} disabled={save.isPending} onCheckedChange={(checked) => change(String(checked))} /></div>
    : announcement
      ? <Textarea id={id} value={value} rows={3} disabled={save.isPending} aria-invalid={dirty && !valid || undefined} onChange={(event) => change(event.target.value)} />
      : <Input id={id} value={value} inputMode={interval ? "numeric" : title || pattern ? undefined : "url"} disabled={save.isPending}
          className={interval ? "w-32 tabular-nums" : pattern ? "font-mono" : undefined}
          placeholder={title ? "使用订阅名称" : undefined} aria-invalid={dirty && !valid || undefined}
          onChange={(event) => change(event.target.value)} />;
  return (
    <SettingField
      id={id}
      label={label}
      description={description}
      control={control}
      action={(dirty || save.isPending) && <ActionButton type="submit" pending={save.isPending} disabled={!valid || !dirty || disabled}>{action}</ActionButton>}
      onSubmit={() => { if (draft && valid && dirty && !save.isPending && !disabled) save.mutate({ value: submitted, revision: draft.revision }); }}
    >
      <ErrorNotice error={error} />
      {dirty && !valid && <p className="text-sm text-destructive">请输入有效的正整数</p>}
      {save.isSuccess && <p role="status" className="text-sm text-muted-foreground">{saved}</p>}
    </SettingField>
  );
}
