import { expect, test, type Locator, type Page } from "@playwright/test";
import { touchTargetMinimum } from "./target-size";
import { settledTask } from "./ui-settled-task";
import type {
  Collection,
  HostRecord,
  Output,
  Overview,
  Profile,
  State,
} from "../src/types";

// Complements run 41166434440's route inventory: fleet/activity had no pixels;
// collections, servers and settings only had editor/secondary-tab captures.
// These are production views with synthetic GET-boundary inventories, NOT API
// persistence, applied configuration, live health or publication acceptance.
// No access dialog is opened and no fixture contains a subscription credential.
test.use({ trace: "off", screenshot: "off", video: "off" });

const profile: Profile = {
  id: "visual-draft",
  name: "办公与远程协作分流配置",
  target: { adapterId: "mihomo", version: "1.19.32" },
  mode: "full",
  sourceIds: [],
  ir: {
    schemaVersion: "1.0",
    id: "visual-draft",
    name: "办公与远程协作分流配置",
    ownerId: "visual-admin",
    revision: "1",
    endpoints: [],
    groups: [],
    rules: [],
    resources: [],
    defaultAction: { kind: "direct" },
    runtime: {},
  },
};
const outputs: Output[] = ["办公电脑", "移动设备"].map((name, index) => ({
  id: `visual-client-${index}`,
  name,
  profileId: profile.id,
  target: profile.target,
  mode: "full",
  status: "draft",
}));
const collections: Collection[] = [
  {
    id: "visual-collection",
    name: "欧洲与亚太远程协作节点集合",
    sources: [],
    steps: [],
  },
];
const hosts: HostRecord[] = [
  {
    id: "visual-host",
    name: "远程协作服务器",
    address: "inventory.example.test",
    group: "协作团队",
    tags: ["办公", "远程"],
  },
];
const state: State = {
  nodes: [],
  users: [],
  routes: [],
  revisions: [],
  capabilities: [],
  deploymentAvailable: false,
};
const overview: Overview = {
  status: "active",
  quotaBytes: 0,
  user: {
    id: "visual-admin",
    name: "视觉审查管理员",
    enabled: true,
    quotaBytes: 0,
    usedBytes: 0,
  },
  usage: { rawBytes: 0, weightedBytes: 0 },
  routes: [],
};
const fixtures: Record<string, unknown> = {
  "/admin/ip-metadata": { available: false, sources: [], refreshAvailable: false },
  "/auth/me": {
    user: { id: "visual-admin", name: "视觉审查管理员", role: "admin" },
    csrfToken: "unused-read-only-fixture",
  },
  "/state": state,
  "/services": [],
  "/published-routes": [],
  "/settings": {
    name: "协作平台",
    registration: "invite",
    timezone: "UTC+8",
  },
  "/branding": { name: "协作平台", registration: "invite", timezone: "UTC+8" },
  "/admin/backups/schedule": { configured: false },
  "/admin/subscription-delivery": { refreshHours: 6, revision: 1 },
  "/admin/subscription-origin": {
    revision: 0,
    configuredRevision: 0,
    effectiveRevision: 0,
    draftOrigin: "",
    effectiveOrigin: "",
    defaultOrigin: "https://subscriptions.example.test",
    verificationStatus: "not-required",
    tokensUnchanged: true,
    // A literal public placeholder, never a token, credential or usable feed.
    currentLinkExample: "https://subscriptions.example.test/feed/{existing-token}",
    proposedLinkExample: "https://subscriptions.example.test/feed/{existing-token}",
  },
  "/audit": [
    {
      id: "visual-audit",
      actorId: "visual-admin",
      action: "service.saved",
      targetId: "visual-service",
      at: "2026-10-27T08:00:00Z",
    },
  ],
  "/admin/fleet-batches": [],
  "/hosts": hosts,
  "/core-instances": [],
  "/managed-endpoints": [],
  "/links": [],
  "/server-deployments": [],
  "/me/sources": [
    { id: "visual-source-eu", name: "欧洲办公节点", kind: "text", enabled: true },
    { id: "visual-source-ap", name: "亚太远程协作节点", kind: "url", enabled: true },
  ],
  "/me/collections": collections,
  "/me/overview": overview,
  "/me/actions": {
    asOf: "2026-11-15T08:00:00Z",
    items: [],
    partial: false,
    uncheckedOutputs: [],
    platformRouteIds: [],
    platformRoutesComplete: true,
  },
  "/me/profiles": [profile],
  "/me/profiles/visual-draft/reveal": profile,
  "/me/resources": [],
  "/me/platform-entries": [],
  "/auth/sessions": [],
  "/admin/accounts": [],
  "/me/outputs": outputs,
  "/me/outputs/independent": { items: [] },
  "/me/insights": { asOf: "2026-11-14T08:00:00Z", timezone: "UTC+8", daily: [], routes: [], admission: { available: false, asOf: "2026-11-14T08:00:00Z", maxLeaseSeconds: 0, onlineIps: [], activeStreams: 0 }, limits: { onlineIpLimit: 0, connectionLimit: 0, entryRateBps: 0 } },
  "/me/subscription-fetches": { items: [], collectionStartedAt: null },
  "/me/openvpn-entries": [],
  "/me/output-usage": { asOf: "2026-11-14T08:00:00Z", period: "current-cycle", windowStart: "2026-11-01T00:00:00Z", windowEnd: "2026-12-01T00:00:00Z", complete: true, outputs: [], unattributedRawBytes: 0, unattributedWeightedBytes: 0 },
};

async function readOnlyInventory(page: Page, overrides: Record<string, unknown> = {}) {
  const baseURL = test.info().project.use.baseURL;
  if (
    !baseURL ||
    !["127.0.0.1", "localhost", "[::1]"].includes(new URL(baseURL).hostname)
  )
    throw new Error("Visual gap QA requires a loopback base URL");
  const origin = new URL(baseURL).origin;
  const unexpected: string[] = [];
  await page.route("**/*", (route) => {
    const request = route.request(),
      url = new URL(request.url());
    if (url.origin !== origin) {
      unexpected.push("external request");
      return route.abort();
    }
    if (!url.pathname.startsWith("/api/")) return route.continue();
    const path = url.pathname.slice(4);
    if (request.method() !== "GET" || !(path in fixtures || path in overrides)) {
      unexpected.push(`${request.method()} ${path}`);
      return route.fulfill({
        status: 503,
        json: { detail: "Unsupported read-only visual fixture request" },
      });
    }
    return route.fulfill({ json: overrides[path] ?? fixtures[path] });
  });
  return unexpected;
}

