// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ConfirmationProvider } from "./ui-patterns/confirmations";
import { UIProviders } from "./ui-patterns/providers";
import { SubscriptionDeliverySettings } from "./SubscriptionDeliverySettings";
import { ClientOverridesEditor } from "./NativeOverride";
import { SubscriptionsPage } from "./Subscriptions";
import { AccessSubscription } from "./SubscriptionAccess";
import { QuickSubscriptionDialog } from "./QuickSubscriptionDialog";
import { ProfileEditor } from "./Profiles";
import { emptyProfile } from "./model";
import type { NativeClientOverride } from "./types";

const clients: QueryClient[] = [];

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
  }));
  Element.prototype.scrollIntoView = vi.fn();
});

afterEach(() => {
  cleanup();
  clients.splice(0).forEach((c) => c.clear());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

it("configures global defaultClientFormat fallback in SubscriptionDeliverySettings", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  clients.push(client);
  let settings: Record<string, unknown> = {
    refreshHours: 6,
    detectClientFormat: true,
    defaultClientFormat: "mihomo",
    builtInProfilePage: true,
    revision: 1,
  };
  const calls: Array<{ method: string; url: string; body?: unknown }> = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const method = init?.method || "GET";
      const body = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url: String(url), body });
      if (method === "PUT") {
        settings = { ...settings, ...(body as object), revision: Number(settings.revision) + 1 };
      }
      return Response.json(settings);
    }),
  );

  const user = userEvent.setup();
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <SubscriptionDeliverySettings />
      </UIProviders>
    </QueryClientProvider>,
  );

  const select = await screen.findByRole("combobox", { name: "默认兜底格式" });
  await user.click(select);
  await user.click(await screen.findByRole("option", { name: "Surge 5+" }));
  await user.click(screen.getByRole("button", { name: "保存分发设置" }));

  await waitFor(() => {
    const putCall = calls.find((c) => c.method === "PUT" && c.url === "/api/admin/subscription-delivery");
    expect(putCall?.body).toEqual({
      defaultClientFormat: "surge",
      revision: 1,
    });
  });
});

it("edits per-client JSON/YAML and INI overrides independently without blocking other clients", async () => {
  const user = userEvent.setup();
  let latest: Record<string, NativeClientOverride> | undefined;

  function Harness() {
    const [overrides, setOverrides] = useState<Record<string, NativeClientOverride> | undefined>({
      mihomo: {
        schemaVersion: "1",
        namespace: "routeweaver/native-client",
        target: { adapterId: "mihomo", version: "1.19.32" },
        format: "yaml",
        ruleMode: "prepend",
        content: "keep-alive-interval: 30\n",
      },
    });
    return (
      <ClientOverridesEditor
        overrides={overrides}
        mode="full"
        onChange={({ nativeOverrides }) => {
          latest = nativeOverrides;
          setOverrides(nativeOverrides);
        }}
        useFullMode={vi.fn()}
      />
    );
  }

  render(
    <UIProviders>
      <ConfirmationProvider>
        <Harness />
      </ConfirmationProvider>
    </UIProviders>,
  );

  // Switch to Surge 5+ tab and add an INI override while keeping Mihomo override intact
  await user.click(screen.getByRole("tab", { name: /Surge 5\+/ }));
  await user.click(screen.getByRole("button", { name: "添加 Surge 5+ 覆盖" }));
  const textarea = screen.getByLabelText("原生配置文本") as HTMLTextAreaElement;
  expect(textarea.value).toContain("[General]");

  fireEvent.change(textarea, {
    target: { value: "[General]\nudp-priority = true\n\n[Rule]\nDOMAIN-SUFFIX,corp.internal,DIRECT\n" },
  });

  expect(latest?.mihomo?.content).toContain("keep-alive-interval: 30");
  expect(latest?.surge?.format).toBe("text");
  expect(latest?.surge?.content).toContain("udp-priority = true");
});

