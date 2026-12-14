import type { Page, TestInfo } from "@playwright/test";
import { settledTask } from "./ui-settled-task";
import { test, expect } from "./isolated-control-plane-fixture";
import {
  demoPassword,
  requireLoopback,
  signInAPI,
} from "./account-security-backend";
import { waitForConfirmedWorkspace } from "./ui-workspace-confirmation";
import {
  originPath,
  originState,
} from "./settings-origin-backend";

// Real normal CLI and real authenticated HTTP, without fulfilled APIs.
// Reserved .example domains are saved as strings only; no probe or DNS is run.
async function save(page: Page, status = 200) {
  const response = page.waitForResponse(
    (r) =>
      new URL(r.url()).pathname === originPath &&
      r.request().method() === "PUT",
  );
  await page.getByRole("button", { name: "保存模板", exact: true }).click();
  const result = await response;
  expect(result.status()).toBe(status);
  return result;
}
async function captureOrigin(page: Page, info: TestInfo, name: string) {
  const geometry = await page.evaluate(() => {
    const navigation = document.getElementById("workspace-navigation");
    const rect = navigation?.getBoundingClientRect();
    return {
      scrollY: window.scrollY, viewport: { width: innerWidth, height: innerHeight },
      navigation: rect && { x: rect.x, y: rect.y, width: rect.width, height: rect.height },
    };
  });
  await info.attach(`${name}-viewport-geometry`, {
    contentType: "application/json", body: JSON.stringify(geometry),
  });
  await page.screenshot({ path: info.outputPath(`${name}-viewport.png`) });
  await page.screenshot({ path: info.outputPath(`${name}.png`), fullPage: true });
}
for (const width of [1440, 768, 390]) {
  test(`E13 real link template persistence and transport uncertainty recovery at ${width}px`, async ({
    page,
    playwright,
    baseURL,
  }, info) => {
    requireLoopback(baseURL);
    await page.setViewportSize({ width, height: 900 });
    const mutations: { path: string; status: number }[] = [];
    page.on("response", (response) => {
      const path = new URL(response.url()).pathname;
      if (path.startsWith(originPath) && response.request().method() !== "GET")
        mutations.push({ path, status: response.status() });
    });
    const other = await playwright.request.newContext({ baseURL });
    try {
      const otherSession = await signInAPI(other, "routeweaver", demoPassword);
      await page.goto("/");
      await page.getByLabel("账号", { exact: true }).fill("routeweaver");
      await page.getByLabel("密码", { exact: true }).fill(demoPassword);
      await page
        .getByRole("button", { name: "进入工作空间", exact: true })
        .click();
      await waitForConfirmedWorkspace(page, "normal-ui-login");
      await page.goto("/#settings");
      const input = page.getByRole("textbox", { name: "订阅链接模板" });
      await expect(input).toBeVisible();
      const initial = await originState(page.request);
      const currentLink = page.getByRole("term").filter({ hasText: /^当前链接示例$/ })
        .locator("xpath=following-sibling::dd");
      await expect(currentLink).toHaveText(initial.currentLinkExample);

      await input.fill("http://invalid.example/path");
      await save(page, 400);
      await expect(input).toHaveValue("http://invalid.example/path");
      await expect(page.getByText("请检查地址格式，链接模板需包含一个 {token}")).toBeVisible();
      expect(await originState(other)).toEqual(initial);
      await settledTask(input);
      await captureOrigin(page, info, `origin-real-invalid-${width}`);

      const template = "http://subscribe.example/feed?sub={token}";
      await input.fill(template);
      await save(page);
      const saved = await originState(other);
      expect(saved.linkTemplate).toBe(template);
      expect(saved.tokensUnchanged).toBe(true);
      await expect(currentLink).toHaveText("http://subscribe.example/feed?sub={existing-token}");
      await expect(page.getByRole("status").filter({ hasText: "订阅链接模板已保存" })).toBeVisible();

      const retained = "https://retained.example/sub/{token}";
      await input.fill(retained);
      const concurrent = await other.put(originPath, {
        headers: { "X-CSRF-Token": otherSession.csrfToken },
        data: {
          origin: "",
          expectedRevision: saved.revision,
          applyImmediately: true,
          linkTemplate: "https://concurrent.example/sub/{token}",
        },
      });
      expect(concurrent.status()).toBe(200);
      await page.route(`**${originPath}`, (route) => {
        if (route.request().method() === "PUT") return route.abort("failed");
        return route.continue();
      }, { times: 1 });
      const failedPut = page.waitForEvent("requestfailed", {
        predicate: (r) => new URL(r.url()).pathname === originPath && r.method() === "PUT",
      });
      await page.getByRole("button", { name: "保存模板", exact: true }).click();
      await failedPut;
      await expect(input).toHaveValue(retained);
      await expect(page.getByText("保存结果未确认，请重新读取设置后检查")).toBeVisible();
      await page.getByRole("button", { name: "重新读取设置" }).click();
      await expect(currentLink).toHaveText("https://concurrent.example/sub/{existing-token}");
      await expect(input).toHaveValue(retained);
      await save(page);
      expect((await originState(other)).linkTemplate).toBe(retained);

      await input.fill("");
      await save(page);
      await expect(currentLink).toHaveText(initial.currentLinkExample);
      await page.reload();
      await expect(input).toBeVisible();
      await expect(input).toHaveValue("");
      await expect(page.getByRole("button", { name: "保存模板" })).toBeDisabled();
      await expect(currentLink).toHaveText(initial.currentLinkExample);
      await captureOrigin(page, info, `origin-real-default-active-${width}`);
      expect(mutations).toEqual([400, 200, 200, 200].map(
        (status) => ({ path: originPath, status }),
      ));
    } finally {
      await other.dispose();
    }
  });
}
