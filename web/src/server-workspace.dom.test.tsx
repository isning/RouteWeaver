// @vitest-environment jsdom
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ConfirmationProvider } from "@/ui-patterns/confirmations";
import { ServersPage } from "./Infrastructure";
import { WorkspaceHistoryContext } from "./SubscriptionContext";
import { createWorkspaceHistory, type WorkspaceHistory } from "./workspace-history";
import { hasUnsavedChanges } from "./navigation";
import type { AgentState, ManagedEndpoint } from "./types";

const host = { id: "host-setup", name: "Setup server", address: "setup.example.com" };
const otherHost = { id: "host-moved", name: "Other server", address: "other.example.com" };
const core = { id: "core-setup", hostId: host.id, name: "Setup core", adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
const endpoint: ManagedEndpoint = {
  id: "listener-setup", instanceId: core.id, name: "Setup listener",
  connection: { protocol: "socks", host: "0.0.0.0", port: 1080 },
};
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
  status, headers: { "Content-Type": "application/json" },
});

const histories: WorkspaceHistory[] = [];
function mount({ listeners = [], phase = "unregistered", relatedPath = false, noCore = false, coreHostId = host.id, ownedHistory = false, secondHost = false, configuredCore = false }: {
  listeners?: ManagedEndpoint[];
  phase?: string;
  relatedPath?: boolean;
  noCore?: boolean;
  coreHostId?: string;
  ownedHistory?: boolean;
  secondHost?: boolean;
  configuredCore?: boolean;
} = {}) {
  const controls = { removeCore: false, movedCoreHostId: null as string | null, failSave: false, failReveal: false, failState: false, failInventory: false, inventoryReply: null as Promise<Response> | null };
  const writes: { path: string; value: Record<string, unknown> }[] = [];
  const current = [...listeners];
  const currentCores = noCore ? [] : [{ ...core, hostId: coreHostId, ...(configuredCore ? {
    logLevel: "debug", ntp: { server: "time.example", intervalSeconds: 60 },
  } : {}) }];
  const state: AgentState = { instanceId: core.id, phase };
  if (phase === "observed_conformant") state.state = {
    phase, nativeChecked: true, recoveryRequired: false,
    observed: { known: true, observedAt: "2020-01-02T03:04:05Z", generation: "old", evidence: "synthetic" },
  };
  vi.stubGlobal("fetch", vi.fn(async (input, init) => {
    const path = String(input);
    if (init?.method === "PUT" && path === `/api/core-instances/${core.id}`) {
      const value = JSON.parse(init.body);
      writes.push({ path, value });
      currentCores.splice(0, currentCores.length, value);
      return json(value);
    }
    if (init?.method === "POST") {
      const value = JSON.parse(init.body);
      writes.push({ path, value });
      if (path === "/api/core-instances") currentCores.push(value);
      if (path === "/api/managed-endpoints") {
        if (controls.failSave) return json({ error: "监听端点保存暂时失败" }, 503);
        current.push(value);
      }
      if (path === "/api/agent/hosts/enrollments") return json({
        scope: { nodeId: host.id, enrollmentEpoch: "synthetic" },
        token: "synthetic-test-token",
      });
      return json(value);
    }
    if (path === `/api/admin/nodes/${host.id}/observability`) return json({ nodeId: host.id, config: { revision: 1, observerInstanceId: "", billedInterfaces: [], provider: null }, latest: null, provider: {} });
    if (/\/api\/agent\/hosts\/[^/]+\/state$/.test(path)) return json({ nodeId: path.split("/").at(-2), phase: "unregistered" });
    if (path === "/api/hosts") return json(secondHost || controls.movedCoreHostId ? [host, otherHost] : [host]);
    if (path === "/api/core-instances") return json(controls.removeCore ? [] : currentCores.map((value) => controls.movedCoreHostId ? { ...value, hostId: controls.movedCoreHostId } : value));
    if (path === "/api/managed-endpoints") {
      if (controls.inventoryReply) return controls.inventoryReply.then((response) => response.clone());
      const baseList = relatedPath && current.length === 0 ? [endpoint] : current;
      const listView = relatedPath
        ? baseList.map((item) =>
            item.instanceId === core.id
              ? {
                  ...item,
                  boundRoute: {
                    id: "path/setup",
                    name: "Saved setup path",
                    enabled: true,
                    exposure: "public",
                    hopCount: 1,
                    hopIndex: 0,
                    exitLabel: "直连",
                  },
                }
              : item,
          )
        : current;
      return controls.failInventory ? json({ error: "清单暂时不可用" }, 503) : json(listView);
    }
    if (path.endsWith("/reveal")) return controls.failReveal
      ? json({ error: "无权读取监听端点凭据" }, 403)
      : json(endpoint);
    if (/\/api\/agent\/instances\/[^/]+\/state$/.test(path)) return controls.failState
      ? json({ error: "实例状态读取暂时失败" }, 503)
      : json(state);
    if (path === "/api/server-deployments" && relatedPath) return json([
      { id: "path/setup", name: "Saved setup path", status: "draft", diagnostics: [], ir: { programs: [{ instance: core }] } },
      { id: "other-path", name: "Other core path", status: "draft", diagnostics: [], ir: { programs: [{ instance: { ...core, id: "other" } }] } },
    ]);
    return json([]);
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  const controller = ownedHistory ? createWorkspaceHistory({
    isDirty: hasUnsavedChanges, confirm: () => {}, accept: () => {},
  }) : null;
  if (controller) histories.push(controller);
  render(<QueryClientProvider client={client}>
    <ConfirmationProvider>
      {controller ? <WorkspaceHistoryContext.Provider value={{ current: controller }}><ServersPage /></WorkspaceHistoryContext.Provider> : <ServersPage />}
    </ConfirmationProvider>
  </QueryClientProvider>);
  return { controls, writes, client, controller };
}

beforeAll(() => {
  Object.defineProperty(window, "matchMedia", { writable: true, value: vi.fn((media) => ({
    matches: false, media, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
  })) });
  const original = window.getComputedStyle;
  window.getComputedStyle = (element) => original(element);
});
beforeEach(() => {
  history.replaceState(null, "", "#servers");
  vi.stubEnv("NODE_ENV", "development");
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
});
afterEach(() => { cleanup(); histories.splice(0).forEach((controller) => controller.dispose()); vi.unstubAllGlobals(); vi.unstubAllEnvs(); });

it("opens a durable server page with URL identity and no detail dialog", async () => {
  const { writes } = mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  const page = await screen.findByRole("region", { name: host.name });
  expect(location.hash).toBe(`#servers?host=${host.id}`);
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(within(page).getByRole("heading", { level: 1, name: host.name })).toBeTruthy();
  expect(within(page).getByText(host.address)).toBeTruthy();
  await waitFor(() => expect(document.activeElement).toBe(within(page).getByRole("heading", { level: 1 })));
  await user.click(within(page).getByRole("button", { name: "返回服务器清单" }));
  expect(location.hash).toBe("#servers");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: host.name })));
  expect(writes).toEqual([]);
});

