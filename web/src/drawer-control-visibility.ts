import type { AnimationEvent, FocusEvent, KeyboardEvent, SyntheticEvent } from "react";
import { visibleFocusCandidates } from "./ui-patterns/focus-candidates";

// Nearest-edge movement; an oversized control already spanning the clip stays put.
const nearestDelta = (start: number, end: number, low: number, high: number) =>
  start < low && end > high
    ? 0
    : start < low
      ? Math.max(start - low, end - high)
      : end > high
        ? Math.min(start - low, end - high)
        : 0;

function rendered(target: HTMLElement, view: Window) {
  for (let node: HTMLElement | null = target; node; node = node.parentElement) {
    const style = view.getComputedStyle(node);
    if (
      style.display === "none" ||
      style.visibility === "hidden" ||
      style.visibility === "collapse" ||
      style.opacity === "0" ||
      style.contentVisibility === "hidden"
    )
      return false;
  }
  return true;
}

// Optional context must be visibly rendered. Conservatively omit intentionally
// clipped metadata rather than scrolling to its unpainted layout box. The owning
// scroll rail is excluded: revealing content through that clip is the task here.
function visibleFieldContext(
  node: HTMLElement,
  scroller: HTMLElement,
  view: Window,
  completedContent?: HTMLElement,
) {
  if (closedDetailsContent(node) || !rendered(node, view)) return false;
  for (
    let ancestor: HTMLElement | null = node;
    ancestor && ancestor !== scroller;
    ancestor = ancestor.parentElement
  ) {
    const style = view.getComputedStyle(ancestor);
    if ((style.clip && style.clip !== "auto") ||
        (style.clipPath && style.clipPath !== "none")) return false;
    if ([style.overflow, style.overflowX, style.overflowY].some(value => /^(hidden|clip)$/.test(value))) {
      // Only this completion event's exact open accordion may contribute context.
      // Its clip is not ignored: every candidate must already fit inside it.
      if (ancestor !== completedContent ||
          !ancestor.matches('[data-slot="accordion-content"][data-state="open"]')) return false;
      const box = node.getBoundingClientRect(), clip = ancestor.getBoundingClientRect();
      if (box.left < clip.left + ancestor.clientLeft ||
          box.right > clip.left + ancestor.clientLeft + ancestor.clientWidth ||
          box.top < clip.top + ancestor.clientTop ||
          box.bottom > clip.top + ancestor.clientTop + ancestor.clientHeight) return false;
    }
  }
  return true;
}

/** Pending submit actions remain native focus stops, but cannot be activated again. */
function disabledForReveal(target: HTMLElement) {
  if (
    target.matches(":disabled") ||
    target.parentElement?.closest('[aria-disabled="true"]')
  )
    return true;
  const disabledOwner = target.closest('[aria-disabled="true"]');
  if (!disabledOwner) return false;
  return !(
    disabledOwner === target &&
    target instanceof HTMLButtonElement &&
    target.getAttribute("aria-busy") === "true"
  );
}

const transparentColor = (color: string) =>
  color === "transparent" ||
  /^#(?:[\da-f]{3}0|[\da-f]{6}00)$/i.test(color) ||
  /^rgba\([^)]*,\s*0(?:\.0+)?%?\s*\)$/.test(color) ||
  /\/\s*0(?:\.0+)?%?\s*\)$/.test(color);

function tailwindRingOutset(style: CSSStyleDeclaration) {
  // Official shadcn focus rings use Tailwind's centered, zero-blur outer ring.
  // Read its unanimated target: transition-all can leave boxShadow at zero
  // during native focus capture. This is not a general CSS shadow parser.
  const ring = style
    .getPropertyValue("--tw-ring-shadow")
    .trim()
    .match(
      /^0(?:px)?\s+0(?:px)?\s+0(?:px)?\s+(?:(-?\d*\.?\d+)px|calc\(\s*(-?\d*\.?\d+)px\s*\+\s*(-?\d*\.?\d+)px\s*\))\s+(.+)$/,
    );
  return ring && !transparentColor(ring[4].trim())
    ? Math.max(0, Number(ring[1] ?? ring[2]) + Number(ring[3] ?? 0))
    : 0;
}

