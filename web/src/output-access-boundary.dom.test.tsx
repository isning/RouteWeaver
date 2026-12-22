// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  act,
  fireEvent,
  cleanup,
  render,
  screen,
  within,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { UIProviders } from "./ui-patterns/providers";
import {
  QueryClient,
  QueryClientProvider,
  onlineManager,
} from "@tanstack/react-query";
import type { ReactNode } from "react";
import { useState } from "react";
import type { Output } from "./types";
import { AccessSubscription } from "./SubscriptionAccess";
import { emptyProfile } from "./model";
function mount(node: ReactNode, seed?: { id: string; access: unknown }) {
  const client = new QueryClient({
    defaultOptions: {
      queries: { retry: false },
      mutations: { retry: false },
    },
  });
  if (seed) client.setQueryData(["output-access", seed.id], seed.access);
  return render(
    <QueryClientProvider client={client}>
      <UIProviders>{node}</UIProviders>
    </QueryClientProvider>,
  );
}
beforeEach(() => {
  onlineManager.setOnline(true);
  history.replaceState(null, "", "#subscriptions");
  vi.spyOn(window, "scrollTo").mockImplementation(() => {});
  vi.stubEnv("NODE_ENV", "development");
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: vi.fn(() => ({
      matches: false,
      addListener() {},
      removeListener() {},
      addEventListener() {},
      removeEventListener() {},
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
  const original = window.getComputedStyle;
  vi.spyOn(window, "getComputedStyle").mockImplementation((element) =>
    original(element),
  );
});
afterEach(() => {
  onlineManager.setOnline(true);
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.unstubAllEnvs();
});

const json = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json" },
  });

// The rendered-box seam enables rc focusable selection in jsdom, not browser geometry.
it.each(["feed", "bundle"] as const)(
  "wraps the rendered %s access task around its native download link without activating it",
  async (delivery) => {
    vi.spyOn(HTMLElement.prototype, "getBoundingClientRect").mockImplementation(
      function (this: HTMLElement) {
        let shown = true;
        for (
          let node: HTMLElement | null = this;
          node;
          node = node.parentElement
        ) {
          if (node.hidden || getComputedStyle(node).display === "none")
            shown = false;
        }
        return {
          x: 0,
          y: 0,
          top: 0,
          left: 0,
          right: shown ? 100 : 0,
          bottom: shown ? 40 : 0,
          width: shown ? 100 : 0,
          height: shown ? 40 : 0,
          toJSON() {
            return {};
          },
        };
      },
    );
    const output: Output = {
      id: "phone",
      name: "Phone",
      profileId: "shared",
      target: emptyProfile().target,
      mode: "full",
      status: "published",
      delivery,
    };
    const requests: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url, init) => {
        const method = init?.method || "GET";
        requests.push(`${method} ${String(url)}`);
        if (method !== "GET" || !String(url).endsWith("/phone/access"))
          throw new Error(`Unexpected request ${method} ${url}`);
        return json(
          delivery === "bundle"
            ? { delivery, downloadPath: "/bundles/synthetic.zip" }
            : { delivery, feedPath: "/feeds/synthetic" },
        );
      }),
    );
    const onClose = vi.fn();
    mount(<AccessSubscription output={output} onClose={onClose} />);
    const dialog = await screen.findByRole("dialog", { name: "获取「Phone」" });
    if (delivery === "feed") {
      expect(within(dialog).queryByRole("link", { name: /下载/ })).toBeNull();
    }
    const primaryAction = await within(dialog).findByRole(
      delivery === "bundle" ? "link" : "button",
      {
        name: delivery === "bundle" ? "下载配置与规则文件" : "复制订阅链接",
      },
    );
    const activate = vi.fn();
    primaryAction.addEventListener("click", activate);
    const close = within(dialog).getByRole("button", { name: "关闭" });
    expect(close).toBeTruthy();
    primaryAction.focus();
    fireEvent.keyDown(primaryAction, { key: "Tab" });
    fireEvent.keyDown(close, { key: "Tab", shiftKey: true });
    expect(activate).not.toHaveBeenCalled();
    expect(onClose).not.toHaveBeenCalled();
    expect(requests).toEqual(["GET /api/me/outputs/phone/access"]);
  },
);

it("shows subscription device policy and saves the selected limit", async () => {
  const output: Output = {
    id: "phone", name: "Phone", profileId: "shared",
    target: emptyProfile().target, mode: "full", status: "published",
    delivery: "feed", deviceLimit: 2, registeredDevices: 1,
  };
  const calls: Array<{ path: string; method: string; body?: string }> = [];
  vi.stubGlobal("fetch", vi.fn(async (url, init) => {
    const path = String(url);
    const method = init?.method || "GET";
    calls.push({ path, method, body: init?.body as string | undefined });
    if (path.endsWith("/phone/access"))
      return json({ delivery: "feed", feedPath: "/feeds/synthetic" });
    if (path.endsWith("/phone/devices"))
      return json({ deviceLimit: 2, devices: [{ id: "device-123", firstSeen: "2026-11-20T00:00:00Z", lastSeen: "2026-11-21T00:00:00Z", os: "linux", model: "local device" }] });
    if (path.endsWith("/phone/device-limit") && method === "PUT")
      return json({ ...output, deviceLimit: JSON.parse(String(init?.body)).limit });
    throw new Error(`Unexpected request ${method} ${path}`);
  }));
  mount(<AccessSubscription output={output} onClose={() => {}} />);
  const dialog = await screen.findByRole("dialog");
  await within(dialog).findByRole("textbox", { name: "订阅链接" });
  await userEvent.click(within(dialog).getByRole("button", { name: "订阅拉取名额" }));
  expect(await within(dialog).findByText(/只限制订阅配置获取，不限制已导入配置的连接/)).toBeTruthy();
  expect(within(dialog).getByText(/账号在线 IP 上限按跨入口 IP 单独执行/)).toBeTruthy();
  expect(await within(dialog).findByText("local device，linux")).toBeTruthy();
  await userEvent.click(within(dialog).getByRole("button", { name: "保存限制" }));
  await waitFor(() => expect(calls.some((call) => call.method === "PUT" && call.path.endsWith("/phone/device-limit"))).toBe(true));
  const save = calls.find((call) => call.method === "PUT" && call.path.endsWith("/phone/device-limit"));
  expect(JSON.parse(save?.body || "{}")).toEqual({ limit: 2 });
});
