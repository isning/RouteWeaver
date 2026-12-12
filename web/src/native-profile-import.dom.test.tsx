// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { UIProviders } from "./ui-patterns/providers";
import { NativeProfileImportDialog } from "./NativeProfileImportDialog";
import { request } from "./api";
import type { Profile } from "./types";

vi.mock("./api", () => ({ request: vi.fn() }));

const profile = {
  id: "mihomo-imported",
  name: "Imported",
  target: { adapterId: "mihomo", version: "1.19.32" },
  mode: "full",
  ir: {
    schemaVersion: "1.0",
    id: "mihomo-imported",
    name: "Imported",
    ownerId: "owner",
    revision: "imported",
    endpoints: [],
    groups: [],
    rules: [],
    resources: [],
    defaultAction: { kind: "direct" },
    runtime: { sniff: false },
  },
} as Profile;

beforeEach(() => {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: vi.fn(() => ({
      matches: false,
      media: "",
      onchange: null,
      addListener: vi.fn(),
      removeListener: vi.fn(),
      addEventListener: vi.fn(),
      removeEventListener: vi.fn(),
      dispatchEvent: vi.fn(),
    })),
  });
});
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

function mount(onImported = vi.fn(), format: "mihomo" | "sing-box" | "xray" = "mihomo") {
  render(
    <UIProviders>
      <NativeProfileImportDialog open format={format} onOpenChange={vi.fn()} onImported={onImported} />
    </UIProviders>,
  );
  return onImported;
}

it("previews the structured profile and omitted sections before opening the editor", async () => {
  const user = userEvent.setup();
  const onImported = mount();
  vi.mocked(request).mockResolvedValue({
    profile,
    warnings: [{ message: "部分核心设置未导入到分流配置。", sections: ["DNS"] }],
  });
  await user.type(screen.getByLabelText("配置名称"), "Imported");
  fireEvent.change(screen.getByLabelText("或粘贴配置内容"), { target: { value: "proxies: []\nproxy-groups: []\nrules: []" } });
  await user.click(screen.getByRole("button", { name: "检查配置" }));
  await screen.findByText("未导入：DNS");
  expect(request).toHaveBeenCalledWith("/me/profiles/import/mihomo", expect.objectContaining({ method: "POST" }));
  await user.click(screen.getByRole("button", { name: "在编辑器中查看" }));
  expect(onImported).toHaveBeenCalledWith(profile);
});

it("keeps the pasted source visible when import validation rejects it", async () => {
  const user = userEvent.setup();
  mount();
  vi.mocked(request).mockRejectedValue(new Error("规则 1 使用了无法转换的规则类型"));
  const content = "proxies: []\nproxy-groups: []\nrules:\n  - RULE-SET,private,DIRECT";
  await user.type(screen.getByLabelText("配置名称"), "Rejected");
  fireEvent.change(screen.getByLabelText("或粘贴配置内容"), { target: { value: content } });
  await user.click(screen.getByRole("button", { name: "检查配置" }));
  await screen.findByText("规则 1 使用了无法转换的规则类型");
  expect((screen.getByLabelText("或粘贴配置内容") as HTMLTextAreaElement).value).toBe(content);
});

it("maps referenced Mihomo rule sets to account-owned accepted files before preview", async () => {
  const user = userEvent.setup();
  mount();
  vi.mocked(request)
    .mockResolvedValueOnce({
      warnings: [],
      resourceRequirements: [{
        name: "private", type: "file", behavior: "domain", format: "mihomo-text",
        available: [{ id: "owned-rules", name: "Private rules" }],
      }],
    })
    .mockResolvedValueOnce({ profile, warnings: [] });
  await user.type(screen.getByLabelText("配置名称"), "Imported");
  fireEvent.change(screen.getByLabelText("或粘贴配置内容"), {
    target: { value: "proxies: []\nproxy-groups: []\nrules:\n  - RULE-SET,private,DIRECT" },
  });
  await user.click(screen.getByRole("button", { name: "检查配置" }));
  await screen.findByText("为规则集选择规则资源");
  await user.click(screen.getByRole("combobox", { name: "规则集 private" }));
  await user.click(await screen.findByRole("option", { name: "Private rules" }));
  await user.click(screen.getByRole("button", { name: "继续导入" }));
  await screen.findByText("配置检查通过");
  const lastCall = vi.mocked(request).mock.calls.at(-1);
  expect(lastCall?.[1]).toEqual(expect.objectContaining({
    body: expect.stringContaining('"resources":{"private":"owned-rules"}'),
  }));
});

it("maps sing-box rule sets without showing a Mihomo behavior field", async () => {
  const user = userEvent.setup();
  mount(vi.fn(), "sing-box");
  vi.mocked(request)
    .mockResolvedValueOnce({
      warnings: [],
      resourceRequirements: [{
        name: "private", type: "local", format: "sing-box-source", path: "rules/private.json",
        available: [{ id: "owned-rules", name: "Private rules" }],
      }],
    })
    .mockResolvedValueOnce({ profile, warnings: [] });
  await user.type(screen.getByLabelText("配置名称"), "Imported");
  fireEvent.change(screen.getByLabelText("或粘贴配置内容"), {
    target: { value: '{"outbounds":[],"route":{"rules":[{"rule_set":"private","outbound":"direct"}]}}' },
  });
  await user.click(screen.getByRole("button", { name: "检查配置" }));
  await screen.findByText("为规则集选择规则资源");
  expect(screen.getByText("sing-box-source")).toBeTruthy();
  expect(screen.queryByText(/undefined|· $/)).toBeNull();
  await user.click(screen.getByRole("combobox", { name: "规则集 private" }));
  await user.click(await screen.findByRole("option", { name: "Private rules" }));
  await user.click(screen.getByRole("button", { name: "继续导入" }));
  await screen.findByText("配置检查通过");
  const lastCall = vi.mocked(request).mock.calls.at(-1);
  expect(lastCall?.[1]).toEqual(expect.objectContaining({
    body: expect.stringContaining('"resources":{"private":"owned-rules"}'),
  }));
});

it("previews a sing-box profile through the matching import endpoint", async () => {
  const user = userEvent.setup();
  mount(vi.fn(), "sing-box");
  vi.mocked(request).mockResolvedValue({ profile, warnings: [] });
  await user.type(screen.getByLabelText("配置名称"), "Imported");
  fireEvent.change(screen.getByLabelText("或粘贴配置内容"), { target: { value: '{"outbounds":[]}' } });
  await user.click(screen.getByRole("button", { name: "检查配置" }));
  await screen.findByText("配置检查通过");
  expect(screen.getByRole("heading", { name: "导入 sing-box 配置" })).toBeTruthy();
  expect(request).toHaveBeenCalledWith("/me/profiles/import/sing-box", expect.objectContaining({ method: "POST" }));
});

it("previews an Xray profile through the matching import endpoint", async () => {
  const user = userEvent.setup();
  mount(vi.fn(), "xray");
  vi.mocked(request).mockResolvedValue({ profile, warnings: [] });
  await user.type(screen.getByLabelText("配置名称"), "Imported");
  fireEvent.change(screen.getByLabelText("或粘贴配置内容"), { target: { value: '{"outbounds":[]}' } });
  await user.click(screen.getByRole("button", { name: "检查配置" }));
  await screen.findByText("配置检查通过");
  expect(screen.getByRole("heading", { name: "导入 Xray 配置" })).toBeTruthy();
  expect(request).toHaveBeenCalledWith("/me/profiles/import/xray", expect.objectContaining({ method: "POST" }));
});

