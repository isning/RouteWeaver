// @vitest-environment jsdom
// Real Users page and table; failures injected only at the HTTP boundary.
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { act, cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { onlineManager, QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { UIProviders } from "./ui-patterns/providers";
import { AdminPage } from "./Admin";

const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
  status, headers: { "Content-Type": "application/json" },
});
const clients: QueryClient[] = [];
beforeEach(() => {
  onlineManager.setOnline(true);
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} }));
});
afterEach(() => {
  cleanup(); clients.splice(0).forEach(client => client.clear());
  onlineManager.setOnline(true);
  vi.restoreAllMocks(); vi.unstubAllGlobals();
});
function setup(initialFailure = false, batchQuota?: (input: unknown) => Response, services: unknown[] = []) {
  let failed = initialFailure;
  let held: Promise<Response> | undefined;
  let users = Array.from({ length: 25 }, (_, index) => ({
    id: `user-${index}`, name: `Member ${String(index).padStart(2, "0")}`,
    enabled: true, quotaBytes: 0, usedBytes: 0,
  }));
  const requests: string[] = [];
  vi.stubGlobal("fetch", vi.fn(async (url, init) => {
    const path = String(url), method = init?.method || "GET";
    requests.push(`${method} ${path}`);
    if (method === "POST" && (path === "/api/users/batch-quota" || path === "/api/users/batch-enabled" || path === "/api/users/batch-reset" || path === "/api/users/batch-expiry" || path === "/api/users/batch-service-pause" || path === "/api/users/batch-service" || path === "/api/users/batch-limit-override") && batchQuota) {
      return batchQuota(JSON.parse(String(init?.body)));
    }
    if (method !== "GET") throw new Error(`Unexpected write ${method} ${path}`);
    if (path === "/api/state") return json({ users, nodes: [], routes: [], revisions: [], capabilities: [] });
    if (path === "/api/services") return held ?? (failed ? json({ detail: "Services unavailable" }, 503) : json(services));
    if (path === "/api/published-routes" || path === "/api/user-groups") return json([]);
    if (path === "/api/access-policy/edit-context/entitlement/user-10") return new Promise<Response>(() => {});
    if (path === "/api/users/user-10/entries") return json([]);
    if (path === "/api/users/user-10/effective-policy") return json({ userId: "user-10", routeIds: [], status: "active" });
    throw new Error(`Unexpected read ${path}`);
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  clients.push(client);
  render(<QueryClientProvider client={client}><UIProviders><AdminPage page="users" /></UIProviders></QueryClientProvider>);
  return {
    requests, client,
    fail: () => { failed = true; },
    recover: () => { failed = false; held = undefined; },
    empty: () => { users = []; },
    hold: () => { let release!: (response: Response) => void; held = new Promise(resolve => { release = resolve; }); return release; },
  };
}

it("retains the searched page after a dependent read fails and fences row tasks until recovery", async () => {
  const task = setup();
  await screen.findByRole("button", { name: "Member 00" });
  await userEvent.type(screen.getByRole("textbox", { name: "搜索用户" }), "Member");
  await userEvent.click(screen.getByRole("button", { name: "下一页" }));
  await screen.findByRole("button", { name: "Member 10" });
  task.fail();
  await act(async () => { await task.client.invalidateQueries({ queryKey: ["admin-state"] }); });
  await screen.findByText("Services unavailable");
  expect((screen.getByRole("textbox", { name: "搜索用户" }) as HTMLInputElement).value).toBe("Member");
  expect(screen.getByRole("button", { name: "Member 10" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "Member 00" })).toBeNull();
  await screen.findByText("暂时无法核对用户");
  expect((screen.getByRole("button", { name: "Member 10" }) as HTMLButtonElement).disabled).toBe(true);
  expect(screen.queryByRole("button", { name: "Member 00" })).toBeNull();
  const actions = within(screen.getByRole("group", { name: "Member 10 的操作" }));
  expect((actions.getByRole("button", { name: "平台入口" }) as HTMLButtonElement).disabled).toBe(true);
  expect((actions.getByRole("button", { name: "更多操作 Member 10" }) as HTMLButtonElement).disabled).toBe(true);
  await userEvent.click(actions.getByRole("button", { name: "平台入口" }));
  expect(task.requests.some(request => request.includes("/entries"))).toBe(false);
  const release = task.hold();
  await userEvent.click(screen.getByRole("button", { name: "重试用户列表" }));
  await screen.findByText("正在核对用户…");
  expect((actions.getByRole("button", { name: "平台入口" }) as HTMLButtonElement).disabled).toBe(true);
  task.recover();
  await act(async () => { release(json([])); });
  await waitFor(() => expect((screen.getByRole("button", { name: "Member 10" }) as HTMLButtonElement).disabled).toBe(false));
  await userEvent.click(screen.getByRole("button", { name: "Member 10" }));
  expect(await screen.findByRole("dialog", { name: "编辑用户" })).toBeTruthy();
  await userEvent.click(within(screen.getByRole("dialog", { name: "编辑用户" })).getByRole("button", { name: "取消" }));
  await userEvent.click(actions.getByRole("button", { name: "平台入口" }));
  expect(await screen.findByRole("dialog", { name: "Member 10 的平台入口" })).toBeTruthy();
  expect(task.requests).toContain("GET /api/users/user-10/entries");
  expect(task.requests.every(request => request.startsWith("GET "))).toBe(true);
});

it("assigns a service plan to selected users", async () => {
  const save = vi.fn(() => json({ users: 2 }));
  const { requests } = setup(false, save, [
    { id: "plan-basic", name: "基础方案", quotaBytes: 1024, routeIds: [], cycle: { mode: "none" } },
  ]);
  const user = userEvent.setup();
  const open = await screen.findByRole("button", { name: "批量编辑用户" });
  await waitFor(() => expect((open as HTMLButtonElement).disabled).toBe(false));
  await user.click(open);
  const dialog = within(await screen.findByRole("dialog", { name: "批量编辑用户" }));
  await user.click(dialog.getByRole("combobox", { name: "用户" }));
  await user.click(await screen.findByRole("option", { name: "Member 00" }));
  await user.click(await screen.findByRole("option", { name: "Member 01" }));
  await user.keyboard("{Escape}");
  await user.click(dialog.getByRole("combobox", { name: "操作" }));
  await user.click(await screen.findByRole("option", { name: "分配服务方案" }));
  await user.click(dialog.getByRole("combobox", { name: "服务方案" }));
  await user.click(await screen.findByRole("option", { name: "基础方案" }));
  expect(dialog.getByText("已有授权保留期限、周期和个人设置。")).toBeTruthy();
  expect(dialog.getByText("尚无个人授权的用户从现在开始使用该方案，既有用量继续累计。")).toBeTruthy();
  await user.click(dialog.getByRole("button", { name: "分配服务方案" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "批量编辑用户" })).toBeNull());
  expect(requests).toContain("POST /api/users/batch-service");
  expect(save.mock.calls).toEqual([[{ userIds: ["user-0", "user-1"], serviceId: "plan-basic" }]]);
});

it("keeps initial failure unknown and only shows authoritative empty users after retry", async () => {
  const task = setup(true);
  await screen.findByText("暂时无法加载");
  expect(screen.queryByText("暂无用户")).toBeNull();
  expect(screen.queryByRole("textbox", { name: "搜索用户" })).toBeNull();
  task.recover(); task.empty();
  await userEvent.click(screen.getByRole("button", { name: "重试" }));
  expect(await screen.findByText("暂无用户")).toBeTruthy();
});

it("keeps cached zero users unknown while offline until the inventory is reconciled", async () => {
  const task = setup();
  await screen.findByRole("button", { name: "Member 00" });
  task.empty();
  await act(async () => { await task.client.invalidateQueries({ queryKey: ["admin-state"] }); });
  await screen.findByText("暂无用户");
  act(() => onlineManager.setOnline(false));
  act(() => { void task.client.invalidateQueries({ queryKey: ["admin-state"] }); });
  await screen.findByText("等待网络连接后核对用户。");
  expect(screen.queryByText("暂无用户")).toBeNull();
  act(() => onlineManager.setOnline(true));
  expect(await screen.findByText("暂无用户")).toBeTruthy();
});

it("disables an already-open row menu when the inventory read loses authority", async () => {
  const task = setup();
  await screen.findByRole("button", { name: "Member 00" });
  await userEvent.click(screen.getByRole("button", { name: "更多操作 Member 00" }));
  await screen.findByRole("menuitem", { name: "编辑用户" });
  task.fail();
  await act(async () => { await task.client.invalidateQueries({ queryKey: ["admin-state"] }); });
  await screen.findByText("暂时无法核对用户");
  const edit = screen.getByRole("menuitem", { name: "编辑用户" });
  expect(edit.getAttribute("aria-disabled")).toBe("true");
  await userEvent.click(edit);
  expect(screen.queryByRole("dialog", { name: "编辑用户" })).toBeNull();
  expect(task.requests.every(request => request.startsWith("GET "))).toBe(true);
});

it("opens the recovered page-two user's own authorization context without writes", async () => {
  const task = setup();
  await screen.findByRole("button", { name: "Member 00" });
  await userEvent.click(screen.getByRole("button", { name: "下一页" }));
  await screen.findByRole("button", { name: "Member 10" });
  task.fail();
  await act(async () => { await task.client.invalidateQueries({ queryKey: ["admin-state"] }); });
  await screen.findByText("暂时无法核对用户");
  task.recover();
  await userEvent.click(screen.getByRole("button", { name: "重试用户列表" }));
  await waitFor(() => expect((screen.getByRole("button", { name: "更多操作 Member 10" }) as HTMLButtonElement).disabled).toBe(false));
  await userEvent.click(screen.getByRole("button", { name: "更多操作 Member 10" }));
  await userEvent.click(screen.getByRole("menuitem", { name: "授权与续期" }));
  expect(await screen.findByRole("dialog", { name: "Member 10 的服务授权" })).toBeTruthy();
  await waitFor(() => expect(task.requests).toContain("GET /api/access-policy/edit-context/entitlement/user-10"));
  expect(task.requests.filter(request => request.includes("/access-policy/edit-context/"))).toEqual([
    "GET /api/access-policy/edit-context/entitlement/user-10",
  ]);
  expect(task.requests.every(request => request.startsWith("GET "))).toBe(true);
});

it("keeps the users retry keyboard-owned while one read settles and hands successful recovery to search", async () => {
  const task = setup();
  const user = userEvent.setup();
  await screen.findByRole("button", { name: "Member 00" });
  const search = screen.getByRole("textbox", { name: "搜索用户" });
  await user.type(search, "Member");
  await user.click(screen.getByRole("button", { name: "下一页" }));
  task.fail();
  await act(async () => { await task.client.invalidateQueries({ queryKey: ["admin-state"] }); });
  const retry = await screen.findByRole("button", { name: "重试用户列表" });
  const before = task.requests.filter(request => request === "GET /api/services").length;
  let release = task.hold();
  act(() => { retry.focus(); retry.click(); retry.click(); });
  await screen.findByText("正在核对用户…");
  expect(retry).toHaveProperty("disabled", false);
  expect(retry.getAttribute("aria-disabled")).toBe("true");
  expect(retry.getAttribute("aria-busy")).toBe("true");
  expect(document.activeElement).toBe(retry);
  await user.keyboard("{Enter} ");
  await user.click(retry);
  expect(task.requests.filter(request => request === "GET /api/services")).toHaveLength(before + 1);
  expect(search).toHaveProperty("value", "Member");
  expect(screen.getByRole("button", { name: "Member 10" })).toHaveProperty("disabled", true);
  expect(screen.queryByRole("button", { name: "Member 00" })).toBeNull();
  const actions = within(screen.getByRole("group", { name: "Member 10 的操作" }));
  expect(actions.getByRole("button", { name: "平台入口" })).toHaveProperty("disabled", true);
  expect(actions.getByRole("button", { name: "更多操作 Member 10" })).toHaveProperty("disabled", true);
  await act(async () => release(json({ detail: "Retry still unavailable" }, 503)));
  await screen.findByText("Retry still unavailable");
  expect(document.activeElement).toBe(retry);
  expect(retry.getAttribute("aria-busy")).not.toBe("true");
  release = task.hold();
  await user.keyboard("{Enter}");
  await screen.findByText("正在核对用户…");
  task.recover();
  await act(async () => release(json([])));
  await waitFor(() => expect(screen.queryByRole("button", { name: "重试用户列表" })).toBeNull());
  expect(document.activeElement).toBe(search);
  expect(search).toHaveProperty("value", "Member");
  expect(screen.getByRole("button", { name: "Member 10" })).toHaveProperty("disabled", false);
  expect(task.requests.filter(request => request === "GET /api/services")).toHaveLength(before + 2);
  expect(task.requests.every(request => request.startsWith("GET "))).toBe(true);
});

it.each([200, 503])("does not take a newer search or dialog focus when a users retry returns %s", async (status) => {
  const task = setup();
  const user = userEvent.setup();
  await screen.findByRole("button", { name: "Member 00" });
  task.fail();
  await act(async () => { await task.client.invalidateQueries({ queryKey: ["admin-state"] }); });
  for (const owner of ["search", "dialog"]) {
    const release = task.hold();
    await user.click(await screen.findByRole("button", { name: "重试用户列表" }));
    await screen.findByText("正在核对用户…");
    if (owner === "search") {
      await user.tab();
      expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "搜索用户" }));
      await user.keyboard("Member 01");
    } else {
      await user.click(screen.getByRole("button", { name: "添加用户" }));
      await screen.findByRole("dialog", { name: "添加用户" });
    }
    const focused = document.activeElement;
    expect(focused).not.toBe(document.body);
    task.recover();
    await act(async () => release(status === 200 ? json([]) : json({ detail: "Retry still unavailable" }, 503)));
    await waitFor(() => expect(screen.queryByText("正在核对用户…")).toBeNull());
    expect(document.activeElement).toBe(focused);
    expect(screen.getByRole("textbox", { name: "搜索用户", hidden: owner === "dialog" })).toHaveProperty("value", "Member 01");
    if (owner === "dialog") {
      expect(within(screen.getByRole("dialog", { name: "添加用户" })).getByRole("button", { name: "取消" })).toBeTruthy();
    } else if (status === 200) {
      task.fail();
      await act(async () => { await task.client.invalidateQueries({ queryKey: ["admin-state"] }); });
    }
  }
  expect(task.requests.every(request => request.startsWith("GET "))).toBe(true);
});

