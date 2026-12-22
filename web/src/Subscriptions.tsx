import type { QuickSubscriptionSeed } from "./QuickSubscriptionDialog";
import { WireGuardClients } from "./WireGuardClients";
import type { AccessSubscription as AccessSubscriptionComponent } from "./SubscriptionAccess";
import { previewUsesBundle, PublicationTechnicalPreview } from "./SubscriptionPreview";
export { previewUsesBundle, PublicationTechnicalPreview } from "./SubscriptionPreview";
import { SubscriptionStart } from "./ui-patterns/subscription-start";
import {
  Table, TableHeader, TableBody, TableRow, TableHead, TableCell,
} from "@/components/ui/table";
import { cn } from "@/lib/utils";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import { WorkspaceFrame } from "@/ui-patterns/workspace-frame";
import { useSubscriptionRotationState } from "./subscription-rotation-state";
import { groupSubscriptionInventory, type SubscriptionStatusFilter, type SubscriptionCheckFilter } from "./subscription-inventory";
import { ResourceToolbar, SearchField, ToolbarFilter } from "@/ui-patterns/resource-toolbar";
import type { ComponentProps, MouseEvent, ReactNode } from "react";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
} from "@/components/ui/dropdown-menu";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { SubscriptionQRCode } from "./ui-patterns/qr-code";
import { LoadingState } from "./ui-patterns/loading-state";
import {
  Accordion,
  AccordionItem,
  AccordionTrigger,
  AccordionContent,
} from "@/components/ui/accordion";
import { Progress } from "@/components/ui/progress";
import {
  Card,
  CardHeader,
  CardTitle,
  CardDescription,
  CardAction,
  CardContent,
} from "@/components/ui/card";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { PageNavigation } from "@/ui-patterns/page-navigation";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { useForm, useWatch, AppField, AppForm } from "@/ui-patterns/form";
import { Input } from "@/components/ui/input";
import { Notice } from "@/ui-patterns/notice";
import { useConfirm } from "@/ui-patterns/confirmations";
import { toast } from "sonner";
import { ActionButton } from "@/ui-patterns/actions";
import { Badge } from "@/components/ui/badge";
import { Switch } from "@/components/ui/switch";
import {
  CalendarClock,
  ShieldCheck,
  Copy,
  Download,
  Ellipsis,
  Link,
  LoaderCircle,
  Plus,
  Search,
  Trash2,
  Upload,
  Zap,
} from "lucide-react";
import { revealFocusedPolicyModalControl } from "./drawer-control-visibility";
import { policyStatusLabel } from "./access-policy-model";
import { WORKSPACE_NAVIGATION_EVENT } from "./workspace-history";
import { useWorkspaceViewEntry } from "./useWorkspaceViewEntry";
import {
  invalidateOutputComparison,
  invalidateOutputPublication,
  outputInputSequence,
  rememberOutputComparison,
  useOutputComparison,
  useOutputComparisonKinds,
  useOutputComparisonChecks,
} from "./output-comparison";
import {
  useSubscriptionContext,
  WorkspaceHistoryContext,
} from "./SubscriptionContext";
import {
  ProfileValidationNotice,
  type MissingActionReference,
} from "./profile-validation";
import { configuredOverrideAdapters, inferSubscriptionTarget, overrideClientTargets } from "./client-targets";
import {
  Suspense,
  type ComponentRef,
  useContext,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
} from "react";
import { lazyPage } from "./PageBoundary";
import { useOptionalSessionAccess } from "./SessionBoundary";
import { RoutingReview, RoutingSummaryView } from "./RoutingSummary";
import { NodeChanges } from "./NodeChanges";
import { SemanticOutputChanges } from "./SemanticOutputChanges";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import {
  APIError,
  list,
  post,
  request,
  requestOutputBundle,
  downloadAuthenticatedFile,
  usesTokenAuthentication,
} from "./api";
import type {
  Output,
  OutputCreation,
  OutputStatus,
  Overview,
  Profile,
  Preview,
} from "./types";
import type { Page } from "./App";
import {
  bytesLabel,
  dateLabel,
  emptyProfile,
  newID,
  resetCountdown,
  redact,
} from "./model";
import {
  CodePreview,
  EmptyState,
  ErrorNotice,
  PageHeader,
  QueryState,
  Section,
  Status,
} from "./components";
const SubscriptionEditor = lazyPage(() =>
  import("./Profiles").then((module) => ({ default: module.ProfileEditor })),
);
const NativeProfileImportDialog = lazyPage(() =>
  import("./NativeProfileImportDialog").then((module) => ({
    default: module.NativeProfileImportDialog,
  })),
);
const LazyAccessSubscription = lazyPage(() =>
  import("./SubscriptionAccess").then((module) => ({
    default: module.AccessSubscription,
  })),
);
const LazyUpdateOutput = lazyPage(() =>
  import("./SubscriptionAccess").then((module) => ({ default: module.UpdateOutput })),
);
const LazyQuickSubscriptionDialog = lazyPage(() =>
  import("./QuickSubscriptionDialog").then((module) => ({
    default: module.QuickSubscriptionDialog,
  })),
);

function DeferredAccessSubscription(props: ComponentProps<typeof AccessSubscriptionComponent>) {
  const [opened, setOpened] = useState(false);
  if (props.output && !opened) setOpened(true);
  if (!props.output && !opened) return null;
  return (
    <Suspense fallback={<LoadingState layout="form" label="正在打开订阅" />}>
      <LazyAccessSubscription {...props} />
    </Suspense>
  );
}
export type SubscriptionView = "overview" | "profiles" | "outputs";
export type SourceProfileEntry = {
  token: string;
  sourceId?: string;
  collectionId?: string;
  quick?: boolean;
};
// Account authorization is not a client subscription's publication lifecycle.
function OverviewPolicyStatus({ value }: { value?: string }) {
  if (value === "active") return null;
  return <Badge variant="secondary">{policyStatusLabel(value)}</Badge>;
}

