import { useId, useRef, type ReactNode } from "react";
import { Plus, Trash2 } from "lucide-react";
import { Checkbox } from "@/components/ui/checkbox";
import { Label } from "@/components/ui/label";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { Notice } from "@/ui-patterns/notice";
import { CommaSeparatedInput } from "@/ui-patterns/comma-separated-input";
import { NumericInput } from "@/ui-patterns/numeric-input";
import { newID } from "./model";
import type { ClientInbound, ProfileIR, Runtime, SniffOptions } from "./types";

function TriStateSelect({
  ariaLabel,
  value,
  onChange,
}: {
  ariaLabel: string;
  value: boolean | undefined;
  onChange: (value: boolean | undefined) => void;
}) {
  return (
    <ChoiceSelect
      aria-label={ariaLabel}
      searchable={false}
      clearable
      placeholder="未设置（不输出）"
      value={value === undefined ? undefined : value ? "true" : "false"}
      options={[
        { value: "true", label: "开启" },
        { value: "false", label: "关闭" },
      ]}
      onValueChange={(next) =>
        onChange(next === undefined ? undefined : next === "true")
      }
    />
  );
}

/** Runtime capabilities share a row rhythm; optional parameters belong to that row. */
function RuntimeSetting({
  title,
  description,
  label,
  checked,
  onCheckedChange,
  children,
}: {
  title: string;
  description: string;
  label: string;
  checked: boolean;
  onCheckedChange: (checked: boolean) => void;
  children?: ReactNode;
}) {
  const descriptionID = useId();
  return (
    <div className="runtime-setting-row min-w-0 p-4">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0 space-y-1">
          <h3 className="text-sm font-medium leading-6">{title}</h3>
          <p
            id={descriptionID}
            className="text-sm leading-relaxed text-muted-foreground"
          >
            {description}
          </p>
        </div>
        <Switch
          className="mt-1 shrink-0"
          aria-label={label}
          aria-describedby={descriptionID}
          checked={checked}
          onCheckedChange={onCheckedChange}
        />
      </div>
      {children && (
        <div className="runtime-setting-fields mt-4 min-w-0 space-y-4 border-t pt-4">
          {children}
        </div>
      )}
    </div>
  );
}
// Check the decimal spelling before Number can round away fractional intent.
// Bounded input and exponent work prevent oversized text from growing integers.
export function exactRuntimePort(raw: string): number | undefined {
  if (raw.length > 256) return undefined;
  const match = /^\+?(?:(\d+)(?:\.(\d*))?|\.(\d+))(?:[eE]([+-]?\d{1,3}))?$/.exec(raw);
  if (!match || match[0] !== raw) return undefined;
  const fraction = match[2] ?? match[3] ?? "";
  let digits = ((match[1] || "0") + fraction).replace(/^0+/, "") || "0";
  const shift = Number(match[4] || "0") - fraction.length;
  if (shift < 0) {
    const removed = -shift;
    if (removed >= digits.length || !/^0*$/.test(digits.slice(-removed))) return undefined;
    digits = digits.slice(0, -removed);
  } else {
    if (digits.length + shift > 5) return undefined;
    digits += "0".repeat(shift);
  }
  if (digits.length > 5) return undefined;
  const port = Number(digits);
  return port >= 1 && port <= 65535 ? port : undefined;
}
export function readableRuntimeDNS(dns: ProfileIR["runtime"]["dns"]): boolean {
  if (!dns || typeof dns !== "object" || Array.isArray(dns) || !Array.isArray(dns.servers) ||
    dns.final !== undefined && typeof dns.final !== "string" ||
    dns.rules !== undefined && !Array.isArray(dns.rules)) return false;
  for (const rule of dns.rules || []) {
    if (!rule || typeof rule !== "object" || Array.isArray(rule) ||
      !(rule.match === "domain" || rule.match === "domain-suffix" || rule.match === "domain-keyword" || rule.match === "domain-regex") ||
      typeof rule.domain !== "string" ||
      rule.server !== undefined && typeof rule.server !== "string" ||
      rule.addresses !== undefined && (!Array.isArray(rule.addresses) || !rule.addresses.every((address) => typeof address === "string"))) return false;
    const resolverRule = typeof rule.server === "string" && rule.addresses === undefined;
    const staticRule = rule.server === undefined && Array.isArray(rule.addresses);
    if (!resolverRule && !staticRule) return false;
  }
  return dns.servers.every((server) =>
    !!server && typeof server === "object" && !Array.isArray(server) &&
    typeof server.id === "string" && server.id.length > 0 && typeof server.type === "string" &&
    typeof server.address === "string" && (server.port === undefined || typeof server.port === "number") &&
    (server.path === undefined || typeof server.path === "string") &&
    (server.serverName === undefined || typeof server.serverName === "string") &&
    (server.verifyName === undefined || typeof server.verifyName === "string"),
  );
}

function cleanSniffOptions(opts: SniffOptions): SniffOptions | undefined {
  const next: SniffOptions = {
    ...(opts.forceDNSMapping !== undefined ? { forceDNSMapping: opts.forceDNSMapping } : {}),
    ...(opts.parsePureIP !== undefined ? { parsePureIP: opts.parsePureIP } : {}),
    ...(opts.overrideDestination !== undefined ? { overrideDestination: opts.overrideDestination } : {}),
    ...(opts.skipDomain && opts.skipDomain.length > 0 ? { skipDomain: opts.skipDomain } : {}),
    ...(opts.forceDomain && opts.forceDomain.length > 0 ? { forceDomain: opts.forceDomain } : {}),
  };
  return Object.keys(next).length > 0 ? next : undefined;
}

