import { describe, expect, it } from "vitest";
import { compileOrderedServerPath, orderedPathChangeReason, orderedServerHopKey, readOrderedServerPath } from "./server-path-model";
import type { OrderedServerHop } from "./server-path-model";
import type { Connection, Infrastructure, ServerDeployment, ServerProgram } from "./types";

const connection = (host: string): Connection => ({ protocol: "socks", host, port: 1080, username: "admin", password: "kept-secret" });
const managed = (endpointId: string): OrderedServerHop => ({ kind: "managed", endpointId });
const external = (programEndpointId: string, connectorId: string): OrderedServerHop => ({ kind: "connector", programEndpointId, connectorId });
function fixture() {
  const programs: ServerProgram[] = ["a", "b", "c"].map((id, i) => ({
    instance: { id: `core-${id}`, hostId: `host-${id}`, adapterId: "routeweaver/managed-xray", version: "26.10.31-rw1" },
    listener: { id, name: id.toUpperCase(), instanceId: `core-${id}`, connection: connection(`192.0.2.${i + 1}`) },
    egress: [], rules: [], resources: [], defaultAction: { kind: "direct" },
  }));
  const [a, b] = programs;
  a.connectors = [
    { id: "y", via: "x", connection: connection("y.example") },
    { id: "to-b", via: "y", connection: { ...b.listener.connection } },
    { id: "x", connection: connection("x.example") },
    { id: "spare", connection: connection("spare.example") },
  ];
  a.defaultAction = { kind: "forward", ref: "to-b" };
  b.connectors = [{ id: "x", connection: connection("other.example") }];
  b.defaultAction = { kind: "forward", ref: "x" };
  const draft: ServerDeployment = { id: "path", name: "Path", status: "draft", diagnostics: [], ir: { schemaVersion: "1.0", id: "path", topologyRevision: "r1", programs: [a, b] } };
  const inventory: Infrastructure = {
    hosts: programs.map(p => ({ id: p.instance.hostId, name: p.instance.hostId, address: p.listener.connection.host })),
    instances: programs.map(p => p.instance), endpoints: programs.map(p => p.listener), links: [], deployments: [draft],
  };
  return { draft, inventory };
}

