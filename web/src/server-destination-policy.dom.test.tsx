// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  cleanup,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { UIProviders } from "./ui-patterns/providers";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ServerRoutesPage } from "./ServerRoutes";
import type { ServerDeployment, ServerProgram } from "./types";

const clients: QueryClient[] = [];
beforeEach(() => {
  history.replaceState(null, "", "/");
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: false,
      addListener() {},
      removeListener() {},
      addEventListener() {},
      removeEventListener() {},
    }),
  });
  const originalStyle = window.getComputedStyle;
  vi.spyOn(window, "getComputedStyle").mockImplementation((element) =>
    originalStyle(element),
  );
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
  clients.splice(0).forEach((client) => client.clear());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

async function openDestinationEditor(
  adapterId = "routeweaver/managed-xray",
  version = "26.10.31-rw1",
  protocol = "vless",
  destinationPolicy?: ServerProgram["destinationPolicy"],
) {
  const instance = { id: "core", hostId: "host", adapterId, version };
  const listener = {
    id: "entry",
    instanceId: "core",
    name: "Entry",
    connection: { protocol, host: "127.0.0.1", port: 18443 },
  };
  const deployment: ServerDeployment = {
    id: "deployment",
    name: "Private service path",
    status: "draft",
    diagnostics: [],
    ir: {
      schemaVersion: "1.0",
      id: "deployment",
      topologyRevision: "v1",
      programs: [
        {
          instance,
          listener,
          egress: [],
          rules: [],
          resources: [],
          destinationPolicy,
        },
      ],
    },
  };
  const saved: ServerDeployment[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const path = String(url);
      let result: unknown = [];
      if (init?.method === "PUT") {
        const value = JSON.parse(init.body as string) as ServerDeployment;
        saved.push(value);
        result = value;
      } else if (path.endsWith("/hosts"))
        result = [{ id: "host", name: "Tokyo", address: "host.example" }];
      // Inventory may already have advanced; edit the saved program's version,
      // not whatever version happens to be current in inventory.
      else if (path.endsWith("/core-instances"))
        result = [
          {
            ...instance,
            version: adapterId === "routeweaver/managed-xray" ? "26.10.31-rw1" : version,
          },
        ];
      else if (path.endsWith("/managed-endpoints")) result = [listener];
      else if (path.endsWith("/server-deployments")) result = [deployment];
      else if (path.endsWith("/server-deployments/deployment/reveal"))
        result = deployment;
      return new Response(JSON.stringify(result), {
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  clients.push(client);
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <ServerRoutesPage />
      </UIProviders>
    </QueryClientProvider>,
  );
  const user = userEvent.setup();
  await user.click(
    await screen.findByRole("button", {
      name: "编辑转发路径 Private service path",
    }),
  );
  const drawer = await screen.findByRole("region", {
    name: "编辑 Private service path",
  });
  await user.click(within(drawer).getByText("目标访问与直接出站"));
  const save = async () => {
    await user.click(within(drawer).getByRole("button", { name: "保存草稿" }));
    await waitFor(() => expect(saved).toHaveLength(1));
    return saved[0].ir.programs[0];
  };
  return { user, drawer, save };
}

it.each([
  ["routeweaver/managed-xray", "26.10.31-rw1", "vless"],
  ["routeweaver/managed-xray", "26.10.31-rw1", "trojan"],
  ["routeweaver/managed-sing-box", "1.14.4-rw1", "vless"],
])(
  "saves a bounded private destination exception for managed %s (%s) %s",
  async (adapter, version, protocol) => {
    const { user, drawer, save } = await openDestinationEditor(
      adapter,
      version,
      protocol,
    );
    await user.click(
      within(drawer).getByRole("combobox", {
        name: "Entry允许访问的内部网段",
      }),
    );
    await user.type(
      screen.getByRole("combobox", { name: "搜索选项" }),
      "127.0.0.1/32",
    );
    await user.click(screen.getByText("添加“127.0.0.1/32”"));
    await user.keyboard("{Escape}");
    const program = await save();
    expect(program.destinationPolicy).toEqual({ allowCidrs: ["127.0.0.1/32"] });
    expect(program.instance.version).toBe(version);
  },
);

it(
  "does not expose destination policy for an unsupported adapter target",
  async () => {
    const { drawer } = await openDestinationEditor("routeweaver/unknown", "1.0", "vless");
    expect(
      within(drawer).queryByRole("combobox", {
        name: "Entry允许访问的内部网段",
      }),
    ).toBeNull();
    expect(within(drawer).queryByText(/留空保留默认限制/)).toBeNull();
  },
);

it("saves Xray Freedom redirect and PROXY protocol settings on the selected listener", async () => {
  const { user, drawer, save } = await openDestinationEditor(
    "routeweaver/managed-xray",
    "26.10.31-rw1",
    "vless",
  );
  await user.type(
    within(drawer).getByRole("textbox", { name: "Entry直接出站改写目标地址" }),
    "127.0.0.1",
  );
  await user.type(
    within(drawer).getByRole("spinbutton", { name: "Entry直接出站改写目标端口" }),
    "8443",
  );
  const proxyVersion = within(drawer).getByRole("combobox", { name: "EntryPROXY protocol版本" });
  await user.click(proxyVersion);
  await user.click(await screen.findByRole("option", { name: "PROXY protocol v2" }));
  const program = await save();
  expect(program.xrayFreedom).toEqual({ redirectHost: "127.0.0.1", redirectPort: 8443, proxyProtocol: 2 });
});

it("saves Xray direct outbound domain resolution strategy on the selected listener", async () => {
  const { user, drawer, save } = await openDestinationEditor("routeweaver/managed-xray", "26.10.31-rw1", "vless");
  const strategy = within(drawer).getByRole("combobox", { name: "Entry直接出站域名解析策略" });
  await user.click(strategy);
  await user.click(await screen.findByRole("option", { name: /UseIPv4（仅 IPv4）/ }));
  expect((await save()).xrayFreedom).toEqual({ domainStrategy: "UseIPv4" });
});

it.each([
  ["routeweaver/managed-xray", "26.10.31-rw1"],
  ["routeweaver/managed-sing-box", "1.14.4-rw1"],
])(
  "removes the last explicit exception without a global allow for %s",
  async (adapter, version) => {
    const { user, drawer, save } = await openDestinationEditor(
      adapter,
      version,
      "vless",
      { allowCidrs: ["127.0.0.1/32"] },
    );
    await user.click(
      within(drawer).getByRole("button", { name: "移除 127.0.0.1/32" }),
    );
    const program = await save();
    expect(program.destinationPolicy).toBeUndefined();
    expect(program.instance.version).toBe(version);
  },
);