it("renders flat 1:1 subscriptions without nested sub-subscription tables and unifies 1:1 delete", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  clients.push(client);
  const deletedPaths: string[] = [];

  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const path = String(url);
      const method = init?.method || "GET";
      if (method === "DELETE") {
        deletedPaths.push(path);
        return new Response(null, { status: 204 });
      }
      if (path === "/api/me/overview") {
        return Response.json({ status: "active", quotaBytes: 0, routes: [] });
      }
      if (path === "/api/me/profiles") {
        return Response.json([
          {
            id: "prof-daily",
            name: "主力统一订阅",
            target: { adapterId: "mihomo", version: "1.19.32" },
            mode: "full",
            ir: {
              schemaVersion: "1.0",
              id: "prof-daily",
              name: "主力统一订阅",
              ownerId: "u1",
              revision: "1",
              endpoints: [],
              groups: [],
              rules: [],
              resources: [],
              defaultAction: { kind: "direct" },
              runtime: {},
              nativeOverrides: {
                mihomo: {
                  schemaVersion: "1",
                  namespace: "routeweaver/native-client",
                  format: "yaml",
                  ruleMode: "prepend",
                  content: "dns:\n  enable: true\n",
                },
                surge: {
                  schemaVersion: "1",
                  namespace: "routeweaver/native-client",
                  format: "text",
                  ruleMode: "prepend",
                  content: "[General]\n",
                },
              },
            },
          },
        ]);
      }
      if (path === "/api/me/outputs") {
        return Response.json([
          {
            id: "out-daily",
            name: "主力统一订阅",
            profileId: "prof-daily",
            target: { adapterId: "mihomo", version: "1.19.32" },
            mode: "full",
            status: "published",
            revision: 1,
            publishedAt: "2026-12-16T00:00:00Z",
          },
        ]);
      }
      return Response.json([]);
    }),
  );

  const user = userEvent.setup();
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <ConfirmationProvider>
          <SubscriptionsPage />
        </ConfirmationProvider>
      </UIProviders>
    </QueryClientProvider>,
  );

  const table = await screen.findByRole("table", { name: "我的订阅列表" });
  expect(within(table).getByRole("button", { name: "查看订阅 主力统一订阅" })).toBeTruthy();
  expect(within(table).getAllByText("多客户端自动识别").length).toBeGreaterThan(0);
  expect(within(table).getByText("Mihomo 覆盖")).toBeTruthy();
  expect(within(table).getByText("Surge 覆盖")).toBeTruthy();
  // No nested sub-subscription creation button!
  expect(screen.queryByRole("button", { name: /新增客户端订阅/ })).toBeNull();

  await user.click(within(table).getByRole("button", { name: "管理 主力统一订阅" }));
  await user.click(await screen.findByRole("menuitem", { name: "删除订阅" }));
  const confirmDialog = await screen.findByRole("alertdialog");
  await user.click(within(confirmDialog).getByRole("button", { name: "删除订阅" }));

  await waitFor(() => {
    expect(deletedPaths).toEqual(["/api/me/outputs/out-daily", "/api/me/profiles/prof-daily"]);
  });
});

it("exposes dedicated sing-box and Hiddify client format pills and deep-link imports in SubscriptionAccess", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  clients.push(client);
  vi.stubGlobal(
    "fetch",
    vi.fn(async () =>
      Response.json({
        delivery: "feed",
        feedPath: "/feed/test-unified-token",
        configURL: "/feed/test-unified-token/config",
        mihomoURL: "/feed/test-unified-token/mihomo",
        singBoxURL: "/feed/test-unified-token/sing-box",
        surgeURL: "/feed/test-unified-token/surge",
        loonURL: "/feed/test-unified-token/loon",
        quanxURL: "/feed/test-unified-token/quanx",
        shadowrocketURL: "/feed/test-unified-token/shadowrocket",
      }),
    ),
  );

  const user = userEvent.setup();
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <AccessSubscription
          output={{
            id: "out-daily",
            name: "主力统一订阅",
            profileId: "prof-daily",
            status: "published",
            mode: "full",
            target: { adapterId: "mihomo", version: "1.19.32" },
            delivery: "feed",
          }}
          onClose={vi.fn()}
        />
      </UIProviders>
    </QueryClientProvider>,
  );

  const dialog = await screen.findByRole("dialog", { name: "获取「主力统一订阅」" });
  const singBoxPill = await within(dialog).findByRole("button", { name: "sing-box" });
  const hiddifyPill = within(dialog).getByRole("button", { name: "Hiddify" });
  expect(singBoxPill).toBeTruthy();
  expect(hiddifyPill).toBeTruthy();

  await user.click(singBoxPill);
  const urlInput = within(dialog).getByRole("textbox", { name: "订阅链接" }) as HTMLInputElement;
  expect(urlInput.value).toMatch(/\/feed\/test-unified-token\/sing-box$/);
  const singBoxImport = within(dialog).getByRole("link", { name: "导入到 sing-box" }) as HTMLAnchorElement;
  expect(singBoxImport.getAttribute("href")).toContain("sing-box://import-remote-profile?url=");

  await user.click(hiddifyPill);
  const hiddifyImport = within(dialog).getByRole("link", { name: "导入到 Hiddify" }) as HTMLAnchorElement;
  expect(hiddifyImport.getAttribute("href")).toContain("hiddify://import/");
});