it("keeps the focused users retry queued offline without restarting its read on repeated activation", async () => {
  const task = setup();
  const user = userEvent.setup();
  await screen.findByRole("button", { name: "Member 00" });
  task.fail();
  await act(async () => { await task.client.invalidateQueries({ queryKey: ["admin-state"] }); });
  const retry = await screen.findByRole("button", { name: "重试用户列表" });
  const before = task.requests.filter(request => request === "GET /api/services").length;
  const release = task.hold();
  act(() => onlineManager.setOnline(false));
  await user.click(retry);
  await screen.findByText("等待网络连接后核对用户。");
  expect(document.activeElement).toBe(retry);
  expect(retry).toHaveProperty("disabled", false);
  expect(retry.getAttribute("aria-disabled")).toBe("true");
  await user.keyboard("{Enter} ");
  expect(task.requests.filter(request => request === "GET /api/services")).toHaveLength(before);
  expect(screen.getByRole("button", { name: "Member 00" })).toHaveProperty("disabled", true);
  act(() => onlineManager.setOnline(true));
  await screen.findByText("正在核对用户…");
  expect(document.activeElement).toBe(retry);
  await user.keyboard("{Enter}");
  expect(task.requests.filter(request => request === "GET /api/services")).toHaveLength(before + 1);
  task.recover();
  await act(async () => release(json([])));
  await waitFor(() => expect(document.activeElement).toBe(screen.getByRole("textbox", { name: "搜索用户" })));
  expect(task.requests.every(request => request.startsWith("GET "))).toBe(true);
});


