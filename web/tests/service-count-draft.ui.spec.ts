import { writeFile } from "node:fs/promises";
import { isDeepStrictEqual } from "node:util";
import { expect, test, type Locator, type Page, type TestInfo } from "@playwright/test";
import { settledTask } from "./ui-settled-task";

// Real App/session and editor, exact synthetic GETs plus one local preview response.
// No apply/save request can reach a backend. HTTP routing does not cover WebSockets.
test.use({ serviceWorkers: "block", trace: "off", screenshot: "off", video: "off", reducedMotion: "no-preference" });
const service = {
  id: "synthetic-count-plan", name: "Synthetic count plan", quotaBytes: 1073741824,
  routeIds: [], onlineIpLimit: 2, connectionLimit: 10, entryRateBps: 250000,
  cycle: { mode: "none", anchor: "0001-01-01T00:00:00Z", timezone: "UTC+8" },
};
const precondition = { exists: true, revision: "synthetic-count-opening" };
const contextPath = "/api/access-policy/edit-context/service/synthetic-count-plan";
const scenarios = [
  { name: "ip-minus", field: "onlineIpLimit", label: "账号在线 IP 数上限", raw: "-", saved: "2", reviewRow: "在线 IP 上限", after: "3 个" },
  { name: "connection-exponent", field: "connectionLimit", label: "账号并发逻辑流数上限", raw: "1e", saved: "10", reviewRow: "并发逻辑流上限", after: "3 条" },
] as const;
type Scenario = typeof scenarios[number];

// Observe real DOM events without changing focus, scrolling or animation timing.
// Only whitelisted synthetic control categories and geometry are retained.
async function observeLimitMotion(page: Page) {
  await page.addInitScript(() => {
    const observations: unknown[] = [];
    Object.defineProperty(window, "__serviceCountMotionObservations", { value: observations });
    const take = (event: string, node: EventTarget | null) => {
      if (!(node instanceof HTMLInputElement) || observations.length >= 50) return;
      const names = Array.from(node.labels ?? []).map(label => label.textContent?.trim());
      const field = names.includes("每个入口限速（Mbps）") ? "rate" : names.includes("账号在线 IP 数上限") ? "ip" : names.includes("账号并发逻辑流数上限") ? "connection" : null;
      const content = node.closest<HTMLElement>('[data-slot="accordion-content"]');
      const body = node.closest<HTMLElement>("[data-task-overlay-body]");
      if (!field || !content || !body) return;
      const box = (element: HTMLElement) => {
        const rect = element.getBoundingClientRect();
        return { x: rect.x, y: rect.y, width: rect.width, height: rect.height,
          scrollTop: element.scrollTop, scrollHeight: element.scrollHeight, clientHeight: element.clientHeight };
      };
      observations.push({ event, field, time: performance.now(), focused: document.activeElement === node,
        input: box(node), accordion: box(content), body: box(body), state: content.getAttribute("data-state"),
        taskScroll: body.closest('[role="dialog"]')?.getAttribute("data-task-scroll") ?? null });
    };
    document.addEventListener("focusin", event => take("focus-capture", event.target), true);
    document.addEventListener("focusin", event => take("focus-bubble", event.target));
    document.addEventListener("beforeinput", event => take("beforeinput", event.target), true);
    document.addEventListener("input", event => take("input-bubble", event.target));
    const opening = (event: AnimationEvent, phase: string) => {
      const content = event.target;
      if (event.animationName !== "accordion-down" || !(content instanceof HTMLElement) ||
          !content.matches('[data-slot="accordion-content"][data-state="open"]')) return;
      const target = document.activeElement;
      if (content.contains(target)) take(phase, target);
    };
    document.addEventListener("animationend", event => opening(event, "opening-end-capture"), true);
    document.addEventListener("animationend", event => opening(event, "opening-end-bubble"));
  });
}

