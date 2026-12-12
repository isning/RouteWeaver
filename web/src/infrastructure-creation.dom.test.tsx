// @vitest-environment jsdom
import {
  afterEach,
  beforeAll,
  beforeEach,
  describe,
  expect,
  it,
  vi,
} from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { ConfirmationProvider } from "@/ui-patterns/confirmations";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ServersPage } from "./Infrastructure";
import { SessionBoundary } from "./SessionBoundary";
import { getNavigationWarning, hasUnsavedChanges } from "./navigation";
import type { CoreInstance, HostRecord, ManagedEndpoint } from "./types";
import { ownedClickScenario } from "./test-support/owned-click-scenario";

const hosts: HostRecord[] = [
  { id: "host-fra", name: "Frankfurt", address: "fra.example.com" },
  { id: "host-tyo", name: "Tokyo", address: "tyo.example.com" },
  { id: "host-empty", name: "Empty server", address: "empty.example.com" },
];
const instances: CoreInstance[] = [
  {
    id: "core-fra-1",
    hostId: "host-fra",
    name: "FRA primary",
    adapterId: "routeweaver/managed-sing-box",
    version: "1.14.4-rw1",
  },
  {
    id: "core-tyo-1",
    hostId: "host-tyo",
    name: "Tokyo primary",
    adapterId: "routeweaver/managed-xray",
    version: "26.10.31-rw1",
  },
  {
    id: "core-tyo-2",
    hostId: "host-tyo",
    name: "Tokyo secondary",
    adapterId: "routeweaver/managed-xray",
    version: "26.10.31-rw1",
  },
];
const json = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json" },
  });
