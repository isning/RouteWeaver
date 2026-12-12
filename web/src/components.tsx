import { ArrowLeft, ArrowRight, Check, Copy, RotateCw, Inbox, Search } from "lucide-react";
import {
  useId,
  useImperativeHandle,
  useRef,
  type ReactNode,
  type Ref,
} from "react";
import { Button } from "@/components/ui/button";
import { ActionButton } from "@/ui-patterns/actions";
import { Badge } from "@/components/ui/badge";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  CardDescription,
} from "@/components/ui/card";
import { LoadingState, type LoadingLayout } from "@/ui-patterns/loading-state";
import { Notice } from "@/ui-patterns/notice";
import { cn } from "@/lib/utils";

export function PageHeader({
  title,
  description,
  action,
  back,
  backDisabled = false,
}: {
  title: string;
  description?: string;
  action?: ReactNode;
  back?: () => void;
  backDisabled?: boolean;
}) {
  return (
    <header className="page-heading flex w-full flex-wrap items-center justify-between gap-4">
      <div className="min-w-0 flex-1 basis-48 space-y-1.5">
        {back && (
          <ActionButton
            type="button"
            variant="ghost"
            size="sm"
            onClick={back}
            disabled={backDisabled}
            className="-ml-2 mb-2"
          >
            <ArrowLeft aria-hidden="true" />
            返回
          </ActionButton>
        )}
        <h1 className="text-xl font-semibold tracking-tight [overflow-wrap:anywhere] sm:text-2xl">{title}</h1>
        {description && (
          <p className="max-w-prose text-sm leading-relaxed text-muted-foreground">
            {description}
          </p>
        )}
      </div>
      {action && (
        <div className="heading-action flex max-w-full flex-wrap items-center gap-2">
          {action}
        </div>
      )}
    </header>
  );
}
export function Section({
  title,
  description,
  extra,
  children,
  className,
  variant = "card",
}: {
  title?: string;
  description?: ReactNode;
  extra?: ReactNode;
  children: ReactNode;
  className?: string;
  variant?: "card" | "plain";
}) {
  if (variant === "plain")
    return (
      <section className={cn("surface min-w-0 space-y-4", className)}>
        {(title || description || extra) && (
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0 flex-1 basis-48 space-y-1 [overflow-wrap:anywhere]">
              {title && <h2 className="text-base font-semibold tracking-tight">{title}</h2>}
              {description && <div className="max-w-prose space-y-1 text-sm leading-relaxed text-muted-foreground">{description}</div>}
            </div>
            {extra}
          </div>
        )}
        {children}
      </section>
    );
  return (
    <Card className={cn("surface min-w-0 gap-0 py-0 shadow-none", className)}>
      {(title || description || extra) && (
        <CardHeader className="flex min-w-0 flex-wrap items-start justify-between gap-3 px-5 py-5 sm:px-6 [overflow-wrap:anywhere]">
          <div className="min-w-0 flex-1 basis-48 space-y-1">
            {title && <CardTitle className="font-semibold tracking-tight" role="heading" aria-level={2}>{title}</CardTitle>}
            {description && <CardDescription className="max-w-prose space-y-1 leading-relaxed">{description}</CardDescription>}
          </div>
          {extra && <div className="flex max-w-full flex-wrap items-center gap-2">{extra}</div>}
        </CardHeader>
      )}
      <CardContent className={cn("min-w-0 space-y-4 px-5 pb-5 sm:px-6", !(title || description || extra) && "pt-5")}>{children}</CardContent>
    </Card>
  );
}
export function QueryState({ loading, paused, loadingLayout = "summary", error, retry, children }: {
  loading?: boolean;
  paused?: boolean;
  loadingLayout?: LoadingLayout;
  error?: Error | null;
  retry?: () => void;
  children: ReactNode;
}) {
  if (error) return <Notice tone="error" title="暂时无法加载" action={retry && <Button type="button" variant="outline" onClick={retry}><RotateCw aria-hidden="true" />重试</Button>}>{error.message}</Notice>;
  if (loading && paused) return <Notice tone="info" title="等待网络连接">连接恢复后将继续加载。</Notice>;
  if (loading) return <LoadingState layout={loadingLayout} />;
  return <>{children}</>;
}
export type EmptyStateHighlight = {
  icon?: ReactNode;
  title: string;
  description?: string;
  items?: string[];
};
export function EmptyState({
  title,
  description,
  points,
  highlights,
  icon,
  action,
  className,
}: {
  title: string;
  description?: string;
  points?: string[];
  highlights?: EmptyStateHighlight[];
  icon?: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  const defaultIcon = /^没有(匹配|符合)/.test(title) ? (
    <Search aria-hidden="true" />
  ) : (
    <Inbox aria-hidden="true" />
  );
  const hasGuide = Boolean(highlights?.length);
  const hasBody = Boolean(description || points?.length || action);
  return (
    <div
      data-slot="empty"
      className={cn(
        "rounded-lg border border-solid bg-card p-6 text-left [[data-slot=card]_&]:border-0 [[data-slot=card]_&]:bg-transparent [[data-slot=card]_&]:p-0",
        !hasGuide &&
          "[[data-slot=table-cell]_&]:mx-auto [[data-slot=table-cell]_&]:w-fit [[data-slot=table-cell]_&]:max-w-md [[data-slot=table-cell]_&]:border-0 [[data-slot=table-cell]_&]:bg-transparent [[data-slot=table-cell]_&]:px-4 [[data-slot=table-cell]_&]:py-6",
        className,
      )}
    >
      <div className={cn(hasGuide && "flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between")}>
        <div className={cn("flex min-w-0 flex-1 gap-4", hasBody ? "items-start" : "items-center")}>
          <span
            aria-hidden="true"
            className={cn(
              "flex size-10 shrink-0 items-center justify-center rounded-md border bg-muted/50 text-muted-foreground [&_svg]:size-[18px]",
              hasBody && "mt-0.5",
            )}
          >
            {icon ?? defaultIcon}
          </span>
          <div data-slot="empty-header" className="min-w-0 flex-1 space-y-1">
            <h2 data-slot="empty-title" className="text-[15px] font-semibold tracking-tight text-foreground [[data-slot=table-cell]_&]:text-sm">
              {title}
            </h2>
            {description && (
              <p data-slot="empty-description" className="max-w-2xl text-sm leading-relaxed text-muted-foreground">
                {description}
              </p>
            )}
            {points && points.length > 0 && (
              <ul
                data-slot="empty-points"
                className="max-w-2xl list-disc space-y-1 pt-1.5 pl-4 text-sm leading-relaxed text-muted-foreground marker:text-muted-foreground/60"
              >
                {points.map((point) => (
                  <li key={point}>{point}</li>
                ))}
              </ul>
            )}
            {!hasGuide && action && (
              <div
                data-slot="empty-content"
                className="flex flex-wrap items-center gap-2 pt-2.5"
              >
                {action}
              </div>
            )}
          </div>
        </div>
        {hasGuide && action && (
          <div
            data-slot="empty-content"
            className="flex shrink-0 flex-wrap items-center gap-2 sm:pt-0.5"
          >
            {action}
          </div>
        )}
      </div>
      {hasGuide && highlights ? (
        <div
          data-slot="empty-guide"
          className={cn(
            "mt-5 grid gap-3 border-t border-border/60 pt-5",
            highlights.length > 1 && "sm:grid-cols-2",
          )}
        >
          {highlights.map((item) => (
            <div key={item.title} className="rounded-md bg-muted/40 p-4">
              <div className="flex items-center gap-2">
                {item.icon && (
                  <span
                    aria-hidden="true"
                    className="shrink-0 text-primary/80 [&_svg]:size-4"
                  >
                    {item.icon}
                  </span>
                )}
                <h3 className="text-sm font-medium text-foreground">
                  {item.title}
                </h3>
              </div>
              {item.description && (
                <p className="mt-1.5 text-sm leading-relaxed text-muted-foreground">
                  {item.description}
                </p>
              )}
              {item.items && item.items.length > 0 && (
                <ul className="mt-1.5 list-disc space-y-1 pl-4 text-sm leading-relaxed text-muted-foreground">
                  {item.items.map((point) => (
                    <li key={point}>{point}</li>
                  ))}
                </ul>
              )}
            </div>
          ))}
        </div>
      ) : null}
    </div>
  );
}
export function InlineEmpty({
  children,
  className,
}: {
  children: ReactNode;
  className?: string;
}) {
  return (
    <div
      className={cn(
        "inline-empty rounded-lg border border-dashed bg-muted/20 px-4 py-5 text-sm text-muted-foreground",
        className,
      )}
    >
      {children}
    </div>
  );
}
export type ErrorNoticeFocusHandle = { focus: () => boolean };
export function ErrorNotice({
  error,
  focusRef,
  presentation,
}: {
  error: Error | null | undefined;
  focusRef?: Ref<ErrorNoticeFocusHandle>;
  // Opt-in task recovery changes presentation only. Preserve the original
  // error and its exact diagnostic; callers own narrow status/origin matching.
  presentation?: { title: string; recovery: string; detailsLabel: string };
}) {
  const summary = useRef<HTMLDivElement>(null);
  const summaryId = useId();
  useImperativeHandle(
    focusRef,
    () => ({
      focus: () => {
        const element = summary.current;
        if (
          !element?.isConnected ||
          !document.hasFocus() ||
          element.closest(
            '[hidden],[inert],[aria-hidden="true"],[data-session-workspace][aria-busy="true"]',
          )
        )
          return false;
        for (
          let node: HTMLElement | null = element;
          node;
          node = node.parentElement
        ) {
          const style = getComputedStyle(node);
          if (style.display === "none" || style.visibility === "hidden")
            return false;
        }
        const activeDialog = document.activeElement?.closest('[role="dialog"]');
        if (activeDialog && activeDialog !== element.closest('[role="dialog"]'))
          return false;
        // Only an explicit caller-owned handoff focuses the named summary.
        // Its nested alert remains passive, as do ordinary notices.
        element.tabIndex = -1;
        element.focus({ preventScroll: true });
        if (!element.isConnected || document.activeElement !== element)
          return false;
        element.scrollIntoView?.({ block: "nearest", inline: "nearest" });
        return true;
      },
    }),
    [],
  );
  if (!error) return null;
  const title = presentation?.title ?? "操作未完成";
  const message = presentation?.recovery ?? error.message;
  const diagnostic = presentation && (
    <details>
      <summary className="cursor-pointer">{presentation.detailsLabel}</summary>
      <p>{error.message}</p>
    </details>
  );
  if (focusRef)
    return (
      <div
        ref={summary}
        className="form-error"
        role="group"
        aria-labelledby={`${summaryId}-title`}
        aria-describedby={`${summaryId}-message`}
      >
        <Notice
          tone="error"
          title={<span id={`${summaryId}-title`}>{title}</span>}
        >
          <span id={`${summaryId}-message`}>{message}</span>
          {diagnostic}
        </Notice>
      </div>
    );
  return (
    <Notice className="form-error" tone="error" title={title}>
      {message}
      {diagnostic}
    </Notice>
  );
}
export type StatusTone = "success" | "warning" | "info" | "danger" | "neutral";
const statusTone: Record<string, StatusTone> = {
  success: "success",
  warning: "warning",
  processing: "info",
  blue: "info",
  error: "danger",
  default: "neutral",
};
const statusBadgeVariant = {
  success: "success",
  warning: "warning",
  info: "info",
  danger: "destructive",
  neutral: "outline",
} as const;
/** One status vocabulary: a restrained tint, a crisp border and a state dot. */
export function StatusBadge({
  tone = "neutral",
  children,
  className,
}: {
  tone?: StatusTone;
  children: ReactNode;
  className?: string;
}) {
  return (
    <Badge
      variant={statusBadgeVariant[tone]}
      className={cn(
        "gap-1.5",
        tone === "neutral" && "text-muted-foreground",
        tone === "danger" && "border-destructive/25",
        className,
      )}
    >
      <span
        aria-hidden="true"
        className={cn(
          "size-1.5 shrink-0 rounded-full bg-current",
          tone === "neutral" && "opacity-60",
        )}
      />
      {children}
    </Badge>
  );
}
export function Status({ value }: { value?: string }) {
  const labels: Record<string, [string, string]> = {
    active: ["生效中", "success"],
    "not-started": ["尚未开始", "default"],
    exhausted: ["额度已用尽", "warning"],
    published: ["已发布", "success"],
    enabled: ["已启用", "success"],
    disabled: ["已暂停", "default"],
    revoked: ["已撤销", "default"],
    draft: ["草稿", "processing"],
    expired: ["已到期", "warning"],
    rendered: ["已生成", "blue"],
    unregistered: ["未接入", "default"],
    healthy: ["在线", "success"],
    offline: ["离线", "error"],
    "accounting-pending": ["等待统计同步", "processing"],
    pending: ["处理中", "processing"],
    failed: ["未完成", "error"],
  };
  const [text, color] = labels[value || ""] || [value || "未设置", "default"];
  return <StatusBadge tone={statusTone[color] ?? "neutral"}>{text}</StatusBadge>;
}
export function Metric({
  label,
  value,
  note,
}: {
  label: string;
  value: ReactNode;
  note?: ReactNode;
}) {
  return (
    <div className="metric min-w-0 space-y-1">
      <div className="text-sm text-muted-foreground">{label}</div>
      <div className="text-2xl font-semibold tracking-tight tabular-nums">
        {value}
      </div>
      {note && <div className="text-xs text-muted-foreground">{note}</div>}
    </div>
  );
}
export function TextLink({
  children,
  onClick,
}: {
  children: ReactNode;
  onClick: () => void;
}) {
  return (
    <Button
      type="button"
      variant="link"
      onClick={onClick}
      className="h-auto p-0"
    >
      {children}
      <ArrowRight aria-hidden="true" />
    </Button>
  );
}
export function CodePreview({
  content,
  tabIndex = 0,
  label,
  ariaLabel,
  onCopy,
  copied = false,
  copyLabel = "复制命令",
  copiedLabel = "已复制",
  wrap = false,
  className,
}: {
  content: string;
  tabIndex?: 0 | -1;
  label?: string;
  ariaLabel?: string;
  onCopy?: () => void;
  copied?: boolean;
  copyLabel?: string;
  copiedLabel?: string;
  wrap?: boolean;
  className?: string;
}) {
  const pre = (
    <pre
      className={cn(
        "code-preview max-h-48 overflow-auto font-mono text-xs leading-relaxed text-foreground focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring sm:max-h-96",
        wrap ? "whitespace-pre-wrap break-all" : "whitespace-pre",
        label || onCopy
          ? "p-3.5"
          : "rounded-lg border bg-muted/40 p-4 max-h-40",
        className,
      )}
      tabIndex={tabIndex}
      aria-label={ariaLabel ?? "配置预览"}
    >
      {content}
    </pre>
  );
  if (!label && !onCopy) return pre;
  return (
    <div className="overflow-hidden rounded-lg border bg-muted/30">
      <div className="flex flex-wrap items-center justify-between gap-2 border-b bg-muted/45 px-3.5 py-2">
        <span className="font-mono text-[11px] font-medium text-muted-foreground">
          {label ?? "Shell"}
        </span>
        {onCopy && (
          <ActionButton
            type="button"
            variant="outline"
            size="sm"
            className="h-7 px-2.5 text-xs"
            leadingIcon={
              copied ? (
                <Check aria-hidden="true" className="size-3.5" />
              ) : (
                <Copy aria-hidden="true" className="size-3.5" />
              )
            }
            onClick={onCopy}
          >
            {copied ? copiedLabel : copyLabel}
          </ActionButton>
        )}
      </div>
      {pre}
    </div>
  );
}
export function KeyValue({
  label,
  children,
}: {
  label: string;
  children: ReactNode;
}) {
  return (
    <div className="key-value flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-1 text-sm">
      <span className="text-muted-foreground">{label}</span>
      <span className="min-w-0 break-words font-medium">{children}</span>
    </div>
  );
}