it("opens a host-only URL with read-only resource and core records, without revealing credentials", async () => {
  history.replaceState(null, "", `#servers?host=${host.id}`);
  const { writes } = mount();
  const page = await screen.findByRole("region", { name: host.name });
  expect(within(page).getByRole("tab", { name: "概览" }).getAttribute("aria-selected")).toBe("true");
  expect(within(page).getByRole("button", { name: "添加核心" })).toBeTruthy();
  await waitFor(() => expect(vi.mocked(fetch).mock.calls.some(([input]) => String(input) === `/api/admin/nodes/${host.id}/observability`)).toBe(true));
  expect(vi.mocked(fetch).mock.calls.some(([input]) => String(input) === `/api/agent/instances/${core.id}/state`)).toBe(true);
  expect(vi.mocked(fetch).mock.calls.some(([input]) => String(input).endsWith("/reveal"))).toBe(false);
  expect(writes).toEqual([]);
});

it("keeps the selected core across keyboard tab navigation and filters configuration records by server", async () => {
  history.replaceState(null, "", `#servers?host=${host.id}&instance=${core.id}`);
  const { writes } = mount({ relatedPath: true });
  const user = userEvent.setup();
  const corePage = await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  expect(screen.queryByRole("region", { name: host.name })).toBeNull();
  await user.click(within(corePage).getByRole("button", { name: host.name }));
  const page = await screen.findByRole("region", { name: host.name });
  const selected = within(page).getByRole("tab", { name: "核心与监听" });
  await user.click(selected);
  selected.focus();
  await user.keyboard("{ArrowRight}{Enter}");
  const records = within(page).getByRole("tab", { name: "关联线路" });
  expect(records.getAttribute("aria-selected")).toBe("true");
  expect(document.activeElement).toBe(records);
  expect(location.hash).toBe(`#servers?host=${host.id}&section=records`);
  expect(within(page).getByRole("link", { name: "查看线路 Saved setup path" })).toBeTruthy();
  await user.click(selected);
  await user.click(within(page).getByRole("button", { name: "管理核心" }));
  expect(screen.getByRole("region", { name: `${host.name}的${core.name}` })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "返回核心列表" }));
  expect(location.hash).toBe(`#servers?host=${host.id}&section=cores`);
  expect(screen.getByRole("region", { name: host.name })).toBeTruthy();
  expect(writes).toEqual([]);
});

