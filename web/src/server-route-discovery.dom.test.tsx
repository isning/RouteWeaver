// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { cleanup, render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ServerRoutesPage } from "./ServerRoutes";
import { UIProviders } from "./ui-patterns/providers";
let client: QueryClient;
afterEach(() => { cleanup(); client?.clear(); vi.unstubAllGlobals(); });
it("combines draft status with trimmed search and restores the list without writes", async () => {
  const unexpected: string[] = [];
  const data: Record<string, unknown> = {
    "/api/hosts": [], "/api/core-instances": [], "/api/managed-endpoints": [], "/api/links": [],
    "/api/server-deployments": [
      { id: "saved", name: "日常路径", ir: { programs: [] }, diagnostics: [], updatedAt: "2026-11-16T00:00:00Z" },
      { id: "review", name: "待调整路径", ir: { programs: [] }, diagnostics: ["检查配置"], updatedAt: "2026-11-16T00:00:00Z" },
    ],
  };
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    if ((init?.method && init.method !== "GET") || !Object.hasOwn(data, url)) { unexpected.push(url); throw new Error("Unexpected request"); }
    return new Response(JSON.stringify(data[url]), { headers: { "Content-Type": "application/json" } });
  }));
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><UIProviders><ServerRoutesPage /></UIProviders></QueryClientProvider>);
  await screen.findByRole("button", { name: "日常路径" });
  const tools = screen.getByRole("search", { name: "查找转发路径" });
  await userEvent.click(within(tools).getByRole("button", { name: "需要调整" }));
  expect(screen.queryByRole("button", { name: "日常路径" })).toBeNull();
  const search = within(tools).getByRole("searchbox", { name: "搜索转发路径" });
  await userEvent.type(search, " 待调整 ");
  expect(screen.getByRole("button", { name: "待调整路径" })).toBeTruthy();
  await userEvent.type(search, "不存在");
  await userEvent.click(screen.getByRole("button", { name: "清除筛选" }));
  expect(screen.getByRole("button", { name: "日常路径" })).toBeTruthy();
  expect(document.activeElement).toBe(search);
  expect(unexpected).toEqual([]);
});

it("confirms a draft copy against its reviewed revision and opens the new draft for editing", async () => {
  const source = { id: "saved", name: "日常路径", revisionToken: "opened-version", status: "draft",
    ir: { id: "saved", schemaVersion: "1.0", topologyRevision: "original", programs: [] }, diagnostics: [],
    updatedAt: "2026-11-16T00:00:00Z" };
  const writes: unknown[] = [];
  let copy: typeof source | undefined;
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
      status, headers: { "Content-Type": "application/json" },
    });
    if (url === "/api/server-deployments/saved/copy" && init?.method === "POST") {
      const request = JSON.parse(String(init.body));
      writes.push(request);
      copy = { ...source, id: request.id, name: "日常路径 副本", revisionToken: "copy-version",
        ir: { ...source.ir, id: request.id, topologyRevision: request.id } };
      return json(copy, 201);
    }
    if (url === "/api/server-deployments") return json(copy ? [source, copy] : [source]);
    if (copy && url === `/api/server-deployments/${copy.id}/reveal`) return json(copy);
    if (["/api/hosts", "/api/core-instances", "/api/managed-endpoints", "/api/links"].includes(url)) return json([]);
    throw new Error(`Unexpected request: ${url}`);
  }));
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><UIProviders><ServerRoutesPage /></UIProviders></QueryClientProvider>);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "更多转发路径操作 日常路径" }));
  await user.click(await screen.findByRole("menuitem", { name: "复制为草稿" }));
  const confirmation = await screen.findByRole("alertdialog", { name: "复制「日常路径」？" });
  expect(within(confirmation).getByText(/应用副本会更新这些核心/)).toBeTruthy();
  expect(writes).toEqual([]);
  await user.click(within(confirmation).getByRole("button", { name: "复制为草稿" }));
  expect(await screen.findByRole("region", { name: "编辑 日常路径 副本" })).toBeTruthy();
  expect(writes).toEqual([{ id: expect.stringMatching(/^deployment_/), revisionToken: "opened-version" }]);
});

