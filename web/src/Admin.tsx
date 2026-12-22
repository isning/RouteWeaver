import { RotateCw } from "lucide-react";
import { PolicyDateInput } from "./PolicyDateInput";
import { randomUUID } from "./random-id";
import { Textarea } from "@/components/ui/textarea";
import { useBranding } from "./branding";
import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import { SettingsGroup, SettingsRow } from "@/ui-patterns/settings-group";
import { platformSettingsPageClass, PlatformSettingsTabList } from "@/ui-patterns/platform-settings-navigation";
import type { ComponentProps, ReactNode } from "react";
import { PageSection, SectionIndex } from "@/ui-patterns/page-layout";
import { ResourceToolbar, SearchField, ToolbarFilter } from "@/ui-patterns/resource-toolbar";
import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { ConnectionFields, normalizeConnection } from "./ConnectionFields";
import {
  isPersistedInventoryNode,
  nodeCreationSnapshot,
  readNodeRecord,
  sameCreatedNode,
} from "./node-creation";
import { useConfirm } from "@/ui-patterns/confirmations";
import { measuredBytes } from "./observability-model";
import { NumericInput } from "@/ui-patterns/numeric-input";
import { exactDraftInteger } from "./draft-integer";
import { TaskDialog, TaskPage, TaskSheet } from "@/ui-patterns/task-overlays";
import {
  Accordion,
  AccordionItem,
  AccordionTrigger,
  AccordionContent,
} from "@/components/ui/accordion";
import { Tabs, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import { Switch } from "@/components/ui/switch";
import { useForm, useWatch, AppField, AppForm } from "@/ui-patterns/form";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { Notice } from "@/ui-patterns/notice";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { toast } from "sonner";
import {
  Ellipsis,
  ChevronDown,
  Network as ApartmentOutlined,
  ArrowDown as ArrowDownOutlined,
  ArrowUp as ArrowUpOutlined,
  Server as CloudServerOutlined,
  CheckCircle2,
  Trash2 as DeleteOutlined,
  Pencil as EditOutlined,
  FileCode2,
  Gauge,
  Plus as PlusOutlined,
  Route,
  Search as SearchOutlined,
  ShieldCheck,
} from "lucide-react";
import { wrapPublicationModalTab as wrapAdminModalTab } from "./publication-modal-focus";
import { revealFocusedPolicyModalControl as revealFocusedModalAction } from "./drawer-control-visibility";
import { DataTable, TableRowActions } from "./DataTable";
import {
  buildNodeDialogProgram,
  createTemplateNodeConnector,
  nodeAddressSummary,
  nodeFromConnector,
  nodeProtocolLabel,
} from "./CoreOutboundsSection";
import { ServerConnectorConnectionDialog } from "./ServerConnectorConnectionDialog";
import { SubscriptionDeliverySettings } from "./SubscriptionDeliverySettings";
import { IPMetadataSettings } from "./IPMetadataSettings";
import { SubscriptionOriginSettings } from "./SubscriptionOriginSettings";
import { exactEditedInteger } from "./UserPolicyEditor";
import { ServicePolicyEditor } from "./ServicePolicyEditor";
import { RateSettings } from "./Rates";
import { useCallback, useId, useLayoutEffect, useRef, useState } from "react";
import { useUnsavedChanges } from "./navigation";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import type { Connection as FlowConnection, MarkerType } from "@xyflow/react";
import { RouteGraph } from "./route-graph";
import {
  APIError,
  createInvitation,
  createInvitationBatch,
  createUser,
  createNode,
  UserCreationError,
  NodeCreationError,
  InvitationCreationError,
  type InvitationReceipt,
  deleteRecord,
  list,
  loadState,
  post,
  request,
  saveRecord,
} from "./api";
import type {
  NodeRecord,
  RouteRecord,
  ServerProgram,
  Service,
  State,
  UserRecord,
  Validation,
} from "./types";
import type { Page } from "./App";
import { bitrateLabel, bytesLabel, dateLabel, moveItem, newID, redact } from "./model";
import { connectHop } from "./route-model";
import { BackupSettings } from "./Backup";
import { UsersPage } from "./UsersManagement";
import {
  CodePreview,
  EmptyState,
  ErrorNotice,
  KeyValue,
  PageHeader,
  QueryState,
  Section,
  Status,
} from "./components";
const pageMeta: Record<
  string,
  {
    title: string;
    description: string;
    action: string;
  }
> = {
  routes: {
    title: "链路配置",
    description: "",
    action: "新建链路配置",
  },
  nodes: {
    title: "连接端点",
    description: "",
    action: "添加端点",
  },
  users: {
    title: "用户",
    description: "",
    action: "添加用户",
  },
  services: {
    title: "服务方案",
    description: "",
    action: "新建方案",
  },
  activity: {
    title: "变更记录",
    description: "",
    action: "",
  },
  settings: {
    title: "平台设置",
    description: "",
    action: "",
  },
};
export function AdminPage({ page: selectedPage }: { page: Page }) {
  if (selectedPage === "users") return <UsersPage />;
  return <AdminContentPage page={selectedPage} />;
}
function AdminContentPage({ page: selectedPage }: { page: Page }) {
  const confirmRemoval = useConfirm();
  const page = selectedPage;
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
    enabled: page !== "settings",
  });
  const settingsQuery = useQuery({
    queryKey: ["platform-settings"],
    queryFn: async () => {
      const settings = await request<unknown>("/settings");
      if (!settings || typeof settings !== "object" || Array.isArray(settings))
        throw new Error("无法读取平台设置，请重试。");
      return settings as Record<string, unknown>;
    },
    enabled: page === "settings",
  });
  const client = useQueryClient();
  const message = toast;
  const [search, setSearch] = useState("");
  const [inventoryPage, setInventoryPage] = useState(1);
  const inventorySearch = useRef<HTMLInputElement>(null);
  const refreshActionRef = useRef<HTMLButtonElement>(null);
  const createActionRef = useRef<HTMLButtonElement>(null);
  // Each mounted page visit owns its completed-action destination, including
  // when navigation leaves and returns before an older deletion finishes.
  const removalOwner = useRef<object | null>(null);
  useLayoutEffect(() => {
    const owner = {};
    removalOwner.current = owner;
    return () => {
      if (removalOwner.current === owner) removalOwner.current = null;
    };
  }, [page]);
  const completedRemovalDestination = () => {
    const owner = removalOwner.current;
    return () =>
      owner && removalOwner.current === owner
        ? inventorySearch.current ?? refreshActionRef.current ?? createActionRef.current
        : null;
  };
  const [route, setRoute] = useState<RouteRecord | null>(null);
  const [routeNew, setRouteNew] = useState(false);
  const [entity, setEntity] = useState<{
    kind: "nodes" | "users";
    value: NodeRecord | UserRecord | null;
  } | null>(null);
  const [serviceEditor, setServiceEditor] = useState<{
    value: Service | null;
  } | null>(null);
  const [serviceDeletion, setServiceDeletion] = useState<{
    service: Service;
    groupCount?: number;
    userCount?: number;
    detail?: string;
    reassignTo: string;
    pending: boolean;
  } | null>(null);
  const [servicesTab, setServicesTab] = useState<"plans" | "rates">("plans");
  const [activityTab, setActivityTab] = useState<"audit" | "revisions">("audit");
  const [error, setError] = useState<Error | null>(null);
  const retainedInventoryError = useRef<Error | null>(null);
  const [validation, setValidation] = useState<
    (Validation & { historical?: boolean }) | null
  >(null);
  const [validationName, setValidationName] = useState("");
  const validationPresentation = useRef<
    (Validation & { historical?: boolean }) | null
  >(null);
  useLayoutEffect(() => {
    if (validation) validationPresentation.current = validation;
  }, [validation]);
  const displayedValidation = validation || validationPresentation.current;
  const meta = pageMeta[page];
  const remove = useMutation({
    mutationFn: ({ kind, id }: { kind: "nodes" | "routes" | "services"; id: string }) =>
      deleteRecord(kind, id),
    onSuccess: (_result, { kind, id }) => {
      // Projecting an acknowledged write is not a successful inventory read.
      // Capture even a failure that has not reached a React render yet.
      const readError = client.getQueryState(["admin-state"])?.error;
      if (readError) retainedInventoryError.current = readError;
      // An already-running read may predate the acknowledged deletion. Cancel
      // its query ownership before projecting only the confirmed target, then
      // reconcile without making command completion wait for that read.
      void client.cancelQueries({ queryKey: ["admin-state"], exact: true });
      client.setQueryData<NonNullable<typeof query.data>>(["admin-state"], current => current && ({
        ...current, [kind]: current[kind].filter(record => record.id !== id),
      }));
      void client.invalidateQueries({ queryKey: ["admin-state"], exact: true });
      if (kind === "nodes") {
        void client.invalidateQueries({ queryKey: ["nodes"] });
      }
      if (kind === "services") {
        void client.invalidateQueries({ queryKey: ["services"] });
        void client.invalidateQueries({ queryKey: ["user-groups"] });
      }
      message.success(kind === "services" ? "已删除服务方案" : "已删除");
    },
    onError: setError,
  });
  // Event callbacks can outlive a render or a closing menu. Read authority at
  // invocation, not from the row snapshot or a disabled trigger alone.
  const currentLegacyInventory = () => {
    const current = client.getQueryState<NonNullable<typeof query.data>>(["admin-state"]);
    return current?.status === "success" && current.fetchStatus === "idle" && !current.isInvalidated
      ? current.data : undefined;
  };
  const [outboundNodeDialog, setOutboundNodeDialog] = useState<{
    program: ServerProgram;
    connectorId: string;
    isNew: boolean;
    existing?: NodeRecord;
  } | null>(null);
  const outboundDialogSeq = useRef(0);
  const openOutboundNodeDialog = async (
    kind: "proxy" | "wireguard" | "openvpn" | "openconnect" | "tailscale",
    existing?: NodeRecord,
  ) => {
    const seq = ++outboundDialogSeq.current;
    if (existing) {
      try {
        const full = await request<NodeRecord>(`/nodes/${encodeURIComponent(existing.id)}/reveal`);
        if (outboundDialogSeq.current !== seq) return;
        const connector = full.outbound || {
          id: full.id,
          name: full.name,
          connection: {
            protocol: full.protocol,
            host: full.host,
            port: full.port,
            username: full.username,
            password: full.password,
            method: full.method,
            uuid: full.uuid,
            flow: full.flow,
            vmessSecurity: full.vmessSecurity,
            packetEncoding: full.packetEncoding,
            tls: full.tls,
            transport: full.transport,
            hysteria2: full.hysteria2,
            tuic: full.tuic,
          },
        };
        setOutboundNodeDialog({
          program: buildNodeDialogProgram([connector]),
          connectorId: connector.id,
          isNew: false,
          existing: full,
        });
      } catch (err) {
        if (outboundDialogSeq.current === seq) setError(err as Error);
      }
      return;
    }
    const fresh = createTemplateNodeConnector(kind);
    setOutboundNodeDialog({
      program: buildNodeDialogProgram([fresh]),
      connectorId: fresh.id,
      isNew: true,
    });
  };
  const editNode = (id: string) => {
    const node = currentLegacyInventory()?.nodes.find(node => node.id === id);
    if (!node) return;
    if (node.outbound) {
      void openOutboundNodeDialog("proxy", node);
      return;
    }
    setEntity({ kind: "nodes", value: node });
  };
  const confirmLegacyRemoval = (kind: "nodes" | "routes", id: string) => {
    const record = currentLegacyInventory()?.[kind].find(record => record.id === id);
    if (!record) return;
    const owner = removalOwner.current;
    confirmRemoval({
      title: `${kind === "nodes" ? "删除端点" : "删除链路配置"}「${record.name}」？`,
      description: kind === "nodes"
        ? "仍被线路引用的外部出站不能删除。请先从相关线路中移除引用。"
        : "已分配用户将不能从此链路配置获取新配置。",
      confirmLabel: "删除", cancelLabel: "保留", destructive: true,
      returnFocusOnSuccess: completedRemovalDestination(),
      onConfirm: () => {
        if (!owner || owner !== removalOwner.current || !currentLegacyInventory()?.[kind].some(record => record.id === id))
          throw new Error("列表已变化，请刷新后重新确认删除。");
        return remove.mutateAsync({ kind, id });
      },
    });
  };
  const pendingValidationRoutes = useRef(new Set<string>());
  const validationTrigger = useRef<HTMLButtonElement | null>(null);
  const [pendingValidationRouteIds, setPendingValidationRouteIds] = useState(
    new Set<string>(),
  );
  const validate = useMutation({
    mutationFn: (r: RouteRecord) =>
      post<Validation>(`/routes/${r.id}/validate`),
    onSuccess: () => {
      client.invalidateQueries({ queryKey: ["admin-state"] });
    },
    onSettled: (_result, _error, route) => {
      pendingValidationRoutes.current.delete(route.id);
      setPendingValidationRouteIds(new Set(pendingValidationRoutes.current));
    },
  });
  useLayoutEffect(() => {
    const trigger = validationTrigger.current;
    const doc = trigger?.ownerDocument;
    const view = doc?.defaultView;
    // Error feedback inserts height above the table without a new focus event.
    // Reveal only this request's still-focused retry, never a newer task.
    if (
      !validate.error || !trigger || !doc || !view ||
      doc.activeElement !== trigger || !doc.hasFocus() ||
      doc.visibilityState !== "visible" ||
      trigger.closest(
        '[hidden], [inert], [aria-hidden="true"], [data-session-workspace][aria-busy="true"]',
      )
    ) return;
    const box = trigger.getBoundingClientRect();
    // Match scroll-m-1, leaving space for the official shadcn ring-3.
    if (
      box.width > 0 && box.height > 0 &&
      (box.top < 4 || box.bottom + 4 > view.innerHeight)
    ) trigger.scrollIntoView({
      block: "nearest", inline: "nearest", behavior: "instant",
    });
  }, [validate.error]);
  const validateRoute = (route: RouteRecord, trigger: HTMLButtonElement) => {
    const current = currentLegacyInventory()?.routes.find(record => record.id === route.id);
    if (!current || pendingValidationRoutes.current.has(route.id)) return;
    validationTrigger.current = trigger;
    pendingValidationRoutes.current.add(route.id);
    setPendingValidationRouteIds(new Set(pendingValidationRoutes.current));
    validate.mutate(current, {
      // Only the latest observed check owns this sheet.
      onSuccess: (result) => {
        setValidation(result);
        setValidationName(route.name);
      },
    });
  };
  const editRoute = (r?: RouteRecord) => {
    if (!r && query.data === undefined) return;
    const current = r && currentLegacyInventory()?.routes.find(record => record.id === r.id);
    if (r && !current) return;
    setRoute(
      current
        ? structuredClone(current)
        : {
            id: newID("route"),
            name: "",
            hops: [],
            engine: query.data?.capabilities?.[0]?.id || "sing-box",
            userIds: [],
          },
    );
    setRouteNew(!r);
  };
  const add = () =>
    page === "routes"
      ? editRoute()
      : page === "services"
        ? query.data !== undefined && setServiceEditor({ value: null })
        : setEntity({
            kind: page as "nodes" | "users",
            value: null,
          });
  const clearSearch = () => {
    setSearch("");
    setInventoryPage(1);
    inventorySearch.current?.focus();
  };
  const searchEmpty = search ? (
    <EmptyState
      title={`没有匹配的${meta.title}`}
      action={
        <ActionButton onClick={clearSearch} variant="outline">
          清除搜索
        </ActionButton>
      }
    />
  ) : undefined;
  const data = query.data;
  const legacyInventoryPage = page === "nodes" || page === "routes";
  const legacyInventoryKnown = legacyInventoryPage && data !== undefined;
  const legacyInventoryReady = query.isSuccess && query.fetchStatus === "idle";
  if (data === undefined || currentLegacyInventory()) retainedInventoryError.current = null;
  else if (legacyInventoryPage && query.error) retainedInventoryError.current = query.error;
  const legacyCachedError = legacyInventoryKnown ? query.error || retainedInventoryError.current : null;
  // Keep the first failed read's action mounted while its retry has no data.
  const firstInventoryError = useRef<Error | null>(null);
  if (!legacyInventoryPage || data !== undefined) firstInventoryError.current = null;
  else if (query.error) firstInventoryError.current = query.error;
  const legacyFirstError = legacyInventoryPage ? firstInventoryError.current : null;
  const restoreInventorySearch = useRef<object | null>(null);
  const firstInventoryRetryOwner = useRef<object | null>(null);
  const firstInventoryRetryRef = useCallback((button: HTMLButtonElement | null) => {
    if (!button) return;
    return () => {
      if (button.ownerDocument.activeElement === button) restoreInventorySearch.current = firstInventoryRetryOwner.current;
    };
  }, []);
  useLayoutEffect(() => {
    const owner = restoreInventorySearch.current;
    restoreInventorySearch.current = null;
    const target = inventorySearch.current ?? refreshActionRef.current ?? createActionRef.current;
    if (owner && owner === removalOwner.current && legacyInventoryPage && legacyInventoryReady &&
      target?.isConnected && target.ownerDocument.activeElement === target.ownerDocument.body &&
      !target.closest('[inert], [hidden], [aria-hidden="true"]')) target.focus();
  });
  const servicesInventoryKnown = page === "services" && data !== undefined;
  const nodes = data?.nodes || [];
  const users = data?.users || [];
  const routes = data?.routes || [];
  const searchTerm = search.trim().toLowerCase();
  const match = (name: string) => name.toLowerCase().includes(searchTerm);
  const matchingInventoryCount = (
    page === "routes" ? routes : page === "nodes" ? nodes :
      page === "services" ? data?.services || [] : []
  ).filter(record => match(record.name)).length;
  useLayoutEffect(() => { setInventoryPage(1); }, [page]);
  useLayoutEffect(() => {
    setInventoryPage(current => Math.min(current, Math.max(1, Math.ceil(matchingInventoryCount / 10))));
  }, [matchingInventoryCount]);
  if (page === "settings") {
    const readNotice =
      settingsQuery.error && settingsQuery.data ? (
        <Notice
          tone="error"
          title="暂时无法刷新设置"
          action={
            <ActionButton
              variant="outline"
              pending={settingsQuery.isFetching}
              onClick={() => settingsQuery.refetch()}
            >
              重新读取设置
            </ActionButton>
          }
        >
          {settingsQuery.error.message}
        </Notice>
      ) : null;
    return settingsQuery.data ? (
      <PlatformSettingsTabs
        initial={settingsQuery.data}
        readNotice={readNotice}
      />
    ) : (
      <div className={platformSettingsPageClass}>
        <PageHeader title={meta.title} />
        <Tabs defaultValue="basic">
          <PlatformSettingsTabList disabled />
        </Tabs>
        <div className="max-w-4xl">
          <QueryState
            loading={settingsQuery.isPending}
            paused={settingsQuery.isPaused}
            loadingLayout="settings"
            error={settingsQuery.error}
            retry={() => settingsQuery.refetch()}
          >
            {null}
          </QueryState>
        </div>
      </div>
    );
  }
  const pageEditorOpen = Boolean(
    data && (route || serviceEditor || entity?.kind === "nodes"),
  );
  return (
    <>
      <div hidden={pageEditorOpen} aria-hidden={pageEditorOpen || undefined} className="min-w-0 space-y-6">
      <PageHeader
        title={meta.title}
        description={meta.description}
        action={
          meta.action && (page !== "services" || servicesTab === "plans") && (
            <div className={"flex flex-wrap items-center gap-2"}>
              {(page === "services" || legacyInventoryPage) && data !== undefined && (
                <ActionButton
                  ref={refreshActionRef}
                  className="scroll-m-1"
                  onClick={() => void query.refetch({ cancelRefetch: false })}
                  pending={query.isFetching || query.isPaused}
                  keepFocusableWhilePending
                  variant="outline"
                  aria-label={`刷新${meta.title}`}
                  title={`刷新${meta.title}`}
                  leadingIcon={<RotateCw aria-hidden="true" />}
                />
              )}
              {page === "nodes" && (
                <DropdownMenu>
                  <DropdownMenuTrigger asChild>
                    <ActionButton variant="outline">
                      添加隧道出站
                      <ChevronDown className="size-3.5" aria-hidden="true" />
                    </ActionButton>
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end">
                    <DropdownMenuItem onSelect={() => void openOutboundNodeDialog("wireguard")}>
                      WireGuard / WARP
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => void openOutboundNodeDialog("openvpn")}>
                      OpenVPN
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => void openOutboundNodeDialog("openconnect")}>
                      OpenConnect
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => void openOutboundNodeDialog("tailscale")}>
                      Tailscale
                    </DropdownMenuItem>
                    <DropdownMenuItem onSelect={() => void openOutboundNodeDialog("proxy")}>
                      高级代理出站（含拨号与多路复用）
                    </DropdownMenuItem>
                  </DropdownMenuContent>
                </DropdownMenu>
              )}
              <ActionButton
                ref={createActionRef}
                leadingIcon={<PlusOutlined aria-hidden="true" />}
                onClick={add}
                disabled={(page === "services" || page === "routes") && query.data === undefined}
                variant="default"
              >
                {meta.action}
              </ActionButton>
            </div>
          )
        }
      />
      <ErrorNotice error={error} />
      <ErrorNotice error={validate.error} />
      {legacyFirstError && (
        <Notice tone="error" title="暂时无法加载" action={
          <ActionButton ref={firstInventoryRetryRef} onClick={() => {
            firstInventoryRetryOwner.current = removalOwner.current;
            void query.refetch({ cancelRefetch: false });
          }}
            pending={query.isFetching || query.isPaused} keepFocusableWhilePending variant="outline">重试</ActionButton>
        }>{legacyFirstError.message}</Notice>
      )}
      {legacyCachedError && (
        <Notice tone="error" title={`暂时无法刷新${meta.title}`}>
          <p>{legacyCachedError.message}</p>
          <p>{page === "nodes" ? "当前显示为上次缓存的端点列表，请刷新后再操作。" : "当前显示为上次缓存的链路配置，请刷新后再操作。"}</p>
        </Notice>
      )}
      {(legacyInventoryKnown || legacyFirstError) && (query.isFetching || query.isPaused) && (
        <p role="status" className="text-sm text-muted-foreground">
          {query.isPaused ? `等待网络连接后刷新${meta.title}。` : `正在刷新${meta.title}…`}
        </p>
      )}

      {servicesInventoryKnown && query.isError && (
        <Notice tone="error" title="暂时无法刷新服务方案">
          <p>{query.error.message}</p>
          <p>列表暂未更新，请刷新重试。</p>
        </Notice>
      )}
      {servicesInventoryKnown && (query.isFetching || query.isPaused) && (
        <p role="status" className="text-sm text-muted-foreground">
          {query.isPaused ? "等待网络连接后刷新服务方案。" : "正在刷新服务方案…"}
        </p>
      )}
      <QueryState
        loading={query.isPending && !legacyFirstError}
        paused={query.isPaused}
        loadingLayout="table"
        error={servicesInventoryKnown || legacyInventoryPage ? null : query.error}
        retry={() => query.refetch()}
      >
        {data && (() => {
          const servicesReady = query.isSuccess && query.fetchStatus === "idle";
          const showInventoryToolbar =
            !!search ||
            (page === "routes"
              ? routes.length > 0 || !legacyInventoryReady
              : page === "nodes"
                ? nodes.length > 0 || !legacyInventoryReady
                : page === "services"
                  ? (data.services || []).length > 0 || !servicesReady
                  : false);
          return (
          <>
            {["routes", "nodes"].includes(page) && (
              <Section variant="plain">
                {showInventoryToolbar && (
                  <ResourceToolbar
                    label={`查找${meta.title}`}
                    search={
                      <SearchField
                        ref={inventorySearch}
                        placeholder={`搜索${meta.title}`}
                        value={search}
                        onValueChange={value => { setSearch(value); setInventoryPage(1); }}
                        aria-label={`搜索${meta.title}`}
                      />
                    }
                  />
                )}
                {page === "routes" &&
                  (routes.length ? (
                    <DataTable<RouteRecord>
                      page={inventoryPage} onPageChange={setInventoryPage}
                      rowKey="id"
                      rows={routes.filter((r) => match(r.name))}
                      count={{ total: routes.length, unit: "条链路配置", filtered: !!searchTerm }}
                      columns={[
                        {
                          title: "链路配置",
                          render: (_, r) => (
                            <button
                              className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                              disabled={!legacyInventoryReady}
                              onClick={() => editRoute(r)}
                            >
                              <span className="table-icon size-4 shrink-0 text-muted-foreground [&_svg]:size-4">
                                <ApartmentOutlined aria-hidden="true" />
                              </span>
                              <span>
                                {r.name}{" "}
                                <small className="block text-xs font-normal text-muted-foreground">
                                  {r.hops.length === 1
                                    ? "单端点链路"
                                    : `${r.hops.length} 跳中转`}
                                </small>
                              </span>
                            </button>
                          ),
                        },
                        {
                          title: "路径",
                          render: (_, r) => (
                            <div className="path-summary flex flex-wrap items-center gap-2 text-sm">
                              {r.hops.map((id, i) => (
                                <span key={id}>
                                  {i > 0 && <i>→</i>}
                                  {nodes.find((n) => n.id === id)?.name ||
                                    "端点已移除"}
                                </span>
                              ))}
                            </div>
                          ),
                        },
                        {
                          title: "访问用户",
                          render: (_, r) =>
                            r.userIds.length
                              ? `${r.userIds.length} 位用户`
                              : "未分配",
                        },
                        {
                          title: "配置状态",
                          render: (_, r) => (
                            <Badge variant="secondary">
                              {data.revisions.some((v) => v.routeId === r.id)
                                ? "已生成配置"
                                : "草稿"}
                            </Badge>
                          ),
                        },
                        {
                          title: "操作",
                          align: "right",
                          width: 200,
                          render: (_, r) => (
                            <TableRowActions name={r.name}>
                              <ActionButton
                                disabled={!legacyInventoryReady}
                                onClick={() => editRoute(r)}
                                variant="ghost"
                              >
                                编辑
                              </ActionButton>
                              <ActionButton
                                leadingIcon={<CheckCircle2 aria-hidden="true" />}
                                aria-label={`校验并生成 ${r.name}`}
                                disabled={!legacyInventoryReady && !pendingValidationRouteIds.has(r.id)}
                                keepFocusableWhilePending
                                pending={pendingValidationRouteIds.has(r.id)}
                                className="scroll-m-1"
                                onClick={(event) => validateRoute(r, event.currentTarget)}
                                variant="ghost"
                              >
                                校验并生成
                              </ActionButton>
                              <AdminRowMenu
                                disabled={!legacyInventoryReady}
                                name={r.name}
                                actions={[
                                  {
                                    label: "删除链路配置",
                                    accessibleLabel: `删除链路配置 ${r.name}`,
                                    destructive: true,
                                    run: () => confirmLegacyRemoval("routes", r.id),
                                  },
                                ]}
                              />
                            </TableRowActions>
                          ),
                        },
                      ]}
                      minWidth={760}
                      empty={searchEmpty}
                    />
                  ) : legacyInventoryReady ? (
                    <EmptyState
                      icon={<Route aria-hidden="true" />}
                      title="暂无链路配置"
                      description="按顺序组合已保存的连接端点，离线生成并校验核心转发配置。"
                      points={[
                        "适用于离线导出配置与历史版本留存；如需下发至线上核心，请使用「转发路径」",
                      ]}
                      action={
                        <ActionButton
                          leadingIcon={<PlusOutlined aria-hidden="true" />}
                          onClick={() => editRoute()}
                          variant="outline"
                        >
                          新建链路配置
                        </ActionButton>
                      }
                    />
                  ) : null)}
                {page === "nodes" &&
                  (nodes.length ? (
                    <DataTable<NodeRecord>
                      page={inventoryPage} onPageChange={setInventoryPage}
                      rowKey="id"
                      rows={nodes.filter((n) => match(n.name))}
                      count={{ total: nodes.length, unit: "个连接端点", filtered: !!searchTerm }}
                      columns={[
                        {
                          title: "端点",
                          render: (_, n) => (
                            <button
                              className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                              disabled={!legacyInventoryReady}
                              onClick={() => editNode(n.id)}
                            >
                              <span className="table-icon size-4 shrink-0 text-muted-foreground [&_svg]:size-4">
                                <CloudServerOutlined
                                  className="size-4 shrink-0"
                                  aria-hidden="true"
                                />
                              </span>
                              <span>
                                {n.name}{" "}
                                <small className="block text-xs font-normal text-muted-foreground">
                                  {n.region || "未设置地区"}
                                </small>
                              </span>
                            </button>
                          ),
                        },
                        {
                          title: "目标地址",
                          render: (_, n) => (
                            <span className="font-mono text-xs">{nodeAddressSummary(n)}</span>
                          ),
                        },
                        {
                          title: "协议",
                          render: (_, n) => (
                            <Badge variant="secondary" className="font-mono text-[11px]">
                              {nodeProtocolLabel(n)}
                            </Badge>
                          ),
                        },
                        {
                          title: "关联线路",
                          render: (_, n) => {
                            const boundPaths = data.nodeBoundRoutes?.[n.id] || [];
                            if (!boundPaths.length) {
                              return <span className="text-xs text-muted-foreground">未绑定</span>;
                            }
                            return (
                              <div className="flex flex-wrap gap-1">
                                {boundPaths.map((pathName) => (
                                  <Badge key={pathName} variant="outline" className="text-[11px]">
                                    {pathName}
                                  </Badge>
                                ))}
                              </div>
                            );
                          },
                        },
                        {
                          title: "操作",
                          align: "right",
                          render: (_, n) => (
                            <TableRowActions name={n.name}>
                              <ActionButton
                                disabled={!legacyInventoryReady}
                                onClick={() => editNode(n.id)}
                                variant="ghost"
                              >
                                编辑
                              </ActionButton>
                              <AdminRowMenu
                                disabled={!legacyInventoryReady}
                                actions={[
                                  {
                                    label: "删除端点",
                                    accessibleLabel: `删除端点 ${n.name}`,
                                    destructive: true,
                                    run: () => confirmLegacyRemoval("nodes", n.id),
                                  },
                                ]}
                                name={n.name}
                              />
                            </TableRowActions>
                          ),
                        },
                      ]}
                      minWidth={750}
                      empty={searchEmpty}
                    />
                  ) : legacyInventoryReady ? (
                    <EmptyState
                      icon={<CloudServerOutlined aria-hidden="true" />}
                      title="暂无连接端点"
                      description="添加第三方代理或隧道目标（SOCKS5 / HTTP / VLESS / Shadowsocks / WireGuard / OpenVPN 等），供「线路」作为出口目标或分流去向统一复用。"
                      points={[
                        "受管服务器之间的中转由「线路」直接引用「监听端点」自动生成，无需在此重复添加",
                      ]}
                      action={
                        <ActionButton
                          leadingIcon={<PlusOutlined aria-hidden="true" />}
                          onClick={add}
                          variant="outline"
                        >
                          添加端点
                        </ActionButton>
                      }
                    />
                  ) : null)}
              </Section>
            )}
            {page === "services" && (
              <Tabs
                value={servicesTab}
                onValueChange={(value) => {
                  if (value === "plans" || value === "rates") setServicesTab(value);
                }}
                className="space-y-5"
              >
                <div className="border-b">
                  <ScrollableTabsList
                    aria-label="服务方案与倍率分类"
                    variant="line"
                    className="gap-2.5 px-0 sm:gap-5"
                  >
                    <TabsTrigger value="plans">服务方案</TabsTrigger>
                    <TabsTrigger value="rates">线路扣量倍率</TabsTrigger>
                  </ScrollableTabsList>
                </div>
                <TabsContent value="plans" className="mt-0 space-y-5">
                  <Section variant="plain">
                    {showInventoryToolbar && (
                      <ResourceToolbar
                        label={`查找${meta.title}`}
                        search={
                          <SearchField
                            ref={inventorySearch}
                            placeholder={`搜索${meta.title}`}
                            value={search}
                            onValueChange={(value) => {
                              setSearch(value);
                              setInventoryPage(1);
                            }}
                            aria-label={`搜索${meta.title}`}
                          />
                        }
                      />
                    )}
                    {(data.services || []).length ? (
                      <DataTable<Service>
                        page={inventoryPage}
                        onPageChange={setInventoryPage}
                        rowKey="id"
                        rows={(data.services || []).filter((s) => match(s.name))}
                        count={{
                          total: data.services.length,
                          unit: "个服务方案",
                          filtered: !!searchTerm,
                        }}
                        columns={[
                          {
                            title: "服务方案",
                            render: (_, s) => (
                              <button
                                type="button"
                                className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                                onClick={() => setServiceEditor({ value: s })}
                              >
                                {s.name}
                              </button>
                            ),
                          },
                          {
                            title: "额度",
                            render: (_, s) => (
                              <span className="font-medium tabular-nums">
                                {s.quotaBytes ? bytesLabel(s.quotaBytes) : "不限额"}
                              </span>
                            ),
                          },
                          {
                            title: "授权线路",
                            render: (_, s) => (
                              <Badge variant="secondary" className="tabular-nums font-normal">
                                {s.routeIds?.length || 0} 条线路
                              </Badge>
                            ),
                          },
                          {
                            title: "接入限制",
                            render: (_, s) => (
                              <>
                                <span className="grid gap-1">
                                  <span>
                                    {s.onlineIpLimit
                                      ? `${s.onlineIpLimit} 个在线 IP`
                                      : "IP 不限"}
                                  </span>
                                  <span>
                                    {s.connectionLimit
                                      ? `${s.connectionLimit} 条并发连接`
                                      : "并发数不限"}
                                  </span>
                                </span>
                                {!!s.entryRateBps && (
                                  <small className="muted block text-sm text-muted-foreground">
                                    单入口 {bitrateLabel(s.entryRateBps)}
                                  </small>
                                )}
                              </>
                            ),
                          },
                          {
                            title: "重置规则",
                            render: (_, s) =>
                              ({
                                monthly: "每月固定日",
                                anniversary: "按周期起点日每月重置",
                                "fixed-days": "固定天数",
                                none: "不自动重置",
                              })[s.cycle?.mode || "none"],
                          },
                          {
                            title: "操作",
                            align: "right",
                            render: (_, s) => (
                              <TableRowActions name={s.name}>
                                <ActionButton
                                  onClick={() => setServiceEditor({ value: s })}
                                  variant="ghost"
                                >
                                  编辑
                                </ActionButton>
                                <ActionButton
                                  variant="ghost"
                                  className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                                  aria-label={`删除 ${s.name}`}
                                  disabled={remove.isPending}
                                  onClick={() => {
                                    setError(null);
                                    const others = (data?.services || []).filter((item) => item.id !== s.id);
                                    setServiceDeletion({
                                      service: s,
                                      reassignTo: others[0]?.id || "",
                                      pending: false,
                                    });
                                  }}
                                >
                                  删除
                                </ActionButton>
                              </TableRowActions>
                            ),
                          },
                        ]}
                        minWidth={850}
                        empty={searchEmpty}
                      />
                    ) : query.isSuccess && query.fetchStatus === "idle" ? (
                      <EmptyState
                        icon={<Gauge aria-hidden="true" />}
                        title="暂无服务方案"
                        description="定义可复用的流量配额、可用线路与接入限制策略，统一授予用户或用户组。"
                        points={[
                          "集中配置周期额度、重置规则、授权线路及在线 IP、并发与速率上限",
                          "调整方案内容将同步更新所有关联成员，个别账号仍支持单独覆盖",
                        ]}
                        action={
                          <ActionButton
                            leadingIcon={<PlusOutlined aria-hidden="true" />}
                            onClick={add}
                            variant="outline"
                          >
                            新建方案
                          </ActionButton>
                        }
                      />
                    ) : null}
                  </Section>
                </TabsContent>
                <TabsContent value="rates" className="mt-0">
                  <RateSettings
                    routes={(data.publishedRoutes || []).map((r) => ({
                      ...r,
                      engine: "managed",
                      hops: [],
                      userIds: [],
                    }))}
                  />
                </TabsContent>
              </Tabs>
            )}
            {page === "activity" && (
              <Tabs
                value={activityTab}
                onValueChange={(value) => {
                  if (value === "audit" || value === "revisions") setActivityTab(value);
                }}
                className="space-y-5"
              >
                <div className="border-b">
                  <ScrollableTabsList
                    aria-label="变更记录分类"
                    variant="line"
                    className="gap-2.5 px-0 sm:gap-5"
                  >
                    <TabsTrigger value="audit">操作审计</TabsTrigger>
                    <TabsTrigger value="revisions">链路配置生成记录</TabsTrigger>
                  </ScrollableTabsList>
                </div>
                <TabsContent value="audit" className="mt-0">
                  <AuditLog
                    users={users}
                    services={data.services || []}
                    routes={[...routes, ...(data.publishedRoutes || [])]}
                  />
                </TabsContent>
                <TabsContent value="revisions" className="mt-0">
                  <Section title="链路配置生成记录" variant="plain">
                    {data.revisions.length ? (
                      <DataTable
                        rowKey="id"
                        rows={[...data.revisions].reverse()}
                        columns={[
                          {
                            title: "链路配置",
                            render: (_, v) =>
                              routes.find((r) => r.id === v.routeId)?.name ||
                              "已删除链路配置",
                          },
                          { title: "核心", accessor: "engine" },
                          {
                            title: "阶段",
                            render: (_, v) => <Status value={v.status} />,
                          },
                          {
                            title: "时间",
                            render: (_, v) => dateLabel(v.createdAt),
                          },
                          {
                            title: "操作",
                            align: "right",
                            render: (_, v) => (
                              <ActionButton
                                onClick={() => {
                                  setValidation({
                                    valid: v.status === "rendered",
                                    historical: true,
                                    diagnostics: [],
                                    artifacts: v.artifacts,
                                    revision: v,
                                    nativeChecked: v.nativeChecked,
                                  });
                                  setValidationName(
                                    routes.find((r) => r.id === v.routeId)
                                      ?.name || "配置记录",
                                  );
                                }}
                                variant="outline"
                              >
                                查看
                              </ActionButton>
                            ),
                          },
                        ]}
                      />
                    ) : (
                      <EmptyState
                        icon={<FileCode2 aria-hidden="true" />}
                        title="还没有配置记录"
                        description="下发或变更线路配置后，可随时回看当时的配置内容。"
                        action={
                          <ActionButton variant="outline" asChild>
                            <a href="#published-routes">前往线路</a>
                          </ActionButton>
                        }
                      />
                    )}
                  </Section>
                </TabsContent>
              </Tabs>
            )}
          </>
          );
        })()}
      </QueryState>
      </div>
      {route && data && (
        <RouteEditor
          initial={route}
          isNew={routeNew}
          state={data}
          onClose={() => setRoute(null)}
        />
      )}
      <EntityEditor
        entity={entity}
        state={data}
        onClose={() => setEntity(null)}
      />
      {serviceDeletion && (() => {
        const targetService = serviceDeletion.service;
        const otherServices = (data?.services || []).filter((item) => item.id !== targetService.id);
        const hasRefs = (serviceDeletion.groupCount || 0) > 0 || (serviceDeletion.userCount || 0) > 0;
        const runDelete = async (mode: "plain" | "reassign" | "detach") => {
          setServiceDeletion((cur) => cur && ({ ...cur, pending: true }));
          try {
            const params = new URLSearchParams();
            if (mode === "reassign" && serviceDeletion.reassignTo) {
              params.set("reassignTo", serviceDeletion.reassignTo);
            } else if (mode === "detach") {
              params.set("detachUsers", "true");
            }
            const qs = params.toString();
            await request(`/services/${encodeURIComponent(targetService.id)}${qs ? `?${qs}` : ""}`, {
              method: "DELETE",
            });
            void client.cancelQueries({ queryKey: ["admin-state"], exact: true });
            client.setQueryData<NonNullable<typeof query.data>>(["admin-state"], (current) => current && ({
              ...current,
              services: current.services.filter((record) => record.id !== targetService.id),
            }));
            void client.invalidateQueries({ queryKey: ["admin-state"], exact: true });
            void client.invalidateQueries({ queryKey: ["services"] });
            void client.invalidateQueries({ queryKey: ["user-groups"] });
            void client.invalidateQueries({ queryKey: ["users"] });
            setServiceDeletion(null);
            message.success(
              mode === "reassign"
                ? "已迁移引用并删除服务方案"
                : mode === "detach"
                  ? "已解除用户关联并删除服务方案"
                  : "已删除服务方案",
            );
          } catch (err) {
            if (err instanceof APIError && err.status === 409) {
              const details = err.details as { code?: string; groupCount?: number; userCount?: number; detail?: string } | undefined;
              if (details?.code === "SERVICE_IN_USE") {
                setServiceDeletion((cur) => cur && ({
                  ...cur,
                  pending: false,
                  groupCount: details.groupCount || 0,
                  userCount: details.userCount || 0,
                  detail: details.detail || err.message,
                }));
                return;
              }
            }
            setServiceDeletion((cur) => cur && ({ ...cur, pending: false }));
            setError(err instanceof Error ? err : new Error(String(err)));
          }
        };
        return (
          <TaskDialog
            title={`删除服务方案「${targetService.name}」？`}
            open
            pending={serviceDeletion.pending}
            onOpenChange={(open) => {
              if (!open && !serviceDeletion.pending) setServiceDeletion(null);
            }}
            footer={
              <div className="flex flex-wrap items-center justify-end gap-2">
                <ActionButton
                  variant="outline"
                  disabled={serviceDeletion.pending}
                  onClick={() => setServiceDeletion(null)}
                >
                  取消
                </ActionButton>
                {!hasRefs ? (
                  <ActionButton
                    variant="destructive"
                    pending={serviceDeletion.pending}
                    onClick={() => void runDelete("plain")}
                  >
                    删除方案
                  </ActionButton>
                ) : (
                  <>
                    {(serviceDeletion.groupCount || 0) === 0 && (
                      <ActionButton
                        variant="outline"
                        disabled={serviceDeletion.pending}
                        onClick={() => void runDelete("detach")}
                      >
                        解除关联并删除
                      </ActionButton>
                    )}
                    {otherServices.length > 0 && (
                      <ActionButton
                        variant="destructive"
                        disabled={!serviceDeletion.reassignTo || serviceDeletion.pending}
                        pending={serviceDeletion.pending}
                        onClick={() => void runDelete("reassign")}
                      >
                        迁移并删除
                      </ActionButton>
                    )}
                  </>
                )}
              </div>
            }
          >
            <div className="space-y-4">
              <p className="text-sm text-muted-foreground">
                删除后无法恢复。{!hasRefs && "若仍有用户组或用户引用该方案，可在此一键迁移或解除关联后删除。"}
              </p>
              {hasRefs && (
                <Notice tone="warning" title="该服务方案仍被引用">
                  <p>{serviceDeletion.detail}</p>
                  <p className="mt-1">你可以直接将受影响对象迁移到其他服务方案{(serviceDeletion.groupCount || 0) === 0 ? "，或一键解除用户关联" : ""}并删除。</p>
                </Notice>
              )}
              {hasRefs && otherServices.length > 0 && (
                <div className="space-y-1.5">
                  <label className="text-sm font-medium">迁移目标服务方案</label>
                  <ChoiceSelect
                    aria-label="迁移目标服务方案"
                    value={serviceDeletion.reassignTo}
                    onValueChange={(value) => setServiceDeletion((cur) => cur && ({ ...cur, reassignTo: value || "" }))}
                    options={otherServices.map((item) => ({ value: item.id, label: item.name }))}
                  />
                </div>
              )}
            </div>
          </TaskDialog>
        );
      })()}
      {serviceEditor && data && (
        <ServicePolicyEditor
          initial={serviceEditor.value}
          users={users}
          services={data.services || []}
          routes={data.publishedRoutes || []}
          onClose={() => setServiceEditor(null)}
          returnFocusFallback={() => page === "services" ? inventorySearch.current : null}
        />
      )}
      <TaskSheet
        title={`${validationName}的${displayedValidation?.historical ? "生成记录" : "配置检查"}`}
        open={!!validation}
        contentProps={{ inert: !validation }}
        bodyProps={{ className: "space-y-5" }}
        onClosed={() => {
          if (!validation) validationPresentation.current = null;
        }}
        onOpenChange={(open) => {
          if (!open) (() => setValidation(null))();
        }}
        size="lg"
      >
        {displayedValidation && (
          <>
            <Notice
              tone={
                displayedValidation.historical
                  ? "info"
                  : displayedValidation.valid
                    ? "success"
                    : "error"
              }
              title={
                displayedValidation.historical
                  ? "历史配置记录"
                  : displayedValidation.valid
                    ? "配置结构校验完成"
                    : "配置需要调整"
              }
            >
              {displayedValidation.historical
                ? "此处展示当时保存的配置记录。检查当前配置请重新校验；服务器应用情况请查看节点确认状态。"
                : displayedValidation.valid
                  ? "配置已生成并通过结构检查。服务器应用情况请查看节点确认状态。"
                  : displayedValidation.diagnostics.join(" ")}
            </Notice>
            {displayedValidation.historical && displayedValidation.revision && (
              <div className="grid gap-3 sm:grid-cols-2">
                <KeyValue label="记录状态">
                  <Status value={displayedValidation.revision.status} />
                </KeyValue>
                <KeyValue label="生成时间">
                  {dateLabel(displayedValidation.revision.createdAt)}
                </KeyValue>
              </div>
            )}
            <Accordion type="multiple">
              {[
                {
                  key: "technical",
                  label:
                    "\u6280\u672F\u8BE6\u60C5\u4E0E\u751F\u6210\u6587\u4EF6",
                  children: (
                    <>
                      {displayedValidation.diagnostics.map((d, i) => (
                        <p
                          key={i}
                          className="muted text-sm text-muted-foreground"
                        >
                          {d}
                        </p>
                      ))}
                      {displayedValidation.artifacts.map((a) => (
                        <div key={a.path} className="space-y-2">
                          <h3 className="font-mono text-xs [overflow-wrap:anywhere]">
                            {a.path}
                          </h3>
                          <CodePreview content={redact(a.content)} />
                        </div>
                      ))}
                    </>
                  ),
                },
              ].map((section) => (
                <AccordionItem key={section.key} value={String(section.key)}>
                  <AccordionTrigger>{section.label}</AccordionTrigger>
                  <AccordionContent
                    forceMount
                    className="space-y-4 data-[state=closed]:hidden"
                  >
                    {section.children}
                  </AccordionContent>
                </AccordionItem>
              ))}
            </Accordion>
          </>
        )}
      </TaskSheet>
      {outboundNodeDialog && (
        <ServerConnectorConnectionDialog
          key={outboundNodeDialog.connectorId}
          mode="outbound"
          program={outboundNodeDialog.program}
          schemaVersion="1.0"
          connectorId={outboundNodeDialog.connectorId}
          isNew={outboundNodeDialog.isNew}
          onEditingChange={() => {}}
          onClose={() => {
            outboundDialogSeq.current++;
            setOutboundNodeDialog(null);
          }}
          onApply={async (nextProgram) => {
            const updated = (nextProgram.connectors || []).find(
              (c) => c.id === outboundNodeDialog.connectorId,
            );
            if (!updated) return false;
            const payload = nodeFromConnector(updated, outboundNodeDialog.existing);
            const url = outboundNodeDialog.isNew
              ? "/nodes"
              : `/nodes/${encodeURIComponent(payload.id)}`;
            try {
              await request<NodeRecord>(url, {
                method: outboundNodeDialog.isNew ? "POST" : "PUT",
                body: JSON.stringify(payload),
              });
              void client.invalidateQueries({ queryKey: ["admin-state"] });
              void client.invalidateQueries({ queryKey: ["nodes"] });
              void client.invalidateQueries({ queryKey: ["instance-deployments"] });
              toast.success("连接端点已保存；在「线路」中选用并确认应用后生效。");
              return true;
            } catch (err) {
              setError(err as Error);
              throw err;
            }
          }}
        />
      )}
    </>
  );
}
function RouteEditor({
  initial,
  isNew,
  state,
  onClose,
}: {
  initial: RouteRecord;
  isNew: boolean;
  state: State;
  onClose: () => void;
}) {
  const [draft, setDraft] = useState(initial);
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);
  const { confirm, confirming } = useDiscardConfirmation(initial.id);
  const changed = JSON.stringify(draft) !== JSON.stringify(initial);
  const [view, setView] = useState("ordered");
  const [positions, setPositions] = useState<
    Record<
      string,
      {
        x: number;
        y: number;
      }
    >
  >({});
  const [error, setError] = useState<Error | null>(null);
  const [announcement, setAnnouncement] = useState("");
  const client = useQueryClient();
  const message = toast;
  const capability = state.capabilities.find((c) => c.id === draft.engine);
  const maxHops = capability?.maxHops || 2;
  const save = useMutation({
    mutationFn: (value: RouteRecord) => saveRecord("routes", value, isNew),
    onSuccess: () => {
      client.invalidateQueries({ queryKey: ["admin-state"] });
      if (!active.current) return;
      message.success("链路配置草稿已保存");
      onClose();
    },
    onError: (failure) => {
      if (active.current) setError(failure);
    },
  });
  useUnsavedChanges(changed || save.isPending);
  const close = () => {
    if (save.isPending || confirming) return;
    if (!changed) return onClose();
    confirm(
      {
        title: "放弃未保存的链路配置修改？",
        description: "当前链路配置草稿尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => onClose(),
    );
  };
  const updateHops = (hops: string[]) => {
    if (new Set(hops).size !== hops.length) {
      setError(new Error("链路配置不能重复使用同一端点。"));
      return;
    }
    setError(null);
    setDraft({ ...draft, hops });
    setAnnouncement(
      `路径已更新：${hops.map((id) => state.nodes.find((n) => n.id === id)?.name).join("，然后到")}`,
    );
  };
  const connect = (connection: FlowConnection) => {
    try {
      updateHops(
        connectHop(draft.hops, connection.source!, connection.target!, maxHops),
      );
    } catch (e) {
      setError(e as Error);
    }
  };
  const graphNodes = state.nodes.map((n, i) => ({
    id: n.id,
    position: positions[n.id] || {
      x: 80 + (i % 3) * 230,
      y: 60 + Math.floor(i / 3) * 160,
    },
    data: {
      label: (
        <div>
          <strong>{n.name}</strong>
          <small>{n.region || n.protocol}</small>
          {draft.hops.includes(n.id) && (
            <Badge variant="secondary">
              {draft.hops.indexOf(n.id) === 0
                ? "入口"
                : draft.hops.indexOf(n.id) === draft.hops.length - 1
                  ? "出口"
                  : "中转"}
            </Badge>
          )}
        </div>
      ),
    },
    style: {
      border: draft.hops.includes(n.id)
        ? "2px solid var(--primary)"
        : "1px solid var(--border)",
      borderRadius: 12,
      width: 160,
      padding: 12,
    },
    sourcePosition: "right" as never,
    targetPosition: "left" as never,
  }));
  const edges = draft.hops.slice(1).map((id, i) => ({
    id: `${draft.hops[i]}-${id}`,
    source: draft.hops[i],
    target: id,
    markerEnd: { type: "arrowclosed" as MarkerType, color: "var(--primary)" },
    style: { stroke: "var(--primary)", strokeWidth: 2.5 },
  }));
  return (
    <TaskPage
      title={isNew ? "新建链路配置" : `编辑链路配置 ${initial.name}`}
      open
      onOpenChange={(open) => {
        if (!open) close();
      }}
      pending={save.isPending}
      size="xl"
      footer={
        <div className="flex w-full flex-wrap items-center justify-end gap-2">
          <ActionButton
            variant="outline"
            disabled={save.isPending || confirming}
            onClick={close}
          >
            取消
          </ActionButton>
          <ActionButton
            disabled={!draft.name.trim() || !draft.hops.length || confirming}
            pending={save.isPending}
            onClick={() => save.mutate(structuredClone(draft))}
            variant="default"
          >
            保存草稿
          </ActionButton>
        </div>
      }
    >
      <ErrorNotice error={error} />
      <div inert={save.isPending || confirming} className="space-y-6">
        <div className="form-grid grid gap-5 sm:grid-cols-2">
          <label className="grid gap-2 text-sm font-medium">
            链路配置名称
            <Input
              aria-label="链路配置名称"
              value={draft.name}
              placeholder="例如：欧洲 → 英国"
              onChange={(e) => setDraft({ ...draft, name: e.target.value })}
            />
          </label>
          <label className="grid gap-2 text-sm font-medium">
            配置目标
            <ChoiceSelect
              value={draft.engine}
              options={state.capabilities.map((c) => ({
                value: c.id,
                label: c.name,
              }))}
              onValueChange={(engine) => {
                if (engine) setDraft({ ...draft, engine });
              }}
            />
          </label>
        </div>
        <div className="section-heading flex flex-wrap items-start justify-between gap-4 [&_h2]:text-lg [&_h2]:font-semibold [&_p]:text-sm [&_p]:text-muted-foreground">
          <div>
            <h2>连接路径</h2>
            <p>入口 → 中转 → 出口。单个端点即为直连。</p>
          </div>
          <Tabs value={view} onValueChange={setView}>
            {
              <>
                <ScrollableTabsList>
                  {[
                    { key: "ordered", label: "\u987A\u5E8F\u7F16\u8F91" },
                    { key: "graph", label: "\u56FE\u5F62\u7F16\u8F91" },
                  ].map((tab) => (
                    <TabsTrigger key={tab.key} value={String(tab.key)}>
                      {tab.label}
                    </TabsTrigger>
                  ))}
                </ScrollableTabsList>
              </>
            }
          </Tabs>
        </div>
        <div aria-live="polite" className="sr-only">
          {announcement}
        </div>
        {view === "graph" && (
          <>
            <div className="graph-canvas h-96 overflow-hidden rounded-lg border">
              <RouteGraph
                ariaLabelConfig={{
                  "controls.zoomIn.ariaLabel": "放大",
                  "controls.zoomOut.ariaLabel": "缩小",
                  "controls.fitView.ariaLabel": "适应画布",
                }}
                nodes={graphNodes}
                edges={edges}
                onNodesChange={(changes) =>
                  setPositions((previous) => {
                    const next = { ...previous };
                    for (const change of changes)
                      if (change.type === "position" && change.position)
                        next[change.id] = change.position;
                    return next;
                  })
                }
                onConnect={connect}
                onNodeClick={(_, node) => {
                  if (!draft.hops.length) updateHops([node.id]);
                }}
                fitView
                minZoom={0.3}
                maxZoom={1.5}
                deleteKeyCode={null}
                aria-label="链路拓扑编辑"
              ></RouteGraph>
            </div>
            <p className="muted text-sm text-muted-foreground">
              点击端点选择入口，从当前末端连向下一跳；拖动仅调整画布位置。
            </p>
          </>
        )}
        {view === "ordered" && (
          <div className="ordered-path space-y-3">
            {draft.hops.map((id, index) => (
              <div
                className="hop-row flex flex-wrap items-center gap-2 rounded-lg border p-3 [&>[role=combobox]]:min-w-48 [&>[role=combobox]]:flex-1"
                key={`${index}-${id}`}
              >
                <span className="hop-position min-w-12 text-sm font-medium text-muted-foreground">
                  {index === 0
                    ? "入口"
                    : index === draft.hops.length - 1
                      ? "出口"
                      : `中转 ${index}`}
                </span>
                <ChoiceSelect
                  aria-label={`第 ${index + 1} 跳端点`}
                  value={id}
                  options={state.nodes.map((n) => ({
                    value: n.id,
                    label: (
                      <span className="grid gap-1">
                        <span>{n.name}</span>
                        {n.region && (
                          <>
                            {" "}
                            <span className="text-xs font-normal text-muted-foreground">
                              {n.region}
                            </span>
                          </>
                        )}
                      </span>
                    ),
                    disabled: draft.hops.includes(n.id) && n.id !== id,
                  }))}
                  onValueChange={(next) => {
                    if (next)
                      updateHops(
                        draft.hops.map((h, i) => (i === index ? next : h)),
                      );
                  }}
                />
                <ActionButton
                  aria-label={`上移第 ${index + 1} 跳`}
                  leadingIcon={<ArrowUpOutlined aria-hidden="true" />}
                  disabled={index === 0}
                  onClick={() =>
                    updateHops(moveItem(draft.hops, index, index - 1))
                  }
                  variant="ghost"
                />
                <ActionButton
                  aria-label={`下移第 ${index + 1} 跳`}
                  leadingIcon={<ArrowDownOutlined aria-hidden="true" />}
                  disabled={index === draft.hops.length - 1}
                  onClick={() =>
                    updateHops(moveItem(draft.hops, index, index + 1))
                  }
                  variant="ghost"
                />
                <ActionButton
                  aria-label={`移除第 ${index + 1} 跳`}
                  leadingIcon={<DeleteOutlined aria-hidden="true" />}
                  onClick={() =>
                    updateHops(draft.hops.filter((_, i) => i !== index))
                  }
                  variant="ghost"
                />
              </div>
            ))}
            <ChoiceSelect
              className="add-hop w-full"
              value={undefined}
              disabled={draft.hops.length >= maxHops}
              aria-label="添加下一跳"
              placeholder={draft.hops.length ? "＋ 添加下一跳" : "选择入口端点"}
              options={state.nodes
                .filter((n) => !draft.hops.includes(n.id))
                .map((n) => ({
                  value: n.id,
                  label: (
                    <span className="grid gap-1">
                      <span>{n.name}</span>
                      {n.region && (
                        <>
                          {" "}
                          <span className="text-xs font-normal text-muted-foreground">
                            {n.region}
                          </span>
                        </>
                      )}
                    </span>
                  ),
                }))}
              onValueChange={(id) => {
                if (id) updateHops([...draft.hops, id]);
              }}
            />
            {draft.hops.length >= maxHops && (
              <p className="muted text-sm text-muted-foreground">
                当前核心的已验证路径长度为 {maxHops} 跳。
              </p>
            )}
          </div>
        )}
        <div className="settings-section space-y-4 border-t pt-6 [&>h2]:font-semibold">
          <h2>访问授权</h2>
          <label className="standalone-label grid gap-2 text-sm font-medium">
            可使用此链路配置的用户
            <MultiChoice
              value={draft.userIds}
              options={state.users.map((u) => ({ value: u.id, label: u.name }))}
              onValueChange={(userIds) => setDraft({ ...draft, userIds })}
            />
          </label>
        </div>
        <Accordion type="multiple">
          {[
            {
              key: "advanced",
              label: "\u9AD8\u7EA7\uFF1A\u8F93\u51FA\u547D\u540D",
              children: (
                <label className="standalone-label grid gap-2 text-sm font-medium">
                  订阅显示名称模板
                  <Input
                    value={draft.nameTemplate}
                    placeholder="{route} {region}"
                    onChange={(e) =>
                      setDraft({ ...draft, nameTemplate: e.target.value })
                    }
                  />
                  <small>
                    可用 {"{route}"}、{"{region}"}、{"{engine}"}、{"{id}"}
                    ；修改显示名称不影响已有的授权引用。
                  </small>
                </label>
              ),
            },
          ].map((section) => (
            <AccordionItem key={section.key} value={String(section.key)}>
              <AccordionTrigger>{section.label}</AccordionTrigger>
              <AccordionContent
                forceMount
                className="space-y-4 data-[state=closed]:hidden"
              >
                {section.children}
              </AccordionContent>
            </AccordionItem>
          ))}
        </Accordion>
      </div>
    </TaskPage>
  );
}
const quotaInputError =
  "请输入可精确换算为整数字节的非负十进制数，且不超过安全范围；0 为不限额。";
