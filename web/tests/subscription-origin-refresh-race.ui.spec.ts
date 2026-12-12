import type { Route } from "@playwright/test";
import { test, expect } from "./isolated-control-plane-fixture";
import { originPath } from "./settings-origin-backend";

const original = "https://old.example/sub/{token}";
const concurrent = "https://concurrent.example/sub/{token}";
const edited = "https://new.example/feed?sub={token}";

function originState(linkTemplate: string, revision: number) {
  return {
    revision, linkTemplate, effectiveOrigin: "", defaultOrigin: "",
    currentLinkExample: linkTemplate.replace("{token}", "{existing-token}"),
    tokensUnchanged: true,
  };
}

for (const width of [390, 1440]) {
  test(`template edits survive an in-flight settings reload at ${width}px`, async ({ page, baseURL }) => {
    const origin = new URL(baseURL!).origin;
    const brand = { name: "RouteWeaver", timezone: "UTC", registration: "invite" };
    const fixtures: Record<string, unknown> = {
      "/api/branding": brand,
      "/api/settings": brand,
      "/api/auth/me": { user: { id: "synthetic-admin", name: "Admin", role: "admin" }, csrfToken: "synthetic-origin" },
      "/api/state": { users: [], nodes: [], routes: [], revisions: [], capabilities: [] },
      "/api/admin/subscription-delivery": { refreshHours: 6, revision: 1 },
      "/api/published-routes": [], "/api/services": [], "/api/rates": [],
    };
    const unexpected: string[] = [];
    const revisions: number[] = [];
    let held: Route | undefined;
    await page.context().route("**/*", async route => {
      const request = route.request(), url = new URL(request.url());
      if (url.origin === origin && request.method() === "GET" && !url.pathname.startsWith("/api/")) {
        return route.continue();
      }
      if (url.origin === origin && !url.search && request.method() === "GET") {
        if (url.pathname === originPath) {
          if (revisions.length === 0) return route.fulfill({ json: originState(original, 4) });
          held = route;
          return;
        }
        if (Object.hasOwn(fixtures, url.pathname)) return route.fulfill({ json: fixtures[url.pathname] });
      }
      if (url.origin === origin && !url.search && request.method() === "PUT" && url.pathname === originPath) {
        const body = request.postDataJSON();
        expect(body).toEqual({ origin: "", expectedRevision: revisions.length ? 5 : 4, applyImmediately: true, linkTemplate: edited });
        revisions.push(body.expectedRevision);
        if (revisions.length === 1) return route.fulfill({ status: 409, json: { error: "revision conflict" } });
        return route.fulfill({ json: originState(edited, 6) });
      }
      unexpected.push(`${request.method()} ${url.origin === origin ? url.pathname : "external-origin"}`);
      return route.abort("blockedbyclient");
    });
    try {
      await page.setViewportSize({ width, height: 900 });
      await page.goto("/#settings");
      const input = page.getByRole("textbox", { name: "订阅链接模板" });
      const save = page.getByRole("button", { name: "保存模板" });
      await expect(input).toHaveValue(original);
      await input.fill(edited);
      await save.click();
      await page.getByRole("button", { name: "重新读取设置" }).click();
      await expect.poll(() => Boolean(held)).toBe(true);
      await expect(save).toBeDisabled();
      await input.fill(edited + "&unused=1");
      await input.fill(edited);
      expect(revisions).toEqual([4]);

      await held!.fulfill({ json: originState(concurrent, 5) });
      held = undefined;
      await expect(page.getByText("https://concurrent.example/sub/{existing-token}", { exact: true })).toBeVisible();
      await expect(input).toHaveValue(edited);
      await expect(save).toBeEnabled();
      await save.click();
      await expect(page.getByText("https://new.example/feed?sub={existing-token}", { exact: true })).toBeVisible();
      await expect(save).toBeDisabled();
      expect(revisions).toEqual([4, 5]);
      expect(unexpected).toEqual([]);
    } finally {
      if (held) await held.abort("blockedbyclient");
    }
  });
}
