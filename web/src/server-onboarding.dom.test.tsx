// @vitest-environment jsdom
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ConfirmationProvider } from "@/ui-patterns/confirmations";
import { ServersPage } from "./Infrastructure";
import { WorkspaceHistoryContext } from "./SubscriptionContext";
import { createWorkspaceHistory, type WorkspaceHistory } from "./workspace-history";
import { hasUnsavedChanges } from "./navigation";
import type { AgentState, ManagedEndpoint } from "./types";

const host = { id: "host-setup", name: "Setup server", address: "setup.example.com" };
const core = { id: "core-setup", hostId: host.id, name: "Setup core", adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
const otherHost = { id: "host-target", name: "Target server", address: "target.example.com" };
const otherCore = { ...core, id: "core-target", hostId: otherHost.id, name: "Target core" };
const endpoint: ManagedEndpoint = {
  id: "listener-setup", instanceId: core.id, name: "Setup listener",
  connection: { protocol: "socks", host: "0.0.0.0", port: 1080 },
};
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
  status, headers: { "Content-Type": "application/json" },
});

const histories: WorkspaceHistory[] = [];
function mount({ listeners = [], phase = "unregistered", relatedPath = false, noCore = false, coreHostId = host.id, ownedHistory = false, otherServer = false }: {
  listeners?: ManagedEndpoint[];
  phase?: string;
  relatedPath?: boolean;
  noCore?: boolean;
  coreHostId?: string;
  ownedHistory?: boolean;
  otherServer?: boolean;
} = {}) {
  const controls = { failSave: false, failReveal: false, failState: false, failInventory: false, inventoryReply: null as Promise<Response> | null };
  const writes: { path: string; value: Record<string, unknown> }[] = [];
  const current = [...listeners];
  const currentCores = noCore ? [] : [{ ...core, hostId: coreHostId }, ...(otherServer ? [otherCore] : [])];
  const state: AgentState = { instanceId: core.id, phase };
  if (phase === "observed_conformant") state.state = {
    phase, nativeChecked: true, recoveryRequired: false,
    observed: { known: true, observedAt: "2020-01-02T03:04:05Z", generation: "old", evidence: "synthetic" },
  };
  vi.stubGlobal("fetch", vi.fn(async (input, init) => {
    const path = String(input);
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
    if (/\/api\/agent\/hosts\/[^/]+\/state$/.test(path)) return json({ nodeId: path.split("/").at(-2), phase: "unregistered", services: [] });
    if (path === `/api/admin/nodes/${host.id}/observability`) return json({ nodeId: host.id, config: { revision: 1, observerInstanceId: "", billedInterfaces: [], provider: null }, latest: null, provider: {} });
    if (path === "/api/hosts") return json(otherServer ? [host, otherHost] : [host]);
    if (path === "/api/core-instances") return json(currentCores);
    if (path === "/api/managed-endpoints") {
      if (controls.inventoryReply) return controls.inventoryReply.then((response) => response.clone());
      const listView = relatedPath
        ? current.map((item) =>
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
    const summary = current.find((item) => path === `/api/managed-endpoints/${encodeURIComponent(item.id)}`);
    if (summary) return json({ ...summary, connection: { ...summary.connection, uuid: undefined, username: undefined, password: undefined } });
    if (path.endsWith("/reveal")) return controls.failReveal
      ? json({ error: "无权读取监听端点凭据" }, 403)
      : json(current.find((item) => path.endsWith(`/${encodeURIComponent(item.id)}/reveal`)) ?? endpoint);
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

async function openSetup(user: ReturnType<typeof userEvent.setup>) {
  await user.click(await screen.findByRole("button", { name: host.name }));
  const hostSheet = await screen.findByRole("region", { name: host.name });
  const opener = within(hostSheet).getByRole("button", { name: "管理核心" });
  await user.click(opener);
  const sheet = await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  return { sheet, opener, hostSheet };
}

it("continues from a saved core through a scoped listener and real route navigation without enrollment or application", async () => {
  const { controls, writes } = mount();
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  expect(await within(sheet).findByText("尚未下发任务")).toBeTruthy();
  expect(within(sheet).getByRole("heading", { name: "核心运行状态" })).toBeTruthy();
  expect(within(sheet).queryByRole("link", { name: /创建线路$/ })).toBeNull();
  await user.click(within(sheet).getByRole("button", { name: "添加监听端点" }));
  const editor = await screen.findByRole("region", { name: "添加监听端点" });
  expect(within(editor).getByLabelText("所属服务器").textContent).toBe(host.name);
  expect(within(editor).getByLabelText("所属核心").textContent).toBe(core.name);
  await user.type(within(editor).getByLabelText("端点名称"), "New listener");
  await user.type(within(editor).getByLabelText("端口", { exact: true }), "8443");
  controls.failSave = true;
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  expect(await within(editor).findByText("监听端点保存暂时失败")).toBeTruthy();
  expect(within(editor).getByLabelText("端点名称")).toHaveProperty("value", "New listener");
  controls.failSave = false;
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  const resumed = await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  expect(await within(resumed).findByText("New listener")).toBeTruthy();
  expect(within(resumed).getByRole("link", { name: "用 New listener 创建线路" }).getAttribute("href")).toBe(`#published-routes?entryEndpoint=${encodeURIComponent(String(writes[1].value.id))}`);
  expect(within(resumed).getByText("保存端点不会立即重启节点；在「线路」中确认应用后自动编译下发。")).toBeTruthy();
  expect(writes).toHaveLength(2);
  expect(writes.every((write) => write.path === "/api/managed-endpoints")).toBe(true);
  expect(writes[1].value).toMatchObject({ instanceId: core.id, authentication: "principals", connection: { host: "0.0.0.0", port: 8443, protocol: "vless" } });
});

it("returns a discarded listener to the same core action and then the original server opener", async () => {
  const { writes } = mount();
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  await user.click(within(sheet).getByRole("button", { name: "添加监听端点" }));
  const editor = await screen.findByRole("region", { name: "添加监听端点" });
  await user.type(within(editor).getByLabelText("端点名称"), "Keep until discarded");
  for (let attempt = 0; attempt < 2; attempt++) {
    await user.click(within(editor).getByRole("button", { name: "取消" }));
    const confirmation = await screen.findByRole("alertdialog", { name: "放弃尚未保存的配置修改？" });
    await user.click(within(confirmation).getByRole("button", { name: attempt ? "放弃修改" : "继续编辑" }));
  }
  const resumed = await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  await waitFor(() => expect(document.activeElement).toBe(within(resumed).getByRole("button", { name: "添加监听端点" })));
  await user.click(within(resumed).getByRole("button", { name: `返回 ${host.name}` }));
  const restoredHost = await screen.findByRole("region", { name: host.name });
  await waitFor(() => expect(document.activeElement).toBe(within(restoredHost).getByRole("button", { name: "管理核心" })));
  expect(writes).toEqual([]);
});

it("keeps old observation time and read failure distinct from registration or current connectivity", async () => {
  const { controls, writes } = mount({ phase: "observed_conformant" });
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  expect(await within(sheet).findByText(/最近节点上报/)).toHaveProperty("textContent", expect.stringContaining("2020"));
  expect(within(sheet).getByText("平台最近记录的实例状态")).toBeTruthy();
  expect(within(sheet).queryByText("已连接")).toBeNull();
  controls.failState = true;
  await user.click(within(sheet).getByRole("button", { name: "刷新实例状态" }));
  expect(await within(sheet).findByText("刷新失败，以下为上次读取的实例记录。")).toBeTruthy();
  expect(within(sheet).queryByText("尚未接入")).toBeNull();
  expect(writes).toEqual([]);
});

it("links only paths containing this core and keeps denied endpoint reads in the active setup task", async () => {
  const { controls, writes } = mount({ listeners: [endpoint], relatedPath: true });
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  expect(within(sheet).getByRole("link", { name: "查看线路 Saved setup path" }).getAttribute("href")).toBe("#published-routes");
  expect(within(sheet).queryByText("Other core path")).toBeNull();
  controls.failReveal = true;
  await user.click(within(sheet).getByRole("button", { name: "编辑监听端点 Setup listener" }));
  expect(await within(sheet).findByText("无权读取监听端点凭据")).toBeTruthy();
  expect(screen.queryByRole("region", { name: "编辑监听端点" })).toBeNull();
  expect(writes).toEqual([]);
});

it("creates credentials only on explicit submission and clears the token when continuing back to the instance", async () => {
  const { writes } = mount();
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  await user.click(screen.getByRole("button", { name: `返回 ${host.name}` }));
  await user.click(await screen.findByRole("button", { name: "接入 Agent" }));
  const enrollment = await screen.findByRole("dialog", { name: "接入服务器 Agent" });
  expect(writes).toEqual([]);
  expect(within(enrollment).getByText(/旧 Agent 凭据失效/)).toBeTruthy();
  await user.click(within(enrollment).getByRole("button", { name: "创建接入凭据" }));
  expect(await within(enrollment).findByText("接入凭据已创建")).toBeTruthy();
  expect(within(enrollment).getByText(/后续添加核心无需重新接入/)).toBeTruthy();
  expect(within(enrollment).getByLabelText("接入令牌").getAttribute("type")).toBe("password");
  await user.click(within(enrollment).getByRole("button", { name: "显示接入令牌" }));
  expect(within(enrollment).getByLabelText("接入令牌").getAttribute("type")).toBe("text");
  expect(writes).toHaveLength(1);
  await user.click(within(enrollment).getByRole("button", { name: "隐藏接入令牌" }));
  expect(within(enrollment).getByLabelText("接入令牌").getAttribute("type")).toBe("password");
  await user.click(within(enrollment).getAllByRole("button", { name: "关闭" }).at(-1)!);
  await waitFor(() => expect(screen.queryByLabelText("接入令牌")).toBeNull());
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({ path: "/api/agent/hosts/enrollments", value: { nodeId: host.id } });
  expect(screen.getByRole("tab", { name: "概览" }).getAttribute("aria-selected")).toBe("true");
});


it("opens the exact newly registered core setup and preserves its managed listener defaults", async () => {
  const { writes } = mount({ noCore: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "开始配置核心" }));
  const editor = await screen.findByRole("region", { name: "添加核心实例" });
  await user.type(within(editor).getByLabelText("实例名称"), "Created managed core");
  await user.click(within(editor).getByLabelText("核心家族"));
  await user.click(await screen.findByText("受管 Xray", { selector: "[cmdk-item] span" }));
  await user.click(within(editor).getByLabelText("核心日志级别"));
  await user.click(await screen.findByRole("option", { name: "warning" }));
  await user.click(within(editor).getByLabelText("日志 IP 地址脱敏"));
  await user.click(await screen.findByRole("option", { name: "隐藏完整 IP 地址" }));
  const accessLog = within(editor).getByRole("switch", { name: "关闭访问日志" });
  await user.click(accessLog);
  expect(within(editor).queryByRole("switch", { name: "记录 DNS 查询" })).toBeNull();
  await user.click(accessLog);
  await user.click(within(editor).getByRole("switch", { name: "记录 DNS 查询" }));
  await user.type(within(editor).getByLabelText("上游 DNS 地址"), "127.0.0.2");
  await user.click(within(editor).getByLabelText("上游 DNS 传输"));
  await user.click(await screen.findByRole("option", { name: "TCP" }));
  await user.click(within(editor).getByLabelText("解析地址族"));
  await user.click(await screen.findByRole("option", { name: "仅 IPv6" }));
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  const setup = await screen.findByRole("region", { name: `${host.name}的Created managed core` });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(within(setup).getByText("核心配置已保存")).toBeTruthy();
  await user.click(within(setup).getByRole("button", { name: "添加监听端点" }));
  const listener = await screen.findByRole("region", { name: "添加监听端点" });
  expect(within(listener).getByLabelText("所属核心").textContent).toBe("Created managed core");
  expect(within(listener).getByText("VLESS")).toBeTruthy();
  expect(within(listener).getByLabelText("端口")).toHaveProperty("value", "");
  expect(writes).toHaveLength(1);
  expect(writes[0].value).toMatchObject({ hostId: host.id, adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1", logLevel: "warning", logDNS: true, logAddressMask: "full",
    dnsUpstream: { address: "127.0.0.2", transport: "tcp", addressFamily: "ipv6" },
  });
});

it("saves shared NTP and cache options from the sing-box core editor", async () => {
  const { writes } = mount({ noCore: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "开始配置核心" }));
  const editor = within(await screen.findByRole("region", { name: "添加核心实例" }));
  await user.type(editor.getByLabelText("实例名称"), "Timed core");
  await user.click(editor.getByLabelText("核心日志级别"));
  await user.click(await screen.findByRole("option", { name: "关闭日志" }));
  await user.click(editor.getByRole("switch", { name: "日志时间戳" }));
  await user.type(editor.getByLabelText("NTP 服务器"), "127.0.0.1");
  await user.type(editor.getByLabelText("NTP 端口"), "10123");
  await user.type(editor.getByLabelText("同步间隔（秒）"), "60");
  await user.click(editor.getByLabelText("缓存文件"));
  await user.click(await screen.findByRole("option", { name: /^启用$/ }));
  await user.type(editor.getByLabelText("缓存标识"), "office-dns");
  await user.click(editor.getByRole("switch", { name: "保存 DNS 缓存" }));
  await user.click(editor.getByRole("switch", { name: "保存 Fake IP 映射" }));
  await user.type(editor.getByLabelText("DNS 客户端子网（ECS）"), "192.0.2.0/24");
  await user.type(editor.getByLabelText("DNS 缓存容量"), "2048");
  await user.click(editor.getByRole("switch", { name: "保留过期 DNS 记录" }));
  await user.type(editor.getByLabelText("上游 DNS 地址"), "127.0.0.2");
  await user.type(editor.getByLabelText("上游 DNS 端口"), "5353");
  await user.click(editor.getByLabelText("上游 DNS 传输"));
  await user.click(await screen.findByRole("option", { name: "HTTPS（DoH）" }));
  await user.type(editor.getByLabelText("TLS 服务器名称"), "dns.example.test");
  await user.type(editor.getByLabelText("HTTPS 查询路径"), "/custom-dns");
  await user.click(editor.getByLabelText("上游 DNS 传输"));
  await user.click(await screen.findByRole("option", { name: "HTTP/3（DoH）" }));
  await user.click(editor.getByLabelText("解析地址族"));
  await user.click(await screen.findByRole("option", { name: "优先 IPv6" }));
  await user.type(editor.getByLabelText("域名后缀"), "example");
  await user.type(editor.getByLabelText("IPv4 地址范围"), "198.18.0.0/15");
  await user.click(editor.getByRole("button", { name: "保存" }));
  await editor.findByText("请关闭保存 DNS 缓存，或清除 DNS 缓存容量并关闭保留过期记录");
  expect(writes).toHaveLength(0);
  await user.click(editor.getByRole("switch", { name: "保存 DNS 缓存" }));
  await user.click(editor.getByRole("button", { name: "保存" }));

  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0]).toMatchObject({
    path: "/api/core-instances",
    value: {
      adapterId: "routeweaver/managed-sing-box",
      logLevel: "none",
      logTimestamp: true,
      dnsCacheCapacity: 2048,
      dnsClientSubnet: "192.0.2.0/24",
      dnsCacheDisableExpire: true,
      ntp: { server: "127.0.0.1", port: 10123, intervalSeconds: 60 },
      cache: { mode: "enabled", storeFakeIP: true, id: "office-dns" },
      fakeIP: { domainSuffix: "example", ipv4Range: "198.18.0.0/15" },
      dnsUpstream: { address: "127.0.0.2", port: 5353, transport: "http3", serverName: "dns.example.test", path: "/custom-dns", addressFamily: "prefer-ipv6" },
    },
  });
});

it("continues a core created from the global inventory and returns focus to that inventory action", async () => {
  const { writes } = mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: "核心实例 1" }));
  const add = screen.getByRole("button", { name: "添加核心实例" });
  await user.click(add);
  const editor = await screen.findByRole("region", { name: "添加核心实例" });
  expect(within(editor).getByLabelText("所属服务器").textContent).toBe(host.name);
  await user.type(within(editor).getByLabelText("实例名称"), "Global core");
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  const setup = await screen.findByRole("region", { name: `${host.name}的Global core` });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes).toHaveLength(1);
  expect(writes[0].value).toMatchObject({ hostId: host.id, name: "Global core" });
  await user.click(within(setup).getByRole("button", { name: "返回核心实例" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(screen.getByRole("tab", { name: /核心实例/ }).getAttribute("aria-selected")).toBe("true");
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("button", { name: /^Global core/ })));
});