it("restores visited server and core pages through Back and Forward even when inventory refresh fails", async () => {
  const { controls, client, writes } = mount({ ownedHistory: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "管理核心" }));
  await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  controls.failInventory = true;
  await act(async () => { await client.invalidateQueries({ queryKey: ["infrastructure"] }); });
  act(() => history.back());
  await waitFor(() => expect(location.hash).toBe(`#servers?host=${host.id}`));
  await waitFor(() => expect(screen.queryByRole("region", { name: `${host.name}的${core.name}` })).toBeNull());
  expect(screen.getByRole("button", { name: "管理核心" })).toBeTruthy();
  expect(screen.getByText("服务器清单刷新失败，以下保留已有记录与刚保存的配置。")).toBeTruthy();
  act(() => history.forward());
  await waitFor(() => expect(location.hash).toBe(`#servers?host=${host.id}&instance=${core.id}`));
  expect(await screen.findByRole("region", { name: `${host.name}的${core.name}` })).toBeTruthy();
  expect(writes).toEqual([]);
});

it("retains the same server page node underneath a cancellable editor", async () => {
  const { writes } = mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  const page = await screen.findByRole("region", { name: host.name });
  const action = within(page).getByRole("button", { name: "添加核心" });
  await user.click(action);
  const editor = await screen.findByRole("region", { name: "添加核心实例" });
  expect(page.isConnected).toBe(true);
  expect(screen.queryByRole("dialog")).toBeNull();
  await user.click(within(editor).getByRole("button", { name: "取消" }));
  await waitFor(() => expect(screen.queryByRole("region", { name: "添加核心实例" })).toBeNull());
  expect(screen.getByRole("region", { name: host.name })).toBe(page);
  await waitFor(() => expect(document.activeElement).toBe(action));
  expect(writes).toEqual([]);
});

it.each(["section=unknown", "section=cores&section=records", "instance=", "host="])("rejects ambiguous or unsupported workspace state: %s", async (query) => {
  history.replaceState(null, "", `#servers?host=${host.id}&${query}`);
  const { writes } = mount();
  expect(await screen.findByText("找不到匹配的服务器与核心，请从服务器清单重新选择。")).toBeTruthy();
  expect(screen.queryByRole("region", { name: host.name })).toBeNull();
  expect(writes).toEqual([]);
});