const taskSurfaceSelector = '[role="dialog"], [data-task-overlay="page"]';
const taskBoundarySelector =
  '[role="dialog"], [role="alertdialog"], [data-task-overlay="page"]';

// Shared paint geometry only: callers establish their distinct physical owner.
function revealInScroller(
  target: HTMLElement,
  body: HTMLElement,
  view: Window,
  wholePixelMovement = false,
  fieldContext = false,
  completedContent?: HTMLElement,
) {
  if (!rendered(target, view)) return;
  const box = target.getBoundingClientRect(),
    outer = body.getBoundingClientRect();
  if (box.width <= 0 || box.height <= 0) return;
  const outline = view.getComputedStyle(target),
    width = Number.parseFloat(outline.outlineWidth);
  const outlineOutset =
    !["none", "hidden"].includes(outline.outlineStyle) &&
    !transparentColor(outline.outlineColor) &&
    Number.isFinite(width) &&
    width > 0
      ? Math.max(0, width + (Number.parseFloat(outline.outlineOffset) || 0))
      : 0;
  const outset = Math.max(outlineOutset, tailwindRingOutset(outline));
  const left = Math.max(0, outer.left + body.clientLeft);
  const top = Math.max(0, outer.top + body.clientTop);
  const right = Math.min(
    view.innerWidth,
    outer.left + body.clientLeft + body.clientWidth,
  );
  const bottom = Math.min(
    view.innerHeight,
    outer.top + body.clientTop + body.clientHeight,
  );
  if (right <= left || bottom <= top) return;
  let bounds = {
    left: box.left - outset,
    right: box.right + outset,
    top: box.top - outset,
    bottom: box.bottom + outset,
  };
  if (fieldContext) {
    const form = target.closest("form");
    const context = { ...bounds };
    const ids = [
      target.getAttribute("aria-labelledby"),
      target.getAttribute("aria-describedby"),
    ]
      .filter(Boolean)
      .join(" ")
      .split(/\s+/);
    for (const id of ids) {
      const node = target.ownerDocument.getElementById(id);
      if (
        !node ||
        !form?.contains(node) ||
        !body.contains(node) ||
        node.closest(taskBoundarySelector) !==
          target.closest(taskBoundarySelector) ||
        node.closest('[hidden], [inert], [aria-hidden="true"]') ||
        !visibleFieldContext(node, body, view, completedContent)
      )
        continue;
      const rect = node.getBoundingClientRect();
      if (rect.width <= 0 || rect.height <= 0) continue;
      context.left = Math.min(context.left, rect.left);
      context.right = Math.max(context.right, rect.right);
      context.top = Math.min(context.top, rect.top);
      context.bottom = Math.max(context.bottom, rect.bottom);
    }
    // Context is optional: oversized fields keep the native control/ring fallback.
    if (
      context.right - context.left <= right - left &&
      context.bottom - context.top <= bottom - top
    )
      bounds = context;
  }
  const dx = nearestDelta(bounds.left, bounds.right, left, right);
  const dy = nearestDelta(bounds.top, bounds.bottom, top, bottom);
  // Modal scroll offsets can quantize fractional movement toward a clipped edge.
  // Round only a required move outward; Drawer callers retain their exact arithmetic.
  const movement = (delta: number) =>
    wholePixelMovement
      ? delta < 0
        ? Math.floor(delta)
        : Math.ceil(delta)
      : delta;
  if (dx) {
    const beforeX = body.scrollLeft;
    body.scrollLeft += movement(dx);
    if (
      body.scrollLeft === beforeX &&
      body.closest('[data-task-overlay="page"]:not([data-task-scroll])')
    ) {
      view.scrollBy?.({
        left: dx < 0 ? Math.floor(dx) : Math.ceil(dx),
        behavior: "instant",
      });
    }
  }
  if (dy) {
    const beforeY = body.scrollTop;
    body.scrollTop += movement(dy);
    if (
      body.scrollTop === beforeY &&
      body.closest('[data-task-overlay="page"]:not([data-task-scroll])')
    ) {
      view.scrollBy?.({
        top: dy < 0 ? Math.floor(dy) : Math.ceil(dy),
        behavior: "instant",
      });
    }
  }
}