function inventoryAPI({
  cores = instances,
  endpoints = [],
  observationError = false,
  certificates = [],
}: {
  cores?: CoreInstance[];
  endpoints?: ManagedEndpoint[];
  observationError?: boolean;
  certificates?: { id: string; name: string; expiresAt: string; validFrom?: string; dnsNames?: string[] }[];
} = {}) {
  const currentCores = [...cores];
  const currentHosts = [...hosts];
  const writes: { path: string; value: Record<string, unknown> }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const path = String(url);
      if (/\/api\/agent\/hosts\/[^/]+\/state$/.test(path)) return json({ nodeId: path.split("/").at(-2), phase: "unregistered" });
      if (path === "/api/auth/me") return json({
        user: { id: "fixture-admin", name: "Fixture admin", role: "admin" },
        csrfToken: "synthetic-session",
      });
      if (path.endsWith("/impact"))
        return json({
          endpoint: JSON.parse(init.body),
          proposed: {
            ...JSON.parse(init.body),
            ...JSON.parse(init.body).connection,
          },
          changedFields: ["连接参数"],
          deployments: [],
          routes: [],
          links: [],
          reviewToken: "fixture-impact",
        });
      if (path === "/api/managed-endpoints/reality-keys") return json({
        privateKey: "synthetic-private-key",
        publicKey: "synthetic-public-key",
        shortId: "0123456789abcdef",
      });
      if (init?.method === "POST" || init?.method === "PUT") {
        const value = JSON.parse(init.body);
        writes.push({ path, value });
        if (path === "/api/core-instances" && init.method === "POST")
          currentCores.push(value as CoreInstance);
        if (path === "/api/hosts" && init.method === "POST")
          currentHosts.push(value as HostRecord);
        if (path === "/api/agent/hosts/enrollments") return json({ scope: { nodeId: value.nodeId, enrollmentEpoch: "synthetic" }, token: "synthetic-token" });
        return json(value);
      }
      if (path.endsWith("/reveal"))
        return json(endpoints.find((e) => path.includes(e.id)));
      if (path === "/api/server-tls-certificates") return json(certificates);
      if (path === "/api/hosts") return json(currentHosts);
      if (path === "/api/core-instances") return json(currentCores);
      if (path === "/api/managed-endpoints") return json(endpoints);
      if (path.includes("/observability"))
        return observationError
          ? json({ error: "资源数据暂时不可用" }, 503)
          : json({ config: {} });
      return json([]);
    }),
  );
  return writes;
}
function mount(withSession = false) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={client}>
      <ConfirmationProvider>
        {withSession
          ? <SessionBoundary login={() => <p>Login required</p>}><ServersPage /></SessionBoundary>
          : <ServersPage />}
      </ConfirmationProvider>
    </QueryClientProvider>,
  );
}
beforeAll(() => {
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: vi.fn().mockImplementation((query) => ({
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
  const original = window.getComputedStyle;
  window.getComputedStyle = (element) => original(element);
});
// rc-util deliberately reuses "test-id" in test mode, breaking nested dialog labels.
// Exercise the production-style unique React IDs for the drawer/editor journey.
beforeEach(() => { history.replaceState(null, "", "#servers"); vi.stubEnv("NODE_ENV", "development"); });
afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

describe("infrastructure creation user tasks", () => {
  it.each([
    { adapterId: "routeweaver/managed-sing-box", label: "受管 sing-box", version: "1.14.4-rw1" },
    { adapterId: "routeweaver/managed-xray", label: "受管 Xray", version: "26.10.31-rw1" },
  ])(
    "creates $adapterId with its current independent version",
    async ({ adapterId, label, version }) => {
      const writes = inventoryAPI();
      mount();
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "Tokyo" }));
      await user.click(
        within(screen.getByRole("region", { name: "Tokyo" })).getByRole(
          "button",
          { name: "添加核心" },
        ),
      );
      const editor = within(
        await screen.findByRole("region", { name: "添加核心实例" }),
      );
      if (adapterId !== "routeweaver/managed-sing-box") {
        await user.click(editor.getByLabelText("核心家族"));
        await user.click(
          await screen.findByText(label, { selector: "[cmdk-item] span" }),
        );
      }
      expect(editor.getByLabelText("核心版本").textContent).toContain(version);
      await user.click(editor.getByRole("button", { name: /保\s*存/ }));
      await waitFor(() => expect(writes).toHaveLength(1));
      expect(writes[0].value).toMatchObject({
        adapterId,
        version,
        hostId: "host-tyo",
      });
    },
  );

  it.each(
    [
      {
        name: "FRA primary",
        version: "1.14.4-rw1",
        adapterId: "routeweaver/managed-sing-box",
      },
      {
        name: "Tokyo primary",
        version: "26.10.31-rw1",
        adapterId: "routeweaver/managed-xray",
      },
    ].flatMap((core) => [
      { ...core, reselectFamily: false, interaction: "editing its name" },
      { ...core, reselectFamily: true, interaction: "reselecting its family" },
    ]),
  )(
    "preserves $name's saved version when $interaction",
    async ({ name, version, adapterId, reselectFamily }) => {
      const writes = inventoryAPI();
      mount();
      const user = userEvent.setup();
      await user.click(await screen.findByRole("tab", { name: "核心实例 3" }));
      await user.click(
        await screen.findByRole("button", { name: `编辑 ${name}` }),
      );
      const editor = within(
        await screen.findByRole("region", { name: "编辑核心实例" }),
      );
      expect(editor.getByLabelText("核心版本").textContent).toContain(version);
      if (reselectFamily) {
        await user.click(editor.getByLabelText("核心家族"));
        const label = adapterId === "routeweaver/managed-xray" ? "受管 Xray" : "受管 sing-box";
        await user.click(
          await screen.findByText(label, { selector: "[cmdk-item] span" }),
        );
        expect(editor.getByLabelText("核心版本").textContent).toContain(
          version,
        );
      }
      await user.clear(editor.getByLabelText("实例名称"));
      await user.type(editor.getByLabelText("实例名称"), `${name} renamed`);
      await user.click(editor.getByRole("button", { name: /保\s*存/ }));
      await waitFor(() => expect(writes).toHaveLength(1));
      expect(writes[0].value).toMatchObject({
        adapterId,
        version,
        name: `${name} renamed`,
      });
    },
  );

  it("does not warn after restoring an existing server name to its saved value", async () => {
    inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "编辑服务器 Frankfurt" }),
    );
    const editor = within(
      await screen.findByRole("dialog", { name: "编辑服务器" }),
    );
    await user.clear(editor.getByLabelText("服务器名称"));
    await user.type(editor.getByLabelText("服务器名称"), "Temporary");
    await user.clear(editor.getByLabelText("服务器名称"));
    await user.type(editor.getByLabelText("服务器名称"), "Frankfurt");
    await user.click(editor.getByRole("button", { name: /取\s*消/ }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.queryByText("放弃尚未保存的配置修改？")).toBeNull();
  });

  it("protects unsaved inventory input on cancel and defaults to continuing editing", async () => {
    inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "添加服务器" }));
    const editor = within(
      await screen.findByRole("dialog", { name: "添加服务器" }),
    );
    await user.type(editor.getByLabelText("服务器名称"), "Keep my host draft");
    const unload = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(unload);
    expect(unload.defaultPrevented).toBe(true);
    await user.click(editor.getByRole("button", { name: /取\s*消/ }));
    const keep = await screen.findByRole("button", { name: "继续编辑" });
    await waitFor(() => expect(document.activeElement).toBe(keep));
    await user.keyboard("{Enter}");
    expect(
      (editor.getByLabelText("服务器名称") as HTMLInputElement).value,
    ).toBe("Keep my host draft");
    await user.click(editor.getByRole("button", { name: /取\s*消/ }));
    await user.click(await screen.findByRole("button", { name: "放弃修改" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    const after = new Event("beforeunload", { cancelable: true });
    window.dispatchEvent(after);
    expect(after.defaultPrevented).toBe(false);
    await user.click(screen.getByRole("button", { name: "添加服务器" }));
    expect(
      (screen.getByLabelText("服务器名称") as HTMLInputElement).value,
    ).toBe("");
  });

  it("continues from a newly saved server to core setup without finding it again", async () => {
    const writes = inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "添加服务器" }));
    const editor = within(
      await screen.findByRole("dialog", { name: "添加服务器" }),
    );
    await user.type(editor.getByLabelText("服务器名称"), "New London");
    await user.type(
      editor.getByLabelText("服务器连接地址"),
      "london.example.com",
    );
    await user.click(editor.getByRole("button", { name: "保存并继续" }));
    await user.click(
      await editor.findByRole("button", { name: "稍后接入，进入服务器" }),
    );
    const detail = within(
      await screen.findByRole("region", { name: "New London" }),
    );
    expect(detail.queryByText("先添加核心，再配置监听端点")).toBeNull();
    expect(detail.queryByRole("button", { name: "添加核心" })).toBeNull();
    const tip = within(detail.getByRole("status", { name: "服务器配置提示" }));
    expect(tip.getByText("添加第一个核心")).toBeTruthy();
    await user.click(tip.getByRole("button", { name: "开始配置核心" }));
    const core = within(
      await screen.findByRole("region", { name: "添加核心实例" }),
    );
    expect(core.getByText("New London")).toBeTruthy();
    await user.click(core.getByRole("button", { name: /保\s*存/ }));
    await waitFor(() => expect(writes).toHaveLength(2));
    expect(writes[1].value.hostId).toBe(writes[0].value.id);
  });

  it("starts a new managed platform listener with VLESS principals and an explicit port", async () => {
    const core = {
      ...instances[2],
      adapterId: "routeweaver/managed-xray",
      version: "26.10.31-rw1",
    };
    const writes = inventoryAPI({ cores: [...instances.slice(0, 2), core] });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Tokyo" }));
    await user.click(
      screen.getByRole("button", { name: "为 Tokyo secondary 添加监听端点" }),
    );
    const editor = within(
      await screen.findByRole("region", { name: "添加监听端点" }),
    );
    expect(editor.getByText("VLESS")).toBeTruthy();
    expect(editor.queryByText("此核心使用 VLESS 按用户分配凭据")).toBeNull();
    fireEvent.click(editor.getByLabelText("传输方式"));
    expect(
      await screen.findByText("TCP", {
        selector: "[cmdk-item] span",
      }),
    ).toBeTruthy();
    expect(
      await screen.findByText("WebSocket", {
        selector: "[cmdk-item] span",
      }),
    ).toBeTruthy();
    await user.keyboard("{Escape}");
    expect(editor.queryByLabelText("用户 UUID")).toBeNull();
    expect(editor.queryByLabelText("用户名")).toBeNull();
    expect((editor.getByLabelText("端口") as HTMLInputElement).value).toBe("");
    await user.type(editor.getByLabelText("端点名称"), "Platform entry");
    await user.click(editor.getByRole("button", { name: /保\s*存/ }));
    expect(await editor.findByText("填写端口")).toBeTruthy();
    expect(writes).toHaveLength(0);
    await user.type(editor.getByLabelText("端口"), "1443");
    await user.click(editor.getByRole("button", { name: /保\s*存/ }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].value).toMatchObject({
      instanceId: core.id,
      authentication: "principals",
      connection: { protocol: "vless", host: "0.0.0.0", port: 1443 },
    });
    expect(writes[0].value.connection).not.toHaveProperty("uuid");
    expect(writes[0].value.connection).not.toHaveProperty("tls");
  });

  it("preserves a new draft when changing cores and switches existing legacy listener to principals only explicitly", async () => {
    const core = {
      ...instances[2],
      adapterId: "routeweaver/managed-xray",
      version: "26.10.31-rw1",
    };
    const existing: ManagedEndpoint = {
      id: "legacy-socks",
      name: "Legacy SOCKS",
      instanceId: core.id,
      connection: {
        protocol: "socks",
        host: "0.0.0.0",
        port: 5678,
        username: "existing",
        password: "existing-password",
      },
    };
    const writes = inventoryAPI({
      cores: [
        { ...instances[1], adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" },
        core,
      ],
      endpoints: [existing],
    });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Tokyo" }));
    await user.click(
      screen.getByRole("button", { name: "为 Tokyo primary 添加监听端点" }),
    );
    const addEditor = within(
      await screen.findByRole("region", { name: "添加监听端点" }),
    );
    await user.type(addEditor.getByLabelText("端点名称"), "Draft listener");
    await user.clear(addEditor.getByLabelText("端口"));
    await user.type(addEditor.getByLabelText("端口"), "5678");
    fireEvent.click(addEditor.getByLabelText("所属核心"));
    await user.click(
      await screen.findByText("Tokyo secondary", {
        selector: "[cmdk-item] span",
      }),
    );
    expect((addEditor.getByLabelText("端点名称") as HTMLInputElement).value).toBe("Draft listener");
    expect((addEditor.getByLabelText("端口") as HTMLInputElement).value).toBe("5678");
    await user.click(addEditor.getByRole("button", { name: /取\s*消/ }));
    await user.click(await screen.findByRole("button", { name: "放弃修改" }));
    await user.click(await screen.findByRole("button", { name: "返回服务器清单" }));

    await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
    await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
    const editEditor = within(
      await screen.findByRole("region", { name: "编辑监听端点" }),
    );
    await user.click(
      editEditor.getByRole("button", { name: "改用独立用户凭据" }),
    );
    expect(editEditor.queryByLabelText("用户名")).toBeNull();
    await user.click(editEditor.getByRole("button", { name: /保\s*存/ }));
    await user.click(await screen.findByRole("button", { name: "确认保存端点" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].value).toMatchObject({
      instanceId: core.id,
      authentication: "principals",
      connection: { protocol: "socks", port: 5678 },
    });
    expect(writes[0].value.connection).not.toHaveProperty("username");
    expect(writes[0].value.connection).not.toHaveProperty("password");
  });

  it("preserves an existing incompatible protocol when renaming metadata", async (context) => {
    const owner = ownedClickScenario(context);
    owner.assertActive();
    const core = {
      ...instances[2],
      adapterId: "routeweaver/managed-xray",
      version: "26.10.31-rw1",
    };
    const endpoint: ManagedEndpoint = {
      id: "legacy-managed",
      name: "Legacy listener",
      instanceId: core.id,
      authentication: "principals",
      connection: {
        protocol: "naive",
        host: "0.0.0.0",
        port: 9876,
      },
    };
    const writes = inventoryAPI({
      cores: [...instances.slice(0, 2), core],
      endpoints: [endpoint],
    });
    mount();
    const user = userEvent.setup();
    const listenerTab = await screen.findByRole("tab", { name: "监听端点 1" });
    owner.assertActive();
    await user.click(listenerTab);
    owner.assertActive();
    await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
    owner.assertActive();
    const editor = within(
      await screen.findByRole("region", { name: "编辑监听端点" }),
    );
    owner.assertActive();
    expect(editor.getByText("Naive")).toBeTruthy();
    await user.clear(editor.getByLabelText("端点名称"));
    owner.assertActive();
    await user.type(editor.getByLabelText("端点名称"), "Renamed legacy");
    owner.assertActive();
    await user.click(editor.getByRole("button", { name: /保\s*存/ }));
    owner.assertActive();
    await user.click(
      await screen.findByRole("button", { name: "确认保存端点" }),
    );
    await waitFor(() => expect(writes).toHaveLength(1));
    owner.assertActive();
    expect(writes[0].value.connection).toEqual(endpoint.connection);
    expect(writes[0].value.authentication).toBe("principals");
  });

  it("blocks changing connection details on an incompatible existing managed listener", async () => {
    const core = {
      ...instances[2],
      adapterId: "routeweaver/managed-xray",
      version: "26.10.31-rw1",
    };
    const endpoint: ManagedEndpoint = {
      id: "legacy-managed",
      name: "Legacy listener",
      instanceId: core.id,
      authentication: "principals",
      connection: {
        protocol: "naive",
        host: "0.0.0.0",
        port: 9876,
      },
    };
    const writes = inventoryAPI({
      cores: [...instances.slice(0, 2), core],
      endpoints: [endpoint],
    });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
    await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
    const editor = within(
      await screen.findByRole("region", { name: "编辑监听端点" }),
    );
    await user.clear(editor.getByLabelText("监听 IP"));
    await user.type(editor.getByLabelText("监听 IP"), "127.0.0.1");
    await user.click(editor.getByRole("button", { name: /保\s*存/ }));
    expect(
      await editor.findByText("请选择支持独立用户凭据的协议"),
    ).toBeTruthy();
    expect(writes).toHaveLength(0);
    expect(editor.queryByLabelText("用户名")).toBeNull();
  });

  it.each([
    ["routeweaver/managed-xray", "future-version"],
    ["vendor/future-core", "26.10.31-rw1"],
  ])(
    "does not guess a managed preset for %s at %s",
    async (adapterId, version) => {
      const core = { ...instances[2], adapterId, version };
      inventoryAPI({ cores: [...instances.slice(0, 2), core] });
      mount();
      const user = userEvent.setup();
      await user.click(await screen.findByRole("button", { name: "Tokyo" }));
      await user.click(
        screen.getByRole("button", { name: "为 Tokyo secondary 添加监听端点" }),
      );
      const editor = within(
        await screen.findByRole("region", { name: "添加监听端点" }),
      );
      expect(editor.getByText("SOCKS5")).toBeTruthy();
      expect(editor.queryByLabelText("用户名")).toBeNull();
      expect(editor.queryByText("此核心使用 VLESS 按用户分配凭据")).toBeNull();
    },
  );

  it("keeps the server workspace mounted beneath its editor and restores it after cancel", async () => {
    inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Tokyo" }));
    await user.click(
      within(screen.getByRole("region", { name: "Tokyo" })).getByRole(
        "button",
        { name: "添加核心" },
      ),
    );
    const editorRegion = await screen.findByRole("region", { name: "添加核心实例" });
    const editor = within(editorRegion);
    await waitFor(() =>
      expect(screen.queryByRole("region", { name: "Tokyo" })).toBeNull(),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.querySelector(".server-workspace")?.isConnected).toBe(true);
    await user.click(editor.getByRole("button", { name: /取\s*消/ }));
    const restored = within(
      await screen.findByRole("region", { name: "Tokyo" }),
    );
    expect(restored.getByText("Tokyo secondary")).toBeTruthy();
    await waitFor(() =>
      expect(screen.queryByRole("region", { name: "添加核心实例" })).toBeNull(),
    );
  });

  it("restores the exact host action after nested discard and then its page opener", async () => {
    const writes = inventoryAPI();
    mount();
    const user = userEvent.setup();
    const pageOpener = await screen.findByRole("button", { name: "Tokyo" });
    await user.click(pageOpener);
    const actionName = "为 Tokyo secondary 添加监听端点";
    await user.click(screen.getByRole("button", { name: actionName }));
    const editor = await screen.findByRole("region", { name: "添加监听端点" });
    await user.type(
      within(editor).getByLabelText("端点名称"),
      "Unsaved nested endpoint",
    );
    await user.click(within(editor).getByRole("button", { name: "关闭" }));
    let confirm = await screen.findByRole("alertdialog", {
      name: "放弃尚未保存的配置修改？",
    });
    await user.click(within(confirm).getByRole("button", { name: "继续编辑" }));
    expect(
      (within(editor).getByLabelText("端点名称") as HTMLInputElement).value,
    ).toBe("Unsaved nested endpoint");
    await user.click(within(editor).getByRole("button", { name: "关闭" }));
    confirm = await screen.findByRole("alertdialog", {
      name: "放弃尚未保存的配置修改？",
    });
    await user.click(within(confirm).getByRole("button", { name: "放弃修改" }));
    const host = await screen.findByRole("region", { name: "Tokyo" });
    await waitFor(() =>
      expect(document.activeElement).toBe(
        within(host).getByRole("button", { name: actionName }),
      ),
    );
    expect(writes).toHaveLength(0);
    await user.click(within(host).getByRole("button", { name: "返回服务器清单" }));
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: "Tokyo" })));
  });

  it("starts a new server with core setup before optional operations", async () => {
    const writes = inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(
      await screen.findByRole("button", { name: "Empty server" }),
    );
    const drawer = within(screen.getByRole("region", { name: "Empty server" }));
    expect(drawer.queryByText("先添加核心，再配置监听端点")).toBeNull();
    expect(drawer.queryByText("先登记测试目标")).toBeNull();
    expect(drawer.queryByRole("list", { name: "服务器配置步骤" })).toBeNull();
    const tip = within(drawer.getByRole("status", { name: "服务器配置提示" }));
    expect(tip.getByText("添加第一个核心")).toBeTruthy();
    expect(tip.getByText("服务器地址已保存。接入 Agent 后，可远程安装和管理核心。")).toBeTruthy();
    const add = tip.getByRole("button", { name: "开始配置核心" });
    expect(drawer.queryByRole("button", { name: "添加核心" })).toBeNull();
    expect(add.getAttribute("data-variant")).toBe("outline");
    await user.click(add);
    await user.click(
      within(
        await screen.findByRole("region", { name: "添加核心实例" }),
      ).getByRole("button", { name: /保\s*存/ }),
    );
    await waitFor(() => expect(writes[0]?.value.hostId).toBe("host-empty"));
    const setup = within(await screen.findByRole("region", { name: "Empty server的managed-sing-box" }));
    expect(setup.getByText("核心配置已保存")).toBeTruthy();
    expect(setup.getByRole("button", { name: "添加监听端点" })).toBeTruthy();
    expect(screen.queryByRole("region", { name: "Empty server" })).toBeNull();
    expect(setup.getByRole("button", { name: "返回 Empty server" })).toBeTruthy();
    expect(setup.getByRole("tab", { name: "监听与运行" }).getAttribute("aria-selected")).toBe("true");
    expect(screen.queryByRole("dialog")).toBeNull();
  });

  it("returns focus to the overview after its first-listener tip changes", async () => {
    const writes = inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Frankfurt" }));
    await user.click(within(screen.getByRole("status", { name: "服务器配置提示" })).getByRole("button", { name: "设置监听入口" }));
    const editor = within(await screen.findByRole("region", { name: "添加监听端点" }));
    await user.type(editor.getByLabelText("端点名称"), "First listener");
    await user.type(editor.getByLabelText("端口"), "443");
    await user.click(editor.getByRole("button", { name: /保\s*存/ }));
    await waitFor(() => expect(writes[0]?.value.instanceId).toBe("core-fra-1"));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(within(screen.getByRole("status", { name: "服务器配置提示" })).getByRole("link", { name: "创建线路" })).toBeTruthy();
    await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("heading", { name: "Frankfurt", level: 1 })));
  });

  it("adds a listener directly to the chosen core without losing server context", async () => {
    const writes = inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Tokyo" }));
    const drawer = within(screen.getByRole("region", { name: "Tokyo" }));
    expect(drawer.getByText("Tokyo primary")).toBeTruthy();
    expect(drawer.getByText("Tokyo secondary")).toBeTruthy();
    expect(drawer.getAllByRole("button", { name: "管理核心" })).toHaveLength(2);
    await user.click(
      drawer.getByRole("button", { name: "为 Tokyo secondary 添加监听端点" }),
    );
    const editor = within(
      await screen.findByRole("region", { name: "添加监听端点" }),
    );
    await waitFor(() =>
      expect(screen.queryByRole("region", { name: "Tokyo" })).toBeNull(),
    );
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(document.querySelector(".server-workspace")?.isConnected).toBe(true);
    expect(editor.getByText("Tokyo")).toBeTruthy();
    expect(editor.getByText("Tokyo secondary")).toBeTruthy();
    await user.type(editor.getByLabelText("端点名称"), "Secondary listener");
    await user.type(editor.getByLabelText("端口"), "443");
    await user.click(editor.getByRole("button", { name: /保\s*存/ }));
    await waitFor(() => expect(writes[0]?.value.instanceId).toBe("core-tyo-2"));
    expect(screen.getByRole("region", { name: "Tokyo" })).toBeTruthy();
    expect(writes[0]?.value).not.toHaveProperty("endpointHostId");
  });

  it("keeps resource configuration and connection diagnostics reachable below setup", async () => {
    const writes = inventoryAPI();
    mount(true);
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Tokyo" }));
    const drawer = within(screen.getByRole("region", { name: "Tokyo" }));
    await user.click(
      drawer.getByRole("tab", { name: "诊断" }),
    );
    expect(
      await drawer.findByRole("button", { name: "设置采集与额度" }),
    ).toBeTruthy();
    expect(
      drawer.getByRole("button", { name: "刷新服务器资源数据" }),
    ).toBeTruthy();
    await user.click(drawer.getByRole("tab", { name: "连接诊断" }));
    expect(
      await drawer.findByRole("button", { name: "添加测试目标" }),
    ).toBeTruthy();
    // The launcher stays available for recovery, but a new test still needs
    // a registered target. Exercise validation under an active admin session.
    await user.click(drawer.getByRole("button", { name: "新建测试" }));
    const testDialog = await screen.findByRole("dialog", { name: "新建连接测试" });
    const testForm = within(testDialog);
    await user.click(testForm.getByRole("button", { name: "提交测试" }));
    await waitFor(() => expect(testForm.getByRole("combobox", { name: "授权目标" }).getAttribute("aria-invalid")).toBe("true"));
    expect(writes).toEqual([]);
    await user.click(testForm.getByRole("button", { name: "取消" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "新建连接测试" })).toBeNull());
    expect(writes).toEqual([]);
    await user.click(drawer.getByRole("tab", { name: "概览" }));
    await user.click(drawer.getByRole("button", { name: "技术标识" }));
    expect(drawer.getByText("服务器 ID：host-tyo")).toBeTruthy();
  });

  it("shows real resource failures when opening operations", async () => {
    inventoryAPI({ observationError: true });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Tokyo" }));
    const drawer = within(screen.getByRole("region", { name: "Tokyo" }));
    await user.click(
      drawer.getByRole("tab", { name: "诊断" }),
    );
    expect(await drawer.findByText("资源数据暂时不可用")).toBeTruthy();
  });

  it("keeps the selected server when adding its core from the server detail", async () => {
    const writes = inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "Tokyo" }));
    await user.click(await screen.findByRole("button", { name: "添加核心" }));
    await user.click(
      within(
        await screen.findByRole("region", { name: "添加核心实例" }),
      ).getByRole("button", { name: /保\s*存/ }),
    );
    await waitFor(() => expect(writes[0]?.value.hostId).toBe("host-tyo"));
  });

  it("selects an endpoint core only from its chosen server and clears it when the server changes", async () => {
    const writes = inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "监听端点 0" }));
    await user.click(
      screen.getAllByRole("button", { name: "添加监听端点" })[0],
    );
    await user.type(screen.getByLabelText("端点名称"), "Tokyo endpoint");
    fireEvent.click(screen.getByLabelText("所属服务器"));
    await user.click(
      await screen.findByText("Tokyo", {
        selector: "[cmdk-item] span",
      }),
    );
    fireEvent.click(screen.getByLabelText("所属核心"));
    expect(
      screen.queryByText(/FRA primary/, {
        selector: "[cmdk-item] span",
      }),
    ).toBeNull();
    await user.click(
      await screen.findByText(/Tokyo secondary/, {
        selector: "[cmdk-item] span",
      }),
    );
    fireEvent.click(screen.getByLabelText("所属服务器"));
    await user.click(
      await screen.findByText("Frankfurt", {
        selector: "[cmdk-item] span",
      }),
    );
    await user.click(screen.getByRole("button", { name: /保\s*存/ }));
    expect(await screen.findByText("请选择这台服务器上的核心")).toBeTruthy();
    expect(writes).toHaveLength(0);
    fireEvent.click(screen.getByLabelText("所属服务器"));
    await user.click(
      await screen.findByText("Tokyo", {
        selector: "[cmdk-item] span",
      }),
    );
    fireEvent.click(screen.getByLabelText("所属核心"));
    await user.click(
      await screen.findByText(/Tokyo secondary/, {
        selector: "[cmdk-item] span",
      }),
    );
    await user.click(screen.getByRole("button", { name: /保\s*存/ }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].value.instanceId).toBe("core-tyo-2");
    expect(writes[0].value).not.toHaveProperty("endpointHostId");
    expect(writes[0].value).not.toHaveProperty("hostId");
  });

  it("preserves an existing endpoint's exact core identity when several cores share a server", async () => {
    const endpoint: ManagedEndpoint = {
      id: "endpoint-legacy",
      instanceId: "core-tyo-2",
      name: "Existing endpoint",
      connection: {
        host: "0.0.0.0",
        port: 1080,
        protocol: "socks",
        username: "fixture",
        password: "fixture-password",
      },
    };
    const writes = inventoryAPI({ endpoints: [endpoint] });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
    await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
    const dialog = await screen.findByRole("region", { name: "编辑监听端点" });
    expect(
      within(dialog).getByText("Tokyo", { selector: "[role=combobox] span" }),
    ).toBeTruthy();
    expect(
      within(dialog).getByText("Tokyo secondary", {
        selector: "[role=combobox] span",
      }),
    ).toBeTruthy();
    await user.clear(screen.getByLabelText("端点名称"));
    await user.type(screen.getByLabelText("端点名称"), "Renamed endpoint");
    await user.click(within(dialog).getByRole("button", { name: /保\s*存/ }));
    await user.click(
      await screen.findByRole("button", { name: "确认保存端点" }),
    );
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({
      path: "/api/managed-endpoints/endpoint-legacy",
      value: { ...endpoint, name: "Renamed endpoint" },
    });
  });

  it("renames a principal-authenticated listener without inventing shared credentials", async () => {
    const endpoint = {
      id: "endpoint-principals",
      instanceId: "core-tyo-2",
      name: "Public listener",
      authentication: "principals",
      connection: {
        host: "0.0.0.0",
        port: 443,
        protocol: "vless",
        tls: { enabled: true, serverName: "entry.example.com" },
        transport: { type: "ws", path: "/entry" },
      },
    };
    const writes = inventoryAPI({ endpoints: [endpoint] });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
    await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
    const dialog = await screen.findByRole("region", { name: "编辑监听端点" });
    await user.clear(screen.getByLabelText("端点名称"));
    await user.type(
      screen.getByLabelText("端点名称"),
      "Renamed public listener",
    );
    await user.click(within(dialog).getByRole("button", { name: /保\s*存/ }));
    await user.click(
      await screen.findByRole("button", { name: "确认保存端点" }),
    );
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({
      path: "/api/managed-endpoints/endpoint-principals",
      value: { ...endpoint, name: "Renamed public listener" },
    });
  });

  it("keeps a legacy VLESS UUID read-only while preserving unopened TLS settings", async () => {
    const endpoint: ManagedEndpoint = {
      id: "endpoint-vless",
      instanceId: "core-tyo-2",
      name: "Legacy VLESS",
      connection: {
        host: "0.0.0.0",
        port: 443,
        protocol: "vless",
        uuid: "00000000-0000-4000-8000-000000000001",
        flow: "xtls-rprx-vision",
        tls: { enabled: true, serverName: "legacy.example.com" },
      },
    };
    const writes = inventoryAPI({ endpoints: [endpoint] });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
    await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
    const dialog = await screen.findByRole("region", { name: "编辑监听端点" });
    expect(within(dialog).queryByLabelText("共享 UUID")).toBeNull();
    await user.clear(within(dialog).getByLabelText("监听 IP"));
    await user.type(within(dialog).getByLabelText("监听 IP"), "127.0.0.1");
    await user.click(within(dialog).getByRole("button", { name: /保\s*存/ }));
    await user.click(
      await screen.findByRole("button", { name: "确认保存端点" }),
    );
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({
      path: "/api/managed-endpoints/endpoint-vless",
      value: {
        ...endpoint,
        connection: {
          ...endpoint.connection,
        host: "127.0.0.1",
          uuid: "00000000-0000-4000-8000-000000000001",
        },
      },
    });
  });

  it("keeps empty servers visible and explains how to add a core", async () => {
    const writes = inventoryAPI();
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "监听端点 0" }));
    await user.click(
      screen.getAllByRole("button", { name: "添加监听端点" })[0],
    );
    fireEvent.click(screen.getByLabelText("所属服务器"));
    await user.click(
      await screen.findByText("Empty server", {
        selector: "[cmdk-item] span",
      }),
    );
    expect(
      (screen.getByLabelText("所属核心") as HTMLInputElement).disabled,
    ).toBe(true);
    expect(
      screen.getByText("这台服务器还没有核心，请先在服务器详情中添加核心。"),
    ).toBeTruthy();
    await user.click(screen.getByRole("button", { name: /保\s*存/ }));
    expect(await screen.findByText("请选择这台服务器上的核心")).toBeTruthy();
    expect(writes).toHaveLength(0);
  });

  it("disambiguates same-named cores without merging their identities", async () => {
    inventoryAPI({
      cores: instances.map((i) =>
        i.hostId === "host-tyo" ? { ...i, name: "Tokyo Xray" } : i,
      ),
    });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "监听端点 0" }));
    await user.click(
      screen.getAllByRole("button", { name: "添加监听端点" })[0],
    );
    fireEvent.click(screen.getByLabelText("所属服务器"));
    await user.click(
      await screen.findByText("Tokyo", {
        selector: "[cmdk-item] span",
      }),
    );
    fireEvent.click(screen.getByLabelText("所属核心"));
    expect(
      await screen.findByText("Tokyo Xray（core-tyo-1）", {
        selector: "[cmdk-item] span",
      }),
    ).toBeTruthy();
    expect(
      screen.getByText("Tokyo Xray（core-tyo-2）", {
        selector: "[cmdk-item] span",
      }),
    ).toBeTruthy();
  });

  it("preserves unknown adapters and existing versions when editing a core name", async () => {
    const core = {
      ...instances[2],
      name: "Future core",
      adapterId: "vendor/future-core",
      version: "custom-7.2",
    };
    const writes = inventoryAPI({ cores: [...instances.slice(0, 2), core] });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "核心实例 3" }));
    await user.click(screen.getByRole("button", { name: "编辑 Future core" }));
    await user.clear(screen.getByLabelText("实例名称"));
    await user.type(screen.getByLabelText("实例名称"), "Renamed future core");
    await user.click(screen.getByRole("button", { name: /保\s*存/ }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0]).toEqual({
      path: "/api/core-instances/core-tyo-2",
      value: { ...core, name: "Renamed future core" },
    });
  });

  it("does not silently reassign an endpoint whose original core has been removed", async () => {
    const endpoint: ManagedEndpoint = {
      id: "endpoint-orphan",
      instanceId: "core-removed",
      name: "Orphan endpoint",
      connection: {
        host: "0.0.0.0",
        port: 1080,
        protocol: "socks",
        username: "fixture",
        password: "fixture-password",
      },
    };
    const writes = inventoryAPI({ endpoints: [endpoint] });
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
    await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
    expect(
      await screen.findByText("原核心已移除，请重新选择服务器和核心。"),
    ).toBeTruthy();
    expect(
      screen.getByText("核心已移除（core-removed）", {
        selector: "[role=combobox] span",
      }),
    ).toBeTruthy();
    await user.click(screen.getByRole("button", { name: /保\s*存/ }));
    expect(
      await screen.findByText("请先选择服务器", {
        selector: "[data-slot=field-error]",
      }),
    ).toBeTruthy();
    expect(writes).toHaveLength(0);
  });
});

