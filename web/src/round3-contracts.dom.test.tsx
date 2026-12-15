// @vitest-environment jsdom
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { UIProviders } from "./ui-patterns/providers";
import { ChoiceSelect } from "./ui-patterns/choice-select";
import { NativeProfileImportDialog } from "./NativeProfileImportDialog";
import { ServerConnectorConnectionDialog } from "./ServerConnectorConnectionDialog";
import {
  connectorAddReason,
  removeServerConnector,
  serverConnectorReferences,
} from "./server-connector-collection";
import { canEditLegacyPath, refreshDraftCoreSettings } from "./infrastructure-model";
import { readOrderedServerPath } from "./server-path-model";
import { planListenerRefresh } from "./server-listener-refresh";
import { hasUnsavedChanges } from "./navigation";
import type { Infrastructure, ServerDeployment, ServerProgram } from "./types";

beforeEach(() => {
  Object.defineProperty(window, "matchMedia", {
    configurable: true,
    value: () => ({
      matches: false,
      addListener: () => {},
      removeListener: () => {},
      addEventListener: () => {},
      removeEventListener: () => {},
      dispatchEvent: () => false,
    }),
  });
});

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const baseInventory = (): Infrastructure => ({
  hosts: [{ id: "h1", name: "Host 1", address: "198.51.100.1" }],
  instances: [
    {
      id: "c1",
      name: "Core 1",
      hostId: "h1",
      adapterId: "routeweaver/managed-xray",
      version: "26.10.31-rw1",
    },
  ],
  endpoints: [
    {
      id: "e1",
      name: "Entry 1",
      instanceId: "c1",
      authentication: "principals",
      connection: { protocol: "vless", host: "0.0.0.0", port: 443 },
    },
  ],
  links: [],
  deployments: [],
});

const baseProgram = (): ServerProgram => {
  const inv = baseInventory();
  return {
    instance: inv.instances[0],
    listener: inv.endpoints[0],
    egress: [],
    defaultAction: { kind: "direct" },
    rules: [],
    resources: [],
    connectors: [
      {
        id: "hk-1",
        name: "HK 1",
        connection: { protocol: "socks", host: "198.51.100.10", port: 1080 },
      },
      {
        id: "hk-2",
        name: "HK 2",
        connection: { protocol: "socks", host: "198.51.100.11", port: 1080 },
      },
    ],
  };
};