it("uses orthogonal mode-free switches in QuickSubscriptionDialog for pure-node or unmanaged-local-runtime routing", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  clients.push(client);
  const savedProfiles: any[] = [];
  const createdOutputs: any[] = [];

  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const pathname = new URL(String(url), "http://localhost").pathname;
      const method = init?.method || "GET";
      if (pathname === "/api/me/sources") {
        return Response.json([
          {
            id: "src-hk",
            name: "香港专线",
            kind: "text",
            enabled: true,
            snapshot: {
              endpoints: [
                {
                  id: "ep-hk",
                  name: "HK-01",
                  origin: "imported",
                  connection: { protocol: "socks", host: "198.51.100.10", port: 1080 },
                },
              ],
            },
          },
        ]);
      }
      if (pathname === "/api/me/profiles/preview" && method === "POST") {
        return Response.json({
          valid: true,
          endpoints: [{ id: "ep-hk", name: "HK-01", origin: "imported", connection: { protocol: "socks", host: "198.51.100.10", port: 1080 } }],
          artifacts: [{ path: "sing-box.json", content: "{}" }],
        });
      }
      if (pathname.startsWith("/api/me/profiles") && method === "POST") {
        const body = JSON.parse(String(init?.body));
        savedProfiles.push(body);
        return Response.json({ ...body, revisionToken: "rev-1" });
      }
      if (pathname === "/api/me/outputs" && method === "POST") {
        const body = JSON.parse(String(init?.body));
        const out = { ...body, status: "published", token: "tok-orth" };
        createdOutputs.push(out);
        return Response.json(out);
      }
      return Response.json([]);
    }),
  );

  const user = userEvent.setup();
  const onOpenFullEditor = vi.fn();
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <QuickSubscriptionDialog
          open
          seed={{ sourceId: "src-hk" }}
          onClose={vi.fn()}
          onPublished={vi.fn()}
          onOpenFullEditor={onOpenFullEditor}
        />
      </UIProviders>
    </QueryClientProvider>,
  );

  const dialog = await screen.findByRole("dialog", { name: "新建订阅" });
  // Explicit mode RadioGroup ("配置模式") must not exist
  expect(within(dialog).queryByText("配置模式")).toBeNull();

  const clientConfigSwitch = await within(dialog).findByRole("switch", { name: "下发客户端分流与运行配置" });
  expect(clientConfigSwitch.getAttribute("aria-checked")).toBe("true");

  // Turn off default local port & DNS while keeping client routing rules ON
  const defaultRuntimeSwitch = within(dialog).getByRole("switch", { name: "下发默认本地端口与 DNS" });
  await user.click(defaultRuntimeSwitch);
  expect(defaultRuntimeSwitch.getAttribute("aria-checked")).toBe("false");

  await user.click(within(dialog).getByRole("button", { name: "进入完整分流编辑器" }));
  expect(onOpenFullEditor).toHaveBeenCalledTimes(1);
  const routingOnlyDraft = onOpenFullEditor.mock.calls[0][0];
  expect(routingOnlyDraft.mode).toBe("full");
  expect(routingOnlyDraft.ir.groups).toHaveLength(1);
  expect(routingOnlyDraft.ir.runtime).toEqual({ mixedPort: 0 });

  // Now toggle top-level client config OFF -> pure node delivery
  onOpenFullEditor.mockClear();
  await user.click(clientConfigSwitch);
  expect(clientConfigSwitch.getAttribute("aria-checked")).toBe("false");
  await user.click(within(dialog).getByRole("button", { name: "创建并获取订阅" }));
  await waitFor(() => expect(createdOutputs).toHaveLength(1));
  expect(savedProfiles[0].mode).toBe("nodes-only");
  expect(createdOutputs[0].mode).toBe("nodes-only");
});

