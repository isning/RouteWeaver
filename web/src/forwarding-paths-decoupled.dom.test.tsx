// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { UIProviders } from "./ui-patterns/providers";
import { ForwardingPathsPage } from "./ForwardingPaths";
import { CoreMaterializedOutboundsSection } from "./CoreOutboundsSection";
import type {
  AgentState,
  CoreInstance,
  ForwardingPathRecord,
  InstanceDeploymentPreview,
  InstanceDeploymentSummary,
} from "./types";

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
  clients.splice(0).forEach((c) => c.clear());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function renderWithProviders(ui: React.ReactNode) {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  clients.push(client);
  return render(
    <QueryClientProvider client={client}>
      <UIProviders>{ui}</UIProviders>
    </QueryClientProvider>,
  );
}

function jsonResponse(body: unknown, status = 200) {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

it("renders shared-core routes, hides debug details by default, and confirms apply inline without a separate page", async () => {
  const deployedPayloads: Record<string, unknown>[] = [];
  const paths: ForwardingPathRecord[] = [
    {
      id: "path-us-vless",
      revisionToken: "rev-1",
      name: "US 1 VLESS Reality",
      enabled: true,
      exposure: "public",
      publicHost: "us1.example.com",
      publicPort: 11443,
      hops: [
        {
          kind: "managed",
          endpointId: "ep-us-vless",
          serverId: "host-us",
          serverName: "US 1",
          instanceId: "core-us",
          instanceName: "US 1 Sing-Box",
          endpointName: "US 1 Reality",
          protocol: "vless",
          listenHost: "0.0.0.0",
          port: 11443,
          ruleCount: 0,
          connectorCount: 0,
          principalCount: 5,
        },
      ],
      instanceIds: ["core-us"],
      status: "effective",
      pendingChanges: false,
      principalCount: 5,
      pathRevision: "sha-vless",
      diagnostics: [],
    },
    {
      id: "path-de-us",
      revisionToken: "rev-2",
      name: "DE→US 1 Hysteria2",
      enabled: true,
      exposure: "public",
      publicHost: "de1.example.com",
      publicPort: 18443,
      hops: [
        {
          kind: "managed",
          endpointId: "ep-de-hy2",
          serverId: "host-de",
          serverName: "DE FRA 1",
          instanceId: "core-de",
          instanceName: "DE FRA 1 Sing-Box",
          endpointName: "FRA→US HY2",
          protocol: "hysteria2",
          listenHost: "0.0.0.0",
          port: 18443,
          ruleCount: 0,
          connectorCount: 1,
          principalCount: 3,
        },
        {
          kind: "managed",
          endpointId: "ep-us-relay",
          serverId: "host-us",
          serverName: "US 1",
          instanceId: "core-us",
          instanceName: "US 1 Sing-Box",
          endpointName: "US 1 Relay",
          protocol: "hysteria2",
          listenHost: "0.0.0.0",
          port: 24443,
          defaultAction: { kind: "forward", ref: "us-socks-exit" },
          ruleCount: 0,
          connectorCount: 0,
          principalCount: 3,
        },
      ],
      instanceIds: ["core-de", "core-us"],
      status: "pending",
      pendingChanges: true,
      principalCount: 3,
      pathRevision: "sha-de-us",
      diagnostics: [],
    },
  ];
  const summary: InstanceDeploymentSummary = {
    instanceId: "core-us",
    instanceName: "US 1 Sing-Box",
    hostId: "host-us",
    hostName: "US 1",
    hostAddress: "198.51.100.10",
    adapterId: "routeweaver/managed-sing-box",
    version: "1.14.4-rw1",
    deploymentId: "instdeploy_core-us",
    status: "pending",
    enrolled: true,
    paths: [
      {
        pathId: "path-us-vless",
        name: "US 1 VLESS Reality",
        exposure: "public",
        change: "unchanged",
        principalCount: 5,
      },
      {
        pathId: "path-de-us",
        name: "DE→US 1 Hysteria2",
        exposure: "public",
        change: "added",
        principalCount: 3,
      },
    ],
    listenerCount: 2,
    pendingPathCount: 1,
    diffCount: 1,
    diagnostics: [],
    fingerprint: "fp-core-us-v2",
  };
  const preview: InstanceDeploymentPreview = {
    ...summary,
    artifacts: [{ path: "config.json", content: '{"inbounds":[]}' }],
    diff: [{ path: "config.json", before: "{}", after: '{"inbounds":[]}' }],
    listeners: [
      {
        listenerId: "ep-us-vless",
        listenerName: "US 1 Reality",
        pathId: "path-us-vless",
        pathName: "US 1 VLESS Reality",
        protocol: "vless",
        listenHost: "0.0.0.0",
        port: 11443,
        principalCount: 5,
        ruleCount: 0,
        connectorCount: 0,
      },
    ],
    cohostedUnchangedPaths: [summary.paths[0]],
    pathRevisions: { "path-us-vless": "rev1", "path-de-us": "rev2" },
  };

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/forwarding-paths")) return jsonResponse(paths);
      if (url.endsWith("/api/instance-deployments")) return jsonResponse([summary]);
      if (url.endsWith("/api/instance-deployments/core-us/preview"))
        return jsonResponse(preview);
      if (url.endsWith("/api/instance-deployments/deploy") && init?.method === "POST") {
        deployedPayloads.push(JSON.parse(String(init.body)));
        return jsonResponse({
          operationId: "op-1",
          status: "publication-accepted",
          instances: [
            {
              instanceId: "core-us",
              generation: "4",
              operationId: "op-1",
              revisionId: "rev_abc",
            },
          ],
        });
      }
      if (url.endsWith("/api/hosts"))
        return jsonResponse([
          { id: "host-us", name: "US 1", address: "198.51.100.10" },
          { id: "host-de", name: "DE FRA 1", address: "198.51.100.20" },
        ]);
      if (url.endsWith("/api/nodes"))
        return jsonResponse([
          {
            id: "us-socks-exit",
            name: "US Residential SOCKS5",
            protocol: "socks",
            host: "198.51.100.77",
            port: 1080,
          },
        ]);
      if (url.endsWith("/api/core-instances"))
        return jsonResponse([
          {
            id: "core-us",
            name: "US 1 Sing-Box",
            hostId: "host-us",
            adapterId: "routeweaver/managed-sing-box",
            version: "1.14.4-rw1",
          },
          {
            id: "core-de",
            name: "DE FRA 1 Sing-Box",
            hostId: "host-de",
            adapterId: "routeweaver/managed-sing-box",
            version: "1.14.4-rw1",
          },
        ]);
      if (url.endsWith("/api/managed-endpoints"))
        return jsonResponse([
          {
            id: "ep-us-vless",
            name: "US 1 Reality",
            instanceId: "core-us",
            authentication: "principals",
            connection: { protocol: "vless", host: "0.0.0.0", port: 11443 },
          },
          {
            id: "ep-de-hy2",
            name: "FRA→US HY2",
            instanceId: "core-de",
            authentication: "principals",
            connection: { protocol: "hysteria2", host: "0.0.0.0", port: 18443 },
          },
          {
            id: "ep-us-relay",
            name: "US 1 Relay",
            instanceId: "core-us",
            authentication: "principals",
            connection: { protocol: "hysteria2", host: "0.0.0.0", port: 24443 },
          },
        ]);
      if (url.endsWith("/api/links") || url.endsWith("/api/server-deployments"))
        return jsonResponse([]);
      return jsonResponse({});
    }),
  );

  const user = userEvent.setup();
  renderWithProviders(<ForwardingPathsPage />);

  expect(
    await screen.findByText("US 1 VLESS Reality", { selector: ".font-medium" }),
  ).toBeTruthy();
  expect(
    screen.getByText("DE→US 1 Hysteria2", { selector: ".font-medium" }),
  ).toBeTruthy();
  expect(
    screen.getByRole("group", { name: "US 1 VLESS Reality 的操作" }),
  ).toBeTruthy();
  expect(screen.getByText("US Residential SOCKS5")).toBeTruthy();
  expect(screen.getByText("1 个核心实例有待应用的线路变更")).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "立即确认应用" }));
  expect(await screen.findByText("共享核心实例影响范围")).toBeTruthy();
  expect(
    screen.getByText(/以下未变更的线路共享同一核心进程.*US 1 VLESS Reality/),
  ).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "确认应用至 1 个核心" }));
  await waitFor(() => expect(deployedPayloads).toHaveLength(1));
  expect(deployedPayloads[0].expectedFingerprints).toEqual({
    "core-us": "fp-core-us-v2",
  });
  expect(await screen.findByText("配置已下发：0 个核心实例已同步，1 个仍在同步中")).toBeTruthy();
  await user.click(screen.getAllByRole("button", { name: "关闭" })[0]);

  // Open edit page for DE->US chained route: auto-transit caption, exit outbound selector, debug collapsed.
  const editButtons = screen.getAllByRole("button", { name: "编辑" });
  await user.click(editButtons[1]);
  expect(await screen.findByText("编辑线路：DE→US 1 Hysteria2")).toBeTruthy();
  expect(
    screen.getByText("↓ 中转出站将自动配置并指向下一跳所选接入入口"),
  ).toBeTruthy();
  expect(screen.getByRole("button", { name: "新增外部出站目标" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "保存并应用" })).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "查看底层详情（调试用）" }));
  expect(await screen.findByText("sha-de-us")).toBeTruthy();
});

