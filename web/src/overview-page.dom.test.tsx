// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import {
  cleanup,
  act,
  fireEvent,
  render,
  screen,
  within,
  waitFor,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider, onlineManager, focusManager } from "@tanstack/react-query";
import { UIProviders } from "./ui-patterns/providers";
import Workspace from "./App";
import { OverviewPage } from "./OverviewPage";
import type { Overview } from "./types";
const json = (data: unknown, status = 200) =>
  new Response(JSON.stringify(data), {
    status,
    headers: { "Content-Type": "application/json" },
  });
const clients: QueryClient[] = [];
afterEach(() => {
  cleanup();
  clients.splice(0).forEach((c) => c.clear());
  vi.unstubAllGlobals();
  vi.useRealTimers();
  onlineManager.setOnline(true);
  focusManager.setFocused(undefined);
});
it("refreshes online snapshots while mounted and warns when a refresh fails", async () => {
  vi.useFakeTimers();
  mount();
  await act(async () => { await vi.advanceTimersByTimeAsync(100); });
  expect(screen.getByText("192.0.2.7")).toBeTruthy();
  const original = vi.mocked(fetch).getMockImplementation()!;
  let failed = false;
  vi.mocked(fetch).mockImplementation(async (...args) => {
    if (String(args[0]).includes("/me/insights")) {
      failed = true;
      return json({ error: "refresh unavailable" }, 503);
    }
    return original(...args);
  });
  fireEvent.click(screen.getByRole("button", { name: "刷新在线情况" }));
  await act(async () => { await vi.advanceTimersByTimeAsync(100); });
  expect(failed).toBe(true);
  expect(screen.queryByText(/再有 3 个新 IP/)).toBeNull();
  expect(screen.getByText("刷新失败，以下为上次读取的在线情况。")).toBeTruthy();
  expect(screen.getByText("192.0.2.7")).toBeTruthy();
});

it("pauses online polling in the background and identifies an offline snapshot", async () => {
  vi.useFakeTimers();
  mount();
  await act(async () => { await vi.advanceTimersByTimeAsync(100); });
  const count = () => vi.mocked(fetch).mock.calls.filter(args => String(args[0]).includes("/me/insights")).length;
  expect(count()).toBe(1);
  act(() => focusManager.setFocused(false));
  await act(async () => { await vi.advanceTimersByTimeAsync(61_000); });
  expect(count()).toBe(1);
  act(() => { onlineManager.setOnline(false); focusManager.setFocused(true); });
  await act(async () => { await vi.advanceTimersByTimeAsync(31_000); });
  expect(count()).toBe(1);
  expect(screen.getByText("网络已断开，以下为上次读取的在线情况。")).toBeTruthy();
  expect(screen.getByText("192.0.2.7")).toBeTruthy();
  act(() => onlineManager.setOnline(true));
  await act(async () => { await vi.advanceTimersByTimeAsync(100); });
  expect(count()).toBe(2);
  expect(screen.queryByText("网络已断开，以下为上次读取的在线情况。")).toBeNull();
});