it.each(["pending", "issued"])("does not let a late listener reveal interrupt %s enrollment", async (stage) => {
  const { writes } = mount({ listeners: [endpoint] });
  const read = globalThis.fetch;
  let releaseReveal!: (response: Response) => void;
  let releaseEnrollment!: (response: Response) => void;
  const reveal = new Promise<Response>((resolve) => { releaseReveal = resolve; });
  const enrollmentReply = new Promise<Response>((resolve) => { releaseEnrollment = resolve; });
  vi.stubGlobal("fetch", vi.fn((input, init) => {
    if (String(input).endsWith("/reveal")) return reveal;
    if (String(input) === "/api/agent/hosts/enrollments" && stage === "pending") return enrollmentReply;
    return read(input, init);
  }));
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  await user.click(within(sheet).getByRole("button", { name: "编辑监听端点 Setup listener" }));
  await user.click(screen.getByRole("button", { name: `返回 ${host.name}` }));
  await user.click(await screen.findByRole("button", { name: "接入 Agent" }));
  const enrollment = await screen.findByRole("dialog", { name: "接入服务器 Agent" });
  await user.click(within(enrollment).getByRole("button", { name: "创建接入凭据" }));
  if (stage === "issued") await within(enrollment).findByText("接入凭据已创建");
  await act(async () => { releaseReveal(json(endpoint)); await reveal; });
  expect(screen.getByRole("dialog", { name: "接入服务器 Agent" })).toBe(enrollment);
  expect(screen.queryByRole("region", { name: "编辑监听端点" })).toBeNull();
  if (stage === "pending") await act(async () => {
    releaseEnrollment(json({ scope: { nodeId: host.id, enrollmentEpoch: "synthetic" }, token: "delayed-synthetic-token" }));
    await enrollmentReply;
  });
  expect(await within(enrollment).findByLabelText("接入令牌")).toHaveProperty("value", stage === "issued" ? "synthetic-test-token" : "delayed-synthetic-token");
  expect(writes.filter((write) => write.path === "/api/managed-endpoints")).toEqual([]);
});

