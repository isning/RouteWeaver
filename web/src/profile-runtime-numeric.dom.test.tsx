// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { UIProviders } from "./ui-patterns/providers";
import {
  onlineManager,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import { ProfileEditor } from "./Profiles";
import { emptyProfile } from "./model";
import type { Output, Profile, RuleResource } from "./types";

const clients: QueryClient[] = [];
const json = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const missing = (location: { kind: string; id?: string }, ref = "removed") => ({
  code: "missing_action_reference",
  reference: { kind: "endpoint", id: ref },
  location,
});
beforeEach(() => {
  vi.stubEnv("NODE_ENV", "development");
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
  const original = window.getComputedStyle;
  vi.spyOn(window, "getComputedStyle").mockImplementation((element) =>
    original(element),
  );
});
afterEach(() => {
  cleanup();
  clients.splice(0).forEach((c) => c.clear());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
  onlineManager.setOnline(true);
});
function mount(
  profile: Profile,
  validation: unknown = missing({ kind: "default" }),
  options: {
    status?: number;
    detail?: string;
    preview?: () => Promise<Response>;
    entries?: () => Promise<Response>;
    input?: () => Promise<Response>;
    output?: Output;
    outputs?: Output[];
    resources?: RuleResource[];
    cachedEntries?: boolean;
    staleTime?: number;
  } = {},
) {
  const writes: { path: string; body: Profile }[] = [];
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: options.staleTime },
      mutations: { retry: false },
    },
  });
  clients.push(client);
  if (options.cachedEntries) client.setQueryData(["platform-entries"], []);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: unknown, init?: RequestInit) => {
      const path = String(url);
      if (path === "/api/me/platform-entries" && options.entries)
        return options.entries();
      if (path === "/api/me/collections/preview")
        return options.input
          ? options.input()
          : json({ endpoints: [], stages: [] });
      if (init?.method === "POST" || init?.method === "PUT") {
        const body = JSON.parse(String(init.body));
        writes.push({ path, body });
        if (path.endsWith("/preview"))
          return options.preview
            ? options.preview()
            : json(
                {
                  detail:
                    options.detail ||
                    "defaultAction: endpoint reference missing",
                  validation,
                },
                options.status || 400,
              );
        return json(body);
      }
      return json(
        path.endsWith("/outputs") && (options.outputs || options.output)
          ? options.outputs || [options.output]
          : path.endsWith("/sources") && profile.sourceIds?.length
            ? [
                {
                  id: profile.sourceIds[0],
                  name: "Source",
                  kind: "text",
                  enabled: true,
                  snapshot: { endpoints: [] },
                },
              ]
            : path.endsWith("/resources") && options.resources
              ? options.resources
              : [],
      );
    }),
  );
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <ProfileEditor
          initial={profile}
          isNew={false}
          output={options.output}
          onClose={() => {}}
        />
      </UIProviders>
    </QueryClientProvider>,
  );
  return { writes, client };
}
// Source-only reconstruction: runtime checks are UNRUN.
it.each(["-", "1e", "", "7890.0000000000000001", "65535.000000000000001", "1e999999"])(
  "retains runtime port intent %s across navigation and blocks stale requests until repaired",
  async (raw) => {
    const profile = { ...emptyProfile(), id: "numeric-profile", name: "Numeric profile" };
    const { writes } = mount(profile);
    const user = userEvent.setup();
    await user.click(screen.getByRole("tab", { name: "运行设置" }));
    const port = screen.getByRole("spinbutton", { name: "本地混合代理端口" });
    fireEvent.change(port, { target: { value: raw } });
    expect((port as HTMLInputElement).value).toBe(raw);
    expect(screen.getByRole("button", { name: "保存并检查" })).toBeTruthy();
    await user.click(screen.getByRole("tab", { name: "检查与预览" }));
    await user.click(screen.getByRole("button", { name: "预览配置" }));
    await waitFor(() => expect(document.activeElement).toBe(port));
    expect((port as HTMLInputElement).value).toBe(raw);
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await user.click(screen.getByRole("button", { name: "保存并检查" }));
    expect(writes).toEqual([]);
    fireEvent.change(port, { target: { value: "8.080e3" } });
    await user.click(screen.getByRole("button", { name: "保存草稿" }));
    await waitFor(() => expect(writes).toHaveLength(1));
    expect(writes[0].body.ir.runtime.mixedPort).toBe(8080);
  },
);