async function fixture(page: Page, baseURL: string | undefined, scenario: Scenario) {
  if (!baseURL || !["localhost", "127.0.0.1", "[::1]"].includes(new URL(baseURL).hostname))
    throw new Error("Synthetic service-count sampler requires loopback");
  const origin = new URL(baseURL).origin;
  const corrected = { ...service, [scenario.field]: 3 };
  const reads: Record<string, unknown> = {
    "/api/branding": { name: "RouteWeaver", timezone: "UTC+8", registration: "invite" },
    "/api/auth/me": { user: { id: "synthetic-count-admin", name: "Synthetic admin", role: "admin" }, csrfToken: "synthetic-count-only" },
    "/api/state": { users: [], nodes: [], routes: [], revisions: [], capabilities: [] },
    "/api/services": [service], "/api/published-routes": [], "/api/rates": [],
    [contextPath]: { target: { kind: "service", id: service.id }, record: { service }, precondition },
  };
  const ledger = { contextReads: 0, authReads: 0, previewCommands: 0, previewRequests: 0,
    acceptedPreviews: 0, previewCounts: [] as { onlineIpLimit: number; connectionLimit: number }[], rejected: [] as string[], pageErrors: 0 };
  page.on("pageerror", () => ledger.pageErrors++);
  await page.context().route("**/*", async route => {
    const request = route.request(), url = new URL(request.url()), method = request.method();
    // Only categories and already-validated synthetic numeric values are logged.
    const reject = (reason: string) => { ledger.rejected.push(reason); return route.abort("blockedbyclient"); };
    if (url.origin !== origin || url.username || url.password || url.hash) return reject("external or metadata-bearing request");
    if (!url.pathname.startsWith("/api/")) {
      const staticPath = ["/", "/favicon.ico", "/theme-init.js", "/icons/app-192.png", "/@vite/client", "/@react-refresh"].includes(url.pathname) ||
        /^\/(?:src|node_modules|assets)\/[^?#]+\.(?:[cm]?[jt]sx?|css|woff2?|ttf|svg)$/.test(url.pathname);
      const staticQuery = [...url.searchParams].every(([key, value]) =>
        (key === "v" && /^[a-zA-Z0-9_-]+$/.test(value)) ||
        (key === "t" && /^\d+$/.test(value)) || (key === "import" && value === ""));
      if (method === "GET" && staticPath && staticQuery) return route.continue();
      return reject("unexpected static request");
    }
    if (url.search) return reject("API query metadata");
    if (method === "POST" && url.pathname === "/api/access-policy/preview") {
      ledger.previewRequests++;
      let body: unknown;
      try { body = request.postDataJSON(); } catch { return reject("invalid synthetic preview JSON"); }
      if (!isDeepStrictEqual(body, { change: { service: corrected }, precondition }))
        return reject("unexpected synthetic preview intent");
      ledger.acceptedPreviews++; ledger.previewCounts.push({ onlineIpLimit: corrected.onlineIpLimit, connectionLimit: corrected.connectionLimit });
      return route.fulfill({ json: { revision: "synthetic-count-preview", guard: "opened-record", affected: [], blockers: [],
        resource: { target: { kind: "service", id: service.id }, before: { service }, after: { service: corrected } } } });
    }
    if (method !== "GET") return reject("API mutation attempt");
    if (!Object.hasOwn(reads, url.pathname)) return reject("unexpected API read");
    if (url.pathname === contextPath) ledger.contextReads++;
    if (url.pathname === "/api/auth/me") ledger.authReads++;
    return route.fulfill({ json: reads[url.pathname] });
  });
  return ledger;
}

async function tabTo(page: Page, scope: Locator, target: Locator) {
  await expect(target).toBeVisible();
  for (let step = 0; step < 40; step++) {
    if (await target.evaluate((node) => node === document.activeElement)) return;
    const backwards = await target.evaluate((node) => !!(
      document.activeElement?.compareDocumentPosition(node)! & Node.DOCUMENT_POSITION_PRECEDING));
    await page.keyboard.press(backwards ? "Shift+Tab" : "Tab");
    expect(await scope.evaluate((node) => node.contains(document.activeElement))).toBe(true);
  }
  throw new Error("Service-count task control was not reachable by ordinary keyboard traversal");
}

async function capture(page: Page, info: TestInfo, stage: string, surface: Locator,
  target?: Locator, expectedRaw?: string, settle = true) {
  const failures: unknown[] = [];
  let settlingFailed = false;
  try { if (settle) await settledTask(surface); }
  catch (error) { settlingFailed = true; failures.push(error); }
  // Preserve original current-viewport pixels before any geometry assertion.
  // No script focus, forced scrolling, motion override or overlay removal.
  try {
    const pixels = await page.screenshot({ path: info.outputPath(`service-count-${stage}.png`), fullPage: false, mask: [
      page.locator('input[type="password"], textarea, [autocomplete="current-password"], [autocomplete="new-password"], [aria-label*="密码"], [aria-label*="密钥"], [aria-label*="令牌"]'),
    ] });
    await info.attach(`${stage}-pixels`, { body: pixels, contentType: "image/png" });
  } catch (error) { failures.push(error); }
  let geometry: Record<string, number | boolean | string | null> | null = null;
  try {
    const viewport = await page.evaluate(() => ({ width: innerWidth, height: innerHeight,
      scrollWidth: document.documentElement.scrollWidth, focusedTag: document.activeElement?.tagName || null }));
    const count = target ? await target.count() : 0;
    geometry = target && count === 1 ? await target.evaluate((node, expected) => {
      const r = node.getBoundingClientRect(), hit = document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2);
      let clipLeft = 0, clipTop = 0, clipRight = innerWidth, clipBottom = innerHeight;
      for (let ancestor = node.parentElement; ancestor; ancestor = ancestor.parentElement) {
        const style = getComputedStyle(ancestor), box = ancestor.getBoundingClientRect();
        if (/(auto|scroll|hidden|clip)/.test(style.overflowX)) {
          clipLeft = Math.max(clipLeft, box.left + ancestor.clientLeft);
          clipRight = Math.min(clipRight, box.left + ancestor.clientLeft + ancestor.clientWidth);
        }
        if (/(auto|scroll|hidden|clip)/.test(style.overflowY)) {
          clipTop = Math.max(clipTop, box.top + ancestor.clientTop);
          clipBottom = Math.min(clipBottom, box.top + ancestor.clientTop + ancestor.clientHeight);
        }
      }
      const shadow = getComputedStyle(node).boxShadow;
      return { x: r.x, y: r.y, width: r.width, height: r.height,
        shadow, clipLeft, clipTop, clipRight, clipBottom,
        // Official shadcn input/button ring; independently verify settled paint.
        ring3px: /(?:^|\s)0px 0px 0px 3px(?:\s|,|$)/.test(shadow),
        ringInsideClips: r.left - 3 >= clipLeft - 0.5 && r.right + 3 <= clipRight + 0.5 &&
          r.top - 3 >= clipTop - 0.5 && r.bottom + 3 <= clipBottom + 0.5,
        inViewport: r.x >= 0 && r.y >= 0 && r.right <= innerWidth && r.bottom <= innerHeight,
        focused: node === document.activeElement, focusVisible: node.matches(":focus-visible"),
        hit: hit === node || node.contains(hit),
        invalid: node.getAttribute("aria-invalid") === "true",
        nativeValid: node instanceof HTMLInputElement ? node.validity.valid : null,
        nativeCustomError: node instanceof HTMLInputElement ? node.validity.customError : null,
        inputMatches: expected !== undefined && node instanceof HTMLInputElement ? node.value === expected : null };
    }, expectedRaw) : null;
    const body = JSON.stringify({ viewport, geometry, count, settlingFailed }, null, 2);
    await writeFile(info.outputPath(`service-count-${stage}.json`), body);
    await info.attach(`${stage}-geometry`, { body, contentType: "application/json" });
    expect(viewport.scrollWidth, "Page has no horizontal overflow").toBeLessThanOrEqual(viewport.width + 1);
  } catch (error) { failures.push(error); }
  if (failures.length) throw new AggregateError(failures, "Service-count original capture or geometry failed");
  return geometry;
}

