// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { AppForm, useForm } from "@/ui-patterns/form";
import { UIProviders } from "@/ui-patterns/providers";
import { SearchField } from "@/ui-patterns/resource-toolbar";
import { TaskPage } from "@/ui-patterns/task-overlays";
import { ConnectionFields, normalizeConnection } from "./ConnectionFields";
import { ConnectorDialOptionsFields, type ConnectorDialOptions } from "./ConnectorDialOptionsFields";
import { DeploymentCopyDialog } from "./DeploymentCopyDialog";
import { PageBoundary } from "./PageBoundary";
import { TailscaleConnectorFields } from "./TailscaleConnectorFields";
import { redact } from "./model";
import type { Connection, ServerDeployment } from "./types";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  vi.resetModules();
});

describe("Round-4 frontend fixes", () => {
  it("normalizeConnection preserves finalMaskDraft on implicit and tcp transports and drops empty tcp transport", () => {
    const implicit = normalizeConnection({
      protocol: "vless",
      host: "example.com",
      port: 443,
      transport: { finalMaskDraft: '{"type":"salamander","password":"abc"}' } as unknown as Connection["transport"],
    });
    expect(implicit.transport).toEqual({
      type: "tcp",
      finalMask: { type: "salamander", password: "abc" },
    });

    const explicitTcp = normalizeConnection({
      protocol: "vless",
      host: "example.com",
      port: 443,
      transport: { type: "tcp", finalMaskDraft: '{"type":"header-http"}' } as unknown as Connection["transport"],
    });
    expect(explicitTcp.transport).toEqual({
      type: "tcp",
      finalMask: { type: "header-http" },
    });

    const cleared = normalizeConnection({
      protocol: "vless",
      host: "example.com",
      port: 443,
      transport: {
        type: "tcp",
        finalMask: { type: "salamander" },
        finalMaskDraft: "   ",
      } as unknown as Connection["transport"],
    });
    expect(cleared.transport).toBeUndefined();
  });

  it("redact masks YAML secret keys in block and inline mappings without corrupting non-secrets", () => {
    const yaml = [
      "proxies:",
      "  - name: Tokyo",
      "    password: secret-pass",
      "    uuid: 11111111-2222-3333-4444-555555555555",
      "    token: tok-999",
      "    private-key: wg-priv-1",
      "    private_key: wg-priv-2",
      "    short-id: abcd1234",
      "    short_id: efgh5678",
      "    username: alice",
      "    psk: psk-secret",
      "    auth-str: obfs-secret",
      "  - { name: Osaka, password: inline-pass, uuid: inline-uuid, psk: inline-psk }",
    ].join("\n");

    const redacted = redact(yaml);
    expect(redacted).toContain("name: Tokyo");
    expect(redacted).toContain("name: Osaka");
    for (const secret of [
      "secret-pass",
      "11111111-2222-3333-4444-555555555555",
      "tok-999",
      "wg-priv-1",
      "wg-priv-2",
      "abcd1234",
      "efgh5678",
      "alice",
      "psk-secret",
      "obfs-secret",
      "inline-pass",
      "inline-uuid",
      "inline-psk",
    ]) {
      expect(redacted).not.toContain(secret);
    }
    expect(redacted).toContain("{ name: Osaka, password: ••••••, uuid: ••••••, psk: ••••••}");
  });

  it("DeploymentCopyDialog handles tailscale connectors and skips default-fallback when fallbackListenerId is set", async () => {
    let submittedBody: unknown;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (_url: string, init?: RequestInit) => {
        submittedBody = init?.body ? JSON.parse(String(init.body)) : undefined;
        return new Response(JSON.stringify({ id: "dep-copy", name: "Copy" }), {
          status: 200,
          headers: { "content-type": "application/json" },
        });
      }),
    );

    const source = {
      id: "dep-1",
      name: "Edge",
      revisionToken: "rev-1",
      ir: {
        programs: [
          {
            instance: { id: "inst-1", hostId: "host-1", adapterId: "routeweaver/managed-sing-box" },
            listener: {
              id: "lis-1",
              name: "Ingress",
              connection: { protocol: "vless", host: "0.0.0.0", port: 443 },
              fallbackListenerId: "lis-2",
              fallbackHost: "127.0.0.1",
              fallbackPort: 8080,
            },
            connectors: [
              {
                id: "ts-1",
                connection: { protocol: "tailscale", host: "", port: 0 },
                tailscale: { hostname: "exit-node" },
              },
            ],
          },
        ],
      },
    } as unknown as ServerDeployment;

    const onCopied = vi.fn();
    const qc = new QueryClient({ defaultOptions: { mutations: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <UIProviders>
          <DeploymentCopyDialog
            source={source}
            hosts={[{ id: "host-1", name: "Host 1", address: "10.0.0.1" } as never]}
            onClose={() => {}}
            onCopied={onCopied}
          />
        </UIProviders>
      </QueryClientProvider>,
    );

    // default-fallback must not be rendered because fallbackListenerId is set
    expect(screen.queryByText("默认回落")).toBeNull();
    // Tailscale connector is rendered with its own fieldset, not host/port inputs
    expect(screen.getByText("Tailscale 连接器 ts-1")).toBeTruthy();

    // Select target host via native/combobox or trigger port + review
    await userEvent.click(screen.getByRole("combobox", { name: "目标服务器" }));
    await userEvent.click(await screen.findByRole("option", { name: /Host 1/ }));
    await userEvent.type(screen.getByLabelText("Ingress的新端口"), "8443");
    await userEvent.click(screen.getByRole("checkbox", { name: /已确认副本/ }));

    const submit = screen.getByRole("button", { name: "创建副本" });
    expect((submit as HTMLButtonElement).disabled).toBe(false);
    await userEvent.click(submit);

    await waitFor(() => expect(onCopied).toHaveBeenCalled());
    const payload = submittedBody as {
      target: {
        upstreams: Record<string, { connectors: Record<string, unknown>; defaultFallback?: unknown }>;
      };
    };
    expect(payload.target.upstreams["lis-1"].connectors["ts-1"]).toEqual({});
    expect(payload.target.upstreams["lis-1"].defaultFallback).toBeUndefined();
  });

  it("SubscriptionPageLoader surfaces PageLoadError resource recovery and invokes workspace reload", async () => {
    const consoleError = vi.spyOn(console, "error").mockImplementation(() => {});
    const reload = vi.fn();
    let attempt = 0;
    vi.doMock("./Subscriptions", () => {
      attempt += 1;
      return Promise.reject(new Error("transient chunk failure"));
    });

    const { UIProviders } = await import("@/ui-patterns/providers");
    const { PageBoundary } = await import("./PageBoundary");
    const { SubscriptionPageLoader } = await import("./SubscriptionPageLoader");

    render(
      <UIProviders>
        <PageBoundary reload={reload}>
          <SubscriptionPageLoader />
        </PageBoundary>
      </UIProviders>,
    );

    expect(await screen.findByText("页面资源未能加载")).toBeTruthy();
    expect(screen.queryByRole("button", { name: "重新打开页面" })).toBeNull();
    await userEvent.click(screen.getByRole("button", { name: "刷新工作空间" }));
    expect(reload).toHaveBeenCalledOnce();
    expect(attempt).toBe(1);
    consoleError.mockRestore();
  });

  it("SecurityModePicker disables 无 for masque and naive and shows MASQUE TLS error", async () => {
    function Harness({ protocol }: { protocol: Connection["protocol"] }) {
      const [form] = useForm<{ connection: Connection }>();
      return (
        <UIProviders>
          <AppForm
            form={form}
            initialValues={{
              connection: { protocol, host: "example.com", port: 443, tls: { enabled: false } },
            }}
          >
            <ConnectionFields prefix={["connection"]} />
            <button type="submit">提交</button>
          </AppForm>
        </UIProviders>
      );
    }

    const { rerender } = render(<Harness protocol="masque" />);
    const noneRadio = screen.getByRole("radio", { name: "无" });
    expect(noneRadio.hasAttribute("disabled") || noneRadio.getAttribute("data-disabled") !== null).toBe(true);

    await userEvent.click(screen.getByRole("button", { name: "提交" }));
    expect(await screen.findByText("MASQUE 必须启用 TLS")).toBeTruthy();

    rerender(<Harness protocol="naive" />);
    const naiveNoneRadio = screen.getByRole("radio", { name: "无" });
    expect(naiveNoneRadio.hasAttribute("disabled") || naiveNoneRadio.getAttribute("data-disabled") !== null).toBe(true);
  });

  it("preserves numeric 0 in ConnectorDialOptionsFields and TailscaleConnectorFields", () => {
    const onDialChange = vi.fn();
    function DialHarness() {
      const [val, setVal] = useState<ConnectorDialOptions>({
        connectTimeoutSeconds: 0,
        tcp: { keepAliveIdleSeconds: 0, keepAliveIntervalSeconds: 0 },
      });
      return (
        <UIProviders>
          <ConnectorDialOptionsFields
            value={val}
            onChange={(next) => {
              onDialChange(next);
              setVal(next);
            }}
          />
        </UIProviders>
      );
    }
    const { rerender } = render(<DialHarness />);
    const timeoutInput = screen.getByLabelText("连接超时（秒）") as HTMLInputElement;
    const idleInput = screen.getByLabelText("TCP Keepalive 空闲时间（秒）") as HTMLInputElement;
    const intervalInput = screen.getByLabelText("TCP Keepalive 探测间隔（秒）") as HTMLInputElement;
    expect(timeoutInput.value).toBe("0");
    expect(idleInput.value).toBe("0");
    expect(intervalInput.value).toBe("0");

    fireEvent.change(timeoutInput, { target: { value: "" } });
    expect(onDialChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ connectTimeoutSeconds: undefined }),
    );
    fireEvent.change(timeoutInput, { target: { value: "0" } });
    expect(onDialChange).toHaveBeenLastCalledWith(
      expect.objectContaining({ connectTimeoutSeconds: 0 }),
    );

    const onSubmit = vi.fn();
    rerender(
      <UIProviders>
        <TailscaleConnectorFields
          initial={{ listenPort: 0, relayServerPort: 0, systemInterfaceMtu: 0 }}
          initialDial={{}}
          dnsResolvers={[]}
          formId="ts-form"
          onChange={() => {}}
          onSubmit={onSubmit}
        />
      </UIProviders>,
    );
    const listenPort = screen.getByLabelText("监听端口") as HTMLInputElement;
    expect(listenPort.value).toBe("0");
    fireEvent.change(listenPort, { target: { value: "" } });
    expect(listenPort.value).toBe("");
    fireEvent.change(listenPort, { target: { value: "0" } });
    expect(listenPort.value).toBe("0");
  });

  it("Tabs forwards orientation to Radix Root", () => {
    render(
      <Tabs defaultValue="a" orientation="vertical">
        <TabsList>
          <TabsTrigger value="a">A</TabsTrigger>
          <TabsTrigger value="b">B</TabsTrigger>
        </TabsList>
        <TabsContent value="a">Panel A</TabsContent>
        <TabsContent value="b">Panel B</TabsContent>
      </Tabs>,
    );
    const root = document.querySelector('[data-slot="tabs"]');
    const list = screen.getByRole("tablist");
    expect(root?.getAttribute("data-orientation")).toBe("vertical");
    expect(list.getAttribute("aria-orientation")).toBe("vertical");
  });

  it("TaskPage focuses first visible body control, memoizes contentRef, and honors onCloseAutoFocus", async () => {
    const contentRefSpy = vi.fn();
    const onCloseAutoFocus = vi.fn((event: Event) => {
      event.preventDefault();
    });

    function Harness() {
      const [open, setOpen] = useState(false);
      const [tick, setTick] = useState(0);
      return (
        <div>
          <button type="button" onClick={() => setOpen(true)}>
            打开页面
          </button>
          <button type="button" onClick={() => setTick((t) => t + 1)}>
            重绘 {tick}
          </button>
          <TaskPage
            open={open}
            onOpenChange={setOpen}
            title="测试任务页"
            contentRef={contentRefSpy}
            onCloseAutoFocus={onCloseAutoFocus}
          >
            <button type="submit" hidden tabIndex={-1} aria-hidden="true">
              隐藏提交
            </button>
            <input aria-label="可见输入框" />
            <button type="button" onClick={() => setOpen(false)}>
              关闭
            </button>
          </TaskPage>
        </div>
      );
    }

    const rectSpy = vi
      .spyOn(HTMLElement.prototype, "getBoundingClientRect")
      .mockImplementation(function (this: HTMLElement) {
        if (this.hasAttribute("hidden")) {
          return { x: 0, y: 0, width: 0, height: 0, top: 0, left: 0, right: 0, bottom: 0, toJSON() {} };
        }
        return { x: 0, y: 0, width: 120, height: 32, top: 0, left: 0, right: 120, bottom: 32, toJSON() {} };
      });

    render(<Harness />);
    const opener = screen.getByRole("button", { name: "打开页面" });
    opener.focus();
    await userEvent.click(opener);

    const visibleInput = screen.getByLabelText("可见输入框");
    expect(document.activeElement).toBe(visibleInput);

    // Re-render parent without changing contentRef: memoized ref callback should not re-fire
    const callsAfterOpen = contentRefSpy.mock.calls.length;
    fireEvent.click(screen.getByRole("button", { name: /重绘/ }));
    expect(contentRefSpy.mock.calls.length).toBe(callsAfterOpen);

    // Close and verify onCloseAutoFocus prevented restoring focus to opener
    await userEvent.click(screen.getByRole("button", { name: "关闭" }));
    await waitFor(() => expect(onCloseAutoFocus).toHaveBeenCalledTimes(1));
    expect(document.activeElement).not.toBe(opener);

    rectSpy.mockRestore();
  });

  it("SearchField memoizes useImperativeHandle ref across value updates", () => {
    const refSpy = vi.fn();
    function Harness() {
      const [value, setValue] = useState("");
      return <SearchField ref={refSpy} aria-label="搜索" value={value} onValueChange={setValue} />;
    }
    render(<Harness />);
    const initialCalls = refSpy.mock.calls.length;
    fireEvent.change(screen.getByLabelText("搜索"), { target: { value: "abc" } });
    expect(refSpy.mock.calls.length).toBe(initialCalls);
  });

  it("OverviewPage does not issue an unused /me/profiles request", async () => {
    vi.doMock("./OverviewActions", () => ({ OverviewActions: () => null }));
    const { OverviewPage: IsolatedOverviewPage } = await import("./OverviewPage");
    const requestedUrls: string[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const url = String(input);
        requestedUrls.push(url);
        return new Response(JSON.stringify({}), {
          status: 200,
          headers: { "content-type": "application/json" },
        });
      }),
    );

    const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={qc}>
        <UIProviders>
          <IsolatedOverviewPage />
        </UIProviders>
      </QueryClientProvider>,
    );

    await waitFor(() => expect(requestedUrls.some((u) => u.includes("/me/overview"))).toBe(true));
    expect(requestedUrls.some((u) => u.includes("/me/profiles"))).toBe(false);
  });
});
