// @vitest-environment jsdom
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Button } from "@/components/ui/button";
import { UIProviders } from "@/ui-patterns/providers";
import { AppForm as Form, useForm } from "@/ui-patterns/form";
import type { Connection } from "./types";
import { ListenerNetworkFields } from "./ListenerNetworkFields";
import { ConnectionFields, normalizeConnection } from "./ConnectionFields";
import { prepareConnectorConnection } from "./server-connector-connection";

beforeAll(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  Object.defineProperty(window, "matchMedia", {
    writable: true,
    value: vi.fn().mockImplementation(() => ({
      matches: false,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
    })),
  });
  const original = window.getComputedStyle;
  window.getComputedStyle = (element) => original(element);
});
afterEach(cleanup);

it("presents principal authentication without shared UUID or Flow controls", async () => {
  const save = vi.fn();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: { host: "0.0.0.0", port: 443, protocol: "vless" },
        }}
        onFinish={save}
      >
        <ConnectionFields server authentication="principals" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  const user = userEvent.setup();
  for (const name of ["监听地址", "协议与认证", "传输设置", "连接安全"]) {
    expect(screen.getByRole("group", { name }).tagName).toBe("FIELDSET");
  }
  expect(screen.queryByLabelText("用户 UUID")).toBeNull();
  expect(screen.queryByLabelText("Flow")).toBeNull();
  expect(
    screen.getByText(/在「配置用户入口」中按用户设置连接凭据/),
  ).toBeTruthy();
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].connection).not.toHaveProperty("uuid");
  expect(save.mock.calls[0][0].connection).not.toHaveProperty("flow");
});

it("does not expose a fixed UUID or Flow on a server listener", async () => {
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: { host: "0.0.0.0", port: 443, protocol: "vless" },
        }}
      >
        <ConnectionFields server />
      </Form>
    </UIProviders>,
  );
  expect(screen.queryByLabelText("共享 UUID")).toBeNull();
  expect(screen.getByText(/配置用户入口/)).toBeTruthy();
});

it("unlocks REALITY and Xray transports for managed-xray principals listener while keeping listener flow hidden and packet encoding blocked", async () => {
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "0.0.0.0",
            port: 1443,
            protocol: "vless",
            tls: { enabled: true },
          },
        }}
      >
        <ConnectionFields
          server
          authentication="principals"
          targetCore="managed-xray"
          targetVersion="26.10.31-rw1"
        />
      </Form>
    </UIProviders>,
  );
  const user = userEvent.setup();
  expect(screen.queryByRole("button", { name: "高级协议参数" })).toBeNull();
  expect(screen.getByLabelText("服务器名称（SNI）")).toBeTruthy();
  expect(screen.getByLabelText("客户端指纹")).toBeTruthy();
  expect(screen.getByLabelText("ALPN")).toBeTruthy();
  expect(screen.getByRole("radio", { name: "REALITY" })).toBeTruthy();
  expect(screen.queryByLabelText("Flow")).toBeNull();
  await user.click(screen.getByLabelText("传输方式"));
  expect(await screen.findByRole("option", { name: "TCP" })).toBeTruthy();
  expect(screen.getByRole("option", { name: "WebSocket" }).getAttribute("aria-disabled")).not.toBe("true");
  expect(screen.getByRole("option", { name: "gRPC" }).getAttribute("aria-disabled")).not.toBe("true");
  expect(screen.getByRole("option", { name: "mKCP" }).getAttribute("aria-disabled")).not.toBe("true");
  expect(screen.getByRole("option", { name: /XHTTP\s*仅 Xray/ }).getAttribute("aria-disabled")).not.toBe("true");
});

it("preserves existing unsupported managed-xray listener flow and packet encoding until cleared", async () => {
  const save = vi.fn();
  const connection = {
    host: "0.0.0.0",
    port: 1443,
    protocol: "vless",
    tls: {
      enabled: true,
      serverName: "entry.test",
      fingerprint: "chrome",
      reality: { publicKey: "existing-key", shortId: "abcd" },
    },
    transport: { type: "xhttp", path: "/split" },
    flow: "xtls-rprx-vision",
    packetEncoding: "xudp",
  };
  render(
    <UIProviders>
      <Form initialValues={{ connection }} onFinish={save}>
        <ConnectionFields
          server
          authentication="principals"
          targetCore="managed-xray"
          targetVersion="26.10.31-rw1"
        />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  const user = userEvent.setup();
  expect(
    (screen.getByLabelText("REALITY 公钥") as HTMLInputElement).value,
  ).toBe("existing-key");
  expect(screen.getByRole("button", { name: "高级协议参数" })).toBeTruthy();
  expect(screen.getByLabelText("Flow").textContent).toContain("xtls-rprx-vision（此核心不支持）");
  expect(screen.getByLabelText("数据包封装（此核心不支持）").textContent).toBe(
    "xudp",
  );
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(normalizeConnection(save.mock.calls[0][0].connection)).toEqual(
    connection,
  );
  await user.click(screen.getByRole("button", { name: "移除不支持的 Flow" }));
  await user.click(screen.getByRole("button", { name: "移除数据包封装" }));
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
  expect(normalizeConnection(save.mock.calls[1][0].connection)).toEqual({
    host: "0.0.0.0",
    port: 1443,
    protocol: "vless",
    tls: {
      enabled: true,
      serverName: "entry.test",
      fingerprint: "chrome",
      reality: { publicKey: "existing-key", shortId: "abcd" },
    },
    transport: { type: "xhttp", path: "/split" },
  });
});

it("does not infer managed restrictions from principal authentication alone", async () => {
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: { protocol: "vless", tls: { enabled: true } },
        }}
      >
        <ConnectionFields server authentication="principals" />
      </Form>
    </UIProviders>,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("radio", { name: "REALITY" }));
  expect(screen.getByLabelText("REALITY 公钥")).toBeTruthy();
  await user.click(screen.getByLabelText("传输方式"));
  expect(await screen.findByRole("option", { name: "WebSocket" })).toBeTruthy();
});

it("retains unopened transport headers and edits them without losing other advanced intent", async () => {
  const save = vi.fn();
  const connection = {
    host: "example.test",
    port: 443,
    protocol: "vless",
    uuid: "00000000-0000-4000-8000-000000000001",
    transport: {
      type: "ws",
      path: "/ws",
      host: "front.test",
      headers: { "X-Token": "retained" },
    },
    tls: { enabled: true, serverName: "front.test" },
    packetEncoding: "xudp",
  };
  render(
    <UIProviders>
      <Form initialValues={{ connection }} onFinish={save}>
        <ConnectionFields />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  expect(normalizeConnection(save.mock.calls[0][0].connection)).toEqual(
    connection,
  );
  await user.click(screen.getByRole("button", { name: "自定义请求头" }));
  expect(
    ((await screen.findByLabelText("请求头名称")) as HTMLInputElement).value,
  ).toBe("X-Token");
  await user.clear(screen.getByLabelText("请求头值"));
  await user.type(screen.getByLabelText("请求头值"), "changed");
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(2));
  expect(normalizeConnection(save.mock.calls[1][0].connection)).toEqual({
    ...connection,
    transport: { ...connection.transport, headers: { "X-Token": "changed" } },
  });
});