const unsafeQuotaError =
  "当前账号额度超出网页可精确保存的范围。为避免改写额度，名称和启用状态也暂不能保存；请取消编辑。";

const entityCreationCloseWarning = (kind: "nodes" | "users") =>
  `${kind === "nodes" ? "端点" : "用户"}可能已经创建，关闭不会撤销创建。再次添加会开始新的创建。`;
const sameCreatedUser = (submitted: UserRecord, current: UserRecord) =>
  submitted.id === current.id &&
  submitted.name === current.name &&
  submitted.enabled === current.enabled &&
  submitted.quotaBytes === current.quotaBytes;

// Keep the original controls mounted: raw input text and protocol drafts belong
// to this task even while recovery replaces editing with a result-check decision.
function EndpointSubmissionDetails({
  task,
  recovering,
  children,
}: {
  task: object | null;
  recovering: boolean;
  children: ReactNode;
}) {
  const [expandedTask, setExpandedTask] = useState<object | null>(null);
  if (!task) return children;
  const expanded = !recovering || expandedTask === task;
  return (
    <Collapsible
      open={expanded}
      onOpenChange={(open) => setExpandedTask(open ? task : null)}
    >
      {recovering && (
        <CollapsibleTrigger asChild>
          <Button
            variant="ghost"
            className="mb-3 min-h-11 sm:min-h-9 w-full justify-between"
          >
            查看本次提交
            <ChevronDown
              aria-hidden="true"
              className="transition-transform [[data-state=open]>&]:rotate-180 motion-reduce:transition-none"
            />
          </Button>
        </CollapsibleTrigger>
      )}
      <CollapsibleContent
        forceMount
        hidden={!expanded}
        className="data-[state=open]:overflow-visible"
      >
        {children}
      </CollapsibleContent>
    </Collapsible>
  );
}

