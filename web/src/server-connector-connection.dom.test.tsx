// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { UIProviders } from "./ui-patterns/providers";
import { ServerConnectorConnectionDialog } from "./ServerConnectorConnectionDialog";
import type { ServerProgram } from "./types";
beforeEach(() => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  Object.defineProperty(window, "matchMedia", { configurable: true, value: () => ({ matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} }) });
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
function fixture(): ServerProgram {
  return { instance: { id: "core", hostId: "host", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" }, listener: { id: "entry", name: "Entry", instanceId: "core", connection: { protocol: "socks", host: "0.0.0.0", port: 1080 } }, egress: [], rules: [], resources: [], defaultAction: { kind: "forward", ref: "exit" }, connectors: [{ id: "exit", connection: { protocol: "socks", host: "exit.example", port: 1080, username: "fixture", password: "synthetic-private-value" } }] };
}
it("keeps invalid raw port for correction and applies to the same connector without modifying identity or password", async () => {
  const user = userEvent.setup();
  const program = fixture();
  const apply = vi.fn((_program: ServerProgram) => true), close = vi.fn(), editing = vi.fn();
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={close} onEditingChange={editing} /></UIProviders>);
  expect(editing).toHaveBeenCalledWith(true);
  const port = screen.getByRole("spinbutton", { name: "端口" });
  await user.clear(port);
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  expect(apply).not.toHaveBeenCalled();
  await user.type(port, "8443");
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledTimes(1));
  const next = apply.mock.calls[0][0] as ServerProgram;
  expect(next.connectors![0]).toEqual({ id: "exit", connection: { ...program.connectors![0].connection, port: 8443 } });
  expect(program.connectors![0].connection.port).toBe(1080);
  expect(document.body.textContent).not.toContain("synthetic-private-value");
  expect(close).toHaveBeenCalledTimes(1);
});
it("saves a Linux routing mark on a direct Xray connector", async () => {
  const user = userEvent.setup();
  const program = fixture();
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.type(screen.getByRole("spinbutton", { name: "Linux 路由标记" }), "42");
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors![0].routingMark).toBe(42);
});
it("saves Multipath TCP on a direct sing-box connector", async () => {
  const user = userEvent.setup();
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.click(screen.getByRole("button", { name: "TCP 拨号设置" }));
  await user.click(screen.getByRole("switch", { name: "Multipath TCP" }));
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors![0].tcpMultiPath).toBe(true);
});
it("does not offer a generic routing mark for protocol-specific OpenVPN dialing", () => {
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  program.connectors![0] = {
    id: "exit",
    connection: { protocol: "openvpn", host: "vpn.example", port: 1194 },
    openVpn: { mode: "tls", network: "udp" },
  };
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={vi.fn(() => true)} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  expect(screen.queryByRole("spinbutton", { name: "Linux 路由标记" })).toBeNull();
});
it("edits an OpenVPN client endpoint, alternate servers, upstream, and pushed DNS", async () => {
  const user = userEvent.setup();
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  program.connectors![0] = {
    id: "exit",
    via: "relay",
    connection: { protocol: "openvpn", host: "vpn.example", port: 1194, username: "demo", password: "synthetic-only" },
    openVpn: { mode: "tls", network: "udp", tls: { peerFingerprint: ["a".repeat(64)] } },
  };
  const apply = vi.fn((_program: ServerProgram) => true);
  program.connectors!.push({ id: "relay", connection: { protocol: "socks", host: "relay.example", port: 1080 } });
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.click(screen.getByRole("button", { name: "高级网络选项" }));
  await user.type(screen.getByRole("textbox", { name: "备用服务器" }), "backup.example 1195 tcp");
  await user.click(screen.getByRole("switch", { name: "随机选择备用服务器" }));
  await user.click(screen.getByRole("switch", { name: "接收 VPN 推送的 DNS" }));
  await user.click(screen.getByRole("switch", { name: "作为核心默认 DNS" }));
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  const next = apply.mock.calls[0][0] as ServerProgram;
  expect(next.connectors![0].connection).toEqual(program.connectors![0].connection);
  expect(next.connectors![0].via).toBe("relay");
  expect(next.connectors![0].openVpn?.servers).toEqual([{ server: "backup.example", serverPort: 1195, network: "tcp" }]);
  expect(next.connectors![0].openVpn?.remoteRandom).toBe(true);
  expect(next.connectors![0].openVpn?.tls?.peerFingerprint).toEqual(["a".repeat(64)]);
  expect(next.connectors![0].openVpnDns).toEqual({ enabled: true, useAsDefault: true, acceptDefaultResolvers: true, acceptSearchDomain: true });
});
it("creates an OpenConnect endpoint and keeps its address, authentication and TLS settings together", async () => {
  const user = userEvent.setup();
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  program.connectors![0] = { id: "exit", connection: { protocol: "openconnect", host: "", port: 443 }, openConnect: { server: "", flavor: "anyconnect" } };
  const apply = vi.fn((_next: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} isNew /></UIProviders>);
  await user.type(screen.getByRole("textbox", { name: "VPN 服务器地址" }), "https://vpn.example/remote");
  await user.type(screen.getByRole("textbox", { name: "用户名" }), "alice");
  await user.type(screen.getByLabelText("密码"), "fixture-password");
  await user.type(screen.getByRole("textbox", { name: "服务器名称" }), "gateway.example");
  await user.click(screen.getByRole("button", { name: "更多连接参数" }));
  await user.click(screen.getByRole("combobox", { name: "网络策略" }));
  await user.click(screen.getByRole("option", { name: "hybrid" }));
  await user.click(screen.getByRole("checkbox", { name: "首选网络 wifi" }));
  await user.type(screen.getByRole("textbox", { name: "DNS 服务器标签" }), "rw-system-dns");
  await user.type(screen.getByRole("textbox", { name: "查询超时" }), "1s");
  await user.type(screen.getByRole("spinbutton", { name: "连接超时（秒）" }), "20");
  await user.click(screen.getByRole("switch", { name: "启用 Multipath TCP" }));
  await user.type(screen.getByRole("textbox", { name: "移动客户端系统版本" }), "17.0");
  await user.type(screen.getByRole("textbox", { name: "移动设备型号" }), "iPhone");
  await user.type(screen.getByRole("textbox", { name: "移动设备标识" }), "device-fixture");
  await user.type(screen.getByRole("textbox", { name: "Fortinet 主机检查结果" }), "0100,10.0.19042");
  await user.type(screen.getByRole("textbox", { name: "重新连接超时" }), "5m");
  await user.click(screen.getByRole("switch", { name: "创建系统隧道接口" }));
  await user.type(screen.getByRole("textbox", { name: "系统接口名称" }), "rw-oc-vpn");
  await user.click(screen.getByRole("button", { name: "添加认证字段" }));
  await user.type(screen.getByRole("textbox", { name: "认证字段 1 提交键" }), "otp");
  await user.type(screen.getByLabelText("认证字段 1 值"), "123456");
  await user.click(screen.getByRole("button", { name: "添加到草稿" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  const connector = apply.mock.calls[0][0].connectors![0];
  expect(connector.connection).toEqual({ protocol: "openconnect", host: "vpn.example", port: 443 });
  expect(connector).toMatchObject({ connectTimeoutSeconds: 20, tcpMultiPath: true });
  expect(connector.openConnect).toMatchObject({ server: "https://vpn.example/remote", username: "alice", password: "fixture-password", tls: { serverName: "gateway.example" }, mobile: { platformVersion: "17.0", deviceType: "iPhone", deviceUniqueId: "device-fixture" }, fortinetHostCheck: { hostcheck: "0100,10.0.19042" }, reconnectTimeout: "5m", system: true, name: "rw-oc-vpn", networkStrategy: "hybrid", networkType: ["wifi"], domainResolver: { server: "rw-system-dns", timeout: "1s" }, formEntries: [{ submissionKey: "otp", value: "123456" }] });
});
it("creates a Tailscale endpoint with Tailnet routes and core-scoped auth", async () => {
  const user = userEvent.setup();
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  program.connectors![0] = { id: "tailnet", connection: { protocol: "tailscale", host: "", port: 0 }, tailscale: {} };
  const apply = vi.fn((_next: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="tailnet" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} isNew /></UIProviders>);
  await user.type(screen.getByRole("textbox", { name: "设备名称" }), "rw-edge");
  await user.type(screen.getByLabelText("认证密钥"), "tskey-auth-fixture");
  await user.type(screen.getByRole("textbox", { name: "控制服务器地址" }), "https://control.example");
  await user.type(screen.getByRole("textbox", { name: "子网路由（每行一个 CIDR）" }), "10.20.0.0/16");
  await user.click(screen.getByRole("button", { name: "高级选项" }));
  await user.click(screen.getByRole("combobox", { name: "TCP Fast Open" }));
  await user.click(screen.getByRole("option", { name: "启用" }));
  await user.type(screen.getByRole("spinbutton", { name: "连接超时（秒）" }), "15");
  await user.type(screen.getByRole("textbox", { name: "绑定网卡" }), "eth0");
  await user.type(screen.getByRole("textbox", { name: "来源地址" }), "192.0.2.10");
  await user.click(screen.getByRole("switch", { name: "关闭此解析器缓存" }));
  await user.click(screen.getByRole("switch", { name: "关闭过期记录预先应答" }));
  await user.type(screen.getByRole("spinbutton", { name: "改写 DNS TTL（秒）" }), "60");
  await user.type(screen.getByRole("textbox", { name: "客户端子网（CIDR）" }), "192.0.2.0/24");
  await user.click(screen.getByRole("button", { name: "添加到草稿" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  const connector = apply.mock.calls[0][0].connectors![0];
  expect(connector.connection).toEqual({ protocol: "tailscale", host: "", port: 0 });
  expect(connector).toMatchObject({ connectTimeoutSeconds: 15, bindInterface: "eth0", sourceAddress: "192.0.2.10", tcp: { fastOpen: true } });
  expect(connector.tailscale).toMatchObject({ hostname: "rw-edge", authKey: "tskey-auth-fixture", controlUrl: "https://control.example", advertiseRoutes: ["10.20.0.0/16"], domainResolver: { server: "rw-system-dns", disableCache: true, disableOptimisticCache: true, rewriteTtl: 60, clientSubnet: "192.0.2.0/24" } });
});
it("refuses an apply after the source program has changed", async () => {
  const program = fixture();
  const props = { schemaVersion: "1.0", connectorId: "exit", onApply: vi.fn(() => true), onClose: vi.fn(), onEditingChange: vi.fn() };
  const view = render(<UIProviders><ServerConnectorConnectionDialog {...props} program={program} /></UIProviders>);
  view.rerender(<UIProviders><ServerConnectorConnectionDialog {...props} program={{ ...program }} /></UIProviders>);
  expect((screen.getByRole("button", { name: "采用连接参数" }) as HTMLButtonElement).disabled).toBe(true);
  expect(props.onApply).not.toHaveBeenCalled();
});
it("retains unknown REALITY metadata after switching modes and returning to REALITY", async () => {
  const user = userEvent.setup();
  const program = fixture();
  const reality = { publicKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", shortId: "aa", extension: { retain: true } };
  program.connectors![0].connection = { protocol: "vless", host: "exit.example", port: 443, uuid: "00000000-0000-4000-8000-000000000001", tls: { enabled: true, serverName: "tls.example", fingerprint: "chrome", reality } };
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.click(screen.getByRole("radio", { name: "TLS" }));
  await user.click(screen.getByRole("radio", { name: "REALITY" }));
  const key = screen.getByRole("textbox", { name: "REALITY 公钥" });
  await user.clear(key);
  await user.type(key, reality.publicKey);
  const shortId = screen.getByRole("textbox", { name: "REALITY Short ID" });
  await user.clear(shortId);
  await user.type(shortId, "bb");
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledTimes(1));
  expect(apply.mock.calls[0][0].connectors![0].connection.tls?.reality).toEqual({ publicKey: reality.publicKey, shortId: "bb", extension: { retain: true } });
});

it.each(["hysteria2", "anytls"])("direct %s saves and only AnyTLS allows a SOCKS5 upstream", async (protocol) => {
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  program.connectors![0].connection = { protocol, host: "hy2.example", port: 443, password: "synthetic", tls: { enabled: true, serverName: "hy2.example" } };
  const apply = vi.fn((_program: ServerProgram) => true);
  const view = render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors![0].connection).toEqual(program.connectors![0].connection);
  view.unmount();
  const chained = fixture();
  chained.instance = program.instance;
  chained.connectors!.push({ id: "relay", connection: { protocol: "socks", host: "relay.example", port: 1080 } });
  chained.connectors![0].via = "relay";
  render(<UIProviders><ServerConnectorConnectionDialog program={chained} schemaVersion="1.0" connectorId="exit" onApply={vi.fn(() => true)} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByLabelText("协议"));
  expect(screen.getByRole("option", { name: protocol === "hysteria2" ? /^Hysteria2$/ : /^AnyTLS$/ }).getAttribute("aria-disabled")).toBe(protocol === "hysteria2" ? "true" : "false");
});

it("saves AnyTLS through SOCKS5 and validates a switch of its upstream to Trojan", async () => {
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  program.connectors![0] = { id: "exit", via: "relay", connection: { protocol: "anytls", host: "anytls.example", port: 443, password: "synthetic", tls: { enabled: true } } };
  program.connectors!.push({ id: "relay", connection: { protocol: "socks", host: "relay.example", port: 1080 } });
  const apply = vi.fn((_next: ServerProgram) => true);
  const view = render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0]).toEqual(program);
  view.unmount();
  const applyRelay = vi.fn((_next: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="relay" onApply={applyRelay} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByLabelText("协议"));
  expect(screen.getByRole("option", { name: /^AnyTLS$/ }).getAttribute("aria-disabled")).toBe("true");
  await userEvent.click(screen.getByRole("option", { name: /^Trojan$/ }));
  await userEvent.type(screen.getByLabelText("连接密码"), "synthetic");
  await userEvent.click(screen.getByRole("radio", { name: "TLS" }));
  await userEvent.click(screen.getByLabelText("传输方式"));
  await userEvent.click(screen.getByRole("option", { name: "WebSocket" }));
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  expect(await screen.findByText("此中转组合不支持 AnyTLS，请更换上游连接器。")).toBeTruthy();
  expect(applyRelay).not.toHaveBeenCalled();
  expect(program.connectors![1].connection.protocol).toBe("socks");
  await userEvent.click(screen.getByLabelText("传输方式"));
  await userEvent.click(screen.getByRole("option", { name: "TCP" }));
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(applyRelay).toHaveBeenCalledOnce());
  expect(applyRelay.mock.calls[0][0].connectors?.[0].via).toBe("relay");
  expect(applyRelay.mock.calls[0][0].connectors?.[1].connection.protocol).toBe("trojan");
});

it("edits a two-Trojan AnyTLS path without losing its upstream links", async () => {
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  const trojan = { protocol: "trojan", host: "relay.example", port: 443, password: "synthetic", tls: { enabled: true } };
  program.connectors = [
    { id: "exit", via: "second", connection: { ...trojan, protocol: "anytls" } },
    { id: "second", via: "first", connection: structuredClone(trojan) },
    { id: "first", connection: structuredClone(trojan) },
  ];
  const apply = vi.fn((_next: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="first" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByLabelText("传输方式"));
  await userEvent.click(screen.getByRole("option", { name: "WebSocket" }));
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  expect(await screen.findByText("此中转组合不支持 AnyTLS，请更换上游连接器。")).toBeTruthy();
  expect(apply).not.toHaveBeenCalled();
  await userEvent.click(screen.getByLabelText("传输方式"));
  await userEvent.click(screen.getByRole("option", { name: "TCP" }));
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors?.slice(0, 2)).toEqual(program.connectors.slice(0, 2));
  expect(program.connectors[2].connection.transport).toBeUndefined();
});

it("saves a VLESS-relayed AnyTLS connection and prevents incompatible upstream edits", async () => {
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  program.connectors = [
    { id: "exit", via: "relay", connection: { protocol: "anytls", host: "anytls.example", port: 443, password: "synthetic", tls: { enabled: true } } },
    { id: "relay", connection: { protocol: "vless", host: "relay.example", port: 443, uuid: "00000000-0000-4000-8000-000000000001", tls: { enabled: true } } },
  ];
  const apply = vi.fn((_next: ServerProgram) => true);
  const view = render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0]).toEqual(program);
  view.unmount();
  const applyRelay = vi.fn((_next: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="relay" onApply={applyRelay} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByRole("radio", { name: /^无$/ }));
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await userEvent.click(await screen.findByRole("button", { name: "移除并采用" }));
  expect(await screen.findByText("此中转组合不支持 AnyTLS，请更换上游连接器。")).toBeTruthy();
  expect(applyRelay).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("radio", { name: "TLS" }));
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(applyRelay).toHaveBeenCalledOnce());
  expect(applyRelay.mock.calls[0][0].connectors?.[0]).toEqual(program.connectors[0]);
  expect(program.connectors[1].connection.tls?.enabled).toBe(true);
});