function mount(fail = false, shell = false, namesFail = false, connections?: unknown[], overviewOverride: Partial<Overview> = {}) {
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url: string) => {
      if (url.endsWith("/auth/me"))
        return json({
          user: { id: "u", name: "Test", role: "member" },
          csrfToken: "synthetic",
        });
      if (
        namesFail &&
        (url.endsWith("/me/overview") || url.endsWith("/me/outputs"))
      )
        return json({ error: "Names unavailable" }, 503);
      if (url.endsWith("/me/actions"))
        return json({ asOf: "2026-11-15T08:00:00Z", items: [], partial: false, uncheckedOutputs: [], platformRouteIds: [], platformRoutesComplete: true });
      if (url.endsWith("/me/overview"))
        return json({
          status: "active",
          quotaBytes: 1024,
          user: { id: "u" },
          usage: { rawBytes: 256, weightedBytes: 512 },
          routes: [{ id: "r", name: "东京" }],
          cycle: { timezone: "UTC+8", nextReset: "2026-12-01T00:00:00+08:00" },
          ...overviewOverride,
        });
      if (url.endsWith("/me/profiles"))
        return json([
          { id: "draft", name: "旅行配置" },
          { id: "ready", name: "工作配置" },
        ]);
      if (url.endsWith("/me/outputs"))
        return json([
          {
            id: "output",
            name: "工作订阅",
            profileId: "ready",
            status: "published",
            target: { adapterId: "mihomo" },
            mode: "nodes-only",
          },
        ]);
      if (url.endsWith("/me/output-usage"))
        return json({ error: "usage unavailable" }, 503);
      if (url.endsWith("/me/subscription-fetches"))
        return json({
          items: [
            {
              outputId: "output",
              at: "2026-11-14T07:00:00Z",
              delivery: "feed",
            },
          ],
          limit: 100,
          windowDays: 30,
        });
      if (url.includes("/me/insights"))
        return fail
          ? json({ error: "temporarily unavailable" }, 503)
          : json({
              asOf: "2026-11-14T07:00:00Z",
              timezone: "UTC+8",
              daily: [
                { date: "2026-11-12", rawBytes: 0, weightedBytes: 0, hasData: true },
                { date: "2026-11-13", rawBytes: 12, weightedBytes: 12, hasData: true },
                { date: "2026-11-14", rawBytes: 256, weightedBytes: 512 },
              ],
              routes: [{ routeId: "r", rawBytes: 256, weightedBytes: 512 }],
              admission: {
                available: true,
                asOf: "2026-11-14T07:00:00Z",
                maxLeaseSeconds: 30,
                onlineIps: ["192.0.2.7"],
                connections,
                activeStreams: 2,
              },
              limits: {
                onlineIpLimit: 4,
                connectionLimit: 10,
                entryRateBps: 12500000,
              },
            });
      return json([]);
    }),
  );
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  clients.push(client);
  return render(
    <QueryClientProvider client={client}>
      <UIProviders>{shell ? <Workspace /> : <OverviewPage />}</UIProviders>
    </QueryClientProvider>,
  );
}
it("shows current-account overview and navigates to an unpublished configuration without claiming per-subscription traffic", async () => {
  mount();
  expect(await screen.findByText("192.0.2.7")).toBeTruthy();
  expect(screen.getByText("100 Mbps")).toBeTruthy();
  expect(screen.getByText("UTC+8", { exact: true })).toBeTruthy();
  expect(screen.getByText("东京")).toBeTruthy();
  expect(
    screen.getByRole("table", { name: "线路用量" }).getAttribute("data-slot"),
  ).toBe("table");
  expect(
    screen
      .getByRole("table", { name: "订阅用量与最近拉取" })
      .getAttribute("data-slot"),
  ).toBe("table");
  expect(screen.getByRole("columnheader", { name: "实际流量" })).toBeTruthy();
  expect(screen.getByText("1 份草稿")).toBeTruthy();
  expect(screen.queryByText("旅行配置 尚未发布")).toBeNull();
  expect(await screen.findByText("工作订阅")).toBeTruthy();
  expect(screen.queryByText("拉取记录设置")).toBeNull();
  expect(screen.queryByText("统计说明")).toBeNull();
  expect(screen.queryByText(/次服务端写出记录/)).toBeNull();
  expect(screen.getByText(/24 小时内记录/)).toBeTruthy();
  expect(vi.mocked(fetch).mock.calls.some(([url]) => String(url).endsWith("/tracking"))).toBe(false);
  expect(screen.queryByText("工作配置")).toBeNull();
  expect(
    within(screen.getByRole("list", { name: "每日额度消耗" })).getByText(
      /2026-11-14：额度消耗/,
    ),
  ).toBeTruthy();
  expect(screen.getByText("本周期剩余额度").closest('[data-slot="card"]')).toBe(
    screen.getByText("近 14 天每日用量").closest('[data-slot="card"]'),
  );
  expect(screen.getByTestId("overview-primary-grid").children).toHaveLength(2);
  expect(screen.getByTestId("overview-secondary-grid").children).toHaveLength(
    2,
  );
  fireEvent.click(screen.getByRole("button", { name: "继续配置" }));
  expect(location.hash).toBe("#subscriptions?profile=draft");
  fireEvent.click(screen.getByRole("button", { name: "管理全部订阅" }));
  expect(location.hash).toBe("#subscriptions");
  expect(screen.getByText("用量暂不可用，以下不按用量排序。")).toBeTruthy();
  expect(screen.getByRole("button", { name: "重试加载订阅用量" })).toBeTruthy();
});
it("does not invent zero online IPs or daily usage when the bounded query fails", async () => {
  mount(true);
  await screen.findAllByText(/temporarily unavailable/);
  expect(screen.queryByText("暂无活跃 IP")).toBeNull();
  expect(screen.queryByRole("list", { name: "每日额度消耗" })).toBeNull();
  expect(screen.getByText("本周期剩余额度")).toBeTruthy();
});