export function EntityEditor({
  entity,
  state: _state,
  onOpenEntitlement,
  onCreatedAndAuthorize,
  onClose,
}: {
  entity: {
    kind: "nodes" | "users";
    value: NodeRecord | UserRecord | null;
  } | null;
  state?: State;
  onOpenEntitlement?: (user: UserRecord) => void;
  onCreatedAndAuthorize?: (user: UserRecord) => void;
  onClose: () => void;
}) {
  // Task ownership closes immediately; only the last committed presentation
  // remains while Radix finishes the exit animation.
  const presentation = useRef(entity);
  useLayoutEffect(() => {
    if (entity) presentation.current = entity;
  }, [entity]);
  const displayEntity = entity || presentation.current;
  const formId = useId();
  const [form] = useForm(),
    client = useQueryClient(),
    message = toast;
  // Subscribe for rendering; dismissal reads the current form store below.
  useWatch([], { form, preserve: true });
  const [baseline, setBaseline] = useState("");
  // NumericInput's Number value is display-only: keep decimal intent before rounding.
  const quotaText = useRef("100");
  const [quotaEdited, setQuotaEdited] = useState(false);
  const unsafeQuota =
    entity?.kind === "users" &&
    !!entity.value &&
    (!Number.isSafeInteger((entity.value as UserRecord).quotaBytes) ||
      (entity.value as UserRecord).quotaBytes < 0);
  const hasChanges = () =>
    !!entity &&
    baseline !== "" &&
    (quotaEdited || JSON.stringify(form.getFieldsValue(true)) !== baseline);
  const changed = hasChanges();
  const submitButton = useRef<HTMLButtonElement>(null);
  const submitting = useRef<typeof entity>(null);
  const owner = useRef(entity);
  owner.current = entity;
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);
  const { confirm, confirming } = useDiscardConfirmation(
    entity ? `${entity.kind}:${entity.value?.id || "new"}` : "closed",
  );
  type CreationAttempt = {
    task: NonNullable<typeof entity>;
    record: UserRecord | NodeRecord;
    phase:
      | "submitting"
      | "uncertain"
      | "checking"
      | "absent"
      | "different"
      | "created";
    decisionRevision: number;
    mayHaveCommitted: boolean;
    current?: UserRecord | NodeRecord;
    checkError?: Error;
  };
  const creationID = useRef<{
    task: NonNullable<typeof entity>;
    id: string;
  } | null>(null);
  const creationOwner = useRef<CreationAttempt | null>(null);
  const creationDecisionRevision = useRef(0);
  const openAuthorizeOnSuccess = useRef(false);
  const [creation, setCreation] = useState<CreationAttempt | null>(null);
  const updateCreation = (next: CreationAttempt | null) => {
    creationOwner.current = next;
    setCreation(next);
  };
  const ownsCreation = (attempt: CreationAttempt) =>
    active.current &&
    owner.current === attempt.task &&
    creationOwner.current === attempt;
  const currentCreation = creation?.task === entity ? creation : null;
  const recovering =
    !!currentCreation && currentCreation.phase !== "submitting";
  const completedCreation = currentCreation?.phase === "created";
  const creationNoun = entity?.kind === "nodes" ? "端点" : "用户";
  const creationCloseWarning = entityCreationCloseWarning(
    entity?.kind || "users",
  );
  const sameCreation = (
    attempt: CreationAttempt,
    current: UserRecord | NodeRecord,
  ) =>
    attempt.task.kind === "nodes"
      ? sameCreatedNode(attempt.record as NodeRecord, current as NodeRecord)
      : sameCreatedUser(attempt.record as UserRecord, current as UserRecord);
  const refreshNodeCreation = () => {
    if (creationOwner.current?.task.kind === "nodes") {
      client.invalidateQueries({ queryKey: ["admin-state"] });
      client.invalidateQueries({ queryKey: ["nodes"] });
    }
  };
  const mutation = useMutation({
    mutationFn: ({
      values,
      task,
      quotaBytes,
      creationAttempt,
    }: {
      values: Record<string, unknown>;
      task: NonNullable<typeof entity>;
      quotaBytes?: number;
      creationAttempt?: CreationAttempt;
    }) => {
      if (creationAttempt)
        return creationAttempt.task.kind === "nodes"
          ? createNode(creationAttempt.record as NodeRecord)
          : createUser(creationAttempt.record as UserRecord);
      const value = {
        ...task.value,
        ...values,
        id: task.value?.id || newID(task.kind.slice(0, -1)),
      } as Record<string, any>;
      if (task.kind === "users") {
        const bytes = task.value
          ? (task.value as UserRecord).quotaBytes
          : quotaBytes;
        if (!Number.isSafeInteger(bytes) || Number(bytes) < 0)
          throw new Error(task.value ? unsafeQuotaError : quotaInputError);
        value.quotaBytes = bytes;
      }
      delete value.quotaGiB;
      return saveRecord(
        task.kind,
        task.kind === "users"
          ? {
              id: value.id,
              name: value.name,
              enabled: value.enabled,
              quotaBytes: value.quotaBytes,
              usedBytes: value.usedBytes || 0,
            }
          : normalizeConnection(value as NodeRecord),
        !task.value,
      );
    },
    onSuccess: (saved, { task, creationAttempt }) => {
      client.invalidateQueries({ queryKey: ["admin-state"] });
      client.invalidateQueries({ queryKey: ["effective-policy"] });
      if (task.kind === "users") {
        client.invalidateQueries({ queryKey: ["security-accounts"] });
        client.invalidateQueries({ queryKey: ["admin-state-users"] });
        client.invalidateQueries({ queryKey: ["announcement-users"] });
      }
      if (task.kind === "nodes") {
        client.invalidateQueries({ queryKey: ["nodes"] });
      }
      if (!active.current || owner.current !== task) return;
      if (creationAttempt) {
        if (!ownsCreation(creationAttempt)) return;
        if (!sameCreation(creationAttempt, saved as UserRecord | NodeRecord)) {
          updateCreation({
            ...creationAttempt,
            phase: "different",
            mayHaveCommitted: true,
            current: saved as UserRecord | NodeRecord,
          });
          return;
        }
        if (
          creationAttempt.decisionRevision !== creationDecisionRevision.current
        ) {
          // A newer navigation decision owns dismissal. Keep the confirmed
          // result available after Stay rather than closing behind that decision.
          updateCreation({
            ...creationAttempt,
            phase: "created",
            current: saved as UserRecord | NodeRecord,
          });
          return;
        }
      }
      if (task.kind === "users" && !task.value && onCreatedAndAuthorize) {
        if (openAuthorizeOnSuccess.current) {
          openAuthorizeOnSuccess.current = false;
          message.success("已保存，请继续配置授权");
          onCreatedAndAuthorize(saved as UserRecord);
          return;
        }
        message.success("已保存", {
          action: {
            label: "配置授权",
            onClick: () => onCreatedAndAuthorize(saved as UserRecord),
          },
        });
        onClose();
        return;
      }
      message.success("已保存");
      onClose();
    },
    onError: (error, { creationAttempt }) => {
      if (creationAttempt?.task.kind === "nodes")
        client.invalidateQueries({ queryKey: ["admin-state"] });
      if (!creationAttempt || !ownsCreation(creationAttempt)) return;
      // A rejection of a retry says nothing about an earlier uncertain request.
      if (
        (error instanceof UserCreationError ||
          error instanceof NodeCreationError) &&
        error.outcome === "rejected" &&
        !creationAttempt.mayHaveCommitted
      )
        updateCreation(null);
      else
        updateCreation({
          ...creationAttempt,
          phase: "uncertain",
          mayHaveCommitted: true,
        });
    },
    onSettled: (_saved, _error, { task }) => {
      if (submitting.current === task) submitting.current = null;
    },
  });
  const pending =
    !!entity && mutation.isPending && mutation.variables?.task === entity;
  useUnsavedChanges(
    !completedCreation && (changed || pending || !!currentCreation),
    currentCreation ? creationCloseWarning : undefined,
    () => {
      const attempt = creationOwner.current;
      if (!attempt || !ownsCreation(attempt)) return;
      creationDecisionRevision.current++;
      refreshNodeCreation();
      if (attempt.phase === "checking")
        updateCreation({ ...attempt, phase: "uncertain" });
    },
  );
  const checkCreation = async () => {
    const attempt = creationOwner.current;
    if (
      !attempt ||
      !ownsCreation(attempt) ||
      confirming ||
      ["submitting", "checking"].includes(attempt.phase)
    )
      return;
    const checking: CreationAttempt = {
      ...attempt,
      phase: "checking",
      checkError: undefined,
    };
    updateCreation(checking);
    try {
      // Never use a cached list or update a newer task from this readback.
      const snapshot = await loadState();
      if (!ownsCreation(checking)) return;
      let current: UserRecord | NodeRecord | undefined;
      if (attempt.task.kind === "nodes") {
        if (!Array.isArray(snapshot?.nodes))
          throw new Error("未能读取端点列表，请重新检查。");
        if (
          snapshot.nodes.some((node) => !isPersistedInventoryNode(node)) ||
          new Set(snapshot.nodes.map((node) => node.id)).size !==
            snapshot.nodes.length
        )
          throw new Error("未能读取端点列表，请重新检查。");
        const matched = snapshot.nodes.find(
          (node) => node.id === attempt.record.id,
        );
        current = matched ? readNodeRecord(matched) || matched : undefined;
      } else {
        if (!Array.isArray(snapshot?.users))
          throw new Error("未能读取用户列表，请重新检查。");
        current = snapshot.users.find((user) => user.id === attempt.record.id);
      }
      if (!current) {
        updateCreation({ ...checking, phase: "absent" });
      } else if (sameCreation(attempt, current)) {
        client.invalidateQueries({ queryKey: ["admin-state"] });
        message.success(
          `已确认${attempt.task.kind === "nodes" ? "端点" : "用户"}已创建`,
        );
        onClose();
      } else {
        updateCreation({ ...checking, phase: "different", current });
        client.invalidateQueries({ queryKey: ["admin-state"] });
      }
    } catch (error) {
      if (ownsCreation(checking))
        updateCreation({
          ...checking,
          phase: "uncertain",
          checkError:
            attempt.task.kind === "nodes"
              ? new Error("未能读取端点列表，请重新检查。")
              : error instanceof Error
                ? error
                : new Error("未能读取用户列表，请重新检查。"),
        });
    }
  };
  const retryCreation = () => {
    const attempt = creationOwner.current;
    if (
      !attempt ||
      !ownsCreation(attempt) ||
      confirming ||
      attempt.phase !== "absent" ||
      submitting.current === entity
    )
      return;
    const retry: CreationAttempt = {
      ...attempt,
      phase: "submitting",
      decisionRevision: creationDecisionRevision.current,
      checkError: undefined,
    };
    updateCreation(retry);
    submitting.current = attempt.task;
    // This is the same submitted snapshot under an atomic absence precondition,
    // never an upsert or permission inferred from the absent list result.
    mutation.mutate({ task: attempt.task, values: {}, creationAttempt: retry });
  };
  useLayoutEffect(() => {
    creationID.current = null;
    creationDecisionRevision.current = 0;
    openAuthorizeOnSuccess.current = false;
    updateCreation(null);
    if (!entity) {
      setBaseline("");
      return;
    }
    mutation.reset();
    form.resetFields();
    quotaText.current = "100";
    setQuotaEdited(false);
    const value = entity.value;
    form.setFieldsValue(
      value
        ? {
            ...value,
            ...("quotaBytes" in value
              ? { quotaGiB: value.quotaBytes / 1024 ** 3 }
              : {}),
          }
        : { enabled: true, port: 1080, protocol: "socks", quotaGiB: 100 },
    );
    setBaseline(JSON.stringify(form.getFieldsValue(true)));
  }, [entity, form]);
  const close = () => {
    if (!entity || !active.current || owner.current !== entity) return;
    if (pending || (!!entity && submitting.current === entity) || confirming)
      return;
    if (completedCreation) return onClose();
    if (currentCreation) {
      // A close decision is newer intent than an outstanding readback. Returning
      // to this task may check again; the old read must not dismiss that decision.
      if (currentCreation.phase === "checking")
        updateCreation({ ...currentCreation, phase: "uncertain" });
      confirm(
        {
          title: "关闭创建窗口？",
          description: creationCloseWarning,
          confirmLabel: "关闭窗口",
          cancelLabel: "继续检查",
        },
        () => {
          refreshNodeCreation();
          onClose();
        },
      );
      return;
    }
    if (!hasChanges()) return onClose();
    confirm(
      {
        title: "放弃未保存的修改？",
        description:
          entity?.kind === "nodes"
            ? "当前端点修改尚未保存。"
            : "当前用户修改尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => onClose(),
    );
  };
  const title = displayEntity?.kind === "nodes" ? "端点" : "用户";
  const endpointRecovery =
    currentCreation?.task.kind === "nodes" &&
    (recovering || currentCreation.mayHaveCommitted);
  const submittedEndpoint = endpointRecovery
    ? (currentCreation.record as NodeRecord)
    : null;
  const creationNotice = currentCreation &&
    (recovering || endpointRecovery) && (
      <Notice
        tone={completedCreation ? "success" : "warning"}
        title={
          completedCreation
            ? `${creationNoun}已创建`
            : currentCreation.phase === "absent"
              ? `暂未找到本次创建的${creationNoun}`
              : currentCreation.phase === "different"
                ? `已有${creationNoun}的资料与本次提交不同`
                : `尚未确认${creationNoun}是否创建`
        }
      >
        {completedCreation
          ? `本次创建已完成。关闭窗口不会删除${creationNoun}。`
          : currentCreation.phase === "absent"
            ? `之前的请求仍可能完成。重试只会继续本次创建，不会覆盖已有${creationNoun}。`
            : currentCreation.phase === "different"
              ? `未覆盖现有资料。请在${creationNoun}列表中检查，再决定是否编辑。`
              : "已保留本次提交，确认结果前暂不能修改。请检查创建结果；关闭不会撤销可能已完成的创建。"}
        {currentCreation.phase === "different" && currentCreation.current && (
          <div className="mt-2 space-y-1">
            <KeyValue label={`现有${creationNoun}名称`}>
              {currentCreation.current.name}
            </KeyValue>
            {currentCreation.task.kind === "nodes" ? (
              <>
                <KeyValue label="连接地址">
                  {(currentCreation.current as NodeRecord).host}:
                  {(currentCreation.current as NodeRecord).port}
                </KeyValue>
                <KeyValue label="协议">
                  {(currentCreation.current as NodeRecord).protocol}
                </KeyValue>
              </>
            ) : (
              <>
                <KeyValue label="账号状态">
                  {(currentCreation.current as UserRecord).enabled
                    ? "已启用"
                    : "已停用"}
                </KeyValue>
                <KeyValue label="账号基础额度">
                  {(currentCreation.current as UserRecord).quotaBytes === 0
                    ? "不限额"
                    : bytesLabel(
                        (currentCreation.current as UserRecord).quotaBytes,
                      )}
                </KeyValue>
              </>
            )}
          </div>
        )}
        <ErrorNotice error={currentCreation.checkError} />
      </Notice>
    );
  const footerActions = (
    <div className="form-footer flex w-full flex-wrap items-center justify-end gap-2">
      {!completedCreation && (
        <ActionButton
          disabled={pending || confirming}
          onClick={close}
          variant="outline"
        >
          取消
        </ActionButton>
      )}
      {currentCreation?.phase === "absent" && (
        <ActionButton
          variant="outline"
          disabled={confirming}
          onClick={checkCreation}
        >
          检查创建结果
        </ActionButton>
      )}
      {displayEntity?.kind === "users" &&
        !displayEntity.value &&
        !completedCreation &&
        !recovering &&
        onCreatedAndAuthorize && (
          <ActionButton
            type="button"
            variant="outline"
            disabled={pending || confirming || unsafeQuota}
            onClick={() => {
              openAuthorizeOnSuccess.current = true;
              form.submit();
            }}
          >
            保存并配置授权
          </ActionButton>
        )}
      <ActionButton
        ref={submitButton}
        form={recovering ? undefined : formId}
        type={recovering ? "button" : "submit"}
        onClick={
          completedCreation
            ? close
            : recovering
              ? currentCreation?.phase === "absent"
                ? retryCreation
                : checkCreation
              : () => {
                  openAuthorizeOnSuccess.current = false;
                }
        }
        keepFocusableWhilePending
        pending={pending || currentCreation?.phase === "checking"}
        disabled={confirming || unsafeQuota}
        aria-label={
          completedCreation
            ? "完成"
            : recovering
              ? currentCreation?.phase === "absent"
                ? "重试本次创建"
                : "检查创建结果"
              : "保存"
        }
        aria-busy={pending || currentCreation?.phase === "checking"}
        variant="default"
      >
        {completedCreation
          ? "完成"
          : recovering
            ? currentCreation?.phase === "absent"
              ? "重试本次创建"
              : "检查创建结果"
            : "保存"}
      </ActionButton>
    </div>
  );
  const entityContent = (
    <>
      {submittedEndpoint && (
        <div className="mb-3 space-y-2 text-sm [overflow-wrap:anywhere]">
          <KeyValue label="端点名称">{submittedEndpoint.name}</KeyValue>
          <KeyValue label="连接地址">
            {submittedEndpoint.host}:{submittedEndpoint.port}
          </KeyValue>
          <KeyValue label="协议">{submittedEndpoint.protocol}</KeyValue>
        </div>
      )}
      <EndpointSubmissionDetails
        task={displayEntity?.kind === "nodes" ? displayEntity : null}
        recovering={endpointRecovery}
      >
        <AppForm
          id={formId}
          form={form}
          disabled={pending || confirming || !!currentCreation}
          onFinish={(v) => {
            if (
              !entity ||
              !active.current ||
              owner.current !== entity ||
              confirming ||
              unsafeQuota ||
              pending ||
              creationOwner.current?.task === entity ||
              submitting.current === entity
            )
              return;
            const values = structuredClone(v);
            let quotaBytes: number | undefined;
            if (entity.kind === "users" && !entity.value) {
              try {
                quotaBytes = measuredBytes(quotaText.current, "GiB");
              } catch {
                form.setFields([
                  { name: "quotaGiB", errors: [quotaInputError] },
                ]);
                return;
              }
            }
            submitting.current = entity;
            const submit = submitButton.current;
            if (submit?.form?.contains(document.activeElement)) submit.focus();
            let creationAttempt: CreationAttempt | undefined;
            if (!entity.value) {
              if (creationID.current?.task !== entity)
                creationID.current = {
                  task: entity,
                  id: newID(entity.kind === "nodes" ? "node" : "user"),
                };
              creationAttempt = {
                task: entity,
                record:
                  entity.kind === "nodes"
                    ? nodeCreationSnapshot(
                        normalizeConnection({
                          ...values,
                          id: creationID.current.id,
                        } as NodeRecord) as NodeRecord,
                      )
                    : {
                        id: creationID.current.id,
                        name: String(values.name),
                        enabled: !!values.enabled,
                        quotaBytes: quotaBytes!,
                        usedBytes: 0,
                      },
                phase: "submitting",
                decisionRevision: creationDecisionRevision.current,
                mayHaveCommitted: false,
              };
              updateCreation(creationAttempt);
            }
            mutation.mutate({
              values,
              task: entity,
              quotaBytes,
              creationAttempt,
            });
          }}
        >
          {!recovering && <ErrorNotice error={mutation.error} />}
          {!endpointRecovery && creationNotice}
          {unsafeQuota && (
            <Notice tone="warning" title="暂不能保存此账号">
              {unsafeQuotaError}
            </Notice>
          )}
          <div
            className={
              displayEntity?.kind === "nodes"
                ? "grid gap-4 rounded-lg border bg-card p-5 sm:grid-cols-[minmax(0,1fr)_10rem] sm:p-6"
                : undefined
            }
          >
            <AppField
              name="name"
              label={`${title}名称`}
              rules={[{ required: true, message: "请输入名称" }]}
            >
              <Input />
            </AppField>
            {displayEntity?.kind === "nodes" && (
              <AppField name="region" label="地区">
                <Input placeholder="例如：UK" />
              </AppField>
            )}
          </div>
          {displayEntity?.kind === "nodes" ? (
            <>
              <ConnectionFields prefix={[]} sectioned showAddressLegend={false} />
              <div className="rounded-lg border bg-card px-5 py-2 sm:px-6">
              <Accordion type="multiple">
                <AccordionItem value="metadata" className="border-b-0">
                  <AccordionTrigger>核心与标签</AccordionTrigger>
                  <AccordionContent
                    forceMount
                    className="space-y-4 data-[state=closed]:hidden"
                  >
                    <div className="grid gap-5 sm:grid-cols-2">
                      <AppField name="coreId" label="核心实例 ID">
                        <Input />
                      </AppField>
                      <AppField name="coreVersion" label="核心版本">
                        <Input />
                      </AppField>
                    </div>
                    <AppField name="tags" label="标签" trigger="onValueChange">
                      <MultiChoice creatable options={[]} />
                    </AppField>
                  </AccordionContent>
                </AccordionItem>
              </Accordion>
              </div>
            </>
          ) : (
            <>
              <AppField
                name="quotaGiB"
                label="账号基础额度（GiB，0 为不限额）"
                rules={[
                  {
                    validator: () => {
                      if (entity?.value) return Promise.resolve();
                      try {
                        measuredBytes(quotaText.current, "GiB");
                        return Promise.resolve();
                      } catch {
                        return Promise.reject(new Error(quotaInputError));
                      }
                    },
                  },
                ]}
                trigger="onValueChange"
                validateTrigger="onInputText"
              >
                <NumericInput
                  min={0}
                  onInputText={(text) => {
                    quotaText.current = text;
                    setQuotaEdited(text !== "100");
                  }}
                  disabled={
                    !!displayEntity?.value ||
                    pending ||
                    confirming ||
                    !!currentCreation
                  }
                />
              </AppField>
              {displayEntity?.value && (
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="muted text-sm text-muted-foreground">
                    额度与个人限制请在“授权与续期”中预览后调整。
                  </p>
                  {onOpenEntitlement &&
                    !changed &&
                    !pending &&
                    !confirming &&
                    !currentCreation && (
                      <ActionButton
                        variant="outline"
                        size="sm"
                        onClick={() =>
                          onOpenEntitlement(displayEntity.value as UserRecord)
                        }
                      >
                        打开授权与续期
                      </ActionButton>
                    )}
                </div>
              )}
              <AppField
                name="enabled"
                label="启用账号"
                trigger="onCheckedChange"
                valuePropName="checked"
              >
                <Switch />
              </AppField>
              <p className="muted text-sm text-muted-foreground">
                停用账号会阻止平台服务及个人转换订阅访问。如只需暂停平台线路，请使用“暂停平台服务”。
              </p>
            </>
          )}
        </AppForm>
      </EndpointSubmissionDetails>
    </>
  );

  const entityTitle = `${displayEntity?.value ? "编辑" : "添加"}${title}`;
  const entityFooter =
    displayEntity?.kind === "nodes" ? (
      <div className="w-full space-y-3">
        {endpointRecovery && creationNotice}
        {footerActions}
      </div>
    ) : (
      footerActions
    );

  if (displayEntity?.kind === "nodes") {
    return (
      <TaskPage
        bodySurface="plain"
        bodyProps={{ className: "space-y-5" }}
        title={entityTitle}
        open={!!entity}
        onClosed={() => {
          if (!owner.current && presentation.current === displayEntity)
            presentation.current = null;
        }}
        footer={entityFooter}
        onOpenChange={(open) => {
          if (!open) close();
        }}
        pending={pending}
        size="lg"
        contentProps={{
          onFocusCapture: revealFocusedModalAction,
          inert: !entity,
        }}
      >
        {entityContent}
      </TaskPage>
    );
  }

  return (
    <TaskDialog
      title={entityTitle}
      open={!!entity}
      onClosed={() => {
        if (!owner.current && presentation.current === displayEntity)
          presentation.current = null;
      }}
      scrollMode={endpointRecovery ? "auto" : "body"}
      footer={entityFooter}
      onOpenChange={(open) => {
        if (!open) close();
      }}
      pending={pending}
      size="md"
      contentProps={{
        onFocusCapture: revealFocusedModalAction,
        inert: !entity,
      }}
    >
      {entityContent}
    </TaskDialog>
  );
}
// Keep the task's exact raw text while retaining integer keyboard stepping.
// Other numeric adapters normalize invalid drafts when stepped; invitations must
// not turn a partial/fractional expiry into a different valid request silently.
function InvitationExpiryInput({ value = "", onValueChange, onKeyDown, ...props }: Omit<
  ComponentProps<typeof Input>, "value" | "onChange"
> & { value?: string; onValueChange?: (raw: string) => void }) {
  const integer = exactDraftInteger(value, 168);
  return <Input {...props} type="text" role="spinbutton" inputMode="numeric"
    value={value} aria-valuemin={1} aria-valuemax={168} aria-valuenow={integer}
    aria-invalid={props["aria-invalid"] || (value !== "" && integer === undefined) || undefined}
    onChange={(event) => onValueChange?.(event.target.value)}
    onKeyDown={(event) => {
      onKeyDown?.(event);
      if (props.disabled || props.readOnly || event.defaultPrevented ||
        (event.key !== "ArrowUp" && event.key !== "ArrowDown")) return;
      event.preventDefault();
      if (value !== "" && integer === undefined) return;
      const next = Math.max(1, Math.min(168,
        (integer ?? 0) + (event.key === "ArrowUp" ? 1 : -1)));
      onValueChange?.(String(next));
    }} />;
}

