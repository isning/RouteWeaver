// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { InstanceObservation } from "./Infrastructure";
import type { AgentState } from "./types";

let client: QueryClient;
afterEach(() => {
  cleanup();
  client?.clear();
  vi.unstubAllGlobals();
});
function response(
  phase: string,
  code?: string,
  recoveryRequired = false,
): AgentState {
  return {
    instanceId: "core",
    phase,
    state: { phase, code, recoveryRequired, nativeChecked: false },
  };
}
function mount(initial: AgentState) {
  let current = initial;
  const requests: { url: string; method: string }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      requests.push({ url: String(url), method: init?.method || "GET" });
      return new Response(JSON.stringify(current), {
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(
    <QueryClientProvider client={client}>
      <InstanceObservation instanceId="core" />
    </QueryClientProvider>,
  );
  return {
    requests,
    update: (next: AgentState) => {
      current = next;
    },
  };
}
it("explains native validation failure and keeps codes in technical details only", async () => {
  mount(response("validation_failed", "native_validation_failed"));
  const notice = await screen.findByLabelText("实例处理建议");
  expect(within(notice).getByText("配置未通过节点检查")).toBeTruthy();
  expect(within(notice).getByText(/编辑转发路径/)).toBeTruthy();
  expect(screen.queryByText("native_validation_failed")).toBeNull();
  fireEvent.click(screen.getByRole("button", { name: "实例技术详情" }));
  expect(
    await screen.findByText(/"code": "native_validation_failed"/),
  ).toBeTruthy();
});
it("treats recoveryRequired as uncertain even when a failure code is retained", async () => {
  const { requests } = mount(
    response("apply_failed", "recovered_not_applied", true),
  );
  const notice = await screen.findByLabelText("实例处理建议");
  expect(within(notice).getByText("应用结果尚未确认")).toBeTruthy();
  expect(within(notice).getByText(/也不能确认旧配置仍在运行/)).toBeTruthy();
  expect(within(notice).getByText(/结果明确前不要重复应用/)).toBeTruthy();
  fireEvent.click(screen.getByRole("button", { name: "刷新实例状态" }));
  await waitFor(() => expect(requests).toHaveLength(2));
  expect(requests).toEqual([
    { url: "/api/agent/instances/core/state", method: "GET" },
    { url: "/api/agent/instances/core/state", method: "GET" },
  ]);
  expect(screen.queryByRole("button", { name: /重试|应用|启动/ })).toBeNull();
});
it.each(["recovered_not_applied", "activation_not_applied"])(
  "explains confirmed nonapplication (%s) without claiming the prior runtime is live",
  async (code) => {
    const data = response("apply_failed", code);
    data.state!.observed = {
      known: true,
      generation: "2",
      evidence: "native-process",
      observedAt: "2026-11-07T00:00:00Z",
    };
    mount(data);
    const notice = await screen.findByLabelText("实例处理建议");
    expect(within(notice).getByText("本次配置未应用")).toBeTruthy();
    expect(
      within(notice).getByText(
        "请返回对应的转发路径，核对配置与节点状态，重新检查并明确确认应用。",
      ),
    ).toBeTruthy();
    expect(notice.textContent).not.toMatch(/旧配置.*运行|回滚成功/);
  },
);
it("distinguishes reported runtime absence from an uncertain outcome", async () => {
  mount(response("apply_failed", "runtime_not_running"));
  const notice = await screen.findByLabelText("实例处理建议");
  expect(within(notice).getByText("节点报告核心未运行")).toBeTruthy();
  expect(within(notice).getByText(/检查并确认新的启动计划/)).toBeTruthy();
});
it("labels an older failure as historical while a newer configuration waits, then clears it on fresh success", async () => {
  const old = response("apply_failed", "recovered_not_applied");
  old.phase = "pending-new-generation";
  old.desired = {
    generation: "4",
    revisionId: "new",
    operationId: "next",
    digest: "new-digest",
  };
  const { update, requests } = mount(old);
  const notice = await screen.findByLabelText("实例处理建议");
  expect(within(notice).getByText("上次尝试需要处理")).toBeTruthy();
  expect(
    within(notice).getByText("上次记录：节点核对后确认，上次配置未应用。"),
  ).toBeTruthy();
  expect(within(notice).getByText(/不代表这次应用失败/)).toBeTruthy();
  expect(within(notice).queryByText(/重新检查并明确确认应用/)).toBeNull();
  expect(screen.getByText("等待最新配置")).toBeTruthy();
  const fresh = response("observed_conformant");
  fresh.state!.observed = {
    known: true,
    generation: "4",
    evidence: "native-process",
    observedAt: "2026-11-07T01:00:00Z",
  };
  update(fresh);
  fireEvent.click(screen.getByRole("button", { name: "刷新实例状态" }));
  await screen.findByText("已确认生效");
  expect(screen.queryByLabelText("实例处理建议")).toBeNull();
  expect(requests.every((request) => request.method === "GET")).toBe(true);
});
it("keeps unknown errors honest and directs users to details rather than inventing a cause", async () => {
  mount(response("apply_failed", "future_failure_reason"));
  const notice = await screen.findByLabelText("实例处理建议");
  expect(within(notice).getByText("实例结果需要核对")).toBeTruthy();
  expect(within(notice).getByText(/无法确认本次配置是否应用/)).toBeTruthy();
  expect(within(notice).getByText(/查看实例技术详情/)).toBeTruthy();
  expect(notice.textContent).not.toContain("future_failure_reason");
});
it.each([
  response("accepted", undefined, true),
  response("native_validated", undefined, true),
  response("applying", undefined, true),
  response("applied_unobserved", undefined, true),
  response("installed", "artifact_installed"),
  response("stopped", "local_session_stopped"),
])(
  "does not turn an in-progress or successful record into failure guidance ($phase)",
  async (data) => {
    mount(data);
    await screen.findByText("平台最近记录的实例状态");
    expect(screen.queryByLabelText("实例处理建议")).toBeNull();
  },
);

it("explains a confirmed access restriction without calling the outcome unknown", async () => {
  mount(response("blocked", "policy_restricted"));
  const notice = await screen.findByLabelText("实例处理建议");
  expect(within(notice).getByText("节点已执行访问限制")).toBeTruthy();
  expect(within(notice).getByText(/已确认该实例停止运行/)).toBeTruthy();
  expect(within(notice).getByText(/核对访问授权/)).toBeTruthy();
  expect(notice.textContent).not.toMatch(/尚未识别|无法确认本次配置/);
});
it("shows unresolved recovery even when no code is available", async () => {
  mount(response("unknown", undefined, true));
  const notice = await screen.findByLabelText("实例处理建议");
  expect(within(notice).getByText("应用结果尚未确认")).toBeTruthy();
  expect(within(notice).getByText(/结果明确前不要重复应用/)).toBeTruthy();
});

it("keeps a restriction outcome uncertain when recovery is still required", async () => {
  mount(response("blocked", "policy_restricted", true));
  const notice = await screen.findByLabelText("实例处理建议");
  expect(within(notice).getByText("应用结果尚未确认")).toBeTruthy();
  expect(within(notice).queryByText("节点已执行访问限制")).toBeNull();
});

it("keeps a saved unknown result distinct from refresh progress and refresh failure", async () => {
  const { requests } = mount(response("unknown", "activation_outcome_unknown", true));
  await screen.findByLabelText("实例处理建议");
  expect(screen.getByText("状态尚未确认", { selector: '[data-slot="badge"]' })).toBeTruthy();
  expect(screen.queryByText("正在确认状态")).toBeNull();
  let finishRefresh!: (value: Response) => void;
  vi.mocked(fetch).mockImplementationOnce(async (url, init) => {
    requests.push({ url: String(url), method: init?.method || "GET" });
    return new Promise<Response>((resolve) => { finishRefresh = resolve; });
  });
  fireEvent.click(screen.getByRole("button", { name: "刷新实例状态" }));
  await screen.findByRole("button", { name: "刷新实例状态", busy: true });
  expect(screen.queryByText(/正在刷新，以下为上次读取/)).toBeNull();
  expect(screen.getByText("状态尚未确认", { selector: '[data-slot="badge"]' })).toBeTruthy();
  finishRefresh(new Response(JSON.stringify({ detail: "状态读取失败" }), {
    status: 503, headers: { "Content-Type": "application/json" },
  }));
  await screen.findByText("刷新失败，以下为上次读取的实例记录。");
  expect(screen.getByText("状态尚未确认", { selector: '[data-slot="badge"]' })).toBeTruthy();
  expect(screen.queryByText("正在确认状态")).toBeNull();
  expect(screen.queryByText("正在刷新，以下为上次读取的实例记录。")).toBeNull();
  const notice = screen.getByLabelText("实例处理建议");
  expect(within(notice).getByText("应用结果尚未确认")).toBeTruthy();
  expect(within(notice).getByText(/结果明确前不要重复应用/)).toBeTruthy();
  expect(screen.getByRole("button", { name: "刷新实例状态" })).toBeTruthy();
  expect(screen.queryByRole("button", { name: /重试|应用|启动/ })).toBeNull();
  expect(requests).toEqual([
    { url: "/api/agent/instances/core/state", method: "GET" },
    { url: "/api/agent/instances/core/state", method: "GET" },
  ]);
});

it("shows the Agent's installation error detail as reported", async () => {
  const state = response("blocked", "core_installation_failed");
  state.state!.errorDetail = "read core archive: unexpected EOF";
  mount(state);
  const notice = await screen.findByLabelText("实例处理建议");
  expect(within(notice).getByText("read core archive: unexpected EOF")).toBeTruthy();
  expect(within(notice).queryByText("Agent 未能获取或验证核心安装包。")).toBeNull();
});

it("shows exact user traffic counters and their sampling time", async () => {
  const state = response("observed_conformant");
  state.state!.xrayTraffic = {
    observedAt: "2026-11-19T10:00:00Z",
    onlineObservedAt: "2026-11-19T10:00:00Z",
    onlineUsers: { "opaque-user": [{ ip: "198.51.100.14", lastSeen: "2026-11-19T09:59:59Z" }] },
    totals: { "opaque-user": { uploadBytes: "9007199254740993", downloadBytes: "17" }, "historical-user": { uploadBytes: "0", downloadBytes: "0" } },
  };
  state.xrayTrafficLabels = { "opaque-user": { accountName: "Test account", listenerName: "West listener" } };
  mount(state);
  fireEvent.click(await screen.findByRole("button", { name: "用户流量统计" }));
  expect(screen.getByText(/最近采样/)).toBeTruthy();
  expect(screen.getByText("Test account")).toBeTruthy();
  expect(screen.getByText("West listener")).toBeTruthy();
  expect(screen.getByText("historical-user")).toBeTruthy();
  expect(screen.getByText(/在线地址更新于/)).toBeTruthy();
  expect(screen.getByText("198.51.100.14")).toBeTruthy();
  expect(screen.getByText(BigInt("9007199254740993").toLocaleString() + " B")).toBeTruthy();
  expect(screen.getByText("17 B")).toBeTruthy();
});

it("shows outbound counters for the applied configuration", async () => {
  const state = response("observed_conformant");
  state.state!.xrayTraffic = {
    observedAt: "2026-11-19T10:00:00Z",
    totals: {},
    outbounds: { "rw-1-rw-direct": { uploadBytes: "32", downloadBytes: "64" } },
  };
  state.xrayOutboundLabels = { "rw-1-rw-direct": { kind: "direct", listenerName: "West listener" } };
  mount(state);
  fireEvent.click(await screen.findByRole("button", { name: "出口流量统计" }));
  expect(screen.getByText(/当前配置/)).toBeTruthy();
  expect(screen.getByText("直连")).toBeTruthy();
  expect(screen.getByText("West listener")).toBeTruthy();
  expect(screen.getByText("32 B")).toBeTruthy();
  expect(screen.getByText("64 B")).toBeTruthy();
});

it("aggregates only the subjects assigned to each listener", async () => {
  const state = response("observed_conformant");
  state.state!.xrayTraffic = {
    observedAt: "2026-11-19T10:00:00Z",
    totals: {
      first: { uploadBytes: "9007199254740993", downloadBytes: "7" },
      second: { uploadBytes: "2", downloadBytes: "3" },
      separate: { uploadBytes: "10", downloadBytes: "20" },
      historical: { uploadBytes: "500", downloadBytes: "500" },
    },
  };
  state.xrayTrafficLabels = {
    first: { listenerId: "west", listenerName: "West" },
    second: { listenerId: "west", listenerName: "West" },
    separate: { listenerId: "east", listenerName: "East" },
  };
  mount(state);
  fireEvent.click(await screen.findByRole("button", { name: "按监听汇总用户流量" }));
  const west = screen.getByRole("row", { name: /West/ });
  expect(within(west).getByText(BigInt("9007199254740995").toLocaleString() + " B")).toBeTruthy();
  expect(within(west).getByText("10 B")).toBeTruthy();
  expect(within(screen.getByRole("row", { name: /East/ })).getByText("20 B")).toBeTruthy();
  expect(screen.queryByText("500 B")).toBeNull();
});

it("shows the latest sing-box core totals and active connections", async () => {
  const state = response("observed_conformant");
  state.state!.coreTraffic = {
    observedAt: "2026-11-19T10:00:00Z",
    uploadBytes: "9007199254740993",
    downloadBytes: "64",
    activeConnections: 3,
    connectionsByListener: { west: 2, internal: 1 },
    activeTrafficByListener: { west: { uploadBytes: "12", downloadBytes: "24" } },
    sourceAddressesByListener: { west: ["192.0.2.18"] },
  };
  state.coreTrafficListenerLabels = { west: "West listener" };
  mount(state);
  const stats = await screen.findByRole("region", { name: "核心流量统计" });
  expect(within(stats).getByText(/最近采样/)).toBeTruthy();
  expect(within(stats).getByText("采样时活跃连接")).toBeTruthy();
  expect(within(stats).getByText("3")).toBeTruthy();
  const listener = within(stats).getByRole("row", { name: /West listener.*2/ });
  expect(within(listener).getByText("12 B")).toBeTruthy();
  expect(within(listener).getByText("24 B")).toBeTruthy();
  expect(within(listener).getByText("192.0.2.18")).toBeTruthy();
  expect(within(stats).getByText("活动连接来源 IP")).toBeTruthy();
  expect(within(stats).queryByText("internal")).toBeNull();
  expect(within(stats).getByText(BigInt("9007199254740993").toLocaleString() + " B")).toBeTruthy();
  expect(within(stats).getByText("64 B")).toBeTruthy();
});

it("shows Xray core-reported health group selection using published labels", async () => {
  const state = response("observed_conformant");
  state.state!.xrayBalancers = {
    observedAt: "2026-11-19T10:00:00Z",
    balancers: { "rw-balance-auto": { selected: ["west"] } },
  };
  state.balancerLabels = { "rw-balance-auto": "自动选择" };
  state.balancerTargetLabels = { west: "west.example:443" };
  mount(state);
  const group = await screen.findByRole("region", { name: "分流组状态" });
  expect(within(group).getByText("自动选择")).toBeTruthy();
  expect(within(group).getByText("west.example:443")).toBeTruthy();
  expect(within(group).getByText(/核心上报于/)).toBeTruthy();
});

it("does not infer an active target when Xray reports no preferred selection", async () => {
  const state = response("observed_conformant");
  state.state!.xrayBalancers = {
    observedAt: "2026-11-19T10:00:00Z",
    balancers: { "rw-balance-auto": {} },
  };
  state.balancerLabels = { "rw-balance-auto": "自动选择" };
  mount(state);
  const group = await screen.findByRole("region", { name: "分流组状态" });
  expect(within(group).getByText("核心未报告首选出口")).toBeTruthy();
});

it("shows sing-box urltest selection and leaves an unselected group unknown", async () => {
  const state = response("observed_conformant");
  state.state!.singBoxBalancers = {
    observedAt: "2026-11-19T10:00:00Z",
    balancers: { "rw-balance-auto": "west", "rw-balance-backup": "" },
  };
  state.balancerLabels = { "rw-balance-auto": "自动选择", "rw-balance-backup": "故障转移" };
  state.balancerTargetLabels = { west: "west.example:443" };
  mount(state);
  const group = await screen.findByRole("region", { name: "分流组状态" });
  expect(within(group).getByText("west.example:443")).toBeTruthy();
  expect(within(group).getByText("故障转移")).toBeTruthy();
  expect(within(group).getByText("核心未报告首选出口")).toBeTruthy();
});

it("shows sing-box user and native listener totals alongside outbound statistics", async () => {
  const state = response("observed_conformant");
  state.state!.singBoxUserTraffic = {
    observedAt: "2026-11-19T10:00:00Z",
    users: { subject: { uploadBytes: "9007199254740993", downloadBytes: "17" } },
    listeners: { west: { uploadBytes: "101", downloadBytes: "102" } },
    outbounds: { "rw-direct": { uploadBytes: "201", downloadBytes: "202" } },
  };
  state.singBoxUserTrafficLabels = { subject: { accountName: "Test account", listenerId: "west", listenerName: "West" } };
  state.singBoxListenerTrafficLabels = { west: "West" };
  state.singBoxOutboundTrafficLabels = { "rw-direct": { kind: "direct", listenerName: "West" } };
  mount(state);

  fireEvent.click(await screen.findByRole("button", { name: "用户流量统计" }));
  expect(screen.getByText("Test account")).toBeTruthy();
  expect(screen.getByText(BigInt("9007199254740993").toLocaleString() + " B")).toBeTruthy();

  fireEvent.click(screen.getByRole("button", { name: "监听流量统计" }));
  expect(screen.getByText("102 B")).toBeTruthy();
  expect(screen.queryByRole("button", { name: "按监听汇总用户流量" })).toBeNull();

  fireEvent.click(screen.getByRole("button", { name: "出口流量统计" }));
  expect(screen.getByText("直连")).toBeTruthy();
  expect(screen.getByText("202 B")).toBeTruthy();
});