async function selectedCore(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "管理核心" }));
  return await screen.findByRole("region", { name: `${host.name}的${core.name}` });
}

it("retires the old server/core context after editing the core onto another server", async () => {
  const { writes } = mount({ secondHost: true, ownedHistory: true });
  const user = userEvent.setup();
  await selectedCore(user);
  await user.click(screen.getByRole("button", { name: "编辑核心" }));
  const editor = await screen.findByRole("region", { name: "编辑核心实例" });
  await user.click(within(editor).getByLabelText("所属服务器"));
  await user.click(await screen.findByRole("option", { name: otherHost.name }));
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  expect(await screen.findByText("此核心已转移到其他服务器。请打开核心所在服务器后继续配置。")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "接入 Agent" })).toBeNull();
  expect(screen.getByRole("button", { name: "添加监听端点" })).toHaveProperty("disabled", true);
  expect(writes).toEqual([{ path: `/api/core-instances/${core.id}`, value: expect.objectContaining({ hostId: otherHost.id }) }]);
  await user.click(screen.getByRole("button", { name: "打开核心所在服务器" }));
  const moved = await screen.findByRole("region", { name: `${otherHost.name}的${core.name}` });
  expect(location.hash).toBe(`#servers?host=${otherHost.id}&instance=${core.id}`);
  expect(within(moved).queryByRole("button", { name: "接入 Agent" })).toBeNull();
  act(() => history.back());
  await waitFor(() => expect(location.hash).toBe(`#servers?host=${host.id}&instance=${core.id}`));
  expect(await screen.findByText("找不到匹配的服务器与核心，请从服务器清单重新选择。")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "接入 Agent" })).toBeNull();
  expect(writes).toHaveLength(1);
});

async function fillValidListener(user: ReturnType<typeof userEvent.setup>, editor: HTMLElement) {
  await user.type(within(editor).getByLabelText("端点名称"), "Retained draft");
  const ip = within(editor).getByLabelText("监听 IP");
  await user.clear(ip);
  await user.type(ip, "127.0.0.1");
  const port = within(editor).getByLabelText("端口");
  await user.clear(port);
  await user.type(port, "1088");
}

it.each(["core", "overview"] as const)("saves the complete listener fixture when its %s owner remains valid", async (origin) => {
  const { writes } = mount();
  const user = userEvent.setup();
  if (origin === "core") {
    const page = await selectedCore(user);
    await user.click(within(page).getByRole("button", { name: "添加监听端点" }));
  } else {
    await user.click(await screen.findByRole("button", { name: host.name }));
    await user.click(screen.getByRole("button", { name: `为 ${core.name} 添加监听端点` }));
  }
  const editor = await screen.findByRole("region", { name: "添加监听端点" });
  await fillValidListener(user, editor);
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(screen.queryByRole("region", { name: "添加监听端点" })).toBeNull());
  expect(writes).toEqual([{ path: "/api/managed-endpoints", value: expect.objectContaining({
    name: "Retained draft", instanceId: core.id,
    authentication: "principals",
    connection: { host: "127.0.0.1", port: 1088, protocol: "vless" },
  }) }]);
});

