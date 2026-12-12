import type { Locator, Page } from "@playwright/test";
import { expect, test } from "./isolated-control-plane-fixture";
import { activate, headers, Inventory, read, signIn } from "./uiux-inventory-helper";

// Native acceptance against the production-built App and fresh normal CLI DB.
// No mocked responses or runtime application; core/listener checks seed one
// loopback host via the real API so empty core/listener tabs are reachable.
test.use({
  trace: "off",
  screenshot: "off",
  video: "off",
  reducedMotion: "no-preference",
  serviceWorkers: "block",
});
const inventoryPaths = [
  "/hosts",
  "/core-instances",
  "/managed-endpoints",
  "/links",
  "/server-deployments",
];
const editors = [
  { kind: "host", title: "接入首台服务器", field: "服务器名称", tab: null, submitLabel: "保存并继续" },
  {
    kind: "core",
    title: "添加核心实例",
    field: "域名",
    tab: "核心实例 0",
    submitLabel: "保存",
  },
  {
    kind: "listener",
    title: "添加监听端点",
    field: "端点名称",
    tab: "监听端点 0",
    submitLabel: "保存",
  },
] as const;

async function emptyInventory(page: Page, expectedHosts: number) {
  // Browser routing does not intercept page.request. This helper only GETs
  // the five public inventory endpoints.
  for (const path of inventoryPaths) {
    const records = await read(page.request, path);
    if (path === "/hosts") expect(records, path).toHaveLength(expectedHosts);
    else expect(records, path).toEqual([]);
  }
}
async function defaults(
  surface: Locator,
  kind: (typeof editors)[number]["kind"],
) {
  if (kind === "host") {
    for (const name of ["服务器名称", "服务器连接地址", "服务器分组"])
      await expect(
        surface.getByRole("textbox", { name, exact: true }),
      ).toHaveValue("");
  } else if (kind === "core") {
    await expect(
      surface.getByRole("combobox", { name: "所属服务器", exact: true }),
    ).toHaveText("焦点测试服务器");
    await expect(
      surface.getByRole("textbox", { name: "实例名称", exact: true }),
    ).toHaveValue("");
    await expect(
      surface.getByRole("combobox", { name: "核心家族", exact: true }),
    ).toHaveText("受管 sing-box");
    await expect(
      surface.getByRole("combobox", { name: "核心版本", exact: true }),
    ).toHaveText("1.14.4-rw1");
  } else {
    await expect(
      surface.getByRole("combobox", { name: "所属服务器", exact: true }),
    ).toHaveText("选择服务器");
    await expect(
      surface.getByRole("textbox", { name: "端点名称", exact: true }),
    ).toHaveValue("");
    await expect(
      surface.getByRole("textbox", { name: "监听 IP", exact: true }),
    ).toHaveValue("0.0.0.0");
    await expect(
      surface.getByRole("spinbutton", { name: "端口", exact: true }),
    ).toHaveValue("1080");
    await expect(
      surface.getByRole("combobox", { name: "协议", exact: true }),
    ).toHaveText("SOCKS5");
    await expect(
      surface.getByRole("textbox", { name: "用户名", exact: true }),
    ).toHaveCount(0);
    await expect(surface.getByLabel("密码", { exact: true })).toHaveCount(0);
    await expect(
      surface.getByRole("combobox", { name: "所属核心", exact: true }),
    ).toBeDisabled();
  }
}
async function background(page: Page) {
  return page.locator(".route-content").evaluate((content) => {
    const ancestors = [];
    for (
      let node: HTMLElement | null = content as HTMLElement;
      node;
      node = node.parentElement
    )
      ancestors.push({
        tag: node.tagName,
        x: node.scrollLeft,
        y: node.scrollTop,
      });
    return { window: { x: scrollX, y: scrollY }, ancestors };
  });
}
async function geometry(surface: Locator, field: Locator) {
  const mode = await surface.getAttribute("data-task-scroll");
  const rail = mode
    ? await (mode === "task"
        ? surface
        : surface.locator("[data-task-overlay-body]")
      ).evaluate((element) => {
        const box = element.getBoundingClientRect();
        return {
          top: box.top + element.clientTop,
          bottom: box.top + element.clientTop + element.clientHeight,
          offset: element.scrollTop,
          max: element.scrollHeight - element.clientHeight,
        };
      })
    : await surface.page().evaluate(() => ({
        top: 0,
        bottom: innerHeight,
        offset: scrollY,
        max: Math.max(0, document.documentElement.scrollHeight - innerHeight),
      }));
  const box = await field.boundingBox();
  expect(box).not.toBeNull();
  return { mode: mode ?? "window", rail, field: box! };
}

