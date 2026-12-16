import { SettingsGroup } from "@/ui-patterns/settings-group";
import { ResourceToolbar, SearchField, QuickFilters } from "@/ui-patterns/resource-toolbar";
import { ItemCount } from "@/ui-patterns/item-count";
import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import { PasswordInput } from "@/ui-patterns/password-input";
import { NumericInput } from "@/ui-patterns/numeric-input";
import {
  Accordion,
  AccordionItem,
  AccordionTrigger,
  AccordionContent,
} from "@/components/ui/accordion";
import { Tabs, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import { TaskSheet, TaskDialog } from "@/ui-patterns/task-overlays";
import { Checkbox } from "@/components/ui/checkbox";
import { useConfirm, type ConfirmationHandle } from "@/ui-patterns/confirmations";
import { Switch } from "@/components/ui/switch";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { toast } from "sonner";
import { useForm, useWatch, AppField, AppForm } from "@/ui-patterns/form";
import { ActionButton } from "@/ui-patterns/actions";
import { Notice } from "@/ui-patterns/notice";
import {
  Bell as BellOutlined,
  Check,
  CheckCheck,
  Megaphone,
  Pencil,
  Plus as PlusOutlined,
  RotateCw as ReloadOutlined,
  Send,
} from "lucide-react";
import { useUnsavedChanges } from "./navigation";
import { DataTable, TableRowActions } from "./DataTable";
import { useId, useLayoutEffect, useRef, useState, type ComponentProps } from "react";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { wrapPublicationModalTab as wrapAnnouncementModalTab } from "./publication-modal-focus";
import { revealFocusedPolicyModalControl as revealFocusedModalAction } from "./drawer-control-visibility";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { APIError, deleteRecord, list, loadState, post, request, saveRecord } from "./api";
import {
  EmptyState,
  ErrorNotice,
  PageHeader,
  QueryState,
  Section,
  StatusBadge,
} from "./components";
import { dateLabel, newID } from "./model";
import type { AdminAccount } from "./types";

interface InboxItem {
  eventId: string;
  title: string;
  body: string;
  createdAt: string;
  expiresAt?: string;
  readAt?: string;
  kind: string;
}
interface Announcement {
  id: string;
  title: string;
  body: string;
  audience: "all" | "users" | "admins";
  userIds: string[];
  startsAt: string;
  expiresAt: string;
  enabled: boolean;
}
interface Settings {
  dailyReportUtcHour?: number;
  revision: number;
  inApp: boolean;
  quotaPercent: number[];
  expiryHours: number[];
  providerRemainingPercent: number[];
  repeatHours: number;
  email: {
    enabled: boolean;
    automatic: boolean;
    host: string;
    port: number;
    tlsMode: string;
    username: string;
    from: string;
    to: string[];
  };
  webhook: {
    enabled: boolean;
    automatic: boolean;
    url: string;
  };
  discord?: { enabled: boolean; automatic: boolean };
  discordWebhookSet?: boolean;
  telegram?: { enabled: boolean; automatic: boolean; chatId: string };
  telegramBotTokenSet?: boolean;
  smtpPasswordSet: boolean;
  webhookSecretSet: boolean;
}
const dailyReportOptions = [
  { value: "off", label: "关闭" },
  ...Array.from({ length: 24 }, (_, hour) => ({
    value: String(hour),
    label: `${String(hour).padStart(2, "0")}:00 UTC`,
  })),
];
interface Delivery {
  eventId: string;
  kind: string;
  title: string;
  channel: string;
  status: string;
  attempts: number;
  nextAttemptAt?: string;
  channelCooldownUntil?: string;
  lastError?: string;
  createdAt: string;
}

const inboxKindLabels: Record<string, string> = {
  announcement: "公告",
  quota: "流量提醒",
  expiry: "到期提醒",
  "provider-quota": "供应商配额",
  "provider-expiry": "供应商到期",
  "daily-report": "每日汇总",
  test: "测试",
};

function inboxKindLabel(kind: string): string {
  return inboxKindLabels[kind] ?? (kind || "通知");
}

const localDate = (iso: string) => {
  const d = new Date(iso);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000)
    .toISOString()
    .slice(0, 16);
};

const localDateTimeFormatter = new Intl.DateTimeFormat("zh-CN", {
  year: "numeric",
  month: "2-digit",
  day: "2-digit",
  hour: "2-digit",
  minute: "2-digit",
  hour12: false,
});

const localDateLabel = (value?: string) => {
  if (!value) return "未设置";
  const time = Date.parse(value);
  if (!Number.isFinite(time)) return "未设置";
  return localDateTimeFormatter.format(new Date(time));
};