it("submits selected users and an exact base quota, retaining the draft on conflict", async () => {
  const save = vi.fn()
    .mockImplementationOnce(() => json({ detail: "仍有活动额度预留" }, 409))
    .mockImplementationOnce(() => json({ users: 2 }));
  setup(false, save);
  const user = userEvent.setup();
  const open = await screen.findByRole("button", { name: "批量编辑用户" });
  await waitFor(() => expect((open as HTMLButtonElement).disabled).toBe(false));
  await user.click(open);
  const dialog = within(await screen.findByRole("dialog", { name: "批量编辑用户" }));
  await user.click(dialog.getByRole("combobox", { name: "用户" }));
  await user.click(await screen.findByRole("option", { name: "Member 00" }));
  await user.click(await screen.findByRole("option", { name: "Member 01" }));
  const quota = dialog.getByLabelText("基础额度（GiB）") as HTMLInputElement;
  await user.click(quota);
  await user.type(quota, "1.5");
  const submit = dialog.getByRole("button", { name: "保存额度" });
  await user.click(submit);
  await dialog.findByText("仍有活动额度预留");
  expect(quota.value).toBe("1.5");
  expect(save).toHaveBeenCalledTimes(1);
  await user.click(submit);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "批量编辑用户" })).toBeNull());
  expect(save.mock.calls).toEqual(Array.from({ length: 2 }, () => [{
    userIds: ["user-0", "user-1"], quotaBytes: 1610612736,
  }]));
});