it("rejects duplicate headers and directs Host to its dedicated field", async () => {
  const save = vi.fn();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "example.test",
            port: 443,
            protocol: "trojan",
            password: "secret",
            tls: { enabled: true },
            transport: { type: "httpupgrade", headers: { "X-Token": "one" } },
          },
        }}
        onFinish={save}
      >
        <ConnectionFields />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "自定义请求头" }));
  await user.click(screen.getByRole("button", { name: "添加请求头" }));
  const names = screen.getAllByLabelText("请求头名称");
  await user.type(names[1], "x-token");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findAllByText("请求头名称不能重复")).not.toHaveLength(0);
  expect(save).not.toHaveBeenCalled();
  await user.clear(names[1]);
  await user.type(names[1], "Host");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("请使用 Host 专用字段")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
});

it("marks TLS mode changes dirty and requires TLS for Trojan", async () => {
  const save = vi.fn(),
    changed = vi.fn();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "example.test",
            port: 443,
            protocol: "trojan",
            password: "secret",
          },
        }}
        onValuesChange={changed}
        onFinish={save}
      >
        <ConnectionFields />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  const user = userEvent.setup();
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Trojan 必须启用 TLS")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await user.click(screen.getByRole("radio", { name: "TLS" }));
  expect(changed).toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(
    normalizeConnection(save.mock.calls[0][0].connection).tls?.enabled,
  ).toBe(true);
});

it("exposes VMess AEAD modes without legacy authentication and warns for unencrypted payloads", async () => {
  const save = vi.fn();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "vmess.test",
            port: 443,
            protocol: "vmess",
            uuid: "00000000-0000-4000-8000-000000000001",
            vmessSecurity: "none",
            tls: { enabled: true },
            transport: {
              type: "grpc",
              serviceName: "tunnel",
              authority: "dial.test",
            },
          },
        }}
        onFinish={save}
      >
        <ConnectionFields targetCore="xray" targetVersion="26.10.31" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  expect(screen.getByText("VMess 载荷不加密")).toBeTruthy();
  expect(screen.queryByRole("radio", { name: "REALITY" })).toBeNull();
  expect(screen.queryByLabelText("Flow")).toBeNull();
  expect(screen.getByLabelText("gRPC Authority")).toHaveProperty(
    "value",
    "dial.test",
  );
  await userEvent.click(screen.getByRole("switch", { name: "gRPC 多流模式" }));
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(normalizeConnection(save.mock.calls[0][0].connection)).toMatchObject({
    protocol: "vmess",
    vmessSecurity: "none",
    transport: { type: "grpc", serviceName: "tunnel", authority: "dial.test", grpcMultiMode: true },
  });
});

it("does not silently hide an imported listener-only incompatible gRPC authority", () => {
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "0.0.0.0",
            port: 443,
            protocol: "vless",
            uuid: "00000000-0000-4000-8000-000000000001",
            transport: { type: "grpc", authority: "previous-dial.test" },
          },
        }}
      >
        <ConnectionFields server />
      </Form>
    </UIProviders>,
  );
  expect(screen.getByLabelText("gRPC Authority")).toHaveProperty(
    "value",
    "previous-dial.test",
  );
  expect(screen.getByText(/当前目标不支持；请清除此值后保存/)).toBeTruthy();
});

it("never offers outbound request headers on listeners and requires explicit removal of imported headers", async () => {
  const save = vi.fn(),
    changed = vi.fn();
  const connection = {
    host: "0.0.0.0",
    port: 443,
    protocol: "vless",
    uuid: "00000000-0000-4000-8000-000000000001",
    transport: {
      type: "ws",
      path: "/ws",
      headers: { Authorization: "private-token" },
    },
  };
  render(
    <UIProviders>
      <Form
        initialValues={{ connection }}
        onFinish={save}
        onValuesChange={changed}
      >
        <ConnectionFields server />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  expect(screen.queryByRole("button", { name: "自定义请求头" })).toBeNull();
  expect(screen.getByText("监听端不支持自定义请求头")).toBeTruthy();
  expect(screen.getByText(/已有请求头：Authorization/)).toBeTruthy();
  expect(screen.queryByText("private-token")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(save).not.toHaveBeenCalled();
  await userEvent.click(
    screen.getByRole("button", { name: "移除不支持的请求头" }),
  );
  expect(changed).toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(
    normalizeConnection(save.mock.calls[0][0].connection).transport,
  ).toEqual({ type: "ws", path: "/ws", host: undefined });
});

it("labels sing-box WebSocket Host as a client dial template, preserving existing intent", () => {
  const connection = {
    host: "0.0.0.0",
    port: 443,
    protocol: "vless",
    transport: { type: "ws" },
  };
  const view = render(
    <UIProviders>
      <Form initialValues={{ connection }}>
        <ConnectionFields server targetCore="managed-sing-box" targetVersion="1.14.4-rw1" />
      </Form>
    </UIProviders>,
  );
  expect(
    screen.getByLabelText("客户端请求 Host（该监听核心不校验 Host）"),
  ).toBeTruthy();
  view.unmount();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            ...connection,
            transport: { type: "ws", host: "old.test" },
          },
        }}
      >
        <ConnectionFields server targetCore="managed-sing-box" targetVersion="1.14.4-rw1" />
      </Form>
    </UIProviders>,
  );
  expect(
    screen.getByLabelText("客户端请求 Host（该监听核心不校验 Host）"),
  ).toHaveProperty("value", "old.test");
  expect(screen.getByText(/保留为客户端拨号模板参数/)).toBeTruthy();
});

it("rejects reserved transport handshake headers without rejecting WebSocket subprotocol", async () => {
  const save = vi.fn();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "example.test",
            port: 443,
            protocol: "trojan",
            password: "secret",
            tls: { enabled: true },
            transport: { type: "ws", headers: { Connection: "upgrade" } },
          },
        }}
        onFinish={save}
      >
        <ConnectionFields />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  await userEvent.click(screen.getByRole("button", { name: "自定义请求头" }));
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(
    await screen.findByText("此请求头由传输核心管理，不能覆盖"),
  ).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await userEvent.clear(screen.getByLabelText("请求头名称"));
  await userEvent.type(
    screen.getByLabelText("请求头名称"),
    "Sec-WebSocket-Protocol",
  );
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
});

it("gates Xray REALITY choices without restricting ordinary TLS or sing-box", async () => {
  const base = {
    host: "endpoint.test",
    port: 443,
    protocol: "vless",
    uuid: "00000000-0000-4000-8000-000000000001",
    tls: { enabled: true },
    transport: { type: "ws" },
  };
  const view = render(
    <UIProviders>
      <Form initialValues={{ connection: base }}>
        <ConnectionFields targetCore="xray" />
      </Form>
    </UIProviders>,
  );
  expect(screen.getByRole("radio", { name: "REALITY" })).toHaveProperty(
    "disabled",
    true,
  );
  expect(screen.getByLabelText("ALPN")).toBeTruthy();
  await userEvent.click(screen.getByLabelText("传输方式"));
  expect(screen.getByRole("option", { name: /XHTTP\s*仅 Xray/ }).getAttribute("aria-disabled")).toBe("false");
  await userEvent.click(screen.getByRole("option", { name: "gRPC" }));
  await userEvent.click(screen.getByRole("radio", { name: "REALITY" }));
  expect(screen.queryByLabelText("ALPN")).toBeNull();
  await userEvent.click(screen.getByLabelText("传输方式"));
  expect(
    screen
      .getByRole("option", { name: "WebSocket" })
      .getAttribute("aria-disabled"),
  ).toBe("true");
  expect(screen.getByRole("option", { name: /XHTTP\s*仅 Xray/ }).getAttribute("aria-disabled")).toBe("false");
  await userEvent.keyboard("{Escape}");
  view.unmount();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            ...base,
            tls: {
              enabled: true,
              reality: { publicKey: "retained", shortId: "" },
              alpn: ["h2"],
            },
          },
        }}
      >
        <ConnectionFields targetCore="sing-box" />
      </Form>
    </UIProviders>,
  );
  expect(screen.getByRole("radio", { name: "REALITY" })).toHaveProperty(
    "disabled",
    false,
  );
  expect(screen.getByLabelText("ALPN")).toBeTruthy();
  expect(screen.queryByText("当前 Xray REALITY 传输组合不受支持")).toBeNull();
  await userEvent.click(screen.getByLabelText("传输方式"));
  expect(screen.getByRole("option", { name: /XHTTP\s*仅 Xray/ }).getAttribute("aria-disabled")).toBe("true");
});

