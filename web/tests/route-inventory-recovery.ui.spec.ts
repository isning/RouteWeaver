import { test, expect } from "@playwright/test";

// Actual App; all API reads are loopback-only synthetic fixtures. No mutations,
// live route operations, credentials, databases, automatic traces or video.
test.use({ trace: "off", screenshot: "off", video: "off" });
for (const width of [390, 1440]) {
  test(`route browsing survives unrelated inventory failure at ${width}px`, async ({ page, baseURL }, info) => {
    if (!baseURL || !["localhost", "127.0.0.1", "[::1]"].includes(new URL(baseURL).hostname))
      throw new Error("Route inventory recovery requires loopback");
    const origin = new URL(baseURL).origin;
    const pathRecord = {
      id: "review-line",
      name: "协作测试线路",
      enabled: true,
      exposure: "public",
      hops: [],
      instanceIds: [],
      principalCount: 0,
      publicHost: "entry.invalid",
      publicPort: 443,
      status: "draft",
      diagnostics: [],
      pendingChanges: true,
    };
    const fixtures: Record<string, unknown> = {
      "/api/branding": { name: "RouteWeaver", timezone: "UTC+8", registration: "invite" },
      "/api/auth/me": { user: { id: "reviewer", name: "审查管理员", role: "admin" }, csrfToken: "synthetic-only" },
      "/api/forwarding-paths": [pathRecord],
      "/api/instance-deployments": [],
      "/api/nodes": [],
      "/api/hosts": [],
      "/api/core-instances": [],
      "/api/managed-endpoints": [],
      "/api/links": [],
      "/api/server-deployments": [{ id: "review-path", name: "协作转发路径", status: "draft", ir: { id: "review-path", programs: [] } }],
    };
    let inventoryUnavailable = true;
    const blocked: string[] = [];
    await page.route("**/*", async requestRoute => {
      const request = requestRoute.request(), url = new URL(request.url());
      if (url.origin !== origin) { blocked.push("external request"); return requestRoute.abort(); }
      if (!url.pathname.startsWith("/api/")) return requestRoute.continue();
      if (!url.search && request.method() === "GET" && url.pathname in fixtures) {
        if (url.pathname === "/api/hosts" && inventoryUnavailable)
          return requestRoute.fulfill({ status: 503, json: { error: "服务器清单暂时不可用" } });
        return requestRoute.fulfill({ json: fixtures[url.pathname] });
      }
      blocked.push(`${request.method()} ${url.pathname}`);
      return requestRoute.abort();
    });
    const capture = async (phase: string) => {
      await page.evaluate(() => document.fonts.ready.then(() => undefined));
      expect(await page.evaluate(() => document.documentElement.scrollWidth <= innerWidth + 1)).toBe(true);
      await info.attach(`route-inventory-${width}-${phase}`, { body: await page.screenshot(), contentType: "image/png" });
    };
    try {
      await page.setViewportSize({ width, height: 844 });
      await page.goto("/#published-routes");
      const retryButton = page.getByRole("button", { name: "重试", exact: true });
      await expect(retryButton).toBeVisible();
      await expect(page.getByText("服务器清单暂时不可用", { exact: true })).toBeVisible();
      await expect(page.getByRole("button", { name: "新建线路", exact: true })).toBeVisible();
      await capture("list-unavailable");
      inventoryUnavailable = false;
      await retryButton.click();
      const rowActions = page.getByRole("group", { name: `${pathRecord.name} 的操作`, exact: true });
      await expect(page.getByRole("row").filter({ has: rowActions }).getByText(pathRecord.name, { exact: true }).first()).toBeVisible();
      await expect(rowActions.getByRole("button", { name: "编辑", exact: true })).toBeEnabled();
      await capture("detail-recovered");
      expect(blocked).toEqual([]);
    } finally {
      await info.attach("route-inventory-ledger", { body: JSON.stringify({ width, blocked, inventoryUnavailable,
        scope: "Synthetic read-only recovery; no write, runtime or full accessibility acceptance" }), contentType: "application/json" });
    }
  });
}
