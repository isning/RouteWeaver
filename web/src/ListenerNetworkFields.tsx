import { useState } from "react";
import { useMutation } from "@tanstack/react-query";
import { post } from "./api";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import { Activity, ArrowLeftRight, Network } from "lucide-react";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { AppField, FormList, useFormInstance, useWatch } from "@/ui-patterns/form";
import { Notice } from "@/ui-patterns/notice";
import { NumericInput } from "@/ui-patterns/numeric-input";
import { PasswordInput } from "@/ui-patterns/password-input";
import type { ManagedEndpoint } from "./types";

const toggleRow = "grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 [&>[data-slot=field-description]]:col-span-2";
const isUnixFallback = (address?: string) => /^[\/@]/.test(address?.trim() ?? "");
const tlsCipherSuites = [
  "TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256",
  "TLS_ECDHE_ECDSA_WITH_AES_256_GCM_SHA384",
  "TLS_ECDHE_ECDSA_WITH_CHACHA20_POLY1305_SHA256",
  "TLS_ECDHE_RSA_WITH_AES_128_GCM_SHA256",
  "TLS_ECDHE_RSA_WITH_AES_256_GCM_SHA384",
  "TLS_ECDHE_RSA_WITH_CHACHA20_POLY1305_SHA256",
  "TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA",
  "TLS_ECDHE_ECDSA_WITH_AES_256_CBC_SHA",
  "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA",
  "TLS_ECDHE_RSA_WITH_AES_256_CBC_SHA",
].map(value => ({ value, label: value }));
const legacyXrayCipherSuites = [
  "TLS_RSA_WITH_RC4_128_SHA",
  "TLS_RSA_WITH_3DES_EDE_CBC_SHA",
  "TLS_RSA_WITH_AES_128_CBC_SHA",
  "TLS_RSA_WITH_AES_256_CBC_SHA",
  "TLS_RSA_WITH_AES_128_CBC_SHA256",
  "TLS_RSA_WITH_AES_128_GCM_SHA256",
  "TLS_RSA_WITH_AES_256_GCM_SHA384",
  "TLS_ECDHE_ECDSA_WITH_RC4_128_SHA",
  "TLS_ECDHE_RSA_WITH_RC4_128_SHA",
  "TLS_ECDHE_RSA_WITH_3DES_EDE_CBC_SHA",
  "TLS_ECDHE_ECDSA_WITH_AES_128_CBC_SHA256",
  "TLS_ECDHE_RSA_WITH_AES_128_CBC_SHA256",
].map(value => ({ value, label: `${value}（旧版）` }));
const pairedFields = "grid min-w-0 gap-4 @min-[29rem]:grid-cols-2";

function NetworkToggle({ name, label, description }: { name: string[]; label: string; description?: string }) {
  return (
    <AppField name={name} label={label} trigger="onValueChange" description={description}
      getValueProps={(value?: boolean) => ({ value: value == null ? undefined : String(value) })}
      getValueFromEvent={(value?: string) => value === undefined ? undefined : value === "true"}>
      <ChoiceSelect clearable placeholder="核心默认" options={[
        { value: "true", label: "启用" }, { value: "false", label: "关闭" },
      ]} />
    </AppField>
  );
}

function FallbackProxyVersion({ name, unsupportedMessage }: { name: string | [number, string]; unsupportedMessage?: string }) {
  return (
    <AppField name={name} label="发送 PROXY 协议头" trigger="onValueChange"
      getValueProps={(value?: number) => ({ value: String(value ?? 0) })}
      getValueFromEvent={(value: string) => Number(value)}
      rules={unsupportedMessage ? [{
        validator: (_, value?: number) => !value
          ? Promise.resolve()
          : Promise.reject(new Error(unsupportedMessage)),
      }] : []}>
      <ChoiceSelect options={[
        { value: "0", label: "关闭" }, { value: "1", label: "v1" }, { value: "2", label: "v2" },
      ]} />
    </AppField>
  );
}

function Seconds({ name, label }: { name: string[]; label: string }) {
  return (
    <AppField name={name} label={label} trigger="onValueChange"
      rules={[{ type: "integer", min: 0, max: 2147483647, message: "请输入 0–2147483647 的整数" }]}>
      <NumericInput min={0} max={2147483647} placeholder="核心默认" />
    </AppField>
  );
}