it("displays read-only materialized outbounds from instance state and saves host-bound direct outbound policy", async () => {
  const savedCores: CoreInstance[] = [];
  const xrayCore: CoreInstance = {
    id: "core-xray-1",
    name: "DE Xray Core",
    hostId: "host-de",
    adapterId: "routeweaver/managed-xray",
    version: "26.10.31-rw1",
  };
  const agentState: AgentState = {
    instanceId: "core-xray-1",
    phase: "observed_conformant",
    materializedListeners: [
      {
        listenerId: "ep-de-hy2",
        listenerName: "FRA Entry",
        pathId: "path-de-us",
        pathName: "DE→US 1 Hysteria2",
        protocol: "vless",
        listenHost: "0.0.0.0",
        port: 18443,
        principalCount: 3,
        ruleCount: 1,
        connectorCount: 1,
        defaultActionKind: "forward",
        defaultActionRef: "hop_ep-us-relay",
        defaultActionLabel: "自动中转 → US 1 Relay",
      },
    ],
    materializedOutbounds: [
      {
        id: "hop_ep-us-relay",
        name: "中转 → US 1 Relay",
        kind: "transit",
        protocol: "vless",
        address: "198.51.100.10:24443",
        sourcePathId: "path-de-us",
        sourcePathName: "DE→US 1 Hysteria2",
      },
    ],
  };

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/agent/instances/core-xray-1/state")) {
        return jsonResponse(agentState);
      }
      if (url.endsWith("/api/core-instances/core-xray-1") && init?.method === "PUT") {
        const body = JSON.parse(String(init.body)) as CoreInstance;
        savedCores.push(body);
        return jsonResponse(body);
      }
      return jsonResponse({});
    }),
  );

  const user = userEvent.setup();
  renderWithProviders(<CoreMaterializedOutboundsSection instance={xrayCore} />);

  expect(await screen.findByText("FRA Entry")).toBeTruthy();
  expect(screen.getByText("自动中转 → US 1 Relay")).toBeTruthy();
  expect(screen.getByText("来源线路：DE→US 1 Hysteria2")).toBeTruthy();
  expect(screen.getByText("中转 → US 1 Relay")).toBeTruthy();
  expect(screen.getByText("链式自动中转")).toBeTruthy();

  await user.click(
    screen.getByRole("button", {
      name: /本机直连出站策略/,
    }),
  );
  await user.type(screen.getByLabelText(/允许直连访问的私有 CIDR/), "10.0.0.0/8");
  await user.type(screen.getByLabelText("出站绑定网卡"), "eth0");
  await user.type(screen.getByLabelText("路由标记（fwmark）"), "255");
  await user.type(screen.getByLabelText("本机出站源 IP"), "203.0.113.10");

  await user.click(screen.getByRole("button", { name: "保存直连策略" }));
  await waitFor(() => expect(savedCores).toHaveLength(1));
  expect(savedCores[0]).toMatchObject({
    id: "core-xray-1",
    destinationPolicy: { allowCidrs: ["10.0.0.0/8"] },
    directOutbound: {
      bindInterface: "eth0",
      routingMark: 255,
      sourceAddress: "203.0.113.10",
    },
  });
});

