// @vitest-environment jsdom
import {
  afterEach,
  beforeAll,
  describe,
  expect,
  it,
  vi,
} from "vitest";
import {
  act,
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { StrictMode, useState, type ReactNode } from "react";
import { AdminPage } from "./Admin";
import { FleetPage } from "./Fleet";
import { ServersPage } from "./Infrastructure";
import { NotificationsAdminPage } from "./Notifications";
import { OverviewPage } from "./OverviewPage";
import { RateSettings } from "./Rates";
import { SubscriptionDeliverySettings } from "./SubscriptionDeliverySettings";
import { TemplatesPage } from "./Templates";
import { contentWidth, routeContentKind } from "./ui-patterns/content-width";
import { PageSkeleton } from "./ui-patterns/loading-state";
import { UIProviders } from "./ui-patterns/providers";
import { RouteContent } from "./ui-patterns/route-content";
import { TaskPage } from "./ui-patterns/task-overlays";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { WorkspaceHistoryContext } from "./SubscriptionContext";
import { createWorkspaceHistory } from "./workspace-history";
import { EmptyState } from "./components";
import { Card, CardContent } from "./components/ui/card";
import { Input } from "./components/ui/input";
import { ConfirmationProvider, useConfirm } from "./ui-patterns/confirmations";
import { AppField, AppForm, useForm } from "./ui-patterns/form";
import { Notice } from "./ui-patterns/notice";

const json = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const clients: QueryClient[] = [];

function mountWithFetch(
  node: ReactNode,
  handler: (pathname: string, init?: RequestInit) => Response | Promise<Response>,
) {
  const fetcher = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const pathname = new URL(String(input), "http://localhost").pathname;
    return handler(pathname, init);
  });
  vi.stubGlobal("fetch", fetcher);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  clients.push(client);
  return {
    fetcher,
    ...render(
      <QueryClientProvider client={client}>
        <UIProviders>{node}</UIProviders>
      </QueryClientProvider>,
    ),
  };
}