it("blocks an edited DNS decimal tail without changing other fields and keeps arrow correction", async () => {
  const profile = { ...emptyProfile(), id: "dns-numeric", name: "DNS numeric" };
  profile.ir.runtime.dns = { servers: [{ id: "dns", type: "udp", address: "1.1.1.1", port: 53 }], final: "dns" };
  const { writes } = mount(profile);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "运行设置" }));
  const port = screen.getByRole("spinbutton", { name: "DNS 端口 1" });
  fireEvent.change(port, { target: { value: "53.000000000000000001" } });
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  expect(writes).toEqual([]);
  expect((port as HTMLInputElement).value).toBe("53.000000000000000001");
  fireEvent.keyDown(port, { key: "ArrowUp" });
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].body.ir.runtime.dns?.servers[0].port).toBe(54);
});

it("does not reinterpret untouched zero and optional DNS ports", async () => {
  const profile = { ...emptyProfile(), id: "legacy-ports", name: "Legacy ports" };
  profile.ir.runtime.mixedPort = 0;
  profile.ir.runtime.dns = { servers: [{ id: "dns", type: "tls", address: "1.1.1.1" }], final: "dns" };
  const { writes } = mount(profile);
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].body.ir.runtime.mixedPort).toBe(0);
  expect(writes[0].body.ir.runtime.dns?.servers[0].port).toBeUndefined();
});

it("drops only the invalid DNS editor when its server is removed", async () => {
  const profile = { ...emptyProfile(), id: "remove-port", name: "Remove port" };
  profile.ir.runtime.dns = { servers: [
    { id: "bad", type: "udp", address: "1.1.1.1", port: 53 },
    { id: "retained", type: "tls", address: "8.8.8.8", port: 853 },
  ], final: "retained" };
  const { writes } = mount(profile);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "运行设置" }));
  fireEvent.change(screen.getByRole("spinbutton", { name: "DNS 端口 1" }), { target: { value: "1e" } });
  await user.click(screen.getByRole("button", { name: "删除 DNS 1" }));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].body.ir.runtime.dns?.servers).toEqual([
    { id: "retained", type: "tls", address: "8.8.8.8", port: 853 },
  ]);
});

it.each([7890, 8080])("discards old numeric edits only when JSON is explicitly applied, then saves port %s", async (mixedPort) => {
  const profile = { ...emptyProfile(), id: "replace-ports", name: "Replace ports" };
  profile.ir.runtime.dns = { servers: [{ id: "reused-dns", type: "udp", address: "1.1.1.1", port: 53 }], final: "reused-dns" };
  const { writes } = mount(profile);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "运行设置" }));
  fireEvent.change(screen.getByRole("spinbutton", { name: "本地混合代理端口" }), { target: { value: "1e" } });
  fireEvent.change(screen.getByRole("spinbutton", { name: "DNS 端口 1" }), { target: { value: "53.000000000000000001" } });
  await user.click(screen.getByRole("button", { name: "高级：配置意图与目标版本" }));
  await user.click(screen.getByRole("button", { name: "编辑配置意图 JSON" }));
  const replacement = structuredClone(profile.ir);
  replacement.runtime.mixedPort = mixedPort;
  replacement.runtime.dns!.servers[0].port = 853;
  fireEvent.change(screen.getByRole("textbox", { name: "配置意图 JSON 文本" }), { target: { value: JSON.stringify(replacement) } });
  await user.click(screen.getByRole("button", { name: "应用到草稿" }));
  await waitFor(() => expect(screen.queryByRole("textbox", { name: "配置意图 JSON 文本" })).toBeNull());
  expect((screen.getByRole("spinbutton", { name: "本地混合代理端口" }) as HTMLInputElement).value).toBe(String(mixedPort));
  expect((screen.getByRole("spinbutton", { name: "DNS 端口 1" }) as HTMLInputElement).value).toBe("853");
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].body.ir.runtime.mixedPort).toBe(mixedPort);
  expect(writes[0].body.ir.runtime.dns?.servers[0]).toEqual({ id: "reused-dns", type: "udp", address: "1.1.1.1", port: 853 });
});

