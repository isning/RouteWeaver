import { test, expect } from "@playwright/test";
import { readFile, writeFile } from "node:fs/promises";
import { surfaceMotionState } from "./ui-surface-stability";
import { openWorkspace } from "./ui-session";
// Preserve actual mobile tap coverage under the aggregate browser config too.
test.use({ hasTouch: true });
// Actual loopback demo HTTP persistence; no agent starts, native apply or traffic.
for (const width of [1440, 390])
  test(`real accepted publication with dropped response recovers after reload at ${width}`, async ({
    page,
  }, info) => {
    await page.setViewportSize({ width, height: width === 390 ? 844 : 1000 });
    await openWorkspace(page);
    const me = await page.request.get("/api/auth/me");
    expect(me.ok(), "The normally authenticated actor remains confirmed").toBe(
      true,
    );
    const session = await me.json();
    const headers = { "X-CSRF-Token": session.csrfToken };
    const suffix = `rw-pub-${width}-${Date.now().toString(36)}`;
    const fixture = JSON.parse(
      (
        await readFile(
          new URL("./fixtures/publication-local-server.json", import.meta.url),
          "utf8",
        )
      ).replaceAll("rw-publication", suffix),
    );
    for (const record of fixture) {
      if (record.path === "server-deployments") continue;
      const response = await page.request.post(`/api/${record.path}`, {
        headers,
        data: record.body,
      });
      expect(response.status(), `bootstrap ${record.path}`).toBe(200);
    }
    const draft = fixture.find(
      (record: { path: string }) => record.path === "server-deployments",
    ).body;
    const accountId = `${suffix}-account`;
    const routeIds = draft.ir.programs.map(
      (_: unknown, idx: number) => `${suffix}-route-${idx + 1}`,
    );
    expect(
      (
        await page.request.post("/api/users", {
          headers,
          data: {
            id: accountId,
            name: `${suffix} 用户`,
            enabled: true,
            quotaBytes: 0,
            usedBytes: 0,
          },
        })
      ).status(),
    ).toBe(200);
    const serviceId = `${suffix}-service`;
    const cycle = { mode: "none", timezone: "UTC+8", anchor: "2026-01-01T00:00:00Z" };
    expect(
      (
        await page.request.post("/api/services", {
          headers,
          data: {
            id: serviceId,
            name: `${suffix} 方案`,
            routeIds: [],
            quotaBytes: 0,
            cycle,
          },
        })
      ).status(),
    ).toBe(200);
    expect(
      (
        await page.request.put(`/api/users/${accountId}/entitlement`, {
          headers,
          data: { serviceId, cycle },
        })
      ).status(),
    ).toBe(200);
    for (let idx = 0; idx < draft.ir.programs.length; idx++) {
      const program = draft.ir.programs[idx];
      let currentPrograms = [program];
      if (idx > 0) {
        const latest = await (
          await page.request.get(`/api/server-deployments/${draft.id}/reveal`)
        ).json();
        currentPrograms = [...latest.ir.programs, program];
      }
      const saveResp =
        idx === 0
          ? await page.request.post("/api/server-deployments", {
              headers,
              data: {
                ...draft,
                ir: { ...draft.ir, programs: currentPrograms },
              },
            })
          : await page.request.put(`/api/server-deployments/${draft.id}`, {
              headers,
              data: {
                ...draft,
                ir: { ...draft.ir, programs: currentPrograms },
              },
            });
      expect(saveResp.status(), `save deployment stage ${idx}`).toBe(200);
      expect(
        (
          await page.request.post("/api/published-routes", {
            headers,
            data: {
              id: routeIds[idx],
              name: `${suffix} 公开线路 ${idx + 1}`,
              deploymentId: draft.id,
              endpointIds: [program.listener.id],
              publicHost: "127.0.0.1",
              publicPort: program.listener.connection.port,
            },
          })
        ).status(),
      ).toBe(200);
      expect(
        (
          await page.request.put(`/api/services/${serviceId}`, {
            headers,
            data: {
              id: serviceId,
              name: `${suffix} 方案`,
              routeIds: routeIds.slice(0, idx + 1),
              quotaBytes: 0,
              cycle,
            },
          })
        ).status(),
      ).toBe(200);
      expect(
        (
          await page.request.post(
            `/api/published-routes/${routeIds[idx]}/principals`,
            {
              headers,
              data: {
                accountId,
                entryId: `${suffix}-entry-${idx + 1}`,
                credentialVersion: "v1",
              },
            },
          )
        ).status(),
      ).toBe(201);
    }
    for (const program of draft.ir.programs) {
      const enrolled = await page.request.post("/api/agent/enrollments", {
        headers,
        data: {
          nodeId: program.instance.hostId,
          instanceId: program.instance.id,
          expiresAt: new Date(Date.now() + 3600000).toISOString(),
        },
      });
      expect(enrolled.status()).toBe(201); // Deliberately never read or attach returned enrollment token.
    }
    let writes = 0,
      reads = 0;
    let exactBody: Record<string, unknown> | undefined,
      receipt: Record<string, unknown> | undefined;
    await page.route(
      `**/api/server-deployments/${draft.id}/publish`,
      async (route) => {
        writes++;
        exactBody = route.request().postDataJSON();
        const stored = await page.evaluate(() =>
          JSON.parse(
            sessionStorage.getItem("routeweaver.publication-request.v1")!,
          ),
        );
        expect(exactBody).toEqual({
          operationId: stored.operationId,
          ...stored.request,
        });
        const response = await route.fetch();
        expect(response.status()).toBe(200);
        receipt = await response.json();
        expect(receipt?.status).toBe("publication-accepted");
        await route.abort("failed");
      },
    );
    page.on("request", (request) => {
      if (request.url().includes("/publication-requests/")) reads++;
    });
    const started = Date.now();
    const phases: {
      kind: string;
      path: string;
      elapsedMs: number;
      status?: number;
    }[] = [];
    const inventoryPaths = [
      "/api/hosts",
      "/api/core-instances",
      "/api/managed-endpoints",
      "/api/links",
      "/api/server-deployments",
    ];
    page.on("request", (request) => {
      const path = new URL(request.url()).pathname;
      if (inventoryPaths.includes(path))
        phases.push({ kind: "request", path, elapsedMs: Date.now() - started });
    });
    page.on("response", (response) => {
      const path = new URL(response.url()).pathname;
      if (inventoryPaths.includes(path))
        phases.push({
          kind: "response",
          path,
          status: response.status(),
          elapsedMs: Date.now() - started,
        });
    });
    // Await the actual cold inventory dependency, not a guessed render interval. The
    // original 45s whole-task budget still bounds this and all later phases.
    const inventoryLoaded = Promise.all(
      inventoryPaths.map((path) =>
        page.waitForResponse(
          (response) =>
            new URL(response.url()).pathname === path &&
            response.request().method() === "GET",
        ),
      ),
    );
    const detail = page.getByRole("dialog", { name: draft.name, exact: true });
    await page.goto(`/#routes?deployment=${draft.id}`);
    try {
      // A deployment deep link opens its modal: the underlying page heading is
      // deliberately outside the accessibility tree until that modal closes.
      await expect(detail).toBeVisible();
      await expect(
        detail.getByRole("heading", { name: draft.name, exact: true }),
      ).toBeVisible();
      for (const response of await inventoryLoaded)
        expect(response.status()).toBe(200);
    } finally {
      await writeFile(
        info.outputPath("cold-inventory-phases.json"),
        JSON.stringify({
          phases,
          hash: await page.evaluate(() => location.hash),
        }),
      );
    }
    await expect(detail).toBeVisible();
    await detail
      .getByRole("button", { name: "查看修改并应用", exact: true })
      .click();
    const review = page.getByRole("dialog", {
      name: "应用转发路径修改",
      exact: true,
    });
    await review
      .getByRole("checkbox", {
        name: "确认允许此转发路径提供访问",
        exact: true,
      })
      .check();
    await review
      .getByRole("checkbox", {
        name: "确认按已入账用量同步额度停用",
        exact: true,
      })
      .check();
    const apply = review.getByRole("button", {
      name: "确认并应用",
      exact: true,
    });
    if (width === 390) await apply.tap();
    else {
      await apply.focus();
      await page.keyboard.press("Enter");
    }
    await expect(
      review.getByText("提交结果待确认", { exact: true }),
    ).toBeVisible();
    await expect(
      review.getByRole("button", { name: "查询提交结果", exact: true }),
    ).toBeEnabled();
    expect(writes).toBe(1);
    expect(reads).toBe(0);
    await expect
      .poll(() => review.evaluate(surfaceMotionState))
      .toEqual({ opacity: "1", preparing: false, running: false });
    await page.screenshot({
      path: info.outputPath(`actual-unknown-${width}.png`),
      fullPage: false,
    });
    await review.getByRole("button", { name: "关闭", exact: true }).click();
    await expect(review).toHaveCount(0);
    await expect
      .soft(
        detail.getByRole("button", { name: "查询提交结果", exact: true }),
        "unknown review close returns focus to its available recovery action",
      )
      .toBeFocused();
    await writeFile(
      info.outputPath("after-close-focus.json"),
      JSON.stringify(
        await page.evaluate(() => ({
          tag: document.activeElement?.tagName,
          label: document.activeElement?.getAttribute("aria-label"),
          hasFocus: document.hasFocus(),
          visibility: document.visibilityState,
          text:
            document.activeElement?.tagName === "BUTTON"
              ? document.activeElement.textContent
              : undefined,
        })),
      ),
    );
    await page.reload();
    const reconcile = detail.getByRole("button", {
      name: "查询提交结果",
      exact: true,
    });
    await expect(reconcile).toBeEnabled();
    expect(writes).toBe(1);
    expect(reads).toBe(0);
    if (width === 390) await reconcile.tap();
    else {
      await reconcile.focus();
      await page.keyboard.press("Enter");
    }
    await expect(
      detail.getByText("该次提交已接收", { exact: true }),
    ).toBeVisible();
    await expect
      .poll(() =>
        page.evaluate(() =>
          sessionStorage.getItem("routeweaver.publication-request.v1"),
        ),
      )
      .toBeNull();
    expect(writes).toBe(1);
    expect(reads).toBe(1);
    const desiredBefore = [];
    for (const program of draft.ir.programs) {
      const response = await page.request.get(
        `/api/agent/instances/${program.instance.id}/state`,
      );
      expect(response.status()).toBe(200);
      const state = await response.json();
      const acknowledged = (
        receipt!.instances as { instanceId: string; generation: string }[]
      ).find((item) => item.instanceId === program.instance.id);
      expect(String(state.desired.generation)).toBe(acknowledged!.generation);
      expect(state.phase).toBe("queued");
      desiredBefore.push(state.desired);
    }
    const replay = await page.request.post(
      `/api/server-deployments/${draft.id}/publish`,
      { headers, data: exactBody },
    );
    expect(replay.status()).toBe(200);
    expect(await replay.json()).toEqual(receipt);
    for (let index = 0; index < draft.ir.programs.length; index++) {
      const response = await page.request.get(
        `/api/agent/instances/${draft.ir.programs[index].instance.id}/state`,
      );
      const state = await response.json();
      expect(state.desired).toEqual(desiredBefore[index]);
      expect(state.phase).toBe("queued");
    }
    await expect(
      detail.getByText("提交已接收，实际应用结果请查看实例状态。", { exact: true }),
    ).toBeVisible();
    await expect(
      detail.getByRole("button", { name: "再次检查并应用", exact: true }),
    ).toHaveAttribute("data-variant", "outline");
    await expect
      .poll(() => detail.evaluate(surfaceMotionState))
      .toEqual({ opacity: "1", preparing: false, running: false });
    await page.screenshot({
      path: info.outputPath(`actual-accepted-${width}.png`),
      fullPage: false,
    });
    expect(
      await page.evaluate(
        () => document.documentElement.scrollWidth <= innerWidth,
      ),
    ).toBe(true);
  });