it.each(["delayed", "failed"])("keeps confirmed listener identity when the inventory refresh is %s", async (mode) => {
  const { controls, writes } = mount();
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  await user.click(within(sheet).getByRole("button", { name: "添加监听端点" }));
  const editor = await screen.findByRole("region", { name: "添加监听端点" });
  await user.type(within(editor).getByLabelText("端点名称"), "Confirmed listener");
  await user.type(within(editor).getByLabelText("端口", { exact: true }), "8443");
  let release!: (response: Response) => void;
  if (mode === "delayed") controls.inventoryReply = new Promise<Response>((resolve) => { release = resolve; });
  else controls.failInventory = true;
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  const resumed = await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  expect(await within(resumed).findByText("Confirmed listener")).toBeTruthy();
  expect(within(resumed).queryByText("此核心尚未配置监听端点。")).toBeNull();
  expect(within(resumed).getByRole("link", { name: "用 Confirmed listener 创建线路" })).toBeTruthy();
  if (mode === "failed") expect(await within(resumed).findByText("清单刷新失败，以下保留刚保存的监听端点。")).toBeTruthy();
  else await act(async () => { release(json([])); await controls.inventoryReply; });
  expect(within(resumed).getByText("Confirmed listener")).toBeTruthy();
  expect(writes).toHaveLength(1);
});