it("saves Xray TCP dial options on the selected connector", async () => {
  const user = userEvent.setup();
  const program = fixture();
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.type(screen.getByRole("textbox", { name: "源 IP 地址" }), "127.0.0.2");
  await user.click(screen.getByRole("button", { name: "TCP 拨号设置" }));
  await user.type(screen.getByRole("textbox", { name: "拥塞控制算法" }), "reno");
  await user.type(screen.getByRole("spinbutton", { name: "最大报文段（字节）" }), "1200");
  await user.type(screen.getByRole("spinbutton", { name: "接收窗口上限（字节）" }), "65536");
  await user.type(screen.getByRole("spinbutton", { name: "TCP 用户超时（毫秒）" }), "10000");
  await user.click(screen.getByRole("combobox", { name: "TCP Fast Open" }));
  await user.click(screen.getByRole("option", { name: "关闭" }));
  await user.type(screen.getByRole("spinbutton", { name: "Keepalive 空闲时间（秒）" }), "67");
  await user.type(screen.getByRole("spinbutton", { name: "Keepalive 探测间隔（秒）" }), "23");
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledTimes(1));
  expect(apply.mock.calls[0][0].connectors?.[0]).toMatchObject({
    id: "exit", sourceAddress: "127.0.0.2", tcp: { congestion: "reno", maxSegmentSize: 1200, windowClamp: 65536, userTimeoutMillis: 10000, fastOpen: false, keepAliveIdleSeconds: 67, keepAliveIntervalSeconds: 23 },
  });
});