it("allows selecting principals listeners already used by other routes while blocking non-principals sharing", async () => {
  const existingPaths: ForwardingPathRecord[] = [
    {
      id: "path-1",
      revisionToken: "rev-1",
      name: "US Direct A",
      enabled: true,
      exposure: "public",
      publicHost: "us1.example.com",
      publicPort: 11443,
      hops: [
        {
          kind: "managed",
          endpointId: "ep-shared-principals",
          serverId: "host-us",
          serverName: "US 1",
          instanceId: "core-us",
          instanceName: "US 1 Sing-Box",
          endpointName: "US Shared VLESS",
          protocol: "vless",
          listenHost: "0.0.0.0",
          port: 11443,
          authentication: "principals",
          ruleCount: 0,
          connectorCount: 0,
          principalCount: 2,
        },
      ],
      instanceIds: ["core-us"],
      status: "effective",
      pendingChanges: false,
      principalCount: 2,
      diagnostics: [],
    },
    {
      id: "path-2",
      revisionToken: "rev-2",
      name: "US Internal Exclusive",
      enabled: true,
      exposure: "internal",
      hops: [
        {
          kind: "managed",
          endpointId: "ep-exclusive-socks",
          serverId: "host-us",
          serverName: "US 1",
          instanceId: "core-us",
          instanceName: "US 1 Sing-Box",
          endpointName: "US Exclusive SOCKS",
          protocol: "socks",
          listenHost: "127.0.0.1",
          port: 11080,
          ruleCount: 0,
          connectorCount: 0,
          principalCount: 0,
        },
      ],
      instanceIds: ["core-us"],
      status: "effective",
      pendingChanges: false,
      principalCount: 0,
      diagnostics: [],
    },
  ];

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL) => {
      const url = String(input);
      if (url.endsWith("/api/forwarding-paths")) return jsonResponse(existingPaths);
      if (url.endsWith("/api/instance-deployments")) return jsonResponse([]);
      if (url.endsWith("/api/hosts"))
        return jsonResponse([{ id: "host-us", name: "US 1", address: "198.51.100.10" }]);
      if (url.endsWith("/api/core-instances"))
        return jsonResponse([
          {
            id: "core-us",
            name: "US 1 Sing-Box",
            hostId: "host-us",
            adapterId: "routeweaver/managed-sing-box",
            version: "1.14.4-rw1",
          },
        ]);
      if (url.endsWith("/api/managed-endpoints"))
        return jsonResponse([
          {
            id: "ep-shared-principals",
            name: "US Shared VLESS",
            instanceId: "core-us",
            authentication: "principals",
            connection: { protocol: "vless", host: "0.0.0.0", port: 11443 },
          },
          {
            id: "ep-exclusive-socks",
            name: "US Exclusive SOCKS",
            instanceId: "core-us",
            connection: { protocol: "socks", host: "127.0.0.1", port: 11080 },
          },
        ]);
      return jsonResponse([]);
    }),
  );

  const user = userEvent.setup();
  renderWithProviders(<ForwardingPathsPage />);

  await user.click(await screen.findByRole("button", { name: "新建线路" }));
  await user.click(screen.getByRole("combobox", { name: "入口端点服务器" }));
  await user.click(await screen.findByRole("option", { name: "US 1" }));

  await user.click(screen.getByRole("combobox", { name: "入口端点端点" }));
  const sharedOpt = await screen.findByRole("option", { name: /US Shared VLESS/ });
  const exclusiveOpt = screen.getByRole("option", { name: /US Exclusive SOCKS/ });

  expect(sharedOpt.textContent).toContain("已关联 1 条线路");
  expect(sharedOpt.textContent).not.toContain("可共享端口");
  expect(sharedOpt.getAttribute("aria-disabled")).not.toBe("true");
  expect(exclusiveOpt.getAttribute("aria-disabled")).toBe("true");

  await user.click(sharedOpt);
  expect(screen.queryByLabelText("对外端口")).toBeNull();
  expect(screen.queryByLabelText("对外连接地址（域名或 IP）")).toBeNull();
  expect(
    screen.getByText("对外接入入口：默认直连 (198.51.100.10:11443)"),
  ).toBeTruthy();
});