describe("ordered administrator path adapter", () => {
  it("keeps separate listener hops on the same managed core", () => {
    const { draft, inventory } = fixture();
    const [entry, exit] = draft.ir.programs;
    exit.instance = entry.instance;
    exit.listener.instanceId = entry.instance.id;
    exit.listener.connection.port++;
    entry.connectors!.find((connector) => connector.id === "to-b")!.connection = { ...exit.listener.connection };
    const path = readOrderedServerPath(draft, inventory);
    expect(path.editable).toBe(true);
    if (!path.editable) throw new Error(path.reason);
    const result = compileOrderedServerPath(draft, path.hops, inventory);
    expect(result.ir.programs.map((program) => [program.instance.id, program.listener.id])).toEqual([
      [entry.instance.id, entry.listener.id],
      [entry.instance.id, exit.listener.id],
    ]);
  });
  it("reads physical Via order, hides managed bridges, and retains program-scoped external identities", () => {
    const { draft, inventory } = fixture();
    expect(readOrderedServerPath(draft, inventory)).toEqual({ editable: true,
      hops: [managed("a"), external("a", "x"), external("a", "y"), managed("b"), external("b", "x")],
      connectorChoices: [
        { programEndpointId: "a", connectorId: "y", label: "y" },
        { programEndpointId: "a", connectorId: "x", label: "x" },
        { programEndpointId: "a", connectorId: "spare", label: "spare" },
        { programEndpointId: "b", connectorId: "x", label: "x" },
      ],
    });
  });
  it("reorders only the selected scoped chain while preserving policy, unknown fields, credentials, and unused connectors", () => {
    const { draft, inventory } = fixture();
    Object.assign(draft, { futureEnvelope: { keep: true } });
    Object.assign(draft.ir, { futureIR: { keep: true } });
    Object.assign(draft.ir.programs[0], { futureProgram: { keep: "program" }, destinationPolicy: { allowCidrs: ["192.0.2.0/24"] }, resources: [{ id: "unused-policy-resource", custom: "kept" }] });
    Object.assign(draft.ir.programs[0].connectors![2], { futureConnector: { keep: "connector" } });
    Object.assign(draft.ir.programs[0].connectors![2].connection, { futureConnection: { keep: "connection" } });
    const before = structuredClone(draft);
    const result = compileOrderedServerPath(draft, [managed("a"), external("a", "y"), external("a", "x"), managed("b"), external("b", "x")], inventory);
    expect(result.ir.programs[0].connectors).toEqual([
      { id: "y", connection: connection("y.example") },
      { id: "to-b", via: "x", connection: connection("192.0.2.2") },
      { id: "x", via: "y", connection: { ...connection("x.example"), futureConnection: { keep: "connection" } }, futureConnector: { keep: "connector" } },
      { id: "spare", connection: connection("spare.example") },
    ]);
    expect({ ...result.ir.programs[0], connectors: [] }).toEqual({ ...before.ir.programs[0], connectors: [] });
    expect(result.ir.programs[1]).toEqual(before.ir.programs[1]);
    expect({ ...result, ir: null }).toEqual({ ...before, ir: null });
    expect({ ...result.ir, programs: [] }).toEqual({ ...before.ir, programs: [] });
    expect(draft).toEqual(before);
  });
  it("allows an unallocated managed ingress draft without treating it as applied or editing principals", () => {
    const { draft, inventory } = fixture();
    const ingress = draft.ir.programs[0];
    ingress.instance.adapterId = "routeweaver/managed-xray";
    ingress.instance.version = "26.10.31-rw1";
    ingress.listener.authentication = "principals";
    ingress.listener.connection = { protocol: "vless", host: "0.0.0.0", port: 443 };
    const result = compileOrderedServerPath(draft, [managed("a"), external("a", "spare"), managed("b"), external("b", "x")], inventory);
    expect(result.status).toBe("draft");
    expect(result.ir.programs[0].principals).toBeUndefined();
    expect(result.ir.programs[0].connectors!.find(c => c.id === "to-b")?.via).toBe("spare");
    expect(readOrderedServerPath(result, inventory).editable).toBe(true);
  });
  it("adds an unused administrator connector and removes a terminal hop without deleting saved connections", () => {
    const { draft, inventory } = fixture();
    const result = compileOrderedServerPath(draft, [managed("a"), external("a", "spare"), managed("b")], inventory);
    expect(readOrderedServerPath(result, inventory)).toMatchObject({ editable: true, hops: [managed("a"), external("a", "spare"), managed("b")] });
    expect(result.ir.programs[0].connectors!.find(c => c.id === "to-b")?.via).toBe("spare");
    expect(result.ir.programs[0].connectors!.filter(c => c.id !== "to-b")).toEqual(draft.ir.programs[0].connectors!.filter(c => c.id !== "to-b"));
    expect(result.ir.programs[1].connectors).toEqual(draft.ir.programs[1].connectors);
    expect(result.ir.programs[1].defaultAction).toEqual({ kind: "direct" });
  });
  it("appends a managed server after external hops with a collision-safe stable bridge", () => {
    const { draft, inventory } = fixture();
    draft.ir.programs[1].connectors!.push({ id: "path-c", connection: connection("unrelated.example") });
    const hops = [managed("a"), external("a", "x"), external("a", "y"), managed("b"), external("b", "x"), managed("c")];
    const result = compileOrderedServerPath(draft, hops, inventory);
    expect(result.ir.programs[1].connectors).toEqual([
      { id: "x", connection: connection("other.example") },
      { id: "path-c", connection: connection("unrelated.example") },
      { id: "path-c-1", connection: connection("192.0.2.3"), via: "x" },
    ]);
    expect(result.ir.programs[1].defaultAction).toEqual({ kind: "forward", ref: "path-c-1" });
    expect(readOrderedServerPath(result, inventory)).toMatchObject({ editable: true, hops });
    expect(compileOrderedServerPath(result, hops, inventory)).toBe(result);
  });
  it("supports direct programs with unused scoped choices without pretending those connectors are active", () => {
    const { draft, inventory } = fixture();
    draft.ir.programs = [draft.ir.programs[0]];
    draft.ir.programs[0].defaultAction = { kind: "direct" };
    expect(readOrderedServerPath(draft, inventory)).toMatchObject({ editable: true, hops: [managed("a")] });
    const result = compileOrderedServerPath(draft, [managed("a"), external("a", "x"), external("a", "y")], inventory);
    expect(result.ir.programs[0].defaultAction).toEqual({ kind: "forward", ref: "y" });
  });
  it.each([
    [external("a", "x"), managed("a"), managed("b")],
    [managed("a"), managed("b"), external("a", "x")],
    [managed("b"), external("a", "x")],
    [managed("a"), external("a", "x"), external("a", "x"), managed("b")],
    [managed("a"), external("a", "to-b"), managed("b")],
    [managed("a"), external("a", "private-source-node"), managed("b")],
    [managed("a"), managed("a")],
    [managed("a"), { kind: "source", connectorId: "tenant-private" } as unknown as OrderedServerHop],
  ])("refuses cross-program, duplicate, bridge, and non-administrator selections without mutating the draft (%j)", (...hops) => {
    const { draft, inventory } = fixture();
    const before = structuredClone(draft);
    expect(orderedPathChangeReason(draft, hops, inventory)).toBeTruthy();
    expect(() => compileOrderedServerPath(draft, hops, inventory)).toThrow();
    expect(draft).toEqual(before);
  });
  it("does not remove a managed anchor while it still owns saved external connections", () => {
    const { draft, inventory } = fixture();
    expect(orderedPathChangeReason(draft, [managed("a"), external("a", "x")], inventory)).toContain("仍保存连接器");
  });
  it("uses saved listener credentials and resolves wildcard hosts only for the managed bridge", () => {
    const { draft, inventory } = fixture();
    const b = draft.ir.programs[1];
    b.listener.connection = { ...b.listener.connection, host: "0.0.0.0" };
    inventory.endpoints = inventory.endpoints.map(e => e.id === "b" ? { ...e, connection: { ...e.connection, password: "new-inventory-secret" } } : e);
    const result = compileOrderedServerPath(draft, [managed("a"), external("a", "spare"), managed("b"), external("b", "x")], inventory);
    expect(result.ir.programs[1].listener.connection.password).toBe("kept-secret");
    expect(result.ir.programs[1].listener.connection.host).toBe("0.0.0.0");
    expect(result.ir.programs[0].connectors!.find(c => c.id === "to-b")?.connection).toEqual(connection("192.0.2.2"));
  });
  it("reads a one-hop legacy path even when inventory does not carry credentials", () => {
    const { draft, inventory } = fixture();
    draft.ir.programs = [{ ...draft.ir.programs[0], connectors: undefined, defaultAction: { kind: "" } }];
    inventory.endpoints = inventory.endpoints.map(e => ({ ...e, connection: { protocol: "socks", host: "", port: 0 } }));
    expect(readOrderedServerPath(draft, inventory)).toEqual({ editable: true, hops: [managed("a")], connectorChoices: [] });
    expect(compileOrderedServerPath(draft, [managed("a")], inventory)).toBe(draft);
  });
  it("keeps empty and exact managed-only legacy compilation compatible", () => {
    const { draft, inventory } = fixture();
    draft.ir.programs = [];
    expect(readOrderedServerPath(draft, inventory)).toEqual({ editable: true, hops: [], connectorChoices: [] });
    const result = compileOrderedServerPath(draft, [managed("a"), managed("b")], inventory);
    expect(result.ir.programs[0].egress).toEqual([connection("192.0.2.2")]);
    expect(result.ir.programs[0].connectors).toBeUndefined();
    expect(readOrderedServerPath(result, inventory)).toMatchObject({ editable: true, hops: [managed("a"), managed("b")] });
  });
  it("preserves a legacy segment when activating a connector on a later named program", () => {
    const { draft, inventory } = fixture();
    draft.ir.programs[0] = { ...draft.ir.programs[0], connectors: undefined, defaultAction: undefined, egress: [connection("192.0.2.2")] };
    draft.ir.programs[1].defaultAction = { kind: "direct" };
    const result = compileOrderedServerPath(draft, [managed("a"), managed("b"), external("b", "x")], inventory);
    expect(result.ir.programs[0]).toBe(draft.ir.programs[0]);
    expect(result.ir.programs[1].defaultAction).toEqual({ kind: "forward", ref: "x" });
  });
  it.each([
    ["rules", (p: ServerProgram) => { p.rules = [{ id: "branch", match: { op: "domain", value: "private.example" }, action: { kind: "direct" } }]; }],
    ["principals", (p: ServerProgram) => { p.principals = [{ subjectId: "person", accountId: "account", routeId: "route", credentialVersion: "v1", credential: { uuid: "secret" }, action: { kind: "forward", ref: "x" } }]; }],
    ["unknown action policy", (p: ServerProgram) => { Object.assign(p.defaultAction!, { futurePolicy: "keep" }); }],
    ["missing default", (p: ServerProgram) => { p.defaultAction = undefined; }],
    ["reject default", (p: ServerProgram) => { p.defaultAction = { kind: "reject" }; }],
    ["missing action target", (p: ServerProgram) => { p.defaultAction = { kind: "forward", ref: "absent" }; }],
    ["dual contracts", (p: ServerProgram) => { p.egress = [connection("legacy.example")]; }],
    ["duplicate connector", (p: ServerProgram) => { p.connectors!.push({ ...p.connectors![0] }); }],
    ["missing unused Via", (p: ServerProgram) => { p.connectors![3].via = "absent"; }],
    ["unused cycle", (p: ServerProgram) => { p.connectors![3].via = "spare"; }],
    ["reserved identity", (p: ServerProgram) => { p.connectors![3].id = "rw-direct"; }],
    ["unsupported protocol", (p: ServerProgram) => { p.connectors![3].connection.protocol = "hysteria2"; }],
    ["unknown version", (p: ServerProgram) => { p.instance.version = "future"; }],
    ["ambiguous bridge", (p: ServerProgram) => { p.connectors!.push({ ...p.connectors![1], id: "also-b" }); }],
    ["wrong bridge", (p: ServerProgram) => { p.connectors![1].connection = connection("wrong.example"); }],
    ["malformed collection", (p: ServerProgram) => { p.rules = {} as ServerProgram["rules"]; }],
  ] as const)("keeps %s advanced-only without losing any original data", (_label, mutate) => {
    const { draft, inventory } = fixture();
    mutate(draft.ir.programs[0]);
    const before = structuredClone(draft);
    expect(readOrderedServerPath(draft, inventory).editable).toBe(false);
    expect(() => compileOrderedServerPath(draft, [managed("a"), managed("b")], inventory)).toThrow();
    expect(draft).toEqual(before);
  });
  it.each(["hysteria2", "tuic", "anytls", "shadowtls", "naive", "snell", "ssh"] as const)("refuses sing-box-only %s connector on managed Xray before rewriting", protocol => {
    const { draft, inventory } = fixture();
    const a = draft.ir.programs[0];
    a.instance.adapterId = "routeweaver/managed-xray";
    a.instance.version = "26.10.31-rw1";
    a.listener.connection = { protocol: "vless", host: "0.0.0.0", port: 443 };
    a.connectors![0].connection.protocol = protocol;
    expect(readOrderedServerPath(draft, inventory).editable).toBe(false);
  });
  it.each(["http", "grpc"] as const)("refuses managed sing-box %s ingress transport before rewriting", transport => {
    const { draft, inventory } = fixture();
    const a = draft.ir.programs[0];
    a.instance.adapterId = "routeweaver/managed-sing-box";
    a.instance.version = "1.14.4-rw1";
    a.listener.connection = { protocol: "vless", host: "0.0.0.0", port: 443, transport: { type: transport } };
    expect(readOrderedServerPath(draft, inventory).editable).toBe(false);
  });
  it("refuses per-user principals authentication after hop 1 in both existing and new drafts", () => {
    const { draft, inventory } = fixture();
    const b = draft.ir.programs[1];
    b.listener.authentication = "principals";
    b.listener.connection = { protocol: "vless", host: "0.0.0.0", port: 443 };
    expect(readOrderedServerPath(draft, inventory).editable).toBe(false);
    draft.ir.programs = [draft.ir.programs[0]];
    draft.ir.programs[0].defaultAction = { kind: "direct" };
    inventory.endpoints[1].authentication = "principals";
    inventory.endpoints[1].connection = { protocol: "vless", host: "0.0.0.0", port: 443 };
    expect(orderedPathChangeReason(draft, [managed("a"), managed("b")], inventory)).toContain("只能作为第一跳");
    draft.ir.programs = [];
    expect(orderedPathChangeReason(draft, [managed("a"), managed("b")], inventory)).toContain("只能作为第一跳");
  });
  it("does not let the legacy compatibility path discard unknown program data", () => {
    const { draft, inventory } = fixture();
    draft.ir.programs = [{ ...draft.ir.programs[0], connectors: undefined, defaultAction: undefined }];
    Object.assign(draft.ir.programs[0], { futurePolicy: { target: "unrecognized" } });
    expect(orderedPathChangeReason(draft, [], inventory)).toContain("独立设置");
  });
  it("refuses an unverified core version even for a new one-hop legacy draft", () => {
    const { draft, inventory } = fixture();
    draft.ir.programs = [];
    inventory.instances[0].version = "future";
    expect(orderedPathChangeReason(draft, [managed("a")], inventory)).toContain("核心版本");
  });
  it("accepts the 64-hop backend bound and refuses a 65th hop without truncation", () => {
    const { draft, inventory } = fixture();
    const a = draft.ir.programs[0];
    draft.ir.programs = [a];
    a.connectors = Array.from({ length: 63 }, (_, i) => ({ id: `hop-${i}`, ...(i ? { via: `hop-${i - 1}` } : {}), connection: connection(`external-${i}.example`) }));
    a.defaultAction = { kind: "forward", ref: "hop-62" };
    const path = readOrderedServerPath(draft, inventory);
    expect(path.editable).toBe(true);
    if (!path.editable) throw new Error("Expected editable bound fixture");
    expect(path.hops).toHaveLength(64);
    expect(path.hops.at(-1)).toEqual(external("a", "hop-62"));
    a.connectors.push({ id: "hop-63", via: "hop-62", connection: connection("overflow.example") });
    a.defaultAction.ref = "hop-63";
    expect(readOrderedServerPath(draft, inventory)).toMatchObject({ editable: false, reason: expect.stringContaining("64") });
  });
  it("keeps sing-box physical order identical to Xray without assuming another runtime version", () => {
    const { draft, inventory } = fixture();
    for (const instance of inventory.instances) { instance.adapterId = "routeweaver/managed-sing-box"; instance.version = "1.14.4-rw1"; }
    const result = compileOrderedServerPath(draft, [managed("a"), external("a", "y"), external("a", "x"), managed("b"), external("b", "x")], inventory);
    expect(result.ir.programs[0].connectors!.find(c => c.id === "y")?.via).toBeUndefined();
    expect(result.ir.programs[0].connectors!.find(c => c.id === "x")?.via).toBe("y");
    expect(result.ir.programs[0].connectors!.find(c => c.id === "to-b")?.via).toBe("x");
  });
  it("rejects unknown data attached to a requested hop instead of silently dropping it", () => {
    const { draft, inventory } = fixture();
    const hops = [Object.assign(managed("a"), { extraIntent: "keep" }), managed("b")];
    expect(() => compileOrderedServerPath(draft, hops, inventory)).toThrow();
  });
  it("preserves Go null collections and explicit empty Via on an unchanged round-trip", () => {
    const { draft, inventory } = fixture();
    Object.assign(draft.ir.programs[0], { egress: null, rules: null, resources: null });
    draft.ir.programs[0].connectors!.find(c => c.id === "x")!.via = "";
    const path = readOrderedServerPath(draft, inventory);
    if (!path.editable) throw new Error(path.reason);
    expect(compileOrderedServerPath(draft, path.hops, inventory)).toBe(draft);
  });
  it("gives the same connector name distinct stable keys in different programs", () => {
    expect(orderedServerHopKey(external("a", "x"))).toBe("connector:a:x");
    expect(orderedServerHopKey(external("b", "x"))).toBe("connector:b:x");
  });
});