it("keeps two confirmed cores discoverable after closing setup while inventory refresh fails", async () => {
  const { controls, writes } = mount({ noCore: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  for (const [index, name] of ["First saved core", "Second saved core"].entries()) {
    const hostSheet = await screen.findByRole("region", { name: host.name });
    await user.click(within(hostSheet).getByRole("button", { name: index === 0 ? "开始配置核心" : "添加核心" }));
    const editor = await screen.findByRole("region", { name: "添加核心实例" });
    await user.type(within(editor).getByLabelText("实例名称"), name);
    controls.failInventory = true;
    await user.click(within(editor).getByRole("button", { name: "保存" }));
    const setup = await screen.findByRole("region", { name: `${host.name}的${name}` });
    await user.click(within(setup).getByRole("button", { name: `返回 ${host.name}` }));
  }
  const hostSheet = await screen.findByRole("region", { name: host.name });
  expect(within(hostSheet).getByText("First saved core")).toBeTruthy();
  expect(within(hostSheet).getByText("Second saved core")).toBeTruthy();
  expect(within(hostSheet).queryByText("先添加核心，再配置监听端点")).toBeNull();
  await user.click(within(hostSheet).getAllByRole("button", { name: "管理核心" })[0]);
  expect(await screen.findByRole("region", { name: `${host.name}的First saved core` })).toBeTruthy();
  expect(writes).toHaveLength(2);
});

it("retains every confirmed listener instead of only the last write before inventory recovery", async () => {
  const { controls, writes } = mount();
  const user = userEvent.setup();
  await openSetup(user);
  for (const name of ["First saved listener", "Second saved listener"]) {
    const setup = await screen.findByRole("region", { name: `${host.name}的${core.name}` });
    await user.click(within(setup).getByRole("button", { name: "添加监听端点" }));
    const editor = await screen.findByRole("region", { name: "添加监听端点" });
    await user.type(within(editor).getByLabelText("端点名称"), name);
    await user.type(within(editor).getByLabelText("端口", { exact: true }), "8443");
    controls.failInventory = true;
    await user.click(within(editor).getByRole("button", { name: "保存" }));
    await within(await screen.findByRole("region", { name: `${host.name}的${core.name}` })).findByText(name);
  }
  const setup = await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  expect(within(setup).getByText("First saved listener")).toBeTruthy();
  expect(within(setup).getByText("Second saved listener")).toBeTruthy();
  expect(within(setup).queryByText("此核心尚未配置监听端点。")).toBeNull();
  await user.click(within(setup).getByRole("button", { name: `返回 ${host.name}` }));
  const hostSheet = await screen.findByRole("region", { name: host.name });
  expect(within(hostSheet).getByText(/2 个监听端点/)).toBeTruthy();
  expect(writes).toHaveLength(2);
});


it("returns to the verified server and core without revealing credentials or writing configuration", async () => {
  history.replaceState(null, "", `#servers?host=${host.id}&instance=${core.id}`);
  const { writes } = mount({ listeners: [endpoint] });
  const setup = await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(within(setup).getByText("Setup listener")).toBeTruthy();
  expect(within(setup).getByRole("link", { name: "用 Setup listener 创建线路" }).getAttribute("href")).toBe(`#published-routes?entryEndpoint=${endpoint.id}`);
  expect(vi.mocked(fetch).mock.calls.some(([input]) => String(input).endsWith("/reveal"))).toBe(false);
  expect(writes).toEqual([]);
  await userEvent.click(within(setup).getByRole("button", { name: "返回核心列表" }));
  expect(location.hash).toBe(`#servers?host=${host.id}&section=cores`);
  expect(await screen.findByRole("region", { name: host.name })).toBeTruthy();
});

it.each([
  `instance=${core.id}`,
  `host=${host.id}&instance=missing-core`,
  `host=missing-host&instance=${core.id}`,
  `host=${host.id}&host=${host.id}&instance=${core.id}`,
  `host=${host.id}&instance=${core.id}&instance=${core.id}`,
])("rejects incomplete, absent, or ambiguous setup identity: %s", async (query) => {
  history.replaceState(null, "", `#servers?${query}`);
  const { writes } = mount();
  expect(await screen.findByText("找不到匹配的服务器与核心，请从服务器清单重新选择。")).toBeTruthy();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes).toEqual([]);
});

it("does not use stale cached inventory to resolve a return until a successful retry", async () => {
  const { controls, client, writes } = mount();
  await screen.findByRole("button", { name: host.name });
  controls.failInventory = true;
  await act(async () => { await client.invalidateQueries({ queryKey: ["infrastructure"] }); });
  act(() => {
    history.replaceState(null, "", `#servers?host=${host.id}&instance=${core.id}`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.queryByRole("region", { name: `${host.name}的${core.name}` })).toBeNull();
  expect(screen.queryByText("找不到匹配的服务器与核心，请从服务器清单重新选择。")).toBeNull();
  controls.failInventory = false;
  await act(async () => { await client.refetchQueries({ queryKey: ["infrastructure"] }); });
  expect(await screen.findByRole("region", { name: `${host.name}的${core.name}` })).toBeTruthy();
  expect(writes).toEqual([]);
});

it("a delayed inventory result cannot restore a server task after newer navigation", async () => {
  const { controls, client, writes } = mount();
  await screen.findByRole("button", { name: host.name });
  let release!: (response: Response) => void;
  controls.inventoryReply = new Promise<Response>((resolve) => { release = resolve; });
  let refresh!: Promise<void>;
  act(() => {
    refresh = client.invalidateQueries({ queryKey: ["infrastructure"] });
    history.replaceState(null, "", `#servers?host=${host.id}&instance=${core.id}`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  act(() => {
    history.replaceState(null, "", "#servers");
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  await act(async () => { release(json([])); await refresh; });
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(screen.queryByRole("region", { name: `${host.name}的${core.name}` })).toBeNull();
  expect(writes).toEqual([]);
});

it("does not replace an active listener draft with a return context", async () => {
  const { writes } = mount();
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  await user.click(within(sheet).getByRole("button", { name: "添加监听端点" }));
  const editor = await screen.findByRole("region", { name: "添加监听端点" });
  await user.type(within(editor).getByLabelText("端点名称"), "Keep this input");
  act(() => {
    history.replaceState(null, "", `#servers?host=${host.id}&instance=${core.id}`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  expect(screen.getByRole("region", { name: "添加监听端点" })).toBe(editor);
  expect(within(editor).getByLabelText("端点名称")).toHaveProperty("value", "Keep this input");
  expect(writes).toEqual([]);
});


it("rejects a real core identity belonging to a different server", async () => {
  history.replaceState(null, "", `#servers?host=${host.id}&instance=${core.id}`);
  const { writes } = mount({ coreHostId: "different-server" });
  expect(await screen.findByText("找不到匹配的服务器与核心，请从服务器清单重新选择。")).toBeTruthy();
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes).toEqual([]);
});

it("does not replace or clear an issued enrollment token while resolving a return context", async () => {
  const { writes } = mount();
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  await user.click(screen.getByRole("button", { name: `返回 ${host.name}` }));
  await user.click(await screen.findByRole("button", { name: "接入 Agent" }));
  const enrollment = await screen.findByRole("dialog", { name: "接入服务器 Agent" });
  await user.click(within(enrollment).getByRole("button", { name: "创建接入凭据" }));
  await within(enrollment).findByText("接入凭据已创建");
  act(() => {
    history.replaceState(null, "", `#servers?host=${host.id}&instance=${core.id}`);
    window.dispatchEvent(new HashChangeEvent("hashchange"));
  });
  expect(screen.getByRole("dialog", { name: "接入服务器 Agent" })).toBe(enrollment);
  expect(within(enrollment).getByLabelText("接入令牌")).toHaveProperty("value", "synthetic-test-token");
  expect(writes).toHaveLength(1);
});


it("closes the context-owned setup after accepted Back navigation to the plain server list", async () => {
  const { controller, writes } = mount({ ownedHistory: true });
  await screen.findByRole("button", { name: host.name });
  act(() => controller!.navigate(`#servers?host=${host.id}&instance=${core.id}`));
  await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  act(() => history.back());
  await waitFor(() => expect(location.hash).toBe("#servers"));
  await waitFor(() => expect(screen.queryByRole("region", { name: host.name })).toBeNull());
  expect(screen.queryByRole("dialog")).toBeNull();
  expect(writes).toEqual([]);
});

it("returns the durable server workspace to inventory after accepted list navigation", async () => {
  const { controller, writes } = mount({ ownedHistory: true });
  const { sheet } = await openSetup(userEvent.setup());
  act(() => controller!.navigate("#servers?view=inventory"));
  expect(location.hash).toBe("#servers?view=inventory");
  await waitFor(() => expect(screen.queryByRole("region", { name: `${host.name}的${core.name}` })).toBeNull());
  expect(await screen.findByRole("button", { name: host.name })).toBeTruthy();
  expect(writes).toEqual([]);
});

it("leaves a contextual dirty listener editor intact when list navigation has not been approved", async () => {
  const { controller, writes } = mount({ ownedHistory: true });
  await screen.findByRole("button", { name: host.name });
  act(() => controller!.navigate(`#servers?host=${host.id}&instance=${core.id}`));
  const setup = await screen.findByRole("region", { name: `${host.name}的${core.name}` });
  const user = userEvent.setup();
  await user.click(within(setup).getByRole("button", { name: "添加监听端点" }));
  const editor = await screen.findByRole("region", { name: "添加监听端点" });
  await user.type(within(editor).getByLabelText("端点名称"), "Unapproved draft");
  act(() => controller!.navigate("#servers"));
  expect(location.hash).toBe(`#servers?host=${host.id}&instance=${core.id}`);
  expect(screen.getByRole("region", { name: "添加监听端点" })).toBe(editor);
  expect(within(editor).getByLabelText("端点名称")).toHaveProperty("value", "Unapproved draft");
  expect(writes).toEqual([]);
});

it.each([false, true])("creates a Shadowsocks listener with a ShadowTLS v3 wrapper (per user: %s)", async (principals) => {
  const method = principals ? "2022-blake3-aes-128-gcm" : "aes-128-gcm";
  const inner = principals ? "AAAAAAAAAAAAAAAAAAAAAA==" : "fixture-inner";
  const { writes } = mount();
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  await user.click(within(sheet).getByRole("button", { name: "添加监听端点" }));
  const editor = within(await screen.findByRole("region", { name: "添加监听端点" }));
  await user.type(editor.getByLabelText("端点名称"), "Wrapped listener");
  await user.click(editor.getByRole("combobox", { name: "协议" }));
  await user.click(screen.getByRole("option", { name: "Shadowsocks" }));
  await user.click(editor.getByRole("switch", { name: "启用 ShadowTLS" }));
  if (!principals) await user.click(editor.getByRole("switch", { name: "独立用户凭据" }));
  await user.click(editor.getByRole("combobox", { name: "加密方式" }));
  await user.click(screen.getByRole("option", { name: method }));
  await user.type(editor.getByLabelText(principals ? "端点密钥" : "连接密码", { exact: true }), inner);
  await user.type(editor.getByLabelText("ShadowTLS 端点密钥"), "fixture-outer");
  if (principals) {
    await user.click(editor.getByRole("combobox", { name: "按客户端 SNI 选择握手目标" }));
    await user.click(screen.getByRole("option", { name: "所有连接" }));
    await user.type(editor.getByLabelText("ShadowTLS 服务器名称（SNI）"), "alt.example");
  } else {
    await user.type(editor.getByLabelText("握手目标地址"), "cover.example");
  }
  await user.click(editor.getByRole("button", { name: "添加 SNI 握手目标" }));
  await user.type(editor.getByLabelText("匹配的 SNI"), "ALT.example");
  await user.type(editor.getByLabelText("目标主机"), "cover-alt.example");
  const port = editor.getByLabelText("端口", { exact: true });
  await user.clear(port);
  await user.type(port, "8443");
  await user.click(editor.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(writes.find(write => write.path === "/api/managed-endpoints")?.value)
    .toMatchObject({
      name: "Wrapped listener",
      connection: { protocol: "shadowsocks", port: 8443, method, password: inner },
      shadowTls: { version: 3, password: "fixture-outer", strict: true,
        ...(principals ? { wildcardSni: "all", serverName: "alt.example", handshakeHost: "", handshakePort: 0 }
          : { handshakeHost: "cover.example", handshakePort: 443 }),
        handshakeTargets: [{ serverName: "alt.example", host: "cover-alt.example", port: 443 }] },
    }));
  const saved = writes.find(write => write.path === "/api/managed-endpoints")?.value;
  expect(saved?.authentication).toBe(principals ? "principals" : undefined);
  expect(saved).not.toHaveProperty("shadowTlsEnabled");
});

it("saves TCP DNS client subnet and stale cache refresh for a managed Xray core", async () => {
  const { writes } = mount({ noCore: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "开始配置核心" }));
  const editor = await screen.findByRole("region", { name: "添加核心实例" });
  await user.type(within(editor).getByLabelText("实例名称"), "Managed Xray DNS core");
  await user.click(within(editor).getByLabelText("核心家族"));
  await user.click(await screen.findByText("受管 Xray", { selector: "[cmdk-item] span" }));
  expect(within(editor).queryByLabelText("DNS 客户端子网（ECS）")).toBeNull();
  await user.type(within(editor).getByLabelText("上游 DNS 地址"), "127.0.0.2");
  await user.click(within(editor).getByLabelText("上游 DNS 传输"));
  await user.click(await screen.findByRole("option", { name: "TCP" }));
  await user.type(within(editor).getByLabelText("DNS 客户端子网（ECS）"), "2001:db8::/96");
  const disableCache = within(editor).getByRole("switch", { name: "关闭 DNS 缓存" });
  await user.click(disableCache);
  await user.click(within(editor).getByRole("switch", { name: "后台刷新 DNS 缓存" }));
  await user.type(within(editor).getByLabelText("过期记录可用时长（秒）"), "30");
  const save = within(editor).getByRole("button", { name: "保存" });
  await user.click(save);
  await within(editor).findByText("后台刷新需要启用 DNS 缓存，并允许记录到期");
  expect(writes).toHaveLength(0);
  await user.click(disableCache);
  await user.click(save);
  await screen.findByRole("region", { name: `${host.name}的Managed Xray DNS core` });
  expect(writes[0].value).toMatchObject({ adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1",
    dnsClientSubnet: "2001:db8::/96", dnsCacheRefresh: { enabled: true, staleSeconds: 30 }, dnsUpstream: { address: "127.0.0.2", transport: "tcp" },
  });
});

it("offers DoH and DoQ and saves DoH settings for a managed Xray core", async () => {
  const { writes } = mount({ noCore: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "开始配置核心" }));
  const editor = within(await screen.findByRole("region", { name: "添加核心实例" }));
  await user.type(editor.getByLabelText("实例名称"), "Encrypted DNS core");
  await user.click(editor.getByLabelText("核心家族"));
  await user.click(await screen.findByText("受管 Xray", { selector: "[cmdk-item] span" }));
  await user.type(editor.getByLabelText("上游 DNS 地址"), "192.0.2.53");
  await user.click(editor.getByLabelText("上游 DNS 传输"));
  await user.click(await screen.findByRole("option", { name: "QUIC（DoQ）" }));
  expect(editor.getByLabelText("上游 DNS 端口")).toHaveProperty("placeholder", "853");
  await user.click(editor.getByLabelText("上游 DNS 传输"));
  await user.click(await screen.findByRole("option", { name: "HTTPS（DoH）" }));
  expect(editor.getByLabelText("上游 DNS 端口")).toHaveProperty("placeholder", "443");
  await user.type(editor.getByLabelText("HTTPS 查询路径"), "/custom-dns");
  await user.click(editor.getByRole("button", { name: "保存" }));
  await screen.findByRole("region", { name: `${host.name}的Encrypted DNS core` });
  expect(writes[0].value).toMatchObject({
    adapterId: "routeweaver/managed-xray",
    dnsUpstream: { address: "192.0.2.53", transport: "https", path: "/custom-dns" },
  });
});

it("saves per-core DNS domain mappings without changing the upstream settings", async () => {
  const { writes } = mount({ noCore: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "开始配置核心" }));
  const editor = within(await screen.findByRole("region", { name: "添加核心实例" }));
  await user.type(editor.getByLabelText("实例名称"), "DNS mappings");
  await user.type(editor.getByLabelText("DNS 域名映射"), "internal.example=192.0.2.10,2001:db8::10");
  await user.click(editor.getByRole("button", { name: "保存" }));
  await screen.findByRole("region", { name: `${host.name}的DNS mappings` });
  expect(writes[0].value).toMatchObject({
    adapterId: "routeweaver/managed-sing-box",
    dnsHosts: [{ domain: "internal.example", addresses: ["192.0.2.10", "2001:db8::10"] }],
  });
  expect(writes[0].value).not.toHaveProperty("dnsHostsText");
});

it("configures a domain-specific DNS upstream for a managed Xray core", async () => {
  const { writes } = mount({ noCore: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "开始配置核心" }));
  const editor = within(await screen.findByRole("region", { name: "添加核心实例" }));
  await user.type(editor.getByLabelText("实例名称"), "Split DNS");
  await user.click(editor.getByLabelText("核心家族"));
  await user.click(await screen.findByText("受管 Xray", { selector: "[cmdk-item] span" }));
  await user.click(editor.getByRole("button", { name: "添加 DNS 规则" }));
  await user.click(editor.getByLabelText("匹配方式"));
  await user.click(await screen.findByRole("option", { name: "域名正则" }));
  const pattern = "^.*corp\\.example\\.test$";
  await user.type(editor.getByLabelText("域名正则"), pattern);
  await user.type(editor.getByLabelText("规则上游 DNS 地址"), "192.0.2.53");
  await user.type(editor.getByLabelText("端口"), "53");
  await user.click(editor.getByRole("button", { name: "保存" }));
  await screen.findByRole("region", { name: `${host.name}的Split DNS` });
  expect(writes[0].value).toMatchObject({
    adapterId: "routeweaver/managed-xray",
    dnsRoutes: [{
      match: "domain-regex", domain: pattern,
      upstream: { address: "192.0.2.53", port: 53, transport: "udp" },
    }],
  });
});

it("copies listener settings into an independent draft with an empty port and no old credential", async () => {
  const original: ManagedEndpoint = {
    ...endpoint, authentication: "principals",
    connection: { ...endpoint.connection, protocol: "vless", uuid: "00000000-0000-4000-8000-000000000099" },
  };
  const { writes } = mount({ listeners: [original] });
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  await user.click(within(sheet).getByRole("button", { name: `复制监听端点 ${original.name}` }));
  const editor = await screen.findByRole("region", { name: "复制监听端点" });
  expect(within(editor).getByLabelText("端点名称")).toHaveProperty("value", `${original.name} 副本`);
  const port = within(editor).getByLabelText("端口", { exact: true });
  expect(port).toHaveProperty("value", "");
  expect(vi.mocked(fetch).mock.calls.some(([input]) => String(input).endsWith("/reveal"))).toBe(false);
  expect(writes).toHaveLength(0);
  await user.type(port, "8443");
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].path).toBe("/api/managed-endpoints");
  expect(writes[0].value).toMatchObject({
    instanceId: core.id, name: `${original.name} 副本`, authentication: "principals",
    connection: { host: "0.0.0.0", port: 8443, protocol: "vless" },
  });
  expect(writes[0].value.id).not.toBe(original.id);
  expect(writes[0].value.connection).not.toHaveProperty("uuid");
});

it("creates the listener copy on the chosen server and opens its core", async () => {
  const original: ManagedEndpoint = {
    ...endpoint, authentication: "principals",
    listenInterface: "eth9", certificateId: "cert_fixture",
    connection: { ...endpoint.connection, protocol: "trojan", host: "192.0.2.25",
      password: "old-password", tls: { enabled: true, serverName: "entry.example" } },
  };
  const { writes } = mount({ listeners: [original], otherServer: true });
  const user = userEvent.setup();
  const { sheet } = await openSetup(user);
  await user.click(within(sheet).getByRole("button", { name: `复制监听端点 ${original.name}` }));
  const editor = await screen.findByRole("region", { name: "复制监听端点" });
  await user.click(within(editor).getByRole("combobox", { name: "所属服务器" }));
  await user.click(await screen.findByRole("option", { name: otherHost.name }));
  const listenIP = within(editor).getByRole("textbox", { name: "监听 IP" });
  expect(listenIP).toHaveProperty("value", "");
  await user.type(listenIP, "192.0.2.30");
  await user.click(within(editor).getByRole("combobox", { name: "所属核心" }));
  await user.click(await screen.findByRole("option", { name: otherCore.name }));
  await user.type(within(editor).getByLabelText("端口", { exact: true }), "9443");
  await user.click(within(editor).getByRole("button", { name: "保存" }));
  const destination = await screen.findByRole("region", { name: `${otherHost.name}的${otherCore.name}` });
  expect(await within(destination).findByText(`${original.name} 副本`)).toBeTruthy();
  expect(writes).toHaveLength(1);
  expect(writes[0]).toMatchObject({
    path: "/api/managed-endpoints",
    value: {
      instanceId: otherCore.id,
      connection: { host: "192.0.2.30", port: 9443, protocol: "trojan" },
    },
  });
  expect(writes[0].value.id).not.toBe(original.id);
  expect(writes[0].value).not.toHaveProperty("listenInterface");
  expect(writes[0].value.connection).not.toHaveProperty("password");
  expect(writes[0].value.connection).not.toHaveProperty("username");
});

it("opens an independent copy draft from the listener inventory", async () => {
  const { writes } = mount({ listeners: [endpoint] });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("tab", { name: "监听端点 1" }));
  const copy = await screen.findByRole("button", { name: `复制监听端点 ${endpoint.name}` });
  await user.click(copy);
  const editor = await screen.findByRole("region", { name: "复制监听端点" });
  expect(within(editor).getByLabelText("所属服务器").textContent).toBe(host.name);
  expect(within(editor).getByLabelText("所属核心").textContent).toBe(core.name);
  expect(within(editor).getByLabelText("端口", { exact: true })).toHaveProperty("value", "");
  await user.click(within(editor).getByRole("button", { name: "取消" }));
  await waitFor(() => expect(document.activeElement).toBe(copy));
  expect(writes).toHaveLength(0);
});

it("saves disabled DNS caching after clearing the conflicting cache capacity", async () => {
  const { writes } = mount({ noCore: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "开始配置核心" }));
  const editor = within(await screen.findByRole("region", { name: "添加核心实例" }));
  await user.type(editor.getByLabelText("实例名称"), "Uncached DNS core");
  const capacity = editor.getByLabelText("DNS 缓存容量");
  await user.type(capacity, "2048");
  await user.click(editor.getByRole("switch", { name: "关闭 DNS 缓存" }));
  const save = editor.getByRole("button", { name: "保存" });
  await user.click(save);
  await editor.findByText("关闭 DNS 缓存前，请清除容量并关闭保留过期记录和保存 DNS 缓存");
  expect(writes).toHaveLength(0);
  await user.clear(capacity);
  await user.click(save);
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].value).toMatchObject({ dnsCacheDisabled: true });
  expect(writes[0].value).not.toHaveProperty("dnsCacheCapacity");
});

it("saves the stale DNS refresh window after allowing cached records to expire", async () => {
  const { writes } = mount({ noCore: true });
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: host.name }));
  await user.click(screen.getByRole("button", { name: "开始配置核心" }));
  const editor = within(await screen.findByRole("region", { name: "添加核心实例" }));
  await user.type(editor.getByLabelText("实例名称"), "Background DNS refresh");
  const retainExpired = editor.getByRole("switch", { name: "保留过期 DNS 记录" });
  await user.click(retainExpired);
  await user.click(editor.getByRole("switch", { name: "后台刷新 DNS 缓存" }));
  await user.type(editor.getByLabelText("过期记录可用时长（秒）"), "30");
  const save = editor.getByRole("button", { name: "保存" });
  await user.click(save);
  await editor.findByText("后台刷新需要启用 DNS 缓存，并允许记录到期");
  expect(writes).toHaveLength(0);
  await user.click(retainExpired);
  await user.click(save);
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].value).toMatchObject({ dnsCacheRefresh: { enabled: true, staleSeconds: 30 } });
});
