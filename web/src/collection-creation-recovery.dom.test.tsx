// @vitest-environment jsdom
import { act, cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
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
function mount(cachedCollections?: unknown[]) {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  clients.push(client);
  if (cachedCollections) client.setQueryData(["collections"], cachedCollections);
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
  read?: (id: string) => Promise<Response>;
  preview?: (value: Collection) => Promise<Response>;
  createSource?: (value: Source) => Promise<Response>;
} = {}) {
  const writes: Write[] = [], reads: string[] = [], previews: Collection[] = [];
  let collections = options.collections ?? [], sources = providers;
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
    if (path === "/me/sources") return json(sources);
    if (path.startsWith("/me/collections/")) {
      reads.push(path);
      return options.read ? options.read(decodeURIComponent(path.split("/").at(-1)!)) : json({ ...current, id: writes[0].body.id });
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
  vi.restoreAllMocks(); vi.unstubAllGlobals();
});
async function createDraft() {
  await userEvent.click((await screen.findAllByRole("button", { name: "新建集合" }))[0]);
  const editor = within(await screen.findByRole("dialog", { name: "新建集合" }));
  fireEvent.change(editor.getByLabelText("集合名称"), { target: { value: "Local creation" } });
  return editor;
}
async function saveDraft(editor: ReturnType<typeof within>) {
  await userEvent.click(editor.getByRole("button", { name: "保存集合" }));
}
async function reviewReload(editor: ReturnType<typeof within>) {
  await userEvent.click(editor.getByRole("button", { name: "读取最新集合" }));
  return within(await screen.findByRole("alertdialog", { name: "放弃当前修改并读取最新集合？" }));
}
async function confirmReload(editor: ReturnType<typeof within>) {
  const review = await reviewReload(editor);
  await userEvent.click(review.getByRole("button", { name: "放弃修改并读取" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
}
const creationConflict = () => json({ code: "COLLECTION_CREATION_CONFLICT", message: "Untrusted creation conflict" }, 412);




it.each([400, 409, 412])( "does not treat an unknown %s error as proven creation or a successful save", async (status) => {
  const f = api({ save: async () => json({ message: "Unknown save rejection" }, status) });
  mount();
  const editor = await createDraft();
  await saveDraft(editor);
  await editor.findByText("Unknown save rejection");
  expect(editor.queryByRole("button", { name: "读取最新集合" })).toBeNull();
  expect(screen.queryByText("集合已保存")).toBeNull();
  expect(f.writes).toHaveLength(1);
  expect(hasUnsavedChanges()).toBe(true);
});


it.each(["server error", "malformed response"] as const)("keeps a %s uncertain across a later validation rejection", async (problem) => {
  const f = api({ save: async (_value, attempt) => attempt > 1
    ? json({ code: "COLLECTION_CREATION_PRECONDITION_INVALID", message: "Invalid creation precondition" }, 400)
    : problem === "server error" ? json({ message: "Save unavailable" }, 503) : new Response("not-json", { status: 200 }) });
  mount();
  const editor = await createDraft();
  await saveDraft(editor);
  await editor.findByText("集合保存结果尚未确认");
  await saveDraft(editor);
  await editor.findByText("Invalid creation precondition");
  expect(editor.getByText("集合保存结果尚未确认")).toBeTruthy();
  expect(screen.queryByText("集合已保存")).toBeNull();
  expect(f.writes[1].body.id).toBe(f.writes[0].body.id);
  expect(f.writes[1].headers.has("If-None-Match")).toBe(false);
});




it("explains the required collection name and saves a named collection without sources", async () => {
  const f = api({ save: async (value) => json({ ...value, revisionToken: "created-r1" }) });
  mount();
  await userEvent.click((await screen.findAllByRole("button", { name: "新建集合" }))[0]);
  const editor = within(await screen.findByRole("dialog", { name: "新建集合" }));
  const name = editor.getByRole("textbox", { name: "集合名称" });
  const save = editor.getByRole("button", { name: "保存集合" }) as HTMLButtonElement;
  expect(save.disabled).toBe(true);
  expect(name.getAttribute("aria-required")).toBe("true");
  const hint = editor.getByText("集合名称为必填项");
  expect(name.getAttribute("aria-describedby")).toBe(hint.id);
  expect(save.getAttribute("aria-describedby")).toBe(hint.id);
  fireEvent.change(name, { target: { value: "   " } });
  expect(save.disabled).toBe(true);
  await userEvent.click(save);
  expect(f.writes).toHaveLength(0);
  fireEvent.change(name, { target: { value: "稍后添加来源" } });
  expect(editor.queryByText("集合名称为必填项")).toBeNull();
  expect(name.hasAttribute("aria-describedby")).toBe(false);
  expect(save.hasAttribute("aria-describedby")).toBe(false);
  expect(editor.getByText("尚未选择来源")).toBeTruthy();
  expect(save.disabled).toBe(false);
  await userEvent.click(save);
  await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
  expect(f.writes).toHaveLength(1);
  expect(f.writes[0].method).toBe("POST");
  expect(f.writes[0].body).toMatchObject({ name: "稍后添加来源", sources: [], steps: [] });
});