it.each(["direct", "socks", "vless", "trojan", "two-trojan"])("edits the supported AnyTLS %s path without changing credentials", (mode) => {
  const { draft, inventory } = fixture();
  const program = draft.ir.programs[0];
  program.instance.adapterId = "routeweaver/managed-sing-box"; program.instance.version = "1.14.4-rw1";
  draft.ir.programs = [program];
  const relay: Connection = mode === "socks" ? { protocol: "socks", host: "relay.example", port: 1080 } : mode === "vless"
    ? { protocol: "vless", host: "relay.example", port: 443, uuid: "00000000-0000-4000-8000-000000000001", tls: { enabled: true } }
    : { protocol: "trojan", host: "relay.example", port: 443, password: "synthetic", tls: { enabled: true } };
  program.connectors = [{ id: "exit", connection: { protocol: "anytls", host: "exit.example", port: 443, password: "synthetic-anytls", tls: { enabled: true } } }];
  if (mode !== "direct") {
    program.connectors.push({ id: "relay", connection: relay }); program.connectors[0].via = "relay";
    if (mode === "two-trojan") { program.connectors.push({ id: "first", connection: structuredClone(relay) }); program.connectors[1].via = "first"; }
  }
  program.defaultAction = { kind: "forward", ref: "exit" };
  const before = structuredClone(draft);
  const state = readOrderedServerPath(draft, inventory);
  expect(state.editable).toBe(true);
  if (!state.editable) throw new Error(state.reason);
  const directHops = [managed("a"), external("a", "exit")];
  const direct = compileOrderedServerPath(draft, directHops, inventory);
  expect(direct.ir.programs[0].connectors?.[0].via).toBeUndefined();
  expect(direct.ir.programs[0].connectors?.[0].connection).toEqual(program.connectors[0].connection);
  const restored = compileOrderedServerPath(direct, state.hops, inventory);
  expect(readOrderedServerPath(restored, inventory)).toMatchObject({ editable: true, hops: state.hops });
  if (mode === "two-trojan") {
    const swapped = [managed("a"), external("a", "relay"), external("a", "first"), external("a", "exit")];
    expect(readOrderedServerPath(compileOrderedServerPath(draft, swapped, inventory), inventory)).toMatchObject({ editable: true, hops: swapped });
  }
  if (mode === "direct") {
    const withEntry = [managed("c"), ...state.hops];
    expect(readOrderedServerPath(compileOrderedServerPath(draft, withEntry, inventory), inventory)).toMatchObject({ editable: true, hops: withEntry });
  }
  expect(orderedPathChangeReason(draft, [...state.hops, managed("c")], inventory)).toBeTruthy();
  if (mode !== "direct") expect(orderedPathChangeReason(draft, [managed("a"), external("a", "exit"), external("a", "relay")], inventory)).toBeTruthy();
  expect(draft).toEqual(before);
});