/** Reveal native focus, never choose it. The current Drawer body is the only scroller. */
export function revealFocusedDrawerControl(event: FocusEvent<HTMLFormElement>) {
  revealOwnedDrawerControl(event.currentTarget, event.target);
}

function revealOwnedDrawerControl(form: HTMLFormElement, target: EventTarget | null) {
  const doc = form.ownerDocument,
    view = doc.defaultView;
  if (
    !view ||
    !(target instanceof HTMLElement) ||
    !form.isConnected ||
    !target.isConnected ||
    doc.activeElement !== target ||
    !doc.hasFocus() ||
    doc.visibilityState !== "visible" ||
    !form.contains(target) ||
    target.closest("form") !== form ||
    !target.matches('button, input:not([type="hidden"]), select, textarea') ||
    target.matches(':disabled, [aria-disabled="true"]') ||
    target.closest(
      '[hidden], [inert], [aria-hidden="true"], [data-session-workspace][aria-busy="true"]',
    )
  )
    return;
  const surface = form.closest(taskSurfaceSelector);
  const body = form.closest<HTMLElement>("[data-task-overlay-body]");
  if (
    !surface ||
    !body ||
    !body.isConnected ||
    body.closest(taskSurfaceSelector) !== surface ||
    target.closest(taskBoundarySelector) !== surface
  )
    return;
  revealInScroller(target, body, view);
}

/** Opening motion can enlarge the rail after native focus was already revealed.
 * Recheck only the current control in this exact open content; never choose focus.
 * Nonanimated/reduced-motion entry still uses the synchronous focus handler. */
export function revealFocusedDrawerControlAfterAccordionOpen(event: AnimationEvent<HTMLDivElement>) {
  const content = event.currentTarget;
  if (event.target !== content || event.animationName !== "accordion-down" ||
      !content.matches('[data-slot="accordion-content"][data-state="open"]')) return;
  const target = content.ownerDocument.activeElement;
  if (!(target instanceof HTMLElement) || !content.contains(target) ||
      target.closest('[data-slot="accordion-content"]') !== content) return;
  const form = content.closest("form");
  if (form) {
    revealOwnedDrawerControl(form, target);
    if (target.getAttribute("aria-invalid") === "true")
      revealSubmittedContext(form, target, content);
  }
}

const excluded =
  '[hidden], [inert], [aria-hidden="true"], [data-session-workspace][aria-busy="true"]';
const composite =
  '[role="menu"], [role="menubar"], [role="listbox"], [role="tree"], [role="treegrid"], [role="grid"], [role="combobox"], [role="radiogroup"], [role="tablist"]';
const disclosure =
  '[data-slot="accordion-trigger"][aria-expanded]:not([aria-haspopup]),[data-slot="collapsible-trigger"][aria-expanded]:not([aria-haspopup])';
