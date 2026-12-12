import type { ReactNode, ComponentProps } from "react";
import { CircleAlert, CircleCheck, Info, TriangleAlert } from "lucide-react";
import {
  Alert,
  AlertDescription,
  AlertTitle,
  AlertAction,
} from "@/components/ui/alert";
import { cn } from "@/lib/utils";

const icons = {
  info: Info,
  success: CircleCheck,
  warning: TriangleAlert,
  error: CircleAlert,
};
export function Notice({
  tone = "info",
  title,
  children,
  action,
  className,
  ...props
}: Omit<ComponentProps<typeof Alert>, "title"> & {
  tone?: keyof typeof icons;
  title?: ReactNode;
  children?: ReactNode;
  action?: ReactNode;
  className?: string;
}) {
  const Icon = icons[tone];
  const toneClasses: Record<keyof typeof icons, string> = {
    info: "border-info/25 bg-info/[0.04] [&>svg]:text-info dark:bg-info/[0.08]",
    success: "border-success/25 bg-success/[0.04] [&>svg]:text-success dark:bg-success/[0.08]",
    warning:
      "border-warning/30 bg-warning/[0.06] [&>svg]:text-warning dark:bg-warning/[0.1]",
    error:
      "motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-top-1 motion-safe:duration-200",
  };
  return (
    <Alert
      {...props}
      variant={tone === "error" ? "destructive" : "default"}
      className={cn(
        "min-w-0 gap-x-2.5 gap-y-1.5 px-3.5 py-3 has-data-[slot=alert-action]:pr-3.5",
        toneClasses[tone],
        className,
      )}
    >
      <Icon aria-hidden="true" />
      {title && <AlertTitle className="min-w-0 leading-snug [overflow-wrap:anywhere]">{title}</AlertTitle>}
      {children && (
        <AlertDescription className="min-w-0 space-y-1.5 leading-relaxed [overflow-wrap:anywhere] [&_p]:leading-relaxed [&_ul]:list-disc [&_ul]:space-y-1 [&_ul]:pl-4">
          {children}
        </AlertDescription>
      )}
      {action && (
        <AlertAction className="static col-start-2 mt-3 flex flex-wrap items-center gap-2">
          {action}
        </AlertAction>
      )}
    </Alert>
  );
}