const inviteDefaults = { name: "", email: "", batchNames: "", role: "user", groupId: "__none__", expiresInHours: "72" };

export function BatchUserEditor({ users, services, ready, onClose, initialUserIds }: { users: UserRecord[]; services: Service[]; ready: boolean; onClose: () => void; initialUserIds?: string[] }) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const [action, setAction] = useState<"quota" | "enable" | "disable" | "reset" | "expiry" | "pause" | "resume" | "service" | "limits">("quota");
  const [limitField, setLimitField] = useState<"onlineIpLimit" | "connectionLimit" | "entryRateBps">("onlineIpLimit");
  const [inheritLimit, setInheritLimit] = useState(true);
  const [clearExpiry, setClearExpiry] = useState(false);
  const [expiryPending, setExpiryPending] = useState(false);
  const serviceAction = action === "pause" || action === "resume";
  const resetAttempt = useRef<{ fingerprint: string; id: string } | null>(null);
  const mutation = useMutation({
    mutationFn: (input: { userIds: string[] } & ({ quotaBytes: number } | { enabled: boolean } | { reason: string; operationId: string } | { expiresAt: string } | { paused: boolean } | { serviceId: string } | { field: "onlineIpLimit" | "connectionLimit" | "entryRateBps"; value?: number })) =>
      request<{ users: number }>("quotaBytes" in input ? "/users/batch-quota" : "enabled" in input ? "/users/batch-enabled" : "expiresAt" in input ? "/users/batch-expiry" : "paused" in input ? "/users/batch-service-pause" : "serviceId" in input ? "/users/batch-service" : "field" in input ? "/users/batch-limit-override" : "/users/batch-reset",
        { method: "POST", body: JSON.stringify(input) }),
    onSuccess: (result, input) => {
      if ("serviceId" in input) {
        const selected = services.find((item) => item.id === input.serviceId);
        toast.success(`已为 ${result.users} 位用户分配服务方案${selected ? `「${selected.name}」` : ""}`, {
          description: (
            <div className="mt-1 space-y-1 leading-relaxed">
              <p>已有授权保留期限、周期和个人设置；尚无个人授权的用户从现在开始使用该方案，既有用量继续累计。</p>
            </div>
          ),
        });
      } else if ("field" in input) {
        const limitLabel = input.field === "onlineIpLimit" ? "在线 IP 数上限" : input.field === "connectionLimit" ? "并发连接数上限" : "个人入口限速";
        const unit = input.field === "onlineIpLimit" ? " 个" : input.field === "connectionLimit" ? " 条" : " Mbps";
        const shownValue = input.field === "entryRateBps" && input.value !== undefined ? input.value / 125000 : input.value;
        toast.success(`已更新 ${result.users} 位用户的个人限制`, {
          description: `${limitLabel}${input.value === undefined ? "已恢复方案继承" : input.value === 0 ? "已设为不限制" : `已设为 ${shownValue}${unit}`}`,
        });
      } else if ("paused" in input || "enabled" in input || "expiresAt" in input) {
        const message = "paused" in input
          ? `已更新 ${result.users} 位用户的平台服务授权`
          : "expiresAt" in input ? `已更新 ${result.users} 位用户的到期时间`
          : `已${input.enabled ? "启用" : "停用"} ${result.users} 位用户的账号`;
        toast.success(message, {
          description: "expiresAt" in input && input.expiresAt !== ""
            ? "受管核心将在到期后自动拒绝新连接与续期"
            : "受管核心将在新连接与短租约续期时生效",
        });
      } else {
        toast.success("quotaBytes" in input
          ? `已更新 ${result.users} 位用户的周期流量额度`
          : `已重置 ${result.users} 位用户的用量`);
      }
      void client.invalidateQueries({ queryKey: ["admin-state"] });
      void client.invalidateQueries({ queryKey: ["security-accounts"] });
      void client.invalidateQueries({ queryKey: ["admin-state-users"] });
      void client.invalidateQueries({ queryKey: ["announcement-users"] });
      void client.invalidateQueries({ queryKey: ["effective-policy"] });
      void client.invalidateQueries({ queryKey: ["entitlement"] });
      void client.invalidateQueries({ queryKey: ["overview"] });
    },
  });
  return (
    <TaskDialog title="批量编辑用户" open footer={null} pending={mutation.isPending}
      onOpenChange={(open) => { if (!open && !mutation.isPending) onClose(); }}>
      <AppForm<{ userIds: string[]; quota: string; reason: string; expiresAt: string; serviceId: string; limit: string }>
        className="space-y-4"
        initialValues={initialUserIds?.length ? { userIds: initialUserIds } : undefined}
        onFinish={({ userIds, quota, reason, expiresAt, serviceId, limit }) => {
          if (ready && !mutation.isPending && !expiryPending) {
            const execute = () => {
              if (serviceAction) {
                mutation.mutate({ userIds, paused: action === "pause" }, { onSuccess: onClose });
                return;
              }
              if (action === "expiry") {
                mutation.mutate({ userIds, expiresAt: clearExpiry ? "" : expiresAt }, { onSuccess: onClose });
                return;
              }
              if (action === "service") {
                mutation.mutate({ userIds, serviceId }, { onSuccess: onClose });
                return;
              }
              if (action === "limits") {
                const value = limitField === "entryRateBps" ? exactEditedInteger(limit, 125000) : Number(limit);
                mutation.mutate({ userIds, field: limitField, ...(inheritLimit ? {} : { value }) }, { onSuccess: onClose });
                return;
              }
              if (action === "reset") {
                const trimmedReason = reason.trim();
                const fingerprint = JSON.stringify([[...userIds].sort(), trimmedReason]);
                if (resetAttempt.current?.fingerprint !== fingerprint) {
                  resetAttempt.current = { fingerprint, id: randomUUID() };
                }
                mutation.mutate({ userIds, reason: trimmedReason, operationId: resetAttempt.current.id }, { onSuccess: onClose });
                return;
              }
              const input = action === "quota" ? { userIds, quotaBytes: measuredBytes(quota, "GiB") } : { userIds, enabled: action === "enable" };
              mutation.mutate(input, { onSuccess: onClose });
            };
            if (action === "disable" || action === "pause" || action === "reset") {
              const title =
                action === "disable"
                  ? `确认停用 ${userIds.length} 位用户的账号？`
                  : action === "pause"
                    ? `确认暂停 ${userIds.length} 位用户的平台服务？`
                    : `确认重置 ${userIds.length} 位用户的本周期用量？`;
              const description =
                action === "disable"
                  ? "停用后，所选用户将无法访问平台服务与个人转换订阅。"
                  : action === "pause"
                    ? "暂停后，所选用户已有授权的平台服务将被暂停，个人转换订阅仍可访问。"
                    : "所选用户本周期已用流量将清零并重新累计，历史用量记录与自动重置周期保持不变。";
              const confirmLabel =
                action === "disable"
                  ? "确认停用"
                  : action === "pause"
                    ? "确认暂停"
                    : "确认重置";
              confirm({
                title,
                description,
                confirmLabel,
                cancelLabel: "取消",
                destructive: true,
                onConfirm: execute,
              });
              return;
            }
            execute();
          }
        }}>
        <AppField name="userIds" label="用户" trigger="onValueChange"
          rules={[{ validator: async (_, value: string[] | undefined) => {
            if (!value || value.length < 2 || value.length > 100) throw new Error("请选择 2 至 100 位用户");
          } }]}>
          <MultiChoice disabled={mutation.isPending} options={users.map((user) => ({ value: user.id, label: user.name }))} />
        </AppField>
        <label className="grid gap-2 text-sm font-medium">
          操作
          <ChoiceSelect value={action} disabled={mutation.isPending} searchable={false}
            options={[
              { value: "quota", label: "设置基础额度" },
              { value: "enable", label: "启用账号" },
              { value: "disable", label: "停用账号" },
              { value: "reset", label: "重置用量" },
              { value: "expiry", label: "设置到期时间" },
              { value: "service", label: "分配服务方案" },
              { value: "limits", label: "设置个人限制" },
              { value: "pause", label: "暂停平台服务" },
              { value: "resume", label: "恢复平台服务" },
            ]}
            onValueChange={(value) => {
              if (!value) return;
              setAction(value);
              setExpiryPending(false);
              if (value === "limits") setInheritLimit(true);
              mutation.reset();
            }} />
        </label>
        {serviceAction && (
          <p className="text-sm text-muted-foreground">
            {action === "pause" ? "暂停所选用户已有授权的平台服务，个人转换订阅仍可访问" : "恢复所选用户的授权，沿用各自的到期时间与额度"}
          </p>
        )}
        {action === "disable" && (
          <p className="text-sm text-muted-foreground">
            停用后，所选用户将无法访问平台服务和个人转换订阅
          </p>
        )}
        {action === "quota" && (
          <AppField name="quota" label="基础额度（GiB）" description="覆盖所选用户的账户额度；0 为不限额"
            rules={[{ validator: async (_, value: string | undefined) => { measuredBytes(value ?? "", "GiB"); } }]}>
            <Input inputMode="decimal" disabled={mutation.isPending} />
          </AppField>
        )}
        {action === "service" && (
          <>
            <AppField name="serviceId" label="服务方案" trigger="onValueChange" rules={[{ required: true, message: "请选择服务方案" }]}>
              <ChoiceSelect searchable options={services.map((item) => ({ value: item.id, label: item.name }))} />
            </AppField>
            <div className="space-y-1 text-sm leading-relaxed text-muted-foreground">
              <p>已有授权保留期限、周期和个人设置。</p>
              <p>尚无个人授权的用户从现在开始使用该方案，既有用量继续累计。</p>
            </div>
          </>
        )}
        {action === "limits" && (
          <div className="grid gap-3">
            <label className="grid gap-2 text-sm font-medium">
              限制类型
              <ChoiceSelect value={limitField} disabled={mutation.isPending}
                options={[{ value: "onlineIpLimit", label: "在线 IP 数上限" }, { value: "connectionLimit", label: "并发连接数上限" }, { value: "entryRateBps", label: "入口限速（Mbps）" }]}
                onValueChange={(value) => { if (value === "onlineIpLimit" || value === "connectionLimit" || value === "entryRateBps") setLimitField(value); }} />
            </label>
            <label className="flex items-center justify-between gap-3 text-sm font-medium">
              继承当前方案限制
              <Switch checked={inheritLimit} disabled={mutation.isPending} onCheckedChange={setInheritLimit} />
            </label>
            {inheritLimit ? <p className="text-sm text-muted-foreground">清除所选用户的个人覆盖值，恢复继承各自方案限制。</p> : (
              <AppField name="limit" label={limitField === "onlineIpLimit" ? "在线 IP 数上限" : limitField === "connectionLimit" ? "并发连接数上限" : "入口限速（Mbps）"}
                description="输入 0 表示不限制"
                rules={[{ required: true, message: limitField === "entryRateBps" ? "请输入入口限速" : "请输入限制数" }, { validator: async (_, value: string | undefined) => {
                  if (limitField === "entryRateBps") {
                    if (value === undefined || exactEditedInteger(value, 125000) === undefined) throw new Error("请输入有效的非负限速值");
                  } else if (value === undefined || !/^\d+$/.test(value) || Number(value) > 2147483647) throw new Error("请输入有效的非负整数");
                } }]}>
                {limitField === "entryRateBps"
                  ? <Input type="text" inputMode="decimal" disabled={mutation.isPending} />
                  : <Input type="number" min={0} max={2147483647} step={1} inputMode="numeric" disabled={mutation.isPending} />}
              </AppField>
            )}
          </div>
        )}
        {action === "reset" && (
          <AppField name="reason" label="重置原因"
            description="将所选用户当前周期的已用流量清零并重新累计；历史流量统计记录保持不变"
            rules={[{ required: true, whitespace: true, message: "请填写重置原因" }]}>
            <Textarea maxLength={256} rows={2} disabled={mutation.isPending} />
          </AppField>
        )}
        {action === "expiry" && (
          <>
            <label className="flex items-center justify-between gap-3 text-sm font-medium">
              设为不过期
              <Switch checked={clearExpiry} disabled={mutation.isPending}
                onCheckedChange={(checked) => { setClearExpiry(checked); setExpiryPending(false); }} />
            </label>
            {clearExpiry ? (
              <p className="text-sm text-muted-foreground">移除所选用户现有授权的到期时间，改为长期有效</p>
            ) : (
              <AppField name="expiresAt" label="到期时间" description="仅调整已有服务授权用户的到期时间；尚未分配服务授权的账号需先分配方案"
                rules={[{ required: true, message: "请选择到期时间" }]}>
                <PolicyDateInput allowClear={false} disabled={mutation.isPending} onPendingChange={setExpiryPending} />
              </AppField>
            )}
          </>
        )}
        <ErrorNotice error={mutation.error} />
        <div className="flex flex-wrap justify-end gap-2">
          <ActionButton variant="outline" disabled={mutation.isPending} onClick={onClose}>取消</ActionButton>
          <ActionButton type="submit" variant={action === "disable" || action === "reset" || action === "pause" ? "destructive" : "default"}
            disabled={!ready || expiryPending} pending={mutation.isPending}>
            {action === "quota" ? "保存额度" : action === "enable" ? "启用所选用户" : action === "disable" ? "停用所选用户" : action === "expiry" ? "保存到期时间" : action === "service" ? "分配服务方案" : action === "limits" ? "保存个人限制" : serviceAction ? (action === "pause" ? "暂停平台服务" : "恢复平台服务") : "重置所选用户用量"}
          </ActionButton>
        </div>
      </AppForm>
    </TaskDialog>
  );
}

