import type { MatchExpression, RuleResource, ServerProgram } from "./types";

export const conditionDepthLimit = 128;
const leafConditionOptions = [
  { value: "domain", label: "完整域名" },
  { value: "domain-suffix", label: "域名后缀" },
  { value: "domain-keyword", label: "域名包含关键字" },
  { value: "domain-regex", label: "域名正则表达式" },
  { value: "ip-version", label: "目标 IP 版本" },
  { value: "ip-cidr", label: "目标 IP 网段" },
  { value: "source-ip-cidr", label: "来源 IP 网段" },
  { value: "interface-address", label: "网卡地址" },
  { value: "destination-port", label: "目标端口" },
  { value: "source-port", label: "来源端口" },
  { value: "network", label: "传输协议" },
  { value: "application-protocol", label: "识别到的协议" },
];
const geoConditionOptions = [
  { value: "geoip", label: "GeoIP 分类" },
  { value: "geosite", label: "GeoSite 分类" },
];
const xrayLocalConditionOptions = [
  { value: "local-ip-cidr", label: "本地入站 IP 网段" },
  { value: "vless-route", label: "VLESS 路由号" },
];
export const isGeoCondition = (op: string) => geoConditionOptions.some((option) => option.value === op);
export const getLeafConditionOptions = (program: ServerProgram) =>
  [...(program.instance.adapterId === "routeweaver/managed-xray" ? [...leafConditionOptions.filter(option => option.value !== "interface-address"), ...xrayLocalConditionOptions, ...geoConditionOptions] : [...leafConditionOptions, ...geoConditionOptions]),
    ...((program.principals?.length ?? 0) > 0 ? [{ value: "server-principal", label: "用户账号" }] : [])];
const leafOps = [...leafConditionOptions, ...geoConditionOptions, ...xrayLocalConditionOptions, { value: "server-principal", label: "用户账号" }].map((option) => option.value);
function conditionTargetSupported(program: ServerProgram, schemaVersion: string) {
  const optionalListsAreWellFormed =
    (program.egress == null || Array.isArray(program.egress)) &&
    (program.principals == null || Array.isArray(program.principals));
  return schemaVersion === "1.0" && optionalListsAreWellFormed && (program.egress == null || (Array.isArray(program.egress) && program.egress.length === 0)) &&
    ((program.instance.adapterId === "routeweaver/managed-sing-box" && program.instance.version === "1.14.4-rw1") ||
      (program.instance.adapterId === "routeweaver/managed-xray" && program.instance.version === "26.10.31-rw1"));
}
export const hasStructuredConditions = (program: ServerProgram) =>
  ["routeweaver/managed-sing-box", "routeweaver/managed-xray"].includes(program.instance.adapterId);
const supportsRuleResources = (program: ServerProgram) => program.instance.adapterId === "routeweaver/managed-sing-box";

// Shape checks protect extension data. Value errors remain editable.
function knownConditionShape(match: MatchExpression): boolean {
  if (!match || typeof match !== "object" || Array.isArray(match) ||
    Object.keys(match).some((key) => !["op", "value", "children"].includes(key))) return false;
  if (["and", "or", "not"].includes(match.op))
    return (match.value === undefined || match.value === "") && Array.isArray(match.children);
  return [...leafOps, "resource"].includes(match.op) && typeof match.value === "string" &&
    (match.children === undefined || (Array.isArray(match.children) && match.children.length === 0));
}
export function conditionEditable(program: ServerProgram, schemaVersion: string, match: MatchExpression) {
  const structured = ["and", "or", "not"].includes(match.op);
  const resource = match.op === "resource";
  return conditionTargetSupported(program, schemaVersion) && knownConditionShape(match) &&
    (structured ? hasStructuredConditions(program) : resource ? supportsRuleResources(program) : leafOps.includes(match.op)) &&
    (match.op !== "interface-address" || program.instance.adapterId === "routeweaver/managed-sing-box") &&
    (match.op !== "server-principal" || (program.principals?.length ?? 0) > 0) &&
    (! ["local-ip-cidr", "vless-route"].includes(match.op) || program.instance.adapterId === "routeweaver/managed-xray") &&

    (match.op !== "resource" || selectableConditionResources(program).length > 0);
}
// Only wholly understood subtrees may be removed or unwrapped through the form.
export function understoodConditionTree(match: MatchExpression, depth = 0): boolean {
  return depth <= conditionDepthLimit && knownConditionShape(match) &&
    (match.children || []).every((child) => understoodConditionTree(child, depth + 1));
}
export function conditionTreeDepth(match: MatchExpression, depth = 0): number {
  if (depth > conditionDepthLimit) return depth;
  if (!knownConditionShape(match)) return conditionDepthLimit + 1;
  return (match.children || []).reduce((max, child) => Math.max(max, conditionTreeDepth(child, depth + 1)), depth);
}

