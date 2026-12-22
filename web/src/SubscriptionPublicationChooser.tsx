import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ActionButton } from "@/ui-patterns/actions";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { QueryState } from "./components";
import { list } from "./api";
import { PublishOutput } from "./Subscriptions";
import { UpdateOutput } from "./SubscriptionAccess";
import type { MissingActionReference } from "./profile-validation";
import type { Output, Profile } from "./types";

export function ProfilePublicationDialog({
  profile,
  preferredOutput,
  onClose,
  onPublished,
  onRepair,
  suspended = false,
}: {
  profile: Profile;
  preferredOutput?: Output;
  onClose: () => void;
  onPublished?: (output: Output, created: boolean, replaced?: boolean) => void;
  onRepair?: (issue: MissingActionReference) => void;
  suspended?: boolean;
}) {
  const query = useQuery({
    queryKey: ["outputs"],
    queryFn: () => list<Output>("/me/outputs"),
    staleTime: 0,
  });
  const [target, setTarget] = useState<string | undefined>(preferredOutput?.id);
  const [review, setReview] = useState<Output | "new" | null>(null);
  const chooserOwner = useRef({ profile, preferredOutput });
  if (
    chooserOwner.current.profile !== profile ||
    chooserOwner.current.preferredOutput !== preferredOutput
  )
    chooserOwner.current = { profile, preferredOutput };
  const owner = chooserOwner.current;
  const [entry] = useState(() => ({ owner, opener: document.activeElement }));
  const chooserSurface = useRef<HTMLDivElement>(null);
  const [closing, setClosing] = useState<{
    owner: typeof owner;
    panel: HTMLElement | null;
    hash: string;
    finish: () => void;
  } | null>(null);
  const closeClaim = useRef<typeof closing>(null);
  const active = useRef(true);
  const liveChooser = useRef({ owner, suspended, review });
  liveChooser.current = { owner, suspended, review };
  useLayoutEffect(() => {
    active.current = true;
    return () => {
      active.current = false;
      closeClaim.current = null;
    };
  }, []);
  const chooserClosing = closing?.owner === owner;
  const closeChooser = () => {
    if (
      !active.current ||
      liveChooser.current.owner !== owner ||
      liveChooser.current.suspended ||
      liveChooser.current.review ||
      closeClaim.current?.owner === owner
    )
      return;
    const task = {
      owner,
      panel:
        chooserSurface.current?.closest<HTMLElement>('[role="dialog"]') || null,
      hash: window.location.hash,
      finish: onClose,
    };
    closeClaim.current = task;
    setClosing(task);
  };
  const paused = query.fetchStatus === "paused";
  const links = (Array.isArray(query.data) ? query.data : []).filter(
    (output) => output.profileId === profile.id,
  );
  const targetsReady =
    query.isFetchedAfterMount &&
    query.isSuccess &&
    query.fetchStatus === "idle";
  const preferredUnavailable =
    preferredOutput &&
    targetsReady &&
    !links.some((output) => output.id === preferredOutput.id);
  const enterFirstCreation =
    !review &&
    !chooserClosing &&
    !suspended &&
    targetsReady &&
    links.length === 0 &&
    !preferredOutput &&
    !target;
  const enterSoleUpdate =
    !review &&
    !chooserClosing &&
    !suspended &&
    targetsReady &&
    links.length === 1 &&
    !preferredUnavailable;
  useEffect(() => {
    if (closeClaim.current?.owner === owner) return;
    if (enterFirstCreation) setReview("new");
    else if (enterSoleUpdate) setReview(links[0]);
  }, [enterFirstCreation, enterSoleUpdate, links, owner]);
  const selectedOutput = links.find((output) => output.id === target);
  if (review === "new" || enterFirstCreation)
    return (
      <PublishOutput
        profile={profile}
        onClose={onClose}
        onPublished={(output) => onPublished?.(output, true)}
        onRepair={onRepair}
        suspended={suspended}
      />
    );
  const soleOrReviewedOutput = review ?? (enterSoleUpdate ? links[0] : null);
  if (soleOrReviewedOutput)
    return (
      <UpdateOutput
        output={soleOrReviewedOutput}
        profileName={profile.name}
        usesAcceptedSources={
          !!(profile.sourceIds?.length || profile.collectionId)
        }
        repairProfile={profile}
        onRepair={onRepair}
        suspended={suspended}
        onClose={onClose}
        onPublished={(output, replaced) =>
          onPublished?.(output, false, replaced)
        }
        autoInspect
      />
    );
  return (
    <TaskDialog
      title="选择客户端订阅"
      open={!suspended && !chooserClosing}
      footer={null}
      onOpenChange={(nextOpen) => {
        if (!nextOpen) closeChooser();
      }}
      onClosed={() => {
        const task = closing;
        if (
          !task ||
          !active.current ||
          closeClaim.current !== task ||
          liveChooser.current.owner !== task.owner ||
          liveChooser.current.review
        )
          return;
        closeClaim.current = null;
        const focused = document.activeElement;
        const opener = entry.opener;
        // Only this explicit cancellation can return the exact entry focus.
        // Suspended parents and newer controls retain their own focus handoff.
        if (
          !liveChooser.current.suspended &&
          entry.owner === task.owner &&
          window.location.hash === task.hash &&
          document.hasFocus() &&
          document.visibilityState === "visible" &&
          (focused === document.body ||
            (focused instanceof Node && task.panel?.contains(focused))) &&
          opener instanceof HTMLElement &&
          opener !== document.body &&
          opener.isConnected &&
          !opener.closest('[hidden], [inert], [aria-hidden="true"]') &&
          !opener.matches(':disabled, [aria-disabled="true"]') &&
          opener.getClientRects().length > 0 &&
          !["hidden", "collapse"].includes(getComputedStyle(opener).visibility)
        )
          opener.focus();
        task.finish();
      }}
      contentRef={chooserSurface}
      size="md"
    >
      <p>
        分流配置：<strong>{profile.name}</strong>
      </p>
      <p role="status">草稿已保存</p>
      {paused && (
        <Notice role="status" tone="warning" title="当前离线">
          {"恢复网络后会继续读取客户端订阅。"}
        </Notice>
      )}
      {preferredUnavailable && (
        <Notice
          tone="warning"
          title={`「${preferredOutput.name}」已不在此配置的订阅列表中`}
        >
          {"请重新选择发布目标。未自动新增或切换到其他订阅。"}
        </Notice>
      )}
      <QueryState
        loading={query.isFetching}
        error={paused ? null : query.error}
        retry={() => query.refetch()}
      >
        {targetsReady && (
          <RadioGroup
            aria-label="本次发布目标"
            value={target}
            disabled={chooserClosing}
            onValueChange={(value) =>
              ((event) => {
                if (closeClaim.current?.owner !== owner)
                  setTarget(event.target.value);
              })({ target: { value } })
            }
          >
            <div className="grid w-full gap-3">
              {links.map((output) => (
                <Label
                  key={output.id}
                  className="flex min-w-0 cursor-pointer items-start gap-3 rounded-lg border p-4 leading-relaxed wrap-anywhere has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-accent/50"
                >
                  <RadioGroupItem value={output.id} />
                  <span className="min-w-0 space-y-1">
                    <span className="block font-medium">更新「{output.name}」</span>{" "}
                    <Metadata className="text-sm font-normal text-muted-foreground">
                      <MetadataItem>{output.target.adapterId}</MetadataItem>
                      <MetadataItem>{output.mode === "nodes-only" ? "纯节点" : "完整配置"}</MetadataItem>
                      {output.status === "revoked" && <MetadataItem>已撤销（需重新发布）</MetadataItem>}
                    </Metadata>
                  </span>
                </Label>
              ))}
              <Label className="flex cursor-pointer items-start gap-3 rounded-lg border p-4 leading-relaxed has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-accent/50">
                <RadioGroupItem value={"new"} />
                创建新的客户端订阅
              </Label>
            </div>
          </RadioGroup>
        )}
      </QueryState>
      <div className="form-footer mt-6 flex flex-wrap items-center justify-end gap-2">
        <ActionButton
          disabled={chooserClosing}
          onClick={closeChooser}
          variant="outline"
        >
          返回编辑
        </ActionButton>
        <ActionButton
          disabled={
            chooserClosing ||
            (target !== "new" && !selectedOutput) ||
            !targetsReady
          }
          onClick={() => {
            if (closeClaim.current?.owner === owner) return;
            closeClaim.current = null;
            const chosen = links.find((output) => output.id === target);
            if (target === "new") setReview("new");
            else if (chosen) setReview(chosen);
          }}
          variant="default"
        >
          检查所选订阅
        </ActionButton>
      </div>
    </TaskDialog>
  );
}
