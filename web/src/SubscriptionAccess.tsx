import { useEffect, useId, useLayoutEffect, useRef, useState, type MouseEvent } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Badge } from "@/components/ui/badge";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { ChevronDown, Copy, Download, Link } from "lucide-react";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { useConfirm } from "@/ui-patterns/confirmations";
import { SubscriptionQRCode } from "./ui-patterns/qr-code";
import { APIError, post, request, requestOutputBundle, usesTokenAuthentication } from "./api";
import { ErrorNotice, QueryState, CodePreview } from "./components";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import { ProfileValidationNotice, type MissingActionReference } from "./profile-validation";
import { invalidateOutputPublication } from "./output-comparison";
import { NodeChanges } from "./NodeChanges";
import { RoutingReview } from "./RoutingSummary";
import { SemanticOutputChanges } from "./SemanticOutputChanges";
import { previewUsesBundle, PublicationTechnicalPreview } from "./SubscriptionPreview";
import { dateLabel, newID } from "./model";
import { policyStatusLabel } from "./access-policy-model";
import type { Output, Preview, Profile } from "./types";
import { toast } from "sonner";

export function AccessSubscription(props: {
  output: Output | null;
  onClose: () => void;
  replacement?: "rotation" | "publication";
  rotationUncertain?: boolean;
}) {
  // Task ownership ends immediately, while AntD retains its supported exit
  // lifecycle to restore the trigger. A reopened task gets fresh read ownership.
  const [surface, setSurface] = useState({
    output: props.output,
    open: !!props.output,
    generation: 0,
  });
  let current = surface;
  if (
    props.output &&
    (!surface.open || props.output.id !== surface.output?.id)
  ) {
    current = {
      output: props.output,
      open: true,
      generation: surface.generation + 1,
    };
    setSurface(current);
  } else if (props.output && props.output !== surface.output) {
    current = { ...surface, output: props.output };
    setSurface(current);
  } else if (!props.output && surface.open) {
    current = { ...surface, open: false };
    setSurface(current);
  }
  if (!current.output) return null;
  return (
    <OutputAccessTask
      key={current.generation}
      {...props}
      output={props.output || current.output}
      open={current.open}
      onExited={() =>
        setSurface((latest) =>
          latest.generation === current.generation && !latest.open
            ? { ...latest, output: null }
            : latest,
        )
      }
    />
  );
}
function OutputDevicePolicy({ output, active = true }: { output: Output; active?: boolean }) {
  const client = useQueryClient();
  const confirm = useConfirm();
  const query = useQuery({
    queryKey: ["output-devices", output.id],
    queryFn: () => request<{ deviceLimit: number; devices?: Array<{
      id: string; firstSeen: string; lastSeen: string; userAgent?: string;
      os?: string; osVersion?: string; model?: string;
    }> | null }>(`/me/outputs/${output.id}/devices`),
    enabled: output.status === "published" && active,
  });
  const [enabled, setEnabled] = useState((output.deviceLimit || 0) > 0);
  const [limit, setLimit] = useState(String(output.deviceLimit || 1));
  const [dirty, setDirty] = useState(false);
  useEffect(() => {
    if (query.data && !dirty) {
      setEnabled(query.data.deviceLimit > 0);
      setLimit(String(query.data.deviceLimit || 1));
    }
  }, [query.data, dirty]);
  const save = useMutation({
    mutationFn: () => request<Output>(`/me/outputs/${output.id}/device-limit`, {
      method: "PUT", body: JSON.stringify({ limit: enabled ? Number(limit) : 0 }),
    }),
    onSuccess: async (updated) => {
      await Promise.all([
        client.invalidateQueries({ queryKey: ["output-devices", output.id] }),
        client.invalidateQueries({ queryKey: ["outputs"] }),
      ]);
      setDirty(false);
      setEnabled((updated.deviceLimit || 0) > 0);
      setLimit(String(updated.deviceLimit || 1));
      toast.success("订阅拉取限制已保存");
    },
  });
  const remove = (device: { id: string; model?: string; os?: string }) => confirm({
    title: "移除此客户端标识？",
    description: "移除后会腾出一个订阅拉取名额；该客户端再次拉取订阅时会重新占用名额。",
    confirmLabel: "移除标识",
    cancelLabel: "保留",
    destructive: true,
    onConfirm: async () => {
      await request(`/me/outputs/${output.id}/devices/${encodeURIComponent(device.id)}`, { method: "DELETE" });
      await client.invalidateQueries({ queryKey: ["output-devices", output.id] });
    },
  });
  return (
    <div className="space-y-4 pt-1">
          <div className="flex flex-wrap items-center justify-between gap-4 rounded-lg bg-muted/40 p-4">
            <div className="min-w-0 space-y-1.5">
              <Label htmlFor={`device-limit-${output.id}`}>限制可拉取此订阅的客户端标识数</Label>
              <div className="space-y-1 text-sm leading-relaxed text-muted-foreground">
                <p>依赖客户端提供的 X-HWID，只限制订阅配置获取，不限制已导入配置的连接。</p>
                <p>账号在线 IP 上限按跨入口 IP 单独执行。</p>
              </div>
            </div>
            <Switch
              id={`device-limit-${output.id}`}
              checked={enabled}
              disabled={save.isPending || query.isPending}
              onCheckedChange={(checked) => {
                setDirty(true);
                setEnabled(checked);
              }}
            />
          </div>
          {enabled && (
            <div className="flex flex-wrap items-end gap-3">
              <label className="grid gap-2 text-sm font-medium">
                最多允许标识数
                <ChoiceSelect
                  aria-label="最多允许标识数"
                  value={limit}
                  onValueChange={(value) => {
                    if (value) {
                      setDirty(true);
                      setLimit(value);
                    }
                  }}
                  options={[1, 2, 3, 4, 5, 10, 20, 64].map((value) => ({ value: String(value), label: String(value) }))}
                  disabled={save.isPending}
                />
              </label>
            </div>
          )}
          <ActionButton onClick={() => save.mutate()} disabled={save.isPending || query.isPending || query.isError}>
            保存限制
          </ActionButton>
          <ErrorNotice error={query.error || save.error} />
          {(() => {
            const devices = query.data?.devices ?? [];
            return (
              <>
                {query.data && (
                  <p className="text-sm text-muted-foreground">
                    已记录 {devices.length} 个客户端标识
                    {query.data.deviceLimit > 0 ? `，当前限额 ${query.data.deviceLimit} 个` : "，当前不限标识数"}
                  </p>
                )}
                {query.data && devices.length > 0 && (
                  <ul className="divide-y rounded-lg border">
                    {devices.map((device) => (
                <li key={device.id} className="flex flex-wrap items-center justify-between gap-3 p-3">
                  <div className="min-w-0 space-y-1">
              <p className="text-sm font-medium">{[device.model, device.os, device.osVersion].filter(Boolean).join("，") || "客户端标识"}</p>
                    <p className="text-xs text-muted-foreground">最近使用 {dateLabel(device.lastSeen)}</p>
                  </div>
                  <ActionButton variant="outline" size="sm" onClick={() => remove(device)}>
                    移除标识
                  </ActionButton>
                </li>
              ))}
                  </ul>
                )}
              </>
            );
          })()}
    </div>
  );
}

