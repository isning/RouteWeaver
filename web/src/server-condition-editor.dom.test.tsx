// @vitest-environment jsdom
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { UIProviders } from "./ui-patterns/providers";
import { ServerConditionEditor, conditionInputError } from "./ServerConditionEditor";
import type { MatchExpression, RuleResource, ServerProgram } from "./types";

beforeEach(() => {
  Object.defineProperty(window, "matchMedia", { configurable: true, value: () => ({ matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} }) });
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({ geoip: [], geosite: [], geositeAttributes: {} }), { headers: { "Content-Type": "application/json" } })));
});
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });
const base: ServerProgram = {
  instance: { id: "core", hostId: "host", name: "Core", adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" },
  listener: { id: "entry", name: "Entry", instanceId: "core", connection: { protocol: "socks", host: "0.0.0.0", port: 1080, username: "fixture", password: "listener-fixture-only" } },
  egress: [], resources: [], rules: [], defaultAction: { kind: "direct" },
};
const resource: RuleResource = { id: "work", name: "工作域名", updatePolicy: "pinned", formats: [{ revision: "1", digest: `sha256:${"0".repeat(64)}`, format: "sing-box-source", formatVersion: 5, location: "local", path: "rules/work.json" }] };
function Harness({ initial, program = base }: { initial: MatchExpression; program?: ServerProgram }) {
  const [match, setMatch] = useState(initial);
  const [client] = useState(() => new QueryClient({ defaultOptions: { queries: { retry: false } } }));
  return <QueryClientProvider client={client}><UIProviders><ServerConditionEditor program={program} schemaVersion="1.0" label="规则条件" match={match} onChange={setMatch} />
    <output aria-label="当前条件">{JSON.stringify(match)}</output>
    <button type="button" disabled={!!conditionInputError(program, "1.0", match)}>保存</button>
  </UIProviders></QueryClientProvider>;
}
const current = () => JSON.parse(screen.getByLabelText("当前条件").textContent || "null");

it("wraps a leaf, adds and edits a sibling without normalizing the original", async () => {
  const user = userEvent.setup();
  render(<Harness initial={{ op: "domain-suffix", value: "EXAMPLE.test", children: [] }} />);
  await user.click(screen.getByRole("button", { name: "规则条件组合全部条件" }));
  await user.click(screen.getByRole("button", { name: "规则条件添加域名条件" }));
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  await user.type(screen.getByLabelText("规则条件子条件 2值"), "other.test");
  expect(current()).toEqual({ op: "and", children: [{ op: "domain-suffix", value: "EXAMPLE.test", children: [] }, { op: "domain", value: "other.test" }] });
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false);
});

it("edits a sing-box interface address match with a named NIC and IP prefix", async () => {
  const user = userEvent.setup();
  render(<Harness initial={{ op: "domain-suffix", value: "example.test" }} />);
  await user.click(screen.getByRole("combobox", { name: "规则条件类型" }));
  await user.click(await screen.findByRole("option", { name: "网卡地址" }));
  const input = screen.getByRole("textbox", { name: "规则条件值" });
  await user.clear(input);
  await user.type(input, "en0=2001:db8::/64");
  expect(current()).toEqual({ op: "interface-address", value: "en0=2001:db8::/64" });
  expect(screen.getByText("匹配指定网卡上配置的地址范围。")).toBeTruthy();
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false);
});

it("matches one authenticated account in a server rule", async () => {
  const user = userEvent.setup();
  const program = { ...base, principals: [
    { subjectId: "subject-alice", accountId: "alice", routeId: "route-a", credentialVersion: "v1", credential: { username: "alice", password: "secret" }, action: { kind: "direct" } },
  ] };
  render(<Harness program={program} initial={{ op: "domain-suffix", value: "example.test" }} />);
  await user.click(screen.getByRole("combobox", { name: "规则条件类型" }));
  await user.click(within(await screen.findByRole("listbox")).getByText("用户账号"));
  expect(screen.getByRole("combobox", { name: "规则条件用户" })).toBeTruthy();
  expect(current()).toEqual({ op: "server-principal", value: "subject-alice" });
  expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", false);
  expect(document.body.textContent).not.toContain("secret");
});