it("copies two listeners to one new core on a selected server with explicit ports", async () => {
  const instance = { id: "old-core", adapterId: "routeweaver/managed-xray", dnsUpstream: { address: "192.0.2.53", port: 5353, transport: "tcp" } };
  const source = { id: "saved", name: "双监听", revisionToken: "opened-version", status: "draft",
    updatedAt: "2026-11-16T00:00:00Z", diagnostics: [], ir: {
      id: "saved", schemaVersion: "1.0", topologyRevision: "original",
      programs: ["A", "B"].map(name => ({ instance,
        listener: { id: name, name, authentication: "principals", ...(name === "A" ? { fallbackPort: 8080, fallbacks: [{ path: "/health", port: 8081 }] } : {}), connection: { protocol: "vless", host: name === "A" ? "0.0.0.0" : "127.0.0.1", port: name === "A" ? 443 : 8080 } },
        principals: name === "A" ? [{ subjectId: "existing-user" }] : [],
        egress: name === "A" ? [{ protocol: "socks", host: "old.example.test", port: 1080 }] : [], rules: [], resources: [],
      })),
    },
  };
  const writes: unknown[] = [];
  let copied: typeof source | undefined;
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
      status, headers: { "Content-Type": "application/json" },
    });
    if (url === "/api/server-deployments/saved/copy" && init?.method === "POST") {
      const body = JSON.parse(String(init.body));
      writes.push(body);
      copied = { ...source, id: body.id, name: "双监听 副本", ir: { ...source.ir, programs: [] } };
      return json(copied, 201);
    }
    if (url === "/api/hosts") return json([
      { id: "target", name: "目标节点", address: "example.test" },
      { id: "replacement", name: "备用节点", address: "backup.example.test" },
    ]);
    if (url === "/api/server-deployments") return json(copied ? [source, copied] : [source]);
    if (copied && url === `/api/server-deployments/${copied.id}/reveal`) return json(copied);
    if (["/api/core-instances", "/api/managed-endpoints", "/api/links"].includes(url)) return json([]);
    throw new Error(`Unexpected request: ${url}`);
  }));
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><UIProviders><ServerRoutesPage /></UIProviders></QueryClientProvider>);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "更多转发路径操作 双监听" }));
  await user.click(await screen.findByRole("menuitem", { name: "复制到新核心" }));
  const dialog = within(await screen.findByRole("dialog", { name: "复制「双监听」到新核心" }));
  expect(dialog.getByText("副本的用户入口需要重新授权和签发")).toBeTruthy();
  await user.click(dialog.getByRole("combobox", { name: "目标服务器" }));
  await user.click(await screen.findByRole("option", { name: /目标节点/ }));
  const submit = dialog.getByRole("button", { name: "创建副本" });
  expect(submit).toHaveProperty("disabled", true);
  await user.type(dialog.getByLabelText("A的新端口"), "18080");
  await user.type(dialog.getByLabelText("B的新端口"), "18081");
  await user.clear(dialog.getByLabelText("B的监听 IP"));
  await user.type(dialog.getByLabelText("B的监听 IP"), "0.0.0.0");
  expect(dialog.getByLabelText("A 默认回落 地址")).toHaveProperty("value", "");
  expect(dialog.getByLabelText("A 默认回落 端口")).toHaveProperty("value", "18081");
  await user.clear(dialog.getByLabelText("B的监听 IP"));
  await user.type(dialog.getByLabelText("B的监听 IP"), "127.0.0.2");
  expect(dialog.getByLabelText("A 默认回落 地址")).toHaveProperty("value", "127.0.0.2");
  expect(dialog.getByLabelText("A 默认回落 端口")).toHaveProperty("value", "18081");
  expect(submit).toHaveProperty("disabled", true);
  const upstream = dialog.getByLabelText("A 出站 1 地址");
  expect(upstream).toHaveProperty("value", "old.example.test");
  await user.clear(upstream);
  await user.type(upstream, "new.example.test");
  const fallback = dialog.getByLabelText(/A 回落规则 1.*health 地址/);
  await user.clear(fallback);
  await user.type(fallback, "@new-health");
  expect(dialog.queryByLabelText(/A 回落规则 1.*health 端口/)).toBeNull();
  await user.click(dialog.getByRole("checkbox", { name: "已确认副本的转发目标" }));
  await user.clear(dialog.getByLabelText("B的新端口"));
  await user.type(dialog.getByLabelText("B的新端口"), "18091");
  expect(dialog.getByLabelText("A 默认回落 端口")).toHaveProperty("value", "18091");
  expect(submit).toHaveProperty("disabled", true);
  await user.click(dialog.getByRole("checkbox", { name: "已确认副本的转发目标" }));
  expect(submit).toHaveProperty("disabled", false);
  await user.click(dialog.getByRole("combobox", { name: "目标服务器" }));
  await user.click(await screen.findByRole("option", { name: /备用节点/ }));
  expect(submit).toHaveProperty("disabled", true);
  expect(upstream).toHaveProperty("value", "new.example.test");
  await user.click(dialog.getByRole("checkbox", { name: "已确认副本的转发目标" }));
  const dnsAddress = dialog.getByLabelText("目标 DNS 上游 IP");
  const dnsPort = dialog.getByLabelText("目标 DNS 上游端口");
  expect(dnsAddress).toHaveProperty("value", "192.0.2.53");
  expect(dnsPort).toHaveProperty("value", "5353");
  await user.clear(dnsAddress);
  expect(submit).toHaveProperty("disabled", true);
  const systemDNS = dialog.getByRole("checkbox", { name: "使用目标服务器的系统 DNS" });
  await user.click(systemDNS);
  expect(dialog.queryByLabelText("目标 DNS 上游 IP")).toBeNull();
  expect(submit).toHaveProperty("disabled", false);
  await user.click(systemDNS);
  await user.type(dialog.getByLabelText("目标 DNS 上游 IP"), "198.51.100.53");
  await user.clear(dialog.getByLabelText("目标 DNS 上游端口"));
  await user.type(dialog.getByLabelText("目标 DNS 上游端口"), "5453");
  await user.click(submit);
  expect(await screen.findByRole("region", { name: "编辑 双监听 副本" })).toBeTruthy();
  expect(writes).toEqual([{ id: expect.stringMatching(/^deployment_/), revisionToken: "opened-version",
    target: { hostId: "replacement", listenerPorts: { A: 18080, B: 18091 }, listenerAddresses: { B: "127.0.0.2" },
      dnsUpstream: { host: "198.51.100.53", port: 5453 },
      upstreams: { A: { egress: [{ host: "new.example.test", port: 1080 }], connectors: {},
        defaultFallback: { host: "127.0.0.2", port: 18091 }, fallbacks: [{ host: "@new-health", port: 0 }] } } },
  }]);
});