it("retains incompatible imported Xray REALITY parameters until explicit correction", async () => {
  const save = vi.fn();
  const connection = {
    host: "endpoint.test",
    port: 443,
    protocol: "vless",
    uuid: "00000000-0000-4000-8000-000000000001",
    tls: {
      enabled: true,
      reality: { publicKey: "retained-key", shortId: "ab" },
      alpn: ["h2"],
    },
    transport: { type: "ws", path: "/retained" },
  };
  expect(normalizeConnection(connection)).toEqual(connection);
  render(
    <UIProviders>
      <Form initialValues={{ connection }} onFinish={save}>
        <ConnectionFields targetCore="xray" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  expect(screen.getByText("当前 Xray REALITY 传输组合不受支持")).toBeTruthy();
  expect(screen.getByRole("button", { name: "移除 h2" })).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(
    await screen.findByText("Xray REALITY 支持 TCP、gRPC 和 XHTTP"),
  ).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await userEvent.click(screen.getByLabelText("传输方式"));
  await userEvent.click(screen.getByRole("option", { name: "TCP" }));
  await userEvent.click(screen.getByRole("button", { name: "移除 h2" }));
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  const result = normalizeConnection(save.mock.calls[0][0].connection);
  expect(result.transport).toBeUndefined();
  expect(result.tls?.alpn || []).toEqual([]);
  expect(result.tls?.reality?.publicKey).toBe("retained-key");
});

it("retains outbound-only VMess cipher on a listener until changed to auto", async () => {
  const save = vi.fn();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "0.0.0.0",
            port: 443,
            protocol: "vmess",
            uuid: "00000000-0000-4000-8000-000000000001",
            vmessSecurity: "aes-128-gcm",
          },
        }}
        onFinish={save}
      >
        <ConnectionFields server targetCore="managed-xray" targetVersion="26.10.31-rw1" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  expect(screen.getByLabelText("VMess 加密方式").textContent).toContain(
    "aes-128-gcm",
  );
  expect(screen.getByText("现有 VMess 加密方式仅适用于出站连接")).toBeTruthy();
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(
    await screen.findByText(
      "监听端仅支持自动模式；指定加密方式仅用于出站连接。",
    ),
  ).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await userEvent.click(screen.getByLabelText("VMess 加密方式"));
  await userEvent.click(screen.getByRole("option", { name: "auto" }));
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].connection.vmessSecurity).toBe("auto");
});

it("offers target-supported fingerprints and keeps incompatible imported authority and fingerprint editable", async () => {
  const save = vi.fn();
  const connection = {
    host: "endpoint.test",
    port: 443,
    protocol: "vless",
    uuid: "00000000-0000-4000-8000-000000000001",
    tls: { enabled: true, fingerprint: "randomized" },
    transport: {
      type: "grpc",
      serviceName: "tunnel",
      authority: "existing.test",
    },
  };
  render(
    <UIProviders>
      <Form initialValues={{ connection }} onFinish={save}>
        <ConnectionFields targetCore="mihomo" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  expect(screen.getByLabelText("gRPC Authority")).toHaveProperty(
    "value",
    "existing.test",
  );
  expect(
    screen.getByText(
      "当前目标不支持现有指纹；值仍保留，请选择支持的指纹或清除。",
    ),
  ).toBeTruthy();
  expect(normalizeConnection(connection).tls?.fingerprint).toBe("randomized");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("当前目标不支持此客户端指纹。")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await userEvent.click(screen.getByLabelText("客户端指纹"));
  for (const name of ["ios", "android", "edge", "360", "qq", "random"])
    expect(screen.getByRole("option", { name })).toBeTruthy();
  expect(screen.queryByRole("option", { name: "randomized" })).toBeNull();
  await userEvent.click(screen.getByRole("option", { name: "ios" }));
  await userEvent.clear(screen.getByLabelText("gRPC Authority"));
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].connection.tls.fingerprint).toBe("ios");
});

it("allows managed-xray principals listener protocols while gating unsupported QUIC protocols", async () => {
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "0.0.0.0",
            port: 1443,
            protocol: "socks",
          },
        }}
      >
        <ConnectionFields
          server
          authentication="principals"
          principalProtocols={["vless", "vmess", "trojan", "shadowsocks", "socks", "http"]}
          targetCore="managed-xray"
          targetVersion="26.10.31-rw1"
        />
      </Form>
    </UIProviders>,
  );
  await userEvent.click(screen.getByLabelText("协议"));
  for (const name of ["SOCKS5", "HTTP CONNECT", "Shadowsocks", "VLESS", "Trojan", "VMess AEAD"]) {
    expect(
      screen.getByRole("option", { name }).getAttribute("aria-disabled"),
    ).not.toBe("true");
  }
  for (const name of ["Hysteria2", "AnyTLS", "TUIC v5"]) {
    expect(
      screen.getByRole("option", { name }).getAttribute("aria-disabled"),
    ).toBe("true");
  }
});

it("lets dynamic header content grow naturally and retains rows across disclosure changes", async () => {
  const save = vi.fn();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "example.test",
            port: 443,
            protocol: "vless",
            uuid: "11111111-1111-4111-8111-111111111111",
            transport: { type: "ws" },
          },
        }}
        onFinish={save}
      >
        <ConnectionFields />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  const user = userEvent.setup();
  const disclosure = screen.getByRole("button", { name: "自定义请求头" });
  await user.click(disclosure);
  const add = screen.getByRole("button", { name: "添加请求头" });
  const content = add.closest('[data-slot="accordion-content"]')!;
  const inner = content.firstElementChild!;
  expect(inner.className).not.toContain("h-(--radix-accordion-content-height)");
  for (const [name, value] of [
    ["X-Client", "RouteWeaver-demo"],
    ["X-Region", "eu"],
    ["X-Trace", "test"],
  ]) {
    await user.click(add);
    const names = screen.getAllByLabelText("请求头名称");
    const values = screen.getAllByLabelText("请求头值");
    await user.type(names[names.length - 1], name);
    await user.type(values[values.length - 1], value);
  }
  await user.click(disclosure);
  expect(content.getAttribute("data-state")).toBe("closed");
  expect(content.classList.contains("data-[state=closed]:hidden")).toBe(true);
  await user.click(disclosure);
  expect(
    screen
      .getAllByLabelText("请求头名称")
      .map((input) => (input as HTMLInputElement).value),
  ).toEqual(["X-Client", "X-Region", "X-Trace"]);
  await user.click(screen.getByRole("button", { name: "移除请求头 2" }));
  expect(document.activeElement).toBe(
    screen.getAllByLabelText("请求头名称")[1],
  );
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  expect(
    normalizeConnection(save.mock.calls[0][0].connection).transport?.headers,
  ).toEqual({ "X-Client": "RouteWeaver-demo", "X-Trace": "test" });
  await user.click(screen.getByRole("button", { name: "移除请求头 2" }));
  expect(document.activeElement).toBe(screen.getByLabelText("请求头名称"));
  await user.click(screen.getByRole("button", { name: "移除请求头 1" }));
  expect(document.activeElement).toBe(add);
  await user.click(add);
  const newerFocus = screen.getByRole("button", { name: "Save" });
  newerFocus.focus();
  fireEvent.click(screen.getByRole("button", { name: "移除请求头 1" }));
  expect(document.activeElement).toBe(newerFocus);
  await user.click(add);
  await user.click(add);
  const remainingInput = screen.getAllByLabelText("请求头名称")[1];
  screen.getAllByLabelText("请求头名称")[0].focus();
  fireEvent.click(screen.getByRole("button", { name: "移除请求头 1" }));
  expect(document.activeElement).toBe(remainingInput);
});