for (const width of [1440, 390])
  for (const editor of editors) {
    test(`empty inventory ${editor.kind} invalid Save restores focus at ${width}px`, async ({
      page,
      baseURL,
    }, info) => {
      await page.setViewportSize({
        width,
        height: editor.kind === "listener" ? 560 : 900,
      });
      await signIn(page, baseURL, "admin");
      const expectedHosts = editor.kind === "host" ? 0 : 1;
      if (expectedHosts === 1) {
        const created = await page.request.post("/api/hosts", {
          headers: await headers(page.request),
          data: { id: "focus-host-1", name: "焦点测试服务器", address: "127.0.0.1" },
        });
        expect(created.status()).toBe(200);
      }
      const origin = new URL(baseURL!).origin;
      const blocked: Array<{ method: string; target: string }> = [];
      // Installed AFTER successful login (and host seed for core/listener),
      // BEFORE workspace navigation. Abort all subsequent writes.
      await page.context().route("**/*", async (route) => {
        const request = route.request(),
          url = new URL(request.url());
        if (
          url.origin !== origin ||
          !["GET", "HEAD"].includes(request.method())
        ) {
          blocked.push({
            method: request.method(),
            target: url.origin === origin ? url.pathname : "external-origin",
          });
          await route.abort("blockedbyclient");
        } else await route.continue();
      });
      const inventory = new Inventory(page, info, "admin", "servers");
      const measurements: unknown[] = [];
      try {
        await page.goto("/#servers");
        await inventory.heading("服务器");
        await emptyInventory(page, expectedHosts);
        await inventory.stable();
        if (editor.tab) await inventory.tab(editor.tab);
        const opener =
          editor.kind === "host"
            ? null
            : page
                .locator(".page-heading")
                .getByRole("button", { name: editor.title, exact: true });
        for (let attempt = 1; attempt <= 2; attempt++) {
          if (opener) await activate(page, opener);
          const surface = page.getByRole("region", {
            name: editor.title,
            exact: true,
          });
          await inventory.stable(surface);
          if (attempt === 1 || opener) {
            await expect(surface.getByRole("alert")).toHaveCount(0);
          }
          await defaults(surface, editor.kind);
          if (editor.kind === "core") {
            await surface.getByRole("button", { name: "添加 DNS 规则", exact: true }).click();
          }
          const field = surface.getByLabel(editor.field, { exact: true });
          const save = surface.getByRole("button", {
            name: editor.submitLabel,
            exact: true,
          });
          expect(
            await save.evaluate((element) => {
              const button = element as HTMLButtonElement;
              const containerSelector = button.closest('[data-task-overlay="page"]')
                ? '[data-task-overlay="page"]'
                : 'section[aria-label="接入首台服务器"]';
              return {
                external: button.closest("form") === null,
                associated: !!button.form,
                sameSurface:
                  button.form?.closest(containerSelector) ===
                  button.closest(containerSelector),
                type: button.type,
              };
            }),
          ).toEqual({
            external: true,
            associated: true,
            sameSurface: true,
            type: "submit",
          });
          const modalTask = (await surface.getAttribute("data-task-scroll")) !== null;
          const untouchedBackground = modalTask ? await background(page) : null;
          if (editor.kind === "host") {
            await field.focus();
          }
          // Native bounded Tab traversal, never focus() the footer or submit via JS.
          await inventory.tabTo(surface, save);
          const before = await geometry(surface, field);
          if (editor.kind === "listener") {
            expect(
              before.rail.max,
              "Short listener task really overflows",
            ).toBeGreaterThan(0);
            expect(before.rail.offset).toBeGreaterThan(0);
            expect(
              before.field.y + before.field.height,
              "First field is above the actual scroll clip before invalid Save",
            ).toBeLessThanOrEqual(before.rail.top);
          }
          await info.attach(`${editor.kind}-${width}-${attempt}-before`, {
            body: await page.screenshot(),
            contentType: "image/png",
          });
          await page.keyboard.press("Enter");
          await expect(field).toBeFocused();
          await expect(field).toHaveAttribute("aria-invalid", "true");
          const error = surface
            .getByRole("alert")
            .filter({ hasText: `请填写${editor.field}` });
          await expect(error).toHaveCount(1);
          await expect(error).toHaveText(`请填写${editor.field}`);
          const errorId = await error.getAttribute("id");
          expect(errorId).toBeTruthy();
          expect(
            (await field.getAttribute("aria-describedby"))?.split(/\s+/),
          ).toContain(errorId);
          expect(
            await field.evaluate((element) => element.closest("form") !== null),
          ).toBe(true);
          await inventory.stable(surface);
          await inventory.inView(field);
          await inventory.inView(error);
          await defaults(surface, editor.kind);
          await expect(surface).toBeVisible();
          const after = await geometry(surface, field);
          if (editor.kind === "listener")
            expect(after.rail.offset).toBeLessThan(before.rail.offset);
          if (untouchedBackground) {
            expect(await background(page)).toEqual(untouchedBackground);
          }
          await info.attach(`${editor.kind}-${width}-${attempt}-after`, {
            body: await page.screenshot(),
            contentType: "image/png",
          });
          measurements.push({
            attempt,
            before,
            after,
            background: untouchedBackground,
            focusedField: editor.field,
            error: `请填写${editor.field}`,
            externalNativeSubmit: true,
          });
          if (opener) {
            const cancel = surface.getByRole("button", {
              name: "取消",
              exact: true,
            });
            await inventory.tabTo(surface, save);
            await page.keyboard.press("Shift+Tab");
            await expect(cancel).toBeFocused();
            await page.keyboard.press("Enter");
            if (editor.kind === "core") {
              const discard = page.getByRole("alertdialog", {
                name: "放弃尚未保存的配置修改？",
                exact: true,
              });
              await expect(discard).toBeVisible();
              await discard.getByRole("button", { name: "放弃修改", exact: true }).click();
            } else {
              await expect(page.getByRole("alertdialog")).toHaveCount(0);
            }
            await expect(surface).toBeHidden();
            await inventory.stable();
            await expect(opener).toBeFocused();
          }
          await emptyInventory(page, expectedHosts);
          expect(
            blocked,
            "No writes or external requests, including impact/enrollment/runtime",
          ).toEqual([]);
        }
        inventory.finish();
      } finally {
        await info.attach("inventory-submit-focus-measurements", {
          contentType: "application/json",
          body: JSON.stringify(
            {
              viewport: page.viewportSize(),
              editor: editor.kind,
              measurements,
              blocked,
              scope:
                "Synthetic empty-core/listener/host onboarding; two invalid native submits per editor. No successful save, live infrastructure, reduced-motion or screen-reader acceptance.",
            },
            null,
            2,
          ),
        });
        expect(
          blocked,
          "Read-only guard must remain intact even if a UI assertion fails",
        ).toEqual([]);
      }
    });
  }
