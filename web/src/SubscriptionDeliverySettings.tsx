import { useId, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Textarea } from "@/components/ui/textarea";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { defaultFallbackClientOptions } from "./client-targets";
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
  defaultClientFormat?: string;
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

type DeliveryDraft = {
  refreshHours: string;
  supportURL: string;
  profilePageURL: string;
  builtInProfilePage: boolean;
  detectClientFormat: boolean;
  defaultClientFormat: string;
  xrayClientPattern: string;
  mihomoClientPattern: string;
  singBoxClientPattern: string;
  rawLinksClientPattern: string;
  base64ClientPattern: string;
  profileTitle: string;
  announcement: string;
  responseHeadersText: string;
  gzipCompression: boolean;
  revision: number;
};

const path = "/admin/subscription-delivery";
const key = ["subscription-delivery"];

function formatResponseHeaders(headers?: Record<string, string>) {
  return Object.entries(headers ?? {})
    .sort(([a], [b]) => a.localeCompare(b))
    .map(([name, value]) => `${name}: ${value}`)
    .join("\n");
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
    if (
      !/^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/.test(name) ||
      /[\r\n\u0000-\u001f\u007f]/.test(headerValue) ||
      names.has(name.toLowerCase())
    )
      return null;
    names.add(name.toLowerCase());
    headers[name] = headerValue;
  }
  return headers;
}

function draftFromSettings(settings: DeliverySettings): DeliveryDraft {
  return {
    refreshHours: String(settings.refreshHours ?? 24),
    supportURL: settings.supportURL ?? "",
    profilePageURL: settings.profilePageURL ?? "",
    builtInProfilePage: Boolean(settings.builtInProfilePage),
    detectClientFormat: Boolean(settings.detectClientFormat),
    defaultClientFormat: settings.defaultClientFormat || "mihomo",
    xrayClientPattern: settings.xrayClientPattern ?? "",
    mihomoClientPattern: settings.mihomoClientPattern ?? "",
    singBoxClientPattern: settings.singBoxClientPattern ?? "",
    rawLinksClientPattern: settings.rawLinksClientPattern ?? "",
    base64ClientPattern: settings.base64ClientPattern ?? "",
    profileTitle: settings.profileTitle ?? "",
    announcement: settings.announcement ?? "",
    responseHeadersText: formatResponseHeaders(settings.responseHeaders),
    gzipCompression: Boolean(settings.gzipCompression),
    revision: settings.revision,
  };
}

export function SubscriptionDeliverySettings() {
  const query = useQuery({
    queryKey: key,
    queryFn: () => request<DeliverySettings>(path),
    refetchOnWindowFocus: false,
  });

  return (
    <SettingsGroup title="订阅分发">
      <QueryState
        loading={query.isPending}
        paused={query.isPaused}
        loadingLayout="field"
        error={query.data ? null : query.error}
        retry={() => query.refetch()}
      >
        {query.data && (
          <UnifiedDeliveryForm
            settings={query.data}
            readError={query.error}
            refresh={() => query.refetch()}
          />
        )}
      </QueryState>
    </SettingsGroup>
  );
}

function SettingRowField({
  id,
  label,
  description,
  control,
  children,
}: {
  id: string;
  label: string;
  description?: ReactNode;
  control: ReactNode;
  children?: ReactNode;
}) {
  return (
    <div className="delivery-setting grid min-w-0 gap-x-8 gap-y-2 py-4 sm:grid-cols-[minmax(0,15rem)_minmax(0,1fr)]">
      <div className="min-w-0 space-y-1 sm:pt-2">
        <label htmlFor={id} className="text-sm font-medium">
          {label}
        </label>
        {description && (
          <p className="text-xs leading-relaxed text-muted-foreground">
            {description}
          </p>
        )}
      </div>
      <div className="min-w-0 space-y-2">
        <div className="min-w-0">{control}</div>
        {children}
      </div>
    </div>
  );
}