function OutputAccessTask({
  output: initialOutput,
  open,
  onExited,
  onClose,
  replacement,
  rotationUncertain = false,
}: {
  output: Output;
  open: boolean;
  onExited: () => void;
  onClose: () => void;
  replacement?: "rotation" | "publication";
  rotationUncertain?: boolean;
}) {
  const [output, setOutput] = useState(initialOutput);
  const [readOwner] = useState(() => newID("output-access"));
  const [readGeneration, setReadGeneration] = useState(0);
  const [review, setReview] = useState(false);
  const [accessTab, setAccessTab] = useState<"access" | "devices">("access");
  const [selectedClient, setSelectedClient] = useState<string>("auto");
  const recoveryButton = useRef<HTMLButtonElement>(null);
  // A nested review hides/reopens this surface. rc-dialog would recapture the
  // detached review button as its trigger; keep this task's original trigger.
  const [openingTrigger] = useState(() =>
    document.activeElement instanceof HTMLElement &&
    document.activeElement !== document.body
      ? document.activeElement
      : null,
  );
  const surfaceContent = useRef<HTMLDivElement>(null);
  const accessState = useRef<HTMLDivElement>(null);
  const returnToRecovery = useRef(false);
  const published = useRef(false);
  const [contentPublished, setContentPublished] = useState(false);
  const active = useRef(open);
  active.current = open;
  const surfaceShown = useRef(false);
  const inputIdentity = accessOutputIdentity(initialOutput);
  const latestIdentity = useRef(inputIdentity);
  latestIdentity.current = inputIdentity;
  const [seenIdentity, setSeenIdentity] = useState(inputIdentity);
  if (seenIdentity !== inputIdentity) {
    setSeenIdentity(inputIdentity);
    setOutput(initialOutput);
    setContentPublished(false);
    setReview(false);
    setAccessTab("access");
    setReadGeneration((generation) => generation + 1);
    returnToRecovery.current = false;
  }
  useEffect(() => {
    active.current = open;
    return () => {
      active.current = false;
    };
  }, []);
  useEffect(() => {
    if (!open && review && !surfaceShown.current) onExited();
  }, [open, review]);
  const message = toast;
  const query = useQuery({
    queryKey: [
      "output-access",
      output.id,
      output.revision,
      output.accessRevision,
      readOwner,
      readGeneration,
    ],
    queryFn: async () => {
      const result = await request<{
        feedURL?: string;
        feedPath?: string;
        delivery?: "feed" | "bundle";
        configURL?: string;
        shareLinksURL?: string;
        encodedLinksURL?: string;
        happURL?: string;
        xrayURL?: string;
        mihomoURL?: string;
        singBoxURL?: string;
        surgeURL?: string;
        loonURL?: string;
        quanxURL?: string;
        shadowrocketURL?: string;
        shadowrocketLinksURL?: string;
        bundleURL?: string;
        bundlePath?: string;
        downloadPath?: string;
      }>(`/me/outputs/${output!.id}/access`);
      if (
        result.delivery === "bundle"
          ? !result.downloadPath
          : !result.feedURL && !result.feedPath
      )
        throw new Error("暂时无法获取订阅链接，请重试。");
      return result;
    },
    enabled: open,
    staleTime: 0,
    gcTime: 0,
    retry: false,
  });

  const paused = query.fetchStatus === "paused";
  const errorCode =
    query.error instanceof APIError && query.error.status === 409
      ? (query.error.details as { code?: string } | undefined)?.code
      : undefined;
  const recoveryConflict =
    !paused &&
    output.status === "published" &&
    errorCode === "OUTPUT_REPUBLISH_REQUIRED";
  const accessReady = query.isSuccess && query.fetchStatus === "idle";
  const path = accessReady
    ? query.data?.feedURL || query.data?.feedPath
    : undefined;
  const url = path ? new URL(path, location.origin).href : undefined;
  const bundle = accessReady && query.data?.delivery === "bundle";
  const bundleDownload = bundle
    ? `/api/me/outputs/${encodeURIComponent(output.id)}/bundle`
    : undefined;
  const tokenDownload = usesTokenAuthentication();
  const [downloading, setDownloading] = useState(false);
  const downloadPending = useRef<AbortController | null>(null);
  const downloadLifetime = useRef({ active: false, epoch: 0 });
  // A harmless background refetch does not revoke an already authorized read.
  // A rejected read or changed delivery does, even without opening recovery.
  const downloadUnavailable = query.isError ||
    (query.isSuccess && query.data?.delivery !== "bundle");
  useLayoutEffect(() => {
    const lifetime = downloadLifetime.current;
    lifetime.active = open && !review && !downloadUnavailable;
    if (lifetime.active) setDownloading(!!downloadPending.current);
    return () => {
      // Revoke during commit, before passive cleanup or promise continuations.
      // A return to the same inputs never revives an earlier download.
      lifetime.active = false;
      lifetime.epoch++;
      const pending = downloadPending.current;
      downloadPending.current = null;
      pending?.abort();
    };
  }, [open, review, inputIdentity, readGeneration, downloadUnavailable]);
  const downloadBundle = async () => {
    if (!active.current || review || !bundle || downloadPending.current) return;
    const owner = downloadLifetime.current.epoch;
    const ownsDownload = () =>
      active.current && downloadLifetime.current.active &&
      downloadLifetime.current.epoch === owner;
    if (!ownsDownload()) return;
    const controller = new AbortController();
    downloadPending.current = controller;
    setDownloading(true);
    try {
      const result = await requestOutputBundle(output.id, controller.signal);
      if (!ownsDownload()) return;
      result.assertCurrent();
      const objectURL = URL.createObjectURL(result.blob);
      const link = document.createElement("a");
      try {
        link.href = objectURL;
        link.download = `${output.name || "config"}.zip`;
        document.body.appendChild(link);
        link.click();
      } finally {
        link.remove();
        setTimeout(() => URL.revokeObjectURL(objectURL), 1000);
      }
    } catch (error) {
      if (ownsDownload()) message.error(error instanceof APIError && error.status === 401
        ? "无法下载配置包，请确认登录状态后重试。"
        : "配置包未下载成功，请重试。");
    } finally {
      // An obsolete completion must not release a newer request's busy state.
      if (downloadPending.current === controller) {
        downloadPending.current = null;
        if (ownsDownload()) setDownloading(false);
      }
    }
  };
  const accessDelivery = accessReady
    ? query.data?.delivery || output?.delivery
    : output?.delivery;
  const copyLink = useRef<HTMLInputElement>(null);
  const copyGeneration = useRef(0);
  // Keep a pending copy through a same-link background check, but expire its
  // feedback when access changes. A submitted clipboard write cannot be recalled.
  const copyPath = query.isSuccess
    ? query.data?.feedURL || query.data?.feedPath
    : undefined;
  useLayoutEffect(
    () => () => {
      copyGeneration.current++;
    },
    [open, review, inputIdentity, readGeneration, copyPath, query.data?.delivery],
  );
  const copy = async (event: MouseEvent<HTMLButtonElement>) => {
    if (!active.current || review || bundle || !url) return;
    const trigger = event.currentTarget;
    const generation = copyGeneration.current;
    const ownsFeedback = () =>
      active.current && copyGeneration.current === generation;
    try {
      await navigator.clipboard.writeText(copyLink.current?.value || url);
      if (ownsFeedback()) message.success("订阅链接已复制");
    } catch {
      if (!ownsFeedback()) return;
      if (document.activeElement === trigger) copyLink.current?.focus();
      message.warning("自动复制未成功，请选中订阅链接手动复制。");
    }
  };
  return (
    <>
      <TaskDialog
        title={output ? `获取「${output.name}」` : "获取订阅"}
        open={open && !review}
        footer={null}
        onOpenChange={(nextOpen) => {
          if (!nextOpen)
            (() => {
              if (active.current) onClose();
            })();
        }}
        onReady={() => {
          surfaceShown.current = true;
          const restore = returnToRecovery.current;
          returnToRecovery.current = false;
          if (restore && recoveryConflict && !query.isFetching)
            recoveryButton.current?.focus({ preventScroll: true });
        }}
        onClosed={() => {
          if (open) return;
          const focused = document.activeElement;
          if (
            openingTrigger?.isConnected &&
            !openingTrigger.closest("[inert]") &&
            !openingTrigger.matches(":disabled") &&
            (focused === document.body ||
              surfaceContent.current?.contains(focused))
          )
            openingTrigger.focus({ preventScroll: true });
          onExited();
        }}
        size={url && !bundle ? "lg" : "md"}
        contentRef={surfaceContent}
        contentProps={{
          onPointerDownCapture: () => {
            returnToRecovery.current = false;
          },
          onKeyDownCapture: () => {
            returnToRecovery.current = false;
          },
        }}
      >
        <div inert={!open} className="space-y-4">
          {rotationUncertain && (
            <Notice tone="warning" title="链接更换结果尚未确认">
              此处只显示当前可获取的访问方式，不能确认上次更换是否完成，也不能确认旧链接仍有效。请勿重复更换。
            </Notice>
          )}
          {replacement && !rotationUncertain && (
            <Notice
              tone="success"
              title={
                accessDelivery === "feed" ? "新链接已生成" : "访问凭据已更换"
              }
            >
              {accessDelivery === "bundle"
                ? replacement === "rotation" && !contentPublished
                  ? "旧下载链接已失效。配置包内容不变，无需因此重新导入。其他订阅保留原状。"
                  : "旧下载链接已失效，请重新下载配置包并导入客户端。其他订阅保留原状。"
                : accessDelivery === "feed"
                  ? "旧链接已失效，请将新链接重新添加到客户端。其他订阅保留原状。"
                  : "旧链接已失效，请获取最新订阅内容并更新客户端。其他订阅保留原状。"}
            </Notice>
          )}
          {paused && (
            <Notice role="status" tone="warning" title="当前离线">
              {"恢复网络后会继续获取订阅。"}
            </Notice>
          )}
          <div
            ref={accessState}
            className="output-access-state space-y-4"
            role="region"
            aria-label="订阅获取状态"
            aria-busy={query.isFetching}
            tabIndex={-1}
          >
            <QueryState
              loading={query.isFetching}
              error={
                paused || recoveryConflict
                  ? null
                  : query.error
                    ? new Error("暂时无法获取此订阅，请稍后重试。")
                    : null
              }
              retry={() => {
                if (!active.current) return;
                accessState.current?.focus({ preventScroll: true });
                void query.refetch();
              }}
            >
              {recoveryConflict && !query.isFetching && (
                <Notice
                  tone="warning"
                  className="output-access-notice mb-4"
                  role="status"
                  aria-live="polite"
                  title="此订阅需要检查并更新"
                  action={
                    <div className="flex flex-wrap items-center gap-2">
                      <ActionButton
                        ref={recoveryButton}
                        onClick={() => {
                          if (!active.current) return;
                          published.current = false;
                          setReview(true);
                        }}
                        variant="default"
                      >
                        检查更新
                      </ActionButton>
                      <ActionButton
                        onClick={() => {
                          if (!active.current) return;
                          accessState.current?.focus({ preventScroll: true });
                          void query.refetch();
                        }}
                        variant="outline"
                      >
                        重试
                      </ActionButton>
                    </div>
                  }
                >
                  当前订阅所关联的入口或资源状态已变化，请检查更新后重新获取，或稍后重试。
                </Notice>
              )}
              {output && (bundleDownload || (url && !bundle)) ? (
                <Tabs
                  value={accessTab}
                  onValueChange={(value) => setAccessTab(value as "access" | "devices")}
                  className="space-y-4"
                >
                  <TabsList>
                    <TabsTrigger value="access">获取订阅</TabsTrigger>
                    <TabsTrigger value="devices">订阅拉取名额</TabsTrigger>
                  </TabsList>
                  <TabsContent value="access" className="mt-0 space-y-4">
              {bundleDownload && (
                <div className="space-y-4 [&>h3]:font-semibold">
                  <h3>配置与规则文件包</h3>
                  <p>
                    此配置引用了私有规则文件，需打包下载。解压后请保留文件夹结构，将配置文件与{" "}
                    rules 文件夹一同放入客户端配置目录。
                  </p>
                  {tokenDownload ? (
                    <ActionButton
                      variant="default"
                      disabled={downloading}
                      aria-busy={downloading}
                      onClick={() => void downloadBundle()}
                    >
                      <Download aria-hidden="true" />
                      下载配置与规则文件
                    </ActionButton>
                  ) : (
                    <ActionButton variant="default" asChild={true}>
                      <a
                        href={bundleDownload}
                        download={`${output?.name || "config"}.zip`}
                      >
                        <Download aria-hidden="true" />
                        下载配置与规则文件
                      </a>
                    </ActionButton>
                  )}
                  <p className="access-note text-sm text-muted-foreground">
                    配置包包含连接凭据与私有规则，请仅导入可信客户端。配置内容更新后需重新下载整个配置包。
                  </p>
                </div>
              )}
              {url && !bundle && (
                <div className="space-y-5">
                  <div className="access-client flex items-center gap-3 rounded-lg bg-muted/50 p-4">
                    <Link
                      aria-hidden="true"
                      className="size-5 shrink-0 text-muted-foreground"
                    />
                    <div className="min-w-0 flex-1 space-y-1">
                      <h3 className="font-semibold wrap-anywhere">
                        {output?.name || "在线订阅"}
                      </h3>
                      <Metadata className="text-sm text-muted-foreground">
                        <MetadataItem>
                          {output?.mode === "nodes-only"
                            ? "纯节点输出"
                            : "完整客户端配置"}
                        </MetadataItem>
                        <MetadataItem>多客户端自适应</MetadataItem>
                      </Metadata>
                    </div>
                    <Badge className="shrink-0" variant="secondary">
                      已发布
                    </Badge>
                  </div>
                  {(() => {
                    const toAbs = (raw?: string) => (raw ? new URL(raw, location.origin).href : undefined);
                    const primaryConfigAbs = toAbs(query.data?.configURL) || url;
                    const adapter = output?.target?.adapterId;
                    const isNodes = output?.mode === "nodes-only";
                    const title = output?.name || "RouteWeaver";
                    const mihomoHref = adapter === "mihomo" ? primaryConfigAbs : toAbs(query.data?.mihomoURL);
                    const singBoxHref = adapter === "sing-box" ? primaryConfigAbs : toAbs(query.data?.singBoxURL);
                    const surgeHref = adapter === "surge" ? primaryConfigAbs : toAbs(query.data?.surgeURL);
                    const loonHref = adapter === "loon" ? primaryConfigAbs : toAbs(query.data?.loonURL);
                    const quanxHref = adapter === "quanx" ? primaryConfigAbs : toAbs(query.data?.quanxURL);
                    const srHref = isNodes
                      ? toAbs(query.data?.shadowrocketLinksURL) || toAbs(query.data?.shadowrocketURL)
                      : adapter === "shadowrocket"
                        ? primaryConfigAbs
                        : toAbs(query.data?.shadowrocketURL);
                    const base64Href = toAbs(query.data?.encodedLinksURL);
                    const happHref = toAbs(query.data?.happURL);
                    const xrayHref = adapter === "xray" ? primaryConfigAbs : toAbs(query.data?.xrayURL);
                    const rawLinksHref = toAbs(query.data?.shareLinksURL);

                    const b64Utf8 = (val: string) => {
                      try {
                        return btoa(Array.from(new TextEncoder().encode(val), (b) => String.fromCharCode(b)).join(""));
                      } catch {
                        return "";
                      }
                    };

                    const clientOptions: {
                      id: string;
                      label: string;
                      subUrl: string;
                      importHref?: string;
                      importLabel?: string;
                      hint?: string;
                    }[] = [
                      {
                        id: "auto",
                        label: "通用自适应",
                        subUrl: url,
                        hint: "支持按客户端 User-Agent 自动下发 Mihomo / Stash / sing-box / Hiddify / Surge / Loon / QX / Shadowrocket 对应格式。",
                      },
                      ...(mihomoHref
                        ? [
                            {
                              id: "mihomo",
                              label: "Clash / Mihomo",
                              subUrl: mihomoHref,
                              importHref: `clash://install-config?url=${encodeURIComponent(mihomoHref)}&name=${encodeURIComponent(title)}`,
                              importLabel: "导入到 Clash / Mihomo",
                            },
                            {
                              id: "stash",
                              label: "Stash",
                              subUrl: mihomoHref,
                              importHref: `stash://install-config?url=${encodeURIComponent(mihomoHref)}&name=${encodeURIComponent(title)}`,
                              importLabel: "导入到 Stash",
                            },
                          ]
                        : []),
                      ...(singBoxHref
                        ? [
                            {
                              id: "sing-box",
                              label: "sing-box",
                              subUrl: singBoxHref,
                              importHref: `sing-box://import-remote-profile?url=${encodeURIComponent(singBoxHref)}#${encodeURIComponent(title)}`,
                              importLabel: "导入到 sing-box",
                            },
                            {
                              id: "hiddify",
                              label: "Hiddify",
                              subUrl: singBoxHref,
                              importHref: `hiddify://import/${singBoxHref}#${encodeURIComponent(title)}`,
                              importLabel: "导入到 Hiddify",
                            },
                          ]
                        : []),
                      ...(srHref
                        ? [
                            {
                              id: "shadowrocket",
                              label: "Shadowrocket",
                              subUrl: srHref,
                              importHref: isNodes
                                ? `shadowrocket://add/sub://${b64Utf8(srHref)}?remark=${encodeURIComponent(title)}`
                                : `shadowrocket://config/add/${srHref}`,
                              importLabel: isNodes ? "导入节点到 Shadowrocket" : "导入分流配置到 Shadowrocket",
                            },
                          ]
                        : []),
                      ...(surgeHref
                        ? [
                            {
                              id: "surge",
                              label: "Surge 5",
                              subUrl: surgeHref,
                              importHref: isNodes ? undefined : `surge:///install-config?url=${encodeURIComponent(surgeHref)}`,
                              importLabel: isNodes ? undefined : "导入到 Surge",
                            },
                          ]
                        : []),
                      ...(loonHref
                        ? [
                            {
                              id: "loon",
                              label: "Loon",
                              subUrl: loonHref,
                              importHref: isNodes
                                ? `loon://import?nodelist=${encodeURIComponent(loonHref)}`
                                : `loon://import?sub=${encodeURIComponent(loonHref)}`,
                              importLabel: "导入到 Loon",
                            },
                          ]
                        : []),
                      ...(quanxHref
                        ? [
                            {
                              id: "quanx",
                              label: "Quantumult X",
                              subUrl: quanxHref,
                              importHref: isNodes
                                ? `quantumult-x:///update-configuration?remote-resource=${encodeURIComponent(JSON.stringify({ server_remote: [`${quanxHref}, tag=${title}`] }))}`
                                : `quantumult-x:///add-resource?remote-resource=${encodeURIComponent(JSON.stringify({ config_url: quanxHref }))}`,
                              importLabel: "导入到 Quantumult X",
                            },
                          ]
                        : []),
                      ...(base64Href
                        ? [
                            {
                              id: "base64",
                              label: "v2rayNG / Base64",
                              subUrl: base64Href,
                              importHref: `v2rayng://install-sub?url=${encodeURIComponent(base64Href)}&name=${encodeURIComponent(title)}`,
                              importLabel: "导入到 v2rayNG",
                            },
                          ]
                        : []),
                      ...(happHref
                        ? [
                            {
                              id: "happ",
                              label: "Happ",
                              subUrl: happHref,
                              importHref: `happ://add/${happHref}`,
                              importLabel: "导入到 Happ",
                            },
                          ]
                        : []),
                      ...(xrayHref
                        ? [
                            {
                              id: "xray",
                              label: "Xray JSON",
                              subUrl: xrayHref,
                            },
                          ]
                        : []),
                      ...(rawLinksHref
                        ? [
                            {
                              id: "links",
                              label: "节点分享链接",
                              subUrl: rawLinksHref,
                            },
                          ]
                        : []),
                    ];

                    const activeOption =
                      clientOptions.find((item) => item.id === selectedClient) ?? clientOptions[0];
                    const activeSubUrl = activeOption.subUrl;

                    return (
                      <div className="space-y-4">
                        {clientOptions.length > 1 && (
                          <div className="space-y-2">
                            <span className="text-xs font-medium text-muted-foreground">
                              选择客户端格式
                            </span>
                            <div
                              role="group"
                              aria-label="选择客户端格式"
                              className="flex flex-wrap gap-1.5"
                            >
                              {clientOptions.map((item) => {
                                const isCurrent = item.id === activeOption.id;
                                return (
                                  <button
                                    key={item.id}
                                    type="button"
                                    aria-pressed={isCurrent}
                                    onClick={() => setSelectedClient(item.id)}
                                    className={`rounded-md border px-2.5 py-1.5 text-xs font-medium transition-colors focus-visible:outline-2 focus-visible:outline-ring ${
                                      isCurrent
                                        ? "border-primary bg-primary/10 text-primary"
                                        : "border-border/80 bg-background text-muted-foreground hover:bg-muted/50 hover:text-foreground"
                                    }`}
                                  >
                                    {item.label}
                                  </button>
                                );
                              })}
                            </div>
                          </div>
                        )}
                        <div className="grid items-start gap-5 sm:grid-cols-[minmax(0,1fr)_auto]">
                          <div className="min-w-0 space-y-4">
                            <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                              订阅链接
                              <Input
                                ref={copyLink}
                                value={activeSubUrl}
                                readOnly
                                aria-label="订阅链接"
                                onFocus={(e) => e.target.select()}
                                onClick={(e) => e.currentTarget.select()}
                              />
                            </label>
                            <div className="flex flex-wrap items-center gap-2">
                              <ActionButton
                                leadingIcon={<Copy aria-hidden="true" />}
                                onClick={copy}
                                variant="default"
                              >
                                复制订阅链接
                              </ActionButton>
                              {activeOption.importHref && (
                                <ActionButton variant="outline" asChild={true}>
                                  <a href={activeOption.importHref}>
                                    {activeOption.importLabel}
                                  </a>
                                </ActionButton>
                              )}
                            </div>
                            {activeOption.hint && (
                              <p className="text-xs leading-relaxed text-muted-foreground">
                                {activeOption.hint}
                              </p>
                            )}
                            <p className="access-note text-sm leading-relaxed text-muted-foreground">
                              链接包含访问凭据，请仅添加到你信任的客户端。
                            </p>
                          </div>
                          <figure className="mx-auto space-y-2 sm:mx-0">
                            <figcaption className="text-center text-sm text-muted-foreground">
                              用另一台设备扫码
                            </figcaption>
                            <div className="qr-container flex justify-center rounded-lg border bg-white p-4">
                              <SubscriptionQRCode value={activeSubUrl} />
                            </div>
                          </figure>
                        </div>
                      </div>
                    );
                  })()}
                </div>
              )}
                  </TabsContent>
                  <TabsContent value="devices" className="mt-0">
                    <OutputDevicePolicy key={output.id} output={output} active={accessTab === "devices"} />
                  </TabsContent>
                </Tabs>
              ) : (
                output && !recoveryConflict && (
                  <OutputDevicePolicy key={output.id} output={output} active={false} />
                )
              )}
            </QueryState>
          </div>
        </div>
      </TaskDialog>
      {open && review && (
        <UpdateOutput
          key={seenIdentity}
          output={output}
          autoInspect
          onPublished={(result) => {
            if (!active.current || latestIdentity.current !== seenIdentity)
              return;
            published.current = true;
            setContentPublished(true);
            returnToRecovery.current = false;
            setOutput(result);
            setReadGeneration((generation) => generation + 1);
          }}
          onClose={() => {
            if (!active.current || latestIdentity.current !== seenIdentity)
              return;
            returnToRecovery.current = !published.current;
            setReview(false);
          }}
        />
      )}
    </>
  );
}

