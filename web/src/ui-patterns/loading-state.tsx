import { Tabs, TabsTrigger } from "@/components/ui/tabs";
import { platformSettingsPageClass, PlatformSettingsTabList } from "./platform-settings-navigation";
import { ScrollableTabsList } from "./scrollable-tabs-list";
import { Skeleton } from "@/components/ui/skeleton";
import { cn } from "@/lib/utils";
import { WorkspaceFrame } from "./workspace-frame";
export type LoadingLayout =
  | "table"
  | "cards"
  | "form"
  | "settings"
  | "field"
  | "subscriptions"
  | "summary"
  | "overview"
  | "inbox";
const pageTitles: Record<string, string> = {
  overview: "概览",
  subscriptions: "我的订阅",
  profiles: "我的订阅",
  outputs: "我的订阅",
  sources: "订阅来源",
  collections: "节点集合",
  resources: "规则资源",
  templates: "模板与预设",
  inbox: "消息",
  "account-security": "账号安全",
  "published-routes": "线路",
  routes: "转发路径",
  servers: "服务器",
  fleet: "执行任务",
  users: "用户",
  services: "服务方案",
  activity: "变更记录",
  settings: "平台设置",
  nodes: "外部出站",
  "legacy-routes": "链路配置",
  notifications: "公告与通知",
};
function StaticPageTitle({ page }: { page: string }) {
  const title = pageTitles[page];
  if (!title) return null;
  return (
    <header aria-hidden="true" className="page-heading flex w-full flex-wrap items-center justify-between gap-4">
      <div className="min-w-0 flex-1 basis-48 space-y-1.5">
        <p className="text-xl font-semibold tracking-tight [overflow-wrap:anywhere] sm:text-2xl">{title}</p>
      </div>
    </header>
  );
}
/** Placeholders describe layout, never counts, health, or successful reads. */
function ContentSkeleton({ layout }: { layout: LoadingLayout }) {
  if (layout === "settings")
    return (
      <div className="settings-skeleton space-y-6">
        {[0, 1].map((group) => (
          <div key={group} className="@container/settings overflow-hidden rounded-lg border bg-card">
            <div className="px-5 py-5 sm:px-6"><Skeleton className="h-6 w-24" /></div>
            <div className="divide-y border-t">
              {[0, 1].map((row) => (
                <div
                  key={row}
                  className="grid gap-3 px-4 py-4 @min-[40rem]/settings:grid-cols-[10rem_minmax(0,1fr)] @min-[40rem]/settings:gap-x-5 sm:px-5"
                >
                  <Skeleton className="h-6 w-24" />
                  <div className="space-y-2">
                    <Skeleton className="h-6 w-40 max-w-full" />
                    {row > 0 && <Skeleton className="h-4 w-3/4" />}
                  </div>
                </div>
              ))}
            </div>
          </div>
        ))}
      </div>
    );
  if (layout === "field")
    return (
      <div className="space-y-2">
        <Skeleton className="h-4 w-24" />
        <Skeleton className="h-11 w-full" />
      </div>
    );
  if (layout === "form")
    return (
      <div className="max-w-3xl space-y-6 rounded-lg border bg-card p-4 sm:p-6 [[data-slot=card]_&]:rounded-none [[data-slot=card]_&]:border-0 [[data-slot=card]_&]:bg-transparent [[data-slot=card-content]_&]:p-0">
        <div className="space-y-2">
          <Skeleton className="h-5 w-36" />
          <Skeleton className="h-4 w-3/4" />
        </div>
        <div className="grid gap-5 sm:grid-cols-2">
          {[0, 1, 2, 3].map((item) => (
            <div key={item} className="space-y-2">
              <Skeleton className="h-4 w-24" />
              <Skeleton className="h-9 w-full" />
            </div>
          ))}
        </div>
        <Skeleton className="h-9 w-24" />
      </div>
    );
  if (layout === "summary")
    return (
      <div className="space-y-4 rounded-lg border bg-card p-4 [[data-slot=card]_&]:rounded-none [[data-slot=card]_&]:border-0 [[data-slot=card]_&]:bg-transparent [[data-slot=card-content]_&]:p-0">
        <Skeleton className="h-5 w-32" />
        <div className="flex flex-wrap items-end justify-between gap-4">
          <Skeleton className="h-8 w-32" />
          <Skeleton className="h-5 w-56 max-w-full" />
        </div>
        <Skeleton className="h-2 w-full" />
        <Skeleton className="h-8 w-40" />
      </div>
    );
  if (layout === "subscriptions")
    return (
      <div className="overflow-hidden rounded-lg border bg-card">
        <div className="flex items-center justify-between gap-4 border-b p-4 sm:px-5">
          <div className="min-w-0 flex-1 space-y-2">
            <Skeleton className="h-5 w-40 max-w-full" />
            <Skeleton className="h-4 w-56 max-w-full" />
          </div>
          <Skeleton className="h-9 w-24 shrink-0" />
        </div>
        {[0, 1].map((row) => (
          <div
            key={row}
            className="flex flex-wrap items-center justify-between gap-4 border-b p-4 sm:px-5"
          >
            <div className="min-w-0 flex-1 space-y-2">
              <Skeleton className="h-5 w-48 max-w-full" />
              <Skeleton className="h-4 w-32" />
            </div>
            <Skeleton className="h-9 w-24" />
          </div>
        ))}
        <div className="flex justify-end px-4 py-2">
          <Skeleton className="h-8 w-36" />
        </div>
      </div>
    );
  if (layout === "overview")
    return (
      <div className="@container/overview-skeleton space-y-6">
        <div className="grid gap-6 @min-[52rem]/overview-skeleton:grid-cols-3">
          <div className="space-y-5 rounded-lg border bg-card p-5 @min-[52rem]/overview-skeleton:col-span-2 sm:p-6">
            <Skeleton className="h-4 w-28" />
            <div className="flex flex-wrap items-end justify-between gap-4">
              <Skeleton className="h-12 w-40" />
              <Skeleton className="h-5 w-28" />
            </div>
            <Skeleton className="h-2.5 w-full" />
            <div className="grid grid-cols-2 gap-4 border-t pt-4 sm:grid-cols-4">
              {[0, 1, 2, 3].map((item) => (
                <div key={item} className="space-y-2">
                  <Skeleton className="h-3 w-16" />
                  <Skeleton className="h-5 w-24" />
                </div>
              ))}
            </div>
          </div>
          <div className="space-y-4 rounded-lg border bg-card p-5 sm:p-6">
            <Skeleton className="h-4 w-24" />
            <Skeleton className="h-10 w-32" />
            <Skeleton className="h-2 w-full" />
            <div className="space-y-2.5 pt-2">
              <Skeleton className="h-11 w-full" />
              <Skeleton className="h-11 w-full" />
            </div>
          </div>
        </div>
        <div className="grid gap-6 @min-[52rem]/overview-skeleton:grid-cols-3">
          <div className="space-y-3 rounded-lg border bg-card p-5 @min-[52rem]/overview-skeleton:col-span-2 sm:p-6">
            <Skeleton className="h-5 w-32" />
            {[0, 1, 2].map((row) => (
              <div key={row} className="flex items-center justify-between gap-4 border-t pt-3">
                <Skeleton className="h-4 w-1/3" />
                <Skeleton className="h-3 w-1/4" />
                <Skeleton className="h-8 w-20" />
              </div>
            ))}
          </div>
          <div className="space-y-3 rounded-lg border bg-card p-5 sm:p-6">
            <Skeleton className="h-5 w-24" />
            <Skeleton className="h-4 w-full" />
            <Skeleton className="h-3 w-3/4" />
            <Skeleton className="h-3 w-2/3" />
          </div>
        </div>
      </div>
    );
  if (layout === "inbox")
    return (
      <div className="space-y-4">
        <div className="flex flex-wrap items-center gap-3">
          <Skeleton className="h-9 w-64 max-w-full" />
          <Skeleton className="h-9 w-36" />
        </div>
        <div className="divide-y overflow-hidden rounded-lg border bg-card">
          {[0, 1, 2, 3].map((row) => (
            <div key={row} className="flex items-start gap-3 p-4">
              <Skeleton className="mt-1.5 size-2 shrink-0 rounded-full" />
              <div className="min-w-0 flex-1 space-y-2">
                <div className="flex items-center gap-2">
                  <Skeleton className="h-4 w-12" />
                  <Skeleton className="h-4 w-48 max-w-full" />
                </div>
                <Skeleton className="h-3.5 w-5/6" />
              </div>
              <Skeleton className="h-4 w-24 shrink-0" />
            </div>
          ))}
        </div>
      </div>
    );
  if (layout === "cards")
    return (
      <div className="grid gap-4 lg:grid-cols-2">
        {[0, 1].map((card) => (
          <div key={card} className="space-y-5 rounded-lg border bg-card p-4">
            <div className="flex items-center gap-3">
              <Skeleton className="size-9 shrink-0" />
              <Skeleton className="h-5 w-40" />
            </div>
            <Skeleton className="h-4 w-3/4" />
            <Skeleton className="h-4 w-1/2" />
            <div className="flex gap-2 border-t pt-4">
              <Skeleton className="h-8 w-24" />
              <Skeleton className="h-8 w-24" />
            </div>
          </div>
        ))}
      </div>
    );
  return (
    <div className="overflow-hidden rounded-lg border bg-card [[data-slot=card]_&]:rounded-none [[data-slot=card]_&]:border-0 [[data-slot=card]_&]:bg-transparent">
      <div className="flex h-10 items-center gap-6 border-b bg-muted/40 px-4">
        <Skeleton className="h-3 w-32" />
        <Skeleton className="ml-auto h-3 w-24" />
      </div>
      {[0, 1, 2, 3, 4].map((row) => (
        <div
          key={row}
          className="grid min-h-16 grid-cols-[minmax(0,1fr)_auto] items-center gap-6 border-b px-4 py-3 last:border-b-0 sm:grid-cols-[minmax(0,2fr)_minmax(0,1fr)_auto]"
        >
          <div className="space-y-2">
            <Skeleton className={row % 2 ? "h-4 w-2/3" : "h-4 w-1/2"} />
            <Skeleton className="h-3 w-1/3" />
          </div>
          <Skeleton className="hidden h-4 w-3/4 sm:block" />
          <Skeleton className="h-7 w-16" />
        </div>
      ))}
    </div>
  );
}
export function LoadingState({
  layout = "table",
  label = "正在加载",
  className,
}: {
  layout?: LoadingLayout;
  label?: string;
  className?: string;
}) {
  return (
    <div
      role="status"
      aria-label={label}
      aria-busy="true"
      className={cn("min-w-0", className)}
    >
      <span className="sr-only">{label}</span>
      <div aria-hidden="true">
        <ContentSkeleton layout={layout} />
      </div>
    </div>
  );
}
export function PageSkeleton({ page }: { page: string }) {
  const layout: LoadingLayout = [
    "subscriptions",
    "profiles",
    "outputs",
  ].includes(page)
    ? "subscriptions"
    : page === "overview"
      ? "overview"
      : page === "inbox"
        ? "inbox"
        : page === "settings"
          ? "settings"
          : page === "servers"
            ? "cards"
            : "table";
  if (page === "account-security") {
    return (
      <div role="status" aria-label="正在打开页面" aria-busy="true" className="mx-auto w-full min-w-0 max-w-[96rem] space-y-6">
        <span className="sr-only">正在打开页面</span>
        <StaticPageTitle page={page} />
        <div aria-hidden="true" className="max-w-4xl"><ContentSkeleton layout="settings" /></div>
      </div>
    );
  }
  if (page === "settings") {
    return (
      <div role="status" aria-label="正在打开页面" aria-busy="true" className={platformSettingsPageClass}>
        <span className="sr-only">正在打开页面</span>
        <StaticPageTitle page={page} />
        <div aria-hidden="true"><Tabs defaultValue="basic"><PlatformSettingsTabList disabled /></Tabs></div>
        <div aria-hidden="true" className="max-w-4xl"><ContentSkeleton layout="settings" /></div>
      </div>
    );
  }
  if (["subscriptions", "profiles", "outputs"].includes(page)) {
    return (
      <div role="status" aria-label="正在打开页面" aria-busy="true">
        <span className="sr-only">正在打开页面</span>
        <WorkspaceFrame
          contained={page === "profiles" || page === "outputs"}
          contentKind="list"
          contextKind="data"
          header={<StaticPageTitle page={page} />}
        >
          <div aria-hidden="true">
            <ContentSkeleton layout={layout} />
          </div>
        </WorkspaceFrame>
      </div>
    );
  }
  return (
    <div
      role="status"
      aria-label="正在打开页面"
      aria-busy="true"
      className="space-y-6"
    >
      <span className="sr-only">正在打开页面</span>
      <StaticPageTitle page={page} />
      {page === "servers" && (
        <div aria-hidden="true" className="border-b">
          <Tabs defaultValue="hosts" className="w-full gap-6">
            <ScrollableTabsList variant="line" className="gap-5 px-0">
              <TabsTrigger value="hosts" disabled>服务器</TabsTrigger>
              <TabsTrigger value="core-instances" disabled>核心实例</TabsTrigger>
              <TabsTrigger value="managed-endpoints" disabled>监听端点</TabsTrigger>
            </ScrollableTabsList>
          </Tabs>
        </div>
      )}
      {page === "templates" && (
        <div aria-hidden="true" className="border-b">
          <Tabs defaultValue="library" className="w-full gap-5">
            <ScrollableTabsList variant="line" className="gap-5 px-0">
              <TabsTrigger value="library" disabled>模板库</TabsTrigger>
              <TabsTrigger value="mine" disabled>我的引用</TabsTrigger>
            </ScrollableTabsList>
          </Tabs>
        </div>
      )}
      <div aria-hidden="true">
        <ContentSkeleton layout={layout} />
      </div>
    </div>
  );
}