it("does not offer interface address matching for Xray", async () => {
  const program: ServerProgram = { ...base, instance: { ...base.instance, adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" } };
  render(<Harness initial={{ op: "domain", value: "example.test" }} program={program} />);
  await userEvent.setup().click(screen.getByRole("combobox", { name: "规则条件类型" }));
  expect(screen.queryByRole("option", { name: "网卡地址" })).toBeNull();
});

it("preserves and explains a saved interface address condition on Xray", () => {
  const program: ServerProgram = { ...base, instance: { ...base.instance, adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" } };
  render(<Harness initial={{ op: "interface-address", value: "eth0=192.0.2.0/24" }} program={program} />);
  expect(screen.getByText("此条件仅支持 sing-box；当前核心不支持。原设置会保留。")).toBeTruthy();
  expect(screen.queryByRole("textbox", { name: "规则条件值" })).toBeNull();
});

it("preserves an unknown subtree while editing a known sibling and offers no destructive removal for it", async () => {
  const user = userEvent.setup();
  const unknown = { op: "future", value: "opaque", extension: { payload: [1, 2] } } as MatchExpression;
  render(<Harness initial={{ op: "or", children: [unknown, { op: "domain", value: "before.test" }] }} />);
  await user.clear(screen.getByLabelText("规则条件子条件 2值"));
  await user.type(screen.getByLabelText("规则条件子条件 2值"), "after.test");
  expect(current()).toEqual({ op: "or", children: [unknown, { op: "domain", value: "after.test" }] });
  expect(screen.queryByRole("button", { name: "规则条件子条件 1删除条件" })).toBeNull();
  expect(screen.queryByRole("button", { name: "规则条件组合全部条件" })).toBeNull();
});

it("cancels then confirms subtree removal and leaves focus on the surviving editor", async () => {
  const user = userEvent.setup();
  const initial = { op: "and", children: [{ op: "domain", value: "first.test" }, { op: "domain", value: "second.test" }] };
  render(<Harness initial={initial} />);
  await user.click(screen.getByRole("button", { name: "规则条件子条件 2删除条件" }));
  await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "取消" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(current()).toEqual(initial);
  await user.click(screen.getByRole("button", { name: "规则条件子条件 2删除条件" }));
  await user.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "删除条件" }));
  await waitFor(() => expect(current()).toEqual({ op: "and", children: [{ op: "domain", value: "first.test" }] }));
  expect(document.activeElement).toBe(screen.getByRole("group", { name: "规则条件编辑器" }));
});

it("selects only real compatible resources and retains an unavailable reference until explicitly changed", async () => {
  const user = userEvent.setup();
  const program = { ...base, resources: [resource, { ...resource, id: "private", ownerId: "someone" }, { ...resource, id: "wrong-format", formats: [{ ...resource.formats[0], format: "mihomo-yaml" }] }, { ...resource, id: "duplicate" }, { ...resource, id: "duplicate" }] };
  render(<Harness program={program} initial={{ op: "resource", value: "missing" }} />);
  expect(current()).toEqual({ op: "resource", value: "missing" });
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
  await user.click(screen.getByRole("combobox", { name: "规则条件资源" }));
  const list = await screen.findByRole("listbox");
  expect(list.textContent).not.toContain("private");
  expect(list.textContent).not.toContain("wrong-format");
  expect(list.textContent).not.toContain("duplicate");
  await user.click(within(list).getByText("工作域名"));
  expect(current()).toEqual({ op: "resource", value: "work" });
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false);
});

it("keeps Xray conditions read-only when the core version is unsupported", () => {
  const initial = { op: "and", children: [{ op: "domain", value: "example.test" }] };
  render(<Harness program={{ ...base, instance: { ...base.instance, adapterId: "routeweaver/managed-xray", version: "26.10.30" } }} initial={initial} />);
  expect(screen.queryAllByRole("textbox")).toHaveLength(0);
  expect(screen.queryAllByRole("combobox")).toHaveLength(0);
  expect(current()).toEqual(initial);
});

it("rejects nested invalid values and references without mutating them", () => {
  const program = { ...base, resources: [resource] };
  expect(conditionInputError(program, "1.0", { op: "not", children: [] })).toBeTruthy();
  expect(conditionInputError(program, "1.0", { op: "and", children: [{ op: "ip-cidr", value: "192.0.2.1/99" }] })).toBeTruthy();
  expect(conditionInputError(program, "1.0", { op: "resource", value: "not-there" })).toBeTruthy();
  let match: MatchExpression = { op: "domain", value: "example.test" };
  for (let depth = 0; depth < 128; depth++) match = { op: "not", children: [match] };
  expect(conditionInputError(program, "1.0", match)).toBeUndefined();
  expect(conditionInputError(program, "1.0", { op: "not", children: [match] })).toBeTruthy();
});


