import { EmptyState } from "./components";
import { ResourceToolbar, SearchField, QuickFilters } from "@/ui-patterns/resource-toolbar";
import { ItemCount } from "@/ui-patterns/item-count";
import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import { Metadata } from "./ui-patterns/metadata";
import type { DataTableProps, DataTableHandle } from "./DataTable";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { TaskDialog, TaskPage, TaskSheet } from "@/ui-patterns/task-overlays";
import {
  Accordion,
  AccordionItem,
  AccordionTrigger,
  AccordionContent,
} from "@/components/ui/accordion";
import { Tabs, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import { Checkbox } from "@/components/ui/checkbox";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Notice } from "@/ui-patterns/notice";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { Badge } from "@/components/ui/badge";
import { ActionButton } from "@/ui-patterns/actions";
import { toast } from "sonner";
import { BookOpen, Pencil, Plus, RotateCw, Trash2 } from "lucide-react";
import { revealFocusedPolicyModalControl as revealFocusedModalAction } from "./drawer-control-visibility";
import { DataTable, TableRowActions } from "./DataTable";
import { useUnsavedChanges } from "./navigation";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { invalidateOutputInputs } from "./output-comparison";
import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  useMutation,
  useQuery,
  useQueryClient,
  type UseQueryResult,
} from "@tanstack/react-query";
import { APIError, deleteRecord, list, post, put, saveRecord } from "./api";
import type {
  ActionRef,
  Artifact,
  Collection,
  Group,
  Rule,
  Profile,
  RuleResource,
  Runtime,
  StickyOptions,
  PlatformEntry,
  TemplateRoutingReview,
  FrozenRoutingIntent,
} from "./types";
import {
  CodePreview,
  ErrorNotice,
  PageHeader,
  QueryState,
  Section,
} from "./components";
import { dateLabel, emptyProfile, newID, redact } from "./model";
import {
  FrozenRoutingComparison,
  RoutingSummaryView,
  hasCompleteFrozenRoutingIntent,
} from "./RoutingSummary";
type Kind = "processing-preset" | "client-profile";
interface Spec {
  stickyOptions?: StickyOptions;
  steps?: unknown[];
  endpointSlots?: {
    id: string;
    name: string;
  }[];
  resourceSlots?: {
    id: string;
    name: string;
  }[];
  groups?: Group[];
  rules?: Rule[];
  defaultAction?: ActionRef;
  runtime?: Runtime;
}
type TemplateVisibility = "public" | "private";
interface Template {
  id: string;
  name: string;
  kind: Kind;
  visibility?: TemplateVisibility;
  version: number;
  spec: Spec;
  publishedAt?: string;
}
interface SlotBindings {
  endpoints?: Record<string, string>;
  resources?: Record<string, string>;
  stickyOptions?: StickyOptions;
}
interface Binding {
  bindings?: SlotBindings;
  id: string;
  templateId: string;
  targetKind: string;
  targetId: string;
  mode: "copy" | "pinned" | "follow";
  appliedVersion: number;
  updatedAt: string;
}
interface UpdatePreview {
  review?: TemplateRoutingReview;
  candidateVersion: number;
  currentVersion: number;
  compatible: boolean;
  hasUpdate: boolean;
  diagnostics: string[];
  changes: string[];
  preservedLocalEdits: string[];
  nativeChecked: boolean;
  previewDigest?: string;
  artifacts?: Artifact[];
}
const changeCategoryLabels: Record<string, string> = {
  rules: "分流规则已更改",
  defaultAction: "默认去向已更改",
  groups: "策略组设置已更改",
  runtime: "运行设置已更改",
  steps: "节点处理步骤已更改",
};
// Translate only the merge report's known grammar; do not infer extra edits.
function preservedItem(
  path: string,
  current?: FrozenRoutingIntent,
): {
  label: string;
  id?: string;
} | null {
  const fields: Record<string, string> = {
    defaultAction: "默认去向",
    stickyOptions: "粘性策略设置",
    "runtime.mixedPort": "监听端口",
    "runtime.sniff": "流量识别",
    "runtime.dns": "DNS 设置",
    "runtime.tun": "TUN 设置",
  };
  if (Object.hasOwn(fields, path)) return { label: fields[path] };
  const item =
    /^(rules|groups|steps)\/([a-zA-Z0-9][a-zA-Z0-9_-]{0,63})( \(deleted\))?$/.exec(
      path,
    );
  if (!item) return null;
  const objects: Record<string, string> = {
    rules: "规则",
    groups: "策略组",
    steps: "处理步骤",
  };
  const object = objects[item[1]];
  if (item[1] === "rules" && !item[3] && current?.kind === "portable") {
    const index = current.rules?.findIndex((rule) => rule.id === item[2]) ?? -1;
    if (index >= 0)
      return { label: `当前第${index + 1}条规则的修改`, id: item[2] };
  }
  return {
    label: item[3] ? `保持删除的${object}` : `${object}修改`,
    id: item[2],
  };
}
function TemplateUpdateChanges({
  preview,
  profile,
}: {
  preview: UpdatePreview;
  profile: boolean;
}) {
  const review =
    preview.review?.version === 1 && preview.review.scope === "profile-routing"
      ? preview.review
      : undefined;
  const current =
    review?.current.state === "available" && review.current.intent.version === 1
      ? review.current.intent
      : undefined;
  const candidate =
    review?.candidate.state === "available" &&
    review.candidate.intent.version === 1
      ? review.candidate.intent
      : undefined;
  const comparable = profile && !!current && !!candidate;
  const portableComparison =
    comparable &&
    hasCompleteFrozenRoutingIntent(current) &&
    hasCompleteFrozenRoutingIntent(candidate);
  const categories = preview.changes.filter(
    (path) => !portableComparison || !["rules", "defaultAction"].includes(path),
  );
  const preserved = preview.preservedLocalEdits.map((path) =>
    preservedItem(path, current),
  );
  const omitted = preserved.filter((item) => !item).length;
  return (
    <>
      <Section title="将改变的内容">
        {comparable ? (
          <FrozenRoutingComparison
            publishedIntent={current}
            candidateIntent={candidate}
            decisionReview
            labels={{ before: "当前草稿", after: "更新后" }}
          />
        ) : profile ? (
          <>
            <p>
              {review?.current.state === "unavailable" &&
              review.current.reason === "render-failed"
                ? "当前草稿无法生成分流摘要，无法逐条比较。"
                : review
                  ? "部分分流摘要未提供，无法逐条比较。"
                  : "此检查未提供逐条比较。"}
            </p>
            {candidate && (
              <div>
                <h4>更新后</h4>
                <RoutingSummaryView intent={candidate} />
              </div>
            )}
          </>
        ) : null}
        {categories.map((path) => (
          <p key={path}>
            {Object.hasOwn(changeCategoryLabels, path)
              ? changeCategoryLabels[path]
              : "其他草稿设置已更改"}
          </p>
        ))}
        {!comparable && !categories.length && (
          <p className="muted text-sm text-muted-foreground">
            未报告变更类别。
          </p>
        )}
      </Section>
      {!!preserved.length && (
        <Section title="本次更新保留的已知修改">
          <ul className="space-y-3 text-sm">
            {preserved.map(
              (item, index) =>
                item && (
                  <li key={index}>
                    <span>{item.label}</span>
                    {item.id && (
                      <details>
                        <summary>查看标识</summary>
                        <p className="mt-2 font-mono text-xs text-muted-foreground wrap-anywhere">
                          {item.id}
                        </p>
                      </details>
                    )}
                  </li>
                ),
            )}
          </ul>
          {!!omitted && <p>另有 {omitted} 项保留记录未展示。</p>}
        </Section>
      )}
    </>
  );
}
function pruneBindings(spec: Spec, bindings: SlotBindings = {}): SlotBindings {
  const keep = (
    slots: {
      id: string;
    }[] = [],
    values: Record<string, string> = {},
  ) =>
    Object.fromEntries(
      slots
        .filter((slot) => !!values[slot.id])
        .map((slot) => [slot.id, values[slot.id]]),
    );
  return {
    endpoints: keep(spec.endpointSlots, bindings.endpoints),
    resources: keep(spec.resourceSlots, bindings.resources),
    ...(spec.stickyOptions && bindings.stickyOptions
      ? { stickyOptions: bindings.stickyOptions }
      : {}),
  };
}
const kindLabel = (kind: Kind) =>
  kind === "processing-preset" ? "节点处理预设" : kind === "client-profile" ? "客户端配置模板" : kind;
