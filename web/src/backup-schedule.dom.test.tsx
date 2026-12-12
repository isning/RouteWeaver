// @vitest-environment jsdom
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { afterEach, expect, it, vi } from "vitest";
import { BackupScheduleProgress } from "./Backup";
import { dateLabel } from "./model";

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

it("shows the worker's completed and pending intervals without guessing a running state", async () => {
  const pending = "2026-11-19T00:00:00Z";
  const complete = "2026-11-18T00:00:00Z";
  vi.stubGlobal("fetch", vi.fn(async (url) => {
    expect(url).toBe("/api/admin/backups/schedule");
    return new Response(JSON.stringify({ configured: true, pending, complete, lastAttempt: { outcome: "failed", finishedAt: pending } }), {
      headers: { "Content-Type": "application/json" },
    });
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><BackupScheduleProgress /></QueryClientProvider>);
  expect(await screen.findByText("待交付周期")).toBeTruthy();
  expect(screen.getByText(dateLabel(pending))).toBeTruthy();
  expect(screen.getByText("最近成功的备份周期")).toBeTruthy();
  expect(screen.getByText(dateLabel(complete))).toBeTruthy();
  expect(screen.getByText(`失败，${dateLabel(pending)}`)).toBeTruthy();
});

it("saves a changed interval and pause state without touching the pending backup", async () => {
  const writes: unknown[] = [];
  let settings = { paused: false, intervalMinutes: 0 };
  vi.stubGlobal("fetch", vi.fn(async (_url, init) => {
    if (init?.method === "PUT") {
      settings = JSON.parse(init.body);
      writes.push(settings);
    }
    return new Response(JSON.stringify({ configured: true, settings, pending: "2026-11-19T00:00:00Z" }), {
      headers: { "Content-Type": "application/json" },
    });
  }));
  const client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  render(<QueryClientProvider client={client}><BackupScheduleProgress /></QueryClientProvider>);
  const user = userEvent.setup();
  await user.click(await screen.findByRole("switch", { name: "暂停定时备份" }));
  await user.type(screen.getByRole("textbox", { name: "备份周期（分钟）" }), "30");
  await user.click(screen.getByRole("button", { name: "保存备份计划" }));
  await waitFor(() => expect(writes).toEqual([{ paused: true, intervalMinutes: 30 }]));
  expect(screen.getByText("待交付周期")).toBeTruthy();
});