export function InboxPage() {
  const query = useQuery({
    queryKey: ["inbox"],
    queryFn: () => list<InboxItem>("/me/notifications"),
    refetchInterval: 60000,
  });
  const [search, setSearch] = useState("");
  const [unreadOnly, setUnreadOnly] = useState(false);
  const [kindFilter, setKindFilter] = useState("all");
  const searchInput = useRef<HTMLInputElement>(null);
  const searchTerm = search.trim().toLocaleLowerCase();
  const items = query.data ?? [];
  const unreadItems = items.filter((item) => !item.readAt);
  const unreadCount = unreadItems.length;
  const availableKinds = Array.from(new Set(items.map((item) => item.kind).filter(Boolean)));
  const visibleMessages = items.filter(
    (item) =>
      (!unreadOnly || !item.readAt) &&
      (kindFilter === "all" || item.kind === kindFilter) &&
      (!searchTerm ||
        [item.title, item.body, inboxKindLabel(item.kind)].some((value) =>
          value.toLocaleLowerCase().includes(searchTerm),
        )),
  );
  const hasFilters = Boolean(searchTerm || unreadOnly || kindFilter !== "all");
  const resetFilters = () => {
    setSearch("");
    setUnreadOnly(false);
    setKindFilter("all");
    searchInput.current?.focus();
  };
  const [selected, setSelected] = useState<InboxItem | null>(null);
  const currentSelected = selected
    ? query.data?.find((item) => item.eventId === selected.eventId)
    : undefined;
  // Keep only presentation alive while the dismissed sheet animates out.
  const presentation = useRef<InboxItem | null>(null);
  const selectedSnapshot = selected
    ? currentSelected || (presentation.current?.eventId === selected.eventId ? presentation.current : selected)
    : null;
  useLayoutEffect(() => {
    if (selectedSnapshot) presentation.current = selectedSnapshot;
  }, [selectedSnapshot]);
  const displayed = selectedSnapshot || presentation.current;
  const client = useQueryClient();
  const acknowledgements = useRef(new Set<string>());
  // Mutation observers follow only the latest call; outcomes belong to each event.
  const [readErrors, setReadErrors] = useState<Map<string, Error>>(new Map());
  const [pendingReads, setPendingReads] = useState<Set<string>>(new Set());
  const read = useMutation({
    mutationFn: (id: string) => post(`/me/notifications/${encodeURIComponent(id)}/read`),
    onSuccess: () => client.invalidateQueries({ queryKey: ["inbox"] }),
    onError: (error, id) => {
      setReadErrors((previous) => new Map(previous).set(id, error));
    },
    onSettled: (_data, _error, id) => {
      acknowledgements.current.delete(id);
      setPendingReads((previous) => {
        const next = new Set(previous);
        next.delete(id);
        return next;
      });
    },
  });
  const markAllRead = useMutation({
    mutationFn: async (ids: string[]) => {
      const results = await Promise.allSettled(
        ids.map((id) => post(`/me/notifications/${encodeURIComponent(id)}/read`)),
      );
      const failed = results.filter((r) => r.status === "rejected").length;
      return { total: ids.length, failed };
    },
    onSuccess: ({ total, failed }) => {
      void client.invalidateQueries({ queryKey: ["inbox"] });
      if (failed === 0) toast.success(`已将 ${total} 条未读消息全部标为已读`);
      else toast.warning(`已处理 ${total - failed}/${total} 条消息，有 ${failed} 条标记失败，请重试`);
    },
    onError: () => {
      toast.error("批量标为已读失败，请稍后重试");
    },
  });
  const canAcknowledge = (id: string) =>
    query.isSuccess && !query.isFetching && !query.isPaused &&
    !!query.data?.some((item) => item.eventId === id && !item.readAt);
  const acknowledge = (id: string) => {
    if (!canAcknowledge(id) || acknowledgements.current.has(id)) return;
    acknowledgements.current.add(id);
    setPendingReads((previous) => new Set(previous).add(id));
    setReadErrors((previous) => {
      const next = new Map(previous);
      next.delete(id);
      return next;
    });
    read.mutate(id);
  };
  const selectedError = selected && !displayed?.readAt
    ? readErrors.get(selected.eventId)
    : undefined;
  return (
    <>
      <PageHeader
        title="消息"
        action={
          <div className="flex flex-wrap items-center gap-2">
            {unreadCount > 0 && (
              <ActionButton
                leadingIcon={<CheckCheck aria-hidden="true" />}
                onClick={() =>
                  markAllRead.mutate(unreadItems.map((item) => item.eventId))
                }
                pending={markAllRead.isPending}
                disabled={query.isFetching || query.isPaused}
                variant="outline"
              >
                全部标为已读
              </ActionButton>
            )}
            <ActionButton
              leadingIcon={<ReloadOutlined aria-hidden="true" />}
              onClick={() => query.refetch()}
              pending={query.isFetching}
              variant="outline"
            >
              刷新
            </ActionButton>
          </div>
        }
      />
      {query.data && (query.isFetching || query.isPaused) && (
        <Notice tone="info" role="status">{query.isPaused ? "等待网络连接，消息列表尚未更新。" : "正在刷新消息，列表仍为上次读取结果。"}</Notice>
      )}
      {query.data !== undefined && query.error && !query.isFetching && !query.isPaused && (
        <Notice tone="error" title="消息刷新失败，仍显示上次读取的消息。请重试刷新。">
          {query.error.message}
        </Notice>
      )}
      <QueryState
        loading={query.isPending} paused={query.isPaused} loadingLayout="inbox"
        error={query.data === undefined ? query.error : null}
        retry={() => query.refetch()}
      >
        <Section variant="plain">
          {!!query.data?.length && <ResourceToolbar
            label="筛选消息"
            search={<SearchField ref={searchInput} type="search" aria-label="搜索消息" placeholder="搜索已加载消息的标题或内容" value={search} onValueChange={setSearch} />}
            filters={
              <div className="flex flex-wrap items-center gap-2">
                <QuickFilters
                  label="阅读状态"
                  value={unreadOnly ? "unread" : "all"}
                  onValueChange={(value) => setUnreadOnly(value === "unread")}
                  options={[
                    { value: "all", label: "全部" },
                    { value: "unread", label: "未读", count: unreadCount },
                  ]}
                />
                {availableKinds.length > 1 && (
                  <ChoiceSelect
                    aria-label="消息类型"
                    value={kindFilter}
                    onValueChange={(value) => setKindFilter(value ?? "all")}
                    className="w-36"
                    options={[
                      { value: "all", label: "全部类型" },
                      ...availableKinds.map((kind) => ({
                        value: kind,
                        label: inboxKindLabel(kind),
                      })),
                    ]}
                  />
                )}
              </div>
            }
            summary={<ItemCount scope="loaded" total={query.data.length} matched={hasFilters ? visibleMessages.length : undefined} unit="条" />}
          />}
          {!query.data?.length ? (
            <EmptyState
              icon={<BellOutlined aria-hidden="true" />}
              title="暂无消息"
              description="流量预警、到期提醒及系统公告将推送至此。"
            />
          ) : !visibleMessages.length ? (
            <EmptyState title={searchTerm || kindFilter !== "all" ? "没有匹配的消息" : "没有未读消息"}
              action={<ActionButton variant="outline" onClick={resetFilters}>{searchTerm || kindFilter !== "all" ? "清除筛选" : "查看全部消息"}</ActionButton>} />
          ) : (
            <div className="divide-y rounded-lg border">
              {visibleMessages.map((item) => (
                <button
                  key={item.eventId}
                  className="flex w-full flex-wrap items-start gap-3 p-4 text-left transition-colors hover:bg-muted/50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  onClick={() => {
                    setSelected(item);
                    if (!item.readAt) acknowledge(item.eventId);
                  }}
                >
                  <span
                    aria-hidden="true"
                    className={`mt-1.5 size-2 shrink-0 rounded-full ${item.readAt ? "bg-muted-foreground/30" : "bg-primary"}`}
                  />
                  <span className="min-w-0 flex-1 basis-48 space-y-1">
                    <span className="flex flex-wrap items-center gap-2">
                      <strong className="text-sm font-medium [overflow-wrap:anywhere]">{item.title}</strong>
                      <Badge variant="outline" className="text-[11px] font-normal">
                        {inboxKindLabel(item.kind)}
                      </Badge>
                    </span>
                    <span className="line-clamp-2 block text-sm leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">{item.body}</span>
                  </span>
                  <small className="flex shrink-0 flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground sm:flex-col sm:items-end">
                    <span>{item.readAt ? "已读" : "未读"}</span>
                    <time dateTime={item.createdAt}>
                      {localDateLabel(item.createdAt)}
                    </time>
                  </small>
                </button>
              ))}
            </div>
          )}
        </Section>
      </QueryState>
      <TaskSheet
        title={displayed?.title}
        returnFocusFallback={() => searchInput.current}
        open={!!selected}
        contentProps={{ inert: !selected }}
        bodyProps={{ className: "space-y-4" }}
        onClosed={() => { if (!selected) presentation.current = null; }}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) (() => setSelected(null))();
        }}
        size="lg"
      >
        {selected && (query.isFetching || query.isPaused || query.isError || !currentSelected) && (
          <Notice
            tone={query.isFetching || query.isPaused ? "info" : "warning"}
            role={query.isFetching || query.isPaused ? "status" : "alert"}
          >
            {query.isFetching ? "正在刷新消息，当前显示上次读取内容。"
              : query.isPaused ? "等待网络连接，当前显示上次读取内容。"
              : query.isError ? "消息刷新失败，当前显示上次读取内容。"
              : "此消息已不在当前列表中，以下为之前读取的内容。"}
          </Notice>
        )}
        {selected && query.isError && (
          <ActionButton
            variant="outline"
            pending={query.isFetching}
            keepFocusableWhilePending
            disabled={query.isPaused}
            onClick={() => query.refetch()}
          >
            重试刷新
          </ActionButton>
        )}
        <ErrorNotice error={selectedError} />
        {selected && !displayed?.readAt && selectedError && (
          <ActionButton
            leadingIcon={<Check aria-hidden="true" />}
            pending={pendingReads.has(selected.eventId)}
            keepFocusableWhilePending
            disabled={!canAcknowledge(selected.eventId) && !pendingReads.has(selected.eventId)}
            onClick={() => { if (selected && currentSelected?.eventId === selected.eventId) acknowledge(selected.eventId); }}
          >
            重试标记已读
          </ActionButton>
        )}
        <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
          {displayed?.kind && (
            <Badge variant="outline" className="text-xs font-normal">
              {inboxKindLabel(displayed.kind)}
            </Badge>
          )}
          <time dateTime={displayed?.createdAt}>
            {localDateLabel(displayed?.createdAt)}
          </time>
        </div>
        <div className="whitespace-pre-wrap break-words text-sm leading-relaxed">
          {displayed?.body}
        </div>
        {displayed?.expiresAt && (
          <p className="text-sm text-muted-foreground">
            有效至 {localDateLabel(displayed.expiresAt)}
          </p>
        )}
      </TaskSheet>
    </>
  );
}
export function NotificationsAdminPage() {
  const [activeSection, setSection] = useState("announcements");
  const [settingsVisited, setSettingsVisited] = useState(false);
  const sections = [
    { key: "announcements", label: "公告", children: <Announcements /> },
    {
      key: "settings",
      label: "提醒与渠道",
      children: <NotificationSettings />,
    },
    { key: "deliveries", label: "发送记录", children: <Outbox /> },
  ];
  return (
    <>
      <PageHeader
        title="公告与通知"
      />
      <Tabs
        className="gap-5"
        value={activeSection}
        onValueChange={(next) => {
          setSection(next);
          if (next === "settings") setSettingsVisited(true);
        }}
      >
        <div className="border-b">
          <ScrollableTabsList variant="line" className="gap-5 px-0">
            {sections.map((section) => (
              <TabsTrigger key={section.key} value={section.key}>
                {section.label}
              </TabsTrigger>
            ))}
          </ScrollableTabsList>
        </div>
        {sections.map((section) => (
          <TabsContent
            key={section.key}
            value={section.key}
            className="mt-0 min-w-0"
            forceMount={
              section.key === "settings" && settingsVisited ? true : undefined
            }
            hidden={section.key !== activeSection}
          >
            {section.children}
          </TabsContent>
        ))}
      </Tabs>
    </>
  );
}
// Match notifications.validText: Go counts UTF-8 bytes and rejects NUL and
// Unicode White_Space-only strings (not JavaScript trim's extra BOM character).
const announcementTextRule = (label: string, max: number) => ({
  validator: (_rule: unknown, value: string | undefined) => {
    if (!value || /^\p{White_Space}*$/u.test(value))
      return Promise.reject(new Error(`请填写${label}，不能只包含空白。`));
    if (value.includes("\0"))
      return Promise.reject(new Error(`${label}包含空字符，请删除后重试。`));
    if (new TextEncoder().encode(value).length > max)
      return Promise.reject(new Error(`${label}最多 ${max} 字节（UTF-8），请缩短${label}。`));
    return Promise.resolve();
  },
});
function Announcements() {
  const formId = useId();
  const query = useQuery({
    queryKey: ["announcements"],
    queryFn: () => list<Announcement>("/admin/announcements"),
  });
  const [search, setSearch] = useState("");
  const [audienceFilter, setAudienceFilter] = useState("any");
  const [page, setPage] = useState(1);
  const searchInput = useRef<HTMLInputElement>(null);
  const searchTerm = search.trim().toLocaleLowerCase();
  const visibleAnnouncements = (query.data || []).filter(item =>
    (audienceFilter === "any" || item.audience === audienceFilter) &&
    (!searchTerm || [item.title, item.body].some(value => value.toLocaleLowerCase().includes(searchTerm))),
  );
  useLayoutEffect(() => { setPage(current => Math.min(current, Math.max(1, Math.ceil(visibleAnnouncements.length / 10)))); }, [visibleAnnouncements.length]);
  const resetFilters = () => { setSearch(""); setAudienceFilter("any"); setPage(1); searchInput.current?.focus(); };
  const users = useQuery({
    queryKey: ["announcement-users"],
    queryFn: loadState,
  });
  const [editing, setEditing] = useState<Announcement | null>(null);
  const [isNew, setIsNew] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [editorKey, setEditorKey] = useState(0);
  const editorTask = useRef<object | null>(null);
  const submitting = useRef<object | null>(null);
  const submitButton = useRef<HTMLButtonElement>(null);
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
      editorTask.current = null;
    };
  }, []);
  const { confirm, confirming } = useDiscardConfirmation(String(editorKey));
  const [form] = useForm();
  const audience = useWatch("audience", form);
  const selectedUsers: string[] = useWatch("userIds", form) ?? [];
  const adminAccounts = useQuery({
    queryKey: ["announcement-user-accounts"],
    queryFn: () => list<AdminAccount>("/admin/accounts"),
    enabled: Boolean(editing) && audience === "users",
    retry: false,
  });
  const usernameById = new Map(
    (adminAccounts.data ?? []).map((account) => [account.id, account.username]),
  );
  const knownNames = useRef(new Map<string, string>());
  useLayoutEffect(() => {
    for (const user of users.data?.users ?? []) knownNames.current.set(user.id, user.name);
  }, [users.data]);
  const recipientsReady = users.isSuccess && !users.isFetching && !users.isPaused;
  const currentUsers = users.data?.users ?? [];
  const missingUsers = selectedUsers.filter((id) => !currentUsers.some((u) => u.id === id));
  const recipientOptions = [
    ...currentUsers.map((u) => ({ id: u.id, name: u.name, username: usernameById.get(u.id) })),
    ...missingUsers.map((id) => ({ id, name: knownNames.current.get(id) ?? "未知用户", username: usernameById.get(id) })),
  ].map((u) => {
    const secondary = u.username ? `@${u.username}` : `用户标识 ${u.id}`;
    return {
      value: u.id,
      label: (
        <span className="grid gap-0.5">
          <span>{u.name}</span>
          <span className="font-mono text-xs text-muted-foreground">{secondary}</span>
          {recipientsReady && missingUsers.includes(u.id) && <span>当前用户列表中不存在</span>}
        </span>
      ),
      "aria-label": u.username ? `${u.name}，@${u.username}` : `${u.name}，用户标识 ${u.id}`,
      searchText: `${u.name} ${u.username ?? ""} ${u.id}`,
      disabled: !recipientsReady || missingUsers.includes(u.id),
    };
  });
  const client = useQueryClient();
  const message = toast;
  const save = useMutation({
    mutationFn: ({
      value,
      isNew,
    }: {
      value: Announcement;
      isNew: boolean;
      task: object;
    }) => saveRecord("admin/announcements", value, isNew),
    onSettled: (_data, _error, { task }) => {
      if (submitting.current === task) submitting.current = null;
    },
    onSuccess: (_data, { task }) => {
      client.invalidateQueries({ queryKey: ["announcements"] });
      client.invalidateQueries({ queryKey: ["inbox"] });
      if (!active.current || editorTask.current !== task) return;
      editorTask.current = null;
      setEditing(null);
      setDirty(false);
      message.success("公告安排已保存");
    },
  });
  const confirmDelete = useConfirm();
  const [deleteError, setDeleteError] = useState<Error | null>(null);
  const removeAnnouncement = useMutation({
    mutationFn: (id: string) => deleteRecord("admin/announcements", id),
    onSuccess: () => {
      setDeleteError(null);
      client.invalidateQueries({ queryKey: ["announcements"] });
      client.invalidateQueries({ queryKey: ["inbox"] });
      message.success("公告已删除");
    },
    onError: (err) => setDeleteError(err instanceof Error ? err : new Error("删除公告失败")),
  });
  useUnsavedChanges(!!editing && (dirty || save.isPending));
  const close = () => {
    if (!editing || submitting.current || save.isPending || confirming) return;
    const discard = () => {
      editorTask.current = null;
      setEditing(null);
      setDirty(false);
    };
    if (!dirty) return discard();
    confirm(
      {
        title: "放弃未保存的公告修改？",
        description: "当前公告修改尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
        contentProps: {
          onKeyDown: wrapAnnouncementModalTab,
          onFocusCapture: revealFocusedModalAction,
        },
      },
      discard,
    );
  };
  const listReady = query.isSuccess && !query.isFetching && !query.isPaused;
  const edit = (item?: Announcement) => {
    if (submitting.current || save.isPending || confirming) return;
    if (item) {
      if (!listReady) return;
      const id = item.id;
      const current = query.data?.find((candidate) => candidate.id === id);
      if (!current) return;
      item = current;
    }
    editorTask.current = {};
    setEditorKey((key) => key + 1);
    const value = item || {
      id: newID("notice"),
      title: "",
      body: "",
      audience: "all" as const,
      userIds: [],
      startsAt: new Date().toISOString(),
      expiresAt: new Date(Date.now() + 7 * 86400000).toISOString(),
      enabled: true,
    };
    setEditing(value);
    setDirty(false);
    setIsNew(!item);
    form.resetFields();
    form.setFieldsValue({
      ...value,
      startsAt: localDate(value.startsAt),
      expiresAt: localDate(value.expiresAt),
    });
    save.reset();
  };
  return (
    <>
      <Section
        title="服务公告"
        variant="plain"
        extra={<div className="flex flex-wrap gap-2">
          {query.data !== undefined && <ActionButton variant="outline"
            pending={query.isFetching || query.isPaused} keepFocusableWhilePending
            aria-label="刷新公告" title="刷新公告" leadingIcon={<ReloadOutlined aria-hidden="true" />}
            onClick={() => { void query.refetch({ cancelRefetch: false }); }} />}
          <ActionButton
            leadingIcon={<PlusOutlined aria-hidden="true" />}
            onClick={() => edit()}
            variant="default"
          >
            创建公告
          </ActionButton>
        </div>}
      >
        {query.data !== undefined && (query.isPaused
          ? <p role="status">等待网络连接，仍显示上次读取的公告。恢复后将刷新，刷新成功后可编辑。</p>
          : query.isFetching
            ? <p role="status">正在刷新公告，仍显示上次读取结果。刷新成功后可编辑。</p>
            : query.error && <Notice tone="error" title="公告刷新失败，仍显示上次读取结果。请刷新后再编辑。">{query.error.message}</Notice>)}
        <ErrorNotice error={deleteError} />
        <QueryState
          loading={query.isPending} paused={query.isPaused} loadingLayout="table"
          error={query.data === undefined ? query.error : null}
          retry={() => query.refetch()}
        >
          {!!query.data?.length && <ResourceToolbar label="查找公告"
            search={<SearchField ref={searchInput} type="search" aria-label="搜索公告" placeholder="搜索标题或内容" value={search}
              onValueChange={value => { setSearch(value); setPage(1); }} />}
            filters={<QuickFilters label="公告受众" value={audienceFilter}
              onValueChange={value => { setAudienceFilter(value); setPage(1); }}
              options={[{ value: "any", label: "全部" }, { value: "all", label: "全部用户" }, { value: "admins", label: "管理员" }, { value: "users", label: "指定用户" }]} />}
          />}
          {!query.data?.length ? (
            <EmptyState
              icon={<Megaphone aria-hidden="true" />}
              title="暂无公告"
              description="可向全部用户、管理员或指定成员发送站内通知。"
            />
          ) : (
            <DataTable
              rowKey="id"
              rows={visibleAnnouncements}
              page={page} onPageChange={setPage}
              count={{ total: query.data.length, unit: "条公告", filtered: !!searchTerm || audienceFilter !== "any" }}
              empty={<EmptyState title="没有匹配的公告" action={<ActionButton variant="outline" onClick={resetFilters}>清除筛选</ActionButton>} />}
              columns={[
                {
                  title: "标题",
                  className: "min-w-48 max-w-xs whitespace-normal wrap-anywhere",
                  render: (_, a) => (
                    <button
                      type="button"
                      disabled={!listReady}
                      className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring wrap-anywhere disabled:pointer-events-none disabled:opacity-50"
                      onClick={() => edit(a)}
                    >
                      {a.title}
                    </button>
                  ),
                },
                {
                  title: "受众",
                  render: (_, a) =>
                    a.audience === "all"
                      ? "全部用户"
                      : a.audience === "admins"
                        ? "管理员"
                        : `${a.userIds.length} 位指定用户`,
                },
                { title: "开始时间", render: (_, a) => localDateLabel(a.startsAt) },
                { title: "结束时间", render: (_, a) => localDateLabel(a.expiresAt) },
                {
                  title: "状态",
                  render: (_, a) => {
                    if (!a.enabled)
                      return <StatusBadge tone="neutral">已停用</StatusBadge>;
                    if (Date.parse(a.expiresAt) <= Date.now())
                      return <StatusBadge tone="neutral">已结束</StatusBadge>;
                    if (Date.parse(a.startsAt) > Date.now())
                      return <StatusBadge tone="info">已安排</StatusBadge>;
                    return <StatusBadge tone="success">有效中</StatusBadge>;
                  },
                },
                {
                  title: "操作",
                  align: "right",
                  render: (_, a) => (
                    <TableRowActions name={a.title}>
                      <ActionButton leadingIcon={<Pencil aria-hidden="true" />} disabled={!listReady} onClick={() => edit(a)} variant="outline">
                        编辑
                      </ActionButton>
                      <ActionButton
                        variant="ghost"
                        className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                        aria-label={`删除 ${a.title}`}
                        disabled={!listReady || removeAnnouncement.isPending}
                        onClick={() =>
                          confirmDelete({
                            title: `删除公告「${a.title}」？`,
                            description: "删除后该公告将从列表移除且无法恢复。",
                            confirmLabel: "删除公告",
                            cancelLabel: "取消",
                            destructive: true,
                            onConfirm: async () => {
                              await removeAnnouncement.mutateAsync(a.id);
                            },
                          })
                        }
                      >
                        删除
                      </ActionButton>
                    </TableRowActions>
                  ),
                },
              ]}
              minWidth={{ x: 700 }.x}
            />
          )}
        </QueryState>
      </Section>
      <TaskDialog
        scrollMode="auto"
        title={isNew ? "创建公告" : "编辑公告"}
        returnFocusFallback={() => searchInput.current}
        open={!!editing}
        footer={<div className="w-full space-y-3">
          <p className="text-sm text-muted-foreground">
            公告仅在站内向所选受众展示，不发送外部通知。
          </p>
          <div className="flex flex-wrap items-center justify-end gap-2">
            <ActionButton onClick={close} variant="outline">
              取消
            </ActionButton>
            <ActionButton
              ref={submitButton}
              keepFocusableWhilePending
              type="submit"
              form={formId}
              disabled={!editing || (audience === "users" && (!recipientsReady || missingUsers.length > 0))}
              aria-label="保存并安排发布"
              aria-busy={save.isPending}
              pending={save.isPending}
              variant="default"
            >
              保存并安排发布
            </ActionButton>
          </div>
        </div>}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) close();
        }}
        pending={save.isPending}
        size="lg"
      >
        <AppForm
          id={formId}
          form={form}
          submitErrorFocusOwner={editing ? editorTask.current : null}
          disabled={save.isPending}
          onValuesChange={() => setDirty(true)}
          onFinish={(v) => {
            const task = editorTask.current;
            if (
              !active.current ||
              !editing ||
              !task ||
              submitting.current ||
              save.isPending ||
              confirming ||
              (v.audience === "users" && (!recipientsReady || missingUsers.length > 0))
            )
              return;
            const value = structuredClone({
              ...v,
              id: editing.id,
              startsAt: new Date(v.startsAt).toISOString(),
              expiresAt: new Date(v.expiresAt).toISOString(),
              userIds: v.audience === "users" ? v.userIds : [],
            });
            submitting.current = task;
            const submit = submitButton.current;
            if (
              submit?.form?.contains(document.activeElement) &&
              !submit.closest('[inert], [aria-hidden="true"]')
            )
              submit.focus();
            save.mutate({ value, isNew, task });
          }}
        >
          <ErrorNotice error={save.error} />
          {!isNew && <p className="rounded-lg border bg-muted/30 p-3 text-sm text-muted-foreground">编辑此公告不会清除用户已读状态；如需重新通知，请发布新公告。</p>}
          <AppField name="title" label="公告标题" required rules={[announcementTextRule("标题", 160)]}>
            <Input />
          </AppField>
          <AppField name="body" label="公告正文" required rules={[announcementTextRule("正文", 8000)]}>
            <Textarea rows={6} />
          </AppField>
          <AppField name="audience" label="通知谁" trigger="onValueChange">
            <ChoiceSelect
              options={[
                { value: "all", label: "全部用户" },
                { value: "users", label: "指定用户" },
                { value: "admins", label: "管理员" },
              ]}
            />
          </AppField>
          {audience === "users" && (
            <div className="space-y-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p role="status" className="text-sm text-muted-foreground">
                  {users.isPaused ? "等待网络连接，暂时无法加载公告接收用户。"
                    : users.isFetching || users.isPending ? "正在读取公告接收用户，请稍候。"
                    : users.isError ? "无法读取公告接收用户，请重试。草稿和已选用户已保留。"
                    : !currentUsers.length ? "暂无可选用户。"
                    : "按姓名、登录用户名或用户标识选择接收公告的用户。"}
                </p>
                <ActionButton type="button" variant="outline" pending={users.isFetching} onClick={() => users.refetch()}>
                  {users.isError || users.isPaused ? "重试读取用户" : "刷新用户列表"}
                </ActionButton>
              </div>
              {recipientsReady && missingUsers.length > 0 && <Notice tone="error">部分已选用户不在当前列表中。请移除这些用户或刷新列表后再保存。</Notice>}
              <AppField
                name="userIds"
                label="选择用户"
                required
                rules={[{ validator: (_rule, ids: string[] | undefined) => {
                  if (!recipientsReady) return Promise.reject(new Error("请等用户列表读取成功后再保存。"));
                  if (!ids?.length || ids.length > 500) return Promise.reject(new Error("请选择 1 至 500 位用户。"));
                  if (ids.some((id) => !currentUsers.some((u) => u.id === id))) return Promise.reject(new Error("请移除当前列表中不存在的用户后再保存。"));
                  return Promise.resolve();
                } }]}
                trigger="onValueChange"
              >
                <MultiChoice options={recipientOptions} />
              </AppField>
            </div>
          )}
          <div className="grid gap-4 sm:grid-cols-2">
            <AppField
              name="startsAt"
              label="开始时间（本机时区）"
              rules={[{ required: true }]}
            >
              <Input type="datetime-local" />
            </AppField>
            <AppField
              name="expiresAt"
              label="结束时间（本机时区）"
              description="有效期最长 366 天。"
              dependencies={["startsAt"]}
              rules={[{ required: true }, { validator: (_rule, value: string | undefined) => {
                const start = form.getFieldValue("startsAt");
                if (!start || !value) return Promise.resolve();
                const duration = new Date(value).getTime() - new Date(start).getTime();
                if (!Number.isFinite(duration)) return Promise.reject(new Error("请输入有效的开始和结束时间。"));
                if (duration <= 0) return Promise.reject(new Error("结束时间须晚于开始时间。"));
                if (duration > 366 * 24 * 60 * 60 * 1000) return Promise.reject(new Error("公告有效期最长为 366 天，请调整开始或结束时间。"));
                return Promise.resolve();
              } }]}
            >
              <Input type="datetime-local" />
            </AppField>
          </div>
          <AppField
            name="enabled"
            label="启用公告"
            valuePropName="checked"
            trigger="onCheckedChange"
          >
            <Switch />
          </AppField>

        </AppForm>
      </TaskDialog>
    </>
  );
}
function NotificationSettings() {
  const query = useQuery({
    queryKey: ["notification-settings"],
    queryFn: () => request<Settings>("/admin/notification-settings"),
  });
  return (
    <div className="w-full min-w-0 max-w-4xl space-y-6">
      {query.data && query.error && (
        <Notice
          tone="error"
          title="暂时无法刷新设置"
          action={
            <ActionButton
              variant="outline"
              pending={query.isFetching}
              onClick={() => query.refetch()}
            >
              重新读取设置
            </ActionButton>
          }
        >
          {query.error.message}
        </Notice>
      )}
      <QueryState
        loading={query.isPending} paused={query.isPaused} loadingLayout="settings"
        error={query.data ? null : query.error}
        retry={() => query.refetch()}
      >
        {query.data && <SettingsForm initial={query.data} saved={query.data}
          savedReady={query.isSuccess && !query.isFetching && !query.isPaused} />}
        {query.data && (query.isFetching || query.isPaused) && (
          <Notice tone="info">{query.isPaused ? "等待网络连接，暂时无法加载外部测试目标。" : "正在刷新已保存的通知设置，暂时无法发送外部测试。"}</Notice>
        )}
      </QueryState>
    </div>
  );
}
// Validate the decimal spelling before Number can round a fractional input into
// an integer. Decimal/exponent spellings accepted by NumericInput stay supported.
function notificationInteger(value: unknown, max: number): number | undefined {
  if (typeof value === "number")
    return Number.isInteger(value) && value >= 1 && value <= max
      ? value
      : undefined;
  if (typeof value !== "string" || value.length > 4096) return undefined;
  const match = /^\+?(?:(\d+)(?:\.(\d*))?|\.(\d+))(?:[eE]([+-]?\d+))?$/.exec(value);
  if (!match || match[0] !== value) return undefined;
  const fraction = match[2] ?? match[3] ?? "";
  const digits = ((match[1] || "") + fraction).replace(/^0+/, "");
  if (!digits) return undefined;
  const significant = digits.replace(/0+$/, "");
  const scale = Number(match[4] || 0) - fraction.length + digits.length - significant.length;
  if (!Number.isSafeInteger(scale) || scale < 0 || significant.length + scale > String(max).length)
    return undefined;
  const integer = Number(significant) * 10 ** scale;
  return integer >= 1 && integer <= max ? integer : undefined;
}