it("shows REALITY compatibility guidance only while that security mode is selected", async () => {
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            host: "edge.example.test",
            port: 443,
            protocol: "vless",
            tls: { enabled: true },
          },
        }}
      >
        <ConnectionFields />
      </Form>
    </UIProviders>,
  );
  expect(screen.queryByText(/REALITY 的兼容性取决于目标核心/)).toBeNull();
  await userEvent.click(screen.getByRole("radio", { name: "REALITY" }));
  expect(screen.getByText(/REALITY 的兼容性取决于目标核心/)).toBeTruthy();
  await userEvent.click(screen.getByRole("radio", { name: /^TLS$/ }));
  expect(screen.queryByText(/REALITY 的兼容性取决于目标核心/)).toBeNull();
  await userEvent.click(screen.getByRole("radio", { name: /^无$/ }));
  expect(screen.queryByText(/REALITY 的兼容性取决于目标核心/)).toBeNull();
});


it("keeps every port edit in the form, rejects exact fractions, and resets through the public form lifecycle", async () => {
  const submitted: unknown[] = [];
  const changed = vi.fn();
  const rejected = vi.fn();
  function Editor() {
    const [form] = useForm();
    return <UIProviders>
      <Form
        form={form}
        initialValues={{ connection: { protocol: "socks", host: "endpoint.test", port: 1080 } }}
        onValuesChange={changed}
        onFinishFailed={rejected}
        onFinish={values => submitted.push(normalizeConnection(values.connection as Connection))}
      >
        <ConnectionFields />
        <Button type="submit">Save port</Button>
        <Button type="button" onClick={() => form.resetFields()}>Reset port</Button>
      </Form>
    </UIProviders>;
  }
  render(<Editor />);
  const port = () => screen.getByRole("spinbutton", { name: "端口" }) as HTMLInputElement;
  const submit = () => fireEvent.submit(screen.getByRole("button", { name: "Save port" }).closest("form")!);
  const invalid = ["1e", "-", "", " ", "0x10", "0", "65536", "443.0000000000000000001", "4.430000000000000001e2", "65535.0000000000000000001", "1e999999", "1".repeat(257)];
  for (const [index, raw] of invalid.entries()) {
    fireEvent.change(port(), { target: { value: raw } });
    expect(changed.mock.calls.at(-1)?.[0]).toEqual({ connection: { port: raw } });
    submit();
    await waitFor(() => expect(rejected).toHaveBeenCalledTimes(index + 1));
    expect(port().value).toBe(raw);
    expect(submitted).toEqual([]);
  }
  fireEvent.click(screen.getByRole("button", { name: "Reset port" }));
  await waitFor(() => expect(port().value).toBe("1080"));
  submit();
  await waitFor(() => expect(submitted).toEqual([{ protocol: "socks", host: "endpoint.test", port: 1080 }]));
  for (const [index, [raw, expected]] of [
    ["1", 1], ["65535", 65535], ["443.000", 443], ["4.43e2", 443], ["+000443", 443], [".443e3", 443],
  ].entries()) {
    fireEvent.change(port(), { target: { value: raw } });
    submit();
    await waitFor(() => expect(submitted).toHaveLength(index + 2));
    expect(submitted.at(-1)).toEqual({ protocol: "socks", host: "endpoint.test", port: expected });
    expect(port().value).toBe(raw);
    expect(port().getAttribute("aria-invalid")).not.toBe("true");
  }
});

it("edits a direct sing-box Hysteria2 connection with required password and TLS only", async () => {
  const save = vi.fn();
  render(<UIProviders><Form initialValues={{ connection: {
    host: "hy2.example", port: 443, protocol: "hysteria2",
    tls: { enabled: true, serverName: "hy2.example", alpn: ["h3"] },
  } }} onFinish={(values) => save(normalizeConnection(values.connection as Connection))}>
    <ConnectionFields targetCore="sing-box" />
    <Button type="submit">Save</Button>
  </Form></UIProviders>);
  expect(screen.queryByLabelText("用户 UUID")).toBeNull();
  expect(screen.queryByLabelText("传输方式")).toBeNull();
  expect(screen.queryByLabelText("客户端指纹")).toBeNull();
  expect(screen.getByRole("radio", { name: /^无$/ }).hasAttribute("disabled")).toBe(true);
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("填写 Hysteria2 连接密码")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await userEvent.type(screen.getByLabelText("连接密码"), "synthetic-hy2-password");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toEqual({ host: "hy2.example", port: 443, protocol: "hysteria2", password: "synthetic-hy2-password", tls: { enabled: true, serverName: "hy2.example", alpn: ["h3"] } });
});

it("preserves incompatible Hysteria2 fields until explicit removal and rejects an unsupported core", async () => {
  const save = vi.fn();
  render(<UIProviders><Form initialValues={{ connection: {
    host: "hy2.example", port: 443, protocol: "hysteria2", password: "synthetic",
    uuid: "legacy-uuid", transport: { type: "ws", path: "/retained" },
    tls: { enabled: true, fingerprint: "chrome" },
  } }} onFinish={(values) => save(normalizeConnection(values.connection as Connection))}>
    <ConnectionFields targetCore="xray" />
    <Button type="submit">Save</Button>
  </Form></UIProviders>);
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Hysteria2 不支持当前核心版本，请更换核心或协议。")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  expect(screen.getByRole("button", { name: "移除UUID" })).toBeTruthy();
  expect(screen.getByRole("button", { name: "移除传输参数" })).toBeTruthy();
  await userEvent.click(screen.getByLabelText("协议"));
  expect(screen.getByRole("option", { name: /^Hysteria2$/ }).getAttribute("aria-disabled")).toBe("true");
});

it("requires explicit removal of incompatible values before saving Hysteria2", async () => {
  const save = vi.fn();
  const original = { host: "hy2.example", port: 443, protocol: "hysteria2", password: "synthetic", uuid: "old", transport: { type: "ws", path: "/old" }, tls: { enabled: true, fingerprint: "chrome" } };
  const view = render(<UIProviders><Form initialValues={{ connection: original }} onFinish={(values) => save(normalizeConnection(values.connection as Connection))}>
    <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" />
    <Button type="submit">Save</Button>
  </Form></UIProviders>);
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("请先移除 Hysteria2 不支持的参数。")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  for (const name of ["移除UUID", "移除传输参数", "移除客户端指纹"]) await userEvent.click(screen.getByRole("button", { name }));
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].password).toBe("synthetic");
  expect(save.mock.calls[0][0].tls.enabled).toBe(true);
  expect(save.mock.calls[0][0].transport).toBeUndefined();
  expect(original.transport.path).toBe("/old");
  view.unmount();
  render(<UIProviders><Form initialValues={{ connection: { protocol: "socks" } }}><ConnectionFields server targetCore="managed-sing-box" targetVersion="future" /></Form></UIProviders>);
  await userEvent.click(screen.getByLabelText("协议"));
  expect(screen.getByRole("option", { name: /^Hysteria2$/ }).getAttribute("aria-disabled")).toBe("true");
});