it("saves a domain-specific DNS resolver rule from the runtime editor", async () => {
  const profile = { ...emptyProfile(), id: "dns-domain-rules", name: "DNS domain rules" };
  profile.ir.runtime.dns = {
    servers: [
      { id: "default-dns", type: "udp", address: "1.1.1.1" },
      { id: "private-dns", type: "udp", address: "192.0.2.53" },
    ],
    final: "default-dns",
  };
  const { writes } = mount(profile);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "运行设置" }));
  await user.click(screen.getByRole("button", { name: "添加规则" }));
  fireEvent.change(screen.getByRole("textbox", { name: "DNS 匹配域名 1" }), { target: { value: "corp.example" } });
  await user.click(screen.getByRole("combobox", { name: "DNS 规则解析器 1" }));
  await user.click(await screen.findByRole("option", { name: "192.0.2.53" }));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].body.ir.runtime.dns?.rules).toEqual([{ match: "domain-suffix", domain: "corp.example", server: "private-dns" }]);
});

it("saves a static A and AAAA DNS answer from the runtime editor", async () => {
  const profile = { ...emptyProfile(), id: "dns-static-answer", name: "Static DNS answer" };
  profile.target = { adapterId: "sing-box", version: "1.14.4" };
  profile.ir.runtime.dns = {
    servers: [{ id: "default-dns", type: "udp", address: "1.1.1.1" }],
    final: "default-dns",
  };
  const { writes } = mount(profile);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "运行设置" }));
  await user.click(screen.getByRole("button", { name: "添加规则" }));
  await user.click(screen.getByRole("combobox", { name: "DNS 处理方式 1" }));
  await user.click(await screen.findByRole("option", { name: "返回固定 IP" }));
  fireEvent.change(await screen.findByRole("textbox", { name: "DNS 匹配域名 1" }), { target: { value: "service.example" } });
  fireEvent.change(await screen.findByRole("textbox", { name: "DNS 固定 IP 1" }), { target: { value: "192.0.2.10, 2001:db8::10" } });
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].body.ir.runtime.dns?.rules).toEqual([
    { match: "domain", domain: "service.example", addresses: ["192.0.2.10", "2001:db8::10"] },
  ]);
});

it("saves a bounded DNS regex resolver rule for sing-box", async () => {
  const profile = { ...emptyProfile(), id: "dns-regex-rules", name: "DNS regex rules" };
  profile.target = { adapterId: "sing-box", version: "1.14.4" };
  profile.ir.runtime.dns = {
    servers: [
      { id: "default-dns", type: "udp", address: "1.1.1.1" },
      { id: "private-dns", type: "udp", address: "192.0.2.53" },
    ],
    final: "default-dns",
  };
  const { writes } = mount(profile);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "运行设置" }));
  await user.click(screen.getByRole("button", { name: "添加规则" }));
  await user.click(screen.getByRole("combobox", { name: "DNS 匹配方式 1" }));
  await user.click(await screen.findByRole("option", { name: "域名正则表达式（Xray / sing-box）" }));
  fireEvent.change(screen.getByRole("textbox", { name: "DNS 匹配域名 1" }), {
    target: { value: "^([a-z0-9-]+\\.)?internal\\.example$" },
  });
  await user.click(screen.getByRole("combobox", { name: "DNS 规则解析器 1" }));
  await user.click(await screen.findByRole("option", { name: "192.0.2.53" }));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].body.ir.runtime.dns?.rules).toEqual([
    { match: "domain-regex", domain: "^([a-z0-9-]+\\.)?internal\\.example$", server: "private-dns" },
  ]);
});