export function InviteUser({ open, onClose }: { open: boolean; onClose: () => void }) {
  const [form] = useForm();
  const [batch, setBatch] = useState(false);
  const [dirty, setDirty] = useState(false);
  const [uncertain, setUncertain] = useState(false);
  const departureWarning =
    "邀请可能已经发出；离开不会撤销邀请，也无法找回本次未显示的链接。";
  const active = useRef(open);
  const submitting = useRef(false);
  useLayoutEffect(() => {
    active.current = open;
    return () => {
      active.current = false;
    };
  }, [open]);
  const { confirm, confirming } = useDiscardConfirmation("invite");
  const [copyStatus, setCopyStatus] = useState<{ state: "copied" | "failed"; target: string } | null>(null);
  const [result, setResult] = useState<InvitationReceipt[] | null>(null);
  const groupsQuery = useQuery({
    queryKey: ["user-groups"],
    queryFn: () => list<{ id: string; name: string }>("/user-groups"),
    enabled: open,
  });
  const groupNameById = (id?: string) => (id ? groupsQuery.data?.find((g) => g.id === id)?.name || id : "");
  const generateButton = useRef<HTMLButtonElement>(null);
  const invitationLink = useRef<HTMLInputElement>(null);
  const focusReceipt = useRef<InvitationReceipt[] | null>(null);
  const emailPattern = /^[^\s@]+@[^\s@]+\.[^\s@]+$/;
  const parseBatchRecipients = (raw: string) => {
    const lines = raw.split(/\r?\n/).map((line) => line.trim()).filter(Boolean);
    return lines.map((line) => {
      const sep = line.includes(",") ? "," : line.includes("，") ? "，" : null;
      if (sep) {
        const [rawName, rawEmail] = line.split(sep, 2).map((part) => part.trim());
        return { name: rawName, email: (rawEmail ?? "").toLowerCase() };
      }
      const parts = line.split(/\s+/).filter(Boolean);
      if (parts.length >= 2 && emailPattern.test(parts[parts.length - 1])) {
        const email = parts[parts.length - 1].toLowerCase();
        return { name: parts.slice(0, -1).join(" "), email };
      }
      const email = line.toLowerCase();
      return { name: email.split("@")[0] || email, email };
    });
  };
  useLayoutEffect(() => {
    const cancelFocusHandoff = (event: FocusEvent) => {
      if (event.target !== generateButton.current) focusReceipt.current = null;
    };
    document.addEventListener("focusin", cancelFocusHandoff);
    return () => {
      focusReceipt.current = null;
      document.removeEventListener("focusin", cancelFocusHandoff);
    };
  }, []);
  useLayoutEffect(() => {
    const requested = focusReceipt.current;
    focusReceipt.current = null;
    if (active.current && result && requested === result)
      invitationLink.current?.focus();
  }, [result]);
  const mutation = useMutation({
    gcTime: 0,
    mutationFn: async (values: {
      name: string;
      email: string;
      batchNames?: string;
      role: string;
      groupId?: string;
      expiresInHours: string;
    }) => {
      // Validate raw decimal intent at the request boundary as well as the field.
      const expiry =
        values.expiresInHours === ""
          ? undefined
          : exactDraftInteger(values.expiresInHours, 168);
      if (values.expiresInHours !== "" && expiry === undefined)
        throw new Error("有效时长为 1–168 整数小时");
      const recipients = batch ? parseBatchRecipients(values.batchNames ?? "") : [];
      if (batch) {
        if (!recipients.length || recipients.length > 100)
          throw new Error("请输入 1–100 条受邀人信息");
        const invalid = recipients.find((item) => !item.name || !emailPattern.test(item.email));
        if (invalid)
          throw new Error("每行都需包含有效邮箱（格式：邮箱 或 名称, 邮箱）");
      } else {
        const trimmedEmail = (values.email ?? "").trim().toLowerCase();
        if (!emailPattern.test(trimmedEmail))
          throw new Error("请输入有效的受邀人邮箱");
      }
      const selectedGroupId = values.groupId && values.groupId !== "__none__" ? values.groupId : undefined;
      const receipt = batch
        ? await createInvitationBatch({ recipients, role: values.role, groupId: selectedGroupId, expiresInHours: expiry })
        : [await createInvitation({ name: values.name.trim(), email: values.email.trim().toLowerCase(), role: values.role, groupId: selectedGroupId, expiresInHours: expiry })];
      if (active.current) {
        // Hand off only the still-focused submitter, never a user's newer focus.
        focusReceipt.current = document.activeElement === generateButton.current ? receipt : null;
        setResult(receipt);
      }
      // The shared mutation cache must not retain the invitation secret.
    },
    onError: (error) => {
      if (
        active.current &&
        error instanceof InvitationCreationError &&
        error.outcome === "unknown"
      )
        setUncertain(true);
    },
    onSettled: () => {
      submitting.current = false;
    },
    onSuccess: () => {
      if (!active.current) return;
      setDirty(false);
    },
  });
  useUnsavedChanges(
    open && ((!result && (dirty || batch || uncertain)) || mutation.isPending),
    uncertain || mutation.isPending ? departureWarning : undefined,
  );
  const close = () => {
    if (submitting.current || mutation.isPending || confirming) return;
    const finish = () => {
      if (!active.current) return;
      setResult(null);
      setCopyStatus(null);
      mutation.reset();
      onClose();
    };
    if ((!dirty && !batch && !uncertain) || result) return finish();
    confirm(
      {
        title: uncertain ? "离开结果未确认的邀请？" : "放弃邀请草稿？",
        description: uncertain
          ? departureWarning
          : "离开会清除当前受邀人、角色与有效时长。",
        confirmLabel: uncertain ? "离开邀请" : "放弃修改",
        cancelLabel: uncertain ? "保留当前结果" : "继续编辑",
        contentProps: { onFocusCapture: revealFocusedModalAction },
      },
      finish,
    );
  };
  const inviteURL = (receipt: InvitationReceipt) =>
    `${location.origin}/?invite=${encodeURIComponent(receipt.token)}`;
  const copyText = async (text: string, target: string) => {
    if (!active.current) return;
    try {
      if (navigator.clipboard?.writeText) {
        await navigator.clipboard.writeText(text);
      } else {
        const el = document.createElement("textarea");
        el.value = text;
        el.style.position = "fixed";
        el.style.opacity = "0";
        document.body.appendChild(el);
        el.select();
        document.execCommand("copy");
        document.body.removeChild(el);
      }
      if (active.current) setCopyStatus({ state: "copied", target });
    } catch {
      if (active.current) setCopyStatus({ state: "failed", target });
    }
  };
  const copyBatch = async () => {
    if (!result || !active.current) return;
    await copyText(
      result.map((receipt) => `${receipt.name} (${receipt.email})\n${inviteURL(receipt)}`).join("\n\n"),
      "batch",
    );
  };
  return (
    <TaskDialog
      title="邀请用户"
      bodyProps={{ className: "space-y-5" }}
      open={open}
      footer={null}
      pending={mutation.isPending}
      onOpenChange={(next) => {
        if (!next) close();
      }}
      contentProps={{ onFocusCapture: revealFocusedModalAction }}
    >
      {result ? (
        <>
          {batch ? (
            <>
              <div className="flex flex-wrap items-center justify-between gap-3">
                <p className="text-sm font-medium">已创建 {result.length} 份邀请</p>
                <ActionButton variant="outline" onClick={() => void copyBatch()}>复制全部邀请链接</ActionButton>
              </div>
              {copyStatus?.state === "copied" && (
                <p role="status" className="text-sm text-emerald-600 dark:text-emerald-400">
                  {copyStatus.target === "batch" ? "已复制全部邀请链接" : "已复制该条邀请链接"}
                </p>
              )}
              {copyStatus?.state === "failed" && <p role="alert" className="text-sm text-destructive">复制失败，请手动选中复制</p>}
              {result.map((receipt, index) => {
                const url = inviteURL(receipt);
                return (
                  <div key={receipt.id} className="grid gap-2 text-sm font-medium">
                    <label className="flex items-center justify-between gap-2">
                      <span>{receipt.name} <span className="font-normal text-muted-foreground">({receipt.email})</span></span>
                    </label>
                    <div className="flex items-center gap-2">
                      <Input
                        ref={index === 0 ? invitationLink : undefined}
                        readOnly
                        value={url}
                        className="cursor-pointer font-mono text-xs"
                        title="点击自动复制邀请链接"
                        onFocus={(event) => event.target.select()}
                        onClick={(event) => {
                          event.currentTarget.select();
                          void copyText(url, receipt.id);
                        }}
                      />
                      <ActionButton variant="outline" onClick={() => void copyText(url, receipt.id)}>
                        {copyStatus?.state === "copied" && copyStatus.target === receipt.id ? "已复制" : "复制"}
                      </ActionButton>
                    </div>
                  </div>
                );
              })}
              <p className="text-sm text-muted-foreground">{result[0].role === "admin" ? "管理员" : "个人账号"}{result[0].groupId ? ` · 自动加入用户组「${groupNameById(result[0].groupId)}」` : ""}，有效期至 {dateLabel(result[0].expiresAt)}</p>
            </>
          ) : (
            <>
              <Notice tone="success" title="邀请已创建">
                <span className="block font-medium">{result[0].name}</span>{" "}
                <span className="block text-muted-foreground">{result[0].email}</span>
                <span className="block text-muted-foreground">
                  {result[0].role === "admin" ? "管理员" : "个人账号"}
                  {result[0].groupId ? ` · 自动加入用户组「${groupNameById(result[0].groupId)}」` : ""}
                </span>
              </Notice>
              <div className="standalone-label grid gap-2 text-sm font-medium">
                <label htmlFor="single-invite-link">邀请链接（点击输入框可自动复制）</label>
                <div className="flex items-center gap-2">
                  <Input
                    id="single-invite-link"
                    ref={invitationLink}
                    readOnly
                    value={inviteURL(result[0])}
                    className="cursor-pointer font-mono text-xs"
                    title="点击自动复制邀请链接"
                    onFocus={(e) => e.target.select()}
                    onClick={(e) => {
                      e.currentTarget.select();
                      void copyText(inviteURL(result[0]), result[0].id);
                    }}
                  />
                  <ActionButton variant="outline" onClick={() => void copyText(inviteURL(result[0]), result[0].id)}>
                    {copyStatus?.state === "copied" && copyStatus.target === result[0].id ? "已复制" : "复制链接"}
                  </ActionButton>
                </div>
                {copyStatus?.state === "copied" && <p role="status" className="text-sm font-normal text-emerald-600 dark:text-emerald-400">已复制邀请链接</p>}
                {copyStatus?.state === "failed" && <p role="alert" className="text-sm font-normal text-destructive">复制失败，请手动选中复制</p>}
              </div>
              <p className="muted text-sm text-muted-foreground">
                有效期至 {dateLabel(result[0].expiresAt)}，请通过安全方式交给受邀人。
              </p>
            </>
          )}
        </>
      ) : open ? (
        <AppForm
          form={form}
          initialValues={inviteDefaults}
          disabled={mutation.isPending || uncertain || confirming}
          onValuesChange={(_changed, values) =>
            setDirty(
              Object.entries(inviteDefaults).some(
                ([field, initial]) => (values[field] ?? initial) !== initial,
              ),
            )
          }
          onFinish={(values) => {
            if (
              !active.current ||
              submitting.current ||
              mutation.isPending ||
              confirming ||
              uncertain
            )
              return;
            submitting.current = true;
            mutation.mutate(structuredClone(values));
          }}
        >
          {uncertain ? (
            <Notice tone="warning" title="邀请创建结果尚未确认">
              邀请可能已经创建，但未收到可用链接。再次生成会创建另一份邀请，不会撤销上一次邀请。
            </Notice>
          ) : (
            <ErrorNotice error={mutation.error} />
          )}
          <div className="flex items-center justify-between gap-3">
            <label className="flex items-center gap-2 text-sm">
              <Switch checked={batch} disabled={mutation.isPending || uncertain || confirming} onCheckedChange={setBatch} />
              批量邀请
            </label>
          </div>
          {batch ? (
            <AppField
              key="batchNames"
              name="batchNames"
              label="受邀人名单（含邮箱）"
              description="每行一条，支持「名称, 邮箱」或直接填邮箱（默认取邮箱前缀作为名称）。"
              rules={[{ required: true, message: "请输入受邀人名单" }]}
            >
              <Textarea rows={5} placeholder={"Alice, alice@example.com\nbob@example.com"} />
            </AppField>
          ) : (
            <>
              <AppField key="name" name="name" label="受邀人名称" rules={[{ required: true, message: "请输入受邀人名称" }]}><Input placeholder="例如：张三" /></AppField>
              <AppField
                key="email"
                name="email"
                label="受邀人邮箱"
                rules={[
                  { required: true, message: "请输入受邀人邮箱" },
                  {
                    validator: (_: unknown, value: string) =>
                      !value || emailPattern.test(value.trim())
                        ? Promise.resolve()
                        : Promise.reject(new Error("请输入有效的邮箱地址")),
                  },
                ]}
              >
                <Input type="email" autoComplete="email" placeholder="user@example.com" />
              </AppField>
            </>
          )}
          <AppField
            name="role"
            label="角色"
            description="管理员可管理平台、用户与服务器资源，请仅邀请可信任的人。"
            trigger="onValueChange"
          >
            <ChoiceSelect
              options={[
                { value: "user", label: "个人账号" },
                { value: "admin", label: "管理员" },
              ]}
            />
          </AppField>
          <AppField
            name="groupId"
            label="绑定用户组（可选）"
            description="受邀人接受邀请后将自动加入所选用户组并继承该组的下发线路、服务方案与额度。"
            trigger="onValueChange"
          >
            <ChoiceSelect
              options={[
                { value: "__none__", label: "不绑定用户组" },
                ...(groupsQuery.data || []).map((g) => ({ value: g.id, label: g.name })),
              ]}
            />
          </AppField>
          <AppField
            name="expiresInHours"
            label="有效时长（小时）"
            description="默认 72 小时，可填 1–168 整数小时。"
            trigger="onValueChange"
            rules={[
              {
                validator: (_: unknown, value: string) =>
                  value === "" || exactDraftInteger(value, 168) !== undefined
                    ? Promise.resolve()
                    : Promise.reject(new Error("有效时长为 1–168 整数小时")),
              },
            ]}
          >
            <InvitationExpiryInput />
          </AppField>
          <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4">
            <ActionButton
              disabled={mutation.isPending}
              onClick={close}
              variant="outline"
            >
              取消
            </ActionButton>
            {uncertain ? (
              <ActionButton
                disabled={confirming}
                onClick={() =>
                  confirm(
                    {
                      title: "准备另一份邀请？",
                      description:
                        "上一次邀请可能已经创建。继续后可编辑并生成另一份邀请，不会撤销上一次邀请。",
                      confirmLabel: "准备另一份邀请",
                      cancelLabel: "保留当前结果",
                      contentProps: {
                        onFocusCapture: revealFocusedModalAction,
                      },
                    },
                    () => {
                      if (!active.current) return;
                      setUncertain(false);
                      mutation.reset();
                    },
                  )
                }
              >
                准备另一份邀请
              </ActionButton>
            ) : (
              <ActionButton
                type="submit"
                pending={mutation.isPending}
                keepFocusableWhilePending
                ref={generateButton}
                variant="default"
              >
                生成邀请
              </ActionButton>
            )}
          </div>
        </AppForm>
      ) : null}
    </TaskDialog>
  );
}
function PlatformSettingsTabs({
  initial,
  readNotice,
}: {
  initial: Record<string, unknown>;
  readNotice?: ReactNode;
}) {
  const [activeTab, setActiveTab] = useState("basic");
  const [backupVisited, setBackupVisited] = useState(false);
  const sectionID = useId();
  const tabs = [
    {
      key: "basic",
      label: "基础与外观",
      children: <Settings initial={initial} sectionID={sectionID} />,
    },
    {
      key: "subscription",
      label: "订阅与分发",
      children: (
        <PageSection id={`${sectionID}-subscription-domain`} label="订阅与分发">
          <SubscriptionOriginSettings />
          <SubscriptionDeliverySettings />
        </PageSection>
      ),
    },
    {
      key: "backup",
      label: "备份与维护",
      children: (
        <div className="space-y-6">
          <BackupSettings />
          <IPMetadataSettings />
        </div>
      ),
    },
  ];
  return (
    <Tabs
      className={platformSettingsPageClass}
      value={activeTab}
      onValueChange={(next) => {
        setActiveTab(next);
        if (next === "backup") setBackupVisited(true);
      }}
    >
      <PageHeader title="平台设置" />
      <PlatformSettingsTabList />
        {readNotice}
        {tabs.map((tab) => (
          <TabsContent
            key={tab.key}
            value={tab.key}
            forceMount={
              tab.key === "basic" || (tab.key === "backup" && backupVisited)
                ? true : undefined
            }
            hidden={activeTab !== tab.key}
            className="mt-0 w-full min-w-0 max-w-4xl space-y-6"
          >
            {tab.children}
          </TabsContent>
        ))}
    </Tabs>
  );
}

