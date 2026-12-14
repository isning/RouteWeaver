import { test, expect } from "@playwright/test";
import { endpointImpactConnection } from "./fixtures/endpoint-impact";

test.use({ trace: "off", screenshot: "off", video: "off" });
test("shared endpoint edit stays readable, retains failed draft without exposing secrets, and saves directly at 320px", async ({
  page,
}, info) => {
  await page.setViewportSize({ width: 320, height: 844 });
  const base = test.info().project.use.baseURL;
  if (
    !base ||
    !["127.0.0.1", "localhost", "[::1]"].includes(new URL(base).hostname)
  )
    throw new Error("Controlled endpoint review requires loopback");
  let savedEndpoint = {
    id: "shared",
    name: "跨区域协作共享入口",
    instanceId: "core",
    revisionToken: "fixture-revision",
    connection: { ...endpointImpactConnection },
  };
  const fixtures: Record<string, () => unknown> = {
    "/branding": () => ({
      name: "RouteWeaver",
      registration: "invite",
      timezone: "UTC+8",
    }),
    "/auth/me": () => ({
      user: { id: "admin", name: "Admin", role: "admin" },
      csrfToken: "fixture",
    }),
    "/state": () => ({
      nodes: [],
      users: [],
      routes: [],
      revisions: [],
      capabilities: [],
    }),
    "/hosts": () => [{ id: "host", name: "参考服务器", address: "127.0.0.1" }],
    "/core-instances": () => [
      {
        id: "core",
        hostId: "host",
        name: "参考核心",
        adapterId: "routeweaver/managed-xray",
        version: "26.10.31-rw1",
      },
    ],
    "/managed-endpoints": () => [savedEndpoint],
    "/managed-endpoints/shared/reveal": () => savedEndpoint,
    "/links": () => [],
    "/server-deployments": () => [],
    "/forwarding-paths": () => [],
    "/instance-deployments": () => [],
    "/published-routes": () => [],
    "/services": () => [],
    "/rates": () => [],
    "/user-groups": () => [],
    "/settings": () => ({}),
  };
  const unexpected: string[] = [];
  let puts = 0;
  await page.route("**/*", (route) => {
    const request = route.request(),
      url = new URL(request.url());
    if (url.origin !== new URL(base).origin) {
      unexpected.push("external");
      return route.abort();
    }
    if (!url.pathname.startsWith("/api/")) return route.continue();
    const key = url.pathname.slice(4);
    if (key === "/managed-endpoints/shared" && request.method() === "PUT") {
      puts++;
      const draft = request.postDataJSON();
      expect(draft.name).toBe("保留的共享入口修改");
      expect(draft.connection).toEqual(endpointImpactConnection);
      if (puts === 1) {
        return route.fulfill({
          status: 503,
          json: { error: "监听端点保存暂时失败" },
        });
      }
      savedEndpoint = { ...draft, revisionToken: "fixture-revision-2" };
      return route.fulfill({ json: savedEndpoint });
    }
    if (request.method() !== "GET" || !(key in fixtures)) {
      unexpected.push(`${request.method()} ${key}`);
      return route.fulfill({
        status: 503,
        json: { detail: "Unexpected controlled request" },
      });
    }
    return route.fulfill({ json: fixtures[key]() });
  });
  await page.goto("/#servers");
  await page.getByRole("tab", { name: "监听端点 1" }).click();
  await page.getByRole("button", { name: "编辑", exact: true }).click();
  const editor = page.getByRole("region", { name: "编辑监听端点" });
  const port = editor.getByRole("spinbutton", { name: "端口", exact: true });
  for (const raw of ["1e", "443.0000000000000000001"]) {
    await port.fill(raw);
    await editor.getByRole("button", { name: "保存", exact: true }).click();
    await expect(port).toHaveAttribute("aria-invalid", "true");
    await expect(port).toHaveValue(raw);
    expect(puts).toBe(0);
  }
  await editor.getByRole("button", { name: "取消", exact: true }).click();
  const discard = page.getByRole("alertdialog", {
    name: "放弃尚未保存的配置修改？",
    exact: true,
  });
  await expect(discard).toBeVisible();
  await discard.getByRole("button", { name: "继续编辑", exact: true }).click();
  await expect(port).toHaveValue("443.0000000000000000001");
  await editor.getByRole("button", { name: "取消", exact: true }).click();
  await discard.getByRole("button", { name: "放弃修改", exact: true }).click();
  await expect(editor).toBeHidden();
  await page.getByRole("button", { name: "编辑", exact: true }).click();
  await expect(port).toHaveValue(String(endpointImpactConnection.port));
  const name = editor.getByLabel("端点名称", { exact: true });
  await name.fill("保留的共享入口修改");
  const save = editor.getByRole("button", { name: "保存", exact: true });
  await save.click();
  const alert = editor.getByRole("alert");
  await expect(alert).toContainText("监听端点保存暂时失败");
  await expect(alert).not.toContainText(endpointImpactConnection.password);
  expect(
    await page.evaluate(
      () => document.documentElement.scrollWidth <= innerWidth + 1,
    ),
  ).toBe(true);
  await expect(name).toHaveValue("保留的共享入口修改");
  await page.screenshot({
    path: info.outputPath("endpoint-impact-320.png"),
  });
  await save.click();
  await expect(editor).toBeHidden();
  await expect(
    page.getByRole("button", { name: "保留的共享入口修改", exact: true }),
  ).toBeVisible();
  expect(puts).toBe(2);
  expect(unexpected).toEqual([]);
});
