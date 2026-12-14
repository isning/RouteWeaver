import { defineConfig } from "@playwright/test";
import shared, {
  controlPlaneOrigin,
  controlPlaneServer,
} from "./playwright.config";

// API tasks exercise the real control plane directly. They do not need Vite,
// a built frontend, or a browser executable; browser evidence remains separate.
export default defineConfig({
  ...shared,
  use: { ...shared.use, baseURL: controlPlaneOrigin },
  projects: [{ name: "api", testMatch: "**/*.api.spec.ts" }],
  webServer: [controlPlaneServer],
});