it("keeps unsupported Hysteria2 ALPN visible until removed and only offers h3", async () => {
  const save = vi.fn();
  render(<UIProviders><Form initialValues={{ connection: {
    host: "hy2.example", port: 443, protocol: "hysteria2", password: "synthetic",
    tls: { enabled: true, alpn: ["h2", "h3", "h3"] },
  } }} onFinish={(values) => save(normalizeConnection(values.connection as Connection))}>
    <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" />
    <Button type="submit">Save</Button>
  </Form></UIProviders>);
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("Hysteria 的 ALPN 只能留空或选择一个 h3，请移除其他值或重复项。")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  await userEvent.click(screen.getByRole("button", { name: "移除 h2" }));
  await userEvent.click(screen.getAllByRole("button", { name: "移除 h3" })[0]);
  await userEvent.click(screen.getByLabelText("ALPN"));
  expect(screen.queryByRole("combobox", { name: "搜索选项" })).toBeNull();
  expect(screen.getByRole("option", { name: "h3" })).toBeTruthy();
  expect(screen.queryByRole("option", { name: "h2" })).toBeNull();
  await userEvent.keyboard("{Escape}");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].tls.alpn).toEqual(["h3"]);
});

it("edits AnyTLS with password and ordinary TLS while preserving unsupported fields for explicit removal", async () => {
  const save = vi.fn();
  const original = { protocol: "anytls", host: "anytls.example", port: 443, uuid: "old-uuid", transport: { type: "ws", path: "/old" }, tls: { enabled: true, fingerprint: "chrome", alpn: ["http/1.1"] } };
  expect(normalizeConnection(original as Connection)).toEqual(original);
  render(<UIProviders><Form initialValues={{ connection: original }} onFinish={values => save(normalizeConnection(values.connection as Connection))}>
    <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" />
    <Button type="submit">Save</Button>
  </Form></UIProviders>);
  expect(screen.queryByLabelText("传输方式")).toBeNull();
  expect(screen.queryByLabelText("客户端指纹")).toBeNull();
  expect(screen.queryByRole("radio", { name: "REALITY" })).toBeNull();
  expect(screen.getByRole("radio", { name: /^无$/ }).hasAttribute("disabled")).toBe(true);
  expect(screen.queryByText(/使用 QUIC/)).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  expect(await screen.findByText("填写 AnyTLS 连接密码")).toBeTruthy();
  expect(await screen.findByText("请先移除 AnyTLS 不支持的参数。")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();
  for (const name of ["移除UUID", "移除传输参数", "移除客户端指纹"]) await userEvent.click(screen.getByRole("button", { name }));
  await userEvent.type(screen.getByLabelText("连接密码"), "synthetic-anytls-password");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toEqual({ protocol: "anytls", host: "anytls.example", port: 443, password: "synthetic-anytls-password", tls: { enabled: true, alpn: ["http/1.1"] } });
  expect(original.transport.path).toBe("/old");
});

it.each(["salamander", "gecko"])("edits HY2 %s obfuscation and hopping without dropping other parameters", async (type) => {
 const save=vi.fn();
 render(<UIProviders><Form initialValues={{connection:{host:"hy2.example",port:443,protocol:"hysteria2",password:"synthetic",tls:{enabled:true}}}} onFinish={values=>save(normalizeConnection(values.connection as Connection))}>
  <ConnectionFields targetCore="mihomo" targetVersion="1.19.32" /><Button type="submit">Save</Button>
 </Form></UIProviders>);
 if (type === "gecko") {
  await userEvent.click(screen.getByRole("combobox", {name: "混淆方式"}));
  await userEvent.click(await screen.findByRole("option", {name: /Gecko/}));
  await userEvent.type(screen.getByLabelText("最小包长（字节）"), "600");
  const maximum = screen.getByLabelText("最大包长（字节）");
  await userEvent.type(maximum, "500");
  expect(await screen.findByText("最大包长不能小于最小包长")).toBeTruthy();
  await userEvent.clear(maximum);
  await userEvent.type(maximum, "1100");
 }
 await userEvent.type(screen.getByLabelText(type === "gecko" ? "Gecko 混淆密码" : "Salamander 混淆密码"),"synthetic-obfs");
 await userEvent.type(screen.getByLabelText("上传带宽（Mbps）"),"100");
 await userEvent.type(screen.getByLabelText("跳跃端口"),"443,10000:20000");
 await userEvent.type(screen.getByLabelText("跳跃间隔（秒）"),"30");
 await userEvent.click(screen.getByRole("button",{name:"Save"}));
 await waitFor(()=>expect(save).toHaveBeenCalledOnce());
 expect(save.mock.calls[0][0].hysteria2).toMatchObject({obfs:{type,password:"synthetic-obfs",...(type === "gecko" ? {minPacketSize:600,maxPacketSize:1100} : {})},upMbps:100,serverPorts:["443","10000:20000"],hopIntervalSeconds:30});
});

it("edits TUIC credentials and options without treating it as VLESS", async () => {
 const save=vi.fn();
 render(<UIProviders><Form initialValues={{connection:{host:"tuic.example",port:443,protocol:"tuic",password:"synthetic",uuid:"00000000-0000-4000-8000-000000000001",tls:{enabled:true},tuic:{congestionControl:"bbr",udpRelayMode:"native"}}}} onFinish={values=>save(normalizeConnection(values.connection as Connection))}>
 <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" /><Button type="submit">Save</Button>
 </Form></UIProviders>);
 expect(screen.getByLabelText("用户 UUID")).toBeTruthy();expect(screen.getByLabelText("连接密码")).toBeTruthy();
 expect(screen.queryByLabelText("传输方式")).toBeNull();
 await userEvent.click(screen.getByRole("combobox",{name:"出站网络"}));
 await userEvent.click(await screen.findByRole("option",{name:"仅 UDP"}));
 await userEvent.click(screen.getByRole("switch",{name:"通过流转发 UDP"}));
 await userEvent.type(screen.getByLabelText("客户端心跳间隔"),"3s");
 await userEvent.click(screen.getByRole("switch",{name:"客户端尝试 0-RTT 握手"}));
 await userEvent.type(screen.getByLabelText("QUIC 初始包长（字节）"),"1280");
 await userEvent.click(screen.getByRole("switch",{name:"关闭 QUIC 路径 MTU 探测"}));
 expect(screen.getByRole("combobox",{name:"UDP 转发方式"})).toHaveProperty("disabled",true);
 await userEvent.click(screen.getByRole("button",{name:"Save"}));await waitFor(()=>expect(save).toHaveBeenCalledOnce());
 expect(save.mock.calls[0][0]).toMatchObject({protocol:"tuic",password:"synthetic",uuid:"00000000-0000-4000-8000-000000000001",tuic:{congestionControl:"bbr",network:"udp",udpOverStream:true,zeroRttHandshake:true,heartbeat:"3s",initialPacketSize:1280,disablePathMtuDiscovery:true}});
 expect(save.mock.calls[0][0].tuic.udpRelayMode).toBeUndefined();
});

it("hides Xray listener fallback creation controls while preserving TLS rejection and session resumption", async () => {
  const save = vi.fn();
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient()}><UIProviders>
      <Form initialValues={{
        connection: { protocol: "vless", host: "127.0.0.2", port: 443, tls: { enabled: true, alpn: ["http/1.1"] } },
      }} onFinish={save}>
        <ListenerNetworkFields adapter="routeweaver/managed-xray" version="26.10.31-rw1" protocol="vless" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders></QueryClientProvider>,
  );

  expect(screen.queryByLabelText("默认回落地址")).toBeNull();
  expect(screen.queryByLabelText("默认回落端口")).toBeNull();
  expect(screen.queryByRole("button", { name: "添加回落规则" })).toBeNull();
  await user.click(screen.getByRole("switch", { name: "拒绝未知 SNI" }));
  await user.click(screen.getByRole("switch", { name: "TLS 会话恢复" }));
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toMatchObject({ tlsRejectUnknownSni: true, tlsSessionResumption: true });
});