it("sets the proxy route used to download a remote rule file", async () => {
  const profile = { ...emptyProfile(), id: "rule-download-route", name: "Rule download route" };
  profile.target = { adapterId: "sing-box", version: "1.14.4" };
  profile.ir.endpoints = [{
    id: "route-proxy", name: "Rule proxy", ownerId: profile.ir.ownerId, origin: "imported",
    connection: { protocol: "socks", host: "192.0.2.20", port: 1080 },
  }];
  const resource: RuleResource = {
    id: "remote-rules", name: "Remote rules",
    updatePolicy: "follow", intervalSeconds: 3600,
    formats: [{
      revision: "1", digest: `sha256:${"0".repeat(64)}`,
      format: "sing-box-source", formatVersion: 5, location: "remote", url: "https://rules.example/rules.json",
    }],
  };
  profile.ir.resources = [{ ...resource }];
  const { writes } = mount(profile, undefined, { resources: [resource] });
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "分流规则" }));
  await user.click(screen.getByRole("combobox", { name: "Remote rules 下载连接" }));
  await user.click(await screen.findByRole("option", { name: "Rule proxy" }));
  await user.click(screen.getByText("下载连接设置"));
  await user.click(screen.getByRole("combobox", { name: "Remote rules 下载网络实现" }));
  await user.click(await screen.findByRole("option", { name: "Apple 系统原生实现" }));
  await user.click(screen.getByRole("combobox", { name: "Remote rules 下载 HTTP 版本" }));
  await user.click(await screen.findByRole("option", { name: "HTTP/3" }));
  await user.click(screen.getByRole("checkbox", { name: "Remote rules 自定义 TLS 设置" }));
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 下载 TLS ALPN" }), { target: { value: "h2, http/1.1" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 下载 TLS 证书路径" }), { target: { value: "/etc/routeweaver/rules-ca.pem" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 下载 TLS 证书公钥 pin" }), { target: { value: `${"A".repeat(43)}=` } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules TLS 客户端证书路径" }), { target: { value: "/etc/routeweaver/client.pem" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules TLS 客户端私钥路径" }), { target: { value: "/etc/routeweaver/client-key.pem" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 下载 ECH 公共配置" }), { target: { value: "AAX+DQABAQ==" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 下载 ECH 查询域名" }), { target: { value: "cover.example" } });
  await user.click(screen.getByRole("combobox", { name: "Remote rules 下载最低 TLS 版本" }));
  await user.click(await screen.findByRole("option", { name: "TLS 1.3" }));
  await user.click(screen.getByRole("button", { name: "添加请求头" }));
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 请求头名称 1" }), { target: { value: "Authorization" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 请求头值 1" }), { target: { value: "Bearer fixture-token" } });
  await user.click(screen.getByRole("button", { name: "添加请求头" }));
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 请求头名称 2" }), { target: { value: "X-Rule-Channel" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 请求头值 2" }), { target: { value: "stable\nmirror" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 下载绑定网卡" }), { target: { value: "eth0" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 下载网络命名空间" }), { target: { value: "/run/netns/rules" } });
  fireEvent.change(screen.getByRole("textbox", { name: "Remote rules 下载平台保护接口路径" }), { target: { value: "/run/client/protect.sock" } });
  fireEvent.change(screen.getByRole("spinbutton", { name: "Remote rules 下载连接超时" }), { target: { value: "12" } });
  fireEvent.change(screen.getByRole("spinbutton", { name: "Remote rules HTTP 单流接收窗口" }), { target: { value: "1048576" } });
  fireEvent.change(screen.getByRole("spinbutton", { name: "Remote rules QUIC 初始数据包大小" }), { target: { value: "1350" } });
  await user.click(screen.getByRole("checkbox", { name: "Remote rules 启用下载 TCP Fast Open" }));
  await user.click(screen.getByRole("checkbox", { name: "Remote rules 禁用 QUIC 路径 MTU 发现" }));
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].body.ir.resources[0].downloadVia).toEqual({ kind: "endpoint", ref: "route-proxy" });
  expect(writes[0].body.ir.resources[0].downloadHTTP).toEqual({
    engine: "apple",
    version: 3, bindInterface: "eth0", networkNamespace: "/run/netns/rules", protectPath: "/run/client/protect.sock", connectTimeoutSeconds: 12, tcpFastOpen: true,
    headers: { Authorization: ["Bearer fixture-token"], "X-Rule-Channel": ["stable", "mirror"] },
    tls: { serverName: "rules.example", alpn: ["h2", "http/1.1"], minVersion: "1.3", certificatePublicKeySha256: [`${"A".repeat(43)}=`], clientCertificatePath: "/etc/routeweaver/client.pem", clientKeyPath: "/etc/routeweaver/client-key.pem", ech: { config: "AAX+DQABAQ==", queryServerName: "cover.example" } },
    streamReceiveWindowBytes: 1048576, initialPacketSize: 1350, disablePathMtuDiscovery: true,
  });
});

