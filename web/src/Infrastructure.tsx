import { HostAgentPanel, useHostAgentState, type HostAgentState } from "./HostAgent";
import { CoreMaterializedOutboundsSection } from "./CoreOutboundsSection";
import {
  AgentDeploymentGuide,
  ServerOnboardingWizard,
} from "./ServerOnboardingWizard";
import { NetworkMonitor } from "./NetworkMonitor";
import { useSaveNotice } from "./useSaveNotice";
import { ResourceToolbar, SearchField } from "@/ui-patterns/resource-toolbar";
import { ItemCount } from "@/ui-patterns/item-count";
import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import { InventoryEditor, type InventoryEditTask } from "./InventoryEditor";
import { loadInfrastructure, coreName } from "./infrastructure-data";
export { loadInfrastructure, coreName } from "./infrastructure-data";
import { Card } from "@/components/ui/card";
import { cn } from "@/lib/utils";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { Tabs, TabsContent, TabsTrigger } from "@/components/ui/tabs";
import { ActionButton } from "@/ui-patterns/actions";
import { useConfirm } from "@/ui-patterns/confirmations";
import { toast } from "sonner";
import { AppField, AppForm, useForm } from "@/ui-patterns/form";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  ArrowLeft,
  ArrowRight,
  Cpu,
  Server as CloudServerOutlined,
  Trash2 as DeleteOutlined,
  Pencil as EditOutlined,
  KeyRound as KeyOutlined,
  Plus as PlusOutlined,
  RotateCw as ReloadOutlined,
  Route,
} from "lucide-react";
import { useContext, useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type RefObject } from "react";
import { PolicyDateInput } from "./PolicyDateInput";
import { deleteRecord, post, request } from "./api";
import {
  CodePreview,
  EmptyState,
  ErrorNotice,
  PageHeader,
  QueryState,
  Section,
} from "./components";
import { DataTable, TableRowActions } from "./DataTable";
import { DiagnosticsPanel } from "./Diagnostics";
import { CoreDiagnosticsPanel } from "./CoreDiagnosticsPanel";
import { RawCoreLogsPanel } from "./RawCoreLogsPanel";
import { phaseLabel } from "./infrastructure-model";
import { dateLabel, newID } from "./model";
import { hasUnsavedChanges, useUnsavedChanges } from "./navigation";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { WorkspaceHistoryContext } from "./SubscriptionContext";
import { readServerWorkspace, serverWorkspaceHash, type ServerWorkspaceSection } from "./server-workspace";
import { useWorkspaceViewEntry } from "./useWorkspaceViewEntry";
import { NodeObservation } from "./NodeObservation";
import { ServerResourceOverview, CoreStatusSummary, ServerSetupTip } from "./ServerOverview";
import type {
  AgentState,
  CoreInstance,
  EndpointBoundRoute,
  HostRecord,
  Infrastructure,
  ManagedEndpoint,
} from "./types";


const serverCardAgentLabels: Record<HostAgentState["phase"], { label: string; dotClass: string }> = {
  online: { label: "Agent 在线", dotClass: "bg-success" },
  offline: { label: "Agent 连接已中断", dotClass: "bg-warning" },
  "awaiting-agent": { label: "等待 Agent 连接", dotClass: "bg-warning" },
  unregistered: { label: "Agent 未接入", dotClass: "bg-muted-foreground/50" },
  expired: { label: "Agent 凭据已到期", dotClass: "bg-destructive" },
  revoked: { label: "Agent 已撤销", dotClass: "bg-destructive" },
};

function ServerCardFooterStatus({
  hostId,
  nextStep,
}: {
  hostId: string;
  nextStep: string | null;
}) {
  const agent = useHostAgentState(hostId, { enabled: nextStep === null });
  if (nextStep !== null) {
    return <p className="text-xs text-muted-foreground">下一步：{nextStep}</p>;
  }
  if (agent.isPending) {
    return (
      <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
        <span aria-hidden="true" className="size-1.5 rounded-full bg-muted-foreground/40" />
        正在读取在线状态
      </span>
    );
  }
  if (agent.isError || !agent.data) {
    return (
      <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
        <span aria-hidden="true" className="size-1.5 rounded-full bg-warning" />
        在线状态暂不可读
      </span>
    );
  }
  const meta = serverCardAgentLabels[agent.data.phase];
  return (
    <span
      className={cn(
        "inline-flex items-center gap-1.5 text-xs",
        agent.data.phase === "online" ? "font-medium text-foreground" : "text-muted-foreground",
      )}
    >
      <span aria-hidden="true" className={cn("size-2 rounded-full", meta.dotClass)} />
      {meta.label}
    </span>
  );
}

function endpointBoundRouteList(ep: ManagedEndpoint): EndpointBoundRoute[] {
  if (ep.boundRoutes && ep.boundRoutes.length > 0) {
    return ep.boundRoutes;
  }
  return ep.boundRoute ? [ep.boundRoute] : [];
}

function collectBoundRoutes(endpoints: ManagedEndpoint[]): EndpointBoundRoute[] {
  const seen = new Map<string, EndpointBoundRoute>();
  for (const ep of endpoints) {
    for (const bound of endpointBoundRouteList(ep)) {
      const prev = seen.get(bound.id);
      if (!prev || (!prev.enabled && bound.enabled)) {
        seen.set(bound.id, bound);
      }
    }
  }
  return Array.from(seen.values());
}
function workspaceOwnership(
  inventory: Infrastructure,
  hostId: string,
  instanceId: string | undefined,
  createdHosts: HostRecord[],
  createdCores: CoreInstance[],
) {
  const currentHost = inventory.hosts.find((value) => value.id === hostId) || createdHosts.find((value) => value.id === hostId);
  const currentCore = instanceId ? inventory.instances.find((value) => value.id === instanceId) || createdCores.find((value) => value.id === instanceId) : null;
  const message = !currentHost ? "此服务器已从清单移除。请返回服务器清单重新选择。"
    : instanceId && !currentCore ? "此核心已从清单移除。请返回核心列表重新选择。"
    : currentCore && currentCore.hostId !== hostId ? "此核心已转移到其他服务器。请打开核心所在服务器后继续配置。" : null;
  return { currentHost, message };
}
function inventoryTaskScope(task: Pick<InventoryEditTask, "kind" | "value" | "hostId" | "instanceId"> | null) {
  if (!task?.hostId) return null;
  return {
    hostId: task.hostId,
    instanceId: task.kind === "core-instances" ? task.value?.id : task.instanceId,
  };
}
type CoreReturnOrigin =
  | { kind: "inventory"; tab: InventoryEditTask["kind"] }
  | { kind: "host"; hostId: string; section: ServerWorkspaceSection }
  | { kind: "external"; hash: string; label: string };

function externalReturnLabel(hash: string): string {
  const path = hash.split("?")[0];
  if (path === "#routes") return "返回转发路径";
  if (path === "#published-routes") return "返回线路";
  if (path === "#fleet") return "返回执行任务";
  return "返回服务器清单";
}