it("selects (endpointId, ingressId) 2-tuples on both entry and transit hops without manual publicHost/publicPort inputs", async () => {
  const savedPayloads: Record<string, unknown>[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/forwarding-paths") && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as Record<string, unknown>;
        savedPayloads.push(body);
        return jsonResponse({
          id: body.id,
          name: body.name,
          enabled: true,
          exposure: "public",
          publicHost: "de-cdn.example.com",
          publicPort: 443,
          hops: [],
          instanceIds: ["core-de", "core-us"],
          status: "pending",
          pendingChanges: true,
          principalCount: 0,
          diagnostics: [],
        });
      }
      if (url.endsWith("/api/forwarding-paths")) return jsonResponse([]);
      if (url.endsWith("/api/instance-deployments")) return jsonResponse([]);
      if (url.endsWith("/api/hosts"))
        return jsonResponse([
          { id: "host-de", name: "DE FRA 1", address: "203.0.113.20" },
          { id: "host-us", name: "US 1", address: "198.51.100.10" },
        ]);
      if (url.endsWith("/api/core-instances"))
        return jsonResponse([
          {
            id: "core-de",
            name: "DE Sing-Box",
            hostId: "host-de",
            adapterId: "routeweaver/managed-sing-box",
            version: "1.14.4-rw1",
          },
          {
            id: "core-us",
            name: "US Sing-Box",
            hostId: "host-us",
            adapterId: "routeweaver/managed-sing-box",
            version: "1.14.4-rw1",
          },
        ]);
      if (url.endsWith("/api/managed-endpoints"))
        return jsonResponse([
          {
            id: "ep-de-ws",
            name: "DE WS Entry",
            instanceId: "core-de",
            authentication: "principals",
            connection: { protocol: "vless", host: "0.0.0.0", port: 18443 },
            ingresses: [
              {
                id: "de-cf-cdn",
                name: "DE Cloudflare",
                host: "de-cdn.example.com",
                port: 443,
                tlsMode: "edge",
              },
            ],
          },
          {
            id: "ep-us-ws",
            name: "US WS Relay",
            instanceId: "core-us",
            authentication: "principals",
            connection: { protocol: "vless", host: "127.0.0.1", port: 18080 },
            ingresses: [
              {
                id: "us-cdn-a",
                name: "US CDN A",
                host: "us-a.example.com",
                port: 443,
                tlsMode: "edge",
              },
              {
                id: "us-cdn-b",
                name: "US CDN B",
                host: "us-b.example.com",
                port: 2053,
                tlsMode: "edge",
              },
            ],
          },
        ]);
      return jsonResponse([]);
    }),
  );

  const user = userEvent.setup();
  renderWithProviders(<ForwardingPathsPage />);

  await user.click(await screen.findByRole("button", { name: "新建线路" }));
  await user.type(screen.getByLabelText("线路名称"), "DE CDN -> US CDN B");

  // Hop 0: ep-de-ws has default direct + de-cf-cdn -> renders 接入入口 selector
  await user.click(screen.getByRole("combobox", { name: "入口端点服务器" }));
  await user.click(await screen.findByRole("option", { name: "DE FRA 1" }));
  await user.click(screen.getByRole("combobox", { name: "入口端点端点" }));
  await user.click(await screen.findByRole("option", { name: /DE WS Entry/ }));

  const entryIngressCombo = await screen.findByRole("combobox", {
    name: "入口端点接入入口",
  });
  await user.click(entryIngressCombo);
  await user.click(
    await screen.findByRole("option", { name: /DE Cloudflare/ }),
  );

  // Add Hop 1: ep-us-ws (loopback 127.0.0.1 on remote server -> suppresses default, exposes us-cdn-a & us-cdn-b)
  await user.click(screen.getByRole("button", { name: "添加中转跳" }));
  await user.click(
    screen.getByRole("combobox", { name: "出口端点（第 2 跳）服务器" }),
  );
  await user.click(await screen.findByRole("option", { name: "US 1" }));
  await user.click(
    screen.getByRole("combobox", { name: "出口端点（第 2 跳）端点" }),
  );
  await user.click(await screen.findByRole("option", { name: /US WS Relay/ }));

  const exitIngressCombo = await screen.findByRole("combobox", {
    name: "出口端点（第 2 跳）接入入口",
  });
  await user.click(exitIngressCombo);
  await user.click(await screen.findByRole("option", { name: /US CDN B/ }));

  await user.click(screen.getByRole("button", { name: "仅保存" }));
  await waitFor(() => expect(savedPayloads).toHaveLength(1));
  expect(savedPayloads[0]).not.toHaveProperty("publicHost");
  expect(savedPayloads[0]).not.toHaveProperty("publicPort");
  expect(savedPayloads[0].hops).toEqual([
    { kind: "managed", endpointId: "ep-de-ws", ingressId: "de-cf-cdn" },
    {
      kind: "managed",
      endpointId: "ep-us-ws",
      ingressId: "us-cdn-b",
      defaultAction: { kind: "direct" },
    },
  ]);
});