it("keeps unavailable admission distinct from an empty online list", async () => {
  mount();
  await screen.findByText("192.0.2.7");
  const client = clients.at(-1)!;
  const current = client.getQueryData<{ admission: object }>([
    "personal-insights",
  ]);
  client.setQueryData(["personal-insights"], {
    ...current,
    admission: { available: false },
  });
  expect(
    await screen.findByText("在线情况暂不可用，请稍后刷新。"),
  ).toBeTruthy();
  expect(screen.queryByText("暂无活跃 IP")).toBeNull();
});

it("separates the overview landing route from subscription management", async () => {
  history.replaceState(null, "", "#overview");
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: vi.fn((media: string) => ({
      media,
      matches: false,
      addEventListener() {},
      removeEventListener() {},
      addListener() {},
      removeListener() {},
    })),
  });
  vi.spyOn(window, "scrollTo").mockImplementation(() => {});
  mount(false, true);
  expect(
    await screen.findByRole("heading", { name: "概览", level: 1 }),
  ).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "管理全部订阅" }));
  expect(
    await screen.findByRole("heading", { name: "我的订阅", level: 1 }),
  ).toBeTruthy();
  expect(screen.queryByText("本周期剩余额度")).toBeNull();
  fireEvent.click(screen.getByRole("link", { name: "RouteWeaver 首页" }));
  expect(
    await screen.findByRole("heading", { name: "概览", level: 1 }),
  ).toBeTruthy();
});

it("does not label unknown names as deleted subscriptions or historical routes", async () => {
  mount(false, false, true);
  expect(
    (await screen.findAllByText("Names unavailable")).length,
  ).toBeGreaterThan(0);
  expect(await screen.findByText("线路名称暂不可用")).toBeTruthy();
  expect(screen.queryByText("已删除的订阅")).toBeNull();
  expect(screen.queryByText("历史线路")).toBeNull();
});

it("renders only the database's reported IP metadata, not an inferred device location", async () => {
  mount();
  await screen.findByText("192.0.2.7");
  expect(screen.queryByText("统计说明")).toBeNull();
  const client = clients.at(-1)!;
  client.setQueryData(["personal-insights"], (current: object) => ({
    ...current,
    ipMetadata: {
      available: true,
      truncated: false,
      sources: [
        {
          kind: "asn",
          databaseType: "DBIP-ASN-Lite (compat=GeoLite2-ASN)",
          attribution: "IP Geolocation by DB-IP",
          attributionURL: "https://db-ip.com",
          builtAt: "2026-11-14T00:00:00Z",
        },
      ],
      items: [
        {
          ip: "192.0.2.7",
          status: "available",
          countryCode: "DE",
          asn: 64500,
          organization: "Example Network",
        },
      ],
    },
  }));
  expect(await screen.findByText("德国 (DE)")).toBeTruthy();
  expect(screen.getByText("Example Network")).toBeTruthy();
  expect(screen.getByText("AS64500")).toBeTruthy();
  expect(screen.queryByText(/不代表设备的实际位置或运营商/)).toBeNull();
  expect(screen.queryByText("IP 归属查询暂不可用")).toBeNull();
  expect(screen.getByRole("link", { name: "IP Geolocation by DB-IP" }).getAttribute("href")).toBe("https://db-ip.com");
  expect(screen.getByRole("link", { name: "CC BY 4.0" })).toBeTruthy();
});

