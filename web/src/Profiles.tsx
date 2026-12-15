import { ProfilePublicationDialog } from "./SubscriptionPublicationChooser";
import { publicationClientTargets as targets, clientTarget, clientTargetValue } from "./client-targets";
import { NativeConfigPreview } from "./ui-patterns/native-config-preview";
import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import { DraftIntegerInput, exactDraftInteger } from "./draft-integer";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import { contentWidth } from "@/ui-patterns/content-width";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSub,
  DropdownMenuSubTrigger,
  DropdownMenuSubContent,
} from "@/components/ui/dropdown-menu";
import { NumericInput } from "@/ui-patterns/numeric-input";
import { TaskDialog, TaskSheet } from "@/ui-patterns/task-overlays";
import { Tabs, TabsTrigger, TabsContent } from "@/components/ui/tabs";
import {
  Accordion,
  AccordionItem,
  AccordionTrigger,
  AccordionContent,
} from "@/components/ui/accordion";
import { DataTable } from "./DataTable";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Checkbox } from "@/components/ui/checkbox";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { CommaSeparatedInput } from "@/ui-patterns/comma-separated-input";
import { Notice } from "@/ui-patterns/notice";
import { MultiChoice, ChoiceSelect } from "@/ui-patterns/choice-select";
import { Badge } from "@/components/ui/badge";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { useConfirm, type ConfirmationHandle } from "@/ui-patterns/confirmations";
import { toast } from "sonner";
import {
  ArrowDown,
  ArrowLeft,
  ArrowUp,
  Check,
  ChevronDown,
  Code,
  Link2,
  Trash2,
  Eye,
  MoreVertical,
  ChevronRight,
  Plus,
  Save as SaveOutlined,
} from "lucide-react";
import { revealFocusedPolicyModalControl } from "./drawer-control-visibility";
import {
  sourceHasFailure,
  sourceIssueText,
  sourceStatusUnknown,
} from "./source-failure";
import {
  normalizeProfileSlices,
  parseDraftIR,
  toPersistableProfile,
  type DraftProfile,
  type DraftIR,
} from "./profile-draft";
import { invalidateOutputInputs, invalidateOutputPublication } from "./output-comparison";
import { ruleResourceReference } from "./rule-file-model";
import {
  bindCreatedGroup,
  groupUses,
  type RoutingTarget,
} from "./routing-task";
import { useUnsavedChanges } from "./navigation";
import { useWorkspaceViewEntry } from "./useWorkspaceViewEntry";
import {
  useId,
  useLayoutEffect,
  useEffect,
  useRef,
  useState,
  useMemo,
  type ReactNode,
} from "react";
import {
  actionLocationKey,
  actionRepair,
  missingActionOccurrences,
  missingActionReference,
  ProfileValidationNotice,
  type ActionLocation,
  type MissingActionReference,
} from "./profile-validation";
import {
  onlineManager,
  useMutation,
  useQuery,
  useQueryClient,
} from "@tanstack/react-query";
import { list, post, request, saveRecord } from "./api";
import type {
  ActionRef,
  ClientNode,
  Collection,
  Group,
  MatchExpression,
  Preview,
  Profile,
  Output,
  Overview,
  ProfileIR,
  PlatformEntry,
  RuleResource,
  Source,
} from "./types";
import {
  actionValue,
  groupErrors,
  moveItem,
  newID,
  parseAction,
  redact,
  stableNodeLabel,
} from "./model";
import { CodePreview, ErrorNotice, InlineEmpty, PageHeader, Section } from "./components";
import { SourceImportTask, canResumeSourceReview } from "./SourceImportTask";
import { useEffectiveProfileInputs } from "./profile-inputs";
import {
  SourceSelectionIssues,
  sourceSelectionIssue,
  sourceSelectionLabel,
} from "./SourceSelectionIssues";
import { FilterFields } from "./Pipeline";
import { AccessSubscription } from "./SubscriptionAccess";
import { NativeOverrideEditor, NativeOverrideResult } from "./NativeOverride";
import { RuntimeEditor, exactRuntimePort, readableRuntimeDNS } from "./ProfileRuntimeEditor";
import { ActionReferenceDetails, filterActionOption, renderActionOption, type ActionOption } from "./ProfileActionReferences";
import { GroupEditor, hasDynamicConditions } from "./ProfileGroupEditor";
import { ProfileGroupManager } from "./ProfileGroupManager";
import { ProfileRulePipeline } from "./ProfileRulePipeline";
function automaticMemberSummary(group: Group, sources: Source[]) {
  const filter = group.dynamic;
  if (filter == null) return "仅固定成员";
  if (!hasDynamicConditions(filter)) return "当前配置中的全部连接";
  const criteria = [
    filter.sourceId
      ? `来源：${sources.find((source) => source.id === filter.sourceId)?.name || "指定来源（名称暂不可用）"}`
      : "",
    filter.namePattern ? `名称匹配：${filter.namePattern}` : "",
    filter.protocol ? `协议：${filter.protocol}` : "",
    filter.region ? `地区：${filter.region}` : "",
    filter.tags?.length ? `标签：${filter.tags.join("、")}` : "",
  ].filter(Boolean);
  return `按条件自动加入${criteria.length ? `（${criteria.join("；")}）` : "（其他筛选条件）"}`;
}