function firstSummary(node: HTMLElement) {
  const details = node.parentElement;
  return (
    node.tagName === "SUMMARY" &&
    details?.tagName === "DETAILS" &&
    Array.from(details.children).find(
      (child) => child.tagName === "SUMMARY",
    ) === node
  );
}
function policyControl(node: HTMLElement) {
  return (
    node.matches('button, input[type="checkbox"]') ||
    firstSummary(node) ||
    node.matches(disclosure) ||
    (node.matches("a[tabindex]") && !!node.closest('[data-slot="pagination"]'))
  );
}
function inComposite(node: HTMLElement) {
  if (node.closest(composite)) return true;
  const expanded = node.closest<HTMLElement>('[aria-expanded="true"]');
  // An opened read-only Collapse header is a disclosure, not a popup trigger.
  return !!expanded && !expanded.matches(disclosure);
}
function closedDetailsContent(node: HTMLElement) {
  for (
    let details = node.parentElement?.closest("details:not([open])");
    details;
    details = details.parentElement?.closest("details:not([open])")
  ) {
    const summary = Array.from(details.children).find(
      (child) => child.tagName === "SUMMARY",
    );
    if (!summary?.contains(node)) return true;
  }
  return false;
}
// Shadcn controls paint their own focus ring; do not inspect internal wrappers.
function modalPaint(node: HTMLElement, view: Window) {
  if (!rendered(node, view)) return null;
  const box = node.getBoundingClientRect();
  return box.width > 0 && box.height > 0 ? node : null;
}
function modalOwner(wrap: HTMLDivElement, target: EventTarget) {
  const doc = wrap.ownerDocument,
    view = doc.defaultView;
  if (
    !view ||
    !wrap.isConnected ||
    !wrap.matches("[data-task-overlay],[data-task-overlay-wrap]") ||
    !(target instanceof HTMLElement) ||
    !target.isConnected ||
    !wrap.contains(target) ||
    doc.activeElement !== target ||
    !doc.hasFocus() ||
    doc.visibilityState !== "visible" ||
    !policyControl(target) ||
    target.matches(":disabled") ||
    disabledForReveal(target) ||
    target.closest(excluded) ||
    closedDetailsContent(target)
  )
    return null;
  const panels = wrap.matches(
    '[data-task-overlay][role="dialog"], [data-task-overlay][role="alertdialog"]',
  )
    ? [wrap]
    : Array.from(wrap.children).filter((node) =>
        node.matches('[data-task-overlay][aria-modal="true"]'),
      );
  const dialog = panels[0];
  if (
    panels.length !== 1 ||
    !(dialog instanceof HTMLElement) ||
    (target.closest("[data-task-overlay-wrap]") &&
      target.closest("[data-task-overlay-wrap]") !== wrap) ||
    target.closest('[role="dialog"],[role="alertdialog"]') !== dialog
  )
    return null;
  const paint = modalPaint(target, view);
  return paint ? { dialog, target, view, paint } : null;
}

/** Reveal only current read-only confirmation controls; Drawer eligibility is unchanged. */
export function revealFocusedPolicyModalControl(
  event: Pick<SyntheticEvent<HTMLDivElement>, "currentTarget" | "target">,
) {
  const owner = modalOwner(event.currentTarget, event.target);
  if (owner) {
    const body = owner.target.closest<HTMLElement>("[data-task-overlay-body]");
    const scroller =
      body && body.closest("[data-task-overlay]") === owner.dialog
        ? body
        : event.currentTarget;
    revealInScroller(owner.paint, scroller, owner.view, true);
  }
}

/** User-initiated local boundary response, never inactive-document focus recovery. */
export function wrapPolicyModalTab(event: KeyboardEvent<HTMLDivElement>) {
  if (
    event.key !== "Tab" ||
    event.defaultPrevented ||
    event.altKey ||
    event.ctrlKey ||
    event.metaKey ||
    event.nativeEvent.isComposing
  )
    return;
  const wrap = event.currentTarget;
  // Radix handles native tab wrapping in actual task dialogs, sheets and decisions.
  if (
    wrap.matches(
      "[data-slot='dialog-content'],[data-slot='sheet-content'],[data-slot='alert-dialog-content']",
    )
  )
    return;
  const owner = modalOwner(wrap, event.target);
  if (!owner || inComposite(owner.target)) return;
  const { dialog, target, view } = owner;
  // Include intrinsic summaries on legacy non-Radix review surfaces;
  // explicit tabindex (including -1) still wins over its native default.
  const tabIndex = (node: HTMLElement) =>
    firstSummary(node) && !node.hasAttribute("tabindex") ? 0 : node.tabIndex;
  const controls = Array.from(
    new Set([
      ...visibleFocusCandidates(dialog),
      ...Array.from(dialog.querySelectorAll<HTMLElement>("summary")).filter(
        firstSummary,
      ),
    ]),
  )
    .filter((node) => {
      if (
        !node.isConnected ||
        tabIndex(node) < 0 ||
        !wrap.contains(node) ||
        (node.closest("[data-task-overlay-wrap]") &&
          node.closest("[data-task-overlay-wrap]") !== wrap) ||
        node.closest('[role="dialog"],[role="alertdialog"]') !== dialog ||
        node.closest(excluded) ||
        node.matches(":disabled") ||
        node.closest('[aria-disabled="true"]') ||
        closedDetailsContent(node)
      )
        return false;
      return !!modalPaint(node, view);
    })
    .sort((a, b) => {
      const order = (node: HTMLElement) =>
        tabIndex(node) > 0 ? tabIndex(node) : Infinity;
      const difference = order(a) - order(b);
      return (
        difference ||
        (a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING
          ? -1
          : 1)
      );
    });
  // This confirmation is read-only apart from checkboxes/disclosures/pagination.
  // An unexpected editable or composite sequence belongs to its own controller.
  if (controls.some((node) => !policyControl(node) || inComposite(node)))
    return;
  const first = controls[0],
    last = controls[controls.length - 1];
  const destination =
    event.shiftKey && target === first
      ? last
      : !event.shiftKey && target === last
        ? first
        : null;
  if (!destination) return;
  event.preventDefault();
  destination.focus({ preventScroll: true });
}

