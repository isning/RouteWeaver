import {
  ChevronDown,
  KeyRound,
  Plus as PlusOutlined,
  RotateCw,
  ShieldCheck,
  UserPlus as UserAddOutlined,
} from "lucide-react";
import {
  useCallback,
  useId,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
} from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Badge } from "@/components/ui/badge";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Tabs, TabsContent, TabsTrigger } from "@/components/ui/tabs";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { useConfirm } from "@/ui-patterns/confirmations";
import { AppField, AppForm, useForm } from "@/ui-patterns/form";
import { Notice } from "@/ui-patterns/notice";
import { PasswordInput } from "@/ui-patterns/password-input";
import {
  ResourceToolbar,
  SearchField,
  ToolbarFilter,
} from "@/ui-patterns/resource-toolbar";
import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { UserGroups } from "./AccessPolicy";
import type { UserGroup } from "./access-policy-model";
import {
  AccountSecurityDialog,
  accountDisplayNameRule,
  accountPasswordRule,
  accountSecurityError,
  accountUsernameRule,
  type AdminSecurityActionKind,
} from "./AccountSecurity";
import {
  AdminRowMenu,
  BatchUserEditor,
  EntityEditor,
  InviteUser,
} from "./Admin";
import { APIError, list, loadState, post } from "./api";
import {
  EmptyState,
  ErrorNotice,
  PageHeader,
  QueryState,
  Section,
  Status,
  StatusBadge,
} from "./components";
import { DataTable, TableRowActions } from "./DataTable";
import { bytesLabel, dateLabel } from "./model";
import { useUnsavedChanges } from "./navigation";
import {
  SecurityRecoveryNotice,
  useSecurityRecovery,
} from "./SecurityRecovery";
import { useOptionalSessionAccess } from "./SessionBoundary";
import type { AdminAccount, Service, State, UserRecord } from "./types";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { UserEntries } from "./UserEntries";
import { UserPolicyEditor } from "./UserPolicyEditor";

type MergedDirectoryRow = {
  id: string;
  name: string;
  user: UserRecord | null;
  account: AdminAccount | null;
};

type RoleFilter = "all" | "admin" | "user" | "quota-only" | "restricted";

