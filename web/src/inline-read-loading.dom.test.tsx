// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  render,
  screen,
  within,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from "@tanstack/react-query";
import { UIProviders } from "./ui-patterns/providers";
import { ProfileEditor } from "./Profiles";
import { emptyProfile } from "./model";
const clients: QueryClient[] = [];
afterEach(() => {
  cleanup();
  clients.splice(0).forEach((c) => c.clear());
  onlineManager.setOnline(true);
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  history.replaceState(null, "", "/");
});
const json = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const clientForRead = () => {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false, staleTime: Infinity } },
  });
  clients.push(client);
  return client;
};
it("does not call paused linked-output reads empty and preserves the editable profile through recovery", async () => {
  const user = userEvent.setup();
  onlineManager.setOnline(false);
  const client = clientForRead();
  for (const key of ["sources", "collections", "resources", "platform-entries"])
    client.setQueryData([key], []);
  client.setQueryData(["overview"], { routes: [] });
  let release!: (response: Response) => void;
  const writes: string[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string, init?: RequestInit) => {
      if (init?.method && init.method !== "GET") writes.push(url);
      if (url === "/api/me/outputs")
        return new Promise<Response>((resolve) => {
          release = resolve;
        });
      return json(url.endsWith("/overview") ? { routes: [] } : []);
    }),
  );
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <ProfileEditor
          initial={{ ...emptyProfile(), name: "Original" }}
          isNew
          onClose={() => {}}
        />
      </UIProviders>
    </QueryClientProvider>,
  );
  expect(screen.getByText("等待确认关联订阅…")).toBeTruthy();
  expect(screen.queryByText("关联订阅（0）")).toBeNull();
  expect(screen.queryByText("暂无关联订阅")).toBeNull();
  const name = screen.getByRole("textbox", { name: "配置名称" });
  await user.clear(name);
  await user.type(name, "Unsent local draft");
  await act(async () => onlineManager.setOnline(true));
  await screen.findByText("正在刷新此配置的订阅…");
  expect(screen.queryByText("暂无关联订阅")).toBeNull();
  await act(async () => release(json({ message: "关联读取失败" }, 503)));
  await screen.findByText("关联读取失败");
  expect((name as HTMLInputElement).value).toBe("Unsent local draft");
  await user.click(screen.getByRole("button", { name: "重新刷新订阅" }));
  await screen.findByText("正在刷新此配置的订阅…");
  await act(async () => release(json([])));
  await screen.findByText("关联订阅（0）");
  expect(screen.getByText("暂无关联订阅")).toBeTruthy();
  expect((name as HTMLInputElement).value).toBe("Unsent local draft");
  expect(writes).toEqual([]);
});