it("distinguishes no database match, non-public IP and unavailable metadata", async () => {
  mount();
  await screen.findByText("192.0.2.7");
  const client = clients.at(-1)!;
  for (const [status, label] of [
    ["not-found", "归属未知"],
    ["non-public", "非公网 IP"],
    ["unavailable", "归属查询暂不可用"],
  ]) {
    client.setQueryData(["personal-insights"], (current: object) => ({
      ...current,
      ipMetadata: {
        available: true,
        sources: [],
        truncated: false,
        items: [{ ip: "192.0.2.7", status }],
      },
    }));
    expect(await screen.findByText(label)).toBeTruthy();
    expect(screen.queryByText(/国家\/地区/)).toBeNull();
  }
});

it.each([
  ["10.0.0.1", "私有 IP"],
  ["172.16.0.1", "私有 IP"],
  ["172.31.255.255", "私有 IP"],
  ["192.168.1.1", "私有 IP"],
  ["fc00::1", "私有 IP"],
  ["fdff::1", "私有 IP"],
  ["127.0.0.1", "非公网 IP"],
  ["::1", "非公网 IP"],
  ["169.254.1.1", "非公网 IP"],
  ["fe80::1", "非公网 IP"],
  ["100.64.0.1", "非公网 IP"],
  ["192.0.2.1", "非公网 IP"],
  ["2001:db8::1", "非公网 IP"],
])("labels %s without confusing private and special addresses", async (ip, label) => {
  mount();
  await screen.findByText("192.0.2.7");
  clients.at(-1)!.setQueryData(["personal-insights"], (current: { admission: object }) => ({
    ...current,
    admission: { ...current.admission, onlineIps: [ip] },
    ipMetadata: { available: true, sources: [], truncated: false, items: [{ ip, status: "non-public" }] },
  }));
  const badge = await screen.findByText(label);
  expect(badge.getAttribute("data-slot")).toBe("badge");
  expect(within(badge.parentElement!).getByText(ip)).toBeTruthy();
  expect(badge.parentElement!.className).toContain("items-center");
  expect(screen.queryByText("非公网地址，无公网归属资料")).toBeNull();
});

it("shows zero only for independent subscriptions and keeps shared traffic unassigned", async () => {
  mount();
  await screen.findByText("工作订阅");
  const client = clients.at(-1)!;
  const existing = client.getQueryData<object[]>(["outputs"])![0];
  client.setQueryData(
    ["outputs"],
    [
      existing,
      {
        ...existing,
        id: "independent",
        name: "独立订阅",
        trafficAttribution: "independent-managed",
      },
    ],
  );
  client.setQueryData(["output-usage"], {
    period: "current-cycle",
    complete: true,
    outputs: [],
    unattributedRawBytes: 1024,
    unattributedWeightedBytes: 1024,
  });
  const independent = await screen.findByText("独立订阅");
  expect(within(independent.closest("tr")!).getByText("0 B")).toBeTruthy();
  expect(
    within(screen.getByText("工作订阅").closest("tr")!).getByText("未单独计量"),
  ).toBeTruthy();
  expect(screen.getByText(/未关联到具体订阅的流量/)).toBeTruthy();
});