function validPlatformSettings(value: unknown): value is Record<string, unknown> {
  if (!value || typeof value !== "object" || Array.isArray(value)) return false;
  const settings = value as Record<string, unknown>;
  return typeof settings.name === "string" && settings.name !== "" &&
    typeof settings.timezone === "string" && ["invite","closed"].includes(String(settings.registration));
}

class SettingsSaveUnconfirmed extends Error {
  constructor() {
    super("平台设置保存结果尚未确认，当前输入已保留。请先刷新当前设置。");
  }
}

function Settings({
  initial,
  sectionID,
}: {
  initial: Record<string, unknown>;
  sectionID: string;
}) {
  const [form] = useForm();
  const [saveFeedback, setSaveFeedback] = useState<string | null>(null);
  const [saveUnconfirmed, setSaveUnconfirmed] = useState(false);
  const client = useQueryClient();
  const [baseline, setBaseline] = useState(initial);
  const brand = useBranding();
  const logo = useWatch("logo", form);
  const [logoError, setLogoError] = useState<Error | null>(null);
  const logoRead = useRef(0);
  const [logoLoading, setLogoLoading] = useState(false);
  const [nameEditOwner, setNameEditOwner] = useState<object | null>(null);
  const editingName = nameEditOwner !== null;
  type SettingField = "name" | "logo" | "timezone" | "registration";
  const [editingField,setEditingField] = useState<SettingField>("name");
  const settingTrigger = useRef<HTMLButtonElement | null>(null);
  const logoInput = useRef<HTMLInputElement>(null);
  const nameInput = useRef<HTMLInputElement>(null);
  const nameEditor = useRef<HTMLDivElement>(null);
  const editName = useRef<HTMLButtonElement>(null);
  const restoreNameFocus = useRef(false);
  useLayoutEffect(() => {
    if (editingName) {
      if (editingField === "name") nameInput.current?.focus();
      else
        Array.from(
          nameEditor.current?.querySelectorAll<HTMLElement>(
            '[role="combobox"],button:not([disabled])',
          ) ?? [],
        )
          .find((el) => !el.closest("[hidden], [inert]"))
          ?.focus();
    }
    else if (restoreNameFocus.current) {
      restoreNameFocus.current = false;
      if (!settingTrigger.current?.closest("[hidden], [inert]"))
        settingTrigger.current?.focus();
    }
  }, [editingName,editingField]);
  const finishNameEdit = () => {
    logoRead.current++;
    setLogoLoading(false);
    restoreNameFocus.current = !!nameEditor.current?.contains(
      document.activeElement,
    );
    setNameEditOwner(null);
  };
  const values = useWatch([], { form, preserve: true });
  const currentSettings = values || initial;
  const sameSettings = (
    left: Record<string, unknown>,
    right: Record<string, unknown>,
  ) =>
    ["name", "registration", "timezone", "logo"].every(
      (key) => (left[key] ?? "") === (right[key] ?? ""),
    );
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);
  const save = useMutation({
    mutationFn: async (values: Record<string, unknown>) => {
      let saved: unknown;
      try {
        saved = await request<unknown>("/settings", {
          method: "PUT",
          body: JSON.stringify({...values,logo:values.logo || undefined}),
        });
      } catch (error) {
        // These are explicit validation/auth refusals from this endpoint.
        // Transport failures and server errors cannot establish non-persistence.
        if (error instanceof APIError && error.status===400 && ["invalid timezone","timezone required"].includes(error.message)) throw new Error("请选择有效的默认时区");
        if (error instanceof APIError && error.status===400 && error.message.startsWith("invalid platform name or logo")) throw new Error("平台名称或 Logo 不符合要求，请检查名称和图片格式");
        if (error instanceof APIError && [400, 401, 403].includes(error.status))
          throw error;
        throw new SettingsSaveUnconfirmed();
      }
      if (!validPlatformSettings(saved) || !sameSettings(saved, values))
        throw new SettingsSaveUnconfirmed();
      return saved;
    },
    onError: (error) => {
      if (active.current && error instanceof SettingsSaveUnconfirmed)
        setSaveUnconfirmed(true);
    },
    onSuccess: async (saved, submitted) => {
      // A pre-save background read must not replace the accepted settings.
      // Cancel only the settings read; later refreshes remain available.
      await client.cancelQueries({ queryKey: ["platform-settings"], exact: true });
      client.setQueryData(["platform-settings"], saved);
      if (!active.current) return;
      brand.update({name:String(saved.name),logo:typeof saved.logo==="string"?saved.logo:undefined,timezone:String(saved.timezone),registration:String(saved.registration)});
      setBaseline(saved);
      const currentMatchesSubmission = sameSettings(
        form.getFieldsValue(true),
        submitted,
      );
      if (currentMatchesSubmission) {
        form.setFieldsValue(saved);
        finishNameEdit();
      }
      setSaveFeedback(
        currentMatchesSubmission
          ? "平台设置已保存"
          : "提交的设置已保存，当前修改尚未保存",
      );
    },
  });
  const reconcileInFlight = useRef(false);
  const reconcile = useMutation({
    mutationFn: async () => {
      const current = await request<unknown>("/settings");
      if (!validPlatformSettings(current))
        throw new Error("无法获取当前平台设置。当前输入已保留，请重试刷新。");
      return current;
    },
    onSettled: () => {
      reconcileInFlight.current = false;
    },
    onSuccess: async (current) => {
      // A read belongs to this editor, unlike a confirmed write receipt.
      // A departed editor must not cancel or replace a newer owner's state.
      if (!active.current) return;
      await client.cancelQueries({ queryKey: ["platform-settings"], exact: true });
      if (!active.current) return;
      client.setQueryData(["platform-settings"], current);
      if (!active.current) return;
      brand.update({name:String(current.name),logo:typeof current.logo==="string"?current.logo:undefined,timezone:String(current.timezone),registration:String(current.registration)});
      setBaseline(current);
      setSaveUnconfirmed(false);
      save.reset();
      const matchesCurrent = sameSettings(form.getFieldsValue(true), current);
      if (matchesCurrent) finishNameEdit();
      setSaveFeedback(matchesCurrent
        ? "已刷新当前平台设置"
        : "已刷新当前平台设置，当前修改尚未保存");
    },
  });
  useUnsavedChanges(
    (editingName && !sameSettings(values || initial, baseline)) || save.isPending || saveUnconfirmed,
    save.isPending || saveUnconfirmed
      ? "平台设置保存可能已完成，离开不会撤销保存。离开会丢失当前输入和同步信息。"
      : undefined,
  );
  const fieldEditor = (
            <div
              ref={nameEditor}
              hidden={!editingName}
              className="space-y-5 bg-muted/20 px-5 py-5 sm:px-6 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-top-1 motion-safe:duration-200"
            >
              <ErrorNotice error={save.error} />
              {saveUnconfirmed && (
                <>
                  <ErrorNotice error={reconcile.error} />
                  <ActionButton
                    type="button"
                    pending={reconcile.isPending}
                    onClick={() => {
                      // React's pending render may follow another click.
                      if (reconcileInFlight.current) return;
                      reconcileInFlight.current = true;
                      reconcile.mutate();
                    }}
                  >
                    刷新当前设置
                  </ActionButton>
                </>
              )}
              <AppField
                name="name"
                hidden={editingField !== "name"}
                label="平台名称"
                rules={[{ required: true, message: "请填写平台名称" }]}
                className="max-w-xl"
              >
                <Input
                  ref={nameInput}
                  onFocus={(event) => {
                    const input = event.currentTarget;
                    const doc = input.ownerDocument;
                    const view = doc.defaultView;
                    const field = input.closest<HTMLElement>(
                      '[data-slot="field"]',
                    );
                    // Native focus can reveal the control but leave its name above
                    // a short page viewport. Keep this reveal owned by this editor.
                    if (
                      !nameEditOwner || !view || !field ||
                      !nameEditor.current?.contains(field) ||
                      doc.activeElement !== input || !doc.hasFocus() ||
                      doc.visibilityState !== "visible" ||
                      input.getAttribute("aria-invalid") !== "true" ||
                      input.closest(
                        '[hidden], [inert], [aria-hidden="true"], [data-session-workspace][aria-busy="true"]',
                      )
                    ) return;
                    const box = field.getBoundingClientRect();
                    if (
                      box.width > 0 && box.height > 0 &&
                      box.width <= view.innerWidth && box.height <= view.innerHeight &&
                      (box.top < 0 || box.bottom > view.innerHeight ||
                        box.left < 0 || box.right > view.innerWidth)
                    ) {
                      field.scrollIntoView({
                        block: "nearest", inline: "nearest", behavior: "instant",
                      });
                    }
                  }}
                />
              </AppField>
              <div hidden={editingField !== "logo"} className="space-y-3">
                <span className="text-sm font-medium">平台 Logo</span>
                {typeof logo === "string" && logo && <img src={logo} alt="Logo 预览" className="size-16 rounded-lg bg-muted p-2 object-contain" />}
                <Input ref={logoInput} type="file" hidden accept="image/png,image/jpeg,image/svg+xml" aria-label="上传平台 Logo" disabled={save.isPending || saveUnconfirmed}  onChange={async event=>{
                  const file=event.target.files?.[0];event.target.value="";if(!file)return;
                  const sequence=++logoRead.current;
                  setLogoLoading(false);
                  setLogoError(null);
                  if(file.size>128*1024 || !["image/png","image/jpeg","image/svg+xml"].includes(file.type)){setLogoError(new Error("请选择不超过 128 KB 的 PNG、JPEG 或 SVG 文件"));return}
                  setLogoLoading(true);
                  try {const data=await new Promise<string>((resolve,reject)=>{const reader=new FileReader();reader.onload=()=>resolve(String(reader.result));reader.onerror=()=>reject(new Error("无法读取图片，请重新选择"));reader.readAsDataURL(file)});if(active.current && sequence===logoRead.current){form.setFieldValue("logo",data);setSaveFeedback(null)}}catch(error){if(active.current && sequence===logoRead.current)setLogoError(error as Error)}finally{if(active.current && sequence===logoRead.current)setLogoLoading(false)}
                }} />
                <ActionButton variant="outline" disabled={save.isPending || saveUnconfirmed || logoLoading} pending={logoLoading} onClick={()=>logoInput.current?.click()}>选择 Logo 文件</ActionButton>
                <p className="text-xs text-muted-foreground">PNG、JPEG 或 SVG，最大 128 KB</p>
                {logo && <ActionButton variant="ghost" disabled={save.isPending || saveUnconfirmed} onClick={()=>{logoRead.current++;setLogoLoading(false);form.setFieldValue("logo","")}}>移除 Logo</ActionButton>}
                {logoLoading && <p role="status" className="text-sm text-muted-foreground">正在读取 Logo</p>}
                <ErrorNotice error={logoError} />
                <AppField name="logo" hidden getValueProps={value=>({value:value ?? ""})}><Input /></AppField>
              </div>
              <AppField hidden={editingField !== "timezone"} name="timezone" label="默认时区" trigger="onValueChange" description="用于界面时间展示与每日流量统计按天切分，不会改变已有服务方案或账号的额度重置时区">
                <ChoiceSelect searchable options={[
                  {value:"UTC+8",label:"中国标准时间（UTC+8）"},
                  {value:"UTC",label:"协调世界时（UTC）"},
                  {value:"Asia/Tokyo",label:"东京（Asia/Tokyo）"},
                  {value:"Asia/Singapore",label:"新加坡（Asia/Singapore）"},
                  {value:"Asia/Hong_Kong",label:"香港（Asia/Hong_Kong）"},
                  {value:"Europe/London",label:"伦敦（Europe/London）"},
                  {value:"Europe/Berlin",label:"柏林（Europe/Berlin）"},
                  {value:"America/New_York",label:"纽约（America/New_York）"},
                  {value:"America/Los_Angeles",label:"洛杉矶（America/Los_Angeles）"},
                  {value:"Australia/Sydney",label:"悉尼（Australia/Sydney）"},
                ]} />
              </AppField>
              <AppField hidden={editingField !== "registration"} name="registration" label="账号注册" trigger="onValueChange" description="关闭后将停止新用户使用邀请码注册，已有账号不受影响">
                <ChoiceSelect options={[{value:"invite",label:"仅限邀请"},{value:"closed",label:"关闭注册"}]} />
              </AppField>
              <div className="flex flex-wrap gap-2">
                <ActionButton
                  type="submit"
                  pending={save.isPending}
                  disabled={saveUnconfirmed || reconcile.isPending || logoLoading}
                  keepFocusableWhilePending
                  variant="default"
                >
                  保存设置
                </ActionButton>
                <ActionButton
                  type="button"
                  disabled={save.isPending || saveUnconfirmed || reconcile.isPending}
                  variant="outline"
                  onClick={() => {
                    form.setFieldsValue({name:baseline.name,logo:baseline.logo ?? "",timezone:baseline.timezone,registration:baseline.registration});
                    setLogoError(null);
                    save.reset();
                    setSaveFeedback(null);
                    finishNameEdit();
                  }}
                >
                  {editingField === "name" ? "取消名称修改" : "取消"}
                </ActionButton>
              </div>
            </div>
  );
  return (
    <>
      <PageSection id={`${sectionID}-platform-information`} label="平台信息">
          <AppForm
            aria-label="平台基本设置"
            submitErrorFocusOwner={nameEditOwner}
            form={form}
            initialValues={initial}
            onValuesChange={() => setSaveFeedback(null)}
            onFinish={(v) => {
              if (!save.isPending && !saveUnconfirmed && !reconcileInFlight.current && !logoLoading)
                save.mutate(structuredClone({...baseline,[editingField]:form.getFieldValue(editingField) ?? v[editingField] ?? ""}));
            }}
            className="settings-form space-y-6"
          >
            {saveFeedback && <p role="status" className="px-4 py-3 text-sm text-muted-foreground sm:px-5">{saveFeedback}</p>}
            {([
              {title:"平台外观",items:[
                {key:"name",label:"平台名称",action:"编辑平台名称",value:String(baseline.name || "未设置")},
                {key:"logo",label:"平台 Logo",action:"设置 Logo",value:typeof baseline.logo === "string" && baseline.logo ? <img src={baseline.logo} alt="平台 Logo" className="size-10 object-contain" /> : "默认图标"},
              ]},
              {title:"常规设置",items:[
                {key:"timezone",label:"默认时区",action:"修改时区",value:String(baseline.timezone || "未设置")},
                {key:"registration",label:"账号注册",action:"修改注册方式",value:baseline.registration === "closed" ? "注册已关闭" : "仅受邀用户"},
              ]},
            ] as const).map(group=><SettingsGroup key={group.title} title={group.title}>{group.items.map(item=><div key={item.key} className="border-t border-border/50">
              <dl hidden={editingName && editingField === item.key}><SettingsRow label={item.label} action={<ActionButton ref={item.key === "name" ? editName : undefined} variant="ghost" disabled={editingName} onClick={event=>{
                settingTrigger.current=event.currentTarget;
                form.setFieldsValue({...baseline,logo:baseline.logo ?? ""});
                setEditingField(item.key);setLogoError(null);save.reset();setSaveFeedback(null);setNameEditOwner({});
              }}>{item.action}</ActionButton>}>{item.value}</SettingsRow></dl>{editingName && editingField === item.key ? fieldEditor : null}
            </div>)}</SettingsGroup>)}
          </AppForm>
      </PageSection>

    </>
  );
}
function AuditLog({
  users,
  services,
  routes,
}: {
  users: UserRecord[];
  services: Service[];
  routes: { id: string; name: string }[];
}) {
  const query = useQuery({
    queryKey: ["audit"],
    queryFn: () =>
      list<{
        id: string;
        actorId: string;
        action: string;
        targetId: string;
        at: string;
      }>("/audit"),
  });
  const labels: Record<string, string> = {
    "invite.created": "创建邀请",
    "invite.batch_created": "批量创建邀请",
    "user.created": "创建用户",
    "user.updated": "更新用户",
    "user.deleted": "删除用户",
    "user.purged": "彻底删除用户",
    "account.created": "新建账号",
    "account.disabled": "停用账号登录",
    "account.enabled": "恢复账号登录",
    "account.deleted": "删除账号",
    "account.password_reset": "重置账号密码",
    "account.mfa_reset": "重置两步验证",
    "service.saved": "保存服务方案",
    "service.deleted": "删除服务方案",
    "announcement.deleted": "删除站内公告",
    "diagnostic-target.deleted": "删除诊断目标",
    "hosts.deleted": "删除服务器",
    "core-instances.deleted": "删除核心实例",
    "managed-endpoints.deleted": "删除监听端点",
    "links.deleted": "删除节点链路",
    "user-group.saved": "保存用户组",
    "user-group.deleted": "删除用户组",
    "group.saved": "保存用户组",
    "entitlement.saved": "修改服务授权",
    "access-policy.applied": "更新服务授权",
    "rate.saved": "调整线路倍率",
    "rate.created": "调整线路倍率",
    "usage.reset": "手动重置额度",
    "users.batch-quota": "批量设置额度",
    "users.batch-enabled": "批量启停账号",
    "users.batch-reset": "批量重置用量",
    "users.batch-expiry": "批量设置到期时间",
    "users.batch-service": "批量分配方案",
    "users.batch-pause": "批量暂停/恢复服务",
    "users.batch-limits": "批量设置限制",
    "mfa.enabled": "启用二次验证",
    "mfa.disabled": "关闭二次验证",
    "settings.saved": "更新平台设置",
    "settings.updated": "更新平台设置",
    "subscription-origin.saved": "更新订阅链接模板",
    "subscription-delivery.saved": "更新订阅分发设置",
    "backup.created": "创建加密备份",
    "backup.restored": "恢复备份",
    "backup.schedule.saved": "更新定时备份计划",
    "inventory.saved": "修改服务器资源",
    "node.saved": "保存连接端点",
    "node.deleted": "删除连接端点",
    "route.saved": "保存链路配置",
    "route.deleted": "删除链路配置",
    "route.validated": "校验链路配置",
    "deployment.queued": "提交线路更新",
    "entry.granted": "分配用户入口",
    "entry.revoked": "撤销用户入口",
    "published-route.saved": "保存公开线路",
    "published-route.exit-draft-saved": "保存线路出口草稿",
    "published-principal.saved": "保存用户入口",
    "fleet.configure.queued": "提交配置应用",
    "fleet.start.queued": "提交核心启动",
    "fleet.stop.queued": "提交核心停止",
    "fleet.rollback.queued": "提交配置回滚",
    "fleet.install.queued": "提交核心版本准备",
    "fleet.upgrade.queued": "提交核心升级",
    "service.recovery.queued": "提交持续服务恢复",
  };
  const entityNames = new Map<string, string>();
  for (const u of users) entityNames.set(u.id, u.name);
  for (const s of services) entityNames.set(s.id, s.name);
  for (const r of routes) entityNames.set(r.id, r.name);

  const resolveActorName = (actorId: string) => {
    if (!actorId) return "系统";
    return entityNames.get(actorId) || actorId;
  };
  const resolveTargetName = (targetId: string) => {
    if (!targetId) return "—";
    return entityNames.get(targetId) || targetId;
  };

  const [search, setSearch] = useState("");
  const [action, setAction] = useState<string>();
  const [actorFilter, setActorFilter] = useState<string>();
  const [page, setPage] = useState(1);
  const searchInput = useRef<HTMLInputElement>(null);
  const actionId = useId();
  const actorFilterId = useId();
  const term = search.trim().toLowerCase();

  const visibleRecords = [...(query.data || [])]
    .filter((record) => {
      if (action !== undefined && record.action !== action) return false;
      if (actorFilter !== undefined && record.actorId !== actorFilter) return false;
      if (!term) return true;
      return [
        labels[record.action],
        record.action,
        record.targetId,
        resolveTargetName(record.targetId),
        record.actorId,
        resolveActorName(record.actorId),
        record.id,
      ].some((value) => value?.toLowerCase().includes(term));
    })
    .sort((a, b) => b.at.localeCompare(a.at));

  const actions = Array.from(
    new Set([
      ...(query.data || []).map((record) => record.action),
      ...(action === undefined ? [] : [action]),
    ]),
  );
  const actors = Array.from(
    new Set([
      ...(query.data || []).map((record) => record.actorId).filter(Boolean),
      ...(actorFilter === undefined ? [] : [actorFilter]),
    ]),
  );

  useLayoutEffect(() => {
    setPage((current) =>
      Math.min(current, Math.max(1, Math.ceil(visibleRecords.length / 10))),
    );
  }, [visibleRecords.length]);

  const clearFilters = () => {
    setSearch("");
    setAction(undefined);
    setActorFilter(undefined);
    setPage(1);
    searchInput.current?.focus();
  };

  return (
    <Section
      title="操作审计"
      variant="plain"
      extra={
        <ActionButton
          variant="outline"
          pending={query.isFetching || query.isPaused}
          keepFocusableWhilePending
          onClick={() => void query.refetch({ cancelRefetch: false })}
          aria-label="刷新审计记录"
          title="刷新审计记录"
          leadingIcon={<RotateCw aria-hidden="true" />}
        >
          刷新
        </ActionButton>
      }
    >
      <QueryState
        loading={query.isPending}
        paused={query.isPaused}
        loadingLayout="table"
        error={query.error}
        retry={() => query.refetch()}
      >
        {query.data?.length ? (
          <>
            <ResourceToolbar
              label="查找操作审计"
              search={
                <SearchField
                  ref={searchInput}
                  type="search"
                  aria-label="搜索操作审计"
                  placeholder="搜索操作、对象、操作者或标识"
                  value={search}
                  onValueChange={(value) => {
                    setSearch(value);
                    setPage(1);
                  }}
                />
              }
              filters={
                <div className="flex flex-wrap items-center gap-2">
                  <ToolbarFilter label="操作类型" controlId={actionId}>
                    <ChoiceSelect
                      id={actionId}
                      aria-label="筛选审计操作"
                      value={action === undefined ? "all" : `action:${action}`}
                      options={[
                        { value: "all", label: "全部操作" },
                        ...actions.map((value) => ({
                          value: `action:${value}`,
                          label: labels[value] || value,
                        })),
                      ]}
                      onValueChange={(value) => {
                        setAction(
                          value?.startsWith("action:") ? value.slice(7) : undefined,
                        );
                        setPage(1);
                      }}
                    />
                  </ToolbarFilter>
                  <ToolbarFilter label="操作者" controlId={actorFilterId}>
                    <ChoiceSelect
                      id={actorFilterId}
                      aria-label="筛选操作者"
                      value={
                        actorFilter === undefined ? "all" : `actor:${actorFilter}`
                      }
                      options={[
                        { value: "all", label: "全部操作者" },
                        ...actors.map((value) => ({
                          value: `actor:${value}`,
                          label: resolveActorName(value),
                        })),
                      ]}
                      onValueChange={(value) => {
                        setActorFilter(
                          value?.startsWith("actor:") ? value.slice(6) : undefined,
                        );
                        setPage(1);
                      }}
                    />
                  </ToolbarFilter>
                </div>
              }
            />
            <DataTable
              rowKey="id"
              rows={visibleRecords}
              page={page}
              onPageChange={setPage}
              count={{
                total: query.data.length,
                unit: "条操作记录",
                filtered: !!term || action !== undefined || actorFilter !== undefined,
              }}
              columns={[
                { title: "操作", render: (_, v) => labels[v.action] || v.action },
                {
                  title: "操作者",
                  render: (_, v) => {
                    const name = resolveActorName(v.actorId);
                    return (
                      <div className="min-w-0" title={v.actorId}>
                        <span className="block truncate text-sm">{name}</span>
                        {v.actorId && name !== v.actorId && (
                          <span className="block truncate font-mono text-[11px] text-muted-foreground">
                            {v.actorId}
                          </span>
                        )}
                      </div>
                    );
                  },
                },
                {
                  title: "对象",
                  render: (_, v) => {
                    const name = resolveTargetName(v.targetId);
                    return (
                      <div className="min-w-0" title={v.targetId}>
                        <span className="block truncate text-sm">{name}</span>
                        {v.targetId && name !== v.targetId && (
                          <span className="block truncate font-mono text-[11px] text-muted-foreground">
                            {v.targetId}
                          </span>
                        )}
                      </div>
                    );
                  },
                },
                { title: "时间", render: (_, v) => dateLabel(v.at) },
              ]}
              expandedRow={(value) => (
                <p className="text-sm leading-relaxed text-muted-foreground [overflow-wrap:anywhere]">
                  <span className="block">操作代码：{value.action}</span>{" "}
                  <span className="block">操作者标识：{value.actorId}</span>{" "}
                  <span className="block">对象标识：{value.targetId}</span>{" "}
                  <span className="block">审计标识：{value.id}</span>
                </p>
              )}
              pageSize={10}
              empty={
                <EmptyState
                  title="没有匹配的操作记录"
                  action={
                    <ActionButton variant="outline" onClick={clearFilters}>
                      清除筛选
                    </ActionButton>
                  }
                />
              }
              compact
            />
          </>
        ) : query.data ? (
          <EmptyState
            icon={<ShieldCheck aria-hidden="true" />}
            title="暂无管理操作记录"
            description="核心配置、服务授权、用量重置与账号安全等管理操作将自动留存审计记录。"
          />
        ) : null}
      </QueryState>
    </Section>
  );
}