it("preserves legacy unavailable resources without blocking an unrelated edit", () => {
  const program = { ...base, resources: [{ ...resource, digest: "digest-fixture", updatePolicy: "manual" }] };
  const initial = { op: "resource", value: "work" };
  render(<Harness program={program} initial={initial} />);
  expect(screen.queryAllByRole("combobox")).toHaveLength(0);
  expect(current()).toEqual(initial);
  expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false);
});

it("does not apply a stale removal confirmation to a newer program", async () => {
  const user = userEvent.setup();
  const onChange = vi.fn();
  const match = { op: "or", children: [{ op: "domain", value: "first.test" }, { op: "domain", value: "second.test" }] };
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  const view = render(<QueryClientProvider client={client}><UIProviders><ServerConditionEditor program={base} schemaVersion="1.0" label="规则条件" match={match} onChange={onChange} /></UIProviders></QueryClientProvider>);
  await user.click(screen.getByRole("button", { name: "规则条件子条件 2删除条件" }));
  await screen.findByRole("alertdialog");
  view.rerender(<QueryClientProvider client={client}><UIProviders><ServerConditionEditor program={{ ...base, defaultAction: { kind: "reject" } }} schemaVersion="1.0" label="规则条件" match={match} onChange={onChange} /></UIProviders></QueryClientProvider>);
  await user.click(within(screen.getByRole("alertdialog")).getByRole("button", { name: "删除条件" }));
  await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
  expect(onChange).not.toHaveBeenCalled();
});

it("changes leaf and group selectors through their user controls", async () => {
  const user = userEvent.setup();
  render(<Harness initial={{ op: "domain", value: "example.test" }} />);
  await user.click(screen.getByRole("combobox", { name: "规则条件类型" }));
  await user.click(within(await screen.findByRole("listbox")).getByText("域名后缀"));
  expect(current()).toEqual({ op: "domain-suffix", value: "example.test" });
  await user.click(screen.getByRole("button", { name: "规则条件组合全部条件" }));
  await user.click(screen.getByRole("combobox", { name: "规则条件组合方式" }));
  await user.click(within(await screen.findByRole("listbox")).getByText("满足任一条件"));
  expect(current()).toEqual({ op: "or", children: [{ op: "domain-suffix", value: "example.test" }] });
});