it("keeps TLS version choices editable after rejecting a reversed range", async () => {
  const save = vi.fn();
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient()}><UIProviders>
      <Form initialValues={{
        connection: { protocol: "trojan", host: "127.0.0.1", port: 443, tls: { enabled: true } },
      }} onFinish={save}>
        <ListenerNetworkFields adapter="routeweaver/managed-sing-box" version="1.14.4-rw1" protocol="trojan" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders></QueryClientProvider>,
  );

  const selectVersion = async (label: string, version: string) => {
    await user.click(screen.getByRole("combobox", { name: label }));
    await user.click(await screen.findByRole("option", { name: version }));
  };
  await user.type(screen.getByRole("spinbutton", { name: "TLS 握手超时（秒）" }), "7");
  await selectVersion("最低 TLS 版本", "TLS 1.3");
  await selectVersion("最高 TLS 版本", "TLS 1.2");
  const submit = screen.getByRole("button", { name: "Save" });
  await user.click(submit);
  expect(await screen.findByText("最高 TLS 版本须大于或等于最低版本")).toBeTruthy();
  expect(save).not.toHaveBeenCalled();

  await selectVersion("最高 TLS 版本", "TLS 1.3");
  await user.click(submit);
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toMatchObject({ tlsMinVersion: "1.3", tlsMaxVersion: "1.3", tlsHandshakeTimeoutSeconds: 7 });
});

it("keeps CA input focused and submits optional client certificate verification", async () => {
  const save = vi.fn();
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient()}><UIProviders>
      <Form initialValues={{
        connection: { protocol: "trojan", host: "127.0.0.1", port: 443, tls: { enabled: true } },
      }} onFinish={save}>
        <ListenerNetworkFields adapter="routeweaver/managed-sing-box" version="1.14.4-rw1" protocol="trojan" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders></QueryClientProvider>,
  );
  const ca = screen.getByLabelText("客户端证书 CA");
  const pem = "-----BEGIN CERTIFICATE-----\nfixture\n-----END CERTIFICATE-----";
  await user.type(ca, pem);
  expect(document.activeElement).toBe(ca);
  expect(ca).toHaveProperty("value", pem);
  await user.click(screen.getByRole("combobox", { name: "客户端证书验证" }));
  await user.click(await screen.findByRole("option", { name: "出示时验证" }));
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toMatchObject({ tlsClientAuth: "verify-if-given", tlsClientCaPem: pem });
});

it("shows padding and bandwidth only after enabling listener multiplex", async () => {
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <UIProviders>
        <Form initialValues={{ connection: { protocol: "vless" } }}>
          <ListenerNetworkFields adapter="routeweaver/managed-sing-box" version="1.14.4-rw1" protocol="vless" />
        </Form>
      </UIProviders>
    </QueryClientProvider>,
  );
  expect(screen.queryByRole("switch", { name: "要求填充" })).toBeNull();
  await user.click(screen.getByRole("switch", { name: "允许多路复用" }));
  await user.click(screen.getByRole("switch", { name: "要求填充" }));
  await user.click(screen.getByRole("switch", { name: "TCP Brutal" }));
  await user.type(screen.getByLabelText("上传带宽（Mbps）"), "50");
  await user.type(screen.getByLabelText("下载带宽（Mbps）"), "100");
  expect(screen.getByRole("switch", { name: "要求填充" }).getAttribute("aria-checked")).toBe("true");
  expect(screen.getByLabelText("上传带宽（Mbps）")).toHaveProperty("value", "50");
  expect(screen.getByLabelText("下载带宽（Mbps）")).toHaveProperty("value", "100");
});

it("submits the selected Naive outbound QUIC options", async () => {
  const user = userEvent.setup();
  const save = vi.fn();
  render(<UIProviders>
    <Form initialValues={{ connection: {
      host: "proxy.example", port: 443, protocol: "naive", username: "fixture",
      password: "fixture-only", tls: { enabled: true }, naiveQuic: true,
    } }} onFinish={(values) => save(normalizeConnection(values.connection as Connection))}>
      <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" />
      <Button type="submit">保存</Button>
    </Form>
  </UIProviders>);
  await user.click(screen.getByRole("combobox", { name: "出站拥塞控制" }));
  await user.click(screen.getByRole("option", { name: "BBRv2" }));
  await user.type(screen.getByLabelText("并发隧道数"), "2");
  await user.click(screen.getByRole("button", { name: "添加请求头" }));
  await user.type(screen.getByLabelText("请求头名称"), "X-Fixture");
  await user.type(screen.getByLabelText("请求头值"), "fixture-header");
  await user.click(screen.getByLabelText("ECH 公开配置"));
  await user.paste("-----BEGIN ECH CONFIGS-----\nAAEC\n-----END ECH CONFIGS-----");
  await user.type(screen.getByLabelText("QUIC 流接收窗口（字节）"), "8388608");
  await user.type(screen.getByLabelText("QUIC 会话接收窗口（字节）"), "20971520");
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({
    protocol: "naive", naiveQuic: true, naiveQuicCongestionControl: "bbr2",
    tls: { enabled: true, echConfig: "AAEC" },
    naiveHeaders: { "X-Fixture": "fixture-header" },
    naiveConcurrency: 2, naiveReceiveWindow: 8388608, naiveQuicSessionReceiveWindow: 20971520,
  })));
});

it("selects a ShadowTLS upstream and saves v1 without a password", async () => {
  const user = userEvent.setup();
  const save = vi.fn();
  const original = { host: "proxy.example", port: 443, protocol: "socks" };
  render(<UIProviders>
    <Form initialValues={{ connection: original }}
      onFinish={values => save(prepareConnectorConnection(original, values.connection as Connection).connection)}>
      <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" shadowTLSConnector />
      <Button type="submit">保存</Button>
    </Form>
  </UIProviders>);
  await user.click(screen.getByRole("combobox", { name: "协议" }));
  await user.click(screen.getByRole("option", { name: "ShadowTLS" }));
  expect(screen.getByLabelText("ShadowTLS 密码")).not.toBeNull();
  await user.click(screen.getByRole("combobox", { name: "ShadowTLS 版本" }));
  await user.click(screen.getByRole("option", { name: "v1" }));
  expect(screen.queryByLabelText("ShadowTLS 密码")).toBeNull();
  await user.click(screen.getByRole("button", { name: "保存" }));
  await waitFor(() => expect(save).toHaveBeenCalledWith(expect.objectContaining({
    protocol: "shadowtls", shadowTlsVersion: 1, tls: expect.objectContaining({ enabled: true }),
  })));
});

