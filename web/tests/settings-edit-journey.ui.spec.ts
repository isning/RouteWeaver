import { writeFile } from "node:fs/promises";
import type { Locator, Page, TestInfo } from "@playwright/test";
import { expect, test } from "./isolated-control-plane-fixture";
import { demoPassword, requireLoopback, signInAPI } from "./account-security-backend";
import { originPath, originState } from "./settings-origin-backend";
import { settledTask } from "./ui-settled-task";

// Every accepted read/write uses a fresh normal CLI and its real authenticated
// HTTP API. Injected failures abort a template save and its first recovery read.
// Reserved .example addresses are
// saved as inert strings: no verification probe, DNS, TLS or external operation.
// Security is a local form-dismissal check, never MFA setup/enable or a real account.
test.use({ serviceWorkers: "block", trace: "off", screenshot: "off", video: "off" });

async function visibleControl(control: Locator) {
  await expect(control).toBeVisible();
  await expect.poll(() => control.evaluate((element) => {
    const box = element.getBoundingClientRect();
    const hit = document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2);
    return box.x >= 0 && box.y >= 0 && box.right <= innerWidth && box.bottom <= innerHeight &&
      (hit === element || element.contains(hit));
  })).toBe(true);
}

async function capture(page: Page, surface: Locator, info: TestInfo, name: string, controls: Locator[] = []) {
  let settlingFailure: unknown;
  try {
    await settledTask(surface);
  } catch (error) {
    settlingFailure = error;
  }
  const viewport = await page.evaluate(() => ({
    width: innerWidth, height: innerHeight,
    scrollWidth: document.documentElement.scrollWidth,
    activeElement: document.activeElement?.getAttribute("id") || document.activeElement?.tagName,
  }));
  const visibility = [];
  const matches = [];
  for (const control of controls) {
    // A missing error must leave diagnostics, not block capture waiting for it.
    const count = await control.count();
    matches.push({ locator: control.toString(), count });
    if (count !== 1) continue;
    // Pointer hit-testing alone misses painted Sonner cards with pointer-events:
    // none. Check all nine interior sample points against their visible bounds,
    // immediately before the screenshot. No polling for a toast to expire.
    const observed = await control.evaluate((element) => {
      const box = element.getBoundingClientRect();
      const paintChain = [];
      for (let node: Element | null = element; node; node = node.parentElement) {
        const style = getComputedStyle(node);
        paintChain.push({
          element: node.tagName.toLowerCase(),
          display: style.display,
          visibility: style.visibility,
          opacity: Number(style.opacity),
        });
      }
      const effectiveOpacity = paintChain.reduce((opacity, item) => opacity * item.opacity, 1);
      const paintedToasts = [...document.querySelectorAll("[data-sonner-toast]")].filter((toast) => {
        if (!toast.getClientRects().length) return false;
        for (let node: Element | null = toast; node; node = node.parentElement) {
          const style = getComputedStyle(node);
          if (style.display === "none" || style.visibility !== "visible" || Number(style.opacity) <= 0.01) return false;
        }
        return true;
      });
      const points = [0.1, 0.5, 0.9].flatMap((x) => [0.1, 0.5, 0.9].map((y) => {
        const point = { x: box.x + box.width * x, y: box.y + box.height * y };
        const hit = document.elementFromPoint(point.x, point.y);
        return {
          ...point,
          controlHit: hit === element || element.contains(hit),
          paintedToastOverlap: paintedToasts.some((toast) => {
            const rect = toast.getBoundingClientRect();
            return point.x >= rect.left && point.x <= rect.right && point.y >= rect.top && point.y <= rect.bottom;
          }),
        };
      }));
      return {
        control: element.getAttribute("aria-label") || element.textContent?.trim(),
        focused: element === document.activeElement,
        interactive: !element.matches(":disabled,[aria-disabled='true']"),
        positiveArea: box.width > 0 && box.height > 0 && element.getClientRects().length > 0,
        paintChain,
        effectiveOpacity,
        bounds: { x: box.x, y: box.y, width: box.width, height: box.height },
        inViewport: box.x >= 0 && box.y >= 0 && box.right <= innerWidth && box.bottom <= innerHeight,
        points,
      };
    });
    visibility.push(observed);
  }
  // Keep the original viewport even when a geometry assertion fails. Mask
  // synthetic security fields; never scroll or focus to stage evidence.
  const path = info.outputPath(`settings-edit-journey-${name}.png`);
  await page.screenshot({ path, fullPage: false, mask: [page.locator('input[type="password"]')] });
  await info.attach(`settings-edit-journey-${name}`, { path, contentType: "image/png" });
  await writeFile(info.outputPath(`settings-edit-journey-visibility-${name}.json`), `${JSON.stringify(visibility, null, 2)}\n`);
  await writeFile(info.outputPath(`settings-edit-journey-viewport-${name}.json`), `${JSON.stringify({
    ...viewport, matches, settlingFailure: settlingFailure ? String(settlingFailure) : null,
  }, null, 2)}\n`);
  if (settlingFailure) throw settlingFailure;
  expect(viewport.scrollWidth <= viewport.width + 1, "document has no horizontal overflow").toBe(true);
  for (const match of matches)
    expect(match.count, `${match.locator} has exactly one evidence target`).toBe(1);
  if (visibility.length) {
    for (const observed of visibility) {
      expect(observed.positiveArea, `${observed.control} has positive rendered area`).toBe(true);
      expect(observed.paintChain.every((item) =>
        item.display !== "none" && item.visibility === "visible" && item.opacity > 0),
      `${observed.control} and its ancestors are painted`).toBe(true);
      expect(observed.effectiveOpacity, `${observed.control} has visible effective opacity`).toBeGreaterThan(0.01);
      expect(observed.inViewport, `${observed.control} fully in viewport`).toBe(true);
      if (observed.interactive)
        expect(observed.points.every((point) => point.controlHit), `${observed.control} has nine clear hit points`).toBe(true);
      expect(observed.points.some((point) => point.paintedToastOverlap), `${observed.control} has no painted toast overlap`).toBe(false);
    }
  }
}