it.each([
  {
    kind: "hosts",
    title: "编辑服务器",
    opener: "编辑服务器 Frankfurt",
    label: "服务器名称",
    value: "Frankfurt",
  },
])(
  "retains the $kind editor while its exit animation is mounted",
  async ({ kind, title, opener, label, value }) => {
    // Model the live computed-style contract absent from JSDOM while exercising
    // the actual Radix Presence lifecycle, rather than mocking the dialog.
    const computedStyle = window.getComputedStyle.bind(window);
    const styleSpy = vi
      .spyOn(window, "getComputedStyle")
      .mockImplementation((element, pseudo) => {
        const style = computedStyle(element, pseudo);
        if (element.matches('[data-task-overlay="dialog"]'))
          Object.defineProperty(style, "animationName", {
            configurable: true,
            get: () =>
              element.getAttribute("data-state") === "closed"
                ? "inventory-exit"
                : "none",
          });
        return style;
      });
    vi.stubGlobal("CSS", { escape: (name: string) => name });
    try {
      const writes = inventoryAPI();
      mount();
      await screen.findByRole("button", { name: "编辑服务器 Frankfurt" });
      if (kind === "core-instances")
        await userEvent.click(screen.getByRole("tab", { name: "核心实例 3" }));
      await userEvent.click(screen.getByRole("button", { name: opener }));
      const dialog = await screen.findByRole("dialog", { name: title });
      await userEvent.keyboard("{Escape}");
      expect(dialog.isConnected).toBe(true);
      expect(dialog.getAttribute("data-state")).toBe("closed");
      expect(within(dialog).getByRole("heading", { name: title })).toBeTruthy();
      expect(within(dialog).getByLabelText(label)).toHaveProperty(
        "value",
        value,
      );
      expect(within(dialog).queryByLabelText("端点名称")).toBeNull();
      fireEvent.submit(within(dialog).getByLabelText(label).closest("form")!);
      const event = new Event("animationend", { bubbles: true });
      Object.defineProperty(event, "animationName", {
        value: "inventory-exit",
      });
      fireEvent(dialog, event);
      await waitFor(() => expect(dialog.isConnected).toBe(false));
      expect(writes).toHaveLength(0);
    } finally {
      styleSpy.mockRestore();
    }
  },
);

