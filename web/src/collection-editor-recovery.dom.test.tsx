// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider, onlineManager } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { CollectionsPage } from "./Sources";
import { UIProviders } from "./ui-patterns/providers";
import { getNavigationWarning, hasNavigationWarning, hasUnsavedChanges } from "./navigation";
import type { Collection, Source } from "./types";

const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
  status, headers: { "Content-Type": "application/json" },
});
const opened: Collection = {
  id: "travel", name: "Travel", revisionToken: "opened-r1",
  sources: [
    { sourceId: "one", steps: [{ id: "rename", kind: "rename", enabled: true, template: "{name}-one" }] },
    { sourceId: "two", steps: [{ id: "override", kind: "override", enabled: false, override: { port: 1080 } }] },
  ],
  steps: [{ id: "merged", kind: "rename", enabled: true, template: "{name}-merged" }],
};
const current: Collection = {
  id: "travel", name: "Current recipe", revisionToken: "current-r2",
  sources: [{ sourceId: "two", steps: [{ id: "override", kind: "override", enabled: true, override: { port: 2080 } }] }],
  steps: [{ id: "current-merged", kind: "rename", enabled: false, template: "{name}-current" }],
};
const providers: Source[] = ["one", "two"].map((id) => ({
  id, name: `Provider ${id}`, kind: "text", enabled: true, snapshot: { endpoints: [] },
}));
const conflict = () => json({ code: "COLLECTION_DRAFT_CHANGED", message: "Untrusted conflict detail" }, 409);
const clients: QueryClient[] = [];
function mount(cachedCollections?: unknown[], cachedSources?: Source[]) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false, networkMode: "always" } } });
  clients.push(client);
  if (cachedCollections) client.setQueryData(["collections"], cachedCollections);
  if (cachedSources) client.setQueryData(["sources"], cachedSources);
  const tree = (key: string) => <QueryClientProvider client={client}>
    <UIProviders><CollectionsPage key={key} /></UIProviders>
  </QueryClientProvider>;
  const view = render(tree("first"));
  return { client, replace: () => view.rerender(tree("next")) };
}
type Write = { path: string; method: string; body: Collection; headers: Headers };
function api(options: {
  collections?: unknown[];
  list?: () => Promise<Response>;
  save?: (value: Collection, attempt: number) => Promise<Response>;
  read?: () => Promise<Response>;
  preview?: (value: Collection) => Promise<Response>;
  createSource?: (value: Source) => Promise<Response>;
  sourceList?: () => Promise<Response>;
} = {}) {
  const writes: Write[] = [], reads: string[] = [], previews: Collection[] = [];
  let collections = options.collections ?? [opened], sources = providers;
  vi.stubGlobal("fetch", vi.fn(async (url: unknown, init?: RequestInit) => {
    const path = String(url).replace(/^.*\/api/, "");
    if (init?.method) {
      const body = JSON.parse(String(init.body));
      if (path === "/me/collections/preview") {
        previews.push(body);
        return options.preview ? options.preview(body) : json({ endpoints: [] });
      }
      if (path === "/me/sources" && options.createSource) {
        const response = await options.createSource(body);
        if (response.ok) sources = [...sources, await response.clone().json()];
        return response;
      }
      writes.push({ path, method: init.method, body, headers: new Headers(init.headers) });
      return options.save ? options.save(body, writes.length) : conflict();
    }
    if (path === "/me/collections") return options.list ? options.list() : json(collections);
    if (path === "/me/sources") return options.sourceList ? options.sourceList() : json(sources);
    if (path === "/me/collections/travel") {
      reads.push(path);
      return options.read ? options.read() : json(current);
    }
    throw new Error(`Unexpected read ${path}`);
  }));
  return { writes, reads, previews, refresh: () => { collections = [current]; } };
}
beforeEach(() => {
  Object.defineProperty(window, "matchMedia", { configurable: true, value: () => ({
    matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {},
  }) });
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  const original = window.getComputedStyle;
  vi.spyOn(window, "getComputedStyle").mockImplementation((element) => original(element));
});
afterEach(async () => {
  await act(async () => { cleanup(); clients.splice(0).forEach((client) => client.clear()); });
  onlineManager.setOnline(true);
  vi.restoreAllMocks(); vi.unstubAllGlobals();
});
async function openRecipe() {
  await userEvent.click(await screen.findByRole("button", { name: /^Travel.*编辑集合/ }));
  return within(await screen.findByRole("dialog", { name: "Travel" }));
}
async function editAndConflict(beforeSave?: () => Promise<void>) {
  const editor = await openRecipe();
  fireEvent.change(editor.getByLabelText("集合名称"), { target: { value: "Local recipe" } });
  await userEvent.click(editor.getByRole("button", { name: "上移来源 2" }));
  await userEvent.click(editor.getByRole("button", { name: /^2\. Provider one/ }));
  const firstSource = within(editor.getByRole("group", { name: /^2\. Provider one/ }));
  fireEvent.change(firstSource.getByLabelText("步骤 1 命名模板"), { target: { value: "{name}-local-source" } });
  fireEvent.change(within(editor.getByRole("group", { name: "合并后处理" })).getByLabelText("步骤 1 命名模板"),
    { target: { value: "{name}-local-merged" } });
  await beforeSave?.();
  await userEvent.click(editor.getByRole("button", { name: "保存集合" }));
  await editor.findByRole("button", { name: "读取最新集合" });
  return editor;
}
async function reloadReview(editor: ReturnType<typeof within>) {
  await userEvent.click(editor.getByRole("button", { name: "读取最新集合" }));
  return within(await screen.findByRole("alertdialog", { name: "放弃当前修改并读取最新集合？" }));
}
async function confirmReload(editor: ReturnType<typeof within>) {
  const review = await reloadReview(editor);
  await userEvent.click(review.getByRole("button", { name: "放弃修改并读取" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
}








it("distinguishes a cached empty source list being refreshed from a confirmed empty list", async () => {
  let finish: ((response: Response) => void) | undefined;
  api({ sourceList: () => new Promise<Response>((resolve) => { finish = resolve; }) });
  mount(undefined, []);
  const editor = await openRecipe();
  expect(editor.queryByText("暂无可选来源")).toBeNull();
  expect(editor.getByText("正在更新可选来源，当前显示上次读取结果。")).toBeTruthy();
  fireEvent.change(editor.getByLabelText("集合名称"), { target: { value: "Retained local name" } });
  await act(async () => finish!(json([])));
  expect(await editor.findByText("暂无可选来源")).toBeTruthy();
  expect(editor.queryByText("正在更新可选来源，当前显示上次读取结果。")).toBeNull();
  expect((editor.getByLabelText("集合名称") as HTMLInputElement).value).toBe("Retained local name");
  expect(editor.getByRole("button", { name: /^1\. one/ })).toBeTruthy();
});

it("identifies a paused initial source read and resumes without replacing the collection draft", async () => {
  api();
  onlineManager.setOnline(false);
  mount([opened]);
  await userEvent.click(screen.getAllByRole("button", { name: "新建集合" })[0]);
  const editor = within(await screen.findByRole("dialog", { name: "新建集合" }));
  expect(editor.getByText("等待网络连接，恢复后将继续加载可选来源。")).toBeTruthy();
  expect(editor.queryByText("正在加载可选来源…")).toBeNull();
  expect(editor.queryByText("暂无可选来源")).toBeNull();
  fireEvent.change(editor.getByLabelText("集合名称"), { target: { value: "Offline draft" } });
  await act(async () => onlineManager.setOnline(true));
  await waitFor(() => expect((editor.getByLabelText("订阅来源") as HTMLButtonElement).disabled).toBe(false));
  expect(editor.queryByText("等待网络连接，恢复后将继续加载可选来源。")).toBeNull();
  expect((editor.getByLabelText("集合名称") as HTMLInputElement).value).toBe("Offline draft");
});

it.each([false, true])("does not send an offline collection save after its editor is abandoned (creating=%s)", async (creating) => {
  const f = api({ save: async (value) => json(value) });
  const host = mount();
  let editor: ReturnType<typeof within>;
  if (creating) {
    await userEvent.click((await screen.findAllByRole("button", { name: "新建集合" }))[0]);
    editor = within(await screen.findByRole("dialog", { name: "新建集合" }));
  } else editor = await openRecipe();
  fireEvent.change(editor.getByLabelText("集合名称"), { target: { value: "Abandoned recipe" } });
  onlineManager.setOnline(false);
  await userEvent.click(editor.getByRole("button", { name: "保存集合" }));
  expect(f.writes).toEqual([]);
  host.replace();
  await act(async () => { onlineManager.setOnline(true); await host.client.resumePausedMutations(); });
  expect(f.writes).toEqual([]);
  expect(screen.queryByText("集合已保存")).toBeNull();
});

it.each([false, true])("keeps an offline save editable and requires a fresh save after reconnect (creating=%s)", async (creating) => {
  const f = api({ save: async (value) => json(value) });
  const host = mount();
  let editor: ReturnType<typeof within>;
  if (creating) {
    await userEvent.click((await screen.findAllByRole("button", { name: "新建集合" }))[0]);
    editor = within(await screen.findByRole("dialog", { name: "新建集合" }));
  } else editor = await openRecipe();
  fireEvent.change(editor.getByLabelText("集合名称"), { target: { value: "Offline recipe" } });
  onlineManager.setOnline(false);
  await userEvent.click(editor.getByRole("button", { name: "保存集合" }));
  expect(await editor.findByText("当前离线，集合未保存。请联网后重新保存。")).toBeTruthy();
  expect(editor.queryByText("集合保存结果尚未确认")).toBeNull();
  expect((editor.getByLabelText("集合名称") as HTMLInputElement).disabled).toBe(false);
  expect((editor.getByRole("button", { name: "保存集合" }) as HTMLButtonElement).disabled).toBe(false);
  expect(hasUnsavedChanges()).toBe(true);
  fireEvent.change(editor.getByLabelText("集合名称"), { target: { value: "Revised offline recipe" } });
  await act(async () => { onlineManager.setOnline(true); await host.client.resumePausedMutations(); });
  expect(f.writes).toEqual([]);
  await userEvent.click(editor.getByRole("button", { name: "保存集合" }));
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(f.writes).toHaveLength(1);
  expect(f.writes[0].method).toBe(creating ? "POST" : "PUT");
  expect(f.writes[0].body.name).toBe("Revised offline recipe");
});


it("warns that leaving cannot cancel a collection save already sent, without applying its late feedback to a new editor", async () => {
  let finish!: (response: Response) => void;
  const f = api({ save: () => new Promise<Response>((resolve) => { finish = resolve; }) });
  const host = mount();
  const editor = await openRecipe();
  fireEvent.change(editor.getByLabelText("集合名称"), { target: { value: "Sent recipe" } });
  await userEvent.click(editor.getByRole("button", { name: "保存集合" }));
  await waitFor(() => expect(f.writes).toHaveLength(1));
  expect(hasNavigationWarning()).toBe(true);
  expect(getNavigationWarning()).toBe("集合正在保存，离开不会取消已发送的请求。请返回后检查保存结果。");
  host.replace();
  const next = await openRecipe();
  fireEvent.change(next.getByLabelText("集合名称"), { target: { value: "New editor recipe" } });
  await act(async () => finish(json(f.writes[0].body)));
  expect((next.getByLabelText("集合名称") as HTMLInputElement).value).toBe("New editor recipe");
  expect(screen.queryByText("集合已保存")).toBeNull();
  expect(hasNavigationWarning()).toBe(false);
});

it.each([false, true])("does not send when an online save loses its editor before dispatch (creating=%s)", async (creating) => {
  const f = api({ save: async (value) => json(value) });
  const host = mount();
  let editor: ReturnType<typeof within>;
  if (creating) {
    await userEvent.click((await screen.findAllByRole("button", { name: "新建集合" }))[0]);
    editor = within(await screen.findByRole("dialog", { name: "新建集合" }));
  } else editor = await openRecipe();
  fireEvent.change(editor.getByLabelText("集合名称"), { target: { value: "Abandoned online recipe" } });
  // A save yields for onMutate before I/O. Synchronous owner teardown must win.
  fireEvent.click(editor.getByRole("button", { name: "保存集合" }));
  host.replace();
  await act(async () => { await Promise.resolve(); });
  expect(f.writes).toEqual([]);
  expect(screen.queryByText("集合已保存")).toBeNull();
});
