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
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import type { ReactNode } from "react";
import Workspace from "./App";
import { AdminPage } from "./Admin";
import { ServersPage } from "./Infrastructure";
import { NotificationsAdminPage } from "./Notifications";
import { OverviewPage } from "./OverviewPage";
import { ProfileEditor } from "./Profiles";
import { PublishedRoutesPage } from "./PublishedRoutes";
import { CollectionsPage, SourcesPage } from "./Sources";
import { SubscriptionsPage } from "./Subscriptions";
import { TemplatesPage } from "./Templates";
import { beginNavigationReview } from "./navigation";
import { UIProviders } from "./ui-patterns/providers";

const json = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const clients: QueryClient[] = [];

function mount(node: ReactNode, routes: Record<string, { body: unknown; status?: number }> = {}) {
  const fetcher = vi.fn(async (input: RequestInfo | URL, _init?: RequestInit) => {
    const pathname = new URL(String(input), "http://localhost").pathname;
    if (pathname in routes) {
      const entry = routes[pathname];
      return json(entry.body, entry.status ?? 200);
    }
    return json([]);
  });
  vi.stubGlobal("fetch", fetcher);
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  clients.push(client);
  return render(
    <QueryClientProvider client={client}>
      <UIProviders>{node}</UIProviders>
    </QueryClientProvider>,
  );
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
});

afterEach(() => {
  cleanup();
  clients.splice(0).forEach((c) => c.clear());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  location.hash = "";
});