/** The reset section is outside the policy Form; reveal only its physical native controls. */
export function revealFocusedUsageResetControl(
  event: FocusEvent<HTMLDivElement>,
) {
  const section = event.currentTarget,
    target = event.target;
  const doc = section.ownerDocument,
    view = doc.defaultView;
  if (
    !view ||
    !(target instanceof HTMLElement) ||
    !section.isConnected ||
    !target.isConnected ||
    !section.matches("[data-policy-usage-reset]") ||
    doc.activeElement !== target ||
    !doc.hasFocus() ||
    doc.visibilityState !== "visible" ||
    !section.contains(target) ||
    target.closest("[data-policy-usage-reset]") !== section ||
    target.closest("form") ||
    !target.matches("button, textarea") ||
    target.matches(':disabled, [aria-disabled="true"]') ||
    target.closest(
      '[hidden], [inert], [aria-hidden="true"], [data-session-workspace][aria-busy="true"]',
    )
  )
    return;
  const surface = section.closest(taskSurfaceSelector);
  const body = section.closest<HTMLElement>("[data-task-overlay-body]");
  if (
    !surface ||
    !body ||
    !body.isConnected ||
    body.closest(taskSurfaceSelector) !== surface ||
    target.closest(taskBoundarySelector) !== surface
  )
    return;
  revealInScroller(target, body, view, true);
}

/** Called only after the form's owned submit recovery has selected native focus. */
export function revealSubmittedFieldContext(form: HTMLFormElement, target: HTMLElement) {
  revealSubmittedContext(form, target);
}

function revealSubmittedContext(
  form: HTMLFormElement,
  target: HTMLElement,
  completedContent?: HTMLElement,
) {
  const doc = form.ownerDocument,
    view = doc.defaultView;
  if (
    !view ||
    !form.isConnected ||
    !target.isConnected ||
    doc.activeElement !== target ||
    !doc.hasFocus() ||
    doc.visibilityState !== "visible" ||
    !form.contains(target) ||
    target.closest("form") !== form ||
    target.getAttribute("aria-invalid") !== "true" ||
    target.matches(':disabled, [aria-disabled="true"]') ||
    target.closest(excluded) ||
    closedDetailsContent(target)
  )
    return;
  const surface = form.closest<HTMLElement>(taskSurfaceSelector);
  const body = target.closest<HTMLElement>("[data-task-overlay-body]");
  if (
    !surface ||
    !body ||
    body.closest(taskSurfaceSelector) !== surface ||
    target.closest(taskBoundarySelector) !== surface
  )
    return;
  const scroller =
    surface.getAttribute("data-task-scroll") === "task" ? surface : body;
  revealInScroller(target, scroller, view, true, true, completedContent);
}