// Reconstructed acceptance for shared console controls. Synthetic GET fixtures
// establish task behavior/pixels only, not deployment or production health.
for (const width of [1280, 390]) {
  test(`refined resource controls and task spacing at ${width}`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 900 });
    const unexpected = await readOnlyInventory(page);
    await page.goto("/#sources");
    const toolbar = page.getByRole("search", { name: "查找订阅来源", exact: true });
    const search = toolbar.getByRole("textbox", { name: "搜索来源", exact: true });
    await expect(page.getByRole("button", { name: "欧洲办公节点 文本导入", exact: true })).toBeVisible();
    await search.fill("欧洲");
    const table = page.getByRole("table");
    await expect(table).toHaveAccessibleDescription("找到 1 个私有来源 共 2 个私有来源");
    const summaryId = await table.getAttribute("aria-describedby");
    expect(summaryId).toBeTruthy();
    const summary = page.locator(`[id="${summaryId}"]`);
    await expect(summary).toHaveText(/^找到 1 个私有来源\s*共 2 个私有来源$/);
    await expect(summary.getByText("找到 1 个私有来源", { exact: true })).toBeVisible();
    await expect(summary.getByText("共 2 个私有来源", { exact: true })).toBeVisible();
    await expect(summary).toBeVisible();
    await expect(toolbar.getByText("找到 1 个私有来源", { exact: true })).toHaveCount(0);
    await expect(toolbar.getByText("共 2 个私有来源", { exact: true })).toHaveCount(0);
    await expect(table.locator("tbody tr")).toHaveCount(1);
    await expect(page.getByRole("button", { name: "亚太远程协作节点 订阅链接", exact: true })).toHaveCount(0);
    const clear = toolbar.getByRole("button", { name: "清除搜索输入", exact: true });
    for (const control of [search, clear]) expect((await control.boundingBox())?.height).toBeGreaterThanOrEqual(touchTargetMinimum(page));
    // Inventory feedback belongs to the table, including at narrow widths;
    // it no longer competes with the compact search control for row space.
    const sourceSearchBox = (await search.locator("..").boundingBox())!;
    const summaryBox = (await summary.boundingBox())!;
    const tableViewport = (await table.locator("..").boundingBox())!;
    expect(summaryBox.y).toBeGreaterThanOrEqual(sourceSearchBox.y + sourceSearchBox.height);
    expect(Math.abs(summaryBox.x - sourceSearchBox.x)).toBeLessThanOrEqual(1);
    expect(summaryBox.x).toBeCloseTo(tableViewport.x, 0);
    expect(summaryBox.width).toBeCloseTo(tableViewport.width, 0);
    expect(summaryBox.y + summaryBox.height).toBeCloseTo(tableViewport.y, 0);
    await page.screenshot({ path: info.outputPath(`refined-source-toolbar-${width}.png`), fullPage: true });
    await clear.focus();
    await page.keyboard.press("Enter");
    await expect(search).toBeFocused();
    await expect(search).toHaveValue("");
    await expect(summary).toHaveText("共 2 个私有来源");
    await expect(table).toHaveAccessibleDescription("共 2 个私有来源");
    await expect(table.locator("tbody tr")).toHaveCount(2);
    await expect(page.getByRole("button", { name: "亚太远程协作节点 订阅链接", exact: true })).toBeVisible();
    await page.getByRole("button", { name: "添加来源", exact: true }).click();
    const sourceDialog = page.getByRole("dialog", { name: "添加订阅来源", exact: true });
    await expect(sourceDialog.getByRole("textbox", { name: "来源名称", exact: true })).toBeVisible();
    await settledTask(sourceDialog);
    await page.screenshot({ path: info.outputPath(`refined-source-dialog-${width}.png`) });
    await sourceDialog.getByRole("button", { name: "取消", exact: true }).click();
    await expect(sourceDialog).toHaveCount(0);

    // The range tools belong to a selected path, not the initial empty plan.
    const fleetInstance = {
      id: "visual-core",
      hostId: "visual-host",
      name: "协作核心",
      adapterId: "routeweaver/managed-xray",
      version: "26.10.31-rw1",
    };
    const origin = new URL(test.info().project.use.baseURL!).origin;
    await page.route(`${origin}/api/core-instances`, (route) =>
      route.request().method() === "GET"
        ? route.fulfill({ json: [fleetInstance] })
        : route.fallback(),
    );
    await page.route(`${origin}/api/server-deployments`, (route) =>
      route.request().method() === "GET"
        ? route.fulfill({
            json: [
              {
                id: "visual-path",
                name: "协作转发路径",
                ir: { programs: [{ instance: fleetInstance }] },
              },
            ],
          })
        : route.fallback(),
    );
    await page.goto("/#fleet");
    await page.getByRole("button", { name: "计划变更", exact: true }).click();
    const plan = page.getByRole("dialog", {
      name: "计划批量变更",
      exact: true,
    });
    await expect(
      plan.getByRole("search", { name: "筛选执行范围", exact: true }),
    ).toHaveCount(0);
    await plan
      .getByRole("combobox", { name: "批量变更转发路径", exact: true })
      .click();
    await page
      .getByRole("option", { name: "协作转发路径", exact: true })
      .click();
    const range = plan.getByRole("search", { name: "筛选执行范围", exact: true });
    await range.scrollIntoViewIfNeeded();
    const groupFilter = range.getByRole("combobox", { name: "筛选服务器分组", exact: true });
    const tagFilter = range.getByRole("combobox", { name: "筛选服务器标签", exact: true });
    const rangeSearch = range.getByRole("textbox", { name: "筛选批量变更实例", exact: true });
    await groupFilter.click();
    await page.getByRole("option", { name: "协作团队", exact: true }).click();
    await tagFilter.click();
    await page.getByRole("option", { name: "办公", exact: true }).click();
    await page.keyboard.press("Escape");
    await expect(tagFilter).toBeFocused();
    await expect(groupFilter).toHaveText("协作团队");
    const removeTag = range.getByRole("button", { name: "移除 办公", exact: true });
    await expect(removeTag).toBeVisible();
    await range.scrollIntoViewIfNeeded();
    const groupBox = (await groupFilter.boundingBox())!;
    const tagBox = (await tagFilter.boundingBox())!;
    const searchBox = (await rangeSearch.boundingBox())!;
    await page.screenshot({ path: info.outputPath(`refined-fleet-filters-${width}.png`) });
    await info.attach(`fleet-filter-geometry-${width}`, {
      body: JSON.stringify({ search: searchBox, group: groupBox, tags: tagBox, toolbar: await range.boundingBox() }),
      contentType: "application/json",
    });
    for (const box of [groupBox, tagBox, searchBox]) expect(box.height).toBeGreaterThanOrEqual(touchTargetMinimum(page));
    const labelBox = (await range.getByText("服务器标签", { exact: true }).boundingBox())!;
    if (width >= 1280) {
      expect(Math.abs(groupBox.y - tagBox.y)).toBeLessThanOrEqual(2);
      expect(Math.abs(searchBox.y - tagBox.y)).toBeLessThanOrEqual(2);
      expect(labelBox.x + labelBox.width).toBeLessThanOrEqual(tagBox.x);
      expect(Math.abs(labelBox.y + labelBox.height / 2 - tagBox.y - tagBox.height / 2)).toBeLessThanOrEqual(2);
    } else expect(labelBox.y + labelBox.height).toBeLessThanOrEqual(tagBox.y);
    expect(await range.evaluate(el => el.scrollWidth)).toBeLessThanOrEqual((await range.boundingBox())!.width + 1);
    await removeTag.focus();
    await page.keyboard.press("Enter");
    await expect(removeTag).toHaveCount(0);
    await expect(groupFilter).toHaveText("协作团队");
    await rangeSearch.fill("远程");
    await range.getByRole("button", { name: "清除搜索输入", exact: true }).click();
    await expect(rangeSearch).toBeFocused();
    await expect(rangeSearch).toHaveValue("");
    await plan.getByRole("button", { name: "关闭", exact: true }).click();
    await page.getByRole("alertdialog", { name: "放弃未创建的批量变更计划？", exact: true }).getByRole("button", { name: "放弃计划", exact: true }).click();
    await expect(plan).toHaveCount(0);

    await page.goto("/#settings");
    await expect(page.getByRole("button", { name: "编辑平台名称", exact: true })).toBeVisible();
    await expect(page.getByRole("form", { name: "平台基本设置" }).getByText("协作平台", { exact: true })).toBeVisible();
    const settingsForm = page.getByRole("form", { name: "平台基本设置", exact: true });
    await expect(settingsForm.getByRole("combobox")).toHaveCount(0);
    await expect(page.getByRole("heading", { name: "基本设置", exact: true })).toHaveCount(0);
    for (const [label, value, action] of [
      ["平台名称", "协作平台", "编辑平台名称"],
      ["平台 Logo", "默认图标", "设置 Logo"],
      ["默认时区", "UTC+8", "修改时区"],
      ["账号注册", "仅受邀用户", "修改注册方式"],
    ]) {
      const term = settingsForm.getByRole("term").filter({ hasText: new RegExp(`^${label}$`) });
      const row = term.locator("..");
      await expect(row.locator(":scope > dt + dd")).toHaveText(value);
      await expect(row.getByRole("button", { name: action, exact: true })).toBeVisible();
      const surface = row.locator("xpath=ancestor::*[contains(@class, 'settings-surface')][1]");
      const bounds = (await surface.boundingBox())!;
      const rowBounds = (await row.boundingBox())!;
      expect(rowBounds.x).toBeCloseTo(bounds.x, 0);
      expect(rowBounds.width).toBeCloseTo(bounds.width, 0);
    }
    const platform = page.getByRole("region", { name: "平台信息", exact: true });
    for (const title of ["平台外观", "常规设置"]) {
      const heading = platform.getByRole("heading", { name: title, exact: true });
      const card = heading.locator('xpath=ancestor::*[@data-slot="card"][1]');
      const headingBox = (await heading.boundingBox())!;
      const contentBox = (await card.locator(".settings-surface").boundingBox())!;
      expect(headingBox.y + headingBox.height).toBeLessThan(contentBox.y);
      await expect(card.locator(".settings-row")).toHaveCount(2);
    }
    const originHelp = page.getByText("使用 {token} 代表订阅凭据，留空使用默认订阅地址", { exact: true });
    const originSave = page.getByRole("button", { name: "保存模板", exact: true });
    await expect(originHelp).toBeVisible();
    const originHelpBox = (await originHelp.boundingBox())!;
    const originSaveBox = (await originSave.boundingBox())!;
    expect(originHelpBox.y + originHelpBox.height).toBeLessThanOrEqual(originSaveBox.y);
    // 2026-11-11: user requested the installed shadcn radix-nova defaults.
    // Keep task action controls at 44px; tab bars use the registry's 32px rail.
    for (const list of await page.getByRole("tablist").all()) {
      expect((await list.boundingBox())!.height).toBeCloseTo(32, 0);
      const initiallySelected = list.getByRole("tab", { selected: true });
      const selectedName = await initiallySelected.textContent();
      for (const tab of await list.getByRole("tab").all()) {
        const box = (await tab.boundingBox())!;
        expect(box.height).toBeGreaterThanOrEqual(24);
        expect(box.height).toBeLessThanOrEqual(26);
        await tab.focus();
        await expect(tab).toBeFocused();
        await expect(tab).toBeInViewport({ ratio: 1 });
      }
      await list.getByRole("tab", { name: selectedName!, exact: true }).click();
    }
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width + 1);
    await page.screenshot({ path: info.outputPath(`refined-settings-${width}.png`), fullPage: true });
    await page.route("**/api/auth/me", route => route.fulfill({ status: 401, json: { detail: "Sign in required for the synthetic login view" } }));
    await page.goto("/");
    await expect(page.getByRole("heading", { name: "登录 协作平台", exact: true })).toBeVisible();
    const password = page.getByLabel("密码", { exact: true });
    const inputBox = (await password.boundingBox())!;
    const outlineBox = (await password.locator("..").boundingBox())!;
    const revealBox = (await page.getByRole("button", { name: "显示密码", exact: true }).boundingBox())!;
    expect(inputBox.height).toBeGreaterThanOrEqual(touchTargetMinimum(page));
    expect(revealBox.height).toBeGreaterThanOrEqual(touchTargetMinimum(page));
    expect(outlineBox.y).toBeLessThanOrEqual(inputBox.y);
    expect(outlineBox.y + outlineBox.height).toBeGreaterThanOrEqual(inputBox.y + inputBox.height);
    await page.screenshot({ path: info.outputPath(`refined-login-controls-${width}.png`) });
    expect(unexpected, "No writes or unmodelled fixture requests").toEqual([]);
  });
}

