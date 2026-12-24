import { useEffect, useId, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { CheckCircle2, Eye, SlidersHorizontal } from "lucide-react";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Switch } from "@/components/ui/switch";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { list, post, request, saveRecord } from "./api";
import { useOptionalSessionAccess } from "./SessionBoundary";
import { inferSubscriptionTarget } from "./client-targets";
import { ErrorNotice, QueryState } from "./components";
import { emptyProfile, newID } from "./model";
import { invalidateOutputInputs } from "./output-comparison";
import { sourceSelectionIssue, sourceSelectionLabel } from "./SourceSelectionIssues";
import type {
  ActionRef,
  Collection,
  Group,
  Output,
  OutputCreation,
  PlatformEntry,
  Preview,
  Profile,
  Rule,
  RuleResource,
  Runtime,
  Source,
  StickyOptions,
} from "./types";

export interface QuickSubscriptionSeed {
  sourceId?: string;
  collectionId?: string;
}

type ExternalOriginKind = "source" | "collection";

interface QuickTemplate {
  id: string;
  name: string;
  kind: "processing-preset" | "client-profile";
  version: number;
  spec?: {
    stickyOptions?: StickyOptions;
    endpointSlots?: { id: string; name: string }[];
    resourceSlots?: { id: string; name: string }[];
    groups?: Group[];
    rules?: Rule[];
    defaultAction?: ActionRef;
    runtime?: Runtime;
  };
}

function isUsableSource(source: Source): boolean {
  return (
    source.enabled &&
    !sourceSelectionIssue(source) &&
    (source.snapshot?.endpoints?.length ?? 0) > 0
  );
}

function isDirectlyApplicableTemplate(
  template: QuickTemplate,
  sharedResources: Map<string, RuleResource>,
): boolean {
  if (template.kind !== "client-profile") return false;
  if (template.spec?.endpointSlots?.length) return false;
  const resourceSlots = template.spec?.resourceSlots ?? [];
  return resourceSlots.every((slot) => sharedResources.has(slot.id));
}