export function UsersPage() {
  const sessionAccess = useOptionalSessionAccess();
  const session = sessionAccess?.snapshot.session ?? null;
  const actor = session?.user ?? null;
  const recovery = useSecurityRecovery(actor?.id ?? "admin");
  const confirm = useConfirm();
  const client = useQueryClient();

  const [activeTab, setActiveTab] = useState<"members" | "groups">("members");
  const [search, setSearch] = useState("");
  const [roleFilter, setRoleFilter] = useState<RoleFilter>("all");
  const [inventoryPage, setInventoryPage] = useState(1);
  const filterId = useId();

  const inventorySearch = useRef<HTMLInputElement>(null);
  const refreshActionRef = useRef<HTMLButtonElement>(null);
  const createActionRef = useRef<HTMLButtonElement>(null);
  const rowIdentityRefs = useRef(new Map<string, HTMLElement>());

  const [entity, setEntity] = useState<{
    kind: "nodes" | "users";
    value: UserRecord | null;
  } | null>(null);
  const [createAccountOpen, setCreateAccountOpen] = useState(false);
  const [invite, setInvite] = useState({ key: 0, open: false });
  const [batchUsersOpen, setBatchUsersOpen] = useState(false);
  const [selectedUserIds, setSelectedUserIds] = useState<string[]>([]);
  const [entryUser, setEntryUser] = useState<UserRecord | null>(null);
  const [entitlementUser, setEntitlementUser] = useState<UserRecord | null>(
    null,
  );
  const [securityModal, setSecurityModal] = useState<{
    target: AdminAccount;
    initialAction?: AdminSecurityActionKind;
  } | null>(null);
  const [actionError, setActionError] = useState<Error | null>(null);
  const [manualRefreshing, setManualRefreshing] = useState(false);

  const query = useQuery({
    queryKey: ["admin-state"],
    queryFn: async () => {
      const [state, services, publishedRoutes] = await Promise.all([
        loadState(),
        list<Service>("/services"),
        list<{
          id: string;
          name: string;
          status: string;
        }>("/published-routes"),
      ]);
      return { ...state, services, publishedRoutes };
    },
  });

  const accountsQuery = useQuery({
    queryKey: ["security-accounts"],
    enabled: Boolean(session),
    queryFn: async () => {
      try {
        const accounts = await list<AdminAccount>("/admin/accounts");
        return { available: true, accounts };
      } catch (err) {
        if (
          err instanceof APIError &&
          err.status === 403 &&
          err.message === "local browser session required"
        ) {
          return { available: false, accounts: [] as AdminAccount[] };
        }
        throw err;
      }
    },
  });

  const groupsQuery = useQuery({
    queryKey: ["user-groups"],
    enabled: Boolean(query.data?.users?.length),
    queryFn: () => list<UserGroup>("/user-groups"),
  });

  const purgeQuotaUser = useMutation({
    mutationFn: (id: string) =>
      post<{ id: string; deleted: boolean }>(
        `/admin/users/${encodeURIComponent(id)}/purge`,
        {},
      ),
    onSuccess: (_res, deletedId) => {
      setActionError(null);
      client.setQueryData(["admin-state"], (prev: unknown) => {
        if (prev && typeof prev === "object" && "users" in prev) {
          const record = prev as { users?: UserRecord[] };
          return {
            ...record,
            users: (record.users || []).filter((item) => item.id !== deletedId),
          };
        }
        return prev;
      });
      void client.invalidateQueries({ queryKey: ["admin-state"] });
      void client.invalidateQueries({ queryKey: ["security-accounts"] });
      void client.invalidateQueries({ queryKey: ["admin-state-users"] });
      void client.invalidateQueries({ queryKey: ["user-groups"] });
      void client.invalidateQueries({ queryKey: ["announcement-users"] });
      if (entitlementUser?.id === deletedId) setEntitlementUser(null);
      if (entryUser?.id === deletedId) setEntryUser(null);
      toast.success("用户及关联数据已彻底删除");
    },
    onError: (err) => setActionError(accountSecurityError(err)),
  });

  const data = query.data;
  const usersInventoryKnown = data !== undefined;
  const usersInventoryReady =
    query.isSuccess &&
    query.fetchStatus === "idle" &&
    (!session || (!accountsQuery.isPending && !accountsQuery.isError));

  const restoreUsersSearch = useRef(false);
  const usersRetryRef = useCallback((button: HTMLButtonElement | null) => {
    if (!button) return;
    return () => {
      restoreUsersSearch.current = button.ownerDocument.activeElement === button;
    };
  }, []);
  useLayoutEffect(() => {
    const restore = restoreUsersSearch.current;
    restoreUsersSearch.current = false;
    const target = inventorySearch.current ?? createActionRef.current;
    if (
      restore &&
      usersInventoryReady &&
      target?.isConnected &&
      target.ownerDocument.activeElement === target.ownerDocument.body &&
      !target.closest('[inert], [hidden], [aria-hidden="true"]')
    )
      target.focus();
  });

  const usersReadAuthority = useRef(false);
  usersReadAuthority.current = query.isSuccess && query.fetchStatus === "idle";
  const openUserTask = (open: () => void) => {
    if (usersReadAuthority.current) open();
  };

  const users = data?.users || [];
  const routes = data?.routes || [];
  const accountsAvailable = Boolean(
    session && accountsQuery.data?.available !== false,
  );
  const accounts = accountsQuery.data?.accounts || [];

  const groupsByUser = useMemo(() => {
    const map = new Map<string, UserGroup[]>();
    for (const group of groupsQuery.data || []) {
      for (const memberId of group.memberIds || []) {
        const listForUser = map.get(memberId) || [];
        listForUser.push(group);
        map.set(memberId, listForUser);
      }
    }
    return map;
  }, [groupsQuery.data]);

  const serviceById = useMemo(() => {
    const map = new Map<string, Service>();
    for (const svc of data?.services || []) {
      map.set(svc.id, svc);
    }
    return map;
  }, [data?.services]);

  const userIdSet = useMemo(() => new Set(users.map((u) => u.id)), [users]);
  const activeSelectedUserIds = useMemo(
    () => selectedUserIds.filter((id) => userIdSet.has(id)),
    [selectedUserIds, userIdSet],
  );

  const mergedRows = useMemo<MergedDirectoryRow[]>(() => {
    const accountById = new Map<string, AdminAccount>();
    for (const acct of accounts) accountById.set(acct.id, acct);
    const seen = new Set<string>();
    const rows: MergedDirectoryRow[] = [];
    for (const u of users) {
      const acct = accountById.get(u.id) || null;
      seen.add(u.id);
      rows.push({
        id: u.id,
        name: acct?.name || u.name,
        user: u,
        account: acct,
      });
    }
    for (const acct of accounts) {
      if (seen.has(acct.id)) continue;
      rows.push({
        id: acct.id,
        name: acct.name,
        user: null,
        account: acct,
      });
    }
    return rows;
  }, [accounts, users]);

  const searchTerm = search.trim().toLowerCase();
  const visibleRows = useMemo(() => {
    return mergedRows.filter((row) => {
      if (roleFilter === "admin" && row.account?.role !== "admin") return false;
      if (roleFilter === "user" && row.account?.role !== "user") return false;
      if (roleFilter === "quota-only" && row.account !== null) return false;
      if (
        roleFilter === "restricted" &&
        !row.account?.disabled &&
        !row.account?.retired &&
        !row.account?.passwordChangeRequired &&
        (row.user ? row.user.enabled : true)
      )
        return false;
      if (!searchTerm) return true;
      return [row.name, row.account?.username, row.user?.name, row.id].some(
        (v) => v?.toLowerCase().includes(searchTerm),
      );
    });
  }, [mergedRows, roleFilter, searchTerm]);

  useLayoutEffect(() => {
    setInventoryPage((current) =>
      Math.min(current, Math.max(1, Math.ceil(visibleRows.length / 10))),
    );
  }, [visibleRows.length]);

  const clearSearch = () => {
    setSearch("");
    setRoleFilter("all");
    setInventoryPage(1);
    inventorySearch.current?.focus();
  };

  const refreshAll = () => {
    setManualRefreshing(true);
    const tasks: Promise<unknown>[] = [query.refetch({ cancelRefetch: false })];
    if (session) tasks.push(accountsQuery.refetch({ cancelRefetch: false }));
    if (data !== undefined) tasks.push(groupsQuery.refetch({ cancelRefetch: false }));
    void Promise.allSettled(tasks).finally(() => setManualRefreshing(false));
  };

  const confirmPurgeQuotaUser = (targetUser: UserRecord) => {
    confirm({
      title: `彻底删除用户「${targetUser.name}」？`,
      description:
        "将同时清理该用户的流量配额、服务授权、用户组归属、平台入口与受管节点凭据，不保留任何残留记录。此操作不可撤销。",
      confirmLabel: "彻底删除",
      cancelLabel: "取消",
      destructive: true,
      returnFocusOnSuccess: () =>
        inventorySearch.current ??
        refreshActionRef.current ??
        createActionRef.current,
      onConfirm: async () => {
        await purgeQuotaUser.mutateAsync(targetUser.id);
      },
    });
  };

  const isFiltered = Boolean(searchTerm) || roleFilter !== "all";
  const showToolbar =
    isFiltered || mergedRows.length > 0 || !usersInventoryReady;

  return (
    <>
      <div className="min-w-0 space-y-6">
        <PageHeader
          title="用户管理"
          action={
            activeTab === "members" ? (
              <div className="flex flex-wrap items-center gap-2">
                {data !== undefined && (
                  <ActionButton
                    ref={refreshActionRef}
                    className="scroll-m-1"
                    onClick={refreshAll}
                    pending={manualRefreshing || query.isPaused}
                    keepFocusableWhilePending
                    variant="outline"
                    aria-label="刷新用户"
                    title="刷新用户"
                    leadingIcon={<RotateCw aria-hidden="true" />}
                  />
                )}
                <ActionButton
                  leadingIcon={<UserAddOutlined aria-hidden="true" />}
                  onClick={() =>
                    setInvite((task) => ({ key: task.key + 1, open: true }))
                  }
                  variant="outline"
                >
                  邀请用户
                </ActionButton>
                {accountsAvailable ? (
                  <>
                    <DropdownMenu>
                      <DropdownMenuTrigger asChild>
                        <ActionButton variant="outline">
                          更多操作
                          <ChevronDown className="ml-1 size-3.5" aria-hidden="true" />
                        </ActionButton>
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuItem
                          onSelect={() =>
                            setEntity({ kind: "users", value: null })
                          }
                        >
                          添加用户（仅配额主体）
                        </DropdownMenuItem>
                        <DropdownMenuItem
                          disabled={
                            !usersReadAuthority.current || users.length < 2
                          }
                          onSelect={() => setBatchUsersOpen(true)}
                        >
                          批量编辑用户
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                    <ActionButton
                      ref={createActionRef}
                      leadingIcon={<KeyRound aria-hidden="true" />}
                      disabled={recovery.blocked || !actor}
                      onClick={() => setCreateAccountOpen(true)}
                      variant="default"
                    >
                      新建账号
                    </ActionButton>
                  </>
                ) : (
                  <>
                    <ActionButton
                      variant="outline"
                      disabled={!usersReadAuthority.current || users.length < 2}
                      onClick={() => setBatchUsersOpen(true)}
                    >
                      批量编辑用户
                    </ActionButton>
                    <ActionButton
                      ref={createActionRef}
                      leadingIcon={<PlusOutlined aria-hidden="true" />}
                      onClick={() => setEntity({ kind: "users", value: null })}
                      variant="default"
                    >
                      添加用户
                    </ActionButton>
                  </>
                )}
              </div>
            ) : undefined
          }
        />

        {actor && <SecurityRecoveryNotice recovery={recovery} />}
        <ErrorNotice error={actionError} />
        {session &&
          accountsQuery.isError &&
          (users.length > 0 || accountsQuery.data !== undefined) && (
            <Notice
              tone="error"
              title="暂时无法加载登录账号信息"
              action={
                <ActionButton
                  onClick={() =>
                    void accountsQuery.refetch({ cancelRefetch: false })
                  }
                  pending={accountsQuery.isFetching || accountsQuery.isPaused}
                  keepFocusableWhilePending
                  variant="outline"
                >
                  重试
                </ActionButton>
              }
            >
              <p>{accountSecurityError(accountsQuery.error)?.message}</p>
            </Notice>
          )}

        <Tabs
          value={activeTab}
          onValueChange={(value) => {
            if (value === "members" || value === "groups") setActiveTab(value);
          }}
          className="space-y-5"
        >
          <div className="border-b">
            <ScrollableTabsList
              aria-label="用户管理分类"
              variant="line"
              className="gap-2.5 px-0 sm:gap-5"
            >
              <TabsTrigger value="members">用户与账号</TabsTrigger>
              <TabsTrigger value="groups">用户组</TabsTrigger>
            </ScrollableTabsList>
          </div>

          <TabsContent value="members" className="mt-0 space-y-5">
            {usersInventoryKnown && query.isError && (
              <Notice
                tone="error"
                title="暂时无法加载用户"
                action={
                  <ActionButton
                    ref={usersRetryRef}
                    onClick={() => void query.refetch({ cancelRefetch: false })}
                    pending={query.isFetching || query.isPaused}
                    keepFocusableWhilePending
                    variant="outline"
                  >
                    重试用户列表
                  </ActionButton>
                }
              >
                <p>{query.error.message}</p>
                <p>当前显示为上次缓存的用户列表，请重试后再操作。</p>
              </Notice>
            )}
            {usersInventoryKnown && (query.isFetching || query.isPaused) && (
              <p role="status" className="text-sm text-muted-foreground">
                {query.isPaused ? "等待网络连接后刷新用户。" : "正在刷新用户…"}
              </p>
            )}

            <QueryState
              loading={
                query.isPending ||
                (Boolean(session) &&
                  users.length === 0 &&
                  accountsQuery.isPending)
              }
              paused={
                query.isPaused ||
                (Boolean(session) &&
                  users.length === 0 &&
                  accountsQuery.isPaused)
              }
              loadingLayout="table"
              error={
                (usersInventoryKnown ? null : query.error) ||
                (Boolean(session) &&
                users.length === 0 &&
                accountsQuery.data === undefined
                  ? accountSecurityError(accountsQuery.error)
                  : null)
              }
              retry={() => {
                if (query.isError) void query.refetch();
                if (session && accountsQuery.isError)
                  void accountsQuery.refetch();
              }}
            >
              {data && (
                <Section variant="plain">
                  {showToolbar && (
                    <ResourceToolbar
                      label="查找用户"
                      search={
                        <SearchField
                          ref={inventorySearch}
                          placeholder="搜索显示名称、登录用户名或标识"
                          value={search}
                          onValueChange={(value) => {
                            setSearch(value);
                            setInventoryPage(1);
                          }}
                          aria-label="搜索用户"
                        />
                      }
                      filters={
                        accountsAvailable ? (
                          <ToolbarFilter
                            label="账号类型"
                            controlId={filterId}
                          >
                            <ChoiceSelect
                              id={filterId}
                              aria-label="筛选账号类型"
                              searchable={false}
                              value={roleFilter}
                              options={[
                                { value: "all", label: "全部成员" },
                                { value: "admin", label: "管理员" },
                                { value: "user", label: "个人账号" },
                                { value: "quota-only", label: "仅配额主体" },
                                { value: "restricted", label: "受限 / 已停用" },
                              ]}
                              onValueChange={(next) => {
                                if (next) {
                                  setRoleFilter(next as RoleFilter);
                                  setInventoryPage(1);
                                }
                              }}
                            />
                          </ToolbarFilter>
                        ) : undefined
                      }
                    />
                  )}

                  {activeSelectedUserIds.length > 0 && (
                    <div
                      role="region"
                      aria-label="批量操作栏"
                      className="mb-3 flex flex-wrap items-center justify-between gap-3 rounded-lg border border-primary/25 bg-primary/5 px-3.5 py-2.5 text-sm"
                    >
                      <span className="font-medium text-foreground">
                        已选择{" "}
                        <span className="tabular-nums">
                          {activeSelectedUserIds.length}
                        </span>{" "}
                        位用户
                      </span>
                      <div className="flex flex-wrap items-center gap-2">
                        <ActionButton
                          size="sm"
                          variant="default"
                          disabled={!usersReadAuthority.current}
                          onClick={() => setBatchUsersOpen(true)}
                        >
                          批量编辑所选
                        </ActionButton>
                        <ActionButton
                          size="sm"
                          variant="ghost"
                          onClick={() => setSelectedUserIds([])}
                        >
                          清空选择
                        </ActionButton>
                      </div>
                    </div>
                  )}

                  {mergedRows.length ? (
                    <DataTable<MergedDirectoryRow>
                      page={inventoryPage}
                      onPageChange={setInventoryPage}
                      rowKey="id"
                      rows={visibleRows}
                      selection={{
                        selectedKeys: activeSelectedUserIds,
                        onChange: (keys) => setSelectedUserIds(keys),
                        disabled: (row) => !row.user,
                      }}
                      count={{
                        total: mergedRows.length,
                        unit: "位用户",
                        filtered: isFiltered,
                      }}
                      columns={[
                        {
                          title: "用户",
                          render: (_, row) => (
                            <div className="min-w-0 space-y-0.5">
                              <div className="flex flex-wrap items-center gap-2">
                                <button
                                  type="button"
                                  ref={(el) => {
                                    if (el)
                                      rowIdentityRefs.current.set(row.id, el);
                                    else rowIdentityRefs.current.delete(row.id);
                                  }}
                                  className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                  disabled={!usersReadAuthority.current}
                                  onClick={() =>
                                    openUserTask(() => {
                                      if (row.user) {
                                        setEntity({
                                          kind: "users",
                                          value: row.user,
                                        });
                                      } else if (
                                        row.account &&
                                        actor &&
                                        row.id !== actor.id
                                      ) {
                                        setSecurityModal({
                                          target: row.account,
                                        });
                                      }
                                    })
                                  }
                                >
                                  {row.name}
                                </button>
                                {actor?.id === row.id && (
                                  <Badge
                                    variant="outline"
                                    className="text-[11px] font-normal"
                                  >
                                    当前账号
                                  </Badge>
                                )}
                              </div>
                              {row.account ? (
                                <p className="truncate font-mono text-xs text-muted-foreground">
                                  @{row.account.username}
                                </p>
                              ) : accountsAvailable ? (
                                <p className="text-xs text-muted-foreground">
                                  无登录账号（仅配额主体）
                                </p>
                              ) : null}
                            </div>
                          ),
                        },
                        ...(accountsAvailable
                          ? [
                              {
                                title: "身份与两步验证",
                                render: (_: unknown, row: MergedDirectoryRow) => (
                                  <div className="flex flex-wrap items-center gap-1.5">
                                    <Badge
                                      variant={
                                        row.account?.role === "admin"
                                          ? "default"
                                          : "secondary"
                                      }
                                      className="text-[11px] font-normal"
                                    >
                                      {row.account
                                        ? row.account.role === "admin"
                                          ? "管理员"
                                          : "个人账号"
                                        : "仅配额"}
                                    </Badge>
                                    {row.account && (
                                      <Badge
                                        variant="outline"
                                        className={
                                          row.account.mfaEnabled
                                            ? "gap-1 border-success/40 text-[11px] font-normal text-success"
                                            : "text-[11px] font-normal text-muted-foreground"
                                        }
                                      >
                                        {row.account.mfaEnabled && (
                                          <ShieldCheck
                                            className="size-3"
                                            aria-hidden="true"
                                          />
                                        )}
                                        {row.account.mfaEnabled
                                          ? "2FA 已开启"
                                          : "未开启 2FA"}
                                      </Badge>
                                    )}
                                  </div>
                                ),
                              },
                            ]
                          : []),
                        {
                          title: "所属用户组",
                          render: (_, row) => {
                            const memberGroups =
                              groupsByUser.get(row.id) || [];
                            if (!memberGroups.length) {
                              return (
                                <span className="text-xs text-muted-foreground">
                                  —
                                </span>
                              );
                            }
                            return (
                              <div className="flex flex-wrap gap-1">
                                {memberGroups.map((g) => (
                                  <Badge
                                    key={g.id}
                                    variant="outline"
                                    className="text-[11px] font-normal"
                                  >
                                    {g.name}
                                  </Badge>
                                ))}
                              </div>
                            );
                          },
                        },
                        {
                          title: "状态",
                          render: (_, row) => {
                            const badges: React.ReactNode[] = [];
                            if (row.account?.retired) {
                              badges.push(
                                <StatusBadge key="retired" tone="warning">
                                  待清理记录
                                </StatusBadge>,
                              );
                            }
                            if (row.account?.disabled) {
                              badges.push(
                                <StatusBadge key="login-disabled" tone="warning">
                                  禁止登录
                                </StatusBadge>,
                              );
                            }
                            if (row.user && !row.user.enabled) {
                              badges.push(
                                <StatusBadge key="service-paused" tone="danger">
                                  服务已暂停
                                </StatusBadge>,
                              );
                            }
                            if (row.account?.passwordChangeRequired) {
                              badges.push(
                                <StatusBadge key="password-reset" tone="warning">
                                  待改初始密码
                                </StatusBadge>,
                              );
                            }
                            if (badges.length === 0) {
                              badges.push(
                                row.user ? (
                                  <Status key="enabled" value="enabled" />
                                ) : (
                                  <StatusBadge key="login-ok" tone="success">
                                    可登录
                                  </StatusBadge>
                                ),
                              );
                            }
                            return (
                              <div className="flex flex-wrap items-center gap-1">
                                {badges}
                              </div>
                            );
                          },
                        },
                        {
                          title: "服务方案与额度",
                          render: (_, row) => {
                            if (!row.user) {
                              return (
                                <span className="text-xs text-muted-foreground">
                                  —
                                </span>
                              );
                            }
                            const directService = row.user.serviceId
                              ? serviceById.get(row.user.serviceId)?.name ||
                                row.user.serviceId
                              : null;
                            const groupService = !directService
                              ? (() => {
                                  const groups = groupsByUser.get(row.id) || [];
                                  const matched = groups.find(
                                    (g) => g.serviceId,
                                  );
                                  if (!matched?.serviceId) return null;
                                  return (
                                    serviceById.get(matched.serviceId)?.name ||
                                    matched.serviceId
                                  );
                                })()
                              : null;
                            const expiresAt = row.user.expiresAt;
                            const isExpired = Boolean(
                              expiresAt &&
                                new Date(expiresAt).getTime() < Date.now(),
                            );
                            return (
                              <div className="space-y-0.5 tabular-nums">
                                <div className="flex flex-wrap items-center gap-1.5 text-sm">
                                  <span>
                                    {row.user.quotaBytes
                                      ? bytesLabel(row.user.quotaBytes)
                                      : "不限额"}
                                  </span>
                                  {directService ? (
                                    <Badge
                                      variant="secondary"
                                      className="text-[11px] font-normal"
                                    >
                                      {directService}
                                    </Badge>
                                  ) : groupService ? (
                                    <Badge
                                      variant="outline"
                                      className="text-[11px] font-normal"
                                    >
                                      组方案：{groupService}
                                    </Badge>
                                  ) : null}
                                </div>
                                <small className="block text-xs text-muted-foreground">
                                  {row.user.usedBytes > 0
                                    ? `已用 ${bytesLabel(row.user.usedBytes)}`
                                    : "已用 0 B"}
                                  {" · "}
                                  <span
                                    className={
                                      isExpired
                                        ? "font-medium text-destructive"
                                        : undefined
                                    }
                                  >
                                    {expiresAt
                                      ? isExpired
                                        ? `已过期 (${dateLabel(expiresAt)})`
                                        : `有效期至 ${dateLabel(expiresAt)}`
                                      : "不过期"}
                                  </span>
                                </small>
                              </div>
                            );
                          },
                        },
                        {
                          title: "操作",
                          align: "right",
                          render: (_, row) => {
                            const canManageAccount = Boolean(
                              accountsAvailable &&
                                actor &&
                                row.account &&
                                row.id !== actor.id &&
                                !recovery.blocked,
                            );
                            const menuActions: {
                              label: string;
                              accessibleLabel?: string;
                              destructive?: boolean;
                              run: () => void;
                            }[] = [];

                            if (row.user) {
                              menuActions.push({
                                label: "编辑用户",
                                run: () =>
                                  openUserTask(() =>
                                    setEntity({
                                      kind: "users",
                                      value: row.user,
                                    }),
                                  ),
                              });
                            }

                            if (canManageAccount && row.account) {
                              const acct = row.account;
                              if (row.user) {
                                menuActions.push({
                                  label: "管理账号安全",
                                  accessibleLabel: `管理 ${row.name}`,
                                  run: () =>
                                    openUserTask(() =>
                                      setSecurityModal({
                                        target: acct,
                                      }),
                                    ),
                                });
                              }
                              if (!acct.retired) {
                                menuActions.push(
                                  {
                                    label: acct.disabled
                                      ? "恢复账号登录"
                                      : "停用账号登录",
                                    run: () =>
                                      setSecurityModal({
                                        target: acct,
                                        initialAction: acct.disabled
                                          ? "enable"
                                          : "disable",
                                      }),
                                  },
                                  {
                                    label: "重置账号密码",
                                    run: () =>
                                      setSecurityModal({
                                        target: acct,
                                        initialAction: "reset-password",
                                      }),
                                  },
                                );
                                if (acct.mfaEnabled) {
                                  menuActions.push({
                                    label: "重置两步验证",
                                    run: () =>
                                      setSecurityModal({
                                        target: acct,
                                        initialAction: "reset-mfa",
                                      }),
                                  });
                                }
                              }
                              menuActions.push({
                                label: "删除账号",
                                accessibleLabel: `删除账号 ${row.name}`,
                                destructive: true,
                                run: () =>
                                  setSecurityModal({
                                    target: acct,
                                    initialAction: "delete",
                                  }),
                              });
                            } else if (
                              !row.account &&
                              row.user &&
                              row.id !== actor?.id &&
                              (!session || accountsAvailable)
                            ) {
                              const targetUser = row.user;
                              menuActions.push({
                                label: "删除用户",
                                accessibleLabel: `删除用户 ${row.name}`,
                                destructive: true,
                                run: () =>
                                  openUserTask(() =>
                                    confirmPurgeQuotaUser(targetUser),
                                  ),
                              });
                            }

                            return (
                              <TableRowActions name={row.name}>
                                {row.user && (
                                  <ActionButton
                                    disabled={!usersReadAuthority.current}
                                    onClick={() =>
                                      openUserTask(() =>
                                        setEntitlementUser(row.user),
                                      )
                                    }
                                    variant="ghost"
                                  >
                                    授权与续期
                                  </ActionButton>
                                )}
                                {row.user && (
                                  <ActionButton
                                    disabled={!usersReadAuthority.current}
                                    onClick={() =>
                                      openUserTask(() => setEntryUser(row.user))
                                    }
                                    variant="ghost"
                                  >
                                    平台入口
                                  </ActionButton>
                                )}
                                {!row.user &&
                                  accountsAvailable &&
                                  actor &&
                                  row.account &&
                                  row.id !== actor.id && (
                                    <ActionButton
                                      variant="ghost"
                                      disabled={
                                        !usersReadAuthority.current ||
                                        recovery.blocked
                                      }
                                      aria-label={`管理 ${row.name}`}
                                      onClick={() =>
                                        openUserTask(() =>
                                          setSecurityModal({
                                            target: row.account!,
                                          }),
                                        )
                                      }
                                    >
                                      管理账号
                                    </ActionButton>
                                  )}
                                {menuActions.length > 0 && (
                                  <AdminRowMenu
                                    disabled={!usersReadAuthority.current}
                                    name={row.name}
                                    actions={menuActions}
                                  />
                                )}
                              </TableRowActions>
                            );
                          },
                        },
                      ]}
                      minWidth={760}
                      empty={
                        isFiltered ? (
                          <EmptyState
                            title="没有匹配的用户"
                            action={
                              <ActionButton
                                onClick={clearSearch}
                                variant="outline"
                              >
                                清除搜索
                              </ActionButton>
                            }
                          />
                        ) : undefined
                      }
                    />
                  ) : usersInventoryReady ? (
                    <EmptyState
                      icon={<UserAddOutlined aria-hidden="true" />}
                      title="暂无用户"
                      description="直接创建登录账号或签发注册邀请，统一管理成员的登录安全、服务方案、有效期与流量额度。"
                      points={[
                        "支持由管理员直接创建登录账号，或生成邀请链接由成员自行注册",
                        "账号密码重置、两步验证重置、停用与彻底删除均在此页一站完成",
                      ]}
                      action={
                        <div className="flex flex-wrap items-center justify-center gap-2">
                          {accountsAvailable && (
                            <ActionButton
                              leadingIcon={<KeyRound aria-hidden="true" />}
                              onClick={() => setCreateAccountOpen(true)}
                              variant="default"
                            >
                              新建账号
                            </ActionButton>
                          )}
                          <ActionButton
                            leadingIcon={<UserAddOutlined aria-hidden="true" />}
                            onClick={() =>
                              setInvite((task) => ({
                                key: task.key + 1,
                                open: true,
                              }))
                            }
                            variant="outline"
                          >
                            邀请用户
                          </ActionButton>
                        </div>
                      }
                    />
                  ) : null}
                </Section>
              )}
            </QueryState>
          </TabsContent>

          <TabsContent value="groups" className="mt-0">
            {data ? (
              <UserGroups
                users={users}
                services={data.services || []}
                routes={data.publishedRoutes || []}
              />
            ) : (
              <QueryState
                loading={query.isPending}
                paused={query.isPaused}
                loadingLayout="table"
                error={query.error}
                retry={() => query.refetch()}
              >
                {null}
              </QueryState>
            )}
          </TabsContent>
        </Tabs>
      </div>

      <EntityEditor
        entity={entity}
        state={data as State | undefined}
        onOpenEntitlement={(targetUser) => {
          setEntity(null);
          openUserTask(() => setEntitlementUser(targetUser));
        }}
        onCreatedAndAuthorize={(createdUser) => {
          setEntity(null);
          setEntitlementUser(createdUser);
        }}
        onClose={() => setEntity(null)}
      />

      {createAccountOpen && actor && (
        <CreateAccountDialog
          onClose={() => setCreateAccountOpen(false)}
          onCreatedAndAuthorize={(createdAccount) => {
            setCreateAccountOpen(false);
            setEntitlementUser({
              id: createdAccount.id,
              name: createdAccount.name,
              enabled: true,
              quotaBytes: 0,
              usedBytes: 0,
            });
          }}
        />
      )}

      {securityModal && actor && (
        <AccountSecurityDialog
          key={`${securityModal.target.id}:${securityModal.initialAction || "default"}`}
          target={securityModal.target}
          actor={actor}
          recovery={recovery}
          initialAction={securityModal.initialAction}
          returnFocusIdentity={(completedAction) =>
            (completedAction === "delete"
              ? null
              : rowIdentityRefs.current.get(securityModal.target.id)) ||
            inventorySearch.current ||
            refreshActionRef.current ||
            createActionRef.current
          }
          onClose={() => setSecurityModal(null)}
        />
      )}

      <UserEntries
        user={entryUser}
        routes={routes}
        publishedRoutes={data?.publishedRoutes || []}
        services={data?.services || []}
        onClose={() => setEntryUser(null)}
      />

      {entitlementUser && (
        <UserPolicyEditor
          key={entitlementUser.id}
          user={entitlementUser}
          services={data?.services || []}
          routes={data?.publishedRoutes || []}
          displayRoutes={[
            ...(data?.routes || []),
            ...(data?.publishedRoutes || []),
          ]}
          onClose={() => setEntitlementUser(null)}
        />
      )}

      {batchUsersOpen && (
        <BatchUserEditor
          users={users}
          services={data?.services || []}
          ready={usersReadAuthority.current}
          initialUserIds={
            activeSelectedUserIds.length > 0 ? activeSelectedUserIds : undefined
          }
          onClose={() => setBatchUsersOpen(false)}
        />
      )}

      <InviteUser
        key={invite.key}
        open={invite.open}
        onClose={() => setInvite((task) => ({ ...task, open: false }))}
      />
    </>
  );
}