it.each([
  ["active", "已开通"],
  ["paused", "平台服务已暂停"],
  ["disabled", "账号已停用"],
  ["expired", "已到期"],
  ["not-started", "尚未生效"],
  ["ambiguous", "用户组方案冲突"],
  ["service-missing", "服务方案不存在"],
])(
  "renders the account policy state %s in the quota card without claiming runtime health",
  async (status, label) => {
    mount();
    await screen.findByText("本周期剩余额度");
    const client = clients.at(-1)!;
    client.setQueryData(["overview"], {
      ...client.getQueryData<object>(["overview"]),
      status,
    });
    if (status === "active") expect(screen.queryByText(label)).toBeNull();
    else expect(await screen.findByText(label)).toBeTruthy();
    const quota = screen
      .getByText("本周期剩余额度")
      .closest('[data-slot="card"]')!;
    expect(
      within(quota as HTMLElement).queryByText(status, { exact: true }),
    ).toBeNull();
  },
);

 it("shows only evidenced subscription associations and connection confirmation times", async () => {
  mount(false, false, false, [
   {ip: "192.0.2.7",outputId:"output",activeStreams:1,lastConfirmedAt:"2026-11-14T07:00:00Z"},
   {ip: "192.0.2.7",activeStreams:1},
   {ip: "192.0.2.7",outputId:"shared",activeStreams:1},
  ]);
  const ipRow = (await screen.findByText("192.0.2.7")).closest("li")!;
  const name = within(ipRow).getByText("工作订阅");
  expect(within(name.parentElement!).getByText("1 个连接")).toBeTruthy();
  const confirmed = name.parentElement!.parentElement!.querySelector("time")!;
  expect(confirmed.dateTime).toBe("2026-11-14T07:00:00Z");
  expect(confirmed.getAttribute("aria-label")).toContain("最近确认：");
  expect(name.parentElement!.className).toContain("flex-wrap");
  expect(confirmed.className).toContain("text-right");
  expect(name.parentElement!.parentElement!.className).toContain("grid-cols-[minmax(0,1fr)_auto]");
  expect(screen.getByText("未关联订阅")).toBeTruthy();
  expect(screen.queryByText("最近连接确认时间未知")).toBeNull();
  expect(screen.getByText("未知订阅")).toBeTruthy();
  expect(screen.queryByText(/^最近连接确认：/)).toBeNull();
 });

it("shows only a fresh inline forecast and hides it when overview refresh fails", async () => {
  const now = Date.now();
  const horizon = new Date(now + 3 * 86400000).toISOString();
  mount(false, false, false, undefined, {
    cycle: {nextReset: horizon},
    quotaForecast: {available:true,asOf:new Date(now).toISOString(),windowStart:new Date(now-7*86400000).toISOString(),windowEnd:new Date(now).toISOString(),weightedBytes:"2048",remainingBytes:"512",reservedBytes:"0",horizon,estimatedExhaustionAt:new Date(now+86400000).toISOString(),enoughUntilHorizon:false},
  });
  expect(await screen.findByText(/按已核实的7天平均用量.*预计/)).toBeTruthy();
  const {waitFor}=await import("@testing-library/react");
  onlineManager.setOnline(false);
  const pendingRefresh = clients.at(-1)!.refetchQueries({queryKey:["overview"]});
  await waitFor(()=>expect(screen.queryByText(/按已核实的7天平均用量.*预计/)).toBeNull());
  onlineManager.setOnline(true);
  await pendingRefresh;
  expect(await screen.findByText(/按已核实的7天平均用量.*预计/)).toBeTruthy();
  const fetch = vi.mocked(globalThis.fetch);
  const original = fetch.getMockImplementation()!;
  fetch.mockImplementation((input, init) => String(input).endsWith("/me/overview") ? Promise.resolve(json({error:"unavailable"},503)) : original(input, init));
  await clients.at(-1)!.refetchQueries({queryKey:["overview"]});
  await waitFor(()=>expect(screen.queryByText(/按已核实的7天平均用量.*预计/)).toBeNull());
});

it.each(["expired", "balance-changed", "fully-reserved"])("omits an inline estimate when %s without a waiting message", async (state) => {
  const now=Date.now();
  const asOf=state==="expired" ? now-120000 : now;
  const horizon=new Date(now+3*86400000).toISOString();
  mount(false,false,false,undefined,{
    cycle:{nextReset:horizon},
    quotaForecast:{available:true,asOf:new Date(asOf).toISOString(),windowStart:new Date(asOf-7*86400000).toISOString(),windowEnd:new Date(asOf).toISOString(),remainingBytes:state==="balance-changed"?"513":"512",reservedBytes:state==="fully-reserved"?"512":"0",horizon,estimatedExhaustionAt:new Date(now+86400000).toISOString(),enoughUntilHorizon:false},
  });
  await screen.findByText("东京");
  expect(screen.queryByText(/按已核实的7天平均用量.*预计/)).toBeNull();
  expect(screen.queryByText(/等待.*样本/)).toBeNull();
});


