// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import {
  HostAgentPanel,
  hostAgentOneClickCommand,
  hostAgentStartCommand,
  normalizeControlPlaneOrigin,
} from "./HostAgent";

const host = { id: "host-fixture", name: "Fixture", address: "192.0.2.1" };
const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status, headers: { "Content-Type": "application/json" } });
function mount(phase: string, platform?: string, services?: unknown[]) {
  vi.stubGlobal("fetch", vi.fn(async (input) => {
    const path = String(input);
    if (path.endsWith(`/hosts/${host.id}/state`)) return json({ nodeId: host.id, phase, platform, services });
    throw new Error(`Unexpected request ${path}`);
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
  render(<QueryClientProvider client={client}><HostAgentPanel host={host} onConnect={() => {}} /></QueryClientProvider>);
}
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

it("shows host agent status, platform, and reported managed services when online", async () => {
  mount("online", "linux-amd64", [
    { id: "core-fixture", adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1", generation: "1", phase: "running" },
  ]);
  expect(await screen.findByText("已连接")).toBeTruthy();
  expect(screen.getByText("linux-amd64")).toBeTruthy();
  expect(screen.getByText("core-fixture")).toBeTruthy();
  expect(screen.getByText("运行中")).toBeTruthy();
  expect(screen.getByRole("button", { name: "重新接入 Agent" })).toHaveProperty("disabled", false);
});

it("keeps connect action enabled when host agent is unregistered", async () => {
  mount("unregistered");
  expect(await screen.findByText("未接入")).toBeTruthy();
  expect(screen.getByRole("button", { name: "接入 Agent" })).toHaveProperty("disabled", false);
});

it("builds host agent command referencing both managed server core binaries", () => {
  const command = hostAgentStartCommand({ nodeId: "host-fixture", enrollmentEpoch: "epoch-1" });
  expect(command).toContain("--managed-xray-binary /usr/local/bin/routeweaver-xray");
  expect(command).toContain("--managed-sing-box-binary /usr/local/bin/routeweaver-sing-box");
});

it("validates control-plane origins and builds safe one-click install commands", () => {
  expect(normalizeControlPlaneOrigin("https://panel.example.com/")).toEqual({
    ok: true,
    origin: "https://panel.example.com",
    loopbackHttp: false,
  });
  expect(normalizeControlPlaneOrigin("http://127.0.0.1:8080")).toEqual({
    ok: true,
    origin: "http://127.0.0.1:8080",
    loopbackHttp: true,
  });
  expect(normalizeControlPlaneOrigin("http://panel.example.com").ok).toBe(false);
  expect(normalizeControlPlaneOrigin("https://panel.example.com/extra").ok).toBe(false);

  const httpsCmd = hostAgentOneClickCommand({
    scope: { nodeId: "host-fixture", enrollmentEpoch: "epoch-1" },
    token: "tok'quote",
    controlPlaneOrigin: "https://panel.example.com",
  });
  expect(httpsCmd.startsWith("sudo sh -c ")).toBe(true);
  expect(httpsCmd).toContain("/api/agent/hosts/$2/install.sh");
  expect(httpsCmd).toContain("'tok'\\''quote'");
  expect(httpsCmd).not.toContain("--allow-loopback-http");

  const localRootCmd = hostAgentOneClickCommand({
    scope: { nodeId: "host-fixture", enrollmentEpoch: "epoch-1" },
    token: "tok-local",
    controlPlaneOrigin: "http://127.0.0.1:8080",
    useSudo: false,
  });
  expect(localRootCmd.startsWith("sh -c ")).toBe(true);
  expect(localRootCmd).toContain("--allow-loopback-http");
});