// Keep partial edits in the form so dirty tracking and validation see them.
function NotificationIntegerInput({
  value,
  max,
  onRawChange,
  ...props
}: Omit<
  ComponentProps<typeof NumericInput>,
  "value" | "onValueChange" | "onInputText"
> & {
  max: number;
  value?: number | string | null;
  onRawChange?: (raw: string) => void;
}) {
  const numeric = useRef<number | null>(null);
  if (value == null || value === "") numeric.current = null;
  else if (
    (typeof value === "number" ||
      /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(value)) &&
    Number.isFinite(Number(value))
  ) numeric.current = Number(value);
  // Incomplete text must not change NumericInput's numeric prop: it would
  // overwrite the user's local spelling with the previous accepted value.
  return (
    <NumericInput
      {...props}
      value={numeric.current}
      min={1}
      max={max}
      step={1}
      precision={0}
      aria-invalid={
        props["aria-invalid"] ||
        (value != null && value !== "" && notificationInteger(value, max) === undefined) ||
        undefined
      }
      onInputText={onRawChange}
    />
  );
}

function notificationIntegerRules(max: number) {
  return [{ validator: (_: unknown, value: unknown) =>
    notificationInteger(value, max) === undefined
      ? Promise.reject(new Error(`请输入 1–${max} 之间的整数`))
      : Promise.resolve(),
  }];
}
function notificationThresholdRules(max: number) {
  return [{ validator: (_: unknown, value: unknown) => {
    if (!Array.isArray(value)) return Promise.reject(new Error("请选择提醒阈值"));
    const parsed = value.map((token) => notificationInteger(token, max));
    return value.length > 10 || parsed.some((n) => n === undefined) || new Set(parsed).size !== parsed.length
      ? Promise.reject(new Error(`最多设置 10 个不重复的 1–${max} 整数阈值`))
      : Promise.resolve();
  } }];
}