it("sets an individual account limit or restores inheritance for selected users", async () => {
  const save = vi.fn((_input: unknown) => json({ users: 2 }));
  const { requests } = setup(false, save);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "批量编辑用户" }));
  const dialog = within(await screen.findByRole("dialog", { name: "批量编辑用户" }));
  await user.click(dialog.getByRole("combobox", { name: "用户" }));
  await user.click(await screen.findByRole("option", { name: "Member 00" }));
  await user.click(await screen.findByRole("option", { name: "Member 01" }));
  await user.keyboard("{Escape}");
  await user.click(dialog.getByRole("combobox", { name: "操作" }));
  await user.click(await screen.findByRole("option", { name: "设置个人限制" }));
  const inheritance = dialog.getByRole("switch", { name: "继承当前方案限制" });
  expect(inheritance.getAttribute("aria-checked")).toBe("true");
  await user.click(inheritance);
  const limit = dialog.getByRole("spinbutton", { name: "在线 IP 数上限" });
  await user.type(limit, "4");
  await user.click(dialog.getByRole("button", { name: "保存个人限制" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  expect(save.mock.calls[0]?.[0]).toEqual({ userIds: ["user-0", "user-1"], field: "onlineIpLimit", value: 4 });
  expect(requests).toContain("POST /api/users/batch-limit-override");

  await user.click(await screen.findByRole("button", { name: "批量编辑用户" }));
  const inheritDialog = within(await screen.findByRole("dialog", { name: "批量编辑用户" }));
  await user.click(inheritDialog.getByRole("combobox", { name: "用户" }));
  await user.click(await screen.findByRole("option", { name: "Member 00" }));
  await user.click(await screen.findByRole("option", { name: "Member 01" }));
  await user.keyboard("{Escape}");
  await user.click(inheritDialog.getByRole("combobox", { name: "操作" }));
  await user.click(await screen.findByRole("option", { name: "设置个人限制" }));
  await user.click(inheritDialog.getByRole("combobox", { name: "限制类型" }));
  await user.click(await screen.findByRole("option", { name: "并发连接数上限" }));
  expect(inheritDialog.getByRole("switch", { name: "继承当前方案限制" }).getAttribute("aria-checked")).toBe("true");
  await user.click(inheritDialog.getByRole("button", { name: "保存个人限制" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
  expect(save.mock.calls[1]?.[0]).toEqual({ userIds: ["user-0", "user-1"], field: "connectionLimit" });

  await user.click(await screen.findByRole("button", { name: "批量编辑用户" }));
  const rateDialog = within(await screen.findByRole("dialog", { name: "批量编辑用户" }));
  await user.click(rateDialog.getByRole("combobox", { name: "用户" }));
  await user.click(await screen.findByRole("option", { name: "Member 00" }));
  await user.click(await screen.findByRole("option", { name: "Member 01" }));
  await user.keyboard("{Escape}");
  await user.click(rateDialog.getByRole("combobox", { name: "操作" }));
  await user.click(await screen.findByRole("option", { name: "设置个人限制" }));
  await user.click(rateDialog.getByRole("combobox", { name: "限制类型" }));
  await user.click(await screen.findByRole("option", { name: "入口限速（Mbps）" }));
  await user.click(rateDialog.getByRole("switch", { name: "继承当前方案限制" }));
  await user.type(rateDialog.getByRole("textbox", { name: "入口限速（Mbps）" }), "12.5");
  await user.click(rateDialog.getByRole("button", { name: "保存个人限制" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(3));
  expect(save.mock.calls[2]?.[0]).toEqual({ userIds: ["user-0", "user-1"], field: "entryRateBps", value: 1_562_500 });
});


it("retains selected users when switching the batch action to disable", async () => {
  const save = vi.fn(() => json({ users: 2 }));
  const { requests } = setup(false, save);
  const user = userEvent.setup();
  const open = await screen.findByRole("button", { name: "批量编辑用户" });
  await waitFor(() => expect((open as HTMLButtonElement).disabled).toBe(false));
  await user.click(open);
  const dialog = within(await screen.findByRole("dialog", { name: "批量编辑用户" }));
  await user.click(dialog.getByRole("combobox", { name: "用户" }));
  await user.click(await screen.findByRole("option", { name: "Member 00" }));
  await user.click(await screen.findByRole("option", { name: "Member 01" }));
  await user.keyboard("{Escape}");
  await user.click(dialog.getByRole("combobox", { name: "操作" }));
  await user.click(await screen.findByRole("option", { name: "停用账号" }));
  expect(dialog.getByText("停用后，所选用户将无法访问平台服务和个人转换订阅")).toBeTruthy();
  expect(dialog.queryByLabelText("基础额度（GiB）")).toBeNull();
  expect(save).not.toHaveBeenCalled();
  await user.click(dialog.getByRole("button", { name: "停用所选用户" }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "批量编辑用户" })).toBeNull());
  expect(requests).toContain("POST /api/users/batch-enabled");
  expect(save.mock.calls).toEqual([[{ userIds: ["user-0", "user-1"], enabled: false }]]);
});


it("uses the same operation ID when retrying a batch usage reset", async () => {
  const save = vi.fn()
    .mockImplementationOnce(() => json({ detail: "暂时无法确认结果" }, 503))
    .mockImplementationOnce(() => json({ users: 2 }));
  const { requests } = setup(false, save);
  const user = userEvent.setup();
  const open = await screen.findByRole("button", { name: "批量编辑用户" });
  await waitFor(() => expect((open as HTMLButtonElement).disabled).toBe(false));
  await user.click(open);
  const dialog = within(await screen.findByRole("dialog", { name: "批量编辑用户" }));
  await user.click(dialog.getByRole("combobox", { name: "用户" }));
  await user.click(await screen.findByRole("option", { name: "Member 00" }));
  await user.click(await screen.findByRole("option", { name: "Member 01" }));
  await user.keyboard("{Escape}");
  await user.click(dialog.getByRole("combobox", { name: "操作" }));
  await user.click(await screen.findByRole("option", { name: "重置用量" }));
  const submit = dialog.getByRole("button", { name: "重置所选用户用量" });
  await user.click(submit);
  expect(await dialog.findByText("请填写重置原因")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await user.type(dialog.getByLabelText("重置原因"), "用量修正");
  await user.click(submit);
  await dialog.findByText("暂时无法确认结果");
  await user.click(submit);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "批量编辑用户" })).toBeNull());
  expect(requests.filter((request) => request === "POST /api/users/batch-reset")).toHaveLength(2);
  expect(save.mock.calls[0][0]).toMatchObject({
    userIds: ["user-0", "user-1"], reason: "用量修正", operationId: expect.any(String),
  });
  expect(save.mock.calls[1][0]).toEqual(save.mock.calls[0][0]);
});


it("requires a date unless the operator explicitly clears batch expiry", async () => {
  const save = vi.fn(() => json({ users: 2 }));
  const { requests } = setup(false, save);
  const user = userEvent.setup();
  const open = await screen.findByRole("button", { name: "批量编辑用户" });
  await waitFor(() => expect((open as HTMLButtonElement).disabled).toBe(false));
  await user.click(open);
  const dialog = within(await screen.findByRole("dialog", { name: "批量编辑用户" }));
  await user.click(dialog.getByRole("combobox", { name: "用户" }));
  await user.click(await screen.findByRole("option", { name: "Member 00" }));
  await user.click(await screen.findByRole("option", { name: "Member 01" }));
  await user.keyboard("{Escape}");
  await user.click(dialog.getByRole("combobox", { name: "操作" }));
  await user.click(await screen.findByRole("option", { name: "设置到期时间" }));
  const submit = dialog.getByRole("button", { name: "保存到期时间" });
  await user.click(submit);
  expect(await dialog.findByText("请选择到期时间")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await user.click(dialog.getByRole("switch", { name: "设为不过期" }));
  await user.click(submit);
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "批量编辑用户" })).toBeNull());
  expect(requests).toContain("POST /api/users/batch-expiry");
  expect(save.mock.calls).toEqual([[{ userIds: ["user-0", "user-1"], expiresAt: "" }]]);
});


