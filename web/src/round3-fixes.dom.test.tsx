// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { useState } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { Input } from "@/components/ui/input";
import { CommaSeparatedInput } from "@/ui-patterns/comma-separated-input";
import { AppField, AppForm } from "@/ui-patterns/form";
import { TaskPage } from "@/ui-patterns/task-overlays";
import { UIProviders } from "@/ui-patterns/providers";
import {
  APIError,
  downloadAuthenticatedFile,
  installSessionTransport,
  setToken,
} from "./api";
import { OpenVPNConnectorFields } from "./OpenVPNConnectorFields";
import { RuntimeEditor } from "./ProfileRuntimeEditor";
import { removeServerConnector, serverConnectorReferences } from "./server-connector-collection";
import { WireGuardClients } from "./WireGuardClients";
import type { ProfileIR, ServerProgram } from "./types";

afterEach(() => {
  cleanup();
  setToken("");
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
});

describe("Round-3 frontend fixes", () => {
  it("aborts downloadAuthenticatedFile before creating an object URL when the session changes mid-flight", async () => {
    let releaseBlob!: (blob: Blob) => void;
    vi.stubGlobal(
      "fetch",
      vi.fn(async () => ({
        ok: true,
        status: 200,
        headers: new Headers({ "content-disposition": 'attachment; filename="wg.conf"' }),
        blob: () => new Promise<Blob>((resolve) => { releaseBlob = resolve; }),
      })),
    );
    const createObjectURL = vi.fn(() => "blob:synthetic");
    vi.stubGlobal("URL", { ...URL, createObjectURL, revokeObjectURL: vi.fn() });

    const uninstall = installSessionTransport({
      beforeRequest: () => ({
        beforeSend: () => {},
        waitForResponse: async () => {},
      }),
      failed: () => {},
    });
    try {
      const pending = downloadAuthenticatedFile("/me/wg/1/download", "wireguard.conf");
      await vi.waitFor(() => expect(releaseBlob).toBeTypeOf("function"));
      setToken("rotated-token");
      releaseBlob(new Blob(["[Interface]"]));
      await expect(pending).rejects.toBeInstanceOf(APIError);
      expect(createObjectURL).not.toHaveBeenCalled();
    } finally {
      uninstall();
    }
  });

  it("clears optional DNS server port and numeric error when emptied in RuntimeEditor", async () => {
    function Harness() {
      const [ir, setIR] = useState<Pick<ProfileIR, "runtime">>({
        runtime: {
          mixedPort: 7890,
          dns: {
            servers: [{ id: "dns1", type: "tls", address: "1.1.1.1", port: 853 }],
            final: "dns1",
          },
        },
      });
      const [errors, setErrors] = useState<Record<string, boolean>>({});
      return (
        <UIProviders>
          <RuntimeEditor
            value={ir}
            targetAdapterID="sing-box"
            onChange={setIR}
            onRepairDNS={() => {}}
            numericIDPrefix="test-"
            numericResetKey={0}
            numericErrors={errors}
            onNumericEdit={(key, raw, optional = false) => {
              setErrors((prev) => ({
                ...prev,
                [key]: optional && raw.trim() === "" ? false : !/^\d+$/.test(raw),
              }));
            }}
          />
          <output data-testid="port">{String(ir.runtime.dns?.servers[0]?.port)}</output>
          <output data-testid="invalid">{String(!!errors["dns-dns1"])}</output>
        </UIProviders>
      );
    }

    render(<Harness />);
    const input = screen.getByLabelText("DNS 端口 1");
    await userEvent.clear(input);
    expect(screen.getByTestId("port").textContent).toBe("undefined");
    expect(screen.getByTestId("invalid").textContent).toBe("false");
  });

  it("preserves delimiters while typing in CommaSeparatedInput and syncs external array updates", async () => {
    function Harness() {
      const [values, setValues] = useState<string[]>(["h2"]);
      return (
        <div>
          <CommaSeparatedInput
            aria-label="ALPN"
            value={values}
            onValuesChange={setValues}
          />
          <button type="button" onClick={() => setValues(["h3"])}>reset</button>
          <output data-testid="values">{JSON.stringify(values)}</output>
        </div>
      );
    }

    render(<Harness />);
    const input = screen.getByLabelText("ALPN") as HTMLInputElement;
    await userEvent.type(input, ", http/1.1");
    expect(input.value).toBe("h2, http/1.1");
    expect(screen.getByTestId("values").textContent).toBe(JSON.stringify(["h2", "http/1.1"]));

    await userEvent.type(input, ", ");
    expect(input.value).toBe("h2, http/1.1, ");
    fireEvent.blur(input);
    expect(input.value).toBe("h2, http/1.1");

    await userEvent.click(screen.getByRole("button", { name: "reset" }));
    expect(input.value).toBe("h3");
  });

  it("recognizes aligned condition ops, connection/TLS/transport fields, and resource keys in removeServerConnector", () => {
    const program: ServerProgram = {
      instance: { id: "core", hostId: "host", adapterId: "routeweaver/managed-sing-box", version: "1.14.4-rw1" },
      listener: {
        id: "entry",
        name: "Entry",
        instanceId: "core",
        authentication: "principals",
        connection: {
          host: "0.0.0.0",
          port: 443,
          protocol: "vless",
          tls: { enabled: true, echConfig: "synthetic-ech", fragment: true, fragmentFallbackDelay: "100ms" },
          transport: { type: "grpc", serviceName: "svc", grpcKeepalive: { idleSeconds: 30 } },
        },
      },
      egress: [],
      rules: [
        { id: "r1", match: { op: "domain-keyword", value: "example" }, action: { kind: "direct" } },
        { id: "r2", match: { op: "ip-version", value: "4" }, action: { kind: "direct" } },
      ],
      resources: [
        {
          id: "res1",
          revision: "rev1",
          digest: `sha256:${"a".repeat(64)}`,
          format: "srs",
          location: "remote",
          url: "https://example.com/rules.srs",
          updatePolicy: "follow",
          intervalSeconds: 3600,
          downloadVia: { kind: "direct" },
          downloadHTTP: { engine: "go" },
          variants: [{ format: "srs", url: "https://example.com/rules.srs" }],
        },
      ],
      defaultAction: { kind: "direct" },
      connectors: [
        {
          id: "hy2",
          connection: {
            protocol: "hysteria2",
            host: "hy2.example",
            port: 443,
            password: "synthetic-password",
            hysteria2: { upMbps: 50, downMbps: 100 },
            multiplex: { enabled: true },
          },
        },
      ],
    };

    const removed = removeServerConnector(program, "1.0", "hy2");
    expect(removed.error).toBeUndefined();
    expect(removed.program?.connectors).toEqual([]);

    const referencedProgram: ServerProgram = {
      ...program,
      resources: [{ ...program.resources[0], downloadVia: { kind: "forward", ref: "hy2" } }],
    };
    expect(serverConnectorReferences(referencedProgram, "hy2")).toEqual(["规则资源 1"]);
    expect(removeServerConnector(referencedProgram, "1.0", "hy2").error).toBeTruthy();
  });

  it("surfaces config download errors in WireGuardClientDialog list view", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string) => {
        if (url === "/api/me/wireguard-clients") {
          return new Response(JSON.stringify([{ id: "wg1", name: "Laptop", revisionToken: "rev1" }]), {
            status: 200,
            headers: { "Content-Type": "application/json" },
          });
        }
        return new Response(JSON.stringify({ message: "下载失败：文件不可用" }), {
          status: 500,
          headers: { "Content-Type": "application/json" },
        });
      }),
    );
    const client = new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
    render(
      <QueryClientProvider client={client}>
        <UIProviders>
          <WireGuardClients />
        </UIProviders>
      </QueryClientProvider>,
    );
    await userEvent.click(screen.getByRole("button", { name: "WireGuard 配置" }));
    const downloadButton = await screen.findByRole("button", { name: "下载 Laptop" });
    await userEvent.click(downloadButton);
    expect((await screen.findByRole("alert")).textContent).toContain("下载失败：文件不可用");
  });

  it("ignores Escape during IME composition in TaskPage", () => {
    const onOpenChange = vi.fn();
    render(
      <UIProviders>
        <TaskPage open title="编辑任务" onOpenChange={onOpenChange}>
          <input aria-label="标题" />
        </TaskPage>
      </UIProviders>,
    );

    const composingEvent = new KeyboardEvent("keydown", { key: "Escape", isComposing: true, bubbles: true });
    document.dispatchEvent(composingEvent);
    expect(onOpenChange).not.toHaveBeenCalled();

    const imeKeyCodeEvent = new KeyboardEvent("keydown", { key: "Escape", bubbles: true });
    Object.defineProperty(imeKeyCodeEvent, "keyCode", { value: 229 });
    document.dispatchEvent(imeKeyCodeEvent);
    expect(onOpenChange).not.toHaveBeenCalled();

    document.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("calls onChange when OpenVPNConnectorFields updates advanced options via patchOption", async () => {
    const onChange = vi.fn();
    render(
      <UIProviders>
        <OpenVPNConnectorFields
          initialConnection={{ protocol: "openvpn", host: "vpn.example", port: 1194 }}
          initialOptions={{ mode: "tls", network: "udp" }}
          formId="ovpn-test"
          onChange={onChange}
          onSubmit={() => {}}
        />
      </UIProviders>,
    );
    const switchEl = screen.getByRole("switch", { name: "使用系统网络栈" });
    await userEvent.click(switchEl);
    expect(onChange).toHaveBeenCalled();
  });

  it("omits generated aria-labelledby and aria-describedby on AppField when noStyle is true", () => {
    render(
      <AppForm>
        <AppField name="plain" label="Hidden Label" description="Hidden Desc" noStyle>
          <Input aria-label="Plain Input" />
        </AppField>
        <AppField name="styled" label="Visible Label" description="Visible Desc">
          <Input />
        </AppField>
      </AppForm>,
    );
    const plain = screen.getByLabelText("Plain Input");
    expect(plain.getAttribute("aria-labelledby")).toBeNull();
    expect(plain.getAttribute("aria-describedby")).toBeNull();

    const styled = screen.getByLabelText("Visible Label");
    expect(styled.getAttribute("aria-labelledby")).toMatch(/-label$/);
    expect(styled.getAttribute("aria-describedby")).toMatch(/-description$/);
  });
});