export function ProfileEditor({
  initial,
  isNew,
  initialDirty = false,
  focusNameOnOpen = false,
  output,
  onClose,
}: {
  initial: Profile;
  isNew: boolean;
  initialDirty?: boolean;
  focusNameOnOpen?: boolean;
  output?: Output;
  onClose: () => void;
}) {
  const replaceView = useWorkspaceViewEntry();
  const normalizedInitial = useMemo(() => normalizeProfileSlices(initial), [initial]);
  const [draft, setDraft] = useState<DraftProfile>(normalizedInitial);
  const [boundOutput, setBoundOutput] = useState(output);
  const [publishedAccess, setPublishedAccess] = useState<{
    output: Output;
    replacement?: "publication";
  } | null>(null);
  const [persisted, setPersisted] = useState(!isNew);
  const [saved, setSaved] = useState(false);
  const [reviewOpen, setReviewOpen] = useState(false);
  // A suspended review owns its last ready payload and target selection.
  // Incomplete editor intent must never unmount that session or resume it.
  const [publicationProfile, setPublicationProfile] =
    useState<Profile>(normalizedInitial);
  const [repairingReview, setRepairingReview] = useState(false);
  const [reviewRevision, setReviewRevision] = useState<number | null>(null);
  const [sourceTask, setSourceTask] = useState<{
    source?: Source;
    selected?: boolean;
  } | null>(null);
  const sourceOwner = useRef<typeof sourceTask>(null);
  const [sourceNotice, setSourceNotice] = useState<Source | null>(null);
  const [savedSourceNames, setSavedSourceNames] = useState(
    () => new Map<string, string>(),
  );
  const [sourceExpanded, setSourceExpanded] = useState(() => isNew);
  const sourceDisclosure = useRef<HTMLButtonElement>(null);
  const sourcePanelID = useId();
  const [sourceFocus, setSourceFocus] = useState<
    "sources" | "collection" | null
  >(null);
  const sourceTrigger = useRef<HTMLButtonElement>(null);
  const sourceSelection = useRef<HTMLButtonElement>(null);
  const collectionSelection = useRef<HTMLButtonElement>(null);
  const sourceReturnTrigger = useRef<HTMLElement | null>(null);
  const sourceReturnFocus = useRef(false);
  useLayoutEffect(
    () => () => {
      sourceOwner.current = null;
      sourceReturnFocus.current = false;
    },
    [],
  );
  useLayoutEffect(() => {
    if (!sourceTask && sourceReturnFocus.current) {
      sourceReturnFocus.current = false;
      const origin = sourceReturnTrigger.current;
      const visible =
        origin?.isConnected && !origin.closest("[hidden], [inert]");
      (visible ? origin : sourceDisclosure.current)?.focus();
    }
  }, [sourceTask]);
  const focusSourceInput = (mode: "sources" | "collection") => {
    if (isNew) setSetupStep(1);
    setSourceExpanded(true);
    setSourceFocus(mode);
  };
  useLayoutEffect(() => {
    if (!sourceExpanded || !sourceFocus) return;
    (sourceFocus === "sources"
      ? sourceSelection
      : collectionSelection
    ).current?.focus();
    setSourceFocus(null);
  }, [sourceExpanded, sourceFocus]);
  const openSourceTask = (
    trigger: HTMLElement,
    source?: Source,
    selected = false,
  ) => {
    if (sourceOwner.current) return;
    const task = { source, selected };
    sourceReturnTrigger.current = trigger;
    sourceOwner.current = task;
    setSourceTask(task);
  };
  const [inputMode, setInputMode] = useState<"sources" | "collection">(
    initial.collectionId ? "collection" : "sources",
  );
  const retainedSources = useRef(initial.sourceIds || []);
  const retainedCollection = useRef(initial.collectionId);
  const [tab, setTab] = useState("rules");
  const [setupStep, setSetupStep] = useState(1);
  const [expandedGroups, setExpandedGroups] = useState<string[]>([]);
  const revealGroup = (id: string) => setExpandedGroups((ids) => ids.includes(id) ? ids : [...ids, id]);
  const [runtimeVisited, setRuntimeVisited] = useState(false);
  useEffect(() => {
    if (tab === "runtime") setRuntimeVisited(true);
  }, [tab]);
  const [groupTask, setGroupTask] = useState<{
    target: RoutingTarget;
    group: Group;
    ownerLabel: string;
  } | null>(null);
  const groupTaskOwner = useRef<typeof groupTask>(null);
  const [groupTaskError, setGroupTaskError] = useState<string | null>(null);
  const [useFocus, setUseFocus] = useState<ActionLocation | null>(null);
  const openGroupTask = (target: RoutingTarget, ownerLabel: string) => {
    const task = {
      target,
      ownerLabel,
      group: { id: newID("group"), name: "", kind: "manual", members: [] },
    };
    groupTaskOwner.current = task;
    setGroupTaskError(null);
    setNewGroupInterval(undefined);
    setGroupTask(task);
  };
  const detailTabs = useRef<HTMLDivElement>(null);
  const detailNavigationFrame = useRef<number | null>(null);
  useEffect(() => () => {
    if (detailNavigationFrame.current !== null) cancelAnimationFrame(detailNavigationFrame.current);
  }, []);
  const showDetails = (key: string) => {
    setPendingRepair(null);
    if (isNew) setSetupStep(key === "inspection" ? 3 : 2);
    setTab(key);
    // The shortcut changes only the visible editor section, never the draft.
    if (detailNavigationFrame.current !== null) cancelAnimationFrame(detailNavigationFrame.current);
    detailNavigationFrame.current = requestAnimationFrame(() => {
      detailNavigationFrame.current = null;
      const target = detailTabs.current?.querySelector<HTMLElement>('[role="tab"][aria-selected="true"]');
      if (!target?.isConnected || target.dataset.section !== key || target.closest("[inert]")) return;
      detailTabs.current?.scrollIntoView?.({ block: "start", behavior: "instant" });
      target.focus({ preventScroll: true });
    });
  };
  const [preview, setPreview] = useState<Preview | null>(null);
  const [error, setError] = useState<Error | null>(null);
  const [quickPublishing, setQuickPublishing] = useState(false);
  const [errorRevision, setErrorRevision] = useState<number | null>(null);
  const editorID = useId();
  const actionControlID = (location: ActionLocation) =>
    `${editorID}-${actionLocationKey(location)}`;
  useLayoutEffect(() => {
    if (!useFocus) return;
    const frame = requestAnimationFrame(() => {
      const control = document.getElementById(actionControlID(useFocus));
      control?.scrollIntoView?.({ block: "center" });
      control
        ?.querySelector<HTMLElement>('[role="combobox"]')
        ?.focus({ preventScroll: true });
      setUseFocus(null);
    });
    return () => cancelAnimationFrame(frame);
  }, [useFocus, tab]);
  const [pendingRepair, setPendingRepair] = useState<{
    issue: MissingActionReference;
    revision: number;
  } | null>(null);
  const [changed, setChanged] = useState(initialDirty);
  const [groupIntervalDrafts, setGroupIntervalDrafts] = useState<Record<string, string>>({});
  const [newGroupInterval, setNewGroupInterval] = useState<string | undefined>();
  const [groupIntervalFocus, setGroupIntervalFocus] = useState({ id: "", request: 0 });
  const invalidGroup = draft.ir.groups.find((group) => group.kind !== "manual" &&
    groupIntervalDrafts[group.id] !== undefined && groupIntervalDrafts[group.id] !== "" &&
    exactDraftInteger(groupIntervalDrafts[group.id]) === undefined);
  const [runtimeNumericLifetime, setRuntimeNumericLifetime] = useState(0);
  const [runtimeNumericErrors, setRuntimeNumericErrors] = useState<Record<string, boolean>>({});
  const runtimeNumericKeys = [
    "mixed-port",
    ...(draft.ir.runtime.tun?.enabled ? ["tun-mtu"] : []),
    ...(readableRuntimeDNS(draft.ir.runtime.dns)
      ? draft.ir.runtime.dns!.servers.map((server) => `dns-${server.id}`)
      : []),
  ];
  const invalidRuntimeKey = runtimeNumericKeys.find((key) => runtimeNumericErrors[key]);
  const [runtimeNumericFocus, setRuntimeNumericFocus] = useState<string | null>(null);
  useLayoutEffect(() => {
    if (!runtimeNumericFocus) return;
    const frame = requestAnimationFrame(() => {
      const input = document.getElementById(`${editorID}-runtime-${runtimeNumericFocus}`);
      input?.scrollIntoView?.({ block: "center" });
      input?.focus({ preventScroll: true });
      setRuntimeNumericFocus(null);
    });
    return () => cancelAnimationFrame(frame);
  }, [runtimeNumericFocus, tab]);
  // Validation visibility only; action:null remains the sole incomplete intent.
  const [destinationErrors, setDestinationErrors] = useState<
    ReadonlySet<string>
  >(() => new Set());
  const [codeOpen, setCodeOpen] = useState(false);
  const [code, setCode] = useState("");
  const [codeBaseline, setCodeBaseline] = useState("");
  const codeDirty = codeOpen && code !== codeBaseline;
  const client = useQueryClient();
  const message = toast,
    confirm = useConfirm();
  const sources = useQuery({
    queryKey: ["sources"],
    queryFn: () => list<Source>("/me/sources"),
  });
  const collections = useQuery({
    queryKey: ["collections"],
    queryFn: () => list<Collection>("/me/collections"),
  });
  const outputs = useQuery({
    queryKey: ["outputs"],
    queryFn: () => list<Output>("/me/outputs"),
  });
  const linkedOutputs = (
    Array.isArray(outputs.data) ? outputs.data : []
  ).filter((item) => item.profileId === draft.id);
  const publishedOutputs = linkedOutputs.filter(
    (item) => item.status === "published",
  );
  const resources = useQuery({
    queryKey: ["resources"],
    queryFn: () => list<RuleResource>("/me/resources"),
  });
  const revision = useRef(0);
  const entries = useQuery({
    queryKey: ["platform-entries"],
    queryFn: () => list<PlatformEntry>("/me/platform-entries"),
    // Missing-reference conclusions require this editor's completed check,
    // even when the shared cache is still within its normal stale window.
    refetchOnMount: "always",
  });
  const overview = useQuery({
    queryKey: ["overview"],
    queryFn: () => request<Overview>("/me/overview"),
    refetchOnMount: "always",
  });
  const platformDetail = (entry: PlatformEntry) => {
    const routes =
      overview.isSuccess &&
      !overview.isFetching &&
      !overview.isPaused &&
      Array.isArray(overview.data?.routes)
        ? overview.data.routes.filter((route) => route.id === entry.routeId)
        : [];
    const route = routes.length === 1 ? routes[0] : undefined;
    const rate = route?.rateMicros;
    const multiplier =
      typeof rate === "number" &&
      Number.isSafeInteger(rate) &&
      rate >= 0 &&
      rate <= 1000000000
        ? `额度倍率 ${(rate / 1000000).toLocaleString("zh-CN", { maximumFractionDigits: 6 })}×`
        : "倍率暂不可用";
    const pendingSuffix = entry.status === "pending-deployment" ? "（待同步生效）" : "";
    return `${route?.name ? `${route.name} 的` : ""}${multiplier}${(entries.data || []).filter((other) => other.name === entry.name).length > 1 ? `，入口 ${entry.id}` : ""}${pendingSuffix}`;
  };
  const includeChosenEntries = (references: ActionRef[]) => {
    const ids = references
      .filter(
        (reference) =>
          reference.kind === "endpoint" &&
          entries.data?.some((entry) => entry.id === reference.ref),
      )
      .map((reference) => reference.ref!);
    return ids.length
      ? {
          platformEntryIds: [
            ...new Set([...(draft.platformEntryIds || []), ...ids]),
          ],
        }
      : {};
  };
  const selectedEntries = (entries.data || []).filter((entry) =>
    draft.platformEntryIds?.includes(entry.id),
  );
  const update = (patch: Partial<DraftProfile>) => {
    revision.current++;
    if (patch.ir)
      setDestinationErrors(
        (previous) =>
          new Set(
            patch
              .ir!.rules.filter(
                (rule) => rule.action === null && previous.has(rule.id),
              )
              .map((rule) => rule.id),
          ),
      );
    // A validation result describes the checked draft, not its next edit.
    setError((current) => (missingActionReference(current) ? null : current));
    setErrorRevision(null);
    setDraft((d) => ({ ...d, ...patch }));
    setChanged(true);
    setSaved(false);
    setPreview(null);
  };
  const changeInputs = (
    patch: Pick<Partial<Profile>, "sourceIds" | "collectionId">,
  ) => {
    const next = {
      sourceIds: draft.sourceIds,
      collectionId: draft.collectionId,
      ...patch,
    };
    const clearsReferencedInput =
      (draft.collectionId || draft.sourceIds?.length) &&
      !next.collectionId &&
      !next.sourceIds?.length;
    setError(null);
    // Saved Profiles contain materialized input endpoints. Explicitly clearing
    // the last reference must not silently turn those into manual connections.
    // No-reference advanced JSON endpoints retain their existing manual meaning.
    update({
      ...patch,
      ...(clearsReferencedInput ? { ir: { ...draft.ir, endpoints: [] } } : {}),
    });
  };
  const clearCollection = () => {
    changeInputs({ collectionId: undefined, sourceIds: [] });
    focusSourceInput("collection");
  };
  const updateIR = (patch: Partial<DraftIR>) =>
    update({ ir: { ...draft.ir, ...patch } });
  const effectiveInputs = useEffectiveProfileInputs(
    draft,
    sources,
    collections,
  );
  const endpoints = effectiveInputs.endpoints;
  const completeDraft = toPersistableProfile(draft);
  const [destinationFocus, setDestinationFocus] = useState<{
    id: string;
    revision: number;
  } | null>(null);
  useLayoutEffect(() => {
    if (!destinationFocus) return;
    const frame = requestAnimationFrame(() => {
      if (destinationFocus.revision === revision.current && tab === "rules") {
        const control = document.getElementById(
          actionControlID({ kind: "rule", id: destinationFocus.id }),
        );
        control?.scrollIntoView?.({ block: "center" });
        control
          ?.querySelector<HTMLElement>('[role="combobox"]')
          ?.focus({ preventScroll: true });
      }
      setDestinationFocus(null);
    });
    return () => cancelAnimationFrame(frame);
  }, [destinationFocus, tab, draft]);
  const checkDestinations = () => {
    if (invalidGroup) {
      revealGroup(invalidGroup.id);
      setTab("groups");
      setGroupIntervalFocus((previous) => ({ id: invalidGroup.id, request: previous.request + 1 }));
      setError(new Error("请填写测速间隔，需输入大于 0 的整数秒数。"));
      return false;
    }
    if (invalidRuntimeKey) {
      setTab("runtime");
      setRuntimeNumericFocus(invalidRuntimeKey);
      setError(
        new Error(
          invalidRuntimeKey === "tun-mtu"
            ? "请填写有效 TUN MTU，范围 576–65535。"
            : "请填写有效端口号，范围 1–65535。",
        ),
      );
      return false;
    }
    const result = toPersistableProfile(draft);
    if (result.ok) return true;
    setDestinationErrors(
      new Set(
        result.issues.flatMap((issue) => (issue.ruleId ? [issue.ruleId] : [])),
      ),
    );
    const issue = result.issues[0];
    if (issue.ruleId) {
      setPendingRepair(null);
      setTab("rules");
      setDestinationFocus({ id: issue.ruleId, revision: revision.current });
    } else setError(new Error(issue.message));
    return false;
  };
  const payload = (): Profile => {
    if (invalidGroup) throw new Error("测试间隔请填写大于 0 的整数（秒）。");
    if (invalidRuntimeKey)
      throw new Error(
        invalidRuntimeKey === "tun-mtu"
          ? "TUN MTU 请填写 576–65535 之间的整数。"
          : "端口请填写 1–65535 之间的整数。",
      );
    const result = toPersistableProfile(draft);
    if (!result.ok) throw new Error(result.issues[0].message);
    // Existing request normalization: the editable profile name owns ir.name.
    const { revisionToken: _revisionToken, ...profile } = result.profile;
    return {
      ...profile,
      ir: { ...profile.ir, name: draft.name },
    };
  };
  const submitting = useRef(false);
  const saveOwner = useRef(false);
  useLayoutEffect(() => {
    saveOwner.current = true;
    return () => {
      saveOwner.current = false;
    };
  }, []);
  const save = useMutation({
    // Draft saves must never queue behind an offline pause and outlive the editor.
    networkMode: "always",
    retry: false,
    onMutate: () => invalidateOutputInputs(client, draft.id),
    onSettled: () => invalidateOutputInputs(client, draft.id),
    mutationFn: () => {
      if (!saveOwner.current)
        throw new Error("配置编辑已关闭，未发送保存请求。");
      if (!onlineManager.isOnline()) {
        throw new Error("当前离线，草稿未保存。请联网后重新保存。");
      }
      return saveRecord<Profile>(
        "me/profiles",
        { ...payload(), revisionToken: draft.revisionToken },
        !persisted,
      );
    },
    onSuccess: (result) => {
      client.invalidateQueries({ queryKey: ["profiles"] });
      // A saved draft changes candidates, not frozen Output artifacts. Mark only
      // its cached comparisons stale; do not compile every linked Output here.
      client.invalidateQueries({
        predicate: (query) =>
          query.queryKey[0] === "outputs" &&
          query.queryKey[2] === "status" &&
          (linkedOutputs.some((output) => output.id === query.queryKey[1]) ||
            (query.state.data as Output | undefined)?.profileId === draft.id),
        refetchType: "none",
      });
      if (!saveOwner.current) return;
      // Save responses are redacted summaries. Keep editable secrets and native
      // override text from this draft rather than replacing them with blanks.
      setDraft({
        ...payload(),
        updatedAt: result?.updatedAt,
        revision: result?.revision,
        revisionToken: result?.revisionToken,
      });
      setChanged(false);
      setPersisted(true);
      setSaved(true);
    },
    onError: (error) => {
      if (!saveOwner.current) return;

      setError(error);
      setErrorRevision(revision.current);
    },
  });
  const localDiscardReview = useRef<ConfirmationHandle | null>(null);
  const closeLocalDiscardReview = () => {
    const review = localDiscardReview.current;
    localDiscardReview.current = null;
    review?.close();
  };
  useLayoutEffect(() => () => closeLocalDiscardReview(), []);
  const editorBusy = save.isPending || quickPublishing;
  useUnsavedChanges(
    changed || codeDirty || !!groupTask || editorBusy,
    quickPublishing
      ? "正在保存并发布订阅，离开不会取消已发送的请求。请返回后检查发布结果。"
      : save.isPending
        ? "草稿正在保存，离开不会取消已发送的请求。请返回后检查保存结果。"
        : undefined,
    closeLocalDiscardReview,
  );
  const inspect = useMutation({
    mutationFn: async (_version: number) =>
      post<Preview>("/me/profiles/preview", payload()),
    onSuccess: (result, version) => {
      if (version !== revision.current) return;
      setPreview(result);
      setError(null);
    },
    onError: (error, version) => {
      if (version !== revision.current) return;
      setError(error);
      setErrorRevision(version);
    },
  });
  const repairAction = (issue: MissingActionReference) => {
    if (isNew) setSetupStep(2);
    const target = actionRepair(draft.ir, issue);
    if (!target) return;
    if (issue.location.kind === "group") revealGroup(issue.location.id);
    if (target.tab) setTab(target.tab);
    setPendingRepair({ issue, revision: revision.current });
  };
  useLayoutEffect(() => {
    if (!pendingRepair) return;
    // Tabs mount their lazy content after their own commit. Defer focus until
    // that commit, and cancel it if a newer edit/navigation replaces the target.
    const frame = requestAnimationFrame(() => {
      const target = actionRepair(draft.ir, pendingRepair.issue);
      if (
        pendingRepair.revision === revision.current &&
        target &&
        (!target.tab || target.tab === tab)
      ) {
        const control = document.getElementById(
          actionControlID(pendingRepair.issue.location),
        );
        control?.scrollIntoView?.({ block: "center" });
        control
          ?.querySelector<HTMLElement>('[role="combobox"]')
          ?.focus({ preventScroll: true });
      }
      setPendingRepair(null);
    });
    return () => cancelAnimationFrame(frame);
  }, [pendingRepair, tab, draft]);
  const closeCode = () => {
    const discard = () => {
      setCode(codeBaseline);
      setCodeOpen(false);
    };
    if (!codeDirty) return discard();
    if (localDiscardReview.current) return;
    let handle: ConfirmationHandle | null = null;
    handle = confirm({
      title: "放弃尚未应用的 JSON 修改？",
      description: "仅放弃 JSON 文本修改，保留之前的配置草稿。",
      confirmLabel: "放弃 JSON 修改",
      cancelLabel: "继续编辑",
      destructive: true,
      onConfirm: discard,
      onClosed: () => {
        if (localDiscardReview.current === handle) localDiscardReview.current = null;
      },
    });
    localDiscardReview.current = handle;
  };
  const close = () => {
    if (submitting.current || editorBusy) return;
    if (sourceOwner.current) {
      message.info("请先完成或关闭来源编辑，当前输入会保留。");
      return;
    }
    if (!changed && !codeDirty) return onClose();
    if (localDiscardReview.current) return;
    const origin = location.hash;
    let confirmed = false;
    let handle: ConfirmationHandle | null = null;
    handle = confirm({
      title: "放弃未保存的修改？",
      description: "当前编辑尚未保存。你可以继续编辑，或放弃这次修改。",
      confirmLabel: "放弃修改",
      cancelLabel: "继续编辑",
      destructive: true,
      onConfirm: () => {
        confirmed = replaceView(origin);
      },
      onClosed: () => {
        if (localDiscardReview.current === handle) localDiscardReview.current = null;
        // Release the confirmation's focus scope before replacing the editor.
        // A departed view/session cannot complete this deferred dismissal.
        if (confirmed) replaceView(origin, onClose);
      },
    });
    localDiscardReview.current = handle;
    return handle;
  };
  const actions: ActionOption[] = [
    { value: "direct", label: "直连" },
    { value: "reject", label: "拒绝连接" },
    ...draft.ir.groups.map((g) => ({
      value: `group:${g.id}`,
      label: `策略组 ${g.name}`,
    })),
    ...(entries.data || [])
      .filter((e) => !endpoints.some((n) => n.id === e.id))
      .map((e) => ({
        value: `endpoint:${e.id}`,
        label: `平台入口 ${e.name}`,
        detail: platformDetail(e),
        entryID: e.id,
      })),
    ...endpoints.map((n) => ({
      value: `endpoint:${n.id}`,
      label: stableNodeLabel(n, endpoints),
      ...(entries.data?.find((entry) => entry.id === n.id)
        ? {
            detail: platformDetail(
              entries.data.find((entry) => entry.id === n.id)!,
            ),
            entryID: n.id,
          }
        : {}),
    })),
  ];
  const ownInputsResolved =
    effectiveInputs.status === "success" || effectiveInputs.status === "empty";
  const inventoryResolved =
    ownInputsResolved &&
    entries.isSuccess &&
    entries.isFetchedAfterMount &&
    !entries.isFetching &&
    !entries.isPaused;
  const checkedIssue =
    errorRevision === revision.current ? missingActionReference(error) : null;
  const presentedIssue =
    checkedIssue && actionRepair(draft.ir, checkedIssue) ? checkedIssue : null;
  const missingOccurrences = inventoryResolved
    ? missingActionOccurrences(
        draft.ir,
        new Set(
          actions
            .filter(
              (action) =>
                !action.entryID ||
                draft.platformEntryIds?.includes(action.entryID) ||
                endpoints.some((endpoint) => endpoint.id === action.entryID),
            )
            .map((action) => action.value),
        ),
      ).filter(
        (issue) =>
          actionRepair(draft.ir, issue) &&
          !(
            presentedIssue &&
            actionLocationKey(issue.location) ===
              actionLocationKey(presentedIssue.location)
          ),
      )
    : [];
  const unresolvedLabel = inventoryResolved
    ? "不可用"
    : effectiveInputs.status === "error" || entries.isError
      ? "暂无法检查"
      : entries.isPaused || effectiveInputs.paused
        ? "等待确认"
        : "正在刷新";
  // Preserve references while an input is loading, removed or filtered out.
  for (const reference of [
    ...draft.ir.groups.flatMap((group) => group.members),
    ...draft.ir.rules.map((rule) => rule.action),
    draft.ir.defaultAction,
  ]) {
    if (reference === null) continue;
    const value = actionValue(reference);
    if (!actions.some((action) => action.value === value)) {
      const retainedName =
        reference.kind === "endpoint"
          ? draft.ir.endpoints.find((node) => node.id === reference.ref)
              ?.name ||
            (sources.data || [])
              .flatMap((source) => source.snapshot?.endpoints || [])
              .find((node) => node.id === reference.ref)?.name ||
            entries.data?.find((entry) => entry.id === reference.ref)?.name
          : undefined;
      const missing = {
        value,
        label: retainedName
          ? `${unresolvedLabel}：${retainedName}`
          : `${reference.kind === "endpoint" ? "连接" : "策略组"}${unresolvedLabel}`,
        referenceID: reference.ref,
      };
      actions.push(missing);
    }
  }
  const retainedOptions = actions.filter((option) => option.referenceID);
  // Display ordinals distinguish unnamed choices; persisted values remain the stable references.
  const retainedLabels = retainedOptions.map((option) => option.label);
  retainedOptions.forEach((option, index) => {
    if (retainedLabels.filter((label) => label === option.label).length > 1) {
      const number = retainedLabels
        .slice(0, index + 1)
        .filter((label) => label === option.label).length;
      option.label = `${option.label} ${number}`;
    }
    option["aria-label"] = `${option.label}，引用 ${option.referenceID}`;
  });
  const ruleActions: ActionOption[] = [
    ...actions,
    {
      value: "hijack-dns",
      label: "接管 DNS 请求",
      detail: draft.target.adapterId === "sing-box" ? "交由 sing-box DNS 模块处理" : "仅支持 sing-box",
      disabled: draft.target.adapterId !== "sing-box",
    },
  ];
  const actionDisplayLabel = (reference: ActionRef) => {
    const value = actionValue(reference);
    const available = actions.find((option) => option.value === value);
    if (available) return available.label;
    const references = [
      ...draft.ir.groups.flatMap((group) => group.members),
      ...draft.ir.rules.flatMap((rule) => rule.action ? [rule.action] : []),
      draft.ir.defaultAction,
    ];
    const uniqueMissing = [...new Set(references
      .filter((item) => item.kind === "endpoint" || item.kind === "group")
      .map(actionValue))];
    const ordinal = uniqueMissing.indexOf(value) + 1;
    return `${reference.kind === "endpoint" ? "连接" : "策略组"}${unresolvedLabel}${ordinal > 1 ? ` ${ordinal}` : ""}`;
  };
  const missingControls = missingOccurrences.filter(
    (issue, index, all) =>
      all.findIndex(
        (other) =>
          actionLocationKey(other.location) ===
          actionLocationKey(issue.location),
      ) === index,
  );
  const errors = groupErrors(draft.ir.groups);
  const nativeOverride = draft.ir.nativeOverride;
  const nativeTargetMismatch =
    nativeOverride &&
    (nativeOverride.target.adapterId !== draft.target.adapterId ||
      nativeOverride.target.version !== draft.target.version);
  const sourceCatalogChecked =
    sources.isSuccess && !sources.isFetching && !sources.isPaused;
  const selectedCollection = collections.data?.find(
    (item) => item.id === draft.collectionId,
  );
  const selectedSourceIds =
    inputMode === "collection"
      ? (selectedCollection?.sources ?? []).map((ref) => ref.sourceId)
      : draft.sourceIds || [];
  const inputsChecked =
    sourceCatalogChecked &&
    (inputMode !== "collection" ||
      (collections.isSuccess &&
        !collections.isFetching &&
        !collections.isPaused));
  const unavailableSources = inputsChecked
    ? selectedSourceIds.flatMap((id) => {
        const source = sources.data?.find((item) => item.id === id);
        return source && sourceSelectionIssue(source) ? [source] : [];
      })
    : [];
  const sourceOptions = (sources.data || []).map((source) => ({
    value: source.id,
    label: sourceSelectionLabel(source, sourceCatalogChecked),
  }));
  for (const id of draft.sourceIds || []) {
    if (!sourceOptions.some((option) => option.value === id))
      sourceOptions.push({
        value: id,
        label: savedSourceNames.get(id) || `${id}（来源暂不可用，已保留）`,
      });
  }
  const collectionOptions = (collections.data || []).map((collection) => ({
    value: collection.id,
    label: collection.name,
  }));
  if (
    draft.collectionId &&
    !collectionOptions.some((option) => option.value === draft.collectionId)
  )
    collectionOptions.push({
      value: draft.collectionId,
      label: `${draft.collectionId}（集合暂不可用，已保留）`,
    });
  const entryOptions = (entries.data || []).map((entry) => ({
    value: entry.id,
    label: entry.name,
    detail: platformDetail(entry),
  }));
  for (const id of draft.platformEntryIds || []) {
    if (!entryOptions.some((option) => option.value === id))
      entryOptions.push({
        value: id,
        label: `${id}（入口暂不可用，已保留）`,
        detail: "",
      });
  }
  const sourceDisclosureLabel = sourceCatalogChecked && sources.data?.length === 0 && !selectedSourceIds.length &&
    !draft.collectionId && !draft.ir.endpoints.length && !draft.platformEntryIds?.length
    ? "添加代理来源" : "编辑来源";
  const missingSourceCount = sourceCatalogChecked
    ? selectedSourceIds.filter(
        (id) => !sources.data?.some((source) => source.id === id),
      ).length
    : 0;
  const sourceSummary =
    inputMode === "collection"
      ? selectedCollection
        ? `节点集合：${selectedCollection.name}`
        : draft.collectionId
          ? collections.isPaused
            ? "等待确认所选集合，原选择已保留"
            : collections.isError
              ? "暂无法检查所选集合，原选择已保留"
              : collections.isSuccess && !collections.isFetching
                ? "所选集合暂不可用，原选择已保留"
                : "正在刷新所选集合…"
          : "未选择节点集合"
      : selectedSourceIds.length
        ? missingSourceCount
          ? `${selectedSourceIds.length} 个来源，${missingSourceCount} 个暂不可用，原选择已保留`
          : selectedSourceIds.length === 1
            ? sources.data?.find((source) => source.id === selectedSourceIds[0])
                ?.name ||
              savedSourceNames.get(selectedSourceIds[0]) ||
              "1 个已选来源"
            : `${selectedSourceIds.length} 个来源`
        : draft.ir.endpoints.length
          ? "配置内置连接"
          : draft.platformEntryIds?.length
            ? "使用平台入口"
            : "尚未添加代理连接";
  const ownConnectionLabel = draft.platformEntryIds?.length ? "自有连接" : "有效连接";
  const missingEntryCount =
    entries.isSuccess && !entries.isFetching && !entries.isPaused
      ? (draft.platformEntryIds || []).filter(
          (id) => !entries.data?.some((entry) => entry.id === id),
        ).length
      : 0;
  const groupTaskActions = actions.filter((action) => !action.referenceID);
  for (const member of groupTask?.group.members || []) {
    if (
      !groupTaskActions.some((action) => action.value === actionValue(member))
    )
      groupTaskActions.push({
        value: actionValue(member),
        label: "候选连接暂不可用",
        referenceID: member.ref,
      });
  }
  const hasChosenConnections =
    selectedSourceIds.length > 0 ||
    !!draft.collectionId ||
    (draft.platformEntryIds?.length ?? 0) > 0 ||
    draft.ir.endpoints.length > 0;
  const unusedConnectionsWithDirectDefault =
    !nativeOverride &&
    draft.mode !== "nodes-only" &&
    boundOutput?.mode !== "nodes-only" &&
    !draft.ir.rules.length &&
    draft.ir.defaultAction.kind === "direct" &&
    (endpoints.length > 0 ||
      (draft.platformEntryIds?.length ?? 0) > 0 ||
      hasChosenConnections);
  const singleSourceName =
    inputMode === "sources" && selectedSourceIds.length === 1
      ? sources.data?.find((item) => item.id === selectedSourceIds[0])?.name ||
        savedSourceNames.get(selectedSourceIds[0]) ||
        ""
      : "";
  const nameSuggestions = [
    ...new Set(
      [
        selectedCollection?.name ? `${selectedCollection.name} 分流` : "",
        singleSourceName ? `${singleSourceName} 分流` : "",
        "日常使用",
        "工作分流",
      ].filter(Boolean),
    ),
  ].slice(0, 3);
  const applyDefaultProxyGroup = () => {
    const existing = draft.ir.groups.find(
      (group) =>
        group.kind === "manual" &&
        group.dynamic != null &&
        !hasDynamicConditions(group.dynamic),
    );
    const group =
      existing || {
        id: newID("group"),
        name: "节点选择",
        kind: "manual" as const,
        members: [],
        dynamic: {},
      };
    updateIR({
      groups: existing ? draft.ir.groups : [...draft.ir.groups, group],
      defaultAction: { kind: "group", ref: group.id },
    });
  };
  const editorTabs = [
    {
      key: "rules",
      label: "分流规则",
      children: (
        <>
          <Section variant="plain">
            <ProfileRulePipeline
              rules={draft.ir.rules}
              defaultAction={draft.ir.defaultAction}
              defaultActionLabel={actionDisplayLabel(draft.ir.defaultAction)}
              resources={resources.data || []}
              profileResources={draft.ir.resources}
              targetAdapterID={draft.target.adapterId}
              tunEnabled={!!draft.ir.runtime.tun?.enabled}
              sniffEnabled={!!draft.ir.runtime.sniff}
              ruleActionOptions={ruleActions.map((option) => ({
                ...option,
                description: option.referenceID || option.detail,
              }))}
              actionValue={actionValue}
              parseAction={parseAction}
              actionDisplayLabel={actionDisplayLabel}
              actionControlID={actionControlID}
              destinationErrors={destinationErrors}
              retainedActionValues={new Set(retainedOptions.map((option) => option.value))}
              newID={newID}
              onEnableSniff={
                draft.ir.runtime.sniff
                  ? undefined
                  : () => updateIR({ runtime: { ...draft.ir.runtime, sniff: true } })
              }
              onUpdateRules={(nextRules, addedResources) => {
                const newResourceRefs = (addedResources || [])
                  .filter(
                    (res) =>
                      !draft.ir.resources.some((existing) => existing.id === res.id),
                  )
                  .map((res) => ruleResourceReference(res));
                update({
                  ...includeChosenEntries(
                    nextRules.flatMap((r) => (r.action ? [r.action] : [])),
                  ),
                  ir: {
                    ...draft.ir,
                    rules: nextRules,
                    ...(newResourceRefs.length
                      ? { resources: [...draft.ir.resources, ...newResourceRefs] }
                      : {}),
                  },
                });
              }}
              onSelectRuleAction={(index, action) => {
                update({
                  ...includeChosenEntries([action]),
                  ir: {
                    ...draft.ir,
                    rules: draft.ir.rules.map((r, i) =>
                      i === index ? { ...r, action } : r,
                    ),
                  },
                });
              }}
              onOpenGroupTask={(rule, index) =>
                openGroupTask(
                  {
                    kind: "rule",
                    id: rule.id,
                    expected: rule.action,
                  },
                  `规则 ${index + 1}${rule.match.value ? ` 匹配 ${rule.match.op === "resource" ? draft.ir.resources.find((resource) => resource.id === rule.match.value)?.name || resources.data?.find((resource) => resource.id === rule.match.value)?.name || "规则文件暂不可用" : rule.match.value}` : ""}`,
                )
              }
              renderActionDetails={(rule, index) => (
                <ActionReferenceDetails
                  controlID={actionControlID({
                    kind: "rule",
                    id: rule.id,
                  })}
                  location={`规则 ${index + 1}`}
                  references={rule.action === null ? [] : [rule.action]}
                  actions={actions}
                />
              )}
            />
            <details className="profile-resource-references space-y-3 border-t pt-3 text-sm [&>summary]:min-h-11 sm:[&>summary]:min-h-9 [&>summary]:cursor-pointer [&>summary]:rounded-sm [&>summary]:py-3 [&>summary]:outline-none [&>summary]:focus-visible:ring-2 [&>summary]:focus-visible:ring-ring">
              <summary>已引用的规则文件（{draft.ir.resources.length}）</summary>
              <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                引用的规则文件
                <MultiChoice
                  value={draft.ir.resources.map((r) => r.id)}
                  options={(resources.data || []).map((r) => ({
                    value: r.id,
                    label: r.name || r.id,
                  }))}
                  onValueChange={(ids) =>
                    updateIR({
                      resources: ids.map((id) =>
                        ruleResourceReference(
                          draft.ir.resources.find((r) => r.id === id) ||
                            resources.data!.find((r) => r.id === id)!,
                        ),
                      ),
                    })
                  }
                />
              </label>
              {draft.ir.resources
                .filter((resource) => (resource.formats || []).some((f) => f.location === "local" && !!f.acceptedVersion))
                .map((resource) => {
                  const latest = resources.data?.find((item) => item.id === resource.id);
                  const policy = resource.updatePolicy === "follow" ? "follow" : "pinned";
                  return (
                    <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium" key={`resource-policy-${resource.id}`}>
                      {resource.name || resource.id} 版本策略
                      <ChoiceSelect
                        aria-label={`${resource.name || resource.id} 版本策略`}
                        value={policy}
                        options={[
                          { value: "pinned", label: "固定当前版本" },
                          { value: "follow", label: "跟随最新版本" },
                        ]}
                        onValueChange={(selected) => {
                          if (selected !== "pinned" && selected !== "follow") return;
                          const source = latest || resource;
                          updateIR({
                            resources: draft.ir.resources.map((item) => item.id === resource.id
                              ? { ...ruleResourceReference(source), updatePolicy: selected }
                              : item),
                          });
                        }}
                      />
                    </label>
                  );
                })}
              {draft.ir.resources.filter((resource) => (resource.formats || []).some((f) => f.location === "remote")).map((resource) => {
                const value = resource.downloadVia
                  ? resource.downloadVia.kind === "direct"
                    ? "direct"
                    : `${resource.downloadVia.kind}:${resource.downloadVia.ref}`
                  : "direct";
                const http = resource.downloadHTTP || {};
                const updateHTTP = (patch: NonNullable<RuleResource["downloadHTTP"]>) => {
                  const next = { ...http, ...patch };
                  const empty = Object.values(next).every((value) =>
                    value == null || value === false || value === "" || value === 0 ||
                    Array.isArray(value) && value.length === 0,
                  );
                  updateIR({
                    resources: draft.ir.resources.map((item) => item.id === resource.id
                      ? { ...item, downloadHTTP: empty ? undefined : next }
                      : item),
                  });
                };
                const updateTLS = (patch: Partial<NonNullable<NonNullable<RuleResource["downloadHTTP"]>["tls"]>>) => {
                  const next = { ...(http.tls || {}), ...patch };
                  const empty = Object.values(next).every((value) =>
                    value == null || value === false || value === "" || Array.isArray(value) && value.length === 0,
                  );
                  updateHTTP({ tls: empty ? undefined : next });
                };
                const updateECH = (patch: Partial<NonNullable<NonNullable<NonNullable<RuleResource["downloadHTTP"]>["tls"]>["ech"]>>) => {
                  const next = { ...(http.tls?.ech || {}), ...patch };
                  if (!next.config && !next.configPath) {
                    updateTLS({ ech: undefined });
                    return;
                  }
                  const update: Partial<NonNullable<NonNullable<RuleResource["downloadHTTP"]>["tls"]>> = { ech: next };
                  if (http.tls?.minVersion && http.tls.minVersion !== "1.3") update.minVersion = "1.3";
                  if (http.tls?.maxVersion && http.tls.maxVersion !== "1.3") update.maxVersion = "1.3";
                  updateTLS(update);
                };
                const tlsVersions = http.tls?.ech ? ["1.3"] : ["1.0", "1.1", "1.2", "1.3"];
                const updateHeader = (entryIndex: number, nextName: string, values: string[]) => {
                  const nextEntries = Object.entries(http.headers || {}).map(
                    ([existingName, existingValues], idx) =>
                      idx === entryIndex
                        ? ([nextName, values] as const)
                        : ([existingName, existingValues] as const),
                  );
                  updateHTTP({ headers: Object.fromEntries(nextEntries) });
                };
                const addHeader = () => {
                  const headers = { ...(http.headers || {}) };
                  let index = Object.keys(headers).length + 1;
                  let name = `X-Custom-Header-${index}`;
                  while (Object.keys(headers).some((existing) => existing.toLowerCase() === name.toLowerCase())) {
                    name = `X-Custom-Header-${++index}`;
                  }
                  updateHTTP({ headers: { ...headers, [name]: [""] } });
                };
                return (
                  <div className="grid min-w-0 gap-3" key={`download-via-${resource.id}`}>
                    <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                      {resource.name || resource.id} 下载连接
                      <ChoiceSelect
                        aria-label={`${resource.name || resource.id} 下载连接`}
                        value={value}
                        options={actions
                          .filter((action) => action.value !== "reject")
                          .map((action) => ({ value: action.value, label: action.label }))}
                        onValueChange={(selected) => {
                          const [kind, ...parts] = (selected || "direct").split(":");
                          const downloadVia = kind === "direct"
                            ? { kind: "direct" as const }
                            : { kind: kind as "endpoint" | "group", ref: parts.join(":") };
                          update({
                            ...(selected && selected !== "direct"
                              ? includeChosenEntries([downloadVia])
                              : {}),
                            ir: {
                              ...draft.ir,
                              resources: draft.ir.resources.map((item) => item.id === resource.id
                                ? { ...item, downloadVia: selected === "direct" || !selected ? undefined : downloadVia }
                                : item),
                            },
                          });
                        }}
                      />
                    </label>
                    {draft.target.adapterId === "sing-box" && (
                      <details className="rounded-lg border p-3">
                        <summary className="min-h-11 sm:min-h-9 cursor-pointer py-3 font-medium">下载连接设置</summary>
                        <div className="grid min-w-0 gap-3 pt-3 sm:grid-cols-2">
                          <label className="grid min-w-0 gap-2 text-sm font-medium">
                            下载网络实现
                            <ChoiceSelect
                              aria-label={`${resource.name || resource.id} 下载网络实现`}
                              value={http.engine || "go"}
                              options={[
                                { value: "go", label: "Go（跨平台）" },
                                { value: "apple", label: "Apple 系统原生实现" },
                              ]}
                              onValueChange={(selected) => {
                                if (selected === "go" || selected === "apple") {
                                  updateHTTP({ engine: selected === "go" ? undefined : selected });
                                }
                              }}
                            />
                            <span className="text-xs font-normal text-muted-foreground">仅在 macOS、iOS 等 Apple 设备上生效</span>
                          </label>
                          <section className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2" aria-label={`${resource.name || resource.id} 自定义请求头`}>
                            <div className="flex flex-wrap items-center justify-between gap-2">
                              <h4 className="text-sm font-medium">自定义请求头</h4>
                              <ActionButton type="button" variant="outline" onClick={addHeader}>添加请求头</ActionButton>
                            </div>
                            {Object.entries(http.headers || {}).map(([name, values], index) => (
                              <div className="grid min-w-0 gap-2 sm:grid-cols-2" key={`${resource.id}-download-header-${index}`}>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">
                                  请求头名称
                                  <Input aria-label={`${resource.name || resource.id} 请求头名称 ${index + 1}`} value={name} onChange={(event) => updateHeader(index, event.target.value, values)} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">
                                  请求头值
                                  <Textarea aria-label={`${resource.name || resource.id} 请求头值 ${index + 1}`} rows={2} value={values.join("\n")} onChange={(event) => updateHeader(index, name, event.target.value.split("\n"))} />
                                </label>
                                <ActionButton type="button" variant="ghost" className="justify-self-start sm:col-span-2" onClick={() => {
                                  const headers = { ...(http.headers || {}) };
                                  delete headers[name];
                                  updateHTTP({ headers: Object.keys(headers).length ? headers : undefined });
                                }}>移除请求头</ActionButton>
                              </div>
                            ))}
                          </section>
                          {(resource.formats || []).some((f) => f.url?.toLowerCase().startsWith("https://")) && (
                            <section className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2" aria-label={`${resource.name || resource.id} HTTPS 设置`}>
                              <div className="flex flex-wrap items-center justify-between gap-2">
                                <h4 className="text-sm font-medium">HTTPS 与 TLS</h4>
                                <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                                  <Checkbox
                                    aria-label={`${resource.name || resource.id} 自定义 TLS 设置`}
                                    checked={!!http.tls}
                                    onCheckedChange={(checked) => {
                                      if (checked) {
                                        let serverName = "";
                                        try { serverName = new URL((resource.formats || []).find((f) => f.url)?.url || "").hostname; } catch { /* URL validation reports malformed input. */ }
                                        updateHTTP({ tls: { serverName: serverName || undefined } });
                                      } else updateHTTP({ tls: undefined });
                                    }}
                                  />
                                  自定义 TLS 参数
                                </label>
                              </div>
                              {http.tls && <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                                {http.engine === "apple" && (http.tls.disableSNI || http.tls.clientCertificate || http.tls.clientCertificatePath || http.tls.ech) && <p className="text-sm text-destructive sm:col-span-2">Apple 系统原生实现不支持禁用 SNI、双向 TLS 客户端证书或 ECH。清除不支持的设置后才能保存。</p>}
                                <label className="grid min-w-0 gap-2 text-sm font-medium">
                                  TLS 服务器名称（SNI）
                                <Input aria-label={`${resource.name || resource.id} 下载 TLS 服务器名称`} value={http.tls.serverName || ""} onChange={(event) => updateTLS({ serverName: event.target.value || undefined })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">
                                  ALPN（逗号分隔）
                                  <CommaSeparatedInput aria-label={`${resource.name || resource.id} 下载 TLS ALPN`} value={http.tls.alpn || []} placeholder="例如 h2, http/1.1" onValuesChange={(alpn) => updateTLS({ alpn })} />
                                </label>
                                {http.engine !== "apple" ? <label className="grid min-w-0 gap-2 text-sm font-medium">
                                  uTLS 指纹
                                  <ChoiceSelect
                                    aria-label={`${resource.name || resource.id} 下载 uTLS 指纹`}
                                    value={http.tls.utlsFingerprint || "default"}
                                    options={[{ value: "default", label: "核心默认" }, ...["chrome", "chrome_psk", "chrome_psk_shuffle", "chrome_padding_psk_shuffle", "chrome_pq", "chrome_pq_psk", "firefox", "edge", "safari", "ios", "android", "360", "qq", "random", "randomized"].map((value) => ({ value, label: value }))]}
                                    onValueChange={(value) => updateTLS({ utlsFingerprint: value === "default" ? undefined : value })}
                                  />
                                  <span className="text-xs font-normal text-muted-foreground">选择 ClientHello 模拟指纹；不等同于真实浏览器，也不能保证规避识别。</span>
                                </label> : (http.tls.utlsFingerprint ? <p className="text-sm text-destructive sm:col-span-2">Apple 系统原生实现不支持 uTLS 指纹，请切换到 Go 实现或清除该选项。</p> : null)}
                                <label className="grid min-w-0 gap-2 text-sm font-medium">
                                  最低 TLS 版本
                                  <ChoiceSelect aria-label={`${resource.name || resource.id} 下载最低 TLS 版本`} value={http.tls.minVersion || "default"} options={[{ value: "default", label: "核心默认" }, ...tlsVersions.map((value) => ({ value, label: `TLS ${value}` }))]} onValueChange={(value) => updateTLS({ minVersion: value === "default" ? undefined : value as "1.0" | "1.1" | "1.2" | "1.3" })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">
                                  最高 TLS 版本
                                  <ChoiceSelect aria-label={`${resource.name || resource.id} 下载最高 TLS 版本`} value={http.tls.maxVersion || "default"} options={[{ value: "default", label: "核心默认" }, ...tlsVersions.map((value) => ({ value, label: `TLS ${value}` }))]} onValueChange={(value) => updateTLS({ maxVersion: value === "default" ? undefined : value as "1.0" | "1.1" | "1.2" | "1.3" })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium sm:col-span-2">
                                  自定义受信任证书（PEM）
                                  <Textarea aria-label={`${resource.name || resource.id} 下载 TLS 受信任证书`} rows={5} value={http.tls.certificate || ""} placeholder="-----BEGIN CERTIFICATE-----" onChange={(event) => updateTLS({ certificate: event.target.value || undefined, certificatePath: undefined, certificatePublicKeySha256: undefined })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">
                                  证书文件路径
                                  <Input aria-label={`${resource.name || resource.id} 下载 TLS 证书路径`} value={http.tls.certificatePath || ""} placeholder="留空时使用系统信任库" onChange={(event) => updateTLS({ certificatePath: event.target.value || undefined, certificate: undefined, certificatePublicKeySha256: undefined })} />
                                  <span className="text-xs font-normal text-muted-foreground">请填写客户端设备上的本地证书路径（文件须已存在于客户端设备）</span>
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">
                                  证书公钥 SHA-256 pin（Base64，逗号分隔）
                                  <CommaSeparatedInput aria-label={`${resource.name || resource.id} 下载 TLS 证书公钥 pin`} value={http.tls.certificatePublicKeySha256 || []} placeholder="Base64 编码的 SHA-256" onValuesChange={(certificatePublicKeySha256) => updateTLS({ certificatePublicKeySha256, certificate: undefined, certificatePath: undefined })} />
                                </label>
                                <section className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2" aria-label={`${resource.name || resource.id} TLS 客户端证书`}>
                                  <div>
                                    <h5 className="text-sm font-medium">客户端证书（双向 TLS）</h5>
                                    <p className="text-xs text-muted-foreground">证书和私钥将保存在此分流配置中，并随生成的客户端配置一并导出</p>
                                  </div>
                                  <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                                      客户端证书链（PEM）
                                      <Textarea aria-label={`${resource.name || resource.id} TLS 客户端证书`} rows={4} value={http.tls.clientCertificate || ""} placeholder="-----BEGIN CERTIFICATE-----" onChange={(event) => updateTLS({ clientCertificate: event.target.value || undefined, clientCertificatePath: undefined, clientKeyPath: undefined })} />
                                    </label>
                                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                                      客户端私钥（PEM）
                                      <Textarea aria-label={`${resource.name || resource.id} TLS 客户端私钥`} rows={4} value={http.tls.clientKey || ""} placeholder="-----BEGIN PRIVATE KEY-----" onChange={(event) => updateTLS({ clientKey: event.target.value || undefined, clientCertificatePath: undefined, clientKeyPath: undefined })} />
                                    </label>
                                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                                      客户端证书文件路径
                                      <Input aria-label={`${resource.name || resource.id} TLS 客户端证书路径`} value={http.tls.clientCertificatePath || ""} onChange={(event) => updateTLS({ clientCertificatePath: event.target.value || undefined, clientCertificate: undefined, clientKey: undefined })} />
                                    </label>
                                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                                      客户端私钥文件路径
                                      <Input aria-label={`${resource.name || resource.id} TLS 客户端私钥路径`} value={http.tls.clientKeyPath || ""} onChange={(event) => updateTLS({ clientKeyPath: event.target.value || undefined, clientCertificate: undefined, clientKey: undefined })} />
                                    </label>
                                  </div>
                                </section>
                                <section className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2" aria-label={`${resource.name || resource.id} ECH 设置`}>
                                  <div>
                                    <h5 className="text-sm font-medium">ECH（加密 ClientHello）</h5>
                                    <p className="text-xs text-muted-foreground">填写服务端提供的公共 ECH CONFIGS，不要填写私钥 ECH KEYS</p>
                                  </div>
                                  <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                                    <label className="grid min-w-0 gap-2 text-sm font-medium sm:col-span-2">
                                      公共 ECH 配置（Base64）
                                      <Textarea aria-label={`${resource.name || resource.id} 下载 ECH 公共配置`} rows={3} value={http.tls.ech?.config || ""} onChange={(event) => updateECH({ config: event.target.value || undefined, configPath: undefined })} />
                                    </label>
                                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                                      ECH 配置文件路径
                                      <Input aria-label={`${resource.name || resource.id} 下载 ECH 配置路径`} value={http.tls.ech?.configPath || ""} onChange={(event) => updateECH({ configPath: event.target.value || undefined, config: undefined })} />
                                    </label>
                                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                                      ECH 配置查询域名
                                      <Input aria-label={`${resource.name || resource.id} 下载 ECH 查询域名`} value={http.tls.ech?.queryServerName || ""} placeholder="使用核心默认值" disabled={!http.tls.ech?.config && !http.tls.ech?.configPath} onChange={(event) => updateECH({ queryServerName: event.target.value || undefined })} />
                                    </label>
                                  </div>
                                </section>
                                <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm sm:col-span-2">
                                  <Checkbox aria-label={`${resource.name || resource.id} 禁用 TLS SNI`} checked={!!http.tls.disableSNI} onCheckedChange={(checked) => updateTLS({ disableSNI: checked === true })} />
                                  不发送 SNI
                                </label>
                                <label className="grid gap-1 text-sm sm:col-span-2">
                                  <span className="flex min-h-11 sm:min-h-9 items-center gap-2">
                                    <Checkbox aria-label={`${resource.name || resource.id} 跳过 TLS 证书验证`} checked={!!http.tls.insecureSkipVerify} onCheckedChange={(checked) => updateTLS({ insecureSkipVerify: checked === true })} />
                                    跳过证书验证
                                  </span>
                                  {http.tls.insecureSkipVerify && <span className="text-xs font-normal text-destructive">将不验证服务器证书，可能连接到伪装的服务器。</span>}
                                </label>
                              </div>}
                            </section>
                          )}
                          <label className="grid min-w-0 gap-2 text-sm font-medium">
                            HTTP 版本
                            <ChoiceSelect
                              aria-label={`${resource.name || resource.id} 下载 HTTP 版本`}
                              value={http.version ? String(http.version) : "auto"}
                              options={[
                                { value: "auto", label: "自动协商（HTTP/2，必要时回退）" },
                                { value: "1", label: "HTTP/1.1" },
                                { value: "2", label: "HTTP/2" },
                                { value: "3", label: "HTTP/3" },
                              ]}
                              onValueChange={(selected) => updateHTTP(selected === "auto"
                                ? { version: undefined, disableVersionFallback: false }
                                : { version: Number(selected) as 1 | 2 | 3 })}
                            />
                          </label>
                          <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                            <Checkbox
                              aria-label={`${resource.name || resource.id} 禁止 HTTP 版本回退`}
                              checked={!!http.disableVersionFallback}
                              disabled={!http.version}
                              onCheckedChange={(checked) => updateHTTP({ disableVersionFallback: checked === true })}
                            />
                            禁止回退到较低 HTTP 版本
                          </label>
                          <label className="grid min-w-0 gap-2 text-sm font-medium">
                            绑定网卡
                            <Input aria-label={`${resource.name || resource.id} 下载绑定网卡`} value={http.bindInterface || ""} onChange={(event) => updateHTTP({ bindInterface: event.target.value || undefined })} />
                          </label>
                          <label className="grid min-w-0 gap-2 text-sm font-medium">
                            网络命名空间
                            <Input aria-label={`${resource.name || resource.id} 下载网络命名空间`} value={http.networkNamespace || ""} placeholder="名称或路径" onChange={(event) => updateHTTP({ networkNamespace: event.target.value || undefined })} />
                            <span className="text-xs font-normal text-muted-foreground">仅 Linux；使用目标设备上已存在的命名空间名称或路径</span>
                          </label>
                          <label className="grid min-w-0 gap-2 text-sm font-medium">
                            平台保护接口路径
                            <Input aria-label={`${resource.name || resource.id} 下载平台保护接口路径`} value={http.protectPath || ""} placeholder="平台未提供时留空" onChange={(event) => updateHTTP({ protectPath: event.target.value || undefined })} />
                            <span className="text-xs font-normal text-muted-foreground">仅供支持系统套接字保护接口的特定图形客户端使用，常规使用请留空</span>
                          </label>
                          <label className="grid min-w-0 gap-2 text-sm font-medium">
                            绑定 IPv4 地址
                            <Input aria-label={`${resource.name || resource.id} 下载 IPv4 地址`} value={http.ipv4BindAddress || ""} placeholder="留空使用系统选择" onChange={(event) => updateHTTP({ ipv4BindAddress: event.target.value || undefined })} />
                          </label>
                          <label className="grid min-w-0 gap-2 text-sm font-medium">
                            绑定 IPv6 地址
                            <Input aria-label={`${resource.name || resource.id} 下载 IPv6 地址`} value={http.ipv6BindAddress || ""} placeholder="留空使用系统选择" onChange={(event) => updateHTTP({ ipv6BindAddress: event.target.value || undefined })} />
                          </label>
                          <label className="grid min-w-0 gap-2 text-sm font-medium">
                            路由标记
                            <Input aria-label={`${resource.name || resource.id} 下载路由标记`} type="number" min={0} max={4294967295} value={http.routingMark ?? ""} onChange={(event) => updateHTTP({ routingMark: event.target.value === "" ? undefined : Number(event.target.value) })} />
                          </label>
                          <label className="grid min-w-0 gap-2 text-sm font-medium">
                            连接超时（秒）
                            <Input aria-label={`${resource.name || resource.id} 下载连接超时`} type="number" min={1} max={300} value={http.connectTimeoutSeconds ?? ""} placeholder="使用核心默认值" onChange={(event) => updateHTTP({ connectTimeoutSeconds: event.target.value === "" ? undefined : Number(event.target.value) })} />
                          </label>
                          <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                            <Checkbox
                              aria-label={`${resource.name || resource.id} 启用下载 TCP Fast Open`}
                              checked={!!http.tcpFastOpen}
                              onCheckedChange={(checked) => updateHTTP({ tcpFastOpen: checked === true })}
                            />
                            下载连接启用 TCP Fast Open
                          </label>
                          {http.version !== 1 && (
                            <section className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2" aria-label={`${resource.name || resource.id} HTTP/2 参数`}>
                              <h4 className="text-sm font-medium">HTTP/2 流控与保活</h4>
                              <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                                <label className="grid min-w-0 gap-2 text-sm font-medium">空闲超时（秒）
                                  <Input aria-label={`${resource.name || resource.id} HTTP 空闲超时`} type="number" min={1} max={86400} value={http.idleTimeoutSeconds ?? ""} onChange={(event) => updateHTTP({ idleTimeoutSeconds: event.target.value === "" ? undefined : Number(event.target.value) })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">保活间隔（秒）
                                  <Input aria-label={`${resource.name || resource.id} HTTP 保活间隔`} type="number" min={1} max={86400} value={http.keepAlivePeriodSeconds ?? ""} onChange={(event) => updateHTTP({ keepAlivePeriodSeconds: event.target.value === "" ? undefined : Number(event.target.value) })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">单流接收窗口（字节）
                                  <Input aria-label={`${resource.name || resource.id} HTTP 单流接收窗口`} type="number" min={1} max={4294967295} value={http.streamReceiveWindowBytes ?? ""} onChange={(event) => updateHTTP({ streamReceiveWindowBytes: event.target.value === "" ? undefined : Number(event.target.value) })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">连接接收窗口（字节）
                                  <Input aria-label={`${resource.name || resource.id} HTTP 连接接收窗口`} type="number" min={1} max={4294967295} value={http.connectionReceiveWindowBytes ?? ""} onChange={(event) => updateHTTP({ connectionReceiveWindowBytes: event.target.value === "" ? undefined : Number(event.target.value) })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">最大并发流
                                  <Input aria-label={`${resource.name || resource.id} HTTP 最大并发流`} type="number" min={1} max={2147483647} value={http.maxConcurrentStreams ?? ""} onChange={(event) => updateHTTP({ maxConcurrentStreams: event.target.value === "" ? undefined : Number(event.target.value) })} />
                                </label>
                              </div>
                            </section>
                          )}
                          {http.version === 3 && (
                            <section className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2" aria-label={`${resource.name || resource.id} QUIC 参数`}>
                              <h4 className="text-sm font-medium">HTTP/3 与 QUIC</h4>
                              <label className="grid min-w-0 gap-2 text-sm font-medium">初始数据包大小（字节）
                                <Input aria-label={`${resource.name || resource.id} QUIC 初始数据包大小`} type="number" min={1200} max={65527} value={http.initialPacketSize ?? ""} onChange={(event) => updateHTTP({ initialPacketSize: event.target.value === "" ? undefined : Number(event.target.value) })} />
                              </label>
                              <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                                <Checkbox aria-label={`${resource.name || resource.id} 禁用 QUIC 路径 MTU 发现`} checked={!!http.disablePathMtuDiscovery} onCheckedChange={(checked) => updateHTTP({ disablePathMtuDiscovery: checked === true })} />
                                禁用路径 MTU 发现
                              </label>
                            </section>
                          )}
                          <section className="grid min-w-0 gap-3 rounded-lg border p-3 sm:col-span-2" aria-label={`${resource.name || resource.id} 拨号参数`}>
                            <h4 className="text-sm font-medium">拨号参数</h4>
                            <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                              <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                                <Checkbox aria-label={`${resource.name || resource.id} 绑定地址不指定端口`} checked={!!http.bindAddressNoPort} onCheckedChange={(checked) => updateHTTP({ bindAddressNoPort: checked === true })} />
                                绑定地址不指定端口
                              </label>
                              <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                                <Checkbox aria-label={`${resource.name || resource.id} 复用本地地址`} checked={!!http.reuseAddress} onCheckedChange={(checked) => updateHTTP({ reuseAddress: checked === true })} />
                                复用本地地址
                              </label>
                              <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                                <Checkbox aria-label={`${resource.name || resource.id} 启用 TCP Multipath`} checked={!!http.tcpMultiPath} onCheckedChange={(checked) => updateHTTP({ tcpMultiPath: checked === true })} />
                                启用 TCP Multipath
                              </label>
                              <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                                <Checkbox aria-label={`${resource.name || resource.id} 禁用 TCP 保活`} checked={!!http.disableTcpKeepAlive} onCheckedChange={(checked) => updateHTTP({ disableTcpKeepAlive: checked === true, tcpKeepAliveSeconds: checked ? undefined : http.tcpKeepAliveSeconds, tcpKeepAliveIntervalSeconds: checked ? undefined : http.tcpKeepAliveIntervalSeconds })} />
                                禁用 TCP 保活
                              </label>
                              {!http.disableTcpKeepAlive && <>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">TCP 保活时间（秒）
                                  <Input aria-label={`${resource.name || resource.id} TCP 保活时间`} type="number" min={1} max={86400} value={http.tcpKeepAliveSeconds ?? ""} onChange={(event) => updateHTTP({ tcpKeepAliveSeconds: event.target.value === "" ? undefined : Number(event.target.value) })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">TCP 保活间隔（秒）
                                  <Input aria-label={`${resource.name || resource.id} TCP 保活间隔`} type="number" min={1} max={86400} value={http.tcpKeepAliveIntervalSeconds ?? ""} onChange={(event) => updateHTTP({ tcpKeepAliveIntervalSeconds: event.target.value === "" ? undefined : Number(event.target.value) })} />
                                </label>
                              </>}
                              {http.version === 3 && <label className="flex min-h-11 sm:min-h-9 items-center gap-2 text-sm">
                                <Checkbox aria-label={`${resource.name || resource.id} 启用 UDP 分片`} checked={!!http.udpFragment} onCheckedChange={(checked) => updateHTTP({ udpFragment: checked === true })} />
                                启用 UDP 分片
                              </label>}
                              <label className="grid min-w-0 gap-2 text-sm font-medium">网络策略
                                <ChoiceSelect aria-label={`${resource.name || resource.id} 下载网络策略`} value={http.networkStrategy || "default"} options={[{ value: "default", label: "默认" }, { value: "fallback", label: "回退网络" }, { value: "hybrid", label: "混合网络" }]} onValueChange={(value) => updateHTTP(value === "default" ? { networkStrategy: undefined, fallbackNetworkType: undefined, fallbackDelaySeconds: undefined } : { networkStrategy: value as "fallback" | "hybrid" })} />
                              </label>
                              {(http.networkStrategy && http.networkStrategy !== "default" || http.networkType?.length || http.fallbackNetworkType?.length) ? <p className="text-xs text-muted-foreground sm:col-span-2">仅适用于启用自动接口检测的 Android 和 Apple 图形客户端</p> : null}
                              <label className="grid min-w-0 gap-2 text-sm font-medium">网络类型
                                <MultiChoice aria-label={`${resource.name || resource.id} 下载网络类型`} value={http.networkType || []} options={["cellular", "ethernet", "other", "wifi"].map((value) => ({ value, label: ({ cellular: "蜂窝网络", ethernet: "以太网", other: "其他", wifi: "Wi-Fi" } as Record<string, string>)[value] }))} onValueChange={(value) => updateHTTP({ networkType: value.length ? value : undefined })} />
                              </label>
                              {(http.networkStrategy === "fallback" || http.networkStrategy === "hybrid") && <>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">备用网络类型
                                  <MultiChoice aria-label={`${resource.name || resource.id} 备用下载网络类型`} value={http.fallbackNetworkType || []} options={["cellular", "ethernet", "other", "wifi"].map((value) => ({ value, label: ({ cellular: "蜂窝网络", ethernet: "以太网", other: "其他", wifi: "Wi-Fi" } as Record<string, string>)[value] }))} onValueChange={(value) => updateHTTP({ fallbackNetworkType: value.length ? value : undefined })} />
                                </label>
                                <label className="grid min-w-0 gap-2 text-sm font-medium">备用网络等待时间（秒）
                                  <Input aria-label={`${resource.name || resource.id} 备用网络等待时间`} type="number" min={1} max={86400} value={http.fallbackDelaySeconds ?? ""} onChange={(event) => updateHTTP({ fallbackDelaySeconds: event.target.value === "" ? undefined : Number(event.target.value) })} />
                                </label>
                              </>}
                              <label className="grid min-w-0 gap-2 text-sm font-medium">域名解析器
                                <ChoiceSelect aria-label={`${resource.name || resource.id} 下载域名解析器`} value={http.domainResolver || (draft.ir.runtime.dns ? "" : "rw-system-dns")} options={[
                                  { value: "", label: "默认解析器" },
                                  ...(!draft.ir.runtime.dns ? [{ value: "rw-system-dns", label: "系统 DNS" }] : []),
                                  ...(draft.ir.runtime.dns?.servers || []).map((server) => ({ value: server.id, label: server.id })),
                                ]} onValueChange={(value) => updateHTTP({ domainResolver: value || undefined })} />
                              </label>
                            </div>
                          </section>
                        </div>
                      </details>
                    )}
                  </div>
                );
              })}
            </details>
            {draft.ir.resources
              .filter(
                (r) => {
                  const rv = r.formats?.[0]?.acceptedVersion;
                  return (
                    !!rv &&
                    r.updatePolicy === "pinned" &&
                    resources.data?.some(
                      (current) =>
                        current.id === r.id &&
                        current.formats?.[0]?.acceptedVersion !== rv,
                    )
                  );
                },
              )
              .map((r) => (
                <div
                  className="inline-empty rounded-lg border border-dashed p-6 text-center text-sm text-muted-foreground"
                  key={r.id}
                >
                  {r.name || r.id}：当前配置固定较早的文件版本。
                  <ActionButton
                    onClick={() =>
                      updateIR({
                        resources: draft.ir.resources.map((ref) =>
                          ref.id === r.id
                            ? {
                                ...ruleResourceReference(
                                  resources.data!.find(
                                    (current) => current.id === r.id,
                                  )!,
                                ),
                                updatePolicy: "pinned",
                              }
                            : ref,
                        ),
                      })
                    }
                    variant="outline"
                  >
                    固定到最新版本
                  </ActionButton>
                </div>
              ))}
          </Section>
        </>
      ),
    },
    {
      key: "groups",
      label: "策略组",
      children: (
        <Section variant="plain">
          <ProfileGroupManager
            groups={draft.ir.groups}
            expandedGroups={expandedGroups}
            actions={actions}
            sources={sources.data || []}
            automaticSummary={(group) =>
              automaticMemberSummary(group, sources.data || [])
            }
            getGroupUses={(groupID) =>
              groupUses(draft.ir, groupID).map((use) => ({
                key: actionLocationKey(use.location),
                label: use.label,
              }))
            }
            onToggleGroup={(groupID, open) =>
              setExpandedGroups((ids) =>
                open
                  ? ids.includes(groupID)
                    ? ids
                    : [...ids, groupID]
                  : ids.filter((id) => id !== groupID),
              )
            }
            onSetExpandedGroups={setExpandedGroups}
            onAddGroup={() => {
              const id = newID("group");
              revealGroup(id);
              updateIR({
                groups: [
                  ...draft.ir.groups,
                  {
                    id,
                    name: "新策略组",
                    kind: "manual",
                    members: [],
                  },
                ],
              });
            }}
            renderGroupEditor={(group, index, collapse) => (
              <GroupEditor
                embedded
                value={group}
                onCollapse={collapse}
                onMoveUp={
                  index > 0
                    ? () =>
                        updateIR({
                          groups: moveItem(draft.ir.groups, index, index - 1),
                        })
                    : undefined
                }
                onMoveDown={
                  index < draft.ir.groups.length - 1
                    ? () =>
                        updateIR({
                          groups: moveItem(draft.ir.groups, index, index + 1),
                        })
                    : undefined
                }
                onIntervalFocused={() =>
                  setGroupIntervalFocus((previous) => ({ ...previous, id: "" }))
                }
                intervalRaw={groupIntervalDrafts[group.id]}
                onIntervalReset={() =>
                  setGroupIntervalDrafts((previous) => {
                    const next = { ...previous };
                    delete next[group.id];
                    return next;
                  })
                }
                intervalFocus={
                  groupIntervalFocus.id === group.id
                    ? groupIntervalFocus.request
                    : 0
                }
                onIntervalInput={(raw) => {
                  setGroupIntervalDrafts((previous) => ({
                    ...previous,
                    [group.id]: raw,
                  }));
                  update({});
                }}
                targetAdapterID={draft.target.adapterId}
                actionControlID={actionControlID({
                  kind: "group",
                  id: group.id,
                })}
                actions={actions}
                sources={sources.data || []}
                usage={
                  <div
                    className="profile-group-uses flex flex-wrap items-center gap-1.5 border-t border-border/60 pt-3 text-xs"
                    aria-label="策略组用途"
                  >
                    <span className="mr-1 font-medium text-muted-foreground">
                      引用位置
                    </span>
                    {groupUses(draft.ir, group.id).length ? (
                      groupUses(draft.ir, group.id).map((use) => (
                        <ActionButton
                          key={actionLocationKey(use.location)}
                          className="h-6 min-h-6 min-w-0 rounded-md bg-background px-2 text-xs font-normal text-muted-foreground whitespace-nowrap hover:text-foreground"
                          onClick={() => {
                            setPendingRepair(null);
                            if (use.location.kind !== "default")
                              setTab(
                                use.location.kind === "rule"
                                  ? "rules"
                                  : "groups",
                              );
                            if (use.location.kind === "group")
                              revealGroup(use.location.id);
                            setUseFocus(use.location);
                          }}
                          variant="outline"
                          size="sm"
                        >
                          {use.label}
                        </ActionButton>
                      ))
                    ) : (
                      <span className="text-muted-foreground/75">
                        尚未被默认去向、规则或其他组引用
                      </span>
                    )}
                  </div>
                }
                onChange={(value, chosenMembers) =>
                  update({
                    ...(chosenMembers
                      ? includeChosenEntries(chosenMembers)
                      : {}),
                    ir: {
                      ...draft.ir,
                      groups: draft.ir.groups.map((g, i) =>
                        i === index ? value : g,
                      ),
                    },
                  })
                }
                onRemove={() => {
                  const uses = groupUses(draft.ir, group.id);
                  const remove = () =>
                    updateIR({
                      groups: draft.ir.groups.filter(
                        (item) => item.id !== group.id,
                      ),
                    });
                  if (!uses.length) return remove();
                  const openedAt = revision.current;
                  confirm({
                    title: `移除策略组「${group.name}」？`,
                    description: (
                      <>
                        <ul>
                          {uses.map((use) => (
                            <li key={actionLocationKey(use.location)}>
                              {use.label}
                            </li>
                          ))}
                        </ul>
                        <p>
                          这些引用将变为不可用，需要明确选择新的流量去向后才能发布。
                        </p>
                      </>
                    ),
                    confirmLabel: "移除策略组",
                    cancelLabel: "保留策略组",
                    destructive: true,
                    onConfirm: () => {
                      if (openedAt !== revision.current) {
                        message.warning(
                          "配置已改变，请重新查看策略组用途后移除。",
                        );
                        return;
                      }
                      remove();
                    },
                  });
                }}
              />
            )}
          />
        </Section>
      ),
    },
    {
      key: "inspection",
      label: "检查与预览",
      children: (
        <Section
          title="检查配置草稿"
          description="仅预览当前草稿生成的配置，不会自动保存或发布；正式发布时将按各订阅所选的客户端再次校验。"
        >
          <div className="flex min-w-0 flex-wrap items-end gap-3">
          <label className="standalone-label profile-diagnostic-target grid min-w-0 max-w-sm flex-1 basis-64 gap-2 text-sm font-medium">
            预览客户端
            <ChoiceSelect
              aria-label="预览客户端"
              value={clientTargetValue(draft.target)}
              options={targets}
              onValueChange={(adapterId) => {
                if (adapterId === undefined) return;
                return update({
                  target: clientTarget(adapterId),
                });
              }}
            />
          </label>
          <ActionButton
            leadingIcon={<Eye aria-hidden="true" />}
            disabled={codeDirty || unavailableSources.length > 0}
            onClick={() => {
              setError(null);
              if (!checkDestinations()) return;
              inspect.mutate(revision.current);
            }}
            variant="outline"
            pending={!!inspect.isPending}
          >
            预览配置
          </ActionButton>
          </div>
          <p className="text-xs text-muted-foreground">
            用于此处预览、原生覆盖绑定及新建订阅时的默认客户端；已有订阅保留各自的客户端与配置模式。
          </p>
        </Section>
      ),
    },
    {
      key: "runtime",
      label: "运行设置",
      children: (
        <Section title="客户端运行设置">
          <RuntimeEditor
            value={draft.ir}
            targetAdapterID={draft.target.adapterId}
            onChange={updateIR}
            numericResetKey={runtimeNumericLifetime}
            numericIDPrefix={`${editorID}-runtime-`}
            numericErrors={runtimeNumericErrors}
            onNumericEdit={(key, raw, optional = false) => {
              setRuntimeNumericErrors((previous) => {
                if (optional && raw.trim() === "") {
                  return { ...previous, [key]: false };
                }
                const parsed = exactRuntimePort(raw);
                const valid = parsed !== undefined && (key !== "tun-mtu" || parsed >= 576);
                return { ...previous, [key]: !valid };
              });
              update({});
            }}
            onRepairDNS={() => {
              const text = JSON.stringify(draft.ir, null, 2);
              setCode(text);
              setCodeBaseline(text);
              setCodeOpen(true);
            }}
          />
          <Accordion type="multiple">
            {[
              {
                key: "native",
                label: "高级：目标原生覆盖",
                children: (
                  <NativeOverrideEditor
                    value={draft.ir.nativeOverride}
                    target={draft.target}
                    mode={draft.mode}
                    onChange={(nativeOverride) => updateIR({ nativeOverride })}
                    useFullMode={() => update({ mode: "full" })}
                  />
                ),
              },
              {
                key: "advanced",
                label: "高级：配置意图与目标版本",
                children: (
                  <>
                    <div className="key-value grid gap-2 text-sm">
                      <span>目标版本</span>
                      <strong>
                        {draft.target.adapterId} {draft.target.version}
                      </strong>
                    </div>
                    <ActionButton
                      leadingIcon={<Code aria-hidden="true" />}
                      onClick={() => {
                        const text = JSON.stringify(draft.ir, null, 2);
                        setCode(text);
                        setCodeBaseline(text);
                        setCodeOpen(true);
                      }}
                      variant="outline"
                    >
                      编辑配置意图 JSON
                    </ActionButton>
                  </>
                ),
              },
            ].map((section) => (
              <AccordionItem
                key={section.key}
                value={String(section.key)}
                disabled={
                  "collapsible" in section && section.collapsible === "disabled"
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
        </Section>
      ),
    },
  ];
  return (
    <div
      className={`profile-intent-editor mx-auto w-full min-w-0 space-y-6 ${contentWidth.workspace} [&_[data-slot=input]]:h-auto [&_[data-slot=input]]:min-h-11 sm:[&_[data-slot=input]]:min-h-9 [&_input]:scroll-mt-32 [&_textarea]:scroll-mt-32 [&_[role=combobox]]:scroll-mt-32`}
      inert={!!sourceTask}
    >
      {/* Compact Unified Workspace Header Bar */}
      <header className="profile-editor-heading flex flex-col gap-3 border-b pb-4 lg:flex-row lg:items-center lg:justify-between">
        <div
          className="profile-state-strip flex min-w-0 flex-1 flex-wrap items-center gap-3"
          inert={save.isPending}
        >
          <ActionButton
            leadingIcon={<ArrowLeft aria-hidden="true" />}
            disabled={save.isPending}
            onClick={close}
            variant="ghost"
            className="-ml-2 shrink-0 whitespace-nowrap"
          >
            返回
          </ActionButton>
          <h1 className="sr-only">{persisted ? draft.name : "新建分流配置"}</h1>
          <div className="min-w-0 flex-1 sm:max-w-xs space-y-1.5">
            <label className="profile-name-field flex min-w-0 items-center gap-2 text-sm font-medium">
              <span className="sr-only">配置名称</span>
              <Input
                className="font-medium"
                value={draft.name}
                placeholder="输入配置名称（例如：日常使用）"
                aria-label="配置名称"
                aria-describedby={!draft.name.trim() ? `${editorID}-name-guidance` : undefined}
                autoFocus={focusNameOnOpen}
                onChange={(event) => update({ name: event.target.value })}
              />
            </label>
            {!draft.name.trim() && (
              <span id={`${editorID}-name-guidance`} className="block text-xs font-normal text-muted-foreground">
                填写配置名称后可保存或检查。
              </span>
            )}
            {!draft.name.trim() && nameSuggestions.length > 0 && (
              <div className="flex flex-wrap items-center gap-1.5" aria-label="配置名称建议">
                <span className="text-xs text-muted-foreground">快捷填入：</span>
                {nameSuggestions.map((suggestion) => (
                  <button
                    key={suggestion}
                    type="button"
                    onClick={() => update({ name: suggestion })}
                    className="rounded-md border bg-muted/40 px-2 py-0.5 text-xs text-foreground transition-colors hover:bg-muted focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                  >
                    {suggestion}
                  </button>
                ))}
              </div>
            )}
          </div>
          <div hidden={isNew} className="profile-state relative shrink-0">
            <details className="profile-linked-details group text-sm">
              <summary className="inline-flex h-9 cursor-pointer list-none items-center gap-1.5 rounded-md border bg-card px-3 text-xs font-medium text-muted-foreground transition-colors hover:bg-muted hover:text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring [&::-webkit-details-marker]:hidden">
                <Link2 aria-hidden="true" className="size-3.5 shrink-0" />
                <span>
                  {outputs.isPending
                    ? outputs.isPaused
                      ? "等待确认关联订阅…"
                      : "正在刷新此配置的订阅…"
                    : outputs.isError
                      ? "关联订阅暂无法检查"
                      : `关联订阅（${linkedOutputs.length}）`}
                </span>
                <ChevronDown
                  aria-hidden="true"
                  className="size-3.5 shrink-0 transition-transform group-open:rotate-180"
                />
              </summary>
              <div className="absolute right-0 z-20 mt-2 hidden w-[min(18rem,calc(100vw-2rem))] rounded-lg border bg-popover p-3 text-popover-foreground shadow-md group-open:block">
                {!outputs.isPending &&
                  !outputs.isError &&
                  (linkedOutputs.length ? (
                    <ul className="space-y-2">
                      {linkedOutputs.map((item) => (
                        <li
                          key={item.id}
                          className="flex items-center justify-between gap-2 rounded-lg border bg-muted/30 px-2.5 py-2"
                        >
                          <span className="min-w-0 truncate text-xs font-medium text-foreground">
                            {item.name}
                          </span>
                          <span className="flex shrink-0 items-center gap-1">
                            <Badge variant="outline" className="h-5 px-1.5 py-0 font-mono text-[10px]">
                              {item.target.adapterId}
                            </Badge>
                            <Badge variant="secondary" className="h-5 px-1.5 py-0 text-[10px] font-normal">
                              {item.mode === "nodes-only" ? "纯节点" : "完整配置"}
                            </Badge>
                            {item.status === "revoked" && (
                              <Badge variant="destructive" className="h-5 px-1.5 py-0 text-[10px]">
                                已撤销
                              </Badge>
                            )}
                          </span>
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <p className="text-xs text-muted-foreground">暂无关联订阅</p>
                  ))}
              </div>
            </details>
          </div>
        </div>
        <div
          className="profile-publish-action flex shrink-0 flex-wrap items-center justify-end gap-2.5"
          role="group"
          aria-label="保存与检查配置"
        >
          <span
            className="profile-save-state inline-flex items-center gap-1.5 rounded-md bg-muted/60 px-2.5 py-1 text-xs font-medium text-muted-foreground"
            role="status"
            aria-live="polite"
            aria-atomic="true"
          >
            <span
              aria-hidden="true"
              className={`size-1.5 rounded-full ${
                editorBusy
                  ? "bg-warning animate-pulse"
                  : !persisted || changed || codeDirty
                    ? "bg-warning"
                    : "bg-success"
              }`}
            />
            {quickPublishing
              ? "正在保存并发布订阅，请等待结果。"
              : save.isPending
                ? "正在保存草稿，请等待结果。"
                : saved && !codeDirty
                  ? "草稿已保存"
                  : codeDirty
                    ? "JSON 修改尚未应用"
                    : !persisted || changed
                      ? "草稿尚未保存"
                      : "已保存草稿"}
          </span>
          {/* Keep commands in their own node: a live status sibling must not
              make modal isolation hide each command individually. */}
          <div className="flex flex-wrap items-center justify-end gap-2.5">
          <ActionButton
            className="whitespace-nowrap"
            leadingIcon={<SaveOutlined aria-hidden="true" />}
            aria-label="保存草稿"
            aria-busy={save.isPending && !quickPublishing}
            onClick={async () => {
              if (submitting.current || sourceOwner.current || editorBusy)
                return;
              setError(null);
              if (!checkDestinations()) return;
              submitting.current = true;
              try {
                await save.mutateAsync();
              } catch {
                /* The mutation reports the failure and retains the draft. */
              } finally {
                submitting.current = false;
              }
            }}
            disabled={
              !draft.name.trim() ||
              codeDirty ||
              editorBusy ||
              !!sourceTask ||
              unavailableSources.length > 0
            }
            variant="outline"
            pending={!!save.isPending && !quickPublishing}
          >
            保存草稿
          </ActionButton>
          {isNew && setupStep < 3 && (
            <ActionButton
              className="whitespace-nowrap"
              disabled={editorBusy || !!sourceTask}
              onClick={() => {
                setSetupStep(setupStep + 1);
                setTab(setupStep === 1 ? "rules" : "inspection");
              }}
            >
              下一步：{setupStep === 1 ? "设置分流" : "检查配置"}
            </ActionButton>
          )}
          <ActionButton
            className="whitespace-nowrap"
            hidden={isNew && setupStep < 3}
            aria-label={!persisted || changed ? "保存并检查" : "检查发布"}
            aria-busy={save.isPending && !quickPublishing}
            disabled={
              !draft.name.trim() ||
              codeDirty ||
              editorBusy ||
              !!sourceTask ||
              unavailableSources.length > 0
            }
            onClick={async () => {
              if (submitting.current || sourceOwner.current || editorBusy)
                return;
              setError(null);
              if (!checkDestinations()) return;
              submitting.current = true;
              const handoffRevision = revision.current;
              const handoffOrigin = location.hash;
              try {
                if (!persisted || changed) await save.mutateAsync();
                if (revision.current !== handoffRevision) return;
                replaceView(handoffOrigin, () => {
                  setPublicationProfile(payload());
                  setRepairingReview(false);
                  setReviewRevision(handoffRevision);
                  setReviewOpen(true);
                });
              } catch {
                /* The mutation keeps the editable draft and reports the failure. */
              } finally {
                submitting.current = false;
              }
            }}
            variant={publishedOutputs.length > 0 ? "outline" : "default"}
            pending={!!save.isPending && !quickPublishing}
          >
            {!persisted || changed ? "保存并检查" : "检查发布"}
          </ActionButton>
          {publishedOutputs.length > 0 && (
            <ActionButton
              className="whitespace-nowrap"
              aria-label="保存并立即发布"
              aria-busy={quickPublishing}
              disabled={
                !draft.name.trim() ||
                codeDirty ||
                editorBusy ||
                !!sourceTask ||
                unavailableSources.length > 0
              }
              onClick={async () => {
                if (submitting.current || sourceOwner.current || editorBusy)
                  return;
                setError(null);
                if (!checkDestinations()) return;
                submitting.current = true;
                setQuickPublishing(true);
                let publishedAny = false;
                try {
                  if (!persisted || changed) await save.mutateAsync();
                  for (const output of publishedOutputs) {
                    await post<Output>(`/me/outputs/${output.id}/publish`, {});
                    publishedAny = true;
                    invalidateOutputPublication(client, output.id);
                  }
                  message.success(
                    `已保存并立即发布 ${publishedOutputs.length} 份订阅`,
                  );
                } catch (err) {
                  setError(err instanceof Error ? err : new Error(String(err)));
                  setErrorRevision(revision.current);
                } finally {
                  if (publishedAny) {
                    void client.invalidateQueries({ queryKey: ["outputs"] });
                  }
                  setQuickPublishing(false);
                  submitting.current = false;
                }
              }}
              variant="default"
              pending={quickPublishing}
            >
              保存并立即发布
            </ActionButton>
          )}
          </div>
        </div>
      </header>
      {isNew && <nav aria-label="创建订阅步骤" className="flex flex-wrap items-center gap-x-1 gap-y-2">
        {["添加代理", "设置分流", "检查配置"].map((label, index) => {
          const current = setupStep === index + 1;
          const done = setupStep > index + 1;
          return <div key={label} className="flex min-w-0 items-center gap-1">
            {index > 0 && <span aria-hidden="true" className={`h-px w-6 sm:w-10 ${done || current ? "bg-primary/60" : "bg-border"}`} />}
            <button type="button" aria-current={current ? "step" : undefined} onClick={() => { setSetupStep(index + 1); if (index === 2) setTab("inspection"); else if (index === 1) setTab("rules"); }} className={`flex min-h-11 sm:min-h-9 min-w-0 items-center gap-2 rounded-md px-2 text-sm outline-none transition-colors focus-visible:ring-3 focus-visible:ring-ring/50 motion-reduce:transition-none ${current ? "font-medium text-foreground" : done ? "text-foreground/80 hover:text-foreground" : "text-muted-foreground hover:text-foreground"}`}>
              <span aria-hidden="true" className={`flex size-6 shrink-0 items-center justify-center rounded-full text-xs font-medium tabular-nums ${current ? "bg-primary text-primary-foreground" : done ? "bg-primary/10 text-primary" : "border bg-card"}`}>{index + 1}</span>{label}
            </button>
          </div>;
        })}
      </nav>}
      <ProfileValidationNotice
        error={error}
        ir={draft.ir}
        onRepair={errorRevision === revision.current ? repairAction : undefined}
      />
      {outputs.isError && (
        <div className="profile-visible-error my-3 text-sm text-destructive">
          <ErrorNotice error={outputs.error} />
          <ActionButton onClick={() => outputs.refetch()} variant="outline">
            重新刷新订阅
          </ActionButton>
        </div>
      )}
      <div className="profile-editor-layout space-y-6" inert={editorBusy}>
        <div className="profile-editor space-y-6">
          <section
            hidden={isNew && setupStep === 3}
            className="surface profile-intent-task @container/profile-task scroll-mt-32 rounded-lg border bg-card p-4 outline-none focus-visible:ring-2 focus-visible:ring-ring"
            aria-label="连接与流量"
            id={`${editorID}-connections`}
            tabIndex={-1}
          >
            <div className={`profile-intent-grid grid gap-4 ${isNew ? "" : "@min-[44rem]/profile-task:grid-cols-2"} [&>div]:min-w-0`}>
              <div hidden={isNew && setupStep !== 2} className="profile-traffic-task space-y-2.5 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-right-1 motion-safe:duration-200">
                <h2 className="text-sm font-semibold text-foreground">默认流量去向</h2>
                <div className="flex flex-wrap items-end gap-2">
                  <label
                    className="standalone-label default-route grid min-w-[200px] flex-1 gap-1.5 text-xs font-medium text-muted-foreground"
                    id={actionControlID({ kind: "default" })}
                  >
                    {draft.ir.rules.length ? "未匹配规则的流量" : "所有流量"}
                    <ChoiceSelect
                      aria-label="默认流量行为"
                      className="[&>span]:truncate [&>span]:whitespace-nowrap"
                      aria-describedby={
                        actions.some(
                          (option) =>
                            option.referenceID &&
                            option.value === actionValue(draft.ir.defaultAction),
                        )
                          ? `${actionControlID({ kind: "default" })}-references`
                          : undefined
                      }
                      value={actionValue(draft.ir.defaultAction)}
                      selectedLabel={actionDisplayLabel(draft.ir.defaultAction)}
                      searchable
                      options={actions.map((option) => ({
                        ...option,
                        description: option.referenceID || option.detail,
                      }))}
                      onValueChange={(value) => {
                        if (value === undefined) return;
                        const action = parseAction(value);
                        update({
                          ir: { ...draft.ir, defaultAction: action },
                          ...includeChosenEntries([action]),
                        });
                      }}
                    />
                  </label>
                  <ActionButton
                    className="profile-candidate-action shrink-0 whitespace-nowrap"
                    aria-label="默认流量：使用多个候选连接…"
                    onClick={() =>
                      openGroupTask(
                        { kind: "default", expected: draft.ir.defaultAction },
                        draft.ir.rules.length ? "未匹配规则的流量" : "所有流量",
                      )
                    }
                    variant="outline"
                  >
                    使用多个候选连接…
                  </ActionButton>
                </div>
                <ActionReferenceDetails
                  controlID={actionControlID({ kind: "default" })}
                  location="默认去向"
                  references={[draft.ir.defaultAction]}
                  actions={actions}
                />
                {/* Keep the announcer mounted; an empty consequence has no visual card. */}
                <div
                  className="profile-traffic-outcome space-y-2 rounded-lg bg-muted p-4 text-sm empty:sr-only"
                  aria-live="polite"
                >
                  {!nativeOverride &&
                    !draft.ir.rules.length &&
                    draft.ir.defaultAction.kind === "direct" &&
                    (endpoints.length > 0 || selectedEntries.length > 0) && (
                      <>
                        <p>已导入的连接尚未用于分流。</p>
                        {draft.mode !== "nodes-only" && boundOutput?.mode !== "nodes-only" && (
                          <ActionButton
                            type="button"
                            variant="outline"
                            size="sm"
                            className="max-w-full whitespace-normal py-2 text-center"
                            onClick={applyDefaultProxyGroup}
                          >
                            一键创建「节点选择」组并设为默认去向
                          </ActionButton>
                        )}
                      </>
                    )}
                  {nativeOverride && (
                    <p>
                      上方保留结构化默认行为；原生规则或设置可能改变最终行为，请按具体客户端检查。
                    </p>
                  )}
                  {(draft.mode === "nodes-only" ||
                    boundOutput?.mode === "nodes-only") && (
                    <p>
                      纯节点订阅仅导出节点；上方分流行为保存在共享配置中，供完整配置使用。
                    </p>
                  )}
                </div>
              </div>
              <div hidden={isNew && setupStep !== 1} className={`profile-input-task space-y-2.5 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-right-1 motion-safe:duration-200 ${isNew ? "" : "@min-[44rem]/profile-task:border-l @min-[44rem]/profile-task:pl-5"}`}>
                <div className="profile-source-summary flex flex-wrap items-center justify-between gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <h2 className="text-sm font-semibold text-foreground">代理连接</h2>
                    <span className="profile-source-identity inline-flex flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
                      {sourceSummary}
                    </span>
                  </div>
                  <ActionButton
                    className="h-8 min-h-8 whitespace-nowrap text-xs"
                    size="sm"
                    ref={sourceDisclosure}
                    aria-label={sourceExpanded ? "收起来源设置" : sourceDisclosureLabel}
                    aria-expanded={sourceExpanded}
                    aria-controls={sourcePanelID}
                    onKeyDown={(event) => {
                      if (
                        event.repeat &&
                        (event.key === "Enter" || event.key === " ")
                      )
                        event.preventDefault();
                    }}
                    onClick={() => setSourceExpanded((expanded) => !expanded)}
                    variant="outline"
                  >
                    {sourceExpanded ? "收起来源设置" : sourceDisclosureLabel}
                  </ActionButton>
                </div>
                <div
                  className="profile-input-result flex flex-wrap items-center gap-x-3 gap-y-1 text-sm tabular-nums text-muted-foreground [&_strong]:font-medium [&_strong]:text-foreground"
                  aria-live="polite"
                >
                  {effectiveInputs.status === "pending" ? (
                    <span>
                      {effectiveInputs.paused
                        ? `等待确认${ownConnectionLabel}…`
                        : `正在计算${ownConnectionLabel}…`}
                    </span>
                  ) : effectiveInputs.status === "error" ? (
                    <strong>{ownConnectionLabel}暂不可用</strong>
                  ) : (
                    <strong>{endpoints.length === 0 &&
                      !selectedSourceIds.length && !draft.collectionId &&
                      !draft.platformEntryIds?.length && !draft.ir.endpoints.length &&
                      (draft.ir.defaultAction.kind === "direct" || draft.ir.defaultAction.kind === "reject") &&
                      !draft.ir.rules.length && !draft.ir.groups.length
                      ? "直连与拒绝不需要代理连接"
                      : draft.platformEntryIds?.length
                        ? `自有连接：${endpoints.length} 个`
                        : `${endpoints.length} 个有效连接`}</strong>
                  )}
                  {!!draft.platformEntryIds?.length && (entries.isPaused ? (
                    <strong>等待确认平台入口…</strong>
                  ) : entries.isFetching || entries.isPending ? (
                    <strong>正在刷新平台入口…</strong>
                  ) : entries.isError ? (
                    <strong>平台入口暂无法检查</strong>
                  ) : (
                    selectedEntries.length > 0 && (
                      <strong>平台入口：{selectedEntries.length} 个</strong>
                    )
                  ))}
                  {missingEntryCount > 0 && (
                    <span>
                      {missingEntryCount} 个平台入口暂不可用，原选择已保留。
                    </span>
                  )}
                  {effectiveInputs.status === "empty" &&
                    effectiveInputs.mode !== "manual" && (
                      <span>筛选处理后没有可用节点；原有的分流去向引用已保留。</span>
                    )}
                </div>
                <div
                  id={sourcePanelID}
                  className="profile-source-settings space-y-4"
                  hidden={!sourceExpanded}
                >
                  {effectiveInputs.mode === "manual" &&
                    endpoints.length > 0 && (
                      <p className="muted text-sm text-muted-foreground">
                        内置连接可在配置意图 JSON 中编辑。
                      </p>
                    )}
                  <details open={!isNew || inputMode === "collection"} className="space-y-3">
                    <summary hidden={!isNew} className="cursor-pointer text-sm text-muted-foreground">高级连接设置</summary>
                  <RadioGroup
                    aria-label="连接来源方式"
                    value={inputMode}
                    onValueChange={(value) =>
                      ((event) => {
                        const mode = event.target.value as
                          "sources" | "collection";
                        if (inputMode === "sources")
                          retainedSources.current = draft.sourceIds || [];
                        else retainedCollection.current = draft.collectionId;
                        setInputMode(mode);
                        changeInputs(
                          mode === "sources"
                            ? {
                                sourceIds: retainedSources.current,
                                collectionId: undefined,
                              }
                            : {
                                sourceIds: [],
                                collectionId: retainedCollection.current,
                              },
                        );
                      })({ target: { value } })
                    }
                  >
                    {[
                      { value: "sources", label: "直接选择来源" },
                      { value: "collection", label: "使用节点集合" },
                    ].map((option) => (
                      <Label
                        key={option.value}
                        className="flex cursor-pointer items-center gap-2 rounded-md border p-3 has-[[data-state=checked]]:border-primary"
                      >
                        <RadioGroupItem
                          value={String(option.value)}
                          disabled={"disabled" in option && !!option.disabled}
                        />
                        {option.label}
                      </Label>
                    ))}
                  </RadioGroup>
                  </details>
                  {inputMode === "sources" ? (
                    <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                      订阅来源
                      <MultiChoice
                        ref={sourceSelection}
                        aria-label="使用的订阅来源"
                        value={draft.sourceIds || []}
                        placeholder="选择已有来源，或添加新来源"
                        options={sourceOptions}
                        searchable
                        onValueChange={(sourceIds) =>
                          changeInputs({ sourceIds })
                        }
                      />
                    </label>
                  ) : (
                    <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                      复用节点集合
                      <ChoiceSelect
                        ref={collectionSelection}
                        clearable
                        aria-label="复用节点集合"
                        value={draft.collectionId}
                        placeholder="选择已整理的集合"
                        options={collectionOptions}
                        searchable
                        onValueChange={(collectionId) =>
                          collectionId
                            ? changeInputs({ collectionId })
                            : clearCollection()
                        }
                      />
                    </label>
                  )}

                  <ActionButton
                    ref={sourceTrigger}
                    onKeyDown={(event) => {
                      if (
                        event.repeat &&
                        (event.key === "Enter" || event.key === " ")
                      )
                        event.preventDefault();
                    }}
                    onClick={(event) => {
                      setSourceNotice(null);
                      openSourceTask(event.currentTarget);
                    }}
                    leadingIcon={<Plus aria-hidden="true" />}
                    variant="outline"
                  >
                    添加来源
                  </ActionButton>
                  {inputMode === "collection" && (
                    <p className="muted text-sm text-muted-foreground">
                      将新来源加入此配置时，会改为直接选择来源；可切回原集合。
                    </p>
                  )}
                  {!!entryOptions.length && (
                    <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                      平台线路
                      <MultiChoice
                        aria-label="使用的平台入口"
                        placeholder="选择要加入此配置的平台线路"
                        value={draft.platformEntryIds || []}
                        searchable
                        onValueChange={(platformEntryIds) =>
                          update({ platformEntryIds })
                        }
                        options={entryOptions.map((option) => ({
                          ...option,
                          description:
                            "detail" in option ? option.detail : undefined,
                        }))}
                      />
                    </label>
                  )}

                  {endpoints.length > 0 && (
                    <Accordion type="multiple">
                      {[
                        {
                          key: "nodes",
                          label: `已导入的外部节点（${endpoints.length}）`,
                          children: (
                            <DataTable
                              rowKey="id"
                              rows={endpoints}
                              columns={[
                                { title: "名称", accessor: "name" },
                                { title: "地区", accessor: "region" },
                                {
                                  title: "协议",
                                  render: (_, node) => node.connection.protocol,
                                },
                              ]}
                              pageSize={8}
                              compact
                            />
                          ),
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
                  )}
                </div>
                {isNew && setupStep === 1 && hasChosenConnections && (
                  <div className="flex flex-wrap items-center justify-end gap-2 border-t pt-4">
                    <ActionButton
                      type="button"
                      variant="outline"
                      size="sm"
                      onClick={() => {
                        setSetupStep(3);
                        setTab("inspection");
                      }}
                    >
                      跳过分流，直接检查配置
                    </ActionButton>
                  </div>
                )}
              </div>
            </div>
            <SourceSelectionIssues
              sources={unavailableSources}
              onRepair={(source, trigger) => {
                setSourceNotice(null);
                setError(null);
                openSourceTask(trigger, source, true);
              }}
              onRemove={
                inputMode === "sources"
                  ? (source) => {
                      setError(null);
                      changeInputs({
                        sourceIds: (draft.sourceIds || []).filter(
                          (id) => id !== source.id,
                        ),
                      });
                      focusSourceInput("sources");
                    }
                  : undefined
              }
              removeCollection={
                inputMode === "collection" ? (
                  <ActionButton
                    onClick={clearCollection}
                    variant="outline"
                    size="sm"
                  >
                    移除此集合
                  </ActionButton>
                ) : undefined
              }
            />
            {sourceNotice && (
              <Notice
                tone="warning"
                title={
                  <span className="flex items-center justify-between gap-3">
                    来源已保存，尚未加入此草稿
                    <ActionButton
                      variant="ghost"
                      size="sm"
                      aria-label="关闭来源提示"
                      onClick={() => setSourceNotice(null)}
                    >
                      关闭
                    </ActionButton>
                  </span>
                }
                action={
                  <ActionButton
                    onKeyDown={(event) => {
                      if (
                        event.repeat &&
                        (event.key === "Enter" || event.key === " ")
                      )
                        event.preventDefault();
                    }}
                    onClick={(event) =>
                      openSourceTask(event.currentTarget, sourceNotice)
                    }
                    variant="outline"
                  >
                    {canResumeSourceReview(sourceNotice)
                      ? "查看变化"
                      : "继续编辑"}
                  </ActionButton>
                }
              >
                {
                  <>
                    <p>
                      「{sourceNotice.name}」
                      {sourceNotice.candidate
                        ? "有尚未应用的更新。"
                        : !sourceNotice.enabled
                          ? "已暂停。"
                          : !sourceNotice.snapshot
                            ? "尚无可用节点。"
                            : sourceStatusUnknown(sourceNotice)
                              ? "来源状态待确认。"
                              : sourceHasFailure(sourceNotice)
                                ? "最近导入未完成。"
                                : "当前节点仍可用。"}
                    </p>
                    {sourceIssueText(sourceNotice) && (
                      <p>{sourceIssueText(sourceNotice)}</p>
                    )}
                  </>
                }
              </Notice>
            )}
            {sources.isError && (
              <div className="profile-visible-error my-3 text-sm text-destructive">
                <ErrorNotice error={sources.error} />
                <ActionButton
                  onClick={() => sources.refetch()}
                  variant="outline"
                >
                  重新加载来源
                </ActionButton>
              </div>
            )}
            {collections.isError && (
              <div className="profile-visible-error my-3 text-sm text-destructive">
                <ErrorNotice error={collections.error} />
                <ActionButton
                  onClick={() => collections.refetch()}
                  variant="outline"
                >
                  重新加载集合
                </ActionButton>
              </div>
            )}
            {entries.isError && (
              <div className="profile-visible-error my-3 text-sm text-destructive">
                <ErrorNotice error={entries.error} />
                <ActionButton
                  onClick={() => entries.refetch()}
                  variant="outline"
                >
                  重新加载平台入口
                </ActionButton>
              </div>
            )}
            {effectiveInputs.error &&
              !unavailableSources.length &&
              effectiveInputs.error !== sources.error &&
              effectiveInputs.error !== collections.error && (
                <div className="profile-visible-error my-3 text-sm text-destructive">
                  <ErrorNotice error={effectiveInputs.error} />
                  <ActionButton
                    onClick={() => effectiveInputs.retry()}
                    variant="outline"
                  >
                    重新计算有效连接
                  </ActionButton>
                </div>
              )}
            {!effectiveInputs.error &&
              effectiveInputs.diagnostics.map((item, index) => (
                <p className="muted text-sm text-muted-foreground" key={index}>
                  {item}
                </p>
              ))}
            {missingOccurrences.length > 0 && (
              <Notice
                tone="warning"
                title="部分流量去向当前不可用"
                aria-label="部分流量去向当前不可用"
                className="profile-validation-notice space-y-3"
              >
                {
                  <>
                    <p>原选择已保留，请明确选择替代连接后再发布。</p>
                    <ul className="profile-missing-actions flex flex-wrap gap-2">
                      {missingControls.map((issue) => {
                        const repair = actionRepair(draft.ir, issue);
                        return (
                          repair && (
                            <li
                              key={`${actionLocationKey(issue.location)}:${issue.reference.kind}:${issue.reference.id}`}
                            >
                              <span>{repair.title}</span>
                              <ActionButton
                                onClick={() => repairAction(issue)}
                                variant="outline"
                              >
                                {repair.action}
                              </ActionButton>
                            </li>
                          )
                        );
                      })}
                    </ul>
                  </>
                }
              </Notice>
            )}
            {errors.length > 0 && (
              <Notice
                tone="warning"
                title="继续完善策略组"
                action={
                  <ActionButton
                    onClick={() => showDetails("groups")}
                    variant="outline"
                  >
                    检查策略组
                  </ActionButton>
                }
              >
                {errors.join(" ")}
              </Notice>
            )}
            {resources.isError && (
              <div className="profile-visible-error my-3 text-sm text-destructive">
                <ErrorNotice error={resources.error} />
                <ActionButton
                  onClick={() => resources.refetch()}
                  variant="outline"
                >
                  重新加载规则文件
                </ActionButton>
              </div>
            )}
            {nativeTargetMismatch && (
              <Notice
                tone="warning"
                title="原生覆盖的客户端绑定需要调整"
                action={
                  <ActionButton
                    onClick={() => showDetails("runtime")}
                    variant="outline"
                  >
                    检查运行设置
                  </ActionButton>
                }
              >
                {
                  "原文与原客户端绑定已保留；请前往「运行设置」调整，当前无法直接按新客户端发布。"
                }
              </Notice>
            )}
            {nativeOverride && draft.mode === "nodes-only" && (
              <Notice tone="warning" title="纯节点模式不支持原生覆盖">
                {"原文仍保留。请在运行设置中选择完整配置，或明确移除覆盖。"}
              </Notice>
            )}
          </section>
          {isNew && setupStep === 3 && unusedConnectionsWithDirectDefault && (
            <Notice
              tone="warning"
              title="已选代理连接尚未用于分流"
              action={
                <ActionButton
                  type="button"
                  variant="outline"
                  size="sm"
                  className="max-w-full whitespace-normal py-2 text-center"
                  onClick={applyDefaultProxyGroup}
                >
                  一键设为「节点选择」默认去向
                </ActionButton>
              }
            >
              当前默认流量去向仍为「直连」。若要让流量走代理，可一键创建含全部连接的「节点选择」策略组。
            </Notice>
          )}
          {isNew && setupStep === 3 && <section aria-label="配置摘要" className="space-y-4 rounded-lg border bg-card p-5">
            <h2 className="font-semibold">发布前确认</h2>
            <dl className="grid gap-4 text-sm sm:grid-cols-3">
              <div><dt className="text-muted-foreground">配置名称</dt><dd className="mt-1 font-medium wrap-anywhere">{draft.name || "尚未命名"}</dd></div>
              <div><dt className="text-muted-foreground">代理连接</dt><dd className="mt-1">{(effectiveInputs.status === "success" || effectiveInputs.status === "empty") ? `${endpoints.length} 个` : "待检查"}</dd></div>
              <div><dt className="text-muted-foreground">分流规则</dt><dd className="mt-1">{draft.ir.rules.length} 条</dd></div>
            </dl>
          </section>}
          <div hidden={isNew && setupStep === 1} ref={detailTabs} id={`${editorID}-details`} className="profile-editor-tools scroll-mt-32 space-y-4">
            <Tabs
              className="profile-editor-tabs space-y-4"
              value={tab}
              onValueChange={(key) => {
                setPendingRepair(null);
                setTab(key);
                if (isNew) setSetupStep(key === "inspection" ? 3 : 2);
              }}
            >
              {
                <div className="border-b">
                <ScrollableTabsList aria-label="配置内容" variant="line" className="gap-5 px-0">
                  {editorTabs.map((section) => (
                    <TabsTrigger
                      key={section.key}
                      value={String(section.key)}
                      data-section={section.key}
                      disabled={save.isPending || ("disabled" in section && !!section.disabled)}
                    >
                      {section.label}
                    </TabsTrigger>
                  ))}
                </ScrollableTabsList>
                </div>
              }
              {editorTabs.map((section) => (
                <TabsContent key={section.key} value={String(section.key)}
                  forceMount={section.key === "runtime" && runtimeVisited ? true : undefined}
                  className="data-[state=inactive]:hidden">
                  <div id={`${editorID}-section-${section.key}`} className="scroll-mt-32">
                    {section.children}
                  </div>
                </TabsContent>
              ))}
            </Tabs>
          </div>
        </div>
      </div>
      <TaskDialog
        title="创建并使用策略组"
        className="profile-candidate-modal"
        bodyProps={{ className: "space-y-4" }}
        open={!!groupTask}
        onOpenChange={(nextOpen) => {
          if (!nextOpen)
            (() => {
              groupTaskOwner.current = null;
              setGroupTask(null);
            })();
        }}
        size="lg"
        footer={
          <>
            <div className="mr-auto text-sm text-muted-foreground">
              {groupTask && <>用于当前草稿：{groupTask.ownerLabel}</>}
            </div>
            <ActionButton
              variant="outline"
              onClick={() => {
                groupTaskOwner.current = null;
                setGroupTask(null);
              }}
            >
              取消
            </ActionButton>
            <ActionButton
              disabled={!groupTask || groupErrors([groupTask.group]).length > 0}
              onClick={() => {
                if (!groupTask || groupTaskOwner.current !== groupTask) return;
                if (groupTask.group.kind !== "manual" && newGroupInterval !== undefined && newGroupInterval !== "" && exactDraftInteger(newGroupInterval) === undefined) {
                  setGroupTaskError("测试间隔请填写大于 0 的整数（秒）。");
                  setGroupIntervalFocus((previous) => ({ id: groupTask.group.id, request: previous.request + 1 }));
                  return;
                }
                if (
                  groupTask.group.members.some(
                    (member) =>
                      !groupTaskActions.some(
                        (action) =>
                          action.value === actionValue(member) &&
                          !action.referenceID,
                      ),
                  )
                ) {
                  setGroupTaskError(
                    "所选候选连接已不可用，原选择已保留，请重新选择。",
                  );
                  return;
                }
                if (
                  !inventoryResolved &&
                  groupTask.group.members.some(
                    (member) => member.kind === "endpoint",
                  )
                ) {
                  setGroupTaskError("正在刷新候选连接，请完成检查后重试。");
                  return;
                }
                const result = bindCreatedGroup(
                  draft,
                  groupTask.target,
                  groupTask.group,
                  (entries.data || []).map((entry) => entry.id),
                );
                if (!result.ok) {
                  setGroupTaskError(
                    "原流量去向已改变，请取消后从需要调整的位置重新打开。",
                  );
                  return;
                }
                groupTaskOwner.current = null;
                update({
                  ir: result.profile.ir,
                  platformEntryIds: result.profile.platformEntryIds,
                });
                setGroupTask(null);
              }}
            >
              创建并使用
            </ActionButton>
          </>
        }
      >
        {groupTask && (
          <>
            <GroupEditor
              value={groupTask.group}
              onIntervalFocused={() => setGroupIntervalFocus((previous) => ({ ...previous, id: "" }))}
              intervalRaw={newGroupInterval}
              onIntervalReset={() => setNewGroupInterval(undefined)}
              onIntervalInput={setNewGroupInterval}
              intervalFocus={groupIntervalFocus.id === groupTask.group.id ? groupIntervalFocus.request : 0}
              targetAdapterID={draft.target.adapterId}
              actionControlID={`${editorID}-new-group`}
              actions={groupTaskActions}
              sources={sources.data || []}
              onChange={(group) => {
                const next = { ...groupTask, group };
                groupTaskOwner.current = next;
                setGroupTask(next);
              }}
            />
            {!groupTask.group.name.trim() ||
            (!groupTask.group.members.length && !groupTask.group.dynamic) ? (
              <p className="muted text-sm text-muted-foreground">
                填写组名，并选择固定成员或自动加入连接。
              </p>
            ) : (
              !!groupErrors([groupTask.group]).length && (
                <p className="profile-field-error text-sm text-destructive">
                  {groupErrors([groupTask.group]).join(" ")}
                </p>
              )
            )}
            {groupTaskError && <Notice tone="error" title={groupTaskError} />}
          </>
        )}
      </TaskDialog>
      <TaskSheet
        title="草稿配置预览"
        open={!!preview}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) (() => setPreview(null))();
        }}
        size="lg"
      >
        {preview && (
          <Section title={preview.valid === false ? "需要调整" : "生成结果"}>
            {preview.diagnostics?.map((d, i) => (
              <Notice
                key={i}
                className="preview-diagnostic text-sm text-muted-foreground"
                tone={preview.valid === false ? "warning" : "info"}
                title={d}
              />
            ))}
            {preview.nativeOverride && (
              <NativeOverrideResult value={preview.nativeOverride} />
            )}
            {preview.artifacts?.map((artifact, i) => (
              <div key={i} className="space-y-2">
                <h4 className="break-all font-mono text-xs text-muted-foreground">
                  {artifact.path}
                </h4>
                <NativeConfigPreview content={redact(artifact.content)} />
              </div>
            ))}
            {preview.content && (
              <NativeConfigPreview content={redact(preview.content)} />
            )}
          </Section>
        )}
      </TaskSheet>
      <TaskSheet
        title="配置意图 JSON"
        bodyProps={{ className: "space-y-4" }}
        open={codeOpen}
        onOpenChange={(nextOpen) => {
          if (!nextOpen) closeCode();
        }}
        size="lg"
        footer={
          <ActionButton
            onClick={() => {
              try {
                const ir = parseDraftIR(JSON.parse(code));
                const irActions: ActionRef[] = [
                  ...(ir.defaultAction ? [ir.defaultAction] : []),
                  ...(ir.rules ?? []).flatMap((r) => (r.action ? [r.action] : [])),
                  ...(ir.resources ?? []).flatMap((res) => (res.downloadVia ? [res.downloadVia] : [])),
                  ...(ir.groups ?? []).flatMap((g) => [
                    ...(g.members ?? []),
                    ...(g.xrayFallbackEndpointId
                      ? [{ kind: "endpoint" as const, ref: g.xrayFallbackEndpointId }]
                      : []),
                  ]),
                ];
                update({ ...includeChosenEntries(irActions), ir });
                // Applying JSON explicitly replaces the form intent, including
                // raw numeric edits whose accepted value did not change.
                setGroupIntervalDrafts({});
                setRuntimeNumericErrors({});
                setRuntimeNumericFocus(null);
                setRuntimeNumericLifetime((lifetime) => lifetime + 1);
                setCodeBaseline(code);
                setCodeOpen(false);
              } catch (e) {
                message.error((e as Error).message);
              }
            }}
            variant="outline"
          >
            应用到草稿
          </ActionButton>
        }
      >
        <p className="muted text-sm text-muted-foreground">
          应用到草稿后仍需保存。
        </p>
        <Textarea
          className="json-editor min-h-48 font-mono text-xs"
          rows={30}
          aria-label="配置意图 JSON 文本"
          value={code}
          onChange={(e) => setCode(e.target.value)}
          spellCheck={false}
        />
      </TaskSheet>
      <SourceImportTask
        open={!!sourceTask}
        source={sourceTask?.source}
        onFinish={(result) => {
          if (!sourceTask || sourceOwner.current !== sourceTask) return;
          if (sourceTask.selected) {
            // Source-only recovery never rewrites the parent input mode/recipe.
            setSourceNotice(null);
            setError(null);
            setPreview(null);
          } else if (result.kind === "ready") {
            const source = result.source;
            setSavedSourceNames((current) =>
              new Map(current).set(source.id, source.name),
            );
            if (inputMode === "collection")
              retainedCollection.current = draft.collectionId;
            const previousSources =
              inputMode === "sources"
                ? draft.sourceIds || []
                : retainedSources.current;
            setInputMode("sources");
            update({
              sourceIds: [...new Set([...previousSources, source.id])],
              collectionId: undefined,
            });
            setSourceNotice(null);
          } else setSourceNotice(result.source || null);
          sourceOwner.current = null;
          sourceReturnFocus.current = true;
          setSourceTask(null);
        }}
      />
      <AccessSubscription
        output={publishedAccess?.output || null}
        replacement={publishedAccess?.replacement}
        onClose={() => setPublishedAccess(null)}
      />
      {reviewOpen && (
        <ProfilePublicationDialog
          profile={publicationProfile}
          preferredOutput={boundOutput}
          suspended={
            repairingReview ||
            !completeDraft.ok ||
            reviewRevision !== revision.current
          }
          onRepair={
            reviewRevision === revision.current
              ? (issue) => {
                  setRepairingReview(true);
                  repairAction(issue);
                }
              : undefined
          }
          onPublished={(value, created, replaced) => {
            setBoundOutput(value);
            if (created || replaced || value.delivery === "bundle")
              setPublishedAccess({ output: value, replacement: replaced ? "publication" : undefined });
          }}
          onClose={() => setReviewOpen(false)}
        />
      )}
    </div>
  );
}
