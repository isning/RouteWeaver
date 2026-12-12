// @vitest-environment jsdom
import { afterEach, beforeAll, expect, it, vi } from "vitest";
import {
  act,
  cleanup,
  fireEvent,
  render,
  screen,
  within,
  waitFor,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { UIProviders } from "./ui-patterns/providers";
import { NetworkMonitor } from "./NetworkMonitor";
import { hasUnsavedChanges } from "./navigation";
const host = { id: "host", name: "Test node", address: "8.8.8.8" };
const base = () => ({
  hostId: "host",
  revision: 0,
  enabled: false,
  notify: true,
  intervalMinutes: 5,
  protocol: "tcp",
  port: 443,
  target: host.address,
  currentTarget: host.address,
  requiresReview: false,
  queued: false,
  history: [] as any[],
});
const json = (value: unknown, status = 200) =>
  new Response(JSON.stringify(value), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const clients: QueryClient[] = [];
beforeAll(() =>
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
  })),
);
afterEach(() => {
  cleanup();
  clients.splice(0).forEach((c) => c.clear());
  vi.unstubAllGlobals();
});
function mount() {
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  clients.push(client);
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <NetworkMonitor host={host} />
      </UIProviders>
    </QueryClientProvider>,
  );
  return client;
}
it("never starts traffic by opening the monitor and saves the explicit consent before a manual check", async () => {
  let state = base();
  const writes: { url: string; body: any }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      if (init?.method) {
        const body = JSON.parse(String(init.body));
        writes.push({ url: String(url), body });
        state = {
          ...state,
          ...(init.method === "PUT" ? body : { queued: true }),
          revision: state.revision + 1,
        };
        return json(state, init.method === "POST" ? 202 : 200);
      }
      return json(state);
    }),
  );
  mount();
  const user = userEvent.setup();
  await screen.findByRole("button", { name: "设置监控" });
  expect(writes).toEqual([]);
  expect(screen.queryByRole("button", { name: "立即检查" })).toBeNull();
  expect(screen.queryByRole("dialog", { name: "监控设置" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "设置监控" }));
  expect(screen.getByRole("dialog", { name: "监控设置" })).toBeTruthy();
  expect(
    screen.getByText(/监控地址和检测端口会提交给 Globalping/),
  ).toBeTruthy();
  await user.type(screen.getByLabelText("监控 IP"), "1.1.1.1");
  await user.click(screen.getByRole("button", { name: "添加探针" }));
  await user.type(screen.getByLabelText("探针 1 名称"), "北京电信");
  await user.type(screen.getByLabelText("探针 1 城市"), "Beijing");
  await user.type(screen.getByLabelText("探针 1 网络 ASN"), "4134");
  expect(screen.queryByRole("button", { name: "重新读取设置" })).toBeNull();
  await user.click(screen.getByRole("button", { name: "保存监控设置" }));
  await screen.findByText("监控设置已保存");
  expect(screen.getByRole("heading", { name: "北京电信" })).toBeTruthy();
  expect(writes).toHaveLength(1);
  expect(writes[0].body).toEqual({
    enabled: false,
    notify: true,
    intervalMinutes: 5,
    protocol: "tcp",
    port: 443,
    monitorIp: "1.1.1.1",
    probes: [{ id: expect.any(String), name: "北京电信", country: "CN", city: "Beijing", asn: 4134 }],
    expectedRevision: 0,
  });
  await user.click(screen.getByRole("button", { name: "立即检查" }));
  await screen.findByText("已提交检查");
  expect(writes[1].url).toBe("/api/admin/hosts/host/network-monitor/check");
  expect(writes[1].body).toEqual({ expectedRevision: 1 });
  expect(screen.getByRole("button", { name: "检测中" })).toHaveProperty(
    "disabled",
    true,
  );
});
it.each([400, 409, 500])(
  "retains editing input after a %s failure without replaying",
  async (status) => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_url, init) =>
        init?.method
          ? json({ detail: "failed" }, status)
          : json({ ...base(), revision: 1 }),
      ),
    );
    mount();
    const user = userEvent.setup();
    await user.click(await screen.findByRole("button", { name: "设置监控" }));
    const input = await screen.findByLabelText("检测端口");
    fireEvent.change(input, { target: { value: "8443" } });
    await user.click(screen.getByRole("button", { name: "保存监控设置" }));
    await screen.findByRole("alert");
    expect(input).toHaveProperty("value", "8443");
    expect(hasUnsavedChanges()).toBe(true);
    expect(vi.mocked(fetch).mock.calls.filter(([, init]) => init?.method === "PUT")).toHaveLength(1);

  },
);
it("does not replace the focused partial input when a background observation arrives", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => json({ ...base(), revision: 1 })),
  );
  const client = mount();
  await userEvent.click(await screen.findByRole("button", { name: "设置监控" }));
  const input = await screen.findByLabelText("检测端口");
  input.focus();
  fireEvent.change(input, { target: { value: "8e" } });
  await act(async () =>
    client.setQueryData(["network-monitor", "host"], {
      ...base(),
      revision: 2,
      history: [
        {
          at: new Date().toISOString(),
          target: host.address,
          port: 443,
          protocol: "tcp",
          results: [{ carrier: "telecom", status: "up", latencyMs: 30 }],
        },
      ],
    }),
  );
  expect(screen.getByLabelText("检测端口")).toBe(input);
  expect(document.activeElement).toBe(input);
  expect(input).toHaveProperty("value", "8e");
});
it("keeps missing probes distinct from failed nodes and excludes unknown results from availability", async () => {
  const at = new Date().toISOString();
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      json({
        ...base(),
        revision: 1,
        history: [
          {
            at,
            target: host.address,
            port: 443,
            protocol: "tcp",
            results: [
              { carrier: "telecom", status: "unknown", code: "no-probe" },
              { carrier: "unicom", status: "down", loss: 100 },
              {
                carrier: "mobile",
                status: "up",
                latencyMs: 25,
                city: "Guangzhou",
                asn: 9808,
              },
            ],
          },
        ],
      }),
    ),
  );
  mount();
  await screen.findByRole("heading", { name: "连通性监控" });
  const results = within(
    screen.getByRole("region", { name: "连通性检测结果" }),
  );
  expect(await results.findByRole("button", { name: /中国电信.*暂无匹配的探针/ })).toBeTruthy();
  expect(results.getByLabelText("中国电信观测可用率 —")).toBeTruthy();
  expect(results.getByLabelText("中国联通观测可用率 0.0%")).toBeTruthy();
  expect(results.getByLabelText("中国移动观测可用率 100.0%")).toBeTruthy();
  expect(results.getByText("Guangzhou")).toBeTruthy();
  expect(results.getByText("未连通")).toBeTruthy();
});
it("shows an actionable retry after a failed initial read rather than invented healthy states", async () => {
  let fail = true;
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      fail ? json({ detail: "read unavailable" }, 503) : json(base()),
    ),
  );
  mount();
  await screen.findByText("read unavailable");
  expect(screen.queryByText("可达")).toBeNull();
  fail = false;
  await userEvent.click(screen.getByRole("button", { name: "重试" }));
  await screen.findByRole("button", { name: "设置监控" });
});
it("changes checking frequency without losing the draft", async () => {
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => json(base())),
  );
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "设置监控" }));
  await screen.findByLabelText("定时监控");
  await user.click(screen.getByLabelText("定时监控"));
  expect(screen.getByLabelText("定时监控").getAttribute("aria-checked")).toBe(
    "true",
  );
  expect(hasUnsavedChanges()).toBe(true);
  expect(
    within(screen.getByRole("form", { name: "连通性监控设置" })).getByLabelText(
      "检查频率",
    ),
  ).toBeTruthy();
});
it("draws latency trends with gaps and never substitutes zero latency for unknown observations", async () => {
  const now = Date.now();
  const history = [20, undefined, 40].map((ms, i) => ({
    at: new Date(now - (2 - i) * 300000).toISOString(),
    target: host.address,
    port: 443,
    protocol: "tcp",
    results: [
      {
        carrier: "telecom",
        status: ms === undefined ? "unknown" : "up",
        ...(ms === undefined ? { code: "no-probe" } : { latencyMs: ms }),
      },
    ],
  }));
  vi.stubGlobal(
    "fetch",
    vi.fn(async () => json({ ...base(), revision: 1, history })),
  );
  mount();
  const chart = await screen.findByRole("img", { name: /各探针延迟对比/ });
  expect(
    chart
      .querySelector('[data-series="telecom"] path')!
      .getAttribute("d")
      ?.match(/M/g),
  ).toHaveLength(2);
  expect(
    chart.querySelector('[data-series="telecom"] path')!.getAttribute("d"),
  ).not.toContain("L");
  expect(
    chart.querySelector('[data-series="mobile"] path')!.getAttribute("d"),
  ).toBe("");
  expect(chart.querySelectorAll('[data-series="mobile"] circle')).toHaveLength(
    0,
  );
  expect(screen.queryByText(/次有效检测/)).toBeNull();
  expect(screen.queryByRole("slider")).toBeNull();
  fireEvent.focus(chart);
  fireEvent.keyDown(chart, { key: "ArrowLeft" });
  expect(screen.getByRole("tooltip").textContent).toContain("中国电信无结果");
  fireEvent.keyDown(chart, { key: "Escape" });
  expect(screen.queryByRole("tooltip")).toBeNull();
});

