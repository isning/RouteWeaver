import type { CoreDNSHostMapping } from "./types";

export function formatDNSHostMappings(mappings?: CoreDNSHostMapping[]): string {
  return (mappings || []).map(mapping => `${mapping.domain}=${mapping.addresses.join(",")}`).join("\n");
}

export function parseDNSHostMappings(value: string): CoreDNSHostMapping[] {
  const result: CoreDNSHostMapping[] = [];
  const seen = new Set<string>();
  for (const [index, raw] of value.split(/\r?\n/).entries()) {
    const line = raw.trim();
    if (!line || line.startsWith("#")) continue;
    const separator = line.indexOf("=");
    if (separator < 1 || line.indexOf("=", separator + 1) >= 0) {
      throw new Error(`第 ${index + 1} 行格式应为 域名=IP地址[,IP地址]`);
    }
    const domain = line.slice(0, separator).trim();
    const addresses = line.slice(separator + 1).split(",").map(item => item.trim());
    if (!domain || addresses.length === 0 || addresses.length > 16 || addresses.some(address => !address)) {
      throw new Error(`第 ${index + 1} 行需要填写域名和 1 至 16 个 IP 地址`);
    }
    const key = domain.toLowerCase().replace(/\.$/, "");
    if (seen.has(key)) throw new Error(`域名「${domain}」重复`);
    seen.add(key);
    result.push({ domain, addresses });
  }
  if (result.length > 128) throw new Error("最多可设置 128 条域名映射");
  return result;
}
