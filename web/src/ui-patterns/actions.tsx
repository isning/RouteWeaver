import {
  cloneElement,
  isValidElement,
  type ComponentProps,
  type MouseEvent,
  type ReactNode,
  type ReactElement,
} from "react";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { cn } from "@/lib/utils";

/** A task button keeps its target and accessible name stable while a request settles. */
export function ActionButton({
  pending,
  pendingLabel,
  keepFocusableWhilePending,
  leadingIcon,
  children,
  disabled,
  asChild,
  className,
  ...props
}: ComponentProps<typeof Button> & {
  pending?: boolean;
  pendingLabel?: string;
  keepFocusableWhilePending?: boolean;
  leadingIcon?: ReactNode;
}) {
  // Touch layouts keep 44px targets; desktop uses the console's 36px rhythm,
  // and explicitly small actions keep a 32px compact rhythm.
  const isLink = props.variant === "link";
  const compact = ["sm", "xs", "icon-sm", "icon-xs"].includes(String(props.size));
  const density = isLink
    ? "h-auto"
    : compact
      ? "h-auto min-h-11 min-w-11 sm:min-h-8 sm:min-w-8"
      : "h-auto min-h-11 min-w-11 sm:min-h-9 sm:min-w-9";
  if (asChild && isValidElement(children)) {
    const child = children as ReactElement<{
      children?: ReactNode;
      href?: string;
      role?: string;
      tabIndex?: number;
      onClick?: (event: MouseEvent<HTMLElement>) => void;
    }>;
    const blockedLink = child.type === "a" && (disabled || pending);
    return (
      <Button
        {...props}
        className={cn(density, className)}
        asChild
        disabled={
          child.type === "a"
            ? undefined
            : disabled || (pending && !keepFocusableWhilePending)
        }
        aria-disabled={
          disabled || pending || props["aria-disabled"] || undefined
        }
        aria-busy={pending ? true : props["aria-busy"]}
        onClick={(event) => {
          if (disabled || pending) {
            event.preventDefault();
            event.stopPropagation();
            return;
          }
          props.onClick?.(event);
        }}
      >
        {cloneElement(
          child,
          {
            ...(blockedLink
              ? {
                  href: undefined,
                  role: child.props.role ?? "link",
                  tabIndex:
                    pending && keepFocusableWhilePending && !disabled ? 0 : -1,
                }
              : {}),
            ...(child.props.onClick
              ? {
                  onClick: (event: MouseEvent<HTMLElement>) => {
                    if (disabled || pending) {
                      event.preventDefault();
                      event.stopPropagation();
                      return;
                    }
                    child.props.onClick?.(event);
                  },
                }
              : {}),
          },
          pending ? <span className="inline-flex motion-safe:animate-in motion-safe:fade-in-0 motion-safe:duration-150"><Spinner aria-hidden="true" /></span> : leadingIcon,
          pending && pendingLabel ? pendingLabel : child.props.children,
        )}
      </Button>
    );
  }
  return (
    <Button
      type="button"
      {...props}
      className={cn(density, className)}
      disabled={disabled || (pending && !keepFocusableWhilePending)}
      aria-disabled={disabled || pending || props["aria-disabled"] || undefined}
      aria-busy={pending ? true : props["aria-busy"]}
      onClick={(event) => {
        if (disabled || pending) {
          event.preventDefault();
          event.stopPropagation();
          return;
        }
        props.onClick?.(event);
      }}
    >
      {pending ? <span className="inline-flex motion-safe:animate-in motion-safe:fade-in-0 motion-safe:duration-150"><Spinner aria-hidden="true" /></span> : leadingIcon}
      {pending && pendingLabel ? pendingLabel : children}
    </Button>
  );
}