export function RuntimeEditor({
  value,
  targetAdapterID,
  onChange,
  onRepairDNS,
  numericIDPrefix,
  numericResetKey,
  numericErrors,
  onNumericEdit,
  onClearNumericError,
}: {
  value: Pick<ProfileIR, "runtime">;
  targetAdapterID: string;
  onChange: (value: Pick<ProfileIR, "runtime">) => void;
  onRepairDNS: () => void;
  numericIDPrefix: string;
  numericResetKey: number;
  numericErrors: Record<string, boolean>;
  onNumericEdit: (key: string, raw: string, optional?: boolean) => void;
  onClearNumericError?: (key?: string) => void;
}) {
  const runtime = value.runtime;
  const defaultDNS = useRef<HTMLButtonElement>(null);
  const dnsIssueID = useId();
  // JSON drafts may violate the static IR type. Interpret only representable
  // shapes; never filter bad rows, coerce values, or replace the saved intent.
  const dns = runtime.dns;
  const readableDNS = readableRuntimeDNS(dns);
  const missingDefaultDNS =
    readableDNS &&
    (!dns!.final || !dns!.servers.some((server) => server.id === dns!.final));
  const update = (patch: Partial<ProfileIR["runtime"]>) =>
    onChange({ runtime: { ...runtime, ...patch } });
  const updateSniffOptions = (patch: Partial<SniffOptions>) =>
    update({
      sniffOptions: cleanSniffOptions({ ...(runtime.sniffOptions || {}), ...patch }),
    });
  const dnsServerOptions = (readableDNS ? dns!.servers : []).map((s) => ({
    value: s.id,
    label: s.address ? `${s.type}://${s.address}${s.port ? `:${s.port}` : ""}` : "未填写地址",
  }));

  const hasMixedPort =
    (runtime.mixedPort ?? 0) > 0 || Boolean(numericErrors["mixed-port"]);
  const inbounds = runtime.inbounds || [];
  const hasAnyInbound =
    hasMixedPort || Boolean(runtime.tun?.enabled) || inbounds.length > 0;
  const hasAnyRuntimeSetting =
    hasAnyInbound ||
    runtime.dns !== undefined ||
    Boolean(runtime.sniff) ||
    Boolean(runtime.bindAddress) ||
    runtime.allowLan !== undefined ||
    runtime.mode !== undefined ||
    runtime.logLevel !== undefined ||
    runtime.ipv6 !== undefined ||
    runtime.unifiedDelay !== undefined ||
    runtime.tcpConcurrent !== undefined ||
    runtime.globalClientFingerprint !== undefined ||
    runtime.findProcessMode !== undefined ||
    runtime.storeSelected !== undefined ||
    runtime.storeFakeIP !== undefined ||
    Boolean(runtime.tailscale?.enabled);

  const updateInbound = (index: number, next: ClientInbound) => {
    const copy = inbounds.map((item, i) => (i === index ? next : item));
    update({ inbounds: copy.length > 0 ? copy : undefined });
  };

  const removeInbound = (index: number) => {
    const removed = inbounds[index];
    if (removed) onClearNumericError?.(`inbound-port-${removed.id}`);
    const copy = inbounds.filter((_, i) => i !== index);
    update({ inbounds: copy.length > 0 ? copy : undefined });
  };

  const addInbound = () => {
    const id = newID("inb");
    const nextPort = 7891 + inbounds.filter((item) => item.type !== "tun").length;
    const entry: ClientInbound = {
      id,
      type: "mixed",
      tag: `in-${inbounds.length + 1}`,
      listen: "127.0.0.1",
      port: nextPort <= 65535 ? nextPort : 7891,
    };
    update({ inbounds: [...inbounds, entry] });
  };

  return (
    <>
      <div className="mb-3 flex flex-wrap items-center justify-between gap-3 rounded-lg border bg-muted/20 px-4 py-2.5 text-xs text-muted-foreground">
        <span>
          {!hasAnyInbound && runtime.dns === undefined
            ? "当前未配置任何入站监听与 DNS，下发配置时将省略入站与 DNS 字段，由客户端自身接管。"
            : !hasAnyInbound
              ? "当前未配置任何入站监听，下发配置时将省略入站字段，由客户端自身接管。"
              : "各项入站与运行能力彼此正交；关闭或留空的项在编译时自动省略。"}
        </span>
        {hasAnyRuntimeSetting && (
          <ActionButton
            type="button"
            variant="outline"
            size="sm"
            onClick={() => {
              onClearNumericError?.();
              onChange({ runtime: { mixedPort: 0 } });
            }}
          >
            清空全部运行与入站配置
          </ActionButton>
        )}
      </div>
      <div
        role="group"
        aria-label="客户端网络能力"
        className="runtime-settings-group divide-y rounded-lg border bg-card"
      >
        <div className="runtime-port-row flex min-w-0 flex-wrap items-center justify-between gap-x-6 gap-y-3 p-4">
          <div className="min-w-0 space-y-1">
            {hasMixedPort ? (
              <label
                htmlFor={`${numericIDPrefix}mixed-port`}
                className="text-sm font-medium leading-6"
              >
                本地混合代理端口
              </label>
            ) : (
              <h3 className="text-sm font-medium leading-6">本地混合代理端口</h3>
            )}
            <p className="text-sm leading-relaxed text-muted-foreground">
              {hasMixedPort
                ? "客户端在本机提供的默认 HTTP 与 SOCKS 混合监听端口。"
                : "已关闭默认混合代理端口，不下发默认端口字段。"}
            </p>
          </div>
          <div className="flex items-center gap-3">
            {hasMixedPort && (
              <NumericInput
                className="w-32 font-mono tabular-nums"
                value={runtime.mixedPort}
                min={1}
                max={65535}
                resetKey={numericResetKey}
                id={`${numericIDPrefix}mixed-port`}
                aria-invalid={numericErrors["mixed-port"] || undefined}
                onInputText={(raw) => {
                  onNumericEdit("mixed-port", raw);
                  const mixedPort = exactRuntimePort(raw);
                  if (mixedPort !== undefined) update({ mixedPort });
                }}
              />
            )}
            <Switch
              aria-label="启用本地混合代理端口"
              checked={hasMixedPort}
              onCheckedChange={(enabled) => {
                if (!enabled) {
                  onClearNumericError?.("mixed-port");
                  update({ mixedPort: 0 });
                } else {
                  update({ mixedPort: 7890 });
                }
              }}
            />
          </div>
        </div>
        <div className="runtime-setting-row min-w-0 space-y-4 p-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div className="min-w-0 space-y-1">
              <h3 className="text-sm font-medium leading-6">
                自定义入站监听（{inbounds.length}）
              </h3>
              <p className="text-sm leading-relaxed text-muted-foreground">
                按需组合多个 Mixed / HTTP / SOCKS5 / TUN 入站（0 项即不下发额外入站）。自动映射至 sing-box inbounds、Mihomo listeners / tun 与 Surge 监听设置。
              </p>
            </div>
            <ActionButton
              type="button"
              variant="outline"
              size="sm"
              leadingIcon={<Plus aria-hidden="true" />}
              disabled={inbounds.length >= 16}
              onClick={addInbound}
            >
              添加入站
            </ActionButton>
          </div>
          {inbounds.length > 0 && (
            <div className="space-y-3">
              {inbounds.map((inbound, index) => {
                const isTun = inbound.type === "tun";
                return (
                  <div
                    key={inbound.id}
                    className="relative space-y-3 rounded-md border bg-muted/30 p-3.5 pr-12"
                  >
                    <ActionButton
                      type="button"
                      className="absolute right-2 top-2"
                      size="icon-sm"
                      variant="ghost"
                      aria-label={`删除入站 ${index + 1}`}
                      leadingIcon={<Trash2 aria-hidden="true" />}
                      onClick={() => removeInbound(index)}
                    />
                    <div className="grid min-w-0 gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-4">
                      <label className="grid min-w-0 gap-1.5 text-sm font-medium">
                        入站类型
                        <ChoiceSelect
                          aria-label={`入站类型 ${index + 1}`}
                          searchable={false}
                          value={inbound.type}
                          options={[
                            { value: "mixed", label: "Mixed（HTTP + SOCKS5）" },
                            { value: "http", label: "HTTP" },
                            { value: "socks", label: "SOCKS5" },
                            { value: "tun", label: "TUN 虚拟网卡" },
                          ]}
                          onValueChange={(nextType) => {
                            if (!nextType) return;
                            const typed = nextType as ClientInbound["type"];
                            if (typed === "tun") {
                              onClearNumericError?.(`inbound-port-${inbound.id}`);
                              updateInbound(index, {
                                id: inbound.id,
                                type: "tun",
                                tag: inbound.tag,
                                sniff: inbound.sniff,
                                httpProxy: inbound.httpProxy,
                                tun: inbound.tun || {
                                  enabled: true,
                                  addresses: ["172.19.0.1/30"],
                                  autoRoute: true,
                                },
                              });
                            } else {
                              updateInbound(index, {
                                id: inbound.id,
                                type: typed,
                                tag: inbound.tag,
                                listen: inbound.listen || "127.0.0.1",
                                port: inbound.port || 7891 + index,
                                sniff: inbound.sniff,
                                ...(typed === "socks"
                                  ? {}
                                  : { setSystemProxy: inbound.setSystemProxy }),
                              });
                            }
                          }}
                        />
                      </label>
                      <label className="grid min-w-0 gap-1.5 text-sm font-medium">
                        标识（tag / name）
                        <Input
                          aria-label={`入站标识 ${index + 1}`}
                          value={inbound.tag || ""}
                          placeholder={`rw-in-${inbound.id}`}
                          onChange={(e) =>
                            updateInbound(index, {
                              ...inbound,
                              tag: e.target.value.trim() || undefined,
                            })
                          }
                        />
                      </label>
                      {!isTun ? (
                        <>
                          <label className="grid min-w-0 gap-1.5 text-sm font-medium">
                            监听地址
                            <Input
                              aria-label={`入站监听地址 ${index + 1}`}
                              value={inbound.listen || ""}
                              placeholder="127.0.0.1 或 *"
                              onChange={(e) =>
                                updateInbound(index, {
                                  ...inbound,
                                  listen: e.target.value.trim() || undefined,
                                })
                              }
                            />
                          </label>
                          <label className="grid min-w-0 gap-1.5 text-sm font-medium">
                            监听端口
                            <NumericInput
                              aria-label={`入站端口 ${index + 1}`}
                              className="font-mono tabular-nums"
                              value={inbound.port}
                              min={1}
                              max={65535}
                              resetKey={numericResetKey}
                              id={`${numericIDPrefix}inbound-port-${inbound.id}`}
                              aria-invalid={
                                numericErrors[`inbound-port-${inbound.id}`] ||
                                undefined
                              }
                              onInputText={(raw) => {
                                onNumericEdit(`inbound-port-${inbound.id}`, raw);
                                const port = exactRuntimePort(raw);
                                if (port !== undefined) {
                                  updateInbound(index, { ...inbound, port });
                                }
                              }}
                            />
                          </label>
                        </>
                      ) : (
                        <>
                          <label className="grid min-w-0 gap-1.5 text-sm font-medium">
                            TUN 网卡地址（CIDR）
                            <CommaSeparatedInput
                              aria-label={`入站 TUN 地址 ${index + 1}`}
                              value={inbound.tun?.addresses || ["172.19.0.1/30"]}
                              placeholder="172.19.0.1/30"
                              parse={(raw) =>
                                raw
                                  .split(/[,\s]+/)
                                  .map((s) => s.trim())
                                  .filter(Boolean)
                              }
                              onValuesChange={(addresses) =>
                                updateInbound(index, {
                                  ...inbound,
                                  tun: {
                                    enabled: true,
                                    autoRoute: inbound.tun?.autoRoute ?? true,
                                    ...inbound.tun,
                                    addresses,
                                  },
                                })
                              }
                            />
                          </label>
                          <label className="grid min-w-0 gap-1.5 text-sm font-medium">
                            协议栈（stack）
                            <ChoiceSelect
                              aria-label={`入站 TUN 协议栈 ${index + 1}`}
                              searchable={false}
                              clearable
                              placeholder="默认（system）"
                              value={inbound.tun?.stack}
                              options={[
                                { value: "system", label: "system" },
                                { value: "gvisor", label: "gvisor" },
                                { value: "mixed", label: "mixed" },
                              ]}
                              onValueChange={(stack) =>
                                updateInbound(index, {
                                  ...inbound,
                                  tun: {
                                    enabled: true,
                                    addresses: inbound.tun?.addresses || [
                                      "172.19.0.1/30",
                                    ],
                                    autoRoute: inbound.tun?.autoRoute ?? true,
                                    ...inbound.tun,
                                    stack:
                                      stack as NonNullable<Runtime["tun"]>["stack"],
                                  },
                                })
                              }
                            />
                          </label>
                        </>
                      )}
                    </div>
                    <div className="flex flex-wrap items-center gap-x-5 gap-y-2 text-xs">
                      <Label className="inline-flex items-center gap-2 text-xs font-normal">
                        <Checkbox
                          aria-label={`入站嗅探 ${index + 1}`}
                          checked={!!inbound.sniff}
                          onCheckedChange={(checked) =>
                            updateInbound(index, {
                              ...inbound,
                              sniff: checked === true ? true : undefined,
                            })
                          }
                        />
                        启用协议嗅探（sniff）
                      </Label>
                      {!isTun && inbound.type !== "socks" && (
                        <Label className="inline-flex items-center gap-2 text-xs font-normal">
                          <Checkbox
                            aria-label={`入站系统代理 ${index + 1}`}
                            checked={!!inbound.setSystemProxy}
                            onCheckedChange={(checked) =>
                              updateInbound(index, {
                                ...inbound,
                                setSystemProxy:
                                  checked === true ? true : undefined,
                              })
                            }
                          />
                          自动设为系统代理（sing-box）
                        </Label>
                      )}
                      {isTun && (
                        <>
                          <Label className="inline-flex items-center gap-2 text-xs font-normal">
                            <Checkbox
                              aria-label={`入站自动路由 ${index + 1}`}
                              checked={inbound.tun?.autoRoute ?? true}
                              onCheckedChange={(checked) =>
                                updateInbound(index, {
                                  ...inbound,
                                  tun: {
                                    enabled: true,
                                    addresses: inbound.tun?.addresses || [
                                      "172.19.0.1/30",
                                    ],
                                    ...inbound.tun,
                                    autoRoute: checked === true,
                                  },
                                })
                              }
                            />
                            自动路由（auto-route）
                          </Label>
                          <Label className="inline-flex items-center gap-2 text-xs font-normal">
                            <Checkbox
                              aria-label={`入站平台代理 ${index + 1}`}
                              checked={!!inbound.httpProxy}
                              onCheckedChange={(checked) =>
                                updateInbound(index, {
                                  ...inbound,
                                  httpProxy: checked === true ? true : undefined,
                                })
                              }
                            />
                            附带平台本地 HTTP 代理（sing-box）
                          </Label>
                        </>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>
        <div className="runtime-setting-row min-w-0 space-y-4 p-4">
          <div className="space-y-1">
            <h3 className="text-sm font-medium leading-6">基础与连接选项</h3>
            <p className="text-sm leading-relaxed text-muted-foreground">
              仅当显式配置时才输出到客户端配置；留空或未设置的字段不会由渲染器注入默认值。
            </p>
          </div>
          <div className="grid min-w-0 gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-3">
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              监听地址（bind-address）
              <Input
                aria-label="监听地址"
                value={runtime.bindAddress || ""}
                placeholder="留空不输出，如 127.0.0.1 或 *"
                onChange={(e) =>
                  update({ bindAddress: e.target.value.trim() || undefined })
                }
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              允许局域网连接（allow-lan）
              <TriStateSelect
                ariaLabel="允许局域网连接"
                value={runtime.allowLan}
                onChange={(allowLan) => update({ allowLan })}
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              运行模式（mode）
              <ChoiceSelect
                aria-label="运行模式"
                searchable={false}
                clearable
                placeholder="未设置（不输出）"
                value={runtime.mode}
                options={[
                  { value: "rule", label: "规则（rule）" },
                  { value: "global", label: "全局（global）" },
                  { value: "direct", label: "直连（direct）" },
                ]}
                onValueChange={(mode) =>
                  update({ mode: mode as Runtime["mode"] })
                }
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              日志级别（log-level）
              <ChoiceSelect
                aria-label="日志级别"
                searchable={false}
                clearable
                placeholder="未设置（不输出）"
                value={runtime.logLevel}
                options={[
                  { value: "debug", label: "debug" },
                  { value: "info", label: "info" },
                  { value: "warn", label: "warn" },
                  { value: "warning", label: "warning" },
                  { value: "error", label: "error" },
                  { value: "silent", label: "silent" },
                ]}
                onValueChange={(logLevel) =>
                  update({ logLevel: logLevel as Runtime["logLevel"] })
                }
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              IPv6 支持（ipv6）
              <TriStateSelect
                ariaLabel="IPv6 支持"
                value={runtime.ipv6}
                onChange={(ipv6) => update({ ipv6 })}
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              统一延迟测速（unified-delay）
              <TriStateSelect
                ariaLabel="统一延迟测速"
                value={runtime.unifiedDelay}
                onChange={(unifiedDelay) => update({ unifiedDelay })}
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              TCP 并发连接（tcp-concurrent）
              <TriStateSelect
                ariaLabel="TCP 并发连接"
                value={runtime.tcpConcurrent}
                onChange={(tcpConcurrent) => update({ tcpConcurrent })}
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              全局 TLS 指纹（global-client-fingerprint）
              <ChoiceSelect
                aria-label="全局 TLS 指纹"
                searchable={false}
                clearable
                placeholder="未设置（不输出）"
                value={runtime.globalClientFingerprint}
                options={[
                  { value: "chrome", label: "chrome" },
                  { value: "firefox", label: "firefox" },
                  { value: "safari", label: "safari" },
                  { value: "ios", label: "ios" },
                  { value: "android", label: "android" },
                  { value: "edge", label: "edge" },
                  { value: "360", label: "360" },
                  { value: "qq", label: "qq" },
                  { value: "random", label: "random" },
                ]}
                onValueChange={(globalClientFingerprint) =>
                  update({
                    globalClientFingerprint:
                      globalClientFingerprint as Runtime["globalClientFingerprint"],
                  })
                }
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              进程匹配模式（find-process-mode）
              <ChoiceSelect
                aria-label="进程匹配模式"
                searchable={false}
                clearable
                placeholder="未设置（不输出）"
                value={runtime.findProcessMode}
                options={[
                  { value: "strict", label: "strict" },
                  { value: "always", label: "always" },
                  { value: "off", label: "off" },
                ]}
                onValueChange={(findProcessMode) =>
                  update({
                    findProcessMode:
                      findProcessMode as Runtime["findProcessMode"],
                  })
                }
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              持久化节点选择（store-selected）
              <TriStateSelect
                ariaLabel="持久化节点选择"
                value={runtime.storeSelected}
                onChange={(storeSelected) => update({ storeSelected })}
              />
            </label>
            <label className="grid min-w-0 gap-2 text-sm font-medium">
              持久化 Fake-IP 缓存（store-fake-ip）
              <TriStateSelect
                ariaLabel="持久化 Fake-IP 缓存"
                value={runtime.storeFakeIP}
                onChange={(storeFakeIP) => update({ storeFakeIP })}
              />
            </label>
          </div>
        </div>
        <RuntimeSetting
          title="DNS 解析"
          description="配置上游 DNS 服务器、引导/直连/备用策略与分域名解析规则。"
          checked={runtime.dns !== undefined}
          label="启用 DNS"
          onCheckedChange={(enabled) => {
            const id = newID("dns");
            update({
              dns: enabled
                ? {
                    servers: [
                      {
                        id,
                        type: "tls",
                        address: "1.1.1.1",
                      },
                    ],
                    final: id,
                  }
                : undefined,
            });
          }}
        >
          {runtime.dns !== undefined && !readableDNS && (
            <Notice
              tone="warning"
              title="DNS 结构无法读取"
              action={
                <ActionButton variant="outline" onClick={onRepairDNS}>
                  修复 DNS JSON
                </ActionButton>
              }
            >
              原始内容保留在当前草稿中，请在配置意图 JSON 中修复后再保存。
            </Notice>
          )}
          {readableDNS && runtime.dns && (
            <>
              {runtime.dns.servers.map((server, index) => (
                <div
                  className="dns-row relative grid gap-x-4 gap-y-3 rounded-md bg-muted/40 p-4 pr-14 sm:grid-cols-2 lg:grid-cols-3"
                  key={server.id}
                >
                  <label className="grid min-w-0 gap-2 text-sm font-medium">
                    传输协议
                    <ChoiceSelect
                      aria-label={`DNS 传输协议 ${index + 1}`}
                      value={server.type}
                      options={["udp", "tcp", "tls", "https", "quic", "http3"].map((value) => ({
                        value,
                        label: value === "http3" ? "HTTP/3（sing-box、Mihomo）" : value.toUpperCase(),
                      }))}
                      onValueChange={(type) => {
                        if (type === undefined) return;
                        return update({
                          dns: {
                            ...runtime.dns!,
                            servers: runtime.dns!.servers.map((s, i) =>
                              i === index ? {
                                ...s,
                                type,
                                path: ["https", "http3"].includes(type) ? s.path : undefined,
                                serverName: ["tls", "https", "quic", "http3"].includes(type) ? s.serverName : undefined,
                                verifyName: ["tls", "https", "quic", "http3"].includes(type) ? s.verifyName : undefined,
                              } : s,
                            ),
                          },
                        });
                      }}
                    />
                  </label>
                  <label className="grid min-w-0 gap-2 text-sm font-medium">
                    服务器地址
                    <Input
                      value={server.address}
                      aria-label={`DNS 服务器 ${index + 1}`}
                      placeholder="1.1.1.1"
                      onChange={(e) =>
                        update({
                          dns: {
                            ...runtime.dns!,
                            servers: runtime.dns!.servers.map((s, i) =>
                              i === index
                                ? { ...s, address: e.target.value }
                                : s,
                            ),
                          },
                        })
                      }
                    />
                  </label>
                  <label className="grid min-w-0 gap-2 text-sm font-medium">
                    端口
                    <NumericInput
                      aria-label={`DNS 端口 ${index + 1}`}
                      value={server.port}
                      placeholder={["https", "http3"].includes(server.type) ? "443" : ["tls", "quic"].includes(server.type) ? "853" : "53"}
                      min={1}
                      max={65535}
                      resetKey={numericResetKey}
                      id={`${numericIDPrefix}dns-${server.id}`}
                      aria-invalid={numericErrors[`dns-${server.id}`] || undefined}
                      onInputText={(raw) => {
                        onNumericEdit(`dns-${server.id}`, raw, true);
                        if (raw.trim() === "") {
                          update({
                            dns: {
                              ...runtime.dns!,
                              servers: runtime.dns!.servers.map((s, i) =>
                                i === index ? { ...s, port: undefined } : s,
                              ),
                            },
                          });
                          return;
                        }
                        const port = exactRuntimePort(raw);
                        if (port === undefined) return;
                        update({
                          dns: {
                            ...runtime.dns!,
                            servers: runtime.dns!.servers.map((s, i) =>
                              i === index ? { ...s, port } : s,
                            ),
                          },
                        });
                      }}
                    />
                  </label>
                  {["tls", "https", "quic", "http3"].includes(server.type) && (
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      TLS 服务器名称（sing-box）
                      <Input
                        aria-label={`DNS 证书域名 ${index + 1}`}
                        value={server.serverName || ""}
                        placeholder="留空时按服务器 IP 验证"
                        onChange={(event) => update({
                          dns: {
                            ...runtime.dns!,
                            servers: runtime.dns!.servers.map((item, i) =>
                              i === index ? {
                                ...item,
                                serverName: event.target.value || undefined,
                                verifyName: event.target.value ? undefined : item.verifyName,
                              } : item,
                            ),
                          },
                        })}
                      />
                    </label>
                  )}
                  {["tls", "https", "quic", "http3"].includes(server.type) && (
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      仅校验证书域名（Mihomo）
                      <Input
                        aria-label={`DNS 证书校验域名 ${index + 1}`}
                        value={server.verifyName || ""}
                        placeholder="留空时按服务器 IP 验证"
                        onChange={(event) => update({
                          dns: {
                            ...runtime.dns!,
                            servers: runtime.dns!.servers.map((item, i) =>
                              i === index ? {
                                ...item,
                                verifyName: event.target.value || undefined,
                                serverName: event.target.value ? undefined : item.serverName,
                              } : item,
                            ),
                          },
                        })}
                      />
                    </label>
                  )}
                  {["https", "http3"].includes(server.type) && (
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      查询路径
                      <Input
                        aria-label={`DNS 查询路径 ${index + 1}`}
                        value={server.path || ""}
                        placeholder="/dns-query"
                        onChange={(event) => update({
                          dns: {
                            ...runtime.dns!,
                            servers: runtime.dns!.servers.map((item, i) =>
                              i === index ? { ...item, path: event.target.value || undefined } : item,
                            ),
                          },
                        })}
                      />
                    </label>
                  )}
                  <ActionButton
                    className="absolute right-2 top-2"
                    size="icon-sm"
                    aria-label={`删除 DNS ${index + 1}`}
                    leadingIcon={<Trash2 aria-hidden="true" />}
                    onClick={() =>
                      update({
                        dns: {
                          ...runtime.dns!,
                          servers: runtime.dns!.servers.filter(
                            (_, i) => i !== index,
                          ),
                        },
                      })
                    }
                    variant="ghost"
                  />
                </div>
              ))}
              <ActionButton
                leadingIcon={<Plus aria-hidden="true" />}
                onClick={() =>
                  update({
                    dns: {
                      ...runtime.dns!,
                      servers: [
                        ...runtime.dns!.servers,
                        {
                          id: newID("dns"),
                          type: "tls",
                          address: "",
                        },
                      ],
                    },
                  })
                }
                variant="outline"
                size="sm"
              >
                添加 DNS
              </ActionButton>
              <div className="grid min-w-0 gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-3">
                <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                  默认 DNS
                  <ChoiceSelect
                    ref={defaultDNS}
                    aria-label="默认 DNS"
                    aria-invalid={missingDefaultDNS || undefined}
                    aria-describedby={missingDefaultDNS ? dnsIssueID : undefined}
                    selectedLabel={missingDefaultDNS
                      ? runtime.dns.final
                        ? `已缺失：${runtime.dns.final}`
                        : "尚未选择默认 DNS"
                      : undefined}
                    value={runtime.dns.final}
                    options={runtime.dns.servers.map((s) => ({
                      value: s.id,
                      label: s.address || "未填写地址",
                    }))}
                    onValueChange={(final) => {
                      if (final === undefined) return;
                      return update({ dns: { ...runtime.dns!, final } });
                    }}
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  引导 / 节点域名 DNS（bootstrap）
                  <ChoiceSelect
                    aria-label="引导 DNS"
                    clearable
                    placeholder="未设置（不输出）"
                    value={runtime.dns.bootstrap}
                    options={dnsServerOptions}
                    onValueChange={(bootstrap) =>
                      update({ dns: { ...runtime.dns!, bootstrap } })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  直连域名 DNS（direct）
                  <ChoiceSelect
                    aria-label="直连 DNS"
                    clearable
                    placeholder="未设置（不输出）"
                    value={runtime.dns.direct}
                    options={dnsServerOptions}
                    onValueChange={(direct) =>
                      update({ dns: { ...runtime.dns!, direct } })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  备用 DNS（fallback）
                  <MultiChoice
                    aria-label="备用 DNS"
                    placeholder="未设置（不输出）"
                    value={runtime.dns.fallback || []}
                    options={dnsServerOptions}
                    onValueChange={(fallback) =>
                      update({
                        dns: {
                          ...runtime.dns!,
                          fallback: fallback.length > 0 ? fallback : undefined,
                        },
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  增强模式（mode）
                  <ChoiceSelect
                    aria-label="DNS 增强模式"
                    searchable={false}
                    clearable
                    placeholder="未设置（不输出）"
                    value={runtime.dns.mode}
                    options={[
                      { value: "redir-host", label: "redir-host" },
                      { value: "fake-ip", label: "fake-ip" },
                    ]}
                    onValueChange={(mode) =>
                      update({
                        dns: {
                          ...runtime.dns!,
                          mode: mode as NonNullable<Runtime["dns"]>["mode"],
                        },
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  解析策略（strategy，sing-box）
                  <ChoiceSelect
                    aria-label="DNS 解析策略"
                    searchable={false}
                    clearable
                    placeholder="未设置（不输出）"
                    value={runtime.dns.strategy}
                    options={[
                      { value: "prefer-ipv4", label: "prefer-ipv4" },
                      { value: "prefer-ipv6", label: "prefer-ipv6" },
                      { value: "ipv4-only", label: "ipv4-only" },
                      { value: "ipv6-only", label: "ipv6-only" },
                    ]}
                    onValueChange={(strategy) =>
                      update({
                        dns: {
                          ...runtime.dns!,
                          strategy: strategy as NonNullable<Runtime["dns"]>["strategy"],
                        },
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  Fake-IP 网段（fake-ip-range）
                  <Input
                    aria-label="Fake-IP 网段"
                    value={runtime.dns.fakeIPRange || ""}
                    placeholder="留空不输出，如 198.18.0.1/16"
                    onChange={(e) =>
                      update({
                        dns: {
                          ...runtime.dns!,
                          fakeIPRange: e.target.value.trim() || undefined,
                        },
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  Fake-IP 过滤域名（逗号分隔）
                  <CommaSeparatedInput
                    aria-label="Fake-IP 过滤域名"
                    value={runtime.dns.fakeIPFilter || []}
                    placeholder="+.lan, +.local, +.msftconnecttest.com"
                    parse={(raw) =>
                      raw
                        .split(/[,\n]+/)
                        .map((s) => s.trim())
                        .filter(Boolean)
                    }
                    onValuesChange={(fakeIPFilter) =>
                      update({
                        dns: {
                          ...runtime.dns!,
                          fakeIPFilter:
                            fakeIPFilter.length > 0 ? fakeIPFilter : undefined,
                        },
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  DNS IPv6 解析
                  <TriStateSelect
                    ariaLabel="DNS IPv6 解析"
                    value={runtime.dns.ipv6}
                    onChange={(ipv6) =>
                      update({ dns: { ...runtime.dns!, ipv6 } })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  使用配置 Hosts（use-hosts）
                  <TriStateSelect
                    ariaLabel="使用配置 Hosts"
                    value={runtime.dns.useHosts}
                    onChange={(useHosts) =>
                      update({ dns: { ...runtime.dns!, useHosts } })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  使用系统 Hosts（use-system-hosts）
                  <TriStateSelect
                    ariaLabel="使用系统 Hosts"
                    value={runtime.dns.useSystemHosts}
                    onChange={(useSystemHosts) =>
                      update({ dns: { ...runtime.dns!, useSystemHosts } })
                    }
                  />
                </label>
              </div>
              <Label className="inline-flex items-center gap-2 text-sm">
                <Checkbox
                  checked={!!runtime.dns.respectRules}
                  onCheckedChange={(checked) =>
                    update({
                      dns: {
                        ...runtime.dns!,
                        respectRules: checked === true ? true : undefined,
                      },
                    })
                  }
                />
                DNS 连接遵循分流规则（respect-rules，需先选择引导 DNS）
              </Label>
              {missingDefaultDNS && (
                <Notice
                  id={dnsIssueID}
                  tone="warning"
                  title="默认 DNS 不可用"
                  action={
                    <ActionButton
                      variant="outline"
                      onClick={() => defaultDNS.current?.focus()}
                    >
                      重新选择默认 DNS
                    </ActionButton>
                  }
                >
                  {runtime.dns.servers.length
                    ? "请选择现有服务器。可先保存草稿，检查通过后才能发布。"
                    : "请先添加 DNS 服务器，再选择默认 DNS。可先保存草稿，检查通过后才能发布。"}
                </Notice>
              )}
              <section className="grid min-w-0 gap-3" aria-label="按域名选择 DNS">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h4 className="text-sm font-medium">域名解析规则</h4>
                  <ActionButton
                    leadingIcon={<Plus aria-hidden="true" />}
                    variant="outline"
                    size="sm"
                    onClick={() => update({ dns: { ...runtime.dns!, rules: [...(runtime.dns!.rules || []), { match: "domain-suffix", domain: "", server: runtime.dns!.final }] } })}
                  >添加规则</ActionButton>
                </div>
                {(runtime.dns.rules || []).map((rule, index) => (
                  <div key={index} className="grid min-w-0 gap-3 rounded-md bg-muted/40 p-3 sm:grid-cols-2 lg:grid-cols-[minmax(0,0.9fr)_minmax(0,1.1fr)_minmax(0,1.4fr)_minmax(0,1fr)_auto]">
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      处理方式
                      <ChoiceSelect
                        aria-label={`DNS 处理方式 ${index + 1}`}
                        value={rule.addresses !== undefined ? "static" : "resolver"}
                        options={[{ value: "resolver", label: "使用解析器" }, { value: "static", label: "返回固定 IP" }]}
                        onValueChange={(mode) => update({ dns: { ...runtime.dns!, rules: (runtime.dns!.rules || []).map((item, i) => i === index
                          ? mode === "static"
                            ? { ...item, match: "domain", server: undefined, addresses: item.addresses !== undefined ? item.addresses : [""] }
                            : { ...item, server: item.server || runtime.dns!.final, addresses: undefined }
                          : item) } })}
                      />
                    </label>
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      匹配方式
                      <ChoiceSelect
                        aria-label={`DNS 匹配方式 ${index + 1}`}
                        value={rule.match}
                        options={[{ value: "domain", label: "精确域名" }, { value: "domain-suffix", label: "域名及其子域名", disabled: rule.addresses !== undefined }, { value: "domain-keyword", label: "域名包含关键词（Xray / sing-box）", disabled: rule.addresses !== undefined }, { value: "domain-regex", label: "域名正则表达式（Xray / sing-box）", disabled: targetAdapterID === "mihomo" || rule.addresses !== undefined }]}
                        onValueChange={(match) => match && update({ dns: { ...runtime.dns!, rules: (runtime.dns!.rules || []).map((item, i) => i === index ? { ...item, match: match as "domain" | "domain-suffix" | "domain-keyword" | "domain-regex" } : item) } })}
                      />
                    </label>
                    <label className="grid min-w-0 gap-2 text-sm font-medium">
                      域名
                      <Input aria-label={`DNS 匹配域名 ${index + 1}`} value={rule.domain} placeholder="example.com" onChange={(event) => update({ dns: { ...runtime.dns!, rules: (runtime.dns!.rules || []).map((item, i) => i === index ? { ...item, domain: event.target.value } : item) } })} />
                    </label>
                    {rule.addresses !== undefined ? <label className="grid min-w-0 gap-2 text-sm font-medium">
                      固定 IP（逗号分隔）
                      <CommaSeparatedInput aria-label={`DNS 固定 IP ${index + 1}`} value={rule.addresses} placeholder="192.0.2.10, 2001:db8::10" parse={(raw) => (raw.trim() ? raw.split(/[,\s]+/).filter(Boolean) : [""])} onValuesChange={(addresses) => update({ dns: { ...runtime.dns!, rules: (runtime.dns!.rules || []).map((item, i) => i === index ? { ...item, addresses } : item) } })} />
                    </label> : <label className="grid min-w-0 gap-2 text-sm font-medium">
                      使用解析器
                      <ChoiceSelect
                        aria-label={`DNS 规则解析器 ${index + 1}`}
                        value={rule.server}
                        options={(runtime.dns?.servers || []).map((server) => ({ value: server.id, label: server.address || "未填写地址" }))}
                        onValueChange={(server) => server && update({ dns: { ...runtime.dns!, rules: (runtime.dns!.rules || []).map((item, i) => i === index ? { ...item, server } : item) } })}
                      />
                    </label>}
                    <ActionButton className="self-end justify-self-end" aria-label={`删除 DNS 规则 ${index + 1}`} variant="ghost" leadingIcon={<Trash2 aria-hidden="true" />} onClick={() => update({ dns: { ...runtime.dns!, rules: (runtime.dns!.rules || []).filter((_, i) => i !== index) } })} />
                  </div>
                ))}
              </section>
            </>
          )}
        </RuntimeSetting>
        <RuntimeSetting
          title="流量嗅探"
          description="从连接数据包中识别目标域名与协议，供分流规则匹配。"
          label="启用流量嗅探"
          checked={!!runtime.sniff}
          onCheckedChange={(sniff) => update({ sniff })}
        >
          {runtime.sniff && (
            <div className="grid min-w-0 gap-x-4 gap-y-3 sm:grid-cols-2">
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                强制 DNS 映射（force-dns-mapping）
                <TriStateSelect
                  ariaLabel="强制 DNS 映射"
                  value={runtime.sniffOptions?.forceDNSMapping}
                  onChange={(forceDNSMapping) =>
                    updateSniffOptions({ forceDNSMapping })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                解析纯 IP 流量（parse-pure-ip）
                <TriStateSelect
                  ariaLabel="解析纯 IP 流量"
                  value={runtime.sniffOptions?.parsePureIP}
                  onChange={(parsePureIP) =>
                    updateSniffOptions({ parsePureIP })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                覆写目标地址（override-destination，关闭以兼容 HTTPDNS）
                <TriStateSelect
                  ariaLabel="覆写目标地址"
                  value={runtime.sniffOptions?.overrideDestination}
                  onChange={(overrideDestination) =>
                    updateSniffOptions({ overrideDestination })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                跳过嗅探域名（逗号分隔）
                <CommaSeparatedInput
                  aria-label="跳过嗅探域名"
                  value={runtime.sniffOptions?.skipDomain || []}
                  placeholder="Mijia Cloud, +.push.apple.com"
                  parse={(raw) =>
                    raw
                      .split(/[,\n]+/)
                      .map((s) => s.trim())
                      .filter(Boolean)
                  }
                  onValuesChange={(skipDomain) =>
                    updateSniffOptions({ skipDomain })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                强制嗅探域名（逗号分隔）
                <CommaSeparatedInput
                  aria-label="强制嗅探域名"
                  value={runtime.sniffOptions?.forceDomain || []}
                  placeholder="+.v2ex.com"
                  parse={(raw) =>
                    raw
                      .split(/[,\n]+/)
                      .map((s) => s.trim())
                      .filter(Boolean)
                  }
                  onValuesChange={(forceDomain) =>
                    updateSniffOptions({ forceDomain })
                  }
                />
              </label>
            </div>
          )}
        </RuntimeSetting>
        <RuntimeSetting
          title="TUN 虚拟网卡"
          description="生成 TUN 配置，客户端仍需获得设备系统权限。"
          label="启用 TUN"
          checked={!!runtime.tun?.enabled}
          onCheckedChange={(enabled) =>
            update({
              tun: {
                addresses: ["172.19.0.1/30"],
                autoRoute: true,
                ...runtime.tun,
                enabled,
              },
            })
          }
        >
          {runtime.tun?.enabled && (
            <>
              <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
                网卡地址
                <MultiChoice
                  value={runtime.tun.addresses}
                  onValueChange={(addresses) =>
                    update({ tun: { ...runtime.tun!, addresses } })
                  }
                  creatable
                  options={[]}
                />
              </label>
              <div className="grid min-w-0 gap-x-4 gap-y-3 sm:grid-cols-2 lg:grid-cols-3">
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  协议栈（stack）
                  <ChoiceSelect
                    aria-label="TUN 协议栈"
                    searchable={false}
                    clearable
                    placeholder="未设置（不输出）"
                    value={runtime.tun.stack}
                    options={[
                      { value: "system", label: "system" },
                      { value: "gvisor", label: "gvisor" },
                      { value: "mixed", label: "mixed" },
                    ]}
                    onValueChange={(stack) =>
                      update({
                        tun: {
                          ...runtime.tun!,
                          stack: stack as NonNullable<Runtime["tun"]>["stack"],
                        },
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  MTU
                  <NumericInput
                    aria-label="TUN MTU"
                    value={runtime.tun.mtu}
                    placeholder="留空不输出，如 9000"
                    min={576}
                    max={65535}
                    resetKey={numericResetKey}
                    id={`${numericIDPrefix}tun-mtu`}
                    aria-invalid={numericErrors["tun-mtu"] || undefined}
                    onInputText={(raw) => {
                      onNumericEdit("tun-mtu", raw, true);
                      if (raw.trim() === "") {
                        update({ tun: { ...runtime.tun!, mtu: undefined } });
                        return;
                      }
                      const mtu = exactRuntimePort(raw);
                      if (mtu !== undefined && mtu >= 576) {
                        update({ tun: { ...runtime.tun!, mtu } });
                      }
                    }}
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  自动检测出口网卡（auto-detect-interface）
                  <TriStateSelect
                    ariaLabel="自动检测出口网卡"
                    value={runtime.tun.autoDetectInterface}
                    onChange={(autoDetectInterface) =>
                      update({ tun: { ...runtime.tun!, autoDetectInterface } })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  严格路由（strict-route）
                  <TriStateSelect
                    ariaLabel="严格路由"
                    value={runtime.tun.strictRoute}
                    onChange={(strictRoute) =>
                      update({ tun: { ...runtime.tun!, strictRoute } })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  独立端点 NAT（endpoint-independent-nat）
                  <TriStateSelect
                    ariaLabel="独立端点 NAT"
                    value={runtime.tun.endpointIndependentNat}
                    onChange={(endpointIndependentNat) =>
                      update({
                        tun: { ...runtime.tun!, endpointIndependentNat },
                      })
                    }
                  />
                </label>
                <label className="grid min-w-0 gap-2 text-sm font-medium">
                  DNS 劫持（逗号分隔）
                  <CommaSeparatedInput
                    aria-label="TUN DNS 劫持"
                    value={runtime.tun.dnsHijack || []}
                    placeholder="any:53, tcp://any:53"
                    parse={(raw) =>
                      raw
                        .split(/[,\n]+/)
                        .map((s) => s.trim())
                        .filter(Boolean)
                    }
                    onValuesChange={(dnsHijack) =>
                      update({
                        tun: {
                          ...runtime.tun!,
                          dnsHijack: dnsHijack.length > 0 ? dnsHijack : undefined,
                        },
                      })
                    }
                  />
                </label>
              </div>
              <Label className="inline-flex items-center gap-2 text-sm">
                <Checkbox
                  checked={runtime.tun.autoRoute}
                  onCheckedChange={(checked) =>
                    ((e) =>
                      update({
                        tun: { ...runtime.tun!, autoRoute: e.target.checked },
                      }))({ target: { checked: checked === true } })
                  }
                />
                自动配置路由
              </Label>
            </>
          )}
        </RuntimeSetting>
        <RuntimeSetting
          title="Tailscale 组网接入"
          description="由客户端内核直接接入个人 Tailnet（支持 Mihomo 与 sing-box 内嵌组网及 MagicDNS，其他客户端自动跳过）。"
          checked={Boolean(runtime.tailscale?.enabled)}
          label="启用 Tailscale 组网"
          onCheckedChange={(enabled) =>
            update({
              tailscale: enabled
                ? {
                    ...(runtime.tailscale || {}),
                    enabled: true,
                    acceptRoutes: runtime.tailscale?.acceptRoutes ?? true,
                  }
                : undefined,
            })
          }
        >
          {runtime.tailscale?.enabled && (
            <div className="grid gap-4 sm:grid-cols-2">
              <label className="grid min-w-0 gap-2 text-sm font-medium sm:col-span-2">
                认证密钥（Auth Key）
                <Input
                  aria-label="Tailscale 认证密钥"
                  type="password"
                  value={runtime.tailscale.authKey || ""}
                  placeholder="tskey-auth-...（留空保持已保存密钥或使用交互式登录）"
                  onChange={(e) =>
                    update({
                      tailscale: {
                        ...runtime.tailscale!,
                        authKey: e.target.value || undefined,
                      },
                    })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                设备主机名（可选）
                <Input
                  aria-label="Tailscale 设备主机名"
                  value={runtime.tailscale.hostname || ""}
                  placeholder="由客户端自动分配"
                  onChange={(e) =>
                    update({
                      tailscale: {
                        ...runtime.tailscale!,
                        hostname: e.target.value.trim() || undefined,
                      },
                    })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                控制服务器地址（可选）
                <Input
                  aria-label="Tailscale 控制服务器地址"
                  value={runtime.tailscale.controlUrl || ""}
                  placeholder="默认官方控制平面"
                  onChange={(e) =>
                    update({
                      tailscale: {
                        ...runtime.tailscale!,
                        controlUrl: e.target.value.trim() || undefined,
                      },
                    })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                MagicDNS 后缀（逗号分隔）
                <CommaSeparatedInput
                  aria-label="Tailscale MagicDNS 后缀"
                  value={runtime.tailscale.magicDnsSuffixes || []}
                  placeholder="ts.net"
                  parse={(raw) =>
                    raw
                      .split(/[,\n]+/)
                      .map((s) => s.trim())
                      .filter(Boolean)
                  }
                  onValuesChange={(magicDnsSuffixes) =>
                    update({
                      tailscale: {
                        ...runtime.tailscale!,
                        magicDnsSuffixes:
                          magicDnsSuffixes.length > 0
                            ? magicDnsSuffixes
                            : undefined,
                      },
                    })
                  }
                />
              </label>
              <label className="grid min-w-0 gap-2 text-sm font-medium">
                Exit Node（可选）
                <Input
                  aria-label="Tailscale Exit Node"
                  value={runtime.tailscale.exitNode || ""}
                  placeholder="留空不接管全局出口"
                  onChange={(e) =>
                    update({
                      tailscale: {
                        ...runtime.tailscale!,
                        exitNode: e.target.value.trim() || undefined,
                      },
                    })
                  }
                />
              </label>
              <div className="flex flex-wrap gap-6 sm:col-span-2">
                <Label className="inline-flex items-center gap-2 text-sm">
                  <Checkbox
                    checked={Boolean(runtime.tailscale.acceptRoutes)}
                    onCheckedChange={(checked) =>
                      update({
                        tailscale: {
                          ...runtime.tailscale!,
                          acceptRoutes: checked === true,
                        },
                      })
                    }
                  />
                  接受子网路由（accept-routes）
                </Label>
                <Label className="inline-flex items-center gap-2 text-sm">
                  <Checkbox
                    checked={Boolean(runtime.tailscale.ephemeral)}
                    onCheckedChange={(checked) =>
                      update({
                        tailscale: {
                          ...runtime.tailscale!,
                          ephemeral: checked === true,
                        },
                      })
                    }
                  />
                  临时节点（ephemeral）
                </Label>
                <Label className="inline-flex items-center gap-2 text-sm">
                  <Checkbox
                    checked={Boolean(runtime.tailscale.preferDirect)}
                    onCheckedChange={(checked) =>
                      update({
                        tailscale: {
                          ...runtime.tailscale!,
                          preferDirect: checked === true,
                        },
                      })
                    }
                  />
                  优先宿主机直连（DIRECT 置顶）
                </Label>
              </div>
            </div>
          )}
        </RuntimeSetting>
      </div>
    </>
  );
}