it("supports orthogonal client-config switch, 0-inbound clear, and composable custom inbounds in ProfileEditor", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  clients.push(client);
  const savedBodies: any[] = [];

  const initial = {
    ...emptyProfile(),
    id: "prof-orth",
    name: "正交入站测试",
  };

  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const pathname = new URL(String(url), "http://localhost").pathname;
      const method = init?.method || "GET";
      if (pathname === "/api/me/collections/preview") {
        return Response.json({ endpoints: [], stages: [] });
      }
      if ((method === "POST" || method === "PUT") && pathname.startsWith("/api/me/profiles") && !pathname.endsWith("/preview")) {
        const body = JSON.parse(String(init?.body));
        savedBodies.push(body);
        return Response.json({ ...body, revisionToken: `rev-${savedBodies.length}` });
      }
      return Response.json([]);
    }),
  );

  const user = userEvent.setup();
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <ProfileEditor initial={initial} isNew={false} onClose={vi.fn()} />
      </UIProviders>
    </QueryClientProvider>,
  );

  // Switch to 运行设置 tab
  await user.click(await screen.findByRole("tab", { name: "运行设置" }));
  expect(screen.getByRole("spinbutton", { name: "本地混合代理端口" })).toBeTruthy();

  // One-click clear all runtime & inbounds -> 0 inbounds, 0 DNS
  await user.click(screen.getByRole("button", { name: "清空全部运行与入站配置" }));
  expect(screen.queryByRole("spinbutton", { name: "本地混合代理端口" })).toBeNull();
  expect(
    screen.getByText("当前未配置任何入站监听与 DNS，下发配置时将省略入站与 DNS 字段，由客户端自身接管。"),
  ).toBeTruthy();

  // Add a custom inbound and configure tag + port + sniff
  await user.click(screen.getByRole("button", { name: "添加入站" }));
  const tagInput = screen.getByRole("textbox", { name: "入站标识 1" });
  fireEvent.change(tagInput, { target: { value: "lan-mixed" } });
  const listenInput = screen.getByRole("textbox", { name: "入站监听地址 1" });
  fireEvent.change(listenInput, { target: { value: "0.0.0.0" } });
  const portInput = screen.getByRole("spinbutton", { name: "入站端口 1" });
  fireEvent.change(portInput, { target: { value: "10890" } });
  await user.click(screen.getByRole("checkbox", { name: "入站嗅探 1" }));

  // Toggle top-level client config OFF -> saves mode="nodes-only" while keeping custom inbound in draft IR
  const topSwitch = screen.getByRole("switch", { name: "下发客户端分流与运行配置" });
  await user.click(topSwitch);
  expect(topSwitch.getAttribute("aria-checked")).toBe("false");

  await user.click(screen.getByRole("button", { name: "仅保存草稿" }));
  await waitFor(() => expect(savedBodies).toHaveLength(1));
  expect(savedBodies[0].mode).toBe("nodes-only");
  expect(savedBodies[0].ir.runtime.mixedPort).toBe(0);
  expect(savedBodies[0].ir.runtime.dns).toBeUndefined();
  expect(savedBodies[0].ir.runtime.inbounds).toEqual([
    expect.objectContaining({
      type: "mixed",
      tag: "lan-mixed",
      listen: "0.0.0.0",
      port: 10890,
      sniff: true,
    }),
  ]);

  // Toggle top-level client config back ON -> saves mode="full" with custom inbound intact
  await user.click(topSwitch);
  await user.click(screen.getByRole("button", { name: "仅保存草稿" }));
  await waitFor(() => expect(savedBodies).toHaveLength(2));
  expect(savedBodies[1].mode).toBe("full");
  expect(savedBodies[1].ir.runtime.inbounds).toHaveLength(1);
});