const requestedServerSetup = (hash: string) => {
  return hash.split("?")[0] === "#servers" ? hash : null;
};
export function ServersPage() {
  const client = useQueryClient();
  const workspace = useContext(WorkspaceHistoryContext);
  const [requestedSetup, setRequestedSetup] = useState(() => requestedServerSetup(location.hash));
  const editSequence = useRef(0);
  const knownViews = useRef(new Map<string, { host: HostRecord | null; instance: CoreInstance | null; section: ServerWorkspaceSection; coreReturnOrigin: CoreReturnOrigin | null }>());
  const pendingView = useRef<{ hash: string; complete: () => void } | null>(null);
  const accepted = (hash: string) => {
    ++editSequence.current;
    if (workspace) {
      setEntity(null);
      setEnrollmentOpen(false);
      setAddServerWizardOpen(false);
      setInlineOnboardingActive(false);
    }
    const pending = pendingView.current;
    pendingView.current = null;
    if (pending?.hash === hash) {
      pending.complete();
      setRequestedSetup(null);
    } else {
      const known = knownViews.current.get(hash);
      if (
        known &&
        (workspace || (!entity && !enrollmentOpen && !addServerWizardOpen && !inlineOnboardingActive))
      ) {
        show(known.host, known.instance, known.section, known.coreReturnOrigin);
      } else {
        setRequestedSetup(requestedServerSetup(hash));
      }
    }
  };
  const replaceView = useWorkspaceViewEntry(accepted);
  useEffect(() => {
    // The authenticated controller filters native events before publishing its
    // accepted event. Standalone embeds have only the native event path.
    if (workspace) return;
    const changed = () => accepted(location.hash);
    window.addEventListener("hashchange", changed);
    return () => window.removeEventListener("hashchange", changed);
  });
  const navigate = (hash: string, complete: () => void) => {
    if (location.hash === hash) return;
    pendingView.current = { hash, complete };
    if (workspace?.current) workspace.current.navigate(hash);
    else {
      // No authenticated controller exists in standalone embeds. Never bypass
      // an active task's guard there either.
      if (hasUnsavedChanges()) { pendingView.current = null; return; }
      history.pushState(null, "", hash);
      accepted(hash);
    }
  };
  const query = useQuery({ queryKey: ["infrastructure"], queryFn: loadInfrastructure });
  const [tab, setTab] = useState<InventoryEditTask["kind"]>("hosts");
  const [searches, setSearches] = useState({ hosts: "", "core-instances": "", "managed-endpoints": "" });
  const [pages, setPages] = useState({ "core-instances": 1, "managed-endpoints": 1 });
  const inventorySearch = useRef<HTMLInputElement>(null);
  const sectionTabs = useRef(new Map<string, HTMLButtonElement>());
  const shortcutDestination = useRef<ServerWorkspaceSection | null>(null);
  const [entity, setEntity] = useState<InventoryEditTask | null>(null);
  const lastEditorPresentation = useRef<"dialog" | "page">("dialog");
  if (entity) {
    lastEditorPresentation.current = entity.kind === "hosts" ? "dialog" : "page";
  }
  const [host, setHost] = useState<HostRecord | null>(null);
  const [instance, setInstance] = useState<CoreInstance | null>(null);
  const [coreReturnOrigin, setCoreReturnOrigin] = useState<CoreReturnOrigin | null>(null);
  const [coreTab, setCoreTab] = useState<"overview" | "settings" | "diagnostics" | "logs">("overview");
  const { confirm: confirmCoreTabDiscard } = useDiscardConfirmation(`core-tab:${instance?.id || "none"}`);
  const requestCoreTabChange = (nextTab: "overview" | "settings" | "diagnostics" | "logs") => {
    if (nextTab === coreTab) return;
    if (hasUnsavedChanges()) {
      confirmCoreTabDiscard(
        {
          title: "放弃当前未保存修改？",
          description: "切换标签页会丢失当前尚未保存的配置修改。",
          confirmLabel: "放弃修改",
          cancelLabel: "继续编辑",
        },
        () => setCoreTab(nextTab),
      );
      return;
    }
    setCoreTab(nextTab);
  };
  const [section, setSection] = useState<ServerWorkspaceSection>("overview");
  const [enrollmentOpen, setEnrollmentOpen] = useState(false);
  const [addServerWizardOpen, setAddServerWizardOpen] = useState(false);
  const [inlineOnboardingActive, setInlineOnboardingActive] = useState(false);
  const saveNotice = useSaveNotice(
    entity || (addServerWizardOpen ? "add-server-wizard" : null),
  );
  const [relayEndpoint, setRelayEndpoint] = useState<{
    id: string;
    name: string;
  } | null>(null);
  const [createdCores, setCreatedCores] = useState<CoreInstance[]>([]);
  const [createdHosts, setCreatedHosts] = useState<HostRecord[]>([]);
  // Retain display identity only. Revealed values and revision tokens belong to
  // the editor task, never to the inventory query cache or URL.
  const [savedListeners, setSavedListeners] = useState<ManagedEndpoint[]>([]);
  const [editError, setEditError] = useState<Error | null>(null);
  const confirmDelete = useConfirm();
  const removeInventory = useMutation({
    mutationFn: ({ kind, id }: { kind: "hosts" | "core-instances" | "managed-endpoints"; id: string; label: string }) =>
      deleteRecord(kind, id),
    onSuccess: (_res, { kind, label }) => {
      setEditError(null);
      void client.invalidateQueries({ queryKey: ["infrastructure"] });
      void client.invalidateQueries({ queryKey: ["forwarding-paths"] });
      void client.invalidateQueries({ queryKey: ["instance-deployments"] });
      const kindLabel = kind === "hosts" ? "服务器" : kind === "core-instances" ? "核心实例" : "监听端点";
      toast.success(`已删除${kindLabel}「${label}」`);
    },
    onError: (err) => setEditError(err instanceof Error ? err : new Error("删除失败")),
  });
  const [ownershipIssue, setOwnershipIssue] = useState<{ hostId: string; instanceId: string | null; message: string } | null>(null);
  const scopeIssue = ownershipIssue?.hostId === host?.id && ownershipIssue?.instanceId === (instance?.id || null) ? ownershipIssue.message : null;
  const [editorOwnershipIssue, setEditorOwnershipIssue] = useState<{ task: InventoryEditTask; message: string } | null>(null);
  const editorScopeIssue = editorOwnershipIssue && editorOwnershipIssue.task === entity ? editorOwnershipIssue.message : null;
  const readScopeIssue = (target?: ReturnType<typeof inventoryTaskScope>) => {
    // An inventory response can reach the cache before React receives its
    // scheduled notification. Check that authoritative owner at action time.
    const latest = client.getQueryState<Infrastructure>(["infrastructure"]);
    if (!latest?.data || latest.status !== "success" || latest.fetchStatus !== "idle") return scopeIssue;
    const pageIssue = host ? workspaceOwnership(latest.data, host.id, instance?.id, createdHosts, createdCores).message : null;
    const taskIssue = target ? workspaceOwnership(latest.data, target.hostId, target.instanceId, createdHosts, createdCores).message : null;
    return pageIssue || taskIssue || scopeIssue;
  };
  const readHostScopeIssue = () => {
    if (!host) return "请先选择服务器";
    const latest = client.getQueryState<Infrastructure>(["infrastructure"]);
    if (!latest?.data || latest.status!=="success") return "请先刷新服务器清单";
    return workspaceOwnership(latest.data,host.id,undefined,createdHosts,[]).message;
  };
  const pageCreateAction = useRef<HTMLButtonElement>(null);
  const pageOpener = useRef<{ hostId?: string; instanceId?: string } | null>(null);
  const hostResumeAction = useRef<string | null>(null);
  const hostActions = useRef(new Map<string, HTMLButtonElement>());
  const listActions = useRef(new Map<string, HTMLButtonElement>());
  const workspaceHeading = useRef<HTMLHeadingElement>(null);
  const coreHeading = useRef<HTMLHeadingElement>(null);
  const focusAfterSave = useRef(false);
  const data = useMemo(() => query.data && {
    ...query.data,
    hosts: [...query.data.hosts, ...createdHosts.filter((created) => !query.data!.hosts.some((saved) => saved.id === created.id))],
    instances: [...query.data.instances, ...createdCores.filter((created) => !query.data!.instances.some((saved) => saved.id === created.id))],
    endpoints: [...query.data.endpoints.filter((endpoint) => !savedListeners.some((saved) => saved.id === endpoint.id)), ...savedListeners],
  }, [query.data, createdHosts, createdCores, savedListeners]);
  const term = (kind: InventoryEditTask["kind"]) => searches[kind].trim().toLowerCase();
  const visibleHosts = (data?.hosts || []).filter(value =>
    `${value.name} ${value.address}`.toLowerCase().includes(term("hosts")));
  const visibleInstances = (data?.instances || []).filter(value =>
    `${coreName(value)} ${data?.hosts.find(h => h.id === value.hostId)?.name || ""} ${value.version}`.toLowerCase().includes(term("core-instances")));
  const visibleEndpoints = (data?.endpoints || []).filter(value => {
    const core = data?.instances.find(i => i.id === value.instanceId);
    return `${value.name} ${coreName(core)} ${data?.hosts.find(h => h.id === core?.hostId)?.name || ""} ${value.connection.host}:${value.connection.port} ${value.connection.protocol}`
      .toLowerCase().includes(term("managed-endpoints"));
  });
  useEffect(() => {
    setPages(current => {
      const cores = Math.min(current["core-instances"], Math.max(1, Math.ceil(visibleInstances.length / 10)));
      const endpoints = Math.min(current["managed-endpoints"], Math.max(1, Math.ceil(visibleEndpoints.length / 10)));
      return cores === current["core-instances"] && endpoints === current["managed-endpoints"] ? current :
        { ...current, "core-instances": cores, "managed-endpoints": endpoints };
    });
  }, [visibleInstances.length, visibleEndpoints.length]);
  const changeSearch = (value: string) => {
    setSearches(current => ({ ...current, [tab]: value }));
    if (tab !== "hosts") setPages(current => ({ ...current, [tab]: 1 }));
  };
  const searchEmpty = (name: string) => <EmptyState title={`没有匹配的${name}`} action={
    <ActionButton variant="outline" onClick={() => { changeSearch(""); inventorySearch.current?.focus(); }}>清除搜索</ActionButton>
  } />;
  useLayoutEffect(() => {
    // Only a completed authoritative inventory can revoke this page's owner.
    // Keep the task and any issued token mounted; block new scoped operations.
    if (!query.data || !query.isSuccess || query.isFetching || query.isError || query.isPaused) return;
    if (!host) { setOwnershipIssue(null); return; }
    const { currentHost, message } = workspaceOwnership(query.data, host.id, instance?.id, createdHosts, createdCores);
    if (message) {
      for (const [hash, view] of knownViews.current) {
        if (view.host?.id === host.id && (!currentHost || view.instance?.id === instance?.id)) knownViews.current.delete(hash);
      }
      ++editSequence.current;
      setOwnershipIssue((previous) => previous?.hostId === host.id && previous.instanceId === (instance?.id || null) && previous.message === message
        ? previous : { hostId: host.id, instanceId: instance?.id || null, message });
    } else setOwnershipIssue(null);
  }, [query.data, query.isSuccess, query.isFetching, query.isError, query.isPaused, host?.id, instance?.id, createdHosts, createdCores]);
  useLayoutEffect(() => {
    if (!entity) { setEditorOwnershipIssue(null); return; }
    if (!query.data || !query.isSuccess || query.isFetching || query.isError || query.isPaused) return;
    // Overview-origin tasks have their own original core even when the page
    // has no selected instance. Editing form choices does not change this owner.
    const target = inventoryTaskScope(entity);
    const message = target ? workspaceOwnership(query.data, target.hostId, target.instanceId, createdHosts, createdCores).message : null;
    setEditorOwnershipIssue((previous) => message
      ? previous?.task === entity && previous.message === message ? previous : { task: entity, message }
      : null);
  }, [entity, query.data, query.isSuccess, query.isFetching, query.isError, query.isPaused, createdHosts, createdCores]);
  useEffect(() => {
    if (!query.data || query.isFetching || query.isError || query.isPaused) return;
    for (const [hash, view] of knownViews.current) {
      if (!view.host) continue;
      const currentHost = query.data.hosts.find((value) => value.id === view.host!.id) || createdHosts.find((value) => value.id === view.host!.id);
      const currentCore = view.instance ? query.data.instances.find((value) => value.id === view.instance!.id) || createdCores.find((value) => value.id === view.instance!.id) : null;
      if (!currentHost || (view.instance && (!currentCore || currentCore.hostId !== view.host.id))) knownViews.current.delete(hash);
      else knownViews.current.set(hash, { ...view, host: currentHost, instance: currentCore || null });
    }
    const updatedHost = query.data.hosts.find((value) => value.id === host?.id);
    if (updatedHost && updatedHost !== host) setHost(updatedHost);
    const updatedInstance = query.data.instances.find((value) => value.id === instance?.id && value.hostId === host?.id);
    if (updatedInstance && updatedInstance !== instance) setInstance(updatedInstance);
    const unseenListeners = savedListeners.filter((saved) => !query.data!.endpoints.some((endpoint) =>
      endpoint.id === saved.id && endpoint.instanceId === saved.instanceId &&
      endpoint.name === saved.name && endpoint.connection.host === saved.connection.host &&
      endpoint.connection.port === saved.connection.port && endpoint.connection.protocol === saved.connection.protocol));
    if (unseenListeners.length !== savedListeners.length) setSavedListeners(unseenListeners);
    const unseenCores = createdCores.filter((created) => !query.data!.instances.some((saved) => saved.id === created.id));
    if (unseenCores.length !== createdCores.length) setCreatedCores(unseenCores);
    const unseenHosts = createdHosts.filter((created) => !query.data!.hosts.some((saved) => saved.id === created.id));
    if (unseenHosts.length !== createdHosts.length) setCreatedHosts(unseenHosts);
  }, [query.data, query.isFetching, query.isError, query.isPaused, createdCores, createdHosts, savedListeners]);
  const show = (
    selectedHost: HostRecord | null,
    selectedCore: CoreInstance | null,
    selectedSection: ServerWorkspaceSection = "overview",
    nextReturnOrigin: CoreReturnOrigin | null = null,
  ) => {
    ++editSequence.current;
    setEditError(null);
    setRequestedSetup(null);
    setHost(selectedHost);
    setInstance(selectedCore);
    setCoreReturnOrigin(selectedCore ? nextReturnOrigin : null);
    setSection(selectedSection);
    if (scopeIssue && selectedHost?.id === host?.id && selectedCore?.id === instance?.id) knownViews.current.delete(location.hash);
    else knownViews.current.set(location.hash, {
      host: selectedHost,
      instance: selectedCore,
      section: selectedSection,
      coreReturnOrigin: selectedCore ? nextReturnOrigin : null,
    });
    if (knownViews.current.size > 32) knownViews.current.delete(knownViews.current.keys().next().value!);
  };
  const openHost = (value: HostRecord) => {
    pageOpener.current = { hostId: value.id };
    navigate(serverWorkspaceHash(value.id), () => show(value, null, "overview", null));
  };
  const openCurrentHost = () => {
    if (!host) return;
    const currentHost = data?.hosts.find((candidate) => candidate.id === host.id) || host;
    navigate(serverWorkspaceHash(currentHost.id), () => show(currentHost, null, "overview", null));
  };
  const resolveCoreOrigin = (targetHostId: string, createdId?: string): CoreReturnOrigin => {
    if (!host) {
      if (createdId) pageOpener.current = { instanceId: createdId };
      return { kind: "inventory", tab };
    }
    if (!instance) return { kind: "host", hostId: host.id, section };
    if (targetHostId === host.id && coreReturnOrigin) return coreReturnOrigin;
    return { kind: "host", hostId: targetHostId, section: "cores" };
  };
  const openInstance = (
    value: CoreInstance,
    initialTab: "overview" | "settings" | "diagnostics" | "logs" = "overview",
  ) => {
    const selectedHost = data?.hosts.find((candidate) => candidate.id === value.hostId);
    if (!selectedHost) { setEditError(new Error("找不到此核心所属的服务器，请刷新服务器清单。")); return; }
    const nextOrigin = resolveCoreOrigin(value.hostId, !host ? value.id : undefined);
    setCoreTab(initialTab);
    navigate(serverWorkspaceHash(value.hostId, value.id), () => show(selectedHost, value, "cores", nextOrigin));
  };
  const handleCoreCreated = (created: CoreInstance) => {
    setCreatedCores((current) => [...current.filter((saved) => saved.id !== created.id), created]);
    const selectedHost = data?.hosts.find((value) => value.id === created.hostId);
    if (selectedHost) {
      const nextOrigin = resolveCoreOrigin(selectedHost.id, !host ? created.id : undefined);
      setCoreTab("overview");
      replaceView(serverWorkspaceHash(selectedHost.id, created.id), () => {
        focusAfterSave.current = true;
        show(selectedHost, created, "cores", nextOrigin);
      });
    }
  };
  const coreReturnLabel = !host || !instance
    ? "返回核心列表"
    : coreReturnOrigin?.kind === "inventory"
      ? coreReturnOrigin.tab === "core-instances"
        ? "返回核心实例"
        : coreReturnOrigin.tab === "managed-endpoints"
          ? "返回监听端点"
          : "返回服务器清单"
      : coreReturnOrigin?.kind === "external"
        ? coreReturnOrigin.label
        : coreReturnOrigin?.kind === "host" && coreReturnOrigin.hostId === host.id && coreReturnOrigin.section === "overview"
          ? `返回 ${host.name}`
          : "返回核心列表";
  const closeInstance = () => {
    if (!host || !instance) return;
    if (coreReturnOrigin?.kind === "inventory") {
      const targetTab = coreReturnOrigin.tab;
      pageOpener.current = { instanceId: instance.id };
      navigate("#servers", () => {
        setTab(targetTab);
        show(null, null, "overview", null);
      });
      return;
    }
    if (coreReturnOrigin?.kind === "external") {
      const targetHash = coreReturnOrigin.hash;
      if (targetHash.split("?")[0] === "#servers") {
        navigate(targetHash, () => setRequestedSetup(targetHash));
      } else if (workspace?.current) {
        workspace.current.navigate(targetHash);
      } else if (!hasUnsavedChanges()) {
        location.hash = targetHash;
      }
      return;
    }
    const targetSection =
      coreReturnOrigin?.kind === "host" && coreReturnOrigin.hostId === host.id
        ? coreReturnOrigin.section
        : "cores";
    hostResumeAction.current = `instance:${instance.id}`;
    navigate(serverWorkspaceHash(host.id, undefined, targetSection), () => show(host, null, targetSection, null));
  };
  const backToList = () => navigate("#servers", () => show(null, null, "overview", null));
  const changeSection = (value: string, fromShortcut = false) => {
    if (!host) return;
    const next = value as ServerWorkspaceSection;
    navigate(serverWorkspaceHash(host.id, instance?.id, next), () => {
      shortcutDestination.current = fromShortcut ? next : null;
      show(host, instance, next, coreReturnOrigin);
    });
  };
  useLayoutEffect(() => {
    const destination = shortcutDestination.current;
    shortcutDestination.current = null;
    if (destination === section && !document.querySelector('[data-task-overlay][data-state="open"]'))
      sectionTabs.current.get(destination)?.focus({ preventScroll: true });
  }, [section, host?.id, instance?.id]);
  const label = tab === "hosts" ? "服务器" : tab === "core-instances" ? "核心实例" : "监听端点";
  const edit = async (value: HostRecord | CoreInstance | ManagedEndpoint | null, kind: InventoryEditTask["kind"] = tab, hostId?: string, instanceId?: string, copy = false) => {
    const target = inventoryTaskScope({ kind, value, hostId, instanceId });
    const issue = readScopeIssue(target);
    if (issue) { setEditError(new Error(issue)); return; }
    setRequestedSetup(null);
    const sequence = ++editSequence.current;
    setEditError(null);
    try {
      const full = kind === "managed-endpoints" && value
        ? await request<ManagedEndpoint>(`/managed-endpoints/${encodeURIComponent(value.id)}${copy ? "" : "/reveal"}`)
        : value;
      if (sequence !== editSequence.current) return;
      const latestIssue = readScopeIssue(target);
      if (latestIssue) { setEditError(new Error(latestIssue)); return; }
      if (copy && full && kind === "managed-endpoints") {
        const original = full as ManagedEndpoint;
        if (original.instanceId !== instanceId) {
          setEditError(new Error("监听端点已移动，请刷新清单后再复制"));
          return;
        }
        if (original.connection.protocol === "cloudflared") return;
        const id = newID("endpoint");
        const connection = {
          ...original.connection, uuid: undefined, username: undefined, password: undefined,
          sshPrivateKey: undefined, sshPrivateKeyPassphrase: undefined,
        };
        if (connection.hysteria2?.obfs) {
          connection.hysteria2 = { ...connection.hysteria2, obfs: { ...connection.hysteria2.obfs, password: "" } };
        }
        if (connection.tls?.reality) {
          connection.tls = { ...connection.tls, reality: { publicKey: "", shortId: "" } };
        }
        const endpointCopy: ManagedEndpoint = {
          ...original, id, name: `${original.name} 副本`, revisionToken: undefined,
          realityServer: undefined, tlsEchKeyPem: undefined, connection,
          shadowTls: original.shadowTls ? { ...original.shadowTls, password: undefined } : undefined,
        };
        setEntity({ kind, value: null, endpointCopy, hostId, instanceId, id });
      } else if (copy && full && kind === "core-instances") {
        const original = full as CoreInstance;
        const id = newID("core");
        const coreCopy = { ...original, id, name: `${coreName(original)} 副本` };
        setEntity({ kind, value: null, coreCopy, hostId: original.hostId, id });
      } else {
        setEntity({ kind, value: full, hostId, instanceId,
          id: value?.id || newID(kind === "hosts" ? "host" : kind === "core-instances" ? "core" : "endpoint") });
      }
    } catch (error) { if (sequence === editSequence.current) setEditError(error as Error); }
  };
  useEffect(() => {
    if (
      requestedSetup === null ||
      entity ||
      enrollmentOpen ||
      addServerWizardOpen ||
      inlineOnboardingActive ||
      location.hash !== requestedSetup
    ) return;
    const origin = requestedSetup;
    const context = readServerWorkspace(origin);
    if (context?.hostId === null) {
      replaceView(origin, () => show(null, null, "overview", null));
      return;
    }
    // External deep links require a successful authoritative inventory. Local
    // selection and confirmed saves can keep their already-known identity.
    if (!query.data || !query.isSuccess || query.isFetching || query.isPaused || query.isError) return;
    const selectedHost = context && query.data.hosts.find((candidate) => candidate.id === context.hostId);
    const selectedInstance = context?.instanceId ? query.data.instances.find((candidate) => candidate.id === context.instanceId) : null;
    if (!context || !selectedHost || (context.instanceId && (!selectedInstance || selectedInstance.hostId !== selectedHost.id))) {
      replaceView(origin, () => {
        show(null, null, "overview", null);
        knownViews.current.delete(origin);
        setEditError(new Error("找不到匹配的服务器与核心，请从服务器清单重新选择。"));
      });
      return;
    }
    replaceView(origin, () => {
      if (selectedInstance) {
        setCoreTab("overview");
        const returnOrigin: CoreReturnOrigin = context.returnTo
          ? {
              kind: "external",
              hash: context.returnTo,
              label: externalReturnLabel(context.returnTo),
            }
          : { kind: "host", hostId: selectedHost.id, section: "cores" };
        show(selectedHost, selectedInstance, context.section, returnOrigin);
      } else {
        show(selectedHost, null, context.section, null);
      }
    });
  }, [requestedSetup, entity, enrollmentOpen, addServerWizardOpen, inlineOnboardingActive, query.data, query.isSuccess, query.isFetching, query.isPaused, query.isError, replaceView]);
  useLayoutEffect(() => {
    // Editors keep their invoking action mounted. Page navigation instead puts
    // keyboard focus at the new workspace or the exact restored list action.
    const target = host
      ? (hostResumeAction.current && hostActions.current.get(hostResumeAction.current)) ||
        (section === "cores" && instance ? coreHeading.current : workspaceHeading.current)
      : (pageOpener.current?.hostId ? listActions.current.get(`host:${pageOpener.current.hostId}`) :
        pageOpener.current?.instanceId ? listActions.current.get(`instance:${pageOpener.current.instanceId}`) : null) || (pageOpener.current ? inventorySearch.current : null) || pageCreateAction.current;
    hostResumeAction.current = null;
    queueMicrotask(() => {
      if (!document.querySelector('[data-task-overlay][data-state="open"]') && target?.isConnected)
        target.focus({ preventScroll: true });
    });
  }, [host?.id, instance?.id]);
  const hostCores = host && data ? data.instances.filter((core) => core.hostId === host.id) : [];
  const hostCoreIds = new Set(hostCores.map((core) => core.id));
  const hostListeners = host && data ? data.endpoints.filter((endpoint) => hostCoreIds.has(endpoint.instanceId)) : [];
  const hostRoutes = host ? collectBoundRoutes(hostListeners) : [];
  const chooseCore = () => {
    if (!host || scopeIssue) return;
    // A chooser must clear a previously visited core, including when the
    // overview was opened from that core's detail. Use the guarded navigator
    // rather than only changing the tab while retaining its instance ID.
    navigate(serverWorkspaceHash(host.id, undefined, "cores"), () => show(host, null, "cores"));
  };
  const setupAction = (step: "core" | "listener") => {
    if (!host || scopeIssue) return;
    if (!hostCores.length) {
      hostResumeAction.current = "setup-core";
      edit(null, "core-instances", host.id);
    } else if (hostCores.length === 1) {
      if (step === "core" || hostListeners.length > 0) openInstance(hostCores[0]);
      else {
        hostResumeAction.current = "setup-listener";
        edit(null, "managed-endpoints", host.id, hostCores[0].id);
      }
    } else chooseCore();
  };
  const coreList = host && data ? (() => {
    const hostCoresList = data.instances.filter((i) => i.hostId === host!.id);
    return (
      <Section
        title="核心实例"
        variant="plain"
        extra={
          <ActionButton
            disabled={!!scopeIssue}
            ref={(node) => {
              if (node) hostActions.current.set("add-core", node);
              else hostActions.current.delete("add-core");
            }}
            onClick={() => {
              hostResumeAction.current = "add-core";
              edit(null, "core-instances", host!.id);
            }}
            variant={section === "overview" || hostCoresList.length ? "outline" : "default"}
            size="sm"
          >
            <PlusOutlined aria-hidden="true" />添加核心
          </ActionButton>
        }
      >
        {hostCoresList.length ? (
          <div className="divide-y overflow-hidden rounded-lg border bg-card">
            {hostCoresList.map((i) => (
              <div
                className={cn(
                  "subscription-row grid gap-4 px-5 py-4 lg:items-center",
                  section === "overview"
                    ? "lg:grid-cols-[minmax(0,1.4fr)_minmax(0,1fr)_auto]"
                    : "lg:grid-cols-[minmax(0,1fr)_auto]",
                )}
                key={i.id}
              >
                <div className="subscription-info min-w-0 space-y-1.5">
                  <h3 className="text-sm font-semibold text-foreground">{coreName(i)}</h3>
                  <p className="flex flex-wrap items-center gap-x-2.5 gap-y-1 text-xs text-muted-foreground">
                    <span className="rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] font-medium text-muted-foreground">
                      {i.adapterId.replace(/^routeweaver\//, "")}
                    </span>
                    <span>版本 {i.version}</span>
                    <span>
                      {data.endpoints.filter((e) => e.instanceId === i.id).length} 个监听端点
                    </span>
                  </p>
                </div>
                {section === "overview" && <CoreStatusSummary instanceId={i.id} />}
                <div className="flex flex-wrap items-center gap-2 lg:justify-end">
                  <ActionButton
                    disabled={!!scopeIssue}
                    aria-label={`为 ${coreName(i)} 添加监听端点`}
                    ref={(node) => {
                      if (node) hostActions.current.set(i.id, node);
                      else hostActions.current.delete(i.id);
                    }}
                    onClick={() => {
                      hostResumeAction.current = i.id;
                      edit(null, "managed-endpoints", host!.id, i.id);
                    }}
                    variant="outline"
                    size="sm"
                  >
                    <PlusOutlined aria-hidden="true" />添加监听端点
                  </ActionButton>
                  <ActionButton
                    ref={(node) => {
                      if (node) hostActions.current.set(`instance:${i.id}`, node);
                      else hostActions.current.delete(`instance:${i.id}`);
                    }}
                    onClick={() => openInstance(i)}
                    variant={section === "overview" ? "outline" : "default"}
                    size="sm"
                  >
                    管理核心
                  </ActionButton>
                </div>
              </div>
            ))}
          </div>
        ) : (
          <EmptyState
            icon={<Cpu aria-hidden="true" />}
            title="暂无核心实例"
            description="添加核心后，即可在此服务器配置监听端点。"
          />
        )}
      </Section>
    );
  })() : null;
  const showInlineOnboarding = Boolean(
    data && (data.hosts.length === 0 || inlineOnboardingActive),
  );
  const handleWizardHostRegistered = (created: HostRecord, inline: boolean) => {
    setCreatedHosts((current) => [
      ...current.filter((saved) => saved.id !== created.id),
      created,
    ]);
    if (inline) setInlineOnboardingActive(true);
    saveNotice(`服务器「${created.name}」已保存`);
  };
  const handleWizardOpenHost = (
    created: HostRecord,
    nextAction: "overview" | "add-core",
  ) => {
    setAddServerWizardOpen(false);
    setInlineOnboardingActive(false);
    setCreatedHosts((current) => [
      ...current.filter((saved) => saved.id !== created.id),
      created,
    ]);
    client.invalidateQueries({ queryKey: ["host-agent", created.id] });
    replaceView(serverWorkspaceHash(created.id), () => {
      focusAfterSave.current = true;
      show(created, null, "overview", null);
      if (nextAction === "add-core") {
        hostResumeAction.current = "setup-core";
        setRequestedSetup(null);
        ++editSequence.current;
        setEditError(null);
        setEntity({
          kind: "core-instances",
          value: null,
          hostId: created.id,
          id: newID("core"),
        });
      }
    });
  };
  const pageEditorOpen = Boolean(entity && entity.kind !== "hosts");
  return (
    <>
      <div hidden={pageEditorOpen} aria-hidden={pageEditorOpen || undefined} className="min-w-0 space-y-6">
      {!host ? (
        <>
          <ErrorNotice error={editError} />
      <PageHeader
        title="服务器"
        action={
          showInlineOnboarding ? undefined : (
            <ActionButton
              leadingIcon={<PlusOutlined aria-hidden="true" />}
              onClick={() => {
                if (tab === "hosts") setAddServerWizardOpen(true);
                else edit(null);
              }}
              ref={pageCreateAction}
              variant="default"
            >
              添加{label}
            </ActionButton>
          )
        }
      />
      {(query.isError || query.isPaused) && data && <Notice tone={query.isError ? "warning" : "info"}>
        {query.isPaused ? "等待网络连接，服务器清单尚未刷新。" : "服务器清单刷新失败，以下保留已有记录与刚保存的配置。"}
        {query.isError && <p>{query.error.message}</p>}
        <ActionButton onClick={() => query.refetch()} variant="outline" size="sm">刷新服务器清单</ActionButton>
      </Notice>}
      {relayEndpoint && (
        <Notice
          tone="success"
          title={`监听端点「${relayEndpoint.name}」已保存`}
          action={
            <div className="flex flex-wrap gap-2">
              <ActionButton asChild variant="outline" size="sm">
                <a
                  href={`#published-routes?entryEndpoint=${encodeURIComponent(relayEndpoint.id)}`}
                >
                  继续开通单机公开线路
                </a>
              </ActionButton>
              <ActionButton
                variant="ghost"
                size="sm"
                onClick={() => setRelayEndpoint(null)}
              >
                关闭
              </ActionButton>
            </div>
          }
        />
      )}
      <Section variant="plain" className="space-y-5">
        {showInlineOnboarding ? (
          <ServerOnboardingWizard
            mode="inline"
            onHostRegistered={(created) =>
              handleWizardHostRegistered(created, true)
            }
            onOpenHost={handleWizardOpenHost}
          />
        ) : (
          <Tabs
            value={tab}
            onValueChange={(value) => setTab(value as InventoryEditTask["kind"])}
            defaultValue={"hosts"}
          >
            <div className="border-b">
              <ScrollableTabsList variant="line" className="gap-5 px-0">
                <TabsTrigger key={"hosts"} value={"hosts"} className="group">
                  {data ? (
                    <>
                      服务器{" "}
                      <span className="rounded-full bg-muted px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-muted-foreground group-data-active:bg-foreground/8 group-data-active:text-foreground">
                        {data.hosts.length}
                      </span>
                    </>
                  ) : (
                    "服务器"
                  )}
                </TabsTrigger>
                <TabsTrigger key={"core-instances"} value={"core-instances"} className="group">
                  {data ? (
                    <>
                      核心实例{" "}
                      <span className="rounded-full bg-muted px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-muted-foreground group-data-active:bg-foreground/8 group-data-active:text-foreground">
                        {data.instances.length}
                      </span>
                    </>
                  ) : (
                    "核心实例"
                  )}
                </TabsTrigger>
                <TabsTrigger key={"managed-endpoints"} value={"managed-endpoints"} className="group">
                  {data ? (
                    <>
                      监听端点{" "}
                      <span className="rounded-full bg-muted px-1.5 py-0.5 text-[11px] font-medium tabular-nums text-muted-foreground group-data-active:bg-foreground/8 group-data-active:text-foreground">
                        {data.endpoints.length}
                      </span>
                    </>
                  ) : (
                    "监听端点"
                  )}
                </TabsTrigger>
              </ScrollableTabsList>
            </div>
            <QueryState
              loading={query.isPending}
              paused={query.isPaused}
              loadingLayout={tab === "hosts" ? "cards" : "table"}
              error={data ? null : query.error}
              retry={() => query.refetch()}
            >
              {data && (
                <>
                {(tab === "hosts" ? data.hosts.length : tab === "core-instances" ? data.instances.length : data.endpoints.length) > 0 && (
                <ResourceToolbar label={`查找${tab === "hosts" ? "服务器" : tab === "core-instances" ? "核心实例" : "监听端点"}`}
                  search={<SearchField ref={inventorySearch} type="search"
                    aria-label={`搜索${tab === "hosts" ? "服务器" : tab === "core-instances" ? "核心实例" : "监听端点"}`}
                    placeholder={tab === "hosts" ? "搜索名称或地址" : tab === "core-instances" ? "搜索名称、服务器或版本" : "搜索名称、服务器、地址或协议"}
                    value={searches[tab]} onValueChange={changeSearch} />}
                  summary={
                    term(tab) ? (
                      tab === "hosts" ? (
                        <ItemCount total={data.hosts.length} matched={visibleHosts.length} unit="台服务器" />
                      ) : tab === "core-instances" ? (
                        <ItemCount total={data.instances.length} matched={visibleInstances.length} unit="个核心实例" />
                      ) : (
                        <ItemCount total={data.endpoints.length} matched={visibleEndpoints.length} unit="个端点" />
                      )
                    ) : undefined
                  }
                />
              )}
              <TabsContent key={"hosts"} value={"hosts"}>
                {visibleHosts.length ?
                  <div className="server-grid grid gap-4 md:grid-cols-2 xl:grid-cols-3">
                    {visibleHosts.map((value) => {
                      const cores = data.instances.filter((core) => core.hostId === value.id);
                      const coreIds = new Set(cores.map((core) => core.id));
                      const listeners = data.endpoints.filter((endpoint) => coreIds.has(endpoint.instanceId));
                      const paths = collectBoundRoutes(listeners);
                      const nextStep = !cores.length ? "添加运行核心" : !listeners.length ? "设置监听入口" : !paths.length ? "创建线路" : null;
                      const coreAdapters = Array.from(
                        new Set(cores.map((core) => core.adapterId.replace(/^routeweaver\//, ""))),
                      ).join(", ");
                      const listenerPreview = listeners[0]
                        ? listeners[0].tun
                          ? listeners[0].tun.interfaceName
                          : listeners[0].connection.protocol === "cloudflared"
                            ? "cloudflared"
                            : `${listeners[0].connection.protocol}:${listeners[0].connection.port}`
                        : "";
                      return (
                      <Card className="server-card flex min-w-0 flex-col justify-between gap-0 overflow-hidden rounded-lg border bg-card py-0 shadow-[0_1px_2px_0_rgb(0_0_0/0.03)] transition-colors hover:border-foreground/20" key={value.id}>
                        <div className="flex items-start justify-between gap-3 px-5 pt-4 pb-3.5">
                          <div className="min-w-0 space-y-1">
                            <button
                              type="button"
                              className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-[15px] font-semibold tracking-tight text-foreground transition-colors hover:text-primary outline-none focus-visible:ring-2 focus-visible:ring-ring"
                              ref={(node) => { if (node) listActions.current.set(`host:${value.id}`, node); else listActions.current.delete(`host:${value.id}`); }}
                              onClick={() => openHost(value)}
                            >
                              <span className="break-words">{value.name}</span>
                            </button>
                            <div className="flex flex-wrap items-center gap-2">
                              <p className="server-address break-all font-mono text-xs text-muted-foreground">
                                {value.address}
                              </p>
                              {value.group && (
                                <Badge variant="secondary" className="h-5 px-1.5 text-[11px] font-normal">
                                  {value.group}
                                </Badge>
                              )}
                            </div>
                          </div>
                          <div className="flex shrink-0 items-center gap-0.5">
                            <ActionButton
                              className="shrink-0"
                              leadingIcon={<EditOutlined aria-hidden="true" />}
                              aria-label={`编辑服务器 ${value.name}`}
                              onClick={() => edit(value)}
                              variant="ghost"
                              size="icon-sm"
                            />
                            <ActionButton
                              className="shrink-0 text-destructive hover:bg-destructive/10 hover:text-destructive"
                              leadingIcon={<DeleteOutlined aria-hidden="true" />}
                              aria-label={`删除服务器 ${value.name}`}
                              disabled={removeInventory.isPending}
                              onClick={() =>
                                confirmDelete({
                                  title: `删除服务器「${value.name}」？`,
                                  description: cores.length
                                    ? `该服务器下仍有 ${cores.length} 个核心实例，请先删除关联的核心实例后再删除服务器。`
                                    : "删除后将无法恢复该服务器记录。",
                                  confirmLabel: "删除服务器",
                                  cancelLabel: "取消",
                                  destructive: true,
                                  onConfirm: async () => {
                                    await removeInventory.mutateAsync({ kind: "hosts", id: value.id, label: value.name });
                                  },
                                })
                              }
                              variant="ghost"
                              size="icon-sm"
                            />
                          </div>
                        </div>
                        <div className="divide-y border-t px-5 text-xs">
                          <div className="flex items-center justify-between gap-3 py-2.5">
                            <span className="text-muted-foreground">核心实例</span>
                            <span className="sr-only">{cores.length} 个已添加核心</span>
                            <span aria-hidden="true" className="flex min-w-0 items-center gap-2">
                              {cores.length ? (
                                <>
                                  <span className="max-w-36 truncate rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">
                                    {coreAdapters}
                                  </span>
                                  <span className="font-mono text-xs font-medium tabular-nums text-foreground">
                                    {cores.length}
                                  </span>
                                </>
                              ) : (
                                <span className="text-muted-foreground">未添加</span>
                              )}
                            </span>
                          </div>
                          <div className="flex items-center justify-between gap-3 py-2.5">
                            <span className="text-muted-foreground">监听端点</span>
                            <span className="sr-only">{listeners.length} 个已保存监听</span>
                            <span aria-hidden="true" className="flex min-w-0 items-center gap-2">
                              {listeners.length ? (
                                <>
                                  <span className="max-w-36 truncate rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">
                                    {listenerPreview}
                                    {listeners.length > 1 ? ` +${listeners.length - 1}` : ""}
                                  </span>
                                  <span className="font-mono text-xs font-medium tabular-nums text-foreground">
                                    {listeners.length}
                                  </span>
                                </>
                              ) : (
                                <span className="text-muted-foreground">未配置</span>
                              )}
                            </span>
                          </div>
                          <div className="flex items-center justify-between gap-3 py-2.5">
                            <span className="text-muted-foreground">关联线路</span>
                            <span className="sr-only">{paths.length} 条关联线路</span>
                            <span aria-hidden="true" className="flex min-w-0 items-center gap-2">
                              {paths.length ? (
                                <>
                                  <span className="max-w-36 truncate text-xs font-medium text-foreground">
                                    {paths[0].name}
                                    {paths.length > 1 ? ` +${paths.length - 1}` : ""}
                                  </span>
                                  <span className="font-mono text-xs font-medium tabular-nums text-foreground">
                                    {paths.length}
                                  </span>
                                </>
                              ) : (
                                <span className="text-muted-foreground">未关联</span>
                              )}
                            </span>
                          </div>
                        </div>
                        <div className="server-card-footer flex items-center justify-between gap-3 border-t bg-muted/20 px-5 py-2.5">
                          <ServerCardFooterStatus hostId={value.id} nextStep={nextStep} />
                          <ActionButton
                            onClick={() => openHost(value)}
                            aria-label={`进入服务器 ${value.name}`}
                            variant="ghost"
                            size="sm"
                            className="-mr-2 h-7 px-2 text-xs font-medium text-primary hover:bg-primary/10 hover:text-primary"
                          >
                            进入服务器 <ArrowRight className="size-3.5" aria-hidden="true" />
                          </ActionButton>
                        </div>
                      </Card>
                    ); })}
                  </div> : searchEmpty("服务器")}
              </TabsContent>
              <TabsContent key={"core-instances"} value={"core-instances"}>
                {data.instances.length ? (
                  <DataTable
                    rowKey="id"
                    rows={visibleInstances}
                    page={pages["core-instances"]}
                    onPageChange={page => setPages(current => ({ ...current, "core-instances": page }))}
                    empty={searchEmpty("核心实例")}
                    summary={false}
                    minWidth={650}
                    columns={[
                      {
                        title: "\u6838\u5FC3",
                        render: (_, i) => (
                          <button
                            className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                            ref={(node) => { if (node) listActions.current.set(`instance:${i.id}`, node); else listActions.current.delete(`instance:${i.id}`); }}
                            onClick={() => openInstance(i)}
                          >
                            {coreName(i)}{" "}
                            <Badge variant="secondary">{i.version}</Badge>
                          </button>
                        ),
                      },
                      {
                        title: "\u670D\u52A1\u5668",
                        render: (_, i) =>
                          data.hosts.find((h) => h.id === i.hostId)?.name ||
                          "\u670D\u52A1\u5668\u5DF2\u79FB\u9664",
                      },
                      {
                        title: "\u76D1\u542C\u7AEF\u70B9",
                        render: (_, i) =>
                          data.endpoints.filter((e) => e.instanceId === i.id)
                            .length,
                      },
                      {
                        title: "操作",
                        align: "right",
                        render: (_, i) => (
                          <TableRowActions name={coreName(i)}>
                            <ActionButton
                              onClick={() => openInstance(i, "overview")}
                              variant="outline"
                            >
                              管理核心
                            </ActionButton>
                            <ActionButton
                              aria-label={`编辑 ${coreName(i)}`}
                              onClick={() => openInstance(i, "settings")}
                              leadingIcon={<EditOutlined aria-hidden="true" />}
                              variant="ghost"
                            />
                            <ActionButton
                              aria-label={`删除 ${coreName(i)}`}
                              className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                              disabled={removeInventory.isPending}
                              onClick={() =>
                                confirmDelete({
                                  title: `删除核心实例「${coreName(i)}」？`,
                                  description: "若该核心下仍有监听端点，系统将拒绝删除并提示先清理端点。",
                                  confirmLabel: "删除核心",
                                  cancelLabel: "取消",
                                  destructive: true,
                                  onConfirm: async () => {
                                    await removeInventory.mutateAsync({ kind: "core-instances", id: i.id, label: coreName(i) });
                                  },
                                })
                              }
                              variant="ghost"
                            >
                              删除
                            </ActionButton>
                          </TableRowActions>
                        ),
                      },
                    ]}
                  />
                ) : (
                  <EmptyState
                    icon={<Cpu aria-hidden="true" />}
                    title="暂无核心实例"
                    description={
                      data.hosts.length
                        ? "在服务器上部署代理核心实例，用于承载入站监听与流量转发。"
                        : "需先添加服务器，再在其下创建核心实例。"
                    }
                    points={[
                      "受管 Xray：支持按用户实时计费、在线 IP 限制、并发控制与单入口限速",
                      "Xray / sing-box：支持 REALITY、Hysteria2 等更多协议与中转转发，提供流量观测",
                    ]}
                    action={
                      !data.hosts.length ? (
                        <ActionButton
                          leadingIcon={<ArrowLeft aria-hidden="true" />}
                          onClick={() => setTab("hosts")}
                          variant="outline"
                        >
                          前往添加服务器
                        </ActionButton>
                      ) : (
                        <ActionButton
                          leadingIcon={<PlusOutlined aria-hidden="true" />}
                          onClick={() => edit(null)}
                          variant="outline"
                        >
                          添加核心实例
                        </ActionButton>
                      )
                    }
                  />
                )}
              </TabsContent>
              <TabsContent
                key={"managed-endpoints"}
                value={"managed-endpoints"}
              >
                {data.endpoints.length ? (
                  <DataTable
                    rowKey="id"
                    rows={visibleEndpoints}
                    page={pages["managed-endpoints"]}
                    onPageChange={page => setPages(current => ({ ...current, "managed-endpoints": page }))}
                    empty={searchEmpty("监听端点")}
                    summary={false}
                    minWidth={680}
                    columns={[
                      {
                        title: "\u7AEF\u70B9",
                        render: (_, e) => (
                          <button
                            type="button"
                            className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring"
                            onClick={() => edit(e)}
                          >
                            {e.name}
                          </button>
                        ),
                      },
                      {
                        title: "\u670D\u52A1\u5668 / \u6838\u5FC3",
                        render: (_, e) => {
                          const i = data.instances.find(
                            (i) => i.id === e.instanceId,
                          );
                          return (
                            <span className="grid gap-1">
                              <span>
                                {data.hosts.find((h) => h.id === i?.hostId)
                                  ?.name || "\u2014"}
                              </span>{" "}
                              <span className="text-muted-foreground">
                                {coreName(i)}
                              </span>
                            </span>
                          );
                        },
                      },
                      {
                        title: "\u76D1\u542C\u5730\u5740",
                        render: (_, e) => (
                          <span className="font-mono text-xs text-foreground">
                            {e.tun
                              ? e.tun.interfaceName
                              : e.connection.protocol === "cloudflared"
                                ? "Cloudflare Tunnel"
                                : `${e.connection.host}:${e.connection.port}`}
                          </span>
                        ),
                      },
                      {
                        title: "\u534F\u8BAE",
                        render: (_, e) => (
                          <Badge
                            variant="secondary"
                            className={cn(
                              "text-[11px]",
                              !e.portForward && "font-mono",
                            )}
                          >
                            {e.portForward ? "固定目标转发" : e.connection.protocol}
                          </Badge>
                        ),
                      },
                      {
                        title: "绑定线路 / 出站",
                        render: (_, e) => {
                          const boundList = endpointBoundRouteList(e);
                          if (boundList.length === 0) {
                            return <span className="text-xs text-muted-foreground">未绑定</span>;
                          }
                          const visible = boundList.slice(0, 2);
                          const extra = boundList.length - visible.length;
                          return (
                            <div className="flex flex-col gap-1 text-xs">
                              {visible.map((bound) => (
                                <span key={bound.id} className="inline-flex flex-wrap items-center gap-1.5">
                                  <a href="#published-routes" className="font-medium underline-offset-2 hover:underline">
                                    {bound.name}
                                  </a>
                                  <span className="text-muted-foreground">→ {bound.exitLabel}</span>
                                </span>
                              ))}
                              {extra > 0 && (
                                <span className="text-[11px] text-muted-foreground">
                                  另有 {extra} 条共享线路
                                </span>
                              )}
                            </div>
                          );
                        },
                      },
                      {
                        title: "操作",
                        align: "right",
                        render: (_, e) => {
                          const source = data.instances.find((core) => core.id === e.instanceId);
                          return (
                            <TableRowActions name={e.name}>
                              {source &&
                                !e.portForward &&
                                !e.tun &&
                                e.connection.protocol !== "cloudflared" && (
                                  <ActionButton variant="ghost" asChild>
                                    <a
                                      href={`#published-routes?entryEndpoint=${encodeURIComponent(e.id)}`}
                                      aria-label={`用 ${e.name} 创建线路`}
                                    >
                                      创建线路
                                    </a>
                                  </ActionButton>
                                )}
                              <ActionButton onClick={() => edit(e)} variant="outline">
                                编辑
                              </ActionButton>
                              {source && e.connection.protocol !== "cloudflared" && (
                                <ActionButton variant="ghost" aria-label={`复制监听端点 ${e.name}`}
                                  onClick={() => edit(e, "managed-endpoints", source.hostId, source.id, true)}>
                                  复制
                                </ActionButton>
                              )}
                              <ActionButton
                                variant="ghost"
                                className="text-destructive hover:bg-destructive/10 hover:text-destructive"
                                aria-label={`删除监听端点 ${e.name}`}
                                disabled={removeInventory.isPending}
                                onClick={() =>
                                  confirmDelete({
                                    title: `删除监听端点「${e.name}」？`,
                                    description: "若该端点仍被转发路径或链路引用，系统将拒绝删除并提示先解除关联。",
                                    confirmLabel: "删除端点",
                                    cancelLabel: "取消",
                                    destructive: true,
                                    onConfirm: async () => {
                                      await removeInventory.mutateAsync({ kind: "managed-endpoints", id: e.id, label: e.name });
                                    },
                                  })
                                }
                              >
                                删除
                              </ActionButton>
                            </TableRowActions>
                          );
                        },
                      },
                    ]}
                  />
                ) : (
                  <EmptyState
                    icon={<KeyOutlined aria-hidden="true" />}
                    title="暂无监听端点"
                    description={
                      data.instances.length
                        ? "在核心实例上配置入站监听地址、端口与安全协议，作为流量接入点。"
                        : "需先创建核心实例，再为其配置监听端点。"
                    }
                    points={[
                      "保存后可在多条线路中复用，调整路由时无需修改底层监听",
                      "面向客户端的公网接入地址与访问权限可在「线路」中独立发布",
                    ]}
                    action={
                      !data.instances.length ? (
                        <ActionButton
                          leadingIcon={<ArrowLeft aria-hidden="true" />}
                          onClick={() => setTab(data.hosts.length ? "core-instances" : "hosts")}
                          variant="outline"
                        >
                          {data.hosts.length ? "前往添加核心实例" : "前往添加服务器"}
                        </ActionButton>
                      ) : (
                        <ActionButton
                          leadingIcon={<PlusOutlined aria-hidden="true" />}
                          onClick={() => edit(null)}
                          variant="outline"
                        >
                          添加监听端点
                        </ActionButton>
                      )
                    }
                  />
                )}
              </TabsContent>
                </>
              )}
            </QueryState>
          </Tabs>
        )}
      </Section>
        </>
      ) : data && instance && section === "cores" ? (
        <InstanceDetail
          key={instance.id}
          activeTab={coreTab}
          onTabChange={requestCoreTabChange}
          onSettledTabChange={setCoreTab}
          returnLabel={coreReturnLabel}
          onOpenHost={openCurrentHost}
          onOpenMovedCore={(moved) => openInstance(moved)}
          onBackToList={backToList}
          host={host}
          onClose={closeInstance}
          onEditCore={() => requestCoreTabChange("settings")}
          onCopyCore={() => edit(instance, "core-instances", host.id, undefined, true)}
          scopeIssue={scopeIssue}
          readScopeIssue={readScopeIssue}
          headingRef={coreHeading}
          instance={instance}
          inventory={data}
          savedListeners={savedListeners}
          inventoryReadState={query.isPaused ? "paused" : query.isError ? "error" : "ready"}
          inventoryError={query.error}
          onRefreshInventory={() => query.refetch()}
          relayEndpoint={relayEndpoint}
          onDismissRelayEndpoint={() => setRelayEndpoint(null)}
          editError={editError}
          onEditEndpoint={(endpoint, copy) => edit(endpoint, "managed-endpoints", instance.hostId, instance.id, copy)}
          onHostCreated={(created) => {
            setCreatedHosts((current) => [...current.filter((saved) => saved.id !== created.id), created]);
            replaceView(serverWorkspaceHash(created.id), () => { focusAfterSave.current = true; show(created, null, "overview", null); });
          }}
          onCoreCreated={handleCoreCreated}
          onEndpointSaved={(saved) => {
            if (!saved.portForward && !saved.tun && saved.connection.protocol !== "cloudflared") {
              setRelayEndpoint({ id: saved.id, name: saved.name });
            }
            setSavedListeners((current) => [...current.filter((entry) => entry.id !== saved.id), {
              id: saved.id, instanceId: saved.instanceId, name: saved.name,
              connection: { host: saved.connection.host, port: saved.connection.port, protocol: saved.connection.protocol },
              portForward: saved.portForward,
              tun: saved.tun,
            }]);
          }}
        />
      ) : data && (
        <section role="region" aria-label={host.name} className="server-workspace min-w-0 space-y-6">
          <div className="space-y-3">
            <ActionButton
              leadingIcon={<ArrowLeft className="size-3.5" aria-hidden="true" />}
              onClick={backToList}
              variant="ghost"
              size="sm"
              className="-ml-2 h-7 max-w-full px-2 text-xs text-muted-foreground hover:text-foreground"
            >
              返回服务器清单
            </ActionButton>
            <header className="flex flex-wrap items-center justify-between gap-4">
              <div className="flex min-w-0 items-center gap-3.5">
                <span
                  aria-hidden="true"
                  className="flex size-10 shrink-0 items-center justify-center rounded-lg border border-primary/20 bg-primary/10 text-primary"
                >
                  <CloudServerOutlined className="size-5" />
                </span>
                <div className="min-w-0 space-y-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <h1 ref={workspaceHeading} tabIndex={-1} className="break-words text-2xl font-semibold tracking-tight outline-none focus-visible:ring-2 focus-visible:ring-ring">{host.name}</h1>
                    {host.group && (
                      <Badge variant="outline" className="font-normal">{host.group}</Badge>
                    )}
                  </div>
                  <p className="break-all font-mono text-xs text-muted-foreground">{host.address}</p>
                </div>
              </div>
              <ActionButton leadingIcon={<EditOutlined aria-hidden="true" />} onClick={() => edit(host, "hosts")} disabled={!!scopeIssue} variant="outline" size="sm">编辑服务器</ActionButton>
            </header>
          </div>
          {(query.isError || query.isPaused) && <Notice tone={query.isError ? "warning" : "info"}>
            {query.isPaused ? "等待网络连接，服务器清单尚未刷新。" : "服务器清单刷新失败，以下保留已有记录与刚保存的配置。"}
            {query.isError && <p>{query.error.message}</p>}
            <ActionButton onClick={() => query.refetch()} variant="outline" size="sm">刷新服务器清单</ActionButton>
          </Notice>}
          {relayEndpoint && (
            <Notice
              tone="success"
              title={`监听端点「${relayEndpoint.name}」已保存`}
              action={
                <div className="flex flex-wrap gap-2">
                  <ActionButton asChild variant="outline" size="sm">
                    <a
                      href={`#published-routes?entryEndpoint=${encodeURIComponent(relayEndpoint.id)}`}
                    >
                      继续开通单机公开线路
                    </a>
                  </ActionButton>
                  <ActionButton
                    variant="ghost"
                    size="sm"
                    onClick={() => setRelayEndpoint(null)}
                  >
                    关闭
                  </ActionButton>
                </div>
              }
            />
          )}
          {scopeIssue && <Notice tone="warning" title="服务器与核心归属已变更">
            <p>{scopeIssue}</p>
            {instance && data.instances.some((value) => value.id === instance.id && value.hostId !== host.id) && <ActionButton variant="outline" onClick={() => {
              const current = data.instances.find((value) => value.id === instance.id);
              if (current) openInstance(current);
            }}>打开核心所在服务器</ActionButton>}
          </Notice>}
          <Tabs value={section === "network-monitor" ? "diagnostics" : section} onValueChange={changeSection} className="min-w-0 gap-5">
            <div className="border-b">
              <ScrollableTabsList aria-label="服务器详情" variant="line" className="gap-5 px-0">
                <TabsTrigger value="overview">概览</TabsTrigger>
                <TabsTrigger value="cores">核心与监听</TabsTrigger>
                <TabsTrigger ref={(node) => { if (node) sectionTabs.current.set("records", node); else sectionTabs.current.delete("records"); }} value="records">资源与额度</TabsTrigger>
                <TabsTrigger ref={(node) => { if (node) sectionTabs.current.set("diagnostics", node); else sectionTabs.current.delete("diagnostics"); }} value="diagnostics">连通性与诊断</TabsTrigger>
              </ScrollableTabsList>
            </div>
            <ErrorNotice error={instance && section === "cores" ? null : editError} />
            <TabsContent value="overview" className="@container/server-overview space-y-6">
              <div className="grid items-start gap-6 @min-[68rem]/server-overview:grid-cols-[minmax(0,1fr)_19rem]">
                <div className="min-w-0 space-y-6">
                  {(!hostCores.length || !hostListeners.length || !hostRoutes.length) && !scopeIssue && (
                    <ServerSetupTip
                      title={!hostCores.length ? "添加第一个核心" : !hostListeners.length ? "添加监听入口" : "创建线路"}
                      action={!hostCores.length ? (
                        <ActionButton ref={(node) => { if (node) hostActions.current.set("setup-core", node); else hostActions.current.delete("setup-core"); }} onClick={() => setupAction("core")} variant="outline" size="sm">开始配置核心</ActionButton>
                      ) : !hostListeners.length ? (
                        <ActionButton ref={(node) => { if (node) hostActions.current.set("setup-listener", node); else hostActions.current.delete("setup-listener"); }} onClick={() => setupAction("listener")} variant="outline" size="sm">{hostCores.length === 1 ? "设置监听入口" : "选择核心与监听"}</ActionButton>
                      ) : hostListeners.length === 1 ? (
                        <ActionButton asChild variant="outline" size="sm"><a href={`#published-routes?entryEndpoint=${encodeURIComponent(hostListeners[0].id)}`}>创建线路</a></ActionButton>
                      ) : <ActionButton onClick={chooseCore} variant="outline" size="sm">选择监听入口</ActionButton>}
                    >
                      {!hostCores.length ? "服务器地址已保存。接入 Agent 后，可远程安装和管理核心。" : !hostListeners.length ? "核心已添加。选择客户端连接的协议与监听地址。" : "端点已保存。前往「线路」组合端点并确认应用。"}
                    </ServerSetupTip>
                  )}
                  {hostCores.length > 0 && coreList}
                  <ServerResourceOverview host={host} onOpenResources={() => changeSection("records", true)} />
                </div>
                <aside className="min-w-0 space-y-4">
                  <HostAgentPanel key={host.id} host={host} disabled={!!readHostScopeIssue()} onConnect={() => {const issue=readHostScopeIssue();if(issue){setEditError(new Error(issue));return;}setEnrollmentOpen(true);}} />
                  <div className="space-y-3 rounded-lg border bg-card px-5 py-4">
                    <div className="flex items-center justify-between gap-2">
                      <div className="min-w-0 space-y-0.5">
                        <h2 className="text-sm font-semibold tracking-tight">关联线路</h2>
                        <p className="text-xs tabular-nums text-muted-foreground">
                          {hostRoutes.length > 0 ? `${hostRoutes.length} 条线路` : "尚未加入线路"}
                        </p>
                      </div>
                      <ActionButton
                        asChild
                        variant="outline"
                        size="sm"
                        className="shrink-0"
                      >
                        <a href="#published-routes">
                          前往线路
                          <ArrowRight aria-hidden="true" />
                        </a>
                      </ActionButton>
                    </div>
                    {hostRoutes.length > 0 && (
                      <ul className="divide-y text-xs">
                        {hostRoutes.slice(0, 5).map((route) => (
                          <li key={route.id} className="flex items-center justify-between gap-2 py-2 first:pt-0 last:pb-0">
                            <a
                              href="#published-routes"
                              aria-label={`查看线路 ${route.name}`}
                              className="min-w-0 truncate font-medium text-foreground underline-offset-2 hover:text-primary hover:underline"
                            >
                              {route.name}
                            </a>
                            <span className="shrink-0 text-muted-foreground tabular-nums">{route.hopCount} 跳</span>
                          </li>
                        ))}
                      </ul>
                    )}
                    {hostRoutes.length > 5 && (
                      <p className="text-xs text-muted-foreground">
                        另有 {hostRoutes.length - 5} 条关联线路，可在「线路」页查看全部。
                      </p>
                    )}
                  </div>
                  <div className="rounded-lg border bg-card px-4 py-1">
                    <Accordion type="multiple" className="w-full">
                      <AccordionItem value="identity" className="border-b-0">
                        <AccordionTrigger className="py-2.5 text-xs text-muted-foreground hover:no-underline">技术标识</AccordionTrigger>
                        <AccordionContent>
                          <p className="break-all font-mono text-xs text-muted-foreground">服务器 ID：{host.id}</p>
                        </AccordionContent>
                      </AccordionItem>
                    </Accordion>
                  </div>
                </aside>
              </div>
            </TabsContent>
            <TabsContent value="cores" className="space-y-4">
              {coreList}
            </TabsContent>
            <TabsContent value="records" className="space-y-4">
              <NodeObservation host={host} instances={data.instances} />
            </TabsContent>
            <TabsContent value="diagnostics" className="space-y-6">
              <NetworkMonitor key={host.id} host={host} />
              <DiagnosticsPanel host={host} instances={data.instances} />
            </TabsContent>
          </Tabs>
          {enrollmentOpen && <Enrollment key={host.id} host={host} scopeIssue={readHostScopeIssue()} readScopeIssue={readHostScopeIssue} onClose={() => {setEnrollmentOpen(false);client.invalidateQueries({queryKey:["host-agent",host.id]});}} />}
        </section>
      )}
      </div>
      <InventoryEditor
        entity={entity}
        inventory={data}
        presentation={lastEditorPresentation.current}
        scopeIssue={scopeIssue || editorScopeIssue || undefined}
        readScopeIssue={() => readScopeIssue(inventoryTaskScope(entity)) || editorScopeIssue}
        onClose={() => setEntity(null)}
        onClosed={() => {
          if (!focusAfterSave.current) return;
          focusAfterSave.current = false;
          const target = section === "cores" && instance ? coreHeading.current : workspaceHeading.current;
          const focused = document.activeElement;
          if (target?.isConnected && (!focused || focused === document.body || focused.closest('[data-task-overlay][data-state="closed"]')))
            target.focus({ preventScroll: true });
        }}
        onHostCreated={(created) => {
          setCreatedHosts((current) => [...current.filter((saved) => saved.id !== created.id), created]);
          hostResumeAction.current = "add-core";
          replaceView(serverWorkspaceHash(created.id), () => { focusAfterSave.current = true; show(created, null); });
        }}
        onEndpointSaved={(saved) => {
          // The first-listener tip changes to the next task after save. Its
          // trigger can unmount, so return focus to the stable overview title.
          if (section === "overview") focusAfterSave.current = true;
          if (!saved.portForward && !saved.tun && saved.connection.protocol !== "cloudflared") {
            setRelayEndpoint({ id: saved.id, name: saved.name });
          }
          setSavedListeners((current) => [...current.filter((entry) => entry.id !== saved.id), {
            id: saved.id, instanceId: saved.instanceId, name: saved.name,
            connection: { host: saved.connection.host, port: saved.connection.port, protocol: saved.connection.protocol },
            portForward: saved.portForward,
            tun: saved.tun,
          }]);
          if (entity?.endpointCopy && saved.instanceId !== instance?.id) {
            const destination = data?.instances.find((core) => core.id === saved.instanceId);
            const server = data?.hosts.find((item) => item.id === destination?.hostId);
            if (destination && server) {
              replaceView(serverWorkspaceHash(server.id, destination.id, "cores"), () => {
                focusAfterSave.current = true;
                show(server, destination, "cores");
              });
            }
          }
        }}
        onCoreCreated={handleCoreCreated}
      />
      {addServerWizardOpen && (
        <ServerOnboardingWizard
          mode="dialog"
          open={addServerWizardOpen}
          onClose={() => setAddServerWizardOpen(false)}
          onHostRegistered={(created) =>
            handleWizardHostRegistered(created, false)
          }
          onOpenHost={handleWizardOpenHost}
        />
      )}
    </>
  );
}
// Interpret only the reconciler's explicit outcomes. An old observation is not
// evidence that its configuration is still running, even after pointer recovery.
function instanceApplyFeedback(data: AgentState) {
  const state = data.state;
  if (!state) return null;
  const failedPhase = [
    "validation_failed",
    "apply_failed",
    "unknown",
    "blocked",
  ].includes(state.phase);
  const inFlight = [
    "accepted",
    "native_validated",
    "applying",
    "applied_unobserved",
  ].includes(state.phase);
  if (!state.code && !failedPhase && (!state.recoveryRequired || inFlight))
    return null;
  if (
    !state.recoveryRequired &&
    ["artifact_installed", "local_session_stopped"].includes(state.code || "")
  )
    return null;

  let title = "实例结果需要检查";
  let explanation = "节点返回了尚未识别的处理结果，无法确认本次配置是否应用。";
  let nextStep =
    "请刷新实例状态并查看实例技术详情，检查节点记录后再决定是否重新检查并应用。";
  if (state.recoveryRequired || state.phase === "unknown") {
    title = "应用结果尚未确认";
    explanation = "尚不能确认本次配置是否应用，也不能确认旧配置仍在运行。";
    nextStep = "请先刷新实例状态并检查节点运行情况；结果明确前不要重复应用。";
  } else if (state.code === "core_installation_failed") {
    title = "核心安装失败";
    explanation = "Agent 未能获取或验证核心安装包。";
    nextStep = "请检查服务器到官方发布源的网络，或提供已验证的离线安装包，然后重试安装。";
  } else if (state.code === "installed_adapter_unavailable") {
    title = "核心安装无法完成";
    explanation = "Agent 无法加载此核心版本。";
    nextStep = "请检查服务器平台与 Agent 版本，再重试安装。";
  } else if (state.phase === "blocked" && state.code === "policy_restricted") {
    title = "节点已执行访问限制";
    explanation = "节点上次校准已确认该实例停止运行，访问限制已执行。";
    nextStep =
      "如需恢复运行，请先检查访问授权，再通过「实例操作」检查并确认新的启动计划。";
  } else if (state.phase === "validation_failed") {
    title = "配置未通过节点检查";
    explanation = "本次配置未通过节点校验，未进入应用步骤。";
    nextStep =
      "请查看实例技术详情并检查节点校验记录，前往「线路」修复配置问题，再重新检查并确认应用。";
  } else if (
    state.phase === "apply_failed" &&
    ["recovered_not_applied", "activation_not_applied"].includes(
      state.code || "",
    )
  ) {
    title = "本次配置未应用";
    explanation =
      state.code === "recovered_not_applied"
        ? "节点检查后确认，本次配置未应用。"
        : "节点确认，本次配置未应用。";
    nextStep =
      "请前往「线路」检查对应线路配置与节点状态，重新检查并确认应用。";
  } else if (
    state.phase === "apply_failed" &&
    state.code === "runtime_not_running"
  ) {
    title = "节点报告核心未运行";
    explanation = "最近一次节点检查未发现该实例的运行进程。";
    nextStep =
      "请检查节点状态与对应「线路」，再通过「实例操作」检查并确认新的启动计划。";
  }
  if (data.phase === "pending-new-generation") {
    return {
      title:
        state.code === "policy_restricted"
          ? "上次节点处理记录"
          : "上次尝试需要处理",
      explanation: `上次记录：${explanation.replaceAll("本次", "上次")}`,
      nextStep:
        "新的配置正在等待节点确认；以上是上次尝试的记录，不代表这次应用失败。请先刷新实例状态，等待本次结果。",
    };
  }
  return { title, explanation, nextStep };
}

export function InstanceObservation({ instanceId }: { instanceId: string }) {
  const [trafficPage, setTrafficPage] = useState(1);
  const [listenerTrafficPage, setListenerTrafficPage] = useState(1);
  const [outboundPage, setOutboundPage] = useState(1);
  const query = useQuery({
    queryKey: ["instance-state", instanceId],
    queryFn: () => request<AgentState>(`/agent/instances/${instanceId}/state`),
    // Terminal observations and failed reads can change without a local mutation.
    // Keep observing while mounted; fetching is not evidence of node liveness.
    refetchInterval: (q) =>
      [
        "queued",
        "accepted",
        "native_validated",
        "applying",
        "applied_unobserved",
        "unknown",
        "pending-new-generation",
      ].includes(q.state.data?.phase || "") ||
      (q.state.data?.serviceIntent?.running &&
        [
          "awaiting_observation",
          "running",
          "recovery_backoff",
          "recovery_queued",
        ].includes(q.state.data.serviceIntent.status))
        ? 5000
        : q.state.data?.state?.xrayTraffic || q.state.data?.state?.singBoxUserTraffic ? 15000
        : 30000,
  });
  const data = query.data;
  const { xrayTraffic, coreTraffic, singBoxUserTraffic, xrayBalancers, singBoxBalancers, ...technicalState } = data?.state ?? {};
  const {
    xrayTrafficLabels, xrayOutboundLabels, coreTrafficListenerLabels,
    singBoxUserTrafficLabels, singBoxListenerTrafficLabels, singBoxOutboundTrafficLabels,
    balancerLabels, balancerTargetLabels,
    ...technicalInstance
  } = data ?? {};
  const sampledTraffic = singBoxUserTraffic ?? xrayTraffic;
  const observedUsers = singBoxUserTraffic ? singBoxUserTraffic.users : xrayTraffic?.totals;
  const userLabels = singBoxUserTraffic ? singBoxUserTrafficLabels : xrayTrafficLabels;
  const outboundLabels = singBoxUserTraffic ? singBoxOutboundTrafficLabels : xrayOutboundLabels;
  const activeListeners = Object.entries(coreTrafficListenerLabels ?? {}).map(([id, name]) => ({
    id, name: name || id, connections: coreTraffic?.connectionsByListener?.[id] ?? 0,
    traffic: coreTraffic?.activeTrafficByListener?.[id],
    sourceAddresses: coreTraffic?.sourceAddressesByListener?.[id] ?? [],
  })).filter(row => row.connections > 0);
  const trafficRows = Object.entries(observedUsers ?? {}).map(([subject, counter]) => ({
    subject, ...counter, ...userLabels?.[subject],
  }));
  const listenerTotals = new Map<string, { id: string; name: string; upload: bigint; download: bigint }>();
  for (const [id, counter] of Object.entries(singBoxUserTraffic?.listeners ?? {})) {
    listenerTotals.set(id, {
      id, name: singBoxListenerTrafficLabels?.[id] || id,
      upload: BigInt(counter.uploadBytes), download: BigInt(counter.downloadBytes),
    });
  }
  for (const row of singBoxUserTraffic ? [] : trafficRows) {
    if (!row.listenerId) continue;
    const total = listenerTotals.get(row.listenerId) ?? { id: row.listenerId, name: row.listenerName || row.listenerId, upload: 0n, download: 0n };
    total.upload += BigInt(row.uploadBytes);
    total.download += BigInt(row.downloadBytes);
    listenerTotals.set(row.listenerId, total);
  }
  const outboundRows = Object.entries(sampledTraffic?.outbounds ?? {}).map(([tag, counter]) => {
    const label = outboundLabels?.[tag];
    const names: Record<string, string> = { direct: "直连", reject: "拒绝", unmatched: "未匹配流量", dns: "上游 DNS" };
    return { tag, ...counter, name: label?.name || (label && names[label.kind]) || tag, listener: label?.listenerName };
  });
  const feedback = data ? instanceApplyFeedback(data) : null;
  return (
    <QueryState
      loading={query.isPending}
      paused={query.isPaused}
      loadingLayout="summary"
      error={data ? null : query.error}
      retry={() => query.refetch()}
    >
      {data && (
        <>
          {(query.isPaused || query.isError) && (
            <Notice tone={query.isError ? "warning" : "info"}>
              {query.isPaused ? "等待网络连接，以下为上次读取的实例记录。"
                : "刷新失败，以下为上次读取的实例记录。"}
              {query.isError && <p>{query.error.message}</p>}
            </Notice>
          )}
          <div className="instance-phase flex flex-wrap items-center justify-between gap-3">
            <div className="space-y-1"><p className="text-xs text-muted-foreground">平台最近记录的实例状态</p><Badge variant="secondary">{data.phase === "blocked" && ["core_installation_failed", "installed_adapter_unavailable"].includes(data.state?.code ?? "") ? "安装失败" : phaseLabel(data.phase)}</Badge></div>
            <ActionButton
              leadingIcon={<ReloadOutlined aria-hidden="true" />}
              aria-label="刷新实例状态"
              keepFocusableWhilePending
              pending={query.isFetching}
              onClick={() => query.refetch()}
              variant="ghost"
              size="sm"
            />
          </div>
          {data.serviceIntent ? (
            <div
              className="space-y-2 border-t pt-4"
              aria-label="持续服务授权"
            >
              <p className="text-sm font-medium">
                {(
                  {
                    awaiting_observation: "持续服务等待节点确认",
                    running: "持续服务已授权",
                    recovery_backoff: "自动恢复等待重试",
                    recovery_queued: "自动恢复已提交",
                    crash_loop_blocked: "自动恢复已暂停",
                    review_required: "持续服务需要重新检查",
                    disabled: "持续服务授权已关闭",
                    superseded: "持续服务授权已被后续操作替代",
                  } as Record<string, string>
                )[data.serviceIntent.status] || "持续服务状态待确认"}
              </p>
              <p className="text-sm text-muted-foreground">
                已用自动恢复次数：{data.serviceIntent.automaticAttempts} / 3
              </p>
              {data.serviceIntent.nextAttemptAt && (
                <p className="text-sm text-muted-foreground">
                  下次尝试：{dateLabel(data.serviceIntent.nextAttemptAt)}
                </p>
              )}
              {["crash_loop_blocked", "review_required"].includes(
                data.serviceIntent.status,
              ) && (
                <p className="text-sm">
                  请检查当前配置、权限与节点状态，再重新检查并明确创建新的持续运行计划。结果未确认时不会自动重放。
                </p>
              )}
              <p className="text-xs text-muted-foreground">
                此处为平台保存的授权记录，不代表核心当前在线；请结合节点上报时间检查运行结果。
              </p>
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">未设置持续服务授权</p>
          )}
          {data.state?.observed && (
            <p className="muted text-sm text-muted-foreground">
              最近节点上报 {dateLabel(data.state.observed.observedAt)}
            </p>
          )}
          {feedback && (
            <Notice
              tone="warning"
              title={feedback.title}
              aria-label="实例处理建议"
              action={
                feedback.nextStep.includes("「线路」") ? (
                  <ActionButton asChild variant="outline" size="sm">
                    <a href="#published-routes">前往「线路」</a>
                  </ActionButton>
                ) : undefined
              }
            >
              {data.state?.errorDetail
                ? <code className="block whitespace-pre-wrap break-all text-xs">{data.state.errorDetail}</code>
                : <p>{feedback.explanation}</p>}
              <p>{feedback.nextStep}</p>
            </Notice>
          )}
          {coreTraffic && (
            <section aria-label="核心流量统计" className="space-y-3 border-t pt-4">
              <h3 className="text-sm font-medium">核心流量统计</h3>
              <>
                <p className="text-sm text-muted-foreground">最近采样 {dateLabel(coreTraffic.observedAt)}</p>
                <dl className="grid grid-cols-2 gap-3 text-sm">
                  <div><dt className="text-muted-foreground">累计上传</dt><dd className="break-words tabular-nums">{BigInt(coreTraffic.uploadBytes).toLocaleString()} B</dd></div>
                  <div><dt className="text-muted-foreground">累计下载</dt><dd className="break-words tabular-nums">{BigInt(coreTraffic.downloadBytes).toLocaleString()} B</dd></div>
                  <div><dt className="text-muted-foreground">采样时活跃连接</dt><dd className="tabular-nums">{coreTraffic.activeConnections.toLocaleString()}</dd></div>
                </dl>
                {activeListeners.length > 0 && (
                  <DataTable
                    rows={activeListeners}
                    rowKey="id"
                    columns={[
                      { title: "监听端点", render: (_, row) => <span className="break-words">{row.name}</span> },
                      { title: "活跃连接", render: (_, row) => <span className="tabular-nums">{row.connections.toLocaleString()}</span> },
                      { title: "活动连接来源 IP", render: (_, row) => <span className="break-all">{row.sourceAddresses.length ? row.sourceAddresses.join("、") : "未提供"}</span> },
                      { title: "活跃连接上传", render: (_, row) => <span className="tabular-nums">{row.traffic ? `${BigInt(row.traffic.uploadBytes).toLocaleString()} B` : "—"}</span> },
                      { title: "活跃连接下载", render: (_, row) => <span className="tabular-nums">{row.traffic ? `${BigInt(row.traffic.downloadBytes).toLocaleString()} B` : "—"}</span> },
                    ]}
                  />
                )}
              </>
            </section>
          )}
          {(xrayBalancers || singBoxBalancers) && (
            <section aria-label="分流组状态" className="space-y-3 border-t pt-4">
              <div className="flex flex-wrap items-baseline justify-between gap-2">
                <h3 className="text-sm font-medium">分流组状态</h3>
                <p className="text-xs text-muted-foreground">核心上报于 {dateLabel((singBoxBalancers ?? xrayBalancers)!.observedAt)}</p>
              </div>
              <div className="grid gap-2 sm:grid-cols-2">
                {Object.entries(singBoxBalancers?.balancers ?? xrayBalancers?.balancers ?? {}).map(([tag, selection]) => {
                  const selected = typeof selection === "string" ? (selection ? [selection] : [])
                    : selection.override ? [selection.override] : selection.selected ?? [];
                  const label = selected.length
                    ? selected.map((target: string) => balancerTargetLabels?.[target] || target).join("、")
                    : "核心未报告首选出口";
                  return (
                    <div key={tag} className="min-w-0 rounded-md bg-muted/50 px-3 py-2">
                      <p className="truncate text-sm font-medium">{balancerLabels?.[tag] || tag}</p>
                      <p className="break-words text-sm text-muted-foreground">{label}</p>
                    </div>
                  );
                })}
              </div>
            </section>
          )}
          {sampledTraffic && (
            <Accordion type="single" collapsible>
              <AccordionItem value="user-traffic">
                <AccordionTrigger>用户流量统计</AccordionTrigger>
                <AccordionContent className="space-y-3">
                  <p className="text-sm text-muted-foreground">最近采样 {dateLabel(sampledTraffic.observedAt)}</p>
                  {xrayTraffic?.onlineObservedAt && <p className="text-sm text-muted-foreground">在线地址更新于 {dateLabel(xrayTraffic.onlineObservedAt)}；地址来自核心上报，不代表设备身份</p>}
                  <DataTable
                    rows={trafficRows}
                    rowKey="subject"
                    page={trafficPage}
                    onPageChange={setTrafficPage}
                    empty="暂无流量记录"
                    columns={[
                      { title: "账号", render: (_, row) => (
                        <span className="break-all" title={row.accountName ? row.subject : undefined}>{row.accountName || row.subject}</span>
                      ) },
                      { title: "监听端点", render: (_, row) => <span className="break-words">{row.listenerName || "—"}</span> },
                      ...(xrayTraffic ? [{ title: "在线地址", render: (_: unknown, row: (typeof trafficRows)[number]) => {
                        const addresses = xrayTraffic.onlineUsers?.[row.subject] ?? [];
                        return <span className="break-all">{addresses.length ? addresses.map(item => item.ip).join("、") : xrayTraffic.onlineObservedAt ? "无" : "未提供"}</span>;
                      } }] : []),
                      { title: "累计上传", render: (_, row) => <span className="tabular-nums">{BigInt(row.uploadBytes).toLocaleString()} B</span> },
                      { title: "累计下载", render: (_, row) => <span className="tabular-nums">{BigInt(row.downloadBytes).toLocaleString()} B</span> },
                    ]}
                  />
                </AccordionContent>
              </AccordionItem>
              {sampledTraffic && listenerTotals.size > 0 && (
                <AccordionItem value="listener-user-traffic">
                  <AccordionTrigger>{singBoxUserTraffic ? "监听流量统计" : "按监听汇总用户流量"}</AccordionTrigger>
                  <AccordionContent className="space-y-3">
                    <p className="text-sm text-muted-foreground">最近采样 {dateLabel(sampledTraffic.observedAt)}</p>
                    {!singBoxUserTraffic && trafficRows.some(row => !row.listenerId) && <p className="text-sm text-muted-foreground">部分记录无法关联监听，可在用户流量统计中查看</p>}
                    <DataTable
                      rows={[...listenerTotals.values()]}
                      rowKey="id"
                      page={listenerTrafficPage}
                      onPageChange={setListenerTrafficPage}
                      columns={[
                        { title: "监听端点", render: (_, row) => <span className="break-words">{row.name}</span> },
                        { title: "累计上传", render: (_, row) => <span className="tabular-nums">{row.upload.toLocaleString()} B</span> },
                        { title: "累计下载", render: (_, row) => <span className="tabular-nums">{row.download.toLocaleString()} B</span> },
                      ]}
                    />
                  </AccordionContent>
                </AccordionItem>
              )}
              {sampledTraffic && outboundRows.length > 0 && (
                <AccordionItem value="outbound-traffic">
                  <AccordionTrigger>出口流量统计</AccordionTrigger>
                  <AccordionContent className="space-y-3">
<p className="text-sm text-muted-foreground">最近采样 {dateLabel(sampledTraffic.observedAt)}（仅限当前配置）</p>
                    <DataTable
                      rows={outboundRows}
                      rowKey="tag"
                      page={outboundPage}
                      onPageChange={setOutboundPage}
                      columns={[
                        { title: "出口", render: (_, row) => <span className="break-all" title={row.name !== row.tag ? row.tag : undefined}>{row.name}</span> },
                        { title: "监听端点", render: (_, row) => <span className="break-words">{row.listener || "—"}</span> },
                        { title: "累计上传", render: (_, row) => <span className="tabular-nums">{BigInt(row.uploadBytes).toLocaleString()} B</span> },
                        { title: "累计下载", render: (_, row) => <span className="tabular-nums">{BigInt(row.downloadBytes).toLocaleString()} B</span> },
                      ]}
                    />
                  </AccordionContent>
                </AccordionItem>
              )}
            </Accordion>
          )}
          <Accordion type="multiple" defaultValue={[]} className="w-full">
            {[
              {
                key: "details",
                label: "\u5B9E\u4F8B\u6280\u672F\u8BE6\u60C5",
                children: (
                  <CodePreview content={JSON.stringify({ ...technicalInstance, state: data.state ? technicalState : undefined }, null, 2)} />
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
        </>
      )}
    </QueryState>
  );
}
function InstanceDetail({
  activeTab,
  onTabChange,
  onSettledTabChange,
  returnLabel,
  onOpenHost,
  onOpenMovedCore,
  onBackToList,
  host,
  scopeIssue,
  readScopeIssue,
  onClose,
  onEditCore,
  onCopyCore,
  headingRef,
  instance,
  inventory,
  savedListeners,
  inventoryReadState,
  inventoryError,
  onRefreshInventory,
  relayEndpoint,
  onDismissRelayEndpoint,
  editError,
  onEditEndpoint,
  onHostCreated,
  onCoreCreated,
  onEndpointSaved,
}: {
  activeTab: "overview" | "settings" | "diagnostics" | "logs";
  onTabChange: (tab: "overview" | "settings" | "diagnostics" | "logs") => void;
  onSettledTabChange: (tab: "overview" | "settings" | "diagnostics" | "logs") => void;
  returnLabel: string;
  onOpenHost: () => void;
  onOpenMovedCore: (instance: CoreInstance) => void;
  onBackToList: () => void;
  host: HostRecord;
  scopeIssue: string | null;
  readScopeIssue: () => string | null;
  onClose: () => void;
  onEditCore: () => void;
  onCopyCore: () => void;
  headingRef: RefObject<HTMLHeadingElement | null>;
  instance: CoreInstance | null;
  inventory?: Infrastructure;
  savedListeners: ManagedEndpoint[];
  inventoryReadState: "paused" | "error" | "ready";
  inventoryError: Error | null;
  onRefreshInventory: () => void;
  relayEndpoint: { id: string; name: string } | null;
  onDismissRelayEndpoint: () => void;
  editError: Error | null;
  onEditEndpoint: (endpoint: ManagedEndpoint | null, copy?: boolean) => void;
  onHostCreated: (host: HostRecord) => void;
  onCoreCreated: (instance: CoreInstance) => void;
  onEndpointSaved: (endpoint: ManagedEndpoint) => void;
}) {
  const retained = savedListeners.filter((saved) => saved.instanceId === instance?.id);
  const endpoints = inventory?.endpoints.filter((endpoint) => endpoint.instanceId === instance?.id);
  const latestInstanceRef = useRef(instance);
  latestInstanceRef.current = instance;
  const instanceFingerprint = instance ? JSON.stringify(instance) : "";
  const inlineCoreEntity = useMemo<InventoryEditTask | null>(() => {
    const current = latestInstanceRef.current;
    if (!current || activeTab !== "settings") return null;
    return {
      kind: "core-instances",
      value: current,
      id: current.id,
      hostId: current.hostId,
    };
  }, [activeTab, instanceFingerprint]);
  return (
    <section role="region" aria-label={instance ? `${inventory?.hosts.find((h) => h.id === instance.hostId)?.name || instance.hostId}的${coreName(instance)}` : undefined} className="core-workspace min-w-0 space-y-6">
      {instance && (
        <>
          <header className="space-y-3 border-b pb-4">
            <ActionButton size="sm" leadingIcon={<ArrowLeft className="size-3.5" aria-hidden="true" />} onClick={onClose} variant="ghost" className="-ml-2 h-7 px-2 text-xs text-muted-foreground hover:text-foreground">
              {returnLabel}
            </ActionButton>
            <div className="flex min-w-0 flex-wrap items-center justify-between gap-3">
              <div className="min-w-0 space-y-1.5">
                <h1 ref={headingRef} tabIndex={-1} className="break-words text-2xl font-semibold tracking-tight outline-none focus-visible:ring-2 focus-visible:ring-ring">{coreName(instance)}</h1>
                <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                  <button
                    type="button"
                    disabled={!!scopeIssue && !inventory?.hosts.some((candidate) => candidate.id === host.id)}
                    onClick={onOpenHost}
                    className="inline-flex min-h-7 items-center gap-1.5 rounded-md border bg-muted/50 px-2 py-0.5 text-xs font-medium text-foreground transition-colors hover:bg-muted hover:text-primary disabled:pointer-events-none disabled:opacity-50 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    <CloudServerOutlined className="size-3 text-muted-foreground" aria-hidden="true" />
                    <span>{host.name}</span>
                  </button>
                  <span className="break-all rounded bg-muted px-1.5 py-0.5 font-mono text-[11px] text-muted-foreground">{instance.adapterId.replace(/^routeweaver\//, "")}</span>
                  <Badge variant="outline" className="max-w-full break-all font-mono text-[11px]">{instance.version}</Badge>
                  <span className="sr-only">核心配置已保存</span>
                </div>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                {activeTab !== "settings" && (
                  <ActionButton size="sm" leadingIcon={<EditOutlined aria-hidden="true" />} onClick={onEditCore} disabled={!!scopeIssue} variant="outline">编辑核心</ActionButton>
                )}
                <ActionButton size="sm" onClick={onCopyCore} disabled={!!scopeIssue} variant="outline">复制核心设置</ActionButton>
              </div>
            </div>
          </header>
          {inventoryReadState !== "ready" && (
            <Notice tone={inventoryReadState === "error" ? "warning" : "info"}>
              {inventoryReadState === "paused"
                ? "等待网络连接，服务器清单尚未刷新。"
                : "服务器清单刷新失败，以下保留已有记录与刚保存的配置。"}
              {inventoryReadState === "error" && <p>{inventoryError?.message}</p>}
              <ActionButton onClick={onRefreshInventory} variant="outline" size="sm">刷新服务器清单</ActionButton>
            </Notice>
          )}
          {relayEndpoint && (
            <Notice
              tone="success"
              title={`监听端点「${relayEndpoint.name}」已保存`}
              action={
                <div className="flex flex-wrap gap-2">
                  <ActionButton asChild variant="outline" size="sm">
                    <a href={`#published-routes?entryEndpoint=${encodeURIComponent(relayEndpoint.id)}`}>
                      继续开通单机公开线路
                    </a>
                  </ActionButton>
                  <ActionButton variant="ghost" size="sm" onClick={onDismissRelayEndpoint}>
                    关闭
                  </ActionButton>
                </div>
              }
            />
          )}
          {scopeIssue && (
            <Notice tone="warning" title="服务器与核心归属已变更">
              <p>{scopeIssue}</p>
              <div className="flex flex-wrap gap-2">
                {inventory?.instances.some((value) => value.id === instance.id && value.hostId !== host.id) && (
                  <ActionButton
                    variant="outline"
                    size="sm"
                    onClick={() => {
                      const current = inventory.instances.find((value) => value.id === instance.id);
                      if (current) onOpenMovedCore(current);
                    }}
                  >
                    打开核心所在服务器
                  </ActionButton>
                )}
                {returnLabel !== "返回服务器清单" && (
                  <ActionButton variant="outline" size="sm" onClick={onBackToList}>
                    返回服务器清单
                  </ActionButton>
                )}
              </div>
            </Notice>
          )}
          <ErrorNotice error={editError} />
          <Tabs
            value={activeTab}
            onValueChange={(next) => onTabChange(next as "overview" | "settings" | "diagnostics" | "logs")}
            className="min-w-0 gap-5"
          >
            <div className="border-b">
              <ScrollableTabsList aria-label="核心详情" variant="line" className="gap-5 px-0">
                <TabsTrigger value="overview">监听与运行</TabsTrigger>
                <TabsTrigger value="settings" disabled={!!scopeIssue}>核心设置</TabsTrigger>
                <TabsTrigger value="diagnostics">核心诊断</TabsTrigger>
                <TabsTrigger value="logs">日志原文</TabsTrigger>
              </ScrollableTabsList>
            </div>
            <TabsContent value="overview" className="mt-0 space-y-4">
              <div className="@container/core-layout min-w-0">
                <div className="grid min-w-0 items-start gap-4 @min-[60rem]/core-layout:grid-cols-[minmax(0,1.2fr)_minmax(0,1fr)]">
                  <div className="min-w-0 space-y-4">
                    <Section
                      title="监听端点"
                      extra={
                        <ActionButton
                          disabled={!!scopeIssue}
                          onClick={() => onEditEndpoint(null)}
                          variant={endpoints?.length ? "outline" : "default"}
                        >
                          添加监听端点
                        </ActionButton>
                      }
                    >
                      {(retained.length > 0 || inventoryReadState !== "ready") && (
                        <Notice tone={inventoryReadState === "error" ? "warning" : "info"}>
                          {inventoryReadState === "error"
                            ? retained.length ? "清单刷新失败，以下保留刚保存的监听端点。" : "清单刷新失败，以下为上次读取的监听端点。"
                            : inventoryReadState === "paused"
                              ? "等待网络连接，监听端点清单尚未刷新。"
                              : "监听端点已保存，清单尚未包含这次更新。"}
                          {inventoryReadState === "error" && <p>{inventoryError?.message}</p>}
                          <ActionButton onClick={onRefreshInventory} variant="outline" size="sm">刷新监听端点清单</ActionButton>
                        </Notice>
                      )}
                      {endpoints?.length === 0 && retained.length === 0 && inventoryReadState === "ready" && (
                        <EmptyState
                          icon={<KeyOutlined aria-hidden="true" />}
                          title="此核心尚未配置监听端点。"
                          description="配置入站协议与监听地址后，即可在「线路」中组合与下发。"
                        />
                      )}
                      {!!endpoints?.length && <div className="-mx-5 divide-y border-y sm:-mx-6">
                      {endpoints.map((endpoint) => (
                        <div className="flex flex-wrap items-center justify-between gap-3 px-5 py-3.5 sm:px-6" key={endpoint.id}>
                          <div className="min-w-0 space-y-1.5">
                            <h3 className="break-words text-sm font-semibold text-foreground">{endpoint.name}</h3>
                            {endpoint.connection.protocol === "cloudflared" ? (
                              <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                                <Badge variant="secondary" className="h-5 px-1.5 font-normal">Cloudflare Tunnel</Badge>
                                <Badge variant="outline" className="font-normal">隧道连接状态未知</Badge>
                              </div>
                            ) : endpoint.portForward ? (
                              <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                                <span className="break-all font-mono text-foreground">{endpoint.connection.host}:{endpoint.connection.port}</span>
                                <span>固定目标转发至 {endpoint.portForward.host} 端口 {endpoint.portForward.port}</span>
                              </div>
                            ) : (
                              <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                                <Badge variant="secondary" className="h-5 px-1.5 font-mono text-[11px]">
                                  {endpoint.tun ? "TUN" : endpoint.connection.protocol}
                                </Badge>
                                <span className="break-all font-mono">
                                  {endpoint.tun?.interfaceName ?? `${endpoint.connection.host}:${endpoint.connection.port}`}
                                </span>
                                {endpointBoundRouteList(endpoint).slice(0, 2).map((bound) => (
                                  <a
                                    key={bound.id}
                                    href="#published-routes"
                                    aria-label={`查看线路 ${bound.name}`}
                                    className="inline-flex items-center gap-1 rounded bg-primary/10 px-1.5 py-0.5 text-[11px] font-medium text-primary hover:underline"
                                  >
                                    线路：{bound.name}
                                  </a>
                                ))}
                                {endpointBoundRouteList(endpoint).length > 2 && (
                                  <span className="text-[11px] text-muted-foreground">
                                    +{endpointBoundRouteList(endpoint).length - 2} 条线路
                                  </span>
                                )}
                              </div>
                            )}
                          </div>
                          <div className="flex flex-wrap gap-2">
                            {(!endpoint.boundRoute || endpoint.authentication === "principals") &&
                              !scopeIssue &&
                              !endpoint.portForward &&
                              !endpoint.tun &&
                              endpoint.connection.protocol !== "cloudflared" && (
                                <ActionButton asChild variant="outline" size="sm">
                                  <a
                                    href={`#published-routes?entryEndpoint=${encodeURIComponent(endpoint.id)}`}
                                    aria-label={`用 ${endpoint.name} 创建线路`}
                                  >
                                    创建线路
                                  </a>
                                </ActionButton>
                              )}
                            <ActionButton
                              disabled={!!scopeIssue}
                              aria-label={`编辑监听端点 ${endpoint.name}`}
                              onClick={() => onEditEndpoint(endpoint)}
                              variant="outline"
                              size="sm"
                            >
                              编辑
                            </ActionButton>
                            {endpoint.connection.protocol !== "cloudflared" && (
                              <ActionButton variant="ghost" disabled={!!scopeIssue}
                                size="sm"
                                aria-label={`复制监听端点 ${endpoint.name}`}
                                onClick={() => onEditEndpoint(endpoint, true)}>
                                复制
                              </ActionButton>
                            )}
                          </div>
                        </div>
                      ))}
                      </div>}
                      {endpoints && endpoints.length > 0 && (
                        <p className="mt-3 text-xs text-muted-foreground">
                          保存端点不会立即重启节点；在「线路」中确认应用后自动编译下发。
                        </p>
                      )}
                    </Section>
                    <CoreMaterializedOutboundsSection
                      key={instance.id}
                      instance={instance}
                      disabled={!!scopeIssue}
                    />
                  </div>
                  <div className="min-w-0 space-y-4">
                    <Section title="核心运行状态">
                      <InstanceObservation instanceId={instance.id} />
                    </Section>
                  </div>
                </div>
              </div>
            </TabsContent>
            <TabsContent value="settings" className="mt-0">
              {inlineCoreEntity && (
                <InventoryEditor
                  entity={inlineCoreEntity}
                  inventory={inventory}
                  presentation="inline"
                  scopeIssue={scopeIssue || undefined}
                  readScopeIssue={readScopeIssue}
                  onClose={() => onSettledTabChange("overview")}
                  onSaved={() => onSettledTabChange("overview")}
                  onHostCreated={onHostCreated}
                  onCoreCreated={onCoreCreated}
                  onEndpointSaved={onEndpointSaved}
                />
              )}
            </TabsContent>
            <TabsContent value="diagnostics" className="mt-0">
              <CoreDiagnosticsPanel host={host} instances={[instance]} />
            </TabsContent>
            <TabsContent value="logs" className="mt-0">
              <RawCoreLogsPanel host={host} instances={[instance]} />
            </TabsContent>
          </Tabs>
        </>
      )}
    </section>
  );
}
function Enrollment({
  host,
  scopeIssue,
  readScopeIssue,
  onClose,
}: {
  host: HostRecord;
  scopeIssue: string | null;
  readScopeIssue: () => string | null;
  onClose: () => void;
}) {
  const observation = useQuery({
    queryKey: ["node-observation", host.id],
    queryFn: () => request<{ config: { observerInstanceId?: string } }>(`/admin/nodes/${encodeURIComponent(host.id)}/observability`),
  });
  const tokenId = useId();
  const [form] = useForm();
  const [dateOpen, setDateOpen] = useState(false);
  const [datePending, setDatePending] = useState(false);
  const [result, setResult] = useState<{
    scope: {
      nodeId: string;
      enrollmentEpoch: string;
    };
    token: string;
  } | null>(null);
  const active = useRef(true);
  const submitting = useRef(false);
  useLayoutEffect(() => {
    active.current = true;
    form.setFieldsValue({
      expiresAt: new Date(Date.now() + 7 * 86400000).toISOString(),
    });
    return () => {
      active.current = false;
    };
  }, [form]);
  const mutation = useMutation({
    mutationFn: async (values: {
      expiresAt: string;
      nodeId: string;
    }) => {
      if (!active.current) return;
      const issue = readScopeIssue();
      if (issue) throw new Error(issue);
      const issued = await post<NonNullable<typeof result>>(
        "/agent/hosts/enrollments",
        values,
      );
      // Token material belongs only to this mounted task, never the mutation
      // cache or a later task opened for the same instance.
      if (active.current) setResult(issued);
    },
    retry: false,
    networkMode: "always",
    gcTime: 0,
    onSettled: () => {
      if (active.current) submitting.current = false;
    },
  });
  useUnsavedChanges(
    mutation.isPending || !!result,
    mutation.isPending
      ? "接入凭据正在创建。离开不会取消操作，旧凭据可能已失效；新令牌返回后将无法在此页查看。"
      : "离开将清除此页显示的接入令牌，请先保存到对应服务器。旧凭据已失效。",
  );
  const close = () => {
    if (!active.current || submitting.current) return;
    active.current = false;
    onClose();
  };
  return (
    <TaskDialog
      bodyProps={{ className: "space-y-5" }}
      title="接入服务器 Agent"
      size="lg"
      open
      pending={mutation.isPending}
      footer={null}
      onOpenChange={(next) => {
        if (!next) close();
      }}
    >
      {scopeIssue && <Notice tone="warning" title="接入范围需要重新选择">
        <p>{scopeIssue}</p>
        {result && <p>此处保留的是原接入范围的令牌，不要将它用于新的服务器。</p>}
      </Notice>}
      {result ? (
        <>
          <Notice tone="success" title="接入凭据已创建">
            {
              "每台服务器只需接入一次 Agent，后续添加核心无需重新接入"
            }
          </Notice>
          <AgentDeploymentGuide
            hostId={host.id}
            scope={result.scope}
            token={result.token}
            tokenId={tokenId}
          />
          <div className="space-y-3 border-t pt-4">
            <p className="text-sm text-muted-foreground">关闭后将清除此页显示的令牌，请先保存到对应服务器。</p>
            <ActionButton onClick={close} variant="default">关闭</ActionButton>
          </div>
        </>
      ) : (
        <AppForm<{ expiresAt: string }>
          form={form}
          disabled={mutation.isPending}
          onFinish={(v) => {
            if (
              !active.current || submitting.current || result ||
              dateOpen || datePending || readScopeIssue()
            ) return;
            submitting.current = true;
            mutation.mutate({
              expiresAt: v.expiresAt,
              nodeId: host.id,
            });
          }}
        >
          <ErrorNotice error={mutation.error} />
          <p className="muted text-sm text-muted-foreground mb-5">
            Agent 将管理这台服务器上的所有核心。重新接入会使旧 Agent 凭据失效。
          </p>
          {observation.data?.config?.observerInstanceId && <Notice tone="warning">
            接入后将由服务器 Agent 统一采集资源数据，原资源历史与网卡用量基线会重新开始记录
          </Notice>}
          <AppField
            name="expiresAt"
            label="凭据到期时间"
            rules={[{ required: true }]}
          >
            <PolicyDateInput
              allowClear={false}
              onOpenChange={setDateOpen}
              onPendingChange={setDatePending}
            />
          </AppField>
          <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4 mt-6">
            <ActionButton
              onClick={close}
              disabled={mutation.isPending}
              variant="outline"
            >
              取消
            </ActionButton>
            <ActionButton
              type="submit"
              disabled={dateOpen || datePending || !!scopeIssue}
              pending={mutation.isPending}
              variant="default"
            >
              创建接入凭据
            </ActionButton>
          </div>
        </AppForm>
      )}
    </TaskDialog>
  );
}