export function QuickSubscriptionDialog({
  open,
  seed,
  onClose,
  onPublished,
  onOpenFullEditor,
  onImportSource,
}: {
  open: boolean;
  seed?: QuickSubscriptionSeed;
  onClose: () => void;
  onPublished: (output: Output) => void;
  onOpenFullEditor: (draft: Profile, persisted?: boolean) => void;
  onImportSource?: () => void;
}) {
  const isAdmin = useOptionalSessionAccess()?.snapshot.session?.user.role === "admin";
  const nameId = useId();
  const modeId = useId();
  const client = useQueryClient();

  const sources = useQuery({
    queryKey: ["sources"],
    queryFn: () => list<Source>("/me/sources"),
    enabled: open,
  });
  const collections = useQuery({
    queryKey: ["collections"],
    queryFn: () => list<Collection>("/me/collections"),
    enabled: open,
  });
  const entries = useQuery({
    queryKey: ["platform-entries"],
    queryFn: () => list<PlatformEntry>("/me/platform-entries"),
    enabled: open,
  });
  const templates = useQuery({
    queryKey: ["templates"],
    queryFn: () => list<QuickTemplate>("/templates"),
    enabled: open,
  });
  const sharedResources = useQuery({
    queryKey: ["shared-resources"],
    queryFn: () => list<RuleResource>("/shared-resources"),
    enabled: open,
  });
  const sharedResourceMap = new Map(
    (sharedResources.data || []).map((item) => [item.id, item]),
  );

  const [externalKind, setExternalKind] = useState<ExternalOriginKind>("source");
  const [selectedEntries, setSelectedEntries] = useState<string[]>([]);
  const [selectedSources, setSelectedSources] = useState<string[]>([]);
  const [selectedCollectionId, setSelectedCollectionId] = useState<string>("");
  const [mode, setMode] = useState<"full" | "nodes-only">("full");
  const [includeRuntime, setIncludeRuntime] = useState<boolean>(true);
  const [regionSticky, setRegionSticky] = useState<boolean>(true);
  const [landingSticky, setLandingSticky] = useState<boolean>(true);
  const [selectedTemplateId, setSelectedTemplateId] = useState<string>("blank");
  const [name, setName] = useState("日常订阅");
  const [nameEdited, setNameEdited] = useState(false);

  const profileIdRef = useRef(newID("profile"));
  const outputIdRef = useRef(newID("output"));
  const initializedSeedKey = useRef<string | null>(null);
  const autoSelected = useRef(false);
  const autoSelectedTemplate = useRef(false);
  const orphanProfileIdRef = useRef<string | null>(null);
  const [savedProfile, setSavedProfile] = useState<Profile | null>(null);
  const [preview, setPreview] = useState<Preview | null>(null);
  const [reviewedCreation, setReviewedCreation] = useState<OutputCreation | null>(null);

  const availableTemplates = (templates.data || []).filter((item) =>
    isDirectlyApplicableTemplate(item, sharedResourceMap),
  );
  const slotRequiredTemplates = (templates.data || []).filter(
    (item) =>
      item.kind === "client-profile" &&
      !isDirectlyApplicableTemplate(item, sharedResourceMap),
  );
  const chosenTemplate =
    selectedTemplateId !== "blank"
      ? availableTemplates.find((item) => item.id === selectedTemplateId)
      : undefined;

  const cleanupOrphanProfile = (clearState = true) => {
    const orphanId = orphanProfileIdRef.current;
    if (!orphanId) return;
    orphanProfileIdRef.current = null;
    if (clearState) setSavedProfile(null);
    void request(`/me/profiles/${encodeURIComponent(orphanId)}`, {
      method: "DELETE",
    })
      .then(() => client.invalidateQueries({ queryKey: ["profiles"] }))
      .catch(() => undefined);
  };

  useEffect(() => {
    return () => {
      cleanupOrphanProfile(false);
    };
  }, []);

  // Reset dialog state on open or when seed changes.
  useEffect(() => {
    if (!open) {
      cleanupOrphanProfile();
      initializedSeedKey.current = null;
      autoSelected.current = false;
      autoSelectedTemplate.current = false;
      setPreview(null);
      setReviewedCreation(null);
      setSavedProfile(null);
      return;
    }
    const seedKey = `${seed?.sourceId || ""}:${seed?.collectionId || ""}`;
    if (initializedSeedKey.current === seedKey) return;
    initializedSeedKey.current = seedKey;
    cleanupOrphanProfile();
    profileIdRef.current = newID("profile");
    outputIdRef.current = newID("output");
    setSavedProfile(null);
    setPreview(null);
    setReviewedCreation(null);
    setMode("full");
    setIncludeRuntime(true);
    setRegionSticky(true);
    setLandingSticky(true);
    setSelectedTemplateId("blank");
    autoSelectedTemplate.current = false;
    setNameEdited(false);

    if (seed?.collectionId) {
      setExternalKind("collection");
      setSelectedCollectionId(seed.collectionId);
      setSelectedSources([]);
      setSelectedEntries([]);
      autoSelected.current = true;
    } else if (seed?.sourceId) {
      setExternalKind("source");
      setSelectedSources([seed.sourceId]);
      setSelectedCollectionId("");
      setSelectedEntries([]);
      autoSelected.current = true;
    } else {
      setExternalKind("source");
      setSelectedEntries([]);
      setSelectedSources([]);
      setSelectedCollectionId("");
      setName("日常订阅");
      autoSelected.current = false;
    }
  }, [open, seed?.sourceId, seed?.collectionId]);

  // Auto-select the first available connection origin once queries resolve.
  useEffect(() => {
    if (!open || autoSelected.current) return;
    const allQueriesSettled = !entries.isPending && !sources.isPending && !collections.isPending;
    if (!allQueriesSettled) return;

    const availableEntries = entries.data || [];
    const usableSources = (sources.data || []).filter(isUsableSource);
    const availableCollections = collections.data || [];

    if (availableEntries.length > 0) {
      const readyEntries = availableEntries.filter(
        (item) => item.status !== "pending-deployment",
      );
      setSelectedEntries(
        (readyEntries.length > 0 ? readyEntries : availableEntries).map(
          (item) => item.id,
        ),
      );
      autoSelected.current = true;
    } else if (usableSources.length > 0) {
      setExternalKind("source");
      setSelectedSources([usableSources[0].id]);
      autoSelected.current = true;
    } else if (availableCollections.length > 0) {
      setExternalKind("collection");
      setSelectedCollectionId(availableCollections[0].id);
      autoSelected.current = true;
    }
  }, [open, entries.isPending, entries.data, sources.isPending, sources.data, collections.isPending, collections.data]);

  // Auto-select the first available client-profile template if one exists.
  useEffect(() => {
    if (
      !open ||
      autoSelectedTemplate.current ||
      templates.isPending ||
      sharedResources.isPending
    )
      return;
    autoSelectedTemplate.current = true;
    if (availableTemplates.length > 0) {
      const first = availableTemplates[0];
      setSelectedTemplateId(first.id);
      if (first.spec?.stickyOptions) {
        setRegionSticky(first.spec.stickyOptions.regionMode !== "url-test");
        setLandingSticky(first.spec.stickyOptions.landingGroups !== false);
      }
    }
  }, [open, templates.isPending, sharedResources.isPending, availableTemplates]);

  // Keep suggested default name synced with selected source/collection until user edits it.
  useEffect(() => {
    if (!open || nameEdited) return;
    if (externalKind === "collection" && selectedCollectionId && selectedEntries.length === 0) {
      const col = collections.data?.find((item) => item.id === selectedCollectionId);
      setName(col?.name ? `${col.name} 订阅` : "日常订阅");
      return;
    }
    if (externalKind === "source" && selectedSources.length === 1 && selectedEntries.length === 0) {
      const src = sources.data?.find((item) => item.id === selectedSources[0]);
      setName(src?.name ? `${src.name} 订阅` : "日常订阅");
      return;
    }
    const externalCount =
      externalKind === "collection" ? (selectedCollectionId ? 1 : 0) : selectedSources.length;
    if (selectedEntries.length > 0 && externalCount > 0) {
      setName("聚合订阅");
      return;
    }
    if (externalKind === "source" && selectedSources.length > 1) {
      setName("聚合订阅");
      return;
    }
    setName("日常订阅");
  }, [
    open,
    nameEdited,
    externalKind,
    selectedCollectionId,
    selectedSources,
    selectedEntries,
    sources.data,
    collections.data,
  ]);

  const invalidateReview = () => {
    setPreview(null);
    setReviewedCreation(null);
  };

  const buildDraftProfile = (): Profile => {
    const base = emptyProfile();
    const id = savedProfile?.id || profileIdRef.current;
    const trimmedName = name.trim() || "日常订阅";
    const groupId = "quick_proxy_select";
    const isFull = mode === "full";
    const templateSpec = isFull && chosenTemplate?.spec ? chosenTemplate.spec : undefined;

    const groups: Group[] = !isFull
      ? []
      : templateSpec?.groups?.length
        ? structuredClone(templateSpec.groups).map((g) => ({
            ...g,
            members: g.members ?? [],
            ...(g.kind !== "manual"
              ? {
                  testUrl: g.testUrl || "https://www.gstatic.com/generate_204",
                  intervalSeconds: g.intervalSeconds || 300,
                }
              : {}),
          }))
        : [
            {
              id: groupId,
              name: "节点选择",
              kind: "manual",
              members: [],
              dynamic: {},
            },
          ];

    const resources: RuleResource[] =
      isFull && templateSpec?.resourceSlots?.length
        ? templateSpec.resourceSlots
            .map((slot) => sharedResourceMap.get(slot.id))
            .filter((item): item is RuleResource => !!item)
            .map((item) => {
              const copy = structuredClone(item);
              delete copy.ownerId;
              return copy;
            })
        : [];

    const rules: Rule[] =
      isFull && templateSpec?.rules?.length ? structuredClone(templateSpec.rules) : [];

    const defaultAction: ActionRef = !isFull
      ? { kind: "direct" }
      : templateSpec?.defaultAction
        ? structuredClone(templateSpec.defaultAction)
        : { kind: "group", ref: groupId };

    const runtime: Runtime = !isFull || !includeRuntime
      ? { mixedPort: 0 }
      : templateSpec?.runtime
        ? { ...base.ir.runtime, ...structuredClone(templateSpec.runtime) }
        : base.ir.runtime;

    const stickyOptions: StickyOptions | undefined =
      isFull && templateSpec?.stickyOptions
        ? {
            ...structuredClone(templateSpec.stickyOptions),
            regionMode: regionSticky ? "sticky" : "url-test",
            landingGroups: landingSticky,
          }
        : undefined;

    const activeSourceIds = new Set(
      externalKind === "collection"
        ? (collections.data?.find((c) => c.id === selectedCollectionId)?.sources ?? []).map(
            (item) => item.sourceId,
          )
        : selectedSources,
    );
    const selectedExternalEndpoints = (sources.data ?? [])
      .filter((s) => activeSourceIds.has(s.id))
      .flatMap((s) => s.snapshot?.endpoints ?? []);
    const target = inferSubscriptionTarget({
      ir: { endpoints: selectedExternalEndpoints, groups },
    });

    return {
      ...base,
      ...(savedProfile?.revisionToken ? { revisionToken: savedProfile.revisionToken } : {}),
      id,
      name: trimmedName,
      target,
      mode,
      collectionId: externalKind === "collection" ? selectedCollectionId || undefined : undefined,
      sourceIds: externalKind === "source" ? selectedSources : [],
      platformEntryIds: selectedEntries,
      ir: {
        ...base.ir,
        ...(stickyOptions ? { stickyOptions } : {}),
        id,
        name: trimmedName,
        endpoints: [],
        resources,
        groups,
        rules,
        defaultAction,
        runtime,
      },
    };
  };

  const hasSelection =
    selectedEntries.length > 0 ||
    (externalKind === "source" && selectedSources.length > 0) ||
    (externalKind === "collection" && !!selectedCollectionId);

  const reviewMutation = useMutation({
    mutationFn: async () => {
      const profilePayload = buildDraftProfile();
      const checked = await post<Preview>("/me/profiles/preview", profilePayload);
      if (checked.valid !== true || !checked.artifacts?.length) {
        throw new Error("这份订阅未通过检查，请确认所选连接和客户端设置。");
      }
      const creation: OutputCreation = {
        id: outputIdRef.current,
        name: profilePayload.name,
        profileId: profilePayload.id,
        target: profilePayload.target,
        mode: profilePayload.mode || mode,
      };
      return { checked, creation };
    },
    onSuccess: ({ checked, creation }) => {
      setPreview(checked);
      setReviewedCreation(creation);
    },
  });

  const publishMutation = useMutation({
    onMutate: () => invalidateOutputInputs(client),
    onSettled: () => invalidateOutputInputs(client),
    mutationFn: async (): Promise<{ kind: "published"; output: Output }> => {
      const profilePayload = buildDraftProfile();
      // Auto-check subscription compatibility before persisting and publishing.
      if (!preview?.valid) {
        const checked = await post<Preview>("/me/profiles/preview", profilePayload);
        if (checked.valid !== true || !checked.artifacts?.length) {
          throw new Error("这份订阅未通过兼容检查，请确认所选连接和客户端设置。");
        }
        setPreview(checked);
      }
      const createdFreshProfile = !savedProfile;
      const persisted = await saveRecord<Profile>(
        "me/profiles",
        profilePayload,
        createdFreshProfile,
      );
      orphanProfileIdRef.current = persisted.id;
      setSavedProfile(persisted);
      const creation: OutputCreation = {
        id: reviewedCreation?.id || outputIdRef.current,
        name: profilePayload.name,
        profileId: persisted.id,
        target: profilePayload.target,
        mode: profilePayload.mode || mode,
      };
      try {
        const created = await post<Output>("/me/outputs", creation);
        orphanProfileIdRef.current = null;
        setSavedProfile(null);
        return { kind: "published", output: created };
      } catch (err) {
        if (createdFreshProfile) {
          await request(`/me/profiles/${encodeURIComponent(persisted.id)}`, {
            method: "DELETE",
          })
            .then(() => {
              orphanProfileIdRef.current = null;
              setSavedProfile(null);
            })
            .catch(() => undefined);
        }
        throw err;
      }
    },
    onSuccess: (result) => {
      void client.invalidateQueries({ queryKey: ["outputs"] });
      void client.invalidateQueries({ queryKey: ["profiles"] });
      toast.success("订阅已发布");
      onPublished(result.output);
    },
  });

  const busy = reviewMutation.isPending || publishMutation.isPending;
  const inventoryPending = entries.isPending || sources.isPending || collections.isPending;
  const inventoryError = entries.error || sources.error || collections.error;
  const totalAvailableCount =
    (entries.data?.length ?? 0) +
    (sources.data?.length ?? 0) +
    (collections.data?.length ?? 0);

  const entryOptions = (entries.data || []).map((entry) => ({
    value: entry.id,
    label:
      entry.status === "pending-deployment"
        ? `${entry.name}（待同步生效）`
        : entry.name,
  }));
  const sourceOptions = (sources.data || []).map((source) => ({
    value: source.id,
    label: sourceSelectionLabel(source, sources.isSuccess),
    disabled: !!sourceSelectionIssue(source),
  }));
  const collectionOptions = (collections.data || []).map((collection) => ({
    value: collection.id,
    label: collection.name,
    description: `${(collection.sources ?? []).length} 个来源`,
  }));

  const hasExternalOptions = sourceOptions.length > 0 || collectionOptions.length > 0;
  const hasBothExternalKinds = sourceOptions.length > 0 && collectionOptions.length > 0;

  const templateOptions = [
    ...availableTemplates.map((item) => ({
      value: item.id,
      label: `${item.name}（v${item.version}）`,
    })),
    {
      value: "blank",
      label: "空白 / 全局代理（无分流规则）",
    },
  ];

  const handleClose = () => {
    if (busy) return;
    cleanupOrphanProfile();
    onClose();
  };

  return (
    <TaskDialog
      open={open}
      title="新建订阅"
      size="lg"
      pending={busy}
      bodyProps={{ className: "space-y-5" }}
      onOpenChange={(next) => {
        if (!next) handleClose();
      }}
      footer={
        <div className="flex w-full flex-wrap items-center justify-between gap-2">
          <ActionButton
            type="button"
            variant="ghost"
            disabled={busy}
            leadingIcon={<SlidersHorizontal aria-hidden="true" />}
            onClick={() => {
              const draft = buildDraftProfile();
              const persisted = !!savedProfile;
              orphanProfileIdRef.current = null;
              setSavedProfile(null);
              onOpenFullEditor(draft, persisted);
            }}
          >
            进入完整分流编辑器
          </ActionButton>
          <div className="flex flex-wrap items-center justify-end gap-2">
            <ActionButton
              type="button"
              variant="outline"
              disabled={busy}
              onClick={handleClose}
            >
              取消
            </ActionButton>
            <ActionButton
              type="button"
              variant="default"
              pending={publishMutation.isPending}
              disabled={busy || inventoryPending || !hasSelection || !name.trim()}
              onClick={(event) => {
                if (event.detail <= 1) publishMutation.mutate();
              }}
            >
              创建并获取订阅
            </ActionButton>
          </div>
        </div>
      }
    >
      <ErrorNotice error={reviewMutation.error || publishMutation.error} />
      <QueryState
        loading={inventoryPending}
        paused={entries.isPaused || sources.isPaused || collections.isPaused}
        loadingLayout="form"
        error={totalAvailableCount === 0 ? inventoryError : null}
        retry={() => {
          void entries.refetch();
          void sources.refetch();
          void collections.refetch();
        }}
      >
        {totalAvailableCount === 0 ? (
          <Notice
            tone="info"
            title="暂无可用的连接来源"
            action={
              onImportSource ? (
                <ActionButton
                  type="button"
                  variant="outline"
                  onClick={() => {
                    onClose();
                    onImportSource();
                  }}
                >
                  导入订阅来源
                </ActionButton>
              ) : undefined
            }
          >
            {isAdmin
              ? "可先导入订阅来源，或前往「线路」配置并分配平台线路。"
              : "可先导入订阅来源；如需平台线路，请联系管理员分配。"}
          </Notice>
        ) : (
          <div className="space-y-5">
            <div className="space-y-4">
              {entryOptions.length > 0 && (
                <label className="grid gap-2 text-sm font-medium">
                  <span>
                    平台线路
                    {hasExternalOptions && (
                      <span className="ml-1.5 text-xs font-normal text-muted-foreground">
                        可与下方外部来源同时组合
                      </span>
                    )}
                  </span>
                  <MultiChoice
                    aria-label="快速订阅平台线路"
                    placeholder="选择平台提供的线路（可选）"
                    options={entryOptions}
                    value={selectedEntries}
                    onValueChange={(values) => {
                      setSelectedEntries(values);
                      invalidateReview();
                    }}
                  />
                </label>
              )}

              {hasExternalOptions && (
                <div className="space-y-3">
                  {hasBothExternalKinds && (
                    <div className="space-y-2">
                      <span className="text-sm font-medium">外部节点来源</span>
                      <RadioGroup
                        aria-label="外部节点来源类型"
                        value={externalKind}
                        onValueChange={(value) => {
                          setExternalKind(value as ExternalOriginKind);
                          invalidateReview();
                          reviewMutation.reset();
                          publishMutation.reset();
                        }}
                        className="grid gap-2 sm:grid-cols-2"
                      >
                        <Label className="flex cursor-pointer items-center justify-between gap-2 rounded-lg border p-3 text-sm font-normal has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-primary/5">
                          <span>订阅来源（{sourceOptions.length}）</span>
                          <RadioGroupItem value="source" />
                        </Label>
                        <Label className="flex cursor-pointer items-center justify-between gap-2 rounded-lg border p-3 text-sm font-normal has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-primary/5">
                          <span>节点集合（{collectionOptions.length}）</span>
                          <RadioGroupItem value="collection" />
                        </Label>
                      </RadioGroup>
                    </div>
                  )}

                  {(externalKind === "source" || !collectionOptions.length) && sourceOptions.length > 0 && (
                    <label className="grid gap-2 text-sm font-medium">
                      选择订阅来源
                      <MultiChoice
                        aria-label="快速订阅来源"
                        placeholder="选择一个或多个外部来源（可选）"
                        options={sourceOptions}
                        value={selectedSources}
                        onValueChange={(values) => {
                          setExternalKind("source");
                          setSelectedSources(values);
                          invalidateReview();
                        }}
                      />
                    </label>
                  )}

                  {(externalKind === "collection" || !sourceOptions.length) && collectionOptions.length > 0 && (
                    <label className="grid gap-2 text-sm font-medium">
                      选择节点集合
                      <ChoiceSelect
                        aria-label="快速订阅节点集合"
                        placeholder="选择已保存的节点集合"
                        options={collectionOptions}
                        value={selectedCollectionId || undefined}
                        onValueChange={(value) => {
                          setExternalKind("collection");
                          setSelectedCollectionId(value || "");
                          invalidateReview();
                        }}
                      />
                    </label>
                  )}
                </div>
              )}
            </div>

            <label htmlFor={nameId} className="grid gap-2 text-sm font-medium">
              订阅名称
              <Input
                id={nameId}
                value={name}
                placeholder="例如：日常订阅"
                onChange={(event) => {
                  setName(event.target.value);
                  setNameEdited(true);
                  invalidateReview();
                }}
              />
            </label>

            <div className="space-y-3 rounded-lg border bg-card p-3.5">
              <div className="flex items-start justify-between gap-4">
                <div className="min-w-0 space-y-1">
                  <span id={modeId} className="text-sm font-medium">
                    下发客户端分流与运行配置
                  </span>
                  <p className="text-xs leading-relaxed text-muted-foreground">
                    {mode === "full"
                      ? chosenTemplate
                        ? `按请求客户端下发「${chosenTemplate.name}」的策略组、分流规则及已选运行项。`
                        : "按请求客户端下发「节点选择」策略组与已选运行项；关闭后仅下发代理节点（支持 Base64 / 通用分享链接）。"
                      : "当前已关闭客户端分流与运行配置，订阅仅导出代理连接，由客户端自行决定分流与本地入站。"}
                  </p>
                </div>
                <Switch
                  aria-label="下发客户端分流与运行配置"
                  checked={mode === "full"}
                  onCheckedChange={(checked) => {
                    setMode(checked ? "full" : "nodes-only");
                    invalidateReview();
                  }}
                />
              </div>

              {mode === "full" && (
                <div className="space-y-3 border-t pt-3">
                  <label className="grid gap-2 text-sm font-medium">
                    分流模板
                    <ChoiceSelect
                      aria-label="选择分流模板"
                      value={selectedTemplateId}
                      options={templateOptions}
                      onValueChange={(value) => {
                        if (!value) return;
                        setSelectedTemplateId(value);
                        const tpl = availableTemplates.find((item) => item.id === value);
                        if (tpl?.spec?.stickyOptions) {
                          setRegionSticky(tpl.spec.stickyOptions.regionMode !== "url-test");
                          setLandingSticky(tpl.spec.stickyOptions.landingGroups !== false);
                        }
                        invalidateReview();
                      }}
                    />
                    <span className="text-xs font-normal text-muted-foreground">
                      {chosenTemplate
                        ? `已选模板含 ${chosenTemplate.spec?.groups?.length ?? 0} 个策略组、${chosenTemplate.spec?.rules?.length ?? 0} 条规则。`
                        : "选择「空白 / 全局代理」将不含分流规则，后续可在分流编辑器中随时补充。"}
                    </span>
                    {slotRequiredTemplates.length > 0 && (
                      <span className="text-xs font-normal text-muted-foreground">
                        另有 {slotRequiredTemplates.length} 个平台模板（如「{slotRequiredTemplates[0].name}」）包含规则资源或节点绑定槽位，无法在此一键套用；请前往{" "}
                        <a
                          href="#templates"
                          onClick={handleClose}
                          className="font-medium text-primary underline-offset-4 hover:underline"
                        >
                          模板与预设
                        </a>{" "}
                        绑定后创建。
                      </span>
                    )}
                  </label>

                  {chosenTemplate?.spec?.stickyOptions && (
                    <div className="space-y-2 rounded-md bg-muted/30 p-2.5">
                      <div className="flex items-start justify-between gap-4">
                        <div className="min-w-0 space-y-0.5">
                          <span className="text-xs font-medium text-foreground">
                            同地区粘性（故障转移）
                          </span>
                          <p className="text-xs leading-relaxed text-muted-foreground">
                            同一地区固定当前可用出口 IP，整机不可达才切同地区备机；关闭则按最低延迟自动测速。
                          </p>
                        </div>
                        <Switch
                          aria-label="同地区粘性（故障转移）"
                          checked={regionSticky}
                          onCheckedChange={(checked) => {
                            setRegionSticky(checked);
                            invalidateReview();
                          }}
                        />
                      </div>
                      <div className="flex items-start justify-between gap-4 border-t border-border/60 pt-2">
                        <div className="min-w-0 space-y-0.5">
                          <span className="text-xs font-medium text-foreground">
                            落地节点粘性（单机多协议聚合）
                          </span>
                          <p className="text-xs leading-relaxed text-muted-foreground">
                            同一落地出口的多协议与中转线路自动聚合成单机粘性组，供代理与 AI 策略组锁死单一出口 IP。
                          </p>
                        </div>
                        <Switch
                          aria-label="落地节点粘性（单机多协议聚合）"
                          checked={landingSticky}
                          onCheckedChange={(checked) => {
                            setLandingSticky(checked);
                            invalidateReview();
                          }}
                        />
                      </div>
                    </div>
                  )}

                  <div className="flex items-start justify-between gap-4 rounded-md bg-muted/30 p-2.5">
                    <div className="min-w-0 space-y-0.5">
                      <span className="text-xs font-medium text-foreground">
                        下发默认本地端口与 DNS
                      </span>
                      <p className="text-xs leading-relaxed text-muted-foreground">
                        关闭后仅下发策略组与分流规则，不接管客户端本地入站端口与 DNS。
                      </p>
                    </div>
                    <Switch
                      aria-label="下发默认本地端口与 DNS"
                      checked={includeRuntime}
                      onCheckedChange={(checked) => {
                        setIncludeRuntime(checked);
                        invalidateReview();
                      }}
                    />
                  </div>
                </div>
              )}
            </div>

            <div className="flex flex-wrap items-center justify-between gap-2 rounded-lg border bg-muted/20 px-4 py-3 text-xs text-muted-foreground">
              <span>点击「创建并获取订阅」时将自动执行兼容检查。</span>
              <ActionButton
                type="button"
                size="sm"
                variant="ghost"
                pending={reviewMutation.isPending}
                disabled={busy || inventoryPending || !hasSelection || !name.trim()}
                leadingIcon={<Eye aria-hidden="true" />}
                onClick={() => reviewMutation.mutate()}
              >
                预览检查
              </ActionButton>
            </div>

            {preview?.valid && (
              <div
                role="status"
                aria-live="polite"
                className="space-y-2 rounded-lg border border-primary/30 bg-primary/5 p-4 text-sm"
              >
                <div className="flex items-center gap-2 font-medium text-foreground">
                  <CheckCircle2 aria-hidden="true" className="size-4 text-primary" />
                  <span>兼容检查通过</span>
                </div>
                <Metadata className="text-muted-foreground">
                  <MetadataItem>多客户端自适应</MetadataItem>
                  <MetadataItem>
                    {mode === "full"
                      ? chosenTemplate
                        ? `模板：${chosenTemplate.name}`
                        : "空白 / 全局代理"
                      : "纯节点列表"}
                  </MetadataItem>
                  {preview.endpoints && (
                    <MetadataItem>
                      包含 {preview.endpoints.length} 个节点
                    </MetadataItem>
                  )}
                </Metadata>
                <p className="text-xs text-muted-foreground">
                  将保存「{name.trim() || "日常订阅"}」并创建专属独立计量的订阅链接，发布后立即显示二维码。
                </p>
              </div>
            )}
          </div>
        )}
      </QueryState>
    </TaskDialog>
  );
}
