// @vitest-environment jsdom
import { afterEach, beforeEach, expect, it, vi } from "vitest";
import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
  within,
} from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { ConfirmationProvider } from "./ui-patterns/confirmations";
import { UIProviders } from "./ui-patterns/providers";
import { InventoryEditor, type InventoryEditTask } from "./InventoryEditor";
import { NativeOverrideEditor } from "./NativeOverride";
import type { CoreInstance, Infrastructure, NativeClientOverride } from "./types";

const clients: QueryClient[] = [];

beforeEach(() => {
  vi.stubGlobal(
    "ResizeObserver",
    class {
      observe() {}
      unobserve() {}
      disconnect() {}
    },
  );
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addListener() {},
    removeListener() {},
    addEventListener() {},
    removeEventListener() {},
  }));
  Element.prototype.scrollIntoView = vi.fn();
});

afterEach(() => {
  cleanup();
  clients.splice(0).forEach((client) => client.clear());
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

function baseInfrastructure(): Infrastructure {
  return {
    hosts: [{ id: "h1", name: "Edge Host", address: "edge.example" }],
    instances: [
      {
        id: "core-msb",
        name: "Managed SB",
        hostId: "h1",
        adapterId: "routeweaver/managed-sing-box",
        version: "1.14.4-rw1",
      },
    ],
    endpoints: [],
    links: [],
    deployments: [],
  };
}

function mountInventory(entity: InventoryEditTask, infrastructure = baseInfrastructure()) {
  const calls: { method: string; url: string; body?: unknown }[] = [];
  vi.stubGlobal(
    "fetch",
    vi.fn(async (url, init) => {
      const target = String(url);
      const method = init?.method || "GET";
      const parsedBody = init?.body ? JSON.parse(String(init.body)) : undefined;
      calls.push({ method, url: target, body: parsedBody });
      if (target === "/api/core-instances/core-sb-redacted/reveal") {
        return new Response(
          JSON.stringify({
            nativeOverride: {
              schemaVersion: "1",
              ruleMode: "prepend",
              redacted: false,
              content: '{"route":{"rules":[{"domain":["revealed.example"],"action":"reject"}]}}',
            },
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      if (["POST", "PUT"].includes(method)) {
        return new Response(JSON.stringify(parsedBody), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response(JSON.stringify({}), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }),
  );
  const client = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  clients.push(client);
  render(
    <QueryClientProvider client={client}>
      <UIProviders>
        <ConfirmationProvider>
          <InventoryEditor
            entity={entity}
            inventory={infrastructure}
            onClose={vi.fn()}
            onHostCreated={vi.fn()}
            onCoreCreated={vi.fn()}
            onEndpointSaved={vi.fn()}
          />
        </ConfirmationProvider>
      </UIProviders>
    </QueryClientProvider>,
  );
  return calls;
}

it("creates a managed sing-box core instance with schema-checked native JSON override", async () => {
  const user = userEvent.setup();
  const calls = mountInventory({
    kind: "core-instances",
    id: "core-msb-new",
    hostId: "h1",
    value: null,
  });

  const dialog = await screen.findByRole("dialog");
  await user.click(within(dialog).getByLabelText("核心家族"));
  await user.click(await screen.findByRole("option", { name: "受管 sing-box" }));

  await waitFor(() => {
    expect(within(dialog).getByLabelText("核心版本").textContent).toContain("1.14.4-rw1");
  });

  const jsonInput = within(dialog).getByLabelText("原生 JSON 扩展配置");
  fireEvent.change(jsonInput, {
    target: { value: '{"route":{"rules":[{"domain":["corp.example"],"action":"reject"}]}}' },
  });

  await user.click(within(dialog).getByRole("button", { name: "保存" }));

  await waitFor(() => {
    const save = calls.find((c) => c.method === "POST" && c.url === "/api/core-instances");
    expect(save).toBeTruthy();
    expect(save?.body).toMatchObject({
      id: "core-msb-new",
      adapterId: "routeweaver/managed-sing-box",
      version: "1.14.4-rw1",
      nativeOverride: {
        schemaVersion: "1",
        ruleMode: "prepend",
        content: '{"route":{"rules":[{"domain":["corp.example"],"action":"reject"}]}}',
      },
    });
  });
});

it("preserves redacted server native override on ruleMode change and reveals content on demand", async () => {
  const user = userEvent.setup();
  const existing: CoreInstance = {
    id: "core-sb-redacted",
    name: "Redacted SB",
    hostId: "h1",
    adapterId: "routeweaver/managed-sing-box",
    version: "1.14.4-rw1",
    nativeOverride: {
      schemaVersion: "1",
      ruleMode: "prepend",
      redacted: true,
      content: "",
    },
  };
  const calls = mountInventory({
    kind: "core-instances",
    id: existing.id,
    hostId: "h1",
    value: existing,
  });

  const dialog = await screen.findByRole("dialog");
  expect(await within(dialog).findByText("已保存的原生扩展内容已隐藏")).toBeTruthy();
  expect(within(dialog).queryByLabelText("原生 JSON 扩展配置")).toBeNull();

  // Updating ruleMode without revealing preserves redacted: true so backend keeps stored content.
  await user.click(within(dialog).getByLabelText("原生规则合并方式"));
  await user.click(await screen.findByRole("option", { name: "追加到托管规则之后" }));
  await user.click(within(dialog).getByRole("button", { name: "保存" }));

  await waitFor(() => {
    const put = calls.find((c) => c.method === "PUT" && c.url === "/api/core-instances/core-sb-redacted");
    expect(put?.body).toMatchObject({
      nativeOverride: {
        schemaVersion: "1",
        ruleMode: "append",
        redacted: true,
        content: "",
      },
    });
  });

  // Explicit reveal loads full stored JSON into the editor for editing.
  await user.click(within(dialog).getByRole("button", { name: "显示并编辑原生配置" }));
  const revealedArea = (await within(dialog).findByLabelText("原生 JSON 扩展配置")) as HTMLTextAreaElement;
  expect(revealedArea.value).toContain("revealed.example");
  expect(calls.some((c) => c.method === "GET" && c.url === "/api/core-instances/core-sb-redacted/reveal")).toBe(true);
});

it("enforces managed sing-box endpoint protocol and ingress transport boundaries", async () => {
  const user = userEvent.setup();
  mountInventory({
    kind: "managed-endpoints",
    id: "ep-msb",
    hostId: "h1",
    instanceId: "core-msb",
    value: null,
  });

  const dialog = await screen.findByRole("dialog");
  await user.click(within(dialog).getByLabelText("协议"));
  expect(await screen.findByRole("option", { name: "Hysteria2" })).toBeTruthy();
  expect(screen.getByRole("option", { name: "TUIC v5" })).toBeTruthy();
  expect(screen.getByRole("option", { name: "AnyTLS" })).toBeTruthy();
  expect(screen.getByRole("option", { name: "Hysteria v1" })).toBeTruthy();
  expect(screen.getByRole("option", { name: "Snell" })).toBeTruthy();
  expect(screen.getByRole("option", { name: "Shadowsocks" })).toBeTruthy();
  expect(screen.queryByRole("option", { name: "Naive" })).toBeNull();

  await user.click(screen.getByRole("option", { name: "VLESS" }));
  await user.click(within(dialog).getByLabelText("传输方式"));
  expect((await screen.findByRole("option", { name: "WebSocket" })).getAttribute("aria-disabled")).toBe("false");
  expect(screen.getByRole("option", { name: "gRPC" }).getAttribute("aria-disabled")).toBe("true");
  expect(screen.getByRole("option", { name: "HTTP 传输" }).getAttribute("aria-disabled")).toBe("true");
});

it("preserves v1 default and supports v2 full native mode on sing-box client override", async () => {
  const user = userEvent.setup();
  const seen: (NativeClientOverride | undefined)[] = [];
  function Wrapper() {
    const [val, setVal] = useState<NativeClientOverride | undefined>(undefined);
    return (
      <NativeOverrideEditor
        value={val}
        target={{ adapterId: "sing-box", version: "1.14.4" }}
        onChange={(next) => {
          seen.push(next);
          setVal(next);
        }}
        useFullMode={vi.fn()}
      />
    );
  }
  render(
    <UIProviders>
      <ConfirmationProvider>
        <Wrapper />
      </ConfirmationProvider>
    </UIProviders>,
  );

  await user.click(screen.getByRole("button", { name: "添加原生覆盖" }));
  expect(seen.at(-1)?.schemaVersion).toBe("1");

  await user.click(screen.getByLabelText("原生扩展模式"));
  await user.click(await screen.findByRole("option", { name: "完整原生扩展（v2）" }));
  expect(seen.at(-1)?.schemaVersion).toBe("2");
  expect(screen.getByText(/完整原生扩展（v2）按上游 sing-box JSON Schema 校验/)).toBeTruthy();
});