it("saves disabled keepalive on a direct Xray connector", async () => {
  const user = userEvent.setup();
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={fixture()} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.click(screen.getByRole("button", { name: "TCP 拨号设置" }));
  await user.click(screen.getByRole("switch", { name: "关闭 TCP Keepalive" }));
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors?.[0].tcp).toEqual({ disableKeepAlive: true });
});

it("saves sing-box address-family source binding, interface, timeout and TCP dial options", async () => {
  const user = userEvent.setup();
  const program = fixture();
  program.instance.adapterId = "routeweaver/managed-sing-box";
  program.instance.version = "1.14.4-rw1";
  program.connectors![0].connection.host = "2001:db8::2";
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.type(screen.getByRole("textbox", { name: "IPv6 源地址" }), "2001:db8::1");
  const networkInterface = screen.getByRole("textbox", { name: "绑定网卡" });
  await user.type(networkInterface, "网卡名称过长");
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  expect(await screen.findByText("请输入有效的网卡名称（如 eth0）")).toBeTruthy();
  expect(apply).not.toHaveBeenCalled();
  await user.clear(networkInterface);
  await user.type(networkInterface, "eth0");
  await user.type(screen.getByRole("spinbutton", { name: "连接超时（秒）" }), "7");
  await user.click(screen.getByRole("button", { name: "TCP 拨号设置" }));
  await user.click(screen.getByRole("combobox", { name: "TCP Fast Open" }));
  await user.click(screen.getByRole("option", { name: "启用" }));
  await user.click(screen.getByRole("switch", { name: "关闭 TCP Keepalive" }));
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledTimes(1));
  expect(apply.mock.calls[0][0].connectors?.[0]).toMatchObject({
    ipv6BindAddress: "2001:db8::1", bindInterface: "eth0", connectTimeoutSeconds: 7, tcp: { fastOpen: true, disableKeepAlive: true },
  });
});