it("renders multiple materialized bindings sharing the same listener without key collisions", async () => {
  const core: CoreInstance = {
    id: "core-de-1",
    name: "DE Sing-Box",
    hostId: "host-de",
    adapterId: "routeweaver/managed-sing-box",
    version: "1.14.4-rw1",
  };
  const agentState: AgentState = {
    instanceId: "core-de-1",
    phase: "observed_conformant",
    materializedListeners: [
      {
        listenerId: "ep-de-shared",
        listenerName: "DE Shared VLESS",
        pathId: "path-de-direct",
        pathName: "DE Direct",
        protocol: "vless",
        listenHost: "0.0.0.0",
        port: 443,
        principalCount: 4,
        ruleCount: 1,
        connectorCount: 1,
        defaultActionKind: "direct",
        defaultActionLabel: "直连",
      },
      {
        listenerId: "ep-de-shared",
        listenerName: "DE Shared VLESS",
        pathId: "path-de-us",
        pathName: "DE→US Transit",
        protocol: "vless",
        listenHost: "0.0.0.0",
        port: 443,
        principalCount: 2,
        ruleCount: 0,
        connectorCount: 1,
        defaultActionKind: "forward",
        defaultActionRef: "hop_ep-us",
        defaultActionLabel: "自动中转 → US Relay",
      },
    ],
    materializedOutbounds: [],
  };

  vi.stubGlobal(
    "fetch",
    vi.fn(async () => jsonResponse(agentState)),
  );

  renderWithProviders(<CoreMaterializedOutboundsSection instance={core} />);
  expect(await screen.findByText("来源线路：DE Direct")).toBeTruthy();
  expect(screen.getByText("来源线路：DE→US Transit")).toBeTruthy();
  expect(screen.getByText("4 用户")).toBeTruthy();
  expect(screen.getByText("2 用户")).toBeTruthy();
});