const surfaces = [
  {
    route: "fleet",
    title: "执行任务",
    state: "empty-history",
    ready: "暂无批量变更",
  },
  {
    route: "activity",
    title: "变更记录",
    state: "audit-and-empty-generations",
    ready: "保存服务方案",
  },
  {
    route: "collections",
    title: "节点集合",
    state: "saved-list",
    ready: collections[0].name,
  },
  {
    route: "servers",
    title: "服务器",
    state: "registered-host-list",
    ready: hosts[0].name,
  },
  {
    route: "settings",
    title: "平台设置",
    state: "default-basic-settings",
    ready: "当前链接示例",
  },
  // Existing API journeys cover desktop subscriptions and inbox. Capture the
  // missing narrow inventory here without opening access or publication views.
  {
    route: "subscriptions",
    title: "我的订阅",
    state: "unpublished-client-list",
    ready: profile.name,
    narrowOnly: true,
  },
];

for (const width of [1440, 390]) {
  test(`fixture-backed missing route surfaces at ${width}`, async ({
    page,
  }, info) => {
    await page.setViewportSize({ width, height: width < 700 ? 844 : 1000 });
    const unexpected = await readOnlyInventory(page);
    const errors: string[] = [];
    page.on("pageerror", (error) => errors.push(error.message));
    const captured: { route: string; state: string; filename: string }[] = [];
    for (const surface of surfaces.filter(
      (item) => !item.narrowOnly || width < 700,
    )) {
      await test.step(`${surface.route}: ${surface.state}`, async () => {
        await page.goto(`/#${surface.route}`);
        const main = page.getByRole("main");
        await expect(
          main.getByRole("heading", { name: surface.title, exact: true }),
        ).toBeVisible();
        await expect(
          surface.route === "collections"
            ? main.getByRole("cell", { name: surface.ready, exact: true })
            : main.getByText(surface.ready, { exact: true }),
        ).toBeVisible();
        if (surface.route === "activity")
          await expect(
            main.getByText("还没有配置记录", { exact: true }),
          ).toBeVisible();
        if (surface.route === "servers")
          await expect(
            main.getByRole("tab", { name: "服务器 1", exact: true }),
          ).toHaveAttribute("aria-selected", "true");
        if (surface.route === "settings") {
          // This fixture supplies an explicit default origin. Verify each
          // displayed value remains paired with its actual settings label.
          const origin = main.getByRole("region", { name: "订阅链接设置", exact: true });
          await expect(origin.getByRole("term").filter({ hasText: /^当前链接示例$/ })
            .locator("xpath=following-sibling::dd")).toHaveText("https://subscriptions.example.test/feed/{existing-token}");
          await expect(origin.getByText("跟随当前访问地址", { exact: true })).toHaveCount(0);
          await expect(
            main.getByRole("tab", { name: "基本设置", exact: true }),
          ).toHaveAttribute("aria-selected", "true");
          await expect(main.getByRole("button", { name: "编辑平台名称", exact: true })).toBeVisible();
          await expect(main.getByRole("form", { name: "平台基本设置" }).getByText("协作平台", { exact: true })).toBeVisible();
        }
        if (surface.route === "subscriptions") {
          await expect(
            main.getByRole("row", {
              name: "客户端订阅 办公电脑",
              exact: true,
            }),
          ).toBeVisible();
          await expect(
            main.getByRole("row", {
              name: "客户端订阅 移动设备",
              exact: true,
            }),
          ).toBeVisible();
        }
        await expect(page.getByRole("dialog")).toHaveCount(0);
        await expect(page.getByRole("alertdialog")).toHaveCount(0);
        expect(
          await page.evaluate(() => document.documentElement.scrollWidth),
        ).toBeLessThanOrEqual(width + 1);
        expect(
          unexpected,
          "No writes, external calls or unmodelled API requests",
        ).toEqual([]);
        expect(errors, "No render errors").toEqual([]);
        const filename = `fixture-${surface.route}-${surface.state}-${width}.png`;
        await page.screenshot({
          path: info.outputPath(filename),
          fullPage: true,
        });
        captured.push({ route: surface.route, state: surface.state, filename });
      });
    }
    await info.attach("fixture-backed-route-capture-scope", {
      body: JSON.stringify(
        {
          viewport: { width },
          boundary:
            "synthetic GET inventories only; no writes or backend acceptance",
          captured,
        },
        null,
        2,
      ),
      contentType: "application/json",
    });
  });
}