it("saves sing-box address-family binds, resolver settings and protect socket path", async () => {
  const user = userEvent.setup();
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.type(screen.getByRole("textbox", { name: "IPv4 源地址" }), "192.0.2.10");
  await user.type(screen.getByRole("textbox", { name: "IPv6 源地址" }), "2001:db8::10");
  await user.click(screen.getByRole("combobox", { name: "服务器地址 DNS" }));
  await user.click(screen.getByRole("option", { name: "核心系统 DNS" }));
  await user.click(screen.getByRole("combobox", { name: "地址解析策略" }));
  await user.click(screen.getByRole("option", { name: "prefer_ipv6" }));
  await user.type(screen.getByRole("textbox", { name: "DNS 查询超时" }), "2s");
  await user.type(screen.getByRole("textbox", { name: "Protect socket 路径" }), "/run/routeweaver/protect.sock");
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors?.[0]).toMatchObject({
    ipv4BindAddress: "192.0.2.10", ipv6BindAddress: "2001:db8::10", protectPath: "/run/routeweaver/protect.sock",
    domainResolver: { server: "rw-system-dns", strategy: "prefer_ipv6", timeout: "2s" },
  });
});

it("shows and migrates a saved sing-box source address into its address-family field", async () => {
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  program.connectors![0].sourceAddress = "2001:db8::10";
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  expect(screen.getByRole("textbox", { name: "IPv6 源地址" })).toHaveProperty("value", "2001:db8::10");
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors?.[0]).toMatchObject({ ipv6BindAddress: "2001:db8::10" });
  expect(apply.mock.calls[0][0].connectors?.[0].sourceAddress).toBeUndefined();
});

