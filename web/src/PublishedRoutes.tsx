import { fixedMixedExitHops } from "./route-exit-path";
import { RoutePathSelectionEditor } from "./RoutePathSelectionEditor";
import { canCreatePublishedRouteFromDeployment, readOrderedServerPath } from "./server-path-model";
import {
  OperationalIntegerInput,
  operationalInteger,
} from "./OperationalIntegerInput";
import { Metadata } from "@/ui-patterns/metadata";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { PasswordInput } from "@/ui-patterns/password-input";
import { ResourceToolbar, SearchField } from "@/ui-patterns/resource-toolbar";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { AppField, AppForm, useForm } from "@/ui-patterns/form";
import { useConfirm } from "@/ui-patterns/confirmations";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog, TaskPage, TaskSheet } from "@/ui-patterns/task-overlays";
import { useMutation, useQueries, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  AlertCircle,
  CheckCircle2,
  Clock,
  Pencil,
  Users,
  Zap,
  ArrowDown as ArrowDownOutlined,
  ArrowUp as ArrowUpOutlined,
  Trash2 as DeleteOutlined,
  Plus as PlusOutlined,
} from "lucide-react";
import { useContext, useEffect, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { DataTable, TableRowActions, RowActionMenu } from "./DataTable";
import { loadInfrastructure } from "./infrastructure-data";
import { RouteExitEditor } from "./RouteExitEditor";
import { ServerEndpointSelect } from "./ServerEndpointSelect";
import { UserEntries } from "./UserEntries";
import { UserPolicyEditor } from "./UserPolicyEditor";
import {
  policySource,
  policyStatusLabel,
  type EffectivePolicy,
} from "./access-policy-model";
import { APIError, list, loadState, post, request, saveRecord } from "./api";
import {
  EmptyState,
  ErrorNotice,
  PageHeader,
  QueryState,
  Section,
  StatusBadge,
} from "./components";
import { moveItem, newID } from "./model";
import { useUnsavedChanges } from "./navigation";
import { invalidateOutputInputs } from "./output-comparison";
import type { Infrastructure, PlatformEntry, ServerDeployment, Service } from "./types";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { useWorkspaceViewEntry } from "./useWorkspaceViewEntry";
import { WorkspaceHistoryContext } from "./SubscriptionContext";
import { PublicRouteTLSRepair, type PublicRouteTLSRepairTarget } from "./PublicRouteTLSRepair";
import { WORKSPACE_NAVIGATION_EVENT } from "./workspace-history";
import { PublicRouteEditComparison, publicRouteFields, reviewedPublicRoute, type ReviewedPublicRoute } from "./PublicRouteEditComparison";
// Names are not account identities. Keep ambiguous selections identifiable in
// both the open choices and their collapsed selected value.
function routeUserChoices(users: { id: string; name: string }[]) {
  const identities = new Map<string, Set<string>>();
  const identityCaptions = new Set<string>();
  for (const user of users) {
    const label = user.name || user.id;
    const ids = identities.get(label) ?? new Set<string>();
    ids.add(user.id);
    identities.set(label, ids);
    identityCaptions.add(`${label}，账号标识：${user.id}`);
  }
  return users.map(user => {
    const label = user.name || user.id;
    const showIdentity = identities.get(label)!.size > 1 || identityCaptions.has(label);
    return {
      value: user.id,
      label: showIdentity ? <span>{label}<span className="block text-xs text-muted-foreground [overflow-wrap:anywhere]">账号标识：<code>{user.id}</code></span></span> : label,
      "aria-label": showIdentity ? `${label}，账号标识：${user.id}` : label,
      searchText: `${label} ${user.id}`,
    };
  });
}
interface RoutePathSummary {
  hops: {
    kind?: "managed" | "connector";
    endpointId?: string;
    connectorId?: string;
    programEndpointId?: string;
    name?: string;
    metadataState: "snapshot" | "unavailable";
  }[];
}
interface PublishedRouteHop {
  kind: "managed" | "connector";
  endpointId?: string;
  connectorId?: string;
}
export interface PublishedRoute {
  revisionToken?: string;
  id: string;
  name: string;
  deploymentId: string;
  endpointIds: string[];
  hops?: PublishedRouteHop[];
  publicHost: string;
  publicPort: number;
  status: string;
  diagnostics: string[];
  fingerprint?: string;
  pendingChanges?: boolean;
  savedPath?: RoutePathSummary;
  effective?: {
    publicHost: string;
    publicPort: number;
    endpointIds: string[];
    hops?: PublishedRouteHop[];
    fingerprint: string;
    path?: RoutePathSummary;
  } | null;
  path?: {
    id: string;
    entry: string;
    exit: string;
    links: string[];
  };
}
function deriveRouteFromDeployment(
  deployment: ServerDeployment,
  inventory: Infrastructure,
) {
  const programs = Array.isArray(deployment.ir.programs) ? deployment.ir.programs : [];
  const ordered = readOrderedServerPath(deployment, inventory);
  const pathError =
    ordered && !ordered.editable && programs.some((program) => program.connectors?.length)
      ? `无法在此编辑器确认完整链路：${ordered.reason}`
      : null;
  const hops: PublishedRouteHop[] | undefined =
    ordered?.editable && ordered.hops.some((hop) => hop.kind === "connector")
      ? ordered.hops.map((hop) =>
          hop.kind === "managed"
            ? { kind: "managed", endpointId: hop.endpointId }
            : { kind: "connector", connectorId: hop.connectorId },
        )
      : undefined;
  const first = programs[0];
  const host = inventory.hosts.find((h) => h.id === first?.instance?.hostId);
  return {
    source: {
      id: deployment.id,
      revisionToken: deployment.revisionToken,
      ir: JSON.stringify(deployment.ir),
    },
    pathError,
    fields: {
      deploymentId: deployment.id,
      endpointIds: programs
        .map((p) => p?.listener?.id)
        .filter((id): id is string => Boolean(id)),
      hops,
      publicHost: host?.address || "",
      publicPort: first?.listener?.connection?.port || 443,
    },
  };
}

function reviewedCreatedRoute(value: unknown, id: string): PublishedRoute | undefined {
  const reviewed = reviewedPublicRoute(value, id);
  if (!reviewed) return;
  const hops = (value as PublishedRoute).hops;
  if (hops != null && (!Array.isArray(hops) || !hops.every(hop => hop &&
    ((hop.kind === "managed" && typeof hop.endpointId === "string" && !!hop.endpointId && !hop.connectorId) ||
     (hop.kind === "connector" && typeof hop.connectorId === "string" && !!hop.connectorId && !hop.endpointId))))) return;
  return { ...reviewed, status: "unknown", diagnostics: [],
    ...(hops?.length ? { hops: hops.map(hop => hop.kind === "managed"
      ? { kind: "managed" as const, endpointId: hop.endpointId }
      : { kind: "connector" as const, connectorId: hop.connectorId }) } : {}),
  };
}
function createdRouteHops(route: PublishedRoute): PublishedRouteHop[] {
  return route.hops?.length ? route.hops : route.endpointIds.map(endpointId => ({ kind: "managed", endpointId }));
}
function createdRoutePath(route: PublishedRoute) {
  return createdRouteHops(route).map(hop => hop.kind === "connector" ? `外部代理 ${hop.connectorId}` : hop.endpointId).join(" → ");
}
function matchingCreatedRoute(value: unknown, submitted: PublishedRoute) {
  const reviewed = reviewedCreatedRoute(value, submitted.id);
  if (!reviewed) return false;
  return JSON.stringify(publicRouteFields(reviewed)) === JSON.stringify(publicRouteFields(submitted)) &&
    JSON.stringify(createdRouteHops(reviewed)) === JSON.stringify(createdRouteHops(submitted));
}
function canEditMixedMetadata(route: PublishedRoute): boolean {
  const reviewed = reviewedPublicRoute(route, route.id);
  return !!reviewed?.hops?.some(hop => hop.kind === "connector");
}
const mixedMetadataReason = "可修改名称和对外地址；完整转发路径保持不变。";
const mixedPathEditingReason =
  "当前编辑与更换出口暂不支持完整混合路径，已停用以避免丢失连接器。";
// Check the complete route before any managed-only projection or conflict
// comparison. Legacy managed summaries deliberately remain editable.
function hasConnectorHops(value: unknown): boolean {
  if (!value || typeof value !== "object") return false;
  const route = value as Partial<PublishedRoute>;
  return [route.hops, route.savedPath?.hops, route.effective?.hops, route.effective?.path?.hops]
    .some(hops => Array.isArray(hops) && hops.some(hop =>
      hop?.kind === "connector" || !!hop?.connectorId,
    ));
}
function RoutePathComparison({ route }: { route: PublishedRoute }) {
  const fallback = (hops?: PublishedRouteHop[]): RoutePathSummary | undefined => {
    if (!hops?.length) return;
    let programEndpointId: string | undefined;
    return { hops: hops.map(hop => {
      if (hop.kind === "managed") programEndpointId = hop.endpointId;
      return { ...hop, ...(hop.kind === "connector" ? { programEndpointId } : {}), metadataState: "unavailable" };
    }) };
  };
  const saved = route.savedPath?.hops.length ? route.savedPath : fallback(route.hops);
  const confirmed = route.effective?.path?.hops.length ? route.effective.path : fallback(route.effective?.hops);
  const status = (
    <Badge className="whitespace-normal max-w-full" variant="secondary">
      {route.pendingChanges && route.status === "effective"
        ? "上次配置已确认，修改尚待应用"
        : route.status === "draft"
          ? "草稿已保存，尚未确认应用"
          : routeStatus(route.status) || "未知"}
    </Badge>
  );
  if (!saved?.hops.length && !confirmed?.hops.length) return <p>运行配置：{status}</p>;
  type Hop = RoutePathSummary["hops"][number];
  const isConnector = (hop: Hop) => hop.kind === "connector" || !!hop.connectorId;
  const identity = (hop: Hop) => JSON.stringify(isConnector(hop)
    ? ["connector", hop.programEndpointId || "", hop.connectorId || ""]
    : ["managed", hop.endpointId || ""]);
  // Connector display never consumes names or connection metadata. Its stable
  // ID is scoped to a managed program, not a globally unique endpoint ID.
  const name = (hop: Hop) => isConnector(hop)
    ? hop.connectorId || "未知连接器"
    : (hop.metadataState === "snapshot" ? hop.name?.trim() : undefined) || hop.endpointId || "未知端点";
  const all = [...(saved?.hops || []), ...(confirmed?.hops || [])];
  const sequence = (path: RoutePathSummary) =>
    path.hops
      .map((hop) => {
        const label = name(hop);
        const ambiguous = all.some(
          (other) =>
            identity(other) !== identity(hop) && name(other) === label,
        );
        if (!ambiguous) return label;
        return isConnector(hop)
          ? `${label}（经 ${hop.programEndpointId || "未知入口"}）`
          : `${label}（${hop.endpointId || "未知端点"}）`;
      })
      .join(" → ");
  const same =
    !!saved && !!confirmed && confirmed.hops.length === saved.hops.length &&
    saved.hops.every(
      (hop, index) => identity(hop) === identity(confirmed.hops[index]),
    );
  return (
    <div>
      <dl className="grid gap-4 my-4 break-words">
        {confirmed && (
          <div aria-label="已确认路径">
            <dt className="muted text-sm text-muted-foreground mb-1">
              已确认路径
            </dt>
            <dd className="m-0">
              <strong>{sequence(confirmed)}</strong>
              {same && (
                <span className="muted text-sm text-muted-foreground">
                  {hasConnectorHops(route) ? "（已保存的完整路径相同）" : "（已保存路径端点相同）"}
                </span>
              )}
            </dd>
          </div>
        )}
        {saved && !same && (
          <div aria-label="已保存路径">
            <dt className="muted text-sm text-muted-foreground mb-1">
              已保存路径
            </dt>
            <dd className="m-0">
              <strong>{sequence(saved)}</strong>
            </dd>
          </div>
        )}
      </dl>
      <div aria-label="运行配置">{status}</div>
    </div>
  );
}
function RoutePublicAddress({ route }: { route: PublishedRoute }) {
  const effective = route.effective;
  const same =
    effective?.publicHost === route.publicHost &&
    effective.publicPort === route.publicPort;
  return (
    <div className="my-4 break-words">
      <p>
        {same ? "对外地址" : "已保存的对外地址"}：{route.publicHost}:
        {route.publicPort}
      </p>
      {effective && !same && (
        <p>
          已确认的对外地址：{effective.publicHost}:{effective.publicPort}
        </p>
      )}
    </div>
  );
}
const routeStatus = (status: string) =>
  ({ effective: "已确认生效", queued: "等待部署确认", draft: "草稿" })[
    status
  ] || status;
// Matches the verified public-account entry adapters accepted by the API.
// Other core adapters remain available for transit and existing route editing.
function supportsPublicUsers(route: PublishedRoute, deployment?: ServerDeployment) {
  const entry = deployment?.ir.programs.find(
    (program) => program.listener.id === route.endpointIds[0],
  );
  if (!entry) return false;
  const { adapterId, version } = entry.instance;
  const { protocol } = entry.listener.connection;
  if (adapterId === "routeweaver/managed-xray") {
    return version === "26.10.31-rw1" && entry.listener.authentication === "principals" &&
      ["vless", "vmess", "trojan", "shadowsocks", "socks", "http"].includes(protocol);
  }
  if (adapterId === "routeweaver/managed-sing-box") {
    return version === "1.14.4-rw1" && entry.listener.authentication === "principals" &&
      ["vless", "vmess", "trojan", "hysteria", "hysteria2", "anytls", "tuic", "socks", "http", "mixed", "shadowsocks", "snell"].includes(protocol);
  }
  return false;
}
function EntryPrerequisite({ deployment }: { deployment?: ServerDeployment }) {
  return (
    <Notice tone="warning" title="此入口暂不能分配独立用户">
      {
        <>
          <p>请将支持独立用户凭据的监听端点设为路径入口。</p>
          <div className={"flex flex-wrap items-center gap-2"}>
            <a href="#servers">配置服务器入口</a>
            {deployment && (
              <a
                href={`#routes?deployment=${encodeURIComponent(deployment.id)}`}
              >
                查看转发路径「{deployment.name}」
              </a>
            )}
          </div>
        </>
      }
    </Notice>
  );
}
// Keep discoverability identical to the address users can copy from this list.
function publishedRouteAddress(route: PublishedRoute) {
  return `${route.effective?.publicHost || route.publicHost}:${route.effective?.publicPort || route.publicPort}`;
}
export function PublishedRoutesPage() {
  const replaceView = useWorkspaceViewEntry((hash) => {
    const params = new URLSearchParams(hash.split("?")[1] || "");
    const target = params.get("line");
    setEditing((current) => (current?.id === target ? current : null));
    setRequestedCreateDeployment(params.get("createDeployment"));
  });
  const query = useQuery({
    queryKey: ["published-routes"],
    queryFn: () => list<PublishedRoute>("/published-routes"),
  });
  const infrastructure = useQuery({
    queryKey: ["infrastructure"],
    queryFn: loadInfrastructure,
  });
  const [search, setSearch] = useState("");
  const searchInput = useRef<HTMLInputElement>(null);
  const [page, setPage] = useState(1);
  const searchTerm = search.trim().toLocaleLowerCase();
  const visibleRoutes = (query.data ?? []).filter((route) => {
    const deployment = infrastructure.data?.deployments.find(value => value.id === route.deploymentId);
    return !searchTerm || [route.name, route.id, publishedRouteAddress(route), route.publicHost, String(route.publicPort), route.effective?.publicHost,
      route.effective?.publicPort?.toString(), deployment?.name, route.deploymentId]
      .some(value => value?.toLocaleLowerCase().includes(searchTerm));
  });
  useLayoutEffect(() => {
    if (query.data !== undefined) setPage(current => Math.min(current, Math.max(1, Math.ceil(visibleRoutes.length / 10))));
  }, [visibleRoutes.length, query.data]);
  const [editing, setEditing] = useState<PublishedRoute | null>(null);
  const [isNew, setIsNew] = useState(false);
  const [pendingCreate, setPendingCreate] = useState<PublishedRoute | null>(null);
  useUnsavedChanges(!!pendingCreate,
    "线路保存结果尚未确认。离开不会撤销已提交的保存；再次创建前请先核对线路列表。");
  const [principal, setPrincipal] = useState<PublishedRoute | null>(null);
  const [detail, setDetail] = useState<PublishedRoute | null>(null);
  const [contextError, setContextError] = useState<Error | null>(null);
  const [selectedUser, setSelectedUser] = useState<string>();
  const [exitTask, setExitTask] = useState<{
    route: PublishedRoute;
    deployment: ServerDeployment;
    inventory: Infrastructure;
    open: boolean;
    pending: boolean;
    removeAfterClose: boolean;
  } | null>(null);
  const [exitFocusRevision, setExitFocusRevision] = useState(0);
  const openExitTask = (
    route: PublishedRoute,
    deployment: ServerDeployment,
    inventory: Infrastructure,
  ) => {
    if (!inventoryReady || (hasConnectorHops(route) && !fixedMixedExitHops(route))) return;
    setExitTask((current) =>
      current
        ? { ...current, open: true }
        : {
            route,
            deployment,
            inventory,
            open: true,
            pending: false,
            removeAfterClose: false,
          },
    );
  };
  const [requestedLine, setRequestedLine] = useState(() =>
    new URLSearchParams(location.hash.split("?")[1] || "").get("line"),
  );
  const [requestedCreateDeployment, setRequestedCreateDeployment] = useState(() =>
    new URLSearchParams(location.hash.split("?")[1] || "").get(
      "createDeployment",
    ),
  );
  useEffect(() => {
    const changed = () => {
      const params = new URLSearchParams(location.hash.split("?")[1] || "");
      setDetail((current) =>
        current?.id === params.get("line") ? current : null,
      );
      setRequestedLine(params.get("line"));
      setRequestedCreateDeployment(params.get("createDeployment"));
      setSelectedUser(params.get("user") || undefined);
    };
    changed();
    window.addEventListener("hashchange", changed);
    return () => window.removeEventListener("hashchange", changed);
  }, []);
  useEffect(() => {
    if (!requestedLine || !query.data || editing || principal) return;
    const found = query.data.find((line) => line.id === requestedLine);
    if (found) {
      setDetail(found);
      setContextError(null);
    } else setContextError(new Error("找不到指定线路，请从列表中重新选择。"));
    setRequestedLine(null);
  }, [requestedLine, query.data, editing, principal]);
  const openDetail = (line: PublishedRoute) => {
    setContextError(null);
    setDetail(line);
    setSelectedUser(undefined);
    replaceView(`#published-routes?line=${encodeURIComponent(line.id)}`);
  };
  const create = () => {
    if (!pendingCreate && !inventoryReady) return;
    setIsNew(true);
    if (pendingCreate) {
      setEditing(pendingCreate);
      return;
    }
    setEditing({
      id: newID("public-route"),
      name: "",
      deploymentId: "",
      endpointIds: [],
      publicHost: "",
      publicPort: 443,
      status: "draft",
      diagnostics: [],
    });
  };
  const needsTransferPath = infrastructure.data?.deployments.length === 0;
  const inventoryReady = !!infrastructure.data && infrastructure.isSuccess && infrastructure.fetchStatus === "idle";
  useEffect(() => {
    if (
      !requestedCreateDeployment ||
      !inventoryReady ||
      editing ||
      principal ||
      detail ||
      pendingCreate
    )
      return;
    const deployment = infrastructure.data?.deployments.find(
      (candidate) => candidate.id === requestedCreateDeployment,
    );
    setRequestedCreateDeployment(null);
    if (!deployment) {
      replaceView("#published-routes");
      setContextError(new Error("找不到指定的转发路径，请从列表中重新选择。"));
      return;
    }
    if (!canCreatePublishedRouteFromDeployment(deployment)) {
      replaceView("#published-routes");
      setContextError(new Error("该转发路径仍需调整，请先修复后再配置公开线路。"));
      return;
    }
    const derived = deriveRouteFromDeployment(deployment, infrastructure.data);
    replaceView("#published-routes", () => {
      setContextError(null);
      setIsNew(true);
      setEditing({
        id: newID("public-route"),
        name: "",
        ...derived.fields,
        status: "draft",
        diagnostics: [],
      });
    });
  }, [
    requestedCreateDeployment,
    inventoryReady,
    editing,
    principal,
    detail,
    pendingCreate,
    infrastructure.data,
  ]);
  const creationDisabled = !inventoryReady;
  const inventoryNotice = infrastructure.isPaused
    ? <Notice role="status" title="等待网络连接后核对转发路径">暂不能新建、编辑或更换出口。</Notice>
    : infrastructure.error
      ? <Notice tone="warning"
          title="转发路径信息暂时无法读取"
          action={<ActionButton variant="outline" pending={infrastructure.isFetching} onClick={() => infrastructure.refetch()}>重试读取转发路径</ActionButton>}>
          仍可查看线路。新建、编辑和更换出口前请重试。
        </Notice>
      : !inventoryReady
        ? <Notice role="status" title="正在核对转发路径">核对完成后可新建、编辑或更换出口。</Notice>
        : null;
  const creationAction = needsTransferPath ? (
    <ActionButton
      leadingIcon={<PlusOutlined aria-hidden="true" />}
      variant="default"
      asChild
    >
      <a
        href="#routes"
        aria-disabled={creationDisabled || undefined}
        tabIndex={creationDisabled ? -1 : undefined}
        onClick={(event) => {
          if (creationDisabled) event.preventDefault();
        }}
      >
        创建转发路径
      </a>
    </ActionButton>
  ) : (
    <ActionButton
      leadingIcon={<PlusOutlined aria-hidden="true" />}
      variant="default"
      disabled={creationDisabled}
      onClick={create}
    >
      配置公开线路
    </ActionButton>
  );
  const pageEditorOpen = Boolean(editing && infrastructure.data);
  return (
    <>
      <div hidden={pageEditorOpen} aria-hidden={pageEditorOpen || undefined} className="min-w-0 space-y-6">
      <PageHeader
        title="线路"
        action={creationAction}
      />
      {pendingCreate && !editing && <Notice tone="warning" title={`「${pendingCreate.name}」的保存结果尚未确认`}
        action={<ActionButton variant="outline" onClick={create}>核对保存结果</ActionButton>} /> }
      {exitTask && !exitTask.open && (
        <Notice
          tone={exitTask.pending ? "warning" : "info"}
          title={`「${exitTask.route.name}」${exitTask.pending ? "的出口变更保存结果尚未确认" : "有待继续的出口变更"}`}
          action={
            <ActionButton
              className="min-h-11 sm:min-h-9"
              onClick={() =>
                setExitTask((current) => current && { ...current, open: true })
              }
              variant="outline"
            >
              继续核对
            </ActionButton>
          }
        />
      )}
      {inventoryNotice}
      <QueryState
        loading={query.isPending} paused={query.isPaused} loadingLayout="table"
        error={query.error}
        retry={() => query.refetch()}
      >
        <ErrorNotice error={contextError} />
        <Section variant="plain">
          {!!query.data?.length && <ResourceToolbar label="查找线路"
            search={<SearchField ref={searchInput} type="search" aria-label="搜索线路" placeholder="搜索名称、地址或转发路径" value={search} onValueChange={(value) => { setSearch(value); setPage(1); }} />} />}
          {!query.data?.length ? (
            <EmptyState
              icon={<Zap aria-hidden="true" />}
              title="暂无线路"
              description={
                needsTransferPath
                  ? "需先建立服务器转发路径。"
                  : "将服务端转发路径发布为对外接入线路，统一管理公网地址与访问权限。"
              }
              points={[
                "客户端仅获取对外域名与端口，不暴露底层监听与中转拓扑",
                "通过服务方案、用户组或个人授权开放后，对应用户即可在订阅中使用",
              ]}
            />
          ) : !visibleRoutes.length ? (
            <EmptyState title="没有符合条件的线路"
              action={<ActionButton variant="outline" onClick={() => { setSearch(""); setPage(1); searchInput.current?.focus(); }}>清除搜索</ActionButton>} />
          ) : (
            <DataTable
              page={page}
              onPageChange={setPage}
              count={{ total: query.data.length, unit: "条线路", filtered: !!searchTerm }}
              rowKey="id"
              rows={visibleRoutes}
              minWidth={720}
              columns={[
                {
                  title: "线路",
                  render: (_, r) => (
                    <div className="min-w-0">
                      <button
                        className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        onClick={() => openDetail(r)}
                      >
                        {r.name}
                      </button>
                      {hasConnectorHops(r) && !canEditMixedMetadata(r) && (
                        <p id={`mixed-route-${r.id}`} className="mt-1 max-w-md text-xs text-muted-foreground">
                          {mixedPathEditingReason}
                        </p>
                      )}
                    </div>
                  ),
                },
                {
                  title: "对外地址",
                  render: (_, r) => (
                    <span className="font-mono text-xs">{publishedRouteAddress(r)}</span>
                  ),
                },
                {
                  title: "转发路径",
                  render: (_, r) =>
                    infrastructure.data?.deployments.find(
                      (d) => d.id === r.deploymentId,
                    )?.name || r.deploymentId,
                },
                {
                  title: "状态",
                  render: (_, r) => (
                    <div className={"flex flex-wrap items-center gap-2"}>
                      <StatusBadge tone={r.status === "effective" ? (r.pendingChanges ? "neutral" : "success") : "neutral"}>
                        {r.pendingChanges && r.status === "effective"
                          ? "上次发布仍生效"
                          : routeStatus(r.status)}
                      </StatusBadge>
                      {r.pendingChanges && (
                        <StatusBadge tone="warning">草稿待应用</StatusBadge>
                      )}
                    </div>
                  ),
                },
                {
                  title: "操作",
                  align: "right",
                  render: (_, r) => (
                    <TableRowActions name={r.name}>
                      <ActionButton
                        disabled={!inventoryReady}
                        onClick={() => { if (inventoryReady) setPrincipal(r); }}
                        leadingIcon={<Users aria-hidden="true" />}
                        variant="ghost"
                      >
                        配置用户入口
                      </ActionButton>
                      <RowActionMenu name={r.name} disabled={!inventoryReady} actions={[{
                        label: "编辑", icon: <Pencil aria-hidden="true" />,
                        disabled: hasConnectorHops(r) && !canEditMixedMetadata(r),
                        describedBy: hasConnectorHops(r) && !canEditMixedMetadata(r) ? `mixed-route-${r.id}` : undefined,
                        run: () => {
                          if (!inventoryReady || (hasConnectorHops(r) && !canEditMixedMetadata(r))) return;
                          setIsNew(false); setEditing(r);
                        },
                      }]} />
                    </TableRowActions>
                  ),
                },
              ]}
            />
          )}
        </Section>
      </QueryState>
      {principal && (
        <PrincipalEditor
          key={principal.id}
          route={principal}
          publishedRoutes={query.data || []}
          deployment={infrastructure.data?.deployments.find(
            (d) => d.id === principal.deploymentId,
          )}
          onClose={(userId) => {
            setPrincipal(null);
            setDetail(principal);
            setSelectedUser(userId);
            replaceView(
              `#published-routes?line=${encodeURIComponent(principal.id)}${userId ? `&user=${encodeURIComponent(userId)}` : ""}`,
            );
          }}
        />
      )}
      {!editing && detail && (
        <PublicRouteDetail
          key={`detail:${detail.id}`}
          route={detail}
          publishedRoutes={query.data || []}
          sharedLines={(query.data || [])
            .filter(
              (line) =>
                line.id !== detail.id &&
                line.deploymentId === detail.deploymentId,
            )
            .map((line) => line.name)}
          inventory={infrastructure.data}
          inventoryReady={inventoryReady}
          inventoryNotice={inventoryNotice}
          initialUserId={selectedUser}
          exitChangeOpen={!!exitTask?.open}
          exitFocusRevision={exitFocusRevision}
          pendingExitRouteName={exitTask?.route.name}
          onRetarget={openExitTask}
          onUserSelected={setSelectedUser}
          onEdit={(line) => {
            if (!inventoryReady || (hasConnectorHops(line) && !canEditMixedMetadata(line))) return;
            setIsNew(false);
            setEditing(line);
          }}
          onClose={() => {
            setDetail(null);
            replaceView("#published-routes");
          }}
        />
      )}
      {exitTask && (
        <RouteExitEditor
          key={`exit:${exitTask.route.id}`}
          route={exitTask.route}
          deployment={exitTask.deployment}
          inventory={exitTask.inventory}
          open={exitTask.open}
          onPendingChange={(pending) =>
            setExitTask((current) => current && { ...current, pending })
          }
          onClose={(pending) => {
            setExitTask(
              (current) =>
                current && {
                  ...current,
                  open: false,
                  pending: !!pending,
                  removeAfterClose: !pending,
                },
            );
            query.refetch();
            infrastructure.refetch();
          }}
          onAfterClose={() => {
            setExitFocusRevision((value) => value + 1);
            setExitTask((current) =>
              current?.removeAfterClose ? null : current,
            );
          }}
          onSaved={() => {
            setExitTask((current) =>
              current?.open
                ? {
                    ...current,
                    open: false,
                    pending: false,
                    removeAfterClose: true,
                  }
                : null,
            );
            query.refetch();
            infrastructure.refetch();
          }}
        />
      )}
      </div>
      {editing && infrastructure.data && (
        <PublicRouteEditor
          key={`${isNew ? "new" : "existing"}:${editing.id}`}
          initial={editing}
          latest={query.data?.find(route => route.id === editing.id)}
          isNew={isNew}
          pendingCreate={isNew ? pendingCreate : null}
          onPendingCreate={setPendingCreate}
          inventory={infrastructure.data}
          onClose={() => {
            setEditing(null);
          }}
          onSaved={(value) =>
            replaceView(
              `#published-routes?line=${encodeURIComponent(value.id)}${selectedUser ? `&user=${encodeURIComponent(selectedUser)}` : ""}`,
              () => {
                setEditing(null);
                setDetail(value);
              },
            )
          }
        />
      )}
    </>
  );
}
function isPublicTLSRefusal(error: unknown): error is APIError {
  return (
    error instanceof APIError &&
    error.status === 422 &&
    error.message ===
      "public VLESS entries require TLS; unencrypted entries are restricted to explicit private or loopback IPs"
  );
}
function PublicRouteEditor({
  initial,
  latest,
  isNew,
  pendingCreate,
  onPendingCreate,
  inventory,
  onClose,
  onSaved,
}: {
  initial: PublishedRoute;
  latest?: PublishedRoute;
  isNew: boolean;
  pendingCreate: PublishedRoute | null;
  onPendingCreate: (route: PublishedRoute | null) => void;
  inventory: Infrastructure;
  onClose: () => void;
  onSaved: (route: PublishedRoute) => boolean;
}) {
  const initialPrefill = (() => {
    if (!isNew || !initial.deploymentId) return null;
    const d = inventory.deployments.find((item) => item.id === initial.deploymentId);
    return d ? deriveRouteFromDeployment(d, inventory) : null;
  })();
  const [draft, setDraft] = useState(initial);
  const [selectedSource, setSelectedSource] = useState<{
    id: string; revisionToken?: string; ir: string;
  } | null>(() => initialPrefill?.source ?? null);
  const [newPathError, setNewPathError] = useState<string | null>(
    () => initialPrefill?.pathError ?? null,
  );
  const [baseline, setBaseline] = useState(() => ({ ...publicRouteFields(initial), revisionToken: initial.revisionToken }));
  const [publicPort, setPublicPort] = useState<number | string>(initial.publicPort);
  const [portReset, setPortReset] = useState(0);
  const portDirty = String(publicPort) !== String(baseline.publicPort);
  const dirty = JSON.stringify(publicRouteFields({ ...draft, publicPort: baseline.publicPort })) !== JSON.stringify(publicRouteFields(baseline)) || portDirty || JSON.stringify(draft.hops) !== JSON.stringify(initial.hops);
  const { confirm: confirmDiscard, confirming: discardConfirming, close: closeDiscard } =
    useDiscardConfirmation(initial.id);
  const [discardClosing, setDiscardClosing] = useState(false);
  const [pendingEndpoints, setPendingEndpoints] = useState<
    Record<string, boolean>
  >({});
  const pendingEndpointState = useRef<Record<string, boolean>>({});
  const markPending = (key: string, pending: boolean) => {
    if (!!pendingEndpointState.current[key] === pending) return;
    pendingEndpointState.current = { ...pendingEndpointState.current, [key]: pending };
    // Picking a server is already a draft edit, even before an endpoint is
    // chosen. Revoke any comparison/read synchronously with that transition.
    version.current++;
    previewVersion.current = null;
    invalidateComparison();
    invalidateTLSRepair();
    setPreview(null);
    setPendingEndpoints(pendingEndpointState.current);
  };
  const addKey = `add-${draft.deploymentId}-${draft.endpointIds.join("/")}`;
  const selectionPending =
    draft.endpointIds.some((id) => pendingEndpoints[id]) ||
    pendingEndpoints[addKey];
  useUnsavedChanges(
    dirty || selectionPending || !!pendingCreate,
    pendingCreate ? "线路保存结果尚未确认。离开不会撤销已提交的保存；再次创建前请先核对线路列表。" : undefined,
    closeDiscard,
  );
  const [preview, setPreview] = useState<PublishedRoute | null>(null);
  const [checkedBefore, setCheckedBefore] = useState(false);
  const version = useRef(0);
  const previewVersion = useRef<number | null>(null);
  const submitting = useRef(false);
  const attempt = useRef(0);
  const workspace = useContext(WorkspaceHistoryContext);
  const mounted = useRef(false);
  const viewEpoch = useRef(0);
  const comparisonAttempt = useRef(0);
  const comparisonTrigger = useRef<HTMLButtonElement>(null);
  const tlsRepairTrigger = useRef<HTMLButtonElement>(null);
  const inspectTrigger = useRef<HTMLButtonElement>(null);
  const tlsReturnFocus = useRef<"repair" | "inspect" | null>(null);
  const tlsRecheckOnReady = useRef<(() => void) | null>(null);
  const tlsRepairEpoch = useRef(0);
  const [tlsTask, setTLSTask] = useState<{
    target: PublicRouteTLSRepairTarget;
    ready: boolean;
    stillCurrent(): boolean;
  } | null>(null);
  const invalidateTLSRepair = () => {
    tlsRepairEpoch.current++;
    tlsRecheckOnReady.current = null;
    tlsReturnFocus.current = null;
    setTLSTask(null);
  };
  const nameInput = useRef<HTMLInputElement>(null);
  const [readingLatest, setReadingLatest] = useState(false);
  const [recoveringCreate, setRecoveringCreate] = useState(false);
  const [createRecovery, setCreateRecovery] = useState<"unknown" | "absent" | "different">("unknown");
  const [createRecoveryError, setCreateRecoveryError] = useState<string>();
  const [conflictingCreate, setConflictingCreate] = useState<PublishedRoute | null>(null);
  const recoveryAttempt = useRef(0);
  const retryLease = useRef<(() => boolean) | null>(null);
  const [comparisonError, setComparisonError] = useState<string>();
  const [comparison, setComparison] = useState<{
    latest: ReviewedPublicRoute;
    current: ReturnType<typeof publicRouteFields>;
    publicPort: number | string;
    stillCurrent(): boolean;
  } | null>(null);
  const invalidateComparison = () => {
    comparisonAttempt.current++;
    setReadingLatest(false);
    setComparison(null);
    setComparisonError(undefined);
  };
  useLayoutEffect(() => {
    mounted.current = true;
    const changed = () => {
      viewEpoch.current++;
      recoveryAttempt.current++;
      retryLease.current = null;
      setRecoveringCreate(false);
      setCreateRecovery("unknown");
      setCreateRecoveryError(undefined);
      // A same-line view entry does not edit the checked draft. Preserve its
      // preview for a fresh explicit save, but revoke old recovery tasks.
      // Outstanding inspections/completions remain fenced by their view lease.
      invalidateComparison();
      invalidateTLSRepair();
    };
    window.addEventListener(WORKSPACE_NAVIGATION_EVENT, changed);
    window.addEventListener("hashchange", changed);
    return () => {
      mounted.current = false;
      comparisonAttempt.current++;
      tlsRepairEpoch.current++;
      window.removeEventListener(WORKSPACE_NAVIGATION_EVENT, changed);
      window.removeEventListener("hashchange", changed);
    };
  }, []);
  const ownView = () => {
    const hash = location.hash;
    const epoch = viewEpoch.current;
    const owner = workspace?.current;
    const lease = owner?.bindView(hash);
    return () => mounted.current && viewEpoch.current === epoch && location.hash === hash &&
      (!workspace || (workspace.current === owner && !!lease?.(hash)));
  };
  const tlsFailureOwners = useRef(
    new WeakMap<Error, { revision: number; attempt: number; stillCurrent(): boolean }>(),
  );
  // Only the known TLS refusal describes the current draft. Keep other errors,
  // including unknown outcomes and conflicts, under their existing lifecycle.
  const withTLSFailureOwner = async <T,>(request: () => Promise<T>): Promise<T> => {
    const owner = { revision: version.current, attempt: ++attempt.current, stillCurrent: ownView() };
    try {
      return await request();
    } catch (error) {
      if (isPublicTLSRefusal(error)) tlsFailureOwners.current.set(error, owner);
      throw error;
    }
  };
  const client = useQueryClient();
  const resolved = useQuery<PublishedRoute>({
    queryKey: ["published-route-resolve", initial.id],
    queryFn: () => request<PublishedRoute>(`/published-routes/${encodeURIComponent(initial.id)}/resolve`),
    enabled: false,
  });
  const [mixedLatest, setMixedLatest] = useState(false);
  const deployment = inventory.deployments.find(
    (d) => d.id === draft.deploymentId,
  );
  const draftHasConnectors = hasConnectorHops(draft);
  // Inventory omits secrets. Its revision token detects changes hidden by that
  // redaction; serialized IR also supports tokenless older inventory snapshots.
  const matchesSelectedSource = (source?: ServerDeployment) => !!source && !!selectedSource &&
    source.id === selectedSource.id && source.revisionToken === selectedSource.revisionToken &&
    JSON.stringify(source.ir) === selectedSource.ir;
  const sourceChanged = isNew && !!draft.deploymentId && !matchesSelectedSource(deployment);
  const metadataOnly = !isNew && canEditMixedMetadata(baseline as PublishedRoute);
  const sameTopology = (value: PublishedRoute) => value.deploymentId === baseline.deploymentId && JSON.stringify(value.endpointIds) === JSON.stringify(baseline.endpointIds) && JSON.stringify(value.hops) === JSON.stringify(baseline.hops);
  const mixedEditingBlocked = !isNew && !metadataOnly && (mixedLatest ||
    [initial, latest, draft, resolved.data].some(hasConnectorHops));
  const mixedRouteKnown = () => !isNew && !metadataOnly && (mixedEditingBlocked ||
    hasConnectorHops(client.getQueryData<PublishedRoute[]>(["published-routes"])?.find(route => route.id === initial.id)) ||
    hasConnectorHops(client.getQueryData(["published-route-resolve", initial.id])));
  const pathInventory = {
    ...inventory,
    endpoints: (deployment?.ir.programs || []).map((p) => p.listener),
    instances: (deployment?.ir.programs || []).map((p) => p.instance),
  };
  const payload = () => {
    if (mixedRouteKnown()) throw new Error(mixedPathEditingReason);
    if (metadataOnly && (!sameTopology(draft) || !canEditMixedMetadata(baseline as PublishedRoute))) throw new Error("完整转发路径尚未确认，请重新读取线路。");
    if (newPathError) throw new Error(newPathError);
    const currentSource = client.getQueryData<Infrastructure>(["infrastructure"])?.deployments.find(value => value.id === draft.deploymentId);
    if (sourceChanged || (isNew && !!draft.deploymentId && !matchesSelectedSource(currentSource)))
      throw new Error("转发路径已变化，请重新载入并核对完整链路。");
    const port = operationalInteger(publicPort, 1, 65535);
    if (port === undefined) throw new Error("对外端口须为 1–65535 的整数，且不能留空。");
    return {
      id: draft.id,
      name: draft.name,
      deploymentId: draft.deploymentId,
      endpointIds: draft.endpointIds,
      ...((isNew && draftHasConnectors) || metadataOnly ? { hops: draft.hops?.map(hop => ({...hop})) } : {}),
      publicHost: draft.publicHost,
      publicPort: port,
    };
  };
  const update = (patch: Partial<PublishedRoute>) => {
    if (pendingCreate || (metadataOnly && (patch.deploymentId !== undefined || patch.endpointIds !== undefined || patch.hops !== undefined))) return;
    if (patch.publicPort !== undefined) {
      setPublicPort(patch.publicPort);
      setPortReset(value => value + 1);
    }
    version.current++;
    previewVersion.current = null;
    invalidateComparison();
    invalidateTLSRepair();
    setDraft({ ...draft, ...patch });
    setPreview(null);
  };
  const inspect = useMutation({
    mutationFn: async () => {
      const revision = version.current;
      const stillCurrent = ownView();
      previewVersion.current = null;
      setPreview(null);
      return {
        value: await withTLSFailureOwner(() =>
          post<PublishedRoute>("/published-routes/preview", payload()),
        ),
        revision,
        stillCurrent,
      };
    },
    onSuccess: ({ value, revision, stillCurrent }) => {
      if (stillCurrent() && version.current === revision) {
        previewVersion.current = revision;
        setPreview(value);
        setCheckedBefore(true);
      }
    },
  });
  const save = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    onSettled: () => {
      submitting.current = false;
      invalidateOutputInputs(client);
    },
    // Carry the originating view completion and exact submitted identity through
    // the request. A replay is create-only, never an update to an existing row.
    mutationFn: async ({ complete: _complete, retry = false }: { complete: typeof onSaved; retry?: boolean }) => {
      if (!isNew) return withTLSFailureOwner(() => saveRecord<PublishedRoute>(
        "published-routes", { ...payload(), revisionToken: baseline.revisionToken }, false,
      ));
      const submitted: PublishedRoute = retry && pendingCreate ? pendingCreate : {
        ...payload(), status: "draft", diagnostics: [],
      };
      if (isNew) {
        onPendingCreate(submitted);
        setCreateRecovery("unknown");
        retryLease.current = null;
        setCreateRecoveryError(undefined);
      }
      try {
        const value = await withTLSFailureOwner(() => saveRecord<PublishedRoute>(
          "published-routes", { ...publicRouteFields(submitted),
            ...(isNew && submitted.hops?.length ? { hops: submitted.hops } : {}),
            revisionToken: baseline.revisionToken }, isNew,
        ));
        if (isNew && !matchingCreatedRoute(value, submitted))
          throw new Error("无法确认返回的线路身份与保存内容。");
        return isNew ? reviewedCreatedRoute(value, submitted.id)! : value;
      } catch (error) {
        // These first-attempt refusals precede persistence. A refusal of a retry
        // says nothing about whether its earlier, unknown attempt committed.
        if (isNew && !retry && error instanceof APIError && error.details !== null && typeof error.details === "object" && [401, 403, 409, 422].includes(error.status))
          onPendingCreate(null);
        throw error;
      }
    },
    onSuccess: (value, { complete }) => {
      client.invalidateQueries({ queryKey: ["published-routes"] });
      client.invalidateQueries({ queryKey: ["published-route-resolve", draft.id] });
      if (complete(value) && isNew) onPendingCreate(null);
    },
  });
  const recoverCreate = async () => {
    if (!pendingCreate || save.isPending || recoveringCreate) return;
    const submitted = pendingCreate;
    const sequence = ++recoveryAttempt.current;
    const currentView = ownView();
    const stillCurrent = () => currentView() && sequence === recoveryAttempt.current;
    setRecoveringCreate(true);
    setCreateRecovery("unknown");
    retryLease.current = null;
    setCreateRecoveryError(undefined);
    try {
      const value = await request<unknown>(`/published-routes/${encodeURIComponent(submitted.id)}/resolve`);
      if (!stillCurrent()) return;
      const reviewed = reviewedCreatedRoute(value, submitted.id);
      if (!reviewed) {
        setCreateRecoveryError("无法确认返回的线路身份与内容，请重新核对。");
      } else if (!matchingCreatedRoute(reviewed, submitted)) {
        setCreateRecovery("different");
        setConflictingCreate(reviewed);
      } else {
        client.invalidateQueries({ queryKey: ["published-routes"] });
        client.invalidateQueries({ queryKey: ["published-route-resolve", submitted.id] });
        if (onSaved(reviewed)) onPendingCreate(null);
      }
    } catch (error) {
      if (!stillCurrent()) return;
      if (error instanceof APIError && error.status === 404) {
        setCreateRecovery("absent");
        retryLease.current = stillCurrent;
      } else setCreateRecoveryError("暂时无法核对保存结果。已提交的线路内容保留，请稍后重试核对。");
    } finally {
      if (stillCurrent()) setRecoveringCreate(false);
    }
  };
  const conflicted = !pendingCreate && save.error instanceof APIError && save.error.status === 409;
  const readLatest = async () => {
    if (isNew || !conflicted || readingLatest || save.isPending || selectionPending) return;
    const sequence = ++comparisonAttempt.current;
    const revision = version.current;
    const currentView = ownView();
    const stillCurrent = () => currentView() && comparisonAttempt.current === sequence && version.current === revision;
    setReadingLatest(true);
    setComparisonError(undefined);
    try {
      const value = await request<unknown>(`/published-routes/${encodeURIComponent(initial.id)}/resolve`);
      if (!stillCurrent()) return;
      if (hasConnectorHops(value) && !canEditMixedMetadata(value as PublishedRoute)) {
        setMixedLatest(true);
        setComparisonError("无法确认最新完整路径，当前输入已保留。");
        return;
      }
      if (metadataOnly && !hasConnectorHops(value)) {
        setComparisonError("线路路径类型已变化。当前输入已保留，请关闭后重新打开最新线路再编辑。");
        return;
      }
      const latest = reviewedPublicRoute(value, initial.id);
      if (!latest || !baseline.revisionToken?.trim()) {
        setComparisonError("无法确认最新线路的身份或版本。当前输入已保留，请稍后重新读取。");
      } else if (latest.revisionToken === baseline.revisionToken) {
        setComparisonError("未发现更新的线路版本。冲突可能来自线路身份或关联配置，当前输入已保留，请核对转发路径后重新读取。");
      } else {
        setComparison({ latest, current: publicRouteFields(draft), publicPort, stillCurrent });
      }
    } catch (error) {
      if (!stillCurrent()) return;
      setComparisonError(error instanceof APIError && error.status === 404
        ? "找不到这条线路。当前输入已保留，请确认线路是否已删除。"
        : error instanceof APIError && [401, 403].includes(error.status)
          ? "暂时无法读取这条线路，请确认登录状态与访问权限。当前输入已保留。"
          : "无法读取最新线路。当前输入已保留，请重试。");
    } finally {
      if (mounted.current && comparisonAttempt.current === sequence) setReadingLatest(false);
    }
  };
  const error = [inspect.error, save.error].find((error) => {
    if (!isPublicTLSRefusal(error)) return !!error;
    const owner = tlsFailureOwners.current.get(error);
    return !!owner && owner.stillCurrent() &&
      owner.revision === version.current && owner.attempt === attempt.current;
  });
  const openTLSRepair = () => {
    if (!isPublicTLSRefusal(error) || tlsTask || save.isPending || inspect.isPending || selectionPending || !draft.endpointIds[0]) return;
    const epoch = ++tlsRepairEpoch.current;
    const revision = version.current;
    const currentView = ownView();
    const stillCurrent = () => currentView() && tlsRepairEpoch.current === epoch && version.current === revision;
    if (!stillCurrent()) return;
    invalidateComparison();
    previewVersion.current = null;
    setPreview(null);
    setTLSTask({
      target: { lineId: draft.id, deploymentId: draft.deploymentId, endpointId: draft.endpointIds[0] },
      ready: false,
      stillCurrent,
    });
  };
  const chooseDeployment = (id: string, keepAddress = false) => {
    if (save.isPending || submitting.current) return;
    const d = inventory.deployments.find((item) => item.id === id);
    if (!d) {
      setNewPathError(null);
      setSelectedSource(null);
      update({
        deploymentId: id,
        endpointIds: [],
        hops: undefined,
        ...(!keepAddress ? { publicHost: "", publicPort: 443 } : {}),
      });
      return;
    }
    const derived = deriveRouteFromDeployment(d, inventory);
    setNewPathError(derived.pathError);
    setSelectedSource(derived.source);
    update(
      keepAddress
        ? {
            deploymentId: derived.fields.deploymentId,
            endpointIds: derived.fields.endpointIds,
            hops: derived.fields.hops,
          }
        : derived.fields,
    );
  };
  const close = () => {
    if (save.isPending) return;
    if (pendingCreate) return onClose();
    if (comparison || tlsTask) return;
    if (!selectionPending && !dirty) {
      invalidateComparison();
      return onClose();
    }
    confirmDiscard(
      {
        title: "放弃未保存的公开线路修改？",
        description: "当前公开线路输入尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => {
        invalidateComparison();
        setDiscardClosing(true);
      },
    );
  };
  return (
    <>
    <TaskPage
      keepMounted={!!tlsTask}
      bodySurface="plain"
      bodyProps={{ className: "space-y-5" }}
      title={isNew ? "配置公开线路" : `编辑 ${initial.name}`}
      open={!discardClosing && !tlsTask}
      footer={
        <>
          <ActionButton
            disabled={save.isPending}
            onClick={close}
            variant="outline"
          >
            {pendingCreate ? "稍后核对" : "取消"}
          </ActionButton>
          {!pendingCreate && (
            <ActionButton
              ref={inspectTrigger}
              pending={inspect.isPending}
              keepFocusableWhilePending
              disabled={
                mixedEditingBlocked || sourceChanged || !!newPathError ||
                save.isPending ||
                !draft.name.trim() ||
                !deployment ||
                !draft.publicHost ||
                !draft.endpointIds.length ||
                selectionPending
              }
              onKeyDown={event => { if (event.repeat) event.preventDefault(); }}
              onClick={event => { if (event.detail <= 1 && !comparison && !tlsTask && !mixedRouteKnown()) inspect.mutate(); }}
              variant={preview ? "outline" : "default"}
            >
              检查公开线路
            </ActionButton>
          )}
          {preview && !pendingCreate && (
            <ActionButton
              aria-label="保存公开线路"
              disabled={
                mixedEditingBlocked || sourceChanged || !!newPathError ||
                !preview ||
                !!preview.diagnostics?.length ||
                selectionPending ||
                conflicted
              }
              pending={save.isPending}
              onKeyDown={event => { if (event.repeat) event.preventDefault(); }}
              onClick={event => {
                if (event.detail > 1 || submitting.current || conflicted || comparison || tlsTask || mixedRouteKnown() ||
                  previewVersion.current !== version.current || !preview || preview.diagnostics?.length || selectionPending) return;
                submitting.current = true;
                save.mutate({ complete: onSaved });
              }}
              variant="default"
            >
              保存公开线路
            </ActionButton>
          )}
        </>
      }
      initialFocus={() => tlsReturnFocus.current === "repair"
        ? tlsRepairTrigger.current || inspectTrigger.current || nameInput.current
        : tlsReturnFocus.current === "inspect" ? inspectTrigger.current || nameInput.current : null}
      onOpenChange={(next) => {
        if (!next) close();
      }}
      onReady={() => {
        const recheck = tlsRecheckOnReady.current;
        tlsRecheckOnReady.current = null;
        tlsReturnFocus.current = null;
        recheck?.();
      }}
      onClosed={() => {
        if (discardClosing) onClose();
        else if (tlsTask) {
          // Finish the parent's exit before opening the next focus scope.
          if (tlsTask.stillCurrent())
            setTLSTask(current => current === tlsTask ? { ...current, ready: true } : current);
          else invalidateTLSRepair();
        }
      }}
      size="lg"
      pending={save.isPending || !!comparison}
    >
      {mixedEditingBlocked && <Notice tone="warning" title={mixedPathEditingReason} />}
      {newPathError && <Notice tone="warning" title={newPathError} />}
      {sourceChanged && (!pendingCreate || save.isPending) && <Notice tone="warning" title="转发路径已变化，请重新核对完整链路。">
        <ActionButton variant="outline" disabled={save.isPending} onClick={() => chooseDeployment(draft.deploymentId, true)}>重新载入所选路径</ActionButton>
      </Notice>}
      <ErrorNotice
        error={pendingCreate ? null : error}
        presentation={
          isPublicTLSRefusal(error)
            ? {
                title: "公网入口需要启用 TLS",
                recovery:
                  "当前输入已保留。可在这里修正入口与转发路径，再重新检查。",
                detailsLabel: "技术详情",
              }
            : undefined
        }
      />
      {!pendingCreate && isPublicTLSRefusal(error) && <ActionButton
        ref={tlsRepairTrigger}
        variant="outline"
        disabled={save.isPending || inspect.isPending || selectionPending || discardConfirming}
        onKeyDown={event => { if (event.repeat) event.preventDefault(); }}
        onClick={event => { if (event.detail <= 1) openTLSRepair(); }}
      >就地修复 TLS</ActionButton>}
      {conflicted && (
        <Notice
          tone="warning"
          title={isNew ? "线路未保存，当前身份与已有配置冲突。当前输入已保留。" : "线路保存发生冲突。当前输入已保留，请读取最新版本并核对。"}
          action={
            <div className="flex flex-wrap gap-2">
            {!isNew && <ActionButton
              ref={comparisonTrigger}
              pending={readingLatest}
              disabled={selectionPending || inspect.isPending || discardConfirming}
              onClick={() => void readLatest()}
              variant="outline"
            >读取最新版本并比较</ActionButton>}
            <ActionButton
              onClick={() =>
                confirmDiscard(
                  {
                    title: "放弃当前修改并返回？",
                    description: "重新打开编辑时会读取完整的新版本。",
                    confirmLabel: "放弃修改并返回",
                    cancelLabel: "保留当前输入",
                  },
                  async (stillCurrent) => {
                    await client.invalidateQueries({
                      queryKey: ["published-routes"],
                    });
                    await client.invalidateQueries({
                      queryKey: ["published-route-resolve", draft.id],
                    });
                    if (stillCurrent()) {
                      invalidateComparison();
                      setDiscardClosing(true);
                    }
                  },
                )
              }
              variant="outline"
            >
              放弃修改并返回
            </ActionButton>
            </div>
          }
        />
      )}
      {comparisonError && <Notice tone="warning" title={comparisonError} />}
      {pendingCreate && !save.isPending && <Notice tone="warning" title="线路保存结果尚未确认">
        <p>{createRecovery === "different"
          ? "此身份已有不同的线路内容。无法据此确认先前保存结果；当前提交内容已保留，不会覆盖已有线路。"
          : createRecovery === "absent"
            ? "当前尚未找到此线路，先前请求仍可能完成。可以继续核对，或明确重试同一份内容；重试不会覆盖已有线路。"
            : "先核对已提交的线路，再决定下一步。核对不会重新保存或应用服务器配置。"}</p>
        {createRecovery === "different" && conflictingCreate && <div className="mt-2 space-y-2">
          <p>已提交：{pendingCreate.name}，{pendingCreate.publicHost}:{pendingCreate.publicPort}</p>
          <p>当前保存：{conflictingCreate.name}，{conflictingCreate.publicHost}:{conflictingCreate.publicPort}</p>
          <details><summary>查看线路身份与路径</summary>
            <p>线路 ID：{pendingCreate.id}</p>
            <p>已提交路径：{pendingCreate.deploymentId}，{createdRoutePath(pendingCreate)}</p>
            <p>当前保存路径：{conflictingCreate.deploymentId}，{createdRoutePath(conflictingCreate)}</p>
          </details>
        </div>}
        {createRecoveryError && <p>{createRecoveryError}</p>}
        <div className="mt-3 flex flex-wrap gap-2">
          <ActionButton variant="outline" pending={recoveringCreate} onClick={() => void recoverCreate()}>核对保存结果</ActionButton>
          <ActionButton variant="ghost" disabled={recoveringCreate} onClick={() => confirmDiscard({
            title: `结束「${pendingCreate.name}」的保存核对？`,
            description: "这只会放弃本页保留的提交内容，不会撤销已经提交或保存的线路。再次创建前请先核对线路列表。",
            confirmLabel: "结束核对并返回",
            cancelLabel: "继续核对",
          }, async stillCurrent => {
            const currentView = ownView();
            await client.invalidateQueries({ queryKey: ["published-routes"] });
            if (!stillCurrent() || !currentView()) return;
            recoveryAttempt.current++;
            retryLease.current = null;
            onPendingCreate(null);
            setDiscardClosing(true);
          })}>结束本次核对…</ActionButton>
          {createRecovery === "absent" && <ActionButton variant="outline" onKeyDown={event => { if (event.repeat) event.preventDefault(); }} onClick={event => {
            if (event.detail > 1 || submitting.current || !retryLease.current?.()) return;
            submitting.current = true;
            retryLease.current = null;
            save.mutate({ complete: onSaved, retry: true });
          }}>重试保存同一线路</ActionButton>}
        </div>
      </Notice>}
      {!pendingCreate && <>
      <Notice
        tone="info"
        title={
          preview
            ? "核对检查结果后保存"
            : checkedBefore
              ? "内容已变更，请重新检查线路。"
              : "先检查线路，再核对结果并保存；用户授权与服务器配置应用需分别确认。"
        }
      />
      </>}
      <div inert={save.isPending || !!pendingCreate} className="space-y-5">
        <div className="space-y-4 rounded-lg border bg-card p-5 sm:p-6">
          <label className="standalone-label grid gap-2 text-sm font-medium">
            线路名称
            <Input
              ref={nameInput}
              value={draft.name}
              onChange={(e) => update({ name: e.target.value })}
            />
          </label>
          {metadataOnly ? <div className="space-y-1"><p className="text-sm font-medium">服务器转发路径</p><div className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-sm text-muted-foreground"><span>{deployment?.name || draft.deploymentId}</span><span>{mixedMetadataReason}</span></div></div> : <label className="standalone-label grid gap-2 text-sm font-medium">
            服务器转发路径
            <ChoiceSelect
              value={draft.deploymentId || undefined}
              options={inventory.deployments.map((d) => ({
                value: d.id,
                label: d.name,
              }))}
              onValueChange={(value) => {
                if (value !== undefined) chooseDeployment(value);
              }}
            />
          </label>}
        </div>
        {draft.endpointIds.length > 0 &&
          !supportsPublicUsers(draft, deployment) && (
            <EntryPrerequisite deployment={deployment} />
          )}
        <Section
          title="转发路径"
        >
          <div className="path-summary space-y-3" aria-label="公开线路转发路径">
            {newPathError ? <span>完整路径尚未确认，请先在转发设置中核对。</span> : (draftHasConnectors ? draft.hops || [] : draft.endpointIds.map(endpointId => ({ kind: "managed" as const, endpointId }))).map((hop, index) => (
              <span key={`${index}-${hop.kind}`}>
                {index > 0 && <i> → </i>}
                {hop.kind === "connector" ? `外部代理 ${hop.connectorId}` :
                  pathInventory.endpoints.find(endpoint => endpoint.id === hop.endpointId)?.name || hop.endpointId}
              </span>
            ))}
            {!draft.endpointIds.length && (
              <span className="muted text-sm text-muted-foreground">
                先选择上方的服务器转发路径
              </span>
            )}
          </div>
          {draftHasConnectors ? (
            !metadataOnly && <p className="text-sm text-muted-foreground">此线路使用完整代理链。需要调整顺序时，请先编辑转发路径，再重新选择。</p>
          ) : (
          <Accordion type="multiple" defaultValue={[]} className="w-full">
            {[
              {
                key: "path",
                label:
                  "\u8C03\u6574\u516C\u5F00\u8303\u56F4\uFF08\u4EC5\u5F53\u9700\u8981\u4F7F\u7528\u8DEF\u5F84\u7684\u4E00\u90E8\u5206\uFF09",
                children: (
                  <>
                    <p className="muted text-sm text-muted-foreground">
                      只能使用所选转发路径中的入口。顺序必须符合实际转发配置，保存前仍需检查。
                    </p>
                    <ActionButton
                      disabled={!deployment}
                      onClick={() =>
                        update({
                          endpointIds:
                            deployment?.ir.programs.map((p) => p.listener.id) ||
                            [],
                        })
                      }
                      variant="outline"
                    >
                      恢复完整路径
                    </ActionButton>
                    {draft.endpointIds.map((id, index) => (
                      <div
                        className="ordered-hop flex flex-wrap items-center gap-2 rounded-lg border p-3 [&_.server-endpoint-select]:basis-full [&_.server-endpoint-select]:grow sm:[&_.server-endpoint-select]:basis-1/2"
                        key={id}
                      >
                        <span className="step-index flex size-6 items-center justify-center rounded-full bg-muted text-xs">
                          {index + 1}
                        </span>
                        <ServerEndpointSelect
                          inventory={pathInventory}
                          value={id}
                          label={`公开路径第 ${index + 1} 跳`}
                          allowedIds={pathInventory.endpoints
                            .filter(
                              (e) =>
                                e.id === id ||
                                !draft.endpointIds.includes(e.id),
                            )
                            .map((e) => e.id)}
                          onPendingChange={(pending) =>
                            markPending(id, pending)
                          }
                          onChange={(next) =>
                            update({
                              endpointIds: draft.endpointIds.map((value, i) =>
                                i === index ? next : value,
                              ),
                            })
                          }
                        />
                        <ActionButton
                          aria-label={`上移公开路径第 ${index + 1} 跳`}
                          disabled={index === 0}
                          leadingIcon={<ArrowUpOutlined aria-hidden="true" />}
                          onClick={() =>
                            update({
                              endpointIds: moveItem(
                                draft.endpointIds,
                                index,
                                index - 1,
                              ),
                            })
                          }
                          variant="outline"
                        />
                        <ActionButton
                          aria-label={`下移公开路径第 ${index + 1} 跳`}
                          disabled={index === draft.endpointIds.length - 1}
                          leadingIcon={<ArrowDownOutlined aria-hidden="true" />}
                          onClick={() =>
                            update({
                              endpointIds: moveItem(
                                draft.endpointIds,
                                index,
                                index + 1,
                              ),
                            })
                          }
                          variant="outline"
                        />
                        <ActionButton
                          aria-label={`移除公开路径第 ${index + 1} 跳`}
                          leadingIcon={<DeleteOutlined aria-hidden="true" />}
                          onClick={() =>
                            update({
                              endpointIds: draft.endpointIds.filter(
                                (_, i) => i !== index,
                              ),
                            })
                          }
                          variant="outline"
                        />
                      </div>
                    ))}
                    <ServerEndpointSelect
                      key={addKey}
                      inventory={pathInventory}
                      label="添加公开路径"
                      allowedIds={pathInventory.endpoints
                        .filter((e) => !draft.endpointIds.includes(e.id))
                        .map((e) => e.id)}
                      onPendingChange={(pending) =>
                        markPending(addKey, pending)
                      }
                      onChange={(id) =>
                        update({ endpointIds: [...draft.endpointIds, id] })
                      }
                    />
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
          )}
        </Section>
        <div className="form-grid grid gap-4 rounded-lg border bg-card p-5 sm:grid-cols-2 sm:p-6">
          <label className="grid gap-2 text-sm font-medium">
            对外域名或 IP
            <Input
              value={draft.publicHost}
              onChange={(e) => update({ publicHost: e.target.value })}
            />
          </label>
          <label className="grid gap-2 text-sm font-medium">
            对外端口
            <OperationalIntegerInput
              key={portReset}
              min={1}
              max={65535}
              value={publicPort}
              onInputText={(raw) => {
                setPublicPort(raw);
                update({});
              }}
            />
          </label>
        </div>
        {preview && !pendingCreate && (
          <Notice
            className="mt-4"
            tone={preview.diagnostics?.length ? "warning" : "info"}
            title={
              preview.diagnostics?.length ? "需要调整公开线路" : "路径检查完成"
            }
          >
            {preview.diagnostics?.join(" ") ||
              "可以保存线路身份；分配用户和节点应用仍是后续独立步骤。"}
          </Notice>
        )}
      </div>
    </TaskPage>
    {tlsTask?.ready && <PublicRouteTLSRepair
      target={tlsTask.target}
      inventory={inventory}
      isCurrent={tlsTask.stillCurrent}
      onClose={() => {
        invalidateTLSRepair();
        tlsReturnFocus.current = "repair";
      }}
      onRecheck={() => {
        if (!tlsTask.stillCurrent()) return;
        invalidateTLSRepair();
        version.current++;
        previewVersion.current = null;
        setPreview(null);
        tlsReturnFocus.current = "inspect";
        const revision = version.current;
        const epoch = tlsRepairEpoch.current;
        const currentView = ownView();
        // Mount and focus the returned task before the check marks its action
        // aria-disabled. Pending keeps that focus; completion never moves it.
        // This consumes the explicit repair action once, only in its own draft.
        tlsRecheckOnReady.current = () => {
          if (currentView() && version.current === revision && tlsRepairEpoch.current === epoch)
            inspect.mutate();
        };
      }}
    />}
    {comparison && <PublicRouteEditComparison
      current={comparison.current}
      publicPort={comparison.publicPort}
      latest={comparison.latest}
      inventory={inventory}
      returnFocus={comparisonTrigger.current}
      continueFocus={nameInput.current}
      onCancel={() => invalidateComparison()}
      onContinue={(selected, port) => {
        if (!comparison.stillCurrent()) {
          invalidateComparison();
          setComparisonError("比较期间内容或页面已变化，请重新读取最新版本。当前输入已保留。");
          return;
        }
        version.current++;
        previewVersion.current = null;
        setDraft(current => ({ ...current, ...selected }));
        setPublicPort(port);
        if (port !== comparison.publicPort) setPortReset(value => value + 1);
        setBaseline(comparison.latest);
        pendingEndpointState.current = {};
        setPendingEndpoints({});
        setPreview(null);
        setCheckedBefore(true);
        inspect.reset();
        save.reset();
        invalidateComparison();
      }}
    />}
    </>
  );
}
function authorizationRouteChoices(legacy: { id: string; name: string }[], published: PublishedRoute[]) {
  return [...new Map([...legacy, ...published].map(route => [route.id, route])).values()];
}

function PrincipalEditor({
  route,
  publishedRoutes,
  deployment,
  onClose,
  initialUserId,
  pathHref,
}: {
  route: PublishedRoute;
  publishedRoutes: PublishedRoute[];
  deployment?: ServerDeployment;
  onClose: (userId?: string) => void;
  initialUserId?: string;
  pathHref?: string;
}) {
  const [form] = useForm();
  const [accountId, setAccountId] = useState(initialUserId);
  const [batch, setBatch] = useState(false);
  const [editingPolicy, setEditingPolicy] = useState(false);
  const close = () => onClose(batch ? undefined : accountId);
  const [credentialVersion] = useState(() => newID("credential"));
  const users = useQuery({
    queryKey: ["principal-users"],
    queryFn: loadState,
    enabled: !!route,
    staleTime: 0,
  });
  const serviceCatalog = useQuery({
    queryKey: ["services"],
    queryFn: () => list<Service>("/services"),
    enabled: !!accountId,
    refetchOnMount: "always",
    staleTime: 0,
  });
  const client = useQueryClient();
  const [createdCount, setCreatedCount] = useState(0);
  const entryId = route.endpointIds[0];
  const programs = deployment?.ir.programs || [];
  const instanceId = programs.find(program => program.listener.id === entryId)?.instance.id;
  const otherListeners = publishedRoutes.filter(candidate => {
    const listenerId = candidate.endpointIds[0];
    return candidate.deploymentId === route.deploymentId && listenerId !== entryId &&
      !!instanceId && programs.some(program => program.listener.id === listenerId && program.instance.id === instanceId) &&
      supportsPublicUsers(candidate, deployment);
  });
  const mutation = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    onSettled: () => invalidateOutputInputs(client),
    mutationFn: (v: {
      accountId: string;
      accountIds?: string[];
      routeIds?: string[];
      credentialVersion: string;
      uuid?: string;
      flow?: string;
    }) => {
      if (batch) {
        const count = (v.accountIds?.length || 0) * (1 + (v.routeIds?.length || 0));
        if (count < 2 || count > 100) {
          return Promise.reject(new Error("一次可创建 2 至 100 个入口，每位用户在每条所选线路上各有一个入口"));
        }
        return post<{ entries: { entryId: string }[] }>(`/published-routes/${route.id}/principals/batch`, {
          accountIds: v.accountIds,
          ...(v.routeIds?.length ? { routeIds: v.routeIds } : {}),
          requestId: credentialVersion,
        }).then(({ entries }) => entries.length);
      }
      return post<{
        entryId: string;
        status: string;
      }>(`/published-routes/${route.id}/principals`, {
        accountId: v.accountId,
        credentialVersion:
          v.credentialVersion || form.getFieldValue("credentialVersion"),
        ...(v.uuid ? { credential: { uuid: v.uuid, flow: v.flow } } : {}),
      }).then(() => 1);
    },
    onSuccess: (count) => {
      setCreatedCount(count);
      form.resetFields();
      client.invalidateQueries({ queryKey: ["infrastructure"] });
      client.invalidateQueries({ queryKey: ["published-routes"] });
      client.invalidateQueries({ queryKey: ["user-entries"] });
    },
  });
  const failedUser = users.data?.users.find(
    (u) => u.id === mutation.variables?.accountId,
  );
  const authorizationError =
    mutation.error instanceof APIError && mutation.error.status === 403
      ? mutation.error.message ===
        "published route is not assigned to this account"
        ? `${failedUser?.name || "所选用户"} 尚未获准使用「${route.name}」`
        : mutation.error.message === "account service is not active"
          ? `${failedUser?.name || "所选用户"} 的服务当前不可用`
          : null
      : null;
  const selectedUser = users.data?.users.find((user) => user.id === accountId);
  return (
    <>
      <TaskDialog
        bodyProps={{ className: "space-y-5" }}
        title={`配置「${route.name}」的用户入口`}
        open={!!route}
        footer={null}
        onOpenChange={(next) => {
          if (!next)
            (() => {
              if (!mutation.isPending && !editingPolicy) close();
            })();
        }}
        pending={!(!mutation.isPending && !editingPolicy)}
      >
        {createdCount > 0 ? (
          <>
            <Notice
              tone="info"
              title={createdCount > 1 ? `已创建 ${createdCount} 个用户入口` : "用户入口已准备"}
            >{`尚未提交部署。请检查并应用转发路径「${deployment?.name || route?.deploymentId}」。只有匹配的配置被实际确认后，入口才可供订阅交付。`}</Notice>
            <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4 mt-6">
              <ActionButton onClick={close} variant="outline">
                {initialUserId ? "返回线路进度" : "稍后处理"}
              </ActionButton>
              <ActionButton variant="default" asChild>
                <a
                  href={
                    pathHref ||
                    `#routes?deployment=${encodeURIComponent(route.deploymentId)}&line=${encodeURIComponent(route.id)}${!batch && accountId ? `&user=${encodeURIComponent(accountId)}` : ""}`
                  }
                  aria-disabled={undefined}
                  onClick={(event) => {
                    close?.();
                  }}
                >
                  检查并应用「{deployment?.name || route?.deploymentId}」
                </a>
              </ActionButton>
            </div>
          </>
        ) : (
          <AppForm
            form={form}
            initialValues={{ credentialVersion, accountId: initialUserId }}
            disabled={mutation.isPending}
            onFinish={(values) => mutation.mutate(values)}
            onValuesChange={(values) => {
              if (values.accountId) setAccountId(values.accountId);
            }}
          >
            <ErrorNotice
              error={
                (authorizationError ? null : mutation.error) ||
                (users.data ? users.error : null)
              }
            />
            {authorizationError && (
              <Notice
                tone="warning"
                title={authorizationError}
              >{`请在用户授权中检查服务状态、有效期与额度，并确认「${route.name}」的使用权限，再返回创建入口。`}</Notice>
            )}
            {!users.isPending &&
              !users.error &&
              users.data?.users.length === 0 && (
                <Notice tone="info" title="先创建用户">
                  {<a href="#users">前往用户管理</a>}
                </Notice>
              )}
            {route && !supportsPublicUsers(route, deployment) && (
              <EntryPrerequisite deployment={deployment} />
            )}
            {!initialUserId && ((users.data?.users.length ?? 0) > 1 || otherListeners.length > 0) && (
              <ActionButton type="button" variant="outline" disabled={mutation.isPending} onClick={() => {
                setBatch(!batch);
                mutation.reset();
              }}>
                {batch ? "创建单个入口" : "批量创建入口"}
              </ActionButton>
            )}
            <QueryState loading={!!route && users.isPending} paused={users.isPaused} loadingLayout="field" error={users.data ? null : users.error} retry={() => users.refetch()}>
            {batch ? (
              <AppField name="accountIds" label="用户" trigger="onValueChange"
                rules={[{ type: "array", required: true, min: 1, max: 100, message: "请选择 1 至 100 位用户" }]}>
                <MultiChoice bulkActions options={routeUserChoices(users.data?.users || [])} />
              </AppField>
            ) : <AppField
              name="accountId"
              label="用户"
              rules={[{ required: true }]}
              trigger="onValueChange"
            >
              <ChoiceSelect
                disabled={!!initialUserId}
                options={routeUserChoices(users.data?.users || [])}
              />
            </AppField>}
            </QueryState>
            {batch && otherListeners.length > 0 && (
              <AppField name="routeIds" label="其他线路" trigger="onValueChange"
                description={`已包含「${route.name}」。可同时为所选用户创建同一核心上其他监听的入口`}>
                <MultiChoice placeholder="选择其他线路" options={otherListeners.map(candidate => ({
                  value: candidate.id,
                  label: candidate.name,
                  description: publishedRouteAddress(candidate),
                }))} />
              </AppField>
            )}
            {deployment?.ir.programs.some((program) => program.listener.id === route.endpointIds[0] && ["routeweaver/managed-sing-box", "routeweaver/managed-xray"].includes(program.instance.adapterId)) && (
              <Notice tone="info">此入口为每位用户签发独立凭据，变更凭据后需重新应用核心配置。</Notice>
            )}
            <p className="muted text-sm text-muted-foreground">
              先为用户授权这条线路，再创建独立入口。
            </p>
            {!batch && !mutation.isPending && (
              <div className={"flex flex-wrap items-center gap-2"}>
                <ActionButton
                  disabled={!selectedUser}
                  onClick={() => setEditingPolicy(true)}
                  variant="outline"
                >
                  检查此用户授权
                </ActionButton>
              </div>
            )}
            {!batch && <Accordion type="multiple" defaultValue={[]} className="w-full">
              {[
                {
                  key: "credential",
                  label: "\u51ED\u636E\u4E0E\u7248\u672C\u8BBE\u7F6E",
                  children: (
                    <>
                      <AppField
                        name="credentialVersion"
                        label="凭据版本"
                        rules={[{ required: true }]}
                      >
                        <Input />
                      </AppField>
                      {deployment?.ir.programs.find((program) => program.listener.id === route.endpointIds[0])?.listener.connection.protocol === "vless" && <AppField name="uuid" label="已有 VLESS UUID（可选）">
                        <PasswordInput
                          placeholder="留空，由服务器生成"
                          autoComplete="off"
                          revealLabel="已有 VLESS UUID"
                        />
                      </AppField>}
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
            </Accordion>}
            <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4 mt-6">
              <ActionButton
                disabled={mutation.isPending}
                onClick={close}
                variant="outline"
              >
                取消
              </ActionButton>
              <ActionButton
                type="submit"
                disabled={
                  !route ||
                  !supportsPublicUsers(route, deployment) ||
                  users.isPending ||
                  !users.data?.users.length ||
                  !!users.error
                }
                pending={mutation.isPending}
                variant="default"
              >
                {batch ? "创建所选用户入口" : "创建用户入口"}
              </ActionButton>
            </div>
          </AppForm>
        )}
      </TaskDialog>
      {editingPolicy && selectedUser && (
        <UserPolicyEditor
          user={selectedUser}
          services={serviceCatalog.data || []}
          serviceCatalog={{ pending: serviceCatalog.isPending || serviceCatalog.isFetching, paused: serviceCatalog.isPaused, error: serviceCatalog.isError, retry: () => { void serviceCatalog.refetch(); } }}
          routes={authorizationRouteChoices(users.data?.routes || [], publishedRoutes)}
          onClose={() => {
            setEditingPolicy(false);
            mutation.reset();
          }}
        />
      )}
    </>
  );
}
interface LineEntry extends PlatformEntry {
  publishedRouteId?: string;
  revoked?: boolean;
}
function BatchEntryRevocation({ route, relatedRoutes, users, onClose }: {
  route: PublishedRoute;
  relatedRoutes: PublishedRoute[];
  users: { id: string; name: string }[];
  onClose: () => void;
}) {
  const [otherRoutes, setOtherRoutes] = useState<string[]>([]);
  const includedRoutes = new Map([route, ...relatedRoutes.filter(item => otherRoutes.includes(item.id))].map(item => [item.id, item]));
  const [accounts, setAccounts] = useState<string[]>([]);
  const [selected, setSelected] = useState<string[]>([]);
  const [result, setResult] = useState<{ count: number; deploymentIds: string[] }>();
  const confirm = useConfirm();
  const client = useQueryClient();
  const queries = useQueries({
    queries: accounts.map(accountId => ({
      queryKey: ["user-entries", accountId],
      queryFn: () => list<LineEntry & { independentlyMetered?: boolean }>(`/users/${encodeURIComponent(accountId)}/entries`),
      refetchOnWindowFocus: false,
    })),
  });
  const candidates = queries.flatMap((query, index) => {
    const accountId = accounts[index];
    const accountName = users.find(user => user.id === accountId)?.name || accountId;
    return (query.data || [])
      .filter(entry => includedRoutes.has(entry.routeId) && entry.publishedRouteId === entry.routeId && !entry.revoked && !entry.independentlyMetered)
      .map(entry => ({
        accountId,
        entryId: entry.id,
        routeId: entry.routeId,
        credentialVersion: entry.credentialVersion,
        staticPrincipal: entry.staticPrincipal,
        value: JSON.stringify([accountId, entry.id, entry.credentialVersion]),
      label: `${accountName}，${includedRoutes.get(entry.routeId)?.name}，${entry.name}`,
        description: entry.id,
      }));
  });
  const chosen = candidates.filter(entry => selected.includes(entry.value));
  const reading = queries.some(query => query.isPending);
  const failed = queries.filter(query => query.isError);
  const submit = () => confirm({
    title: `撤销 ${chosen.length} 个用户入口？`,
    description: (
      <span className="grid gap-2">
        <span>所选入口将停止订阅交付</span>
        {chosen.some(entry => entry.staticPrincipal) && <span>普通核心上的连接凭据将在应用更新后的配置后失效</span>}
        {chosen.some(entry => !entry.staticPrincipal) && <span>受管核心将在后续授权检查中拒绝已撤销的凭据</span>}
        <span className="max-h-32 overflow-y-auto wrap-anywhere">
          {chosen.map(entry => <span key={entry.value} className="block">{entry.label}（{entry.entryId}）</span>)}
        </span>
      </span>
    ),
    confirmLabel: "撤销入口",
    destructive: true,
    onConfirm: async () => {
      const response = await post<{ count: number; deploymentIds: string[] }>(
        `/published-routes/${encodeURIComponent(route.id)}/principals/revoke-batch`,
        { entries: chosen.map(({ accountId, entryId, credentialVersion, routeId }) => ({ accountId, entryId, credentialVersion, ...(routeId !== route.id ? { routeId } : {}) })) },
      );
      setResult(response);
      void client.invalidateQueries({ queryKey: ["user-entries"] });
      void client.invalidateQueries({ queryKey: ["infrastructure"] });
      void invalidateOutputInputs(client);
    },
  });
  return (
    <TaskDialog open title={`批量撤销「${route.name}」的用户入口`}
      onOpenChange={open => { if (!open) onClose(); }}
      footer={<>
        <ActionButton variant="outline" onClick={onClose}>{result ? "关闭" : "取消"}</ActionButton>
        {!result && <ActionButton variant="destructive" disabled={reading || !!failed.length || chosen.length < 2 || chosen.length > 100}
          onClick={submit}>撤销所选入口</ActionButton>}
      </>}>
      {result ? (
        <div className="space-y-3">
          <Notice tone="info" title={`已停止 ${result.count} 个入口的订阅交付`} />
          {result.deploymentIds.map(id => (
            <ActionButton key={id} asChild variant="outline">
              <a href={`#routes?deployment=${encodeURIComponent(id)}&line=${encodeURIComponent(route.id)}`} onClick={onClose}>
                检查并应用路径配置
              </a>
            </ActionButton>
          ))}
        </div>
      ) : (
        <div className="grid gap-4">
          <MultiChoice aria-label="查找入口的用户" placeholder="选择用户" value={accounts}
            options={routeUserChoices(users)} onValueChange={setAccounts} />
          {relatedRoutes.length > 0 && (
            <MultiChoice aria-label="同时查找其他线路" placeholder="选择同核心的其他线路" value={otherRoutes}
              options={relatedRoutes.map(item => ({ value: item.id, label: item.name }))} onValueChange={setOtherRoutes} />
          )}
          {accounts.length > 0 && (
            <QueryState loading={reading} paused={queries.some(query => query.isPaused)} loadingLayout="field" error={failed[0]?.error}
              retry={() => Promise.all(failed.map(query => query.refetch()))}>
              {candidates.length > 0 ? (
                <MultiChoice aria-label="待撤销入口" placeholder="选择 2 至 100 个入口" bulkActions
                  value={chosen.map(entry => entry.value)} options={candidates} onValueChange={setSelected} />
              ) : <p className="text-sm text-muted-foreground">所选用户在此线路上没有可撤销的入口</p>}
            </QueryState>
          )}
        </div>
      )}
    </TaskDialog>
  );
}

function PublicRouteDetail({
  route,
  publishedRoutes,
  sharedLines,
  inventory,
  inventoryReady,
  inventoryNotice,
  initialUserId,
  exitChangeOpen,
  exitFocusRevision,
  pendingExitRouteName,
  onRetarget,
  onUserSelected,
  onEdit,
  onClose,
}: {
  route: PublishedRoute;
  publishedRoutes: PublishedRoute[];
  sharedLines: string[];
  inventory?: Infrastructure;
  inventoryReady: boolean;
  inventoryNotice: ReactNode;
  initialUserId?: string;
  exitChangeOpen: boolean;
  exitFocusRevision: number;
  pendingExitRouteName?: string;
  onRetarget: (
    route: PublishedRoute,
    deployment: ServerDeployment,
    inventory: Infrastructure,
  ) => void;
  onUserSelected: (id: string | undefined) => void;
  onEdit: (route: PublishedRoute) => void;
  onClose: () => void;
}) {
  const replaceView = useWorkspaceViewEntry();
  const [pathSelectionOpen, setPathSelectionOpen] = useState(false);
  const pathSelectionTrigger = useRef<HTMLButtonElement>(null);
  const pathSelectionReturn = useRef(false);
  const detailEditTrigger = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    if (!pathSelectionOpen && pathSelectionReturn.current) {
      pathSelectionReturn.current = false;
      (pathSelectionTrigger.current || detailEditTrigger.current)?.focus({ preventScroll: true });
    }
  }, [pathSelectionOpen]);
  const [userId, setUserId] = useState(initialUserId);
  useEffect(() => {
    setUserId(initialUserId);
  }, [initialUserId]);
  const [action, setAction] = useState<
    "policy" | "principal" | "entries" | "batch-revoke" | null
  >(null);
  const detail = useQuery({
    queryKey: ["published-route-resolve", route.id],
    queryFn: () =>
      request<PublishedRoute>(`/published-routes/${route.id}/resolve`),
    staleTime: 0,
  });
  const state = useQuery({
    queryKey: ["principal-users"],
    queryFn: loadState,
    staleTime: 0,
  });
  const serviceCatalog = useQuery({
    queryKey: ["services"],
    queryFn: () => list<Service>("/services"),
    enabled: !!userId,
    refetchOnMount: "always",
    staleTime: 0,
  });
  const policy = useQuery({
    queryKey: ["effective-policy", userId],
    queryFn: () =>
      request<EffectivePolicy>(`/users/${userId}/effective-policy`),
    enabled: !!userId,
    staleTime: 0,
  });
  const entries = useQuery({
    queryKey: ["user-entries", userId],
    queryFn: () => list<LineEntry>(`/users/${userId}/entries`),
    enabled: !!userId,
    staleTime: 0,
  });
  const retargetTrigger = useRef<HTMLButtonElement>(null);
  useLayoutEffect(() => {
    if (exitFocusRevision)
      retargetTrigger.current?.focus({ preventScroll: true });
  }, [exitFocusRevision]);
  const current = detail.data || route;
  const mixedEditingBlocked = hasConnectorHops(current) || hasConnectorHops(route);
  const mixedExitBlocked = mixedEditingBlocked && !fixedMixedExitHops(current);
  const mixedReasonId = `mixed-route-detail-${route.id}`;
  const deployment = inventory?.deployments.find(
    (item) => item.id === current.deploymentId,
  );
  const coreByListener = new Map(deployment?.ir.programs.map(program => [program.listener.id, program.instance.id]));
  const routeCore = coreByListener.get(route.endpointIds[0]);
  const relatedEntryRoutes = routeCore ? publishedRoutes.filter(candidate => candidate.id !== route.id &&
    candidate.deploymentId === route.deploymentId && coreByListener.get(candidate.endpointIds[0]) === routeCore) : [];
  const user = state.data?.users.find((item) => item.id === userId);
  // /state intentionally contains users and legacy inventory, not service plans.
  const services = serviceCatalog.data || [];
  const routeSource = policy.data?.provenance.routes;
  const sourceServiceId = routeSource?.startsWith("service:")
    ? routeSource.slice(8).replace(/\+direct$/, "")
    : undefined;
  const sourceService = services.find((service) => service.id === sourceServiceId);
  const sourceChecking = serviceCatalog.isPending || serviceCatalog.isFetching;
  const sourceUnresolved = serviceCatalog.isPaused || sourceChecking || serviceCatalog.isError || !sourceService;
  const routes = authorizationRouteChoices(state.data?.routes || [], publishedRoutes);
  const grants = entries.data?.filter(
    (entry) => entry.publishedRouteId === route.id,
  );
  const hasActiveEntry = grants?.some((entry) => !entry.revoked);
  const authorized =
    !policy.error &&
    policy.data?.status === "active" &&
    policy.data.routeIds.includes(route.id);
  const needsPrincipalsFirst = (
    detail.data?.diagnostics ||
    current.diagnostics ||
    []
  ).some((diagnostic) => diagnostic.startsWith("MANAGED_PRINCIPALS_REQUIRED:"));
  const pathConfirmedEffective =
    !needsPrincipalsFirst &&
    !!detail.data &&
    !detail.data.pendingChanges &&
    !!detail.data.effective &&
    !detail.error;
  const primaryStep: "policy" | "principal" | "apply-path" | null =
    userId && !policy.isPending && !policy.error && !authorized
      ? "policy"
      : userId &&
          authorized &&
          !entries.isPending &&
          !entries.isError &&
          !hasActiveEntry &&
          inventoryReady &&
          supportsPublicUsers(current, deployment)
        ? "principal"
        : !needsPrincipalsFirst &&
            detail.data?.pendingChanges &&
            !detail.isFetching &&
            !detail.error &&
            deployment &&
            !action &&
            !exitChangeOpen
          ? "apply-path"
          : null;
  const checklistSteps = [
    {
      key: "identity",
      stepLabel: "1",
      title: "线路身份已保存",
      state: "done" as const,
      badge: "已完成",
      detail: `${publishedRouteAddress(detail.data || current)} / 路径 ${deployment?.name || current.deploymentId}`,
    },
    {
      key: "users",
      stepLabel: "2",
      title: "用户授权与独立入口",
      state:
        userId && !policy.isPending && !policy.error && !entries.isPending && !entries.error && authorized && hasActiveEntry
          ? ("done" as const)
          : userId && (policy.error || entries.error)
            ? ("warning" as const)
            : ("pending" as const),
      badge: !userId
        ? "待选择用户"
        : policy.isPending || entries.isPending
          ? "核对中"
          : policy.error || entries.error
            ? "状态未知"
            : !authorized
              ? "待开通授权"
              : !hasActiveEntry
                ? "待准备入口"
                : "已就绪",
      detail: !userId
        ? "在下方选择用户查看授权与入口，或先配置服务方案。"
        : policy.isPending || entries.isPending
          ? "正在核对所选用户的授权与独立入口…"
          : policy.error || entries.error
            ? "暂时无法核对授权或入口状态，请重新核对。"
            : !authorized
              ? `先为「${user?.name || "所选用户"}」启用此线路的使用授权。`
              : !hasActiveEntry
                ? `「${user?.name || "所选用户"}」已获授权，下一步准备独立入口。`
                : `「${user?.name || "所选用户"}」已获授权并具备独立入口。`,
    },
    {
      key: "apply",
      stepLabel: "3",
      title: "检查并应用转发路径",
      state: pathConfirmedEffective
        ? ("done" as const)
        : detail.error
          ? ("warning" as const)
          : ("pending" as const),
      badge: needsPrincipalsFirst
        ? "需先分配入口"
        : detail.isPending
          ? "核对中"
          : detail.error
            ? "运行未知"
            : pathConfirmedEffective
              ? "运行配置已确认"
              : "待检查应用",
      detail: needsPrincipalsFirst
        ? "当前核心需至少分配 1 个用户入口后，才能继续检查并应用。"
        : detail.isPending
          ? "正在核对转发路径与节点确认状态…"
          : detail.error
            ? "未能取得运行确认状态，请刷新后重试。"
            : pathConfirmedEffective
              ? "转发路径已与节点核心确认配置一致。"
              : "保存线路与入口后，需在转发路径页确认应用才会对客户端生效。",
    },
  ];
  const pathHref = `#routes?deployment=${encodeURIComponent(current.deploymentId)}&line=${encodeURIComponent(route.id)}${userId ? `&user=${encodeURIComponent(userId)}` : ""}`;
  const refresh = () => {
    detail.refetch();
    if (userId) {
      policy.refetch();
      entries.refetch();
      serviceCatalog.refetch();
    }
  };
  const returnToLine = () => {
    setAction(null);
    refresh();
  };
  const chooseUser = (id: string) => {
    setUserId(id);
    onUserSelected(id);
    replaceView(
      `#published-routes?line=${encodeURIComponent(route.id)}&user=${encodeURIComponent(id)}`,
    );
  };
  return (
    <>
      {pathSelectionOpen && <RoutePathSelectionEditor route={current} returnFocus={pathSelectionTrigger.current} onClose={() => { pathSelectionReturn.current = true; setPathSelectionOpen(false); }} onSaved={() => { detail.refetch(); }} />}
      <TaskSheet
        bodyProps={{ className: "space-y-5" }}
        title={current.name}
        description="线路已保存"
        open
        onOpenChange={(next) => {
          if (!next)
            (() => {
              if (!action && !exitChangeOpen && !pathSelectionOpen) onClose();
            })();
        }}
        size="lg"
        pending={!(!action && !exitChangeOpen && !pathSelectionOpen)}
        footer={
          <ActionButton
            ref={detailEditTrigger}
            disabled={!inventoryReady || !!action || exitChangeOpen || pathSelectionOpen || (mixedEditingBlocked && !canEditMixedMetadata(current))}
            aria-describedby={mixedExitBlocked ? mixedReasonId : undefined}
            onClick={() => { if (inventoryReady && (!mixedEditingBlocked || canEditMixedMetadata(current))) onEdit(current); }}
            variant="outline"
          >
            编辑线路
          </ActionButton>
        }
      >
        {inventoryNotice}
        <Section title="线路开通进度" variant="plain">
          <ol
            aria-label="线路三步开通清单"
            className="grid gap-2.5 rounded-lg border bg-card p-4 text-sm"
          >
            {checklistSteps.map((step) => (
              <li
                key={step.key}
                className="flex items-start gap-3 border-b pb-2.5 last:border-b-0 last:pb-0"
              >
                <span aria-hidden="true" className="mt-0.5 shrink-0">
                  {step.state === "done" ? (
                    <CheckCircle2 className="size-4 text-primary" />
                  ) : step.state === "warning" ? (
                    <AlertCircle className="size-4 text-destructive" />
                  ) : (
                    <Clock className="size-4 text-muted-foreground" />
                  )}
                </span>
                <div className="min-w-0 flex-1 space-y-0.5">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="font-medium text-foreground">
                      {step.stepLabel}. {step.title}
                    </span>
                    <Badge
                      variant={step.state === "done" ? "secondary" : "outline"}
                    >
                      {step.badge}
                    </Badge>
                  </div>
                  <p className="text-xs leading-relaxed text-muted-foreground wrap-anywhere">
                    {step.detail}
                  </p>
                </div>
              </li>
            ))}
          </ol>
          <p className="muted text-sm text-muted-foreground">
            {deployment?.name || current.deploymentId}
          </p>
          {sharedLines.length > 0 && (
            <p className="muted text-sm text-muted-foreground">
              共用此路径的其他线路：{sharedLines.join("、")}
              。应用前请核对路径检查中的影响范围。
            </p>
          )}
          {!detail.data && (
            <RoutePublicAddress route={{ ...current, effective: undefined }} />
          )}
          <QueryState
            loading={detail.isPending} paused={detail.isPaused} loadingLayout="summary"
            error={detail.error}
            retry={() => detail.refetch()}
          >
            {detail.data && (
              <>
                <RoutePathComparison route={detail.data} />
                <RoutePublicAddress route={detail.data} />
                {detail.data.diagnostics?.map((diagnostic, index) => (
                  <Notice key={index} tone="warning" title={diagnostic} />
                ))}
              </>
            )}
          </QueryState>
          {detail.error && <p>运行配置：未知，无法取得最新确认结果。</p>}
          {mixedExitBlocked && <p id={mixedReasonId} className="text-sm text-muted-foreground">{canEditMixedMetadata(current) ? "此混合路径暂不支持更换出口。" : mixedPathEditingReason}</p>}
          <div className={"flex flex-wrap items-center gap-2"}>
            <ActionButton
              className="min-h-11 sm:min-h-9"
              variant={primaryStep === "apply-path" ? "default" : "outline"}
              asChild
            >
              <a href={pathHref}>检查并应用转发路径</a>
            </ActionButton>
            {canEditMixedMetadata(current) && <ActionButton
              ref={pathSelectionTrigger}
              variant="outline"
              disabled={!inventoryReady || !deployment || !!action || exitChangeOpen || pathSelectionOpen}
              onClick={() => { if (inventoryReady && deployment && !action && !exitChangeOpen) setPathSelectionOpen(true); }}
            >更新完整路径</ActionButton>}
            <ActionButton
              ref={retargetTrigger}
              className="min-h-11 sm:min-h-9"
              disabled={!inventoryReady || !inventory || !deployment || !!action || exitChangeOpen || pathSelectionOpen || mixedExitBlocked}
              aria-describedby={mixedExitBlocked ? mixedReasonId : undefined}
              onClick={() => {
                if (inventoryReady && inventory && deployment && !mixedExitBlocked)
                  onRetarget(current, deployment, inventory);
              }}
              variant="outline"
            >
              {pendingExitRouteName
                ? `继续「${pendingExitRouteName}」出口变更`
                : "更换出口"}
            </ActionButton>
            <ActionButton
              className="min-h-11 sm:min-h-9"
              pending={
                detail.isFetching ||
                (!!userId && (policy.isFetching || entries.isFetching))
              }
              onClick={refresh}
              variant="ghost"
            >
              重新核对进度
            </ActionButton>
          </div>
        </Section>
        <Section title="为用户继续开通" variant="plain" className="border-t pt-5">
          <div className="flex flex-wrap items-center gap-2">
            {!!state.data?.users.length && !state.error && (
              <ActionButton variant="outline" onClick={() => setAction("batch-revoke")}>批量撤销入口</ActionButton>
            )}
            <ActionButton variant="outline" asChild>
              <a href="#services">管理服务方案</a>
            </ActionButton>
          </div>
          <QueryState
            loading={state.isPending} paused={state.isPaused} loadingLayout="form"
            error={state.error}
            retry={() => state.refetch()}
          >
            <label className="standalone-label grid gap-2 text-sm font-medium">
              选择用户
              <ChoiceSelect
                aria-label="线路使用用户"
                value={userId}
                onValueChange={(value) => {
                  if (value !== undefined) chooseUser(value);
                }}
                options={routeUserChoices(state.data?.users || [])}
              />
            </label>
            {!state.isLoading && !state.error && !state.data?.users.length && (
              <a href="#users">先创建用户</a>
            )}
          </QueryState>
          {!userId && (
            <p className="muted text-sm text-muted-foreground">
              选择用户后查看这条线路的授权与独立入口；授权和凭据分配需单独操作。
            </p>
          )}
          {userId && (
            <>
              <Section title="用户授权">
                <QueryState
                  loading={!!userId && policy.isPending} paused={policy.isPaused} loadingLayout="summary"
                  error={policy.error}
                  retry={() => policy.refetch()}
                >
                  {policy.data && !policy.error && (
                    <>
                      <Metadata>
                        <span>{policy.data.routeIds.includes(route.id)
                          ? "已获准使用此线路"
                          : "尚未获准使用此线路"}</span>
                        <Badge variant="secondary">{policyStatusLabel(policy.data.status)}</Badge>
                      </Metadata>
                      <div className="grid min-w-0 gap-2 text-sm wrap-anywhere">
                        <p className="text-muted-foreground">
                          {sourceServiceId && sourceUnresolved
                            ? serviceCatalog.isPaused
                              ? "授权来源：等待网络连接后核对服务方案"
                              : sourceChecking
                                ? "授权来源：正在核对服务方案…"
                                : serviceCatalog.isError
                                  ? "授权来源：服务方案暂无法读取"
                                  : "授权来源：服务方案已不在当前清单中"
                            : `授权来源：${policySource(routeSource, services)}`}
                        </p>
                        {sourceServiceId && sourceUnresolved && routeSource?.endsWith("+direct") && <p>另有直接授权</p>}
                        {sourceServiceId && (
                          <details>
                            <summary>授权来源标识</summary>
                            <p className="mt-2">服务方案 ID：{sourceServiceId}</p>
                          </details>
                        )}
                        {sourceServiceId && !sourceChecking && (serviceCatalog.isError || serviceCatalog.isPaused || !sourceService) && (
                          <ActionButton className="justify-self-start" variant="outline" onClick={() => serviceCatalog.refetch()}>
                            重新核对授权来源
                          </ActionButton>
                        )}
                      </div>
                    </>
                  )}
                </QueryState>
                {policy.error && <p>用户授权：未知，请重新核对。</p>}
                <ActionButton
                  disabled={!user || !!state.error}
                  onClick={() => setAction("policy")}
                  variant={primaryStep === "policy" ? "default" : "outline"}
                >
                  检查或调整用户授权
                </ActionButton>
              </Section>
              <Section title="独立入口与运行确认">
                <QueryState
                  loading={!!userId && entries.isPending} paused={entries.isPaused} loadingLayout="table"
                  error={entries.error}
                  retry={() => entries.refetch()}
                >
                  {entries.data &&
                    !entries.error &&
                    (grants?.length ? (
                      grants.map((entry) => (
                        <p key={entry.id}>
                          {entry.name}：
                          <Badge variant="secondary">
                            {entry.revoked
                              ? "已停止交付"
                              : entry.status === "effective"
                                ? "入口凭据已确认生效"
                                : entry.status === "pending-deployment"
                                  ? "入口已准备，尚未确认应用"
                                  : "入口状态未知"}
                          </Badge>
                        </p>
                      ))
                    ) : (
                      <p>尚未准备此用户的独立入口</p>
                    ))}
                </QueryState>
                {entries.error && <p>独立入口：未知，请重新核对。</p>}
                <div className={"flex flex-wrap items-center gap-2"}>
                  {grants?.length ? (
                    <ActionButton
                      disabled={!user || !!state.error}
                      onClick={() => setAction("entries")}
                      variant="outline"
                    >
                      管理此用户入口
                    </ActionButton>
                  ) : (
                    <ActionButton
                      disabled={
                        !inventoryReady ||
                        !authorized ||
                        !user ||
                        !entries.data ||
                        !!entries.error ||
                        !!state.error
                      }
                      onClick={() => { if (inventoryReady) setAction("principal"); }}
                      variant={primaryStep === "principal" ? "default" : "outline"}
                    >
                      准备独立入口
                    </ActionButton>
                  )}
                  {hasActiveEntry && (
                    <ActionButton
                      variant="outline"
                      asChild
                    >
                      <a href={pathHref}>继续检查并应用路径</a>
                    </ActionButton>
                  )}
                </div>
                {inventoryReady && user && !supportsPublicUsers(current, deployment) && (
                  <EntryPrerequisite deployment={deployment} />
                )}
              </Section>
              <p className="muted text-sm text-muted-foreground">
                获取订阅时，会按当时的授权、额度与入口状态重新检查是否可交付。
              </p>
            </>
          )}
        </Section>
      </TaskSheet>
      {action === "policy" && user && (
        <UserPolicyEditor
          user={user}
          services={services}
          serviceCatalog={{ pending: serviceCatalog.isPending || serviceCatalog.isFetching, paused: serviceCatalog.isPaused, error: serviceCatalog.isError, retry: () => { void serviceCatalog.refetch(); } }}
          routes={routes}
          onClose={returnToLine}
        />
      )}
      {action === "principal" && user && (
        <PrincipalEditor
          route={current}
          publishedRoutes={publishedRoutes}
          deployment={deployment}
          initialUserId={user.id}
          pathHref={pathHref}
          onClose={returnToLine}
        />
      )}
      {action === "batch-revoke" && (
        <BatchEntryRevocation route={current} relatedRoutes={relatedEntryRoutes} users={state.data?.users || []} onClose={returnToLine} />
      )}
      <UserEntries
        user={action === "entries" ? user || null : null}
        services={services}
        routes={state.data?.routes || []}
        publishedRoutes={publishedRoutes}
        allocationHref={`#published-routes?line=${encodeURIComponent(route.id)}${user ? `&user=${encodeURIComponent(user.id)}` : ""}`}
        onClose={returnToLine}
      />
    </>
  );
}