// The restart path must not replace a recoverable draft with an incomplete
// wire snapshot. This is a bounded recovery-read guard, not all API validation.
function completeRestartSettings(value: unknown): value is Settings {
  const record = (v: unknown): v is Record<string, unknown> => !!v && typeof v === "object" && !Array.isArray(v);
  const strings = (v: unknown): v is string[] => Array.isArray(v) && v.every((item) => typeof item === "string");
  const integer = (v: unknown): v is number => typeof v === "number" && Number.isSafeInteger(v);
  if (!record(value) || !record(value.email) || !record(value.webhook)) return false;
  const email = value.email, webhook = value.webhook;
  return integer(value.revision) && value.revision >= 0 &&
    integer(value.repeatHours) && value.repeatHours >= 1 &&
    ["inApp", "smtpPasswordSet", "webhookSecretSet"].every((key) => typeof value[key] === "boolean") &&
    ["quotaPercent", "expiryHours", "providerRemainingPercent"].every((key) =>
      Array.isArray(value[key]) && value[key].every((item: unknown) => integer(item) && item >= 1)) &&
    typeof email.enabled === "boolean" && typeof email.automatic === "boolean" &&
    integer(email.port) && email.port >= 1 &&
    ["host", "tlsMode", "username", "from"].every((key) => typeof email[key] === "string") &&
    strings(email.to) && typeof webhook.enabled === "boolean" && typeof webhook.automatic === "boolean" &&
    typeof webhook.url === "string";
}

function channelStatusBadge(enabled?: boolean, automatic?: boolean) {
  if (!enabled) return <StatusBadge tone="neutral">未启用</StatusBadge>;
  if (automatic) return <StatusBadge tone="success">已启用 · 自动</StatusBadge>;
  return <StatusBadge tone="info">已启用 · 仅手动</StatusBadge>;
}

function settingsToFormValues(source: Settings) {
  return {
    ...source,
    dailyReportSchedule: String(source.dailyReportUtcHour ?? "off"),
    discord: source.discord ?? { enabled: false, automatic: false },
    telegram: source.telegram ?? { enabled: false, automatic: false, chatId: "" },
    quotaPercent: source.quotaPercent.map(String),
    expiryHours: source.expiryHours.map(String),
    providerRemainingPercent: source.providerRemainingPercent.map(String),
    smtpPassword: "",
    webhookSecret: "",
    clearSMTP: false,
    clearWebhook: false,
    discordWebhookURL: "",
    clearDiscord: false,
    telegramBotToken: "",
    clearTelegram: false,
  };
}

