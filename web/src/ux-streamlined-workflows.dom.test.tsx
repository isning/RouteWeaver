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
import { AdminPage } from "./Admin";
import { ProfileEditor } from "./Profiles";
import { QuickSubscriptionDialog } from "./QuickSubscriptionDialog";
import { emptyProfile } from "./model";
import { UIProviders } from "./ui-patterns/providers";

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
  for (const client of clients.splice(0)) client.clear();
  vi.restoreAllMocks();
});

describe("Streamlined UX workflows", () => {
  it("runs two-step QuickSubscriptionDialog with auto proxy group and hands off to full editor", async () => {
    const user = userEvent.setup();
    const savedProfiles: any[] = [];
    const createdOutputs: any[] = [];
    const onPublished = vi.fn();
    const onOpenFullEditor = vi.fn();

    mountWithFetch(
      <QuickSubscriptionDialog
        open
        seed={{ sourceId: "src-tokyo" }}
        onClose={vi.fn()}
        onPublished={onPublished}
        onOpenFullEditor={onOpenFullEditor}
      />,
      (pathname, init) => {
        if (pathname === "/api/me/sources") {
          return json([
            {
              id: "src-tokyo",
              name: "东京机场",
              kind: "text",
              enabled: true,
              snapshot: {
                endpoints: [
                  {
                    id: "ep-1",
                    name: "Tokyo-01",
                    origin: "imported",
                    connection: { protocol: "socks", host: "192.0.2.10", port: 1080 },
                  },
                ],
              },
            },
          ]);
        }
        if (pathname === "/api/me/collections" || pathname === "/api/me/platform-entries") {
          return json([]);
        }
        if (pathname === "/api/me/profiles/preview" && init?.method === "POST") {
          return json({
            valid: true,
            endpoints: [
              {
                id: "ep-1",
                name: "Tokyo-01",
                origin: "imported",
                connection: { protocol: "socks", host: "192.0.2.10", port: 1080 },
              },
            ],
            artifacts: [{ path: "config.yaml", content: "port: 7890" }],
          });
        }
        if (pathname.startsWith("/api/me/profiles") && init?.method === "POST") {
          const body = JSON.parse(String(init.body));
          savedProfiles.push(body);
          return json({ ...body, revisionToken: "rev-1" });
        }
        if (pathname === "/api/me/outputs/preview" && init?.method === "POST") {
          const body = JSON.parse(String(init.body));
          return json({
            valid: true,
            outputId: body.id,
            previewDigest: "a".repeat(64),
            endpoints: [
              {
                id: "ep-1",
                name: "Tokyo-01",
                origin: "imported",
                connection: { protocol: "socks", host: "192.0.2.10", port: 1080 },
              },
            ],
            artifacts: [{ path: "config.yaml", content: "port: 7890" }],
          });
        }
        if (pathname === "/api/me/outputs" && init?.method === "POST") {
          const body = JSON.parse(String(init.body));
          const created = { ...body, status: "published", token: "tok-123" };
          createdOutputs.push(created);
          return json(created);
        }
        return json([]);
      },
    );

    const dialog = await screen.findByRole("dialog", { name: "新建订阅" });
    expect(within(dialog).queryByLabelText("快速订阅目标客户端")).toBeNull();
    expect(within(dialog).queryByText("目标客户端")).toBeNull();
    const nameInput = await within(dialog).findByLabelText("订阅名称");
    await waitFor(() => expect((nameInput as HTMLInputElement).value).toBe("东京机场 订阅"));

    await user.click(within(dialog).getByRole("button", { name: "预览检查" }));
    await within(dialog).findByText("兼容检查通过");
    expect(within(dialog).getByText("多客户端自适应")).toBeTruthy();
    // Previewing never persists orphan profiles before explicit publication confirmation.
    expect(savedProfiles).toHaveLength(0);
    expect(createdOutputs).toHaveLength(0);

    await user.click(within(dialog).getByRole("button", { name: "创建并获取订阅" }));
    await waitFor(() => expect(onPublished).toHaveBeenCalledTimes(1));
    expect(savedProfiles).toHaveLength(1);
    expect(savedProfiles[0].ir.groups).toEqual([
      expect.objectContaining({ id: "quick_proxy_select", name: "节点选择", kind: "manual", dynamic: {} }),
    ]);
    expect(savedProfiles[0].ir.defaultAction).toEqual({ kind: "group", ref: "quick_proxy_select" });
    expect(createdOutputs).toHaveLength(1);

    await user.click(within(dialog).getByRole("button", { name: "进入完整分流编辑器" }));
    expect(onOpenFullEditor).toHaveBeenCalledTimes(1);
  });

  it("provides smart name chips outside label, Step 1->3 jump, and 1-click proxy group in ProfileEditor", async () => {
    const user = userEvent.setup();
    const initial = {
      ...emptyProfile(),
      sourceIds: ["src-1"],
    };

    mountWithFetch(
      <ProfileEditor initial={initial} isNew initialDirty onClose={vi.fn()} />,
      (pathname, init) => {
        if (pathname === "/api/me/sources") {
          return json([
            {
              id: "src-1",
              name: "新加坡高速",
              kind: "text",
              enabled: true,
              snapshot: {
                endpoints: [
                  {
                    id: "ep-sg",
                    name: "SG-01",
                    origin: "imported",
                    connection: { protocol: "socks", host: "192.0.2.20", port: 1080 },
                  },
                ],
              },
            },
          ]);
        }
        if (pathname === "/api/me/collections/preview" && init?.method === "POST") {
          return json({
            endpoints: [
              {
                id: "ep-sg",
                name: "SG-01",
                origin: "imported",
                connection: { protocol: "socks", host: "192.0.2.20", port: 1080 },
              },
            ],
            stages: [],
          });
        }
        if (pathname.startsWith("/api/me/")) return json([]);
        return json([]);
      },
    );

    // Locked contract: 保存与检查配置 group keeps exact 2 buttons on Step 1.
    const actionsGroup = await screen.findByRole("group", { name: "保存与检查配置" });
    expect(within(actionsGroup).getAllByRole("button")).toHaveLength(2);

    const suggestions = await screen.findByLabelText("配置名称建议");
    const chip = within(suggestions).getByRole("button", { name: "新加坡高速 分流" });
    await user.click(chip);
    expect((screen.getByRole("textbox", { name: "配置名称" }) as HTMLInputElement).value).toBe("新加坡高速 分流");

    const skipBtn = await screen.findByRole("button", { name: "跳过分流，直接检查配置" });
    await user.click(skipBtn);

    const fixBtn = await screen.findByRole("button", { name: "一键设为「节点选择」默认去向" });
    await user.click(fixBtn);
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "一键设为「节点选择」默认去向" })).toBeNull(),
    );
  });

  it("chains new user creation directly into UserPolicyEditor with 保存并配置授权", async () => {
    const user = userEvent.setup();
    history.replaceState(null, "", "#users");
    const usersStore: any[] = [];

    mountWithFetch(<AdminPage page="users" />, (pathname, init) => {
      if (pathname === "/api/state") {
        return json({
          users: usersStore,
          nodes: [],
          routes: [],
          services: [{ id: "svc-pro", name: "标准套餐", quotaBytes: 107374182400 }],
          capabilities: [],
        });
      }
      if (pathname === "/api/users" && init?.method === "POST") {
        const body = JSON.parse(String(init.body));
        usersStore.push(body);
        return json(body);
      }
      if (pathname.endsWith("/effective-policy")) {
        return json({ status: "inactive", routeIds: [], quotaBytes: 0, provenance: {} });
      }
      if (pathname.endsWith("/policy")) {
        return json({ version: 1, quotaBytes: 0, routeIds: [] });
      }
      return json([]);
    });

    await user.click(await screen.findByRole("button", { name: "添加用户" }));
    const dialog = await screen.findByRole("dialog", { name: "添加用户" });
    fireEvent.change(within(dialog).getByLabelText("用户名称"), {
      target: { value: "Bob" },
    });

    await user.click(within(dialog).getByRole("button", { name: "保存并配置授权" }));
    await screen.findByRole("dialog", { name: "Bob 的服务授权" });
    expect(usersStore).toHaveLength(1);
    expect(usersStore[0].name).toBe("Bob");
  });
});
