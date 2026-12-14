import {
  defineConfig,
  devices,
  type PlaywrightTestConfig,
} from "@playwright/test";

// An overlapping test run may own these ports and shut its servers down
// mid-run. Reuse is only for servers the caller explicitly keeps alive.
const reuseExistingServer =
  !process.env.CI && process.env.ROUTEWEAVER_REUSE_TEST_SERVERS === "1";

export const controlPlaneOrigin =
  process.env.ROUTEWEAVER_TEST_API_ORIGIN || "http://127.0.0.1:8080";
const controlPlaneListen = new URL(controlPlaneOrigin).host;

export const controlPlaneServer: Exclude<
  PlaywrightTestConfig["webServer"],
  unknown[] | undefined
> = {
  command: `../scripts/go.sh run ./cmd/control-plane --demo --listen ${controlPlaneListen}`,
  url: `${controlPlaneOrigin}/healthz`,
  // Let the demo process remove its synthetic database on shutdown.
  gracefulShutdown: { signal: "SIGTERM", timeout: 15000 },
  reuseExistingServer,
  timeout: 120000,
};

export default defineConfig({
  testDir: "./tests",
  timeout: 45000,
  fullyParallel: false,
  workers: 1,
  reporter: [["list"], ["html", { open: "never" }]],
  use: {
    baseURL: "http://127.0.0.1:4173",
    trace: "off",
    screenshot: "off",
  },
  projects: [
    { name: "api", testMatch: "**/*.api.spec.ts" },
    {
      name: "chromium",
      testMatch: "**/*.ui.spec.ts",
      use: {
        ...devices["Desktop Chrome"],
        launchOptions: {
          chromiumSandbox: true,
          ...(process.env.ROUTEWEAVER_CHROMIUM
            ? { executablePath: process.env.ROUTEWEAVER_CHROMIUM }
            : {}),
        },
      },
    },
  ],
  webServer: [
    controlPlaneServer,
    {
      // Use the installed Vite binary; browser QA needs no package-manager network.
      command:
        "node node_modules/vite/bin/vite.js --host 127.0.0.1 --port 4173",
      url: "http://127.0.0.1:4173",
      reuseExistingServer,
      timeout: 60000,
    },
  ],
});