it("preserves the stock Xray raw TCP HTTP header selection", async () => {
  const save = vi.fn();
  render(<UIProviders><Form initialValues={{ connection: {
    protocol: "vmess", host: "proxy.example", port: 443,
    uuid: "00000000-0000-4000-8000-000000000001", transport: { type: "tcp" },
  } }} onFinish={values => save(normalizeConnection(values.connection as Connection))}>
    <ConnectionFields targetCore="xray" targetVersion="26.10.31" />
    <Button type="submit">Save</Button>
  </Form></UIProviders>);
  await userEvent.click(screen.getByRole("switch", { name: "使用 HTTP 头" }));
  await userEvent.type(screen.getByLabelText("HTTP 请求路径"), "/fixture");
  await userEvent.click(screen.getByRole("combobox", { name: "HTTP 请求方法" }));
  await userEvent.click(await screen.findByRole("option", { name: "POST" }));
  await userEvent.click(screen.getByRole("button", { name: "添加请求头" }));
  await userEvent.type(screen.getByLabelText("请求头名称"), "X-Fixture");
  await userEvent.type(screen.getByLabelText("请求头值"), "sample");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].transport).toEqual({ type: "tcp", tcpHttpHeader: true, tcpHttpMethod: "POST", tcpHttpPath: "/fixture", headers: { "X-Fixture": "sample" } });
});

it("saves raw TCP HTTP response headers on the managed Xray listener", async () => {
  const save = vi.fn();
  render(<UIProviders><Form initialValues={{ connection: {
    protocol: "vmess", host: "proxy.example", port: 443,
    transport: { type: "tcp", tcpHttpHeader: true, tcpHttpResponseHeaders: { "X-Fixture": "existing" } },
  } }} onFinish={values => save(normalizeConnection(values.connection as Connection))}>
    <ConnectionFields server authentication="principals" targetCore="routeweaver/managed-xray" targetVersion="26.10.31-rw1" />
    <Button type="submit">Save</Button>
  </Form></UIProviders>);
  const responseValue = await screen.findByLabelText("响应头值");
  expect((responseValue as HTMLInputElement).value).toBe("existing");
  await userEvent.clear(responseValue);
  await userEvent.type(responseValue, "updated{enter}alternate");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].transport).toEqual({
    type: "tcp", tcpHttpHeader: true, tcpHttpResponseHeaderValues: { "X-Fixture": ["updated", "alternate"] },
  });
});

it("clears obsolete SOCKS UDP fragmentation while preserving the idle timeout", async () => {
  const save = vi.fn();
  render(
    <QueryClientProvider client={new QueryClient()}><UIProviders>
      <Form initialValues={{ udp: { fragment: false, timeoutSeconds: 17 } }} onFinish={save}>
        <ListenerNetworkFields adapter="routeweaver/managed-sing-box" version="1.14.4-rw1" protocol="socks" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders></QueryClientProvider>,
  );
  expect(screen.queryByLabelText("UDP 分片")).toBeNull();
  await userEvent.click(screen.getByRole("button", { name: "清除不支持的设置" }));
  await userEvent.click(screen.getByRole("button", { name: "UDP 设置" }));
  expect(screen.getByLabelText("UDP NAT 超时（秒）")).toHaveProperty("value", "17");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].udp).toEqual({ timeoutSeconds: 17, fragment: undefined });
});

it("preserves explicit UDP fragmentation off on a sing-box Shadowsocks listener", async () => {
  const save = vi.fn();
  render(
    <QueryClientProvider client={new QueryClient()}><UIProviders>
      <Form initialValues={{ udp: { timeoutSeconds: 29 } }} onFinish={save}>
        <ListenerNetworkFields adapter="routeweaver/managed-sing-box" version="1.14.4-rw1" protocol="shadowsocks" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders></QueryClientProvider>,
  );
  await userEvent.click(screen.getByRole("button", { name: "UDP 设置" }));
  await userEvent.click(screen.getByRole("combobox", { name: "UDP 分片" }));
  await userEvent.click(screen.getByRole("option", { name: "关闭" }));
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].udp).toEqual({ timeoutSeconds: 29, fragment: false });
});

it("saves a sing-box listener interface", async () => {
  const save = vi.fn();
  render(
    <QueryClientProvider client={new QueryClient()}><UIProviders>
      <Form onFinish={save}>
        <ListenerNetworkFields adapter="routeweaver/managed-sing-box" version="1.14.4-rw1" protocol="socks" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders></QueryClientProvider>,
  );
  await userEvent.type(screen.getByRole("textbox", { name: "监听网卡" }), "eth0");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].listenInterface).toBe("eth0");
});

it("saves selected protocols for listener traffic sniffing", async () => {
  const save = vi.fn();
  render(
    <QueryClientProvider client={new QueryClient()}><UIProviders>
      <Form onFinish={save}>
        <ListenerNetworkFields adapter="routeweaver/managed-xray" version="26.10.31-rw1" protocol="socks" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders></QueryClientProvider>,
  );
  await userEvent.click(screen.getByRole("switch", { name: "识别流量协议与域名" }));
  await userEvent.click(screen.getByRole("combobox", { name: "用于域名分流的协议" }));
  await userEvent.click(screen.getByRole("option", { name: "TLS" }));
  await userEvent.keyboard("{Escape}");
  await userEvent.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toMatchObject({ sniff: true, sniffProtocols: ["tls"] });
});

it("reads a local SSH key into the connection and preserves it on a failed file read", async () => {
  const save = vi.fn();
  const user = userEvent.setup();
  render(
    <UIProviders>
      <Form initialValues={{ connection: {
        protocol: "ssh", host: "ssh.example", port: 22, username: "user", sshHostKey: "fixture-host-key",
      } }} onFinish={save}>
        <ConnectionFields targetCore="routeweaver/managed-sing-box" targetVersion="1.14.4-rw1" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  const picker = screen.getByLabelText("读取 SSH 私钥文件");
  const key = "fixture private key";
  const file = new File([key], "id_ed25519");
  let finishRead!: (value: string) => void;
  Object.defineProperty(file, "text", { value: () => new Promise<string>(resolve => { finishRead = resolve; }) });
  await user.upload(picker, file);
  await screen.findByText("正在读取 SSH 私钥");
  await user.click(screen.getByRole("button", { name: "Save" }));
  expect(save).not.toHaveBeenCalled();
  finishRead(key);
  await waitFor(() => expect(screen.getByLabelText("SSH 私钥")).toHaveProperty("value", key));

  const unreadable = new File(["fixture"], "unreadable");
  Object.defineProperty(unreadable, "text", { value: async () => { throw new Error("read failed"); } });
  await user.upload(picker, unreadable);
  await screen.findByText("无法读取 SSH 私钥文件");
  expect(screen.getByLabelText("SSH 私钥")).toHaveProperty("value", key);
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledTimes(1));
  expect(save.mock.calls[0][0].connection.sshPrivateKey).toBe(key);
});