// Native Tab owns keyboard focus. Position the submit button before activation
// so a fixed header cannot cover it in the short viewport.
for (const viewport of [{ width: 1440, height: 1000 }, { width: 390, height: 844 }, { width: 320, height: 360 }]) {
  test(`real settings edit, read recovery, security return and reviewed completion at ${viewport.width}x${viewport.height}`, async ({ page, baseURL }, info) => {
    requireLoopback(baseURL);
    await page.setViewportSize(viewport);
    await signInAPI(page.request, "routeweaver", demoPassword);
    const initialSettingsResponse = await page.request.get("/api/settings");
    expect(initialSettingsResponse.status()).toBe(200);
    const initialSettings = await initialSettingsResponse.json();
    const initialOrigin = await originState(page.request);
    const writes: string[] = [];
    const forbidden: string[] = [];
    let abortOriginRead = false;
    let abortOriginSave = false;
    let abortedReads = 0;
    await page.route("**/*", async (route) => {
      const request = route.request();
      const url = new URL(request.url());
      if (url.origin !== new URL(baseURL!).origin) {
        forbidden.push("external request");
        return route.abort();
      }
      if (!["GET", "HEAD", "OPTIONS"].includes(request.method())) {
        const operation = `${request.method()} ${url.pathname}`;
        if (!["PUT /api/settings", `PUT ${originPath}`].includes(operation)) {
          forbidden.push(operation);
          return route.abort();
        }
        writes.push(operation);
        if (abortOriginSave && operation === `PUT ${originPath}`)
          return route.abort("failed");
      }
      if (abortOriginRead && url.pathname === originPath && request.method() === "GET") {
        abortedReads++;
        return route.abort("failed");
      }
      return route.continue();
    });
    // Two genuine entries permit native Back cancellation and later Back/Forward.
    await page.goto("/#activity");
    await expect(page.getByRole("heading", { name: "变更记录", exact: true })).toBeVisible();
    if (viewport.width < 1024)
      await page.getByRole("button", { name: "打开导航", exact: true }).click();
    await page.getByRole("navigation", { name: "工作空间导航", exact: true })
      .getByRole("button", { name: "平台设置", exact: true }).click();
    await expect(page.getByRole("heading", { name: "平台设置", exact: true })).toBeVisible();
    const basic = page.getByRole("tab", { name: "基本设置", exact: true });
    const security = page.getByRole("tab", { name: "账号安全", exact: true });
    const platform = page.getByRole("form", { name: "平台基本设置", exact: true });
    const edit = platform.getByRole("button", { name: "编辑平台名称", exact: true });
    const domain = page.getByLabel("订阅链接模板", { exact: true });
    const originRegion = page.getByRole("region", { name: "订阅链接设置", exact: true });
    const suffix = `${viewport.width}x${viewport.height}`;
    const draftName = "协作平台验收";
    const draftOrigin = "https://settings-draft.example/feed/{token}";
    await expect(domain).toBeVisible();
    await edit.click();
    const name = platform.getByRole("textbox", { name: "平台名称", exact: true });
    await expect(name).toBeFocused();
    const saveName = platform.getByRole("button", { name: "保存设置", exact: true });
    const nameLabel = platform.locator("label").filter({ hasText: /^平台名称$/ });
    const nameError = platform.getByText("请填写平台名称", { exact: true });
    const rejectEmptyName = async (captureName: string) => {
      await name.fill("");
      await page.keyboard.press("Tab");
      await expect(saveName).toBeFocused();
      await saveName.evaluate(button =>
        button.scrollIntoView({ block: "center", behavior: "instant" }),
      );
      await visibleControl(saveName);
      await page.keyboard.press("Enter");
      const recoveryFailures: unknown[] = [];
      try {
        await expect(nameError).toBeVisible();
        await expect(name).toBeFocused();
      } catch (error) {
        recoveryFailures.push(error);
      }
      try {
        // Also preserve the original if the error/focus never arrives. A short
        // viewport need not show the save footer alongside the invalid field.
        await capture(page, platform, info, `${captureName}-${suffix}`, [nameLabel, name, nameError]);
      } catch (error) {
        recoveryFailures.push(error);
      }
      if (recoveryFailures.length > 1)
        throw new AggregateError(recoveryFailures, "Invalid-name readiness and evidence checks failed");
      if (recoveryFailures.length) throw recoveryFailures[0];
      await expect(name).toHaveValue("");
      await expect(name).toHaveAttribute("aria-invalid", "true");
      expect(await name.getAttribute("aria-describedby")).toBe(await nameError.getAttribute("id"));
      expect(await name.getAttribute("aria-labelledby")).toBe(await nameLabel.getAttribute("id"));
      expect(await nameLabel.getAttribute("for")).toBe(await name.getAttribute("id"));
      await expect(domain).toHaveValue(draftOrigin);
      expect(writes).toEqual([]);
    };
    await domain.fill(draftOrigin);
    await rejectEmptyName("empty-name");
    await rejectEmptyName("empty-name-repeat");
    // Correction clears the error without saving either independent draft.
    await page.keyboard.type(draftName);
    await expect(nameError).toHaveCount(0);
    await expect(name).toBeFocused();
    expect(writes).toEqual([]);

    await security.click();
    await expect(basic).toHaveAttribute("aria-selected", "false");
    await expect(name).toBeHidden();
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    const password = page.getByLabel("验证当前账号密码", { exact: true });
    await password.fill("synthetic-never-submitted-password");
    await basic.click();
    await expect(name).toHaveValue(draftName);
    await expect(domain).toHaveValue(draftOrigin);
    await security.click();
    await expect(password).toHaveValue("");
    await password.click();
    await visibleControl(password);
    await capture(page, page.getByRole("tabpanel", { name: "账号安全", exact: true }), info, `security-return-${suffix}`);
    await basic.click();
    await expect(name).toHaveValue(draftName);
    await expect(domain).toHaveValue(draftOrigin);

    await page.goBack();
    const leave = page.getByRole("alertdialog", { name: "放弃未保存的修改？", exact: true });
    await expect(leave).toBeVisible();
    await expect(leave).toContainText("离开会放弃尚未保存的内容");
    const stay = leave.getByRole("button", { name: "继续编辑", exact: true });
    await expect(stay).toBeFocused();
    await visibleControl(stay);
    await capture(page, leave, info, `keep-drafts-${suffix}`);
    await page.keyboard.press("Enter");
    await expect(leave).toBeHidden();
    await expect(page).toHaveURL(/#settings$/);
    await expect(name).toHaveValue(draftName);
    await expect(domain).toHaveValue(draftOrigin);
    expect(writes).toEqual([]);

    // Name cancellation affects only that field, then a new explicit edit saves.
    await platform.getByRole("button", { name: "取消名称修改", exact: true }).click();
    await expect(edit).toBeFocused();
    await expect(platform).toContainText(initialSettings.name);
    await expect(domain).toHaveValue(draftOrigin);
    await edit.press("Enter");
    await expect(name).toHaveValue(initialSettings.name);
    await expect(name).toBeFocused();
    await expect(nameError).toHaveCount(0);
    await settledTask(platform);
    await rejectEmptyName("empty-name-reopened");
    await page.keyboard.type(draftName);
    await expect(nameError).toHaveCount(0);
    const nameSaved = page.waitForResponse((response) =>
      new URL(response.url()).pathname === "/api/settings" && response.request().method() === "PUT");
    await saveName.click();
    const nameReceipt = await nameSaved;
    expect(nameReceipt.status()).toBe(200);
    expect(nameReceipt.request().postDataJSON()).toEqual({ ...initialSettings, name: draftName });
    await expect(name).toBeHidden();
    await expect(edit).toBeFocused();
    await expect(platform).toContainText(draftName);
    expect(await (await page.request.get("/api/settings")).json()).toEqual({ ...initialSettings, name: draftName });
    await expect(domain).toHaveValue(draftOrigin);
    expect(await originState(page.request)).toEqual(initialOrigin);
    await capture(page, platform, info, `name-saved-${suffix}`);

    const saveDraft = page.getByRole("button", { name: "保存模板", exact: true });
    const submitDraft = async () => {
      const response = page.waitForResponse((value) =>
        new URL(value.url()).pathname === originPath && value.request().method() === "PUT");
      await saveDraft.click();
      const result = await response;
      expect(result.status()).toBe(200);
      return result.json();
    };
    const savedTemplate = await submitDraft();
    expect(savedTemplate.linkTemplate).toBe(draftOrigin);
    expect(savedTemplate.effectiveRevision).toBe(savedTemplate.configuredRevision);
    expect(savedTemplate.tokensUnchanged).toBe(true);
    await expect(originRegion.getByText("订阅链接模板已保存", { exact: true })).toBeVisible();
    await capture(page, originRegion, info, `template-saved-${suffix}`);

    // A missing save receipt requires an explicit read before retrying.
    const retainedOrigin = "https://retained-settings.example/feed/{token}";
    await domain.fill(retainedOrigin);
    abortOriginSave = true;
    await saveDraft.click();
    const retry = originRegion.getByRole("button", { name: "重新读取设置", exact: true });
    await expect(retry).toBeVisible();
    await expect(saveDraft).toBeDisabled();
    abortOriginSave = false;
    abortOriginRead = true;
    await retry.click();
    await expect.poll(() => abortedReads).toBeGreaterThan(0);
    await expect(originRegion.getByRole("alert")).toBeVisible();
    await expect(domain).toHaveValue(retainedOrigin);
    await expect(saveDraft).toBeDisabled();
    expect(await originState(page.request)).toEqual(savedTemplate);
    await capture(page, originRegion, info, `read-failure-${suffix}`);
    abortOriginRead = false;
    await retry.click();
    await expect(retry).toHaveCount(0);
    await expect(domain).toHaveValue(retainedOrigin);
    await expect(saveDraft).toBeEnabled();

    await domain.fill("");
    const effective = await submitDraft();
    expect(effective.linkTemplate ?? "").toBe("");
    expect(effective.effectiveRevision).toBe(effective.configuredRevision);
    expect(effective.currentLinkExample).toBe(initialOrigin.currentLinkExample);
    expect(effective.tokensUnchanged).toBe(true);
    await expect(saveDraft).toBeDisabled();
    await capture(page, originRegion, info, `default-template-restored-${suffix}`);

    await page.goBack();
    await expect(page.getByRole("heading", { name: "变更记录", exact: true })).toBeVisible();
    await expect(page.getByRole("alertdialog")).toHaveCount(0);
    await page.goForward();
    await expect(page.getByRole("heading", { name: "平台设置", exact: true })).toBeVisible();
    await expect(platform).toContainText(draftName);
    await expect(domain).toHaveValue("");
    await security.click();
    await expect(password).toHaveValue("");
    const sessionResponse = await page.request.get("/api/auth/me");
    expect(sessionResponse.status()).toBe(200);
    expect((await sessionResponse.json()).user.mfaEnabled).toBe(false);
    expect(forbidden).toEqual([]);
    expect(writes).toEqual([
      "PUT /api/settings", `PUT ${originPath}`, `PUT ${originPath}`, `PUT ${originPath}`,
    ]);
    const proof = {
      viewport, writes, abortedReads, forbidden,
      nameSaved: true, nameCancelPreservesDomain: true,
      invalidNameFocusRecovered: true, repeatedInvalidNameFocusRecovered: true,
      reopenedInvalidNameFocusRecovered: true, invalidNameContextVisible: true,
      securityPasswordClearedOnReturn: true, mfaEnabled: false,
      draftsPreservedAcrossTabsAndCancelledBack: true,
      readFailureRetainedUnsavedDomain: true,
      templateSavedImmediately: true, defaultTemplateRestored: true,
      persistedDefaultOrigin: effective.effectiveOrigin,
      configuredRevision: effective.configuredRevision,
      effectiveRevision: effective.effectiveRevision,
      tokensUnchanged: effective.tokensUnchanged,
      backForwardRetainedAcceptedSettings: true,
      limits: "Synthetic isolated backend only; no custom-origin HTTPS probe, DNS/TLS change, external operation or MFA enrollment.",
    };
    await writeFile(info.outputPath(`settings-edit-journey-proof-${suffix}.json`), `${JSON.stringify(proof, null, 2)}\n`);
  });
}
