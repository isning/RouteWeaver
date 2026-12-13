import type { RuleResource, RuleResourceFormat } from "./types";

export function primaryRuleFormat(r?: RuleResource | null): RuleResourceFormat | undefined {
  return r?.formats?.[0];
}

export function hasAcceptedRuleVersion(r?: RuleResource | null): boolean {
  return !!r?.formats?.some((f) => typeof f.acceptedVersion === "string" && f.acceptedVersion.length > 0);
}

export function hasRuleLocation(r: RuleResource | null | undefined, location: "local" | "remote"): boolean {
  return !!r?.formats?.some((f) => f.location === location);
}

// Resource summaries include inspection metadata that is not client IR input.
export function ruleResourceReference(r: RuleResource): RuleResource {
  const {
    id,
    name,
    ownerId,
    visibility,
    updatePolicy,
    intervalSeconds,
    downloadVia,
    downloadHTTP,
    formats,
  } = r;
  return {
    id,
    name,
    ownerId,
    visibility,
    updatePolicy,
    intervalSeconds,
    downloadVia,
    downloadHTTP,
    formats: (formats || []).map((f) => ({
      format: f.format,
      ...(f.formatVersion ? { formatVersion: f.formatVersion } : {}),
      ...(f.behavior ? { behavior: f.behavior } : {}),
      location: f.location,
      ...(f.path ? { path: f.path } : {}),
      ...(f.url ? { url: f.url } : {}),
      revision: f.revision,
      digest: f.digest,
      ...(f.acceptedVersion ? { acceptedVersion: f.acceptedVersion } : {}),
      ...(f.sizeBytes ? { sizeBytes: f.sizeBytes } : {}),
    })),
  };
}