async function settleSectionNavigation(page: Page) {
  await page.evaluate(() => new Promise<void>(resolve => {
    requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
  }));
}

async function focusedControlGeometry(target: Locator) {
  await expect(target).toBeFocused();
  const geometry = await target.evaluate(element => {
    const box = element.getBoundingClientRect();
    const x = box.x + box.width / 2, y = box.y + box.height / 2;
    const hit = document.elementFromPoint(x, y);
    const sticky = document.querySelector(".profile-publish-action")!.getBoundingClientRect();
    return { scrollY: window.scrollY, x, y, top: box.top, bottom: box.bottom,
      viewportHeight: innerHeight, stickyBottom: sticky.bottom,
      receivesPointer: !!hit && (hit === element || element.contains(hit)) };
  });
  expect(geometry.y).toBeGreaterThanOrEqual(0);
  expect(geometry.y).toBeLessThan(geometry.viewportHeight);
  expect(geometry.top).toBeGreaterThanOrEqual(geometry.stickyBottom);
  expect(geometry.receivesPointer).toBe(true);
  return geometry;
}

async function expectAlignedSurfaces(surfaces: Locator[]) {
  const edges = [];
  for (const surface of surfaces) {
    await expect(surface).toHaveCount(1);
    await expect(surface).toBeVisible();
    const box = (await surface.boundingBox())!;
    edges.push({ left: box.x, right: box.x + box.width });
  }
  for (const edge of edges.slice(1)) {
    expect(Math.abs(edge.left - edges[0].left)).toBeLessThanOrEqual(1);
    expect(Math.abs(edge.right - edges[0].right)).toBeLessThanOrEqual(1);
  }
}