// Existing descriptors only. No resource creation, URL changes, or implicit acceptance.
export function selectableConditionResources(program: ServerProgram): RuleResource[] {
  return (Array.isArray(program.resources) ? program.resources : []).filter((resource, _, all) => {
    if (!resource || typeof resource !== "object" ||
      typeof resource.id !== "string" || !/^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(resource.id) ||
      all.filter((other) => other?.id === resource.id).length !== 1 || resource.ownerId ||
      ![undefined, "", "private", "public"].includes(resource.visibility) ||
      !["pinned", "follow"].includes(resource.updatePolicy) ||
      !Array.isArray(resource.formats) || resource.formats.length === 0) return false;
    return resource.formats.some((fmt) => {
      if (!fmt || !["sing-box-source", "srs"].includes(fmt.format) ||
        !Number.isInteger(fmt.formatVersion) || fmt.formatVersion! < 1 || fmt.formatVersion! > 5 ||
        typeof fmt.revision !== "string" || !fmt.revision || !/^sha256:[0-9a-f]{64}$/.test(fmt.digest)) return false;
      if (fmt.location === "local") {
        const path = fmt.path;
        return typeof path === "string" && !!path && !fmt.url && !path.startsWith("/") &&
          !path.includes("\\") && path.split("/").every((part) => !!part && part !== "." && part !== "..");
      }
      if (fmt.location !== "remote" || fmt.path || resource.updatePolicy !== "follow" ||
        !Number.isInteger(resource.intervalSeconds) || resource.intervalSeconds! < 1) return false;
      try {
        const url = new URL(fmt.url || "");
        return url.protocol === "https:" && !!url.hostname && !url.username && !url.password && !url.hash;
      } catch { return false; }
    });
  });
}