export function ListenerNetworkFields({ adapter, protocol, version, tcpOnly, listenerId, instanceId, listeners = [], sectioned = false }: { adapter?: string; protocol?: string; version?: string; tcpOnly?: boolean; listenerId?: string; instanceId?: string; listeners?: ManagedEndpoint[]; sectioned?: boolean }) {
  const form = useFormInstance();
  const tcp = useWatch("tcp", { form, preserve: true }) as ManagedEndpoint["tcp"];
  const listenInterface = useWatch("listenInterface", { form, preserve: true }) as string | undefined;
  const udp = useWatch("udp", { form, preserve: true }) as ManagedEndpoint["udp"];
  const fallbacks = useWatch("fallbacks", { form, preserve: true }) as ManagedEndpoint["fallbacks"];
  const fallbackPort = useWatch("fallbackPort", { form, preserve: true }) as number | undefined;
  const fallbackHost = useWatch("fallbackHost", { form, preserve: true }) as string | undefined;
  const fallbackListenerId = useWatch("fallbackListenerId", { form, preserve: true }) as string | undefined;
  const defaultUnixFallback = isUnixFallback(fallbackHost);
  const fallbackProxyVersion = useWatch("fallbackProxyVersion", { form, preserve: true });
  const fallbackListenerOptions = listeners.filter(listener => listener.id !== listenerId && listener.instanceId === instanceId &&
    !["quic", "mkcp"].includes(listener.connection.transport?.type ?? ""))
.map(listener => ({ value: listener.id, label: `${listener.name || listener.id}（${listener.connection.protocol}，${listener.connection.host}:${listener.connection.port}）` }));
  const [echPublicName, setEchPublicName] = useState("");
  const [echPublicConfig, setEchPublicConfig] = useState("");
  const echGeneration = useMutation({
    mutationFn: () => post<{ privateKey: string; publicConfig: string }>("/managed-endpoints/ech-keys", { publicName: echPublicName }),
    onSuccess: ({ privateKey, publicConfig }) => {
      if (!form.getFieldValue("tlsEchKeyPem")?.trim()) {
        form.setFieldValue("tlsEchKeyPem", privateKey);
        setEchPublicConfig(publicConfig);
      }
    },
  });
  const multiplexEnabled = useWatch("multiplexEnabled", { form, preserve: true }) as boolean | undefined;
  const multiplexBrutal = useWatch("multiplexBrutal", { form, preserve: true }) as boolean | undefined;
  const isSingBoxAdapter = adapter === "routeweaver/managed-sing-box";
  const ipv6Only = useWatch("ipv6Only", { form, preserve: true }) as boolean | undefined;
  const echKey = useWatch("tlsEchKeyPem", { form, preserve: true }) as string | undefined;
  const handshakeTimeout = useWatch("tlsHandshakeTimeoutSeconds", { form, preserve: true }) as number | undefined;
  const clientAuth = useWatch("tlsClientAuth", { form, preserve: true }) as ManagedEndpoint["tlsClientAuth"];
  const clientCA = useWatch("tlsClientCaPem", { form, preserve: true }) as string | undefined;
  const clientPublicKeySha256 = useWatch("tlsClientPublicKeySha256", { form, preserve: true }) as string[] | undefined;
  const tlsKernelTx = useWatch("tlsKernelTx", { form, preserve: true }) as boolean | undefined;
  const tlsKernelRx = useWatch("tlsKernelRx", { form, preserve: true }) as boolean | undefined;
  const tlsCertificateProvider = useWatch("tlsCertificateProvider", { form, preserve: true }) as string | undefined;
  const tlsCertificateProviderConfig = useWatch("tlsCertificateProviderConfig", { form, preserve: true }) as ManagedEndpoint["tlsCertificateProviderConfig"];
  const watchedCertProviderMode = useWatch("tlsCertificateProviderMode", { form, preserve: true }) as string | undefined;
  const certProviderMode =
    watchedCertProviderMode ||
    (tlsCertificateProvider ? "shared" : tlsCertificateProviderConfig?.type || "static");
  const dns01Provider = useWatch(["tlsCertificateProviderConfig", "dns01Challenge", "provider"], { form, preserve: true }) as string | undefined;
  const curves = useWatch("tlsCurves", { form, preserve: true }) as string[] | undefined;
  const cipherSuites = useWatch("tlsCipherSuites", { form, preserve: true }) as string[] | undefined;
  const sessionResumption = useWatch("tlsSessionResumption", { form, preserve: true }) as boolean | undefined;
  const rejectUnknownSni = useWatch("tlsRejectUnknownSni", { form, preserve: true }) as boolean | undefined;
  const minTLS = useWatch("tlsMinVersion", { form, preserve: true }) as string | undefined;
  const maxTLS = useWatch("tlsMaxVersion", { form, preserve: true }) as string | undefined;
  const connection = useWatch("connection", { form, preserve: true }) as ManagedEndpoint["connection"] | undefined;
  const sniff = useWatch("sniff", { form, preserve: true });
  const proxy = useWatch("acceptProxyProtocol", { form, preserve: true });
  const transport = useWatch(["connection", "transport", "type"], { form, preserve: true });
  const supportsMultiplex = isSingBoxAdapter && ["vless", "vmess", "trojan", "shadowsocks"].includes(protocol || "") &&
    !(adapter === "routeweaver/managed-sing-box" && ["ws", "httpupgrade"].includes(transport || ""));
  const datagramTransport = ["quic", "mkcp"].includes(transport);
  const xray = !datagramTransport && adapter === "routeweaver/managed-xray";
  const singBox = !datagramTransport && isSingBoxAdapter;
  const supportsTLSBounds = connection?.tls?.enabled && !connection.tls.reality &&
    ((xray && ["http", "vless", "trojan", "vmess"].includes(protocol || "")) ||
      (singBox && !["hysteria2", "tuic"].includes(protocol || "")));
  const supportsSingBoxKernelTLS = singBox && !!connection?.tls?.enabled &&
    !["hysteria", "hysteria2", "tuic", "masque"].includes(protocol || "");
  const supportsSingBoxClientKeyPin = singBox && supportsTLSBounds;
  const supportsSingBoxCertProvider = isSingBoxAdapter && !!connection?.tls?.enabled && !connection.tls.reality;
  const supportsXrayFallback = false;
  const supportsSingBoxTrojanFallback = singBox && protocol === "trojan";
  const tlsVersions = ["1.0", "1.1", "1.2", "1.3"].map(value => ({ value, label: `TLS ${value}` }));
  const showInterface = !tcpOnly && isSingBoxAdapter;
  const showTCP = (xray || singBox) && !!protocol && !["hysteria2", "tuic"].includes(protocol);
  const showUDP = !tcpOnly && singBox && ["socks", "shadowsocks", "hysteria", "hysteria2", "tuic"].includes(protocol || "");
  const hasXrayTCP = !!(tcp?.congestion || tcp?.maxSegmentSize || tcp?.windowClamp || tcp?.userTimeoutMillis);
  const incompatibleTCP = !!tcp && (!showTCP || (!xray && hasXrayTCP));
  const incompatibleUDP = !!udp && !showUDP;
  const incompatibleUDPFragment = showUDP && protocol === "socks" && udp?.fragment != null;
  const incompatibleProxy = !!proxy && !xray;
  const supportsSniff = adapter === "routeweaver/managed-xray" || isSingBoxAdapter;
  const showSniff = supportsSniff || !!sniff;
  const hasIPv6Only = (adapter === "routeweaver/managed-xray" && connection?.host?.includes(":")) || !!ipv6Only;
  const hasTrafficAndAccessFields = showSniff || showInterface || !!listenInterface || hasIPv6Only || supportsMultiplex || !!multiplexEnabled;
  const hasCipherSuites = !!(cipherSuites?.length || (supportsTLSBounds && minTLS !== "1.3" && (!maxTLS || maxTLS >= (minTLS || "1.2"))));
  const hasCurves = !!(supportsTLSBounds || curves?.length);
  const hasTLSPolicyFields = !!((singBox && supportsTLSBounds) || supportsSingBoxKernelTLS || supportsSingBoxClientKeyPin || supportsSingBoxCertProvider || handshakeTimeout || (xray && supportsTLSBounds) || sessionResumption || rejectUnknownSni || supportsTLSBounds || minTLS || maxTLS || hasCipherSuites || hasCurves || clientCA || clientAuth || clientPublicKeySha256?.length || tlsKernelTx || tlsKernelRx || tlsCertificateProvider || tlsCertificateProviderConfig || echKey);
  const hasFallbackFields = !!(fallbackPort || fallbackHost || fallbackListenerId || fallbackProxyVersion || fallbacks?.length || supportsXrayFallback || supportsSingBoxTrojanFallback);
  if (!hasTrafficAndAccessFields && !hasTLSPolicyFields && !hasFallbackFields && !showTCP && !showUDP && !xray && !incompatibleTCP && !incompatibleUDP && !incompatibleUDPFragment && !incompatibleProxy) return null;
  return (
    <div className={sectioned ? "rounded-lg border bg-card p-5 sm:p-6" : "border-t pt-5"}>
    <FieldSet aria-label="高级网络设置" className="@container min-w-0 gap-4">
      <FieldLegend
        variant={sectioned ? "legend" : "label"}
        className={
          sectioned
            ? "mb-0 w-full border-b pb-3 text-base font-semibold tracking-tight text-foreground"
            : "mb-0 font-semibold text-foreground"
        }
      >
        高级网络设置
      </FieldLegend>
      {hasTrafficAndAccessFields && (
        <div className="space-y-4 rounded-lg border bg-muted/20 p-4">
          <h4 className="text-xs font-semibold text-foreground">流量识别与接入策略</h4>
          {showSniff && (
            <AppField name="sniff" label="识别流量协议与域名" description="嗅探到的域名仅用于匹配分流规则，不改写原始连接目标地址"
              className={toggleRow} valuePropName="checked" trigger="onCheckedChange"
              rules={[{ validator: (_, value) => !value || supportsSniff
                ? Promise.resolve() : Promise.reject(new Error("当前核心不支持此选项，请关闭")) }]}>
              <Switch />
            </AppField>
          )}
          {!!sniff && supportsSniff && (
            <AppField name="sniffProtocols" label="用于域名分流的协议" trigger="onValueChange">
              <MultiChoice clearable placeholder="HTTP、TLS 和 QUIC" options={[
                { value: "http", label: "HTTP" }, { value: "tls", label: "TLS" }, { value: "quic", label: "QUIC" },
              ]} />
            </AppField>
          )}
          {hasIPv6Only && (
            <AppField name="ipv6Only" label="仅监听 IPv6" className={toggleRow}
              valuePropName="checked" trigger="onCheckedChange"
              rules={[{ validator: (_, checked) => !checked || (adapter === "routeweaver/managed-xray" && connection?.host?.includes(":"))
                ? Promise.resolve() : Promise.reject(new Error("仅监听 IPv6 需要 Xray 和 IPv6 监听地址")) }]}>
              <Switch />
            </AppField>
          )}
          {(showInterface || listenInterface) && (
            <AppField name="listenInterface" label="监听网卡" description="监听地址须为非回环单播 IP"
              rules={[{ validator: async (_, value?: string) => {
                const name = value?.trim();
                if (!name) return;
                if (!showInterface) throw new Error("当前监听不支持绑定网卡，请清空该字段");
                if (new TextEncoder().encode(name).length > 15 || name === "." || name === ".." ||
                  /[/:\p{White_Space}\p{Cc}]/u.test(name)) throw new Error("请输入有效的网卡名称");
              } }]}>
              <Input placeholder="由系统选择" />
            </AppField>
          )}
          {(supportsMultiplex || multiplexEnabled) && (
            <div className="rounded-lg border bg-background p-3.5">
              <FieldSet aria-label="多路复用" className="min-w-0 gap-3">
                <FieldLegend variant="label" className="mb-0">多路复用</FieldLegend>
                <AppField name="multiplexEnabled" label="允许多路复用" className={toggleRow}
                  valuePropName="checked" trigger="onCheckedChange"
                  rules={[{ validator: (_, checked) => !checked || supportsMultiplex
                    ? Promise.resolve()
                    : Promise.reject(new Error(adapter === "routeweaver/managed-sing-box" && ["ws", "httpupgrade"].includes(transport || "")
                      ? "受管 sing-box 下 WebSocket 或 HTTP Upgrade 传输不能与多路复用同时启用"
                      : "当前核心或协议不支持多路复用，请关闭")) }]}>
                  <Switch />
                </AppField>
                {multiplexEnabled && (
                  <>
                    <AppField name={["multiplex", "padding"]} label="要求填充" className={toggleRow}
                      description="客户端使用多路复用时须启用填充"
                      valuePropName="checked" trigger="onCheckedChange">
                      <Switch />
                    </AppField>
                    <AppField name="multiplexBrutal" label="TCP Brutal" className={toggleRow}
                      description="需要服务器安装 TCP Brutal 内核模块"
                      valuePropName="checked" trigger="onCheckedChange"
                      rules={[{ validator: (_, checked) => !checked || !connection?.transport || connection.transport.type === "tcp"
                        ? Promise.resolve() : Promise.reject(new Error("TCP Brutal 需要 TCP 传输")) }]}>
                      <Switch />
                    </AppField>
                    {multiplexBrutal && (
                      <div className={pairedFields}>
                        {([["upMbps", "上传带宽"], ["downMbps", "下载带宽"]] as const).map(([key, label]) => (
                          <AppField key={key} name={["multiplex", "brutal", key]} label={`${label}（Mbps）`}
                            trigger="onValueChange" rules={[{ required: true, type: "integer", min: 1, max: 1000000 }]}>
                            <NumericInput min={1} max={1000000} />
                          </AppField>
                        ))}
                      </div>
                    )}
                  </>
                )}
              </FieldSet>
            </div>
          )}
        </div>
      )}
      {hasTLSPolicyFields && (
        <div className="space-y-4 rounded-lg border bg-muted/20 p-4">
          <h4 className="text-xs font-semibold text-foreground">服务端 TLS 策略与加密参数</h4>
          {((singBox && supportsTLSBounds) || handshakeTimeout) && (
            <AppField name="tlsHandshakeTimeoutSeconds" label="TLS 握手超时（秒）" trigger="onValueChange"
              rules={[{ type: "integer", min: 1, max: 120 }, { validator: (_, value) =>
                !value || (singBox && supportsTLSBounds) ? Promise.resolve() :
                  Promise.reject(new Error("当前监听不支持配置 TLS 握手超时，请清除此设置")) }]}>
              <NumericInput min={1} max={120} placeholder="核心默认" />
            </AppField>
          )}
          {((xray && supportsTLSBounds) || sessionResumption) && (
            <AppField name="tlsSessionResumption" label="TLS 会话恢复"
              className={toggleRow} valuePropName="checked" trigger="onCheckedChange"
              rules={[{ validator: (_, value) => !value || (xray && supportsTLSBounds)
                ? Promise.resolve() : Promise.reject(new Error("当前监听不支持配置 TLS 会话恢复，请关闭此选项")) }]}>
              <Switch />
            </AppField>
          )}
          {((xray && supportsTLSBounds) || rejectUnknownSni) && (
            <AppField name="tlsRejectUnknownSni" label="拒绝未知 SNI"
              description="只接受与证书域名匹配的 SNI"
              className={toggleRow} valuePropName="checked" trigger="onCheckedChange"
              rules={[{ validator: (_, value) => !value || (xray && supportsTLSBounds)
                ? Promise.resolve() : Promise.reject(new Error("当前监听不支持拒绝未知 SNI，请关闭此选项")) }]}>
              <Switch />
            </AppField>
          )}
          {(supportsTLSBounds || minTLS || maxTLS) && (
            <div className={pairedFields}>
              <AppField name="tlsMinVersion" label="最低 TLS 版本" trigger="onValueChange">
                <ChoiceSelect clearable placeholder="核心默认" options={tlsVersions} />
              </AppField>
              <AppField name="tlsMaxVersion" label="最高 TLS 版本" trigger="onValueChange"
                dependencies={["tlsMinVersion"]}
                rules={[{ validator: (_, value) => {
                  if ((minTLS || value) && !supportsTLSBounds) {
                    return Promise.reject(new Error("当前监听不支持设定 TLS 版本，请清除版本范围"));
                  }
                  return !minTLS || !value || minTLS <= value
                    ? Promise.resolve()
                    : Promise.reject(new Error("最高 TLS 版本须大于或等于最低版本"));
                } }]}>
                <ChoiceSelect clearable placeholder="核心默认" options={tlsVersions} />
              </AppField>
            </div>
          )}
          {(hasCipherSuites || hasCurves) && (
            <div className={pairedFields}>
              {hasCipherSuites ? (
                <AppField name="tlsCipherSuites" label="TLS 密码套件" trigger="onValueChange"
                  description="仅适用于 TLS 1.0–1.2"
                  dependencies={["tlsMinVersion", "tlsMaxVersion"]}
                  rules={[{ validator: (_, value) => !value?.length || (supportsTLSBounds &&
                    minTLS !== "1.3" && (!maxTLS || maxTLS >= (minTLS || "1.2")))
                    ? Promise.resolve() : Promise.reject(new Error("当前 TLS 版本范围不适用，请清除密码套件")) }]}>
                  <MultiChoice clearable searchable placeholder="核心默认" options={xray ? [...tlsCipherSuites, ...legacyXrayCipherSuites] : tlsCipherSuites} />
                </AppField>
              ) : null}
              {hasCurves ? (
                <AppField name="tlsCurves" label="TLS 握手曲线" trigger="onValueChange"
                  dependencies={["tlsMaxVersion"]}
                  rules={[{ validator: (_, value?: string[]) => {
                    if (!value?.length) return Promise.resolve();
                    if (!supportsTLSBounds) return Promise.reject(new Error("当前监听不支持设定握手曲线，请清除选择"));
                    if (adapter !== "routeweaver/managed-xray" && value.some(curve => curve.startsWith("SecP"))) {
                      return Promise.reject(new Error("当前核心不支持所选曲线，请移除后保存"));
                    }
                    return !maxTLS || maxTLS === "1.3" || value.some(curve => !curve.includes("MLKEM"))
                      ? Promise.resolve() : Promise.reject(new Error("所选曲线需要 TLS 1.3"));
                  } }]}>
                  <MultiChoice clearable searchable placeholder="核心默认" options={[
                    "P256", "P384", "P521", "X25519", "X25519MLKEM768",
                    ...(adapter === "routeweaver/managed-xray" ? ["SecP256r1MLKEM768", "SecP384r1MLKEM1024"] : []),
                  ].map(value => ({ value, label: value }))} />
                </AppField>
              ) : null}
            </div>
          )}
          {(supportsSingBoxKernelTLS || tlsKernelTx || tlsKernelRx) && (
            <div className={pairedFields}>
              <AppField name="tlsKernelTx" label="内核发送加速（kTLS TX）" className={toggleRow}
                valuePropName="checked" trigger="onCheckedChange"
                rules={[{ validator: (_, value) => !value || supportsSingBoxKernelTLS
                  ? Promise.resolve() : Promise.reject(new Error("当前监听不支持 kTLS TX，请关闭")) }]}>
                <Switch />
              </AppField>
              <AppField name="tlsKernelRx" label="内核接收加速（kTLS RX）" className={toggleRow}
                valuePropName="checked" trigger="onCheckedChange"
                rules={[{ validator: (_, value) => !value || supportsSingBoxKernelTLS
                  ? Promise.resolve() : Promise.reject(new Error("当前监听不支持 kTLS RX，请关闭")) }]}>
                <Switch />
              </AppField>
            </div>
          )}
          {((supportsTLSBounds && singBox) || clientCA || clientAuth || clientPublicKeySha256?.length) ? (
            <div className="grid gap-3">
              {(clientCA?.trim() || clientPublicKeySha256?.some(line => line.trim()) || clientAuth) && (
                <AppField name="tlsClientAuth" label="客户端证书验证" trigger="onValueChange"
                  description={clientAuth === "verify-if-given" ? "仅在客户端提供证书时校验签名" : "强制校验客户端证书的监听不能用于公开线路"}>
                  <ChoiceSelect clearable placeholder="必须出示并验证" options={[
                    { value: "require-and-verify", label: "必须出示并验证" },
                    { value: "verify-if-given", label: "出示时验证" },
                  ]} />
                </AppField>
              )}
              <AppField name="tlsClientCaPem" label="客户端证书 CA" dependencies={["tlsClientAuth", "tlsClientPublicKeySha256"]}
                rules={[{ validator: (_, value?: string) => {
                  const hasPins = !!clientPublicKeySha256?.some(line => line.trim());
                  if (value?.trim() && hasPins) {
                    return Promise.reject(new Error("客户端证书 CA 与公钥 SHA-256 固定不能同时填写"));
                  }
                  if (!value?.trim() && !clientAuth) return Promise.resolve();
                  if (!value?.trim() && hasPins) return Promise.resolve();
                  if (!supportsTLSBounds || !singBox) {
                    return Promise.reject(new Error("当前监听不支持客户端证书验证，请清空证书和验证方式"));
                  }
                  return value?.trim() ? Promise.resolve() : Promise.reject(new Error("请选择验证方式所用的 CA 证书或公钥 SHA-256"));
                } }]}>
                <Textarea rows={3} spellCheck={false} placeholder="-----BEGIN CERTIFICATE-----" />
              </AppField>
              {(supportsSingBoxClientKeyPin || clientPublicKeySha256?.length) && (
                <AppField name="tlsClientPublicKeySha256" label="客户端公钥 SHA-256 固定"
                  dependencies={["tlsClientCaPem", "tlsClientAuth"]}
                  description="仅 sing-box 支持；每行填写一个标准 Base64 编码的 32 字节 SHA-256 公钥摘要，与客户端证书 CA 互斥"
                  getValueProps={(value?: string[]) => ({ value: Array.isArray(value) ? value.join("\n") : "" })}
                  getValueFromEvent={(event: React.ChangeEvent<HTMLTextAreaElement>) => event.target.value.split(/\r?\n/)}
                  rules={[{ validator: (_, value?: string[]) => {
                    const lines = (value || []).map(item => item.trim()).filter(Boolean);
                    if (!lines.length) return Promise.resolve();
                    if (!supportsSingBoxClientKeyPin) {
                      return Promise.reject(new Error("当前监听不支持客户端公钥 SHA-256 固定，请清空"));
                    }
                    if (clientCA?.trim()) {
                      return Promise.reject(new Error("不能与客户端证书 CA 同时填写"));
                    }
                    return Promise.resolve();
                  } }]}>
                  <Textarea rows={2} spellCheck={false} placeholder="Base64 SHA-256（每行一个）" />
                </AppField>
              )}
            </div>
          ) : null}
          {(supportsSingBoxCertProvider || tlsCertificateProvider || tlsCertificateProviderConfig) && (
            <div className="space-y-3 rounded-lg border bg-background p-3.5">
              <AppField name="tlsCertificateProviderMode" label="动态证书提供方（sing-box）" trigger="onValueChange"
                getValueProps={() => ({ value: certProviderMode })}
                rules={[{ validator: () => {
                  if (!supportsSingBoxCertProvider && (certProviderMode !== "static" || tlsCertificateProvider || tlsCertificateProviderConfig)) {
                    return Promise.reject(new Error("当前核心或监听安全模式不支持动态证书提供方，请切回静态平台证书"));
                  }
                  return Promise.resolve();
                } }]}>
                <ChoiceSelect searchable={false} options={[
                  { value: "static", label: "静态平台证书（默认）" },
                  { value: "shared", label: "引用共享证书提供方标签" },
                  { value: "acme", label: "内联 ACME 自动签发" },
                  { value: "cloudflare-origin-ca", label: "内联 Cloudflare Origin CA" },
                  { value: "tailscale", label: "内联 Tailscale 证书" },
                ]} />
              </AppField>
              {certProviderMode === "shared" && (
                <AppField name="tlsCertificateProvider" label="共享证书提供方标签"
                  rules={[
                    { required: true, whitespace: true, message: "请填写共享证书提供方标签" },
                    { pattern: /^[a-zA-Z0-9._-]{1,128}$/, message: "请输入有效的提供方标签" },
                  ]}>
                  <Input placeholder="例如 acme-shared" />
                </AppField>
              )}
              {certProviderMode === "acme" && (
                <div className="space-y-3">
                  <AppField name={["tlsCertificateProviderConfig", "domain"]} label="证书域名"
                    description="每行一个域名（1 至 32 个）"
                    getValueProps={(value?: string[]) => ({ value: Array.isArray(value) ? value.join("\n") : "" })}
                    getValueFromEvent={(event: React.ChangeEvent<HTMLTextAreaElement>) => event.target.value.split(/\r?\n/)}
                    rules={[{ validator: (_, value?: string[]) => value?.some(line => line.trim()) ? Promise.resolve() : Promise.reject(new Error("请至少填写一个证书域名")) }]}>
                    <Textarea rows={2} placeholder="edge.example" />
                  </AppField>
                  <div className={pairedFields}>
                    <AppField name={["tlsCertificateProviderConfig", "provider"]} label="ACME CA 提供方">
                      <Input placeholder="letsencrypt / zerossl / google / https://..." />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "email"]} label="联系邮箱">
                      <Input placeholder="ops@example.com" />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "dataDirectory"]} label="证书数据目录">
                      <Input placeholder="核心默认" />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "defaultServerName"]} label="默认服务器名称">
                      <Input placeholder="可选" />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "keyType"]} label="密钥类型" trigger="onValueChange">
                      <ChoiceSelect clearable placeholder="核心默认" options={[
                        { value: "ed25519", label: "ed25519" },
                        { value: "p256", label: "p256" },
                        { value: "p384", label: "p384" },
                        { value: "rsa2048", label: "rsa2048" },
                        { value: "rsa4096", label: "rsa4096" },
                      ]} />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "profile"]} label="ACME Profile">
                      <Input placeholder="可选" />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "alternativeHttpPort"]} label="备用 HTTP 质询端口" trigger="onValueChange"
                      rules={[{ type: "integer", min: 0, max: 65535 }]}>
                      <NumericInput min={0} max={65535} placeholder="核心默认" />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "alternativeTlsPort"]} label="备用 TLS-ALPN 质询端口" trigger="onValueChange"
                      rules={[{ type: "integer", min: 0, max: 65535 }]}>
                      <NumericInput min={0} max={65535} placeholder="核心默认" />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "httpClient"]} label="HTTP 客户端标签">
                      <Input placeholder="可选" />
                    </AppField>
                  </div>
                  <div className={pairedFields}>
                    <AppField name={["tlsCertificateProviderConfig", "disableHttpChallenge"]} label="禁用 HTTP-01 质询"
                      className={toggleRow} valuePropName="checked" trigger="onCheckedChange">
                      <Switch />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "disableTlsAlpnChallenge"]} label="禁用 TLS-ALPN-01 质询"
                      className={toggleRow} valuePropName="checked" trigger="onCheckedChange">
                      <Switch />
                    </AppField>
                  </div>
                  <AppField name={["tlsCertificateProviderConfig", "accountKey"]} label="ACME 账户私钥 PEM">
                    <Textarea rows={3} spellCheck={false} autoComplete="off" placeholder="留空由 sing-box 自动生成" />
                  </AppField>
                  <div className="grid gap-3 rounded-lg border bg-muted/20 p-3">
                    <FieldLegend variant="label">外部账户绑定（EAB，可选）</FieldLegend>
                    <div className={pairedFields}>
                      <AppField name={["tlsCertificateProviderConfig", "externalAccount", "keyId"]} label="EAB Key ID">
                        <Input autoComplete="off" />
                      </AppField>
                      <AppField name={["tlsCertificateProviderConfig", "externalAccount", "macKey"]} label="EAB MAC 密钥">
                        <PasswordInput autoComplete="new-password" />
                      </AppField>
                    </div>
                  </div>
                  <div className="grid gap-3 rounded-lg border bg-muted/20 p-3">
                    <FieldLegend variant="label">DNS-01 质询（可选）</FieldLegend>
                    <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "provider"]} label="DNS 服务商" trigger="onValueChange">
                      <ChoiceSelect clearable searchable={false} placeholder="不使用 DNS-01" options={[
                        { value: "alidns", label: "AliDNS（阿里云解析）" },
                        { value: "cloudflare", label: "Cloudflare" },
                        { value: "acmedns", label: "ACME-DNS" },
                      ]} />
                    </AppField>
                    {dns01Provider && (
                      <div className={pairedFields}>
                        {dns01Provider === "alidns" && (
                          <>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "accessKeyId"]} label="Access Key ID"
                              rules={[{ required: true, whitespace: true, message: "请填写 Access Key ID" }]}>
                              <Input autoComplete="off" />
                            </AppField>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "accessKeySecret"]} label="Access Key Secret"
                              rules={[{ required: true, whitespace: true, message: "请填写 Access Key Secret" }]}>
                              <PasswordInput autoComplete="new-password" />
                            </AppField>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "regionId"]} label="Region ID">
                              <Input placeholder="可选" />
                            </AppField>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "securityToken"]} label="STS Security Token">
                              <PasswordInput autoComplete="new-password" />
                            </AppField>
                          </>
                        )}
                        {dns01Provider === "cloudflare" && (
                          <>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "apiToken"]} label="Cloudflare API Token"
                              rules={[{ required: true, whitespace: true, message: "请填写 API Token" }]}>
                              <PasswordInput autoComplete="new-password" />
                            </AppField>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "zoneToken"]} label="Zone Token">
                              <PasswordInput autoComplete="new-password" />
                            </AppField>
                          </>
                        )}
                        {dns01Provider === "acmedns" && (
                          <>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "serverUrl"]} label="ACME-DNS 服务地址"
                              rules={[{ required: true, whitespace: true, message: "请填写 HTTP/HTTPS 服务地址" }]}>
                              <Input placeholder="https://auth.acme-dns.io" />
                            </AppField>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "subdomain"]} label="Subdomain"
                              rules={[{ required: true, whitespace: true, message: "请填写 Subdomain" }]}>
                              <Input />
                            </AppField>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "username"]} label="用户名"
                              rules={[{ required: true, whitespace: true, message: "请填写用户名" }]}>
                              <Input autoComplete="off" />
                            </AppField>
                            <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "password"]} label="密码"
                              rules={[{ required: true, whitespace: true, message: "请填写密码" }]}>
                              <PasswordInput autoComplete="new-password" />
                            </AppField>
                          </>
                        )}
                        <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "ttl"]} label="TXT TTL">
                          <Input placeholder="例如 60s" />
                        </AppField>
                        <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "propagationDelay"]} label="传播等待时长">
                          <Input placeholder="例如 10s" />
                        </AppField>
                        <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "propagationTimeout"]} label="传播超时时间">
                          <Input placeholder="例如 2m" />
                        </AppField>
                        <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "overrideDomain"]} label="覆盖校验域名">
                          <Input placeholder="可选" />
                        </AppField>
                        <AppField name={["tlsCertificateProviderConfig", "dns01Challenge", "resolvers"]} label="自定义 DNS 解析器"
                          className="@min-[29rem]:col-span-2"
                          getValueProps={(value?: string[]) => ({ value: Array.isArray(value) ? value.join("\n") : "" })}
                          getValueFromEvent={(event: React.ChangeEvent<HTMLTextAreaElement>) => event.target.value.split(/\r?\n/)}>
                          <Textarea rows={2} placeholder="1.1.1.1" />
                        </AppField>
                      </div>
                    )}
                  </div>
                </div>
              )}
              {certProviderMode === "cloudflare-origin-ca" && (
                <div className="space-y-3">
                  <AppField name={["tlsCertificateProviderConfig", "domain"]} label="证书域名"
                    description="每行一个域名（1 至 32 个）"
                    getValueProps={(value?: string[]) => ({ value: Array.isArray(value) ? value.join("\n") : "" })}
                    getValueFromEvent={(event: React.ChangeEvent<HTMLTextAreaElement>) => event.target.value.split(/\r?\n/)}
                    rules={[{ validator: (_, value?: string[]) => value?.some(line => line.trim()) ? Promise.resolve() : Promise.reject(new Error("请至少填写一个证书域名")) }]}>
                    <Textarea rows={2} placeholder="edge.example" />
                  </AppField>
                  <div className={pairedFields}>
                    <AppField name={["tlsCertificateProviderConfig", "originCaKey"]} label="Origin CA Key"
                      dependencies={[["tlsCertificateProviderConfig", "apiToken"]]}
                      rules={[{ validator: (_, value?: string) => value?.trim() || tlsCertificateProviderConfig?.apiToken?.trim() ? Promise.resolve() : Promise.reject(new Error("请填写 Origin CA Key 或 API Token")) }]}>
                      <PasswordInput autoComplete="new-password" />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "apiToken"]} label="Cloudflare API Token"
                      dependencies={[["tlsCertificateProviderConfig", "originCaKey"]]}
                      rules={[{ validator: (_, value?: string) => value?.trim() || tlsCertificateProviderConfig?.originCaKey?.trim() ? Promise.resolve() : Promise.reject(new Error("请填写 Origin CA Key 或 API Token")) }]}>
                      <PasswordInput autoComplete="new-password" />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "requestType"]} label="密钥算法类型" trigger="onValueChange">
                      <ChoiceSelect clearable placeholder="核心默认" options={[
                        { value: "origin-rsa", label: "Origin RSA" },
                        { value: "origin-ecc", label: "Origin ECC" },
                      ]} />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "requestedValidity"]} label="证书有效期（天）" trigger="onValueChange"
                      getValueProps={(value?: number) => ({ value: value ? String(value) : undefined })}
                      getValueFromEvent={(value?: string) => value ? Number(value) : undefined}>
                      <ChoiceSelect clearable placeholder="核心默认" options={[7, 30, 90, 365, 730, 1095, 5475].map(days => ({ value: String(days), label: `${days} 天` }))} />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "dataDirectory"]} label="证书数据目录">
                      <Input placeholder="核心默认" />
                    </AppField>
                    <AppField name={["tlsCertificateProviderConfig", "httpClient"]} label="HTTP 客户端标签">
                      <Input placeholder="可选" />
                    </AppField>
                  </div>
                </div>
              )}
              {certProviderMode === "tailscale" && (
                <AppField name={["tlsCertificateProviderConfig", "endpoint"]} label="Tailscale 端点标签"
                  rules={[
                    { required: true, whitespace: true, message: "请填写 Tailscale 端点标签" },
                    { pattern: /^[a-zA-Z0-9._-]{1,128}$/, message: "请输入有效的端点标签" },
                  ]}>
                  <Input placeholder="tailscale-endpoint" />
                </AppField>
              )}
            </div>
          )}
          {(supportsTLSBounds || echKey) ? (
            <div className="grid gap-3">
              <AppField name="tlsEchKeyPem" label="ECH 私钥" dependencies={["tlsMaxVersion"]}
                description="填写核心生成的 ECH KEYS PEM"
                rules={[{ validator: (_, value?: string) => !value?.trim() || (supportsTLSBounds && (!maxTLS || maxTLS === "1.3"))
                  ? Promise.resolve() : Promise.reject(new Error("当前监听或 TLS 版本范围不支持 ECH")) }]}>
                <Textarea rows={3} spellCheck={false} autoComplete="off" disabled={echGeneration.isPending}
                  onChange={() => setEchPublicConfig("")} />
              </AppField>
              {supportsTLSBounds && (!maxTLS || maxTLS === "1.3") && (
                <div className="grid gap-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Input aria-label="ECH 公开域名" placeholder="ECH 公开域名" value={echPublicName}
                      className="min-w-0 flex-1" onChange={event => setEchPublicName(event.target.value)} />
                    <ActionButton type="button" variant="outline"
                      disabled={!!echKey?.trim() || !echPublicName.trim() || echGeneration.isPending}
                      onClick={async () => {
                        try {
                          await echGeneration.mutateAsync();
                          echGeneration.reset();
                        } catch {
                          // The mutation error is shown below.
                        }
                      }}>
                      {echGeneration.isPending ? "正在生成…" : "生成 ECH 密钥"}
                    </ActionButton>
                  </div>
                  {echGeneration.error && <p role="alert" className="text-sm text-destructive">{echGeneration.error.message}</p>}
                  {echPublicConfig && <Textarea aria-label="ECH 公开配置" readOnly value={echPublicConfig} rows={3} />}
                </div>
              )}
            </div>
          ) : null}
        </div>
      )}
      {hasFallbackFields ? (
        <div className="space-y-4 rounded-lg border bg-muted/20 p-4">
          <div className="space-y-1">
            <h4 className="text-xs font-semibold text-foreground">回落分流（Fallback）</h4>
            <div className="space-y-1 text-xs leading-relaxed text-muted-foreground">
              {supportsSingBoxTrojanFallback ? (
                <>
                  <p>非 Trojan 认证连接可回落至默认 TCP 目标或同核心监听，也可按 ALPN 精确分流；留空表示关闭。</p>
                  <p>按 ALPN 分流需启用普通 TLS 并在上方安全参数中配置对应 ALPN；不支持 PROXY protocol、SNI 与路径匹配。</p>
                </>
              ) : (
                <>
                  <p>非代理探测流量可转发至本机 Web 服务或同核心监听；留空表示关闭。</p>
                  <p>前置条件：需启用普通 TLS 且 ALPN 包含 http/1.1。</p>
                </>
              )}
            </div>
          </div>
          <div className="space-y-3">
            {fallbackListenerOptions.length > 0 && <AppField name="fallbackListenerId" label="默认回落监听" trigger="onValueChange" description="选择同一核心的监听后，目标地址和端口会随该监听更新">
              <ChoiceSelect clearable placeholder="手动填写地址和端口" options={fallbackListenerOptions} />
            </AppField>}
            {!fallbackListenerId && <div className={pairedFields}>
              <AppField name="fallbackHost" label="默认回落地址"
                description={supportsSingBoxTrojanFallback ? "填写主机名或 IP 地址" : "填写主机名、IP 或 Unix socket 路径"}
                rules={[{ validator: (_, value?: string) =>
                  !supportsSingBoxTrojanFallback || !isUnixFallback(value)
                    ? Promise.resolve()
                    : Promise.reject(new Error("sing-box 不支持 Unix socket 回落，请填写 TCP 地址")) }]}>
                <Input placeholder="127.0.0.1" />
              </AppField>
              <AppField name="fallbackPort" label="默认回落端口"
              trigger="onValueChange" rules={[
                { type: "integer", min: 1, max: 65535, message: "请输入 1–65535 的端口" },
                { validator: (_, value) => {
                  const anyConfigured = !!(value || fallbacks?.length || fallbackProxyVersion || fallbackHost?.trim() || fallbackListenerId);
                  if (!anyConfigured) return Promise.resolve();
                  if (supportsSingBoxTrojanFallback) {
                    if (!fallbackHost?.trim() && !value) return Promise.resolve();
                    if (isUnixFallback(fallbackHost) || !fallbackHost?.trim() || !value) {
                      return Promise.reject(new Error("请填写有效的默认 TCP 回落地址与端口"));
                    }
                    return Promise.resolve();
                  }
                  if ((defaultUnixFallback ? !value : !!value) && supportsXrayFallback &&
                    (!connection?.transport || connection.transport.type === "tcp") && connection?.tls?.enabled &&
                    !connection.tls.reality && connection.tls.alpn?.includes("http/1.1")) {
                    return Promise.resolve();
                  }
                  return Promise.reject(new Error("请使用支持回落的 TLS 监听，TCP 目标需要端口，Unix socket 请留空端口"));
                } },
              ]}>
              <NumericInput min={1} max={65535} placeholder="关闭" />
              </AppField>
            </div>}
          </div>
          {((supportsXrayFallback && (fallbackPort || defaultUnixFallback || fallbackListenerId)) || fallbackProxyVersion) ? (
            <FallbackProxyVersion
              name="fallbackProxyVersion"
              unsupportedMessage={!supportsXrayFallback ? "sing-box Trojan 不支持发送 PROXY 协议头，请选为关闭" : undefined}
            />
          ) : null}
          {(fallbackPort || defaultUnixFallback || fallbackListenerId || fallbacks?.length || supportsSingBoxTrojanFallback) ? (
            <FormList name="fallbacks">
              {(fields, { add, remove }) => (
                <div className="space-y-3">
                  {fields.map(field => (
                    <div key={field.key} className="rounded-lg border bg-background p-3.5">
                      <FieldSet className="gap-3">
                        <FieldLegend variant="label">回落规则 {field.name + 1}</FieldLegend>
                        {fallbackListenerOptions.length > 0 && <AppField name={[field.name, "targetListenerId"]} label="目标监听" trigger="onValueChange">
                          <ChoiceSelect clearable placeholder="手动填写地址和端口" options={fallbackListenerOptions} />
                        </AppField>}
                        <div className={pairedFields}>
                          {(supportsXrayFallback || !!fallbacks?.[field.name]?.serverName) && (
                            <AppField name={[field.name, "serverName"]} label="SNI"
                              rules={[{ validator: (_, value?: string) => !value?.trim() || supportsXrayFallback
                                ? Promise.resolve() : Promise.reject(new Error("sing-box Trojan 不支持按 SNI 匹配，请清空")) }]}>
                              <Input placeholder="example.com" />
                            </AppField>
                          )}
                          <AppField name={[field.name, "alpn"]} label="ALPN" trigger="onValueChange"
                            rules={supportsSingBoxTrojanFallback ? [{ required: true, whitespace: true, message: "请选择 ALPN" }] : []}>
                            <ChoiceSelect clearable={!supportsSingBoxTrojanFallback} options={(connection?.tls?.alpn || []).map(value => ({ value, label: value }))} />
                          </AppField>
                          {(supportsXrayFallback || !!fallbacks?.[field.name]?.path) && (
                            <AppField name={[field.name, "path"]} label="请求路径"
                              rules={[{ validator: (_, value?: string) => !value?.trim() || supportsXrayFallback
                                ? Promise.resolve() : Promise.reject(new Error("sing-box Trojan 不支持按路径匹配，请清空")) }]}>
                              <Input placeholder="/path" />
                            </AppField>
                          )}
                          {!fallbacks?.[field.name]?.targetListenerId && <>
                          <AppField name={[field.name, "host"]} label="目标地址"
                            rules={[
                              ...(supportsSingBoxTrojanFallback ? [{ required: true, whitespace: true, message: "请填写目标地址" }] : []),
                              { validator: (_, value?: string) => !supportsSingBoxTrojanFallback || !isUnixFallback(value)
                                ? Promise.resolve() : Promise.reject(new Error("sing-box 不支持 Unix socket 回落，请填写 TCP 地址")) },
                            ]}>
                            <Input placeholder="127.0.0.1" />
                          </AppField>
                          <AppField name={[field.name, "port"]} label="目标端口" trigger="onValueChange"
                            rules={[
                              { type: "integer", min: 1, max: 65535 },
                              { validator: (_, value) => {
                                const unix = !supportsSingBoxTrojanFallback && isUnixFallback(fallbacks?.[field.name]?.host);
                                return (unix ? !value : !!value)
                                  ? Promise.resolve()
                                  : Promise.reject(new Error(unix ? "Unix socket 请留空端口" : "请填写目标端口"));
                              } },
                            ]}>
                            <NumericInput min={1} max={65535} />
                          </AppField>
                          </>}
                          {(supportsXrayFallback || !!fallbacks?.[field.name]?.proxyVersion) && (
                            <FallbackProxyVersion
                              name={[field.name, "proxyVersion"]}
                              unsupportedMessage={!supportsXrayFallback ? "sing-box Trojan 不支持发送 PROXY 协议头，请选为关闭" : undefined}
                            />
                          )}
                        </div>
                        <ActionButton type="button" variant="outline" onClick={() => remove(field.name)}>移除回落规则</ActionButton>
                      </FieldSet>
                    </div>
                  ))}
                  {((supportsXrayFallback && (fallbackPort || defaultUnixFallback || fallbackListenerId) && fields.length < 32) ||
                    (supportsSingBoxTrojanFallback && !!connection?.tls?.enabled && !connection.tls.reality && fields.length < 32)) && (
                    <ActionButton type="button" variant="outline" onClick={() => add({})}>添加回落规则</ActionButton>
                  )}
                </div>
              )}
            </FormList>
          ) : null}
        </div>
      ) : null}
      {(showTCP || showUDP || xray) && (
        <Accordion type="multiple" className="gap-2">
          {showTCP && (
            <AccordionItem value="tcp" className="rounded-lg border bg-card">
              <AccordionTrigger className="items-center gap-2 px-3">
                <Activity aria-hidden="true" className="size-4 text-muted-foreground" />
                TCP 设置
              </AccordionTrigger>
              <AccordionContent forceMount className="space-y-4 px-3 pb-3">
                <NetworkToggle name={["tcp", "fastOpen"]} label="TCP Fast Open" description="启用后仍需要服务器内核支持" />
                {(xray || hasXrayTCP) && (
                  <FieldSet aria-label="TCP 传输参数" className="min-w-0 gap-3 rounded-lg bg-muted/40 p-3">
                    <FieldLegend variant="label" className="mb-0 px-1">TCP 传输参数</FieldLegend>
                    <AppField name={["tcp", "congestion"]} label="拥塞控制算法"
                      description="Linux 服务器须已启用所填算法"
                      rules={[{ pattern: /^[a-z0-9_-]{1,15}$/, message: "请输入有效的内核算法名称" }]}>
                      <Input placeholder="例如 cubic" />
                    </AppField>
                    <div className={pairedFields}>
                      <AppField name={["tcp", "maxSegmentSize"]} label="最大报文段（字节）" trigger="onValueChange"
                        rules={[{ type: "integer", min: 88, max: 32767 }]}>
                        <NumericInput min={88} max={32767} placeholder="核心默认" />
                      </AppField>

                      {(xray && version === "26.10.31-rw1" || !!tcp?.windowClamp) && (
                        <AppField name={["tcp", "windowClamp"]} label="接收窗口上限（字节）" trigger="onValueChange"
                          rules={[{ type: "integer", min: 0, max: 2147483647 }, {
                            validator: (_, value) => !value || xray && version === "26.10.31-rw1"
                              ? Promise.resolve() : Promise.reject(new Error("当前核心版本不支持监听接收窗口上限，请清空")),
                          }]}>
                          <NumericInput min={0} max={2147483647} placeholder="核心默认" />
                        </AppField>
                      )}
                      {(xray || !!tcp?.userTimeoutMillis) && (
                        <AppField name={["tcp", "userTimeoutMillis"]} label="TCP 用户超时（毫秒）" trigger="onValueChange"
                          rules={[{ type: "integer", min: 0, max: 2147483647 }]}>
                          <NumericInput min={0} max={2147483647} placeholder="核心默认" />
                        </AppField>
                      )}
                    </div>
                  </FieldSet>
                )}
                <FieldSet aria-label="TCP Keepalive" className="min-w-0 gap-3 rounded-lg bg-muted/40 p-3">
                  <FieldLegend variant="label" className="mb-0 px-1">TCP Keepalive</FieldLegend>
                  <AppField name={["tcp", "disableKeepAlive"]} label="关闭 TCP Keepalive"
                    className={toggleRow} valuePropName="checked" trigger="onCheckedChange"
                    description={tcp?.disableKeepAlive && (tcp.keepAliveIdleSeconds || tcp.keepAliveIntervalSeconds) ? "请清空下方的时间设置，或重新开启 Keepalive" : undefined}>
                    <Switch />
                  </AppField>
                  <div className={pairedFields}>
                    <Seconds name={["tcp", "keepAliveIdleSeconds"]} label="Keepalive 空闲时间（秒）" />
                    <Seconds name={["tcp", "keepAliveIntervalSeconds"]} label="Keepalive 探测间隔（秒）" />
                  </div>
                </FieldSet>
              </AccordionContent>
            </AccordionItem>
          )}
          {showUDP && (
            <AccordionItem value="udp" className="rounded-lg border bg-card">
              <AccordionTrigger className="items-center gap-2 px-3">
                <Network aria-hidden="true" className="size-4 text-muted-foreground" />
                UDP 设置
              </AccordionTrigger>
              <AccordionContent forceMount className="px-3 pb-3">
                <div className={pairedFields}>
                  {protocol !== "socks" && <NetworkToggle name={["udp", "fragment"]} label="UDP 分片" />}
                  <Seconds name={["udp", "timeoutSeconds"]} label="UDP NAT 超时（秒）" />
                </div>
              </AccordionContent>
            </AccordionItem>
          )}
          {xray && (
            <AccordionItem value="proxy" className="rounded-lg border bg-card">
              <AccordionTrigger className="items-center gap-2 px-3">
                <ArrowLeftRight aria-hidden="true" className="size-4 text-muted-foreground" />
                反向代理接入
              </AccordionTrigger>
              <AccordionContent forceMount className="px-3 pb-3">
                <AppField name="acceptProxyProtocol" label="接受 PROXY protocol"
                  description="启用后，前置代理须在每次连接时发送 PROXY 协议头"
                  className={toggleRow} valuePropName="checked" trigger="onCheckedChange">
                  <Switch />
                </AppField>
              </AccordionContent>
            </AccordionItem>
          )}
        </Accordion>
      )}
      {(incompatibleTCP || incompatibleUDP || incompatibleUDPFragment || incompatibleProxy) && (
        <Notice tone="warning" title="当前核心或协议不支持部分网络设置">
          <ActionButton variant="outline" onClick={() => {
            if (incompatibleTCP) form.setFieldValue("tcp", undefined);
            if (incompatibleUDP) form.setFieldValue("udp", undefined);
            if (incompatibleUDPFragment) form.setFieldValue(["udp", "fragment"], undefined);
            if (incompatibleProxy) form.setFieldValue("acceptProxyProtocol", undefined);
          }}>清除不支持的设置</ActionButton>
        </Notice>
      )}
    </FieldSet>
    </div>
  );
}