for (const width of [390, 1440]) for (const scenario of scenarios) {
  test(`service count ${scenario.name} correction at ${width}px`, async ({ page, baseURL }, info) => {
    await page.setViewportSize({ width, height: width === 390 ? 560 : 900 });
    const ledger = await fixture(page, baseURL, scenario), failures: unknown[] = [];
    await observeLimitMotion(page);
    const editor = page.getByRole("region", { name: `编辑 ${service.name}`, exact: true });
    const limits = editor.getByRole("button", { name: "在线、并发与速率限制", exact: true });
    const count = editor.getByRole("spinbutton", { name: scenario.label, exact: true });
    const preview = editor.getByRole("button", { name: "预览影响", exact: true });
    const cancel = editor.getByRole("button", { name: "取消", exact: true });
    const review = page.getByRole("dialog", { name: "确认授权变更", exact: true });
    const mountedCount = editor.getByRole("spinbutton", { name: scenario.label, exact: true, includeHidden: true });
    let readyReads: number | undefined, authBaseline: number | undefined;
    const activate = async (target: Locator, scope = editor) => {
      await tabTo(page, scope, target); await page.keyboard.press("Enter");
    };
    const collapseLimits = async () => {
      await activate(limits); await expect(limits).toHaveAttribute("aria-expanded", "false");
      await settledTask(editor);
      // Include hidden controls: aria-expanded alone does not prove that the
      // animated content has unmounted before the next open/submit gesture.
      await expect(mountedCount).toHaveCount(0);
    };
    try {
      await page.goto("/#services");
      await page.getByRole("group", { name: `${service.name} 的操作`, exact: true })
        .getByRole("button", { name: "编辑", exact: true }).click();
      await expect(editor.getByRole("textbox", { name: "服务方案名称", exact: true })).toHaveValue(service.name);
      await settledTask(editor);
      readyReads = ledger.contextReads; authBaseline = ledger.authReads;
      await activate(limits); await expect(count).toHaveValue(scenario.saved);
      await tabTo(page, editor, count); await page.keyboard.press("ControlOrMeta+A");
      await page.keyboard.type(scenario.raw);
      await expect(count).toHaveValue(scenario.raw);
      const raw = await capture(page, info, "raw-input", editor, count, scenario.raw);
      expect(raw).toMatchObject({ focused: true, focusVisible: true, inViewport: true, hit: true, inputMatches: true, ring3px: true, ringInsideClips: true, nativeValid: false, nativeCustomError: true });
      // First prove the pre-existing native-visible validation boundary.
      ledger.previewCommands++;
      await activate(preview);
      await expect(count).toBeFocused(); await expect(count).toHaveValue(scenario.raw);
      await expect(review).toHaveCount(0); expect(ledger.previewRequests).toBe(0);
      const visible = await capture(page, info, "visible-blocked", editor, count, scenario.raw);
      expect(visible).toMatchObject({ focused: true, focusVisible: true, inViewport: true, hit: true, inputMatches: true, ring3px: true, ringInsideClips: true, nativeValid: false, nativeCustomError: true });
      // With the native-invalid input actually unmounted, ordinary Preview must
      // use caller-owned raw validity, reveal the field and never send old counts.
      await collapseLimits();
      await capture(page, info, "collapsed-draft", editor, limits);
      ledger.previewCommands++;
      await activate(preview);
      await expect(limits).toHaveAttribute("aria-expanded", "true");
      await expect(count).toBeFocused(); await expect(count).toHaveValue(scenario.raw);
      await expect(editor.getByText("请输入安全范围内的非负整数", { exact: true })).toBeVisible();
      await expect(review).toHaveCount(0);
      expect(ledger.previewRequests).toBe(0);
      const invalid = await capture(page, info, "collapsed-blocked", editor, count, scenario.raw);
      expect(invalid).toMatchObject({ focused: true, focusVisible: true, inViewport: true, hit: true, invalid: true, inputMatches: true, ring3px: true, ringInsideClips: true, nativeValid: false, nativeCustomError: true });
      await activate(cancel);
      const decision = page.getByRole("alertdialog", { name: "放弃尚未保存的授权修改？", exact: true });
      const continueEditing = decision.getByRole("button", { name: "继续编辑", exact: true });
      await expect(decision).toBeVisible();
      const choice = await capture(page, info, "discard-decision", decision, continueEditing);
      expect(choice).toMatchObject({ focused: true, focusVisible: true, inViewport: true, hit: true });
      await activate(continueEditing, decision); await expect(decision).toHaveCount(0);
      await expect(count).toHaveValue(scenario.raw); expect(ledger.previewRequests).toBe(0);
      const continued = await capture(page, info, "continued-draft", editor, cancel);
      expect(continued).toMatchObject({ focused: true, focusVisible: true, inViewport: true, hit: true });
      await tabTo(page, editor, count); await page.keyboard.press("ControlOrMeta+A");
      await page.keyboard.type("+003.000");
      await collapseLimits();
      await activate(limits); await expect(count).toHaveValue("+003.000");
      await tabTo(page, editor, count);
      const corrected = await capture(page, info, "corrected-remount", editor, count, "+003.000");
      expect(corrected).toMatchObject({ focused: true, focusVisible: true, inViewport: true, hit: true, inputMatches: true, ring3px: true, ringInsideClips: true, nativeValid: true, nativeCustomError: false });
      ledger.previewCommands++;
      await activate(preview); await expect(review).toBeVisible();
      await expect(review.getByRole("row", { name: new RegExp(scenario.reviewRow) }).getByRole("cell").nth(1)).toHaveText(scenario.after);
      await capture(page, info, "preview-review", review);
      expect(ledger.previewRequests).toBe(1); expect(ledger.acceptedPreviews).toBe(1);
      expect(ledger.previewCounts).toEqual([{ onlineIpLimit: scenario.field === "onlineIpLimit" ? 3 : 2, connectionLimit: scenario.field === "connectionLimit" ? 3 : 10 }]);
      expect(ledger.contextReads).toBe(readyReads); expect(ledger.authReads).toBe(authBaseline);
    } catch (error) { failures.push(error); }
    finally {
      try { await capture(page, info, "final-original", page.locator("body"), undefined, undefined, false); }
      catch (error) { failures.push(error); }
      try {
        const motionTimeline = await page.evaluate(() =>
          (window as unknown as { __serviceCountMotionObservations?: unknown[] }).__serviceCountMotionObservations ?? []);
        const body = JSON.stringify({ width, scenario: scenario.name, readyReads, authBaseline, motionTimeline, ...ledger,
          scope: "Synthetic native service-count draft and preview only; no save/apply/backend enforcement" }, null, 2);
        await writeFile(info.outputPath("service-count-request-ledger.json"), body);
        await info.attach("service-count-request-ledger", { body, contentType: "application/json" });
        expect(ledger.rejected).toEqual([]); expect(ledger.pageErrors).toBe(0);
      } catch (error) { failures.push(error); }
    }
    if (failures.length === 1) throw failures[0];
    if (failures.length > 1) throw new AggregateError(failures, "Service-count journey or evidence failed");
  });
}