it("exposes and persists same-region and landing-node stickiness switches in QuickSubscriptionDialog and ProfileEditor", async () => {
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  clients.push(client);
  const savedProfiles: any[] = [];

  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const pathname = new URL(String(url), "http://localhost").pathname;
      const method = init?.method || "GET";
      if (pathname === "/api/me/sources") {
        return Response.json([
          {
            id: "src-us",
            name: "自建节点",
            kind: "text",
            enabled: true,
            snapshot: {
              endpoints: [
                {
                  id: "ep-us-1",
                  name: "US 1 Reality",
                  region: "US",
                  origin: "platform-entry",
                  connection: { protocol: "socks", host: "198.51.100.10", port: 1080 },
                },
              ],
            },
          },
        ]);
      }
      if (pathname === "/api/templates") {
        return Response.json([
          {
            id: "tpl-sticky",
            name: "地区与服务分流精简版",
            kind: "client-profile",
            version: 1,
            spec: {
              stickyOptions: {
                regionMode: "sticky",
                landingGroups: true,
                landingIncludeIn: ["proxy"],
              },
              groups: [
                {
                  id: "proxy",
                  name: "选择代理",
                  kind: "manual",
                  members: [{ kind: "group", ref: "reg-us" }],
                },
                {
                  id: "reg-us",
                  name: "🇺🇸 美国",
                  kind: "fallback",
                  members: [],
                  dynamic: { region: "US" },
                  emptyFallback: "omit",
                },
              ],
              rules: [],
              defaultAction: { kind: "group", ref: "proxy" },
              runtime: { mixedPort: 7890 },
            },
          },
        ]);
      }
      if (pathname === "/api/me/collections/preview") {
        return Response.json({ endpoints: [], stages: [] });
      }
      if (pathname === "/api/me/profiles/preview" && method === "POST") {
        return Response.json({
          valid: true,
          endpoints: [],
          artifacts: [{ path: "mihomo.yaml", content: "{}" }],
        });
      }
      if (pathname.startsWith("/api/me/profiles") && (method === "POST" || method === "PUT")) {
        const body = JSON.parse(String(init?.body));
        savedProfiles.push(body);
        return Response.json({ ...body, revisionToken: `rev-${savedProfiles.length}` });
      }
      if (pathname === "/api/me/outputs" && method === "POST") {
        const body = JSON.parse(String(init?.body));
        return Response.json({ ...body, status: "published", token: "tok-sticky" });
      }
      return Response.json([]);
    }),
  );

  const user = userEvent.setup();
  const onOpenFullEditor = vi.fn();
  const view = render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <QuickSubscriptionDialog
          open
          seed={{ sourceId: "src-us" }}
          onClose={vi.fn()}
          onPublished={vi.fn()}
          onOpenFullEditor={onOpenFullEditor}
        />
      </UIProviders>
    </QueryClientProvider>,
  );

  const dialog = await screen.findByRole("dialog", { name: "新建订阅" });
  const tplSelect = await within(dialog).findByRole("combobox", { name: "选择分流模板" });
  await user.click(tplSelect);
  await user.click(await screen.findByRole("option", { name: /地区与服务分流精简版/ }));

  const regionSwitch = await within(dialog).findByRole("switch", { name: "同地区粘性（故障转移）" });
  const landingSwitch = within(dialog).getByRole("switch", { name: "落地节点粘性（单机多协议聚合）" });
  expect(regionSwitch.getAttribute("aria-checked")).toBe("true");
  expect(landingSwitch.getAttribute("aria-checked")).toBe("true");

  // Toggle landing-node stickiness OFF while keeping same-region stickiness ON
  await user.click(landingSwitch);
  expect(landingSwitch.getAttribute("aria-checked")).toBe("false");

  await user.click(within(dialog).getByRole("button", { name: "进入完整分流编辑器" }));
  expect(onOpenFullEditor).toHaveBeenCalledTimes(1);
  const draftFromQuick = onOpenFullEditor.mock.calls[0][0];
  expect(draftFromQuick.ir.stickyOptions).toEqual({
    regionMode: "sticky",
    landingGroups: false,
    landingIncludeIn: ["proxy"],
  });
  view.unmount();

  // Open that profile in ProfileEditor -> 策略组 tab and flip both switches
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <ProfileEditor initial={draftFromQuick} isNew={false} onClose={vi.fn()} />
      </UIProviders>
    </QueryClientProvider>,
  );

  await user.click(await screen.findByRole("tab", { name: "策略组" }));
  const editorRegionSwitch = await screen.findByRole("switch", { name: "同地区粘性（故障转移）" });
  const editorLandingSwitch = screen.getByRole("switch", { name: "落地节点粘性（单机多协议聚合）" });
  expect(editorRegionSwitch.getAttribute("aria-checked")).toBe("true");
  expect(editorLandingSwitch.getAttribute("aria-checked")).toBe("false");

  await user.click(editorRegionSwitch);
  await user.click(editorLandingSwitch);
  await user.click(screen.getByRole("button", { name: "仅保存草稿" }));
  await waitFor(() => expect(savedProfiles).toHaveLength(1));
  expect(savedProfiles[0].ir.stickyOptions).toEqual({
    regionMode: "url-test",
    landingGroups: true,
    landingIncludeIn: ["proxy"],
  });
});