it("does not reset a reopened inventory form when an old exit ends", async () => {
  const computedStyle = window.getComputedStyle.bind(window);
  const styleSpy = vi
    .spyOn(window, "getComputedStyle")
    .mockImplementation((element, pseudo) => {
      const style = computedStyle(element, pseudo);
      if (element.matches('[data-task-overlay="dialog"]'))
        Object.defineProperty(style, "animationName", {
          configurable: true,
          get: () =>
            element.getAttribute("data-state") === "closed"
              ? "inventory-exit"
              : "none",
        });
      return style;
    });
  vi.stubGlobal("CSS", { escape: (name: string) => name });
  const finishExit = (dialog: HTMLElement) => {
    const event = new Event("animationend", { bubbles: true });
    Object.defineProperty(event, "animationName", { value: "inventory-exit" });
    fireEvent(dialog, event);
  };
  try {
    const writes = inventoryAPI();
    mount();
    const frankfurt = await screen.findByRole("button", {
      name: "编辑服务器 Frankfurt",
    });
    const tokyo = screen.getByRole("button", { name: "编辑服务器 Tokyo" });
    await userEvent.click(frankfurt);
    const closing = await screen.findByRole("dialog", { name: "编辑服务器" });
    await userEvent.keyboard("{Escape}");
    expect(closing.getAttribute("data-state")).toBe("closed");
    // Model the owner's new-task transition while the old fading view is inert.
    fireEvent.click(tokyo);
    const reopened = await screen.findByRole("dialog", { name: "编辑服务器" });
    await waitFor(() =>
      expect(within(reopened).getByLabelText("服务器名称")).toHaveProperty(
        "value",
        "Tokyo",
      ),
    );
    finishExit(closing);
    expect(reopened.getAttribute("data-state")).toBe("open");
    expect(within(reopened).getByLabelText("服务器名称")).toHaveProperty(
      "value",
      "Tokyo",
    );
    expect(writes).toHaveLength(0);
    await userEvent.keyboard("{Escape}");
    expect(within(reopened).getByLabelText("服务器名称")).toHaveProperty(
      "value",
      "Tokyo",
    );
    finishExit(reopened);
    await waitFor(() => expect(reopened.isConnected).toBe(false));
  } finally {
    styleSpy.mockRestore();
  }
});

