// @vitest-environment jsdom
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { expect, it, vi } from "vitest";
import { UIProviders } from "./ui-patterns/providers";
import { SubscriptionDeliverySettings } from "./SubscriptionDeliverySettings";

it("saves the refresh interval independently and keeps an invalid draft out of the API", async () => {
  const client = new QueryClient();
  let settings = { refreshHours: 6, revision: 4 };
  const fetchSettings = vi.fn(async (_url: string, options?: RequestInit) => {
    if (options?.method === "PUT") {
      const payload = JSON.parse(String(options.body));
      settings = { ...settings, ...payload, revision: payload.revision + 1 };
      return Response.json(settings);
    }
    return Response.json(settings);
  });
  vi.stubGlobal("fetch", fetchSettings);
  vi.stubGlobal("matchMedia", () => ({ matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} }));
  try {
    render(<QueryClientProvider client={client}><UIProviders><SubscriptionDeliverySettings /></UIProviders></QueryClientProvider>);
    const user = userEvent.setup();
    const interval = await screen.findByRole("textbox", { name: "建议刷新间隔（小时）" });
    expect(interval).toHaveProperty("value", "6");
    // An unchanged setting shows no save command; it appears with the edit.
    expect(screen.queryByRole("button", { name: "保存刷新间隔" })).toBeNull();
    await user.clear(interval);
    await user.type(interval, "0");
    const save = screen.getByRole("button", { name: "保存刷新间隔" });
    expect(save).toHaveProperty("disabled", true);
    expect(fetchSettings).toHaveBeenCalledTimes(1);
    await user.clear(interval);
    await user.type(interval, "24");
    await user.click(save);
    await screen.findByText("刷新间隔已保存");
    const [url, options] = fetchSettings.mock.calls[1];
    expect(url).toBe("/api/admin/subscription-delivery");
    expect(JSON.parse(String(options?.body))).toEqual({ refreshHours: 24, revision: 4 });
    expect(interval).toHaveProperty("value", "24");
    await user.type(screen.getByRole("textbox", { name: "支持链接" }), "https://example.com/help");
    await user.click(screen.getByRole("button", { name: "保存支持链接" }));
    await screen.findByText("支持链接已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[2][1]?.body))).toEqual({
      supportURL: "https://example.com/help", revision: 5,
    });
    expect(interval).toHaveProperty("value", "24");
    const toggle = screen.getByRole("switch", { name: "使用内建订阅说明页" });
    await user.click(toggle);
    await user.click(screen.getByRole("button", { name: "保存说明页设置" }));
    await screen.findByText("说明页设置已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[3][1]?.body))).toEqual({
      builtInProfilePage: true, revision: 6,
    });
    expect(screen.queryByRole("textbox", { name: "订阅说明页链接" })).toBeNull();
    await user.type(screen.getByRole("textbox", { name: "订阅公告" }), "维护通知{enter}今晚更新");
    await user.click(screen.getByRole("button", { name: "保存公告" }));
    await screen.findByText("订阅公告已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[4][1]?.body))).toEqual({
      announcement: "维护通知\n今晚更新", revision: 7,
    });
    await user.click(screen.getByRole("switch", { name: "自动识别客户端格式" }));
    await user.click(screen.getByRole("button", { name: "保存格式识别设置" }));
    await screen.findByText("格式识别设置已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[5][1]?.body))).toEqual({
      detectClientFormat: true, revision: 8,
    });
    await user.type(screen.getByRole("textbox", { name: "Xray JSON 客户端匹配" }), "^XrayFixture/");
    await user.click(screen.getByRole("button", { name: "保存客户端匹配" }));
    await screen.findByText("客户端匹配已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[6][1]?.body))).toEqual({
      xrayClientPattern: "^XrayFixture/", revision: 9,
    });
    await user.type(screen.getByRole("textbox", { name: "Mihomo 客户端匹配" }), "^CustomClash/");
    await user.click(screen.getByRole("button", { name: "保存 Mihomo 匹配" }));
    await screen.findByText("Mihomo 匹配已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[7][1]?.body))).toEqual({
      mihomoClientPattern: "^CustomClash/", revision: 10,
    });
    await user.type(screen.getByRole("textbox", { name: "sing-box 客户端匹配" }), "^CustomBox/");
    await user.click(screen.getByRole("button", { name: "保存 sing-box 匹配" }));
    await screen.findByText("sing-box 匹配已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[8][1]?.body))).toEqual({
      singBoxClientPattern: "^CustomBox/", revision: 11,
    });
    await user.type(screen.getByRole("textbox", { name: "Base64 客户端匹配" }), "^CustomNodeClient/");
    await user.click(screen.getByRole("button", { name: "保存 Base64 匹配" }));
    await screen.findByText("Base64 匹配已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[9][1]?.body))).toEqual({
      base64ClientPattern: "^CustomNodeClient/", revision: 12,
    });
    await user.type(screen.getByRole("textbox", { name: "纯文本节点列表客户端匹配" }), "^PlainNodeClient/");
    await user.click(screen.getByRole("button", { name: "保存纯文本匹配" }));
    await screen.findByText("纯文本匹配已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[10][1]?.body))).toEqual({
      rawLinksClientPattern: "^PlainNodeClient/", revision: 13,
    });
  } finally {
    cleanup();
    client.clear();
    vi.unstubAllGlobals();
  }
});

it("saves custom response headers and gzip delivery settings", async () => {
  const client = new QueryClient();
  let settings: Record<string, unknown> = { refreshHours: 6, revision: 2 };
  const fetchSettings = vi.fn(async (_url: string, options?: RequestInit) => {
    if (options?.method === "PUT") {
      const payload = JSON.parse(String(options.body));
      settings = { ...settings, ...payload, revision: Number(payload.revision) + 1 };
    }
    return Response.json(settings);
  });
  vi.stubGlobal("fetch", fetchSettings);
  vi.stubGlobal("matchMedia", () => ({ matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} }));
  try {
    render(<QueryClientProvider client={client}><UIProviders><SubscriptionDeliverySettings /></UIProviders></QueryClientProvider>);
    const user = userEvent.setup();
    const headers = await screen.findByRole("textbox", { name: "自定义响应头" });
    await user.type(headers, "X-Subscription-Source: RouteWeaver");
    await user.click(screen.getByRole("button", { name: "保存响应头" }));
    await screen.findByText("响应头已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[1][1]?.body))).toEqual({
      responseHeaders: { "X-Subscription-Source": "RouteWeaver" }, revision: 2,
    });
    await user.click(screen.getByRole("switch", { name: "压缩订阅响应" }));
    await user.click(screen.getByRole("button", { name: "保存压缩设置" }));
    await screen.findByText("压缩设置已保存");
    expect(JSON.parse(String(fetchSettings.mock.calls[2][1]?.body))).toEqual({ gzipCompression: true, revision: 3 });
  } finally {
    cleanup();
    client.clear();
    vi.unstubAllGlobals();
  }
});