function OutputComparisonLine({
  output,
  pending,
}: {
  output: Output;
  pending: boolean;
}) {
  const comparison = useOutputComparison(output);
  if (output.status !== "published") return null;
  return (
    <p
      className="subscription-comparison-state mt-2 text-xs leading-5 text-muted-foreground"
      role="status"
    >
      {pending && comparison.kind !== "checking" ? (
        "等待检查更新"
      ) : comparison.outcome ? (
        <>
          {comparison.kind === "changed" || comparison.kind === "repair" ? (
            <strong className="subscription-comparison-outcome flex items-center gap-2">
              {comparison.outcome}
            </strong>
          ) : (
            <span>{comparison.outcome}</span>
          )}{" "}
          <span className="subscription-comparison-date text-xs text-muted-foreground">
            {comparison.checkedAtLabel}
          </span>
        </>
      ) : (
        comparison.text
      )}
    </p>
  );
}
function OutputUpdateButton({
  output,
  pending,
  busy,
  disabled,
  onClick,
}: {
  output: Output;
  pending: boolean;
  busy: boolean;
  disabled: boolean;
  onClick: () => void;
}) {
  const comparison = useOutputComparison(output);
  const label =
    output.status === "revoked"
      ? "检查重新发布"
      : !pending && comparison.kind === "changed"
        ? "查看修改"
        : "检查更新";
  return (
    <ActionButton
      aria-label={label}
      aria-busy={busy}
      disabled={disabled}
      onClick={onClick}
      variant="outline"
      size="sm"
      pending={!!(busy && { icon: <LoaderCircle aria-hidden="true" /> })}
    >
      {label}
    </ActionButton>
  );
}
// One relational inventory: saved configuration first, its independent links second.
// Ordinary inventory uses frozen metadata; comparisons are explicit scoped reads.
export function SubscriptionsPage({
  view = "overview",
  showServiceSummary = true,
  sourceDraft,
  onSourceDraftConsumed,
  onStartProxySubscription,
}: {
  onStartProxySubscription?: () => void;
  navigate?: (page: Page) => void;
  view?: SubscriptionView;
  showServiceSummary?: boolean;
  sourceDraft?: SourceProfileEntry;
  onSourceDraftConsumed?: (token: string) => void;
}) {
  const isAdmin = useOptionalSessionAccess()?.snapshot.session?.user.role === "admin";
  const usageDetailsId = useId();
  const availableRoutesId = useId();
  const workspaceHistory = useContext(WorkspaceHistoryContext);
  const scope = new URLSearchParams(location.hash.split("?")[1] || "");
  const sourceDraftToken = scope.get("sourceDraft");
  const replaceView = useWorkspaceViewEntry();
  const [profileScope, setProfileScope] = useState<string | undefined>(
    scope.get("profile") || undefined,
  );
  const [selectedID, setSelectedID] = useState<string | undefined>(
    scope.get("output") || undefined,
  );
  const [requestedAccessID, setRequestedAccessID] = useState<string | undefined>(
    () => scope.get("access") || undefined,
  );
  const [listContext, updateListContext] = useSubscriptionContext(profileScope);
  const { search, status, checkFilter, page, linkPages } = listContext;
  const statusFilterId = useId();
  const checkFilterId = useId();
  const setCheckFilter = (checkFilter: SubscriptionCheckFilter) =>
    updateListContext({ checkFilter, page: 1, linkPages: {} });
  const setStatus = (status: SubscriptionStatusFilter) =>
    updateListContext({ status, page: 1, linkPages: {} });
  const setSearch = (search: string) =>
    updateListContext({ search, page: 1, linkPages: {} });
  const setPage = (page: number) => updateListContext({ page });
  const setLinkPages = (
    update: (pages: Record<string, number>) => Record<string, number>,
  ) =>
    updateListContext((current) => ({ linkPages: update(current.linkPages) }));
  const inventoryRoot = useRef<HTMLDivElement>(null);
  const inventorySearch = useRef<HTMLInputElement>(null);
  const previousDetail = useRef(selectedID);
  const restoredScope = useRef<string | null>(null);
  const editorReturnPending = useRef(false);
  const focusLabel = (element: HTMLElement) =>
    element.getAttribute("aria-label") ||
    element.getAttribute("title") ||
    element.textContent ||
    "";
  useLayoutEffect(() => {
    let scrollY = listContext.scrollY;
    const rememberScroll = () => {
      if (
        !["", "#", "#subscriptions", "#profiles", "#outputs"].includes(
          location.hash.split("?")[0],
        )
      )
        return;
      scrollY = window.scrollY;
    };
    window.addEventListener("scroll", rememberScroll, { passive: true });
    return () => {
      window.removeEventListener("scroll", rememberScroll);
      // Persist once on leaving this scope, not by rendering on every scroll.
      updateListContext({ scrollY });
    };
  }, [updateListContext]);
  const [accessID, setAccessID] = useState<string | null>(null);
  const [completedAccess, setCompletedAccess] = useState<{
    output: Output;
    replacement?: "rotation" | "publication";
  } | null>(null);
  const [publication, setPublication] = useState<{
    id: string;
    profile: Profile;
  } | null>(null);
  const [updating, setUpdating] = useState<Output | null>(null);
  const updateOpeningTrigger = useRef<HTMLElement | null>(null);
  const [checkingID, setCheckingID] = useState<string | null>(null);
  const checkSequence = useRef(0);
  const [editError, setEditError] = useState<Error | null>(null);
  const [actionError, setActionError] = useState<Error | null>(null);
  const [opening, setOpening] = useState(false);
  const editSequence = useRef(0);
  const detailEditorReturn = useRef<{
    outputId: string;
    recovery: boolean;
  } | null>(null);
  const detailReady = useRef(false);
  const recoveryButton = useRef<HTMLButtonElement>(null);
  const updateButton = useRef<HTMLButtonElement>(null);
  const detailActionsButton = useRef<HTMLButtonElement>(null);
  useEffect(
    () => () => {
      editSequence.current++;
    },
    [],
  );
  const [editor, setEditor] = useState<{
    profile: Profile;
    isNew: boolean;
    dirty: boolean;
    output?: Output;
    recovery?: boolean;
    returnToDetail?: boolean;
    focusName?: boolean;
  } | null>(null);
  const [nativeImportOpen, setNativeImportOpen] = useState(false);
  const [nativeImportFormat, setNativeImportFormat] = useState<"mihomo" | "sing-box" | "xray">("mihomo");
  const [quickSubSeed, setQuickSubSeed] = useState<QuickSubscriptionSeed | null>(null);
  const client = useQueryClient();
  const rotation = useSubscriptionRotationState(client);
  const message = toast,
    confirm = useConfirm();
  useEffect(() => {
    if (!sourceDraftToken) return;
    const params = new URLSearchParams(location.hash.split("?")[1]);
    params.delete("sourceDraft");
    const destination = `${location.hash.split("?")[0]}${params.size ? `?${params}` : ""}`;
    // An unmatched/reloaded token is only an inventory visit. Completion requires
    // the current active view lease; a stale or concealed owner cannot open a draft.
    replaceView(destination, () => {
      editSequence.current++;
      detailReady.current = false;
      if (sourceDraft?.token === sourceDraftToken && sourceDraft.quick) {
        setQuickSubSeed({
          sourceId: sourceDraft.sourceId,
          collectionId: sourceDraft.collectionId,
        });
      } else {
        setEditor(
          sourceDraft?.token === sourceDraftToken
            ? {
                profile: {
                  ...emptyProfile(),
                  ...(sourceDraft.collectionId
                    ? { collectionId: sourceDraft.collectionId, sourceIds: [] }
                    : {
                        sourceIds: sourceDraft.sourceId
                          ? [sourceDraft.sourceId]
                          : [],
                      }),
                },
                isNew: true,
                dirty: true,
                focusName: true,
              }
            : null,
        );
      }
      onSourceDraftConsumed?.(sourceDraftToken);
    });
  }, [sourceDraftToken, sourceDraft, onSourceDraftConsumed, replaceView]);
  const query = useQuery({
    refetchInterval: 60000,
    queryKey: ["overview"],
    queryFn: () => request<Overview>("/me/overview"),
  });
  const outputs = useQuery({
    queryKey: ["outputs"],
    queryFn: () => list<Output>("/me/outputs"),
  });
  useEffect(() => {
    if (
      !requestedAccessID ||
      !outputs.isSuccess ||
      outputs.isFetching ||
      editor ||
      updating ||
      completedAccess
    )
      return;
    const target = requestedAccessID;
    const params = new URLSearchParams(location.hash.split("?")[1] || "");
    params.delete("access");
    const destination = `${location.hash.split("?")[0] || "#subscriptions"}${params.size ? `?${params}` : ""}`;
    replaceView(destination, () => {
      setRequestedAccessID(undefined);
      const found = (outputs.data || []).find(
        (output) => output.id === target && output.status === "published",
      );
      if (found) {
        setActionError(null);
        setAccessID(found.id);
      } else {
        setActionError(
          new Error("所选客户端订阅当前不可获取链接，请在下方检查订阅状态。"),
        );
      }
    });
  }, [
    requestedAccessID,
    outputs.isSuccess,
    outputs.isFetching,
    outputs.data,
    editor,
    updating,
    completedAccess,
    replaceView,
  ]);
  const profiles = useQuery({
    queryKey: ["profiles"],
    queryFn: () => list<Profile>("/me/profiles"),
  });
  const openvpnProfileEndpoints = (profiles.data ?? []).flatMap((profile) =>
    (profile.ir?.endpoints ?? [])
      .filter((endpoint) => endpoint.connection.protocol === "openvpn" && endpoint.origin === "imported")
      .map((endpoint) => ({
        profileId: profile.id,
        endpointId: endpoint.id,
        name: `${profile.name}，${endpoint.name}`,
      })),
  );
  const comparisons = useOutputComparisonChecks(
    JSON.stringify([
      profileScope,
      search,
      status,
      checkFilter,
      page,
      linkPages,
      selectedID,
      !!editor,
      !!updating,
      accessID,
      !!completedAccess,
    ]),
  );
  const checkVisibleOutputs = async (visible: Output[]) => {
    setActionError(null);
    try {
      await comparisons.run(visible, async () => {
        const refreshed = await outputs.refetch();
        if (refreshed.isError) throw refreshed.error;
        return refreshed.data || [];
      });
    } catch (error) {
      setActionError(error as Error);
    }
  };
  useLayoutEffect(() => {
    const closed = previousDetail.current;
    previousDetail.current = selectedID;
    if (
      !closed ||
      selectedID ||
      listContext.focus?.anchor !== `output:${closed}`
    )
      return;
    // Conditional modal unmount skips the dialog's open=false focus restoration.
    // Return only to the exact remembered trigger; direct links invent no target.
    Array.from(
      inventoryRoot.current?.querySelectorAll<HTMLElement>(
        "[data-return-focus]",
      ) || [],
    )
      .find(
        (element) =>
          element.dataset.returnFocus === `output:${closed}` &&
          !element.hasAttribute("disabled"),
      )
      ?.focus({ preventScroll: true });
  }, [selectedID, listContext.focus]);
  useLayoutEffect(() => {
    const scopeKey =
      profileScope === undefined ? "all" : `profile:${profileScope}`;
    const restoringScope = restoredScope.current !== scopeKey;
    if (
      (!restoringScope && !editorReturnPending.current) ||
      editor ||
      sourceDraftToken ||
      !profiles.isSuccess ||
      !outputs.isSuccess
    )
      return;
    restoredScope.current = scopeKey;
    editorReturnPending.current = false;
    // Detail dialogs own focus; restoring the underlying list must not steal it.
    if (!selectedID && listContext.focus) {
      const { anchor, label, tag } = listContext.focus;
      const marker = Array.from(
        inventoryRoot.current?.querySelectorAll<HTMLElement>(
          "[data-return-focus]",
        ) || [],
      ).find((element) => element.dataset.returnFocus === anchor);
      const targets = marker
        ? [
            marker,
            ...marker.querySelectorAll<HTMLElement>(
              "input,button,a,[tabindex]",
            ),
          ]
        : [];
      targets
        .find(
          (element) =>
            element.tagName === tag &&
            focusLabel(element) === label &&
            !element.hasAttribute("disabled"),
        )
        ?.focus({ preventScroll: true });
    }
    if (restoringScope)
      window.scrollTo({ top: listContext.scrollY, behavior: "instant" });
  });
  const updateScope = (key: "profile" | "output", value?: string) => {
    editSequence.current++;
    setOpening(false);
    setEditError(null);
    detailEditorReturn.current = null;
    checkSequence.current++;
    setCheckingID(null);
    const params = new URLSearchParams(location.hash.split("?")[1] || "");
    if (value) params.set(key, value);
    else params.delete(key);
    if (key === "profile") {
      params.delete("output");
    }
    const destination = `${location.hash.split("?")[0] || "#subscriptions"}${params.size ? `?${params}` : ""}`;
    if (workspaceHistory?.current) {
      if (key === "output" && !value) workspaceHistory.current.closeDetail();
      else workspaceHistory.current.navigate(destination);
      return;
    }
    // Standalone embedding has no workspace lifetime or proven predecessor.
    if (key === "profile") {
      setProfileScope(value);
      setSelectedID(undefined);
    } else setSelectedID(value);
    history.replaceState(null, "", destination);
  };
  useEffect(() => {
    const syncScope = () => {
      // App's early guard allows only accepted navigation to reach this listener.
      editSequence.current++;
      detailEditorReturn.current = null;
      setEditor(null);
      setOpening(false);
      setAccessID(null);
      setCompletedAccess(null);
      setPublication(null);
      checkSequence.current++;
      setCheckingID(null);
      setUpdating(null);
      setEditError(null);
      const params = new URLSearchParams(location.hash.split("?")[1] || "");
      setProfileScope(
        params.get("profile") || undefined,
      );
      setSelectedID(
        params.get("output") || undefined,
      );
      setRequestedAccessID(params.get("access") || undefined);
    };
    if (!workspaceHistory) window.addEventListener("hashchange", syncScope);
    window.addEventListener(WORKSPACE_NAVIGATION_EVENT, syncScope);
    return () => {
      window.removeEventListener("hashchange", syncScope);
      window.removeEventListener(WORKSPACE_NAVIGATION_EVENT, syncScope);
    };
  }, []);
  const edit = async (
    output?: Output,
    savedProfile?: Profile,
    copy = false,
    recovery = false,
  ) => {
    const trigger = document.activeElement;
    const returnToInventory =
      trigger instanceof HTMLElement &&
      !!inventoryRoot.current?.contains(trigger) &&
      !!trigger.closest("[data-return-focus]");
    checkSequence.current++;
    setCheckingID(null);
    const sequence = ++editSequence.current;
    setOpening(true);
    setEditError(null);
    try {
      const profileId = output?.profileId || savedProfile?.id;
      const profile = profileId
        ? await request<Profile>(`/me/profiles/${profileId}/reveal`)
        : emptyProfile();
      if (sequence === editSequence.current) {
        if (copy) {
          profile.id = newID("profile");
          profile.ir.id = profile.id;
          profile.name += " 副本";
        }
        detailReady.current = false;
        // Only an explicit inventory opener owns this same-scope return.
        editorReturnPending.current = returnToInventory;
        setEditor({
          profile,
          isNew: !profileId || copy,
          dirty: copy,
          output: copy ? undefined : output,
          recovery,
          returnToDetail: !!output && output.id === selectedID,
        });
      }
    } catch (error) {
      if (sequence === editSequence.current) setEditError(error as Error);
    } finally {
      if (sequence === editSequence.current) setOpening(false);
    }
  };
  const action = useMutation({
    retry: false,
    networkMode: "always",
    onMutate: ({ id }) => invalidateOutputPublication(client, id),
    onSettled: (_result, _error, { id, operation }) => {
      invalidateOutputPublication(client, id);
      client.invalidateQueries({ queryKey: ["outputs"], exact: true });
      if (operation === "delete") {
        client.removeQueries({ queryKey: ["outputs", id] });
        client.invalidateQueries({ queryKey: ["profiles"] });
      } else {
        client.invalidateQueries({ queryKey: ["outputs", id, "status"], exact: true });
      }
    },
    mutationFn: async ({
      id,
      operation,
      output,
      own,
    }: {
      id: string;
      operation: "rotate" | "revoke" | "delete";
      output: Output;
      sequence: number;
      own: (complete?: () => void) => boolean;
    }) => {
      // Recheck the captured view/account lease AFTER onMutate's async boundary.
      if (!own())
        throw new Error("已离开当前订阅，请重新打开后再试。");
      if (operation === "delete") {
        const soleProfile =
          !!output.profileId &&
          !allOutputs.some(
            (other) => other.id !== id && other.profileId === output.profileId,
          );
        await request(`/me/outputs/${encodeURIComponent(id)}`, {
          method: "DELETE",
        });
        if (soleProfile) {
          await request(
            `/me/profiles/${encodeURIComponent(output.profileId)}`,
            { method: "DELETE" },
          ).catch(() => undefined);
        }
        return accessMetadata(output);
      }
      const init = { method: "POST" };
      if (operation !== "rotate") {
        const result = await request<Output>(`/me/outputs/${id}/${operation}`, init);
        return accessMetadata(result);
      }
      if (rotation.scope.snapshot().has(id))
        throw new Error("链接更换结果尚未确认。");
      rotation.scope.set(id, "pending");
      try {
        const result = await request<Output>(`/me/outputs/${id}/rotate`, init);
        if (
          !result ||
          result.id !== id ||
          result.profileId !== output.profileId ||
          result.target?.adapterId !== output.target.adapterId ||
          result.target?.version !== output.target.version ||
          result.mode !== output.mode ||
          result.status !== "published"
        )
          throw new Error("无法确认更换结果。");
        rotation.scope.set(id);
        // Rotation only changes credentials. Do not retain returned secret paths.
        return accessMetadata(result);
      } catch {
        rotation.scope.set(id, "unknown");
        throw new Error(
          "链接更换结果尚未确认，旧链接可能已失效。请查看当前访问方式，不要重复更换。",
        );
      }
    },
    onSuccess: (result, variables) => {
      client.removeQueries({ queryKey: ["output-access", variables.id] });
      variables.own(() => {
        setActionError(null);
        if (variables.operation === "delete") {
          if (selectedID === variables.id) updateScope("output", undefined);
          message.success("订阅已删除");
          return;
        }
        if (
          variables.operation === "rotate" &&
          variables.sequence === checkSequence.current
        )
          setCompletedAccess({ output: result, replacement: "rotation" });
        message.success(
          variables.operation === "revoke" ? "订阅已撤销" : "订阅链接已更新",
        );
      });
    },
    onError: (error, variables) => {
      if (variables.operation !== "rotate")
        variables.own(() => setActionError(error));
    },
  });
  const deleteProfileMutation = useMutation({
    retry: false,
    mutationFn: async (profile: Profile) => {
      await request(`/me/profiles/${encodeURIComponent(profile.id)}`, {
        method: "DELETE",
      });
      return profile;
    },
    onSuccess: (deleted) => {
      setActionError(null);
      if (profileScope === deleted.id) updateScope("profile", undefined);
      void client.invalidateQueries({ queryKey: ["profiles"] });
      void client.invalidateQueries({ queryKey: ["outputs"] });
      message.success("分流配置已删除");
    },
    onError: (error) => {
      setActionError(error as Error);
    },
  });
  const confirmDeleteProfile = (profile: Profile) => {
    const hasActiveOutputs = allOutputs.some(
      (o) => o.profileId === profile.id && o.status !== "revoked",
    );
    if (hasActiveOutputs) {
      toast.error("请先删除或撤销此配置下的已发布客户端订阅，再删除分流配置。");
      return;
    }
    confirm({
      title: `删除配置「${profile.name}」？`,
      description: "删除后不可恢复。已下载到客户端的配置不受影响。",
      confirmLabel: "删除配置",
      cancelLabel: "取消",
      destructive: true,
      onConfirm: async () => {
        await deleteProfileMutation.mutateAsync(profile);
      },
    });
  };
  const manage = (output: Output, operation: "rotate" | "revoke" | "delete") => {
    if (operation === "rotate" && rotation.scope.snapshot().has(output.id))
      return;
    const approvedOutput = accessMetadata(output);
    const origin = location.hash;
    const sequence = checkSequence.current;
    const own = (complete?: () => void) =>
      sequence === checkSequence.current && replaceView(origin, complete);
    confirm({
      title:
        operation === "delete"
          ? `删除「${output.name}」？`
          : operation === "revoke"
            ? `撤销「${output.name}」？`
            : `更换「${output.name}」的订阅链接？`,
      description:
        operation === "delete"
          ? "此订阅及其订阅链接将立即删除，客户端无法再获取更新。已下载到本地的配置不受影响。"
          : operation === "revoke"
            ? "此链接将立即失效，客户端无法再获取更新。已下载的配置无法收回，其他订阅不受影响。"
            : output.delivery === "bundle"
              ? "旧下载链接将失效。配置包内容不变，无需因此重新导入；已下载的配置无法收回。"
              : "旧链接将停止获取更新，需要在客户端替换链接。已经下载的配置无法收回。",
      confirmLabel:
        operation === "delete"
          ? "删除订阅"
          : operation === "revoke"
            ? "撤销订阅"
            : "更换链接",
      cancelLabel:
        operation === "delete" || operation === "revoke"
          ? "保留"
          : "保留旧链接",
      destructive: true,
      onConfirm: async () => {
        if (!own()) return;
        try {
          await action.mutateAsync({
            id: output.id,
            output: approvedOutput,
            operation,
            sequence,
            own,
          });
        } catch (error) {
          if (operation !== "rotate") throw error;
        }
      },
    });
  };
  const allOutputs = Array.isArray(outputs.data) ? outputs.data : [];
  // A failed refresh does not erase known identities or prove missing profiles.
  // Publication authority stays separate from this retained list presentation.
  const allProfiles = Array.isArray(profiles.data) ? profiles.data : [];
  const profilesReady = profiles.isSuccess && profiles.fetchStatus === "idle";
  const currentOutput = selectedID
    ? allOutputs.find(
        (output) =>
          output.id === selectedID &&
          (!profileScope || output.profileId === profileScope),
      )
    : undefined;
  const outputStatus = useQuery({
    queryKey: ["outputs", currentOutput?.id, "status"],
    queryFn: async ({ signal }) => {
      const output = currentOutput!;
      const checkedInputs = outputInputSequence(client, output.profileId);
      invalidateOutputComparison(client, output.id);
      try {
        const result = await request<OutputStatus>(
          `/me/outputs/${output.id}/status`,
          { signal },
        );
        if (checkedInputs !== outputInputSequence(client, output.profileId))
          throw new Error("关联配置或来源已变化，请重新检查。");
        return { ...result, checkedInputs };
      } catch (error) {
        if (!signal.aborted)
          rememberOutputComparison(
            client,
            output,
            {
              id: output.id,
              profileId: output.profileId,
              target: output.target,
              mode: output.mode,
              status: output.status,
              revision: output.revision,
              draftComparison: { state: "unavailable" },
            },
            Date.now(),
            checkedInputs,
          );
        throw error;
      }
    },
    enabled:
      !!currentOutput && !editor && !updating && !accessID && !completedAccess,
    staleTime: 0,
    retry: false,
  });
  useEffect(() => {
    if (
      !currentOutput ||
      !outputStatus.data ||
      outputStatus.isFetching ||
      outputStatus.isError ||
      client.getQueryState(["outputs", currentOutput.id, "status"])
        ?.isInvalidated
    )
      return;
    rememberOutputComparison(
      client,
      currentOutput,
      outputStatus.data,
      outputStatus.dataUpdatedAt,
      outputStatus.data.checkedInputs,
    );
  }, [
    client,
    currentOutput,
    outputStatus.data,
    outputStatus.dataUpdatedAt,
    outputStatus.isFetching,
    outputStatus.isError,
  ]);
  const repairCause =
    !outputStatus.isError &&
    outputStatus.data?.id === currentOutput?.id &&
    outputStatus.data?.draftComparison?.state === "unavailable" &&
    outputStatus.data.draftComparison.reason === "missing-action-reference"
      ? outputStatus.data.draftComparison.location === "default"
        ? "已保存配置的默认流量去向不可用"
        : outputStatus.data.draftComparison.location === "group"
          ? "已保存配置的策略组成员不可用"
          : outputStatus.data.draftComparison.location === "rule"
            ? "已保存配置的规则流量去向不可用"
            : undefined
      : undefined;
  const recoveryProfileName = allProfiles.find(
    (profile) => profile.id === currentOutput?.profileId,
  )?.name;
  const recoveryLabel = recoveryProfileName
    ? `修复「${recoveryProfileName}」配置`
    : "修复关联配置";
  const restoreDetailEditorFocus = () => {
    const ticket = detailEditorReturn.current;
    if (
      detailReady.current &&
      !editor &&
      ticket &&
      ticket.outputId === selectedID &&
      (!ticket.recovery || !outputStatus.isFetching)
    ) {
      const target = ticket.recovery
        ? recoveryButton.current || updateButton.current
        : detailActionsButton.current;
      if (target) {
        // The remounted detail starts at the top. Native focus must reveal its
        // return control inside the scrolling body, including short viewports.
        target.focus();
        detailEditorReturn.current = null;
      }
    }
  };
  useLayoutEffect(restoreDetailEditorFocus, [
    editor,
    selectedID,
    outputStatus.isFetching,
  ]);
  const detailOutput =
    !outputStatus.isError && outputStatus.data?.id === currentOutput?.id
      ? outputStatus.data
      : currentOutput;
  const requestedOutput = allOutputs.find((output) => output.id === selectedID);
  const scopeMismatch =
    !!profileScope &&
    !!requestedOutput &&
    requestedOutput.profileId !== profileScope;
  const scopedProfile = allProfiles.find(
    (profile) => profile.id === profileScope,
  );
  const needle = search.trim().toLocaleLowerCase();
  const hasFilter = status !== "all" || checkFilter !== "all";
  const comparisonKinds = useOutputComparisonKinds(
    checkFilter === "all" ? [] : allOutputs.filter((output) => output.status === "published"),
  );
  const groups = groupSubscriptionInventory(
    allProfiles,
    allOutputs,
    profileScope,
    search,
    status,
    { filter: checkFilter, kinds: comparisonKinds },
  );
  const flatItems = groups.flatMap((group) => {
    if (group.links.length > 0) {
      return group.links.map((output) => ({
        key: `output:${output.id}`,
        id: group.id,
        profile: group.profile,
        output: output as Output | undefined,
        sharedCount: group.totalLinks,
      }));
    }
    if (group.totalLinks > 0) return [];
    return [
      {
        key: `profile:${group.id}`,
        id: group.id,
        profile: group.profile,
        output: undefined as Output | undefined,
        sharedCount: 0,
      },
    ];
  });
  const pageCount = Math.max(1, Math.ceil(flatItems.length / 10));
  const currentPage = Math.min(page, pageCount);
  const visibleItems = flatItems.slice((currentPage - 1) * 10, currentPage * 10);
  const checkableVisibleOutputs = visibleItems.flatMap((item) =>
    item.output && item.output.status === "published" ? [item.output] : [],
  );
  useEffect(() => {
    // A partial/failed inventory is not evidence that a remembered page vanished.
    if (!profiles.isSuccess || !outputs.isSuccess) return;
    updateListContext((current) => {
      const nextPages: Record<string, number> = {};
      for (const group of groups) {
        const remembered = current.linkPages[group.id];
        if (remembered)
          nextPages[group.id] = Math.min(
            remembered,
            Math.max(1, Math.ceil(group.links.length / 5)),
          );
      }
      const unchanged =
        Object.keys(nextPages).length ===
          Object.keys(current.linkPages).length &&
        Object.entries(nextPages).every(
          ([id, value]) => current.linkPages[id] === value,
        );
      return {
        page: Math.min(current.page, pageCount),
        ...(unchanged ? {} : { linkPages: nextPages }),
      };
    });
  });
  // Resolve the chosen link again at the action boundary. A cached inventory
  // must not promise an old token or resurrect an externally removed Output.
  const inspectOutput = async (requested: Output) => {
    // Capture before the async boundary disables the inventory action.
    const trigger =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    const sequence = ++checkSequence.current;
    setCheckingID(requested.id);
    setActionError(null);
    try {
      const refreshed = await outputs.refetch();
      if (sequence !== checkSequence.current) return;
      if (refreshed.isError) throw refreshed.error;
      const fresh = refreshed.data?.find(
        (output) => output.id === requested.id,
      );
      if (!fresh || fresh.profileId !== requested.profileId)
        throw new Error(
          `「${requested.name}」已不在当前可访问范围。未检查、发布或切换到其他订阅。`,
        );
      updateOpeningTrigger.current = trigger;
      setUpdating(fresh);
    } catch (error) {
      if (sequence === checkSequence.current) setActionError(error as Error);
    } finally {
      if (sequence === checkSequence.current) setCheckingID(null);
    }
  };
  const access =
    detailOutput?.id === accessID
      ? detailOutput
      : allOutputs.find((output) => output.id === accessID);
  const publish = allProfiles.find(
    (profile) => profile.id === publication?.profile.id,
  );
  const updatingProfile = allProfiles.find(
    (profile) => profile.id === updating?.profileId,
  );
  const publicationReadState: PublicationProfileRead["state"] =
    profiles.fetchStatus === "paused"
      ? "paused"
      : profiles.isFetching || profiles.isPending
        ? "pending"
        : profiles.isError
          ? "error"
          : profiles.isSuccess && publish
            ? "ready"
            : "missing";
  const data = query.data;
  const quota = data?.quotaBytes ?? data?.user?.quotaBytes;
  const used = data?.accountingPending ? undefined : data?.usage?.weightedBytes;
  const remaining =
    quota && used !== undefined ? Math.max(0, quota - used) : undefined;
  const percent =
    quota && used !== undefined
      ? Math.min(100, Math.round((used / quota) * 100))
      : undefined;
  const reset = resetCountdown(data?.cycle?.nextReset);
  const hasInventory = allProfiles.length > 0 || allOutputs.length > 0;
  const detailUpdateLabel =
    detailOutput?.status === "revoked" ? "检查重新发布" : "检查更新";
  const outputMenu = (output: Output, profile?: Profile) => [
    {
      key: "view",
      label: "查看订阅详情",
      onClick: () => updateScope("output", output.id),
    },
    {
      key: "edit",
      label: "编辑分流与覆盖",
      disabled: !profile,
      onClick: () => edit(output, profile),
    },
    {
      key: "copy",
      label: "复制为新订阅",
      icon: <Copy aria-hidden="true" />,
      disabled: !profile,
      onClick: () => edit(undefined, profile, true),
    },
    {
      key: "rotate",
      label: "更换订阅链接",
      disabled:
        output.status === "revoked" ||
        !!checkingID ||
        rotation.states.has(output.id),
      onClick: () => manage(output, "rotate"),
    },
    {
      key: "revoke",
      label: "撤销订阅",
      danger: true,
      disabled: output.status === "revoked" || !!checkingID,
      onClick: () => manage(output, "revoke"),
    },
    {
      key: "delete",
      label: "删除订阅",
      icon: <Trash2 aria-hidden="true" />,
      danger: true,
      disabled: !!checkingID || rotation.states.has(output.id),
      onClick: () => manage(output, "delete"),
    },
  ];
  if (editor)
    return (
      <Suspense fallback={<LoadingState layout="form" label="正在打开配置" />}>
        <SubscriptionEditor
          initial={editor.profile}
          isNew={editor.isNew}
          initialDirty={editor.dirty}
          focusNameOnOpen={editor.focusName}
          output={editor.output}
          onClose={() => {
            if (editor.returnToDetail && editor.output)
              detailEditorReturn.current = {
                outputId: editor.output.id,
                recovery: !!editor.recovery,
              };
            setEditor(null);
          }}
        />
      </Suspense>
    );
  const availableRoutes = !!data?.routes?.length && (
          <section aria-labelledby={availableRoutesId} className="available-routes min-w-0 rounded-lg border bg-card p-4">
            <h2 id={availableRoutesId} className="flex flex-wrap items-baseline gap-x-3 gap-y-1 text-base font-semibold tracking-tight">平台提供的线路 <span className="text-xs font-normal tabular-nums text-muted-foreground">{data.routes.length} 条</span></h2>
            <ul className="route-options mt-2 divide-y divide-border">
              {data.routes.map((route) => (
                <li className="route-option grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-start gap-3 py-3" key={route.id}>
                  <h3 className="min-w-0 text-sm leading-relaxed wrap-anywhere">
                    {/* Keep the original name intact while allowing long compound names to wrap at word boundaries. */}
                    {route.name.split(/(?<=[a-z0-9])(?=[A-Z])/).flatMap((part, index) =>
                      index === 0 ? [part] : [<wbr key={index} />, part],
                    )}
                  </h3>
                  <Badge variant="secondary" className="mt-0.5 justify-self-end tabular-nums" aria-label={`额度倍率 ${((route.rateMicros ?? 1000000) / 1000000).toLocaleString()} 倍`}>
                    {((route.rateMicros ?? 1000000) / 1000000).toLocaleString()}×
                  </Badge>
                </li>
              ))}
            </ul>
            {!hasInventory && (
              <div className="mt-3 border-t pt-3">
                <ActionButton
                  size="sm"
                  variant="outline"
                  className="w-full"
                  disabled={!!opening}
                  onClick={() => void edit()}
                >
                  使用平台线路新建配置
                </ActionButton>
              </div>
            )}
          </section>
        );
  const serviceContext = (
      <div className="subscription-service-context grid items-start gap-4">
        <QueryState
          loading={query.isPending}
          paused={query.isPaused}
          loadingLayout="summary"
          error={query.error}
          retry={() => query.refetch()}
        >
          {data && (
            <Card className="subscription-usage @container/usage gap-0 rounded-lg border bg-card p-4 shadow-none ring-0">
              <h2 className="sr-only">平台服务用量</h2>
              <div className="grid min-w-0 gap-3">
                <div className="min-w-0">
                  <div className="grid items-end gap-4 @min-[40rem]/usage:grid-cols-[minmax(10rem,1fr)_minmax(0,2fr)]">
                  <div>
                  <div className="mb-2 flex flex-wrap items-center gap-2">
                    <h3 className="text-sm font-medium text-muted-foreground">本周期剩余额度</h3>
                    <OverviewPolicyStatus value={data.status} />
                  </div>
                  <p className="text-[2rem] leading-none font-semibold tracking-tight tabular-nums wrap-anywhere">
                    {quota === 0 ? "不限额" : bytesLabel(remaining)}
                  </p>
                  </div>
                  <dl className="grid grid-cols-3 gap-x-4 gap-y-2 text-xs">
                    {[
                      ["已用额度", bytesLabel(used)],
                      ["总额度", quota === 0 ? "不限额" : bytesLabel(quota)],
                      ["本周期实际流量", bytesLabel(data.usage?.rawBytes)],
                    ].map(([label, value]) => (
                      <div key={label} className="row-span-2 grid min-w-0 grid-rows-subgrid gap-1">
                        <dt className="text-muted-foreground">{label}</dt>
                        <dd className="font-medium tabular-nums wrap-anywhere">{value}</dd>
                      </div>
                    ))}
                  </dl>
                  </div>
                  {percent !== undefined && (
                    <Progress className="mt-3 h-1" value={percent} aria-label="本周期额度使用比例" />
                  )}
                  <p className="mt-2 text-xs leading-relaxed text-muted-foreground">
                    实际流量按所用线路的倍率扣除额度。
                  </p>
                  {data.accountingPending && (
                    <p className="mt-3 text-sm text-muted-foreground" role="status">
                      额度正在同步，稍后更新。
                    </p>
                  )}
                  {data.status === "paused" && (
                    <p className="mt-3 text-sm text-muted-foreground">
                      {isAdmin
                        ? "平台服务已暂停，可前往「用户」检查服务授权。"
                        : "如需恢复平台服务，请联系管理员检查服务授权。"}
                    </p>
                  )}
                </div>
                <section aria-labelledby={usageDetailsId} className="usage-details min-w-0 border-t border-border pt-3">
                  <h3 id={usageDetailsId} className="sr-only">用量与周期明细</h3>
                  <dl className="grid gap-x-6 gap-y-2 text-xs @min-[40rem]/usage:grid-cols-2">
                    <div className="usage-detail-row grid min-w-0 grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3 gap-y-1">
                      <dt className="flex items-center gap-2 text-xs text-muted-foreground"><CalendarClock className="size-3.5 shrink-0" aria-hidden="true" />下次重置</dt>
                      <dd className="usage-reset-date tabular-nums wrap-anywhere">{data.cycle?.nextReset
                        ? dateLabel(data.cycle.nextReset, data.cycle.timezone)
                        : data.cycle ? "不自动重置" : "尚未设置"}</dd>
                      {reset && <dd className="usage-reset-countdown col-start-2 text-xs text-muted-foreground tabular-nums wrap-anywhere">还有 {reset}</dd>}
                      {data.cycle?.timezone && <><dt className="sr-only">周期时区</dt><dd className="col-start-2 text-xs text-muted-foreground wrap-anywhere">{data.cycle.timezone}</dd></>}
                    </div>
                    <div className="usage-detail-row grid min-w-0 grid-cols-[auto_minmax(0,1fr)] items-baseline gap-x-3 gap-y-1">
                      <dt className="flex items-center gap-2 text-xs text-muted-foreground"><ShieldCheck className="size-3.5 shrink-0" aria-hidden="true" />服务到期</dt>
                      <dd className="tabular-nums wrap-anywhere">{dateLabel(data.entitlement?.expiresAt || data.user?.expiresAt)}</dd>
                      {data.service?.name && <dd className="col-start-2 text-xs text-muted-foreground wrap-anywhere">{data.service.name}</dd>}
                    </div>
                  </dl>
                </section>
              </div>
            </Card>
          )}
        </QueryState>
        {view !== "overview" && availableRoutes}
      </div>
  );
  return (
    <div
      className="subscription-workspace space-y-6"
      ref={inventoryRoot}
      onFocusCapture={(event) => {
        const target = event.target as HTMLElement;
        const marker = target.closest<HTMLElement>("[data-return-focus]");
        if (marker && inventoryRoot.current?.contains(marker))
          updateListContext({
            focus: {
              anchor: marker.dataset.returnFocus!,
              label: focusLabel(target),
              tag: target.tagName,
            },
          });
      }}
    >
      <WorkspaceFrame
        contentKind="list"
        contextKind="data"
        contextPosition={view === "overview" ? "top" : "side"}
        contained={view !== "overview"}
        context={showServiceSummary ? serviceContext : undefined}
        header={<PageHeader
          title="我的订阅"
          action={
            <div className="flex flex-wrap gap-2">
            <WireGuardClients />
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <ActionButton
                  data-return-focus="import-native-profile"
                  leadingIcon={<Upload aria-hidden="true" />}
                  variant="outline"
                  disabled={!!opening}
                >
                  导入配置
                </ActionButton>
              </DropdownMenuTrigger>
              <DropdownMenuContent align="end">
                <DropdownMenuItem onSelect={() => { setNativeImportFormat("mihomo"); setNativeImportOpen(true); }}>
                  Mihomo 配置
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => { setNativeImportFormat("sing-box"); setNativeImportOpen(true); }}>
                  sing-box 配置
                </DropdownMenuItem>
                <DropdownMenuItem onSelect={() => { setNativeImportFormat("xray"); setNativeImportOpen(true); }}>
                  Xray 配置
                </DropdownMenuItem>
              </DropdownMenuContent>
            </DropdownMenu>
            <ActionButton
              className="subscription-create-action"
              data-return-focus="new-profile"
              leadingIcon={<Plus aria-hidden="true" />}
              onClick={() => edit()}
              variant="outline"
              pending={!!opening}
            >
              高级新建
            </ActionButton>
            <ActionButton
              variant={onStartProxySubscription && !groups.length ? "outline" : "default"}
              leadingIcon={<Zap aria-hidden="true" />}
              disabled={!!opening}
              onClick={() => setQuickSubSeed({})}
            >
              新建订阅
            </ActionButton>
            </div>
          }
        />}
      >
      {nativeImportOpen && (
        <Suspense fallback={<LoadingState layout="form" label="正在打开导入配置" />}>
          <NativeProfileImportDialog
            open
            format={nativeImportFormat}
            onOpenChange={setNativeImportOpen}
            onImported={(profile) => {
              const trigger = document.activeElement;
              editorReturnPending.current = trigger instanceof HTMLElement && !!inventoryRoot.current?.contains(trigger);
              detailReady.current = false;
              setNativeImportOpen(false);
              setEditor({ profile, isNew: true, dirty: true });
            }}
          />
        </Suspense>
      )}
      <ErrorNotice error={detailOutput ? null : editError || actionError} />
      {openvpnProfileEndpoints.length > 0 && (
        <Card aria-labelledby="openvpn-downloads-title">
          <CardHeader>
            <CardTitle id="openvpn-downloads-title">OpenVPN 连接</CardTitle>
            <CardDescription>配置文件可能包含登录凭据或客户端密钥，请妥善保管</CardDescription>
          </CardHeader>
          <CardContent className="divide-y border-t px-0 [&>*]:px-(--card-spacing)">
            {openvpnProfileEndpoints.map((endpoint) => (
              <div key={`profile:${endpoint.profileId}:${endpoint.endpointId}`} className="flex min-w-0 items-center justify-between gap-3 py-2.5">
                <span className="min-w-0 truncate font-medium">{endpoint.name}</span>
                <ActionButton
                  variant="outline"
                  className="shrink-0"
                  onClick={() => {
                    setActionError(null);
                    void downloadAuthenticatedFile(
                      `/me/profiles/${encodeURIComponent(endpoint.profileId)}/openvpn-endpoints/${encodeURIComponent(endpoint.endpointId)}/download`,
                      `${endpoint.name || endpoint.endpointId}.ovpn`,
                    ).catch((err) => {
                      setActionError(err instanceof Error ? err : new Error("下载 .ovpn 配置失败"));
                    });
                  }}
                >
                  <Download aria-hidden="true" />下载 .ovpn
                </ActionButton>
              </div>
            ))}
          </CardContent>
        </Card>
      )}
      {profileScope && (
        <div className="subscription-scope flex flex-wrap items-center justify-between gap-3 rounded-lg border bg-muted/30 px-4 py-2.5 text-sm" role="status">
          <span>
            当前配置：
            <strong>
              {scopedProfile?.name ||
                (profiles.isPending ? "正在刷新…" : "不可用的分流配置")}
            </strong>
          </span>
          <ActionButton
            size="sm"
            onClick={() => updateScope("profile", undefined)}
            variant="outline"
          >
            查看全部配置
          </ActionButton>
        </div>
      )}
      {profileScope &&
        !profiles.isPending &&
        !profiles.isError &&
        !scopedProfile && (
          <Notice tone="warning" title="此分流配置不可用">
            {"未自动切换到其他配置；下方仅列出仍可访问的客户端订阅。"}
          </Notice>
        )}
      {selectedID &&
        !outputs.isPending &&
        !outputs.isError &&
        !currentOutput && (
          <Notice
            tone="warning"
            title={
              scopeMismatch
                ? "客户端订阅不属于当前分流配置"
                : "所选客户端订阅不在当前可访问范围"
            }
            action={
              <ActionButton
                onClick={() => updateScope("output", undefined)}
                variant="outline"
              >
                清除订阅选择
              </ActionButton>
            }
          >
            {"未自动切换到其他订阅；清除选择后仍留在当前配置下。"}
          </Notice>
        )}
      {(profiles.isError || outputs.isError) && (
        <div className="subscription-load-errors space-y-3">
          {profiles.isError && !publication && (
            <Notice
              tone="error"
              title="暂时无法加载分流配置"
              action={
                <ActionButton
                  onClick={() => profiles.refetch()}
                  variant="outline"
                >
                  重试配置
                </ActionButton>
              }
            >
              {!!allProfiles.length && "显示上次读取的配置，请重试以检查最新状态。"}
            </Notice>
          )}
          {outputs.isError && (
            <Notice
              tone="error"
              title="暂时无法加载客户端订阅"
              action={
                <ActionButton
                  onClick={() => outputs.refetch()}
                  variant="outline"
                >
                  重新刷新订阅
                </ActionButton>
              }
            />
          )}
        </div>
      )}
      {hasInventory && (
        <ResourceToolbar
          className="subscription-inventory-tools"
          label="查找订阅"
          search={
            <SearchField
              ref={inventorySearch}
              data-return-focus="search"
              aria-label="搜索订阅"
              placeholder="搜索订阅名称或模式"
              value={search}
              onValueChange={setSearch}
            />
          }
          filters={
            <>
              <ToolbarFilter label="发布状态" controlId={statusFilterId}>
                <ChoiceSelect<SubscriptionStatusFilter>
                  id={statusFilterId}
                  aria-label="订阅状态"
                  searchable={false}
                  value={status}
                  onValueChange={(value) => setStatus(value ?? "all")}
                  options={[
                    { value: "all", label: "全部状态" },
                    { value: "published", label: "已发布" },
                    { value: "revoked", label: "已撤销" },
                  ]}
                />
              </ToolbarFilter>
              <ToolbarFilter label="检查结果" controlId={checkFilterId}>
                <ChoiceSelect<SubscriptionCheckFilter>
                  id={checkFilterId}
                  aria-label="订阅检查结果"
                  searchable={false}
                  value={checkFilter}
                  onValueChange={(value) => setCheckFilter(value ?? "all")}
                  options={[
                    { value: "all", label: "全部" },
                    { value: "changed", label: "有改动" },
                    { value: "repair", label: "引用失效" },
                    { value: "unchecked", label: "待检查" },
                    { value: "unavailable", label: "无法比较" },
                  ]}
                />
              </ToolbarFilter>
              {checkableVisibleOutputs.length > 1 && (
                <ActionButton
                  size="sm"
                  variant="outline"
                  disabled={
                    comparisons.running ||
                    outputs.isError ||
                    !!checkingID ||
                    opening
                  }
                  aria-busy={checkableVisibleOutputs.some((output) =>
                    comparisons.pendingIds.has(output.id),
                  )}
                  onClick={() =>
                    void checkVisibleOutputs(checkableVisibleOutputs)
                  }
                >
                  批量检查更新
                </ActionButton>
              )}
            </>
          }
          summary={
            <span role="status">
              <Metadata>
                <MetadataItem>{flatItems.length} 个订阅</MetadataItem>
              </Metadata>
            </span>
          }
        />
      )}
      {hasInventory && (
        <div
          className="min-h-5 text-sm text-muted-foreground"
          role="status"
          aria-live="polite"
        >
          {profiles.isPaused || outputs.isPaused
            ? "等待网络连接，恢复后将继续检查订阅状态。"
            : profiles.isFetching || outputs.isFetching
              ? "正在刷新订阅列表…"
              : null}
        </div>
      )}
      {!hasInventory &&
        (profiles.isPending ||
          outputs.isPending ||
          profiles.isPaused ||
          outputs.isPaused) &&
        (profiles.isPaused || outputs.isPaused ? (
          <Notice tone="info" title="等待网络连接">
            连接恢复后将继续加载订阅列表。
          </Notice>
        ) : (
          <LoadingState layout="subscriptions" label="正在加载订阅列表" />
        ))}
      <div className="@container/subscription-tasks min-w-0">
        <div
          className={cn(
            "grid min-w-0 items-start gap-6",
            view === "overview" &&
              availableRoutes &&
              "@min-[62rem]/subscription-tasks:grid-cols-[minmax(0,1fr)_16rem]",
          )}
        >
          <div className="subscription-task-main min-w-0 space-y-6">
            <section
              aria-label="订阅列表"
              className="subscription-inventory space-y-4"
            >
              {visibleItems.length > 0 && (
                <div className="surface overflow-hidden rounded-lg border bg-card">
                  <Table aria-label="我的订阅列表" className="min-w-0">
                    <TableHeader className="bg-muted/30">
                      <TableRow>
                        <TableHead className="px-4">订阅</TableHead>
                        <TableHead className="hidden px-4 md:table-cell">
                          模式与多端适配
                        </TableHead>
                        <TableHead className="hidden px-4 lg:table-cell">
                          最近发布
                        </TableHead>
                        <TableHead className="px-4 text-right">操作</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {visibleItems.map((item) => {
                        const { profile, output, sharedCount } = item;
                        const displayName =
                          output?.name ||
                          profile?.name ||
                          (profiles.isPending ? "正在刷新…" : "未命名订阅");
                        const effectiveMode =
                          (output?.mode || profile?.mode) === "nodes-only"
                            ? "纯节点"
                            : "完整配置";
                        const deliveryLabel =
                          output?.delivery === "bundle"
                            ? "离线配置包"
                            : "多客户端自动识别";
                        const overrideIds = configuredOverrideAdapters(
                          profile?.ir,
                        );
                        return (
                          <TableRow
                            key={item.key}
                            className="subscription-flat-row align-top"
                          >
                            <TableCell className="min-w-0 px-4 py-3.5 whitespace-normal">
                              <div className="flex flex-wrap items-center gap-2">
                                {output ? (
                                  <ActionButton
                                    className="subscription-name-button h-auto justify-start whitespace-normal wrap-anywhere p-0 text-left text-sm font-semibold text-foreground underline-offset-4 hover:underline focus-visible:outline-ring"
                                    data-return-focus={`output:${output.id}`}
                                    aria-label={`查看订阅 ${displayName}`}
                                    onClick={() =>
                                      updateScope("output", output.id)
                                    }
                                    variant="link"
                                  >
                                    {displayName}
                                  </ActionButton>
                                ) : profile ? (
                                  <ActionButton
                                    className="subscription-name-button h-auto justify-start whitespace-normal wrap-anywhere p-0 text-left text-sm font-semibold text-foreground underline-offset-4 hover:underline focus-visible:outline-ring"
                                    aria-label={`编辑草稿 ${displayName}`}
                                    onClick={() => edit(undefined, profile)}
                                    variant="link"
                                  >
                                    {displayName}
                                  </ActionButton>
                                ) : (
                                  <span className="text-sm font-semibold text-foreground">
                                    {displayName}
                                  </span>
                                )}
                                {output ? (
                                  output.status === "published" ? (
                                    <span className="subscription-publication-state inline-flex items-center gap-1.5 rounded-full bg-emerald-500/10 px-2 py-0.5 text-xs font-medium text-emerald-700 dark:text-emerald-400">
                                      <span
                                        aria-hidden="true"
                                        className="size-1.5 rounded-full bg-emerald-500"
                                      />
                                      已发布
                                    </span>
                                  ) : (
                                    <Status value={output.status} />
                                  )
                                ) : (
                                  <span className="inline-flex items-center gap-1.5 rounded-full bg-amber-500/10 px-2 py-0.5 text-xs font-medium text-amber-700 dark:text-amber-400">
                                    <span
                                      aria-hidden="true"
                                      className="size-1.5 rounded-full bg-amber-500"
                                    />
                                    未发布草稿
                                  </span>
                                )}
                                {profile &&
                                  output &&
                                  sharedCount > 1 &&
                                  profile.name !== output.name && (
                                    <Badge
                                      variant="outline"
                                      className="font-normal text-muted-foreground"
                                    >
                                      {profile.name}
                                    </Badge>
                                  )}
                              </div>
                              <div className="mt-1.5 md:hidden">
                                <Metadata className="text-xs text-muted-foreground">
                                  <MetadataItem>{effectiveMode}</MetadataItem>
                                  <MetadataItem>{deliveryLabel}</MetadataItem>
                                  {output?.publishedAt && (
                                    <MetadataItem>
                                      {dateLabel(output.publishedAt)}
                                    </MetadataItem>
                                  )}
                                </Metadata>
                              </div>
                              {output ? (
                                <OutputComparisonLine
                                  output={output}
                                  pending={comparisons.pendingIds.has(
                                    output.id,
                                  )}
                                />
                              ) : (
                                <p className="mt-1 text-xs text-muted-foreground">
                                  发布后生成统一订阅链接，支持各主流客户端自动识别格式
                                </p>
                              )}
                            </TableCell>
                            <TableCell className="hidden px-4 py-3.5 whitespace-normal md:table-cell">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <Badge
                                  variant="secondary"
                                  className="font-normal"
                                >
                                  {effectiveMode}
                                </Badge>
                                <Badge
                                  variant="outline"
                                  className="font-normal text-muted-foreground"
                                >
                                  {deliveryLabel}
                                </Badge>
                                {overrideIds.map((adapterId) => {
                                  const shortLabel =
                                    overrideClientTargets.find(
                                      (t) => t.adapterId === adapterId,
                                    )?.shortLabel || adapterId;
                                  return (
                                    <Badge
                                      key={adapterId}
                                      variant="outline"
                                      className="border-primary/30 bg-primary/5 text-[11px] font-normal text-foreground"
                                    >
                                      {shortLabel} 覆盖
                                    </Badge>
                                  );
                                })}
                              </div>
                            </TableCell>
                            <TableCell className="hidden px-4 py-3.5 text-xs tabular-nums text-muted-foreground lg:table-cell">
                              {output?.publishedAt
                                ? dateLabel(output.publishedAt)
                                : "尚未发布"}
                            </TableCell>
                            <TableCell className="px-4 py-3.5 text-right whitespace-nowrap">
                              <div className="flex flex-wrap items-center justify-end gap-1.5">
                                {output ? (
                                  <>
                                    <ActionButton
                                      size="sm"
                                      variant="default"
                                      disabled={
                                        output.status === "revoked" ||
                                        outputs.isError ||
                                        !!checkingID
                                      }
                                      onClick={() => setAccessID(output.id)}
                                    >
                                      获取订阅
                                    </ActionButton>
                                    {profile && (
                                      <ActionButton
                                        size="sm"
                                        variant="outline"
                                        disabled={!!opening}
                                        onClick={() => edit(output, profile)}
                                      >
                                        编辑
                                      </ActionButton>
                                    )}
                                    <OutputUpdateButton
                                      output={output}
                                      pending={comparisons.pendingIds.has(
                                        output.id,
                                      )}
                                      disabled={
                                        !profilesReady ||
                                        !profile ||
                                        outputs.isError ||
                                        !!checkingID
                                      }
                                      busy={checkingID === output.id}
                                      onClick={() => inspectOutput(output)}
                                    />
                                    <DropdownMenu>
                                      <DropdownMenuTrigger asChild>
                                        <ActionButton
                                          size="sm"
                                          aria-label={`管理 ${displayName}`}
                                          leadingIcon={
                                            <Ellipsis aria-hidden="true" />
                                          }
                                          variant="ghost"
                                        />
                                      </DropdownMenuTrigger>
                                      <DropdownMenuContent
                                        align="end"
                                        onCloseAutoFocus={(event) => {
                                          if (
                                            document.activeElement?.closest(
                                              '[role="dialog"],[role="alertdialog"]',
                                            )
                                          )
                                            event.preventDefault();
                                        }}
                                      >
                                        {outputMenu(output, profile).map(
                                          (menuItem) => (
                                            <DropdownMenuItem
                                              key={menuItem.key}
                                              disabled={
                                                "disabled" in menuItem &&
                                                !!menuItem.disabled
                                              }
                                              variant={
                                                "danger" in menuItem &&
                                                menuItem.danger
                                                  ? "destructive"
                                                  : "default"
                                              }
                                              onSelect={() => {
                                                menuItem.onClick?.();
                                              }}
                                            >
                                              {"icon" in menuItem
                                                ? (menuItem.icon as ReactNode)
                                                : null}
                                              {menuItem.label}
                                            </DropdownMenuItem>
                                          ),
                                        )}
                                      </DropdownMenuContent>
                                    </DropdownMenu>
                                  </>
                                ) : (
                                  profile && (
                                    <>
                                      <ActionButton
                                        size="sm"
                                        variant="default"
                                        disabled={
                                          !profilesReady || !!checkingID
                                        }
                                        onClick={() =>
                                          setPublication({
                                            id: newID("publication"),
                                            profile,
                                          })
                                        }
                                      >
                                        发布订阅
                                      </ActionButton>
                                      <ActionButton
                                        size="sm"
                                        variant="outline"
                                        disabled={!!opening}
                                        onClick={() => edit(undefined, profile)}
                                      >
                                        编辑
                                      </ActionButton>
                                      <DropdownMenu>
                                        <DropdownMenuTrigger asChild>
                                          <ActionButton
                                            size="sm"
                                            aria-label={`管理 ${displayName}`}
                                            leadingIcon={
                                              <Ellipsis aria-hidden="true" />
                                            }
                                            variant="ghost"
                                          />
                                        </DropdownMenuTrigger>
                                        <DropdownMenuContent align="end">
                                          <DropdownMenuItem
                                            onSelect={() =>
                                              edit(undefined, profile, true)
                                            }
                                          >
                                            <Copy aria-hidden="true" />
                                            复制为新订阅
                                          </DropdownMenuItem>
                                          <DropdownMenuItem
                                            variant="destructive"
                                            disabled={
                                              outputs.isPending ||
                                              outputs.isError ||
                                              !!opening ||
                                              !!checkingID ||
                                              deleteProfileMutation.isPending
                                            }
                                            onSelect={() =>
                                              confirmDeleteProfile(profile)
                                            }
                                          >
                                            <Trash2 aria-hidden="true" />
                                            删除草稿
                                          </DropdownMenuItem>
                                        </DropdownMenuContent>
                                      </DropdownMenu>
                                    </>
                                  )
                                )}
                              </div>
                            </TableCell>
                          </TableRow>
                        );
                      })}
                    </TableBody>
                  </Table>
                </div>
              )}
              {!flatItems.length &&
                !profiles.isPending &&
                !outputs.isPending &&
                !profiles.isError &&
                !outputs.isError &&
                (!needle && !hasFilter && !profileScope && !hasInventory ? (
                  <SubscriptionStart
                    onQuickCreate={() => setQuickSubSeed({})}
                    onImport={onStartProxySubscription}
                    onConfigure={() => void edit()}
                  />
                ) : (
                  <Section
                    variant="plain"
                    className={
                      !needle &&
                      !hasFilter &&
                      !profileScope &&
                      onStartProxySubscription
                        ? "[&_[data-slot=empty-content]]:max-w-2xl"
                        : undefined
                    }
                  >
                    <EmptyState
                      title={
                        needle || hasFilter
                          ? "没有匹配的订阅"
                          : profileScope
                            ? "当前范围内没有可访问的订阅"
                            : "暂无订阅"
                      }
                      description={
                        !needle && !hasFilter && profileScope
                          ? "未自动切换到其他订阅。"
                          : undefined
                      }
                      action={
                        needle || hasFilter ? (
                          <ActionButton
                            onClick={() => {
                              updateListContext({
                                search: "",
                                status: "all",
                                checkFilter: "all",
                                page: 1,
                                linkPages: {},
                              });
                              inventorySearch.current?.focus();
                            }}
                            variant="outline"
                          >
                            {hasFilter ? "清除筛选" : "清除搜索"}
                          </ActionButton>
                        ) : profileScope ? (
                          <ActionButton
                            onClick={() => updateScope("profile", undefined)}
                            variant="outline"
                          >
                            查看全部订阅
                          </ActionButton>
                        ) : !profileScope && onStartProxySubscription ? (
                          <div className="mx-auto w-full max-w-md min-w-0 text-left">
                            <div className="space-y-3 rounded-lg border bg-muted/30 p-4">
                              <h3 className="font-medium">
                                我已有代理连接或订阅链接
                              </h3>
                              <p className="text-sm text-muted-foreground">
                                导入来源并选择流量分流模板，即刻生成多端兼容订阅。
                              </p>
                              <ActionButton
                                onClick={onStartProxySubscription}
                                variant="default"
                              >
                                用已有代理生成订阅
                              </ActionButton>
                            </div>
                          </div>
                        ) : undefined
                      }
                    />
                  </Section>
                ))}
            </section>
            {flatItems.length > 10 && (
              <nav
                data-return-focus="profile-pages"
                aria-label="订阅列表分页"
                className="subscription-inventory-pagination"
              >
                <PageNavigation
                  page={currentPage}
                  total={flatItems.length}
                  pageSize={10}
                  onPageChange={setPage}
                />
              </nav>
            )}
      {detailOutput && !updating && !access && !completedAccess && (
        <TaskDialog
          title={`${detailOutput.name} 的订阅详情`}
          open
          footer={null}
          className="subscription-detail"
          bodyProps={{ className: "space-y-5" }}
          onOpenChange={(nextOpen) => {
            if (!nextOpen) (() => updateScope("output", undefined))();
          }}
          onReady={() =>
            ((open) => {
              detailReady.current = open;
              if (open) restoreDetailEditorFocus();
            })(true)
          }
          onClosed={() =>
            ((open) => {
              detailReady.current = open;
              if (open) restoreDetailEditorFocus();
            })(false)
          }
          size="lg"
        >
          <ErrorNotice error={editError || actionError} />
          {rotation.states.has(detailOutput.id) && (
            <Notice tone="warning" title={rotation.states.get(detailOutput.id) === "pending"
              ? "正在更换订阅链接" : "链接更换结果尚未确认"}>
              旧链接可能已失效。「查看当前访问方式」仅展示目前可用的链接，不能确认上次更换是否完成；请勿重复更换。
            </Notice>
          )}
          <div className="space-y-3 rounded-lg bg-muted/50 p-4">
            <p className="text-sm text-muted-foreground">
              分流配置：
              {allProfiles.find(
                (profile) => profile.id === detailOutput.profileId,
              )?.name || "关联配置不可用"}
            </p>
            <div className="subscription-detail-meta flex flex-wrap gap-2 text-sm text-muted-foreground">
              <span>
                <Metadata>
                  <MetadataItem>{detailOutput.delivery === "bundle" ? "离线配置包" : "多客户端自动识别"}</MetadataItem>
                  <MetadataItem>{detailOutput.mode === "nodes-only" ? "纯节点" : "完整配置"}</MetadataItem>
                </Metadata>
              </span>
              {detailOutput.status === "published" ? (
                <span className="subscription-publication-state text-xs text-muted-foreground">
                  已发布
                </span>
              ) : (
                <Status value={detailOutput.status} />
              )}
            </div>
            <p className="muted text-sm text-muted-foreground">
              {detailOutput.publishedAt
                ? `最近发布 ${dateLabel(detailOutput.publishedAt)}`
                : "尚未发布"}
            </p>
          </div>
          <div className="subscription-draft-comparison space-y-3 rounded-lg bg-muted/50 p-4">
            {outputStatus.isFetching ? (
              <p role="status">正在刷新已保存的修改…</p>
            ) : repairCause ? (
              <>
                <p role="status">{repairCause}。已发布内容未因此改变。</p>
                <ActionButton
                  ref={recoveryButton}
                  aria-label={recoveryLabel}
                  aria-busy={opening}
                  disabled={opening}
                  onClick={() => edit(detailOutput, undefined, false, true)}
                  variant="outline"
                  pending={!!opening}
                >
                  {recoveryLabel}
                </ActionButton>
              </>
            ) : outputStatus.isError ||
              outputStatus.data?.draftComparison?.state === "unavailable" ||
              !outputStatus.data?.draftComparison ? (
              <>
                <p role="status">
                  暂时无法比较已保存的修改。已发布内容未因此改变。
                </p>
                <ActionButton
                  onClick={() => outputStatus.refetch()}
                  variant="outline"
                >
                  重新检查更新
                </ActionButton>
              </>
            ) : (
              <p role="status">
                {outputStatus.data.draftComparison.state === "changed"
                  ? "已保存的修改尚未发布"
                  : "与已保存草稿一致"}
              </p>
            )}
          </div>
          <div className="flex flex-wrap items-center gap-2 border-t pt-5">
            <ActionButton
              disabled={
                detailOutput.status === "revoked" ||
                !!checkingID ||
                opening ||
                rotation.states.get(detailOutput.id) === "pending"
              }
              onClick={() => setAccessID(detailOutput.id)}
              variant="default"
            >
              {rotation.states.has(detailOutput.id) ? "查看当前访问方式" : "获取订阅"}
            </ActionButton>
            <ActionButton
              ref={updateButton}
              disabled={
                opening ||
                !!checkingID ||
                !profilesReady ||
                !allProfiles.some(
                  (profile) => profile.id === detailOutput.profileId,
                )
              }
              aria-label={detailUpdateLabel}
              aria-busy={checkingID === detailOutput.id}
              onClick={() => inspectOutput(detailOutput)}
              variant="outline"
              pending={
                !!(
                  checkingID === detailOutput.id && {
                    icon: <LoaderCircle aria-hidden="true" />,
                  }
                )
              }
            >
              {detailUpdateLabel}
            </ActionButton>
            <DropdownMenu>
              <DropdownMenuTrigger asChild>
                <ActionButton
                  ref={detailActionsButton}
                  disabled={opening}
                  variant="outline"
                >
                  更多操作
                </ActionButton>
              </DropdownMenuTrigger>
              <DropdownMenuContent
                align="end"
                onCloseAutoFocus={(event) => {
                  if (
                    document.activeElement?.closest(
                      '[role="dialog"],[role="alertdialog"]',
                    )
                  )
                    event.preventDefault();
                }}
              >
                {outputMenu(
                  detailOutput,
                  allProfiles.find(
                    (profile) => profile.id === detailOutput.profileId,
                  ),
                )
                  .filter((item) => item.key !== "view")
                  .map((item) => (
                    <DropdownMenuItem
                      key={item.key}
                      disabled={"disabled" in item && !!item.disabled}
                      variant={
                        "danger" in item && item.danger
                          ? "destructive"
                          : "default"
                      }
                      onSelect={() => {
                        item.onClick?.();
                      }}
                    >
                      {"icon" in item ? (item.icon as ReactNode) : null}
                      {item.label}
                    </DropdownMenuItem>
                  ))}
              </DropdownMenuContent>
            </DropdownMenu>
          </div>
          <section
            aria-label="已发布分流"
            className="subscription-frozen-detail space-y-4 border-t pt-5 [&>h3]:font-semibold"
          >
            <h3>已发布分流</h3>
            <RoutingSummaryView
              summary={detailOutput.routingSummary}
              intent={
                !outputStatus.isError &&
                outputStatus.data?.id === detailOutput.id
                  ? outputStatus.data.routingIntent
                  : undefined
              }
            />
            {!outputStatus.isError &&
              outputStatus.data?.id === detailOutput.id &&
              !outputStatus.data.routingIntent &&
              (detailOutput.routingSummary?.kind === "basic" ||
                detailOutput.routingSummary?.kind === "advanced") && (
                <p>此版本未保存具体规则明细，无法逐条比较。</p>
              )}
          </section>
        </TaskDialog>
      )}
      <PublishOutput
        profile={publication ? publish || publication.profile : null}
        sessionId={publication?.id}
        profileRead={{
          state: publicationReadState,
          retry: () => {
            void profiles.refetch();
          },
        }}
        onClose={() => setPublication(null)}
      />
      {updating && (
        <Suspense fallback={<LoadingState layout="form" label="正在打开订阅更新" />}>
          <LazyUpdateOutput
            key={updating.id}
            output={updating}
            openingTrigger={updateOpeningTrigger.current}
            autoInspect
            profileName={updatingProfile?.name}
            usesAcceptedSources={
              !!(
                updatingProfile?.sourceIds?.length ||
                updatingProfile?.collectionId
              )
            }
            onPublished={(result, replaced) => {
              if (replaced || result.delivery === "bundle")
                setCompletedAccess({ output: result, replacement: replaced ? "publication" : undefined });
            }}
            onClose={() => setUpdating(null)}
          />
        </Suspense>
      )}
      {quickSubSeed && (
        <Suspense fallback={<LoadingState layout="form" label="正在打开快速生成订阅" />}>
          <LazyQuickSubscriptionDialog
            open
            seed={quickSubSeed}
            onClose={() => setQuickSubSeed(null)}
            onPublished={(output) => {
              setQuickSubSeed(null);
              setCompletedAccess({ output });
            }}
            onOpenFullEditor={(draft, persisted) => {
              setQuickSubSeed(null);
              setEditor({
                profile: draft,
                isNew: !persisted,
                dirty: true,
                focusName: !draft.name.trim(),
              });
            }}
            onImportSource={onStartProxySubscription}
          />
        </Suspense>
      )}
      <DeferredAccessSubscription
        output={completedAccess?.output || access || null}
        rotationUncertain={rotation.states.get((completedAccess?.output || access)?.id || "") === "unknown"}
        replacement={completedAccess?.replacement}
        onClose={() => {
          setAccessID(null);
          setCompletedAccess(null);
        }}
      />

      </div>
      {view === "overview" && availableRoutes}
      </div>
      </div>
      </WorkspaceFrame>
    </div>
  );
}
// Delivery is derived from the checked candidate, never the cached Output or
// the mere presence of a remote rule-file reference.
type PublicationProfileRead = {
  state: "ready" | "pending" | "paused" | "error" | "missing";
  retry: () => void;
};
type PublicationFocusTicket = {
  request: number;
  owner: number;
  profileId?: string;
  sessionId?: string;
  revision: number;
  intent: number;
  origin: HTMLElement | null;
};
export function PublishOutput({
  profile,
  onClose,
  onPublished,
  onRepair,
  suspended = false,
  sessionId,
  profileRead,
}: {
  profile: Profile | null;
  sessionId?: string;
  profileRead?: PublicationProfileRead;
  onClose: () => void;
  onPublished?: (output: Output) => void;
  onRepair?: (issue: MissingActionReference) => void;
  suspended?: boolean;
}) {
  const [form] = useForm();
  const client = useQueryClient();
  const message = toast;
  const [created, setCreated] = useState<Output | null>(null);
  const [preview, setPreview] = useState<Preview | null>(null);
  const creationWasUncertain = useRef(false);
  const inspecting = useRef(false);
  const [pendingCreation, setPendingCreation] = useState<
    | (OutputCreation & {
        previewDigest?: string;
      })
    | null
  >(null);
  const [reviewedCreation, setReviewedCreation] =
    useState<OutputCreation | null>(null);
  const revision = useRef(0);
  const reviewStatus = useRef<HTMLParagraphElement>(null);
  const reviewFocusVersion = useRef<number | null>(null);
  const outputID = useRef(newID("output"));
  const opening = useRef(0);
  const publicationSurface = useRef<HTMLDivElement>(null);
  const recoverySummary = useRef<HTMLElement>(null);
  const recoveryOutcomeId = useId();
  const presentationRequest = useRef(0);
  const presentationIntent = useRef(0);
  const publicationFocus = useRef<{
    owner: number;
    node: HTMLElement;
  } | null>(null);
  const revealedRecovery = useRef<string | null>(null);
  const [settledPresentation, setSettledPresentation] =
    useState<PublicationFocusTicket | null>(null);
  const mode = useWatch("mode", form);
  const watchedName = useWatch("name", form);
  const writeReady =
    !!profile && !suspended && (!profileRead || profileRead.state === "ready");
  // Preserve only this task's display identity/read state during its inert exit.
  // Live authority below continues to use the actual props, never this snapshot.
  const lastPresentation = useRef({ profile, profileRead, writeReady });
  if (profile && !suspended)
    lastPresentation.current = { profile, profileRead, writeReady };
  const presentation =
    profile && !suspended
      ? { profile, profileRead, writeReady }
      : lastPresentation.current;
  const displayProfile = presentation.profile;


  const displayRead = presentation.profileRead;
  // Read availability suspends actions, not the opening or its reviewed payload.
  // Read these latest values after asynchronous field validation as well.
  const latestAuthority = useRef({
    writeReady,
    profileId: profile?.id,
    sessionId,
  });
  latestAuthority.current = { writeReady, profileId: profile?.id, sessionId };
  const requireAuthority = (owner: typeof latestAuthority.current) => {
    const current = latestAuthority.current;
    if (
      !current.writeReady ||
      current.profileId !== owner.profileId ||
      current.sessionId !== owner.sessionId
    )
      throw new Error("请先检查分流配置，再继续发布。");
  };
  const ownsOpening = (owner: number) =>
    opening.current === owner && !!latestAuthority.current.profileId;
  useLayoutEffect(
    () => () => {
      opening.current++;
    },
    [],
  );
  const selection = (): OutputCreation => ({
    id: outputID.current,
    name: form.getFieldValue("name"),
    profileId: profile!.id,
    target: inferSubscriptionTarget(profile!),
    mode: form.getFieldValue("mode"),
  });
  const inspect = useMutation({
    mutationFn: async () => {
      const owner = latestAuthority.current;
      const version = revision.current;
      requireAuthority(owner);
      await form.validateFields();
      requireAuthority(owner);
      if (version !== revision.current)
        throw new Error("配置或发布选项已变化，请重新检查发布内容。");
      const creation = selection();
      const value = await post<Preview>("/me/outputs/preview", creation);
      if (
        value.valid !== true ||
        !value.artifacts?.length ||
        value.previewScope !== "new-output" ||
        value.outputId !== creation.id
      )
        throw new Error("这份订阅未通过检查，请检查分流配置与输出内容。");
      return { value, creation, version };
    },
    onSettled: () => {
      inspecting.current = false;
    },
    onSuccess: ({ value, creation, version }) => {
      if (version === revision.current) {
        reviewFocusVersion.current = version;
        setPreview(value);
        setReviewedCreation(creation);
      }
    },
  });
  const finishPublication = (output: Output) => {
    setPendingCreation(null);
    client.invalidateQueries({ queryKey: ["outputs"] });
    setCreated(output);
    message.success("订阅已发布");
    onPublished?.(output);
    onClose();
  };
  const recover = useMutation({
    mutationFn: async (owner: number) => {
      if (!ownsOpening(owner)) throw new Error("此发布任务已关闭。");
      const existing = await list<Output>("/me/outputs");
      const found = existing.find(
        (item) =>
          pendingCreation &&
          item.id === pendingCreation.id &&
          item.profileId === pendingCreation.profileId &&
          item.status === "published" &&
          (!pendingCreation.previewDigest ||
            item.creationReviewDigest === pendingCreation.previewDigest),
      );
      if (!found) throw new Error("尚未确认上次发布结果，请稍后继续检查。");
      return found;
    },
    onSuccess: (output, owner) => {
      if (ownsOpening(owner)) finishPublication(output);
    },
  });
  const mutation = useMutation({
    onMutate: ({ owner }): PublicationFocusTicket => {
      const active = document.activeElement;
      return {
        request: ++presentationRequest.current,
        owner,
        profileId: latestAuthority.current.profileId,
        sessionId: latestAuthority.current.sessionId,
        revision: revision.current,
        intent: presentationIntent.current,
        origin:
          active instanceof HTMLElement &&
          publicationSurface.current?.contains(active)
            ? active
            : (active === document.body ||
                  active === document.documentElement) &&
                publicationFocus.current?.owner === owner
              ? publicationFocus.current.node
              : null,
      };
    },
    mutationFn: async ({
      retry,
      owner,
    }: {
      retry?: OutputCreation & {
        previewDigest?: string;
      };
      owner: number;
    }) => {
      if (!ownsOpening(owner)) throw new Error("此发布任务已关闭。");
      requireAuthority(latestAuthority.current);
      let attempt = retry;
      if (!attempt) {
        await form.validateFields();
        requireAuthority(latestAuthority.current);
        const currentSelection = selection();
        attempt =
          preview?.previewDigest &&
          reviewedCreation &&
          JSON.stringify(currentSelection) === JSON.stringify(reviewedCreation)
            ? { ...currentSelection, previewDigest: preview.previewDigest }
            : currentSelection;
      }
      try {
        return await post<Output>("/me/outputs", attempt);
      } catch (failure) {
        if (!ownsOpening(owner)) throw failure;
        const rejected =
          failure instanceof APIError &&
          failure.status >= 400 &&
          failure.status < 500;
        // A definitive rejection is not made uncertain by a later read failure.
        // Only a prior uncertain attempt may still have an accepted receipt.
        if (rejected && !creationWasUncertain.current) throw failure;
        if (!rejected) creationWasUncertain.current = true;
        setPendingCreation(attempt);
        const existing = await list<Output>("/me/outputs").catch(() => {
          if (rejected) throw failure;
          // A lost response followed by an unavailable lookup is still unknown.
          // Preserve the same reviewed attempt so retry can recover its receipt.
          throw new APIError(
            "无法确认订阅是否已发布。请重试以检查同一份订阅，当前选择已保留。",
            0,
          );
        });
        if (!ownsOpening(owner)) throw failure;
        const found = existing?.find(
          (item) =>
            item.id === attempt.id &&
            item.profileId === attempt.profileId &&
            item.status === "published" &&
            (!attempt.previewDigest ||
              item.creationReviewDigest === attempt.previewDigest),
        );
        if (found) return found;
        // A rejected replay with a completed lookup permits a fresh review of
        // this same identity. Keep its uncertainty history: an older receipt
        // may still appear later, but cannot prove a revised digest succeeded.
        if (rejected) setPendingCreation(null);
        throw failure;
      }
    },
    onSuccess: (output, attempt) => {
      if (ownsOpening(attempt.owner)) finishPublication(output);
    },
    onError: (failure, attempt, presentation) => {
      if (!ownsOpening(attempt.owner)) return;
      if (failure instanceof APIError && failure.status === 409)
        setPreview(null);
      // Schedule from the operation's lifecycle, not an intermediate pending
      // render: a fast POST failure and automatic GET can settle in one batch.
      if (presentation) setSettledPresentation(presentation);
    },
  });
  useLayoutEffect(() => {
    if (!suspended) return;
    // Preserve explicit creation choices while repairing the shared Profile,
    // but never carry a checked digest across that edit.
    revision.current++;
    inspect.reset();
    mutation.reset();
    setPreview(null);
    setReviewedCreation(null);
  }, [suspended]);
  const busy = inspect.isPending || mutation.isPending || recover.isPending;
  const bundlePreview = previewUsesBundle(preview);
  const locked = busy || !!pendingCreation;
  const pendingTransportError =
    !!pendingCreation &&
    mutation.error instanceof APIError &&
    mutation.error.status >= 500 &&
    mutation.error.status < 600;
  const publicationNoticeError = pendingTransportError
    ? inspect.error
    : mutation.error || inspect.error;
  useLayoutEffect(() => {
    if (
      !pendingCreation ||
      mutation.isPending ||
      recover.isPending ||
      !settledPresentation
    )
      return;
    const ticket = settledPresentation;
    if (
      ticket.request !== presentationRequest.current ||
      !ownsOpening(ticket.owner) ||
      ticket.profileId !== latestAuthority.current.profileId ||
      ticket.sessionId !== latestAuthority.current.sessionId ||
      ticket.revision !== revision.current
    )
      return;
    const key = JSON.stringify([
      ticket.owner,
      pendingCreation.id,
      pendingCreation.profileId,
      pendingCreation.previewDigest,
    ]);
    if (revealedRecovery.current === key) return;
    // Consume this first settlement even when newer intent or a hidden context
    // prevents the handoff. A later GET/rerender must not steal it back.
    revealedRecovery.current = key;
    const summary = recoverySummary.current;
    const surface = publicationSurface.current;
    if (
      suspended ||
      !profile ||
      !summary?.isConnected ||
      !surface?.isConnected ||
      ticket.intent !== presentationIntent.current ||
      document.visibilityState === "hidden" ||
      !document.hasFocus() ||
      summary.closest('[hidden], [inert], [aria-hidden="true"]') ||
      summary.checkVisibility?.() === false ||
      ["hidden", "collapse"].includes(getComputedStyle(summary).visibility)
    )
      return;
    const active = document.activeElement;
    const origin = ticket.origin;
    const lostUnavailableOrigin =
      origin &&
      (!origin.isConnected ||
        origin.matches(":disabled, [aria-disabled='true']")) &&
      (active === document.body ||
        active === document.documentElement ||
        active === surface);
    if (!origin || (active !== origin && !lostUnavailableOrigin)) return;
    // Focus the named summary, never its passive live status or an action.
    summary.focus({ preventScroll: true });
    const body = summary.closest<HTMLElement>("[data-task-overlay-body]");
    if (!body) return;
    const target = summary.getBoundingClientRect();
    const viewport = body.getBoundingClientRect();
    if (target.top < viewport.top || target.bottom > viewport.bottom)
      body.scrollTop = Math.max(
        0,
        body.scrollTop + target.top - viewport.top - 8,
      );
  }, [
    settledPresentation,
    pendingCreation,
    mutation.isPending,
    recover.isPending,
    profile?.id,
    sessionId,
    suspended,
  ]);
  useLayoutEffect(() => {
    // Opening a profile starts a creation session, not finishing its animation.
    // Background refreshes of the same profile must not overwrite user choices.
    opening.current++;
    revision.current++;
    if (!profile) return;
    outputID.current = newID("output");
    creationWasUncertain.current = false;
    mutation.reset();
    inspect.reset();
    recover.reset();
    setPreview(null);
    setReviewedCreation(null);
    setPendingCreation(null);
    form.setFieldsValue({
      name: profile.name,
      mode: "full",
    });
  }, [profile?.id, sessionId, form]);
  useLayoutEffect(() => {
    // A completed check must not turn held Enter into a publication gesture.
    // Only its still-open creation session owns this focus change.
    if (
      preview &&
      profile &&
      !suspended &&
      latestAuthority.current.writeReady &&
      reviewFocusVersion.current === revision.current
    )
      reviewStatus.current?.focus();
  }, [preview, profile?.id, suspended]);
  const checkPublication = () => {
    if (inspecting.current || busy) return;
    inspecting.current = true;
    setPreview(null);
    mutation.reset();
    inspect.mutate();
  };
  const publicationReadNotice = displayRead &&
    displayRead.state !== "ready" && (
      <div
        className="subscription-comparison-state mt-2 text-xs leading-5 text-muted-foreground"
        role="status"
      >
        <span>
          {displayRead.state === "pending"
            ? "正在刷新分流配置…"
            : displayRead.state === "paused"
              ? "当前离线，恢复网络后继续检查。"
              : displayRead.state === "error"
                ? "暂时无法读取分流配置，当前选择已保留。"
                : "此分流配置已不在当前可访问范围。"}
        </span>
        {(displayRead.state === "error" || displayRead.state === "missing") && (
          <ActionButton onClick={displayRead.retry} variant="outline">
            重试配置
          </ActionButton>
        )}
      </div>
    );
  const publicationErrorNotice = displayProfile ? (
    <ProfileValidationNotice
      error={publicationNoticeError}
      ir={displayProfile.ir}
      onRepair={onRepair}
    />
  ) : (
    <ErrorNotice error={publicationNoticeError} />
  );
  const recoveryTitle = recover.isPending
    ? "正在刷新发布结果"
    : mutation.isPending
      ? "正在处理本次发布"
      : "上次发布待确认";
  return (
    <>
      <TaskDialog
        title="发布订阅"
        open={!!profile && !suspended}
        footer={
          <div className="w-full space-y-3">
            <p className="text-left text-sm text-muted-foreground">
              {pendingCreation
                ? "检查或重试均沿用上次发布请求。"
                : !preview
                  ? "校验通过后生成统一订阅链接，支持各主流客户端自动识别格式。"
                  : bundlePreview
                    ? "新建订阅，其他订阅保留原版本。"
                    : "新建独立链接，其他订阅保留原版本。"}
            </p>
            {bundlePreview && (
              <p className="text-left text-sm text-muted-foreground">
                发布后仅提供配置与规则文件包，请下载并导入客户端。
              </p>
            )}
            <div className="flex flex-wrap justify-end gap-2">
              <ActionButton
                className="min-h-11 sm:min-h-9"
                disabled={busy}
                onClick={onClose}
                variant="outline"
              >
                取消
              </ActionButton>
              {!pendingCreation && (
                <ActionButton
                  key="check-publication"
                  className="min-h-11 sm:min-h-9"
                  aria-label={preview ? "重新检查" : "检查发布内容"}
                  aria-busy={inspect.isPending}
                  disabled={locked || !presentation.writeReady}
                  onClick={(event) => {
                    if (event.detail <= 1) checkPublication();
                  }}
                  variant="outline"
                  pending={!!inspect.isPending}
                >
                  {preview ? "重新检查" : "检查发布内容"}
                </ActionButton>
              )}
              {pendingCreation ? (
                <ActionButton
                  key="retry-publication"
                  className="min-h-11 sm:min-h-9"
                  disabled={busy || inspect.isError || !presentation.writeReady}
                  aria-label="重试上次发布"
                  aria-busy={mutation.isPending}
                  onClick={() =>
                    mutation.mutate({
                      retry: pendingCreation,
                      owner: opening.current,
                    })
                  }
                  variant="default"
                  pending={!!mutation.isPending}
                >
                  重试上次发布
                </ActionButton>
              ) : (
                <ActionButton
                  key="confirm-publication"
                  onClick={(event) => {
                    // Ignore the continuation of a double-click on Check.
                    if (event.detail <= 1) form.submit();
                  }}
                  className="h-auto min-h-11 sm:min-h-9 max-w-full whitespace-normal wrap-anywhere"
                  aria-label={`创建并发布「${reviewedCreation?.name || watchedName || form.getFieldValue("name") || "新订阅"}」`}
                  aria-busy={mutation.isPending}
                  disabled={busy || inspect.isError || !presentation.writeReady}
                  variant="default"
                  pending={!!mutation.isPending}
                >
                  创建并发布「
                  {reviewedCreation?.name || watchedName || form.getFieldValue("name") || "新订阅"}」
                </ActionButton>
              )}
            </div>
          </div>
        }
        onOpenChange={(nextOpen) => {
          if (!nextOpen)
            (() => {
              if (!busy) onClose();
            })();
        }}
        size="lg"
        contentRef={publicationSurface}
        contentProps={{
          inert: !profile || suspended,
          onPointerDownCapture: () => {
            presentationIntent.current++;
          },
          onWheelCapture: () => {
            presentationIntent.current++;
          },
          onFocusCapture: (event) => {
            if (event.target === event.currentTarget) return;
            presentationIntent.current++;
            if (
              event.target instanceof HTMLElement &&
              event.currentTarget.contains(event.target)
            )
              publicationFocus.current = {
                owner: opening.current,
                node: event.target,
              };
          },
          onKeyDownCapture: (event) => {
            if (!event.repeat) presentationIntent.current++;
          },
        }}
      >
        <AppForm
          form={form}
          disabled={busy}
          onValuesChange={() => {
            revision.current++;
            setPreview(null);
            setReviewedCreation(null);
          }}
          onFinish={() =>
            mutation.mutate({
              retry: pendingCreation || undefined,
              owner: opening.current,
            })
          }
        >
          <p>
            分流配置：<strong>{displayProfile?.name}</strong>
          </p>
          {pendingCreation ? (
            <section
              ref={recoverySummary}
              className="surface output-access-state rounded-lg border bg-card p-5 space-y-4"
              aria-label="发布结果与恢复"
              aria-describedby={recoveryOutcomeId}
              tabIndex={-1}
            >
              <div className="section-heading mb-4 flex flex-wrap items-center justify-between gap-3 [&>h3]:font-semibold">
                <h2>{recoveryTitle}</h2>
              </div>
              <p role="status" aria-label={recoveryTitle}>
                <span id={recoveryOutcomeId}>
                  {recover.isPending
                    ? `正在查询「${pendingCreation.name}」上次提交的发布结果。`
                    : mutation.isPending
                      ? `正在处理「${pendingCreation.name}」的发布，结果尚未确认。`
                      : `尚未确认「${pendingCreation.name}」是否已发布。检查或重试只使用上次提交的内容。`}
                </span>
              </p>
              {publicationReadNotice}
              {publicationErrorNotice}
              <ErrorNotice error={recover.error} />
              <ActionButton
                aria-label="查看上次发布结果"
                aria-busy={recover.isPending}
                disabled={busy}
                onClick={() => recover.mutate(opening.current)}
                variant="outline"
                pending={
                  !!(
                    recover.isPending && {
                      icon: <LoaderCircle aria-hidden="true" />,
                    }
                  )
                }
              >
                查看上次发布结果
              </ActionButton>
            </section>
          ) : (
            <>
              {publicationReadNotice}
              {publicationErrorNotice}
            </>
          )}
          {pendingCreation && (
            <h2 className="mb-4 font-medium">本次发布的选项</h2>
          )}
          <AppField
            name="name"
            label="订阅名称"
            rules={[
              { required: true, whitespace: true, message: "请输入订阅名称" },
            ]}
          >
            <Input disabled={locked} />
          </AppField>
          <AppField
            name="mode"
            label="输出内容"
            rules={[{ required: true }]}
            trigger="onValueChange"
          >
            <ChoiceSelect
              disabled={locked}
              options={[
                { value: "full", label: "完整客户端配置" },
                { value: "nodes-only", label: "纯节点输出" },
              ]}
            />
          </AppField>
          <p className="muted text-sm text-muted-foreground">
            {mode === "nodes-only"
              ? "仅包含节点连接。"
              : "包含连接、策略组、分流规则和运行设置。"}
          </p>
          {preview && (
            <Section
              title={pendingCreation ? "发布前的检查结果" : "待发布内容"}
            >
              <p
                ref={reviewStatus}
                tabIndex={pendingCreation ? undefined : -1}
                role={pendingCreation ? undefined : "status"}
              >
                {pendingCreation
                  ? "发布前的兼容检查已通过。"
                  : "兼容检查通过。"}
              </p>
              {!(
                mode === "nodes-only" &&
                preview.routingSummary?.version === 1 &&
                preview.routingSummary.kind === "nodes-only"
              ) && (
                <RoutingSummaryView
                  summary={preview.routingSummary}
                  intent={preview.routingIntent}
                />
              )}
              {preview.diagnostics?.map((d, i) => (
                <Notice
                  key={i}
                  tone={preview.valid === false ? "warning" : "info"}
                  title={d}
                />
              ))}
              <PublicationTechnicalPreview artifacts={preview.artifacts} />
            </Section>
          )}
        </AppForm>
      </TaskDialog>
      <DeferredAccessSubscription output={created} onClose={() => setCreated(null)} />
    </>
  );
}
// Allowlist metadata: mutation responses must never retain bearer access paths.
function accessMetadata(output: Output): Output {
  return {
    id: output.id,
    name: output.name,
    profileId: output.profileId,
    target: { adapterId: output.target.adapterId, version: output.target.version },
    mode: output.mode,
    status: output.status,
    revision: output.revision,
    accessRevision: output.accessRevision,
    delivery: output.delivery,
    createdAt: output.createdAt,
    updatedAt: output.updatedAt,
    publishedAt: output.publishedAt,
  };
}