function SettingsForm({ initial, saved, savedReady }: { initial: Settings; saved: Settings; savedReady: boolean }) {
  const [form] = useForm();
  const saveConsequenceId = useId();
  const senderInput = useRef<HTMLInputElement>(null);
  const saveButton = useRef<HTMLButtonElement>(null);
  const saveDecision = useRef<HTMLDivElement>(null);
  const saving = useRef<object | null>(null);
  const saveFocusOwner = useRef<object | null>(null);
  const failedSave = useRef<object | null>(null);
  const invalidSubmitFocus = useRef(false);
  const [openChannels, setOpenChannels] = useState<string[]>([]);
  useLayoutEffect(() => {
    const recover = invalidSubmitFocus.current;
    invalidSubmitFocus.current = false;
    const owner = saveButton.current;
    if (!recover || !owner) return;
    const target = Array.from(owner.closest("form")?.querySelectorAll<HTMLElement>(
      'input[aria-invalid="true"], button[aria-invalid="true"], select[aria-invalid="true"], textarea[aria-invalid="true"]',
    ) || []).find((control) => !control.matches(':disabled, input[type="hidden"]') &&
      !control.closest('[hidden], [inert], [aria-hidden="true"], [aria-disabled="true"]'));
    if (!target) return;
    let current = true;
    const cancelOnNewFocus = (event: FocusEvent) => {
      if (event.target !== owner) current = false;
    };
    document.addEventListener("focusin", cancelOnNewFocus);
    const content = target.closest('[data-slot="accordion-content"]');
    const animations = content?.getAnimations?.() || [];
    // Reveal after expansion, only while the submission still owns focus.
    void Promise.all(animations.map((animation) => animation.finished.catch(() => {}))).then(() => {
      if (!current || document.activeElement !== owner || !target.isConnected || target.closest('[hidden], [inert]')) return;
      target.focus({ preventScroll: true });
      // Keep the field's label, retained value and correction together instead
      // of aligning only its control against the bottom of a narrow viewport.
      if (document.activeElement === target && !target.closest('[hidden], [inert]'))
        (target.closest<HTMLElement>('[data-slot="field"]') || target)
          .scrollIntoView?.({ block: "center", inline: "nearest" });
    });
    return () => {
      current = false;
      document.removeEventListener("focusin", cancelOnNewFocus);
    };
  }, [openChannels]);
  const [baseline, setBaseline] = useState(initial);
  const [dirty, setDirty] = useState(false);
  useUnsavedChanges(dirty);
  const watchedEmail = useWatch("email", form) as Settings["email"] | undefined;
  const watchedWebhook = useWatch("webhook", form) as Settings["webhook"] | undefined;
  const watchedDiscord = useWatch("discord", form) as Settings["discord"] | undefined;
  const watchedTelegram = useWatch("telegram", form) as Settings["telegram"] | undefined;
  const client = useQueryClient();
  const message = toast,
    confirm = useConfirm();
  const save = useMutation({
    mutationFn: (
      values: Settings & {
        smtpPassword?: string;
        webhookSecret?: string;
        clearSMTP?: boolean;
        clearWebhook?: boolean;
        discordWebhookURL?: string;
        clearDiscord?: boolean;
        telegramBotToken?: string;
        clearTelegram?: boolean;
        dailyReportSchedule: string;
      },
    ) => {
      const {
        smtpPasswordSet,
        webhookSecretSet,
        clearSMTP,
        clearWebhook,
        clearDiscord,
        discordWebhookSet,
        clearTelegram,
        telegramBotTokenSet,
        dailyReportSchedule,
        ...v
      } = values;
      return request<Settings>("/admin/notification-settings", {
        method: "PUT",
        body: JSON.stringify({
          ...baseline,
          ...v,
          email: { ...baseline.email, ...v.email, port: notificationInteger(v.email.port, 65535) },
          repeatHours: notificationInteger(v.repeatHours, 720),
          webhook: { ...baseline.webhook, ...v.webhook },
          smtpPasswordSet: undefined,
          webhookSecretSet: undefined,
          discordWebhookSet: undefined,
          discord: { ...baseline.discord, ...v.discord },
          discordWebhookURL: clearDiscord ? "" : v.discordWebhookURL?.trim() || undefined,
          telegramBotTokenSet: undefined,
          telegram: { ...baseline.telegram, ...v.telegram },
          telegramBotToken: clearTelegram ? "" : v.telegramBotToken?.trim() || undefined,
          dailyReportUtcHour: dailyReportSchedule === "off" ? null : Number(dailyReportSchedule),
          revision: baseline.revision,
          quotaPercent: v.quotaPercent.map((token) => notificationInteger(token, 100)),
          expiryHours: v.expiryHours.map((token) => notificationInteger(token, 8784)),
          providerRemainingPercent: v.providerRemainingPercent.map((token) => notificationInteger(token, 100)),
          smtpPassword: clearSMTP ? "" : v.smtpPassword || undefined,
          webhookSecret: clearWebhook ? "" : v.webhookSecret || undefined,
        }),
      });
    },
    onError: () => { failedSave.current = saving.current; },
    onSettled: () => { saving.current = null; },
    onSuccess: (saved) => {
      saveFocusOwner.current = null;
      setBaseline(saved);
      setDirty(false);
      form.setFieldsValue({
        smtpPassword: "",
        webhookSecret: "",
        clearSMTP: false,
        clearWebhook: false,
        discordWebhookURL: "",
        clearDiscord: false,
        telegramBotToken: "",
        clearTelegram: false,
      });
      client.invalidateQueries({ queryKey: ["notification-settings"] });
      message.success("通知设置已保存");
    },
  });
  useLayoutEffect(() => {
    const task = failedSave.current;
    failedSave.current = null;
    const decision = saveDecision.current;
    if (!save.error || !task || saveFocusOwner.current !== task ||
      document.activeElement !== saveButton.current || !decision?.isConnected ||
      decision.closest('[hidden], [inert]')) return;
    saveFocusOwner.current = null;
    // Reveal failure and retry together without changing the user's focus.
    decision.scrollIntoView?.({ block: "center", inline: "nearest" });
  }, [save.error]);
  const mounted = useRef(true);
  const testDecision = useRef<ConfirmationHandle | null>(null);
  const recoveryTask = useRef<object | null>(null);
  const recoveryDecision = useRef<ConfirmationHandle | null>(null);
  const [recovering, setRecovering] = useState(false);
  const [recoveryFailed, setRecoveryFailed] = useState(false);
  const latestTestContext = useRef({ saved, savedReady, saving: save.isPending });
  latestTestContext.current = { saved, savedReady, saving: save.isPending };
  useLayoutEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
      testDecision.current?.close();
      testDecision.current = null;
      recoveryTask.current = null;
      recoveryDecision.current?.close();
      recoveryDecision.current = null;
    };
  }, []);
  const changedTestTarget = "已保存的通知设置已变更。请取消并重新确认发送目标。";
  const test = useMutation({
    mutationFn: async (decision: { channel: string; expectedSettingsRevision?: number }) => {
      try {
        return await post<Delivery>("/admin/notifications/test", decision);
      } catch (error) {
        if (error instanceof APIError && error.status === 409 && decision.expectedSettingsRevision !== undefined) {
          void client.invalidateQueries({ queryKey: ["notification-settings"] });
          throw new Error(changedTestTarget);
        }
        throw error;
      }
    },
    onSuccess: (delivery) => {
      if (!mounted.current) return;
      client.invalidateQueries({ queryKey: ["notification-outbox"] });
      client.invalidateQueries({ queryKey: ["inbox"] });
      if (delivery.status === "cancelled") {
        void client.invalidateQueries({ queryKey: ["notification-settings"] });
        message.warning("测试通知已取消。请在发送记录检查原因，检查渠道设置后重新确认测试。");
      } else if (["failed", "retrying"].includes(delivery.status)) {
        message.warning("此次发送未成功，请在发送记录查看重试状态");
      } else {
        message.success(
          delivery.status === "available"
            ? "测试通知已出现在站内消息"
            : delivery.status === "accepted"
              ? "通知已由发送渠道接收，请查看实际收件结果"
              : "测试通知已进入发送队列",
        );
      }
    },
  });
  const sendTest = (channel: string) => {
    if (!mounted.current || testDecision.current || test.isPending || saving.current || recoveryTask.current) return;
    const external = channel !== "in-app";
    const context = latestTestContext.current;
    if (external && !context.savedReady) return;
    const reviewed = context.saved;
    const decision = { channel, ...(external ? { expectedSettingsRevision: reviewed.revision } : {}) };
    let closed = false;
    let rejectedRevision = false;
    const releaseDecision = () => {
      closed = true;
      if (testDecision.current === handle) testDecision.current = null;
    };
    const handle = confirm({
      title: "发送一条测试通知？",
      description:
        channel === "email"
          ? `将向已保存的收件人 ${reviewed.email.to.join("、")} 发送测试内容。`
          : channel === "webhook"
            ? `将向已保存的 Webhook ${reviewed.webhook.url} 发送测试内容。`
            : channel === "discord"
              ? "将向已配置的 Discord 频道发送一条测试消息。"
              : channel === "telegram"
                ? `将向已保存的 Telegram 聊天 ${reviewed.telegram?.chatId ?? ""} 发送一条测试消息。`
                : "将在站内消息中生成测试通知。",
      confirmLabel: "发送测试",
      cancelLabel: "取消",
      onCancel: releaseDecision,
      onClosed: releaseDecision,
      onConfirm: async () => {
        if (!mounted.current || closed) throw new Error("此通知设置任务已结束，请重新打开后再试。");
        const current = latestTestContext.current;
        const query = client.getQueryState<Settings>(["notification-settings"]);
        if (saving.current || current.saving) throw new Error("请等待通知设置保存完成后重新确认。");
        if (external) {
          if (rejectedRevision || current.saved.revision !== reviewed.revision || query?.data?.revision !== reviewed.revision)
            throw new Error(changedTestTarget);
          if (!current.savedReady || query?.status !== "success" || query.fetchStatus !== "idle")
            throw new Error("暂时无法加载已保存的发送目标。请取消，等待设置读取成功后重试。");
        }
        try { await test.mutateAsync(decision); }
        catch (error) {
          if (error instanceof Error && error.message === changedTestTarget) rejectedRevision = true;
          throw error;
        }
      },
    });
    testDecision.current = handle;
  };
  const saveConflict = save.error instanceof APIError && save.error.status === 409;
  const loadLatestSettings = async () => {
    if (!mounted.current || recoveryTask.current || saving.current || testDecision.current || test.isPending || !saveConflict) return;
    const task = {};
    recoveryTask.current = task;
    setRecovering(true);
    setRecoveryFailed(false);
    const ownsTask = () => mounted.current && recoveryTask.current === task;
    const release = () => {
      if (!ownsTask()) return;
      recoveryTask.current = null;
      recoveryDecision.current = null;
      setRecovering(false);
    };
    try {
      // A pending older read must not satisfy this explicit recovery request.
      await client.cancelQueries({ queryKey: ["notification-settings"], exact: true });
      if (!ownsTask()) return;
      await client.fetchQuery({
        queryKey: ["notification-settings"],
        queryFn: async ({ signal }) => {
          const value = await request<unknown>("/admin/notification-settings", { signal });
          if (!completeRestartSettings(value)) throw new Error("最新设置不完整，无法替换当前修改。请重试载入。");
          return value;
        },
        staleTime: 0,
      });
      if (!ownsTask()) return;
      // Capture the cache's structurally shared identity after the fresh read;
      // fetchQuery's returned object need not be the retained cache object.
      const readback = client.getQueryState<Settings>(["notification-settings"]);
      if (readback?.status !== "success" || readback.fetchStatus !== "idle" || !completeRestartSettings(readback.data)) {
        setRecoveryFailed(true);
        release();
        return;
      }
      const reviewed = readback.data;
      // Prepare every conversion before presenting the destructive local choice.
      // A malformed read or conversion failure must never reach resetFields.
      const replacement = settingsToFormValues(reviewed);
      let invalidated = false;
      recoveryDecision.current = confirm({
        title: "用最新设置替换当前修改？",
        description: (
          <div className="space-y-2">
            <p>确认后将放弃本页尚未保存的草稿：</p>
            <ul className="list-disc space-y-1 pl-4">
              <li>替换当前未保存的修改，并清除本次输入的替换密码、签名密钥及清除选择。</li>
              <li>服务器上已保存的设置不会改变；如需修改，请载入后重新编辑并保存。</li>
            </ul>
          </div>
        ),
        confirmLabel: "替换当前修改",
        cancelLabel: "继续编辑",
        onCancel: release,
        onClosed: release,
        onConfirm: () => {
          if (!ownsTask()) throw new Error("此通知设置任务已结束，请重新打开后再试。");
          const current = client.getQueryState<Settings>(["notification-settings"]);
          if (invalidated || saving.current || current?.status !== "success" || current.fetchStatus !== "idle" ||
            current.data !== reviewed || current.data.revision !== reviewed.revision) {
            invalidated = true;
            throw new Error("最新设置已再次变化或尚未检查完成。请继续编辑，再重新载入最新设置。");
          }
          // This is a local restart, not a merge or a save. Secret values are
          // never read back; all unsaved replacement/removal intentions end.
          form.resetFields();
          form.setFieldsValue(replacement);
          setBaseline(reviewed);
          setDirty(false);
          save.reset();
          release();
        },
      });
    } catch {
      if (!ownsTask()) return;
      setRecoveryFailed(true);
      release();
    }
  };
  const renderTestAction = (channel: string, label: string, savedEnabled: boolean) => {
    const disabled = !savedReady || !savedEnabled || dirty || save.isPending || test.isPending;
    const hint = dirty
      ? "当前有未保存的修改，请先保存后再发送测试。"
      : !savedEnabled
        ? "请先启用该渠道并保存设置后再发送测试。"
        : null;
    return (
      <div className="flex flex-wrap items-center gap-3 pt-1">
        <ActionButton
          type="button"
          disabled={disabled}
          onClick={() => sendTest(channel)}
          variant="outline"
        >
          {label}
        </ActionButton>
        {hint && <span className="text-xs text-muted-foreground">{hint}</span>}
      </div>
    );
  };
  return (
    <div className="w-full min-w-0 max-w-4xl">
      <AppForm
        className="space-y-6"
        form={form}
        disabled={save.isPending}
        noValidate
        onFinishFailed={({ errorFields, outOfDate }) => {
          if (outOfDate) return;
          invalidSubmitFocus.current = document.activeElement === saveButton.current;
          const invalidChannels = errorFields.flatMap(({ name }) =>
            ["email", "smtpPassword", "clearSMTP"].includes(String(name[0]))
              ? ["email"]
              : ["webhook", "webhookSecret", "clearWebhook"].includes(String(name[0]))
                ? ["webhook"]
                : ["discord", "discordWebhookURL", "clearDiscord"].includes(String(name[0]))
                  ? ["discord"]
                  : ["telegram", "telegramBotToken", "clearTelegram"].includes(String(name[0]))
                    ? ["telegram"]
                    : [],
          );
          setOpenChannels((current) => [...new Set([...current, ...invalidChannels])]);
        }}
        onValuesChange={() => setDirty(true)}
        initialValues={settingsToFormValues(baseline)}
        onBlurCapture={(event) => {
          if (saveButton.current?.isSameNode(event.target)) saveFocusOwner.current = null;
        }}
        onFinish={(values) => {
          if (saving.current || recoveryTask.current) return;
          const task = {};
          saving.current = task;
          failedSave.current = null;
          saveFocusOwner.current = document.activeElement === saveButton.current ? task : null;
          save.mutate(values);
        }}
      >
        <SettingsGroup title="提醒规则" description="用户的流量与到期通知仅推送到站内消息；下方配置的邮件、Webhook 等外部渠道仅向管理员发送服务器资源预警及测试消息。"><div className="space-y-5 px-5 pb-5 sm:px-6">
        <ErrorNotice error={test.error} />
        <p className="text-sm text-muted-foreground">
          每类可设置多个阈值；清空即关闭该类提醒。
        </p>
        <div className="grid items-start gap-6 sm:grid-cols-2">
          <fieldset className="min-w-0">
            <legend className="mb-3 text-sm font-medium">额度提醒</legend>
            <div className="grid gap-4">
              <AppField
                name="quotaPercent"
                rules={notificationThresholdRules(100)}
                label="已用额度提醒阈值（%）"
                description="当用户本周期已用流量达到任一百分比时向本人发送站内提醒；同一计费周期内每个阈值最多提醒一次。"
                trigger="onValueChange"
              >
                <MultiChoice
                  options={[80, 90, 100].map((v) => ({
                    value: String(v),
                    label: String(v),
                  }))}
                  creatable
                />
              </AppField>
              <AppField
                name="providerRemainingPercent"
                rules={notificationThresholdRules(100)}
                label="供应商剩余配额提醒（%）"
                description="供应商剩余额度降至任一比例时提醒管理员。"
                trigger="onValueChange"
              >
                <MultiChoice
                  options={[20, 10, 5].map((v) => ({
                    value: String(v),
                    label: String(v),
                  }))}
                  creatable
                />
              </AppField>
            </div>
          </fieldset>
          <fieldset className="min-w-0">
            <legend className="mb-3 text-sm font-medium">到期提醒</legend>
            <div className="grid gap-4">
              <AppField
                name="expiryHours"
                rules={notificationThresholdRules(8784)}
                label="到期前提醒（小时）"
                description="同时适用于用户服务到期与服务器供应商资源到期；当剩余有效时间少于所设小时数时触发提醒。"
                trigger="onValueChange"
              >
                <MultiChoice
                  options={[72, 24, 6].map((v) => ({
                    value: String(v),
                    label: String(v),
                  }))}
                  creatable
                />
              </AppField>
              <AppField
                name="repeatHours"
                rules={notificationIntegerRules(720)}
                label="到期提醒重复周期（小时）"
                description="按距离到期时间的剩余小时数按周期分段，同一到期阈值在每个时段内最多再次提醒一次；流量额度提醒不受此项影响。"
                trigger="onRawChange"
              >
                <NotificationIntegerInput max={720} />
              </AppField>
            </div>
          </fieldset>
        </div>
        <div className="flex flex-wrap items-end justify-between gap-4 border-t pt-4">
          <div className="min-w-0 flex-1">
            <AppField
              name="inApp"
              label="站内提醒"
              description="关闭后不再新生成用户与供应商的自动站内提醒；系统公告展示和渠道手动测试不受影响。"
              valuePropName="checked"
              trigger="onCheckedChange"
            >
              <Switch />
            </AppField>
          </div>
          <ActionButton
            type="button"
            disabled={save.isPending || test.isPending}
            onClick={() => sendTest("in-app")}
            variant="outline"
          >
            发送站内测试
          </ActionButton>
        </div>
        </div></SettingsGroup>
        <SettingsGroup title="每日资源汇总">
          <div className="px-5 pb-5 sm:px-6">
            <AppField name="dailyReportSchedule" label="发送时间（UTC）" trigger="onValueChange"
              description="每日定时发送汇总通知，包含服务器、核心实例、监听端口、用户与已发布线路的数量">
              <ChoiceSelect options={dailyReportOptions} />
            </AppField>
          </div>
        </SettingsGroup>
        <Accordion type="multiple" className="space-y-4" value={openChannels} onValueChange={setOpenChannels}>
          {[
            {
              key: "email",
              label: "邮件通知",
              badge: channelStatusBadge(
                watchedEmail?.enabled ?? baseline.email.enabled,
                watchedEmail?.automatic ?? baseline.email.automatic,
              ),
              children: (
                <>
                  <AppField
                    name={["email", "enabled"]}
                    label="启用邮件渠道"
                    description="启用并保存后可发送测试；自动提醒由下方选项控制。"
                    valuePropName="checked"
                    trigger="onCheckedChange"
                  >
                    <Switch />
                  </AppField>
                  <AppField
                    name={["email", "automatic"]}
                    valuePropName="checked"
                    trigger="onCheckedChange"
                    label="允许自动发送供应商配额和到期提醒"
                    description="勾选并保存后，供应商配额和到期提醒将自动发送至配置的收件地址。"
                  >
                    <Checkbox />
                  </AppField>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <AppField
                      name={["email", "host"]}
                      label="SMTP 主机"
                      description="填写邮件服务商提供的公网 SMTP 主机，不含协议或端口。"
                    >
                      <Input />
                    </AppField>
                    <AppField
                      name={["email", "port"]}
                      label="端口"
                      rules={notificationIntegerRules(65535)}
                      trigger="onRawChange"
                    >
                      <NotificationIntegerInput max={65535} />
                    </AppField>
                    <AppField
                      name={["email", "tlsMode"]}
                      label="传输安全"
                      description="STARTTLS 在连接后升级为加密；TLS 从连接开始加密。请按邮件服务商要求选择。"
                      trigger="onValueChange"
                    >
                      <ChoiceSelect
                        options={[
                          { value: "starttls", label: "STARTTLS" },
                          { value: "tls", label: "TLS" },
                        ]}
                      />
                    </AppField>
                    <AppField
                      name={["email", "username"]}
                      label="用户名"
                      description="需要登录时填写；启用渠道时，填写用户名还须提供密码。"
                    >
                      <Input autoComplete="off" />
                    </AppField>
                  </div>
                  <AppField
                    name="smtpPassword"
                    label={
                      baseline.smtpPasswordSet
                        ? "更新 SMTP 密码（留空保留已保存值）"
                        : "SMTP 密码"
                    }
                  >
                    <PasswordInput autoComplete="new-password" />
                  </AppField>
                  {baseline.smtpPasswordSet && (
                    <AppField
                      name="clearSMTP"
                      dependencies={["smtpPassword"]}
                      rules={[{ validator: (_rule, clear: boolean) =>
                        clear && form.getFieldValue("smtpPassword")
                          ? Promise.reject(new Error("请选择更新或清除 SMTP 密码，不能同时操作。"))
                          : Promise.resolve(),
                      }]}
                      valuePropName="checked"
                      trigger="onCheckedChange"
                      label="清除已保存的 SMTP 密码"
                    >
                      <Checkbox className="ms-1" />
                    </AppField>
                  )}
                  <AppField
                    name={["email", "from"]}
                    label="发件地址"
                    rules={[{ validator: () => senderInput.current?.validity.typeMismatch
                      ? Promise.reject(new Error("请输入有效的发件地址"))
                      : Promise.resolve(),
                    }]}
                  >
                    <Input ref={senderInput} type="email" />
                  </AppField>
                  <AppField
                    name={["email", "to"]}
                    label="收件地址"
                    description="管理员提醒与邮件测试发送到这些地址，最多 10 个。"
                    trigger="onValueChange"
                  >
                    <MultiChoice creatable options={[]} />
                  </AppField>
                  {renderTestAction("email", "发送邮件测试", saved.email.enabled)}
                </>
              ),
            },
            {
              key: "webhook",
              label: "Webhook 通知",
              badge: channelStatusBadge(
                watchedWebhook?.enabled ?? baseline.webhook.enabled,
                watchedWebhook?.automatic ?? baseline.webhook.automatic,
              ),
              children: (
                <>
                  <AppField
                    name={["webhook", "enabled"]}
                    label="启用 Webhook 渠道"
                    description="启用并保存后可发送测试；自动提醒由下方选项控制。"
                    valuePropName="checked"
                    trigger="onCheckedChange"
                  >
                    <Switch />
                  </AppField>
                  <AppField
                    name={["webhook", "automatic"]}
                    valuePropName="checked"
                    trigger="onCheckedChange"
                    label="允许自动发送供应商配额和到期提醒"
                    description="勾选并保存后，供应商配额和到期提醒将自动发送至配置的 Webhook。"
                  >
                    <Checkbox />
                  </AppField>
                  <AppField
                    name={["webhook", "url"]}
                    label="HTTPS Webhook 地址"
                    description="填写公网 HTTPS 接收地址，不含查询参数、片段或登录信息。"
                  >
                    <Input />
                  </AppField>
                  <AppField
                    name="webhookSecret"
                    description="启用时至少 32 字节，用于接收方验证通知签名。"
                    label={
                      baseline.webhookSecretSet
                        ? "更新签名密钥（留空保留已保存值）"
                        : "签名密钥"
                    }
                  >
                    <PasswordInput revealLabel="签名密钥" autoComplete="new-password" />
                  </AppField>
                  {baseline.webhookSecretSet && (
                    <AppField
                      name="clearWebhook"
                      dependencies={["webhookSecret"]}
                      rules={[{ validator: (_rule, clear: boolean) =>
                        clear && form.getFieldValue("webhookSecret")
                          ? Promise.reject(new Error("请选择更新或清除签名密钥，不能同时操作。"))
                          : Promise.resolve(),
                      }]}
                      valuePropName="checked"
                      trigger="onCheckedChange"
                      label="清除已保存的签名密钥"
                    >
                      <Checkbox className="ms-1" />
                    </AppField>
                  )}
                  {renderTestAction("webhook", "发送 Webhook 测试", saved.webhook.enabled)}
                </>
              ),
            },
            {
              key: "discord",
              label: "Discord 通知",
              badge: channelStatusBadge(
                watchedDiscord?.enabled ?? baseline.discord?.enabled,
                watchedDiscord?.automatic ?? baseline.discord?.automatic,
              ),
              children: (
                <>
                  <AppField
                    name={["discord", "enabled"]}
                    label="启用 Discord 渠道"
                    description="启用并保存后可发送测试；自动提醒由下方选项控制。"
                    valuePropName="checked"
                    trigger="onCheckedChange"
                  >
                    <Switch />
                  </AppField>
                  <AppField
                    name={["discord", "automatic"]}
                    label="允许自动发送供应商配额和到期提醒"
                    description="勾选并保存后，供应商配额和到期提醒将自动发送至配置的 Discord 频道。"
                    valuePropName="checked"
                    trigger="onCheckedChange"
                  >
                    <Checkbox />
                  </AppField>
                  <AppField name="discordWebhookURL"
                    label={baseline.discordWebhookSet ? "更新 Discord Webhook 地址" : "Discord Webhook 地址"}
                    description={baseline.discordWebhookSet ? "留空保留已保存的地址" : undefined}>
                    <PasswordInput revealLabel="Discord Webhook 地址" autoComplete="new-password" />
                  </AppField>
                  {baseline.discordWebhookSet && (
                    <AppField name="clearDiscord" dependencies={["discordWebhookURL"]}
                      rules={[{ validator: (_rule, clear: boolean) =>
                        clear && form.getFieldValue("discordWebhookURL")?.trim()
                          ? Promise.reject(new Error("请选择更新或清除 Discord Webhook 地址"))
                          : Promise.resolve(),
                      }]}
                      valuePropName="checked" trigger="onCheckedChange"
                      label="清除已保存的 Discord Webhook 地址">
                      <Checkbox />
                    </AppField>
                  )}
                  {renderTestAction("discord", "发送 Discord 测试", Boolean(saved.discord?.enabled))}
                </>
              ),
            },
            {
              key: "telegram",
              label: "Telegram 通知",
              badge: channelStatusBadge(
                watchedTelegram?.enabled ?? baseline.telegram?.enabled,
                watchedTelegram?.automatic ?? baseline.telegram?.automatic,
              ),
              children: (
                <>
                  <AppField
                    name={["telegram", "enabled"]}
                    label="启用 Telegram 渠道"
                    description="启用并保存后可发送测试；自动提醒由下方选项控制。"
                    valuePropName="checked"
                    trigger="onCheckedChange"
                  >
                    <Switch />
                  </AppField>
                  <AppField
                    name={["telegram", "automatic"]}
                    label="允许自动发送供应商配额和到期提醒"
                    description="勾选并保存后，供应商配额和到期提醒将自动发送至配置的 Telegram 聊天。"
                    valuePropName="checked"
                    trigger="onCheckedChange"
                  >
                    <Checkbox />
                  </AppField>
                  <AppField name={["telegram", "chatId"]} label="Telegram 聊天"
                    description="填写 Telegram 纯数字 Chat ID 或以 @ 开头的公开用户名">
                    <Input autoComplete="off" />
                  </AppField>
                  <AppField name="telegramBotToken"
                    label={baseline.telegramBotTokenSet ? "更新 Telegram Bot token" : "Telegram Bot token"}
                    description={baseline.telegramBotTokenSet ? "留空保留已保存的 token" : undefined}>
                    <PasswordInput revealLabel="Telegram Bot token" autoComplete="new-password" />
                  </AppField>
                  {baseline.telegramBotTokenSet && (
                    <AppField name="clearTelegram" dependencies={["telegramBotToken"]}
                      rules={[{ validator: (_rule, clear: boolean) =>
                        clear && form.getFieldValue("telegramBotToken")?.trim()
                          ? Promise.reject(new Error("请选择更新或清除 Telegram Bot token"))
                          : Promise.resolve(),
                      }]}
                      valuePropName="checked" trigger="onCheckedChange"
                      label="清除已保存的 Telegram Bot token">
                      <Checkbox />
                    </AppField>
                  )}
                  {renderTestAction("telegram", "发送 Telegram 测试", Boolean(saved.telegram?.enabled))}
                </>
              ),
            },
          ].map((section) => (
            <AccordionItem
              key={section.key}
              className="overflow-hidden rounded-lg border bg-card px-5 sm:px-6"
              value={String(section.key)}
              disabled={
                "collapsible" in section && section.collapsible === "disabled"
              }
            >
              <AccordionTrigger className="py-5 text-base font-semibold tracking-tight hover:no-underline">
                <span className="flex flex-wrap items-center gap-2.5">
                  <span>{section.label}</span>
                  {section.badge}
                </span>
              </AccordionTrigger>
              <AccordionContent forceMount className="space-y-5 px-1 pb-5">{section.children}</AccordionContent>
            </AccordionItem>
          ))}
        </Accordion>
        <div ref={saveDecision} role="group" aria-label="保存通知设置" className="flex flex-wrap items-center justify-end gap-3 rounded-lg border bg-card p-5 sm:p-6">
          {saveConflict ? (
            <div className="w-full space-y-3">
              <Notice tone="warning">通知设置已由其他操作更新，当前修改尚未保存。</Notice>
              {recoveryFailed && <p role="status">未能载入最新设置，当前修改未变。请重试载入。</p>}
              <ActionButton variant="outline" pending={recovering} onClick={() => void loadLatestSettings()}>
                载入最新设置
              </ActionButton>
              {recovering && <ActionButton variant="outline" onClick={() => {
                if (!recoveryTask.current || recoveryDecision.current) return;
                recoveryTask.current = null;
                setRecovering(false);
                void client.cancelQueries({ queryKey: ["notification-settings"], exact: true });
              }}>取消载入</ActionButton>}
            </div>
          ) : save.error && <div className="w-full"><ErrorNotice error={save.error} /></div>}
          <p id={saveConsequenceId} className="w-full text-sm text-muted-foreground">
            保存会取消此前排队或等待重试的外部发送；已开始发送的请求仍可能完成。
          </p>
          {dirty && (
            <ActionButton
              type="button"
              variant="ghost"
              disabled={save.isPending || recovering}
              onClick={() => {
                form.resetFields();
                form.setFieldsValue(settingsToFormValues(baseline));
                setDirty(false);
                save.reset();
              }}
            >
              还原修改
            </ActionButton>
          )}
          <ActionButton
            ref={saveButton}
            keepFocusableWhilePending
            type="submit"
            aria-describedby={saveConsequenceId}
            pending={save.isPending}
            disabled={!dirty || recovering}
            variant="default"
          >
            保存通知设置
          </ActionButton>
        </div>
      </AppForm>
    </div>
  );
}
function Outbox() {
  const query = useQuery({
    queryKey: ["notification-outbox"],
    queryFn: () => list<Delivery>("/admin/notifications/outbox"),
    refetchInterval: 15000,
  });
  const [search, setSearch] = useState("");
  const [channel, setChannel] = useState("all");
  const [page, setPage] = useState(1);
  const searchInput = useRef<HTMLInputElement>(null);
  const searchTerm = search.trim().toLocaleLowerCase();
  const visibleDeliveries = (query.data || []).filter(item =>
    (channel === "all" || item.channel === channel) &&
    (!searchTerm || item.title.toLocaleLowerCase().includes(searchTerm)),
  );
  useLayoutEffect(() => { setPage(current => Math.min(current, Math.max(1, Math.ceil(visibleDeliveries.length / 10)))); }, [visibleDeliveries.length]);
  const resetFilters = () => { setSearch(""); setChannel("all"); setPage(1); searchInput.current?.focus(); };
  const labels: Record<string, string> = {
    queued: "等待发送",
    retry: "等待重试",
    retrying: "等待重试",
    sending: "发送中",
    available: "站内已可读",
    cancelled: "已取消",
    accepted: "渠道已接收",
    failed: "发送失败",
    suppressed: "未发送",
  };
  const statusTone = (status: string): "success" | "warning" | "danger" | "info" | "neutral" => {
    if (status === "available" || status === "accepted") return "success";
    if (status === "failed") return "danger";
    if (status === "retrying" || status === "retry") return "warning";
    if (status === "queued" || status === "sending") return "info";
    return "neutral";
  };
  const channelLabel = (ch: string) =>
    ch === "in-app"
      ? "站内"
      : ch === "email"
        ? "邮件"
        : ch === "webhook"
          ? "Webhook"
          : ch === "discord"
            ? "Discord"
            : ch === "telegram"
              ? "Telegram"
              : ch || "未知渠道";
  const reasons: Record<string, string> = {
    "channel delivery failed; verify destination, credentials and TLS, then test again":
      "请在“提醒与渠道”检查该渠道的目标地址、凭据和 TLS 设置。",
    "channel rate limited delivery; automatic retry is delayed":
      "渠道限制了发送频率。",
    "delivery attempts exhausted; receiver acceptance may be unknown":
      "请先检查接收方记录，再决定是否在“提醒与渠道”发送新的测试。",
    "recipient or validity is no longer eligible":
      "接收对象或有效期已不符合发送条件。请检查通知的接收对象与有效期。",
    "channel settings or authorization changed; create a new explicit test":
      "渠道设置或发送许可已变更。请在“提醒与渠道”检查设置，需要验证时另行发送测试。",
  };
  return (
    <Section variant="plain" title="通知发送记录" description="渠道接收不等于收件人已经阅读。" extra={
      <ActionButton variant="outline" pending={query.isFetching || query.isPaused} keepFocusableWhilePending
        aria-label="刷新记录" title="刷新记录" leadingIcon={<ReloadOutlined aria-hidden="true" />}
        onClick={() => void query.refetch({ cancelRefetch: false })} />
    }>
      {query.data !== undefined && (query.isPaused
        ? <p role="status">等待网络连接，恢复后将刷新记录。仍显示上次读取的记录。</p>
        : query.isFetching && <p role="status">正在刷新记录…</p>)}
      {query.error && query.data !== undefined && (
        <Notice tone="error">未能刷新发送记录，仍显示上次读取的记录。请重试刷新。</Notice>
      )}
      <QueryState
        loading={query.isPending} paused={query.isPaused} loadingLayout="table"
        error={query.data === undefined ? query.error : null}
        retry={() => query.refetch()}
      >
        {query.data?.length ? (
          <>
            <ResourceToolbar label="查找发送记录"
              search={<SearchField ref={searchInput} type="search" aria-label="搜索发送记录" placeholder="搜索已加载记录的标题" value={search}
                onValueChange={value => { setSearch(value); setPage(1); }} />}
              filters={<QuickFilters label="发送渠道" value={channel}
                onValueChange={value => { setChannel(value); setPage(1); }}
                options={[{ value: "all", label: "全部" }, { value: "in-app", label: "站内" }, { value: "email", label: "邮件" }, { value: "webhook", label: "Webhook" }, { value: "discord", label: "Discord" }, { value: "telegram", label: "Telegram" }]} />}
            />
            <DataTable
              rowKey={(r) => `${r.eventId}-${r.channel}`}
              rows={visibleDeliveries}
              page={page} onPageChange={setPage}
              summary={<ItemCount scope="loaded" total={query.data.length} unit="条记录" matched={searchTerm || channel !== "all" ? visibleDeliveries.length : undefined} />}
              className="[&_tbody_td]:align-top"
              columns={[
                {
                  title: "通知标题",
                  accessor: "title",
                  render: (title, r) => {
                    const chLabel = channelLabel(r.channel);
                    const knownStatus = Object.hasOwn(labels, r.status);
                    const retrying = r.status === "retrying" || r.status === "retry";
                    const waiting = r.status === "queued" || retrying;
                    // Terminal rows retain their last deadline; it is not a new retry.
                    const nextAttempt = waiting ? localDateLabel(r.nextAttemptAt) : "未设置";
                    const showReason = retrying || r.status === "failed" || r.status === "cancelled" || !knownStatus;
                    const recovery = showReason && r.lastError
                      ? Object.hasOwn(reasons, r.lastError)
                        ? reasons[r.lastError]
                        : knownStatus ? "原因尚未识别，请查看技术详情。" : undefined
                      : showReason && knownStatus ? "服务端未提供原因，请检查该通知与渠道的记录。" : undefined;
                    const coolingDown = waiting && !!r.channelCooldownUntil && Date.parse(r.channelCooldownUntil) > Date.now();
                    return (
                      <div className="min-w-48 max-w-md space-y-1.5 whitespace-normal wrap-anywhere">
                        <strong className="block font-medium">{title}</strong>
                        {waiting && (
                          <p className="text-xs text-muted-foreground">
                            {nextAttempt === "未设置"
                              ? "下次尝试时间未提供。"
                              : <>下次尝试不早于 <time dateTime={r.nextAttemptAt}>{nextAttempt}</time></>}
                          </p>
                        )}
                        {r.status === "failed" && <p className="text-xs text-muted-foreground">已停止自动重试。接收方是否已接收尚未确认。</p>}
                        {retrying && <p className="text-xs text-muted-foreground">接收方是否已接收尚未确认。</p>}
                        {r.status === "sending" && <p className="text-xs text-muted-foreground">接收结果尚未确认。</p>}
                        {r.status === "cancelled" && <p className="text-xs text-muted-foreground">已停止后续发送。</p>}
                        {!knownStatus && <p className="text-xs text-muted-foreground">请刷新记录并查看技术详情。</p>}
                        {coolingDown ? <p className="text-xs text-muted-foreground">渠道限流，等待恢复发送。</p> : recovery && <p className="text-xs text-muted-foreground">{recovery}</p>}
                        {(r.lastError || !knownStatus) && (
                          <details className="text-xs text-muted-foreground">
                            <summary
                              aria-label={`${title} 的${chLabel}发送技术详情`}
                              className="w-fit min-h-11 sm:min-h-9 cursor-pointer rounded-sm py-2 outline-none focus-visible:ring-2 focus-visible:ring-ring"
                            >技术详情</summary>
                            <dl className="space-y-1.5 pt-1">
                              <div><dt className="font-medium">服务端状态</dt><dd>{r.status || "未提供"}</dd></div>
                              {r.lastError && <div><dt className="font-medium">服务端原因</dt><dd>{r.lastError}</dd></div>}
                            </dl>
                          </details>
                        )}
                      </div>
                    );
                  },
                },
                {
                  title: "渠道",
                  render: (_, r) => (
                    <span className="text-sm text-muted-foreground">
                      {channelLabel(r.channel)}
                    </span>
                  ),
                },
                {
                  title: "状态",
                  render: (_, r) => {
                    const knownStatus = Object.hasOwn(labels, r.status);
                    return (
                      <StatusBadge tone={knownStatus ? statusTone(r.status) : "neutral"}>
                        {knownStatus ? labels[r.status] : "未知状态"}
                      </StatusBadge>
                    );
                  },
                },
                { title: "尝试次数", accessor: "attempts" },
                {
                  title: "创建时间",
                  render: (_, r) => localDateLabel(r.createdAt),
                },
              ]}
              empty={<EmptyState title="没有匹配的发送记录" action={<ActionButton variant="outline" onClick={resetFilters}>清除筛选</ActionButton>} />}
              minWidth={760}
            />
          </>
        ) : query.data ? (
          <EmptyState
            icon={<Send aria-hidden="true" />}
            title="暂无发送记录"
            description="触发站内提醒或外部渠道通知后，可在此检查投递结果与重试状态。"
          />
        ) : null}
      </QueryState>
    </Section>
  );
}
