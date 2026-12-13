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
import type { ProfileIR } from "./types";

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
export function RuntimeEditor({
  value,
  targetAdapterID,
  onChange,
  onRepairDNS,
  numericIDPrefix,
  numericResetKey,
  numericErrors,
  onNumericEdit,
}: {
  value: Pick<ProfileIR, "runtime">;
  targetAdapterID: string;
  onChange: (value: Pick<ProfileIR, "runtime">) => void;
  onRepairDNS: () => void;
  numericIDPrefix: string;
  numericResetKey: number;
  numericErrors: Record<string, boolean>;
  onNumericEdit: (key: string, raw: string, optional?: boolean) => void;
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
  return (
    <>
      <div
        role="group"
        aria-label="客户端网络能力"
        className="runtime-settings-group divide-y rounded-lg border bg-card"
      >
        <div className="runtime-port-row flex min-w-0 flex-wrap items-center justify-between gap-x-6 gap-y-3 p-4">
          <div className="min-w-0 space-y-1">
            <label
              htmlFor={`${numericIDPrefix}mixed-port`}
              className="text-sm font-medium leading-6"
            >
              本地混合代理端口
            </label>
            <p className="text-sm leading-relaxed text-muted-foreground">
              客户端在本机提供的 HTTP 与 SOCKS 代理端口。
            </p>
          </div>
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
        </div>
        <RuntimeSetting
          title="DNS 解析"
          description="配置上游 DNS 服务器与分域名解析规则。"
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
              <label className="standalone-label grid min-w-0 max-w-sm gap-2 text-sm font-medium">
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
          description="从连接数据包中识别目标域名与协议，供分流规则匹配"
          label="启用流量嗅探"
          checked={!!runtime.sniff}
          onCheckedChange={(sniff) => update({ sniff })}
        />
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
      </div>
    </>
  );
}