function accessOutputIdentity(output: Output) {
  return JSON.stringify([
    output.id,
    output.revision,
    output.accessRevision,
    output.profileId,
    output.target.adapterId,
    output.target.version,
    output.mode,
    output.status,
  ]);
}

export function UpdateOutput({
  output,
  onClose,
  onPublished,
  autoInspect = false,
  profileName,
  usesAcceptedSources = false,
  repairProfile,
  onRepair,
  suspended = false,
  openingTrigger,
}: {
  output: Output;
  repairProfile?: Profile;
  onRepair?: (issue: MissingActionReference) => void;
  suspended?: boolean;
  openingTrigger?: HTMLElement | null;
  profileName?: string;
  usesAcceptedSources?: boolean;
  onClose: () => void;
  onPublished?: (output: Output, replaced: boolean) => void;
  autoInspect?: boolean;
}) {
  const client = useQueryClient(),
    message = toast;
  type Inspection = {
    id: string;
    name: string;
    profileId: string;
    target: Output["target"];
    mode: string;
    generation: number;
  };
  type Review = Inspection & {
    preview: Preview;
    link?: "preserve" | "replace";
  };
  type Approval = Inspection & {
    digest?: string;
    link: "preserve" | "replace";
  };
  const [review, setReview] = useState<Review | null>(null);
  const [error, setError] = useState<Error | null>(null);
  const [closing, setClosing] = useState(false);
  const closingGeneration = useRef<number | null>(null);
  const surfaceContent = useRef<HTMLDivElement>(null);
  const focusOutputID = useRef(output.id);
  const returnFocusTarget = useRef<HTMLElement | null>(
    openingTrigger !== undefined
      ? openingTrigger
      : document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null,
  );
  const generation = useRef(0);
  const active = useRef(false);
  const writing = useRef(false);
  const current = (attempt: Inspection) =>
    active.current && attempt.generation === generation.current;
  const inspect = useMutation({
    mutationFn: (attempt: Inspection) =>
      post<Preview>(`/me/profiles/${attempt.profileId}/preview`, {
        outputId: attempt.id,
        target: attempt.target,
        mode: attempt.mode,
      }),
    onSuccess: (value, attempt) => {
      if (!current(attempt)) return;
      if (
        !value ||
        typeof value !== "object" ||
        value.outputId !== attempt.id ||
        value.previewScope !== "output-update" ||
        (value.previewDigest !== undefined &&
          (typeof value.previewDigest !== "string" ||
            !/^[a-f0-9]{64}$/.test(value.previewDigest)))
      ) {
        setError(new Error("检查结果与此订阅不匹配，请重新检查。"));
        return;
      }
      const effect = value.publicationEffect;
      const link =
        effect?.version === 1 &&
        (effect.link === "preserve" || effect.link === "replace")
          ? effect.link
          : undefined;
      setReview({ ...attempt, preview: value, link });
    },
    onError: (failure, attempt) => {
      if (current(attempt)) setError(failure);
    },
  });
  const publish = useMutation({
    onMutate: (approved: Approval) =>
      invalidateOutputPublication(client, approved.id),
    onSettled: (_result, _failure, approved) => {
      // The write belongs to its approved output, even after the UI task expires.
      invalidateOutputPublication(client, approved.id);
      client.invalidateQueries({ queryKey: ["outputs"], exact: true });
      client.invalidateQueries({
        queryKey: ["outputs", approved.id, "status"],
        exact: true,
      });
      if (current(approved)) writing.current = false;
    },
    mutationFn: (approved: Approval) =>
      post<Output>(
        `/me/outputs/${approved.id}/publish`,
        approved.digest ? { previewDigest: approved.digest } : {},
      ),
    onSuccess: (result, approved) => {
      if (!current(approved)) return;
      message.success(`「${approved.name}」已更新`);
      active.current = false;
      generation.current++;
      onPublished?.(result, approved.link === "replace");
      onClose();
    },
    onError: (failure, approved) => {
      if (!current(approved)) return;
      setError(failure);
      if (failure instanceof APIError && failure.status === 409)
        setReview(null);
    },
  });
  const check = () => {
    if (!active.current || writing.current) return;
    generation.current++;
    setReview(null);
    setError(null);
    publish.reset();
    inspect.mutate({
      id: output.id,
      name: output.name,
      profileId: output.profileId,
      target: { ...output.target },
      mode: output.mode,
      generation: generation.current,
    });
  };
  useLayoutEffect(() => {
    closingGeneration.current = null;
    setClosing(false);
    if (focusOutputID.current !== output.id) {
      returnFocusTarget.current = openingTrigger || null;
      focusOutputID.current = output.id;
    }
    generation.current++;
    active.current = !suspended;
    writing.current = false;
    inspect.reset();
    publish.reset();
    setReview(null);
    setError(null);
    if (!suspended && autoInspect) {
      // A committed opening owns one inspection. React StrictMode replays the
      // setup/cleanup pair; do not dispatch an obsolete request during that
      // replay or race a newer authoritative result against a second preview.
      const openingGeneration = generation.current;
      queueMicrotask(() => {
        if (active.current && generation.current === openingGeneration) check();
      });
    }
    return () => {
      active.current = false;
      generation.current++;
    };
  }, [
    output.id,
    output.profileId,
    output.target.adapterId,
    output.target.version,
    output.mode,
    suspended,
  ]);
  const close = () => {
    if (!active.current || writing.current) return;
    // Consent expires now; keep only the closing surface through its lifecycle.
    active.current = false;
    generation.current++;
    closingGeneration.current = generation.current;
    setClosing(true);
  };
  const preview = review?.preview;
  const bundlePreview = previewUsesBundle(preview);
  const unknownEffect = preview?.valid === true && !review?.link;
  const label =
    review?.link === "replace"
      ? bundlePreview
        ? "重新发布配置包"
        : "重新发布并生成新链接"
      : "确认更新";
  const confirm = () => {
    if (
      !review?.link ||
      preview?.valid !== true ||
      !current(review) ||
      inspect.isPending ||
      writing.current
    )
      return;
    writing.current = true;
    setError(null);
    publish.mutate({
      id: review.id,
      name: review.name,
      profileId: review.profileId,
      target: { ...review.target },
      mode: review.mode,
      generation: review.generation,
      digest: preview.previewDigest,
      link: review.link,
    });
  };
  return (
    <TaskDialog
      title={
        <span aria-label={`检查订阅更新「${review?.name || output.name}」`}>
          检查订阅更新
        </span>
      }
      className="update-output-review"
      scrollMode="auto"
      bodyProps={{ className: "space-y-5" }}
      open={!suspended && !closing}
      footer={
        <div
          className="update-output-decision min-w-0 w-full space-y-3 text-left wrap-anywhere"
          role="group"
          aria-label="更新确认"
        >
          <p>
            更新订阅：<strong>{review?.name || output.name}</strong>
          </p>
          {review?.link && preview?.valid === true && (
            <div className="space-y-1.5 leading-relaxed">
              {bundlePreview ? (
                <>
                  {review.link === "replace" && <p>重新发布将更换访问凭据。</p>}
                  <p>发布后仅提供配置与规则文件包，请下载并导入客户端。其他订阅保留原状。</p>
                </>
              ) : (
                <p>
                  {review.link === "replace"
                    ? "发布后请在客户端换用新链接，其他订阅保留原状。"
                    : "沿用当前链接，其他订阅保留原状。"}
                </p>
              )}
            </div>
          )}
          <div className="flex flex-wrap justify-end gap-2">
            <ActionButton
              className="min-h-11 sm:min-h-9"
              disabled={publish.isPending}
              onClick={close}
              variant="outline"
            >
              取消
            </ActionButton>
            <ActionButton
              className="h-auto min-h-11 sm:min-h-9 max-w-full whitespace-normal wrap-anywhere"
              aria-label={`${label}「${review?.name || output.name}」`}
              aria-busy={publish.isPending}
              disabled={
                !review?.link ||
                preview?.valid !== true ||
                inspect.isPending ||
                publish.isPending
              }
              onClick={confirm}
              variant="default"
              pending={!!publish.isPending}
            >
              {label}
            </ActionButton>
          </div>
        </div>
      }
      onOpenChange={(nextOpen) => {
        if (!nextOpen) close();
      }}
      onClosed={() => {
        if (
          !closing ||
          suspended ||
          closingGeneration.current !== generation.current
        )
          return;
        closingGeneration.current = null;
        const target = returnFocusTarget.current;
        const focused = document.activeElement;
        if (
          target &&
          target !== document.body &&
          target.isConnected &&
          !target.closest('[hidden], [inert], [aria-hidden="true"]') &&
          !target.matches(':disabled, [aria-disabled="true"]') &&
          target.checkVisibility?.() !== false &&
          getComputedStyle(target).visibility !== "hidden" &&
          (focused === document.body ||
            surfaceContent.current?.contains(focused))
        ) {
          target.focus({ preventScroll: true });
        }
        // A parent may open the next task; never restore the old trigger after it.
        onClose();
      }}
      size="lg"
      contentRef={surfaceContent}
    >
      <ProfileValidationNotice
        error={error}
        ir={repairProfile?.ir}
        onRepair={onRepair}
        publicationTarget={output.target}
      />
      <div className="update-output-identity space-y-2 rounded-lg border bg-muted/30 p-4 wrap-anywhere">
        <p className="update-output-name text-lg font-semibold">
          订阅：<strong>{review?.name || output.name}</strong>
        </p>
        {profileName && <p>分流配置：{profileName}</p>}
        <p>
          <Metadata>
            <MetadataItem>多客户端自动识别</MetadataItem>
            <MetadataItem>{output.mode === "nodes-only" ? "纯节点" : "完整配置"}</MetadataItem>
          </Metadata>
        </p>
      </div>
      {unknownEffect && (
        <Notice tone="error" title="无法确认链接变化，请重新检查。" />
      )}
      <div className="update-output-status flex flex-wrap items-center justify-between gap-3 rounded-lg bg-muted/50 p-4">
        {preview && (
          <p role="status">
            {preview.valid === true
              ? "兼容检查通过。"
              : "兼容检查未通过，已发布内容保留原版本。"}
          </p>
        )}
        <ActionButton
          disabled={publish.isPending}
          onClick={check}
          variant="outline"
          pending={!!inspect.isPending}
        >
          {preview ? "重新检查" : "预览此订阅更新"}
        </ActionButton>
      </div>
      {preview && (
        <div className="update-output-evidence space-y-3">
          {output.mode !== "nodes-only" && (
            <SemanticOutputChanges
              value={preview.semanticChanges}
              unchangedContext={
                usesAcceptedSources
                  ? "比较使用当前已应用的来源内容；手动模式的更新需先应用到来源，再重新比较。"
                  : undefined
              }
            />
          )}
          {output.mode === "nodes-only" && preview.nodeChanges ? (
            <NodeChanges value={preview.nodeChanges} />
          ) : (
            <RoutingReview
              decisionReview
              companionCategories={
                output.mode !== "nodes-only"
                  ? { groups: true, nodes: true }
                  : undefined
              }
              published={preview.publishedRoutingSummary}
              candidate={preview.routingSummary}
              publishedIntent={preview.publishedRoutingIntent}
              candidateIntent={preview.routingIntent}
            />
          )}
          {output.mode !== "nodes-only" && (
            <SemanticOutputChanges
              value={preview.semanticChanges}
              unchangedOnly
            />
          )}
          {preview.diagnostics?.map((d, i) => (
            <Notice
              key={i}
              tone={preview.valid === false ? "warning" : "info"}
              title={d}
            />
          ))}
          {preview.valid === true &&
            preview.platformEntryRefresh?.version === 1 &&
            Number.isSafeInteger(preview.platformEntryRefresh.count) &&
            preview.platformEntryRefresh.count > 0 && (
              <p>
                将采用 {preview.platformEntryRefresh.count}{" "}
                个平台入口的最新连接信息。
              </p>
            )}
          <PublicationTechnicalPreview
            artifacts={preview.artifacts}
            label="查看待发布技术配置"
          />
        </div>
      )}
    </TaskDialog>
  );
}
/** One explicit publication target for a shared Profile; missing context never means create. */
