import type { NativeClientOverride } from "./types";

export const clientTargets = [
  { value: "mihomo", label: "Mihomo 1.19.32", version: "1.19.32" },
  { value: "sing-box", label: "sing-box 1.14.3", version: "1.14.3" },
  { value: "sing-box@1.14.4", label: "sing-box 1.14.4", version: "1.14.4" },
  { value: "surge", label: "Surge 5.0", version: "5.0" },
  { value: "loon", label: "Loon 3.2", version: "3.2" },
  { value: "quanx", label: "Quantumult X 1.5.5", version: "1.5.5" },
  { value: "shadowrocket", label: "Shadowrocket 2.2", version: "2.2" },
];

export const publicationClientTargets = [
  ...clientTargets,
  { value: "xray", label: "Xray 26.10.31", version: "26.10.31" },
  { value: "xray@26.3.27", label: "Xray 26.3.27", version: "26.3.27" },
];

export const defaultFallbackClientOptions = [
  { value: "mihomo", label: "Mihomo / Clash Meta（默认）" },
  { value: "sing-box", label: "sing-box / Hiddify" },
  { value: "surge", label: "Surge 5+" },
  { value: "shadowrocket", label: "Shadowrocket" },
  { value: "loon", label: "Loon" },
  { value: "quanx", label: "Quantumult X" },
];

export const overrideClientTargets = [
  { adapterId: "mihomo", label: "Mihomo / Stash", shortLabel: "Mihomo", version: "1.19.32", textBased: false },
  { adapterId: "sing-box", label: "sing-box / Hiddify", shortLabel: "sing-box", version: "1.14.4", textBased: false },
  { adapterId: "surge", label: "Surge 5+", shortLabel: "Surge", version: "5.0", textBased: true },
  { adapterId: "shadowrocket", label: "Shadowrocket", shortLabel: "Shadowrocket", version: "2.2", textBased: true },
  { adapterId: "loon", label: "Loon", shortLabel: "Loon", version: "3.2", textBased: true },
  { adapterId: "quanx", label: "Quantumult X", shortLabel: "Quantumult X", version: "1.5.5", textBased: true },
] as const;

const TEXT_OVERRIDE_ADAPTERS = new Set(["surge", "shadowrocket", "loon", "quanx"]);

export function isTextOverrideAdapter(adapterId: string): boolean {
  return TEXT_OVERRIDE_ADAPTERS.has(adapterId);
}

export function configuredOverrideAdapters(ir?: {
  nativeOverride?: NativeClientOverride | null;
  nativeOverrides?: Record<string, NativeClientOverride | undefined> | null;
}): string[] {
  const found = new Set<string>();
  if (ir?.nativeOverrides) {
    for (const [key, val] of Object.entries(ir.nativeOverrides)) {
      if (val) found.add(key);
    }
  }
  if (ir?.nativeOverride) {
    found.add(ir.nativeOverride.target?.adapterId || "mihomo");
  }
  const ordered: string[] = overrideClientTargets
    .map((item) => item.adapterId)
    .filter((id) => found.has(id));
  for (const key of found) {
    if (!ordered.includes(key)) ordered.push(key);
  }
  return ordered;
}

export function hasAnyClientOverride(ir?: {
  nativeOverride?: NativeClientOverride | null;
  nativeOverrides?: Record<string, NativeClientOverride | undefined> | null;
}): boolean {
  return configuredOverrideAdapters(ir).length > 0;
}

export function clientTarget(adapterId: string) {
  const selected = publicationClientTargets.find((t) => t.value === adapterId);
  if (!selected) throw new Error("请选择受支持的客户端");
  return { adapterId: selected.value.split("@")[0], version: selected.version };
}

export function clientTargetValue(target: { adapterId: string; version: string }) {
  return (
    publicationClientTargets.find(
      (option) =>
        option.version === target.version &&
        option.value.split("@")[0] === target.adapterId,
    )?.value ?? target.adapterId
  );
}

const SINGBOX_EXCLUSIVE_PROTOCOLS = new Set([
  "wireguard",
  "openvpn",
  "naive",
  "ssh",
  "socks4",
  "socks4a",
]);

export function inferSubscriptionTarget(input?: {
  target?: { adapterId: string; version: string };
  ir?: {
    nativeOverride?: { target?: { adapterId: string; version: string } } | null;
    endpoints?: Array<{ connection?: { protocol?: string } }>;
    groups?: Array<{ kind?: string }>;
  };
}): { adapterId: string; version: string } {
  const overrideTarget = input?.ir?.nativeOverride?.target;
  if (overrideTarget?.adapterId && overrideTarget.version) {
    return { adapterId: overrideTarget.adapterId, version: overrideTarget.version };
  }
  const hasSingBoxExclusiveEndpoint = (input?.ir?.endpoints ?? []).some((ep) =>
    SINGBOX_EXCLUSIVE_PROTOCOLS.has(ep.connection?.protocol ?? ""),
  );
  const hasMihomoOnlyGroup = (input?.ir?.groups ?? []).some(
    (g) => g.kind === "fallback" || g.kind === "load-balance",
  );
  if (hasSingBoxExclusiveEndpoint && !hasMihomoOnlyGroup) {
    if (input?.target?.adapterId === "sing-box") {
      return clientTarget(clientTargetValue(input.target));
    }
    return clientTarget("sing-box");
  }
  return clientTarget("mihomo");
}