it("saves sing-box local bind reuse options only for a direct connector", async () => {
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByRole("button", { name: "TCP 拨号设置" }));
  await userEvent.type(screen.getByRole("textbox", { name: "IPv4 源地址" }), "127.0.0.2");
  await userEvent.click(screen.getByRole("switch", { name: "延迟分配本地端口" }));
  await userEvent.click(screen.getByRole("switch", { name: "复用本地地址" }));
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors?.[0]).toMatchObject({
    ipv4BindAddress: "127.0.0.2", bindAddressNoPort: true, reuseAddress: true,
  });
});

it("saves sing-box network namespace on a direct connector", async () => {
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByRole("button", { name: "TCP 拨号设置" }));
  await userEvent.type(screen.getByRole("textbox", { name: "网络命名空间" }), "rw-egress");
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors?.[0]).toMatchObject({ networkNamespace: "rw-egress" });
});


it("saves TLS session resumption on a compatible Xray connector", async () => {
  const user = userEvent.setup();
  const program = fixture();
  program.connectors![0].connection = { protocol: "http", host: "exit.example", port: 443, tls: { enabled: true, serverName: "exit.example" } };
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.click(screen.getByRole("switch", { name: "TLS 会话恢复" }));
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledTimes(1));
  expect(apply.mock.calls[0][0].connectors![0]).toMatchObject({ id: "exit", tlsSessionResumption: true, connection: program.connectors![0].connection });
});

