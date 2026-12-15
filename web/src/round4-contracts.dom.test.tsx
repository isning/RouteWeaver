// @vitest-environment jsdom
import { afterEach, describe, expect, it, vi } from "vitest";
import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { quotaForecastText } from "./quota-forecast";
import { normalizeProtocolOptions } from "./connection-protocol-options";
import { wrapPolicyModalTab } from "./drawer-control-visibility";
import { isPersistedInventoryNode, readNodeRecord } from "./node-creation";
import {
  normalizeProfileSlices,
  parseDraftIR,
  type DraftIR,
  type DraftProfile,
} from "./profile-draft";
import { emptyProfile, groupErrors } from "./model";
import { actionRepair, missingActionOccurrences } from "./profile-validation";
import { bindCreatedGroup, groupUses } from "./routing-task";
import { createWorkspaceHistory } from "./workspace-history";
import type { Group, Overview } from "./types";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("quotaForecastText cycle.nextReset null contract", () => {
  it("evaluates entitlement horizon when cycle.mode === 'none' serializes nextReset as null", () => {
    const now = Date.parse("2026-12-15T08:00:00Z");
    const horizon = "2027-01-15T08:00:00Z";
    const overview = {
      status: "active",
      accountingPending: false,
      quotaBytes: 10_000_000_000,
      usage: { weightedBytes: 1_000_000_000, rawBytes: 1_000_000_000 },
      cycle: {
        mode: "none",
        nextReset: null as unknown as undefined,
      },
      entitlement: {
        expiresAt: horizon,
      },
      quotaForecast: {
        available: true,
        remainingBytes: "9000000000",
        reservedBytes: "0",
        weightedBytes: "1000000000",
        asOf: "2026-12-15T07:59:30Z",
        windowStart: "2026-12-08T07:59:30Z",
        windowEnd: "2026-12-15T07:59:30Z",
        horizon,
        enoughUntilHorizon: true,
      },
    } as unknown as Overview;

    const text = quotaForecastText(overview, now);
    expect(text).toContain("当前额度预计足够用到");
  });
});

describe("normalizeProtocolOptions TUIC packet-size contract", () => {
  it("prunes blank/null initialPacketSize, parses unsigned integers, and preserves malformed strings for validation", () => {
    expect(
      normalizeProtocolOptions({
        protocol: "tuic",
        host: "example.com",
        port: 443,
        tuic: { initialPacketSize: null as unknown as number },
      }).tuic,
    ).toBeUndefined();

    expect(
      normalizeProtocolOptions({
        protocol: "tuic",
        host: "example.com",
        port: 443,
        tuic: { initialPacketSize: "   " as unknown as number },
      }).tuic,
    ).toBeUndefined();

    expect(
      normalizeProtocolOptions({
        protocol: "tuic",
        host: "example.com",
        port: 443,
        tuic: { initialPacketSize: "1250" as unknown as number },
      }).tuic,
    ).toEqual({ initialPacketSize: 1250 });

    const malformed = normalizeProtocolOptions({
      protocol: "tuic",
      host: "example.com",
      port: 443,
      tuic: { initialPacketSize: "12.5abc" as unknown as number },
    });
    expect(malformed.tuic?.initialPacketSize).toBe("12.5abc");
  });
});

describe("isPersistedInventoryNode heterogeneous inventory contract", () => {
  it("accepts outbound tunnel and modern-protocol nodes while rejecting null or corrupt entries", () => {
    const wireguardNode = {
      id: "wg-exit",
      name: "WireGuard Exit",
      host: "",
      port: 0,
      protocol: "wireguard",
      status: "unregistered",
      outbound: {
        id: "wg-exit",
        name: "WireGuard Exit",
        connection: { protocol: "wireguard", host: "198.51.100.10", port: 51820 },
      },
    };
    const tuicNode = {
      id: "tuic-edge",
      name: "TUIC Edge",
      host: "tuic.example.com",
      port: 8443,
      protocol: "tuic",
      status: "online",
      tuic: { congestionControl: "bbr" },
    };
    expect(readNodeRecord(wireguardNode)).toBeNull();
    expect(isPersistedInventoryNode(wireguardNode)).toBe(true);
    expect(isPersistedInventoryNode(tuicNode)).toBe(true);
    expect(isPersistedInventoryNode(null)).toBe(false);
    expect(isPersistedInventoryNode({ id: "bad/id", name: "x", status: "ok" })).toBe(false);
    expect(isPersistedInventoryNode({ ...wireguardNode, outbound: "corrupt" })).toBe(false);
  });
});

