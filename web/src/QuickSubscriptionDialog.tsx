import { useEffect, useId, useRef, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { CheckCircle2, SlidersHorizontal, Zap } from "lucide-react";
import { Input } from "@/components/ui/input";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { list, post, request, saveRecord } from "./api";
import { useOptionalSessionAccess } from "./SessionBoundary";
import { clientTarget, clientTargets } from "./client-targets";
import { ErrorNotice, QueryState } from "./components";
import { IndependentOutputCreate } from "./IndependentOutputPublication";
import { meteringReasonCopyForRole } from "./metering-copy";
import { emptyProfile, newID } from "./model";
import { invalidateOutputInputs } from "./output-comparison";
import { sourceSelectionIssue, sourceSelectionLabel } from "./SourceSelectionIssues";
import type {
  Collection,
  Output,
  OutputCreation,
  PlatformEntry,
  Preview,
  Profile,
  Source,
} from "./types";

export interface QuickSubscriptionSeed {
  sourceId?: string;
  collectionId?: string;
}

type InputKind = "platform" | "source" | "collection";

function isUsableSource(source: Source): boolean {
  return (
    source.enabled &&
    !sourceSelectionIssue(source) &&
    (source.snapshot?.endpoints?.length ?? 0) > 0
  );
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

  const [inputKind, setInputKind] = useState<InputKind>("source");
  const [selectedEntries, setSelectedEntries] = useState<string[]>([]);
  const [selectedSources, setSelectedSources] = useState<string[]>([]);
  const [selectedCollectionId, setSelectedCollectionId] = useState<string>("");
  const [targetAdapter, setTargetAdapter] = useState("mihomo");
  const [mode, setMode] = useState<"full" | "nodes-only">("full");
  const [name, setName] = useState("日常订阅");
  const [nameEdited, setNameEdited] = useState(false);

  const profileIdRef = useRef(newID("profile"));
  const outputIdRef = useRef(newID("output"));
  const initializedSeedKey = useRef<string | null>(null);
  const autoSelected = useRef(false);
  const orphanProfileIdRef = useRef<string | null>(null);
  const [savedProfile, setSavedProfile] = useState<Profile | null>(null);
  const [preview, setPreview] = useState<Preview | null>(null);
  const [reviewedCreation, setReviewedCreation] = useState<OutputCreation | null>(null);
  const [independentLocked, setIndependentLocked] = useState(false);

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
      setPreview(null);
      setReviewedCreation(null);
      setSavedProfile(null);
      setIndependentLocked(false);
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
    setIndependentLocked(false);
    setTargetAdapter("mihomo");
    setMode("full");
    setNameEdited(false);

    if (seed?.collectionId) {
      setInputKind("collection");
      setSelectedCollectionId(seed.collectionId);
      setSelectedSources([]);
      setSelectedEntries([]);
      autoSelected.current = true;
    } else if (seed?.sourceId) {
      setInputKind("source");
      setSelectedSources([seed.sourceId]);
      setSelectedCollectionId("");
      setSelectedEntries([]);
      autoSelected.current = true;
    } else {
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
      setInputKind("platform");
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
      setInputKind("source");
      setSelectedSources([usableSources[0].id]);
      autoSelected.current = true;
    } else if (availableCollections.length > 0) {
      setInputKind("collection");
      setSelectedCollectionId(availableCollections[0].id);
      autoSelected.current = true;
    }
  }, [open, entries.isPending, entries.data, sources.isPending, sources.data, collections.isPending, collections.data]);

  // Keep suggested default name synced with selected source/collection until user edits it.
  useEffect(() => {
    if (!open || nameEdited) return;
    if (inputKind === "collection" && selectedCollectionId) {
      const col = collections.data?.find((item) => item.id === selectedCollectionId);
      setName(col?.name ? `${col.name} 订阅` : "日常订阅");
      return;
    }
    if (inputKind === "source" && selectedSources.length === 1) {
      const src = sources.data?.find((item) => item.id === selectedSources[0]);
      setName(src?.name ? `${src.name} 订阅` : "日常订阅");
      return;
    }
    if (inputKind === "source" && selectedSources.length > 1) {
      setName("聚合订阅");
      return;
    }
    setName("日常订阅");
  }, [open, nameEdited, inputKind, selectedCollectionId, selectedSources, sources.data, collections.data]);

  const invalidateReview = () => {
    setPreview(null);
    setReviewedCreation(null);
  };

  const buildDraftProfile = (): Profile => {
    const base = emptyProfile();
    const id = savedProfile?.id || profileIdRef.current;
    const target = clientTarget(targetAdapter);
    const trimmedName = name.trim() || "日常订阅";
    const groupId = "quick_proxy_select";
    const isFull = mode === "full";
    return {
      ...base,
      ...(savedProfile?.revisionToken ? { revisionToken: savedProfile.revisionToken } : {}),
      id,
      name: trimmedName,
      target,
      mode,
      collectionId: inputKind === "collection" ? selectedCollectionId || undefined : undefined,
      sourceIds: inputKind === "source" ? selectedSources : [],
      platformEntryIds: inputKind === "platform" ? selectedEntries : [],
      ir: {
        ...base.ir,
        id,
        name: trimmedName,
        endpoints: [],
        resources: [],
        groups: isFull
          ? [
              {
                id: groupId,
                name: "节点选择",
                kind: "manual",
                members: [],
                dynamic: {},
              },
            ]
          : [],
        rules: [],
        defaultAction: isFull ? { kind: "group", ref: groupId } : { kind: "direct" },
      },
    };
  };

  const hasSelection =
    (inputKind === "platform" && selectedEntries.length > 0) ||
    (inputKind === "source" && selectedSources.length > 0) ||
    (inputKind === "collection" && !!selectedCollectionId);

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
    mutationFn: async (): Promise<{ kind: "published"; output: Output } | { kind: "independent" }> => {
      if (!preview || !reviewedCreation) {
        throw new Error("请先检查订阅内容。");
      }
      const profilePayload = buildDraftProfile();
      const createdFreshProfile = !savedProfile;
      const persisted = await saveRecord<Profile>(
        "me/profiles",
        profilePayload,
        createdFreshProfile,
      );
      orphanProfileIdRef.current = persisted.id;
      setSavedProfile(persisted);
      const creation: OutputCreation = {
        ...reviewedCreation,
        name: profilePayload.name,
        profileId: persisted.id,
        target: profilePayload.target,
        mode: profilePayload.mode || mode,
      };
      try {
        const checked = await post<Preview>("/me/outputs/preview", creation);
        if (
          checked.valid !== true ||
          !checked.artifacts?.length ||
          !checked.previewDigest ||
          checked.outputId !== creation.id
        ) {
          throw new Error("这份订阅未通过检查，请确认所选连接和客户端设置。");
        }
        if (checked.independentMetering?.required === true) {
          setPreview(checked);
          setReviewedCreation(creation);
          void client.invalidateQueries({ queryKey: ["profiles"] });
          return { kind: "independent" };
        }
        const created = await post<Output>("/me/outputs", {
          ...creation,
          previewDigest: checked.previewDigest,
        });
        orphanProfileIdRef.current = null;
        setSavedProfile(null);
        return { kind: "published", output: created };
      } catch (err) {
        if (createdFreshProfile) {
          orphanProfileIdRef.current = null;
          setSavedProfile(null);
          await request(`/me/profiles/${encodeURIComponent(persisted.id)}`, {
            method: "DELETE",
          }).catch(() => undefined);
        }
        throw err;
      }
    },
    onSuccess: (result) => {
      if (result.kind === "independent") {
        return;
      }
      void client.invalidateQueries({ queryKey: ["outputs"] });
      void client.invalidateQueries({ queryKey: ["profiles"] });
      toast.success("订阅已发布");
      onPublished(result.output);
    },
  });

  const busy = reviewMutation.isPending || publishMutation.isPending || independentLocked;
  const inventoryPending = entries.isPending || sources.isPending || collections.isPending;
  const inventoryError = entries.error || sources.error || collections.error;
  const totalAvailableCount =
    (entries.data?.length ?? 0) +
    (sources.data?.length ?? 0) +
    (collections.data?.length ?? 0);

  const independent = preview?.independentMetering?.required === true;
  const independentReady =
    preview?.independentMetering?.required === true &&
    preview.independentMetering.available === true;
  const independentReason = preview?.independentMetering?.reason
    ? meteringReasonCopyForRole(preview.independentMetering.reason, isAdmin)
    : undefined;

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
    description: `${collection.sources.length} 个来源`,
  }));

  const selectedOriginModes: Array<{ value: InputKind; label: string; count: number }> = [
    ...(entryOptions.length > 0 ? [{ value: "platform" as const, label: "平台线路", count: entryOptions.length }] : []),
    ...(sourceOptions.length > 0 ? [{ value: "source" as const, label: "订阅来源", count: sourceOptions.length }] : []),
    ...(collectionOptions.length > 0 ? [{ value: "collection" as const, label: "节点集合", count: collectionOptions.length }] : []),
  ];

  const handleClose = () => {
    if (busy) return;
    cleanupOrphanProfile();
    onClose();
  };

  return (
    <TaskDialog
      open={open}
      title="快速生成订阅"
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
            {preview?.previewDigest && independent && reviewedCreation ? (
              <IndependentOutputCreate
                key={`${reviewedCreation.id}:${preview.previewDigest}`}
                creation={{ ...reviewedCreation, previewDigest: preview.previewDigest }}
                enabled={!busy && independentReady}
                onLocked={setIndependentLocked}
                onAccepted={() => {
                  orphanProfileIdRef.current = null;
                  setSavedProfile(null);
                  toast.success("创建请求已提交，可在订阅页查看进度");
                  onClose();
                }}
              />
            ) : preview?.valid ? (
              <ActionButton
                type="button"
                variant="default"
                pending={publishMutation.isPending}
                disabled={busy}
                onClick={(event) => {
                  if (event.detail <= 1) publishMutation.mutate();
                }}
              >
                创建并获取订阅
              </ActionButton>
            ) : (
              <ActionButton
                type="button"
                variant="default"
                pending={reviewMutation.isPending}
                disabled={busy || inventoryPending || !hasSelection || !name.trim()}
                leadingIcon={<Zap aria-hidden="true" />}
                onClick={() => reviewMutation.mutate()}
              >
                检查订阅内容
              </ActionButton>
            )}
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
            {selectedOriginModes.length > 1 && (
              <div className="space-y-2">
                <span className="text-sm font-medium">连接方式</span>
                <RadioGroup
                  aria-label="连接来源类型"
                  value={inputKind}
                  onValueChange={(value) => {
                    setInputKind(value as InputKind);
                    invalidateReview();
                    reviewMutation.reset();
                    publishMutation.reset();
                  }}
                  className="grid gap-2 sm:grid-cols-3"
                >
                  {selectedOriginModes.map((option) => (
                    <Label
                      key={option.value}
                      className="flex cursor-pointer items-center justify-between gap-2 rounded-lg border p-3 text-sm font-normal has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-primary/5"
                    >
                      <span>{option.label}（{option.count}）</span>
                      <RadioGroupItem value={option.value} />
                    </Label>
                  ))}
                </RadioGroup>
              </div>
            )}

            <div className="space-y-2">
              {inputKind === "platform" && (
                <label className="grid gap-2 text-sm font-medium">
                  选择平台线路
                  <MultiChoice
                    aria-label="快速订阅平台线路"
                    placeholder="选择平台提供的线路"
                    options={entryOptions}
                    value={selectedEntries}
                    onValueChange={(values) => {
                      setSelectedEntries(values);
                      invalidateReview();
                    }}
                  />
                </label>
              )}
              {inputKind === "source" && (
                <label className="grid gap-2 text-sm font-medium">
                  选择订阅来源
                  <MultiChoice
                    aria-label="快速订阅来源"
                    placeholder="选择一个或多个来源"
                    options={sourceOptions}
                    value={selectedSources}
                    onValueChange={(values) => {
                      setSelectedSources(values);
                      invalidateReview();
                    }}
                  />
                </label>
              )}
              {inputKind === "collection" && (
                <label className="grid gap-2 text-sm font-medium">
                  选择节点集合
                  <ChoiceSelect
                    aria-label="快速订阅节点集合"
                    placeholder="选择已保存的节点集合"
                    options={collectionOptions}
                    value={selectedCollectionId || undefined}
                    onValueChange={(value) => {
                      setSelectedCollectionId(value || "");
                      invalidateReview();
                    }}
                  />
                </label>
              )}
            </div>

            <div className="grid gap-4 sm:grid-cols-2">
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
              <label className="grid gap-2 text-sm font-medium">
                目标客户端
                <ChoiceSelect
                  aria-label="快速订阅目标客户端"
                  options={clientTargets.map((item) => ({
                    value: item.value,
                    label: item.label,
                  }))}
                  value={targetAdapter}
                  onValueChange={(value) => {
                    if (!value) return;
                    setTargetAdapter(value);
                    invalidateReview();
                  }}
                />
              </label>
            </div>

            <div className="space-y-2">
              <span id={modeId} className="text-sm font-medium">配置模式</span>
              <RadioGroup
                aria-labelledby={modeId}
                value={mode}
                onValueChange={(value) => {
                  setMode(value as "full" | "nodes-only");
                  invalidateReview();
                }}
                className="grid gap-2 sm:grid-cols-2"
              >
                <Label className="flex cursor-pointer items-start gap-3 rounded-lg border p-3 has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-primary/5">
                  <RadioGroupItem value="full" className="mt-0.5" />
                  <span className="grid gap-0.5 text-sm font-normal">
                    <span className="font-medium text-foreground">完整配置（推荐）</span>
                    <span className="text-xs leading-relaxed text-muted-foreground">
                      自动创建「节点选择」手动策略组并设为默认流量去向。
                    </span>
                  </span>
                </Label>
                <Label className="flex cursor-pointer items-start gap-3 rounded-lg border p-3 has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-primary/5">
                  <RadioGroupItem value="nodes-only" className="mt-0.5" />
                  <span className="grid gap-0.5 text-sm font-normal">
                    <span className="font-medium text-foreground">纯节点列表</span>
                    <span className="text-xs leading-relaxed text-muted-foreground">
                      仅导出代理连接，由客户端自行决定分流策略。
                    </span>
                  </span>
                </Label>
              </RadioGroup>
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
                  <MetadataItem>
                    {clientTargets.find((item) => item.value === targetAdapter)?.label || targetAdapter}
                  </MetadataItem>
                  <MetadataItem>
                    {mode === "full" ? "完整配置（节点选择）" : "纯节点列表"}
                  </MetadataItem>
                  {preview.endpoints && (
                    <MetadataItem>
                      包含 {preview.endpoints.length} 个节点
                    </MetadataItem>
                  )}
                </Metadata>
                {independent && !independentReady && independentReason ? (
                  <p className="text-destructive">{independentReason}</p>
                ) : (
                  <p className="text-xs text-muted-foreground">
                    将保存「{name.trim() || "日常订阅"}」并创建新的独立订阅链接，发布后立即显示二维码。
                  </p>
                )}
              </div>
            )}
          </div>
        )}
      </QueryState>
    </TaskDialog>
  );
}
