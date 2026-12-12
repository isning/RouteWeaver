// @vitest-environment jsdom
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { cleanup, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { afterEach, expect, it, vi } from "vitest";
import { UIProviders } from "./ui-patterns/providers";
import { WireGuardClients } from "./WireGuardClients";
import { downloadAuthenticatedFile, list, request, saveRecord } from "./api";

vi.mock("./api", () => ({ downloadAuthenticatedFile: vi.fn().mockResolvedValue(undefined), list: vi.fn(), request: vi.fn(), saveRecord: vi.fn() }));
afterEach(() => { cleanup(); vi.unstubAllGlobals(); });

it("opens an owned WireGuard configuration and saves the revealed revision", async () => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} }));
  const record = { id: "office", name: "Office", revisionToken: "opened", tunnel: {
    privateKey: "fixture-key", addresses: ["10.64.0.2/32"], dns: ["10.64.0.53"], listenPort: 51822, peers: [
      { publicKey: "fixture-public-key", endpoint: "peer.example:51820", allowedIPs: ["10.65.0.0/24"] },
    ],
  } };
  vi.mocked(list).mockResolvedValue([{ id: record.id, name: record.name }]);
  vi.mocked(request).mockResolvedValue(record);
  vi.mocked(saveRecord).mockResolvedValue({ id: record.id, name: "Updated" });
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient()}><UIProviders><WireGuardClients /></UIProviders></QueryClientProvider>);
  await user.click(screen.getByRole("button", { name: "WireGuard 配置" }));
  const download = await screen.findByRole("button", { name: "下载 Office" });
  await user.click(download);
  expect(downloadAuthenticatedFile).toHaveBeenCalledWith("/me/wireguard-clients/office/download", "wireguard.conf");
  await user.click(screen.getByRole("button", { name: "编辑 Office" }));
  const name = await screen.findByRole("textbox", { name: "名称" });
  await user.clear(name);
  await user.type(name, "Updated");
  await user.click(screen.getByRole("button", { name: "保存配置" }));
  expect(saveRecord).toHaveBeenCalledWith("me/wireguard-clients", { ...record, name: "Updated" }, false);
});

it("imports a selected WireGuard file into the owner's configuration list", async () => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} }));
  vi.mocked(list).mockResolvedValue([]);
  vi.mocked(saveRecord).mockClear();
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient()}><UIProviders><WireGuardClients /></UIProviders></QueryClientProvider>);
  await user.click(screen.getByRole("button", { name: "WireGuard 配置" }));
  await user.click(screen.getByRole("button", { name: "导入文件" }));
  await user.type(screen.getByRole("textbox", { name: "名称" }), "Office");
  const content = "[Interface]\n";
  const file = Object.assign(new File([content], "wireguard.conf"), { text: async () => content });
  await user.upload(screen.getByLabelText("WireGuard 配置文件"), file);
  await user.click(screen.getByRole("button", { name: "导入配置" }));
  await waitFor(() => expect(saveRecord).toHaveBeenCalledWith("me/wireguard-clients", { id: "", name: "Office", content }, true));
});

it("uses the displayed revision after the owner confirms deletion", async () => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("matchMedia", () => ({ matches: false, addListener() {}, removeListener() {}, addEventListener() {}, removeEventListener() {} }));
  vi.mocked(list).mockResolvedValue([{ id: "office", name: "Office", revisionToken: "visible-revision" }]);
  vi.mocked(request).mockClear();
  const user = userEvent.setup();
  render(<QueryClientProvider client={new QueryClient()}><UIProviders><WireGuardClients /></UIProviders></QueryClientProvider>);
  await user.click(screen.getByRole("button", { name: "WireGuard 配置" }));
  await user.click(await screen.findByRole("button", { name: "删除 Office" }));
  expect(request).not.toHaveBeenCalled();
  await user.click(screen.getByRole("button", { name: "删除配置" }));
  await waitFor(() => expect(request).toHaveBeenCalledWith("/me/wireguard-clients/office", {
    method: "DELETE", headers: { "If-Match": "visible-revision" },
  }));
});
