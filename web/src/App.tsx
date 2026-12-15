import { useBranding, BrandLogo } from "./branding";
import { useTheme } from "next-themes";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Command,
  CommandEmpty,
  CommandGroup,
  CommandInput,
  CommandItem,
  CommandList,
  CommandSeparator,
  CommandShortcut,
} from "@/components/ui/command";
import { InputOTP, InputOTPGroup, InputOTPSlot } from "@/components/ui/input-otp";
import { randomUUID } from "./random-id";
import { ThemePreference } from "@/ui-patterns/theme-preference";
import { RouteContent } from "@/ui-patterns/route-content";
import { PasswordInput } from "@/ui-patterns/password-input";
import {
  SidebarProvider,
  Sidebar,
  SidebarContent,
  SidebarHeader,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupLabel,
  SidebarGroupContent,
  SidebarMenu,
  SidebarMenuItem,
  SidebarMenuButton,
} from "@/components/ui/sidebar";
import {
  DropdownMenu,
  DropdownMenuTrigger,
  DropdownMenuContent,
  DropdownMenuItem,
} from "@/components/ui/dropdown-menu";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import { TaskSheet } from "@/ui-patterns/task-overlays";
import { Spinner } from "@/components/ui/spinner";
import { cn } from "@/lib/utils";
import {
  ArrowRight as ArrowRightOutlined,
  Bell as BellOutlined,
  BookOpen as BookOutlined,
  ChevronDown,
  Compass as CompassOutlined,
  FileCode2,
  Folder as FolderOutlined,
  Globe,
  History,
  Layers,
  LayoutDashboard,
  Link as LinkOutlined,
  LogOut as LogoutOutlined,
  Megaphone,
  Menu as MenuOutlined,
  Package,
  Search,
  Server as CloudServerOutlined,
  Settings as SettingOutlined,
  ShieldCheck,
  Users as TeamOutlined,
  Workflow as ApartmentOutlined,
  Zap as ThunderboltOutlined,
} from "lucide-react";
import { Input } from "@/components/ui/input";
import { useForm, useWatch, AppField, AppForm } from "@/ui-patterns/form";
import { Notice } from "@/ui-patterns/notice";
import { ActionButton } from "@/ui-patterns/actions";
import { useConfirm } from "@/ui-patterns/confirmations";
import { usePublicationRequest } from "./usePublicationRequest";
import type { SourceProfileEntry } from "./Subscriptions";
import {
  createWorkspaceHistory,
  currentWorkspaceHistoryState,
  type WorkspaceHistory,
} from "./workspace-history";
import {
  SubscriptionContextProvider,
  WorkspaceHistoryContext,
} from "./SubscriptionContext";
import {
  beginNavigationReview,
  getNavigationWarning,
  hasNavigationWarning,
  hasUnsavedChanges,
} from "./navigation";
import {
  Suspense,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { lazyPage, PageBoundary } from "./PageBoundary";
import { SessionBoundary, useSessionAccess } from "./SessionBoundary";
import { APIError, loginWithToken, post, setToken } from "./api";
import type { Session } from "./types";
import type { SourceAcceptanceReceipt } from "./SourceUpdateContinuation";
import { ErrorNotice } from "./components";
import { PageSkeleton } from "./ui-patterns/loading-state";
import { SubscriptionPageLoader as SubscriptionsPage } from "./SubscriptionPageLoader";
const AccountMFA = lazyPage(() =>
  import("./Security").then((m) => ({ default: m.SecuritySettings })),
);
const AccountSecurityPage = lazyPage(() =>
  import("./AccountSecurity").then((m) => ({ default: m.AccountSecurityPage })),
);
const SourcesPage = lazyPage(() =>
  import("./Sources").then((m) => ({ default: m.SourcesPage })),
);
const CollectionsPage = lazyPage(() =>
  import("./Sources").then((m) => ({ default: m.CollectionsPage })),
);
const ResourcesPage = lazyPage(() =>
  import("./Sources").then((m) => ({ default: m.ResourcesPage })),
);
const AdminPage = lazyPage(() =>
  import("./Admin").then((m) => ({ default: m.AdminPage })),
);
const UsersPage = lazyPage(() =>
  import("./UsersManagement").then((m) => ({ default: m.UsersPage })),
);
const ServersPage = lazyPage(() =>
  import("./Infrastructure").then((m) => ({ default: m.ServersPage })),
);
const ServerRoutesPage = lazyPage(() =>
  import("./ServerRoutes").then((m) => ({ default: m.ServerRoutesPage })),
);
const RoutesPage = lazyPage(() =>
  import("./ForwardingPaths").then((m) => ({ default: m.ForwardingPathsPage })),
);
const TemplatesPage = lazyPage(() =>
  import("./Templates").then((m) => ({ default: m.TemplatesPage })),
);
const InboxPage = lazyPage(() =>
  import("./Notifications").then((m) => ({ default: m.InboxPage })),
);
const NotificationsAdminPage = lazyPage(() =>
  import("./Notifications").then((m) => ({
    default: m.NotificationsAdminPage,
  })),
);
const FleetPage = lazyPage(() =>
  import("./Fleet").then((m) => ({ default: m.FleetPage })),
);
const OverviewPage = lazyPage(() => import("./OverviewPage").then(m => ({ default: m.OverviewPage })));
export type Page =
  | "overview"
  | "account-security"
  | "fleet"
  | "published-routes"
  | "notifications"
  | "inbox"
  | "templates"
  | "subscriptions"
  | "profiles"
  | "sources"
  | "collections"
  | "resources"
  | "outputs"
  | "routes"
  | "nodes"
  | "users"
  | "services"
  | "activity"
  | "settings"
  | "servers"
  | "legacy-routes";
const personal = [
  { id: "overview", label: "概览", icon: <LayoutDashboard aria-hidden="true" /> },
  {
    id: "account-security",
    label: "账号安全",
    icon: <ShieldCheck aria-hidden="true" />,
  },
  {
    id: "subscriptions",
    label: "我的订阅",
    icon: <Layers aria-hidden="true" />,
  },
  {
    id: "sources",
    label: "订阅来源",
    icon: <LinkOutlined aria-hidden="true" />,
  },
  {
    id: "collections",
    label: "节点集合",
    icon: <FolderOutlined aria-hidden="true" />,
  },
  {
    id: "resources",
    label: "规则资源",
    icon: <FileCode2 aria-hidden="true" />,
  },
  {
    id: "templates",
    label: "模板与预设",
    icon: <BookOutlined aria-hidden="true" />,
  },
  { id: "inbox", label: "消息", icon: <BellOutlined aria-hidden="true" /> },
];
const admin = [
  {
    id: "published-routes",
    label: "线路",
    icon: <CompassOutlined aria-hidden="true" />,
  },
  {
    id: "servers",
    label: "服务器",
    icon: <CloudServerOutlined aria-hidden="true" />,
  },
  {
    id: "fleet",
    label: "执行任务",
    icon: <ThunderboltOutlined aria-hidden="true" />,
  },
  { id: "users", label: "用户管理", icon: <TeamOutlined aria-hidden="true" /> },
  {
    id: "services",
    label: "服务方案",
    icon: <Package aria-hidden="true" />,
  },
  {
    id: "activity",
    label: "变更记录",
    icon: <History aria-hidden="true" />,
  },
  {
    id: "settings",
    label: "平台设置",
    icon: <SettingOutlined aria-hidden="true" />,
  },
  { id: "nodes", label: "外部出站", icon: <Globe aria-hidden="true" /> },
  {
    id: "legacy-routes",
    label: "链路配置",
    icon: <ApartmentOutlined aria-hidden="true" />,
  },
  {
    id: "notifications",
    label: "公告与通知",
    icon: <Megaphone aria-hidden="true" />,
  },
];
const navigationGroups: {
  label: string;
  pages: Page[];
  adminOnly?: boolean;
  discoverable?: boolean;
}[] = [
  {
    label: "订阅与分流",
    pages: ["overview", "subscriptions", "resources", "sources", "collections", "templates"],
    discoverable: true,
  },
  {
    label: "节点与线路",
    pages: ["servers", "published-routes", "fleet", "nodes"],
    discoverable: true,
    adminOnly: true,
  },
  {
    label: "系统管理",
    pages: ["users", "services", "settings", "notifications", "activity"],
    discoverable: true,
    adminOnly: true,
  },
  {
    label: "历史兼容",
    pages: ["legacy-routes"],
    discoverable: false,
    adminOnly: true,
  },
];
const quickJumpKeywords: Partial<Record<Page, string[]>> = {
  overview: ["overview", "首页", "概览", "额度", "用量", "在线设备", "ip"],
  subscriptions: [
    "subscriptions",
    "profiles",
    "outputs",
    "我的订阅",
    "获取订阅",
    "分流配置",
    "策略组",
    "规则",
    "clash",
    "mihomo",
    "sing-box",
    "xray",
    "wireguard",
    "openvpn",
    "tun",
    "dns",
    "二维码",
  ],
  sources: ["sources", "订阅来源", "导入", "链接", "url", "机场"],
  collections: ["collections", "节点集合", "筛选", "重命名", "去重", "聚合"],
  resources: ["resources", "规则资源", "geosite", "geoip", "ruleset", "分流规则集"],
  templates: ["templates", "模板与预设", "官方模板", "预设"],
  inbox: ["inbox", "消息", "公告", "通知", "收件箱"],
  "account-security": [
    "account-security",
    "账号安全",
    "密码",
    "totp",
    "两步验证",
    "mfa",
    "会话",
  ],
  "published-routes": [
    "published-routes",
    "routes",
    "线路",
    "公开线路",
    "中转",
    "直连",
    "用户入口",
    "对外端口",
  ],
  servers: [
    "servers",
    "服务器",
    "主机",
    "核心",
    "监听端点",
    "vless",
    "vmess",
    "trojan",
    "hysteria",
    "reality",
    "tls",
  ],
  fleet: ["fleet", "执行任务", "节点状态", "agent", "健康", "发布进度"],
  users: ["users", "用户管理", "用户", "邀请", "账号", "授权", "续期", "用户组", "删除账号"],
  services: [
    "services",
    "服务方案",
    "套餐",
    "倍率",
    "流量额度",
    "限速",
    "设备上限",
  ],
  activity: ["activity", "变更记录", "审计", "日志", "历史"],
  settings: [
    "settings",
    "平台设置",
    "品牌",
    "订阅域名",
    "备份",
    "恢复",
    "oidc",
    "单点登录",
    "ip库",
    "校准",
  ],
  nodes: ["nodes", "外部出站", "连接端点", "旧端点"],
  "legacy-routes": ["legacy-routes", "链路配置", "连接诊断"],
  notifications: ["notifications", "公告与通知", "webhook", "smtp", "邮件", "渠道"],
};
function initialPage(): Page {
  const name = location.hash.slice(1).split("?")[0];
  return name === "profiles" ||
    name === "outputs" ||
    name === "routes" ||
    [...personal, ...admin].some((i) => i.id === name)
    ? (name as Page)
    : "overview";
}
// One-shot draft requests are not subscription inventory scopes or browser-stored drafts.
function subscriptionInventoryHash(hash: string) {
  const [page, search] = hash.split("?");
  const params = new URLSearchParams(search);
  params.delete("sourceDraft");
  return `${page}${params.size ? `?${params}` : ""}`;
}
// Exit animation retains the DOM briefly; closed links must stop being interactive immediately.
const SIDEBAR_GROUP_STORAGE_PREFIX = "routeweaver.sidebar-group.v1:";

export function SidebarNavigationGroup({
  defaultOpen,
  label,
  storageKey,
  children,
}: {
  defaultOpen: boolean;
  label: string;
  storageKey?: string;
  children: ReactNode;
}) {
  const key = `${SIDEBAR_GROUP_STORAGE_PREFIX}${storageKey ?? label}`;
  const [open, setOpen] = useState(() => {
    try {
      const saved = window.localStorage.getItem(key);
      if (saved === "1") return true;
      if (saved === "0") return false;
    } catch {
      /* Ignore storage restrictions. */
    }
    return defaultOpen;
  });
  const triggerRef = useRef<HTMLButtonElement>(null);
  const contentRef = useRef<HTMLDivElement>(null);
  return (
    <Collapsible
      open={open}
      onOpenChange={(nextOpen) => {
        // Only recover focus owned by this group, never a newer destination elsewhere.
        if (!nextOpen && contentRef.current?.contains(document.activeElement)) {
          triggerRef.current?.focus();
        }
        setOpen(nextOpen);
        try {
          window.localStorage.setItem(key, nextOpen ? "1" : "0");
        } catch {
          /* Ignore storage restrictions. */
        }
      }}
      className="group/collapsible"
    >
      <CollapsibleTrigger asChild>
        <SidebarGroupLabel asChild>
          <button
            ref={triggerRef}
            className="w-full cursor-pointer text-xs font-medium"
          >
            {label}
            <ChevronDown
              className="ml-auto size-4 transition-transform group-data-[state=closed]/collapsible:-rotate-90 motion-reduce:transition-none"
              aria-hidden="true"
            />
          </button>
        </SidebarGroupLabel>
      </CollapsibleTrigger>
      <CollapsibleContent ref={contentRef} inert={!open} aria-hidden={!open}>
        <SidebarGroupContent>{children}</SidebarGroupContent>
      </CollapsibleContent>
    </Collapsible>
  );
}

export default function App() {
  return (
    <SessionBoundary login={(props) => <Login {...props} />}>
      <Workspace />
    </SessionBoundary>
  );
}
function Workspace() {
  const confirm = useConfirm();
  const { lifecycle, snapshot } = useSessionAccess();
  const session = snapshot.session!;
  const publicationRequests = usePublicationRequest(lifecycle, snapshot);
  // Only this authenticated browser session may retain source acceptance evidence.
  // CSRF identity is compared in memory; it is never part of a receipt or a URL.
  const receiptScope = session
    ? `${session.user.id}:${session.csrfToken}`
    : null;
  const receiptScopeRef = useRef(receiptScope);
  const [sourceReceipts, setSourceReceipts] = useState<{
    scope: string | null;
    values: Record<string, SourceAcceptanceReceipt>;
  }>({ scope: receiptScope, values: {} });
  useLayoutEffect(() => {
    receiptScopeRef.current = receiptScope;
    setSourceReceipts((current) =>
      current.scope === receiptScope
        ? current
        : { scope: receiptScope, values: {} },
    );
  }, [receiptScope]);
  const retainSourceAcceptance = (receipt: SourceAcceptanceReceipt) => {
    if (!receiptScope || receiptScopeRef.current !== receiptScope) return;
    setSourceReceipts((current) => ({
      scope: receiptScope,
      values: {
        ...(current.scope === receiptScope ? current.values : {}),
        [receipt.sourceId]: receipt,
      },
    }));
  };
  const [requestedPage, setPage] = useState<Page>(initialPage);
  const passwordRequired = !!session.user.passwordChangeRequired;
  const page = passwordRequired ? "account-security" : requestedPage;
  const sourceProfileRequest = useRef<{
    entry: SourceProfileEntry;
    scope: string | null;
  } | null>(null);
  const [sourceSubscriptionSetup, setSourceSubscriptionSetup] = useState(false);
  const [sourceProfileEntry, setSourceProfileEntry] =
    useState<SourceProfileEntry | null>(null);
  useLayoutEffect(() => {
    if (sourceProfileRequest.current?.scope !== receiptScope) {
      sourceProfileRequest.current = null;
      setSourceProfileEntry(null);
      setSourceSubscriptionSetup(false);
    }
  }, [receiptScope]);
  const [discardGeneration, setDiscardGeneration] = useState(0);
  const workspaceHistory = useRef<WorkspaceHistory | null>(null);
  const lastSubscriptionHash = useRef(
    ["subscriptions", "profiles", "outputs"].includes(
      location.hash.slice(1).split("?")[0],
    )
      ? subscriptionInventoryHash(location.hash)
      : "#subscriptions",
  );
  const [mobileOpen, setMobileOpen] = useState(false);
  const [quickJumpOpen, setQuickJumpOpen] = useState(false);
  const { theme = "system", setTheme } = useTheme();
  const mobileMenuTrigger = useRef<HTMLButtonElement>(null);
  const mobilePanel = useRef<HTMLDivElement>(null);
  const mobileOpenRef = useRef(false);
  const mobileCycle = useRef(0);
  const mobileReview = useRef<{
    panel: HTMLElement | null;
  } | null>(null);
  const mobileCloseIntent = useRef<{
    target: "trigger" | "main";
    hash: string;
    cycle: number;
    generation: number;
    accountEpoch: number;
    panel: HTMLElement | null;
    review: {
      panel: HTMLElement | null;
    } | null;
    closed: boolean;
  } | null>(null);
  const finishMobileFocus = () => {
    const intent = mobileCloseIntent.current;
    if (
      !intent?.closed ||
      (intent.review && mobileReview.current === intent.review)
    )
      return;
    mobileCloseIntent.current = null;
    const current = lifecycle.getSnapshot();
    if (
      mobileOpenRef.current ||
      intent.cycle !== mobileCycle.current ||
      !window.matchMedia("(max-width: 1023px)").matches ||
      current.phase !== "active" ||
      current.concealed ||
      current.generation !== intent.generation ||
      current.accountEpoch !== intent.accountEpoch ||
      location.hash !== intent.hash
    )
      return;
    const focused = document.activeElement;
    if (
      focused !== document.body &&
      !intent.panel?.contains(focused) &&
      !intent.review?.panel?.contains(focused)
    )
      return;
    // A newly opened editor owns focus even before its autofocus has run.
    if (
      [...document.querySelectorAll<HTMLElement>('[role="dialog"]')].some(
        (dialog) =>
          dialog !== intent.panel &&
          dialog !== intent.review?.panel &&
          !intent.panel?.contains(dialog) &&
          dialog.getClientRects().length > 0 &&
          !dialog.closest('[hidden], [inert], [aria-hidden="true"]') &&
          getComputedStyle(dialog).visibility !== "hidden",
      )
    )
      return;
    const target =
      intent.target === "main"
        ? document.getElementById("main")
        : mobileMenuTrigger.current;
    if (target?.isConnected && !target.closest('[inert], [aria-hidden="true"]'))
      target.focus({ preventScroll: intent.target === "trigger" });
  };
  const closeMobileNavigation = (
    target: "trigger" | "main",
    hash = location.hash,
  ) => {
    if (!mobileOpenRef.current) return;
    mobileOpenRef.current = false;
    const current = lifecycle.getSnapshot();
    mobileCloseIntent.current = {
      target,
      hash,
      cycle: mobileCycle.current,
      generation: current.generation,
      accountEpoch: current.accountEpoch,
      panel:
        mobilePanel.current?.closest<HTMLElement>("[data-task-overlay]") ||
        mobilePanel.current,
      review: mobileReview.current,
      closed: false,
    };
    setMobileOpen(false);
  };
  const [narrow, setNarrow] = useState(
    () => window.matchMedia("(max-width: 1023px)").matches,
  );
  useEffect(() => {
    const media = window.matchMedia("(max-width: 1023px)");
    const update = () => {
      setNarrow(media.matches);
      if (!media.matches) {
        mobileOpenRef.current = false;
        mobileCloseIntent.current = null;
        mobileCycle.current++;
        setMobileOpen(false);
      }
    };
    media.addEventListener("change", update);
    return () => media.removeEventListener("change", update);
  }, []);
  const [authError, setAuthError] = useState<Error | null>(null);
  const isAdmin = session?.user.role === "admin";
  const adminMode = page === "routes" || admin.some((i) => i.id === page);
  const [workspaceSegment, setWorkspaceSegment] = useState<"personal" | "admin">(
    () => (adminMode ? "admin" : "personal"),
  );
  useEffect(() => {
    if (!isAdmin) return;
    setWorkspaceSegment(adminMode ? "admin" : "personal");
  }, [isAdmin, adminMode]);
  const isMac =
    typeof navigator !== "undefined" &&
    /Mac|iPhone|iPad|iPod/i.test(navigator.platform || navigator.userAgent);
  useEffect(() => {
    if (passwordRequired || snapshot.concealed || snapshot.phase !== "active")
      setQuickJumpOpen(false);
  }, [passwordRequired, snapshot.concealed, snapshot.phase]);
  useEffect(() => {
    if (passwordRequired || snapshot.concealed || snapshot.phase !== "active")
      return;
    const onKeyDown = (event: KeyboardEvent) => {
      if (
        !(event.metaKey || event.ctrlKey) ||
        event.altKey ||
        event.shiftKey ||
        event.key.toLowerCase() !== "k"
      )
        return;
      if (quickJumpOpen) {
        event.preventDefault();
        setQuickJumpOpen(false);
        return;
      }
      if (
        [
          ...document.querySelectorAll<HTMLElement>(
            '[role="dialog"], [role="alertdialog"]',
          ),
        ].some(
          (dialog) =>
            !dialog.closest('[hidden], [inert], [aria-hidden="true"]') &&
            getComputedStyle(dialog).visibility !== "hidden",
        )
      )
        return;
      event.preventDefault();
      setQuickJumpOpen(true);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [passwordRequired, quickJumpOpen, snapshot.concealed, snapshot.phase]);
  const runQuickJump = (action: () => void) => {
    setQuickJumpOpen(false);
    action();
  };
  const subscriptionPage = (value: Page) =>
    ["subscriptions", "profiles", "outputs"].includes(value);
  const navigate = (next: Page) => {
    if (next === page) {
      closeMobileNavigation("trigger");
      return;
    }
    const scope = subscriptionPage(next)
      ? subscriptionInventoryHash(
          subscriptionPage(page) ? location.hash : lastSubscriptionHash.current,
        ).split("?")[1]
      : undefined;
    workspaceHistory.current?.navigate(`#${next}${scope ? `?${scope}` : ""}`);
  };
  const createProfileFromSource = (sourceId: string) => {
    if (
      lifecycle.getSnapshot().phase !== "active" ||
      receiptScopeRef.current !== receiptScope ||
      location.hash.split("?")[0] !== "#sources"
    )
      return;
    const entry = { token: randomUUID(), sourceId };
    sourceProfileRequest.current = { entry, scope: receiptScope };
    workspaceHistory.current?.navigate(
      `#subscriptions?sourceDraft=${entry.token}`,
    );
  };
  const createProfileFromCollection = (collectionId: string) => {
    if (
      lifecycle.getSnapshot().phase !== "active" ||
      receiptScopeRef.current !== receiptScope ||
      location.hash.split("?")[0] !== "#collections"
    )
      return;
    const entry = { token: randomUUID(), collectionId };
    sourceProfileRequest.current = { entry, scope: receiptScope };
    workspaceHistory.current?.navigate(
      `#subscriptions?sourceDraft=${entry.token}`,
    );
  };
  const quickSubscribeFromSource = (sourceId: string) => {
    if (
      lifecycle.getSnapshot().phase !== "active" ||
      receiptScopeRef.current !== receiptScope ||
      location.hash.split("?")[0] !== "#sources"
    )
      return;
    const entry = { token: randomUUID(), sourceId, quick: true };
    sourceProfileRequest.current = { entry, scope: receiptScope };
    workspaceHistory.current?.navigate(
      `#subscriptions?sourceDraft=${entry.token}`,
    );
  };
  const quickSubscribeFromCollection = (collectionId: string) => {
    if (
      lifecycle.getSnapshot().phase !== "active" ||
      receiptScopeRef.current !== receiptScope ||
      location.hash.split("?")[0] !== "#collections"
    )
      return;
    const entry = { token: randomUUID(), collectionId, quick: true };
    sourceProfileRequest.current = { entry, scope: receiptScope };
    workspaceHistory.current?.navigate(
      `#subscriptions?sourceDraft=${entry.token}`,
    );
  };
  const openQuickSubscription = () => {
    if (
      lifecycle.getSnapshot().phase !== "active" ||
      receiptScopeRef.current !== receiptScope
    )
      return;
    const entry = { token: randomUUID(), quick: true };
    sourceProfileRequest.current = { entry, scope: receiptScope };
    workspaceHistory.current?.navigate(
      `#subscriptions?sourceDraft=${entry.token}`,
    );
  };
  const consumeSourceProfileEntry = (token: string) => {
    if (sourceProfileRequest.current?.entry.token === token) {
      // Only the accepted, guarded handoff consumes this task context. Merely
      // requesting navigation (which may be declined) must not retire it.
      if (sourceProfileRequest.current.scope === receiptScope)
        setSourceSubscriptionSetup(false);
      sourceProfileRequest.current = null;
    }
    setSourceProfileEntry((current) =>
      current?.token === token ? null : current,
    );
  };
  const navigationGeneration = useRef(snapshot.generation);
  const navigationCallbacks = useRef({ confirm });
  navigationCallbacks.current = { confirm };
  useLayoutEffect(() => {
    const controller = createWorkspaceHistory({
      isDirty: hasUnsavedChanges,
      isActive: () => lifecycle.getSnapshot().phase === "active",
      confirm: (proceed, cancel, context) => {
        beginNavigationReview();
        const review = mobileOpenRef.current
          ? { panel: null as HTMLElement | null }
          : null;
        if (review) mobileReview.current = review;
        let navigationDescription: HTMLDivElement | null = null;
        const handle = navigationCallbacks.current.confirm({
          title: hasNavigationWarning() ? "离开当前页面？" : "放弃未保存的修改？",
          description: <div data-workspace-navigation-review ref={element => { if (element) navigationDescription = element; }}>{[
            getNavigationWarning(),
            context?.unowned
              ? "继续编辑会建立新的历史记录，并清除浏览器的前进记录。"
              : "",
          ].filter(Boolean).join(" ")}</div>,
          confirmLabel: hasNavigationWarning() ? "仍然离开" : "放弃修改并离开",
          cancelLabel: hasNavigationWarning() ? "留在当前页面" : "继续编辑",
          destructive: true,
          onConfirm: () => {
            navigationDescription?.setAttribute("data-navigation-outcome", "leave");
            proceed();
          },
          onCancel: () => {
            navigationDescription?.setAttribute("data-navigation-outcome", "stay");
            cancel();
          },
          contentProps: review
            ? {
                ref: (element: HTMLDivElement | null) => {
                  if (element) review.panel = element;
                },
              }
            : undefined,
          onClosed: () => {
            if (review && mobileReview.current === review) {
              mobileReview.current = null;
              finishMobileFocus();
            }
          },
        });
        return { destroy: handle.close };
      },
      accept: (hash, discarded) => {
        const next = initialPage();
        const token = new URLSearchParams(hash.split("?")[1]).get(
          "sourceDraft",
        );
        const pending = sourceProfileRequest.current;
        const entry =
          next === "subscriptions" &&
          pending?.entry.token === token &&
          pending.scope === receiptScopeRef.current
            ? pending.entry
            : null;
        setSourceProfileEntry(entry);
        if (!entry) sourceProfileRequest.current = null;
        if (subscriptionPage(next))
          lastSubscriptionHash.current = subscriptionInventoryHash(hash);
        setPage(next);
        if (discarded) setDiscardGeneration((generation) => generation + 1);
        closeMobileNavigation("main", hash);
        if (!subscriptionPage(next)) window.scrollTo({ top: 0 });
      },
    });
    workspaceHistory.current = controller;
    return () => {
      mobileCloseIntent.current = null;
      mobileReview.current = null;
      mobileOpenRef.current = false;
      mobileCycle.current++;
      controller.dispose();
      workspaceHistory.current = null;
    };
  }, [lifecycle]);
  useLayoutEffect(() => {
    if (
      snapshot.concealed ||
      navigationGeneration.current !== snapshot.generation
    ) {
      workspaceHistory.current?.suspend();
      navigationGeneration.current = snapshot.generation;
    }
    if (snapshot.phase === "active") workspaceHistory.current?.resume();
  }, [snapshot.phase, snapshot.concealed, snapshot.generation]);
  const logout = async () => {
    const ownerEpoch = snapshot.accountEpoch;
    try {
      await post("/auth/logout");
      if (lifecycle.forget()) {
        history.replaceState(
          currentWorkspaceHistoryState(),
          "",
          location.pathname,
        );
      }
    } catch (error) {
      setAuthError(error as Error);
      // A sent logout may have changed the cookie even if its result was
      // superseded. Never let an old 401 forget a newer account's workspace.
      await lifecycle.check();
      const current = lifecycle.getSnapshot();
      if (
        current.accountEpoch === ownerEpoch &&
        current.phase === "recovery" &&
        current.error instanceof APIError &&
        current.error.status === 401 &&
        lifecycle.forget()
      ) {
        history.replaceState(
          currentWorkspaceHistoryState(),
          "",
          location.pathname,
        );
      } else lifecycle.changed();
    }
  };
  const menu = passwordRequired
    ? personal.filter((item) => item.id === "account-security")
    : isAdmin
      ? [...personal, ...admin]
      : personal;
  const navigationPage = subscriptionPage(page)
    ? "subscriptions"
    : page === "routes"
      ? "published-routes"
      : page;
  const current = menu.find((item) => item.id === navigationPage);
  const allGroups = navigationGroups.filter(
    (group) => !passwordRequired && (!group.adminOnly || isAdmin),
  );
  const visibleGroups = isAdmin
    ? allGroups.filter((group) =>
        workspaceSegment === "admin" ? Boolean(group.adminOnly) : !group.adminOnly,
      )
    : allGroups;
  const currentGroup = allGroups.find((group) =>
    group.pages.includes(navigationPage),
  );
  const navButton = (id: Page) => {
    const item = menu.find((entry) => entry.id === id);
    if (!item) return null;
    return (
      <SidebarMenuItem key={id}>
        <SidebarMenuButton
          isActive={navigationPage === id}
          onClick={() => navigate(id)}
          aria-current={navigationPage === id ? "page" : undefined}
          className="nav-item h-9 data-[active=true]:font-medium data-[active=true]:[&>svg]:text-sidebar-accent-foreground [&>svg]:text-muted-foreground"
        >
          {item.icon}
          <span>{item.label}</span>
        </SidebarMenuButton>
      </SidebarMenuItem>
    );
  };
  const brand = useBranding();
  const sidebar = (
    <Sidebar
      collapsible="none"
      id="workspace-navigation"
      className={narrow ? "h-full w-full bg-sidebar" : "h-full w-64 bg-sidebar"}
    >
      <SidebarHeader className={narrow ? "h-14 justify-center border-b border-sidebar-border pl-4 pr-16" : "h-14 justify-center border-b border-sidebar-border px-4"}>
        <a
          className="flex items-center gap-2 rounded-md outline-none focus-visible:ring-2 focus-visible:ring-ring"
          href="#overview"
          aria-label={`${brand.name} 首页`}
          onClick={(event) => {
            event.preventDefault();
            navigate("overview");
          }}
        >
          <div className="flex size-7 items-center justify-center rounded-md bg-primary text-primary-foreground">
            <BrandLogo className="size-4" />
          </div>
          <span className="min-w-0 truncate font-semibold tracking-tight">{brand.name}</span>
        </a>
      </SidebarHeader>
      <SidebarContent>
        {isAdmin && !passwordRequired && (
          <div className="px-3 pt-3 pb-1">
            <div
              role="tablist"
              aria-label="工作空间切换"
              className="grid grid-cols-2 rounded-lg bg-muted p-1"
            >
              <button
                type="button"
                role="tab"
                aria-selected={workspaceSegment === "personal"}
                onClick={() => setWorkspaceSegment("personal")}
                className={cn(
                  "rounded-md px-2.5 py-1.5 text-xs font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring",
                  workspaceSegment === "personal"
                    ? "bg-background text-foreground shadow-xs"
                    : "text-muted-foreground hover:text-foreground",
                )}
              >
                个人空间
              </button>
              <button
                type="button"
                role="tab"
                aria-selected={workspaceSegment === "admin"}
                onClick={() => setWorkspaceSegment("admin")}
                className={cn(
                  "rounded-md px-2.5 py-1.5 text-xs font-medium transition-colors outline-none focus-visible:ring-2 focus-visible:ring-ring",
                  workspaceSegment === "admin"
                    ? "bg-background text-foreground shadow-xs"
                    : "text-muted-foreground hover:text-foreground",
                )}
              >
                平台管理
              </button>
            </div>
          </div>
        )}
        <nav aria-label="工作空间导航" className="space-y-0">
          {visibleGroups.map((group) => (
            <SidebarGroup key={group.label} className="py-1">
              <SidebarNavigationGroup
                defaultOpen={Boolean(
                  group.discoverable || group.pages.includes(navigationPage),
                )}
                key={group.label}
                label={group.label}
              >
                <SidebarMenu>{group.pages.map(navButton)}</SidebarMenu>
              </SidebarNavigationGroup>
            </SidebarGroup>
          ))}
          {(!isAdmin || passwordRequired || workspaceSegment === "personal") && (
            <SidebarGroup>
              <SidebarMenu>
                {navButton("inbox")}
                {navButton("account-security")}
              </SidebarMenu>
            </SidebarGroup>
          )}
        </nav>
      </SidebarContent>
      <SidebarFooter className="border-t p-2">
        <ThemePreference />
        <DropdownMenu>
          <DropdownMenuTrigger asChild>
            <SidebarMenuButton size="lg" className="h-14">
              <Avatar className="size-8 rounded-md">
                <AvatarFallback className="rounded-md bg-primary/10 font-medium text-primary">
                  {session.user.name.slice(0, 1)}
                </AvatarFallback>
              </Avatar>
              <span className="grid min-w-0 flex-1 text-left">
                <strong className="truncate text-sm font-medium">
                  {session.user.name}
                </strong>
                <small className="text-xs text-muted-foreground">
                  {isAdmin ? "管理员" : "个人账号"}
                </small>
              </span>
              <ChevronDown aria-hidden="true" className="size-4" />
            </SidebarMenuButton>
          </DropdownMenuTrigger>
          <DropdownMenuContent side="top" align="end" className="w-56">
            <DropdownMenuItem onSelect={() => navigate("account-security")}>
              账号安全
            </DropdownMenuItem>
            <DropdownMenuItem onSelect={() => void logout()}>
              <LogoutOutlined aria-hidden="true" />
              退出登录
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
      </SidebarFooter>
    </Sidebar>
  );
  return (
    <SidebarProvider
      className="app-shell min-h-svh"
      onClick={(event) => {
        if (
          event.defaultPrevented ||
          event.button !== 0 ||
          event.metaKey ||
          event.ctrlKey ||
          event.shiftKey ||
          event.altKey
        )
          return;
        const anchor =
          event.target instanceof Element
            ? event.target.closest<HTMLAnchorElement>("a[href]")
            : null;
        const href = anchor?.getAttribute("href");
        if (
          !anchor ||
          !href?.startsWith("#") ||
          anchor.hasAttribute("download") ||
          (anchor.target && anchor.target !== "_self")
        )
          return;
        const route = href.slice(1).split("?")[0];
        if (
          ![
            "profiles",
            "outputs",
            "routes",
            ...personal.map((item) => item.id),
            ...admin.map((item) => item.id),
          ].includes(route)
        )
          return;
        event.preventDefault();
        workspaceHistory.current?.navigate(href);
      }}
    >
      <a
        href="#main"
        className="skip-link sr-only z-100 focus:not-sr-only focus:fixed focus:left-4 focus:top-4 focus:rounded-md focus:bg-background focus:p-3 focus:ring-2"
        onClick={(event) => {
          event.preventDefault();
          document.getElementById("main")?.focus();
        }}
      >
        跳至主要内容
      </a>
      {narrow ? (
        <TaskSheet
          title="导航"
          hideHeader
          side="left"
          open={mobileOpen}
          contentRef={mobilePanel}
          onOpenChange={(open) => {
            if (!open) closeMobileNavigation("trigger");
          }}
          onCloseAutoFocus={(event) => event.preventDefault()}
          onClosed={() => {
            if (mobileCloseIntent.current) {
              mobileCloseIntent.current.closed = true;
              finishMobileFocus();
            }
          }}
          size="sm"
          className="navigation-drawer bg-sidebar data-[side=left]:w-[min(20rem,calc(100vw-3rem))]"
          bodyProps={{ className: "overflow-hidden p-0 sm:p-0" }}
        >
          {sidebar}
        </TaskSheet>
      ) : (
        <aside className="sticky top-0 h-svh shrink-0 border-r">
          {sidebar}
        </aside>
      )}
      <div className="main-shell flex min-w-0 flex-1 flex-col">
        <header
          aria-label="工作空间"
          className="topbar flex h-14 shrink-0 items-center justify-between gap-3 border-b bg-card px-4 sm:px-6"
        >
          <div className={"flex min-w-0 flex-wrap items-center gap-2"}>
            <ActionButton
              ref={mobileMenuTrigger}
              className={narrow ? "mobile-menu" : "hidden"}
              aria-label="打开导航"
              aria-expanded={mobileOpen}
              aria-controls="workspace-navigation"
              leadingIcon={<MenuOutlined aria-hidden="true" />}
              onClick={() => {
                mobileCycle.current++;
                mobileCloseIntent.current = null;
                mobileOpenRef.current = true;
                setMobileOpen(true);
              }}
              variant="ghost"
            />
            {narrow ? (
              <span className="truncate text-sm font-semibold tracking-tight">
                {current?.label || (adminMode ? "受限页面" : brand.name)}
              </span>
            ) : (
              <span className="breadcrumb flex items-center gap-2 text-sm">
                <span className="breadcrumb-root hidden items-center gap-2 text-muted-foreground sm:inline-flex">
                  工作空间
                  <span aria-hidden="true">/</span>
                </span>
                {currentGroup && (
                  <span className="breadcrumb-scope hidden items-center gap-2 text-muted-foreground md:inline-flex">
                    {currentGroup.label}
                    <span aria-hidden="true">/</span>
                  </span>
                )}
                <strong className="font-medium">
                  {current?.label || (adminMode ? "受限页面" : "我的订阅")}
                </strong>
              </span>
            )}
          </div>
          {!passwordRequired && (
            <ActionButton
              variant="outline"
              size="sm"
              aria-label="快速跳转"
              aria-keyshortcuts="Control+K Meta+K"
              aria-expanded={quickJumpOpen}
              leadingIcon={<Search aria-hidden="true" />}
              onClick={() => setQuickJumpOpen(true)}
              className="ml-auto shrink-0 text-muted-foreground"
            >
              <span className="hidden sm:inline">快速跳转</span>
              <kbd className="pointer-events-none hidden rounded border bg-muted px-1.5 py-0.5 font-mono text-[11px] font-medium text-muted-foreground sm:inline-block">
                {isMac ? "⌘K" : "Ctrl+K"}
              </kbd>
            </ActionButton>
          )}
        </header>
        <main
          id="main"
          className="main-content w-full min-w-0 flex-1 space-y-6 p-4 outline-none sm:p-6"
          tabIndex={-1}
        >
          <ErrorNotice error={authError} />
          <WorkspaceHistoryContext.Provider value={workspaceHistory}>
            <SubscriptionContextProvider>
              <PageBoundary
                key={`${["subscriptions", "profiles", "outputs"].includes(page) ? "subscriptions" : page}:${discardGeneration}`}
              >
                <RouteContent page={page}>
                <Suspense
                  fallback={<PageSkeleton page={page} />}
                >
                  {page === "account-security" ? (
                    <AccountSecurityPage
                      session={session}
                      onSessionChanged={(next) => {
                        lifecycle.accept(next);
                        lifecycle.changed();
                      }}
                      onSignedOut={() => {
                        lifecycle.forget();
                      }}
                      mfaSettings={
                        !passwordRequired ? <AccountMFA recoveryNotice={false} /> : undefined
                      }
                    />
                  ) : adminMode ? (
                    isAdmin ? (
                      page === "notifications" ? (
                        <NotificationsAdminPage />
                      ) : page === "published-routes" ? (
                        <RoutesPage />
                      ) : page === "fleet" ? (
                        <FleetPage
                          pendingDeploymentId={
                            publicationRequests.pendingDeploymentId
                          }
                        />
                      ) : page === "users" ? (
                        <UsersPage />
                      ) : page === "servers" ? (
                        <ServersPage />
                      ) : page === "routes" ? (
                        <ServerRoutesPage
                          publicationRequests={publicationRequests}
                        />
                      ) : (
                        <AdminPage page={page} />
                      )
                    ) : (
                      <Notice
                        tone="warning"
                        title="需要管理员权限"
                        action={
                          <ActionButton
                            variant="outline"
                            size="sm"
                            onClick={() => navigate("overview")}
                          >
                            返回概览
                          </ActionButton>
                        }
                      />
                    )
                  ) : page === "overview" ? (
                    <OverviewPage />
                  ) : page === "inbox" ? (
                    <InboxPage />
                  ) : ["subscriptions", "profiles", "outputs"].includes(
                      page,
                    ) ? (
                    <SubscriptionsPage
                      navigate={navigate}
                      showServiceSummary={false}
                      onStartProxySubscription={() => {
                        setSourceSubscriptionSetup(true);
                        navigate("sources");
                      }}
                      sourceDraft={
                        sourceProfileRequest.current?.scope === receiptScope
                          ? (sourceProfileEntry ?? undefined)
                          : undefined
                      }
                      onSourceDraftConsumed={consumeSourceProfileEntry}
                      view={
                        page === "profiles"
                          ? "profiles"
                          : page === "outputs"
                            ? "outputs"
                            : "overview"
                      }
                    />
                  ) : page === "sources" ? (
                    <SourcesPage
                      subscriptionSetup={sourceSubscriptionSetup}
                      acceptanceScope={receiptScope}
                      acceptanceReceipts={
                        sourceReceipts.scope === receiptScope
                          ? sourceReceipts.values
                          : {}
                      }
                      onAccepted={retainSourceAcceptance}
                      onCreateProfile={createProfileFromSource}
                      onQuickSubscribe={quickSubscribeFromSource}
                    />
                  ) : page === "collections" ? (
                    <CollectionsPage
                      onCreateProfile={createProfileFromCollection}
                      onQuickSubscribe={quickSubscribeFromCollection}
                    />
                  ) : page === "templates" ? (
                    <TemplatesPage admin={isAdmin} />
                  ) : page === "resources" ? (
                    <ResourcesPage />
                  ) : (
                    <SubscriptionsPage navigate={navigate} />
                  )}
                </Suspense>
                </RouteContent>
              </PageBoundary>
            </SubscriptionContextProvider>
          </WorkspaceHistoryContext.Provider>
        </main>
      </div>
      <Dialog
        open={quickJumpOpen && !passwordRequired}
        onOpenChange={setQuickJumpOpen}
      >
        <DialogContent
          showCloseButton={false}
          className="top-[15vh] max-h-[70vh] translate-y-0 overflow-hidden rounded-lg! p-0 sm:max-w-lg"
        >
          <DialogHeader className="sr-only">
            <DialogTitle>快速跳转</DialogTitle>
            <DialogDescription>
              搜索工作空间页面、常用任务或界面外观
            </DialogDescription>
          </DialogHeader>
          <Command label="快速跳转">
          <CommandInput
            placeholder="搜索页面或功能（如：订阅、倍率、备份、WireGuard）…"
          />
          <CommandList className="max-h-[calc(70vh-3.5rem)]">
            <CommandEmpty>未找到匹配的页面或操作</CommandEmpty>
            <CommandGroup heading="常用操作">
              <CommandItem
                value="task-quick-subscription"
                keywords={["快速生成订阅", "一键订阅", "二维码", "clash", "mihomo", "sing-box"]}
                onSelect={() => runQuickJump(openQuickSubscription)}
              >
                <ThunderboltOutlined aria-hidden="true" />
                <span>快速生成订阅</span>
              </CommandItem>
              <CommandItem
                value="task-logout"
                keywords={["退出登录", "登出", "注销", "logout", "sign out"]}
                onSelect={() => runQuickJump(() => void logout())}
              >
                <LogoutOutlined aria-hidden="true" />
                <span>退出登录</span>
              </CommandItem>
            </CommandGroup>
            <CommandSeparator />
            <CommandGroup heading="个人空间">
              {personal.map((item) => (
                <CommandItem
                  key={item.id}
                  value={`page-${item.id}-${item.label}`}
                  keywords={quickJumpKeywords[item.id as Page]}
                  onSelect={() => runQuickJump(() => navigate(item.id as Page))}
                >
                  {item.icon}
                  <span>{item.label}</span>
                  {navigationPage === item.id && (
                    <CommandShortcut className="tracking-normal">
                      当前
                    </CommandShortcut>
                  )}
                </CommandItem>
              ))}
            </CommandGroup>
            {isAdmin && (
              <>
                <CommandSeparator />
                <CommandGroup heading="平台管理">
                  {admin.map((item) => (
                    <CommandItem
                      key={item.id}
                      value={`page-${item.id}-${item.label}`}
                      keywords={quickJumpKeywords[item.id as Page]}
                      onSelect={() =>
                        runQuickJump(() => navigate(item.id as Page))
                      }
                    >
                      {item.icon}
                      <span>{item.label}</span>
                      {navigationPage === item.id && (
                        <CommandShortcut className="tracking-normal">
                          当前
                        </CommandShortcut>
                      )}
                    </CommandItem>
                  ))}
                </CommandGroup>
              </>
            )}
            <CommandSeparator />
            <CommandGroup heading="界面外观">
              {(
                [
                  { value: "system", label: "外观：跟随系统", keywords: ["system", "auto", "外观"] },
                  { value: "light", label: "外观：浅色模式", keywords: ["light", "白天", "外观"] },
                  { value: "dark", label: "外观：深色模式", keywords: ["dark", "夜间", "暗黑", "外观"] },
                ] as const
              ).map((option) => (
                <CommandItem
                  key={option.value}
                  value={`theme-${option.value}`}
                  keywords={[...option.keywords]}
                  onSelect={() => runQuickJump(() => setTheme(option.value))}
                >
                  <SettingOutlined aria-hidden="true" />
                  <span>{option.label}</span>
                  {theme === option.value && (
                    <CommandShortcut className="tracking-normal">
                      已启用
                    </CommandShortcut>
                  )}
                </CommandItem>
              ))}
            </CommandGroup>
          </CommandList>
        </Command>
        </DialogContent>
      </Dialog>
    </SidebarProvider>
  );
}
// Registration and login use the same strict account identifier.
const inviteUsernameRule = {
  validator: (_rule: unknown, value: string) => {
    if (!value) return Promise.resolve();
    return !/\s/u.test(value) && /^[a-z0-9][a-z0-9_.@+-]{2,127}$/.test(value)
      ? Promise.resolve()
      : Promise.reject(new Error("账号须为 3–128 位，以小写英文字母或数字开头，仅支持小写英文字母、数字及 _ . @ + -，不能包含空白"));
  },
};
const invitePasswordRule = {
  validator: (_rule: unknown, value: string) => {
    if (!value) return Promise.resolve();
    const bytes = new TextEncoder().encode(value).length;
    return bytes >= 12 && bytes <= 72
      ? Promise.resolve()
      : Promise.reject(
          new Error(bytes < 12
            ? "密码至少需要 12 个字符（按字节计）"
            : "密码不能超过 72 字节，请缩短后重试"),
        );
  },
};

type LoginMode = "login" | "invite" | "admin";
function loginDisplayError(error: Error | null, mode: LoginMode, mfa = false) {
  if (!(error instanceof APIError)) return error;
  if (error.status === 400 && error.message === "invalid JSON request") return new Error("登录请求未能处理，请刷新页面后重试");
  if (mode === "login" && error.status === 401 && error.message === "invalid credentials") {
    return new Error(mfa ? "验证码错误或已过期" : "账号或密码错误");
  }
  if (mode === "invite" && error.status === 403 && error.message === "registration closed") return new Error("账号注册已关闭，请联系管理员");
  if (mode === "invite" && error.status === 400 && error.message === "invite invalid or expired") {
    return new Error("邀请码无效、已使用或已过期。若已完成注册，请返回账号登录；否则请向邀请人获取新邀请。");
  }
  if (error.status === 429 && (
    mode === "login" && error.message === "too many login attempts; retry later" ||
    mode === "invite" && error.message === "too many attempts; retry later"
  )) return new Error("尝试次数过多，请稍后再试。");
  return error;
}

function Login(props: {
  onSuccess: (s: Session) => void;
  initialError: Error | null;
}) {
  const [initialInvite] = useState(
    () => new URLSearchParams(location.search).get("invite") || "",
  );
  const [mode, setMode] = useState<LoginMode>(
    () => (new URLSearchParams(location.search).has("invite") ? "invite" : "login"),
  );
  return (
    <LoginForm
      key={mode}
      {...props}
      initialInvite={initialInvite}
      mode={mode}
      changeMode={(next) => {
        setToken("");
        setMode(next);
      }}
    />
  );
}
function LoginForm({
  onSuccess,
  initialError,
  initialInvite,
  mode,
  changeMode,
}: {
  onSuccess: (s: Session) => void;
  initialError: Error | null;
  initialInvite: string;
  mode: LoginMode;
  changeMode: (mode: LoginMode) => void;
}) {
  const brand = useBranding();
  const [busy, setBusy] = useState(false);
  const [passwordMFA, setPasswordMFA] = useState(false);
  const loginFrame = useRef<HTMLDivElement>(null);
  const loginLayout = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const frame = loginFrame.current;
    const layout = loginLayout.current;
    if (!frame || !layout || typeof ResizeObserver === "undefined") return;
    const resize = () => {
      const height = layout.getBoundingClientRect().height;
      if (height > 0) frame.style.height = `${height + 2}px`;
    };
    resize();
    const observer = new ResizeObserver(resize);
    observer.observe(layout);
    return () => observer.disconnect();
  }, []);

  const [oidcStage, setOIDCStage] = useState(() => {
    const status = new URLSearchParams(location.search).get("oidc");
    return mode === "login" && (status === "mfa" || status === "complete") ? status : null;
  });
  const [error, setError] = useState<Error | null>(() => new URLSearchParams(location.search).get("oidc") === "error"
    ? new Error("单点登录未完成。请重试，或使用账号密码登录。") : initialError);
  const [form] = useForm();
  const loginCode = useWatch("totp", form);
  const { lifecycle, snapshot } = useSessionAccess();
  // Login options arrive only with the existing anonymous session check.
  // Mounting recovery must never introduce another network read.
  const options = snapshot.error instanceof APIError && snapshot.error.status === 401
    ? (snapshot.error.details as { oidc?: { enabled?: unknown; label?: unknown } } | null)?.oidc : undefined;
  const provider = options?.enabled === true && typeof options.label === "string" && options.label.trim()
    ? { label: options.label } : null;
  const [checkedLoginOptions, setCheckedLoginOptions] = useState(false);
  const [inviteUncertain, setInviteUncertain] = useState(false);
  const mounted = useRef(true);
  const submitting = useRef(false);
  useLayoutEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);
  useLayoutEffect(() => {
    const params = new URLSearchParams(location.search);
    if (params.has("oidc") || params.has("invite")) {
      params.delete("oidc");
      params.delete("invite");
      const query = params.toString();
      history.replaceState(history.state, "", `${location.pathname}${query ? `?${query}` : ""}${location.hash}`);
    }
  }, []);
  const oidcAction = async (action: "start" | "complete", totp?: string) => {
    if (!mounted.current || submitting.current || lifecycle.getSnapshot().phase !== "recovery") return;
    if (!navigator.onLine) { setError(new Error("网络已断开，请恢复连接后再登录。")); return; }
    submitting.current = true; setBusy(true); setError(null); setToken("");
    try {
      if (action === "start") {
        const result = await post<{ authorizationUrl: string }>("/auth/oidc/start", {});
        if (!mounted.current) return;
        const url = new URL(result.authorizationUrl);
        if (url.protocol !== "https:" || url.username || url.password) throw new Error("invalid authorization URL");
        location.assign(url.href);
      } else {
        const result = await post<Session>("/auth/oidc/complete", totp ? { totp } : {});
        // Cookie identity is always independently checked by SessionBoundary.
        onSuccess(result);
      }
    } catch {
      if (mounted.current) {
        if (action === "complete") setOIDCStage(null);
        setError(new Error(action === "complete"
          ? "单点登录未完成或验证已过期，请重新使用单点登录，或改用账号密码。"
          : "暂时无法开始单点登录，请重试，或使用账号密码登录。"));
      }
      if (action === "complete") { void lifecycle.check(); lifecycle.changed(); }
    } finally {
      if (mounted.current) { submitting.current = false; setBusy(false); }
    }
  };
  const submit = async (values: Record<string, string>) => {
    // Validation can settle after mode exit or while session checks hide this form.
    // Lock before dispatch, not after React commits a disabled button.
    if (
      !mounted.current ||
      submitting.current ||
      lifecycle.getSnapshot().phase !== "recovery"
    )
      return;
    if (!navigator.onLine) {
      setError(
        new Error("网络已断开，本次操作未发送。连接恢复后请重新提交。"),
      );
      return;
    }
    submitting.current = true;
    setBusy(true);
    setError(null);
    try {
      if (mode === "admin") {
        const state = await loginWithToken(values.token);
        onSuccess(state);
      } else {
        setToken("");
        const result = await post<Session>(
          mode === "invite" ? "/auth/accept-invite" : "/auth/login",
          mode === "invite"
            ? {
                token: values.token,
                username: values.username,
                password: values.password,
              }
            : {
                username: values.username,
                password: values.password,
                totp: values.totp,
              },
        );
        if (mode === "login" && (result as unknown as { mfaRequired?: boolean }).mfaRequired === true) {
          setPasswordMFA(true);
          return;
        }
        if (
          typeof result?.user?.id !== "string" ||
          !result.user.id ||
          typeof result.user.name !== "string" ||
          !["admin", "user"].includes(result.user.role) ||
          typeof result.csrfToken !== "string" ||
          !result.csrfToken
        ) {
          throw new APIError("登录响应无法确认，请使用账号登录。", 200);
        }
        // Even stale successes may have set the cookie. SessionBoundary checks
        // /auth/me; this payload never directly selects the workspace identity.
        onSuccess(result);
      }
    } catch (e) {
      const uncertainLogin =
        mode !== "admin" &&
        !(e instanceof APIError &&
          [400, 401, 403, 404, 413, 429].includes(e.status));
      if (mounted.current) {
        setError(e as Error);
        if (uncertainLogin && mode === "invite") setInviteUncertain(true);
      }
      // A cookie may have changed even when the body was lost or unreadable.
      // Reconcile read-only, including obsolete attempts; never replay credentials.
      if (uncertainLogin) {
        void lifecycle.check();
        lifecycle.changed();
      }
    } finally {
      if (mounted.current) {
        submitting.current = false;
        setBusy(false);
      }
    }
  };
  return (
    <div className="login-page @container/login flex min-h-svh w-full min-w-0 items-center justify-center bg-background px-4 py-6 sm:p-8">
      <div ref={loginFrame} className="w-full min-w-0 max-w-md overflow-hidden rounded-lg border bg-card shadow-xs motion-safe:transition-[height] motion-safe:duration-200 motion-safe:ease-out @3xl/login:max-w-3xl">
      <div ref={loginLayout} className="grid min-w-0 @3xl/login:grid-cols-[minmax(0,0.75fr)_minmax(0,1fr)]">
        <aside aria-label={brand.name} className="relative flex min-w-0 flex-col justify-between gap-8 overflow-hidden bg-muted/40 p-5 @3xl/login:p-10">
          <div className="flex items-center gap-3">
            <div className="flex size-9 items-center justify-center rounded-md bg-primary text-primary-foreground"><BrandLogo className="size-5" /></div>
            <span className="min-w-0 truncate text-lg font-semibold tracking-tight">{brand.name}</span>
          </div>
          <svg aria-hidden="true" viewBox="0 0 280 220" fill="none" className="hidden h-40 w-full text-muted-foreground/30 @3xl/login:block">
            <path d="M40 110H100C120 110 120 50 145 50H240M100 110H240M100 110C120 110 120 170 145 170H240" stroke="currentColor" strokeWidth="1.5" />
            <circle cx="40" cy="110" r="12" className="fill-primary stroke-primary" />
            <circle cx="240" cy="50" r="9" className="fill-card stroke-muted-foreground" />
            <circle cx="240" cy="110" r="9" className="fill-card stroke-muted-foreground" />
            <circle cx="240" cy="170" r="9" className="fill-card stroke-muted-foreground" />
          </svg>
          <p className="hidden text-sm text-muted-foreground @3xl/login:block">线路控制台</p>
        </aside>
        <div className="mx-auto w-full min-w-0 max-w-md self-center space-y-6 p-5 wrap-anywhere sm:p-8">
          <h1 className="text-xl font-semibold tracking-tight">
            {mode === "invite"
              ? "加入工作空间"
              : mode === "admin"
                ? "管理员登录"
                : passwordMFA ? "两步验证" : `登录 ${brand.name}`}
          </h1>
          {snapshot.session && (
            <div role="status" className="space-y-1 rounded-lg bg-muted/50 p-3 text-sm leading-relaxed">
              <p className="font-medium">登录已过期，请重新登录</p>
              <p className="text-xs text-muted-foreground">重新登录后将返回当前页面，未提交的输入不会丢失。</p>
            </div>
          )}
          {mode === "invite" && brand.registration === "closed" && <Notice title="账号注册已关闭" />}
          {inviteUncertain && (
            <Notice tone="warning" title="账号创建结果尚未确认">
              账号可能已创建。请返回账号登录，使用刚才设置的账号和密码登录；不要仅凭错误提示判断账号未创建。
            </Notice>
          )}
          <ErrorNotice error={loginDisplayError(error, mode, passwordMFA)} />
          {mode === "login" && oidcStage ? <div className="space-y-4">
            <Notice title={oidcStage === "mfa" ? "单点登录身份已验证" : "完成单点登录"}>
              {oidcStage === "mfa" ? null : "身份验证已通过，请确认进入工作空间。"}
            </Notice>
            <AppForm
              initialValues={{ totp: "" }}
              onFinish={(values) => oidcAction("complete", oidcStage === "mfa" ? String(values.totp || "") : undefined)}
            >
              {oidcStage === "mfa" && <AppField name="totp" label="两步验证码" description="输入验证器中的 6 位数字" rules={[{ required: true, message: "请输入两步验证码" }, { pattern: /^[0-9]{6}$/, message: "请输入 6 位数字验证码" }]}>
                <LoginOTP autoFocus />
              </AppField>}
              <ActionButton type="submit" pending={busy} className="w-full">{oidcStage === "mfa" ? "验证并登录" : "完成单点登录"}</ActionButton>
            </AppForm>
            <ActionButton variant="outline" disabled={busy} onClick={() => { setOIDCStage(null); setError(null); }}>使用账号密码登录</ActionButton>
          </div> : <AppForm
            form={form}
            onFinish={submit}
            initialValues={{
              username: "",
              password: "",
              totp: "",
              token: mode === "invite" ? initialInvite : "",
            }}
            disabled={busy}
            aria-busy={busy}
          >
            {mode === "admin" ? (
              <AppField
                name="token"
                label="管理员令牌"
                description="令牌仅保存在当前页面内存中。"
                rules={[{ required: true, message: "请输入管理员令牌" }]}
              >
                <PasswordInput revealLabel="管理员令牌" autoComplete="off" />
              </AppField>
            ) : (
              <>
                {mode === "invite" && (
                  <AppField
                    name="token"
                    label="邀请码"
                    rules={[{ required: true, message: "请输入邀请码" }]}
                  >
                    <Input className="h-11 font-mono" autoComplete="off" placeholder="输入邀请码" />
                  </AppField>
                )}
                <AppField
                  name="username"
                  hidden={passwordMFA}
                  label="账号"
                  description={
                    mode === "invite"
                      ? "3–128 位，以小写字母或数字开头，可包含 _ . @ + -，不含空白"
                      : undefined
                  }
                  rules={[
                    { required: true, message: "请输入账号" },
                    inviteUsernameRule,
                  ]}
                >
                  <Input autoComplete="username" placeholder="输入账号" className="h-11" />
                </AppField>
                <AppField
                  name="password"
                  hidden={passwordMFA}
                  label="密码"
                  description={
                    mode === "invite"
                      ? "12–72 个字符（按 UTF-8 字节计，中文约占 3 字节）"
                      : undefined
                  }
                  rules={[
                    { required: true, message: "请输入密码" },
                    ...(mode === "invite" ? [invitePasswordRule] : []),
                  ]}
                >
                  <PasswordInput
                    className="h-11"
                    placeholder="输入密码"
                    autoComplete={
                      mode === "invite" ? "new-password" : "current-password"
                    }
                  />
                </AppField>
                {mode === "login" && passwordMFA && (
                  <div className="space-y-4 motion-safe:animate-in motion-safe:fade-in-0 motion-safe:slide-in-from-right-2 motion-safe:duration-200">
                    <AppField name="totp" label="验证码" description="输入验证器中的 6 位数字" rules={[{ required: true, message: "请输入验证码" }, { pattern: /^[0-9]{6}$/, message: "请输入 6 位数字验证码" }]}>
                      <LoginOTP autoFocus />
                    </AppField>
                    <ActionButton variant="ghost" disabled={busy} onClick={() => { setPasswordMFA(false); form.setFieldValue("totp", ""); setError(null); }}>返回账号登录</ActionButton>
                  </div>
                )}
              </>
            )}
            <ActionButton
              type="submit"
              pending={busy}
              disabled={mode === "invite" && brand.registration === "closed" || passwordMFA && !/^[0-9]{6}$/.test(loginCode ?? "")}
              leadingIcon={<ArrowRightOutlined aria-hidden="true" />}
              variant="default"
              size="lg"
              className="h-11 w-full"
            >
              {mode === "invite" ? "创建账号并继续" : passwordMFA ? "验证并登录" : "进入工作空间"}
            </ActionButton>
            <span role="status" className="sr-only">{busy ? passwordMFA ? "正在验证验证码" : "正在验证登录信息" : ""}</span>
          </AppForm>}
          {mode === "login" && !oidcStage && provider && snapshot.phase === "recovery" && snapshot.session && hasUnsavedChanges() &&
            <p className="text-sm text-muted-foreground">单点登录会离开此页并丢失未保存内容。请使用账号密码登录以保留草稿。</p>}
          {mode === "login" && !oidcStage && provider && <ActionButton variant="outline" className="w-full" disabled={busy} onClick={() => oidcAction("start")}>
            使用 {provider.label} 登录
          </ActionButton>}
          {mode === "login" && !oidcStage && !provider && (snapshot.session || checkedLoginOptions) && <div className="space-y-2">
            {checkedLoginOptions && snapshot.error instanceof APIError && snapshot.error.status === 401 &&
              <p className="text-sm text-muted-foreground">未启用单点登录，请使用账号密码登录。</p>}
            {snapshot.session && !(snapshot.error instanceof APIError && snapshot.error.status === 401) && <ActionButton variant="outline" className="w-full" disabled={busy || snapshot.phase !== "recovery"} onClick={() => {
              if (submitting.current || lifecycle.getSnapshot().phase !== "recovery") return;
              setCheckedLoginOptions(true);
              void lifecycle.check();
            }}>检查其他登录方式</ActionButton>}
          </div>}
          <div className="flex flex-col items-center gap-2 border-t pt-4 text-center">
            {mode === "login" ? (
              <>
                <ActionButton
                  hidden={brand.registration === "closed"}
                  onClick={() => {
                    changeMode("invite");
                    setError(null);
                  }}
                  variant="link"
                  className="px-0 text-xs font-normal text-muted-foreground hover:text-foreground"
                >
                  我有邀请码
                </ActionButton>
                <ActionButton
                  onClick={() => {
                    changeMode("admin");
                    setError(null);
                  }}
                  variant="link"
                  className="px-0 text-[11px] font-normal text-muted-foreground/70 hover:text-muted-foreground"
                >
                  管理员令牌登录
                </ActionButton>
              </>
            ) : (
              <ActionButton
                onClick={() => {
                  changeMode("login");
                  setError(null);
                }}
                variant="link"
              >
                返回账号登录
              </ActionButton>
            )}
          </div>
        </div>
      </div>
      </div>
    </div>
  );
}


function LoginOTP(props: Omit<React.ComponentProps<typeof InputOTP>, "maxLength" | "render" | "children">) {
 return <InputOTP {...props} maxLength={6} pattern="^[0-9]*$" inputMode="numeric" autoComplete="one-time-code">
  <InputOTPGroup className="w-full justify-center">
   {Array.from({length:6},(_,index)=><InputOTPSlot key={index} index={index} className="h-11 w-10 sm:h-12 sm:w-11" />)}
  </InputOTPGroup>
 </InputOTP>;
}