it("uses the cooldown response to re-enable manual checking without submitting again", async () => {
  const fetchMock = vi.fn(async (_url, init) => {
    if (init?.method === "POST") {
      return new Response(JSON.stringify({ detail: "wait before requesting another connectivity check" }), {
        status: 429,
        headers: { "Content-Type": "application/json", "Retry-After": "1" },
      });
    }
    return json({ ...base(), revision: 1 });
  });
  vi.stubGlobal("fetch", fetchMock);
  mount();
  const user = userEvent.setup();
  await user.click(await screen.findByRole("button", { name: "立即检查" }));
  expect((await screen.findByRole<HTMLButtonElement>("button", { name: "1 秒后可检查" })).disabled).toBe(true);
  await waitFor(() => {
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "立即检查" }).disabled).toBe(false);
  }, { timeout: 2500 });
  expect(fetchMock.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(1);
});

it("restores the manual check cooldown when opening persisted monitoring settings", async () => {
  const fetchMock = vi.fn(async (_url, _init) => json({
    ...base(), revision: 2, manualCheckRetryAfterSeconds: 1,
  }));
  vi.stubGlobal("fetch", fetchMock);
  mount();
  expect((await screen.findByRole<HTMLButtonElement>("button", { name: "1 秒后可检查" })).disabled).toBe(true);
  await waitFor(() => {
    expect(screen.getByRole<HTMLButtonElement>("button", { name: "立即检查" }).disabled).toBe(false);
  }, { timeout: 2500 });
  expect(fetchMock.mock.calls.filter(([, init]) => init?.method === "POST")).toHaveLength(0);
});