describe("UI polish & workflow simplifications", () => {
  it("mounts UIProviders and handles login typing without React 19 script/controlled warnings", async () => {
    const errorSpy = vi.spyOn(console, "error").mockImplementation(() => {});
    mount(<Workspace />, {
      "/api/auth/me": { status: 401, body: { error: "unauthorized" } },
      "/api/branding": {
        body: { name: "RouteWeaver", timezone: "UTC+8", registration: "invite" },
      },
    });
    const username = await screen.findByRole("textbox", { name: "账号" });
    const password = screen.getByLabelText("密码", { selector: "input" });
    const user = userEvent.setup();
    await user.type(username, "alice");
    await user.type(password, "local-demo-pass");

    const reactMessages = errorSpy.mock.calls
      .map((args) => args.map(String).join(" "))
      .filter((msg) =>
        /Encountered a script tag|uncontrolled input to be controlled/i.test(msg),
      );
    expect(reactMessages).toEqual([]);
  });

  it("renders actionable onboarding on #overview when client subscriptions are empty", async () => {
    mount(<OverviewPage />, {
      "/api/me/overview": {
        body: {
          user: {
            id: "u1",
            name: "Alice",
            role: "member",
            expiresAt: "2027-01-01T00:00:00Z",
          },
          status: "active",
          quotaBytes: 1024 * 1024 * 1024,
          usage: { rawBytes: 0, weightedBytes: 0 },
          routes: [],
        },
      },
      "/api/me/outputs": { body: [] },
      "/api/me/profiles": { body: [] },
      "/api/me/actions": {
        body: {
          asOf: "2026-11-15T08:00:00Z",
          items: [],
          partial: false,
          uncheckedOutputs: [],
          platformRouteIds: [],
          platformRoutesComplete: true,
        },
      },
      "/api/me/output-usage": {
        body: {
          scope: "current-cycle",
          complete: true,
          period: "current-cycle",
          outputs: [],
          unattributedRawBytes: 0,
        },
      },
      "/api/me/subscription-fetches": { body: { items: [] } },
      "/api/me/insights": {
        body: {
          timezone: "Asia/Shanghai",
          availableWindowDays: 30,
          daily: [],
          routes: [],
          admission: {
            available: true,
            asOf: "2026-11-15T08:00:00Z",
            onlineIps: [],
            activeStreams: 0,
          },
          limits: { onlineIpLimit: 3, connectionLimit: 0, entryRateBps: 0 },
        },
      },
    });

    await screen.findByText("尚无客户端订阅");
    expect(
      screen.getByRole("button", { name: "管理全部订阅" }).getAttribute("data-variant"),
    ).toBe("outline");
    const createFirst = screen.getByRole("button", { name: "创建首个订阅" });
    expect(createFirst.getAttribute("data-variant")).toBe("default");
    const importSource = screen.getByRole("button", { name: "导入订阅来源" });
    expect(importSource.getAttribute("data-variant")).toBe("outline");

    fireEvent.click(createFirst);
    expect(location.hash).toBe("#subscriptions");
    fireEvent.click(importSource);
    expect(location.hash).toBe("#sources");
  });

  it("lets users create a profile directly from an enabled #sources row menu", async () => {
    const onCreateProfile = vi.fn();
    mount(<SourcesPage onCreateProfile={onCreateProfile} />, {
      "/api/me/sources": {
        body: [
          {
            id: "src-hk",
            name: "Hong Kong Upstream",
            kind: "url",
            url: "https://example.test/sub",
            enabled: true,
            updatedAt: "2026-11-15T08:00:00Z",
            snapshot: { endpoints: [{ id: "e1", name: "HK 01" }] },
          },
        ],
      },
    });

    const trigger = await screen.findByRole("button", {
      name: "更多操作 Hong Kong Upstream",
    });
    const user = userEvent.setup();
    await user.click(trigger);
    const item = await screen.findByRole("menuitem", {
      name: /用此来源新建分流配置/,
    });
    await user.click(item);
    expect(onCreateProfile).toHaveBeenCalledWith("src-hk");
  });

  it("uses single-primary CTA in #collections empty state, right-aligns 操作, and opens edit on name click", async () => {
    const emptyRender = mount(<CollectionsPage />, {
      "/api/me/collections": { body: [] },
    });
    await screen.findByText("暂无节点集合");
    const buttons = screen.getAllByRole("button", { name: "新建集合" });
    expect(buttons).toHaveLength(2);
    expect(buttons[0].getAttribute("data-variant")).toBe("default");
    expect(buttons[1].getAttribute("data-variant")).toBe("outline");

    emptyRender.unmount();
    cleanup();
    clients.splice(0).forEach((c) => c.clear());

    mount(<CollectionsPage />, {
      "/api/me/collections": {
        body: [
          {
            id: "col-1",
            name: "Asia Nodes",
            sources: [{ sourceId: "src-1", steps: [] }],
            steps: [],
          },
        ],
      },
    });
    const nameBtn = await screen.findByRole("button", { name: "Asia Nodes" });
    const actionsHeader = screen.getByRole("columnheader", { name: "操作" });
    expect(actionsHeader.className).toContain("text-right");

    const user = userEvent.setup();
    await user.click(nameBtn);
    expect(await screen.findByRole("dialog", { name: "Asia Nodes" })).toBeTruthy();
  });

  it("prefills #published-routes?createDeployment=<id> cleanly without stale-source warnings", async () => {
    location.hash = "#published-routes?createDeployment=dep-1";
    mount(<PublishedRoutesPage />, {
      "/api/published-routes": { body: [] },
      "/api/hosts": {
        body: [{ id: "h1", name: "FRA Edge", address: "127.0.0.1" }],
      },
      "/api/core-instances": {
        body: [{ id: "c1", hostId: "h1", adapterId: "xray", version: "1.8" }],
      },
      "/api/managed-endpoints": {
        body: [
          {
            id: "ep1",
            name: "VLESS In",
            instanceId: "c1",
            connection: { protocol: "vless", host: "0.0.0.0", port: 20443 },
          },
        ],
      },
      "/api/server-deployments": {
        body: [
          {
            id: "dep-1",
            name: "EU Direct",
            revisionToken: "rev-1",
            ir: {
              schemaVersion: 1,
              programs: [
                {
                  instance: {
                    id: "c1",
                    hostId: "h1",
                    adapterId: "xray",
                    version: "1.8",
                  },
                  listener: {
                    id: "ep1",
                    name: "VLESS In",
                    instanceId: "c1",
                    connection: {
                      protocol: "vless",
                      host: "0.0.0.0",
                      port: 20443,
                    },
                    authentication: "principals",
                  },
                },
              ],
            },
          },
        ],
      },
    });

    const dialog = await screen.findByRole("region", { name: "配置公开线路" });
    expect(
      (within(dialog).getByLabelText("对外域名或 IP") as HTMLInputElement).value,
    ).toBe("127.0.0.1");
    expect(
      (within(dialog).getByLabelText("对外端口") as HTMLInputElement).value,
    ).toBe("20443");
    expect(within(dialog).queryByText(/转发路径已变化/)).toBeNull();
  });

  it("opens global quick-jump palette with Ctrl+K, filters by capability keywords, and navigates", async () => {
    location.hash = "#overview";
    mount(<Workspace />, {
      "/api/auth/me": {
        body: {
          user: { id: "admin-1", name: "Admin", role: "admin" },
          csrfToken: "csrf-1",
        },
      },
      "/api/branding": {
        body: { name: "RouteWeaver", timezone: "UTC+8", registration: "invite" },
      },
      "/api/me/overview": {
        body: {
          user: { id: "admin-1", name: "Admin", role: "admin" },
          status: "active",
          quotaBytes: 0,
          usage: { rawBytes: 0, weightedBytes: 0 },
          routes: [],
        },
      },
      "/api/me/outputs": { body: [] },
      "/api/me/insights": {
        body: {
          timezone: "Asia/Shanghai",
          availableWindowDays: 30,
          daily: [],
          routes: [],
          admission: {
            available: false,
            asOf: "2026-11-15T08:00:00Z",
            onlineIps: [],
            activeStreams: 0,
          },
          limits: { onlineIpLimit: 0, connectionLimit: 0, entryRateBps: 0 },
        },
      },
      "/api/state": {
        body: {
          nodes: [],
          users: [],
          routes: [],
          revisions: [],
          capabilities: [],
          deploymentAvailable: true,
        },
      },
    });

    await screen.findByRole("button", { name: "快速跳转" });
    expect(
      screen.queryByText("搜索工作空间页面、常用任务或界面外观"),
    ).toBeNull();
    fireEvent.keyDown(window, { key: "k", ctrlKey: true });

    const palette = await screen.findByRole("dialog", { name: "快速跳转" });
    const search = within(palette).getByRole("combobox", {
      name: "快速跳转",
    });
    const user = userEvent.setup();
    await user.type(search, "倍率");

    const serviceOption = await within(palette).findByRole("option", {
      name: /服务方案/,
    });
    await user.click(serviceOption);

    await waitFor(() => expect(location.hash).toBe("#services"));
  });

  it("lets users jump directly from #overview to subscription access dialog and from #collections to a collection-based profile", async () => {
    const overviewMount = mount(<OverviewPage />, {
      "/api/me/overview": {
        body: {
          user: { id: "u1", name: "Alice", role: "member" },
          status: "active",
          quotaBytes: 1024 * 1024 * 1024,
          usage: { rawBytes: 0, weightedBytes: 0 },
          routes: [],
        },
      },
      "/api/me/outputs": {
        body: [
          {
            id: "out-1",
            name: "Laptop Mihomo",
            profileId: "prof-1",
            target: { adapterId: "mihomo", version: "1.19.32" },
            mode: "full",
            status: "published",
          },
        ],
      },
      "/api/me/profiles": { body: [] },
      "/api/me/actions": {
        body: {
          asOf: "2026-11-15T08:00:00Z",
          items: [],
          partial: false,
          uncheckedOutputs: [],
          platformRouteIds: [],
          platformRoutesComplete: true,
        },
      },
      "/api/me/output-usage": {
        body: {
          scope: "current-cycle",
          complete: true,
          period: "current-cycle",
          outputs: [],
          unattributedRawBytes: 0,
        },
      },
      "/api/me/subscription-fetches": { body: { items: [] } },
      "/api/me/insights": {
        body: {
          timezone: "Asia/Shanghai",
          availableWindowDays: 30,
          daily: [],
          routes: [],
          admission: {
            available: false,
            asOf: "2026-11-15T08:00:00Z",
            onlineIps: [],
            activeStreams: 0,
          },
          limits: { onlineIpLimit: 0, connectionLimit: 0, entryRateBps: 0 },
        },
      },
    });

    const getSub = await screen.findByRole("button", {
      name: "获取订阅 Laptop Mihomo",
    });
    expect(getSub.getAttribute("data-variant")).toBe("outline");
    fireEvent.click(getSub);
    expect(location.hash).toBe("#subscriptions?access=out-1");

    overviewMount.unmount();
    cleanup();
    clients.splice(0).forEach((c) => c.clear());

    mount(<SubscriptionsPage />, {
      "/api/me/outputs": {
        body: [
          {
            id: "out-1",
            name: "Laptop Mihomo",
            profileId: "prof-1",
            target: { adapterId: "mihomo", version: "1.19.32" },
            mode: "full",
            status: "published",
          },
        ],
      },
      "/api/me/outputs/out-1/access": {
        body: {
          output: {
            id: "out-1",
            name: "Laptop Mihomo",
            profileId: "prof-1",
            target: { adapterId: "mihomo", version: "1.19.32" },
            mode: "full",
            status: "published",
          },
          feedURL: "https://sub.example.test/feed/tok-1",
          delivery: "feed",
        },
      },
      "/api/me/profiles": { body: [] },
      "/api/me/openvpn-entries": { body: [] },
      "/api/me/overview": {
        body: {
          user: { id: "u1", name: "Alice", role: "member" },
          status: "active",
          quotaBytes: 0,
          usage: { rawBytes: 0, weightedBytes: 0 },
          routes: [],
        },
      },
    });

    const accessDialog = await screen.findByRole("dialog", {
      name: "获取「Laptop Mihomo」",
    });
    const linkInput = (await within(accessDialog).findByRole("textbox", {
      name: "订阅链接",
    })) as HTMLInputElement;
    expect(linkInput.value).toBe("https://sub.example.test/feed/tok-1");
    expect(location.hash).toBe("#subscriptions");

    cleanup();
    clients.splice(0).forEach((c) => c.clear());

    location.hash = "#collections";
    mount(<Workspace />, {
      "/api/auth/me": {
        body: {
          user: { id: "u1", name: "Alice", role: "member" },
          csrfToken: "csrf-1",
        },
      },
      "/api/branding": {
        body: { name: "RouteWeaver", timezone: "UTC+8", registration: "invite" },
      },
      "/api/me/collections": {
        body: [
          {
            id: "col-asia",
            name: "Asia Nodes",
            sources: [{ sourceId: "src-1", steps: [] }],
            steps: [],
          },
        ],
      },
      "/api/me/sources": { body: [] },
      "/api/me/profiles": { body: [] },
      "/api/me/outputs": { body: [] },
      "/api/me/openvpn-entries": { body: [] },
      "/api/me/overview": {
        body: {
          user: { id: "u1", name: "Alice", role: "member" },
          status: "active",
          quotaBytes: 0,
          usage: { rawBytes: 0, weightedBytes: 0 },
          routes: [],
        },
      },
    });

    const createFromCol = await screen.findByRole("button", {
      name: "用集合 Asia Nodes 新建分流配置",
    });
    const user = userEvent.setup();
    await user.click(createFromCol);

    await screen.findByRole("textbox", { name: "配置名称" });
    await screen.findByRole("combobox", { name: "复用节点集合" });
    expect(location.hash).toBe("#subscriptions");
  });

  it("allows Managed-Xray deployment route prefill and closes cleanly on Cancel without edits", async () => {
    location.hash = "#published-routes?createDeployment=dep-managed";
    mount(<PublishedRoutesPage />, {
      "/api/published-routes": { body: [] },
      "/api/hosts": {
        body: [{ id: "h1", name: "FRA Managed", address: "127.0.0.1" }],
      },
      "/api/core-instances": {
        body: [
          {
            id: "c1",
            hostId: "h1",
            adapterId: "routeweaver/managed-xray",
            version: "26.10.31-rw1",
          },
        ],
      },
      "/api/managed-endpoints": {
        body: [
          {
            id: "ep1",
            name: "VLESS Entry",
            instanceId: "c1",
            connection: { protocol: "vless", host: "0.0.0.0", port: 23456 },
            authentication: "principals",
          },
        ],
      },
      "/api/server-deployments": {
        body: [
          {
            id: "dep-managed",
            name: "Managed Path",
            status: "draft",
            revisionToken: "rev-managed",
            diagnostics: [
              "MANAGED_PRINCIPALS_REQUIRED: authenticated VLESS, VMess or Trojan TCP/TLS principals required",
            ],
            ir: {
              schemaVersion: "1.0",
              id: "dep-managed",
              topologyRevision: "t1",
              programs: [
                {
                  instance: {
                    id: "c1",
                    hostId: "h1",
                    adapterId: "routeweaver/managed-xray",
                    version: "26.10.31-rw1",
                  },
                  listener: {
                    id: "ep1",
                    name: "VLESS Entry",
                    instanceId: "c1",
                    connection: { protocol: "vless", host: "0.0.0.0", port: 23456 },
                    authentication: "principals",
                  },
                },
              ],
            },
          },
        ],
      },
    });

    const dialog = await screen.findByRole("region", { name: "配置公开线路" });
    expect(
      (within(dialog).getByLabelText("对外域名或 IP") as HTMLInputElement).value,
    ).toBe("127.0.0.1");
    expect(
      (within(dialog).getByLabelText("对外端口") as HTMLInputElement).value,
    ).toBe("23456");

    const user = userEvent.setup();
    await user.click(within(dialog).getByRole("button", { name: "取消" }));
    await waitFor(() =>
      expect(screen.queryByRole("alertdialog", { name: "放弃未保存的公开线路修改？" })).toBeNull(),
    );
    await waitFor(() =>
      expect(screen.queryByRole("region", { name: "配置公开线路" })).toBeNull(),
    );

    await user.click(
      await screen.findByRole("button", { name: "配置公开线路" }),
    );
    const reopened = await screen.findByRole("region", { name: "配置公开线路" });
    await user.type(within(reopened).getByLabelText("线路名称"), "EU Line");
    await user.click(within(reopened).getByRole("button", { name: "取消" }));
    expect(
      await screen.findByRole("alertdialog", { name: "放弃未保存的公开线路修改？" }),
    ).toBeTruthy();
  });

  it("retires ProfileEditor local discard confirmation when navigation review or unmount runs", async () => {
    const onClose = vi.fn();
    const { unmount } = mount(
      <ProfileEditor
        initial={{
          id: "prof-1",
          name: "Daily",
          target: { adapterId: "mihomo", version: "1.19.32" },
          mode: "full",
          ir: {
            schemaVersion: "1.0",
            id: "prof-1",
            name: "Daily",
            ownerId: "u1",
            revision: "1",
            endpoints: [],
            groups: [],
            rules: [],
            resources: [],
            defaultAction: { kind: "direct" },
            runtime: { mixedPort: 7890 },
          },
        }}
        isNew={false}
        onClose={onClose}
      />,
      {
        "/api/me/outputs": { body: [] },
        "/api/me/sources": { body: [] },
        "/api/me/collections": { body: [] },
        "/api/me/resources": { body: [] },
        "/api/me/platform-entries": { body: [] },
      },
    );

    const user = userEvent.setup();
    const nameInput = await screen.findByRole("textbox", { name: "配置名称" });
    await user.type(nameInput, " Edited");
    await user.click(screen.getByRole("button", { name: "返回" }));
    await screen.findByRole("alertdialog", { name: "放弃未保存的修改？" });

    beginNavigationReview();
    await waitFor(() =>
      expect(
        screen.queryByRole("alertdialog", { name: "放弃未保存的修改？" }),
      ).toBeNull(),
    );

    await user.click(screen.getByRole("button", { name: "返回" }));
    await screen.findByRole("alertdialog", { name: "放弃未保存的修改？" });
    unmount();
    expect(
      screen.queryByRole("alertdialog", { name: "放弃未保存的修改？" }),
    ).toBeNull();
  });

  it("surfaces 授权与续期 directly on #users rows and inside user editor, and makes plan/template/announcement/listener names clickable", async () => {
    const adminMount = mount(<AdminPage page="users" />, {
      "/api/state": {
        body: {
          users: [
            {
              id: "u1",
              name: "Alice Member",
              enabled: true,
              quotaBytes: 10 * 1024 ** 3,
              usedBytes: 0,
            },
          ],
          nodes: [],
          routes: [],
          revisions: [],
          capabilities: [],
          deploymentAvailable: true,
        },
      },
      "/api/services": {
        body: [
          {
            id: "svc-1",
            name: "Pro Plan",
            quotaBytes: 100 * 1024 ** 3,
            routeIds: [],
            cycle: { mode: "monthly", day: 1, timezone: "UTC+8" },
          },
        ],
      },
      "/api/published-routes": { body: [] },
      "/api/access-policy/groups": { body: [] },
      "/api/access-policy/edit-context/entitlement/u1": {
        body: {
          target: { kind: "entitlement", id: "u1" },
          precondition: { exists: false, revision: "r0" },
          policy: {
            serviceId: "",
            routeIds: [],
            quotaBytes: 10 * 1024 ** 3,
            onlineIpLimit: 0,
            connectionLimit: 0,
            entryRateBps: 0,
            status: "active",
            entitlement: {
              startsAt: "2026-11-01T00:00:00Z",
              cycle: { mode: "monthly", day: 1, timezone: "UTC+8" },
            },
            provenance: {},
          },
        },
      },
    });

    const directGrantBtn = await screen.findByRole("button", { name: "授权与续期" });
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Alice Member" }));
    const editUserDialog = await screen.findByRole("dialog", { name: "编辑用户" });
    const openGrantFromEdit = within(editUserDialog).getByRole("button", {
      name: "打开授权与续期",
    });
    await user.click(openGrantFromEdit);
    expect(
      await screen.findByRole("dialog", { name: "Alice Member 的服务授权" }),
    ).toBeTruthy();
    expect(directGrantBtn).toBeTruthy();

    adminMount.unmount();
    cleanup();
    clients.splice(0).forEach((c) => c.clear());

    const svcMount = mount(<AdminPage page="services" />, {
      "/api/state": {
        body: { users: [], nodes: [], routes: [], revisions: [], capabilities: [] },
      },
      "/api/services": {
        body: [
          {
            id: "svc-1",
            name: "Pro Plan",
            quotaBytes: 100 * 1024 ** 3,
            routeIds: [],
            cycle: { mode: "monthly", day: 1, timezone: "UTC+8" },
          },
        ],
      },
      "/api/published-routes": { body: [] },
    });
    expect(await screen.findByRole("button", { name: "Pro Plan" })).toBeTruthy();

    svcMount.unmount();
    cleanup();
    clients.splice(0).forEach((c) => c.clear());

    const infraMount = mount(<ServersPage />, {
      "/api/hosts": {
        body: [{ id: "h1", name: "Edge Host", address: "127.0.0.1" }],
      },
      "/api/core-instances": {
        body: [
          {
            id: "c1",
            hostId: "h1",
            adapterId: "routeweaver/managed-xray",
            version: "26.10.31-rw1",
          },
        ],
      },
      "/api/managed-endpoints": {
        body: [
          {
            id: "ep1",
            name: "Entry SOCKS",
            instanceId: "c1",
            authentication: "principals",
            connection: { protocol: "socks", host: "127.0.0.1", port: 10801 },
          },
        ],
      },
      "/api/links": { body: [] },
      "/api/server-deployments": { body: [] },
    });

    await user.click(await screen.findByRole("tab", { name: /监听端点/ }));
    expect(await screen.findByRole("button", { name: "Entry SOCKS" })).toBeTruthy();
    const createPathLink = screen.getByRole("link", {
      name: "用 Entry SOCKS 创建线路",
    });
    expect(createPathLink.getAttribute("href")).toContain(
      "entryEndpoint=ep1",
    );

    infraMount.unmount();
    cleanup();
    clients.splice(0).forEach((c) => c.clear());

    const tplMount = mount(<TemplatesPage admin={false} />, {
      "/api/templates": {
        body: [
          {
            id: "tpl-1",
            name: "Standard Preset",
            kind: "processing-preset",
            version: 1,
            spec: { steps: [] },
          },
        ],
      },
      "/api/me/template-bindings": { body: [] },
      "/api/me/profiles": { body: [] },
      "/api/me/collections": { body: [] },
    });
    expect(await screen.findByRole("button", { name: "Standard Preset" })).toBeTruthy();

    tplMount.unmount();
    cleanup();
    clients.splice(0).forEach((c) => c.clear());

    mount(<NotificationsAdminPage />, {
      "/api/admin/announcements": {
        body: [
          {
            id: "ann-1",
            title: "Scheduled Maintenance",
            body: "Details",
            audience: "all",
            userIds: [],
            startsAt: "2026-11-01T00:00:00Z",
            expiresAt: "2026-12-31T00:00:00Z",
            enabled: true,
          },
        ],
      },
      "/api/admin/notification-channels": { body: [] },
    });
    expect(
      await screen.findByRole("button", { name: "Scheduled Maintenance" }),
    ).toBeTruthy();
  });
});
