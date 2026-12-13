import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { cn } from "@/lib/utils";
import { usePortalHost } from "./portal-host";
import { visibleFocusCandidates } from "./focus-candidates";
import { ArrowLeft, X } from "lucide-react";
import {
  useCallback,
  useEffect,
  useId,
  useLayoutEffect,
  useRef,
  useState,
  type ComponentProps,
  type ReactNode,
  type Ref,
} from "react";

type FocusEvent = Event;
type ContentProps = Omit<
  ComponentProps<typeof DialogContent>,
  | "children"
  | "title"
  | "onOpenAutoFocus"
  | "onCloseAutoFocus"
  | "onEscapeKeyDown"
  | "onInteractOutside"
  | "ref"
>;
export interface TaskOverlayProps {
  open: boolean;
  onOpenChange(open: boolean): void;
  title: ReactNode;
  description?: ReactNode;
  children: ReactNode;
  footer?: ReactNode;
  pending?: boolean;
  size?: "sm" | "md" | "lg" | "xl";
  scrollMode?: "body" | "task" | "auto";
  className?: string;
  initialFocus?: () => HTMLElement | null;
  /** Stable owner for a task whose loading/editing surfaces may be replaced. */
  returnFocus?: HTMLElement | null;
  /** Scope-owned destination when the original opener is no longer available. */
  returnFocusFallback?: () => HTMLElement | null;
  /** Completed action destination. Null declines restoring the old opener. */
  returnFocusDestination?: () => HTMLElement | null;
  onReady?(): void;
  onClosed?(): void;
  onCloseAutoFocus?(event: FocusEvent): void;
  contentProps?: ContentProps;
  contentRef?: Ref<HTMLDivElement>;
  bodyProps?: ComponentProps<"div">;
}

/** Capture once at the editing-session boundary, not each loading surface. */
export function useTaskReturnFocus(owner?: HTMLElement | null) {
  const [target] = useState(() =>
    owner === undefined ? captureTaskReturnFocus() : owner,
  );
  return target;
}

function captureTaskReturnFocus() {
  const active =
    typeof document !== "undefined" &&
    document.activeElement instanceof HTMLElement
      ? document.activeElement
      : null;
  // A selected menu item disappears as this task opens. Retain the menu's
  // persistent trigger instead, using its explicit accessible relationship.
  const menu = active?.closest<HTMLElement>('[role="menu"]');
  const trigger = menu
    ?.getAttribute("aria-labelledby")
    ?.split(/\s+/)
    .map((id) => document.getElementById(id))
    .find(
      (element) =>
        element?.getAttribute("aria-haspopup") === "menu" &&
        element.getAttribute("aria-controls") === menu.id,
    );
  return trigger ?? active;
}

function eligibleTaskReturnFocus(target: HTMLElement | null | undefined): target is HTMLElement {
  if (!target?.isConnected ||
    target.closest("[hidden],[inert],[aria-hidden='true']") ||
    target.matches(":disabled,[aria-disabled='true']")) return false;
  const style = getComputedStyle(target);
  return style.display !== "none" && style.visibility !== "hidden";
}

function hiddenTaskReturnFocus(
  target: HTMLElement | null | undefined,
): target is HTMLElement {
  if (!target?.isConnected || target.matches(":disabled,[aria-disabled='true']")) {
    return false;
  }
  return !eligibleTaskReturnFocus(target);
}

function ensureReturnFocusInView(target: HTMLElement) {
  const rect = target.getBoundingClientRect();
  // The standard focus ring extends 3px beyond the control. Leave
  // an extra pixel for fractional layout/browser scroll rounding.
  const clearance = 4;
  if (
    rect.width > 0 &&
    rect.height > 0 &&
    (rect.left < clearance ||
      rect.top < clearance ||
      rect.right > window.innerWidth - clearance ||
      rect.bottom > window.innerHeight - clearance)
  ) {
    // Nearest alignment can retain a fractional edge clip. Center
    // only an unsafe opener, without motion or an independent timer.
    target.scrollIntoView?.({
      block: "center",
      inline: "center",
      behavior: "instant",
    });
  }
}