beforeAll(() => {
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: vi.fn().mockImplementation((query: string) => ({
      matches: false,
      media: query,
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  });
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  if (!Element.prototype.hasPointerCapture) {
    Element.prototype.hasPointerCapture = () => false;
  }
  if (!Element.prototype.scrollIntoView) {
    Element.prototype.scrollIntoView = () => {};
  }
});

afterEach(() => {
  cleanup();
  clients.splice(0).forEach((client) => client.clear());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});

describe("UX layout and loading polish", () => {
  it("shows static page titles instead of title skeletons while loading route modules", () => {
    const cases: Array<[string, string]> = [
      ["published-routes", "线路"],
      ["routes", "转发路径"],
      ["servers", "服务器"],
      ["subscriptions", "我的订阅"],
      ["settings", "平台设置"],
      ["account-security", "账号安全"],
    ];
    for (const [route, title] of cases) {
      const { container, unmount } = render(<PageSkeleton page={route} />);
      const status = screen.getByRole("status", { name: "正在打开页面" });
      expect(status.getAttribute("aria-busy")).toBe("true");
      const heading = container.querySelector(".page-heading");
      expect(heading).toBeTruthy();
      expect(heading?.textContent).toContain(title);
      expect(heading?.querySelectorAll('[data-slot="skeleton"]')).toHaveLength(0);
      expect(container.querySelectorAll('[data-slot="skeleton"]').length).toBeGreaterThan(0);
      unmount();
    }
  });

  it("unifies list, table, and workspace route widths to max-w-[96rem]", () => {
    expect(contentWidth.list).toBe("max-w-[96rem]");
    expect(contentWidth.table).toBe("max-w-[96rem]");
    expect(contentWidth.workspace).toBe("max-w-[96rem]");

    for (const route of ["routes", "published-routes", "servers", "nodes"]) {
      const { container, unmount } = render(
        <RouteContent page={route}>
          <div>内容</div>
        </RouteContent>,
      );
      const host = container.querySelector(".route-content")!;
      expect(host.className).toContain("max-w-[96rem]");
      expect(routeContentKind(route)).not.toBe("frame");
      unmount();
    }
  });

  it("keeps ServersPage title and tabs mounted during initial load and renders clean 3-tier server cards", async () => {
    history.replaceState(null, "", "#servers");
    let release!: () => void;
    const gate = new Promise<void>((done) => {
      release = done;
    });

    const { container } = mountWithFetch(<ServersPage />, async (pathname) => {
      if (pathname === "/api/hosts") {
        await gate;
        return json([
          { id: "host-1", name: "东京一区", address: "198.51.100.10", group: "JP", tags: [] },
        ]);
      }
      if (pathname === "/api/core-instances") {
        return json([
          { id: "core-1", hostId: "host-1", name: "Xray 1", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" },
        ]);
      }
      if (pathname === "/api/managed-endpoints") {
        return json([
          { id: "ep-1", instanceId: "core-1", name: "VLESS 443", authentication: "principals", connection: { protocol: "vless", host: "edge.example", port: 443 } },
        ]);
      }
      return json([]);
    });

    expect(screen.getByRole("heading", { name: "服务器", level: 1 })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "服务器" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "核心实例" })).toBeTruthy();
    expect(screen.getByRole("tab", { name: "监听端点" })).toBeTruthy();
    expect(screen.getByRole("status", { name: "正在加载" })).toBeTruthy();

    await act(async () => {
      release();
    });

    const enter = await screen.findByRole("button", { name: "进入服务器 东京一区" });
    const card = enter.closest(".server-card") as HTMLElement;
    expect(card).toBeTruthy();
    expect(card.querySelector(".server-address")?.className).toContain("font-mono");
    expect(card.querySelector(".server-address")?.textContent).toBe("198.51.100.10");
    expect(within(card).getByText("1 个已添加核心")).toBeTruthy();
    expect(within(card).getByText("1 个已保存监听")).toBeTruthy();
    expect(within(card).getByText("0 条关联线路")).toBeTruthy();
    expect(card.querySelector(".server-card-footer")?.textContent).toContain("下一步：创建线路");
    // Cloudflare line tabs serve as single source of inventory totals without duplicate overview/toolbar banners or stage pills
    expect(screen.queryByLabelText("基础设施总览")).toBeNull();
    expect(screen.queryByText(/台服务器/)).toBeNull();
    expect(within(card).queryByText("待配路径")).toBeNull();
    expect(container.querySelector('[data-slot="tabs-list"]')?.getAttribute("data-variant")).toBe("line");
    expect(container.querySelector('[data-slot="card"] [data-slot="card"]')).toBeNull();
  });

  it("deduplicates server workspace headers/overview and elevates core instances above unconfigured resources", async () => {
    history.replaceState(null, "", "#servers");
    const user = userEvent.setup();
    const { container } = mountWithFetch(<ServersPage />, async (pathname) => {
      if (pathname === "/api/hosts") {
        return json([
          { id: "host-1", name: "东京一区", address: "198.51.100.10", group: "JP", tags: [] },
        ]);
      }
      if (pathname === "/api/core-instances") {
        return json([
          { id: "core-1", hostId: "host-1", name: "Xray 1", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" },
        ]);
      }
      if (pathname === "/api/managed-endpoints") {
        return json([
          { id: "ep-1", instanceId: "core-1", name: "VLESS 443", authentication: "principals", connection: { protocol: "vless", host: "edge.example", port: 443 } },
        ]);
      }
      if (pathname === "/api/agent/hosts/host-1/state") {
        return json({ nodeId: "host-1", phase: "unregistered" });
      }
      if (pathname === "/api/admin/nodes/host-1/observability") {
        return json({
          nodeId: "host-1",
          config: { revision: 1, observerKind: "none", observerInstanceId: "", billedInterfaces: [], provider: null },
          latest: null,
          provider: { source: "none", coverage: "none", statusReason: "", fresh: false, observedAt: null, observedSince: null, observedNicBytes: 0, totalBytes: null, usedBytes: null, remainingBytes: null, exhaustionAction: "advisory", notificationEligible: false },
        });
      }
      if (pathname === "/api/agent/instances/core-1/state") {
        return json({ instanceId: "core-1", phase: "unregistered" });
      }
      return json([]);
    });

    await user.click(await screen.findByRole("button", { name: "东京一区" }));
    const workspace = await screen.findByRole("region", { name: "东京一区" });
    expect(within(workspace).getAllByText("东京一区")).toHaveLength(1);
    expect(within(workspace).queryByText("配置概览")).toBeNull();
    expect(within(workspace).queryByText("一台服务器接入一次，由 Agent 安装和管理这台服务器上的核心")).toBeNull();
    expect(await within(workspace).findByText("尚未设置服务器资源监控")).toBeTruthy();
    expect(within(workspace).queryByRole("region", { name: "资源趋势" })).toBeNull();

    const overviewPanel = workspace.querySelector('[data-slot="tabs-content"][data-state="active"]');
    expect(overviewPanel?.className).toContain("@container/server-overview");
    const coreHeading = within(workspace).getByRole("heading", { name: "核心实例" });
    const resourceHeading = within(workspace).getByRole("heading", { name: "资源与流量" });
    expect(coreHeading.compareDocumentPosition(resourceHeading) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();

    await user.click(within(workspace).getByRole("button", { name: "管理核心" }));
    const detail = await screen.findByRole("region", { name: "东京一区的Xray 1" });
    expect(screen.queryByRole("region", { name: "东京一区" })).toBeNull();
    const endpointHeading = within(detail).getByRole("heading", { name: "VLESS 443" });
    const endpointRow = endpointHeading.parentElement!;
    expect(within(endpointRow).getAllByText(/^vless$/i)).toHaveLength(1);
    expect(container.querySelector('[data-slot="card"] [data-slot="card"]')).toBeNull();
  });

  it("unifies line tabs, container queries, and header hygiene across secondary pages", async () => {
    const templates = mountWithFetch(<TemplatesPage admin />, (pathname) => {
      if (pathname === "/api/templates") return json([]);
      if (pathname === "/api/me/template-bindings") return json([]);
      return json([]);
    });
    expect(await templates.findByRole("heading", { name: "模板与预设" })).toBeTruthy();
    expect(templates.container.querySelector('[data-slot="tabs-list"]')?.getAttribute("data-variant")).toBe("line");
    templates.unmount();

    const notifications = mountWithFetch(<NotificationsAdminPage />, () => json([]));
    expect(await notifications.findByRole("heading", { name: "公告与通知" })).toBeTruthy();
    expect(notifications.container.querySelector('[data-slot="tabs-list"]')?.getAttribute("data-variant")).toBe("line");
    notifications.unmount();

    const usersView = mountWithFetch(<AdminPage page="users" />, () =>
      json({ users: [], nodes: [], routes: [], services: [], capabilities: [] }),
    );
    expect(await usersView.findByRole("heading", { name: "用户管理" })).toBeTruthy();
    expect(usersView.queryByText("管理账号访问、额度与服务授权。")).toBeNull();
    usersView.unmount();

    const fleet = mountWithFetch(<FleetPage />, () => json([]));
    expect(await fleet.findByRole("heading", { name: "执行任务" })).toBeTruthy();
    expect(fleet.queryByRole("heading", { name: "变更历史" })).toBeNull();
    fleet.unmount();

    const overview = mountWithFetch(<OverviewPage />, (pathname) => {
      if (pathname === "/api/me/overview") {
        return json({
          user: { id: "u1", name: "User", enabled: true, quotaBytes: 1024, expiresAt: "2027-01-01T00:00:00Z" },
          service: { id: "svc-1", name: "Pro" },
          status: "active",
          quotaBytes: 1024,
          usage: { rawBytes: 100, weightedBytes: 100 },
          routes: [{ id: "r1", name: "Route 1", rateMicros: 2000000 }],
        });
      }
      if (pathname === "/api/me/insights" || pathname === "/api/me/insights?days=30") {
        return json({
          asOf: "2026-12-01T00:00:00Z",
          timezone: "Asia/Shanghai",
          daily: [],
          routes: [{ routeId: "r1", rawBytes: 100, weightedBytes: 200 }],
          admission: { available: true, asOf: "2026-12-01T00:00:00Z", maxLeaseSeconds: 60, onlineIps: [], activeStreams: 0 },
          limits: { onlineIpLimit: 2, connectionLimit: 10, entryRateBps: 0 },
        });
      }
      return json([]);
    });
    expect(await overview.findByTestId("personal-overview")).toBeTruthy();
    expect(overview.getByTestId("personal-overview").className).toContain("@container/overview");
    expect(await overview.findByText("Route 1")).toBeTruthy();
    expect(overview.queryByText("高倍率线路扣额度更快；日常使用可优先 1× 线路。")).toBeNull();
    overview.unmount();
  });

  it("avoids nested Card containers in RateSettings and PublicRouteDetail", async () => {
    const rateView = mountWithFetch(<RateSettings routes={[]} />, (pathname) => {
      if (pathname === "/api/rates") return json([]);
      return json([]);
    });
    await screen.findByText("线路扣量倍率");
    expect(rateView.container.querySelector('[data-slot="card"] [data-slot="card"]')).toBeNull();
    rateView.unmount();
  });

  it("unifies InstanceDetail into 4 tabs and saves inline core settings without a modal", async () => {
    const user = userEvent.setup();
    const writes: unknown[] = [];
    const host = { id: "host-1", name: "Tokyo 01", address: "198.51.100.10", tags: [] };
    const instance = { id: "core-1", hostId: host.id, name: "Core Alpha", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" };
    mountWithFetch(<ServersPage />, (pathname, init) => {
      if (init?.method === "PUT" && pathname === `/api/core-instances/${instance.id}`) {
        const body = JSON.parse(String(init.body));
        writes.push(body);
        Object.assign(instance, body);
        return json(instance);
      }
      if (pathname === "/api/hosts") return json([host]);
      if (pathname === "/api/core-instances") return json([instance]);
      if (pathname === "/api/agent/instances/core-1/state") {
        return json({ instanceId: "core-1", phase: "observed_conformant", activeGeneration: "g1" });
      }
      if (pathname.includes("/diagnostics") || pathname.includes("/logs")) {
        return json({ items: [], lines: [] });
      }
      return json([]);
    });

    await user.click(await screen.findByRole("button", { name: "进入服务器 Tokyo 01" }));
    await user.click(await screen.findByRole("button", { name: "管理核心" }));
    const core = await screen.findByRole("region", { name: "Tokyo 01的Core Alpha" });
    expect(screen.queryByRole("dialog")).toBeNull();
    for (const tabName of ["监听与运行", "核心设置", "核心诊断", "日志原文"]) {
      expect(within(core).getByRole("tab", { name: tabName })).toBeTruthy();
    }
    await user.click(within(core).getByRole("tab", { name: "核心设置" }));
    const settingsRegion = await within(core).findByRole("region", { name: "编辑核心实例" });
    expect(screen.queryByRole("dialog")).toBeNull();
    const nameInput = within(settingsRegion).getByLabelText("实例名称");
    await user.clear(nameInput);
    await user.type(nameInput, "Core Renamed");
    await user.click(within(settingsRegion).getByRole("button", { name: "保存" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toMatchObject({ id: "core-1", name: "Core Renamed" });
    expect(within(core).getByRole("tab", { name: "监听与运行" }).getAttribute("aria-selected")).toBe("true");
  });

  it("renders TaskPage as a non-modal region without dialog overlay backdrop", () => {
    render(
      <TaskPage open onOpenChange={() => {}} title="全页配置表单">
        <div>内容区域</div>
      </TaskPage>,
    );
    const region = screen.getByRole("region", { name: "全页配置表单" });
    expect(region.getAttribute("data-task-overlay")).toBe("page");
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.querySelector('[data-slot="dialog-overlay"]')).toBeNull();
  });

  it("restores focus to an opener inside a parent container unhidden by onClosed", async () => {
    const user = userEvent.setup();
    const onClosed = vi.fn();
    function Harness() {
      const [editing, setEditing] = useState(false);
      const [closing, setClosing] = useState(false);
      return (
        <>
          <div hidden={editing} aria-hidden={editing || undefined}>
            <button
              type="button"
              onClick={() => {
                setClosing(false);
                setEditing(true);
              }}
            >
              打开编辑页
            </button>
          </div>
          {editing && (
            <TaskPage
              open={!closing}
              onOpenChange={(next) => {
                if (!next) setClosing(true);
              }}
              onClosed={() => {
                onClosed();
                setEditing(false);
                setClosing(false);
              }}
              title="被遮蔽触发器的编辑页"
            >
              <button type="button" onClick={() => setClosing(true)}>
                完成并关闭
              </button>
            </TaskPage>
          )}
        </>
      );
    }
    render(
      <StrictMode>
        <Harness />
      </StrictMode>,
    );
    const trigger = screen.getByRole("button", { name: "打开编辑页" });
    const triggerScrollIntoView = vi.fn();
    trigger.scrollIntoView = triggerScrollIntoView;
    vi.spyOn(trigger, "getBoundingClientRect").mockReturnValue({
      x: 16,
      y: -40,
      left: 16,
      top: -40,
      right: 136,
      bottom: 4,
      width: 120,
      height: 44,
      toJSON: () => ({}),
    });
    await user.click(trigger);
    await screen.findByRole("region", { name: "被遮蔽触发器的编辑页" });
    expect(onClosed).not.toHaveBeenCalled();
    await user.click(screen.getByRole("button", { name: "完成并关闭" }));
    await waitFor(() => {
      expect(screen.queryByRole("region", { name: "被遮蔽触发器的编辑页" })).toBeNull();
      expect(document.activeElement).toBe(trigger);
    });
    expect(triggerScrollIntoView).toHaveBeenCalledWith({
      block: "center",
      inline: "center",
      behavior: "instant",
    });
    expect(onClosed).toHaveBeenCalledTimes(1);
  });

  it("restores focus to a confirming-disabled opener when discard confirmation is cancelled", async () => {
    const user = userEvent.setup();
    function Harness() {
      const { confirm, confirming } = useDiscardConfirmation("cancel-focus-test");
      return (
        <button
          type="button"
          disabled={confirming}
          onClick={() =>
            confirm(
              {
                title: "放弃未保存修改？",
                description: "当前内容尚未保存。",
                confirmLabel: "放弃",
                cancelLabel: "继续编辑",
              },
              () => {},
            )
          }
        >
          取消编辑
        </button>
      );
    }
    render(
      <UIProviders>
        <Harness />
      </UIProviders>,
    );
    const trigger = screen.getByRole("button", { name: "取消编辑" });
    await user.click(trigger);
    const dialog = await screen.findByRole("alertdialog", { name: "放弃未保存修改？" });
    await user.click(within(dialog).getByRole("button", { name: "继续编辑" }));
    await waitFor(() => {
      expect(screen.queryByRole("alertdialog", { name: "放弃未保存修改？" })).toBeNull();
      expect(document.activeElement).toBe(trigger);
    });
  });

  it("renders structured EmptyState highlights cleanly without p inside descriptionless simple empty", () => {
    const { container } = render(
      <EmptyState
        title="暂无转发规则"
        highlights={[
          { title: "编排转发拓扑", items: ["选择入口监听", "配置出口链路"] },
        ]}
        action={<button type="button">新建</button>}
      />,
    );
    expect(screen.getByRole("heading", { name: "暂无转发规则" })).toBeTruthy();
    expect(screen.getByRole("heading", { name: "编排转发拓扑" })).toBeTruthy();
    expect(container.querySelectorAll("li")).toHaveLength(2);
    expect(screen.getByRole("button", { name: "新建" })).toBeTruthy();
  });

  it("renders standalone InstanceDetail and returns to inventory cores tab or external returnTo origin", async () => {
    history.replaceState(null, "", "#servers");
    const user = userEvent.setup();
    const host = { id: "h1", name: "东京一区", address: "198.51.100.10", tags: [] };
    const core = { id: "c1", hostId: "h1", name: "Xray 1", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" };
    mountWithFetch(<ServersPage />, (pathname) => {
      if (pathname === "/api/hosts") return json([host]);
      if (pathname === "/api/core-instances") return json([core]);
      if (pathname === "/api/agent/instances/c1/state") {
        return json({ instanceId: "c1", phase: "unregistered" });
      }
      return json([]);
    });

    await user.click(await screen.findByRole("tab", { name: /核心实例/ }));
    const rowOpener = await screen.findByRole("button", { name: /^Xray 1/ });
    await user.click(await screen.findByRole("button", { name: "管理核心" }));
    const detail = await screen.findByRole("region", { name: "东京一区的Xray 1" });
    expect(screen.queryByRole("region", { name: "东京一区" })).toBeNull();
    expect(within(detail).getByRole("button", { name: "东京一区" })).toBeTruthy();
    await user.click(within(detail).getByRole("button", { name: "返回核心实例" }));
    expect(location.hash).toBe("#servers");
    expect(screen.getByRole("tab", { name: /核心实例/ }).getAttribute("aria-selected")).toBe("true");
    await waitFor(() =>
      expect(document.activeElement).toBe(screen.getByRole("button", { name: /^Xray 1/ })),
    );
    expect(rowOpener.isConnected).toBe(false);

    cleanup();
    history.replaceState(null, "", "#servers?host=h1&instance=c1&returnTo=%23routes%3Fdeployment%3Dd1");
    const controller = createWorkspaceHistory({
      isDirty: () => false,
      confirm: () => {},
      accept: () => {},
    });
    const navigateSpy = vi.spyOn(controller, "navigate");
    mountWithFetch(
      <WorkspaceHistoryContext.Provider value={{ current: controller }}>
        <ServersPage />
      </WorkspaceHistoryContext.Provider>,
      (pathname) => {
        if (pathname === "/api/hosts") return json([host]);
        if (pathname === "/api/core-instances") return json([core]);
        if (pathname === "/api/agent/instances/c1/state") {
          return json({ instanceId: "c1", phase: "unregistered" });
        }
        return json([]);
      },
    );
    const externalDetail = await screen.findByRole("region", { name: "东京一区的Xray 1" });
    expect(screen.queryByRole("region", { name: "东京一区" })).toBeNull();
    await user.click(within(externalDetail).getByRole("button", { name: "返回转发路径" }));
    expect(navigateSpy).toHaveBeenCalledWith("#routes?deployment=d1");
    controller.dispose();
  });

  it("structures 编辑监听端点 on managed-xray with capability guidance, borderless fieldsets, and non-sticky footer", async () => {
    history.replaceState(null, "", "#servers");
    const user = userEvent.setup();
    const host = { id: "h1", name: "Edge Host", address: "127.0.0.1", tags: [] };
    const core = { id: "c1", hostId: "h1", name: "Managed Core", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" };
    const endpoint = {
      id: "e1",
      instanceId: "c1",
      name: "Demo Listener",
      authentication: "principals",
      connection: { host: "127.0.0.1", port: 23456, protocol: "vless" },
    };
    mountWithFetch(<ServersPage />, (pathname) => {
      if (pathname === "/api/hosts") return json([host]);
      if (pathname === "/api/core-instances") return json([core]);
      if (pathname === "/api/managed-endpoints") return json([endpoint]);
      if (pathname === `/api/managed-endpoints/${endpoint.id}/reveal`) return json(endpoint);
      return json([]);
    });

    await user.click(await screen.findByRole("tab", { name: /监听端点/ }));
    await user.click(await screen.findByRole("button", { name: "编辑" }));
    const editor = await screen.findByRole("region", { name: "编辑监听端点" });
    const identity = within(editor).getByRole("group", { name: "基本信息与归属" });
    expect(within(identity).getByRole("combobox", { name: "所属核心" }).textContent).toContain("Managed Core");
    expect(within(identity).queryByText(/固定使用 VLESS \+ 标准 TCP/)).toBeNull();
    for (const groupName of ["基本信息与归属", "监听地址", "协议与认证", "传输设置", "连接安全"]) {
      const fieldset = within(editor).getByRole("group", { name: groupName });
      expect(fieldset.tagName).toBe("FIELDSET");
      expect(fieldset.className).not.toContain("border-t");
    }
    const footer = editor.querySelector("[data-task-overlay-footer]")!;
    expect(footer).toBeTruthy();
    expect(footer.className).not.toContain("sticky");
  });

  it("places Xray TCP HTTP header inside 传输设置 and tucks FinalMask into an accordion", async () => {
    history.replaceState(null, "", "#servers");
    const user = userEvent.setup();
    const host = { id: "h1", name: "Edge Host", address: "127.0.0.1", tags: [] };
    const core = { id: "c1", hostId: "h1", name: "Managed Core", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" };
    const endpoint = {
      id: "e1",
      instanceId: "c1",
      name: "Xray Listener",
      authentication: "principals",
      connection: { host: "0.0.0.0", port: 443, protocol: "vless", transport: { type: "tcp" } },
    };
    mountWithFetch(<ServersPage />, (pathname) => {
      if (pathname === "/api/hosts") return json([host]);
      if (pathname === "/api/core-instances") return json([core]);
      if (pathname === "/api/managed-endpoints") return json([endpoint]);
      if (pathname === `/api/managed-endpoints/${endpoint.id}/reveal`) return json(endpoint);
      return json([]);
    });

    await user.click(await screen.findByRole("tab", { name: /监听端点/ }));
    await user.click(await screen.findByRole("button", { name: "编辑" }));
    const editor = await screen.findByRole("region", { name: "编辑监听端点" });
    const protocolGroup = within(editor).getByRole("group", { name: "协议与认证" });
    const transportGroup = within(editor).getByRole("group", { name: "传输设置" });
    expect(within(protocolGroup).queryByRole("switch", { name: "使用 HTTP 头" })).toBeNull();
    expect(within(transportGroup).getByRole("switch", { name: "使用 HTTP 头" })).toBeTruthy();
    const finalMaskToggle = within(transportGroup).getByRole("button", { name: "高级传输掩码（FinalMask JSON）" });
    expect(finalMaskToggle.getAttribute("aria-expanded")).toBe("false");
  });

  it("sections CoreInstance editor fields onto plain TaskPage cards without outer double-card wrapping", async () => {
    history.replaceState(null, "", "#servers");
    const user = userEvent.setup();
    const host = { id: "h1", name: "Edge Host", address: "127.0.0.1", tags: [] };
    mountWithFetch(<ServersPage />, (pathname) => {
      if (pathname === "/api/hosts") return json([host]);
      return json([]);
    });

    await user.click(await screen.findByRole("tab", { name: /核心实例/ }));
    const addButtons = await screen.findAllByRole("button", { name: /添加\s*核心实例/ });
    await user.click(addButtons[0]);
    const editor = await screen.findByRole("region", { name: "添加核心实例" });
    const body = editor.querySelector("[data-task-overlay-body]")!;
    expect(body).toBeTruthy();
    expect(body.getAttribute("data-slot")).toBeNull();
    expect(body.className).not.toContain("bg-card");

    for (const groupName of ["基本信息与核心选择", "流量统计与运行日志", "DNS"]) {
      const fieldset = within(editor).getByRole("group", { name: groupName });
      expect(fieldset.tagName).toBe("FIELDSET");
    }
  });

  it("reveals conditional inputs in SubscriptionDeliverySettings immediately on switch toggle before saving", async () => {
    const user = userEvent.setup();
    mountWithFetch(<SubscriptionDeliverySettings />, () =>
      json({ refreshHours: 6, detectClientFormat: false, builtInProfilePage: true, revision: 1 }),
    );

    const detectSwitch = await screen.findByRole("switch", { name: "自动识别客户端格式" });
    expect(screen.queryByRole("textbox", { name: "Xray JSON 客户端匹配" })).toBeNull();
    await user.click(detectSwitch);
    await user.click(screen.getByRole("button", { name: "高级：客户端匹配与响应头" }));
    expect(screen.getByRole("textbox", { name: "Xray JSON 客户端匹配" })).toBeTruthy();

    const pageSwitch = screen.getByRole("switch", { name: "使用内建订阅说明页" });
    expect(screen.queryByRole("textbox", { name: "订阅说明页链接" })).toBeNull();
    await user.click(pageSwitch);
    expect(screen.getByRole("textbox", { name: "订阅说明页链接" })).toBeTruthy();
  });

  it("omits empty bordered list container on OverviewPage when no active IPs exist", async () => {
    const { container } = mountWithFetch(<OverviewPage />, (pathname) => {
      if (pathname === "/api/me/overview") {
        return json({
          user: { id: "u1", name: "User", enabled: true, quotaBytes: 1024, expiresAt: "2027-01-01T00:00:00Z" },
          service: { id: "svc-1", name: "Pro" },
          status: "active",
          quotaBytes: 1024,
          usage: { rawBytes: 100, weightedBytes: 100 },
          routes: [{ id: "r1", name: "Route 1", rateMicros: 1000000 }],
        });
      }
      if (pathname.startsWith("/api/me/insights")) {
        return json({
          asOf: "2026-12-06T00:00:00Z",
          timezone: "Asia/Shanghai",
          daily: [],
          routes: [{ routeId: "r1", rawBytes: 100, weightedBytes: 100 }],
          admission: { available: true, asOf: "2026-12-06T00:00:00Z", maxLeaseSeconds: 60, onlineIps: [], activeStreams: 0 },
          limits: { onlineIpLimit: 2, connectionLimit: 10, entryRateBps: 0 },
        });
      }
      return json([]);
    });

    expect(await screen.findByText("暂无活跃 IP")).toBeTruthy();
    const deviceHeading = screen.getByRole("heading", { name: "在线设备" });
    const deviceCard = deviceHeading.closest('[data-slot="card"]') ?? container;
    expect(deviceCard.querySelector("ul")).toBeNull();
  });

  it("renders role-appropriate TemplatesPage empty states without passive filler copy", async () => {
    const user = userEvent.setup();
    mountWithFetch(<TemplatesPage admin={false} />, () => json([]));

    expect(await screen.findByRole("heading", { name: "暂无可用模板" })).toBeTruthy();
    expect(screen.queryByText("管理员发布后可用。")).toBeNull();
    expect(screen.queryByRole("button", { name: "发布模板" })).toBeNull();

    await user.click(screen.getByRole("tab", { name: "我的引用" }));
    expect(await screen.findByRole("heading", { name: "暂无模板引用" })).toBeTruthy();
    expect(screen.queryByText("从模板库选择模板并应用。")).toBeNull();
    expect(screen.queryByRole("button", { name: "浏览模板库" })).toBeNull();

    cleanup();
    mountWithFetch(<TemplatesPage admin />, () => json([]));
    expect(await screen.findByRole("heading", { name: "暂无可用模板" })).toBeTruthy();
    expect(screen.queryByText("管理员发布后可用。")).toBeNull();
    expect(screen.getAllByRole("button", { name: "发布模板" })).toHaveLength(1);

    cleanup();
    mountWithFetch(<TemplatesPage admin={false} />, (pathname) => {
      if (pathname === "/api/templates") {
        return json([
          {
            id: "tpl-1",
            name: "Preset 1",
            kind: "processing-preset",
            version: 1,
            publishedAt: "2026-12-06T00:00:00Z",
            spec: { steps: [] },
          },
        ]);
      }
      return json([]);
    });

    await screen.findByRole("button", { name: "Preset 1" });
    await user.click(screen.getByRole("tab", { name: "我的引用" }));
    expect(await screen.findByRole("heading", { name: "暂无模板引用" })).toBeTruthy();
    expect(screen.queryByText("从模板库选择模板并应用。")).toBeNull();
    await user.click(screen.getByRole("button", { name: "浏览模板库" }));
    expect(screen.getByRole("tab", { name: "模板库" }).getAttribute("aria-selected")).toBe("true");
  });

  it("gives notices, confirmation dialogs, and field descriptions breathable spacing and list rhythm", async () => {
    const user = userEvent.setup();
    function RhythmFixture() {
      const confirm = useConfirm();
      const [form] = useForm<{ note: string }>();
      return (
        <div className="space-y-4">
          <Notice tone="warning" title="结构化提醒">
            <p>首句说明影响范围：</p>
            <ul>
              <li>条目一：现有连接按租约结束。</li>
              <li>条目二：未托管凭据需另行撤销。</li>
            </ul>
          </Notice>
          <AppForm form={form} initialValues={{ note: "" }} onFinish={() => {}}>
            <AppField
              name="note"
              label="配置说明"
              description={
                <>
                  <span className="block">首行提示作用范围。</span>
                  <span className="block">第二行解释边界条件。</span>
                </>
              }
            >
              <Input />
            </AppField>
          </AppForm>
          <button
            type="button"
            onClick={() =>
              confirm({
                title: "确认执行此操作？",
                description: (
                  <div className="space-y-2">
                    <p>操作将按以下规则生效：</p>
                    <ul className="list-disc space-y-1 pl-4">
                      <li>规则 A：新请求立即拒绝。</li>
                      <li>规则 B：已有会话保留至过期。</li>
                    </ul>
                  </div>
                ),
                confirmLabel: "继续执行",
              })
            }
          >
            打开确认弹窗
          </button>
        </div>
      );
    }

    render(
      <UIProviders>
        <ConfirmationProvider>
          <RhythmFixture />
        </ConfirmationProvider>
      </UIProviders>,
    );

    const notice = screen.getByText("结构化提醒").closest('[data-slot="alert"]');
    expect(notice?.className).toContain("px-3.5");
    expect(notice?.className).toContain("py-3");
    const noticeDesc = notice?.querySelector('[data-slot="alert-description"]');
    expect(noticeDesc?.className).toContain("space-y-1.5");
    expect(noticeDesc?.className).toContain("leading-relaxed");
    expect(noticeDesc?.className).toContain("[&_ul]:list-disc");
    expect(noticeDesc?.closest("p")).toBeNull();

    const fieldDesc = screen.getByText("首行提示作用范围。").closest('[data-slot="field-description"]');
    expect(fieldDesc?.className).toContain("space-y-1.5");
    expect(fieldDesc?.className).toContain("leading-relaxed");

    await user.click(screen.getByRole("button", { name: "打开确认弹窗" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(dialog.className).toContain("p-5");
    expect(dialog.className).toContain("sm:max-w-md");
    const dialogDesc = dialog.querySelector('[data-slot="alert-dialog-description"]');
    expect(dialogDesc?.className).toContain("space-y-2");
    expect(dialogDesc?.className).toContain("leading-relaxed");
    expect(dialogDesc?.className).toContain("[&_ul]:list-disc");
    expect(within(dialog).getByText("规则 A：新请求立即拒绝。")).toBeTruthy();
    expect(within(dialog).getByText("规则 B：已有会话保留至过期。")).toBeTruthy();
  });

  it("omits empty DataTable chrome in RateSettings and renders concept guides in empty Services and UserGroups", async () => {
    const rateView = mountWithFetch(<RateSettings routes={[]} />, () => json([]));
    expect(await screen.findByRole("tab", { name: "各线路当前倍率总览" })).toBeTruthy();
    await screen.findByRole("heading", { name: "暂无公开线路" });
    expect(screen.queryByRole("table")).toBeNull();
    await userEvent.click(screen.getByRole("tab", { name: "历史倍率记录" }));
    await screen.findByRole("heading", { name: "暂无倍率调整记录" });
    expect(screen.getByText("未单独设置倍率的线路默认按 1×（即实际流量 1:1）扣减额度")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByText(/0 条倍率记录/)).toBeNull();
    expect(screen.queryByRole("button", { name: "显示列" })).toBeNull();
    rateView.unmount();

    const servicesView = mountWithFetch(<AdminPage page="services" />, (pathname) => {
      if (pathname === "/api/state") {
        return json({ nodes: [], users: [], routes: [], revisions: [], capabilities: [] });
      }
      return json([]);
    });
    await screen.findByRole("heading", { name: "暂无服务方案" });
    expect(screen.getByText("定义可复用的流量配额、可用线路与接入限制策略，统一授予用户或用户组。")).toBeTruthy();
    const serviceEmpty = screen.getByRole("heading", { name: "暂无服务方案" }).closest('[data-slot="empty"]')!;
    expect(serviceEmpty.querySelector('[data-slot="empty-guide"]')).toBeNull();
    expect(screen.queryByRole("heading", { level: 3 })).toBeNull();
    const servicePoints = serviceEmpty.querySelector('[data-slot="empty-points"]');
    expect(servicePoints?.querySelectorAll("li")).toHaveLength(2);
    expect(screen.getByText("集中配置周期额度、重置规则、授权线路及在线 IP、并发与速率上限")).toBeTruthy();
    expect(serviceEmpty.querySelector('[data-slot="empty-header"] [data-slot="empty-content"]')).toBeTruthy();
    await userEvent.click(screen.getByRole("tab", { name: "线路扣量倍率" }));
    await userEvent.click(await screen.findByRole("tab", { name: "历史倍率记录" }));
    await screen.findByRole("heading", { name: "暂无倍率调整记录" });
    expect(screen.queryByRole("table")).toBeNull();
    servicesView.unmount();

    const usersView = mountWithFetch(<AdminPage page="users" />, (pathname) => {
      if (pathname === "/api/state") {
        return json({ nodes: [], users: [], routes: [], revisions: [], capabilities: [] });
      }
      return json([]);
    });
    await screen.findByRole("heading", { name: "暂无用户" });
    expect(screen.getByText("直接创建登录账号或签发注册邀请，统一管理成员的登录安全、服务方案、有效期与流量额度。")).toBeTruthy();
    expect(screen.getByText("账号密码重置、两步验证重置、停用与彻底删除均在此页一站完成")).toBeTruthy();
    expect(screen.queryByRole("heading", { level: 3 })).toBeNull();
    expect(screen.queryByRole("table")).toBeNull();
    await userEvent.click(screen.getByRole("tab", { name: "用户组" }));
    await screen.findByRole("heading", { name: "暂无用户组" });
    expect(screen.getByText("将账号归入用户组并绑定服务方案，可按组批量分配线路与额度。")).toBeTruthy();
    expect(screen.getAllByRole("button", { name: "新建用户组" })).toHaveLength(1);
    expect(screen.queryByRole("table")).toBeNull();
    usersView.unmount();
  });

  it("unifies confirmed-empty toolbars, omits empty audit/delivery tables, and aligns EmptyState/InlineEmpty styling", async () => {
    const user = userEvent.setup();
    const emptyStatePayload = { nodes: [], users: [], routes: [], revisions: [], capabilities: [] };

    for (const [page, emptyTitle, searchLabel, refreshLabel, pointText] of [
      ["services", "暂无服务方案", "搜索服务方案", "刷新服务方案", "调整方案内容将同步更新所有关联成员，个别账号仍支持单独覆盖"],
      ["users", "暂无用户", "搜索用户", "刷新用户", "账号密码重置、两步验证重置、停用与彻底删除均在此页一站完成"],
      ["nodes", "暂无连接端点", "搜索连接端点", "刷新连接端点", "受管服务器之间的中转由「线路」直接引用「监听端点」自动生成，无需在此重复添加"],
      ["legacy-routes", "暂无链路配置", "搜索链路配置", "刷新链路配置", "适用于离线导出配置与历史版本留存；如需下发至线上核心，请使用「转发路径」"],
    ] as const) {
      const view = mountWithFetch(<AdminPage page={page} />, (pathname) => {
        if (pathname === "/api/state") return json(emptyStatePayload);
        return json([]);
      });
      await screen.findByRole("heading", { name: emptyTitle });
      expect(screen.getByText(pointText)).toBeTruthy();
      const emptyEl = screen.getByRole("heading", { name: emptyTitle }).closest('[data-slot="empty"]')!;
      expect(emptyEl.querySelector('[data-slot="empty-guide"]')).toBeNull();
      expect(emptyEl.querySelector('[data-slot="empty-header"] [data-slot="empty-content"]')).toBeTruthy();
      expect(screen.queryByRole("heading", { level: 3 })).toBeNull();
      expect(screen.queryByRole("textbox", { name: searchLabel })).toBeNull();
      expect(screen.queryByRole("table")).toBeNull();
      if (refreshLabel) {
        expect(screen.getByRole("button", { name: refreshLabel })).toBeTruthy();
      }
      view.unmount();
    }

    const serversEmptyView = mountWithFetch(<ServersPage />, () => json([]));
    await screen.findByRole("heading", { name: "添加首台服务器" });
    expect(screen.queryByText("暂无服务器")).toBeNull();
    expect(screen.getByRole("button", { name: "保存并生成部署命令" })).toBeTruthy();
    expect(screen.queryByRole("tab")).toBeNull();
    expect(screen.queryByRole("button", { name: "添加服务器" })).toBeNull();
    expect(
      screen.queryByText(
        "仅在控制平面登记主机信息，不会主动连接或修改服务器配置",
      ),
    ).toBeNull();
    expect(screen.getByRole("button", { name: /高级设置：凭据有效期/ })).toBeTruthy();
    serversEmptyView.unmount();

    const serversPopulatedView = mountWithFetch(<ServersPage />, (pathname) => {
      if (pathname === "/api/hosts") {
        return json([{ id: "host-1", name: "Edge Node", address: "192.0.2.1" }]);
      }
      return json([]);
    });
    await screen.findByRole("tab", { name: "服务器 1" });
    await user.click(screen.getByRole("tab", { name: "核心实例 0" }));
    const coresPanel = screen.getByRole("tabpanel", { name: "核心实例 0" });
    await within(coresPanel).findByRole("heading", { name: "暂无核心实例" });
    expect(within(coresPanel).getByRole("button", { name: "添加核心实例" })).toBeTruthy();

    await user.click(screen.getByRole("tab", { name: "监听端点 0" }));
    await screen.findByRole("heading", { name: "暂无监听端点" });
    await user.click(screen.getByRole("button", { name: "前往添加核心实例" }));
    expect(screen.getByRole("tab", { name: "核心实例 0" }).getAttribute("aria-selected")).toBe("true");
    serversPopulatedView.unmount();

    const simpleActionView = render(
      <UIProviders>
        <EmptyState title="简单空状态" action={<button type="button">立即处理</button>} />
      </UIProviders>,
    );
    const simpleEmptyHeader = screen.getByRole("heading", { name: "简单空状态" }).closest('[data-slot="empty-header"]')!;
    expect(simpleEmptyHeader.querySelector('[data-slot="empty-content"]')).toBeTruthy();
    simpleActionView.unmount();

    const activityView = mountWithFetch(<AdminPage page="activity" />, (pathname) => {
      if (pathname === "/api/state") return json(emptyStatePayload);
      return json([]);
    });
    await screen.findByRole("heading", { name: "暂无管理操作记录" });
    expect(screen.getByText("核心配置、服务授权、用量重置与账号安全等管理操作将自动留存审计记录。")).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "链路配置生成记录" }));
    await screen.findByRole("heading", { name: "还没有配置记录" });
    expect(screen.getByText("校验或生成链路配置后，可随时回看当时的配置内容。")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByText(/0 条操作记录/)).toBeNull();
    activityView.unmount();

    const notificationsView = mountWithFetch(<NotificationsAdminPage />, () => json([]));
    await screen.findByRole("heading", { name: "暂无公告" });
    await user.click(screen.getByRole("tab", { name: "发送记录" }));
    await screen.findByRole("heading", { name: "暂无发送记录" });
    expect(screen.getByText("触发站内提醒或外部渠道通知后，可在此检查投递结果与重试状态。")).toBeTruthy();
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.queryByText(/已加载 0 条记录/)).toBeNull();
    notificationsView.unmount();

    const cardAndFilterView = render(
      <UIProviders>
        <Card>
          <CardContent>
            <EmptyState title="紧凑卡片空态" description="内嵌说明。" />
          </CardContent>
        </Card>
        <EmptyState title="没有匹配的服务方案" />
      </UIProviders>,
    );
    const compactEmpty = screen.getByRole("heading", { name: "紧凑卡片空态" }).closest('[data-slot="empty"]')!;
    expect(compactEmpty.className).toContain("[[data-slot=card]_&]:p-0");
    const compactHeader = compactEmpty.querySelector('[data-slot="empty-header"]')!;
    expect(compactHeader.className).not.toContain("self-center");
    const filteredEmpty = screen.getByRole("heading", { name: "没有匹配的服务方案" }).closest('[data-slot="empty"]')!;
    expect(filteredEmpty.querySelector("svg")?.classList.contains("lucide-search")).toBe(true);
    cardAndFilterView.unmount();

    mountWithFetch(<OverviewPage />, (pathname) => {
      if (pathname === "/api/me/overview") {
        return json({
          user: { id: "u1", name: "User", enabled: true, quotaBytes: 1024, expiresAt: "2027-01-01T00:00:00Z" },
          service: { id: "svc-1", name: "Pro" },
          status: "active",
          quotaBytes: 1024,
          usage: { rawBytes: 0, weightedBytes: 0 },
          routes: [],
        });
      }
      if (pathname.startsWith("/api/me/insights")) {
        return json({
          asOf: "2026-12-06T00:00:00Z",
          timezone: "Asia/Shanghai",
          daily: [],
          routes: [],
          admission: { available: true, asOf: "2026-12-06T00:00:00Z", maxLeaseSeconds: 60, onlineIps: [], activeStreams: 0 },
          limits: { onlineIpLimit: 2, connectionLimit: 10, entryRateBps: 0 },
        });
      }
      return json([]);
    });
    for (const label of ["暂无活跃 IP", "尚无客户端订阅", "本周期暂无线路用量记录"]) {
      const node = await screen.findByText(label);
      const inlineBox = node.closest(".inline-empty");
      expect(inlineBox).toBeTruthy();
      expect(inlineBox?.className).toContain("border-dashed");
      expect(inlineBox?.className).toContain("bg-muted/20");
    }
  });

  it("renders live Host Agent online status in ServerCard footer once core, listener, and route are all configured", async () => {
    history.replaceState(null, "", "#servers");
    mountWithFetch(<ServersPage />, async (pathname) => {
      if (pathname === "/api/hosts") {
        return json([
          { id: "host-online", name: "洛杉矶一区", address: "136.175.83.249", group: "US", tags: [] },
          { id: "host-stale", name: "法兰克福一区", address: "38.59.228.190", group: "EU", tags: [] },
        ]);
      }
      if (pathname === "/api/core-instances") {
        return json([
          { id: "core-us", hostId: "host-online", name: "Xray US", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" },
          { id: "core-eu", hostId: "host-stale", name: "Xray EU", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" },
        ]);
      }
      if (pathname === "/api/managed-endpoints") {
        return json([
          { id: "ep-us", instanceId: "core-us", name: "US 443", authentication: "principals", boundRoutes: [{ id: "r-us", name: "US Direct" }], connection: { protocol: "vless", host: "us.example", port: 443 } },
          { id: "ep-eu", instanceId: "core-eu", name: "EU 443", authentication: "principals", boundRoutes: [{ id: "r-eu", name: "EU Direct" }], connection: { protocol: "vless", host: "eu.example", port: 443 } },
        ]);
      }
      if (pathname === "/api/agent/hosts/host-online/state") {
        return json({ nodeId: "host-online", phase: "online" });
      }
      if (pathname === "/api/agent/hosts/host-stale/state") {
        return json({ nodeId: "host-stale", phase: "offline" });
      }
      return json([]);
    });

    const usCard = (await screen.findByRole("button", { name: "进入服务器 洛杉矶一区" })).closest(".server-card") as HTMLElement;
    const euCard = (await screen.findByRole("button", { name: "进入服务器 法兰克福一区" })).closest(".server-card") as HTMLElement;
    await within(usCard).findByText("Agent 在线");
    await within(euCard).findByText("Agent 连接已中断");
    expect(screen.queryByText(/查看配置与节点上报/)).toBeNull();
    expect(within(usCard).queryByText("已就绪")).toBeNull();
  });
});