it("requires the target listener interface again after switching copy hosts", async () => {
  const instance = { id: "old-core", adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1", ntp: { server: "time.example.test", port: 10123, intervalSeconds: 60 } };
  const source = {
    id: "saved", name: "网卡绑定", revisionToken: "opened-version", status: "draft",
    updatedAt: "2026-11-16T00:00:00Z", diagnostics: [],
    ir: { id: "saved", schemaVersion: "1.0", topologyRevision: "original", programs: [{
      instance, listener: { id: "entry", name: "入口", authentication: "principals", listenInterface: "eth0",
        connection: { protocol: "vless", host: "192.0.2.10", port: 443 } },
      connectors: [{ id: "relay", bindInterface: "eth0", sourceAddress: "192.0.2.10",
        connection: { protocol: "socks", host: "192.0.2.50", port: 1080 } }],
      egress: [], rules: [], resources: [],
    }] },
  };
  const writes: unknown[] = [];
  let copied: typeof source | undefined;
  vi.stubGlobal("fetch", vi.fn(async (url: string, init?: RequestInit) => {
    const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), {
      status, headers: { "Content-Type": "application/json" },
    });
    if (url === "/api/server-deployments/saved/copy" && init?.method === "POST") {
      const body = JSON.parse(String(init.body));
      writes.push(body);
      copied = { ...source, id: body.id, name: "网卡绑定 副本", ir: { ...source.ir, programs: [] } };
      return json(copied, 201);
    }
    if (url === "/api/hosts") return json([
      { id: "target", name: "目标节点", address: "example.test" },
      { id: "replacement", name: "备用节点", address: "backup.example.test" },
    ]);
    if (url === "/api/server-deployments") return json(copied ? [source, copied] : [source]);
    if (copied && url === `/api/server-deployments/${copied.id}/reveal`) return json(copied);
    if (["/api/core-instances", "/api/managed-endpoints", "/api/links"].includes(url)) return json([]);
    throw new Error(`Unexpected request: ${url}`);
  }));
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><UIProviders><ServerRoutesPage /></UIProviders></QueryClientProvider>);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "更多转发路径操作 网卡绑定" }));
  await user.click(await screen.findByRole("menuitem", { name: "复制到新核心" }));
  const dialog = within(await screen.findByRole("dialog", { name: "复制「网卡绑定」到新核心" }));
  await user.click(dialog.getByRole("combobox", { name: "目标服务器" }));
  await user.click(await screen.findByRole("option", { name: /目标节点/ }));
  const submit = dialog.getByRole("button", { name: "创建副本" });
  const binding = dialog.getByLabelText("入口的目标网卡");
  const port = dialog.getByLabelText("入口的新端口");
  const address = dialog.getByLabelText("入口的监听 IP");
  await user.type(port, "18080");
  await user.clear(address);
  await user.type(address, "192.0.2.11");
  expect(submit).toHaveProperty("disabled", true);
  const outboundInterface = dialog.getByLabelText("入口 relay 目标拨号网卡");
  const sourceIP = dialog.getByLabelText("入口 relay 目标源 IP");
  const review = dialog.getByRole("checkbox", { name: "已确认副本的出站地址和端口" });
  await user.type(binding, "ens3");
  await user.type(outboundInterface, "ens3");
  await user.type(sourceIP, "192.0.2.12");
  await user.click(review);
  expect(submit).toHaveProperty("disabled", false);
  await user.click(dialog.getByRole("combobox", { name: "目标服务器" }));
  await user.click(await screen.findByRole("option", { name: /备用节点/ }));
  expect(binding).toHaveProperty("value", "");
  expect(outboundInterface).toHaveProperty("value", "");
  expect(sourceIP).toHaveProperty("value", "");
  expect(port).toHaveProperty("value", "18080");
  expect(address).toHaveProperty("value", "");
  expect(submit).toHaveProperty("disabled", true);
  expect(writes).toEqual([]);
  await user.type(address, "192.0.2.11");
  await user.type(binding, "ens5");
  await user.type(outboundInterface, "ens6");
  await user.type(sourceIP, "192.0.2.13");
  await user.click(review);
  const ntpAddress = dialog.getByLabelText("目标 NTP 上游地址");
  const ntpPort = dialog.getByLabelText("目标 NTP 上游端口");
  expect(ntpAddress).toHaveProperty("value", "time.example.test");
  expect(ntpPort).toHaveProperty("value", "10123");
  await user.clear(ntpAddress);
  await user.type(ntpAddress, "time-target.example.test");
  await user.clear(ntpPort);
  await user.click(dialog.getByRole("checkbox", { name: "使用目标服务器的系统时间" }));
  expect(dialog.queryByLabelText("目标 NTP 上游地址")).toBeNull();
  await user.click(submit);
  await screen.findByRole("region", { name: "编辑 网卡绑定 副本" });
  expect(writes).toEqual([{ id: expect.stringMatching(/^deployment_/), revisionToken: "opened-version",
    target: { hostId: "replacement", listenerPorts: { entry: 18080 },
      listenerAddresses: { entry: "192.0.2.11" }, listenerInterfaces: { entry: "ens5" },
      useSystemTime: true,
      upstreams: { entry: { egress: [], connectors: { relay: {
        host: "192.0.2.50", port: 1080, bindInterface: "ens6", sourceAddress: "192.0.2.13",
      } } } } },
  }]);
});
