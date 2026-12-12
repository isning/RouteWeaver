// @vitest-environment jsdom
import { afterEach, beforeAll, beforeEach, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { UIProviders } from "./ui-patterns/providers";
import { ServersPage } from "./Infrastructure";
import { hasUnsavedChanges } from "./navigation";
import type { HostRecord } from "./types";

const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), {
    status,
    headers: { "Content-Type": "application/json" },
  });

const clipboardDescriptor = Object.getOwnPropertyDescriptor(
  navigator,
  "clipboard",
);

beforeAll(() => {
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: vi.fn((media: string) => ({
      matches: false,
      media,
      addListener() {},
      removeListener() {},
      addEventListener() {},
      removeEventListener() {},
    })),
  });
  const computed = window.getComputedStyle;
  window.getComputedStyle = (element) => computed(element);
});

beforeEach(() => {
  history.replaceState(null, "", "#servers");
  vi.stubEnv("NODE_ENV", "development");
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
});

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  if (clipboardDescriptor) {
    Object.defineProperty(navigator, "clipboard", clipboardDescriptor);
  } else {
    Reflect.deleteProperty(navigator, "clipboard");
  }
});

function mount({
  initialHosts = [],
}: {
  initialHosts?: HostRecord[];
} = {}) {
  const hosts = [...initialHosts];
  const writes: { path: string; value: Record<string, unknown> }[] = [];
  let agentState: {
    phase: string;
    platform?: string;
    lastSeen?: string;
  } = { phase: "awaiting-agent" };

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input, init) => {
      const path = String(input);
      if (init?.method === "POST") {
        const value = JSON.parse(String(init.body));
        writes.push({ path, value });
        if (path === "/api/hosts") {
          hosts.push(value as HostRecord);
          return json(value);
        }
        if (path === "/api/agent/hosts/enrollments") {
          return json({
            scope: {
              nodeId: value.nodeId,
              enrollmentEpoch: "epoch-wizard-1",
            },
            token: "wizard-issued-token",
          });
        }
        return json(value);
      }
      if (/\/api\/agent\/hosts\/([^/]+)\/state$/.test(path)) {
        const nodeId = path.split("/").at(-2);
        return json({ nodeId, ...agentState, services: [] });
      }
      if (/\/api\/admin\/nodes\/([^/]+)\/observability$/.test(path)) {
        const nodeId = path.split("/").at(-2);
        return json({
          nodeId,
          config: {
            revision: 1,
            observerInstanceId: "",
            billedInterfaces: [],
            provider: null,
          },
          latest: null,
          provider: {},
        });
      }
      if (path === "/api/agent/artifacts") {
        return json({
          configuredOrigin: "https://panel.example.com",
          targets: [{ os: "linux", arch: "amd64", binaries: [] }],
        });
      }
      if (path === "/api/hosts") return json(hosts);
      return json([]);
    }),
  );

  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <ServersPage />
      </UIProviders>
    </QueryClientProvider>,
  );

  return {
    writes,
    setAgentOnline(platform = "linux-amd64") {
      agentState = {
        phase: "online",
        platform,
        lastSeen: "2026-12-06T12:00:00Z",
      };
    },
  };
}

it("renders an inline 3-step onboarding wizard without empty tabs on empty inventory", async () => {
  mount();
  const wizard = within(
    await screen.findByRole("region", { name: "接入首台服务器" }),
  );
  expect(wizard.queryByText("暂无服务器")).toBeNull();
  expect(wizard.getByRole("heading", { name: "添加首台服务器" })).toBeTruthy();
  expect(
    wizard.queryByText(
      "仅在控制平面登记主机信息，不会主动连接或修改服务器配置",
    ),
  ).toBeNull();
  const steps = wizard.getByRole("list", { name: "服务器接入流程" });
  expect(within(steps).getByText("添加服务器")).toBeTruthy();
  expect(within(steps).getByText("部署主机 Agent")).toBeTruthy();
  expect(within(steps).getByText("配置核心与监听")).toBeTruthy();
  expect(wizard.getByRole("button", { name: "保存并继续" })).toBeTruthy();
  expect(screen.queryByRole("tab")).toBeNull();
  expect(screen.queryByRole("button", { name: "添加服务器" })).toBeNull();
});