it("keeps an unsaved listener draft but blocks its submission after authoritative core removal", async () => {
  const { controls, client, writes } = mount();
  const user = userEvent.setup();
  const page = await selectedCore(user);
  await user.click(within(page).getByRole("button", { name: "添加监听端点" }));
  const editor = await screen.findByRole("region", { name: "添加监听端点" });
  await fillValidListener(user, editor);
  const save = within(editor).getByRole("button", { name: "保存" });
  const form = within(editor).getByLabelText("端点名称").closest("form")!;
  controls.removeCore = true;
  await act(async () => {
    await client.invalidateQueries({ queryKey: ["infrastructure"] });
    expect(client.getQueryState(["infrastructure"])).toMatchObject({
      status: "success", fetchStatus: "idle", data: { instances: [] },
    });
    // The completed response is authoritative even before its React notification.
    expect(save).toHaveProperty("disabled", false);
    fireEvent.submit(form);
  });
  expect(writes).toEqual([]);
  // Copy/disabled state is asserted after the observer renders the same task.
  expect(await within(editor).findByText("此核心已从清单移除。请返回核心列表重新选择。")).toBeTruthy();
  expect(screen.getByRole("region", { name: "添加监听端点" })).toBe(editor);
  expect(within(editor).getByLabelText("端点名称")).toHaveProperty("value", "Retained draft");
  expect(within(editor).getByLabelText("监听 IP")).toHaveProperty("value", "127.0.0.1");
  expect(within(editor).getByLabelText("端口")).toHaveProperty("value", "1088");
  expect(save).toHaveProperty("disabled", true);
  await act(async () => { fireEvent.submit(form); });
  await user.click(within(editor).getByRole("button", { name: "取消" }));
  await user.click(await screen.findByRole("button", { name: "继续编辑" }));
  expect(within(editor).getByLabelText("端点名称")).toHaveProperty("value", "Retained draft");
  expect(writes).toEqual([]);
});

it.each(["removed", "moved"] as const)("retains an overview-origin listener draft but blocks its %s original core", async (change) => {
  const { controls, client, writes } = mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: `为 ${core.name} 添加监听端点` }));
  const editor = await screen.findByRole("region", { name: "添加监听端点" });
  await fillValidListener(user, editor);
  const save = within(editor).getByRole("button", { name: "保存" });
  const form = within(editor).getByLabelText("端点名称").closest("form")!;
  expect(location.hash).toBe(`#servers?host=${host.id}`);
  if (change === "removed") controls.removeCore = true;
  else controls.movedCoreHostId = otherHost.id;
  await act(async () => {
    await client.invalidateQueries({ queryKey: ["infrastructure"] });
    expect(client.getQueryState(["infrastructure"])).toMatchObject({
      status: "success", fetchStatus: "idle",
      data: { instances: change === "removed" ? [] : [{ ...core, hostId: otherHost.id }] },
    });
    expect(save).toHaveProperty("disabled", false);
    fireEvent.submit(form);
  });
  expect(writes).toEqual([]);
  const message = change === "removed"
    ? "此核心已从清单移除。请返回核心列表重新选择。"
    : "此核心已转移到其他服务器。请打开核心所在服务器后继续配置。";
  expect(await within(editor).findByText(message)).toBeTruthy();
  expect(screen.getByRole("region", { name: "添加监听端点" })).toBe(editor);
  expect(within(editor).getByLabelText("端点名称")).toHaveProperty("value", "Retained draft");
  expect(within(editor).getByLabelText("监听 IP")).toHaveProperty("value", "127.0.0.1");
  expect(within(editor).getByLabelText("端口")).toHaveProperty("value", "1088");
  expect(save).toHaveProperty("disabled", true);
  await act(async () => { fireEvent.submit(form); });
  await user.click(within(editor).getByRole("button", { name: "取消" }));
  await user.click(await screen.findByRole("button", { name: "继续编辑" }));
  expect(within(editor).getByLabelText("端点名称")).toHaveProperty("value", "Retained draft");
  expect(writes).toEqual([]);
});