/** Triggerless task dialogs capture an eligible opener; Radix owns the focus scope. */
export function useTaskOverlayFocus(
  props: Pick<
    TaskOverlayProps,
    | "open"
    | "initialFocus"
    | "returnFocus"
    | "returnFocusFallback"
    | "onReady"
    | "onClosed"
    | "onCloseAutoFocus"
  > & {
    /** Completed action's destination. Null declines restoration, not a fallback. */
    returnFocusDestination?: () => HTMLElement | null;
  },
) {
  const opener = useRef<HTMLElement | null>(null);
  const previouslyOpen = useRef(false);
  const latest = useRef(props);
  const mounted = useRef(false);
  useLayoutEffect(() => {
    mounted.current = true;
    return () => { mounted.current = false; };
  }, []);
  latest.current = props;
  useLayoutEffect(() => {
    if (props.open && !previouslyOpen.current) {
      opener.current =
        props.returnFocus === undefined
          ? captureTaskReturnFocus()
          : props.returnFocus;
    }
    previouslyOpen.current = props.open;
  }, [props.open, props.returnFocus]);
  const onOpenAutoFocus = useCallback((event: FocusEvent) => {
    const initial = latest.current.initialFocus?.();
    if (
      initial?.isConnected &&
      !initial.matches(":disabled,[aria-disabled='true']")
    ) {
      event.preventDefault();
      initial.focus({ preventScroll: true });
    }
    queueMicrotask(() => {
      if (latest.current.open) latest.current.onReady?.();
    });
  }, []);
  const onCloseAutoFocus = useCallback((event: FocusEvent) => {
    latest.current.onCloseAutoFocus?.(event);
    const claimed = event.defaultPrevented;
    // No DialogTrigger is rendered by this task composition. Do not let the
    // primitive attempt to focus an absent trigger; honor an explicit owner.
    event.preventDefault();
    const captured = opener.current;
    const closingScope =
      event.target instanceof HTMLElement ? event.target : null;
    // hideOthers and the closing FocusScope release in this commit. Evaluate
    // eligibility afterwards, without stealing focus from a newer task.
    queueMicrotask(() => {
      if (opener.current !== captured) return;
      // A reconciled inventory can remove the original row. Only an explicit
      // owner may supply an alternative, and never for a reopened task.
      const destination = latest.current.returnFocusDestination;
      const released = !mounted.current || !latest.current.open;
      // An explicit completed-action destination supersedes the old opener,
      // even when it declines or is unavailable. Never revive a deleted row.
      const target = destination
        ? !claimed && released
          ? destination()
          : null
        : eligibleTaskReturnFocus(captured)
          ? captured
          : !claimed && released
            ? latest.current.returnFocusFallback?.()
            : null;
      if (
        !claimed &&
        target?.isConnected &&
        !target.closest("[hidden],[inert],[aria-hidden='true']") &&
        !target.matches(":disabled,[aria-disabled='true']")
      ) {
        const current = document.activeElement;
        const activeDialog =
          current instanceof HTMLElement
            ? current.closest("[role='dialog'],[role='alertdialog']")
            : null;
        const targetDialog = target.closest(
          "[role='dialog'],[role='alertdialog']",
        );
        // Preserve deliberate focus moved since dismissal, including a newer
        // non-modal control. Only release this task's own focus or body fallback.
        const releasedFocus =
          !current ||
          current === document.body ||
          current === target ||
          !current.isConnected ||
          !!closingScope?.contains(current);
        if (
          releasedFocus &&
          (!activeDialog ||
            activeDialog === targetDialog ||
            !activeDialog.isConnected)
        ) {
          const style = getComputedStyle(target);
          if (style.display !== "none" && style.visibility !== "hidden") {
            target.focus({ preventScroll: true });
            // Focus handlers can open another task or deliberately move focus.
            // Recover visibility only while this remains our returned opener.
            if (
              // Conditional task owners unmount with their last open prop true.
              // A still-mounted task that reopened must not recover old focus.
              (!mounted.current || !latest.current.open) &&
              opener.current === captured &&
              target.isConnected &&
              document.activeElement === target
            ) {
              ensureReturnFocusInView(target);
            }
          }
        }
      }
      if (!latest.current.open) latest.current.onClosed?.();
    });
  }, []);
  return { onOpenAutoFocus, onCloseAutoFocus };
}