it.each([
  { servers: [null], final: "reused-dns" },
  { servers: [{ id: "reused-dns", type: "udp", address: "1.1.1.1", port: 53 }], final: 17 },
  { servers: [{ id: "reused-dns", type: "udp", address: 17, port: 53 }], final: "reused-dns" },
])("preserves explicit malformed DNS replacement without a hidden numeric blocker", async (dns) => {
  const profile = { ...emptyProfile(), id: "replace-malformed-dns", name: "Malformed DNS replacement" };
  profile.ir.runtime.dns = { servers: [{ id: "reused-dns", type: "udp", address: "1.1.1.1", port: 53 }], final: "reused-dns" };
  const { writes } = mount(profile);
  const user = userEvent.setup();
  await user.click(screen.getByRole("tab", { name: "运行设置" }));
  fireEvent.change(screen.getByRole("spinbutton", { name: "本地混合代理端口" }), { target: { value: "1e" } });
  fireEvent.change(screen.getByRole("spinbutton", { name: "DNS 端口 1" }), { target: { value: "1e" } });
  await user.click(screen.getByRole("button", { name: "高级：配置意图与目标版本" }));
  await user.click(screen.getByRole("button", { name: "编辑配置意图 JSON" }));
  const replacement = { ...profile.ir, runtime: { ...profile.ir.runtime, dns } };
  fireEvent.change(screen.getByRole("textbox", { name: "配置意图 JSON 文本" }), { target: { value: JSON.stringify(replacement) } });
  await user.click(screen.getByRole("button", { name: "应用到草稿" }));
  await screen.findByText("DNS 结构无法读取");
  expect(screen.queryByRole("spinbutton", { name: "DNS 端口 1" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(1));
  expect(writes[0].body.ir.runtime.dns).toEqual(dns);
  expect(writes[0].body.ir.runtime.mixedPort).toBe(profile.ir.runtime.mixedPort);
  await user.click(screen.getByRole("button", { name: "修复 DNS JSON" }));
  const repairText = screen.getByRole("textbox", { name: "配置意图 JSON 文本" }) as HTMLTextAreaElement;
  expect(JSON.parse(repairText.value).runtime.dns).toEqual(dns);
  const repaired = structuredClone(profile.ir);
  repaired.runtime.mixedPort = 8080;
  repaired.runtime.dns!.servers[0].port = 853;
  fireEvent.change(repairText, { target: { value: JSON.stringify(repaired) } });
  await user.click(screen.getByRole("button", { name: "应用到草稿" }));
  await waitFor(() => expect(screen.queryByText("DNS 结构无法读取")).toBeNull());
  await user.click(screen.getByRole("button", { name: "保存草稿" }));
  await waitFor(() => expect(writes).toHaveLength(2));
  expect(writes[1].body.ir.runtime.mixedPort).toBe(8080);
  expect(writes[1].body.ir.runtime.dns?.servers[0].port).toBe(853);
});