const modeLabel = { copy: "独立副本", pinned: "固定版本", follow: "跟随版本" };
// Own this table's lifecycle: the mine tab mounts lazily, independently of the page.
function TemplateBindingsTable(props: DataTableProps<Binding>) {
  const table = useRef<DataTableHandle>(null);
  useLayoutEffect(() => {
    const root = table.current?.nativeElement;
    const viewport = root?.querySelector<HTMLElement>(
      '[data-slot="table-container"]',
    );
    const content = viewport?.querySelector("table");
    if (!root || !viewport || !content || typeof ResizeObserver === "undefined")
      return;
    let connected = true;
    let width = viewport.clientWidth;
    let contentWidth = content.getBoundingClientRect().width;
    const observer = new ResizeObserver(() => {
      if (
        !connected ||
        table.current?.nativeElement !== root ||
        !root.isConnected ||
        !viewport.isConnected ||
        !root.contains(viewport) ||
        viewport.querySelector("table") !== content
      )
        return;
      const nextWidth = viewport.clientWidth;
      const nextContentWidth = content.getBoundingClientRect().width;
      if (nextWidth === width && nextContentWidth === contentWidth) return;
      width = nextWidth;
      contentWidth = nextContentWidth;
      if (width <= 0) return;
      const focused = document.activeElement;
      if (
        !(focused instanceof HTMLElement) ||
        !viewport.contains(focused) ||
        !focused.matches(".template-binding-action button")
      )
        return;
      const context = focused.closest<HTMLElement>(".table-row-actions");
      if (!context) return;
      const actionBounds = focused.getBoundingClientRect();
      const contextBounds = context.getBoundingClientRect();
      if (actionBounds.width <= 0) return;
      const bounds = viewport.getBoundingClientRect();
      const style = window.getComputedStyle(focused);
      const outline =
        style.outlineStyle === "none" || style.outlineStyle === "hidden"
          ? 0
          : (Number.parseFloat(style.outlineWidth) || 0) +
            Math.max(0, Number.parseFloat(style.outlineOffset) || 0);
      const margin = Math.max(2, outline);
      const left = bounds.left + margin;
      const right = bounds.right - margin;
      const contextLeft = Math.min(contextBounds.left, actionBounds.left);
      const contextRight = Math.max(contextBounds.right, actionBounds.right);
      const delta =
        contextRight > right
          ? contextRight - right
          : contextLeft < left
            ? contextLeft - left
            : 0;
      const scrollLeft = Math.max(
        0,
        Math.min(viewport.scrollWidth - width, viewport.scrollLeft + delta),
      );
      // Preserve the active element and vertical position; move only enough to
      // keep the repeated target/template and actual outline visible together.
      if (scrollLeft !== viewport.scrollLeft) viewport.scrollLeft = scrollLeft;
    });
    observer.observe(viewport);
    observer.observe(content);
    return () => {
      connected = false;
      observer.disconnect();
    };
  }, [props.rows]);
  return <DataTable<Binding> {...props} ref={table} />;
}
export function TemplatesPage({ admin = false }: { admin?: boolean }) {
  const client = useQueryClient();
  const message = toast;
  const query = useQuery({
    queryKey: ["templates"],
    queryFn: () => list<Template>("/templates"),
  });
  const bindings = useQuery({
    queryKey: ["template-bindings"],
    queryFn: () => list<Binding>("/me/template-bindings"),
  });
  const profiles = useQuery({
    queryKey: ["profiles"],
    queryFn: () => list<Profile>("/me/profiles"),
  });
  const collections = useQuery({
    queryKey: ["collections"],
    queryFn: () => list<Collection>("/me/collections"),
  });
  const [activeTab, setActiveTab] = useState("library");
  const [selected, setSelected] = useState<Template | null>(null);
  const [publishing, setPublishing] = useState(false);
  const [editingTemplate, setEditingTemplate] = useState<Template | null>(null);
  const [deletingTemplate, setDeletingTemplate] = useState<Template | null>(null);
  const deleteTemplateMutation = useMutation({
    mutationFn: (id: string) => deleteRecord("admin/templates", id),
    onSuccess: () => {
      client.invalidateQueries({ queryKey: ["templates"] });
      client.invalidateQueries({ queryKey: ["template-versions"] });
      message.success("模板已删除");
      setDeletingTemplate(null);
    },
  });
  const [checking, setChecking] = useState<Binding | null>(null);
  const [preview, setPreview] = useState<UpdatePreview | null>(null);
  const [updateVersion, setUpdateVersion] = useState<number>();
  const updateVersions = useQuery({
    queryKey: ["template-versions", checking?.templateId],
    queryFn: () =>
      list<Template>(`/templates/${checking!.templateId}/versions`),
    enabled: !!checking,
  });
  const [updateBindings, setUpdateBindings] = useState<SlotBindings>({});
  const currentProfile = profiles.data?.find(
    (p) => p.id === checking?.targetId,
  );
  const effectiveVersion =
    updateVersion ??
    (checking?.mode === "pinned"
      ? checking.appliedVersion
      : query.data?.find((t) => t.id === checking?.templateId)?.version);
  const updateSpec = (
    updateVersions.data?.find((t) => t.version === effectiveVersion) ||
    query.data?.find(
      (t) => t.id === checking?.templateId && t.version === effectiveVersion,
    )
  )?.spec;
  const updateEndpoints = useTemplateEndpoints(
    currentProfile,
    !!checking && !!updateSpec?.endpointSlots?.length && catalogReady(profiles),
  );
  const availableEndpoints = catalogReady(profiles) && catalogReady(updateEndpoints)
    ? updateEndpoints.data || []
    : [];
  const [reviewInput, setReviewInput] = useState<{
    version: number;
    bindings: SlotBindings;
  } | null>(null);
  const [updateError, setUpdateError] = useState<Error | null>(null);
  const revision = useRef(0);
  const applying = useRef<number | null>(null);
  const active = useRef(true);
  const [updateEdited, setUpdateEdited] = useState(false);
  const { confirm: confirmUpdateDiscard, confirming: updateConfirming } =
    useDiscardConfirmation(checking?.id || "closed-template-update");
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
      revision.current++;
    };
  }, []);
  const inspect = useMutation({
    mutationFn: async ({
      binding,
      slots,
      requestedVersion,
      revisionAtRequest,
    }: {
      binding: Binding;
      slots?: SlotBindings;
      requestedVersion?: number;
      revisionAtRequest: number;
    }) => {
      const versions = await client.fetchQuery({
        queryKey: ["template-versions", binding.templateId],
        queryFn: () =>
          list<Template>(`/templates/${binding.templateId}/versions`),
      });
      const targetVersion =
        requestedVersion ??
        (binding.mode === "pinned"
          ? binding.appliedVersion
          : Math.max(...versions.map((t) => t.version)));
      const target = versions.find((t) => t.version === targetVersion);
      if (!target) throw new Error("所选模板版本不可用，请重新选择。");
      const input = {
        version: targetVersion,
        bindings: pruneBindings(target.spec, slots ?? binding.bindings),
      };
      return {
        value: await post<UpdatePreview>(
          `/me/template-bindings/${binding.id}/preview`,
          input,
        ),
        revisionAtRequest,
        input,
      };
    },
    onSuccess: ({ value, revisionAtRequest, input }) => {
      if (!active.current || revisionAtRequest !== revision.current) return;
      setUpdateVersion(input.version);
      setUpdateBindings(input.bindings);
      setReviewInput(input);
      setPreview(value);
    },
    onError: (failure, request) => {
      if (active.current && request.revisionAtRequest === revision.current)
        setUpdateError(failure);
    },
  });
  const apply = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    onSettled: (_value, _failure, submission) => {
      if (applying.current === submission.revision) applying.current = null;
      invalidateOutputInputs(client);
    },
    mutationFn: (submission: {
      bindingId: string;
      revision: number;
      input: {
        previewDigest?: string;
        version: number;
        bindings: SlotBindings;
      };
    }) =>
      post(
        `/me/template-bindings/${submission.bindingId}/apply`,
        submission.input,
      ),
    onSuccess: (_value, submission) => {
      client.invalidateQueries();
      if (!active.current || submission.revision !== revision.current) return;
      revision.current++;
      setChecking(null);
      setPreview(null);
      setUpdateEdited(false);
      message.success("更新已应用到草稿，已发布订阅保留原版本");
    },
    onError: (failure, submission) => {
      if (!active.current || submission.revision !== revision.current) return;
      const conflict = failure instanceof APIError && failure.status === 409;
      setUpdateError(
        conflict &&
          failure.message ===
          "template or personal configuration changed; preview again before applying"
          ? new Error(
              "模板或草稿已变化，本次更新未应用。请重新检查后再应用。",
            )
          : failure,
      );
      if (conflict) {
        revision.current++;
        setPreview(null);
        setReviewInput(null);
      }
    },
  });
  const inspectUpdate = (
    binding: Binding,
    slots?: SlotBindings,
    requestedVersion?: number,
  ) => {
    if (!active.current || applying.current !== null || updateConfirming) return;
    revision.current++;
    setPreview(null);
    setReviewInput(null);
    setUpdateError(null);
    inspect.mutate({
      binding,
      slots,
      requestedVersion,
      revisionAtRequest: revision.current,
    });
  };
  const editUpdate = () => {
    revision.current++;
    setUpdateEdited(true);
    setPreview(null);
    setReviewInput(null);
    setUpdateError(null);
  };
  useUnsavedChanges(!!checking && (updateEdited || apply.isPending));
  const closeUpdate = () => {
    if (applying.current !== null || apply.isPending || updateConfirming) return;
    const close = () => {
      revision.current++;
      setChecking(null);
      setUpdateEdited(false);
    };
    if (!updateEdited) return close();
    confirmUpdateDiscard(
      {
        title: "放弃未应用的模板更新选择？",
        description: "当前版本与绑定选择尚未应用到草稿。",
        confirmLabel: "放弃选择",
        cancelLabel: "继续编辑",
      },
      close,
    );
  };
  const targetName = (b: Binding) =>
    (b.targetKind === "collections" ? collections.data : profiles.data)?.find(
      (p) => p.id === b.targetId,
    )?.name || b.targetId;
  const actionTargetName = (b: Binding) => {
    const name = targetName(b);
    const duplicate = bindings.data?.some(
      (other) => other.id !== b.id && targetName(other) === name,
    );
    return duplicate
      ? `${name}（${b.targetKind === "collections" ? "集合" : "配置"} ${b.targetId}）`
      : name;
  };
  const templateName = (b: Binding) =>
    query.data?.find((template) => template.id === b.templateId)?.name ||
    b.templateId;
  const [catalogSearch, setCatalogSearch] = useState("");
  const [catalogPage, setCatalogPage] = useState(1);
  const [kindFilter, setKindFilter] = useState("all");
  const [bindingSearch, setBindingSearch] = useState("");
  const [bindingPage, setBindingPage] = useState(1);
  const catalogInput = useRef<HTMLInputElement>(null);
  const bindingInput = useRef<HTMLInputElement>(null);
  const catalogTerm = catalogSearch.trim().toLowerCase();
  const bindingTerm = bindingSearch.trim().toLowerCase();
  const visibleTemplates = (query.data || []).filter(template =>
    (kindFilter === "all" || template.kind === kindFilter) && template.name.toLowerCase().includes(catalogTerm));
  const visibleBindings = (bindings.data || []).filter(binding =>
    [targetName(binding), actionTargetName(binding), templateName(binding)].some(name => name.toLowerCase().includes(bindingTerm)));
  useLayoutEffect(() => {
    setBindingPage(current => Math.min(current, Math.max(1, Math.ceil(visibleBindings.length / 10))));
  }, [visibleBindings.length]);
  const clearCatalog = () => { setCatalogPage(1); setCatalogSearch(""); setKindFilter("all"); catalogInput.current?.focus(); };
  const clearBindings = () => { setBindingSearch(""); setBindingPage(1); bindingInput.current?.focus(); };
  const catalogTabs = [
    {
      key: "library",
      label: "模板库",
      children: (
        <QueryState
          loading={query.isPending}
          paused={query.isPaused}
          loadingLayout="table"
          error={query.error}
          retry={() => query.refetch()}
        >
          {!query.data?.length ? (
            <Section variant="plain">
              <EmptyState
                icon={<BookOpen aria-hidden="true" />}
                title="暂无可用模板"
                description={
                  admin
                    ? "发布可复用的客户端分流配置模板与节点处理预设，供成员直接选用。"
                    : "选用平台发布的客户端分流配置模板与节点处理预设，快速构建规则与筛选步骤。"
                }
                points={[
                  "基于模板创建仅生成独立草稿，不会修改已有的订阅来源、凭据或订阅链接",
                ]}
              />
            </Section>
          ) : (
            <div className="space-y-4">
              <ResourceToolbar label="查找模板" search={<SearchField ref={catalogInput} type="search" aria-label="搜索模板" placeholder="搜索模板名称" value={catalogSearch} onValueChange={value => { setCatalogSearch(value); setCatalogPage(1); }} />}
                filters={<QuickFilters label="模板类型" value={kindFilter} onValueChange={value => { setKindFilter(value); setCatalogPage(1); }} options={[
                  { value: "all", label: "全部" }, { value: "processing-preset", label: kindLabel("processing-preset") }, { value: "client-profile", label: kindLabel("client-profile") },
                ]} />}
                 />
              <DataTable
                rowKey="id" rows={visibleTemplates}
                page={catalogPage} onPageChange={setCatalogPage}
                count={{total:query.data.length,unit:"个模板",filtered:!!catalogTerm || kindFilter!=="all"}}
                empty={<EmptyState title="没有匹配的模板" action={<ActionButton variant="outline" onClick={clearCatalog}>清除筛选</ActionButton>} />}
                columns={[
                  {
                    title: "模板",
                    render: (_, t) => (
                      <button
                        type="button"
                        className="table-name inline-flex min-w-0 items-center gap-2 rounded-sm text-left text-sm font-medium text-foreground outline-none focus-visible:ring-2 focus-visible:ring-ring wrap-anywhere"
                        onClick={() => setSelected(t)}
                      >
                        {t.name}
                      </button>
                    ),
                  },
                  {title:"类型",render:(_,t)=>kindLabel(t.kind)},
                  {title:"内容",render:(_,t)=>t.kind==="processing-preset" ? `${t.spec.steps?.length || 0} 个步骤` : <span className="flex flex-wrap gap-x-3 gap-y-1"><span>{t.spec.groups?.length || 0} 个策略组</span><span>{t.spec.rules?.length || 0} 条规则</span></span>},
                  ...(admin ? [{
                    title: "可见性",
                    render: (_: unknown, t: Template) => (
                      <Badge variant={t.visibility === "private" ? "outline" : "secondary"}>
                        {t.visibility === "private" ? "仅管理员" : "平台公开"}
                      </Badge>
                    ),
                  }] : []),
                  {title:"版本",render:(_,t)=><Badge variant="secondary">v{t.version}</Badge>},
                  {title:"发布时间",render:(_,t)=>dateLabel(t.publishedAt)},
                  {
                    title: "操作",
                    align: "right",
                    render: (_, t) => (
                      <TableRowActions name={t.name}>
                        <ActionButton variant="ghost" onClick={() => setSelected(t)}>查看并使用</ActionButton>
                        {admin && (
                          <ActionButton
                            variant="ghost"
                            leadingIcon={<Pencil aria-hidden="true" />}
                            onClick={() => {
                              setEditingTemplate(t);
                              setPublishing(true);
                            }}
                          >
                            编辑
                          </ActionButton>
                        )}
                        {admin && (
                          <ActionButton
                            variant="ghost"
                            leadingIcon={<Trash2 aria-hidden="true" />}
                            onClick={() => {
                              deleteTemplateMutation.reset();
                              setDeletingTemplate(t);
                            }}
                          >
                            删除
                          </ActionButton>
                        )}
                      </TableRowActions>
                    ),
                  },
                ]}
              />
            </div>
          )}
        </QueryState>
      ),
    },
    {
      key: "mine",
      label: "我的引用",
      children: (
        <QueryState
          loading={bindings.isPending}
          paused={bindings.isPaused}
          loadingLayout="table"
          error={bindings.error}
          retry={() => bindings.refetch()}
        >
          <Section variant="plain">
            {!bindings.data?.length ? (
              <EmptyState
                icon={<BookOpen aria-hidden="true" />}
                title="暂无模板引用"
                description="基于模板创建分流配置或节点集合后，可在此查看版本变化并同步更新。"
                action={
                  query.data?.length ? (
                    <ActionButton
                      variant="outline"
                      onClick={() => setActiveTab("library")}
                    >
                      浏览模板库
                    </ActionButton>
                  ) : undefined
                }
              />
            ) : (
              <>
              <ResourceToolbar label="查找模板引用" search={<SearchField ref={bindingInput} type="search" aria-label="搜索模板引用" placeholder="搜索模板、配置或集合" value={bindingSearch} onValueChange={value => { setBindingSearch(value); setBindingPage(1); }} />} />
              <TemplateBindingsTable
                className="template-bindings-table w-full"
                rowKey="id"
                rows={visibleBindings}
                page={bindingPage} onPageChange={setBindingPage}
                count={{ total: bindings.data.length, unit: "条引用", filtered: !!bindingTerm }}
                empty={<EmptyState title="没有匹配的模板引用" action={<ActionButton variant="outline" onClick={clearBindings}>清除筛选</ActionButton>} />}
                minWidth={650}
                columns={[
                  {
                    title: "配置或集合",
                    width: 104,

                    className: "template-binding-identity",
                    render: (_, b) => {
                      const href =
                        b.targetKind === "collection"
                          ? "#collections"
                          : `#subscriptions?profile=${encodeURIComponent(b.targetId)}`;
                      return (
                        <a
                          href={href}
                          className="template-binding-name block font-medium text-primary underline-offset-4 hover:underline wrap-anywhere"
                        >
                          {targetName(b)}
                        </a>
                      );
                    },
                  },
                  {
                    title: "模板",
                    width: 206,
                    render: (_, b) => (
                      <span className="template-binding-name block wrap-anywhere">
                        {templateName(b)}
                      </span>
                    ),
                  },
                  {
                    title: "方式",
                    width: 104,
                    render: (_, b) => (
                      <Badge variant="secondary">{modeLabel[b.mode]}</Badge>
                    ),
                  },
                  {
                    title: "当前版本",
                    width: 92,
                    render: (_, b) => `v${b.appliedVersion}`,
                  },
                  {
                    title: "操作",
                    align: "right",
                    width: 144,
                    className: "template-binding-action",
                    render: (_, b) =>
                      b.mode === "copy" ? (
                        <span className="muted text-sm text-muted-foreground">
                          独立维护
                        </span>
                      ) : (
                        <TableRowActions
                          name={`${actionTargetName(b)} 使用 ${templateName(b)}`}
                          className={
                            actionTargetName(b) !== targetName(b)
                              ? "[&>.table-row-action-target]:block"
                              : undefined
                          }
                        >
                          <ActionButton
                            aria-label={`${b.mode === "follow" ? "检查更新" : "查看固定版本"} ${actionTargetName(b)}`}
                            leadingIcon={<RotateCw aria-hidden="true" />}
                            onClick={() => {
                              setChecking(b);
                              setUpdateEdited(false);
                              setUpdateVersion(undefined);
                              setUpdateBindings(b.bindings || {});
                              inspect.reset();
                              apply.reset();
                              inspectUpdate(b, b.bindings);
                            }}
                            variant="outline"
                            size="sm"
                          >
                            {b.mode === "follow" ? "检查更新" : "查看固定版本"}
                          </ActionButton>
                        </TableRowActions>
                      ),
                  },
                ]}
              />
              </>
            )}
          </Section>
        </QueryState>
      ),
    },
  ];
  return (
    <>
      <div hidden={publishing} aria-hidden={publishing || undefined} className="min-w-0 space-y-6">
      <PageHeader
        title="模板与预设"
        action={
          admin ? (
            <ActionButton
              leadingIcon={<Plus aria-hidden="true" />}
              onClick={() => { setEditingTemplate(null); setPublishing(true); }}
              variant="default"
            >
              发布模板
            </ActionButton>
          ) : undefined
        }
      />
      <Tabs className="gap-5" value={activeTab} onValueChange={setActiveTab}>
        <div className="border-b">
          <ScrollableTabsList variant="line" className="gap-5 px-0">
            {catalogTabs.map((section) => (
              <TabsTrigger
                key={section.key}
                value={String(section.key)}
                disabled={"disabled" in section && !!section.disabled}
              >
                {section.label}
              </TabsTrigger>
            ))}
          </ScrollableTabsList>
        </div>
        {catalogTabs.map((section) => (
          <TabsContent
            className="mt-0"
            key={section.key}
            value={String(section.key)}
          >
            {section.children}
          </TabsContent>
        ))}
      </Tabs>
      {selected && (
        <SelectTemplate
          key={selected.id}
          template={selected}
          profiles={profiles}
          collections={collections}
          onClose={() => setSelected(null)}
        />
      )}
      </div>
      {publishing && (
        <PublishTemplate
          key={editingTemplate?.id ?? "new-template"}
          initialTemplate={editingTemplate ?? undefined}
          templates={query}
          profiles={profiles}
          collections={collections}
          onClose={() => {
            setPublishing(false);
            setEditingTemplate(null);
          }}
        />
      )}
      <TaskDialog
        open={!!deletingTemplate}
        title="删除模板"
        onOpenChange={(nextOpen) => {
          if (!nextOpen && !deleteTemplateMutation.isPending) {
            setDeletingTemplate(null);
          }
        }}
        pending={deleteTemplateMutation.isPending}
        footer={
          <div className="flex flex-wrap items-center justify-end gap-2">
            <ActionButton
              variant="outline"
              disabled={deleteTemplateMutation.isPending}
              onClick={() => setDeletingTemplate(null)}
            >
              取消
            </ActionButton>
            <ActionButton
              variant="destructive"
              pending={deleteTemplateMutation.isPending}
              onClick={() => {
                if (deletingTemplate) deleteTemplateMutation.mutate(deletingTemplate.id);
              }}
            >
              确认删除
            </ActionButton>
          </div>
        }
      >
        <ErrorNotice error={deleteTemplateMutation.error} />
        <p className="text-sm text-muted-foreground">
          确认删除模板「{deletingTemplate?.name}」？删除后无法恢复；用户已基于该模板创建的配置草稿不受影响。
        </p>
      </TaskDialog>
      <TaskSheet
        returnFocusFallback={() => bindingInput.current}
        title={checking ? `模板更新 ${targetName(checking)}` : "模板更新"}
        open={!!checking}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) closeUpdate();
        }}
        pending={apply.isPending}
        contentProps={{
          onKeyDownCapture: (event) => {
            if (
              event.repeat &&
              (event.key === "Enter" || event.key === " ") &&
              event.target instanceof HTMLElement &&
              event.target.closest("button")
            )
              event.preventDefault();
          },
        }}
        size="lg"
      >
        <ErrorNotice
          error={
            updateError ||
            updateVersions.error ||
            profiles.error ||
            updateEndpoints.error
          }
        />
        <div className="space-y-5" inert={apply.isPending || updateConfirming}>
          {checking?.mode === "pinned" && (
            <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
              检查的模板版本
              <ChoiceSelect
                value={effectiveVersion}
                options={(updateVersions.data || []).map((t) => ({
                  value: t.version,
                  label: (
                    <Metadata className="flex-col items-start">
                      <span>{`v${t.version}`}</span>
                      {t.version === checking.appliedVersion && (
                        <span className="text-muted-foreground">当前固定</span>
                      )}
                    </Metadata>
                  ),
                }))}
                onValueChange={(value) => {
                  if (value === undefined) return;
                  editUpdate();
                  setUpdateVersion(value);
                  const spec = updateVersions.data?.find(
                    (t) => t.version === value,
                  )?.spec;
                  if (spec)
                    setUpdateBindings(pruneBindings(spec, updateBindings));
                }}
              />
            </label>
          )}
          {checking && checking.targetKind === "profiles" && (
            <div className="space-y-5">
              {updateSpec?.stickyOptions && (
                <div className="space-y-2.5 rounded-lg border bg-muted/20 p-3.5">
                  <span className="text-xs font-medium text-muted-foreground">
                    出口粘性策略
                  </span>
                  <div className="flex items-start justify-between gap-4">
                    <div className="min-w-0 space-y-0.5">
                      <span className="text-sm font-medium text-foreground">
                        同地区粘性（故障转移）
                      </span>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        同一地区固定当前可用出口 IP，整机不可达才切同地区备机；关闭则按最低延迟自动测速。
                      </p>
                    </div>
                    <Switch
                      aria-label="更新模板同地区粘性"
                      checked={
                        (updateBindings.stickyOptions?.regionMode ??
                          currentProfile?.ir.stickyOptions?.regionMode ??
                          updateSpec.stickyOptions.regionMode) !== "url-test"
                      }
                      onCheckedChange={(checked) => {
                        editUpdate();
                        const prevLanding =
                          updateBindings.stickyOptions?.landingGroups ??
                          currentProfile?.ir.stickyOptions?.landingGroups ??
                          (updateSpec.stickyOptions?.landingGroups !== false);
                        setUpdateBindings({
                          ...updateBindings,
                          stickyOptions: {
                            ...updateSpec.stickyOptions,
                            regionMode: checked ? "sticky" : "url-test",
                            landingGroups: prevLanding,
                          },
                        });
                      }}
                    />
                  </div>
                  <div className="flex items-start justify-between gap-4 border-t border-border/60 pt-2.5">
                    <div className="min-w-0 space-y-0.5">
                      <span className="text-sm font-medium text-foreground">
                        落地节点粘性（单机多协议聚合）
                      </span>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        同一落地出口的多协议与中转线路自动聚合成单机粘性组，供代理与 AI 策略组锁死单一出口 IP。
                      </p>
                    </div>
                    <Switch
                      aria-label="更新模板落地节点粘性"
                      checked={
                        (updateBindings.stickyOptions?.landingGroups ??
                          currentProfile?.ir.stickyOptions?.landingGroups ??
                          updateSpec.stickyOptions.landingGroups) !== false
                      }
                      onCheckedChange={(checked) => {
                        editUpdate();
                        const prevRegion =
                          updateBindings.stickyOptions?.regionMode ??
                          currentProfile?.ir.stickyOptions?.regionMode ??
                          (updateSpec.stickyOptions?.regionMode || "sticky");
                        setUpdateBindings({
                          ...updateBindings,
                          stickyOptions: {
                            ...updateSpec.stickyOptions,
                            regionMode: prevRegion,
                            landingGroups: checked,
                          },
                        });
                      }}
                    />
                  </div>
                </div>
              )}
              {!!updateSpec?.endpointSlots?.length && (
                <TemplateCatalogNotice<{ id: string; name: string }> query={catalogReady(profiles) ? updateEndpoints : profiles} label="可用连接列表" />
              )}
              {updateSpec?.endpointSlots?.map((slot) => (
                <label
                  className="standalone-label grid min-w-0 gap-2 text-sm font-medium"
                  key={slot.id}
                >
                  {slot.name}
                  <ChoiceSelect
                    clearable
                    value={updateBindings.endpoints?.[slot.id]}
                    placeholder="为模板选择自己的连接"
                    disabled={!catalogReady(profiles) || !catalogReady(updateEndpoints)}
                    options={availableEndpoints.map((e) => ({
                      value: e.id,
                      label: e.name,
                    }))}
                    onValueChange={(value) => {
                      editUpdate();
                      const next = { ...updateBindings.endpoints };
                      if (value === undefined) delete next[slot.id];
                      else next[slot.id] = value;
                      setUpdateBindings({ ...updateBindings, endpoints: next });
                    }}
                  />
                </label>
              ))}
              {!!updateSpec?.resourceSlots?.length && (
                <div className="flex flex-wrap items-center justify-between gap-2 pt-1">
                  <span className="text-xs font-medium text-muted-foreground">
                    规则资源绑定（{updateSpec.resourceSlots.length} 项）
                  </span>
                  <ActionButton
                    size="sm"
                    variant="outline"
                    className="h-7 min-h-7 text-xs"
                    onClick={() => {
                      editUpdate();
                      const pool = currentProfile?.ir.resources || [];
                      const byId = new Map(pool.map((r) => [r.id, r.id]));
                      const next = { ...updateBindings.resources };
                      let matched = 0;
                      for (const slot of updateSpec.resourceSlots || []) {
                        const hit =
                          byId.get(slot.id) ??
                          byId.get(`res-${slot.id}`) ??
                          byId.get(`rs-${slot.id}`);
                        if (hit) {
                          next[slot.id] = hit;
                          matched++;
                        }
                      }
                      setUpdateBindings({ ...updateBindings, resources: next });
                      message.success(`已自动匹配 ${matched} / ${updateSpec.resourceSlots?.length || 0} 项规则资源`);
                    }}
                  >
                    按 ID 自动匹配资源
                  </ActionButton>
                </div>
              )}
              {updateSpec?.resourceSlots?.map((slot) => (
                <label
                  className="standalone-label grid min-w-0 gap-2 text-sm font-medium"
                  key={slot.id}
                >
                  {slot.name}
                  <ChoiceSelect
                    clearable
                    value={updateBindings.resources?.[slot.id]}
                    options={(currentProfile?.ir.resources || []).map((r) => ({
                      value: r.id,
                      label: r.name || r.id,
                    }))}
                    onValueChange={(value) => {
                      editUpdate();
                      const next = { ...updateBindings.resources };
                      if (value === undefined) delete next[slot.id];
                      else next[slot.id] = value;
                      setUpdateBindings({ ...updateBindings, resources: next });
                    }}
                  />
                </label>
              ))}
            </div>
          )}
          {checking && (
            <ActionButton
              onClick={(event) => {
                if (event.detail <= 1 && !inspect.isPending)
                  inspectUpdate(checking, updateBindings, updateVersion);
              }}
              variant="outline"
              pending={!!inspect.isPending}
              disabled={apply.isPending || updateConfirming}
            >
              检查此绑定的更新
            </ActionButton>
          )}
        </div>
        <QueryState loading={inspect.isPending} error={null} retry={() => {}}>
          {preview && (
            <section aria-label="模板更新检查结果" className="mt-6 space-y-6">
              <Notice
                tone={
                  !preview.compatible
                    ? "warning"
                    : preview.hasUpdate
                      ? "info"
                      : "success"
                }
                title={
                  !preview.compatible
                    ? "此更新需要先解决兼容问题"
                    : preview.hasUpdate
                      ? `可以更新到 v${preview.candidateVersion}`
                      : "当前引用无需更新"
                }
              >
                {"应用更新只会修改配置草稿，不会直接改动已发布的订阅；请先检查配置无误，再单独发布订阅。"}
              </Notice>
              {preview.diagnostics.length > 0 && (
                <ul
                  aria-label="检查提示"
                  className="list-disc space-y-2 pl-5 text-sm leading-relaxed wrap-anywhere"
                >
                  {preview.diagnostics.map((diagnostic, index) => (
                    <li key={index}>{diagnostic}</li>
                  ))}
                </ul>
              )}
              <TemplateUpdateChanges
                preview={preview}
                profile={checking?.targetKind === "profiles"}
              />
              <Accordion type="multiple">
                {[
                  {
                    key: "result",
                    label: "查看生成结果",
                    children: preview.artifacts?.map((a) => (
                      <div key={a.path}>
                        <h4>{a.path}</h4>
                        <CodePreview content={redact(a.content)} />
                      </div>
                    )),
                  },
                ].map((section) => (
                  <AccordionItem
                    key={section.key}
                    value={String(section.key)}
                    disabled={
                      "collapsible" in section &&
                      section.collapsible === "disabled"
                    }
                  >
                    <AccordionTrigger>{section.label}</AccordionTrigger>
                    <AccordionContent
                      forceMount
                      className="data-[state=closed]:hidden"
                    >
                      {section.children}
                    </AccordionContent>
                  </AccordionItem>
                ))}
              </Accordion>
              <div className="form-footer mt-6 flex flex-wrap items-center justify-end gap-2">
                <ActionButton
                  disabled={apply.isPending || updateConfirming}
                  onClick={closeUpdate}
                  variant="outline"
                >
                  关闭
                </ActionButton>
                <ActionButton
                  disabled={
                    !preview.compatible ||
                    !preview.hasUpdate
                  }
                  onClick={(event) => {
                    if (
                      event.detail > 1 ||
                      !active.current ||
                      applying.current !== null ||
                      !checking ||
                      !reviewInput ||
                      apply.isPending ||
                      updateConfirming
                    )
                      return;
                    applying.current = revision.current;
                    apply.mutate({
                      bindingId: checking.id,
                      revision: revision.current,
                      input: structuredClone({
                        ...(preview.previewDigest ? { previewDigest: preview.previewDigest } : {}),
                        ...reviewInput,
                      }),
                    });
                  }}
                  variant="default"
                  pending={!!apply.isPending}
                >
                  应用到草稿
                </ActionButton>
              </div>
            </section>
          )}
        </QueryState>
      </TaskSheet>
    </>
  );
}
type TemplateCatalog<T> = Pick<
  UseQueryResult<T[], Error>,
  "data" | "isPending" | "isFetching" | "isPaused" | "error" | "refetch"
