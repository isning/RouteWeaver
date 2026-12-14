import { test, expect } from "@playwright/test";
import { settledTask } from "./ui-settled-task";

// Real App identity review, intercepted loopback GETs only. Opening the entry
// form is not permission to submit; every API mutation is rejected.
test.use({ trace: "off", screenshot: "off", video: "off" });
for (const width of [390, 1440]) {
  test(`route account captions retain the selected identity at ${width}px`, async ({ page, baseURL }, info) => {
    if (!baseURL || !["localhost", "127.0.0.1", "[::1]"].includes(new URL(baseURL).hostname))
      throw new Error("Route account identity requires loopback");
    const origin = new URL(baseURL).origin;
    const users = [
      { id: "alice", name: "同名用户" }, { id: "bob", name: "同名用户" },
      { id: "caption-user", name: "同名用户，账号标识：bob" }, { id: "carol", name: "独立用户" },
    ].map(user => ({ ...user, enabled: true, quotaBytes: 0, usedBytes: 0 }));
    const instance = { id: "core", hostId: "host", name: "协作核心", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" };
    const listener = { id: "entry", name: "协作监听", instanceId: "core", connection: { protocol: "vless", host: "0.0.0.0", port: 443 } };
    const line = {
      id: "line",
      name: "账号核对线路",
      enabled: true,
      exposure: "public",
      hops: [{ kind: "managed", endpointId: "entry", principals: [] }],
      instanceIds: ["core"],
      principalCount: 0,
      publicHost: "entry.invalid",
      publicPort: 443,
      status: "draft",
      diagnostics: [],
    };
    const fixtures: Record<string, unknown> = {
      "/api/branding": { name: "RouteWeaver", timezone: "UTC+8", registration: "invite" },
      "/api/auth/me": { user: { id: "reviewer", name: "审查管理员", role: "admin" }, csrfToken: "synthetic-only" },
      "/api/forwarding-paths": [line],
      "/api/instance-deployments": [],
      "/api/nodes": [],
      "/api/hosts": [{ id: "host", name: "协作主机", address: "host.invalid" }],
      "/api/core-instances": [instance],
      "/api/managed-endpoints": [listener],
      "/api/links": [],
      "/api/server-deployments": [],
      "/api/state": { users, routes: [], nodes: [], revisions: [], capabilities: [] },
    };
    const reads: string[] = [], blocked: string[] = [];
    await page.route("**/*", async route => {
      const request = route.request(), url = new URL(request.url());
      if (url.origin !== origin) { blocked.push("external request"); return route.abort(); }
      if (!url.pathname.startsWith("/api/")) return route.continue();
      if (!url.search && request.method() === "GET" && url.pathname in fixtures) {
        reads.push(url.pathname);
        return route.fulfill({ json: fixtures[url.pathname] });
      }
      blocked.push(`${request.method()} ${url.pathname}`);
      return route.abort();
    });
    const capture = async (phase: string) => {
      await page.evaluate(() => document.fonts.ready.then(() => undefined));
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
      await info.attach(`route-account-${width}-${phase}`, { body: await page.screenshot(), contentType: "image/png" });
    };
    try {
      await page.setViewportSize({ width, height: 844 });
      await page.goto("/#published-routes");
      await page.getByRole("button", { name: "0 个账号", exact: true }).click();
      const dialog = page.getByRole("dialog", { name: `用户入口：${line.name}`, exact: true });
      await settledTask(dialog);
      const choice = dialog.getByRole("combobox", { name: "选择用户账号", exact: true });
      await choice.click();
      await expect(page.getByRole("option", { name: "同名用户 (alice)", exact: true })).toBeVisible();
      await expect(page.getByRole("option", { name: "同名用户 (bob)", exact: true })).toBeVisible();
      await expect(page.getByRole("option", { name: "独立用户 (carol)", exact: true })).toBeVisible();
      const literalChoice = page.getByRole("option", { name: "同名用户，账号标识：bob (caption-user)", exact: true });
      await expect(literalChoice).toBeVisible();
      await capture("distinct-accounts");
      await page.getByRole("combobox", { name: "搜索选项", exact: true }).fill("caption-user");
      await literalChoice.click();
      await expect(choice).toContainText("caption-user");
      await capture("selected-account");
      expect(reads.includes("/api/state")).toBe(true);
      expect(blocked).toEqual([]);
    } finally {
      await info.attach("route-account-ledger", { body: JSON.stringify({ width, selectedAccountRead: reads.includes("/api/state"), blocked,
        scope: "Synthetic read-only identity review; no principal creation, credential delivery or runtime acceptance" }), contentType: "application/json" });
    }
  });
}