function CreateAccountDialog({
  onClose,
  onCreatedAndAuthorize,
}: {
  onClose: () => void;
  onCreatedAndAuthorize: (created: AdminAccount) => void;
}) {
  const [form] = useForm();
  const formId = useId();
  const client = useQueryClient();
  const [dirty, setDirty] = useState(false);
  const [requireChange, setRequireChange] = useState(false);
  const authorizeAfterCreate = useRef(false);
  const { confirm, confirming } = useDiscardConfirmation("create-login-account");

  const create = useMutation({
    mutationFn: (values: {
      name: string;
      username: string;
      password: string;
      role: string;
      passwordChangeRequired: boolean;
    }) => post<AdminAccount>("/admin/accounts", values),
    onSuccess: (created) => {
      void client.invalidateQueries({ queryKey: ["admin-state"] });
      void client.invalidateQueries({ queryKey: ["security-accounts"] });
      void client.invalidateQueries({ queryKey: ["admin-state-users"] });
      void client.invalidateQueries({ queryKey: ["announcement-users"] });
      setDirty(false);
      form.resetFields();
      if (authorizeAfterCreate.current) {
        authorizeAfterCreate.current = false;
        toast.success("账号已创建，请继续配置服务授权");
        onCreatedAndAuthorize(created);
        return;
      }
      toast.success(`账号 @${created.username} 已创建`);
      onClose();
    },
    onSettled: (_data, _err, values) => {
      if (values && typeof values === "object") {
        values.password = "";
      }
    },
  });

  useUnsavedChanges(dirty || create.isPending);

  const close = () => {
    if (create.isPending || confirming) return;
    if (!dirty) return onClose();
    confirm(
      {
        title: "放弃新建账号？",
        description: "当前填写的账号信息尚未提交。",
        confirmLabel: "放弃",
        cancelLabel: "继续填写",
      },
      onClose,
    );
  };

  return (
    <TaskDialog
      open
      title="新建登录账号"
      description="直接创建可使用用户名与密码登录平台的账号，并同步初始化配额主体。"
      onOpenChange={(open) => {
        if (!open) close();
      }}
      pending={create.isPending}
      footer={
        <div className="flex w-full flex-wrap justify-end gap-2">
          <ActionButton
            variant="outline"
            disabled={create.isPending}
            onClick={close}
          >
            取消
          </ActionButton>
          <ActionButton
            type="submit"
            form={formId}
            variant="outline"
            pending={create.isPending && authorizeAfterCreate.current}
            disabled={create.isPending && !authorizeAfterCreate.current}
            onClick={() => {
              authorizeAfterCreate.current = true;
            }}
          >
            创建并配置授权
          </ActionButton>
          <ActionButton
            type="submit"
            form={formId}
            variant="default"
            pending={create.isPending && !authorizeAfterCreate.current}
            disabled={create.isPending && authorizeAfterCreate.current}
            onClick={() => {
              authorizeAfterCreate.current = false;
            }}
          >
            创建账号
          </ActionButton>
        </div>
      }
    >
      <AppForm
        id={formId}
        form={form}
        initialValues={{
          name: "",
          username: "",
          password: "",
          role: "user",
        }}
        disabled={create.isPending}
        onValuesChange={() => setDirty(true)}
        onFinish={(values) => {
          if (create.isPending) return;
          create.mutate({
            name: String(values.name ?? "").trim(),
            username: String(values.username ?? "").trim(),
            password: String(values.password ?? ""),
            role: String(values.role || "user"),
            passwordChangeRequired: requireChange,
          });
        }}
      >
        <ErrorNotice error={accountSecurityError(create.error)} />
        <AppField
          name="name"
          label="显示名称"
          rules={[
            { required: true, message: "请输入显示名称" },
            accountDisplayNameRule,
          ]}
        >
          <Input autoComplete="off" placeholder="例如：张三" />
        </AppField>
        <AppField
          name="username"
          label="登录用户名"
          description="3–128 位小写英文字母、数字及 _ . @ + -"
          rules={[
            { required: true, message: "请输入登录用户名" },
            accountUsernameRule,
          ]}
        >
          <Input
            autoComplete="off"
            className="font-mono"
            placeholder="例如：zhangsan"
          />
        </AppField>
        <AppField
          name="password"
          label="初始密码"
          description="12–72 字节"
          rules={[
            { required: true, message: "请输入初始密码" },
            accountPasswordRule,
          ]}
        >
          <PasswordInput
            autoComplete="new-password"
            revealLabel="新建账号初始密码"
          />
        </AppField>
        <AppField name="role" label="账号角色" trigger="onValueChange">
          <ChoiceSelect
            searchable={false}
            options={[
              { value: "user", label: "个人账号" },
              { value: "admin", label: "管理员" },
            ]}
          />
        </AppField>
        <label className="flex items-center justify-between gap-3 rounded-lg border px-3.5 py-3 text-sm">
          <span className="space-y-0.5">
            <span className="block font-medium">首次登录须更换密码</span>
            <span className="block text-xs text-muted-foreground">
              开启后，成员首次登录必须先修改初始密码才能访问订阅。
            </span>
          </span>
          <Switch
            checked={requireChange}
            disabled={create.isPending}
            onCheckedChange={(checked) => {
              setRequireChange(checked);
              setDirty(true);
            }}
          />
        </label>
      </AppForm>
    </TaskDialog>
  );
}