it("renders and saves sing-box outbound TLS advanced options while hiding spoof on REALITY and hiding options on Naive and QUIC", async () => {
  const save = vi.fn();
  const user = userEvent.setup();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            protocol: "vless",
            host: "edge.example",
            port: 443,
            uuid: "00000000-0000-4000-8000-000000000001",
            tls: { enabled: true, serverName: "edge.example" },
          },
        }}
        onFinish={(values) => save(normalizeConnection(values.connection as Connection))}
      >
        <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );

  await user.click(screen.getByRole("button", { name: "TLS 进阶选项（sing-box）" }));
  await user.click(screen.getByRole("switch", { name: "TLS 分片（Fragment）" }));
  await user.type(screen.getByLabelText("分片回退延迟"), "300ms");
  await user.click(screen.getByRole("switch", { name: "记录层分片（Record Fragment）" }));
  await user.click(screen.getByRole("switch", { name: "内核发送加速（kTLS TX）" }));
  await user.click(screen.getByRole("switch", { name: "内核接收加速（kTLS RX）" }));
  await user.type(screen.getByLabelText("TLS 伪装域名（Spoof）"), "decoy.example");
  await user.click(screen.getByRole("combobox", { name: "TLS 伪装模式" }));
  await user.click(await screen.findByRole("option", { name: "wrong-sequence" }));

  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].tls).toMatchObject({
    enabled: true,
    fragment: true,
    fragmentFallbackDelay: "300ms",
    recordFragment: true,
    kernelTx: true,
    kernelRx: true,
    spoof: "decoy.example",
    spoofMethod: "wrong-sequence",
  });

  cleanup();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            protocol: "vless",
            host: "edge.example",
            port: 443,
            uuid: "00000000-0000-4000-8000-000000000001",
            tls: { enabled: true, serverName: "edge.example", reality: { publicKey: "pk", shortId: "aa" } },
          },
        }}
      >
        <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" />
      </Form>
    </UIProviders>,
  );
  await user.click(screen.getByRole("button", { name: "TLS 进阶选项（sing-box）" }));
  expect(screen.getByRole("switch", { name: "TLS 分片（Fragment）" })).toBeTruthy();
  expect(screen.queryByLabelText("TLS 伪装域名（Spoof）")).toBeNull();

  cleanup();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            protocol: "naive",
            host: "naive.example",
            port: 443,
            username: "u",
            password: "p",
            tls: { enabled: true, serverName: "naive.example" },
          },
        }}
      >
        <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" />
      </Form>
    </UIProviders>,
  );
  expect(screen.queryByRole("button", { name: "TLS 进阶选项（sing-box）" })).toBeNull();
});

it("supports sing-box HTTP timeouts and gRPC keepalive on client outbounds while hiding them on managed listeners", async () => {
  const save = vi.fn();
  const user = userEvent.setup();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            protocol: "vless",
            host: "edge.example",
            port: 8443,
            uuid: "00000000-0000-4000-8000-000000000001",
            transport: { type: "http", path: "/h2" },
          },
        }}
        onFinish={(values) => save(normalizeConnection(values.connection as Connection))}
      >
        <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  await user.type(screen.getByLabelText("HTTP 空闲超时（秒）"), "45");
  await user.type(screen.getByLabelText("HTTP 探测超时（秒）"), "15");
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0].transport).toMatchObject({
    type: "http",
    httpIdleTimeoutSeconds: 45,
    httpPingTimeoutSeconds: 15,
  });

  cleanup();
  const saveGrpc = vi.fn();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            protocol: "vless",
            host: "edge.example",
            port: 8443,
            uuid: "00000000-0000-4000-8000-000000000001",
            transport: { type: "grpc", serviceName: "svc" },
          },
        }}
        onFinish={(values) => saveGrpc(normalizeConnection(values.connection as Connection))}
      >
        <ConnectionFields targetCore="sing-box" targetVersion="1.14.4" />
        <Button type="submit">Save</Button>
      </Form>
    </UIProviders>,
  );
  await user.type(screen.getByLabelText("空闲间隔（秒）"), "30");
  await user.type(screen.getByLabelText("探测超时（秒）"), "10");
  await user.click(screen.getByRole("switch", { name: "没有活动流时也探测" }));
  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(saveGrpc).toHaveBeenCalledOnce());
  expect(saveGrpc.mock.calls[0][0].transport).toMatchObject({
    type: "grpc",
    grpcKeepalive: { idleSeconds: 30, timeoutSeconds: 10, permitWithoutStream: true },
  });

  cleanup();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            protocol: "vless",
            host: "0.0.0.0",
            port: 8443,
            transport: { type: "grpc", serviceName: "svc" },
          },
        }}
      >
        <ConnectionFields server authentication="principals" targetCore="routeweaver/managed-sing-box" targetVersion="1.14.4-rw1" />
      </Form>
    </UIProviders>,
  );
  expect(screen.queryByLabelText("空闲间隔（秒）")).toBeNull();
  expect(screen.queryByLabelText("HTTP 空闲超时（秒）")).toBeNull();

  cleanup();
  render(
    <UIProviders>
      <Form
        initialValues={{
          connection: {
            protocol: "vless",
            host: "0.0.0.0",
            port: 8443,
            transport: { type: "grpc", serviceName: "svc" },
          },
        }}
      >
        <ConnectionFields server authentication="principals" targetCore="routeweaver/managed-xray" targetVersion="26.10.31-rw1" />
      </Form>
    </UIProviders>,
  );
  expect(screen.queryByLabelText("空闲间隔（秒）")).toBeNull();
});

it("renders inbound sing-box TLS key pin, dynamic certificate provider, and Trojan ALPN fallbacks", async () => {
  const save = vi.fn();
  const user = userEvent.setup();
  render(
    <QueryClientProvider client={new QueryClient()}>
      <UIProviders>
        <Form
          initialValues={{
            connection: {
              protocol: "trojan",
              host: "0.0.0.0",
              port: 443,
              tls: { enabled: true, serverName: "trojan.example", alpn: ["h2", "http/1.1"] },
            },
          }}
          onFinish={save}
        >
          <ListenerNetworkFields adapter="routeweaver/managed-sing-box" protocol="trojan" version="1.14.4-rw1" />
          <Button type="submit">Save</Button>
        </Form>
      </UIProviders>
    </QueryClientProvider>,
  );

  await user.click(screen.getByRole("switch", { name: "内核发送加速（kTLS TX）" }));
  await user.type(screen.getByLabelText("客户端公钥 SHA-256 固定"), "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=");
  await user.click(screen.getByRole("combobox", { name: "动态证书提供方（sing-box）" }));
  await user.click(await screen.findByRole("option", { name: "内联 Cloudflare Origin CA" }));
  await user.type(screen.getByLabelText("证书域名"), "trojan.example");
  await user.type(screen.getByLabelText("Origin CA Key"), "synthetic-origin-ca-key");

  await user.type(screen.getByLabelText("默认回落地址"), "127.0.0.1");
  await user.type(screen.getByLabelText("默认回落端口"), "8080");
  await user.click(screen.getByRole("button", { name: "添加回落规则" }));
  await user.click(screen.getByRole("combobox", { name: "ALPN" }));
  await user.click(await screen.findByRole("option", { name: "h2" }));
  await user.type(screen.getByLabelText("目标地址"), "127.0.0.1");
  await user.type(screen.getByLabelText("目标端口"), "8444");
  expect(screen.queryByLabelText("发送 PROXY 协议头")).toBeNull();
  expect(screen.queryByLabelText("SNI")).toBeNull();
  expect(screen.queryByLabelText("请求路径")).toBeNull();

  await user.click(screen.getByRole("button", { name: "Save" }));
  await waitFor(() => expect(save).toHaveBeenCalledOnce());
  expect(save.mock.calls[0][0]).toMatchObject({
    tlsKernelTx: true,
    tlsClientPublicKeySha256: ["AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA="],
    tlsCertificateProviderConfig: {
      domain: ["trojan.example"],
      originCaKey: "synthetic-origin-ca-key",
    },
    fallbackHost: "127.0.0.1",
    fallbackPort: 8080,
    fallbacks: [{ alpn: "h2", host: "127.0.0.1", port: 8444 }],
  });
});