// Real production composition with read-only fixtures: context is navigation or
// existing account usage, never fabricated telemetry. Geometry awaits CI.
for (const width of [3440, 2880, 2560, 2304, 1920, 1536, 1440, 1366, 1280, 1024, 768, 390, 320]) {
  test(`contextual page composition preserves local tasks at ${width}`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: width === 320 ? 480 : 900 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    const populatedProfile: Profile = {
      ...profile,
      ir: { ...profile.ir, endpoints: [
        { id: "visual-tokyo", name: "东京远程办公连接 Tokyo workspace", origin: "imported", connection: { protocol: "socks", host: "tokyo.example.test", port: 1080 } },
        { id: "visual-london", name: "伦敦跨区域协作备用连接 London workspace", origin: "imported", connection: { protocol: "socks", host: "london.example.test", port: 1080 } },
      ] },
    };
    const unexpected = await readOnlyInventory(page, {
      "/me/profiles": [populatedProfile],
      "/me/profiles/visual-draft/reveal": populatedProfile,
      // Keep the overview sparse, like the reported page, rather than filling
      // the screen with extra records that could conceal the outer-frame gap.
      "/me/outputs": [outputs[0]],
      "/me/overview": {
      ...overview,
      quotaBytes: 100 * 1024 ** 3, remainingBytes: 75 * 1024 ** 3,
      service: { id: "visual-service", name: "跨区域协作与远程办公服务 International-Remote-Workspace", quotaBytes: 100 * 1024 ** 3, routeIds: ["visual-route", "visual-route-two", "visual-route-three"], cycle: { mode: "monthly", timezone: "UTC+8" } },
      usage: { rawBytes: 20 * 1024 ** 3, weightedBytes: 25 * 1024 ** 3 },
      cycle: { nextReset: "2026-12-01T00:00:00+08:00", timezone: "UTC+8" },
      routes: [
        { id: "visual-route", name: "欧洲与亚太协作线路 LongRemoteWorkspaceConnection", rateMicros: 1500000 },
        { id: "visual-route-two", name: "北美与跨区域工作线路 AnotherLongRemoteWorkspaceConnection", rateMicros: 1000000 },
        { id: "visual-route-three", name: "备用协作线路 BackupInternationalRemoteWorkspaceConnection", rateMicros: 500000 },
      ],
    } });
    await page.goto("/#settings");
    const editName = page.getByRole("button", { name: "编辑平台名称", exact: true });
    await expect(editName).toBeVisible();
    const name = page.getByRole("textbox", { name: "平台名称", exact: true });
    await expect(name).toHaveCount(0);
    const cardWithHeading = (heading: string) => page.locator('[data-slot="card"]').filter({
      has: page.getByRole("heading", { name: heading, exact: true }),
    });
    const layout = page.locator(".platform-settings-page");
    const basic = page.getByRole("tab", { name: "基本设置", exact: true });
    const backup = page.getByRole("tab", { name: "备份与恢复", exact: true });
    await expect(basic).toHaveAttribute("aria-selected", "true");
    const linkSection = page.getByRole("region", { name: "订阅链接设置", exact: true });
    await expectAlignedSurfaces([
      page.getByRole("region", { name: "平台信息", exact: true }),
      linkSection,
    ]);
    expect((await layout.boundingBox())!.width).toBeLessThanOrEqual(896);
    await page.screenshot({ path: info.outputPath(`context-settings-${width}.png`), fullPage: true });

    await editName.click();
    await expect(name).toBeFocused();
    await name.fill("未保存的平台信息");
    const template = linkSection.getByRole("textbox", { name: "订阅链接模板" });
    await template.fill("https://draft.example.test/sub/{token}");
    const historyBefore = await page.evaluate(() => ({ hash: location.hash, length: history.length }));
    await backup.focus();
    await page.keyboard.press("Enter");
    await expect(backup).toHaveAttribute("aria-selected", "true");
    await expect(page.getByRole("region", { name: "恢复备份设置", exact: true })).toBeVisible();
    const backupActions = page.getByRole("group", { name: "备份操作", exact: true });
    const createBackup = backupActions.getByRole("button", { name: "创建加密备份", exact: true });
    const checkCapacity = backupActions.getByRole("button", { name: "检查历史容量", exact: true });
    await expect(createBackup).toBeVisible();
    await expect(checkCapacity).toBeVisible();
    await createBackup.focus();
    await page.keyboard.press("Tab");
    await expect(checkCapacity).toBeFocused();
    await page.screenshot({ path: info.outputPath(`context-backup-${width}.png`), fullPage: true });

    await basic.focus();
    await page.keyboard.press("Enter");
    await expect(basic).toHaveAttribute("aria-selected", "true");
    await expect(name).toHaveValue("未保存的平台信息");
    await expect(template).toHaveValue("https://draft.example.test/sub/{token}");
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    expect(await page.evaluate(() => ({ hash: location.hash, length: history.length }))).toEqual(historyBefore);
    await page.getByRole("button", { name: "取消名称修改", exact: true }).click();
    await template.fill("");
    await page.goto("/#account-security");
    await expectAlignedSurfaces([
      cardWithHeading("修改密码"),
      cardWithHeading("登录会话"),
      cardWithHeading("账号恢复与退役"),
      cardWithHeading("管理员二次验证"),
    ]);
    for (const label of ["当前密码", "新密码", "确认新密码", "验证当前密码"]) {
      const field = page.getByLabel(label, { exact: true });
      const measure = await field.evaluate(element => {
        const content = element.closest('[data-slot="card-content"]')!;
        const control = element.closest('[data-slot="input-group"]')!;
        const style = getComputedStyle(content);
        return {
          width: control.getBoundingClientRect().width,
          available: content.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight),
        };
      });
      expect(measure.width).toBeLessThanOrEqual(576);
      if (width <= 390) expect(measure.width).toBeCloseTo(measure.available, 0);
    }
    for (const label of ["登录会话设置", "账号恢复与退役设置"]) {
      const region = page.getByRole("region", { name: label, exact: true });
      await expect(region.getByText(label === "登录会话设置" ? "没有有效会话。" : "没有账号记录。", { exact: true })).toBeVisible();
      await expect(region.getByRole("list")).toHaveCount(0);
    }
    await page.screenshot({ path: info.outputPath(`context-account-security-${width}.png`), fullPage: true });
    const mfa = page.getByRole("region", { name: "管理员二次验证设置", exact: true });
    await expect(mfa.getByLabel("验证当前账号密码", { exact: true })).toBeVisible();
    await page.goto("/#subscriptions");
    // Subscription management owns its full canvas. Usage has moved to Overview;
    // the hidden legacy context must not reserve an obsolete 320px rail.
    await expect(page.getByRole("heading", { name: "我的订阅", exact: true })).toBeVisible();
    const content = page.locator('.workspace-canvas > .workspace-content');
    const subscriptionPrimary = (await content.boundingBox())!;
    await expect(page.locator('.workspace-context')).toBeHidden();
    const createBox = (await page.getByRole("button", { name: "新建分流配置", exact: true }).boundingBox())!;
    const titleBox = (await page.getByRole("heading", { name: "我的订阅", exact: true }).boundingBox())!;
    expect(titleBox.x).toBeCloseTo(subscriptionPrimary.x, 0);
    if (width >= 1024) expect(createBox.x + createBox.width).toBeCloseTo(subscriptionPrimary.x + subscriptionPrimary.width, 0);
    const routes = page.getByRole("region", { name: "平台提供的线路 3 条", exact: true });
    await expect(routes).toBeVisible();
    await expect(routes.getByRole("listitem")).toHaveCount(3);
    for (const [index, multiplier] of ["1.5×", "1×", "0.5×"].entries()) {
      const row = routes.getByRole("listitem").nth(index);
      const rate = row.getByText(multiplier, { exact: true });
      await expect(rate).toBeVisible();
      const nameBox = (await row.getByRole("heading").boundingBox())!;
      const rateBox = (await rate.boundingBox())!;
      const rowBox = (await row.boundingBox())!;
      expect(rateBox.x).toBeGreaterThanOrEqual(nameBox.x + nameBox.width);
      expect(rateBox.x + rateBox.width).toBeLessThanOrEqual(rowBox.x + rowBox.width + 1);
      expect(await row.evaluate(el => el.scrollWidth)).toBeLessThanOrEqual(rowBox.width + 1);
    }
    const mainBox = (await page.locator(".subscription-task-main").boundingBox())!;
    const routesBox = (await routes.boundingBox())!;
    if (subscriptionPrimary.width >= 992) {
      expect(routesBox.x).toBeGreaterThanOrEqual(mainBox.x + mainBox.width);
      expect(routesBox.y).toBeCloseTo(mainBox.y, 0);
    } else expect(routesBox.y).toBeGreaterThanOrEqual(mainBox.y + mainBox.height);
    await expect(page.getByRole("row", { name: "客户端订阅 办公电脑", exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await page.screenshot({ path: info.outputPath(`context-subscriptions-${width}.png`), fullPage: true });
    // Keep the recorded quota assertion on its new page rather than dropping it.
    await page.goto("/#overview");
    await expect(page.getByRole("heading", { name: "概览", exact: true })).toBeVisible();
    await expect(page.getByText("本周期剩余额度", { exact: true })).toBeVisible();
    await expect(page.getByText("75 GiB", { exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await page.screenshot({ path: info.outputPath(`context-usage-visible-${width}.png`), fullPage: true });
    await page.goto("/#subscriptions");
    await page.getByRole("button", { name: "编辑配置", exact: true }).click();
    await expect(page.getByRole("navigation", { name: "配置内容", exact: true })).toHaveCount(0);
    const profileTabs = page.getByRole("tablist", { name: "配置内容", exact: true });
    await expect(profileTabs).toBeVisible();
    await expect(page.getByRole("tablist")).toHaveCount(1);
    const editor = page.locator(".profile-intent-editor");
    const profilePrimary = (await editor.boundingBox())!;
    expect(profilePrimary.width).toBeLessThanOrEqual(1280);
    const editorCanvas = (await editor.locator("..").boundingBox())!;
    expect(profilePrimary.x - editorCanvas.x).toBeCloseTo(editorCanvas.x + editorCanvas.width - profilePrimary.x - profilePrimary.width, 0);
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    const profileTitle = (await page.getByRole("heading", { name: profile.name, exact: true }).boundingBox())!;
    expect(profileTitle.x).toBeCloseTo(profilePrimary.x, 0);
    const inspect = (await page.getByRole("button", { name: "检查发布", exact: true }).boundingBox())!;
    if (width >= 1024) expect(inspect.x + inspect.width).toBeCloseTo(profilePrimary.x + profilePrimary.width, 0);
    await expect(page.getByText("2 个有效连接", { exact: true })).toBeVisible();
    await page.getByRole("button", { name: "编辑来源", exact: true }).click();
    const inputTask = (await page.locator(".profile-input-task").boundingBox())!;
    const trafficTask = (await page.locator(".profile-traffic-task").boundingBox())!;
    const profileTaskWidth = (await page.locator(".profile-intent-grid").boundingBox())!.width;
    if (profileTaskWidth >= 704) {
      expect(inputTask.y).toBeCloseTo(trafficTask.y, 0);
      // The user chooses where traffic goes before configuring optional sources.
      expect(inputTask.x).toBeGreaterThan(trafficTask.x + trafficTask.width);
      expect(inputTask.width).toBeGreaterThanOrEqual(340);
      expect(trafficTask.width).toBeGreaterThanOrEqual(340);
    } else expect(inputTask.y).toBeGreaterThanOrEqual(trafficTask.y + trafficTask.height);
    await page.screenshot({ path: info.outputPath(`context-profile-${width}.png`), fullPage: true });
    if (width <= 390) {
      // Record the real initial viewport separately from the full-page capture.
      await page.evaluate(() => window.scrollTo({ top: 0, behavior: "instant" }));
      await settleSectionNavigation(page);
      expect(await page.evaluate(() => window.scrollY)).toBe(0);
      const title = (await page.getByRole("heading", { name: profile.name, exact: true }).boundingBox())!;
      const actions = (await page.locator(".profile-publish-action").boundingBox())!;
      const name = (await page.getByRole("textbox", { name: "配置名称", exact: true }).boundingBox())!;
      expect(title.y + title.height).toBeLessThanOrEqual(actions.y);
      expect(actions.y + actions.height).toBeLessThanOrEqual(name.y);
      await page.screenshot({ path: info.outputPath(`context-profile-initial-viewport-${width}.png`) });
    }
    const profileHistory = await page.evaluate(() => ({ hash: location.hash, length: history.length }));
    expect((await profileTabs.boundingBox())!.height).toBeCloseTo(32, 0);
    const controls = profileTabs.getByRole("tab");
    const keyboardGeometry = [];
    await controls.first().focus();
    for (let index = 0; index < await controls.count(); index++) {
      if (index) await page.keyboard.press("ArrowRight");
      await expect(controls.nth(index)).toHaveAttribute("aria-selected", "true");
      await expect(controls.nth(index)).toBeInViewport({ ratio: 1 });
      const tabBox = (await controls.nth(index).boundingBox())!;
      expect(tabBox.height).toBeGreaterThanOrEqual(24);
      expect(tabBox.height).toBeLessThanOrEqual(26);
      await expect(profileTabs.getByRole("tab", { selected: true })).toHaveCount(1);
      if (width <= 390) keyboardGeometry.push(await focusedControlGeometry(controls.nth(index)));
    }
    const runtime = page.getByRole("tab", { name: "运行设置", exact: true });
    await settleSectionNavigation(page);
    await expect(runtime).toBeFocused();
    await expect(runtime).toHaveAttribute("aria-selected", "true");
    expect(await page.evaluate(() => ({ hash: location.hash, length: history.length }))).toEqual(profileHistory);
    await expect(page.getByRole("textbox", { name: "配置名称", exact: true })).toHaveValue(profile.name);
    await expect(page.getByRole("region", { name: "连接与流量", exact: true })).toBeVisible();
    await expect(page.getByRole("combobox", { name: "默认流量行为", exact: true })).toContainText("直连");
    if (width <= 390) {
      await info.attach(`profile-tabs-keyboard-hit-testing-${width}`, {
        body: JSON.stringify(keyboardGeometry), contentType: "application/json",
      });
      await page.screenshot({ path: info.outputPath(`context-profile-tabs-keyboard-${width}.png`) });
    }
    const strip = (await page.locator(".profile-editor-tools [role=tablist]").boundingBox())!;
    const panel = (await page.getByRole("tabpanel", { name: "运行设置", exact: true }).boundingBox())!;
    expect(panel.y - strip.y - strip.height).toBeGreaterThanOrEqual(0);
    expect(panel.y - strip.y - strip.height).toBeLessThanOrEqual(32);
    const saveActions = page.getByRole("group", { name: "保存与检查配置" });
    await expect(saveActions.getByRole("button", { name: "保存草稿" })).toBeVisible();
    const saveBox = (await saveActions.boundingBox())!;
    expect(saveBox.y + saveBox.height).toBeLessThanOrEqual(strip.y);
    const capabilities = page.getByRole("group", { name: "客户端网络能力", exact: true });
    const rows = capabilities.locator(":scope > .runtime-setting-row");
    await expect(rows).toHaveCount(3);
    const rhythm = await rows.evaluateAll(elements => elements.map(el => {
      const box = el.getBoundingClientRect();
      const title = el.querySelector("h3")!;
      const helper = el.querySelector("p")!;
      return { x: box.x, y: box.y, width: box.width, height: box.height,
        titleColor: getComputedStyle(title).color,
        title: getComputedStyle(title).fontWeight, helper: getComputedStyle(helper).color };
    }));
    for (let i = 1; i < rhythm.length; i++) {
      expect(rhythm[i].x).toBeCloseTo(rhythm[0].x, 0);
      expect(rhythm[i].width).toBeCloseTo(rhythm[0].width, 0);
      expect(rhythm[i].y).toBeCloseTo(rhythm[i - 1].y + rhythm[i - 1].height, 0);
      expect(rhythm[i].title).toBe(rhythm[0].title);
      expect(rhythm[i].helper).toBe(rhythm[0].helper);
    }
    for (const row of rhythm) expect(row.helper).not.toBe(row.titleColor);
    // Tailwind divide-y uses each preceding row's bottom border.
    await expect(rows.nth(0)).toHaveCSS("border-bottom-width", "1px");
    await expect(rows.nth(1)).toHaveCSS("border-bottom-width", "1px");
    await page.screenshot({ path: info.outputPath(`context-profile-runtime-focus-${width}.png`) });
    const dnsToggle = capabilities.getByRole("switch", { name: "启用 DNS", exact: true });
    await dnsToggle.focus();
    await page.keyboard.press("Space");
    await expect(dnsToggle).toBeChecked();
    await expect(dnsToggle).toBeFocused();
    await expect(rows.nth(0).getByRole("textbox", { name: "DNS 服务器 1", exact: true })).toHaveValue("1.1.1.1");
    const tunToggle = capabilities.getByRole("switch", { name: "启用 TUN", exact: true });
    await tunToggle.click();
    await expect(rows.nth(2).getByRole("checkbox", { name: "自动配置路由", exact: true })).toBeChecked();
    await settledTask(capabilities);
    expect(await page.evaluate(() => document.documentElement.scrollWidth <= document.documentElement.clientWidth)).toBe(true);
    await capabilities.screenshot({ path: info.outputPath(`context-profile-runtime-expanded-${width}.png`) });
    await tunToggle.click();
    await expect(rows.nth(2).getByRole("checkbox", { name: "自动配置路由", exact: true })).toHaveCount(0);
    await expect(tunToggle).toBeFocused();
    await dnsToggle.click();
    await expect(rows.nth(0).getByRole("textbox", { name: "DNS 服务器 1", exact: true })).toHaveCount(0);
    await page.locator(".profile-intent-task").evaluate(el => el.scrollIntoView({ block: "start" }));
    await settleSectionNavigation(page);
    await expect(page.getByRole("region", { name: "连接与流量", exact: true })).toBeVisible();
    await expect(profileTabs.getByRole("tab", { selected: true })).toHaveCount(1);
    expect(unexpected).toEqual([]);
  });
}

for (const width of [1536, 1920, 2560, 3440]) {
  test(`wide settings frame stays stable from loading to ready at ${width}`, async ({ page }, info) => {
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.setViewportSize({ width, height: 900 });
    const unexpected = await readOnlyInventory(page);
    let releaseModule!: () => void;
    const moduleGate = new Promise<void>(resolve => { releaseModule = resolve; });
    await page.route(/\/src\/Admin\.tsx(?:\?.*)?$/, async route => { await moduleGate; await route.continue(); });
    let release!: () => void;
    const gate = new Promise<void>(resolve => { release = resolve; });
    await page.route("**/api/settings", async route => {
      await gate;
      await route.fulfill({ json: fixtures["/settings"] });
    });
    try {
      await page.goto("/#settings", { waitUntil: "domcontentloaded" });
      await expect(page.getByRole("status", { name: "正在打开页面", exact: true })).toBeVisible();
      const frame = page.locator(".platform-settings-page");
      const tabs = frame.getByRole("tablist", { name: "平台设置分类" });
      const measure = async () => {
        const box = (await frame.boundingBox())!;
        const rail = (await tabs.boundingBox())!;
        return { x: box.x, y: box.y, width: box.width, tabX: rail.x, tabY: rail.y, tabHeight: rail.height };
      };
      const initial = await measure();
      const expectSameLayout = async () => {
        const actual = await measure();
        for (const key of Object.keys(initial) as (keyof typeof initial)[]) {
          expect(actual[key], key).toBeCloseTo(initial[key], 0);
        }
      };
      releaseModule();
      await expect(page.getByRole("status", { name: "正在加载", exact: true })).toBeVisible();
      await expectSameLayout();
      await page.screenshot({ path: info.outputPath(`proportions-settings-loading-${width}.png`) });
      release();
      await expect(page.getByRole("button", { name: "编辑平台名称", exact: true })).toBeVisible();
      await expect(page.getByRole("form", { name: "平台基本设置" }).getByText("协作平台", { exact: true })).toBeVisible();
      await expectSameLayout();
      expect(unexpected).toEqual([]);
    } finally {
      releaseModule();
      release();
    }
  });
}

test("platform settings tabs and task share a contained column across desktop widths", async ({ page }) => {
  const unexpected = await readOnlyInventory(page);
  await page.goto("/#settings");
  await expect(page.getByRole("button", { name: "编辑平台名称", exact: true })).toBeVisible();
  const frame = page.locator(".platform-settings-page");
  const tabs = frame.getByRole("tablist", { name: "平台设置分类" });
  const form = frame.getByRole("form", { name: "平台基本设置" });
  for (const width of [1136, 1184]) {
    await page.setViewportSize({ width, height: 900 });
    const [frameBox, tabsBox, formBox] = await Promise.all([
      frame.boundingBox(), tabs.boundingBox(), form.boundingBox(),
    ]);
    expect(frameBox!.width).toBeLessThanOrEqual(896);
    expect(formBox!.x).toBeCloseTo(frameBox!.x, 0);
    expect(formBox!.width).toBeCloseTo(frameBox!.width, 0);
    expect(tabsBox!.y + tabsBox!.height).toBeLessThanOrEqual(formBox!.y);
  }
  expect(unexpected).toEqual([]);
});

for (const width of [1440, 390]) {
  test(`pilot name editing retains pending drafts and owns only its focus at ${width}`, async ({ page }) => {
    await page.setViewportSize({ width, height: 900 });
    const unexpected = await readOnlyInventory(page);
    const writes: unknown[] = [];
    let release!: () => void;
    let pending = new Promise<void>(resolve => { release = resolve; });
    await page.route("**/api/settings", async route => {
      if (route.request().method() === "GET") return route.fulfill({ json: fixtures["/settings"] });
      expect(route.request().method()).toBe("PUT");
      const submitted = route.request().postDataJSON();
      writes.push(submitted);
      await pending;
      return route.fulfill({ json: submitted });
    });
    try {
      await page.goto("/#settings");
      const edit = page.getByRole("button", { name: "编辑平台名称", exact: true });
      await edit.click();
      const name = page.getByRole("textbox", { name: "平台名称", exact: true });
      await expect(name).toBeFocused();
      await name.fill("第一次提交");
      const save = page.getByRole("button", { name: "保存设置", exact: true });
      await save.click();
      await expect(save).toHaveAttribute("aria-busy", "true");
      await expect(save).toBeFocused();
      await page.keyboard.press("Enter");
      await name.fill("保存中的新草稿");
      release();
      await expect(save).not.toHaveAttribute("aria-busy", "true");
      await expect(name).toHaveValue("保存中的新草稿");
      await expect(name).toBeFocused();
      expect(writes).toEqual([{ name: "第一次提交", registration: "invite", timezone: "UTC+8" }]);
      await page.getByRole("button", { name: "取消名称修改", exact: true }).click();
      await expect(edit).toBeFocused();
      await expect(page.getByRole("form", { name: "平台基本设置" }).getByText("第一次提交", { exact: true })).toBeVisible();
      await edit.click();
      pending = new Promise<void>(resolve => { release = resolve; });
      await name.fill("第二次提交");
      await save.click();
      await expect(save).toHaveAttribute("aria-busy", "true");
      const backup = page.getByRole("tab", { name: "备份与恢复", exact: true });
      await backup.click();
      const completed = page.waitForResponse(response =>
        new URL(response.url()).pathname === "/api/settings" && response.request().method() === "PUT");
      release();
      expect((await completed).status()).toBe(200);
      // Completion belongs to the hidden Basic section, not an overlay over
      // the user's newer Backup task. Read state without moving their focus.
      const savedFeedback = page.getByRole("form", { name: "平台基本设置", includeHidden: true })
        .getByRole("status", { includeHidden: true });
      await expect(savedFeedback).toHaveText("平台设置已保存");
      await expect(savedFeedback).toBeHidden();
      await expect(backup).toHaveAttribute("aria-selected", "true");
      await expect(backup).toBeFocused();
      await expect(page.locator("[data-sonner-toast]").filter({
        hasText: /平台设置已保存|提交的设置已保存/,
      })).toHaveCount(0);
      await page.getByRole("tab", { name: "基本设置", exact: true }).click();
      await expect(name).toHaveCount(0);
      await expect(page.getByRole("form", { name: "平台基本设置" }).getByText("第二次提交", { exact: true })).toBeVisible();
      await expect(savedFeedback).toBeVisible();
      expect(writes).toEqual([
        { name: "第一次提交", registration: "invite", timezone: "UTC+8" },
        { name: "第二次提交", registration: "invite", timezone: "UTC+8" },
      ]);
      expect(unexpected).toEqual([]);
    } finally {
      release();
    }
  });
}

// Saved-link presentation uses synthetic reads. This does not exercise probing.
for (const width of [390, 768, 1440]) {
  for (const status of ["verified", "unverified", "failed"] as const) {
    test(`saved subscription link ${status} fits at ${width}`, async ({ page }, info) => {
      await page.setViewportSize({ width, height: 900 });
      const template = "http://subscriptions.example.test/feed?subscription={token}";
      const current = template.replace("{token}", "{existing-token}");
      const unexpected = await readOnlyInventory(page, {
        "/admin/subscription-origin": {
          revision: 7, linkTemplate: template, effectiveOrigin: "",
          defaultOrigin: "https://default.example.test",
          verificationStatus: status, probeAvailable: true,
          currentLinkExample: current, tokensUnchanged: true,
        },
      });
      await page.goto("/#settings");
      const region = page.getByRole("region", { name: "订阅链接设置", exact: true });
      await expect(region.getByRole("textbox", { name: "订阅链接模板" })).toHaveValue(template);
      await expect(region.getByText(current, { exact: true })).toBeVisible();
      await expect(region.getByRole("button", { name: "检查连通性" })).toBeEnabled();
      await expect(region.getByRole("button", { name: "保存模板" })).toBeDisabled();
      const passed = region.getByText("上次连通性检查通过", { exact: true });
      const failed = region.getByText("上次检查未能访问订阅地址", { exact: true });
      await expect(passed).toHaveCount(status === "verified" ? 1 : 0);
      await expect(failed).toHaveCount(status === "failed" ? 1 : 0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth)).toBe(true);
      await page.screenshot({ path: info.outputPath(`origin-state-${status}-${width}.png`), fullPage: true });
      expect(unexpected).toEqual([]);
    });
  }
}

for (const width of [320, 390, 768, 1440, 1920, 2048, 3440]) {
  test(`ordinary route content stays centered and bounded at ${width}`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 900 });
    await page.emulateMedia({ reducedMotion: "reduce" });
    const unexpected = await readOnlyInventory(page);
    for (const route of ["sources", "collections", "resources", "servers", "fleet", "activity", "published-routes"]) {
      await page.goto(`/#${route}`);
      await expect(page.locator("#main h1")).toBeVisible();
      await expect(page.locator('#main [aria-busy="true"]')).toHaveCount(0);
      const host = page.locator(".route-content");
      const content = (await host.boundingBox())!;
      const main = (await page.locator("#main").boundingBox())!;
      const wideTable = ["sources", "collections", "resources", "activity", "published-routes"].includes(route);
      const maximum = route === "fleet" ? 1280 : wideTable ? 1600 : 1152;
      const gutter = width < 640 ? 16 : 24;
      expect(content.width).toBeCloseTo(Math.min(maximum, main.width - gutter * 2), 0);
      expect(content.x - main.x).toBeGreaterThanOrEqual(gutter - 1);
      expect(content.x - main.x).toBeCloseTo(main.x + main.width - content.x - content.width, 0);
      expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
      if (width >= 1024) expect((await page.locator("#workspace-navigation").boundingBox())!.width).toBeCloseTo(256, 0);
      else await expect(page.getByRole("button", { name: "打开导航", exact: true })).toBeVisible();
      if (route === "resources") {
        for (const [label, title] of [["导入规则文件", "导入规则文件"], ["添加公开引用", "添加公开规则引用"]]) {
          const action = page.getByRole("button", { name: label, exact: true });
          await expect(action).toHaveCount(1);
          await action.focus();
          await page.keyboard.press("Enter");
          await expect(page.getByRole("dialog", { name: title, exact: true })).toBeVisible();
          await page.keyboard.press("Escape");
          await expect(page.getByRole("dialog", { name: title, exact: true })).toHaveCount(0);
          await expect(page.getByRole("alertdialog")).toHaveCount(0);
          await expect(action).toBeFocused();
        }
      }
      if (route === "published-routes") {
        const action = page.getByRole("link", { name: "创建转发路径", exact: true });
        await expect(action).toHaveCount(1);
        await expect(action).toHaveAttribute("href", "#routes");
        await expect(page.getByText("需先建立服务器转发路径。", { exact: true })).toBeVisible();
      }
      await page.screenshot({ path: info.outputPath(`route-width-${route}-${width}.png`), fullPage: true });
    }
    expect(unexpected).toEqual([]);
  });
}