it("shows measured ICMP packet loss and keeps missing observations empty", async () => {
  const at = new Date().toISOString();
  vi.stubGlobal("fetch", vi.fn(async () => json({
    ...base(), revision: 1, protocol: "icmp",
    history: [{
      at, target: host.address, port: 443, protocol: "icmp",
      results: [
        { carrier: "telecom", status: "up", latencyMs: 30, loss: 0 },
        { carrier: "unicom", status: "down", loss: 100 },
        { carrier: "mobile", status: "unknown", code: "no-probe" },
      ],
    }],
  })));
  mount();
  expect(await screen.findByRole("button", { name: /电信.+可达，丢包率 0%/ })).toBeTruthy();
  expect(screen.getByRole("button", { name: /联通.+未连通，丢包率 100%/ })).toBeTruthy();
  expect(screen.getByRole("button", { name: /移动.+无结果/ }).getAttribute("aria-label")).not.toContain("丢包率");
  await userEvent.click(screen.getByText("检测记录"));
  const table = screen.getByRole("table");
  expect(within(table).getByRole("columnheader", { name: "丢包率" })).toBeTruthy();
  expect(within(table).getByRole("cell", { name: "0%" })).toBeTruthy();
  expect(within(table).getByRole("cell", { name: "100%" })).toBeTruthy();
});