/** Keep fixed completion when usable; tall chrome gets one sequential task flow. */
function useMeasuredTaskScroll(
  requested: NonNullable<TaskOverlayProps["scrollMode"]>,
  hasFooter: boolean,
  dialogInsetRem: number,
) {
  const [header, headerRef] = useState<HTMLDivElement | null>(null);
  const [measured, setMeasured] = useState<"body" | "task">("body");
  useLayoutEffect(() => {
    if (requested !== "auto" || !header) return;
    const container = header.closest<HTMLElement>("[data-task-overlay]");
    if (!container) return;
    const footer = container.querySelector<HTMLElement>(
      "[data-task-overlay-footer]",
    );
    const measure = () => {
      const style = getComputedStyle(container);
      const rootFont =
        parseFloat(getComputedStyle(document.documentElement).fontSize) || 16;
      const viewport = Math.min(
        window.innerHeight,
        window.visualViewport?.height || window.innerHeight,
      );
      // The dialog's shared max-height leaves 2 rem outside; Sheets use the full
      // viewport. Never derive capacity from the mode-dependent body height.
      const viewportCapacity = Math.max(
        0,
        viewport - rootFont * dialogInsetRem,
      );
      const declaredMax = style.maxHeight.endsWith("px")
        ? parseFloat(style.maxHeight)
        : Infinity;
      const capacity = Math.min(viewportCapacity, declaredMax);
      // offsetHeight excludes the opening zoom transform, so animation cannot
      // change this capacity decision without a real layout change.
      const chrome =
        header.offsetHeight +
        (footer?.offsetHeight || 0) +
        (parseFloat(style.paddingTop) || 0) +
        (parseFloat(style.paddingBottom) || 0);
      // Match the source task's usable reading/field reserve, scaling with
      // enlarged text rather than shrinking copy or the consent controls.
      const bodyReserve = Math.max(
        200,
        (parseFloat(style.fontSize) || 16) * 14,
      );
      const next = chrome + bodyReserve > capacity ? "task" : "body";
      setMeasured((previous) => (previous === next ? previous : next));
    };
    measure();
    const observer =
      typeof ResizeObserver !== "undefined"
        ? new ResizeObserver(measure)
        : null;
    observer?.observe(header);
    if (footer) observer?.observe(footer);
    observer?.observe(container);
    window.addEventListener("resize", measure);
    window.visualViewport?.addEventListener("resize", measure);
    return () => {
      observer?.disconnect();
      window.removeEventListener("resize", measure);
      window.visualViewport?.removeEventListener("resize", measure);
    };
  }, [requested, header, hasFooter, dialogInsetRem]);
  return { headerRef, mode: requested === "auto" ? measured : requested };
}

const dialogSizes = {
  sm: "sm:max-w-sm",
  md: "sm:max-w-lg",
  lg: "sm:max-w-3xl",
  xl: "sm:max-w-5xl",
};
const sheetSizes = {
  sm: "data-[side=left]:sm:max-w-sm data-[side=right]:sm:max-w-sm",
  md: "data-[side=left]:sm:max-w-lg data-[side=right]:sm:max-w-lg",
  lg: "data-[side=left]:sm:max-w-2xl data-[side=right]:sm:max-w-2xl",
  xl: "data-[side=left]:sm:max-w-4xl data-[side=right]:sm:max-w-4xl",
};

