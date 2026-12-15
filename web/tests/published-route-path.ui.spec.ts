import { test, expect, type Page } from "@playwright/test";
import { openWorkspace } from "./ui-session";

test.use({ trace: "off", screenshot: "off" });

type MockPathOptions = {
  pendingChanges?: boolean;
  status?: "draft" | "pending" | "effective" | "disabled";
  secondEndpointName?: string;
};

async function openForwardingPaths(page: Page, options: MockPathOptions = {}) {
  await openWorkspace(page);
  const pendingChanges = options.pendingChanges ?? true;
  const status = options.status ?? (pendingChanges ? "pending" : "effective");
  const secondName = options.secondEndpointName ?? "英国 B";

  const pathRecord = {
    revisionToken: "rev-fp-1",
    id: "path-line",
    name: "英国线路",
    enabled: true,
    exposure: "public",
    publicHost: "entry.invalid",
    publicPort: 443,
    instanceIds: ["core-fra", "core-uk"],
    status,
    pendingChanges,
    principalCount: 2,
    diagnostics: [],
    hops: [
      {
        kind: "managed",
        endpointId: "fra",
        endpointName: "法兰克福",
        serverId: "host-fra",
        serverName: "DE 1",
        instanceId: "core-fra",
        instanceName: "FRA Core",
        protocol: "vless",
        listenHost: "0.0.0.0",
        port: 443,
        authentication: "principals",
        ruleCount: 0,
        connectorCount: 0,
        principalCount: 2,
      },
      {
        kind: "managed",
        endpointId: "uk-b",
        endpointName: secondName,
        serverId: "host-uk",
        serverName: "UK 1",
        instanceId: "core-uk",
        instanceName: "UK Core",
        protocol: "trojan",
        listenHost: "0.0.0.0",
        port: 8443,
        authentication: "principals",
        ruleCount: 0,
        connectorCount: 0,
        principalCount: 2,
      },
    ],
  };

  const instanceSummaries = pendingChanges
    ? [
        {
          instanceId: "core-fra",
          instanceName: "FRA Core",
          hostId: "host-fra",
          hostName: "DE 1",
          adapterId: "routeweaver/managed-sing-box",
          version: "1.14.4-rw1",
          status: "pending",
          enrolled: true,
          listenerCount: 1,
          pendingPathCount: 1,
          paths: [
            {
              pathId: "path-line",
              name: "英国线路",
              exposure: "public",
              change: "modified",
              listenerIds: ["fra"],
              principalCount: 2,
            },
          ],
        },
      ]
    : [];

  const data: Record<string, unknown> = {
    "/forwarding-paths": [pathRecord],
    "/instance-deployments": instanceSummaries,
    "/instance-deployments/core-fra/preview": {
      instanceId: "core-fra",
      instanceName: "FRA Core",
      hostId: "host-fra",
      hostName: "DE 1",
      hostAddress: "198.51.100.1",
      adapterId: "routeweaver/managed-sing-box",
      version: "1.14.4-rw1",
      deploymentId: "instdeploy_core-fra",
      status: "pending",
      enrolled: true,
      fingerprint: "fp-fra-1",
      paths: instanceSummaries[0]?.paths ?? [],
      listenerCount: 1,
      pendingPathCount: 1,
      diffCount: 1,
      diagnostics: [],
      artifacts: [{ path: "core-fra/config.json", content: "{}" }],
      diff: [],
      listeners: [],
      outbounds: [],
      cohostedUnchangedPaths: [],
    },
    "/hosts": [
      { id: "host-fra", name: "DE 1", address: "198.51.100.1" },
      { id: "host-uk", name: "UK 1", address: "198.51.100.2" },
    ],
    "/core-instances": [
      {
        id: "core-fra",
        name: "FRA Core",
        hostId: "host-fra",
        adapterId: "routeweaver/managed-sing-box",
        version: "1.14.4-rw1",
      },
      {
        id: "core-uk",
        name: "UK Core",
        hostId: "host-uk",
        adapterId: "routeweaver/managed-sing-box",
        version: "1.14.4-rw1",
      },
    ],
    "/managed-endpoints": [
      {
        id: "fra",
        name: "法兰克福",
        instanceId: "core-fra",
        authentication: "principals",
        connection: { protocol: "vless", host: "0.0.0.0", port: 443 },
      },
      {
        id: "uk-b",
        name: secondName,
        instanceId: "core-uk",
        authentication: "principals",
        connection: { protocol: "trojan", host: "0.0.0.0", port: 8443 },
      },
    ],
    "/nodes": [],
    "/links": [],
  };

  await page.route("**/api/**", (intercept) => {
    const path = new URL(intercept.request().url()).pathname.replace(
      /^\/api/,
      "",
    );
    if (Object.hasOwn(data, path)) {
      return intercept.fulfill({ json: data[path] });
    }
    return intercept.continue();
  });

  await page.goto("/#published-routes");
  await expect(
    page.getByRole("heading", { name: "线路", exact: true }),
  ).toBeVisible();
}

test("displays multi-hop forwarding path chain, public address, pending banner, and apply dialog", async ({
  page,
}) => {
  await openForwardingPaths(page, {
    pendingChanges: true,
    status: "pending",
    secondEndpointName: "英国 B",
  });

  await expect(page.getByText("英国线路", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("法兰克福")).toBeVisible();
  await expect(page.getByText("英国 B")).toBeVisible();
  await expect(page.getByText("entry.invalid:443", { exact: true })).toBeVisible();
  await expect(
    page.getByText("1 个核心实例有待应用的线路变更", { exact: true }),
  ).toBeVisible();

  await page.getByRole("button", { name: "立即确认应用", exact: true }).click();
  await expect(page.getByRole("dialog")).toContainText("FRA Core");
});

test("displays effective status without pending banner when forwarding path is fully applied", async ({
  page,
}) => {
  await openForwardingPaths(page, {
    pendingChanges: false,
    status: "effective",
    secondEndpointName: "英国 A",
  });

  await expect(page.getByText("英国线路", { exact: true }).first()).toBeVisible();
  await expect(page.getByText("英国 A")).toBeVisible();
  await expect(
    page.getByText(/个核心实例有待应用的线路变更/),
  ).toHaveCount(0);
});