/** Close the menu before transferring focus into the selected task. */
export function AdminRowMenu({
  name,
  actions,
  disabled = false,
}: {
  name: string;
  disabled?: boolean;
  actions: {
    label: string;
    accessibleLabel?: string;
    destructive?: boolean;
    run: () => void;
  }[];
}) {
  const trigger = useRef<HTMLButtonElement>(null);
  const [open, setOpen] = useState(false);
  const requestedAction = useRef<(() => void) | null>(null);
  return (
    <DropdownMenu open={open} onOpenChange={setOpen}>
      <DropdownMenuTrigger asChild>
        <Button
          ref={trigger}
          disabled={disabled}
          variant="ghost"
          size="icon"
          className="size-11 sm:size-9"
          aria-label={`更多操作 ${name}`}
        >
          <Ellipsis aria-hidden="true" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent
        align="end"
        className="min-w-40"
        onCloseAutoFocus={(event) => {
          const action = requestedAction.current;
          if (!action) return;
          event.preventDefault();
          requestedAction.current = null;
          // Navigation may have removed the row while its menu was closing.
          if (!trigger.current?.isConnected) return;
          trigger.current.focus();
          action();
        }}
      >
        {actions.map((action) => (
          <DropdownMenuItem
            key={action.label}
            disabled={disabled}
            className="min-h-11 sm:min-h-9"
            variant={action.destructive ? "destructive" : "default"}
            aria-label={action.accessibleLabel}
            onSelect={() => {
              requestedAction.current = action.run;
              setOpen(false);
            }}
          >
            {action.destructive && <DeleteOutlined aria-hidden="true" />}
            {action.label}
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