describe("Profile null-slice & xrayFallbackEndpointId contracts", () => {
  it("normalizes omitted/null IR arrays without mutating input and tolerates null slices across validators", () => {
    const base = emptyProfile();
    const sparse = {
      defaultAction: { kind: "direct" },
      runtime: base.ir.runtime,
      endpoints: null,
      resources: null,
      groups: [
        {
          id: "g-dyn",
          name: "Dynamic Group",
          kind: "url-test",
          members: null,
          dynamic: { include: "HK" },
        },
      ],
      rules: [],
    };
    const parsed = parseDraftIR(sparse);
    expect(parsed.endpoints).toEqual([]);
    expect(parsed.resources).toEqual([]);
    expect(parsed.groups[0].members).toEqual([]);

    const normalizedProfile = normalizeProfileSlices({
      ...base,
      ir: sparse as unknown as DraftIR,
    });
    expect(normalizedProfile.ir.endpoints).toEqual([]);
    expect(normalizedProfile.ir.resources).toEqual([]);
    expect(normalizedProfile.ir.groups[0].members).toEqual([]);

    const rawSparseIR = sparse as unknown as DraftIR;
    expect(groupErrors(rawSparseIR.groups)).toEqual([]);
    expect(missingActionOccurrences(rawSparseIR, new Set())).toEqual([]);
    expect(
      actionRepair(rawSparseIR, {
        code: "missing_action_reference",
        reference: { kind: "endpoint", id: "missing" },
        location: { kind: "group", id: "g-dyn" },
      }),
    ).toBeNull();
    expect(groupUses(rawSparseIR, "g-dyn")).toEqual([]);
  });

  it("includes xrayFallbackEndpointId in platformEntryIds when binding a newly created group", () => {
    const draft = emptyProfile() as DraftProfile;
    const group: Group = {
      id: "g-xray",
      name: "Xray Smart",
      kind: "url-test",
      members: [{ kind: "endpoint", ref: "ext-1" }],
      xrayFallbackEndpointId: "entry-fallback",
    };
    const res = bindCreatedGroup(
      draft,
      { kind: "default", expected: draft.ir.defaultAction },
      group,
      ["entry-primary", "entry-fallback"],
    );
    expect(res.ok).toBe(true);
    if (res.ok) {
      expect(res.profile.platformEntryIds).toEqual(["entry-fallback"]);
    }
  });
});

describe("workspace-history empty-hash replacement contract", () => {
  it("passes pathname + search to replaceState when clearing a root query hash", () => {
    window.history.replaceState(null, "", "/console?tab=1#?stale=1");
    const spy = vi.spyOn(window.history, "replaceState");
    const controller = createWorkspaceHistory({
      isDirty: () => false,
      confirm: (proceed) => proceed(),
      accept: () => {},
    });
    const bind = controller.bindView("#?stale=1");
    expect(bind("#", () => {})).toBe(true);
    const lastCall = spy.mock.calls[spy.mock.calls.length - 1];
    expect(lastCall?.[2]).toBe("/console?tab=1");
    controller.dispose();
  });
});

describe("wrapPolicyModalTab alertdialog boundary contract", () => {
  it("wraps Tab focus across read-only controls inside role='alertdialog'", () => {
    vi.spyOn(document, "hasFocus").mockReturnValue(true);
    render(
      <div
        data-task-overlay-wrap=""
        onKeyDown={wrapPolicyModalTab}
      >
        <div role="alertdialog" aria-modal="true" data-task-overlay="" aria-label="确认操作">
          <button type="button">保留</button>
          <button type="button">确认</button>
        </div>
      </div>,
    );
    const first = screen.getByRole("button", { name: "保留" });
    const last = screen.getByRole("button", { name: "确认" });
    const dialog = screen.getByRole("alertdialog");
    for (const el of [dialog, first, last]) {
      vi.spyOn(el, "getClientRects").mockReturnValue([
        new DOMRect(10, 10, 100, 36),
      ] as unknown as DOMRectList);
      vi.spyOn(el, "getBoundingClientRect").mockReturnValue(
        new DOMRect(10, 10, 100, 36),
      );
    }
    Object.defineProperty(window, "innerWidth", { configurable: true, value: 1280 });
    Object.defineProperty(window, "innerHeight", { configurable: true, value: 800 });

    last.focus();
    expect(document.activeElement).toBe(last);
    fireEvent.keyDown(last, { key: "Tab" });
    expect(document.activeElement).toBe(first);
  });
});