it("edits domain keyword matches for Xray and sing-box server listeners", async () => {
  for (const program of [
    base,
    { ...base, instance: { ...base.instance, adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" } },
  ]) {
    const user = userEvent.setup();
    render(<Harness program={program} initial={{ op: "domain-suffix", value: "example.test" }} />);
    await user.click(screen.getByRole("combobox", { name: "规则条件类型" }));
    await user.click(within(await screen.findByRole("listbox")).getByText("域名包含关键字"));
    const value = screen.getByRole("textbox", { name: "规则条件值" });
    await user.clear(value);
    await user.type(value, "video");
    expect(current()).toEqual({ op: "domain-keyword", value: "video" });
    expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", false);
    await user.type(value, " player");
    expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", true);
    cleanup();
  }
});

it("edits domain regex matches and validates the delimiter boundary", async () => {
	const user = userEvent.setup();
	render(<Harness initial={{ op: "domain-suffix", value: "example.test" }} />);
	await user.click(screen.getByRole("combobox", { name: "规则条件类型" }));
	await user.click(within(await screen.findByRole("listbox")).getByText("域名正则表达式"));
	const value = screen.getByRole("textbox", { name: "规则条件值" });
	await user.clear(value);
	fireEvent.change(value, { target: { value: "^([a-z0-9-]+\\.)?example\\.com$" } });
	expect(current()).toEqual({ op: "domain-regex", value: "^([a-z0-9-]+\\.)?example\\.com$" });
	expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(false);
	fireEvent.change(value, { target: { value: "^([a-z0-9-]+\\.)?example\\.com$,unexpected" } });
	expect((screen.getByRole("button", { name: "保存" }) as HTMLButtonElement).disabled).toBe(true);
});

it("allows nil optional lists but protects malformed scalar lists", () => {
  const initial = { op: "domain", value: "example.test" };
  const nilProgram = { ...base, principals: null, egress: null } as unknown as ServerProgram;
  const view = render(<Harness program={nilProgram} initial={initial} />);
  expect((screen.getByLabelText("规则条件值") as HTMLInputElement).value).toBe("example.test");
  for (const malformed of [false, 0, ""]) {
    view.rerender(<Harness program={{ ...base, principals: malformed } as unknown as ServerProgram} initial={initial} />);
    expect(screen.queryByLabelText("规则条件值")).toBeNull();
  }
});


it("edits Xray Geo categories and multiple GeoSite attributes", async () => {
  const user = userEvent.setup();
  const program = { ...base, instance: { ...base.instance, adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" } };
  render(<Harness program={program} initial={{ op: "domain", value: "original.example" }} />);
  await user.click(screen.getByRole("combobox", { name: "规则条件类型" }));
  await user.click(screen.getByRole("option", { name: "GeoSite 分类" }));
  const category = screen.getByRole("textbox", { name: "规则条件值" });
  expect(category).toHaveProperty("value", "");
  await user.type(category, "geosite:cn");
  expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", true);
  await user.clear(category);
  await user.type(category, "google@cn@telemetry");
  expect(current()).toEqual({ op: "geosite", value: "google@cn@telemetry" });
  expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", false);
  await user.click(screen.getByRole("combobox", { name: "规则条件类型" }));
  await user.click(screen.getByRole("option", { name: "GeoIP 分类" }));
  await user.type(screen.getByRole("textbox", { name: "规则条件值" }), "!private");
  expect(current()).toEqual({ op: "geoip", value: "!private" });
  expect(screen.getByRole("button", { name: "保存" })).toHaveProperty("disabled", false);
});

it("browses the categories in the configured Xray geodata files", async () => {
  const user = userEvent.setup();
  vi.stubGlobal("fetch", vi.fn(async () => new Response(JSON.stringify({
    geoip: ["cn", "private"], geosite: ["google"], geositeAttributes: { google: ["cn", "telemetry"] },
  }), { headers: { "Content-Type": "application/json" } })));
  const program = { ...base, instance: { ...base.instance, adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" } };
  render(<Harness program={program} initial={{ op: "geoip", value: "!private" }} />);
  const browse = await screen.findByRole("combobox", { name: "规则条件浏览可用分类" });
  await user.click(browse);
  const options = await screen.findByRole("listbox");
  expect(within(options).getByRole("option", { name: "排除 private" })).toBeTruthy();
  expect(within(options).getByRole("option", { name: "cn" })).toBeTruthy();
  await user.click(within(options).getByRole("option", { name: "排除 cn" }));
  expect(current()).toEqual({ op: "geoip", value: "!cn" });
  await user.click(screen.getByRole("combobox", { name: "规则条件类型" }));
  await user.click(screen.getByRole("option", { name: "GeoSite 分类" }));
  await user.click(screen.getByRole("combobox", { name: "规则条件浏览可用分类" }));
  const siteOptions = await screen.findByRole("listbox");
  await user.click(within(siteOptions).getByRole("option", { name: "google@telemetry" }));
  expect(current()).toEqual({ op: "geosite", value: "google@telemetry" });
});

it("offers Geo categories to a sing-box listener as downloaded rule sets", async () => {
  render(<Harness initial={{ op: "domain", value: "original.example" }} />);
  const user = userEvent.setup();
  await user.click(screen.getByRole("combobox", { name: "规则条件类型" }));
  await user.click(screen.getByRole("option", { name: "GeoIP 分类" }));
  expect(screen.queryByRole("combobox", { name: "规则条件浏览可用分类" })).toBeNull();
  expect(screen.getByText("服务器从 GitHub 下载 MetaCubeX SRS 规则集。")).toBeTruthy();
  await user.type(screen.getByRole("textbox", { name: "规则条件值" }), "!cn");
  expect(current()).toEqual({ op: "geoip", value: "!cn" });
});

it("accepts a mix of ports and ranges in one condition", async () => {
  render(<Harness initial={{ op: "destination-port", value: "443,8081-8080" }} />);
  const user = userEvent.setup();
  const field = screen.getByRole("textbox", { name: "规则条件值" });
  const save = screen.getByRole("button", { name: "保存" });
  expect(save).toHaveProperty("disabled", true);
  await user.clear(field);
  await user.type(field, "443,8000-8080");
  expect(save).toHaveProperty("disabled", false);
  expect(current()).toEqual({ op: "destination-port", value: "443,8000-8080" });
});