it("keeps enrollment expiry exact until date confirmation and blocks submission while its picker is open", async () => {
  const writes = inventoryAPI();
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: /核心实例/ }));
  await user.click(await screen.findByRole("button", { name: /^FRA primary/ }));
  await user.click(await screen.findByRole("button", { name: "Frankfurt" }));
  await user.click(await screen.findByRole("button", { name: "接入 Agent" }));
  const enrollment = within(
    await screen.findByRole("dialog", { name: "接入服务器 Agent" }),
  );
  const expiry = enrollment.getByLabelText("凭据到期时间") as HTMLInputElement;
  await waitFor(() => expect(expiry.value).not.toBe(""));
  expect(expiry.readOnly).toBe(true);
  expect(enrollment.getByText("UTC+8")).toBeTruthy();
  const originalDisplay = expiry.value;
  await user.click(expiry);
  const picker = within(
    await screen.findByRole("dialog", { name: "选择日期与时间" }),
  );
  fireEvent.change(picker.getByLabelText("时间（UTC+8）"), {
    target: { value: "12:34:56" },
  });
  expect(
    (
      enrollment.getByRole("button", {
        name: "创建接入凭据",
      }) as HTMLButtonElement
    ).disabled,
  ).toBe(true);
  fireEvent.submit(expiry.closest("form")!);
  expect(writes).toHaveLength(0);
  await user.click(picker.getByRole("button", { name: "取消" }));
  expect(expiry.value).toBe(originalDisplay);
  await user.click(enrollment.getByRole("button", { name: "创建接入凭据" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].path).toBe("/api/agent/hosts/enrollments");
  expect(writes[0].value.nodeId).toBe("host-fra");
  expect(writes[0].value).not.toHaveProperty("instanceId");
  expect(String(writes[0].value.expiresAt)).toMatch(/\.\d{3}Z$/);
});