for (const width of [1440, 390]) {
  test(`new profile has one navigation model and neutral name guidance at ${width}`, async ({ page }, info) => {
    await page.setViewportSize({ width, height: 900 });
    const unexpected = await readOnlyInventory(page);
    await page.goto("/#subscriptions");
    await page.getByRole("button", { name: "新建分流配置", exact: true }).click();
    const name = page.getByRole("textbox", { name: "配置名称", exact: true });
    await expect(name).toHaveValue("");
    await expect(name).toHaveAccessibleDescription("填写配置名称后可保存或检查。");
    await expect(name).not.toHaveAttribute("aria-invalid", "true");
    const helper = page.getByText("填写配置名称后可保存或检查。", { exact: true });
    const helperColor = await helper.evaluate(element => getComputedStyle(element).color);
    const neutralColor = await page.locator(".profile-save-state").evaluate(element => getComputedStyle(element).color);
    expect(helperColor).toBe(neutralColor);
    const save = page.getByRole("button", { name: "保存草稿", exact: true });
    const review = page.getByRole("button", { name: "保存并检查", exact: true });
    await expect(save).toBeDisabled();
    await expect(review).toHaveCount(0);
    const steps = page.getByRole("navigation", { name: "创建订阅步骤", exact: true });
    await expect(steps.getByRole("button", { name: "添加代理", exact: true })).toHaveAttribute("aria-current", "step");
    const tabs = page.getByRole("tablist", { name: "配置内容", exact: true });
    await expect(tabs).toHaveCount(0);
    const connections = page.getByRole("region", { name: "连接与流量", exact: true });
    await expect(connections.getByRole("combobox", { name: "使用的订阅来源", exact: true })).toBeVisible();
    expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
    await page.screenshot({ path: info.outputPath(`new-profile-single-navigation-${width}.png`), fullPage: true });
    const historyBefore = await page.evaluate(() => ({ hash: location.hash, length: history.length }));
    await page.getByRole("button", { name: "下一步：设置分流", exact: true }).click();
    await expect(connections.getByRole("combobox", { name: "默认流量行为", exact: true })).toHaveText("直连");
    await expect(tabs.getByRole("tab")).toHaveCount(4);
    const rules = tabs.getByRole("tab", { name: "分流规则", exact: true });
    await rules.focus();
    await page.keyboard.press("End");
    const runtime = tabs.getByRole("tab", { name: "运行设置", exact: true });
    await expect(runtime).toBeFocused();
    await expect(runtime).toHaveAttribute("aria-selected", "true");
    await page.keyboard.press("Home");
    await expect(rules).toBeFocused();
    await expect(rules).toHaveAttribute("aria-selected", "true");
    await page.getByRole("button", { name: "下一步：检查配置", exact: true }).click();
    await expect(review).toBeDisabled();
    await name.fill("日常分流配置");
    await expect(helper).toHaveCount(0);
    await expect(name).not.toHaveAttribute("aria-describedby", /.+/);
    await expect(save).toBeEnabled();
    await expect(review).toBeEnabled();
    expect(await page.evaluate(() => ({ hash: location.hash, length: history.length }))).toEqual(historyBefore);
    expect(unexpected).toEqual([]);
  });
}