>;
function catalogReady<T>(query: TemplateCatalog<T>) {
  return (
    !!query.data &&
    !query.isPending &&
    !query.isFetching &&
    !query.isPaused &&
    !query.error
  );
}
function TemplateCatalogNotice<T>({
  query,
  label,
}: {
  query: TemplateCatalog<T>;
  label: string;
}) {
  if (catalogReady(query)) return null;
  const object = label.replace(/列表$/, "");
  return (
    <div>
      {query.isPaused ? (
        <p role="status">{label}读取已暂停，恢复网络后重试。</p>
      ) : query.isFetching || (query.isPending && !query.error) ? (
        <p role="status">正在读取{label}…</p>
      ) : (
        <div role="status" className={"flex flex-wrap items-center gap-2"}>
          <span>暂时无法加载{object}</span>
          <ActionButton onClick={() => void query.refetch()} variant="link">
            重新加载{object}
          </ActionButton>
        </div>
      )}
      {!query.isFetching && query.isPaused && (
        <ActionButton onClick={() => void query.refetch()} variant="outline">
          重试读取{label}
        </ActionButton>
      )}
    </div>
  );
}
// Match materializeProfileWithReader: collection replaces sources and inline
// endpoints; source processing replaces inline endpoints; grants are resolved
// separately. Raw snapshots and embedded platform endpoints are not authority.
function endpointChoices(value: unknown): { id: string; name: string }[] {
  if (!Array.isArray(value)) throw new Error("无法读取可用连接，请重试");
  const ids = new Set<string>();
  return value.map((entry) => {
    if (!entry || typeof entry.id !== "string" || !entry.id.trim() ||
        typeof entry.name !== "string" || !entry.name.trim() || ids.has(entry.id))
      throw new Error("无法读取可用连接，请重试");
    ids.add(entry.id);
    return { id: entry.id, name: entry.name };
  });
}
function useTemplateEndpoints(profile: Profile | undefined, enabled: boolean) {
  const client = useQueryClient();
  useEffect(() => client.getQueryCache().subscribe((event) => {
    if (event.type !== "updated" ||
        !["sources", "collections", "platform-entries"].includes(String(event.query.queryKey[0]))) return;
    if (event.action.type === "invalidate" || event.action.type === "success")
      void client.invalidateQueries({ queryKey: ["template-endpoints"] });
  }), [client]);
  return useQuery({
    queryKey: ["template-endpoints", profile],
    enabled: enabled && !!profile,
    select: endpointChoices,
    queryFn: async () => {
      if (!profile) throw new Error("请选择客户端配置");
      let endpoints: { id: string; name: string }[];
      if (profile.collectionId || profile.sourceIds?.length) {
        const result = await post<{ endpoints: { id: string; name: string }[] }>(
          profile.collectionId
            ? `/me/collections/${encodeURIComponent(profile.collectionId)}/preview`
            : "/me/collections/preview",
          profile.collectionId
            ? {}
            : {
                id: "profile-sources",
                name: "Profile sources",
                sources: profile.sourceIds!.map((sourceId) => ({ sourceId })),
              },
        );
        if (!Array.isArray(result.endpoints))
          throw new Error("无法读取处理后的连接，请重试");
        if (result.endpoints.some((endpoint) =>
          !endpoint || (endpoint as { origin?: unknown }).origin !== "imported"))
          throw new Error("无法读取处理后的连接，请重试");
        endpoints = endpointChoices(result.endpoints);
      } else {
        const local = profile.ir.endpoints || [];
        if (local.some((endpoint) =>
          endpoint.origin !== "imported" &&
          !(endpoint.origin === "platform-entry" && profile.platformEntryIds?.includes(endpoint.id))))
          throw new Error("配置中的连接类型不可用");
        endpoints = endpointChoices(local.filter((endpoint) => endpoint.origin === "imported"));
      }
      if (profile.platformEntryIds?.length) {
        const entries = endpointChoices(await list<PlatformEntry>("/me/platform-entries"));
        const granted = profile.platformEntryIds.map((id) => {
          const entry = entries.find((item) => item.id === id);
          if (!entry) throw new Error("配置中的平台连接已不可用");
          return entry;
        });
        endpoints = [...endpoints, ...granted];
      }
      return endpointChoices(endpoints);
    },
  });
}
function formatDefaultAction(spec?: Spec): string {
  const action = spec?.defaultAction;
  if (!action) return "默认直连";
  if (action.kind === "direct") return "直连";
  if (action.kind === "reject") return "拦截";
  if (action.kind === "group") {
    const group = spec?.groups?.find((g) => g.id === action.ref);
    return group ? `策略组：${group.name}` : `策略组：${action.ref || "未命名"}`;
  }
  if (action.kind === "endpoint") {
    return `指定节点：${action.ref || "未指定"}`;
  }
  return String(action.kind);
}