export function TaskDialog({
  open,
  onOpenChange,
  title,
  description,
  children,
  footer,
  pending = false,
  size = "md",
  scrollMode = "body",
  className,
  contentProps,
  contentRef,
  bodyProps,
  ...focus
}: TaskOverlayProps) {
  const focusEvents = useTaskOverlayFocus({ open, ...focus });
  const portalHost = usePortalHost();
  const descriptionId = useId();
  const { headerRef, mode } = useMeasuredTaskScroll(
    scrollMode,
    footer != null,
    2,
  );
  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        // An inert session portal can retarget an interior click outside the dialog.
        if (next || (!pending && !portalHost?.closest("[inert]"))) onOpenChange(next);
      }}
    >
      <DialogContent
        {...contentProps}
        ref={contentRef}
        {...focusEvents}
        showCloseButton={false}
        data-task-overlay="dialog"
        data-task-scroll={mode}
        aria-busy={pending || undefined}
        aria-describedby={description ? descriptionId : undefined}
        className={cn(
          "flex min-h-0 max-h-[calc(100dvh-2rem)] flex-col gap-0 overflow-clip p-0 motion-reduce:animate-none",
          mode === "task" && "overflow-y-auto scroll-py-1",
          dialogSizes[size],
          className,
          contentProps?.className,
        )}
        onEscapeKeyDown={(event) => {
          if (pending) event.preventDefault();
        }}
        onInteractOutside={(event) => {
          if (pending) event.preventDefault();
        }}
      >
        <DialogHeader
          ref={scrollMode === "auto" ? headerRef : undefined}
          data-task-overlay-header
          className="min-w-0 shrink-0 border-b px-4 py-4 pr-16 text-left sm:px-6 sm:pr-16"
        >
          <DialogTitle className="min-w-0 text-lg leading-snug font-semibold tracking-tight [overflow-wrap:anywhere]">
            {title}
          </DialogTitle>
          {description && (
            <DialogDescription
              id={descriptionId}
              className="max-w-prose leading-relaxed [overflow-wrap:anywhere]"
            >
              {description}
            </DialogDescription>
          )}
        </DialogHeader>
        {!pending && (
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="absolute right-3 top-3 min-h-11 sm:min-h-9 min-w-11 sm:min-w-9"
            aria-label="关闭"
            onClick={() => onOpenChange(false)}
          >
            <X aria-hidden="true" />
          </Button>
        )}
        <div
          {...bodyProps}
          data-task-overlay-body
          className={cn(
            "min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain p-4 sm:p-6",
            mode === "task" && "flex-none overflow-visible",
            bodyProps?.className,
          )}
        >
          {children}
        </div>
        {footer != null && (
          <DialogFooter
            data-task-overlay-footer
            className="mx-0 mb-0 shrink-0 border-t px-4 py-3 sm:px-6 [&_button:not([role=checkbox]):not([role=switch]):not([role=radio])]:min-h-11 sm:[&_button:not([role=checkbox]):not([role=switch]):not([role=radio])]:min-h-9"
          >
            {footer}
          </DialogFooter>
        )}
      </DialogContent>
    </Dialog>
  );
}

export function TaskSheet({
  open,
  onOpenChange,
  title,
  description,
  children,
  footer,
  pending = false,
  size = "md",
  scrollMode = "body",
  side = "right",
  hideHeader = false,
  className,
  contentProps,
  contentRef,
  bodyProps,
  ...focus
}: TaskOverlayProps & { side?: "left" | "right"; hideHeader?: boolean }) {
  const focusEvents = useTaskOverlayFocus({ open, ...focus });
  const portalHost = usePortalHost();
  const descriptionId = useId();
  const { headerRef, mode } = useMeasuredTaskScroll(
    scrollMode,
    footer != null,
    0,
  );
  return (
    <Sheet
      open={open}
      onOpenChange={(next) => {
        // An inert session portal can retarget an interior click outside the dialog.
        if (next || (!pending && !portalHost?.closest("[inert]"))) onOpenChange(next);
      }}
    >
      <SheetContent
        side={side}
        {...contentProps}
        ref={contentRef}
        {...focusEvents}
        showCloseButton={false}
        data-task-overlay="sheet"
        data-task-scroll={mode}
        aria-busy={pending || undefined}
        aria-describedby={description ? descriptionId : undefined}
        className={cn(
          "flex data-[side=left]:w-full data-[side=right]:w-full flex-col gap-0 overflow-hidden p-0 motion-reduce:animate-none motion-reduce:transition-none",
          mode === "task" && "overflow-y-auto",
          scrollMode === "auto" && "max-h-dvh",
          sheetSizes[size],
          className,
          contentProps?.className,
        )}
        onEscapeKeyDown={(event) => {
          if (pending) event.preventDefault();
        }}
        onInteractOutside={(event) => {
          if (pending) event.preventDefault();
        }}
      >
        <SheetHeader
          ref={scrollMode === "auto" ? headerRef : undefined}
          data-task-overlay-header
          className={hideHeader ? "sr-only p-0" : "min-w-0 shrink-0 border-b px-4 py-4 pr-16 text-left sm:px-6 sm:pr-16"}
        >
          <SheetTitle className="min-w-0 text-lg leading-snug font-semibold tracking-tight [overflow-wrap:anywhere]">
            {title}
          </SheetTitle>
          {description && (
            <SheetDescription
              id={descriptionId}
              className="max-w-prose leading-relaxed [overflow-wrap:anywhere]"
            >
              {description}
            </SheetDescription>
          )}
        </SheetHeader>
        {!pending && (
          <Button
            type="button"
            variant="ghost"
            size="icon"
            className="absolute right-3 top-3 min-h-11 sm:min-h-9 min-w-11 sm:min-w-9"
            aria-label="关闭"
            onClick={() => onOpenChange(false)}
          >
            <X aria-hidden="true" />
          </Button>
        )}
        <div
          {...bodyProps}
          data-task-overlay-body
          className={cn(
            "min-h-0 min-w-0 flex-1 overflow-y-auto overscroll-contain p-4 sm:p-6",
            mode === "task" && "flex-none overflow-visible",
            bodyProps?.className,
          )}
        >
          {children}
        </div>
        {footer != null && (
          <SheetFooter
            data-task-overlay-footer
            className="shrink-0 border-t bg-muted/40 px-4 py-3 sm:flex-row sm:flex-wrap sm:items-center sm:justify-end sm:px-6 [&_button:not([role=checkbox]):not([role=switch]):not([role=radio])]:min-h-11 sm:[&_button:not([role=checkbox]):not([role=switch]):not([role=radio])]:min-h-9"
          >
            {footer}
          </SheetFooter>
        )}
      </SheetContent>
    </Sheet>
  );
}

