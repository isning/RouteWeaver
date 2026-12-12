// @vitest-environment jsdom
import { afterEach, expect, it, vi } from "vitest";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { IPMetadataSettings } from "./IPMetadataSettings";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("shows the loaded source while an update check is pending, then reports its result", async () => {
  const status = {
    available: true,
    refreshAvailable: true,
    sources: [{ kind: "country", databaseType: "DBIP-Country-Lite", builtAt: "2026-11-01T00:00:00Z" }],
  };
  let finish: (() => void) | undefined;
  let requested = false;
  const fetch = vi.fn(async (_url: string, init?: RequestInit) => {
    if (init?.method === "POST") {
      requested = true;
      await new Promise<void>((resolve) => { finish = resolve; });
      return Response.json({ status: "queued" }, { status: 202 });
    }
    return Response.json({
      ...status,
      refresh: requested
        ? { phase: "failed", checkedAt: "2026-11-20T03:00:00Z" }
        : { phase: "idle" },
    });
  });
  vi.stubGlobal("fetch", fetch);
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  try {
    render(<QueryClientProvider client={client}><IPMetadataSettings /></QueryClientProvider>);
    await screen.findByText("DBIP-Country-Lite");
    await userEvent.click(screen.getByRole("button", { name: "检查更新" }));
    expect(await screen.findByText("正在检查更新")).toBeTruthy();
    await waitFor(() => expect(finish).toBeTypeOf("function"));
    finish?.();
    expect(await screen.findByText("更新检查失败")).toBeTruthy();
    expect(screen.getByText("DBIP-Country-Lite")).toBeTruthy();
  } finally {
    client.clear();
  }
});