it("keeps inventory Close focus after twice canceling a dirty server draft", async () => {
  const writes = inventoryAPI();
  mount();
  await userEvent.click(
    await screen.findByRole("button", { name: "添加服务器" }),
  );
  const dialog = await screen.findByRole("dialog", { name: "添加服务器" });
  const name = within(dialog).getByLabelText("服务器名称");
  fireEvent.change(name, { target: { value: "Retained server" } });
  const close = within(dialog).getByRole("button", { name: "关闭" });
  for (let attempt = 0; attempt < 2; attempt++) {
    await userEvent.click(close);
    const review = await screen.findByRole("alertdialog");
    await waitFor(() =>
      expect(document.activeElement).toBe(
        within(review).getByRole("button", { name: "继续编辑" }),
      ),
    );
    await userEvent.keyboard("{Escape}");
    await waitFor(() => expect(document.activeElement).toBe(close));
    expect((name as HTMLInputElement).value).toBe("Retained server");
  }
  expect(writes).toEqual([]);
});


// Public UI + HTTP seam: a deferred response models departure during issuance.
async function openAgentEnrollment(from: "inventory" | "workspace" = "inventory") {
  if (from === "inventory") {
    await userEvent.click(await screen.findByRole("tab", { name: /核心实例/ }));
    await userEvent.click(await screen.findByRole("button", { name: /^FRA primary/ }));
    await userEvent.click(await screen.findByRole("button", { name: "Frankfurt" }));
  } else {
    await userEvent.click(await screen.findByRole("tab", { name: "概览" }));
  }
  await userEvent.click(await screen.findByRole("button", { name: "接入 Agent" }));
  const dialog = await screen.findByRole("dialog", { name: "接入服务器 Agent" });
  await waitFor(() => expect(
    (within(dialog).getByLabelText("凭据到期时间") as HTMLInputElement).value,
  ).not.toBe(""));
  return within(dialog);
}

function deferAgentEnrollment() {
  inventoryAPI();
  const read = globalThis.fetch;
  const requests: unknown[] = [];
  let complete!: (response: Response) => void;
  const response = new Promise<Response>((resolve) => { complete = resolve; });
  vi.stubGlobal("fetch", vi.fn((url, init) => {
    if (String(url) === "/api/agent/hosts/enrollments") {
      requests.push(JSON.parse(String(init?.body)));
      return response.then((value) => value.clone());
    }
    return read(url, init);
  }));
  return { requests, complete };
}