it("lets keyboard users inspect older checks without adding a tab stop for every cell", async () => {
  const now = Date.now();
  vi.stubGlobal("fetch", vi.fn(async () => json({
    ...base(), revision: 1,
    history: ["up", "unknown", "down"].map((status, index) => ({
      at: new Date(now - (2 - index) * 60000).toISOString(),
      target: host.address, port: 443, protocol: "tcp",
      results: [{ carrier: "telecom", status, ...(status === "up" ? { latencyMs: 12 } : {}) }],
    })),
  })));
  mount();
  const group = await screen.findByRole("group", { name: "中国电信最近 3 次检测" });
  const [first, missing, latest] = within(group).getAllByRole<HTMLButtonElement>("button");
  expect([first.tabIndex, missing.tabIndex, latest.tabIndex]).toEqual([-1, -1, 0]);
  act(() => latest.focus());
  const user = userEvent.setup();
  await user.keyboard("{ArrowLeft}");
  expect(document.activeElement).toBe(missing);
  expect(missing.getAttribute("aria-label")).toContain("无结果");
  expect([first.tabIndex, missing.tabIndex, latest.tabIndex]).toEqual([-1, 0, -1]);
  await user.keyboard("{Home}");
  expect(document.activeElement).toBe(first);
  await user.keyboard("{ArrowRight}");
  expect(document.activeElement).toBe(missing);
  await user.keyboard("{End}");
  expect(document.activeElement).toBe(latest);
  await user.keyboard("{Home}");
  await user.tab();
  expect(document.activeElement).toBe(within(screen.getByRole("group", { name: "中国联通最近 3 次检测" })).getAllByRole("button").at(-1));
});

it("keeps focus on the same check when new history shifts the visible strip", async () => {
  const now = Date.now();
  const makeRound = (index: number) => ({
    at: new Date(now - (47 - index) * 60000).toISOString(),
    target: host.address, port: 443, protocol: "tcp",
    results: [{ carrier: "telecom", status: "up", latencyMs: 12 }],
  });
  const initial = { ...base(), revision: 1, history: Array.from({ length: 48 }, (_, index) => makeRound(index)) };
  vi.stubGlobal("fetch", vi.fn(async () => json(initial)));
  const client = mount();
  const group = await screen.findByRole("group", { name: "中国电信最近 48 次检测" });
  const selected = within(group).getAllByRole<HTMLButtonElement>("button")[20];
  act(() => selected.focus());
  await act(async () => {
    client.setQueryData(["network-monitor", "host"], {
      ...initial, revision: 2, history: [...initial.history, makeRound(48)],
    });
  });
  expect(document.activeElement).toBe(selected);
  expect(within(group).getAllByRole("button")[19]).toBe(selected);
  expect(selected.tabIndex).toBe(0);
});

it("can compare all retained latency samples without expanding the status strip", async () => {
  const now = Date.now();
  vi.stubGlobal("fetch", vi.fn(async () => json({
    ...base(), revision: 1,
    history: Array.from({ length: 49 }, (_, index) => ({
      at: new Date(now - (48 - index) * 60 * 60000).toISOString(),
      target: host.address, port: 443, protocol: "tcp",
      results: [{ carrier: "telecom", status: "up", latencyMs: index === 0 ? 120 : 10 }],
    })),
  })));
  mount();
  const chart = await screen.findByRole("region", { name: "延迟对比" });
  expect(within(chart).queryByText("120")).toBeNull();
  const user = userEvent.setup();
  await user.click(within(chart).getByRole("combobox", { name: "延迟记录范围" }));
  await user.click(await screen.findByRole("option", { name: "全部记录" }));
  expect(within(chart).getByText("120")).toBeTruthy();
  const strip = screen.getByRole("group", { name: "中国电信最近 48 次检测" });
  expect(within(strip).getAllByRole("button")).toHaveLength(48);
});