const pageSizes = {
  sm: "max-w-2xl",
  md: "max-w-4xl",
  lg: "max-w-5xl",
  xl: "max-w-[96rem]",
};

export function TaskPage({
  open,
  onOpenChange,
  title,
  description,
  children,
  footer,
  pending = false,
  size = "lg",
  backLabel = "返回",
  keepMounted = false,
  bodySurface = "card",
  className,
  contentProps,
  contentRef,
  bodyProps,
  ...focus
}: TaskOverlayProps & { backLabel?: string; keepMounted?: boolean; bodySurface?: "card" | "plain" }) {
  const titleId = useId();
  const descriptionId = useId();
  const sectionRef = useRef<HTMLDivElement | null>(null);
  const lastSectionNodeRef = useRef<HTMLDivElement | null>(null);
  const openerRef = useRef<HTMLElement | null>(null);
  const mountedRef = useRef(false);
  const wasOpenRef = useRef(false);
  const openingFocusActiveRef = useRef(false);
  const returnFocusPendingRef = useRef(false);
  const pendingTimerRef = useRef<number | null>(null);
  const previouslyOpenRef = useRef(false);
  const closeAutoFocusHandledRef = useRef(false);
  useLayoutEffect(() => {
    if (open && !previouslyOpenRef.current) {
      openerRef.current =
        focus.returnFocus === undefined
          ? captureTaskReturnFocus()
          : focus.returnFocus;
    }
    previouslyOpenRef.current = open;
  }, [open, focus.returnFocus]);
  const latest = useRef({ ...focus, onOpenChange, open });
  latest.current = { ...focus, onOpenChange, open };

  const tryRestoreFocus = (
    captured: HTMLElement | null,
    closingScope: HTMLElement | null,
    allowPending: boolean,
  ): "restored" | "declined" | "pending" => {
    const { onCloseAutoFocus, returnFocusDestination, returnFocusFallback } =
      latest.current;
    if (!closeAutoFocusHandledRef.current) {
      closeAutoFocusHandledRef.current = true;
      if (onCloseAutoFocus) {
        const event = new Event("closeAutoFocus", { cancelable: true });
        onCloseAutoFocus(event);
        if (event.defaultPrevented) {
          return "declined";
        }
      }
    }
    let target: HTMLElement | null = null;
    if (returnFocusDestination) {
      target = returnFocusDestination();
      if (!target) return "declined";
    } else if (eligibleTaskReturnFocus(captured)) {
      target = captured;
    } else if (allowPending && hiddenTaskReturnFocus(captured)) {
      // Trigger may stay hidden inside the parent view until onClosed clears pageEditorOpen.
      return "pending";
    } else {
      target = returnFocusFallback?.() ?? null;
    }
    const current = document.activeElement;
    const activeDialog =
      current instanceof HTMLElement
        ? current.closest("[role='dialog'],[role='alertdialog']")
        : null;
    const releasedFocus =
      !current ||
      current === document.body ||
      current === target ||
      !current.isConnected ||
      !!closingScope?.contains(current);
    if (!releasedFocus || (activeDialog && activeDialog.isConnected)) {
      return "declined";
    }
    if (target?.isConnected && eligibleTaskReturnFocus(target)) {
      target.focus({ preventScroll: true });
      if (
        (!mountedRef.current || !latest.current.open) &&
        target.isConnected &&
        document.activeElement === target
      ) {
        ensureReturnFocusInView(target);
      }
      return "restored";
    }
    if (allowPending && hiddenTaskReturnFocus(target)) {
      return "pending";
    }
    return "declined";
  };

  const focusInitial = () => {
    const body = sectionRef.current?.querySelector<HTMLElement>(
      "[data-task-overlay-body]",
    );
    const initial =
      latest.current.initialFocus?.() ??
      (body ? visibleFocusCandidates(body)[0] : undefined) ??
      (sectionRef.current
        ? visibleFocusCandidates(sectionRef.current)[0]
        : undefined) ??
      sectionRef.current?.querySelector<HTMLElement>(
        "button:not([disabled])",
      );
    if (
      initial?.isConnected &&
      !initial.matches(":disabled,[aria-disabled='true']")
    ) {
      initial.focus({ preventScroll: true });
    }
  };

  useLayoutEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (pendingTimerRef.current !== null) {
        window.clearTimeout(pendingTimerRef.current);
        pendingTimerRef.current = null;
      }
      const shouldCallOnClosed = wasOpenRef.current;
      const needsFocus = wasOpenRef.current || returnFocusPendingRef.current;
      wasOpenRef.current = false;
      returnFocusPendingRef.current = false;
      if (needsFocus) {
        const captured = openerRef.current;
        const closingScope = lastSectionNodeRef.current;
        queueMicrotask(() => {
          if (mountedRef.current) return;
          if (shouldCallOnClosed) latest.current.onClosed?.();
          const outcome = tryRestoreFocus(captured, closingScope, true);
          if (outcome === "pending") {
            const schedule =
              typeof window.requestAnimationFrame === "function"
                ? window.requestAnimationFrame.bind(window)
                : (cb: FrameRequestCallback) => window.setTimeout(() => cb(0), 0);
            schedule(() => {
              if (!mountedRef.current) tryRestoreFocus(captured, closingScope, false);
            });
          }
        });
      }
    };
  }, []);

  useLayoutEffect(() => {
    if (open && !wasOpenRef.current) {
      if (pendingTimerRef.current !== null) {
        window.clearTimeout(pendingTimerRef.current);
        pendingTimerRef.current = null;
      }
      wasOpenRef.current = true;
      openingFocusActiveRef.current = true;
      returnFocusPendingRef.current = false;
      closeAutoFocusHandledRef.current = false;
      if (
        typeof window !== "undefined" &&
        typeof navigator !== "undefined" &&
        !navigator.userAgent.includes("jsdom")
      ) {
        window.scrollTo?.({ top: 0 });
      }
      focusInitial();
      return;
    }
    if (!open && wasOpenRef.current) {
      wasOpenRef.current = false;
      openingFocusActiveRef.current = false;
      returnFocusPendingRef.current = true;
      const captured = openerRef.current;
      const closingScope = lastSectionNodeRef.current;
      queueMicrotask(() => {
        if (latest.current.open) {
          returnFocusPendingRef.current = false;
          return;
        }
        const outcome = tryRestoreFocus(captured, closingScope, true);
        if (outcome !== "pending") {
          returnFocusPendingRef.current = false;
        }
        latest.current.onClosed?.();
        if (mountedRef.current && returnFocusPendingRef.current) {
          const retry = (remaining: number) => {
            pendingTimerRef.current = window.setTimeout(() => {
              pendingTimerRef.current = null;
              if (!mountedRef.current || !returnFocusPendingRef.current || latest.current.open) {
                return;
              }
              const nextOutcome = tryRestoreFocus(captured, closingScope, remaining > 0);
              if (nextOutcome === "pending" && remaining > 0) {
                retry(remaining - 1);
                return;
              }
              returnFocusPendingRef.current = false;
            }, 0);
          };
          retry(2);
        }
      });
    }
  }, [open]);

  useLayoutEffect(() => {
    if (!open || !openingFocusActiveRef.current) return;
    const current = document.activeElement;
    if (!current || current === document.body) {
      focusInitial();
    } else if (!sectionRef.current?.contains(current)) {
      openingFocusActiveRef.current = false;
    }
  });

  useEffect(() => {
    if (!open) {
      openingFocusActiveRef.current = false;
      return;
    }
    const timer = window.setTimeout(() => {
      openingFocusActiveRef.current = false;
    }, 0);
    queueMicrotask(() => {
      if (mountedRef.current && latest.current.open) latest.current.onReady?.();
    });
    return () => window.clearTimeout(timer);
  }, [open]);

  useEffect(() => {
    if (!open || pending) return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape" || event.defaultPrevented || event.isComposing || event.keyCode === 229) return;
      if (
        document.querySelector(
          '[role="dialog"],[role="alertdialog"],[role="listbox"],[role="menu"]',
        )
      ) {
        return;
      }
      event.preventDefault();
      latest.current.onOpenChange(false);
    };
    document.addEventListener("keydown", onKeyDown);
    return () => document.removeEventListener("keydown", onKeyDown);
  }, [open, pending]);

  const setSectionRef = useCallback(
    (node: HTMLElement | null) => {
      sectionRef.current = node as HTMLDivElement | null;
      if (node) lastSectionNodeRef.current = node as HTMLDivElement;
      if (typeof contentRef === "function") contentRef(node as HTMLDivElement | null);
      else if (contentRef) {
        (contentRef as { current: HTMLDivElement | null }).current = node as HTMLDivElement | null;
      }
    },
    [contentRef],
  );

  if (!open && !keepMounted) return null;

  return (
    <section
      {...contentProps}
      ref={setSectionRef}
      aria-labelledby={titleId}
      aria-describedby={description ? descriptionId : undefined}
      aria-busy={pending || undefined}
      data-task-overlay="page"
      data-state={open ? "open" : "closed"}
      hidden={!open}
      className={cn(
        "mx-auto w-full min-w-0 space-y-5",
        pageSizes[size],
        className,
        contentProps?.className,
      )}
    >
      <header data-task-overlay-header className="space-y-3 border-b pb-4">
        {!pending && (
          <Button
            type="button"
            variant="ghost"
            size="sm"
            className="-ml-2 h-8 px-2 text-xs text-muted-foreground hover:text-foreground"
            onClick={() => onOpenChange(false)}
          >
            <ArrowLeft className="size-3.5" aria-hidden="true" />
            {backLabel}
          </Button>
        )}
        <div className="space-y-1">
          <h1
            id={titleId}
            className="text-xl font-semibold tracking-tight [overflow-wrap:anywhere] sm:text-2xl"
          >
            {title}
          </h1>
          {description && (
            <p
              id={descriptionId}
              className="max-w-prose text-sm leading-relaxed text-muted-foreground [overflow-wrap:anywhere]"
            >
              {description}
            </p>
          )}
        </div>
      </header>
      <div
        {...bodyProps}
        data-task-overlay-body
        data-slot={bodySurface === "card" ? "card" : undefined}
        className={cn(
          bodySurface === "plain"
            ? "min-w-0"
            : "min-w-0 rounded-lg border bg-card p-5 sm:p-6",
          // One panel: the footer is the card's own action strip, not a second card.
          bodySurface !== "plain" && footer != null && "mb-0! rounded-b-none",
          bodyProps?.className,
        )}
      >
        {children}
      </div>
      {footer != null && (
        <footer
          data-task-overlay-footer
          className={cn(
            "flex flex-wrap items-center justify-end gap-2 px-5 py-3.5 [&_button:not([role=checkbox]):not([role=switch]):not([role=radio])]:min-h-11 sm:[&_button:not([role=checkbox]):not([role=switch]):not([role=radio])]:min-h-9",
            bodySurface !== "plain"
              ? "rounded-b-lg border border-t-0 bg-muted/40"
              : "rounded-lg border bg-card",
          )}
        >
          {footer}
        </footer>
      )}
    </section>
  );
}