it("keeps pending enrollment open and suppresses repeated submission", async () => {
  const deferred = deferAgentEnrollment();
  mount();
  const dialog = await openAgentEnrollment();
  const form = dialog.getByLabelText("凭据到期时间").closest("form")!;
  fireEvent.submit(form);
  fireEvent.submit(form);
  await waitFor(() => expect(deferred.requests).toHaveLength(1));
  expect(deferred.requests[0]).toMatchObject({
    nodeId: "host-fra",
  });
  expect((dialog.getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.click(dialog.getByRole("button", { name: "取消" }));
  await userEvent.keyboard("{Escape}");
  expect(screen.getByRole("dialog", { name: "接入服务器 Agent" })).toBeTruthy();
  expect(hasUnsavedChanges()).toBe(true);
  expect(getNavigationWarning()).toContain("离开不会取消操作");
  expect(getNavigationWarning()).toContain("旧凭据可能已失效");
  const unload = new Event("beforeunload", { cancelable: true });
  window.dispatchEvent(unload);
  expect(unload.defaultPrevented).toBe(true);
  await act(async () => deferred.complete(json({
    scope: { nodeId: "host-fra", enrollmentEpoch: "new" },
    token: "fixture-issued-token",
  })));
  expect(await screen.findByDisplayValue("fixture-issued-token")).toBeTruthy();
  expect(hasUnsavedChanges()).toBe(true);
  expect(getNavigationWarning()).toContain("离开将清除此页显示的接入令牌");
  expect(getNavigationWarning()).not.toContain("正在创建");
});

it.each(["success", "failure"] as const)(
  "does not deliver departed enrollment %s into a reopened task",
  async (outcome) => {
    const deferred = deferAgentEnrollment();
    const first = mount();
    const oldDialog = await openAgentEnrollment();
    await userEvent.click(oldDialog.getByRole("button", { name: "创建接入凭据" }));
    await waitFor(() => expect(deferred.requests).toHaveLength(1));
    first.unmount();
    expect(hasUnsavedChanges()).toBe(false);
    expect(location.hash).toBe("#servers?host=host-fra");
    mount();
    const current = await openAgentEnrollment("workspace");
    await act(async () => deferred.complete(outcome === "success" ? json({
      scope: { nodeId: "host-fra", enrollmentEpoch: "old" },
      token: "departed-secret-token",
    }) : json({ error: "departed enrollment error" }, 503)));
    expect(current.queryByDisplayValue("departed-secret-token")).toBeNull();
    expect(current.queryByText("departed enrollment error")).toBeNull();
    expect(current.getByRole("button", { name: "创建接入凭据" })).toBeTruthy();
    expect(hasUnsavedChanges()).toBe(false);
  },
);


it("releases the pending enrollment guard after rejection and retains expiry for manual retry", async () => {
  const deferred = deferAgentEnrollment();
  mount();
  const dialog = await openAgentEnrollment();
  const expiry = dialog.getByLabelText("凭据到期时间") as HTMLInputElement;
  const originalExpiry = expiry.value;
  await userEvent.click(dialog.getByRole("button", { name: "创建接入凭据" }));
  await waitFor(() => expect(deferred.requests).toHaveLength(1));
  expect(hasUnsavedChanges()).toBe(true);
  await act(async () => deferred.complete(json({
    error: "valid scope and expiry within one year required",
  }, 400)));
  expect(await screen.findByText("valid scope and expiry within one year required")).toBeTruthy();
  await waitFor(() => expect(hasUnsavedChanges()).toBe(false));
  expect(getNavigationWarning()).toBe("");
  expect(expiry.value).toBe(originalExpiry);
  expect((dialog.getByRole("button", { name: "取消" }) as HTMLButtonElement).disabled).toBe(false);
  expect((dialog.getByRole("button", { name: "创建接入凭据" }) as HTMLButtonElement).disabled).toBe(false);
  await userEvent.click(dialog.getByRole("button", { name: "创建接入凭据" }));
  await waitFor(() => expect(deferred.requests).toHaveLength(2));
  expect(deferred.requests[1]).toEqual(deferred.requests[0]);
  await screen.findByText("valid scope and expiry within one year required");
  await waitFor(() => expect(hasUnsavedChanges()).toBe(false));
});




it.each([
  { option: "SOCKS5", protocol: "socks" },
  { option: "Shadowsocks", protocol: "shadowsocks" },
])("creates a managed sing-box $option listener without endpoint credentials", async ({ option, protocol }) => {
  const writes = inventoryAPI({ cores: [{ ...instances[0], adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" }] });
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Frankfurt" }));
  await user.click(screen.getByRole("button", { name: "为 FRA primary 添加监听端点" }));
  const editor = within(await screen.findByRole("region", { name: "添加监听端点" }));
  await user.click(editor.getByLabelText("协议"));
  await user.click(await screen.findByRole("option", { name: option }));
  if (protocol === "shadowsocks") {
    await user.click(editor.getByLabelText("加密方式"));
    expect(screen.queryByRole("option", { name: /^aes-128-gcm$/ })).toBeNull();
    await user.click(await screen.findByRole("option", { name: /^2022-blake3-aes-128-gcm$/ }));
    await user.type(editor.getByLabelText("端点密钥"), "AAAAAAAAAAAAAAAAAAAAAA==");
  }
  expect(editor.queryByLabelText("用户名")).toBeNull();
  expect(editor.queryByLabelText("连接密码")).toBeNull();
  expect(editor.queryByLabelText("共享 UUID")).toBeNull();
  if (protocol === "socks") {
    await user.click(editor.getByRole("button", { name: "TCP 设置" }));
    await user.click(editor.getByRole("combobox", { name: "TCP Fast Open" }));
    await user.click(await screen.findByRole("option", { name: "启用" }));
    await user.type(editor.getByLabelText("Keepalive 空闲时间（秒）"), "60");
    await user.click(editor.getByRole("button", { name: "UDP 设置" }));
    await user.type(editor.getByLabelText("UDP NAT 超时（秒）"), "300");
  }
  await user.type(editor.getByLabelText("端点名称"), "User entry");
  await user.type(editor.getByLabelText("端口"), "1443");
  await user.click(editor.getByRole("button", { name: /保\s*存/ }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].value).toMatchObject({
    authentication: "principals",
    connection: { protocol, host: "0.0.0.0", port: 1443 },
  });
  if (protocol === "shadowsocks") {
    expect(writes[0].value.connection).toMatchObject({ method: "2022-blake3-aes-128-gcm", password: "AAAAAAAAAAAAAAAAAAAAAA==" });
  } else {
    expect(Object.keys(writes[0].value.connection as object)).not.toContain("password");
    expect(writes[0].value).toMatchObject({
      tcp: { fastOpen: true, keepAliveIdleSeconds: 60 },
      udp: { timeoutSeconds: 300 },
    });
  }
});

it("saves disabled TCP keepalive on a managed Xray listener", async () => {
  const writes = inventoryAPI({
    cores: [{ ...instances[0], adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" }],
  });
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Frankfurt" }));
  await user.click(screen.getByRole("button", { name: "为 FRA primary 添加监听端点" }));
  const editor = within(await screen.findByRole("region", { name: "添加监听端点" }));
  await user.click(editor.getByRole("button", { name: "TCP 设置" }));
  await user.click(editor.getByRole("switch", { name: "关闭 TCP Keepalive" }));
  await user.type(editor.getByLabelText("端点名称"), "Keepalive test");
  await user.type(editor.getByLabelText("端口"), "1443");
  await user.click(editor.getByRole("button", { name: /保\s*存/ }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].value).toMatchObject({ tcp: { disableKeepAlive: true } });
});

it("loads and saves TUIC listener options through the endpoint editor", async () => {
  const endpoint: ManagedEndpoint = {
    id: "tuic-entry",
    instanceId: instances[0].id,
    name: "TUIC entry",
    authentication: "principals",
    certificateId: "cert_fixture",
    connection: {
      host: "0.0.0.0", port: 443, protocol: "tuic",
      tls: { enabled: true, serverName: "entry.example" },
    },
    tuic: { authTimeout: "2500ms", heartbeat: "1s", zeroRttHandshake: true },
  };
  const writes = inventoryAPI({
    cores: [{ ...instances[0], version: "1.14.4-rw1" }],
    endpoints: [endpoint],
    certificates: [{ id: "cert_fixture", name: "entry.example", expiresAt: "2027-01-01T00:00:00Z", dnsNames: ["entry.example"] }],
  });
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
  await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
  const editor = within(await screen.findByRole("region", { name: "编辑监听端点" }));
  const timeout = await editor.findByRole("textbox", { name: "认证超时" });
  const heartbeat = editor.getByRole("textbox", { name: "心跳间隔" });
  const earlyHandshake = editor.getByRole("switch", { name: "允许 0-RTT 握手" });
  expect(timeout).toHaveProperty("value", "2500ms");
  expect(heartbeat).toHaveProperty("value", "1s");
  expect(earlyHandshake.getAttribute("aria-checked")).toBe("true");
  await user.clear(heartbeat);
  await user.type(heartbeat, "2s");
  await user.click(earlyHandshake);
  await user.type(editor.getByRole("textbox", { name: "QUIC 初始包长（字节）" }), "1250");
  await user.click(editor.getByRole("switch", { name: "关闭 QUIC 路径 MTU 探测" }));
  await user.click(editor.getByRole("button", { name: /保\s*存/ }));
  await user.click(await screen.findByRole("button", { name: "确认保存端点" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toMatchObject({
    path: "/api/managed-endpoints/tuic-entry",
    value: { tuic: { authTimeout: "2500ms", heartbeat: "2s", zeroRttHandshake: false, initialPacketSize: 1250, disablePathMtuDiscovery: true } },
  });
});

it.each([
  { input: "stop=2\n\n0=47-47\n1=101-101", saved: ["stop=2", "0=47-47", "1=101-101"] },
  { input: "", saved: undefined },
])("loads and saves AnyTLS padding with $input", async ({ input, saved }) => {
  const endpoint: ManagedEndpoint = {
    id: "anytls-entry",
    instanceId: instances[0].id,
    name: "AnyTLS entry",
    authentication: "principals",
    certificateId: "cert_fixture",
    connection: {
      host: "0.0.0.0", port: 443, protocol: "anytls",
      tls: { enabled: true, serverName: "entry.example" },
    },
    anytlsPaddingScheme: ["stop=1", "0=30-30"],
  };
  const writes = inventoryAPI({
    cores: [{ ...instances[0], version: "1.14.4-rw1" }],
    endpoints: [endpoint],
    certificates: [{ id: "cert_fixture", name: "entry.example", expiresAt: "2027-01-01T00:00:00Z", dnsNames: ["entry.example"] }],
  });
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
  await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
  const editor = within(await screen.findByRole("region", { name: "编辑监听端点" }));
  const padding = await editor.findByRole("textbox", { name: "填充方案" });
  expect(padding).toHaveProperty("value", "stop=1\n0=30-30");
  await user.clear(padding);
  if (input) await user.type(padding, input);
  await user.click(editor.getByRole("button", { name: /保\s*存/ }));
  await user.click(await screen.findByRole("button", { name: "确认保存端点" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].path).toBe("/api/managed-endpoints/anytls-entry");
  expect(writes[0].value.anytlsPaddingScheme).toEqual(saved);
});

it("selects a platform certificate when enabling TLS on a listener", async () => {
  const writes = inventoryAPI({
    cores: [{ ...instances[0], adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" }],
    certificates: [
      { id: "cert_future", name: "future.example", validFrom: "2099-01-01T00:00:00Z", expiresAt: "2100-01-01T00:00:00Z" },
      { id: "cert_expired", name: "expired.example", expiresAt: "2000-01-01T00:00:00Z" },
      { id: "cert_disjoint", name: "disjoint.example", validFrom: "2099-01-01T00:00:00Z", expiresAt: "2000-01-01T00:00:00Z" },
      { id: "cert_fixture", name: "entry.example", expiresAt: "2098-01-01T00:00:00Z", dnsNames: ["entry.example", "another.example", "*.entry.example"] },
    ],
  });
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Frankfurt" }));
  await user.click(screen.getByRole("button", { name: "为 FRA primary 添加监听端点" }));
  const editor = within(await screen.findByRole("region", { name: "添加监听端点" }));
  await user.click(editor.getByRole("radio", { name: "TLS" }));
  await user.click(await editor.findByRole("combobox", { name: "平台证书" }));
  expect(screen.getByText("证书已过期")).toBeTruthy();
  await user.click(await screen.findByRole("option", { name: /future.example/ }));
  expect(editor.getByText("证书尚未生效")).toBeTruthy();
  await user.click(editor.getByRole("combobox", { name: "平台证书" }));
  await user.click(await screen.findByRole("option", { name: /disjoint.example/ }));
  expect(editor.getByText("证书链没有共同有效期")).toBeTruthy();
  await user.click(editor.getByRole("combobox", { name: "平台证书" }));
  await user.click(await screen.findByRole("option", { name: /entry.example/ }));
  expect(editor.queryByText("证书尚未生效")).toBeNull();
  await user.click(editor.getByRole("combobox", { name: "从证书选择 SNI" }));
  expect(screen.queryByRole("option", { name: "*.entry.example" })).toBeNull();
  await user.click(await screen.findByRole("option", { name: "another.example" }));
  await user.type(editor.getByLabelText("端点名称"), "TLS entry");
  await user.type(editor.getByLabelText("端口"), "1443");
  await user.click(editor.getByRole("button", { name: /保\s*存/ }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].value).toMatchObject({
    certificateId: "cert_fixture",
    connection: { tls: { enabled: true, serverName: "another.example" } },
  });
});

it("configures REALITY target, SNI and generated credentials from the listener", async () => {
  const writes = inventoryAPI({ cores: [{ ...instances[0], adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" }] });
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Frankfurt" }));
  await user.click(screen.getByRole("button", { name: "为 FRA primary 添加监听端点" }));
  const editor = within(await screen.findByRole("region", { name: "添加监听端点" }));
  await user.click(editor.getByRole("radio", { name: "REALITY" }));
  await user.click(editor.getByRole("combobox", { name: "选择 REALITY 网站" }));
  await user.click(await screen.findByRole("option", { name: /www.microsoft.com/ }));
  expect(within(editor.getByRole("region", { name: "目标与 SNI" })).getByText("预设网站")).toBeTruthy();
  const keyFields = within(editor.getByRole("region", { name: "REALITY 密钥" }));
  await user.click(keyFields.getByRole("button", { name: "生成密钥" }));
  await keyFields.findByDisplayValue("synthetic-public-key");
  expect(keyFields.getByText("已填写")).toBeTruthy();
  await user.click(editor.getByRole("button", { name: "其他允许的 SNI" }));
  await user.click(editor.getByRole("combobox", { name: "添加允许的 SNI" }));
  await user.type(screen.getByRole("combobox", { name: "搜索选项" }), "microsoft.com");
  await user.click(screen.getByRole("option", { name: "添加“microsoft.com”" }));
  await user.keyboard("{Escape}");
  const shortIDFields = within(editor.getByRole("region", { name: "Short ID" }));
  expect(shortIDFields.getByLabelText("客户端 Short ID")).toHaveProperty("value", "0123456789abcdef");
  await user.click(shortIDFields.getByRole("button", { name: "生成额外的 Short ID" }));
  expect(shortIDFields.getByText("2 个")).toBeTruthy();
  await user.click(editor.getByRole("button", { name: "其他允许的 SNI" }));
  const handshakePort = editor.getByLabelText("握手端口");
  await user.clear(handshakePort);
  await user.type(handshakePort, "8443");
  const targetFields = within(editor.getByRole("region", { name: "目标与 SNI" }));
  expect(targetFields.getByText("自定义目标")).toBeTruthy();
  const sni = targetFields.getByLabelText("服务器名称（SNI）");
  await user.clear(sni);
  await user.type(sni, "cover.example");
  await user.click(targetFields.getByRole("combobox", { name: "选择 REALITY 网站" }));
  await user.click(await screen.findByRole("option", { name: /www.microsoft.com/ }));
  expect(handshakePort).toHaveProperty("value", "443");
  expect(sni).toHaveProperty("value", "cover.example");
  await user.clear(sni);
  await user.type(sni, "www.microsoft.com");
  await user.clear(handshakePort);
  await user.type(handshakePort, "8443");
  await user.type(editor.getByLabelText("允许的最大时差（毫秒）"), "60500");
  await user.type(editor.getByLabelText("端点名称"), "REALITY entry");
  await user.type(editor.getByLabelText("端口"), "1443");
  await user.click(editor.getByRole("button", { name: /保\s*存/ }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].value).toMatchObject({
    realityServer: { handshakeServer: "www.microsoft.com", handshakePort: 8443, maxTimeDifferenceMs: 60500, serverNames: ["www.microsoft.com", "microsoft.com"], privateKey: "synthetic-private-key", shortIds: ["0123456789abcdef", expect.stringMatching(/^[a-f0-9]{16}$/)] },
    connection: { tls: { serverName: "www.microsoft.com", fingerprint: "chrome", reality: { publicKey: "synthetic-public-key", shortId: "0123456789abcdef" } } },
  });
});

it("saves Hysteria2 listener congestion settings independently of connection options", async () => {
  const endpoint: ManagedEndpoint = {
    id: "hy2-entry",
    instanceId: instances[0].id,
    name: "Hysteria2 entry",
    authentication: "principals",
    certificateId: "cert_fixture",
    connection: {
      host: "0.0.0.0", port: 443, protocol: "hysteria2",
      tls: { enabled: true, serverName: "entry.example" },
    },
  };
  const writes = inventoryAPI({
    cores: [{ ...instances[0], version: "1.14.4-rw1" }],
    endpoints: [endpoint],
    certificates: [{ id: "cert_fixture", name: "entry.example", expiresAt: "2027-01-01T00:00:00Z", dnsNames: ["entry.example"] }],
  });
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
  await user.click(screen.getByRole("button", { name: /编\s*辑/ }));
  const editor = within(await screen.findByRole("region", { name: "编辑监听端点" }));
  await user.click(editor.getByRole("switch", { name: "忽略客户端带宽设置" }));
  await user.click(editor.getByRole("combobox", { name: "BBR 配置" }));
  await user.click(await screen.findByRole("option", { name: "保守" }));
  await user.click(editor.getByRole("button", { name: /保\s*存/ }));
  await user.click(await screen.findByRole("button", { name: "确认保存端点" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toMatchObject({
    path: "/api/managed-endpoints/hy2-entry",
    value: { hysteria2: { ignoreClientBandwidth: true, bbrProfile: "conservative" } },
  });
});


it("creates managed sing-box listeners with dynamic certificate provider, Trojan ALPN fallback, and Hysteria2 masquerade", async () => {
  const writes = inventoryAPI({
    cores: [{ ...instances[0], adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" }],
  });
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "Frankfurt" }));
  await user.click(screen.getByRole("button", { name: "为 FRA primary 添加监听端点" }));
  let editor = within(await screen.findByRole("region", { name: "添加监听端点" }));
  await user.type(editor.getByLabelText("端点名称"), "Trojan Dynamic");
  await user.click(editor.getByLabelText("协议"));
  await user.click(await screen.findByRole("option", { name: "Trojan" }));
  await user.type(editor.getByLabelText("端口"), "443");
  await user.click(editor.getByRole("radio", { name: "TLS" }));
  await user.type(editor.getByLabelText("服务器名称（SNI）"), "trojan.example");
  await user.click(editor.getByRole("combobox", { name: "ALPN" }));
  await user.click(await screen.findByRole("option", { name: "h2" }));
  await user.keyboard("{Escape}");
  await user.click(editor.getByRole("combobox", { name: "动态证书提供方（sing-box）" }));
  await user.click(await screen.findByRole("option", { name: "内联 ACME 自动签发" }));
  await user.type(editor.getByLabelText("证书域名"), "trojan.example");
  await user.click(editor.getByRole("button", { name: "添加回落规则" }));
  await user.click(editor.getAllByRole("combobox", { name: "ALPN" })[1]);
  await user.click(await screen.findByRole("option", { name: "h2" }));
  await user.type(editor.getByLabelText("目标地址"), "127.0.0.1");
  await user.type(editor.getByLabelText("目标端口"), "8080");
  await user.click(editor.getByRole("button", { name: /保\s*存/ }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].value).toMatchObject({
    name: "Trojan Dynamic",
    tlsCertificateProviderConfig: { type: "acme", domain: ["trojan.example"] },
    fallbacks: [{ alpn: "h2", host: "127.0.0.1", port: 8080 }],
  });
  expect(writes[0].value).not.toHaveProperty("certificateId");

  await user.click(screen.getByRole("button", { name: "为 FRA primary 添加监听端点" }));
  editor = within(await screen.findByRole("region", { name: "添加监听端点" }));
  await user.type(editor.getByLabelText("端点名称"), "Hy2 Masq");
  await user.click(editor.getByLabelText("协议"));
  await user.click(await screen.findByRole("option", { name: "Hysteria2" }));
  await user.type(editor.getByLabelText("端口"), "8443");
  await user.type(editor.getByLabelText("服务器名称（SNI）"), "hy2.example");
  await user.click(editor.getByRole("combobox", { name: "动态证书提供方（sing-box）" }));
  await user.click(await screen.findByRole("option", { name: "引用共享证书提供方标签" }));
  await user.type(editor.getByLabelText("共享证书提供方标签"), "shared-acme");
  await user.click(editor.getByRole("switch", { name: "Brutal 调试日志" }));
  await user.click(editor.getByRole("combobox", { name: "伪装响应（Masquerade）" }));
  await user.click(await screen.findByRole("option", { name: "自定义 HTTP 响应（string）" }));
  await user.type(editor.getByLabelText("HTTP 状态码"), "200");
  await user.type(editor.getByLabelText("响应正文"), "ok");
  await user.click(editor.getByRole("button", { name: "添加伪装响应头" }));
  await user.type(editor.getByLabelText("响应头名称"), "X-Fake");
  await user.type(editor.getByLabelText("响应头值"), "1");
  await user.click(editor.getByRole("button", { name: /保\s*存/ }));
  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1].value).toMatchObject({
    name: "Hy2 Masq",
    tlsCertificateProvider: "shared-acme",
    hysteria2: {
      brutalDebug: true,
      masquerade: {
        type: "string",
        statusCode: 200,
        content: "ok",
        headers: { "X-Fake": "1" },
      },
    },
  });
});