function TemplateSpecSummary({
  kind,
  spec,
}: {
  kind: Kind;
  spec?: Spec;
}) {
  if (!spec) return null;
  if (kind === "processing-preset") {
    const stepCount = spec.steps?.length ?? 0;
    return (
      <div className="space-y-2 rounded-lg border bg-muted/30 p-4 text-sm">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <span className="text-muted-foreground">节点处理步骤</span>
          <span className="font-medium">{stepCount} 个步骤</span>
        </div>
      </div>
    );
  }
  const groups = spec.groups ?? [];
  const rules = spec.rules ?? [];
  const resourceSlots = spec.resourceSlots ?? [];
  const endpointSlots = spec.endpointSlots ?? [];

  return (
    <div className="space-y-3 rounded-lg border bg-muted/30 p-4 text-sm">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <span className="shrink-0 text-muted-foreground">策略组（{groups.length}）</span>
        <div className="flex flex-wrap justify-end gap-1.5">
          {groups.length > 0 ? (
            groups.map((group) => (
              <Badge key={group.id} variant="secondary">
                {group.name || group.id}
              </Badge>
            ))
          ) : (
            <span className="text-muted-foreground">无</span>
          )}
        </div>
      </div>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-muted-foreground">分流规则</span>
        <span className="font-medium">{rules.length} 条规则</span>
      </div>
      <div className="flex flex-wrap items-start justify-between gap-2">
        <span className="shrink-0 text-muted-foreground">所需规则资源</span>
        <div className="flex flex-wrap justify-end gap-1.5">
          {resourceSlots.length > 0 ? (
            resourceSlots.map((slot) => (
              <Badge key={slot.id} variant="outline">
                {slot.name || slot.id}
              </Badge>
            ))
          ) : (
            <span className="text-muted-foreground">无需额外规则资源</span>
          )}
        </div>
      </div>
      {endpointSlots.length > 0 && (
        <div className="flex flex-wrap items-start justify-between gap-2">
          <span className="shrink-0 text-muted-foreground">所需连接槽位</span>
          <div className="flex flex-wrap justify-end gap-1.5">
            {endpointSlots.map((slot) => (
              <Badge key={slot.id} variant="outline">
                {slot.name || slot.id}
              </Badge>
            ))}
          </div>
        </div>
      )}
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-muted-foreground">默认去向</span>
        <span className="font-medium">{formatDefaultAction(spec)}</span>
      </div>
    </div>
  );
}