it.each([3, 366, 367])("bounds a verified zero-use forecast to 366 days (%s)", async (horizonDays) => {
  const now = Date.now();
  const horizon = new Date(now + horizonDays * 86400000).toISOString();
  mount(false, false, false, undefined, {
    cycle: {nextReset: horizon},
    quotaForecast: {available:true,reason:"zero_usage_within_horizon",asOf:new Date(now).toISOString(),windowStart:new Date(now-7*86400000).toISOString(),windowEnd:new Date(now).toISOString(),weightedBytes:"0",remainingBytes:"512",reservedBytes:"0",horizon,enoughUntilHorizon:true},
  });
  await screen.findByText("东京");
  if (horizonDays <= 366) expect(screen.getByText(/观察的7天内未产生用量，当前额度预计足够用到/)).toBeTruthy();
  else expect(screen.queryByLabelText("额度使用预测")).toBeNull();
  expect(screen.queryByText(/按近7天/)).toBeNull();
});

it("offers focus and touch access to daily and route chart values", async () => {
  mount();
  const day = await screen.findByRole("button", {name:"2026-11-14用量"});
  expect(screen.queryByRole("tooltip")).toBeNull();
  fireEvent.focus(day);
  const dailyTip = screen.getByRole("tooltip");
  expect(day.getAttribute("aria-describedby")).toBe(dailyTip.id);
  expect(dailyTip.textContent).toContain("2026-11-14");
  expect(dailyTip.textContent).toContain("UTC+8");
  expect(dailyTip.textContent).toContain("512 B");
  expect(dailyTip.textContent).toContain("256 B");
  fireEvent.keyDown(day, {key:"Escape"});
  expect(screen.queryByRole("tooltip")).toBeNull();

  const route = screen.getByRole("button", {name:"东京用量占比"});
  const touch = new Event("pointerdown", {bubbles:true});
  Object.defineProperties(touch, {pointerType:{value:"touch"},clientX:{value:20},clientY:{value:16}});
  fireEvent(route, touch);
  fireEvent.click(route, {detail:1});
  const routeTip = screen.getByRole("tooltip");
  expect(route.getAttribute("aria-describedby")).toBe(routeTip.id);
  expect(routeTip.textContent).toContain("东京");
  expect(routeTip.textContent).toContain("256 B");
  expect(routeTip.textContent).toContain("100.00%");
  fireEvent.pointerLeave(route.parentElement!.parentElement!);
  expect(screen.getByRole("tooltip")).toBe(routeTip);
  fireEvent.pointerDown(document.body);
  expect(screen.queryByRole("tooltip")).toBeNull();
});

it("does not call a route historical when its name lookup fails", async () => {
  mount(false, false, true);
  expect(await screen.findByRole("button", { name: "线路名称暂不可用用量占比" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: "历史线路用量占比" })).toBeNull();
});



it("shows a new IP arriving between clock ticks and expires it without another pull", async () => {
  vi.useFakeTimers();
  const start = Date.parse("2026-11-15T12:00:00Z");
  vi.setSystemTime(start);
  mount();
  await act(async () => { await vi.advanceTimersByTimeAsync(100); });
  // No minute tick has run. A completed fetch arrives 20 seconds after mount.
  vi.setSystemTime(start + 20_000);
  await act(async () => {
    clients.at(-1)!.setQueryData(["subscription-fetches"], {
      trackSourceIps: true, limit: 100, windowDays: 30,
      items: [{outputId:"output",sourceIp:"192.0.2.2",newSource:true,
        at:new Date(start + 20_000).toISOString(),delivery:"feed"}],
    });
    await vi.advanceTimersByTimeAsync(1);
  });
  expect(screen.getByText("新 IP")).toBeTruthy();
  expect(screen.getByText("24 小时内记录 1 次")).toBeTruthy();
  // The existing minute timer still retires the badge with no fresh history.
  vi.setSystemTime(start + 24 * 60 * 60 * 1000 + 20_000);
  await act(async () => { await vi.advanceTimersByTimeAsync(60_000); });
  expect(screen.queryByText("新 IP")).toBeNull();
});