it.each(["before issuance", "after issuance"])("keeps server enrollment independent of a moved core %s", async (stage) => {
  const { controls, client, writes } = mount();
  const user = userEvent.setup();
  await selectedCore(user);
  await user.click(screen.getByRole("button", { name: `返回 ${host.name}` }));
  await user.click(await screen.findByRole("button", { name: "接入 Agent" }));
  const enrollment = await screen.findByRole("dialog", { name: "接入服务器 Agent" });
  if (stage === "after issuance") {
    await user.click(within(enrollment).getByRole("button", { name: "创建接入凭据" }));
    await within(enrollment).findByLabelText("接入令牌");
  }
  controls.movedCoreHostId = otherHost.id;
  await act(async () => { await client.invalidateQueries({ queryKey: ["infrastructure"] }); });
  expect(screen.getByRole("dialog", { name: "接入服务器 Agent" })).toBe(enrollment);
  if (stage === "before issuance") {
    await user.click(within(enrollment).getByRole("button", { name: "创建接入凭据" }));
  }
  expect(await within(enrollment).findByLabelText("接入令牌")).toHaveProperty("value", "synthetic-test-token");
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({ path: "/api/agent/hosts/enrollments", value: { nodeId: host.id } });
  expect(writes[0].value).not.toHaveProperty("instanceId");
  expect(hasUnsavedChanges()).toBe(true);
});

it("does not treat failed inventory refresh as proof that the selected core was removed", async () => {
  const { controls, client, writes } = mount();
  const user = userEvent.setup();
  await selectedCore(user);
  controls.removeCore = true;
  controls.failInventory = true;
  await act(async () => { await client.invalidateQueries({ queryKey: ["infrastructure"] }); });
  expect(await screen.findByText("服务器清单刷新失败，以下保留已有记录与刚保存的配置。")).toBeTruthy();
  expect(screen.queryByText("此核心已从清单移除。请返回核心列表重新选择。")).toBeNull();
  expect(screen.queryByRole("button", { name: "接入 Agent" })).toBeNull();
  expect(writes).toEqual([]);
});

it("does not resurrect a removed core when Back revisits its old workspace URL", async () => {
  const { controls, client, writes } = mount({ ownedHistory: true });
  const user = userEvent.setup();
  await selectedCore(user);
  controls.removeCore = true;
  await act(async () => { await client.invalidateQueries({ queryKey: ["infrastructure"] }); });
  await user.click(await screen.findByRole("button", { name: "返回服务器清单" }));
  act(() => history.back());
  await waitFor(() => expect(location.hash).toBe(`#servers?host=${host.id}&instance=${core.id}`));
  expect(await screen.findByText("找不到匹配的服务器与核心，请从服务器清单重新选择。")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "接入 Agent" })).toBeNull();
  expect(writes).toEqual([]);
});


 it.each([
  ["设置采集与额度", "诊断"],
  ["查看线路", "关联线路"],
 ])("hands off overview shortcut %s to its destination tab", async (action, destination) => {
  history.replaceState(null, "", `#servers?host=${host.id}`);
  const { writes } = mount({ relatedPath: true });
  const user = userEvent.setup();
  const page = await screen.findByRole("region", { name: host.name });
  await user.click(within(page).getByRole("button", { name: action }));
  const tab = within(page).getByRole("tab", { name: destination });
  expect(tab.getAttribute("aria-selected")).toBe("true");
  expect(document.activeElement).toBe(tab);
  await user.click(within(page).getByRole("tab", { name: "概览" }));
  expect(document.activeElement).toBe(within(page).getByRole("tab", { name: "概览" }));
  expect(writes).toEqual([]);
 });

it("copies core settings to a fresh instance without writing listeners", async () => {
  const { writes } = mount({ configuredCore: true, listeners: [endpoint] });
  const user = userEvent.setup();
  await selectedCore(user);
  await user.click(screen.getByRole("button", { name: "复制核心设置" }));
  const editor = within(await screen.findByRole("region", { name: "复制核心实例" }));
  expect(editor.getByRole("textbox", { name: "实例名称" })).toHaveProperty("value", "Setup core 副本");
  expect(writes).toEqual([]);
  await user.click(editor.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(writes).toEqual([{ path: "/api/core-instances", value: expect.objectContaining({
    id: expect.stringMatching(/^core_/), hostId: host.id, name: "Setup core 副本",
    adapterId: core.adapterId, version: core.version, logLevel: "debug",
    ntp: { server: "time.example", intervalSeconds: 60 },
  }) }]));
  expect(writes[0].value.id).not.toBe(core.id);
});
