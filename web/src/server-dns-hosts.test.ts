import { describe, expect, it } from "vitest";
import { formatDNSHostMappings, parseDNSHostMappings } from "./server-dns-hosts";

describe("core DNS host mapping editor", () => {
  it("round trips IPv4 and IPv6 addresses while ignoring blank and comment lines", () => {
    const mappings = parseDNSHostMappings("# local overrides\ninternal.example=192.0.2.10,2001:db8::10\n\napi.example=192.0.2.11");
    expect(mappings).toEqual([
      { domain: "internal.example", addresses: ["192.0.2.10", "2001:db8::10"] },
      { domain: "api.example", addresses: ["192.0.2.11"] },
    ]);
    expect(parseDNSHostMappings(formatDNSHostMappings(mappings))).toEqual(mappings);
  });

  it("retains malformed lines as a visible input error instead of dropping them", () => {
    expect(() => parseDNSHostMappings("internal.example=\ninvalid line")).toThrow("第 1 行");
    expect(() => parseDNSHostMappings("internal.example=192.0.2.10,")).toThrow("第 1 行");
    expect(() => parseDNSHostMappings("internal.example=192.0.2.10,,192.0.2.11")).toThrow("第 1 行");
  });
});