it("validates both original and rewritten named paths, including direct-only Hysteria2", () => {
  const { draft, inventory } = fixture();
  const program = draft.ir.programs[0];
  program.instance.adapterId = "routeweaver/managed-sing-box"; program.instance.version = "1.14.4-rw1";
  draft.ir.programs = [program];
  program.connectors = [
    { id: "exit", connection: { protocol: "hysteria2", host: "hy2.example", port: 443, password: "synthetic", tls: { enabled: true } } },
    { id: "relay", connection: connection("relay.example") },
  ];
  program.defaultAction = { kind: "forward", ref: "exit" };
  const path = [managed("a"), external("a", "exit")];
  expect(readOrderedServerPath(draft, inventory)).toMatchObject({ editable: true, hops: path });
  expect(orderedPathChangeReason(draft, [managed("a"), external("a", "relay"), external("a", "exit")], inventory)).toBeTruthy();
  program.connectors[0].via = "relay";
  const invalid = structuredClone(draft);
  expect(readOrderedServerPath(draft, inventory).editable).toBe(false);
  expect(() => compileOrderedServerPath(draft, path, inventory)).toThrow();
  expect(draft).toEqual(invalid);
  program.connectors[0].connection.protocol = "anytls";
  program.connectors[1].connection.protocol = "vmess";
  expect(readOrderedServerPath(draft, inventory).editable).toBe(false);
});