function UnifiedDeliveryForm({
  settings,
  readError,
  refresh,
}: {
  settings: DeliverySettings;
  readError: Error | null;
  refresh: () => Promise<unknown>;
}) {
  const client = useQueryClient();
  const baseId = useId();
  const [draft, setDraft] = useState<DeliveryDraft | null>(null);
  const [savedFeedback, setSavedFeedback] = useState(false);

  const baseline = draftFromSettings(settings);
  const current = draft ?? baseline;

  const hoursNumber = Number(current.refreshHours);
  const refreshHoursValid =
    /^\d+$/.test(current.refreshHours) &&
    hoursNumber >= 1 &&
    hoursNumber <= 2147483647;
  const parsedHeaders = parseResponseHeaders(current.responseHeadersText);

  const buildChangedPayload = (): Record<string, unknown> => {
    const payload: Record<string, unknown> = {};
    if (refreshHoursValid && hoursNumber !== settings.refreshHours) {
      payload.refreshHours = hoursNumber;
    }
    const textFields = [
      "profileTitle",
      "announcement",
      "supportURL",
      "profilePageURL",
      "xrayClientPattern",
      "mihomoClientPattern",
      "singBoxClientPattern",
      "rawLinksClientPattern",
      "base64ClientPattern",
    ] as const;
    for (const field of textFields) {
      const trimmed = current[field].trim();
      const baseVal = (settings[field] ?? "").trim();
      if (trimmed !== baseVal) {
        payload[field] = trimmed;
      }
    }
    const baseDefaultFormat = (settings.defaultClientFormat || "mihomo").trim();
    const nextDefaultFormat = (current.defaultClientFormat || "mihomo").trim();
    if (nextDefaultFormat !== baseDefaultFormat) {
      payload.defaultClientFormat = nextDefaultFormat;
    }
    const boolFields = [
      "gzipCompression",
      "detectClientFormat",
      "builtInProfilePage",
    ] as const;
    for (const field of boolFields) {
      if (current[field] !== Boolean(settings[field])) {
        payload[field] = current[field];
      }
    }
    if (
      parsedHeaders !== null &&
      current.responseHeadersText !== baseline.responseHeadersText
    ) {
      payload.responseHeaders = parsedHeaders;
    }
    return payload;
  };

  const changedFields = buildChangedPayload();
  const hasInvalidChange =
    draft !== null && (!refreshHoursValid || parsedHeaders === null);
  const dirty =
    draft !== null &&
    (Object.keys(changedFields).length > 0 || hasInvalidChange);
  const canSubmit =
    dirty && !hasInvalidChange && Object.keys(changedFields).length > 0 && !readError;

  const save = useMutation({
    mutationFn: (payload: Record<string, unknown>) =>
      put<DeliverySettings>(path, payload),
    onSuccess: async (next) => {
      await client.cancelQueries({ queryKey: key, exact: true });
      client.setQueryData<DeliverySettings>(key, (existing) =>
        existing && existing.revision > next.revision ? existing : next,
      );
      setDraft(null);
      setSavedFeedback(true);
      toast.success("订阅分发设置已保存");
    },
    onError: async (error) => {
      if (error instanceof APIError && error.status === 409) {
        await refresh();
        setDraft((existing) =>
          existing
            ? {
                ...existing,
                revision:
                  client.getQueryData<DeliverySettings>(key)?.revision ??
                  existing.revision,
              }
            : null,
        );
      }
    },
  });

  useUnsavedChanges(dirty || save.isPending);

  const patchDraft = (patch: Partial<DeliveryDraft>) => {
    setSavedFeedback(false);
    save.reset();
    setDraft((existing) => ({
      ...(existing ?? baseline),
      ...patch,
    }));
  };

  const saveError =
    save.error instanceof APIError && save.error.status === 409
      ? new Error("订阅设置已被修改，请检查后再保存")
      : save.error instanceof APIError && save.error.status === 400
        ? new Error(
            "部分分发设置格式无效（请检查链接、正则表达式、内容长度或响应头冲突）",
          )
        : save.error;

  const disabled = save.isPending || Boolean(readError);

  return (
    <form
      className="space-y-6 px-5 pb-5 sm:px-6"
      onSubmit={(event) => {
        event.preventDefault();
        if (!canSubmit || save.isPending) return;
        save.mutate({
          ...changedFields,
          revision: current.revision,
        });
      }}
    >
      <ErrorNotice error={readError} />
      <ErrorNotice error={saveError} />

      <div className="space-y-1">
        <h3 className="text-xs font-medium tracking-wide text-muted-foreground">
          展示与刷新
        </h3>
        <div className="divide-y">
          <SettingRowField
            id={`${baseId}-refreshHours`}
            label="建议刷新间隔（小时）"
            control={
              <Input
                id={`${baseId}-refreshHours`}
                value={current.refreshHours}
                inputMode="numeric"
                className="w-32 tabular-nums"
                disabled={disabled}
                aria-invalid={!refreshHoursValid || undefined}
                onChange={(event) =>
                  patchDraft({ refreshHours: event.target.value })
                }
              />
            }
          >
            {!refreshHoursValid && (
              <p className="text-sm text-destructive">请输入有效的正整数</p>
            )}
          </SettingRowField>
          <SettingRowField
            id={`${baseId}-profileTitle`}
            label="订阅显示标题"
            control={
              <Input
                id={`${baseId}-profileTitle`}
                value={current.profileTitle}
                placeholder="使用订阅名称"
                disabled={disabled}
                onChange={(event) =>
                  patchDraft({ profileTitle: event.target.value })
                }
              />
            }
          />
          <SettingRowField
            id={`${baseId}-announcement`}
            label="订阅公告"
            control={
              <Textarea
                id={`${baseId}-announcement`}
                value={current.announcement}
                rows={3}
                disabled={disabled}
                onChange={(event) =>
                  patchDraft({ announcement: event.target.value })
                }
              />
            }
          />
          <SettingRowField
            id={`${baseId}-supportURL`}
            label="支持链接"
            control={
              <Input
                id={`${baseId}-supportURL`}
                value={current.supportURL}
                inputMode="url"
                placeholder="https://example.com/support"
                disabled={disabled}
                onChange={(event) =>
                  patchDraft({ supportURL: event.target.value })
                }
              />
            }
          />
        </div>
      </div>

      <div className="space-y-1 border-t pt-5">
        <h3 className="text-xs font-medium tracking-wide text-muted-foreground">
          压缩与客户端识别
        </h3>
        <div className="divide-y">
          <SettingRowField
            id={`${baseId}-gzipCompression`}
            label="压缩订阅响应"
            control={
              <div className="flex min-h-9 items-center sm:justify-end">
                <Switch
                  id={`${baseId}-gzipCompression`}
                  checked={current.gzipCompression}
                  disabled={disabled}
                  onCheckedChange={(checked) =>
                    patchDraft({ gzipCompression: checked })
                  }
                />
              </div>
            }
          />
          <SettingRowField
            id={`${baseId}-detectClientFormat`}
            label="自动识别客户端格式"
            description="按请求 User-Agent 自动分发 Mihomo、Stash、sing-box、Hiddify、Surge、Shadowrocket、Loon、Quantumult X 或通用节点订阅"
            control={
              <div className="flex min-h-9 items-center sm:justify-end">
                <Switch
                  id={`${baseId}-detectClientFormat`}
                  checked={current.detectClientFormat}
                  disabled={disabled}
                  onCheckedChange={(checked) =>
                    patchDraft({ detectClientFormat: checked })
                  }
                />
              </div>
            }
          />
          <SettingRowField
            id={`${baseId}-defaultClientFormat`}
            label="默认兜底格式"
            description="当请求未匹配到已知客户端标识（例如浏览器或命令行拉取）时返回的默认配置格式"
            control={
              <div className="sm:ml-auto sm:max-w-xs">
                <ChoiceSelect
                  id={`${baseId}-defaultClientFormat`}
                  aria-label="默认兜底格式"
                  searchable={false}
                  disabled={disabled}
                  value={current.defaultClientFormat}
                  options={defaultFallbackClientOptions}
                  onValueChange={(value) => {
                    if (!value) return;
                    patchDraft({ defaultClientFormat: value });
                  }}
                />
              </div>
            }
          />
        </div>
      </div>

      <div className="space-y-1 border-t pt-5">
        <h3 className="text-xs font-medium tracking-wide text-muted-foreground">
          订阅说明页
        </h3>
        <div className="divide-y">
          <SettingRowField
            id={`${baseId}-builtInProfilePage`}
            label="使用内建订阅说明页"
            control={
              <div className="flex min-h-9 items-center sm:justify-end">
                <Switch
                  id={`${baseId}-builtInProfilePage`}
                  checked={current.builtInProfilePage}
                  disabled={disabled}
                  onCheckedChange={(checked) =>
                    patchDraft({ builtInProfilePage: checked })
                  }
                />
              </div>
            }
          />
          {!current.builtInProfilePage && (
            <div className="bg-muted/30 px-4">
              <SettingRowField
                id={`${baseId}-profilePageURL`}
                label="订阅说明页链接"
                control={
                  <Input
                    id={`${baseId}-profilePageURL`}
                    value={current.profilePageURL}
                    inputMode="url"
                    placeholder="https://example.com/docs"
                    disabled={disabled}
                    onChange={(event) =>
                      patchDraft({ profilePageURL: event.target.value })
                    }
                  />
                }
              />
            </div>
          )}
        </div>
      </div>

      <div className="border-t pt-2">
        <Accordion type="multiple" defaultValue={[]}>
          <AccordionItem value="advanced" className="border-b-0">
            <AccordionTrigger className="text-sm font-medium">
              高级：客户端匹配与响应头
            </AccordionTrigger>
            <AccordionContent className="space-y-4 pt-2">
              <div className="divide-y rounded-lg border bg-muted/20 px-4">
                <p className="py-3 text-xs text-muted-foreground">
                  {current.detectClientFormat
                    ? "使用正则表达式匹配客户端 User-Agent，覆盖或补充内建识别规则。"
                    : "当前未开启“自动识别客户端格式”，以下客户端匹配规则将在开启后生效。"}
                </p>
                <SettingRowField
                  id={`${baseId}-xrayClientPattern`}
                  label="Xray JSON 客户端匹配"
                  description="留空关闭自动选择"
                  control={
                    <Input
                      id={`${baseId}-xrayClientPattern`}
                      value={current.xrayClientPattern}
                      className="font-mono"
                      disabled={disabled}
                      onChange={(event) =>
                        patchDraft({ xrayClientPattern: event.target.value })
                      }
                    />
                  }
                />
                <SettingRowField
                  id={`${baseId}-mihomoClientPattern`}
                  label="Mihomo 客户端匹配"
                  description="留空仅使用内建识别"
                  control={
                    <Input
                      id={`${baseId}-mihomoClientPattern`}
                      value={current.mihomoClientPattern}
                      className="font-mono"
                      disabled={disabled}
                      onChange={(event) =>
                        patchDraft({ mihomoClientPattern: event.target.value })
                      }
                    />
                  }
                />
                <SettingRowField
                  id={`${baseId}-singBoxClientPattern`}
                  label="sing-box 客户端匹配"
                  description="留空仅使用内建识别"
                  control={
                    <Input
                      id={`${baseId}-singBoxClientPattern`}
                      value={current.singBoxClientPattern}
                      className="font-mono"
                      disabled={disabled}
                      onChange={(event) =>
                        patchDraft({ singBoxClientPattern: event.target.value })
                      }
                    />
                  }
                />
                <SettingRowField
                  id={`${baseId}-rawLinksClientPattern`}
                  label="纯文本节点列表客户端匹配"
                  description="留空关闭自动匹配"
                  control={
                    <Input
                      id={`${baseId}-rawLinksClientPattern`}
                      value={current.rawLinksClientPattern}
                      className="font-mono"
                      disabled={disabled}
                      onChange={(event) =>
                        patchDraft({
                          rawLinksClientPattern: event.target.value,
                        })
                      }
                    />
                  }
                />
                <SettingRowField
                  id={`${baseId}-base64ClientPattern`}
                  label="Base64 客户端匹配"
                  description="留空关闭自动匹配"
                  control={
                    <Input
                      id={`${baseId}-base64ClientPattern`}
                      value={current.base64ClientPattern}
                      className="font-mono"
                      disabled={disabled}
                      onChange={(event) =>
                        patchDraft({ base64ClientPattern: event.target.value })
                      }
                    />
                  }
                />
                <SettingRowField
                  id={`${baseId}-responseHeaders`}
                  label="自定义响应头"
                  description="每行填写一个“名称: 值”。平台生成的订阅信息与缓存响应头由系统管理。"
                  control={
                    <Textarea
                      id={`${baseId}-responseHeaders`}
                      value={current.responseHeadersText}
                      rows={3}
                      className="font-mono text-xs"
                      disabled={disabled}
                      placeholder="X-Subscription-Source: RouteWeaver"
                      aria-invalid={
                        (dirty && parsedHeaders === null) || undefined
                      }
                      onChange={(event) =>
                        patchDraft({ responseHeadersText: event.target.value })
                      }
                    />
                  }
                >
                  {parsedHeaders === null && (
                    <p className="text-sm text-destructive">
                      请检查响应头格式、重复名称及换行
                    </p>
                  )}
                </SettingRowField>
              </div>
            </AccordionContent>
          </AccordionItem>
        </Accordion>
      </div>

      <div className="flex flex-wrap items-center justify-between gap-3 border-t pt-4">
        <div className="text-sm text-muted-foreground">
          {savedFeedback ? (
            <span role="status">分发设置已保存</span>
          ) : dirty ? (
            <span>有未保存的修改</span>
          ) : (
            <span>所有更改已同步</span>
          )}
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <ActionButton
            type="button"
            variant="outline"
            disabled={!dirty || save.isPending}
            onClick={() => {
              setDraft(null);
              save.reset();
              setSavedFeedback(false);
            }}
          >
            还原修改
          </ActionButton>
          <ActionButton
            type="submit"
            variant="default"
            pending={save.isPending}
            disabled={!canSubmit}
          >
            保存分发设置
          </ActionButton>
        </div>
      </div>
    </form>
  );
}