function leafConditionError(match: MatchExpression) {
  const value = match.value || "";
  if (!value) return "请输入条件值。";
  if (isGeoCondition(match.op)) {
    const parts = (match.op === "geoip" ? value.replace(/^!/, "") : value).split("@");
    const valid = value.length <= 80 && (match.op === "geosite" || parts.length === 1) &&
      parts.every(part => /^[a-zA-Z0-9][a-zA-Z0-9_-]{0,63}$/.test(part));
    return valid ? undefined : match.op === "geosite"
      ? "请输入分类名，可用 @ 连接多个属性，例如 google@cn@telemetry"
      : "请输入分类名或 !分类名，例如 private 或 !private";
  }
  if (match.op === "ip-version") return ["4", "6"].includes(value) ? undefined : "请选择 IPv4 或 IPv6";
  if (match.op === "application-protocol") return ["http", "tls", "quic"].includes(value) ? undefined : "请选择 HTTP、TLS 或 QUIC";
  if (match.op === "network") return ["tcp", "udp"].includes(value) ? undefined : "请选择 TCP 或 UDP";
  if (match.op === "domain-keyword") {
    return value.length <= 255 && !/[ ,\t\r\n]/.test(value)
      ? undefined
      : "请输入域名中要匹配的关键字，不含空白或英文逗号。";
  }
  if (match.op === "domain-regex") {
    return value.length <= 512 && !/[\t\r\n,]/.test(value)
      ? undefined
      : "请输入不超过 512 个字符的正则表达式，不含英文逗号或换行。";
  }
  if (["destination-port", "source-port", "vless-route"].includes(match.op)) {
    const entries = value.split(",");
    const valid = entries.length <= 64 && entries.every(part => {
      const ports = part.split("-");
      const pattern = match.op === "vless-route" ? /^(0|[1-9][0-9]{0,4})$/ : /^[1-9][0-9]{0,4}$/;
      return ports.length <= 2 && ports.every(port => pattern.test(port) && Number(port) <= 65535) &&
        (ports.length === 1 || Number(ports[0]) <= Number(ports[1]));
    });
    return valid ? undefined : match.op === "vless-route"
      ? "请输入 0–65535 的 VLESS 路由号或范围，用英文逗号分隔"
      : "请输入 1–65535 的端口或范围，用英文逗号分隔，例如 443,8000-8080";
  }
  if (!["ip-cidr", "source-ip-cidr", "local-ip-cidr", "interface-address"].includes(match.op))
    return /[ ,\t\r\n/:()[\]]/.test(value) ? "请输入单个域名，不含空白、端口或网址前缀。" : undefined;
  const parts = value.split("/");
  const ipv4 = (address: string) => {
    const octets = address.split(".");
    return octets.length === 4 && octets.every((part) => /^(0|[1-9][0-9]{0,2})$/.test(part) && Number(part) <= 255);
  };
  const ipv6 = (address: string) => {
    if (!/^[0-9a-fA-F:.]+$/.test(address)) return false;
    let groups = address;
    if (address.includes(".")) {
      const split = address.lastIndexOf(":");
      if (split < 0 || !ipv4(address.slice(split + 1))) return false;
      groups = address.slice(0, split + 1) + "0:0";
    }
    const halves = groups.split("::");
    if (halves.length > 2) return false;
    const words = halves.flatMap((half) => half ? half.split(":") : []);
    if (!words.every((word) => /^[0-9a-fA-F]{1,4}$/.test(word))) return false;
    return halves.length === 2 ? words.length < 8 : words.length === 8;
  };
  if (match.op === "interface-address") {
    const [name, prefix, ...extra] = value.split("=");
    if (!name || name.length > 128 || name.trim() !== name || /[=\/\\\u0000-\u001f\u007f]/.test(name) || !prefix || extra.length) return "请按“网卡名称=IP 网段”填写，例如 eth0=192.0.2.0/24。";
    const [address, bits, ...suffix] = prefix.split("/");
    const max = address.includes(":") ? 128 : 32;
    return suffix.length === 0 && (ipv4(address) || ipv6(address)) && /^(0|[1-9][0-9]{0,2})$/.test(bits || "") && Number(bits) <= max
      ? undefined : "请填写有效的接口 IP 网段，例如 eth0=192.0.2.0/24。";
  }
  const valid = parts.length === 2 && /^(0|[1-9][0-9]*)$/.test(parts[1]) &&
    (ipv4(parts[0]) ? Number(parts[1]) <= 32 : ipv6(parts[0]) && Number(parts[1]) <= 128);
  return valid ? undefined : "请输入有效的 IP 网段，例如 192.0.2.0/24 或 2001:db8::/32。";
}

export function conditionInputError(program: ServerProgram, schemaVersion: string, match: MatchExpression): string | undefined {
  if (!conditionTargetSupported(program, schemaVersion)) return undefined;
  const resources = selectableConditionResources(program);
  function visit(node: MatchExpression, depth: number): string | undefined {
    if (depth > conditionDepthLimit) return "条件嵌套超过 128 层，请减少分组。";
    // Uninterpreted saved content is preserved; the server remains authoritative.
    if (!knownConditionShape(node)) return undefined;
    if (isGeoCondition(node.op) && !["routeweaver/managed-xray", "routeweaver/managed-sing-box"].includes(program.instance.adapterId)) return "此核心不支持 Geo 分类";
    if (["and", "or", "not"].includes(node.op) && !hasStructuredConditions(program)) return undefined;
    if (node.op === "resource" && !supportsRuleResources(program)) return undefined;
    if (["and", "or", "not"].includes(node.op)) {
      if (!node.children?.length) return "请为分组添加条件。";
      if (node.op === "not" && node.children.length !== 1) return "取反必须包含一个条件，请在完整 JSON 中修复。";
      for (const child of node.children) {
        const error = visit(child, depth + 1);
        if (error) return error;
      }
      return undefined;
    }
    if (node.op === "resource" && resources.length === 0) return undefined;
    if (node.op === "resource") return resources.some((resource) => resource.id === node.value) ? undefined : "请选择此监听已有且受支持的规则资源。";
    if (node.op === "server-principal") return program.principals?.some((principal) => principal.subjectId === node.value)
      ? undefined : "请选择此监听已授权的用户。";
    if (node.op === "application-protocol" && !program.listener.sniff) return "请先在监听端点启用流量识别";
    return leafConditionError(node);
  }
  return visit(match, 0);
}