function SelectTemplate({
  template,
  profiles,
  collections,
  onClose,
}: {
  template: Template;
  profiles: TemplateCatalog<Profile>;
  collections: TemplateCatalog<Collection>;
  onClose: () => void;
}) {
  const [version, setVersion] = useState<number>(template.version);
  const [targetMode, setTargetMode] = useState<"new" | "existing">("new");
  const [newDraftName, setNewDraftName] = useState<string>(
    `${template.name}${template.kind === "processing-preset" ? " 集合" : " 配置"}`,
  );
  const [targetId, setTargetId] = useState<string>();
  const [selectedNames, setSelectedNames] = useState<Record<string, string>>(
    {},
  );
  const [mode, setMode] = useState<Binding["mode"]>("copy");
  const [endpointBindings, setEndpointBindings] = useState<
    Record<string, string>
  >({});
  const [resourceBindings, setResourceBindings] = useState<
    Record<string, string>
  >({});
  const [customSticky, setCustomSticky] = useState<StickyOptions | undefined>(
    undefined,
  );
  const message = toast;
  const client = useQueryClient();
  const [open, setOpen] = useState(true);
  const submitting = useRef(false);
  const submitButton = useRef<HTMLButtonElement>(null);
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
    };
  }, []);
  const { confirm, confirming } = useDiscardConfirmation(template.id);
  const versions = useQuery({
    queryKey: ["template-versions", template?.id],
    queryFn: () => list<Template>(`/templates/${template!.id}/versions`),
    enabled: !!template,
  });
  const sharedResources = useQuery({
    queryKey: ["shared-resources"],
    queryFn: () => list<RuleResource>("/shared-resources"),
    enabled: open && template?.kind === "client-profile",
  });
  const sharedResourceList = sharedResources.data || [];
  const sharedResourceMap = new Map(sharedResourceList.map((r) => [r.id, r]));
  const chosen = versions.data?.find(
    (t) => t.version === (version ?? template?.version),
  );
  const targets: TemplateCatalog<Profile | Collection> =
    template?.kind === "processing-preset" ? collections : profiles;
  const target =
    template?.kind === "client-profile"
      ? profiles.data?.find((p) => p.id === targetId)
      : undefined;
  const hasEndpointSlots =
    template?.kind === "client-profile" && !!chosen?.spec.endpointSlots?.length;
  const endpointCatalog = useTemplateEndpoints(
    target,
    hasEndpointSlots && catalogReady(profiles),
  );
  const endpoints = catalogReady(profiles) && catalogReady(endpointCatalog)
    ? endpointCatalog.data || []
    : [];
  const candidatesUnresolved =
    !catalogReady(profiles) || !catalogReady(endpointCatalog);
  const missingTarget =
    !!targetId &&
    catalogReady(targets) &&
    !targets.data?.some((t) => t.id === targetId);
  const missingVersion = catalogReady(versions) && !chosen;
  const personalResources = target?.ir.resources || [];
  const personalResourceIds = new Set(personalResources.map((r) => r.id));
  const resources = [
    ...personalResources,
    ...sharedResourceList.filter((r) => !personalResourceIds.has(r.id)),
  ];
  const unavailableOptions = (
    value: string | undefined,
    available: {
      id: string;
    }[],
    unresolved = false,
    name?: string,
  ) =>
    value && !available.some((item) => item.id === value)
      ? [
          {
            value,
            label: (
              <Metadata className="flex-col items-start">
                <span>{name || value}</span>
                <span className="text-muted-foreground">
                  {unresolved ? "暂不可用" : "已不可用"}
                </span>
              </Metadata>
            ),
            disabled: true,
          },
        ]
      : [];
  const select = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    onSettled: () => {
      submitting.current = false;
      invalidateOutputInputs(client);
    },
    mutationFn: async (submission: {
      templateId: string;
      createNew?: {
        kind: Kind;
        name: string;
      };
      input: {
        version: number;
        mode: Binding["mode"];
        targetId?: string;
        target: Profile["target"] | undefined;
        bindings: SlotBindings;
      };
    }) => {
      let resolvedTargetId = submission.input.targetId;
      let resolvedTarget = submission.input.target;
      if (submission.createNew) {
        if (submission.createNew.kind === "processing-preset") {
          const created = await saveRecord<Collection>(
            "me/collections",
            {
              id: newID("collection"),
              name: submission.createNew.name,
              sources: [],
              steps: [],
            },
            true,
          );
          resolvedTargetId = created.id;
          resolvedTarget = undefined;
        } else {
          const draft = emptyProfile();
          draft.name = submission.createNew.name;
          draft.ir.name = submission.createNew.name;
          const created = await saveRecord<Profile>("me/profiles", draft, true);
          resolvedTargetId = created.id;
          resolvedTarget = created.target;
        }
      }
      return post(`/me/templates/${submission.templateId}/select`, {
        ...submission.input,
        targetId: resolvedTargetId!,
        target: resolvedTarget,
      });
    },
    onSuccess: (_data, variables) => {
      client.invalidateQueries();
      if (!active.current) return;
      setOpen(false);
      message.success(
        variables.createNew
          ? `已创建「${variables.createNew.name}」并应用模板`
          : "模板已用于草稿，已发布订阅保留原版本",
      );
    },
  });
  const allResourceSlotsCoveredByShared = (chosen?.spec.resourceSlots || []).every(
    (slot) => sharedResourceMap.has(slot.id),
  );
  const requiresSlots =
    !!(chosen?.spec.endpointSlots?.length) ||
    (!!(chosen?.spec.resourceSlots?.length) && !allResourceSlotsCoveredByShared);
  const complete =
    catalogReady(versions) &&
    !!chosen &&
    (targetMode === "new"
      ? !!newDraftName.trim() && !requiresSlots
      : !!targetId &&
        catalogReady(targets) &&
        !missingTarget &&
        (chosen.spec.endpointSlots || []).every((slot) =>
          endpoints.some((e) => e.id === endpointBindings[slot.id]),
        ) &&
        (chosen.spec.resourceSlots || []).every(
          (slot) =>
            resources.some((r) => r.id === resourceBindings[slot.id]) ||
            sharedResourceMap.has(slot.id),
        ));
  const dirty =
    (targetMode === "existing" && !!targetId) ||
    mode !== "copy" ||
    version !== template.version ||
    customSticky !== undefined ||
    Object.keys(endpointBindings).length > 0 ||
    Object.keys(resourceBindings).length > 0;
  useUnsavedChanges(open && (dirty || select.isPending));
  const close = () => {
    if (!open || submitting.current || select.isPending || confirming) return;
    if (!dirty) return setOpen(false);
    confirm(
      {
        title: "放弃未应用的模板选择？",
        description: "当前选择尚未应用到草稿。",
        confirmLabel: "放弃选择",
        cancelLabel: "继续编辑",
        contentProps: { onFocusCapture: revealFocusedModalAction },
      },
      () => setOpen(false),
    );
  };
  return (
    <TaskDialog
      title={template?.name || "使用模板"}
      open={open}
      footer={null}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) close();
      }}
      pending={select.isPending}
      onClosed={() => {
        if (active.current) onClose();
      }}
      size="lg"
    >
      <ErrorNotice error={select.error} />
      <>
        <div className="space-y-5">
          <TemplateCatalogNotice query={versions} label="模板版本" />
          {missingVersion && (
            <ErrorNotice
              error={new Error("所选模板版本已不可用，请重新选择。")}
            />
          )}
          <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
            模板版本
            <ChoiceSelect
              aria-label="模板版本"
              value={version}
              options={[
                ...(versions.data || []).map((v) => ({
                  value: v.version,
                  label: (
                    <Metadata className="flex-col items-start">
                      <span>{`v${v.version}`}</span>
                      <span className="text-muted-foreground">
                        {dateLabel(v.publishedAt)}
                      </span>
                    </Metadata>
                  ),
                })),
                ...(version &&
                !versions.data?.some((v) => v.version === version)
                  ? [
                      {
                        value: version,
                        label: (
                          <Metadata className="flex-col items-start">
                            <span>{`v${version}`}</span>
                            <span className="text-muted-foreground">
                              {catalogReady(versions) ? "已不可用" : "暂不可用"}
                            </span>
                          </Metadata>
                        ),
                        disabled: true,
                      },
                    ]
                  : []),
              ]}
              onValueChange={(v) => {
                if (v === undefined) return;
                setVersion(v);
                setEndpointBindings({});
                setResourceBindings({});
                setCustomSticky(undefined);
              }}
              disabled={select.isPending || !open}
            />
          </label>
          <div className="space-y-2">
            <span className="text-sm font-medium">模板摘要</span>
            <TemplateSpecSummary kind={template.kind} spec={chosen?.spec} />
            <details className="rounded-lg border bg-background/60 px-3 py-2">
              <summary className="cursor-pointer text-xs font-medium text-muted-foreground select-none">
                查看原始 JSON
              </summary>
              <div className="pt-2">
                <CodePreview
                  tabIndex={select.isPending || !open ? -1 : 0}
                  content={JSON.stringify(chosen?.spec, null, 2)}
                />
              </div>
            </details>
          </div>
          <div className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
            <span>应用方式</span>
            <RadioGroup
              aria-label="模板应用方式"
              className="grid gap-2 sm:grid-cols-2"
              value={targetMode}
              onValueChange={(value) => {
                if (value === "new" || value === "existing") {
                  setTargetMode(value);
                }
              }}
              disabled={select.isPending || !open}
            >
              <Label className="flex cursor-pointer items-center gap-2 rounded-lg border p-3 text-sm has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-accent">
                <RadioGroupItem value="new" />
                {template?.kind === "processing-preset"
                  ? "新建节点集合并应用（推荐）"
                  : "新建分流配置并应用（推荐）"}
              </Label>
              <Label className="flex cursor-pointer items-center gap-2 rounded-lg border p-3 text-sm has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-accent">
                <RadioGroupItem value="existing" />
                应用到已有草稿
              </Label>
            </RadioGroup>
          </div>
          {targetMode === "new" ? (
            <div className="space-y-2">
              <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                {template?.kind === "processing-preset"
                  ? "新节点集合名称"
                  : "新分流配置名称"}
                <Input
                  aria-label="新草稿名称"
                  value={newDraftName}
                  placeholder={
                    template?.kind === "processing-preset"
                      ? "例如：常用节点集合"
                      : "例如：日常分流配置"
                  }
                  disabled={select.isPending || !open}
                  onChange={(event) => setNewDraftName(event.target.value)}
                />
              </label>
              {requiresSlots && (
                <Notice tone="info" title="此模板需要绑定已有连接或规则资源">
                  请切换到「应用到已有草稿」选择包含对应连接或规则资源的草稿，再绑定槽位。
                </Notice>
              )}
            </div>
          ) : (
            <>
              <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                应用到
                {template?.kind === "processing-preset" ? "节点集合" : "客户端配置"}
                <ChoiceSelect
                  aria-label="模板目标"
                  value={targetId}
                  placeholder="选择已有草稿"
                  options={[
                    ...(targets.data || []).map((t) => ({
                      value: t.id,
                      label: targets.data?.some(
                        (other) => other.id !== t.id && other.name === t.name,
                      ) ? (
                        <span className="grid min-w-0 gap-1">
                          <span>{t.name}</span>{" "}
                          <span className="text-xs font-normal text-muted-foreground wrap-anywhere">
                            {t.id}
                          </span>
                        </span>
                      ) : t.name,
                    })),
                    ...unavailableOptions(
                      targetId,
                      targets.data || [],
                      !catalogReady(targets),
                      selectedNames.target,
                    ),
                  ]}
                  onValueChange={(v) => {
                    if (v === undefined) return;
                    setTargetId(v);
                    setSelectedNames({
                      target: targets.data?.find((t) => t.id === v)?.name || v,
                    });
                    setEndpointBindings({});
                    setResourceBindings({});
                  }}
                  disabled={select.isPending || !open}
                />
              </label>
              <TemplateCatalogNotice
                query={targets}
                label={
                  template?.kind === "processing-preset"
                    ? "节点集合列表"
                    : "客户端配置列表"
                }
              />
              {missingTarget && (
                <ErrorNotice error={new Error("所选草稿已不可用，请重新选择。")} />
              )}
              {catalogReady(targets) && !targets.data?.length && (
                <p role="status" className="text-sm text-muted-foreground">
                  暂无已有草稿，可切换回上方「新建并应用（推荐）」直接创建。
                </p>
              )}
            </>
          )}
          <div className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
            <span>引用方式</span>
            <RadioGroup
              aria-label="引用方式"
              className="grid gap-2 sm:grid-cols-3"
              value={mode}
              onValueChange={(value) => {
                if (
                  value === "copy" ||
                  value === "follow" ||
                  value === "pinned"
                )
                  setMode(value);
              }}
              disabled={select.isPending || !open}
            >
              {[
                { value: "copy", label: "独立副本" },
                { value: "pinned", label: "固定此版本" },
                { value: "follow", label: "跟随版本" },
              ].map((option) => (
                <Label
                  key={option.value}
                  className="flex cursor-pointer items-center gap-2 rounded-lg border p-3 text-sm has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-accent"
                >
                  <RadioGroupItem
                    value={String(option.value)}
                    disabled={"disabled" in option && !!option.disabled}
                  />
                  {option.label}
                </Label>
              ))}
            </RadioGroup>
          </div>
          <p className="muted text-sm text-muted-foreground">
            {mode === "copy"
              ? "仅复制当前版本内容，后续模板更新不影响此草稿。"
              : mode === "pinned"
                ? "固定使用所选版本，后续由你决定是否更换版本。"
                : "有新版本时先查看差异与兼容性，再决定是否更新。"}
          </p>
          {hasEndpointSlots && target && (
            <TemplateCatalogNotice query={endpointCatalog} label="可用连接列表" />
          )}
          {targetMode === "existing" && chosen?.spec.endpointSlots?.map((slot) => (
            <label
              key={slot.id}
              className="standalone-label grid min-w-0 gap-2 text-sm font-medium"
            >
              {slot.name}
              <ChoiceSelect
                aria-label={slot.name}
                value={endpointBindings[slot.id]}
                placeholder="绑定你自己的连接"
                options={[
                  ...endpoints.map((e) => ({ value: e.id, label: e.name })),
                  ...unavailableOptions(
                    endpointBindings[slot.id],
                    endpoints,
                    candidatesUnresolved,
                    selectedNames[`endpoint:${slot.id}`],
                  ),
                ]}
                onValueChange={(value) => {
                  if (value === undefined) return;
                  setEndpointBindings({
                    ...endpointBindings,
                    [slot.id]: value,
                  });
                  setSelectedNames({
                    ...selectedNames,
                    [`endpoint:${slot.id}`]:
                      endpoints.find((e) => e.id === value)?.name || value,
                  });
                }}
                disabled={select.isPending || !open}
              />
            </label>
          ))}
          {targetMode === "existing" && chosen?.spec.resourceSlots?.map((slot) => (
            <label
              key={slot.id}
              className="standalone-label grid min-w-0 gap-2 text-sm font-medium"
            >
              {slot.name}
              <ChoiceSelect
                aria-label={slot.name}
                value={resourceBindings[slot.id]}
                placeholder={
                  sharedResourceMap.has(slot.id)
                    ? "默认使用平台共享规则（可覆盖）"
                    : "绑定配置中引用的规则文件"
                }
                options={[
                  ...resources.map((r) => ({
                    value: r.id,
                    label: personalResourceIds.has(r.id)
                      ? r.name || r.id
                      : `${r.name || r.id}（平台共享）`,
                  })),
                  ...unavailableOptions(
                    resourceBindings[slot.id],
                    resources,
                    !catalogReady(profiles),
                    selectedNames[`resource:${slot.id}`],
                  ),
                ]}
                onValueChange={(value) => {
                  if (value === undefined) return;
                  setResourceBindings({
                    ...resourceBindings,
                    [slot.id]: value,
                  });
                  setSelectedNames({
                    ...selectedNames,
                    [`resource:${slot.id}`]:
                      resources.find((r) => r.id === value)?.name || value,
                  });
                }}
                disabled={select.isPending || !open}
              />
            </label>
          ))}
          {chosen?.spec.stickyOptions && (
            <div className="space-y-2.5 rounded-lg border bg-muted/20 p-3.5">
              <span className="text-xs font-medium text-muted-foreground">
                出口粘性策略
              </span>
              <div className="flex items-start justify-between gap-4">
                <div className="min-w-0 space-y-0.5">
                  <span className="text-sm font-medium text-foreground">
                    同地区粘性（故障转移）
                  </span>
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    同一地区固定当前可用出口 IP，整机不可达才切同地区备机；关闭则按最低延迟自动测速。
                  </p>
                </div>
                <Switch
                  aria-label="同地区粘性（故障转移）"
                  disabled={select.isPending || !open}
                  checked={
                    (customSticky?.regionMode ??
                      chosen.spec.stickyOptions.regionMode) !== "url-test"
                  }
                  onCheckedChange={(checked) => {
                    const baseOpts = chosen.spec.stickyOptions!;
                    const prevLanding =
                      customSticky?.landingGroups ??
                      (baseOpts.landingGroups !== false);
                    setCustomSticky({
                      ...baseOpts,
                      regionMode: checked ? "sticky" : "url-test",
                      landingGroups: prevLanding,
                    });
                  }}
                />
              </div>
              <div className="flex items-start justify-between gap-4 border-t border-border/60 pt-2.5">
                <div className="min-w-0 space-y-0.5">
                  <span className="text-sm font-medium text-foreground">
                    落地节点粘性（单机多协议聚合）
                  </span>
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    同一落地出口的多协议与中转线路自动聚合成单机粘性组，供代理与 AI 策略组锁死单一出口 IP。
                  </p>
                </div>
                <Switch
                  aria-label="落地节点粘性（单机多协议聚合）"
                  disabled={select.isPending || !open}
                  checked={
                    (customSticky?.landingGroups ??
                      chosen.spec.stickyOptions.landingGroups) !== false
                  }
                  onCheckedChange={(checked) => {
                    const baseOpts = chosen.spec.stickyOptions!;
                    const prevRegion =
                      customSticky?.regionMode ??
                      (baseOpts.regionMode || "sticky");
                    setCustomSticky({
                      ...baseOpts,
                      regionMode: prevRegion,
                      landingGroups: checked,
                    });
                  }}
                />
              </div>
            </div>
          )}
          <Notice tone="info" title="只更新选中的草稿">
            <p>你已添加的订阅来源与连接凭据会原样保留，线上订阅在单独确认发布前不会改变：</p>
            <ul>
              <li>首次应用或切换为其他模板时，将采用新模板的分流结构与默认设置。</li>
              <li>跟进同一模板的新版本时，会尽量保留你可合并的本地自定义修改。</li>
            </ul>
          </Notice>
        </div>
      </>
      <div className="form-footer mt-6 flex flex-wrap items-center justify-end gap-2">
        <ActionButton
          disabled={select.isPending || !open}
          onClick={close}
          variant="outline"
        >
          取消
        </ActionButton>
        <ActionButton
          ref={submitButton}
          disabled={!open || (!select.isPending && !complete)}
          aria-label="应用模板到草稿"
          aria-busy={select.isPending}
          onClick={() => {
            if (
              !active.current ||
              !open ||
              submitting.current ||
              !complete ||
              select.isPending ||
              confirming
            )
              return;
            submitting.current = true;
            const submit = submitButton.current;
            const dialog = submit?.closest('[role="dialog"],[data-task-overlay="page"]');
            if (submit && dialog?.contains(document.activeElement))
              submit.focus();
            select.mutate({
              templateId: template.id,
              ...(targetMode === "new"
                ? { createNew: { kind: template.kind, name: newDraftName.trim() } }
                : {}),
              input: {
                version: chosen!.version,
                mode,
                targetId: targetMode === "existing" ? targetId : undefined,
                target: targetMode === "existing" ? target?.target : undefined,
                bindings: structuredClone({
                  endpoints: targetMode === "existing" ? endpointBindings : {},
                  resources: targetMode === "existing" ? resourceBindings : {},
                  ...(chosen?.spec.stickyOptions && customSticky
                    ? { stickyOptions: customSticky }
                    : {}),
                }),
              },
            });
          }}
          variant="default"
          pending={!!select.isPending}
        >
          {targetMode === "new" ? "新建并应用模板" : "应用模板到草稿"}
        </ActionButton>
      </div>
    </TaskDialog>
  );
}
function PublishTemplate({
  initialTemplate,
  templates,
  profiles,
  collections,
  onClose,
}: {
  initialTemplate?: Template;
  templates: TemplateCatalog<Template>;
  profiles: TemplateCatalog<Profile>;
  collections: TemplateCatalog<Collection>;
  onClose: () => void;
}) {
  const initialSpecJson = initialTemplate
    ? JSON.stringify(initialTemplate.spec, null, 2)
    : null;
  const initialVisibility: TemplateVisibility =
    initialTemplate?.visibility === "private" ? "private" : "public";
  const [kind, setKind] = useState<Kind>(initialTemplate?.kind ?? "processing-preset");
  const [existing, setExisting] = useState<string | undefined>(initialTemplate?.id);
  const [selectedIdentity, setSelectedIdentity] = useState<Pick<Template, "name" | "version"> | undefined>(initialTemplate);
  const [visibility, setVisibility] = useState<TemplateVisibility>(initialVisibility);
  const [targetId, setTargetId] = useState<string>();
  const [selectedSourceName, setSelectedSourceName] = useState<string>();
  const [name, setName] = useState(initialTemplate?.name ?? "");
  const [spec, setSpec] = useState<string | null>(initialSpecJson);
  const [reviewed, setReviewed] = useState(false);
  const [specError, setSpecError] = useState<string | null>(null);
  const specEditor = useRef<HTMLTextAreaElement>(null);
  const revision = useRef(0);
  const extracting = useRef<number | null>(null);
  const [extractionError, setExtractionError] = useState<Error | null>(null);
  const [open, setOpen] = useState(true);
  const submitting = useRef(false);
  const submitButton = useRef<HTMLButtonElement>(null);
  const active = useRef(true);
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
      revision.current++;
    };
  }, []);
  const { confirm, confirming } = useDiscardConfirmation("publish-template");
  const client = useQueryClient();
  const message = toast;
  const selected = templates.data?.find((t) => t.id === existing);
  const publicationTargetReady =
    !existing || (catalogReady(templates) && !!selected);
  const missingPublicationTarget =
    !!existing && catalogReady(templates) && !selected;
  const nextVersion = existing
    ? (selected?.version ?? selectedIdentity?.version ?? 0) + 1
    : 1;
  const sources: TemplateCatalog<Profile | Collection> =
    kind === "processing-preset" ? collections : profiles;
  const sourceLabel = kind === "processing-preset" ? "节点集合" : "客户端配置";
  const source = sources.data?.find((item) => item.id === targetId);
  const sourceReady = catalogReady(sources) && !!source;
  const missingSource = !!targetId && catalogReady(sources) && !source;
  const sanitize = useMutation({
    mutationFn: async ({ version, kind, targetId }: {
      version: number;
      kind: Kind;
      targetId: string;
    }) => {
      return {
        value: await post<{
          spec: Spec;
        }>("/admin/templates/sanitize", {
          kind,
          targetId,
        }),
        version,
      };
    },
    onSuccess: ({ value, version }) => {
      if (!active.current || version !== revision.current || extracting.current !== version) return;
      setSpecError(null);
      setSpec(JSON.stringify(value.spec, null, 2));
      setReviewed(false);
    },
    onError: (error, { version }) => {
      if (!active.current || version !== revision.current || extracting.current !== version) return;
      setExtractionError(error);
    },
    onSettled: (_value, _error, { version }) => {
      if (extracting.current === version) extracting.current = null;
    },
  });
  const publish = useMutation({
    onSettled: () => {
      submitting.current = false;
    },
    mutationFn: (submission: {
      id: string;
      name: string;
      kind: Kind;
      visibility?: TemplateVisibility;
      expectedVersion: number;
      spec: unknown;
    }) => {
      return post("/admin/templates", submission);
    },
    onSuccess: () => {
      client.invalidateQueries({ queryKey: ["templates"] });
      client.invalidateQueries({ queryKey: ["template-versions"] });
      if (!active.current) return;
      message.success("模板新版本已发布");
      setOpen(false);
    },
  });
  const updateMetadata = useMutation({
    onSettled: () => {
      submitting.current = false;
    },
    mutationFn: (submission: {
      id: string;
      name: string;
      visibility: TemplateVisibility;
    }) => {
      return put(`/admin/templates/${encodeURIComponent(submission.id)}`, {
        name: submission.name,
        visibility: submission.visibility,
      });
    },
    onSuccess: () => {
      client.invalidateQueries({ queryKey: ["templates"] });
      client.invalidateQueries({ queryKey: ["template-versions"] });
      if (!active.current) return;
      message.success("模板信息已更新");
      setOpen(false);
    },
  });
  const isEditingInitial = !!initialTemplate && existing === initialTemplate.id;
  const metadataChanged =
    isEditingInitial &&
    (name.trim() !== initialTemplate.name || visibility !== initialVisibility);
  const specChanged = !isEditingInitial || spec !== initialSpecJson;
  const metadataOnlySave = isEditingInitial && !specChanged;
  const busy = publish.isPending || updateMetadata.isPending;
  const dirty = isEditingInitial
    ? name !== initialTemplate.name ||
      visibility !== initialVisibility ||
      spec !== initialSpecJson ||
      !!targetId
    : !!existing ||
      !!targetId ||
      name !== "" ||
      spec !== null ||
      kind !== "processing-preset" ||
      visibility !== "public";
  useUnsavedChanges(open && (dirty || busy));
  const close = () => {
    if (!open || submitting.current || busy || confirming) return;
    if (!dirty) return setOpen(false);
    confirm(
      {
        title: "放弃未发布的模板修改？",
        description: "当前模板修改尚未发布。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
        contentProps: { onFocusCapture: revealFocusedModalAction },
      },
      () => setOpen(false),
    );
  };
  return (
    <TaskPage
      title={isEditingInitial ? "编辑模板" : "发布共享模板"}
      open={open}
      footer={null}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) close();
      }}
      pending={busy}
      onClosed={() => {
        if (active.current) onClose();
      }}
      size="lg"
    >
      <ErrorNotice error={extractionError || publish.error || updateMetadata.error} />
      <>
        <div className="space-y-5">
          <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
            发布位置
            <ChoiceSelect
              aria-label="发布位置"
              value={existing}
              clearable
              placeholder="创建新模板"
              options={[
                ...(templates.data || []).map((t) => ({
                  value: t.id,
                  label: (
                    <Metadata className="flex-col items-start">
                      <span>{t.name}</span>
                      <span className="text-muted-foreground">{`v${t.version}`}</span>
                    </Metadata>
                  ),
                })),
                ...(existing && !selected
                  ? [{
                      value: existing,
                      label: (
                        <Metadata className="flex-col items-start">
                          <span>{selectedIdentity?.name || existing}</span>
                          <span className="text-muted-foreground">
                            {catalogReady(templates) ? "已不可用" : "暂不可用"}
                          </span>
                        </Metadata>
                      ),
                      disabled: true,
                    }]
                  : []),
              ]}
              onValueChange={(id) => {
                if (submitting.current) return;
                revision.current++;
                setExtractionError(null);
                setExisting(id);
                const t = templates.data?.find((t) => t.id === id);
                setSelectedIdentity(t);
                setKind(t?.kind || "processing-preset");
                setName(t?.name || "");
                setVisibility(t?.visibility === "private" ? "private" : "public");
                setTargetId(undefined);
                setSelectedSourceName(undefined);
                setSpecError(null);
                setSpec(null);
                setReviewed(false);
              }}
              disabled={publish.isPending || !open}
            />
          </label>
          <TemplateCatalogNotice query={templates} label="模板列表" />
          {missingPublicationTarget && (
            <Notice tone="warning">
              <p>所选模板已不可用。重新加载模板列表，或选择其他发布位置。</p>
              <ActionButton
                variant="link"
                onClick={() => void templates.refetch()}
              >
                重新加载模板列表
              </ActionButton>
            </Notice>
          )}
          <div className="form-grid grid gap-4 sm:grid-cols-2 [&>label]:grid [&>label]:gap-2 [&>label]:text-sm">
            <label>
              模板名称
              <Input
                value={name}
                onChange={(e) => setName(e.target.value)}
                disabled={publish.isPending || !open}
              />
            </label>
            <label>
              模板类型
              <ChoiceSelect
                aria-label="模板类型"
                disabled={!!existing || publish.isPending || !open}
                value={kind}
                options={[
                  { value: "processing-preset", label: "节点处理预设" },
                  { value: "client-profile", label: "客户端配置模板" },
                ]}
                onValueChange={(value) => {
                  if (value === undefined || submitting.current) return;
                  revision.current++;
                  setExtractionError(null);
                  setKind(value);
                  setTargetId(undefined);
                  setSelectedSourceName(undefined);
                  setSpecError(null);
                  setSpec(null);
                  setReviewed(false);
                }}
              />
            </label>
          </div>
          <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
            可见性
            <ChoiceSelect
              aria-label="模板可见性"
              value={visibility}
              options={[
                { value: "public", label: "平台公开（所有成员可见并使用）" },
                { value: "private", label: "仅管理员可见" },
              ]}
              onValueChange={(value) => {
                if (!value || submitting.current) return;
                setVisibility(value as TemplateVisibility);
              }}
              disabled={busy || !open}
            />
          </label>
          <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
            从自己的已保存配置提取
            <ChoiceSelect
              aria-label="从自己的已保存配置提取"
              value={targetId}
              options={[
                ...(sources.data || []).map((item) => ({
                  value: item.id,
                  label: item.name,
                })),
                ...(targetId && !source
                  ? [{
                      value: targetId,
                      label: (
                        <Metadata className="flex-col items-start">
                          <span>{selectedSourceName || targetId}</span>
                          <span className="text-muted-foreground">
                            {catalogReady(sources) ? "已不可用" : "暂不可用"}
                          </span>
                        </Metadata>
                      ),
                      disabled: true,
                    }]
                  : []),
              ]}
              onValueChange={(v) => {
                if (v === undefined || submitting.current) return;
                revision.current++;
                setExtractionError(null);
                setTargetId(v);
                setSelectedSourceName(
                  sources.data?.find((item) => item.id === v)?.name,
                );
                setSpecError(null);
                setSpec(null);
                setReviewed(false);
              }}
              disabled={publish.isPending || !open || !catalogReady(sources)}
            />
          </label>
          <TemplateCatalogNotice query={sources} label={`${sourceLabel}列表`} />
          {catalogReady(sources) && !sources.data?.length && !targetId && (
            <p role="status">暂无已保存的{sourceLabel}，请先创建并保存。</p>
          )}
          {missingSource && (
            <Notice tone="warning">
              <p>所选{sourceLabel}已不可用。重新加载列表，或选择其他已保存配置。</p>
              <ActionButton
                variant="link"
                onClick={() => void sources.refetch()}
              >
                重新加载{sourceLabel}
              </ActionButton>
            </Notice>
          )}
          <div className="flex flex-wrap items-center gap-2">
            <ActionButton
              disabled={!sourceReady || busy || !open}
              onClick={() => {
                if (!active.current || !open || submitting.current || extracting.current !== null || !targetId || !sourceReady) return;
                const version = ++revision.current;
                extracting.current = version;
                setExtractionError(null);
                setReviewed(false);
                sanitize.mutate({ version, kind, targetId });
              }}
              variant="outline"
              pending={!!sanitize.isPending}
            >
              提取可共享结构
            </ActionButton>
            {selected && spec === null && (
              <ActionButton
                disabled={busy || !open}
                variant="outline"
                onClick={() => {
                  setSpecError(null);
                  setSpec(JSON.stringify(selected.spec, null, 2));
                  setReviewed(false);
                }}
              >
                载入当前版本结构
              </ActionButton>
            )}
          </div>
          {spec !== null && (
            <>
              <p className="muted text-sm text-muted-foreground">
                连接和资源地址已替换成绑定位置。请检查名称、规则和 DNS
                地址，不要公开私人信息。
              </p>
              <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                共享结构
                <Textarea
                  ref={specEditor}
                  aria-invalid={specError ? true : undefined}
                  aria-describedby={specError ? "template-structure-error" : undefined}
                  rows={14}
                  className="json-editor min-h-48 font-mono text-xs"
                  value={spec}
                  onChange={(e) => {
                    if (submitting.current) return;
                    revision.current++;
                    setExtractionError(null);
                    setSpecError(null);
                    setSpec(e.target.value);
                    setReviewed(false);
                  }}
                  disabled={publish.isPending || !open}
                />
              </label>
              {specError && (
                <p id="template-structure-error" role="alert" className="text-sm text-destructive">
                  {specError}
                </p>
              )}
              {!metadataOnlySave && (
                <Label className="flex items-start gap-3 rounded-lg border bg-muted/30 p-4 text-sm leading-relaxed">
                  <Checkbox
                    checked={reviewed}
                    onCheckedChange={(checked) => {
                      if (submitting.current || extracting.current !== null) return;
                      setReviewed(checked === true);
                    }}
                    disabled={busy || sanitize.isPending || !open}
                  />
                  我已检查内容，确认可以供工作空间用户使用
                </Label>
              )}
            </>
          )}
        </div>
      </>
      <div className="form-footer mt-6 flex flex-wrap items-center justify-end gap-2">
        <ActionButton
          disabled={busy || !open}
          onClick={close}
          variant="outline"
        >
          取消
        </ActionButton>
        <ActionButton
          ref={submitButton}
          aria-label={metadataOnlySave ? "保存修改" : `发布 v${nextVersion}`}
          aria-busy={busy}
          disabled={
            !open ||
            !publicationTargetReady ||
            sanitize.isPending ||
            (!busy &&
              (metadataOnlySave
                ? !name.trim() || !metadataChanged
                : !reviewed || !name.trim() || !spec))
          }
          onClick={() => {
            if (
              !active.current ||
              !open ||
              submitting.current ||
              extracting.current !== null ||
              busy ||
              confirming ||
              !publicationTargetReady ||
              !name.trim()
            )
              return;
            if (metadataOnlySave) {
              if (!metadataChanged || !existing) return;
              submitting.current = true;
              updateMetadata.mutate({
                id: existing,
                name: name.trim(),
                visibility,
              });
              return;
            }
            if (!reviewed || !spec) return;
            let parsed: unknown;
            try {
              parsed = JSON.parse(spec);
            } catch {
              setSpecError("模板结构不是有效的 JSON，请先修正。");
              specEditor.current?.focus();
              return;
            }
            setSpecError(null);
            submitting.current = true;
            const submit = submitButton.current;
            const dialog = submit?.closest('[role="dialog"],[data-task-overlay="page"]');
            if (submit && dialog?.contains(document.activeElement))
              submit.focus();
            publish.mutate({
              id: existing ?? newID("template"),
              name: name.trim(),
              kind,
              ...(visibility !== "public" || initialVisibility !== "public"
                ? { visibility }
                : {}),
              expectedVersion: selected?.version || 0,
              spec: parsed,
            });
          }}
          variant="default"
          pending={!!busy}
        >
          {metadataOnlySave ? "保存修改" : `发布 v${nextVersion}`}
        </ActionButton>
      </div>
    </TaskPage>
  );
}