it("preserves complex exit rules and non-standard defaultAction across edits while rejecting incomplete hops", async () => {
  const savedPayloads: Record<string, unknown>[] = [];
  const usHost = { id: "host-us", name: "US 1", address: "198.51.100.10" };
  const usCore = {
    id: "core-us",
    name: "US Shared Core",
    hostId: "host-us",
    adapterId: "routeweaver/managed-sing-box",
    version: "1.13.8-rw1",
  };
  const complexPath: ForwardingPathRecord = {
    id: "path-complex",
    name: "Complex Exit Route",
    enabled: true,
    exposure: "public",
    hops: [
      {
        kind: "managed",
        endpointId: "ep-us-vless",
        endpointName: "US 1 Reality",
        serverName: "US 1",
        protocol: "vless",
        defaultAction: { kind: "balancer", ref: "bal-streaming" },
        connectorCount: 2,
        principalCount: 0,
        ruleCount: 2,
        rules: [
          {
            id: "r-nested",
            match: {
              op: "and",
              children: [
                { op: "domain-suffix", value: "netflix.com" },
                { op: "network", value: "tcp" },
              ],
            },
            action: { kind: "forward", ref: "node-us-res" },
          },
          {
            id: "r-simple",
            match: { op: "domain-suffix", value: "openai.com" },
            action: { kind: "direct" },
          },
        ],
      },
    ],
    instanceIds: ["core-us"],
    status: "effective",
    pendingChanges: false,
    principalCount: 1,
    diagnostics: [],
  };

  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      if (url.endsWith("/api/forwarding-paths") && (!init?.method || init.method === "GET")) {
        return jsonResponse([complexPath]);
      }
      if (url.endsWith("/api/forwarding-paths/path-complex") && init?.method === "PUT") {
        const body = JSON.parse(String(init.body));
        savedPayloads.push(body);
        return jsonResponse({ ...complexPath, name: body.name });
      }
      if (url.endsWith("/api/hosts")) return jsonResponse([usHost]);
      if (url.endsWith("/api/core-instances")) return jsonResponse([usCore]);
      if (url.endsWith("/api/managed-endpoints"))
        return jsonResponse([
          {
            id: "ep-us-vless",
            name: "US 1 Reality",
            instanceId: "core-us",
            authentication: "principals",
            connection: { protocol: "vless", host: "0.0.0.0", port: 443 },
          },
        ]);
      if (url.endsWith("/api/instance-deployments")) return jsonResponse([]);
      if (url.endsWith("/api/nodes")) return jsonResponse([]);
      return jsonResponse([]);
    }),
  );

  const user = userEvent.setup();
  renderWithProviders(<ForwardingPathsPage />);
  await screen.findByText("Complex Exit Route", { selector: ".font-medium" });
  await user.click(screen.getByRole("button", { name: "编辑" }));
  expect(await screen.findByText("编辑线路：Complex Exit Route")).toBeTruthy();

  // Adding a blank transit hop must reject rather than silently dropping the hop.
  await user.click(screen.getByRole("button", { name: "添加中转跳" }));
  await user.click(screen.getByRole("button", { name: "仅保存" }));
  expect(
    await screen.findByText("请为每一跳选择监听端点，或移除空白跳。"),
  ).toBeTruthy();
  expect(savedPayloads).toHaveLength(0);

  // Remove the blank hop, rename, and save: preserved balancer defaultAction and nested rule remain intact in order.
  await user.click(screen.getByRole("button", { name: "移除第 2 跳" }));
  const nameInput = screen.getByLabelText("线路名称");
  await user.clear(nameInput);
  await user.type(nameInput, "Complex Exit Route v2");
  await user.click(screen.getByRole("button", { name: "仅保存" }));

  await waitFor(() => expect(savedPayloads).toHaveLength(1));
  const savedHops = savedPayloads[0].hops as Array<{
    defaultAction?: unknown;
    rules?: unknown[];
  }>;
  expect(savedHops).toHaveLength(1);
  expect(savedHops[0].defaultAction).toEqual({
    kind: "balancer",
    ref: "bal-streaming",
  });
  expect(savedHops[0].rules).toEqual([
    complexPath.hops[0].rules![0],
    {
      id: "r-simple",
      match: { op: "domain-suffix", value: "openai.com" },
      action: { kind: "direct" },
    },
  ]);
});
