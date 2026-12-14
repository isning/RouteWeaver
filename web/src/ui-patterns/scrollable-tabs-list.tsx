import type { ComponentProps } from "react";
import { TabsList } from "@/components/ui/tabs";
import { adaptiveTabsHeight } from "./adaptive-tabs-height";
import { cn } from "@/lib/utils";

// Keep the registry's compact tab sizing. Only the surrounding rail scrolls
// when labels cannot fit, including when keyboard navigation moves focus.
export function ScrollableTabsList({
  className,
  onFocus,
  variant,
  ...props
}: ComponentProps<typeof TabsList>) {
  // Line tabs sit directly on their section track: no bottom inset, so the
  // active bar meets the hairline below instead of floating above it.
  return (
    <div
      className={cn(
        "min-w-0 max-w-full overflow-x-auto",
        variant === "line" ? "-mx-1 px-1 pt-1" : "p-1",
      )}
    >
      <TabsList
        {...props}
        variant={variant}
        className={cn("w-max max-w-none", adaptiveTabsHeight, className)}
        onFocus={(event) => {
          onFocus?.(event);
          if (!event.defaultPrevented && event.target instanceof HTMLElement && event.target.getAttribute("role") === "tab") {
            event.target.scrollIntoView?.({ block: "nearest", inline: "nearest" });
            const scroller = event.currentTarget.parentElement;
            if (scroller && scroller.scrollWidth > scroller.clientWidth) {
              const tabBox = event.target.getBoundingClientRect();
              const railBox = scroller.getBoundingClientRect();
              const inset = 4;
              if (tabBox.left < railBox.left + inset) {
                scroller.scrollLeft -= Math.ceil(railBox.left + inset - tabBox.left);
              } else if (tabBox.right > railBox.right - inset) {
                scroller.scrollLeft += Math.ceil(tabBox.right - (railBox.right - inset));
              }
            }
          }
        }}
      />
    </div>
  );
}