it("aligns top subscriptions with proportional usage bars without treating them as quota", async () => {
  mount();
  await screen.findByText("工作订阅");
  const client = clients.at(-1)!;
  const existing = client.getQueryData<object[]>(["outputs"])![0];
  act(() => {
    client.setQueryData(["outputs"], [existing, {...existing, id:"half", name:"半量订阅"}]);
    client.setQueryData(["output-usage"], {
      period:"current-cycle", complete:true,
      outputs:[{outputId:"output",rawBytes:4096,weightedBytes:8192},{outputId:"half",rawBytes:2048,weightedBytes:2048}],
      unattributedRawBytes:0,unattributedWeightedBytes:0,
    });
  });
  const table = screen.getByTestId("top-subscriptions-table");
  await within(table).findByText("4 KiB");
  expect(screen.queryByText("用量暂不可用，以下不按用量排序。")).toBeNull();
  const full = within(table).getByText("工作订阅").closest("tr")!;
  const half = within(table).getByText("半量订阅").closest("tr")!;
  expect((full.querySelector('[aria-hidden="true"] > div') as HTMLElement).style.width).toBe("100%");
  expect((half.querySelector('[aria-hidden="true"] > div') as HTMLElement).style.width).toBe("50%");
  expect(within(full).getByText("工作订阅").className).toContain("truncate");
  expect(within(full).getByRole("button", {name:"查看"})).toBeTruthy();
});


it("dismisses the daily readout when polling replaces its selected date", async () => {
  vi.useFakeTimers();
  vi.stubGlobal("ResizeObserver", class { observe() {} disconnect() {} });
  mount();
  await act(async () => { await vi.advanceTimersByTimeAsync(100); });
  fireEvent.focus(screen.getByRole("button", { name: "2026-11-14用量" }));
  expect(screen.getByRole("tooltip").textContent).toContain("2026-11-14");
  const original = vi.mocked(fetch).getMockImplementation()!;
  vi.mocked(fetch).mockImplementation(async (...args) => {
    const response = await original(...args);
    if (!String(args[0]).includes("/me/insights")) return response;
    const data = await response.json();
    return json({ ...data, daily: [{ date: "2026-11-15", rawBytes: 700, weightedBytes: 900 }, { date: "2026-11-13", rawBytes: 1, weightedBytes: 1 }, { date: "2026-11-12", rawBytes: 1, weightedBytes: 1 }] });
  });
  fireEvent.click(screen.getByRole("button", { name: "刷新在线情况" }));
  await act(async () => { await vi.advanceTimersByTimeAsync(100); });
  expect(screen.getByRole("button", { name: "2026-11-15用量" })).toBeTruthy();
  expect(screen.queryByRole("tooltip")).toBeNull();
});

it("hides daily usage for fewer than three recorded days, including padded zero buckets", async () => {
 mount();
 await screen.findByText("近 14 天每日用量");
 const client=clients.at(-1)!;
 const previous=client.getQueryData<any>(["personal-insights"]);
 await act(async()=>client.setQueryData(["personal-insights"],{...previous,daily:Array.from({length:30},(_,index)=>({date:`2026-11-${String(index+1).padStart(2,"0")}`,rawBytes:0,weightedBytes:0,hasData:index<2}))}));
 await waitFor(()=>expect(screen.queryByText("近 14 天每日用量")).toBeNull());
 await act(async()=>client.setQueryData(["personal-insights"],{...previous,daily:previous.daily.map((day:any)=>({...day,rawBytes:0,weightedBytes:0,hasData:true}))}));
 await screen.findByText("近 14 天每日用量");
 expect(screen.getByRole("combobox",{name:"每日用量时间跨度"})).toBeTruthy();
});