it("keeps an upstream CA in a sing-box connector draft", async () => {
  const user = userEvent.setup();
  const program = fixture();
  program.instance = { ...program.instance, adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" };
  program.connectors![0].connection = { protocol: "http", host: "exit.example", port: 443, tls: { enabled: true, serverName: "exit.example" } };
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  expect(screen.queryByRole("switch", { name: "TLS 会话恢复" })).toBeNull();
  const field = screen.getByRole("textbox", { name: "上游 CA 证书（PEM）" });
  await user.type(field, "-----BEGIN CERTIFICATE-----{enter}fixture{enter}-----END CERTIFICATE-----");
  await user.type(screen.getByRole("spinbutton", { name: "TLS 握手超时（秒）" }), "4");
  await user.click(screen.getByRole("combobox", { name: "最低 TLS 版本" }));
  await user.click(await screen.findByRole("option", { name: "TLS 1.3" }));
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledTimes(1));
  expect(apply.mock.calls[0][0].connectors![0]).toMatchObject({ tlsHandshakeTimeoutSeconds: 4, tlsMinVersion: "1.3" });
  expect(apply.mock.calls[0][0].connectors![0].tlsCaPem).toBe("-----BEGIN CERTIFICATE-----\nfixture\n-----END CERTIFICATE-----");
});