it.each([
  { action: "暂停平台服务", paused: true },
  { action: "恢复平台服务", paused: false },
])("$action for the selected users", async ({ action, paused }) => {
  const save = vi.fn(() => json({ users: 2 }));
  const { requests } = setup(false, save);
  const user = userEvent.setup();
  const open = await screen.findByRole("button", { name: "批量编辑用户" });
  await waitFor(() => expect((open as HTMLButtonElement).disabled).toBe(false));
  await user.click(open);
  const dialog = within(await screen.findByRole("dialog", { name: "批量编辑用户" }));
  await user.click(dialog.getByRole("combobox", { name: "用户" }));
  await user.click(await screen.findByRole("option", { name: "Member 00" }));
  await user.click(await screen.findByRole("option", { name: "Member 01" }));
  await user.keyboard("{Escape}");
  await user.click(dialog.getByRole("combobox", { name: "操作" }));
  await user.click(await screen.findByRole("option", { name: action }));
  if (paused) {
    expect(dialog.getByText("暂停所选用户已有授权的平台服务，个人转换订阅仍可访问")).toBeTruthy();
  }
  await user.click(dialog.getByRole("button", { name: action }));
  await waitFor(() => expect(screen.queryByRole("dialog", { name: "批量编辑用户" })).toBeNull());
  expect(requests).toContain("POST /api/users/batch-service-pause");
  expect(save.mock.calls).toEqual([[{ userIds: ["user-0", "user-1"], paused }]]);
  expect(await screen.findByText("已更新 2 位用户的平台服务授权")).toBeTruthy();
  expect(screen.getByText("受管核心将在新连接与短租约续期时生效")).toBeTruthy();
});
