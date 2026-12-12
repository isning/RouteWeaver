import { ResourceToolbar, SearchField, QuickFilters } from "@/ui-patterns/resource-toolbar";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { useConfirm } from "@/ui-patterns/confirmations";
import { AppField, AppForm, useForm } from "@/ui-patterns/form";
import { Notice } from "@/ui-patterns/notice";
import { PageNavigation } from "@/ui-patterns/page-navigation";
import { TaskDialog, TaskSheet } from "@/ui-patterns/task-overlays";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { KeyRound } from "lucide-react";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { toast } from "sonner";
import { ConnectionFields, normalizeConnection } from "./ConnectionFields";
import { list, post, request } from "./api";
import { EmptyState, ErrorNotice, QueryState } from "./components";
import { newID } from "./model";
import { useUnsavedChanges } from "./navigation";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { invalidateOutputInputs } from "./output-comparison";
import type {
  Connection,
  PlatformEntry,
  RouteRecord,
  Service,
  UserRecord,
} from "./types";
// Disambiguate only the authorized inventory, including literal names that
// would otherwise impersonate another option's accessible identity caption.
function authorizedRouteChoices(routes: RouteRecord[]) {
  const identities = new Map<string, Set<string>>();
  const identityCaptions = new Set<string>();
  for (const route of routes) {
    const ids = identities.get(route.name) ?? new Set<string>();
    ids.add(route.id);
    identities.set(route.name, ids);
    identityCaptions.add(`${route.name}，线路标识：${route.id}`);
  }
  return routes.map((route) => {
    const showIdentity = identities.get(route.name)!.size > 1 || identityCaptions.has(route.name);
    return {
      value: route.id,
      label: showIdentity ? <span>{route.name}<span className="block text-xs text-muted-foreground [overflow-wrap:anywhere]">线路标识：<code>{route.id}</code></span></span> : route.name,
      "aria-label": showIdentity ? `${route.name}，线路标识：${route.id}` : route.name,
      searchText: `${route.name} ${route.id}`,
    };
  });
}
interface Grant extends PlatformEntry {
  userId?: string;
  publishedRouteId?: string;
  subjectId?: string;
  deploymentId?: string;
  revoked?: boolean;
  connection?: Connection;
}
type UserEntriesProps = {
  user: UserRecord | null;
  routes: RouteRecord[];
  publishedRoutes?: {
    id: string;
    name: string;
  }[];
  services: Service[];
  onClose: () => void;
  allocationHref?: string;
};
export function UserEntries(props: UserEntriesProps) {
  const [surface, setSurface] = useState({
    user: props.user,
    open: !!props.user,
    generation: 0,
  });
  let current = surface;
  if (props.user && (!surface.open || props.user.id !== surface.user?.id)) {
    current = {
      user: props.user,
      open: true,
      generation: surface.generation + 1,
    };
    setSurface(current);
  } else if (props.user && props.user !== surface.user) {
    current = { ...surface, user: props.user };
    setSurface(current);
  } else if (!props.user && surface.open) {
    current = { ...surface, open: false };
    setSurface(current);
  }
  if (!current.user) return null;
  return (
    <UserEntryTask
      key={current.generation}
      {...props}
      user={props.user || current.user}
      open={current.open}
      onExited={() =>
        setSurface((latest) =>
          latest.generation === current.generation && !latest.open
            ? { ...latest, user: null }
            : latest,
        )
      }
    />
  );
}
function UserEntryTask({
  user,
  open,
  onExited,
  routes,
  publishedRoutes = [],
  onClose,
  allocationHref = "#published-routes",
}: {
  user: UserRecord;
  open: boolean;
  onExited: () => void;
  routes: RouteRecord[];
  publishedRoutes?: {
    id: string;
    name: string;
  }[];
  services: Service[];
  onClose: () => void;
  allocationHref?: string;
}) {
  const formId = useId();
  const active = useRef(open);
  active.current = open;
  useEffect(() => {
    active.current = open;
    return () => {
      active.current = false;
    };
  }, []);
  const client = useQueryClient();
  const confirm = useConfirm();
  const message = toast;
  const [page, setPage] = useState(1);
  const [editing, setEditing] = useState<Grant | null>(null);
  const [form] = useForm();
  const owner = useRef<object | null>(null);
  const revealController = useRef<AbortController | null>(null);
  const revealTrigger = useRef<HTMLElement | null>(null);
  const submitting = useRef<object | null>(null);
  const [revealing, setRevealing] = useState<Grant | null>(null);
  const [dirty, setDirty] = useState(false);
  const { confirm: confirmDiscard, confirming } = useDiscardConfirmation(
    `${user.id}:${editing?.id || ""}:${open}`,
  );
  const invalidate = () => {
    owner.current = null;
    revealController.current?.abort();
    revealController.current = null;
  };
  useLayoutEffect(() => {
    if (!open) invalidate();
    return invalidate;
  }, [open, user.id]);
  const [error, setError] = useState<Error | null>(null);
  const query = useQuery({
    queryKey: ["user-entries", user?.id],
    queryFn: () => list<Grant>(`/users/${user!.id}/entries`),
    enabled: open,
  });
  const [search, setSearch] = useState("");
  const [revocationFilter, setRevocationFilter] = useState("all");
  const searchInput = useRef<HTMLInputElement>(null);
  const routeName = (grant: Grant) => grant.publishedRouteId
    ? publishedRoutes.find(route => route.id === grant.publishedRouteId)?.name || grant.publishedRouteId
    : routes.find(route => route.id === grant.routeId)?.name || grant.routeId;
  const term = search.trim().toLowerCase();
  const matchingEntries = (query.data || []).filter(grant =>
    (revocationFilter === "all" || (revocationFilter === "revoked" ? !!grant.revoked : !grant.revoked)) &&
    [grant.name, routeName(grant)].some(value => value.toLowerCase().includes(term)));
  const clearFilters = () => { setSearch(""); setRevocationFilter("all"); setPage(1); searchInput.current?.focus(); };
  const pageCount = Math.max(1, Math.ceil(matchingEntries.length / 10));
  const visiblePage = Math.min(page, pageCount);
  useEffect(
    () => setPage((current) => Math.min(current, pageCount)),
    [pageCount],
  );
  const policy = useQuery({
    queryKey: ["effective-policy", user.id],
    queryFn: () => request<unknown>(`/users/${user.id}/effective-policy`),
    // Validate every observed value, including data seeded by other cache observers.
    select: (value: unknown): string[] => {
      if (!value || typeof value !== "object" || Array.isArray(value))
        throw new Error("无法读取此用户的授权线路，请重试。");
      const record = value as Record<string, unknown>;
      if (
        record.userId !== user.id ||
        !Array.isArray(record.routeIds) ||
        !record.routeIds.every((id) => typeof id === "string" && id.trim() !== "")
      )
        throw new Error("无法读取此用户的授权线路，请重试。");
      return record.routeIds;
    },
    enabled: open,
  });
  const permitted = new Set(policy.isError ? [] : policy.data || []);
  const save = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    onSettled: (_data, _error, { task }) => {
      invalidateOutputInputs(client);
      if (submitting.current === task) submitting.current = null;
    },
    mutationFn: ({ value, id }: { value: Grant; id: string; task: object }) =>
      post(`/users/${user.id}/entries`, {
        id,
        name: value.name,
        routeId: value.routeId,
        credentialVersion: value.credentialVersion,
        connection: normalizeConnection(value.connection!),
      }),
    onSuccess: (_data, { task }) => {
      client.invalidateQueries({ queryKey: ["user-entries", user?.id] });
      if (!active.current || owner.current !== task) return;
      invalidate();
      setDirty(false);
      setEditing(null);
      form.resetFields();
      message.success("平台入口已保存");
    },
  });
  const rotate = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    onSettled: () => invalidateOutputInputs(client),
    mutationFn: (entry: Grant) =>
      post(`/published-routes/${entry.publishedRouteId}/principals`, {
        accountId: user!.id,
        entryId: entry.id,
        credentialVersion: newID("credential"),
      }),
    onSuccess: () => {
      client.invalidateQueries({ queryKey: ["user-entries", user?.id] });
      client.invalidateQueries({ queryKey: ["infrastructure"] });
      if (active.current) message.success("新凭据已准备");
    },
    onError: (failure) => {
      if (active.current) setError(failure);
    },
  });
  const revoke = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    onSettled: () => invalidateOutputInputs(client),
    mutationFn: (id: string) =>
      request<{ deploymentRequired?: boolean }>(`/users/${user!.id}/entries/${id}`, { method: "DELETE" }),
    onSuccess: (result) => {
      client.invalidateQueries({ queryKey: ["user-entries", user?.id] });
      if (result?.deploymentRequired) client.invalidateQueries({ queryKey: ["infrastructure"] });
      if (active.current) message.success(result?.deploymentRequired ? "已停止订阅交付，请应用配置以撤销节点凭据" : "已停止此入口的订阅交付");
    },
    onError: (failure) => {
      if (active.current) setError(failure);
    },
  });
  const pending = save.isPending || rotate.isPending || revoke.isPending;
  useUnsavedChanges(open && (dirty || save.isPending));
  const clearEditor = () => {
    invalidate();
    setRevealing(null);
    setEditing(null);
    setDirty(false);
    if (editing) form.resetFields();
    save.reset();
  };
  const discardThen = (next: () => void) => {
    if (!active.current || save.isPending || submitting.current || confirming)
      return;
    if (!dirty) return next();
    confirmDiscard(
      {
        title: "放弃未保存的入口修改？",
        description: "当前入口修改尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => {
        if (active.current) next();
      },
    );
  };
  const closeEditor = () => discardThen(clearEditor);
  const closeSheet = () =>
    discardThen(() => {
      clearEditor();
      onClose();
    });
  const beginEdit = async (value?: Grant) => {
    invalidate();
    const task = {};
    owner.current = task;
    const controller = new AbortController();
    revealController.current = controller;
    setError(null);
    setEditing(null);
    if (editing) form.resetFields();
    save.reset();
    setDirty(false);
    setRevealing(value && !value.revoked ? value : null);
    revealTrigger.current =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    try {
      const full =
        value && !value.revoked
          ? await request<Grant>(
              `/users/${user.id}/entries/${value.id}/reveal`,
              { signal: controller.signal },
            )
          : {
              id: value?.id || newID("entry"),
              name: value?.name || "",
              routeId: value?.routeId || "",
              credentialVersion: newID("credential"),
              status: "",
              revoked: value?.revoked,
              connection: { protocol: "socks", host: "", port: 1080 },
            };
      if (!active.current || owner.current !== task) return;
      form.resetFields();
      form.setFieldsValue(full);
      setEditing(full);
      save.reset();
    } catch (e) {
      if (active.current && owner.current === task) setError(e as Error);
    } finally {
      if (owner.current === task) {
        setRevealing(null);
        revealController.current = null;
      }
    }
  };
  const edit = (value?: Grant) => {
    if (pending) return;
    discardThen(() => {
      void beginEdit(value);
    });
  };
  return (
    <TaskSheet
      title={user ? `${user.name} 的平台入口` : "平台入口"}
      open={open}
      onOpenChange={(next) => {
        if (!next) closeSheet();
      }}
      onReady={() =>
        ((visible) => {
          if (!visible && !open) onExited();
        })(true)
      }
      onClosed={() => {
        ((visible) => {
          if (!visible && !open) onExited();
        })(false);
      }}
      size="xl"
      footer={
        <ActionButton variant="default" asChild>
          <a
            href={!open || pending ? undefined : allocationHref}
            aria-disabled={!open || pending}
            tabIndex={!open || pending ? -1 : undefined}
            onClick={(event) => {
              if (!open || pending) {
                event.preventDefault();
                return;
              }
              event.preventDefault();
              discardThen(() => {
                clearEditor();
                onClose();
                window.location.assign(allocationHref);
              });
            }}
          >
            从公开线路分配
          </a>
        </ActionButton>
      }
    >
      <div inert={!open}>
        {!editing && <ErrorNotice error={error} />}
        {revealing && (
          <Notice tone="info" title={`正在读取「${revealing.name}」的入口凭据`}>
            <ActionButton
              variant="outline"
              onClick={() => {
                const trigger = revealTrigger.current;
                clearEditor();
                if (active.current) (trigger?.isConnected ? trigger : searchInput.current)?.focus();
              }}
            >
              取消读取
            </ActionButton>
          </Notice>
        )}
        <QueryState
          loading={open && (query.isPending || policy.isPending)} paused={query.isPaused || policy.isPaused} loadingLayout="table"
          error={query.error || policy.error}
          retry={() => {
            if (!active.current) return;
            query.refetch();
            policy.refetch();
          }}
        >
          {!query.data?.length ? (
            <EmptyState
              icon={<KeyRound aria-hidden="true" />}
              title="暂无已分配的公开入口"
              description="为用户分配公开线路或手动添加入口后，可在此查看、轮换或撤销连接凭据。"
            />
          ) : (
            <>
              {/* Keep this parent-sheet count non-live: a live region would
                  exempt its dialog from hideOthers while the credential editor is open. */}
              <ResourceToolbar label="查找平台入口" search={<SearchField ref={searchInput} type="search" aria-label="搜索平台入口" placeholder="搜索入口或线路名称" value={search} onValueChange={value => { setSearch(value); setPage(1); }} />}
                filters={<QuickFilters label="入口撤销状态" value={revocationFilter} onValueChange={value => { setRevocationFilter(value); setPage(1); }} options={[
                  { value: "all", label: "全部" }, { value: "available", label: "未撤销" }, { value: "revoked", label: "已撤销" },
                ]} />}
                summary={<span className="inline-flex flex-wrap gap-x-4 gap-y-1 text-sm text-muted-foreground">
                  {(term || revocationFilter !== "all") && <span>找到 {matchingEntries.length} 个平台入口</span>}
                  <span>共 {query.data.length} 个平台入口</span>
                </span>} />
              {!matchingEntries.length && <EmptyState title="没有匹配的平台入口" action={<ActionButton variant="outline" onClick={clearFilters}>清除筛选</ActionButton>} />}
              <ul className="user-entry-list space-y-3">
                {matchingEntries
                  .slice((visiblePage - 1) * 10, visiblePage * 10)
                  .map((g) => (
                    <li
                      key={g.id}
                      aria-label={g.name}
                      className="user-entry-row flex flex-wrap items-start justify-between gap-4 rounded-lg border p-4"
                    >
                      <div className="user-entry-info min-w-0 flex-1 basis-48 space-y-2 [overflow-wrap:anywhere]">
                        <h3 className="text-sm font-medium">{g.name}</h3>
                        <div className="user-entry-line flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
                          {routeName(g)}
                        </div>
                        <Badge variant="secondary">
                          {g.revoked
                            ? "已撤销"
                            : g.status === "effective"
                              ? "已确认生效"
                              : g.publishedRouteId
                                ? "尚未确认生效"
                                : "已配置"}
                        </Badge>
                      </div>
                      <div className="user-entry-actions flex flex-wrap items-center gap-2 sm:justify-end">
                        {!g.revoked &&
                          g.publishedRouteId &&
                          g.status !== "effective" && (
                            <ActionButton variant="default" asChild>
                              <a
                                href={
                                  !open || pending
                                    ? undefined
                                    : g.publishedRouteId.startsWith("path_") ||
                                        g.deploymentId?.startsWith("path_") ||
                                        g.deploymentId?.startsWith("instdeploy_")
                                      ? `#published-routes?line=${encodeURIComponent(g.publishedRouteId)}`
                                      : `#routes?${g.deploymentId ? `deployment=${encodeURIComponent(g.deploymentId)}&` : ""}line=${encodeURIComponent(g.publishedRouteId)}&user=${encodeURIComponent(user!.id)}`
                                }
                                aria-disabled={!open || pending}
                                tabIndex={!open || pending ? -1 : undefined}
                                onClick={(event) => {
                                  if (!open || pending) {
                                    event.preventDefault();
                                    return;
                                  }
                                  event.preventDefault();
                                  const href = event.currentTarget.href;
                                  discardThen(() => {
                                    clearEditor();
                                    onClose();
                                    window.location.assign(href);
                                  });
                                }}
                              >
                                检查并应用路径
                              </a>
                            </ActionButton>
                          )}
                        <div className={"flex flex-wrap items-center gap-2"}>
                          {g.publishedRouteId ? (
                            <ActionButton
                              disabled={!open || pending}
                              aria-label={
                                g.revoked
                                  ? "\u91CD\u65B0\u5206\u914D"
                                  : "\u8F6E\u6362\u51ED\u636E"
                              }
                              aria-busy={
                                rotate.isPending &&
                                rotate.variables?.id === g.id
                              }
                              pending={
                                rotate.isPending &&
                                rotate.variables?.id === g.id
                              }
                              variant="outline"
                              onClick={() =>
                                confirm({
                                  title: g.revoked
                                    ? `为「${g.name}」重新分配独立凭据？`
                                    : `轮换「${g.name}」的入口凭据？`,
                                  description: (
                                    <div className="space-y-2">
                                      <p>用户：{user?.name}；公开线路：{publishedRoutes.find((r) => r.id === g.publishedRouteId)?.name || g.publishedRouteId}。</p>
                                      <p>轮换后会生成新版本凭据；需要重新检查并应用服务器路径，确认生效后才能下发新订阅。旧订阅中的凭据将无法继续使用。</p>
                                    </div>
                                  ),
                                  confirmLabel:
                                    "\u51C6\u5907\u65B0\u51ED\u636E",
                                  cancelLabel: "\u53D6\u6D88",
                                  destructive: false,
                                  onConfirm: () => {
                                    if (active.current)
                                      void rotate
                                        .mutateAsync(g)
                                        .catch(() => undefined);
                                  },
                                })
                              }
                            >
                              {g.revoked
                                ? "\u91CD\u65B0\u5206\u914D"
                                : "\u8F6E\u6362\u51ED\u636E"}
                            </ActionButton>
                          ) : (
                            <ActionButton
                              disabled={!open || pending}
                              onClick={() => edit(g)}
                              variant="outline"
                            >
                              {g.revoked ? "重新分配" : "编辑"}
                            </ActionButton>
                          )}
                          {!g.revoked && (
                            <ActionButton
                              disabled={!open || pending}
                              variant="destructive"
                              onClick={() =>
                                confirm({
                                  title: `停止交付「${g.name}」？`,
                                  description: g.staticPrincipal ? (
                                    <div className="space-y-1.5">
                                      <p>订阅将停止交付。</p>
                                      <p>请应用新的核心配置，让节点停止接受已下载的 UUID。</p>
                                    </div>
                                  ) : g.publishedRouteId ? (
                                    <div className="space-y-2">
                                      <p>暂停后将阻止相关平台订阅继续交付，并按受管核心规则限制访问：</p>
                                      <ul className="list-disc space-y-1 pl-4">
                                        <li>此托管入口将拒绝新连接与续期；已有连接可能在续期被拒绝或租约到期时结束。</li>
                                        <li>无需重新发布订阅或重启核心。</li>
                                      </ul>
                                    </div>
                                  ) : (
                                    <div className="space-y-1.5">
                                      <p>将阻止相关平台订阅继续交付。</p>
                                      <p>已下载的凭据不会因此从节点撤销。</p>
                                    </div>
                                  ),
                                  confirmLabel: "\u505C\u6B62\u4EA4\u4ED8",
                                  cancelLabel: "\u4FDD\u7559",
                                  destructive: true,
                                  onConfirm: () => {
                                    if (active.current)
                                      void revoke
                                        .mutateAsync(g.id)
                                        .catch(() => undefined);
                                  },
                                })
                              }
                            >
                              停止交付
                            </ActionButton>
                          )}
                        </div>
                      </div>
                    </li>
                  ))}
              </ul>
              {matchingEntries.length > 10 && (
                <PageNavigation
                  pageSize={10}
                  total={matchingEntries.length}
                  page={visiblePage}
                  onPageChange={setPage}
                />
              )}
            </>
          )}
        </QueryState>
      </div>
      <TaskDialog
        returnFocusFallback={() => searchInput.current}
        title={
          editing?.revoked
            ? `重新分配 ${editing.name}`
            : editing?.name
              ? `编辑 ${editing.name}`
              : "分配平台入口"
        }
        open={open && !!editing}
        footer={
          <div className="w-full space-y-3">
            <Notice tone="info" title="添加已准备好的公开连接">
              {"请填写已为该用户预先分配好的入口凭据；实际运行状态需前往对应核心实例页面核实。"}
            </Notice>
            <div className="flex flex-wrap items-center justify-end gap-2">
              <ActionButton onClick={closeEditor} variant="outline">
                取消
              </ActionButton>
              <ActionButton
                type="submit"
                form={formId}
                pending={save.isPending}
                variant="default"
              >
                保存入口
              </ActionButton>
            </div>
          </div>
        }
        onOpenChange={(next) => {
          if (!next) closeEditor();
        }}
        size="lg"
        scrollMode="auto"
        bodyProps={{ className: "space-y-5" }}
        pending={save.isPending}
      >
        <AppForm
          id={formId}
          form={form}
          disabled={save.isPending}
          onValuesChange={() => setDirty(true)}
          onFinish={(v) => {
            const task = owner.current;
            if (!active.current || !editing || !task || submitting.current)
              return;
            if (policy.isPending || policy.isError) {
              setError(new Error("授权线路尚未读取成功，请重试后保存。"));
              return;
            }
            if (!permitted.has(v.routeId)) {
              setError(new Error("此线路不在当前授权中，请重新选择授权线路。"));
              return;
            }
            if (!routes.some((route) => route.id === v.routeId)) {
              setError(new Error("当前线路列表中没有此线路，请刷新列表后重试。"));
              return;
            }
            setError(null);
            submitting.current = task;
            save.mutate({
              value: {
                ...v,
                credentialVersion:
                  v.credentialVersion ||
                  form.getFieldValue("credentialVersion"),
              },
              id: editing.id,
              task,
            });
          }}
        >
          <ErrorNotice error={save.error || error} />
          {editing?.revoked && (
            <Notice tone="info" title="填写新连接凭据">
              <p>已撤销的旧凭据不会恢复使用，请填写为该用户新准备的连接信息。</p>
              <p>保存后将启用新版本凭据，旧凭据仍无法用于订阅下发。</p>
            </Notice>
          )}
          <AppField name="name" label="入口名称" rules={[{ required: true }]}>
            <Input placeholder="例如：伦敦入口" />
          </AppField>
          {policy.isError ? (
            <Notice
              tone="error"
              title="无法读取授权线路"
              action={
                <ActionButton variant="outline" onClick={() => void policy.refetch()}>
                  重试
                </ActionButton>
              }
            >
              {policy.error.message}
            </Notice>
          ) : policy.data?.length === 0 ? (
            <Notice tone="info" title="此用户当前没有授权线路。" />
          ) : null}
          <AppField
            name="routeId"
            label="授权线路"
            rules={[{ required: true }]}
            trigger="onValueChange"
          >
            <ChoiceSelect
              options={authorizedRouteChoices(routes.filter((r) => permitted.has(r.id)))}
            />
          </AppField>
          <ConnectionFields sectioned />

          <Accordion type="multiple" defaultValue={[]} className="w-full">
            {[
              {
                key: "version",
                label: "\u51ED\u636E\u7248\u672C",
                children: (
                  <>
                    <AppField
                      name="credentialVersion"
                      label="版本标识"
                      rules={[{ required: true }]}
                    >
                      <Input />
                    </AppField>
                    <p className="muted text-sm text-muted-foreground">
                      更换连接凭据时必须使用新版本。撤销过的版本不能恢复旧订阅。
                    </p>
                    <ActionButton
                      onClick={() => {
                        form.setFieldValue(
                          "credentialVersion",
                          newID("credential"),
                        );
                        setDirty(true);
                      }}
                      variant="outline"
                    >
                      生成新版本标识
                    </ActionButton>
                  </>
                ),
              },
            ].map((item) => (
              <AccordionItem key={String(item.key)} value={String(item.key)}>
                <AccordionTrigger>{item.label}</AccordionTrigger>
                <AccordionContent>
                  <div className="space-y-4">{item.children}</div>
                </AccordionContent>
              </AccordionItem>
            ))}
          </Accordion>
        </AppForm>
      </TaskDialog>
    </TaskSheet>
  );
}