it("saves edited multi-value TCP Raw HTTP headers on the existing connector", async () => {
  const program = fixture();
  program.connectors![0].connection = {
    protocol: "vmess", host: "exit.example", port: 443, uuid: "00000000-0000-4000-8000-000000000001",
    transport: { type: "tcp", tcpHttpHeader: true, tcpHttpPath: "/fixture", tcpHttpMethod: "POST",
      tcpHttpRequestHeaderValues: { "X-Fixture": ["before", "second"] } },
  };
  const apply = vi.fn((_next: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  const values = await screen.findByLabelText("请求头值") as HTMLTextAreaElement;
  expect(values.value).toBe("before\nsecond");
  await userEvent.clear(values);
  await userEvent.type(values, "new{enter}second");
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors![0].connection.transport).toEqual({
    type: "tcp", tcpHttpHeader: true, tcpHttpPath: "/fixture", tcpHttpMethod: "POST",
    tcpHttpRequestHeaderValues: { "X-Fixture": ["new", "second"] },
  });
});

it("keeps TCP Raw request headers out of a WebSocket connector after a transport switch", async () => {
  const program = fixture();
  program.connectors![0].connection = {
    protocol: "vmess", host: "exit.example", port: 443, uuid: "00000000-0000-4000-8000-000000000001",
    transport: { type: "tcp", tcpHttpHeader: true, tcpHttpPath: "/fixture",
      tcpHttpRequestHeaderValues: { "X-Raw": ["first", "second"] } },
  };
  const apply = vi.fn((_next: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  expect((await screen.findByLabelText("请求头值") as HTMLTextAreaElement).value).toBe("first\nsecond");
  await userEvent.click(screen.getByLabelText("传输方式"));
  await userEvent.click(screen.getByRole("option", { name: "WebSocket" }));
  expect(screen.queryByLabelText("请求头值")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await userEvent.click(await screen.findByRole("button", { name: "移除并采用" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors![0].connection.transport).toEqual({ type: "ws" });
});

it("preserves an explicit UDP fragmentation choice on a sing-box Shadowsocks connector", async () => {
  const program = fixture();
  program.instance.adapterId = "routeweaver/managed-sing-box";
  program.instance.version = "1.14.4-rw1";
  program.connectors![0].connection = {
    protocol: "shadowsocks", host: "exit.example", port: 443,
    method: "aes-128-gcm", password: "fixture-only",
  };
  const apply = vi.fn((_next: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByRole("combobox", { name: "UDP 分片" }));
  await userEvent.click(screen.getByRole("option", { name: "关闭" }));
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledOnce());
  expect(apply.mock.calls[0][0].connectors?.[0].udpFragment).toBe(false);
});

it("uses Xray's fixed WebSocket early data header when adopting the connector", async () => {
  const user = userEvent.setup();
  const program = fixture();
  program.connectors![0].connection = {
    protocol: "vless", host: "exit.example", port: 443,
    uuid: "00000000-0000-4000-8000-000000000007", transport: { type: "ws", path: "/ws" },
  };
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await user.type(screen.getByRole("spinbutton", { name: "Early Data 上限（字节）" }), "2048");
  await user.click(screen.getByRole("button", { name: "采用连接参数" }));
  await waitFor(() => expect(apply).toHaveBeenCalledTimes(1));
  expect(apply.mock.calls[0][0].connectors?.[0].connection.transport).toMatchObject({
    type: "ws", path: "/ws", maxEarlyData: 2048, earlyDataHeaderName: "Sec-WebSocket-Protocol",
  });
});

it("removes one WireGuard peer while retaining the other peer and its key", async () => {
  const program = fixture();
  const peer = { publicKey: "fixture-public-key", preSharedKey: "fixture-shared-key", endpoint: "peer.example:51820", allowedIPs: ["10.65.0.0/24"] };
  program.connectors![0] = {
    id: "exit", connection: { protocol: "", host: "", port: 0 },
    wireGuard: { privateKey: "fixture-private-key", addresses: ["10.64.0.2/32"], peers: [peer, { ...peer, publicKey: "other-public-key" }] },
  };
  const apply = vi.fn((_program: ServerProgram) => true);
  render(<UIProviders><ServerConnectorConnectionDialog program={program} schemaVersion="1.0" connectorId="exit" onApply={apply} onClose={vi.fn()} onEditingChange={vi.fn()} /></UIProviders>);
  await userEvent.click(screen.getByRole("button", { name: "删除 Peer 2" }));
  await userEvent.click(screen.getByRole("button", { name: "采用连接参数" }));
  expect(apply.mock.calls[0][0].connectors![0].wireGuard?.peers).toMatchObject([peer]);
  expect(program.connectors![0].wireGuard?.peers).toHaveLength(2);
});