it("completes inline registration, agent deployment copy, live online check, and continues to core creation", async () => {
  const { writes, setAgentOnline } = mount();
  const user = userEvent.setup({ writeToClipboard: false });
  const writeText = vi.fn().mockResolvedValue(undefined);
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: { writeText },
  });

  const wizard = within(
    await screen.findByRole("region", { name: "接入首台服务器" }),
  );
  await user.type(
    wizard.getByLabelText("服务器名称", { exact: true }),
    "Test Edge",
  );
  await user.type(
    wizard.getByLabelText("服务器连接地址", { exact: true }),
    "192.0.2.10",
  );
  await user.click(wizard.getByRole("button", { name: "保存并继续" }));

  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].path).toBe("/api/hosts");
  expect(writes[0].value).toMatchObject({
    name: "Test Edge",
    address: "192.0.2.10",
  });
  const hostId = String(writes[0].value.id);

  expect(
    await wizard.findByRole("heading", { name: "部署主机 Agent" }),
  ).toBeTruthy();
  expect(wizard.getByText("Test Edge")).toBeTruthy();
  await user.click(wizard.getByRole("button", { name: "创建接入凭据" }));

  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1]).toMatchObject({
    path: "/api/agent/hosts/enrollments",
    value: { nodeId: hostId },
  });
  expect(await wizard.findByText("接入凭据已创建")).toBeTruthy();
  const tokenField = wizard.getByLabelText("接入令牌");
  expect(tokenField.getAttribute("type")).toBe("password");
  expect(tokenField).toHaveProperty("value", "wizard-issued-token");
  expect(hasUnsavedChanges()).toBe(true);

  await user.click(wizard.getByRole("button", { name: "复制一键命令" }));
  expect(writeText).toHaveBeenCalledWith(
    expect.stringContaining("'https://panel.example.com'"),
  );
  expect(wizard.getByText("linux/amd64")).toBeTruthy();

  const originInput = wizard.getByLabelText("控制台接入地址（目标服务器需能访问此地址）");
  await user.clear(originInput);
  await user.type(originInput, "http://insecure.example.com");
  expect(
    wizard.getByText("非回环地址必须使用 HTTPS 协议，防止接入令牌与配置明文传输"),
  ).toBeTruthy();
  await user.clear(originInput);
  await user.type(originInput, "https://edge-cp.example.com");

  await user.click(wizard.getByRole("button", { name: "复制令牌" }));
  expect(writeText).toHaveBeenCalledWith("wizard-issued-token");
  await user.click(wizard.getByRole("button", { name: "复制启动命令" }));
  expect(writeText).toHaveBeenLastCalledWith(
    expect.stringContaining(`--node-id '${hostId}'`),
  );
  expect(writeText).toHaveBeenLastCalledWith(
    expect.stringContaining("--control-plane 'https://edge-cp.example.com'"),
  );

  expect(await wizard.findByText("正在等待服务器 Agent 连接")).toBeTruthy();
  setAgentOnline("linux-amd64");
  await user.click(wizard.getByRole("button", { name: "刷新状态" }));
  expect(await wizard.findByText("Agent 已连接")).toBeTruthy();
  expect(wizard.getByText("linux-amd64")).toBeTruthy();

  await user.click(
    wizard.getByRole("button", { name: "下一步：配置核心" }),
  );
  expect(wizard.queryByLabelText("接入令牌")).toBeNull();
  expect(hasUnsavedChanges()).toBe(false);
  expect(
    wizard.getByRole("heading", { name: "配置核心与监听" }),
  ).toBeTruthy();
  expect(wizard.getByText("已连接")).toBeTruthy();

  await user.click(wizard.getByRole("button", { name: "添加第一个核心" }));
  await waitFor(() =>
    expect(screen.queryByRole("region", { name: "接入首台服务器" })).toBeNull(),
  );
  const coreEditor = within(
    await screen.findByRole("region", { name: "添加核心实例" }),
  );
  expect(coreEditor.getByLabelText("所属服务器").textContent).toBe("Test Edge");
});

it("allows skipping agent enrollment from the inline wizard and opens the created server overview", async () => {
  const { writes } = mount();
  const user = userEvent.setup();

  const wizard = within(
    await screen.findByRole("region", { name: "接入首台服务器" }),
  );
  await user.type(
    wizard.getByLabelText("服务器名称", { exact: true }),
    "Deferred Edge",
  );
  await user.type(
    wizard.getByLabelText("服务器连接地址", { exact: true }),
    "192.0.2.20",
  );
  await user.click(wizard.getByRole("button", { name: "保存并继续" }));

  await wizard.findByText("Deferred Edge");
  await user.click(
    wizard.getByRole("button", { name: "稍后接入，进入服务器" }),
  );

  expect(writes).toHaveLength(1);
  expect(
    await screen.findByRole("region", { name: "Deferred Edge" }),
  ).toBeTruthy();
  expect(
    screen.getByRole("heading", { level: 1, name: "Deferred Edge" }),
  ).toBeTruthy();
});

it("reports clipboard failures explicitly instead of showing copied confirmation", async () => {
  mount();
  const user = userEvent.setup({ writeToClipboard: false });
  Object.defineProperty(navigator, "clipboard", {
    configurable: true,
    value: {
      writeText: vi.fn().mockRejectedValue(new Error("clipboard denied")),
    },
  });

  const wizard = within(
    await screen.findByRole("region", { name: "接入首台服务器" }),
  );
  await user.type(
    wizard.getByLabelText("服务器名称", { exact: true }),
    "Clipboard Edge",
  );
  await user.type(
    wizard.getByLabelText("服务器连接地址", { exact: true }),
    "192.0.2.30",
  );
  await user.click(wizard.getByRole("button", { name: "保存并继续" }));
  await user.click(
    await wizard.findByRole("button", { name: "创建接入凭据" }),
  );
  await wizard.findByText("接入凭据已创建");

  await user.click(wizard.getByRole("button", { name: "复制令牌" }));
  expect(
    await wizard.findByText("无法写入剪贴板，请手动复制"),
  ).toBeTruthy();
  expect(wizard.queryByRole("button", { name: "已复制" })).toBeNull();
});

it("opens the 3-step wizard dialog from the single primary Add Server button on populated inventory", async () => {
  mount({
    initialHosts: [
      { id: "h-existing", name: "Existing Node", address: "198.51.100.1" },
    ],
  });
  const user = userEvent.setup();

  expect(await screen.findByRole("tab", { name: "服务器 1" })).toBeTruthy();
  expect(screen.getByRole("tab", { name: "核心实例 0" })).toBeTruthy();
  expect(screen.getByRole("tab", { name: "监听端点 0" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "接入向导" })).toBeNull();

  const addButton = screen.getByRole("button", { name: "添加服务器" });
  expect(addButton.getAttribute("data-variant")).toBe("default");
  await user.click(addButton);

  const dialog = within(
    await screen.findByRole("dialog", { name: "添加服务器" }),
  );
  expect(dialog.getByRole("list", { name: "服务器接入流程" })).toBeTruthy();
  expect(dialog.getByRole("button", { name: "保存并继续" })).toBeTruthy();
});