describe("Round 3 frontend contracts (#16–#24)", () => {
  it("ChoiceSelect treats empty string without matching option as unset while preserving explicit empty-string option (#19)", async () => {
    const user = userEvent.setup();
    const { rerender } = render(
      <UIProviders>
        <ChoiceSelect
          aria-label="测试下拉"
          clearable
          searchable={false}
          placeholder="核心默认"
          value=""
          options={[{ value: "a", label: "选项 A" }]}
        />
      </UIProviders>,
    );
    const trigger = screen.getByRole("combobox", { name: "测试下拉" });
    expect(trigger.textContent).toContain("核心默认");
    await user.click(trigger);
    expect(screen.queryByText("清除选择")).toBeNull();

    rerender(
      <UIProviders>
        <ChoiceSelect
          aria-label="测试下拉"
          clearable
          searchable={false}
          placeholder="核心默认"
          value=""
          options={[
            { value: "", label: "显式空选项" },
            { value: "a", label: "选项 A" },
          ]}
        />
      </UIProviders>,
    );
    expect(screen.getByRole("combobox", { name: "测试下拉" }).textContent).toContain(
      "显式空选项",
    );
  });

  it("NativeProfileImportDialog registers unsaved changes when dirty and prompts before discarding (#20)", async () => {
    const user = userEvent.setup();
    const onOpenChange = vi.fn();
    render(
      <UIProviders>
        <NativeProfileImportDialog
          open
          onOpenChange={onOpenChange}
          onImported={vi.fn()}
          format="mihomo"
        />
      </UIProviders>,
    );
    expect(hasUnsavedChanges()).toBe(false);
    await user.type(screen.getByLabelText("配置名称"), "测试导入配置");
    expect(hasUnsavedChanges()).toBe(true);

    await user.click(screen.getByRole("button", { name: "取消" }));
    expect(onOpenChange).not.toHaveBeenCalled();
    expect(await screen.findByText("放弃导入内容？")).toBeTruthy();

    await user.click(screen.getByRole("button", { name: "放弃导入" }));
    expect(onOpenChange).toHaveBeenCalledWith(false);
  });

  it("supports balancers across connectorAddReason, serverConnectorReferences, removeServerConnector, and legacy-path classification (#21, #22)", () => {
    const inv = baseInventory();
    const prog: ServerProgram = {
      ...baseProgram(),
      defaultAction: { kind: "balancer", ref: "bal-1" },
      balancers: [
        {
          id: "bal-1",
          name: "自动选择",
          kind: "url-test",
          connectorIds: ["hk-1"],
          fallbackId: "hk-2",
        },
      ],
    };

    expect(connectorAddReason(prog, "1.0")).toBeUndefined();
    expect(serverConnectorReferences(prog, "hk-1")).toEqual(["健康检查组 自动选择"]);
    expect(serverConnectorReferences(prog, "hk-2")).toEqual(["健康检查组 自动选择"]);
    expect(removeServerConnector(prog, "1.0", "hk-1").error).toContain("健康检查组 自动选择");

    // Empty balancers: [] does not block removing an unreferenced connector
    const unreferencedProg: ServerProgram = {
      ...baseProgram(),
      balancers: [],
    };
    expect(removeServerConnector(unreferencedProg, "1.0", "hk-2").program?.connectors).toHaveLength(1);

    // Non-empty balancers mark deployment non-legacy and non-ordered-chain
    const deploymentWithBalancer: ServerDeployment = {
      id: "dep-bal",
      name: "Bal Deployment",
      status: "draft",
      diagnostics: [],
      ir: {
        id: "dep-bal",
        schemaVersion: "1.0",
        topologyRevision: "1",
        programs: [{ ...prog, connectors: [] }],
      },
    };
    expect(canEditLegacyPath(deploymentWithBalancer, inv)).toBe(false);
    expect(readOrderedServerPath(deploymentWithBalancer, inv).editable).toBe(false);
  });

  it("copies full CoreInstance settings in refreshDraftCoreSettings and ignores redacted nativeOverride mismatch in planListenerRefresh (#23)", () => {
    const inv = baseInventory();
    const draft: ServerDeployment = {
      id: "dep-1",
      name: "Draft",
      status: "draft",
      diagnostics: [],
      ir: {
        id: "dep-1",
        schemaVersion: "1.0",
        topologyRevision: "1",
        programs: [
          {
            ...baseProgram(),
            instance: {
              ...inv.instances[0],
              nativeOverride: {
                schemaVersion: "1",
                content: '{"stats":{}}',
              },
            },
          },
        ],
      },
    };

    const updatedInv: Infrastructure = {
      ...inv,
      instances: [
        {
          ...inv.instances[0],
          name: "Renamed Core",
          destinationPolicy: { allowCidrs: ["10.0.0.0/8"] },
          directOutbound: { bindInterface: "eth0", routingMark: 100 },
          xrayFreedom: { domainStrategy: "UseIPv4", proxyProtocol: 1 },
          dnsHosts: [{ domain: "internal.test", addresses: ["10.0.0.1"] }],
          nativeOverride: {
            schemaVersion: "1",
            content: "",
            redacted: true,
          },
        },
      ],
    };

    const refreshed = refreshDraftCoreSettings(draft, updatedInv);
    const inst = refreshed.ir.programs[0].instance;
    expect(inst.name).toBe("Renamed Core");
    expect(inst.destinationPolicy).toEqual({ allowCidrs: ["10.0.0.0/8"] });
    expect(inst.directOutbound).toEqual({ bindInterface: "eth0", routingMark: 100 });
    expect(inst.xrayFreedom).toEqual({ domainStrategy: "UseIPv4", proxyProtocol: 1 });
    expect(inst.dnsHosts).toEqual([{ domain: "internal.test", addresses: ["10.0.0.1"] }]);
    // Preserved unredacted nativeOverride content on the draft!
    expect(inst.nativeOverride?.content).toBe('{"stats":{}}');

    // planListenerRefresh must not falsely block when owner.nativeOverride is redacted in inventory
    const plan = planListenerRefresh(refreshed, updatedInv, "e1", {
      ...inv.endpoints[0],
      name: "Entry 1 Renamed",
    });
    expect(plan.status).toBe("ready");
  });

  it("keeps via selector mounted after selecting a sibling outbound and clears VPN outbound name to undefined (#24)", async () => {
    const user = userEvent.setup();
    const prog = baseProgram();
    render(
      <UIProviders>
        <ServerConnectorConnectionDialog
          mode="outbound"
          program={prog}
          schemaVersion="1.0"
          connectorId="hk-1"
          onApply={vi.fn(() => true)}
          onClose={vi.fn()}
          onEditingChange={vi.fn()}
        />
      </UIProviders>,
    );

    await user.click(screen.getByRole("button", { name: /高级拨号与网络选项/ }));
    const viaCombo = screen.getByRole("combobox", { name: /经由其他出站/ });
    await user.click(viaCombo);
    await user.click(await screen.findByText(/HK 2/));
    // Must stay mounted after selecting via!
    expect(screen.getByRole("combobox", { name: /经由其他出站/ }).textContent).toContain(
      "HK 2",
    );

    cleanup();

    // WireGuard outbound mode: clearing outboundName sets name to undefined rather than keeping old item.name
    const applyWG = vi.fn(() => true);
    const wgProg: ServerProgram = {
      ...baseProgram(),
      instance: {
        id: "c-sb",
        name: "SB",
        hostId: "h1",
        adapterId: "routeweaver/managed-sing-box",
        version: "1.14.4-rw1",
      },
      connectors: [
        {
          id: "wg-1",
          name: "Old WG Name",
          connection: { protocol: "wireguard", host: "198.51.100.50", port: 51820 },
          wireGuard: {
            privateKey: "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
            addresses: ["10.0.0.2/32"],
            peers: [
              {
                endpoint: "198.51.100.50:51820",
                publicKey: "BBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBBB=",
                allowedIPs: ["0.0.0.0/0"],
              },
            ],
          },
        },
      ],
    };
    render(
      <UIProviders>
        <ServerConnectorConnectionDialog
          mode="outbound"
          program={wgProg}
          schemaVersion="1.0"
          connectorId="wg-1"
          onApply={applyWG}
          onClose={vi.fn()}
          onEditingChange={vi.fn()}
        />
      </UIProviders>,
    );

    const nameInput = screen.getByLabelText("出站名称");
    await user.clear(nameInput);
    await user.click(screen.getByRole("button", { name: "保存出站" }));
    expect(applyWG).toHaveBeenCalledTimes(1);
    const applied = (applyWG.mock.calls[0] as unknown as [ServerProgram])[0];
    expect(applied.connectors?.[0].name).toBeUndefined();
  });
});
