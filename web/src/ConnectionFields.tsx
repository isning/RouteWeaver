import { realityTargetHosts } from "./reality-targets";
import { normalizeProtocolOptions } from "./connection-protocol-options";
import { PasswordInput } from "@/ui-patterns/password-input";
import { useEffect, useRef, useState, type ComponentProps, type ReactNode } from "react";
import { Plus, Trash2 } from "lucide-react";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import {
  Field,
  FieldLabel,
  FieldDescription,
  FieldSet,
  FieldLegend,
} from "@/components/ui/field";
import {
  Accordion,
  AccordionItem,
  AccordionTrigger,
  AccordionContent,
} from "@/components/ui/accordion";
import { Button } from "@/components/ui/button";
import { Badge } from "@/components/ui/badge";
import {
  AppField,
  FormList,
  useFormInstance,
  useWatch,
} from "@/ui-patterns/form";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { NumericInput } from "@/ui-patterns/numeric-input";
import { Notice } from "@/ui-patterns/notice";
import type { Connection } from "./types";

type HeaderRow = { name: string; value: string };
const xhttpMultiplexFields = [
  { key: "maxConnections", label: "最大连接数" },
  { key: "maxConcurrency", label: "最大并发数" },
  { key: "maxReuseTimes", label: "每条连接的复用次数" },
  { key: "maxRequests", label: "每条连接的请求数上限" },
  { key: "maxReusableSeconds", label: "连接复用时长（秒）" },
  { key: "keepaliveSeconds", label: "保活间隔（秒）" },
] as const;

type DraftTransport = NonNullable<Connection["transport"]> & {
  headerRows?: HeaderRow[];
  rawHTTPHeaderRows?: HeaderRow[];
  responseHeaderRows?: HeaderRow[];
};
function rawHTTPHeaderValues(headers: Record<string, string> | undefined, saved: Record<string, string[]> | undefined) {
  if (!headers) return saved;
  if (!Object.values(headers).some((value) => value.includes("\n"))) return undefined;
  return Object.fromEntries(Object.entries(headers).map(([name, value]) => [name, value.split("\n")]));
}
// Validate the decimal spelling before Number can round a fractional port into
// an integer. Decimal/exponent spellings accepted by NumericInput stay supported.
function connectionPort(value: unknown): number | undefined {
  if (typeof value === "number")
    return Number.isInteger(value) && value >= 1 && value <= 65535
      ? value
      : undefined;
  if (typeof value !== "string" || value.length > 256) return undefined;
  const match = /^\+?(?:(\d+)(?:\.(\d*))?|\.(\d+))(?:[eE]([+-]?\d+))?$/.exec(value);
  if (!match || match[0] !== value) return undefined;
  const fraction = match[2] ?? match[3] ?? "";
  const digits = ((match[1] || "") + fraction).replace(/^0+/, "");
  if (!digits) return undefined;
  const significant = digits.replace(/0+$/, "");
  const scale = Number(match[4] || 0) - fraction.length + digits.length - significant.length;
  if (!Number.isSafeInteger(scale) || scale < 0 || significant.length + scale > 5)
    return undefined;
  const port = Number(significant) * 10 ** scale;
  return port >= 1 && port <= 65535 ? port : undefined;
}

// Keep raw edits in the form, including incomplete input. This makes the host
// editors' existing dirty guards and resetFields lifecycle cover every edit.
function ConnectionPortInput({
  value,
  onPortChange,
  ...props
}: Omit<
  ComponentProps<typeof NumericInput>,
  "value" | "onValueChange" | "onInputText"
> & {
  value?: number | string | null;
  onPortChange?: (raw: string) => void;
}) {
  const numeric = useRef<number | null>(null);
  if (value == null || value === "") numeric.current = null;
  else if (
    (typeof value === "number" ||
      /^[+-]?(?:\d+\.?\d*|\.\d+)(?:[eE][+-]?\d+)?$/.test(value)) &&
    Number.isFinite(Number(value))
  ) numeric.current = Number(value);
  // Incomplete text must not change NumericInput's numeric prop: it would
  // overwrite the user's local spelling with the previous accepted value.
  return (
    <NumericInput
      {...props}
      value={numeric.current}
      min={1}
      max={65535}
      step={1}
      precision={0}
      aria-invalid={
        props["aria-invalid"] ||
        (value != null && value !== "" && connectionPort(value) === undefined) ||
        undefined
      }
      onInputText={onPortChange}
    />
  );
}

// Absent transport is TCP intent, but confirming its displayed default is not
// an edit. Filter that confirmation before the form marks the field touched.
function ConnectionTransportSelect({
  implicitTCP,
  value,
  onValueChange,
  ...props
}: ComponentProps<typeof ChoiceSelect<string>> & { implicitTCP?: boolean }) {
  return (
    <ChoiceSelect
      {...props}
      value={implicitTCP ? "tcp" : value}
      onValueChange={(next) => {
        if (implicitTCP && next === "tcp") return;
        onValueChange?.(next);
      }}
    />
  );
}

export function normalizeConnection(connection: Connection): Connection {
  const copy = normalizeProtocolOptions(connection);

  const port = connectionPort(copy.port);
  // This normalizer is also used for render-time comparisons. Invalid drafts
  // stay invalid here; the field validator prevents submitting them.
  if (port !== undefined) copy.port = port;
  // Direct-only TLS protocols have their own protocol envelope. Preserve unsupported values so
  // validation can reject them rather than silently erasing imported intent.
  if (["hysteria", "hysteria2", "anytls", "tuic"].includes(copy.protocol)) return copy;
  const secured = ["vless", "trojan", "vmess"].includes(copy.protocol);
  if (!secured) {
    delete copy.uuid;
    delete copy.flow;
    delete copy.packetEncoding;
    if (!["http", "naive", "masque"].includes(copy.protocol) || !copy.tls?.enabled) delete copy.tls;
    delete copy.transport;
  } else {
    delete copy.username;
    delete copy.method;
    if (copy.protocol !== "trojan") delete copy.password;
    if (copy.protocol !== "vless") {
      delete copy.flow;
      delete copy.packetEncoding;
    }
    if (copy.protocol === "trojan") delete copy.uuid;
    if (!copy.tls?.enabled) delete copy.tls;
    else if (
      copy.protocol !== "vless" ||
      (copy.tls.reality &&
        !copy.tls.reality.publicKey &&
        !copy.tls.reality.shortId)
    )
      copy.tls = { ...copy.tls, reality: undefined };
    const transport = copy.transport as DraftTransport | undefined;
    const headerRows = transport?.type === "tcp" ? transport.rawHTTPHeaderRows : transport?.headerRows;
    const headers = headerRows
        ? Object.fromEntries(
            headerRows
              .filter((row) => row.name.trim())
              .map((row) => [row.name.trim(), row.value]),
          )
        : transport?.headers;
    const responseHeaders = transport?.responseHeaderRows
      ? Object.fromEntries(transport.responseHeaderRows
          .filter((row) => row.name?.trim())
          .map((row) => [row.name.trim(), row.value]))
      : transport?.tcpHttpResponseHeaders;
    const hasFinalMaskDraft = !!transport?.finalMaskDraft?.trim();
    if (!transport?.type) {
      if (hasFinalMaskDraft) copy.transport = { type: "tcp" };
      else if (transport?.finalMask) copy.transport = { type: "tcp", finalMask: transport.finalMask };
      else delete copy.transport;
    }
    else if (transport.type === "tcp") {
      const requestValues = rawHTTPHeaderValues(headers, transport.tcpHttpRequestHeaderValues);
      const responseValues = rawHTTPHeaderValues(responseHeaders, transport.tcpHttpResponseHeaderValues);
      if (transport.tcpHttpHeader) copy.transport = {
        type: "tcp", tcpHttpHeader: true, tcpHttpPath: transport.tcpHttpPath || undefined,
        tcpHttpMethod: transport.tcpHttpMethod || undefined,
        ...(requestValues ? { tcpHttpRequestHeaderValues: requestValues } : headers && Object.keys(headers).length ? { headers } : {}),
        ...(responseValues ? { tcpHttpResponseHeaderValues: responseValues } : responseHeaders && Object.keys(responseHeaders).length ? { tcpHttpResponseHeaders: responseHeaders } : {}),
        tcpHttpStatus: transport.tcpHttpStatus ? Number(transport.tcpHttpStatus) : undefined,
      };
      else if (hasFinalMaskDraft) copy.transport = { type: "tcp" };
      else if (transport.finalMask) copy.transport = { type: "tcp", finalMask: transport.finalMask };
      else delete copy.transport;
    }
    else if (transport.type === "quic") copy.transport = { type: "quic" };
    else if (transport.type === "mkcp") copy.transport = { type: "mkcp", mkcp: transport.mkcp };
    else if (transport.type === "xhttp") {
      const cleanRange = (range?: { from?: number; to?: number }): { from: number; to: number } | undefined => {
        if (!range) return undefined;
        const cleaned = {
          ...(range.from !== undefined ? { from: range.from } : {}),
          ...(range.to !== undefined ? { to: range.to } : {}),
        };
        return Object.keys(cleaned).length ? cleaned as { from: number; to: number } : undefined;
      };
      const cleanXhttpMultiplex = (mux?: DraftTransport["xhttpMultiplex"]) => {
        if (!mux) return undefined;
        const cleanedRanges = mux.ranges
          ? Object.fromEntries(
              Object.entries(mux.ranges)
                .map(([key, range]) => {
                  const nextRange = {
                    ...(range?.min !== undefined ? { min: range.min } : {}),
                    ...(range?.max !== undefined ? { max: range.max } : {}),
                  };
                  return [key, nextRange] as const;
                })
                .filter(([, range]) => Object.keys(range).length > 0),
            )
          : undefined;
        const cleaned = Object.fromEntries(
          Object.entries({
            ...mux,
            ranges: cleanedRanges && Object.keys(cleanedRanges).length ? cleanedRanges : undefined,
          }).filter(([, value]) => value !== undefined),
        ) as DraftTransport["xhttpMultiplex"];
        return cleaned && Object.keys(cleaned).length ? cleaned : undefined;
      };
      copy.transport = Object.fromEntries(
        Object.entries({
          type: "xhttp",
          path: transport.path,
          host: transport.host,
          mode: transport.mode,
          headers: headers && Object.keys(headers).length ? headers : undefined,
          xhttpMultiplex: cleanXhttpMultiplex(transport.xhttpMultiplex),
          xhttpPaddingBytes: cleanRange(transport.xhttpPaddingBytes),
          xhttpUplinkHttpMethod: transport.xhttpUplinkHttpMethod,
          xhttpMaxEachPostBytes: cleanRange(transport.xhttpMaxEachPostBytes),
          xhttpMinPostsIntervalMs: cleanRange(transport.xhttpMinPostsIntervalMs),
          xhttpStreamUpServerSecs: cleanRange(transport.xhttpStreamUpServerSecs),
          xhttpMaxBufferedPosts: transport.xhttpMaxBufferedPosts,
          xhttpNoGrpcHeader: transport.xhttpNoGrpcHeader,
          xhttpNoSseHeader: transport.xhttpNoSseHeader,
          xhttpPaddingObfsMode: transport.xhttpPaddingObfsMode,
          xhttpPaddingKey: transport.xhttpPaddingKey,
          xhttpPaddingHeader: transport.xhttpPaddingHeader,
          xhttpPaddingPlacement: transport.xhttpPaddingPlacement,
          xhttpPaddingMethod: transport.xhttpPaddingMethod,
          xhttpServerMaxHeaderBytes: transport.xhttpServerMaxHeaderBytes,
          xhttpSessionIDPlacement: transport.xhttpSessionIDPlacement,
          xhttpSessionIDKey: transport.xhttpSessionIDKey,
          xhttpSessionIDTable: transport.xhttpSessionIDTable,
          xhttpSessionIDLength: cleanRange(transport.xhttpSessionIDLength),
          xhttpSeqPlacement: transport.xhttpSeqPlacement,
          xhttpSeqKey: transport.xhttpSeqKey,
          xhttpUplinkDataPlacement: transport.xhttpUplinkDataPlacement,
          xhttpUplinkDataKey: transport.xhttpUplinkDataKey,
          xhttpUplinkChunkSize: transport.xhttpUplinkChunkSize,
        }).filter(([, value]) => value !== undefined),
      ) as Connection["transport"];
    }
    else if (transport.type === "grpc")
      copy.transport = {
        type: "grpc",
        serviceName: transport.serviceName,
        ...(transport.grpcMultiMode ? { grpcMultiMode: true } : {}),
        ...(transport.grpcKeepalive?.idleSeconds || transport.grpcKeepalive?.timeoutSeconds || transport.grpcKeepalive?.permitWithoutStream
          ? { grpcKeepalive: transport.grpcKeepalive } : {}),
        ...(transport.authority ? { authority: transport.authority } : {}),
      };
    else {
      copy.transport = {
        type: transport.type,
        path: transport.path,
        host: transport.host,
        ...(transport.type === "http" ? {
          httpHosts: transport.httpHosts,
          httpMethod: transport.httpMethod,
          ...(transport.httpIdleTimeoutSeconds ? { httpIdleTimeoutSeconds: Number(transport.httpIdleTimeoutSeconds) } : {}),
          ...(transport.httpPingTimeoutSeconds ? { httpPingTimeoutSeconds: Number(transport.httpPingTimeoutSeconds) } : {}),
        } : {}),
        ...(transport.type === "ws" ? { maxEarlyData: transport.maxEarlyData, earlyDataHeaderName: transport.earlyDataHeaderName } : {}),
        ...(headers && Object.keys(headers).length ? { headers } : {}),
      };
    }
    if (copy.transport && transport?.finalMaskDraft !== undefined) {
      const raw = transport.finalMaskDraft.trim();
      if (!raw) delete copy.transport.finalMask;
      else {
        try { copy.transport.finalMask = JSON.parse(raw); }
        catch { /* The field validator blocks submission and preserves the draft. */ }
      }
    } else if (copy.transport && transport?.finalMask) {
      copy.transport.finalMask = transport.finalMask;
    }
    if (copy.transport?.type === "tcp" && !copy.transport.tcpHttpHeader && !copy.transport.finalMask) {
      delete copy.transport;
    }
  }
  if (copy.protocol === "masque" && copy.masque?.headerRows) {
    const { headerRows, ...masqueOptions } = copy.masque;
    const headers = Object.fromEntries(headerRows.filter((row) => row.name.trim()).map((row) => [row.name.trim(), row.value]));
    copy.masque = { ...masqueOptions, headers: Object.keys(headers).length ? headers : undefined };
  }
  if (copy.protocol !== "vmess") delete copy.vmessSecurity;
  if (["socks", "socks4", "socks4a", "http", "mixed"].includes(copy.protocol)) delete copy.method;
  if (copy.protocol !== "snell") delete copy.snell;
  if (copy.protocol !== "ssh") {
    delete copy.sshHostKey;
    delete copy.sshAlgorithms;
    delete copy.sshPrivateKey;
    delete copy.sshPrivateKeyPassphrase;
  }
  if (["socks4", "socks4a"].includes(copy.protocol)) delete copy.password;
  if (copy.protocol === "shadowsocks") delete copy.username;
  if (copy.tls) {
    const cleanedTLS = { ...copy.tls };
    if (cleanedTLS.fragment) {
      const delay = cleanedTLS.fragmentFallbackDelay?.trim();
      if (delay) cleanedTLS.fragmentFallbackDelay = delay;
      else delete cleanedTLS.fragmentFallbackDelay;
    } else {
      delete cleanedTLS.fragment;
      delete cleanedTLS.fragmentFallbackDelay;
    }
    if (!cleanedTLS.recordFragment) delete cleanedTLS.recordFragment;
    if (!cleanedTLS.kernelTx) delete cleanedTLS.kernelTx;
    if (!cleanedTLS.kernelRx) delete cleanedTLS.kernelRx;
    const spoof = cleanedTLS.spoof?.trim();
    if (spoof) {
      cleanedTLS.spoof = spoof;
      const method = cleanedTLS.spoofMethod?.trim();
      if (method) cleanedTLS.spoofMethod = method;
      else delete cleanedTLS.spoofMethod;
    } else {
      delete cleanedTLS.spoof;
      delete cleanedTLS.spoofMethod;
    }
    copy.tls = cleanedTLS;
  }
  return copy;
}

function SSHPrivateKeyField({ name }: { name: string[] }) {
  const form = useFormInstance();
  const readVersion = useRef(0);
  const pending = useRef(false);
  const [reading, setReading] = useState(false);
  const [fileError, setFileError] = useState("");
  useEffect(() => () => { readVersion.current++; }, []);

  async function readKey(file: File) {
    const version = ++readVersion.current;
    const previous = form.getFieldValue(name);
    pending.current = false;
    setReading(false);
    setFileError("");
    if (file.size > 128 * 1024) {
      setFileError("SSH 私钥文件不能超过 128 KB");
      return;
    }
    pending.current = true;
    setReading(true);
    try {
      const key = await file.text();
      if (version !== readVersion.current || form.getFieldValue(name) !== previous) return;
      if (!key.trim()) {
        setFileError("SSH 私钥文件为空");
        return;
      }
      form.setFieldValue(name, key);
    } catch {
      if (version === readVersion.current) setFileError("无法读取 SSH 私钥文件");
    } finally {
      if (version === readVersion.current) {
        pending.current = false;
        setReading(false);
      }
    }
  }

  return (
    <div className="grid gap-2 sm:col-span-2">
      <AppField name={name} label="SSH 私钥" rules={[{
        validator: async () => {
          if (pending.current) throw new Error("请等待 SSH 私钥文件读取完成");
        },
      }]}>
        <Textarea rows={4} autoComplete="off" spellCheck={false} />
      </AppField>
      <label className="grid gap-2 text-sm font-medium">
        读取 SSH 私钥文件
        <Input type="file" onChange={(event) => {
          const file = event.currentTarget.files?.[0];
          event.currentTarget.value = "";
          if (file) void readKey(file);
        }} />
      </label>
      {reading && <p role="status" className="text-sm text-muted-foreground">正在读取 SSH 私钥</p>}
      {fileError && <p role="alert" className="text-sm text-destructive">{fileError}</p>}
    </div>
  );
}

function ConnectionSection({
  sectioned,
  divided = true,
  ariaLabel,
  legend,
  showLegend = true,
  children,
}: {
  sectioned: boolean;
  divided?: boolean;
  ariaLabel: string;
  legend?: string;
  showLegend?: boolean;
  children: ReactNode;
}) {
  return (
    <div
      className={
        sectioned
          ? "rounded-lg border bg-card p-5 sm:p-6"
          : divided
            ? "border-t pt-5"
            : undefined
      }
    >
      <FieldSet className="min-w-0" aria-label={ariaLabel}>
        {showLegend && legend && (
          <FieldLegend
            variant={sectioned ? "legend" : "label"}
            className={
              sectioned
                ? "mb-0 w-full border-b pb-3 text-base font-semibold tracking-tight text-foreground"
                : "mb-0 font-semibold text-foreground"
            }
          >
            {legend}
          </FieldLegend>
        )}
        {children}
      </FieldSet>
    </div>
  );
}

export function ConnectionFields({
  prefix = ["connection"],
  server = false,
  sectioned = false,
  showAddressLegend = true,
  collapseMultiplex = false,
  authentication,
  principalProtocols = [],
  serverCertificateField,
  serverRealityField,
  targetCore,
  targetVersion,
  allowUnchangedUnsupportedProtocol = false,
  directTlsUnavailableReason,
  anytlsUnavailableReason,
  anytlsConnector = false,
  shadowTLSConnector = false,
}: {
  prefix?: string[];
  server?: boolean;
  sectioned?: boolean;
  showAddressLegend?: boolean;
  collapseMultiplex?: boolean;
  authentication?: string;
  principalProtocols?: string[];
  serverCertificateField?: ReactNode;
  serverRealityField?: ReactNode;
  targetCore?: string;
  targetVersion?: string;
  allowUnchangedUnsupportedProtocol?: boolean;
  directTlsUnavailableReason?: string;
  anytlsUnavailableReason?: string;
  anytlsConnector?: boolean;
  shadowTLSConnector?: boolean;
}) {
  const form = useFormInstance();
  // useWatch subscribes after the first commit. Conditional controls must read
  // the connected form's current values immediately, not an empty placeholder.
  const protocol = useWatch([...prefix, "protocol"], form) ??
    form.getFieldValue([...prefix, "protocol"]);
  const naiveQuic = useWatch([...prefix, "naiveQuic"], { form, preserve: true });
  const snellVersion = useWatch([...prefix, "snell", "version"], { form, preserve: true });
  const snellObfsMode = useWatch([...prefix, "snell", "obfsMode"], { form, preserve: true });
  const udpOverTcp = useWatch([...prefix, "udpOverTcpVersion"], { form, preserve: true }) as number | undefined;
  const isManagedSingBox =
    server &&
    (targetCore === "managed-sing-box" ||
      targetCore === "routeweaver/managed-sing-box");
  const isSingBoxCore =
    (!server && targetCore === "sing-box") ||
    targetCore === "managed-sing-box" ||
    targetCore === "routeweaver/managed-sing-box";
  const isXrayCore =
    (!server && targetCore === "xray") ||
    targetCore === "managed-xray" ||
    targetCore === "routeweaver/managed-xray";
  const isManagedXray =
    server &&
    (targetCore === "managed-xray" ||
      targetCore === "routeweaver/managed-xray");
  const isXrayCurrent =
    targetVersion === "26.10.31" || targetVersion === "26.10.31-rw1";
  const supportsUdpOverTcp = !server && ((isSingBoxCore && ["socks", "shadowsocks", "naive"].includes(protocol)) ||
    (targetCore === "mihomo" && protocol === "shadowsocks"));
  const outboundMux = useWatch([...prefix, "multiplex"], { form, preserve: true }) as Connection["multiplex"];
  const supportsOutboundMux = !server && isSingBoxCore && ["vless", "vmess", "trojan", "shadowsocks"].includes(protocol);
  const tls = useWatch([...prefix, "tls"], { form, preserve: true }) ??
    form.getFieldValue([...prefix, "tls"]);
  const transport = useWatch([...prefix, "transport", "type"], {
    form,
    preserve: true,
  }) ?? form.getFieldValue([...prefix, "transport", "type"]);
  const initialTransport = useRef(transport);
  const authority = useWatch([...prefix, "transport", "authority"], {
    form,
    preserve: true,
  }) ?? form.getFieldValue([...prefix, "transport", "authority"]);
  const hostTemplateOnly =
    server && isSingBoxCore && transport === "ws";
  const flow = useWatch([...prefix, "flow"], { form, preserve: true }) ??
    form.getFieldValue([...prefix, "flow"]);
  const vmessSecurity = useWatch([...prefix, "vmessSecurity"], {
    form,
    preserve: true,
  }) ?? form.getFieldValue([...prefix, "vmessSecurity"]);
  const packetEncoding = useWatch([...prefix, "packetEncoding"], {
    form,
    preserve: true,
  }) ?? form.getFieldValue([...prefix, "packetEncoding"]);
  const uuidLabel = server ? "共享 UUID" : "用户 UUID";
  const principalListener = server && authentication === "principals";
  const tuicNetwork = useWatch([...prefix, "tuic", "network"], { form, preserve: true });
  const tuicUDPOverStream = useWatch([...prefix, "tuic", "udpOverStream"], { form, preserve: true });
  const hysteria2 = protocol === "hysteria2";
  const hysteria = protocol === "hysteria";
  const hysteriaObfsType = useWatch([...prefix, "hysteria2", "obfs", "type"], { form, preserve: true });
  const directTls = hysteria || hysteria2 || protocol === "anytls" || protocol === "tuic";
  const masque = protocol === "masque";
  const protocolUnavailableReason = hysteria || hysteria2 || protocol === "tuic" ? directTlsUnavailableReason : anytlsUnavailableReason;
  const directTlsName = hysteria ? "Hysteria v1" : hysteria2 ? "Hysteria2" : protocol === "tuic" ? "TUIC" : "AnyTLS";
  const directTlsTarget = !targetCore ||
    (!server && targetCore === "sing-box" &&
      (!targetVersion || ["1.14.3", "1.14.4"].includes(targetVersion))) ||
    ((targetCore === "managed-sing-box" || targetCore === "routeweaver/managed-sing-box") &&
      (!targetVersion || targetVersion === "1.14.4-rw1")) ||
    (!server && targetCore === "mihomo" && (!targetVersion || targetVersion === "1.19.32"));
  const currentConnection = useWatch(prefix, { form, preserve: true }) ?? form.getFieldValue(prefix);
  const directTlsConflicts = directTls ? [
    ...["uuid", "flow", "packetEncoding", "method", "username", "vmessSecurity", "transport"]
      .filter((key) => !(protocol === "tuic" && key === "uuid"))
      .filter((key) => currentConnection?.[key] != null && currentConnection[key] !== "")
      .map((key) => ({ path: [...prefix, key], label: ({ uuid: "UUID", flow: "Flow", packetEncoding: "数据包编码", method: "加密方式", username: "用户名", vmessSecurity: "VMess 加密方式", transport: "传输参数" } as Record<string, string>)[key] })),
    ...(tls?.reality ? [{ path: [...prefix, "tls", "reality"], label: "REALITY" }] : []),
    ...(tls?.fingerprint ? [{ path: [...prefix, "tls", "fingerprint"], label: "客户端指纹" }] : []),
  ] : [];
  const xrayEarlyData = !server && isXrayCore;
  const earlyDataSupported = xrayEarlyData || !targetCore || isSingBoxCore || targetCore === "mihomo";
  const earlyDataConfigured = !!currentConnection?.transport?.maxEarlyData || !!currentConnection?.transport?.earlyDataHeaderName;
  const quicTransport = transport === "quic";
  const rawHTTPHeader = useWatch([...prefix, "transport", "tcpHttpHeader"], { form, preserve: true });
  const mkcpTransport = transport === "mkcp";
  const httpTransport = transport === "http";
  const httpTimeoutsSupported = !server && isSingBoxCore;
  const httpTimeoutsConfigured = !!(
    currentConnection?.transport?.httpIdleTimeoutSeconds ||
    currentConnection?.transport?.httpPingTimeoutSeconds
  );
  const grpcKeepaliveSupported = !server && (isXrayCore || isSingBoxCore);
  const grpcKeepalive = currentConnection?.transport?.grpcKeepalive;
  const outboundTLSAdvancedSupported =
    !server &&
    isSingBoxCore &&
    !["hysteria", "hysteria2", "tuic", "naive", "shadowtls", "masque"].includes(protocol) &&
    !quicTransport &&
    !mkcpTransport &&
    transport !== "xhttp";
  const outboundTLSAdvancedConfigured = !!(
    tls?.fragment ||
    tls?.fragmentFallbackDelay ||
    tls?.recordFragment ||
    tls?.kernelTx ||
    tls?.kernelRx ||
    tls?.spoof ||
    tls?.spoofMethod
  );
  const shadowTLS = protocol === "shadowtls";
  const shadowTLSVersion = useWatch([...prefix, "shadowTlsVersion"], { form, preserve: true });
  const httpProxy = protocol === "http" || protocol === "naive" || shadowTLS;
  const secured = httpProxy || ["vless", "trojan", "vmess", "hysteria", "hysteria2", "anytls", "tuic", "masque"].includes(protocol);
  const security = tls?.enabled ? (tls.reality ? "reality" : "tls") : "none";
  const xrayReality = isXrayCore && security === "reality";
  const realityTransportBlocked =
    isXrayCore && ["ws", "httpupgrade", "mkcp"].includes(transport);
  const authorityUnsupported =
    server || (!!targetCore && !isXrayCore);
  const fingerprints = [
    "chrome",
    "firefox",
    "safari",
    "ios",
    "android",
    "edge",
    "360",
    "qq",
    "random",
    ...(targetCore === "mihomo" ? [] : ["randomized"]),
  ];
  const fingerprintUnsupported =
    (isSingBoxCore || targetCore === "mihomo") &&
    tls?.fingerprint &&
    !fingerprints.includes(tls.fingerprint);
  const field = (name: string) => [...prefix, name];
  const xhttpOption = {
    value: "xhttp",
    label: (
      <span className="inline-flex flex-wrap items-center gap-2">
        XHTTP <Badge variant="secondary">仅 Xray</Badge>
      </span>
    ),
    disabled: !isXrayCore,
  };
  const transportOptions = [
    { value: "tcp", label: "TCP" },
    { value: "ws", label: "WebSocket", disabled: xrayReality },
    { value: "httpupgrade", label: "HTTP Upgrade", disabled: xrayReality },
    { value: "grpc", label: "gRPC", disabled: isManagedSingBox },
    { value: "http", label: "HTTP 传输", disabled: isManagedSingBox || !isSingBoxCore },
    { value: "quic", label: "QUIC", disabled: !isSingBoxCore },
    { value: "mkcp", label: "mKCP", disabled: !isXrayCore || !isXrayCurrent || xrayReality },
    xhttpOption,
  ];
  return (
    <div className="space-y-5">
      {((currentConnection?.hysteria && protocol !== "hysteria") || (currentConnection?.hysteria2 && protocol !== "hysteria2") || (currentConnection?.tuic && protocol !== "tuic")) && <Notice tone="warning" title="移除不适用于当前协议的参数">
        {currentConnection?.hysteria && protocol !== "hysteria" && <AppField name={[...prefix,"hysteria"]} noStyle trigger="onClear"><ClearValueButton>移除 Hysteria v1 参数</ClearValueButton></AppField>}
        {currentConnection?.hysteria2 && protocol !== "hysteria2" && <AppField name={[...prefix,"hysteria2"]} noStyle trigger="onClear"><ClearValueButton>移除 Hysteria2 参数</ClearValueButton></AppField>}
        {currentConnection?.tuic && protocol !== "tuic" && <AppField name={[...prefix,"tuic"]} noStyle trigger="onClear"><ClearValueButton>移除 TUIC 参数</ClearValueButton></AppField>}
      </Notice>}
      <ConnectionSection
        sectioned={sectioned}
        divided={false}
        ariaLabel={server ? "监听地址" : "连接地址"}
        legend={server ? "监听地址" : "连接地址"}
        showLegend={showAddressLegend}
      >
        <div className="grid gap-4 sm:grid-cols-[minmax(0,1fr)_11rem]">
          <AppField
            name={field("host")}
            label={server ? "监听 IP" : "连接地址"}
            description={
              server
                ? "0.0.0.0 监听全部 IPv4，:: 监听全部 IPv6，127.0.0.1 仅限本机或前置反代接入"
                : undefined
            }
            rules={[
              {
                required: true,
                message: server ? "填写具体监听 IP" : "填写连接地址",
              },
            ]}
          >
            <Input placeholder={server ? "0.0.0.0" : "server.example.com"} />
          </AppField>
          <AppField
            name={field("port")}
            label="端口"
            trigger="onPortChange"
            rules={[
              { required: true, message: "填写端口" },
              {
                validator: (_, value) => connectionPort(value) !== undefined
                  ? Promise.resolve()
                  : Promise.reject(new Error("端口范围为 1–65535，且必须是整数")),
              },
            ]}
          >
            <ConnectionPortInput placeholder={server ? "例如 443" : undefined} />
          </AppField>
        </div>
        {server && (
          <p className="text-xs text-muted-foreground">
            监听地址属于服务器；客户端使用的公开地址在线路中配置。
          </p>
        )}
      </ConnectionSection>
      <ConnectionSection
        sectioned={sectioned}
        divided
        ariaLabel="协议与认证"
        legend="协议与认证"
      >
        <div className="grid min-w-0 gap-4 sm:grid-cols-2">
          <AppField
            name={field("protocol")}
            label="协议"
            trigger="onValueChange"
            rules={[
              { required: true, message: "选择协议" },
              { validator: (_, value) => !principalListener || !principalProtocols.length || allowUnchangedUnsupportedProtocol || principalProtocols.includes(value)
                ? Promise.resolve() : Promise.reject(new Error("请选择支持独立用户凭据的协议")) },
              { validator: (_, value) => !["hysteria", "hysteria2", "anytls", "tuic"].includes(value) || !protocolUnavailableReason
                ? Promise.resolve() : Promise.reject(new Error(protocolUnavailableReason)) },
              { validator: (_, value) => !["hysteria", "hysteria2", "anytls", "tuic"].includes(value) || allowUnchangedUnsupportedProtocol || directTlsTarget
                ? Promise.resolve() : Promise.reject(new Error(`${directTlsName} 不支持当前核心版本，请更换核心或协议。`)) },
              { validator: (_, value) => !["hysteria", "hysteria2", "anytls", "tuic"].includes(value) || allowUnchangedUnsupportedProtocol || !directTlsConflicts.length
                ? Promise.resolve() : Promise.reject(new Error(`请先移除 ${directTlsName} 不支持的参数。`)) },
            ]}
          >
            <ChoiceSelect
              disabled={principalListener && !principalProtocols.length}
              searchable={false}
              onValueChange={(value) => {
                if (value === "masque") {
                  form.setFieldValue([...prefix, "tls", "enabled"], true);
                  form.setFieldValue([...prefix, "tls", "alpn"], undefined);
                }
                if (["hysteria", "hysteria2", "anytls", "tuic"].includes(value ?? "")) {
                  form.setFieldValue([...prefix, "tls", "enabled"], true);
                  if (!form.getFieldValue([...prefix, "tls", "alpn"])) form.setFieldValue([...prefix, "tls", "alpn"], ["h3"]);
                }
                if (value === "shadowtls") {
                  form.setFieldValue(field("shadowTlsVersion"), 3);
                  form.setFieldValue([...prefix, "tls", "enabled"], true);
                }
              }}
              options={[
                { value: "socks", label: "SOCKS5" },
                ...(!server && (!targetCore || isSingBoxCore) ? [
                  { value: "socks4", label: "SOCKS4" },
                  { value: "socks4a", label: "SOCKS4a" },
                  { value: "ssh", label: "SSH" },
                ] : []),
                { value: "http", label: "HTTP CONNECT" },
                ...(!server && isSingBoxCore && shadowTLSConnector ? [{ value: "shadowtls", label: "ShadowTLS" }] : []),
                ...(protocol === "naive" || (!server && isSingBoxCore) ? [{ value: "naive", label: "Naive", disabled: server || !isSingBoxCore }] : []),
                ...(server && isSingBoxCore ? [{ value: "mixed", label: "Mixed（HTTP / SOCKS）" }] : []),
                ...(isSingBoxCore ? [{ value: "snell", label: "Snell" }] : []),
                { value: "shadowsocks", label: "Shadowsocks" },
                { value: "vless", label: "VLESS" },
                { value: "trojan", label: "Trojan" },
                { value: "vmess", label: "VMess AEAD" },
                ...(!server && isXrayCore && isXrayCurrent ? [{ value: "masque", label: "MASQUE" }] : []),
                ...(isSingBoxCore && (!server || principalListener) ? [{ value: "hysteria", label: "Hysteria v1", disabled: !directTlsTarget || !!directTlsUnavailableReason }] : []),
                { value: "hysteria2", label: "Hysteria2", disabled: !directTlsTarget || !!directTlsUnavailableReason },
                { value: "anytls", label: "AnyTLS", disabled: !directTlsTarget || !!anytlsUnavailableReason },
                { value: "tuic", label: "TUIC v5", disabled: !directTlsTarget || !!directTlsUnavailableReason },
              ].map(option => ({ ...option, disabled: option.disabled || (principalListener && principalProtocols.length > 0 && !principalProtocols.includes(option.value)) }))}
            />
          </AppField>
          {server && ["vless", "vmess", "trojan", "socks", "http", "mixed", "hysteria", "hysteria2", "anytls", "tuic"].includes(protocol) && (
            <div className="flex flex-col justify-center gap-1 rounded-lg border bg-muted/30 px-3.5 py-2.5 sm:mt-6 sm:self-start">
              <span className="text-xs font-medium text-foreground">认证方式：独立用户凭据</span>
              <p className="text-xs text-muted-foreground">
                在「配置用户入口」中按用户设置连接凭据。
              </p>
            </div>
          )}
        {shadowTLS && (
          <>
            <AppField name={field("shadowTlsVersion")} trigger="onValueChange" label="ShadowTLS 版本" rules={[{ required: true }]}>
              <ChoiceSelect searchable={false} options={[1, 2, 3].map(value => ({ value, label: `v${value}` }))}
                onValueChange={(value) => { if (value === 1) form.setFieldValue(field("password"), undefined); }} />
            </AppField>
            {shadowTLSVersion !== 1 && (
              <AppField name={field("password")} label="ShadowTLS 密码" rules={[{ required: true, message: "填写连接密码" }]}>
                <PasswordInput autoComplete="new-password" />
              </AppField>
            )}
            <p className="text-sm text-muted-foreground sm:col-span-2">ShadowTLS 仅提供外层握手封装，不能单独作为出口；请在另一连接器的「上游连接器」中引用它。</p>
          </>
        )}
        {protocol === "naive" && (
          <>
            <AppField name={field("naiveQuic")} label="使用 QUIC（HTTP/3）" valuePropName="checked" trigger="onCheckedChange">
              <Switch onCheckedChange={(checked) => {
                if (!checked) {
                  form.setFieldValue(field("naiveQuicCongestionControl"), undefined);
                  form.setFieldValue(field("naiveQuicSessionReceiveWindow"), undefined);
                }
              }} />
            </AppField>
            {!server && (
              <div className="sm:col-span-2">
                <TransportHeaders prefix={prefix} naive />
              </div>
            )}
            {!server && (
              <AppField name={field("naiveConcurrency")} trigger="onValueChange" label="并发隧道数"
                description="同时建立多条隧道会使流量更容易被识别">
                <NumericInput min={0} max={64} precision={0} placeholder="核心默认" />
              </AppField>
            )}
            {!server && (
              <AppField name={field("naiveReceiveWindow")} trigger="onValueChange"
                label={naiveQuic ? "QUIC 流接收窗口（字节）" : "HTTP/2 会话接收窗口（字节）"}>
                <NumericInput min={0} max={2147483647} precision={0} placeholder="核心默认" />
              </AppField>
            )}
            {!server && naiveQuic && (
              <AppField name={field("naiveQuicSessionReceiveWindow")} trigger="onValueChange" label="QUIC 会话接收窗口（字节）">
                <NumericInput min={0} max={2147483647} precision={0} placeholder="核心默认" />
              </AppField>
            )}
            {!server && naiveQuic && (
              <AppField name={field("naiveQuicCongestionControl")} trigger="onValueChange" label="出站拥塞控制">
                <ChoiceSelect searchable={false} options={[
                  { value: "", label: "核心默认" }, { value: "bbr", label: "BBR" },
                  { value: "bbr2", label: "BBRv2" }, { value: "cubic", label: "CUBIC" }, { value: "reno", label: "New Reno" },
                ]} />
              </AppField>
            )}
          </>
        )}
        {protocol === "snell" && (
          <>
            <AppField name={[...prefix, "snell", "version"]} trigger="onValueChange" label="Snell 版本" rules={[{ required: true }]}>
              <ChoiceSelect options={[
                { value: 4, label: server ? "v5（兼容 v4 客户端）" : "v4" },
                { value: 6, label: "v6" },
              ]} searchable={false} onValueChange={() => {
                for (const field of ["obfsMode", "obfsHost", "mode"]) form.setFieldValue([...prefix, "snell", field], undefined);
              }} />
            </AppField>
            <AppField name={field("password")} label={server ? "端点密钥" : "预共享密钥"} rules={[{ required: true }]}>
              <PasswordInput autoComplete="new-password" />
            </AppField>
            {!server && (
              <AppField name={[...prefix, "snell", "userKey"]} label="用户密钥">
                <PasswordInput autoComplete="new-password" />
              </AppField>
            )}
            {snellVersion === 4 && (
              <AppField name={[...prefix, "snell", "obfsMode"]} trigger="onValueChange" label="混淆">
                <ChoiceSelect options={[{ value: "none", label: "关闭" }, { value: "http", label: "HTTP" }]} searchable={false}
                  onValueChange={(value) => { if (value !== "http") form.setFieldValue([...prefix, "snell", "obfsHost"], undefined); }} />
              </AppField>
            )}
            {snellVersion === 4 && !server && snellObfsMode === "http" && (
              <AppField name={[...prefix, "snell", "obfsHost"]} label="HTTP Host">
                <Input autoComplete="off" />
              </AppField>
            )}
            {snellVersion === 6 && (
              <AppField name={[...prefix, "snell", "mode"]} trigger="onValueChange" label="流量整形">
                <ChoiceSelect options={[
                  { value: "default", label: "默认" }, { value: "unshaped", label: "关闭" }, { value: "unsafe-raw", label: "Unsafe Raw" },
                ]} searchable={false} />
              </AppField>
            )}
            {!server && (
              <>
                <AppField name={[...prefix, "snell", "network"]} trigger="onValueChange" label="网络">
                  <ChoiceSelect options={[{ value: "", label: "TCP 和 UDP" }, { value: "tcp", label: "TCP" }, { value: "udp", label: "UDP" }]} searchable={false} />
                </AppField>
                <AppField name={[...prefix, "snell", "reuse"]} label="复用连接" valuePropName="checked" trigger="onCheckedChange">
                  <Switch />
                </AppField>
              </>
            )}
          </>
        )}
        {masque && !server && (
          <div className="rounded-lg border bg-muted/20 p-3.5 sm:col-span-2">
            <FieldSet className="min-w-0" aria-label="MASQUE 请求">
              <FieldLegend variant="label">MASQUE 请求</FieldLegend>
              <div className="grid gap-4 sm:grid-cols-2">
                <AppField name={[...prefix, "masque", "authority"]} label="请求域名（Authority）" description="留空时使用 SNI；再留空则使用服务器地址。">
                  <Input placeholder="example.com" />
                </AppField>
                <AppField name={[...prefix, "masque", "path"]} label="请求路径" description="须与服务器监听端的路径一致。">
                  <Input placeholder="RFC 9484 默认路径" />
                </AppField>
                <AppField name={[...prefix, "masque", "remoteDns"]} label="隧道内 DNS" description="每行一个 IP 地址"
                  getValueProps={(value) => ({ value: Array.isArray(value) ? value.join("\n") : "" })}
                  getValueFromEvent={(event) => event.target.value.split(/[\s,]+/).filter(Boolean)}>
                  <Textarea rows={3} className="font-mono" placeholder={"1.1.1.1\n2606:4700:4700::1111"} />
                </AppField>
              </div>
              <TransportHeaders prefix={prefix} masque />
            </FieldSet>
          </div>
        )}
        {protocol === "ssh" && (
          <>
            <AppField name={field("username")} label="用户名" rules={[{ required: true }]}>
              <Input autoComplete="off" />
            </AppField>
            <AppField name={field("password")} label="密码" description="可与私钥同时配置">
              <Input type="password" autoComplete="new-password" />
            </AppField>
            <SSHPrivateKeyField name={field("sshPrivateKey")} />
            <AppField name={field("sshPrivateKeyPassphrase")} label="私钥口令" description="私钥已加密时填写">
              <Input type="password" autoComplete="new-password" />
            </AppField>
            <AppField name={field("sshHostKey")} label="SSH 主机公钥" description="每行一把公钥" rules={[{ required: true }]}>
              <Textarea rows={3} autoComplete="off" placeholder="ssh-ed25519 AAAA…" />
            </AppField>
            <Accordion type="single" collapsible className="sm:col-span-2">
              <AccordionItem value="ssh-algorithms">
                <AccordionTrigger>SSH 高级选项</AccordionTrigger>
                <AccordionContent className="grid gap-4 sm:grid-cols-2">
                  <p className="text-sm text-muted-foreground sm:col-span-2">多个算法用逗号分隔</p>
                  {([
                    ["hostKeyAlgorithms", "主机公钥算法"],
                    ["ciphers", "加密算法"],
                    ["macs", "消息认证算法"],
                    ["keyExchanges", "密钥交换算法"],
                  ] as const).map(([key, label]) => (
                    <AppField key={key} name={[...prefix, "sshAlgorithms", key]} label={label}
                      getValueProps={(value) => ({ value: Array.isArray(value) ? value.join(",") : "" })}
                      getValueFromEvent={(event) => event.target.value.split(",")}>
                      <Input placeholder="核心默认" autoComplete="off" />
                    </AppField>
                  ))}
                  <AppField name={[...prefix, "sshAlgorithms", "clientVersion"]} label="客户端版本标识">
                    <Input placeholder="SSH-2.0-OpenSSH_9.9" autoComplete="off" />
                  </AppField>
                </AccordionContent>
              </AccordionItem>
            </Accordion>
          </>
        )}
        {["socks4", "socks4a"].includes(protocol) && !server && (
          <AppField name={field("username")} label="用户 ID">
            <Input autoComplete="off" />
          </AppField>
        )}
        {["socks", "http", "mixed", "naive", "masque"].includes(protocol || "") && !server && (
          <div className="grid gap-4 sm:col-span-2 sm:grid-cols-2">
            <AppField
              name={field("username")}
              label="用户名"
              rules={
                server || protocol === "naive" || masque
                  ? [{ required: true, message: "填写用户名" }]
                  : []
              }
            >
              <Input autoComplete="off" />
            </AppField>
            <AppField
              name={field("password")}
              label="密码"
              rules={
                server || protocol === "naive" || masque ? [{ required: true, message: "填写连接密码" }] : []
              }
            >
              <PasswordInput autoComplete="new-password" />
            </AppField>
          </div>
        )}
        {protocol === "shadowsocks" && (
          <>
            <AppField
              name={field("method")}
              label="加密方式"
              trigger="onValueChange"
              rules={[
                { required: true, message: "选择加密方式" },
                { validator: (_, value) => !principalListener || /^2022-blake3-aes-(128|256)-gcm$/.test(value)
                  ? Promise.resolve() : Promise.reject(new Error("选择 Shadowsocks 2022 的 AES 加密方式")) },
              ]}
            >
              <ChoiceSelect
                options={[
                  "aes-128-gcm",
                  ...(!principalListener && server && isSingBoxCore ? ["aes-192-gcm"] : []),
                  "aes-256-gcm",
                  "chacha20-ietf-poly1305",
                  ...(!principalListener && server && isSingBoxCore ? ["xchacha20-ietf-poly1305"] : []),
                  "2022-blake3-aes-128-gcm",
                  "2022-blake3-aes-256-gcm",
                  "2022-blake3-chacha20-poly1305",
                ].filter((value) => !principalListener || /^2022-blake3-aes-/.test(value))
                  .map((value) => ({ value, label: value }))}
              />
            </AppField>
            <AppField
              name={field("password")}
              label={principalListener ? "端点密钥" : "连接密码"}
              rules={[
                { required: true, message: principalListener ? "填写端点密钥" : "填写连接密码" },
              ]}
            >
              <PasswordInput autoComplete="new-password" />
            </AppField>
          </>
        )}
        {directTls && (protocolUnavailableReason || directTlsConflicts.length > 0 || (hysteria2 && !server)) && (
          <div className="space-y-2 sm:col-span-2">
            {hysteria2 && !server && (
              <p className="text-sm text-muted-foreground">仅客户端订阅支持代理链；作为服务端连接器使用时不支持链式中转。</p>
            )}
            {protocolUnavailableReason && <p className="text-sm text-destructive">{protocolUnavailableReason}</p>}
            {!!directTlsConflicts.length && <Notice tone="warning" title={`以下参数不适用于 ${directTlsName}`}>
              <div className="flex flex-wrap gap-2">{directTlsConflicts.map(({ path, label }) => (
                <AppField key={path.join(".")} name={path} noStyle trigger="onClear">
                  <ClearValueButton>移除{label}</ClearValueButton>
                </AppField>
              ))}</div>
            </Notice>}
          </div>
        )}
        {["trojan", "hysteria", "hysteria2", "anytls", "tuic"].includes(protocol) && !server && (
          <AppField
            name={field("password")}
            label="连接密码"
            rules={[{ required: true, message: `填写 ${directTls ? directTlsName : "Trojan"} 连接密码` }]}
          >
            <PasswordInput autoComplete="new-password" />
          </AppField>
        )}
        {protocol === "tuic" && <>
          <AppField name={[...prefix, "tuic", "congestionControl"]} label="拥塞控制" trigger="onValueChange">
            <ChoiceSelect clearable options={[{value:"cubic",label:"CUBIC"},{value:"new_reno",label:"New Reno"},{value:"bbr",label:"BBR"}]} />
          </AppField>
          {!server && tuicNetwork !== "tcp" && <AppField name={[...prefix, "tuic", "udpRelayMode"]} label="UDP 转发方式" trigger="onValueChange">
            <ChoiceSelect clearable disabled={tuicUDPOverStream === true} options={[{value:"native",label:"原生 UDP"},{value:"quic",label:"QUIC"}]} />
          </AppField>}
          {!server && targetCore !== "mihomo" && <>
            <AppField name={[...prefix, "tuic", "network"]} label="出站网络" trigger="onValueChange">
              <ChoiceSelect clearable placeholder="TCP 和 UDP" onValueChange={network => {
                if (network === "tcp") {
                  form.setFieldValue([...prefix, "tuic", "udpRelayMode"], undefined);
                  form.setFieldValue([...prefix, "tuic", "udpOverStream"], undefined);
                }
              }} options={[{value:"tcp",label:"仅 TCP"},{value:"udp",label:"仅 UDP"}]} />
            </AppField>
            {tuicNetwork !== "tcp" && <AppField name={[...prefix, "tuic", "udpOverStream"]} label="通过流转发 UDP" valuePropName="checked" trigger="onCheckedChange">
              <Switch onCheckedChange={enabled => {
                if (enabled) form.setFieldValue([...prefix, "tuic", "udpRelayMode"], undefined);
              }} />
            </AppField>}
            <AppField name={[...prefix, "tuic", "zeroRttHandshake"]} label="客户端尝试 0-RTT 握手" valuePropName="checked" trigger="onCheckedChange">
              <Switch />
            </AppField>
            <AppField name={[...prefix, "tuic", "heartbeat"]} label="客户端心跳间隔">
              <Input placeholder="例如 3s" />
            </AppField>
          </>}
        </>}
        {hysteria2 && (
          <div className="col-span-full grid gap-4 sm:grid-cols-2" aria-label="Hysteria2 参数">
            <AppField name={[...prefix, "hysteria2", "obfs", "type"]} label="混淆方式" trigger="onValueChange">
              <ChoiceSelect placeholder="Salamander" onValueChange={value => {
                if (value !== "gecko") {
                  form.setFieldValue([...prefix, "hysteria2", "obfs", "minPacketSize"], undefined);
                  form.setFieldValue([...prefix, "hysteria2", "obfs", "maxPacketSize"], undefined);
                }
              }} options={[
                { value: "salamander", label: "Salamander" },
                { value: "gecko", label: "Gecko" },
              ]} />
            </AppField>
            <AppField name={[...prefix, "hysteria2", "obfs", "password"]} label={hysteriaObfsType === "gecko" ? "Gecko 混淆密码" : "Salamander 混淆密码"}
              rules={hysteriaObfsType === "gecko" ? [{ required: true, message: "填写 Gecko 混淆密码" }] : undefined}>
              <PasswordInput placeholder={hysteriaObfsType === "gecko" ? undefined : "留空关闭混淆"} autoComplete="new-password" />
            </AppField>
            {hysteriaObfsType === "gecko" && (["minPacketSize", "maxPacketSize"] as const).map(key => {
              const minimum = key === "minPacketSize";
              const peer = [...prefix, "hysteria2", "obfs", minimum ? "maxPacketSize" : "minPacketSize"];
              return (
                <AppField key={key} name={[...prefix, "hysteria2", "obfs", key]} dependencies={[peer]}
                  label={minimum ? "最小包长（字节）" : "最大包长（字节）"}
                  rules={[{validator: (_, value) => {
                    const specified = value != null && value !== "";
                    if (specified && (!/^\d+$/.test(String(value)) || Number(value) < 1 || Number(value) > 2048)) {
                      return Promise.reject(new Error("填写 1–2048 的整数"));
                    }
                    const peerValue = form.getFieldValue(peer);
                    // Report cross-field errors on the explicitly entered value.
                    if (specified && (minimum ? Number(value) > Number(peerValue || 1200) : Number(value) < Number(peerValue || 512))) {
                      return Promise.reject(new Error(minimum ? "最小包长不能大于最大包长" : "最大包长不能小于最小包长"));
                    }
                    return Promise.resolve();
                  }}]}>
                  <Input inputMode="numeric" placeholder={minimum ? "512" : "1200"} />
                </AppField>
              );
            })}
            {(["upMbps", "downMbps"] as const).map((key) => (
              <AppField key={key} name={[...prefix, "hysteria2", key]} label={key === "upMbps" ? "上传带宽（Mbps）" : "下载带宽（Mbps）"}
                rules={[{validator: (_, v) => v == null || v === "" || /^\d+$/.test(String(v)) && Number(v) <= 1000000 ? Promise.resolve() : Promise.reject(new Error("填写 0–1000000 的整数"))}]}>
                <Input inputMode="numeric" placeholder="自动" />
              </AppField>
            ))}
            {!server && <>
              {targetCore !== "mihomo" && <AppField name={[...prefix, "hysteria2", "bbrProfile"]} label="BBR 配置" trigger="onValueChange">
                <ChoiceSelect clearable placeholder="核心默认" options={[
                  { value: "standard", label: "标准" },
                  { value: "conservative", label: "保守" },
                  { value: "aggressive", label: "积极" },
                ]} />
              </AppField>}
              <AppField name={[...prefix, "hysteria2", "serverPorts"]} label="跳跃端口" getValueProps={(value) => ({value: Array.isArray(value) ? value.join(",") : ""})} getValueFromEvent={(event) => event.target.value.split(",")}>
                <Input placeholder="例如 443,10000:20000" />
              </AppField>
              <AppField name={[...prefix, "hysteria2", "hopIntervalSeconds"]} label="跳跃间隔（秒）"
                rules={[{validator: (_, v) => v == null || v === "" || /^\d+$/.test(String(v)) && Number(v) <= 86400 ? Promise.resolve() : Promise.reject(new Error("填写 0–86400 的整数"))}]}>
                <Input inputMode="numeric" placeholder="30" />
              </AppField>
            </>}
          </div>
        )}
        {hysteria && (
          <div className="col-span-full grid gap-4 sm:grid-cols-2" aria-label="Hysteria v1 参数">
            <AppField name={[...prefix, "hysteria", "obfs"]} label="混淆字符串">
              <Input autoComplete="off" />
            </AppField>
            {(["upMbps", "downMbps"] as const).map((key) => (
              <AppField key={key} name={[...prefix, "hysteria", key]} label={key === "upMbps" ? "上传带宽（Mbps）" : "下载带宽（Mbps）"}>
                <Input inputMode="numeric" />
              </AppField>
            ))}
            {!server && <>
              <AppField name={[...prefix, "hysteria", "serverPorts"]} label="跳跃端口" getValueProps={(value) => ({value: Array.isArray(value) ? value.join(",") : ""})} getValueFromEvent={(event) => event.target.value.split(",")}>
                <Input placeholder="443, 8443-8445" />
              </AppField>
              <AppField name={[...prefix, "hysteria", "hopIntervalSeconds"]} label="跳跃间隔（秒）"><Input inputMode="numeric" /></AppField>
            </>}
          </div>
        )}
        {(hysteria2 || (protocol === "tuic" && !server)) && targetCore !== "mihomo" && <>
            <AppField name={[...prefix, protocol, "initialPacketSize"]} label="QUIC 初始包长（字节）"
              rules={[{validator: (_, value) => value == null || value === "" ||
                (/^\d+$/.test(String(value)) && Number(value) >= 1200 && Number(value) <= 1452)
                ? Promise.resolve() : Promise.reject(new Error("填写 1200–1452 的整数"))}]}>
              <Input inputMode="numeric" placeholder="核心默认" />
            </AppField>
            <AppField name={[...prefix, protocol, "disablePathMtuDiscovery"]} label="关闭 QUIC 路径 MTU 探测" valuePropName="checked" trigger="onCheckedChange">
              <Switch />
            </AppField>
        </>}
        {["vless", "vmess", "tuic"].includes(protocol) && !server && (
          <AppField
            name={field("uuid")}
            label={uuidLabel}
            rules={[
              { required: true, message: `填写${uuidLabel}` },
              {
                pattern:
                  /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i,
                message: "请输入有效 UUID",
              },
            ]}
          >
            <PasswordInput revealLabel={uuidLabel} autoComplete="off" />
          </AppField>
        )}
        {protocol === "vmess" && (
          <AppField
            name={field("vmessSecurity")}
            label="VMess 加密方式"
            rules={
              server
                ? [
                    {
                      validator: (_, value) =>
                        !value || value === "auto"
                          ? Promise.resolve()
                          : Promise.reject(
                              new Error(
                                "监听端仅支持自动模式；指定加密方式仅用于出站连接。",
                              ),
                            ),
                    },
                  ]
                : []
            }
            trigger="onValueChange"
            description={
              server
                ? undefined
                : "仅支持 AEAD（alterId = 0），不接受旧版认证。"
            }
          >
            <ChoiceSelect
              clearable
              placeholder="自动（auto）"
              options={(server
                ? ["auto"]
                : ["auto", "aes-128-gcm", "chacha20-poly1305", "none", "zero"]
              ).map((value) => ({ value, label: value }))}
            />
          </AppField>
        )}
        {protocol === "vmess" &&
          server &&
          vmessSecurity &&
          vmessSecurity !== "auto" && (
            <Notice
              className="sm:col-span-2"
              tone="warning"
              title="现有 VMess 加密方式仅适用于出站连接"
            >
              参数仍保留；请改为自动模式或清除选择后保存。
            </Notice>
          )}
        {protocol === "vmess" && ["none", "zero"].includes(vmessSecurity) && (
          <Notice
            className="sm:col-span-2"
            tone="warning"
            title="VMess 载荷不加密"
          >
            此设置不提供 VMess 载荷加密；TLS 是独立的连接保护设置。
          </Notice>
        )}
        </div>
      </ConnectionSection>
      {secured && (
        <>
          {!directTls && !httpProxy && <ConnectionSection sectioned={sectioned} ariaLabel="传输设置" legend="传输设置">
            {xrayReality && realityTransportBlocked && (
              <Notice tone="warning" title="当前 Xray REALITY 传输组合不受支持">
                已有参数仍保留；请改用 TCP / gRPC / XHTTP，或将安全模式改为普通 TLS。
              </Notice>
            )}
            <AppField
              name={[...prefix, "transport", "type"]}
              getValueProps={(value) => ({
                value,
                implicitTCP: value === undefined &&
                  form.getFieldValue([...prefix, "transport"]) == null,
              })}
              className="sm:max-w-sm"
              label="传输方式"
              rules={
                xrayReality
                  ? [
                      {
                        validator: (_, value) =>
                          !value || ["tcp", "grpc", "xhttp"].includes(value)
                            ? Promise.resolve()
                            : Promise.reject(
                                new Error("Xray REALITY 支持 TCP、gRPC 和 XHTTP"),
                              ),
                      },
                    ]
                  : []
              }
              trigger="onValueChange"
            >
              <ConnectionTransportSelect
                searchable={false}
                placeholder="TCP"
                options={transportOptions}
              />
            </AppField>
            {transport === "tcp" && isXrayCore && (
              <div className="space-y-4">
                <AppField
                  name={[...prefix, "transport", "tcpHttpHeader"]}
                  label="使用 HTTP 头"
                  className="grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-3 gap-y-1 rounded-lg border bg-muted/20 px-3.5 py-2.5"
                  valuePropName="checked"
                  trigger="onCheckedChange"
                >
                  <Switch />
                </AppField>
                {rawHTTPHeader && (
                  <div className="grid gap-4 sm:grid-cols-2">
                    <AppField name={[...prefix, "transport", "tcpHttpPath"]} label="HTTP 请求路径">
                      <Input placeholder="/" />
                    </AppField>
                    {server ? (
                      <>
                        <AppField
                          name={[...prefix, "transport", "tcpHttpStatus"]}
                          label="HTTP 响应状态码"
                          rules={[{
                            validator: (_, value) => value == null || value === "" || /^[2-5]\d\d$/.test(String(value))
                              ? Promise.resolve()
                              : Promise.reject(new Error("填写 200–599 的状态码")),
                          }]}
                        >
                          <Input inputMode="numeric" placeholder="200" />
                        </AppField>
                        <div className="sm:col-span-2">
                          <TransportHeaders prefix={prefix} rawTCP response />
                        </div>
                      </>
                    ) : (
                      <>
                        <AppField name={[...prefix, "transport", "tcpHttpMethod"]} label="HTTP 请求方法" trigger="onValueChange">
                          <ChoiceSelect clearable placeholder="核心默认" options={["GET", "POST", "HEAD", "PUT", "OPTIONS", "PATCH", "DELETE"].map(value => ({ value, label: value }))} />
                        </AppField>
                        <div className="sm:col-span-2">
                          <TransportHeaders prefix={prefix} rawTCP seed={initialTransport.current === "tcp"} />
                        </div>
                      </>
                    )}
                  </div>
                )}
              </div>
            )}
            {["ws", "httpupgrade", "http"].includes(transport) && (
              <>
                <div className="grid gap-4 sm:grid-cols-2">
                  <AppField
                    name={[...prefix, "transport", "path"]}
                    label="路径"
                    description={
                      server
                        ? "填写不含查询参数、片段或百分号编码的路径；WebSocket 使用 URI 安全字符。"
                        : undefined
                    }
                  >
                    <Input placeholder="/" />
                  </AppField>
                  {(!httpTransport || !!currentConnection?.transport?.host) && <AppField
                    name={[...prefix, "transport", "host"]}
                    label={
                      hostTemplateOnly
                        ? "客户端请求 Host（该监听核心不校验 Host）"
                        : "Host"
                    }
                    description={
                      hostTemplateOnly
                        ? "保留为客户端拨号模板参数，不作为 sing-box WebSocket 服务端访问校验。"
                        : undefined
                    }
                  >
                    <Input placeholder="example.com" />
                  </AppField>}
                </div>
                {httpTransport && (
                  <div className="grid gap-4 sm:grid-cols-2">
                    <AppField name={[...prefix, "transport", "httpHosts"]} label="Host 列表" trigger="onValueChange" rules={[
                      { validator: (_, value) => !value?.length || (!currentConnection?.transport?.host && value.length <= 16) ? Promise.resolve() : Promise.reject(new Error("请清空单个 Host，备选 Host 最多填写 16 个")) },
                    ]}>
                      <MultiChoice creatable clearable options={[]} />
                    </AppField>
                    <AppField name={[...prefix, "transport", "httpMethod"]} label="请求方法" rules={[
                      { pattern: /^[A-Z]{1,32}$/, message: "请输入大写英文字母" },
                    ]}>
                      <Input placeholder="PUT" />
                    </AppField>
                    {(httpTimeoutsSupported || httpTimeoutsConfigured) && (
                      <>
                        <AppField name={[...prefix, "transport", "httpIdleTimeoutSeconds"]} label="HTTP 空闲超时（秒）" trigger="onValueChange" rules={[
                          { type: "integer", min: 1, max: 86400, message: "请输入 1–86400 的整数" },
                          { validator: (_, value) => !value || httpTimeoutsSupported ? Promise.resolve() : Promise.reject(new Error("HTTP 传输超时仅支持 sing-box 出站或标准监听")) },
                        ]}>
                          <NumericInput min={1} max={86400} placeholder="核心默认" />
                        </AppField>
                        <AppField name={[...prefix, "transport", "httpPingTimeoutSeconds"]} label="HTTP 探测超时（秒）" trigger="onValueChange" rules={[
                          { type: "integer", min: 1, max: 86400, message: "请输入 1–86400 的整数" },
                          { validator: (_, value) => !value || httpTimeoutsSupported ? Promise.resolve() : Promise.reject(new Error("HTTP 传输超时仅支持 sing-box 出站或标准监听")) },
                        ]}>
                          <NumericInput min={1} max={86400} placeholder="核心默认" />
                        </AppField>
                      </>
                    )}
                  </div>
                )}
                {transport === "ws" && (earlyDataSupported || earlyDataConfigured) && (
                  <div className="grid gap-4 sm:grid-cols-2">
                    <AppField name={[...prefix, "transport", "maxEarlyData"]} label="Early Data 上限（字节）" trigger="onValueChange" rules={[
                      { type: "integer", min: 0, max: 65535, message: "请输入 0–65535 的整数" },
                      { validator: (_, value) => earlyDataSupported || !value ? Promise.resolve() : Promise.reject(new Error("当前核心不支持此选项，请清除上限")) },
                    ]}>
                      <NumericInput min={0} max={65535} placeholder="关闭" />
                    </AppField>
                    {!xrayEarlyData && (
                      <AppField name={[...prefix, "transport", "earlyDataHeaderName"]} label="Early Data 请求头" rules={[
                        { validator: (_, value) => !value || (earlyDataSupported && currentConnection?.transport?.maxEarlyData) ? Promise.resolve() : Promise.reject(new Error(earlyDataSupported ? "填写请求头前请设置上限" : "当前核心不支持此选项，请清除请求头")) },
                      ]}>
                        <Input placeholder="留空时使用路径" />
                      </AppField>
                    )}
                  </div>
                )}
                {server ? (
                  <AppField
                    name={[...prefix, "transport", "headers"]}
                    noStyle
                    rules={[
                      {
                        validator: (_, value) =>
                          value && Object.keys(value).length
                            ? Promise.reject(
                                new Error(
                                  "监听端不支持自定义请求头，请先移除。",
                                ),
                              )
                            : Promise.resolve(),
                      },
                    ]}
                  >
                    <UnsupportedListenerHeaders />
                  </AppField>
                ) : (
                  <Accordion type="single" collapsible>
                    <AccordionItem value="headers">
                      <AccordionTrigger>自定义请求头</AccordionTrigger>
                      <AccordionContent
                        forceMount
                        className="data-[state=closed]:hidden"
                      >
                        <TransportHeaders prefix={prefix} seed={initialTransport.current !== "tcp"} />
                      </AccordionContent>
                    </AccordionItem>
                  </Accordion>
                )}
              </>
            )}
            {mkcpTransport && (
              <FieldSet className="min-w-0 gap-3" aria-label="mKCP 设置">
                <FieldLegend variant="label">mKCP 设置</FieldLegend>
                <div className="grid gap-4 sm:grid-cols-2">
                  {[
                    { key: "mtu", label: "MTU（字节）", min: 576, max: 1460 },
                    { key: "ttiMilliseconds", label: "发送间隔（毫秒）", min: 10, max: 100 },
                    { key: "uplinkMBps", label: "上行容量（MB/s）", min: 0, max: 65536 },
                    { key: "downlinkMBps", label: "下行容量（MB/s）", min: 0, max: 65536 },
                    { key: "cwndMultiplier", label: "拥塞窗口倍数", min: 1, max: 16 },
                    { key: "maxSendingWindow", label: "最大发送窗口（字节）", min: 1460, max: 67108864 },
                  ].map(({ key, label, min, max }) => (
                    <AppField key={key} name={[...prefix, "transport", "mkcp", key]} label={label} trigger="onValueChange" rules={[
                      { type: "integer", min, max, message: `请输入 ${min}–${max} 的整数` },
                    ]}>
                      <NumericInput min={min} max={max} placeholder="核心默认" />
                    </AppField>
                  ))}
                </div>
              </FieldSet>
            )}
            {transport === "xhttp" && <>
              <AppField name={[...prefix,"transport","path"]} label="路径"><Input placeholder="/" /></AppField>
              <AppField name={[...prefix,"transport","host"]} label="Host"><Input placeholder="example.com" /></AppField>
              <AppField name={[...prefix,"transport","mode"]} label="XHTTP 模式" trigger="onValueChange"><ChoiceSelect clearable options={[{value:"auto",label:"自动"},{value:"packet-up",label:"Packet Up"},{value:"stream-up",label:"Stream Up"},{value:"stream-one",label:"Stream One"}]} /></AppField>
              {isXrayCore && <AppField name={[...prefix, "transport", "xhttpUplinkHttpMethod"]} label="上行请求方法" rules={[
                { pattern: /^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,16}$/, message: "请输入 1–16 位有效 HTTP 方法" },
                { validator: (_, value) => !value || String(value).toUpperCase() !== "GET" || currentConnection?.transport?.mode === "packet-up"
                  ? Promise.resolve()
                  : Promise.reject(new Error("GET 仅适用于 Packet Up 模式")) },
              ]}><Input placeholder="POST" /></AppField>}
              {!server && isXrayCore && <Accordion type="single" collapsible>
                <AccordionItem value="xhttp-headers">
                  <AccordionTrigger>自定义请求头</AccordionTrigger>
                  <AccordionContent forceMount className="data-[state=closed]:hidden">
                    <TransportHeaders prefix={prefix} seed />
                  </AccordionContent>
                </AccordionItem>
              </Accordion>}
              {isXrayCore && <FieldSet className="min-w-0 gap-3" aria-label="XHTTP 填充">
                <FieldLegend variant="label">请求填充范围（字节）</FieldLegend>
                <div className="grid gap-4 sm:grid-cols-2">
                  {(["from", "to"] as const).map((bound) => (
                    <AppField key={bound} name={[...prefix, "transport", "xhttpPaddingBytes", bound]} label={bound === "from" ? "最小值" : "最大值"} trigger="onValueChange" rules={[
                      { type: "integer", min: 0, max: 1048576, message: "请输入 0–1048576 的整数" },
                      { validator: (_, value) => {
                        const range = currentConnection?.transport?.xhttpPaddingBytes;
                        const other = range?.[bound === "from" ? "to" : "from"];
                        if (value == null && other == null) return Promise.resolve();
                        if (value == null || other == null || (bound === "from" ? value > other : value < other)) return Promise.reject(new Error("请填写完整范围，最大值须大于或等于最小值"));
                        return Promise.resolve();
                      } },
                    ]}>
                      <NumericInput min={0} max={1048576} placeholder="核心默认" />
                    </AppField>
                  ))}
                </div>
                <AppField name={[...prefix, "transport", "xhttpPaddingObfsMode"]} label="填充混淆" valuePropName="checked" trigger="onCheckedChange">
                  <Switch onCheckedChange={(enabled) => {
                    if (!enabled) for (const key of ["xhttpPaddingKey", "xhttpPaddingHeader", "xhttpPaddingPlacement", "xhttpPaddingMethod"] as const) form.setFieldValue([...prefix, "transport", key], undefined);
                  }} />
                </AppField>
                {currentConnection?.transport?.xhttpPaddingObfsMode && <div className="grid gap-4 sm:grid-cols-2">
                  <AppField name={[...prefix, "transport", "xhttpPaddingKey"]} label="填充参数名" rules={[{ max: 128, message: "最多 128 个字符" }]}><Input placeholder="x_padding" /></AppField>
                  <AppField name={[...prefix, "transport", "xhttpPaddingHeader"]} label="填充请求头" rules={[{ pattern: /^[!#$%&'*+.^_`|~0-9A-Za-z-]{1,128}$/, message: "请输入有效的 HTTP 请求头名称" }]}><Input placeholder="X-Padding" /></AppField>
                  <AppField name={[...prefix, "transport", "xhttpPaddingPlacement"]} label="填充位置" trigger="onValueChange"><ChoiceSelect clearable options={[{value:"queryInHeader",label:"查询参数与请求头"},{value:"header",label:"请求头"},{value:"cookie",label:"Cookie"},{value:"query",label:"查询参数"}]} /></AppField>
                  <AppField name={[...prefix, "transport", "xhttpPaddingMethod"]} label="填充方式" trigger="onValueChange"><ChoiceSelect clearable options={[{value:"repeat-x",label:"重复字符"},{value:"tokenish",label:"令牌格式"}]} /></AppField>
                </div>}
              </FieldSet>}
              {isXrayCore && <FieldSet className="min-w-0 gap-3" aria-label="XHTTP 会话与数据位置">
                <FieldLegend variant="label">会话与数据位置</FieldLegend>
                <div className="grid gap-4 sm:grid-cols-2">
                  <AppField name={[...prefix, "transport", "xhttpSessionIDPlacement"]} label="会话 ID 位置" trigger="onValueChange"><ChoiceSelect clearable options={[{value:"path",label:"路径"},{value:"header",label:"请求头"},{value:"cookie",label:"Cookie"},{value:"query",label:"查询参数"}]} onValueChange={(value) => { if (!value || value === "path") form.setFieldValue([...prefix, "transport", "xhttpSessionIDKey"], undefined); }} /></AppField>
                  {currentConnection?.transport?.xhttpSessionIDPlacement && currentConnection.transport.xhttpSessionIDPlacement !== "path" && <AppField name={[...prefix, "transport", "xhttpSessionIDKey"]} label="会话 ID 参数名"><Input placeholder="x_session" /></AppField>}
                  <AppField name={[...prefix, "transport", "xhttpSessionIDTable"]} label="会话 ID 字符表" rules={[{ pattern: /^[\x00-\x7F]*$/, message: "仅支持 ASCII 字符" }]}><Input placeholder="Base62 或自定义字符表" /></AppField>
                  {!!currentConnection?.transport?.xhttpSessionIDTable && <FieldSet className="min-w-0 gap-2">
                    <FieldLegend variant="label">会话 ID 长度</FieldLegend>
                    <div className="grid grid-cols-2 gap-3">{(["from", "to"] as const).map((bound) => <AppField key={bound} name={[...prefix, "transport", "xhttpSessionIDLength", bound]} label={bound === "from" ? "最小值" : "最大值"} trigger="onValueChange" rules={[{ type: "integer", min: 1, max: 1048576, message: "请输入大于 0 的整数" }, { validator: (_, value) => { const range = currentConnection?.transport?.xhttpSessionIDLength; const other = range?.[bound === "from" ? "to" : "from"]; return value == null && other == null || value != null && other != null && (bound === "from" ? value <= other : value >= other) ? Promise.resolve() : Promise.reject(new Error("请填写有效的会话 ID 长度范围")); } }]}><NumericInput min={1} max={1048576} placeholder="核心默认" /></AppField>)}</div>
                  </FieldSet>}
                  <AppField name={[...prefix, "transport", "xhttpSeqPlacement"]} label="序号位置" trigger="onValueChange"><ChoiceSelect clearable options={[{value:"path",label:"路径"},{value:"header",label:"请求头"},{value:"cookie",label:"Cookie"},{value:"query",label:"查询参数"}]} onValueChange={(value) => { if (!value || value === "path") form.setFieldValue([...prefix, "transport", "xhttpSeqKey"], undefined); }} /></AppField>
                  {currentConnection?.transport?.xhttpSeqPlacement && currentConnection.transport.xhttpSeqPlacement !== "path" && <AppField name={[...prefix, "transport", "xhttpSeqKey"]} label="序号参数名"><Input placeholder="x_seq" /></AppField>}
                  {currentConnection?.transport?.mode === "packet-up" && <AppField name={[...prefix, "transport", "xhttpUplinkDataPlacement"]} label="上行数据位置" trigger="onValueChange"><ChoiceSelect clearable options={[{value:"auto",label:"自动"},{value:"body",label:"请求正文"},{value:"header",label:"请求头"},{value:"cookie",label:"Cookie"}]} onValueChange={(value) => { if (!value || value === "body" || value === "auto") form.setFieldValue([...prefix, "transport", "xhttpUplinkDataKey"], undefined); }} /></AppField>}
                  {currentConnection?.transport?.mode === "packet-up" && currentConnection.transport.xhttpUplinkDataPlacement && !["body", "auto"].includes(currentConnection.transport.xhttpUplinkDataPlacement) && <AppField name={[...prefix, "transport", "xhttpUplinkDataKey"]} label="上行数据参数名"><Input placeholder="x_data" /></AppField>}
                  {!server && currentConnection?.transport?.mode === "packet-up" && <AppField name={[...prefix, "transport", "xhttpUplinkChunkSize"]} label="单次上行分块大小（字节）" trigger="onValueChange" rules={[{ type: "integer", min: 0, max: 1073741824, message: "请输入有效的非负整数" }]}><NumericInput min={0} max={1073741824} placeholder="核心默认" /></AppField>}
                </div>
              </FieldSet>}
              {isXrayCore && <Accordion type="single" collapsible>
                <AccordionItem value="xhttp-stream-options">
                  <AccordionTrigger>上行与流控</AccordionTrigger>
                  <AccordionContent forceMount className="space-y-4 data-[state=closed]:hidden">
                    <div className="grid gap-4 sm:grid-cols-2">
                      {([
                        ["xhttpMaxEachPostBytes", "单次上行数据范围（字节）"],
                        ["xhttpMinPostsIntervalMs", "请求间隔范围（毫秒）"],
                        ...(server ? [["xhttpStreamUpServerSecs", "上行流等待范围（秒）"] as const] : []),
                      ] as const).map(([key, label]) => (
                        <FieldSet key={key} className="min-w-0 gap-2">
                          <FieldLegend variant="label">{label}</FieldLegend>
                          <div className="grid grid-cols-2 gap-3">
                            {(["from", "to"] as const).map((bound) => (
                              <AppField key={bound} name={[...prefix, "transport", key, bound]} label={bound === "from" ? "最小值" : "最大值"} trigger="onValueChange" rules={[
                                { type: "integer", min: 0, max: 1073741824, message: "请输入有效的非负整数" },
                                { validator: (_, value) => {
                                  const range = currentConnection?.transport?.[key];
                                  const other = range?.[bound === "from" ? "to" : "from"];
                                  if (value == null && other == null) return Promise.resolve();
                                  if (value == null || other == null || (bound === "from" ? value > other : value < other)) return Promise.reject(new Error("请填写完整范围，最大值须大于或等于最小值"));
                                  return Promise.resolve();
                                } },
                              ]}>
                                <NumericInput min={0} max={1073741824} placeholder="核心默认" />
                              </AppField>
                            ))}
                          </div>
                        </FieldSet>
                      ))}
                      {server && <AppField name={[...prefix, "transport", "xhttpMaxBufferedPosts"]} label="最多缓冲请求数" trigger="onValueChange" rules={[{ type: "integer", min: 0, max: 1073741824, message: "请输入有效的非负整数" }]}>
                        <NumericInput min={0} max={1073741824} placeholder="核心默认" />
                      </AppField>}
                      {server && <AppField name={[...prefix, "transport", "xhttpServerMaxHeaderBytes"]} label="请求头大小上限（字节）" trigger="onValueChange" rules={[{ type: "integer", min: 0, max: 1073741824, message: "请输入有效的非负整数" }]}>
                        <NumericInput min={0} max={1073741824} placeholder="核心默认" />
                      </AppField>}
                    </div>
                    <AppField name={[...prefix, "transport", "xhttpNoGrpcHeader"]} label="不发送 gRPC 请求头" valuePropName="checked" trigger="onCheckedChange">
                      <Switch />
                    </AppField>
                    {server && <AppField name={[...prefix, "transport", "xhttpNoSseHeader"]} label="不发送 SSE 响应头" valuePropName="checked" trigger="onCheckedChange">
                      <Switch />
                    </AppField>}
                  </AccordionContent>
                </AccordionItem>
              </Accordion>}
            </>}
            {transport === "xhttp" && !server && isXrayCore && isXrayCurrent && (
              <FieldSet className="min-w-0 gap-3" aria-label="XMUX 设置">
                <FieldLegend variant="label">XMUX 设置</FieldLegend>
                <div className="grid gap-4 sm:grid-cols-2">
                  {xhttpMultiplexFields.map(({ key, label }) => (
                    <AppField key={key} name={[...prefix, "transport", "xhttpMultiplex", key]} label={label} trigger="onValueChange" rules={[
                      { type: "integer", min: 0, max: 2147483647, message: "请输入非负整数" },
                      { validator: (_, value) =>
                        !value || !(key === "maxConnections" && currentConnection?.transport?.xhttpMultiplex?.maxConcurrency ||
                          key === "maxConcurrency" && currentConnection?.transport?.xhttpMultiplex?.maxConnections)
                          ? Promise.resolve() : Promise.reject(new Error("最大连接数和最大并发数只能设置一项")) },
                    ]}>
                      <NumericInput min={0} max={2147483647} placeholder="核心默认" />
                    </AppField>
                  ))}
                </div>
                <Accordion type="single" collapsible>
                  <AccordionItem value="ranges">
                    <AccordionTrigger>随机范围</AccordionTrigger>
                    <AccordionContent forceMount className="space-y-3 data-[state=closed]:hidden">
                      {xhttpMultiplexFields.filter(({ key }) => key !== "keepaliveSeconds").map(({ key, label }) => (
                        <FieldSet key={key} className="grid gap-3 sm:grid-cols-2">
                          <FieldLegend variant="label">{label}</FieldLegend>
                          {(["min", "max"] as const).map(bound => (
                            <AppField key={bound} name={[...prefix, "transport", "xhttpMultiplex", "ranges", key, bound]} label={bound === "min" ? "最小值" : "最大值"} trigger="onValueChange" rules={[
                              { type: "integer", min: 1, max: 2147483647, message: "请输入正整数" },
                              { validator: (_, value) => {
                                const limits = currentConnection?.transport?.xhttpMultiplex;
                                const other = limits?.ranges?.[key]?.[bound === "min" ? "max" : "min"];
                                if (value == null && other == null) return Promise.resolve();
                                if (!value || !other || (bound === "min" ? value > other : value < other)) return Promise.reject(new Error("请填写完整范围，最大值须大于或等于最小值"));
                                return limits?.[key] ? Promise.reject(new Error("请清除对应的固定值")) : Promise.resolve();
                              } },
                            ]}>
                              <NumericInput min={1} max={2147483647} />
                            </AppField>
                          ))}
                        </FieldSet>
                      ))}
                    </AccordionContent>
                  </AccordionItem>
                </Accordion>
              </FieldSet>
            )}
            {transport === "grpc" && (
              <>
                <AppField
                  name={[...prefix, "transport", "serviceName"]}
                  label="gRPC 服务名称"
                >
                  <Input />
                </AppField>
                {(isXrayCore || currentConnection?.transport?.grpcMultiMode) && (
                  <AppField name={[...prefix, "transport", "grpcMultiMode"]} label="gRPC 多流模式"
                    valuePropName="checked" trigger="onCheckedChange" rules={[{
                      validator: (_, value) => !value || isXrayCore
                        ? Promise.resolve() : Promise.reject(new Error("gRPC 多流模式仅支持 Xray")),
                    }]}>
                    <Switch />
                  </AppField>
                )}
                {(grpcKeepaliveSupported || grpcKeepalive) && (
                  <FieldSet aria-label="gRPC 健康检查" className="min-w-0 gap-3">
                    <FieldLegend variant="label">gRPC 健康检查</FieldLegend>
                    {grpcKeepaliveSupported ? (
                      <>
                        <div className="grid gap-4 sm:grid-cols-2">
                          <AppField name={[...prefix, "transport", "grpcKeepalive", "idleSeconds"]} label="空闲间隔（秒）" trigger="onValueChange" rules={[
                            {
                              type: "integer",
                              min: isSingBoxCore ? 1 : 10,
                              max: 86400,
                              message: isSingBoxCore ? "请输入 1–86400 的整数" : "请输入 10–86400 的整数",
                            },
                            {
                              validator: (_, value) =>
                                value || isSingBoxCore || !(grpcKeepalive?.timeoutSeconds || grpcKeepalive?.permitWithoutStream)
                                  ? Promise.resolve()
                                  : Promise.reject(new Error("请填写空闲间隔")),
                            },
                          ]}>
                            <NumericInput min={isSingBoxCore ? 1 : 10} max={86400} placeholder="关闭" />
                          </AppField>
                          <AppField name={[...prefix, "transport", "grpcKeepalive", "timeoutSeconds"]} label="探测超时（秒）" trigger="onValueChange" rules={[{ type: "integer", min: 0, max: 86400 }]}>
                            <NumericInput min={0} max={86400} placeholder="核心默认" />
                          </AppField>
                        </div>
                        <AppField name={[...prefix, "transport", "grpcKeepalive", "permitWithoutStream"]} label="没有活动流时也探测" valuePropName="checked" trigger="onCheckedChange">
                          <Switch />
                        </AppField>
                      </>
                    ) : (
                      <AppField name={[...prefix, "transport", "grpcKeepalive"]} noStyle trigger="onClear" rules={[{ validator: (_, value) => !value ? Promise.resolve() : Promise.reject(new Error("gRPC 健康检查仅支持 Xray 出站及 sing-box 出站或标准监听")) }]}>
                        <ClearValueButton>清除不支持的 gRPC 健康检查参数</ClearValueButton>
                      </AppField>
                    )}
                  </FieldSet>
                )}
                {(!authorityUnsupported || authority) && (
                  <AppField
                    name={[...prefix, "transport", "authority"]}
                    label="gRPC Authority"
                    rules={
                      authorityUnsupported
                        ? [
                            {
                              validator: (_, value) =>
                                value
                                  ? Promise.reject(
                                      new Error(
                                        "此目标不支持 gRPC Authority，请清除此值。",
                                      ),
                                    )
                                  : Promise.resolve(),
                            },
                          ]
                        : []
                    }
                    description={
                      authorityUnsupported
                        ? "已有参数仅供 Xray 出站连接使用，当前目标不支持；请清除此值后保存。"
                        : "仅 Xray 出站连接支持；用于其他核心或客户端时会拒绝生成配置，不会静默忽略。"
                    }
                  >
                    <Input placeholder="example.com" />
                  </AppField>
                )}
              </>
            )}
            {isXrayCore && (
              <Accordion
                type="single"
                collapsible
                defaultValue={
                  currentConnection?.transport?.finalMask ||
                  currentConnection?.transport?.finalMaskDraft
                    ? "finalmask"
                    : undefined
                }
              >
                <AccordionItem value="finalmask" className="rounded-lg border border-b bg-muted/15 px-3.5">
                  <AccordionTrigger className="py-2.5 text-sm">
                    高级传输掩码（FinalMask JSON）
                  </AccordionTrigger>
                  <AccordionContent forceMount className="pt-1 pb-3.5 data-[state=closed]:hidden">
                    <AppField
                      name={[...prefix, "transport", "finalMaskDraft"]}
                      label={<span className="flex items-center gap-2">FinalMask <Badge variant="secondary">仅 Xray</Badge></span>}
                      description="填写 Xray finalmask JSON 对象；保存前会校验格式，用于其他核心或客户端时会拒绝生成配置。"
                      getValueProps={(value) => ({ value: value ?? (currentConnection?.transport?.finalMask ? JSON.stringify(currentConnection.transport.finalMask, null, 2) : "") })}
                      rules={[{ validator: (_, value) => {
                        if (!value?.trim()) return Promise.resolve();
                        if (targetVersion && !isXrayCurrent) return Promise.reject(new Error("FinalMask 需要 Xray 26.10.31 或受管 Xray 26.10.31-rw1"));
                        try {
                          const parsed = JSON.parse(value);
                          if (!parsed || typeof parsed !== "object" || Array.isArray(parsed)) {
                            return Promise.reject(new Error("FinalMask 须为 JSON 对象"));
                          }
                          const disallowedManagedMask = (entries: unknown) =>
                            Array.isArray(entries) &&
                            entries.some((item) => item && typeof item === "object" && ["xdns", "xicmp", "realm"].includes(String((item as { type?: unknown }).type || "").trim().toLowerCase()));
                          if (isManagedXray && (disallowedManagedMask(parsed.tcp) || disallowedManagedMask(parsed.udp))) {
                            return Promise.reject(new Error("受管 Xray 不支持 xdns / xicmp / realm FinalMask"));
                          }
                          return Promise.resolve();
                        } catch { return Promise.reject(new Error("请输入有效的 FinalMask JSON")); }
                      } }]}
                    >
                      <Textarea aria-label="FinalMask JSON" rows={5} spellCheck={false} placeholder={'{\n  "tcp": [{ "type": "fragment", "settings": {} }]\n}'} />
                    </AppField>
                  </AccordionContent>
                </AccordionItem>
              </Accordion>
            )}
            {!isXrayCore && currentConnection?.transport?.finalMask && <AppField name={[...prefix, "transport", "finalMask"]} noStyle trigger="onClear">
              <ClearValueButton>清除 Xray FinalMask 参数</ClearValueButton>
            </AppField>}
          </ConnectionSection>}
          <ConnectionSection sectioned={sectioned} ariaLabel="连接安全" legend="连接安全">
            <AppField
              name={[...prefix, "tls", "enabled"]}
              label="安全模式"
              description={
                security === "reality"
                  ? realityTransportBlocked
                    ? "Xray 的 REALITY 仅支持 TCP / gRPC / XHTTP；请先调整传输方式。"
                    : !targetCore
                      ? "REALITY 的兼容性取决于目标核心；Xray 仅支持 TCP / gRPC / XHTTP，且不接受显式 ALPN。"
                      : undefined
                  : undefined
              }
              valuePropName="checked"
              trigger="onCheckedChange"
              rules={
                (quicTransport || ["trojan", "hysteria", "hysteria2", "anytls", "tuic", "masque", "naive", "shadowtls"].includes(protocol))
                  ? [
                      {
                        validator: (_, value) =>
                          value || allowUnchangedUnsupportedProtocol
                            ? Promise.resolve()
                            : Promise.reject(new Error(`${quicTransport ? "QUIC" : directTls ? directTlsName : shadowTLS ? "ShadowTLS" : masque ? "MASQUE" : protocol === "naive" ? "Naive" : "Trojan"} 必须启用 TLS`)),
                      },
                    ]
                  : []
              }
            >
              <SecurityModePicker
                protocol={protocol}
                realityDisabled={shadowTLS || protocol === "naive" || masque || realityTransportBlocked || quicTransport || httpTransport || mkcpTransport}
                reality={tls?.reality}
                onRealityChange={(value) =>
                  form.setFieldValue([...prefix, "tls", "reality"], value)
                }
              />
            </AppField>
            {server && security === "tls" && serverCertificateField && (
              <div className="pt-1">
                {serverCertificateField}
              </div>
            )}
            {server && security === "reality" && serverRealityField}
            {tls?.enabled && (
              <div className="space-y-4 pt-1">
                {server && security === "tls" && (
                  <p className="text-xs font-medium text-muted-foreground">
                    SNI 与客户端默认握手参数
                  </p>
                )}
                {(!serverRealityField || security !== "reality") && (
                  <div className={server && security === "reality" && !serverRealityField ? "grid items-end gap-3 sm:grid-cols-2" : undefined}>
                    <AppField name={[...prefix, "tls", "serverName"]} label="服务器名称（SNI）">
                      <Input placeholder="example.com" />
                    </AppField>
                    {server && !serverRealityField && security === "reality" && (
                      <ChoiceSelect
                        aria-label="选择 REALITY SNI 示例"
                        placeholder="选用域名示例"
                        options={realityTargetHosts.map((host) => ({ value: host, label: host }))}
                        onValueChange={(host) => form.setFieldValue([...prefix, "tls", "serverName"], host)}
                      />
                    )}
                  </div>
                )}
                {!server && protocol === "naive" && (
                  <AppField name={[...prefix, "tls", "echConfig"]} label="ECH 公开配置" description="启用 ECH 时请使用域名作为服务器名称">
                    <Textarea rows={3} spellCheck={false} placeholder="ECH CONFIGS PEM 或 Base64" />
                  </AppField>
                )}
                <div className="grid gap-4 sm:grid-cols-2">
                  {!directTls && !httpProxy && (!quicTransport || tls.fingerprint) && <AppField
                    name={[...prefix, "tls", "fingerprint"]}
                    label="客户端指纹"
                    description={
                      fingerprintUnsupported
                        ? "当前目标不支持现有指纹；值仍保留，请选择支持的指纹或清除。"
                        : undefined
                    }
                    rules={
                      quicTransport && tls.fingerprint
                        ? [{ validator: () => Promise.reject(new Error("QUIC 需要清除客户端指纹")) }]
                        : fingerprintUnsupported
                        ? [
                            {
                              validator: () =>
                                Promise.reject(
                                  new Error("当前目标不支持此客户端指纹。"),
                                ),
                            },
                          ]
                        : []
                    }
                    trigger="onValueChange"
                  >
                    <ChoiceSelect
                      clearable
                      options={fingerprints.map((value) => ({
                        value,
                        label: value,
                      }))}
                    />
                  </AppField>}
                  {!httpProxy && (!xrayReality || tls.alpn?.length > 0) && (
                    <AppField
                      name={[...prefix, "tls", "alpn"]}
                      label="ALPN"
                      trigger="onValueChange"
                      description={
                        xrayReality
                          ? "Xray REALITY 不支持显式 ALPN；已有值仍保留，请移除后保存。"
                          : undefined
                      }
                      rules={
                        xrayReality
                          ? [
                              {
                                validator: (_, value) =>
                                  value?.length
                                    ? Promise.reject(
                                        new Error(
                                          "Xray REALITY 不支持显式 ALPN。",
                                        ),
                                      )
                                    : Promise.resolve(),
                              },
                            ]
                          : (hysteria || hysteria2 || quicTransport || httpTransport || masque) ? [{ validator: (_, value) =>
                              !value?.length || (masque ? value.length === 1 && ["h2", "h3"].includes(value[0]) : value.length === 1 && value[0] === (httpTransport ? "h2" : "h3"))
                                ? Promise.resolve()
                                : Promise.reject(new Error(hysteria || hysteria2 ? "Hysteria 的 ALPN 只能留空或选择一个 h3，请移除其他值或重复项。" : httpTransport ? "ALPN 可留空或选用 h2" : "ALPN 可留空或选用 h3")),
                            }] : []
                      }
                    >
                      <MultiChoice
                      creatable={!masque && !xrayReality && !hysteria && !hysteria2 && !quicTransport && !httpTransport}
                      clearable={masque || xrayReality || hysteria || hysteria2 || quicTransport || httpTransport}
                        searchable={!xrayReality && !hysteria && !hysteria2}
                        options={
                          xrayReality
                            ? []
                          : masque ? ["h2", "h3"].map((value) => ({ value, label: value })) : (hysteria || hysteria2 || quicTransport ? ["h3"] : httpTransport ? ["h2"] : ["h2", "http/1.1"]).map((value) => ({
                                value,
                                label: value,
                              }))
                        }
                      />
                    </AppField>
                  )}
                  {xrayReality && !tls.alpn?.length && (
                    <p className="text-xs text-muted-foreground">
                      Xray REALITY 不使用显式 ALPN。
                    </p>
                  )}
                </div>
                {!directTls && security === "reality" && !serverRealityField && (
                  <div className="grid gap-4 sm:grid-cols-2">
                    <AppField
                      name={[...prefix, "tls", "reality", "publicKey"]}
                      label="REALITY 公钥"
                      rules={[{ required: true, message: "填写 REALITY 公钥" }]}
                    >
                      <Input />
                    </AppField>
                    <AppField
                      name={[...prefix, "tls", "reality", "shortId"]}
                      label="REALITY Short ID"
                    >
                      <Input />
                    </AppField>
                  </div>
                )}
                {(outboundTLSAdvancedSupported || outboundTLSAdvancedConfigured) && (
                  outboundTLSAdvancedSupported ? (
                    <Accordion type="single" collapsible className="rounded-lg border px-3">
                      <AccordionItem value="tls-advanced" className="border-0">
                        <AccordionTrigger className="py-3">TLS 进阶选项（sing-box）</AccordionTrigger>
                        <AccordionContent forceMount className="space-y-4 pb-3 data-[state=closed]:hidden">
                          <div className="grid gap-4 sm:grid-cols-2">
                            <AppField
                              name={[...prefix, "tls", "fragment"]}
                              label="TLS 分片（Fragment）"
                              valuePropName="checked"
                              trigger="onCheckedChange"
                            >
                              <Switch />
                            </AppField>
                            {(tls?.fragment || tls?.fragmentFallbackDelay) && (
                              <AppField
                                name={[...prefix, "tls", "fragmentFallbackDelay"]}
                                label="分片回退延迟"
                                rules={[{
                                  validator: (_, value?: string) =>
                                    !value?.trim() || /^(?:(?:\d+(?:\.\d*)?|\.\d+)(?:ns|us|µs|μs|ms|s|m|h))+$/.test(value.trim())
                                      ? Promise.resolve()
                                      : Promise.reject(new Error("请输入有效正时长，例如 500ms")),
                                }]}
                              >
                                <Input placeholder="500ms" />
                              </AppField>
                            )}
                            <AppField
                              name={[...prefix, "tls", "recordFragment"]}
                              label="记录层分片（Record Fragment）"
                              valuePropName="checked"
                              trigger="onCheckedChange"
                            >
                              <Switch />
                            </AppField>
                            <AppField
                              name={[...prefix, "tls", "kernelTx"]}
                              label="内核发送加速（kTLS TX）"
                              valuePropName="checked"
                              trigger="onCheckedChange"
                            >
                              <Switch />
                            </AppField>
                            <AppField
                              name={[...prefix, "tls", "kernelRx"]}
                              label="内核接收加速（kTLS RX）"
                              valuePropName="checked"
                              trigger="onCheckedChange"
                            >
                              <Switch />
                            </AppField>
                            {(security !== "reality" || tls?.spoof || tls?.spoofMethod) && (
                              <>
                                <AppField
                                  name={[...prefix, "tls", "spoof"]}
                                  label="TLS 伪装域名（Spoof）"
                                  rules={[{
                                    validator: (_, value?: string) => {
                                      const trimmed = value?.trim();
                                      if (!trimmed) return Promise.resolve();
                                      if (security === "reality") {
                                        return Promise.reject(new Error("REALITY 不支持 TLS 伪装域名，请清空"));
                                      }
                                      if (/[ /\t\r\n\x00:?#[\]@]/.test(trimmed)) {
                                        return Promise.reject(new Error("请输入有效的域名"));
                                      }
                                      return Promise.resolve();
                                    },
                                  }]}
                                >
                                  <Input placeholder="example.com" />
                                </AppField>
                                {(tls?.spoof || tls?.spoofMethod) && (
                                  <AppField
                                    name={[...prefix, "tls", "spoofMethod"]}
                                    label="TLS 伪装模式"
                                    trigger="onValueChange"
                                    rules={[{
                                      validator: (_, value?: string) => {
                                        if (!value) return Promise.resolve();
                                        if (security === "reality") {
                                          return Promise.reject(new Error("REALITY 不支持 TLS 伪装模式，请清空"));
                                        }
                                        if (!tls?.spoof?.trim()) {
                                          return Promise.reject(new Error("选择伪装模式前请先填写 TLS 伪装域名"));
                                        }
                                        return Promise.resolve();
                                      },
                                    }]}
                                  >
                                    <ChoiceSelect
                                      clearable
                                      searchable={false}
                                      placeholder="核心默认"
                                      options={[
                                        { value: "wrong-sequence", label: "wrong-sequence" },
                                        { value: "wrong-checksum", label: "wrong-checksum" },
                                        { value: "wrong-ack", label: "wrong-ack" },
                                        { value: "wrong-md5", label: "wrong-md5" },
                                        { value: "wrong-timestamp", label: "wrong-timestamp" },
                                      ]}
                                    />
                                  </AppField>
                                )}
                              </>
                            )}
                          </div>
                        </AccordionContent>
                      </AccordionItem>
                    </Accordion>
                  ) : (
                    <AppField
                      name={[...prefix, "tls"]}
                      label="TLS 进阶选项"
                      rules={[{
                        validator: () => outboundTLSAdvancedConfigured
                          ? Promise.reject(new Error("当前协议、传输方式或核心不支持 TLS 进阶选项，请先清除"))
                          : Promise.resolve(),
                      }]}
                    >
                      {(formInstance) => (
                        <Button
                          type="button"
                          variant="outline"
                          onClick={() => {
                            const current = formInstance.getFieldValue([...prefix, "tls"]);
                            if (!current || typeof current !== "object") return;
                            const {
                              fragment: _f,
                              fragmentFallbackDelay: _ffd,
                              recordFragment: _rf,
                              kernelTx: _ktx,
                              kernelRx: _krx,
                              spoof: _s,
                              spoofMethod: _sm,
                              ...rest
                            } = current;
                            formInstance.setFieldValue([...prefix, "tls"], rest);
                          }}
                        >
                          清除不支持的 TLS 进阶选项
                        </Button>
                      )}
                    </AppField>
                  )
                )}
              </div>
            )}
          </ConnectionSection>
          {protocol === "vless" && (!isManagedXray || !principalListener || flow || packetEncoding) && (
            <div className={sectioned ? "rounded-lg border bg-card px-5 sm:px-6" : undefined}>
              <Accordion
                type="single"
                collapsible
                defaultValue={
                  (principalListener && flow) || (isManagedXray && packetEncoding) ? "advanced" : undefined
                }
              >
                <AccordionItem value="advanced" className={sectioned ? "border-0" : undefined}>
                <AccordionTrigger>高级协议参数</AccordionTrigger>
                <AccordionContent
                  forceMount
                  className="space-y-4 data-[state=closed]:hidden"
                >
                  {(!principalListener || flow) && (
                    <AppField
                      name={field("flow")}
                      label="Flow"
                      trigger="onValueChange"
                    >
                      <ChoiceSelect
                        clearable
                        options={
                          principalListener
                            ? [
                                {
                                  value: flow,
                                  label: `${flow}（此核心不支持）`,
                                  disabled: true,
                                },
                              ]
                            : [
                                {
                                  value: "xtls-rprx-vision",
                                  label: "XTLS Vision",
                                },
                              ]
                        }
                      />
                    </AppField>
                  )}
                  {principalListener && flow && (
                    <AppField noStyle name={field("flow")} trigger="onClear">
                      <ClearValueButton>移除不支持的 Flow</ClearValueButton>
                    </AppField>
                  )}
                  {(!isManagedXray || packetEncoding) && (
                    <AppField
                      name={field("packetEncoding")}
                      label={
                        isManagedXray ? "数据包封装（此核心不支持）" : "数据包封装"
                      }
                      trigger="onValueChange"
                    >
                      <ChoiceSelect
                        clearable
                        options={
                          isManagedXray
                            ? [
                                {
                                  value: packetEncoding,
                                  label: packetEncoding,
                                  disabled: true,
                                },
                              ]
                            : [
                                { value: "xudp", label: "XUDP" },
                                { value: "packetaddr", label: "PacketAddr" },
                              ]
                        }
                      />
                    </AppField>
                  )}
                  {isManagedXray && packetEncoding && (
                    <AppField
                      noStyle
                      name={field("packetEncoding")}
                      trigger="onClear"
                    >
                      <ClearValueButton>移除数据包封装</ClearValueButton>
                    </AppField>
                  )}
                </AccordionContent>
              </AccordionItem>
            </Accordion>
            </div>
          )}
        </>
      )}
      {((supportsUdpOverTcp || (!server && !!udpOverTcp)) || (supportsOutboundMux || (!server && outboundMux?.enabled))) && (() => {
        const multiplexBody = (
          <>
            {(supportsUdpOverTcp || (!server && !!udpOverTcp)) && (
              <AppField name={[...prefix, "udpOverTcpVersion"]} label="UDP-over-TCP" trigger="onValueChange"
                getValueProps={(value?: number) => ({ value: value ? String(value) : "0" })}
                getValueFromEvent={(value: string) => Number(value)}
                rules={[{ validator: (_, value) => {
                  if (!value) return Promise.resolve();
                  if (!supportsUdpOverTcp) return Promise.reject(new Error("当前核心或协议不支持 UDP-over-TCP，请关闭"));
                  return !outboundMux?.enabled ? Promise.resolve() : Promise.reject(new Error("UDP-over-TCP 不能与多路复用同时启用"));
                } }]}>
                <ChoiceSelect options={[{ value: "0", label: "关闭" }, { value: "1", label: "版本 1" }, { value: "2", label: "版本 2" }]} />
              </AppField>
            )}
            {(supportsOutboundMux || (!server && outboundMux?.enabled)) && (
              <div className="space-y-3 rounded-lg border bg-muted/20 p-4">
                <FieldSet aria-label="出站多路复用" className="min-w-0 gap-3">
                  <FieldLegend variant="label" className="mb-0 font-medium">出站多路复用</FieldLegend>
                <AppField name={[...prefix, "multiplex", "enabled"]} label="启用出站多路复用"
                  valuePropName="checked" trigger="onCheckedChange"
                  rules={[{ validator: (_, value) => !value || supportsOutboundMux
                    ? Promise.resolve() : Promise.reject(new Error("当前核心或协议不支持出站多路复用，请关闭")) }]}>
                  <Switch />
                </AppField>
                {outboundMux?.enabled && (
                  <div className="grid gap-3 sm:grid-cols-2">
                    <AppField name={[...prefix, "multiplex", "protocol"]} label="复用协议" trigger="onValueChange">
                      <ChoiceSelect clearable placeholder="核心默认" options={["h2mux", "smux", "yamux"].map(value => ({ value, label: value }))} />
                    </AppField>
                    <AppField name={[...prefix, "multiplex", "padding"]} label="启用复用填充" valuePropName="checked" trigger="onCheckedChange">
                      <Switch />
                    </AppField>
                    {([["maxConnections", "最大连接数"], ["minStreams", "最少流数"], ["maxStreams", "最大流数"]] as const).map(([key, label]) => (
                      <AppField key={key} name={[...prefix, "multiplex", key]} label={label} trigger="onValueChange"
                        rules={[{ type: "integer", min: 0, max: 65535 }, {
                          validator: (_, value) => !value || (key === "maxStreams"
                            ? !outboundMux.maxConnections && !outboundMux.minStreams
                            : !outboundMux.maxStreams)
                            ? Promise.resolve() : Promise.reject(new Error("最大流数不能与最大连接数或最少流数同时设置")),
                        }]}>
                        <NumericInput min={0} max={65535} placeholder="核心默认" />
                      </AppField>
                    ))}
                    <AppField name={[...prefix, "multiplex", "brutal"]} label="出站 TCP Brutal"
                      description="需要出站主机安装 TCP Brutal 内核模块" trigger="onCheckedChange"
                      getValueProps={(value?: NonNullable<Connection["multiplex"]>["brutal"]) => ({ checked: !!value })}
                      getValueFromEvent={(checked: boolean) => checked ? { upMbps: 0, downMbps: 0 } : undefined}
                      rules={[{ validator: (_, value) => !value || !transport || transport === "tcp"
                        ? Promise.resolve() : Promise.reject(new Error("TCP Brutal 需要 TCP 传输")) }]}>
                      <Switch />
                    </AppField>
                    {outboundMux.brutal && ([["upMbps", "上传带宽"], ["downMbps", "下载带宽"]] as const).map(([key, label]) => (
                      <AppField key={key} name={[...prefix, "multiplex", "brutal", key]} label={`${label}（Mbps）`}
                        trigger="onValueChange" rules={[{ required: true, type: "integer", min: 1, max: 1000000 }]}>
                        <NumericInput min={1} max={1000000} />
                      </AppField>
                    ))}
                  </div>
                )}
                </FieldSet>
              </div>
            )}
          </>
        );
        if (collapseMultiplex) {
          return (
            <div className="border-t pt-3">
              <Accordion
                type="single"
                collapsible
                defaultValue={udpOverTcp || outboundMux?.enabled ? "multiplex" : undefined}
              >
                <AccordionItem value="multiplex" className="border-b-0">
                  <AccordionTrigger className="py-2 text-sm font-medium text-muted-foreground hover:text-foreground">
                    出站多路复用与 UDP-over-TCP{udpOverTcp || outboundMux?.enabled ? "（已启用）" : "（可选）"}
                  </AccordionTrigger>
                  <AccordionContent forceMount className="space-y-4 pt-2">
                    {multiplexBody}
                  </AccordionContent>
                </AccordionItem>
              </Accordion>
            </div>
          );
        }
        return (
          <ConnectionSection
            sectioned={sectioned}
            ariaLabel="出站传输增强与多路复用"
            legend="出站多路复用与 UDP-over-TCP"
          >
            {multiplexBody}
          </ConnectionSection>
        );
      })()}
    </div>
  );
}

function TransportHeaders({ prefix, naive = false, rawTCP = false, response = false, seed = true, masque = false }: { prefix: string[]; naive?: boolean; rawTCP?: boolean; response?: boolean; seed?: boolean; masque?: boolean }) {
  const form = useFormInstance();
  const initialized = useRef(false);
  const rowNames = useRef(new Map<number, HTMLInputElement>());
  const addButton = useRef<HTMLButtonElement>(null);
  const headerLabel = response ? "响应头" : "请求头";
  const name = masque ? [...prefix, "masque", "headerRows"] : naive ? [...prefix, "naiveHeaderRows"] : [...prefix, "transport", response ? "responseHeaderRows" : rawTCP ? "rawHTTPHeaderRows" : "headerRows"];
  const headers = masque ? [...prefix, "masque", "headers"] : naive ? [...prefix, "naiveHeaders"] : [...prefix, "transport", response ? "tcpHttpResponseHeaders" : "headers"];
  useEffect(() => {
    if (initialized.current) return;
    initialized.current = true;
    const existing = form.getFieldValue(name);
    const alternatives = rawTCP ? form.getFieldValue([
      ...prefix, "transport", response ? "tcpHttpResponseHeaderValues" : "tcpHttpRequestHeaderValues",
    ]) as Record<string, string[]> | undefined : undefined;
    if (!existing)
      form.setFieldValue(
        name,
        Object.entries(
          seed ? alternatives || form.getFieldValue(headers) || {} : {},
        ).map(([name, value]) => ({ name, value: Array.isArray(value) ? value.join("\n") : value })),
      );
  }, [form]);
  return (
    <FormList name={name}>
      {(fields, { add, remove }) => (
        <div className="space-y-3">
          <p className="text-xs text-muted-foreground">
            {masque ? "Host、Capsule-Protocol 和 Authorization 由核心管理；User-Agent 仅支持核心提供的浏览器标识。" : naive ? "不可覆盖 Host、Padding、Proxy-Authorization 等保留请求头。" : rawTCP ? `${headerLabel}可填写多个候选值，每行一个` : "Host 请使用上方专用字段。请求头名称不可重复，不支持换行。"}
          </p>
          {fields.map((field, index) => (
            <div
              key={field.key}
              data-header-row
              className="grid grid-cols-[1fr_1fr_auto] items-start gap-2"
            >
              <AppField
                name={[field.name, "name"]}
                label={`${headerLabel}名称`}
                rules={[
                  { required: true, message: `填写${headerLabel}名称` },
                  {
                    pattern: /^[!#$%&'*+.^_`|~0-9A-Za-z-]+$/,
                    message: `${headerLabel}名称含有无效字符`,
                  },
                  {
                    validator: (_, value) => {
                      const rows: HeaderRow[] = form.getFieldValue(name) || [];
                      const key = String(value).toLowerCase();
                      return masque && (["host", "capsule-protocol", "authorization"].includes(key) || key === "user-agent" && !["chrome", "firefox", "safari", "edge", "curl", "golang"].includes(String(rows.find((row) => row.name?.toLowerCase() === key)?.value ?? "")))
                        ? Promise.reject(new Error("MASQUE 请求头由核心管理或值不受支持"))
                        : key === "host" && !naive
                        ? Promise.reject(new Error(rawTCP ? "此处不能覆盖 Host" : "请使用 Host 专用字段"))
                        : (naive ? key.startsWith("-") || ["host", "padding", "proxy-authorization", "connection", "upgrade", "content-length", "transfer-encoding", "te", "trailer", "keep-alive", "proxy-connection"].includes(key) : [
                              "connection",
                              "upgrade",
                              "sec-websocket-key",
                              "sec-websocket-version",
                              "sec-websocket-extensions",
                              "content-length",
                              "transfer-encoding",
                              "trailer",
                            ].includes(key))
                          ? Promise.reject(
                              new Error(`此${headerLabel}由传输核心管理，不能覆盖`),
                            )
                          : rows.filter(
                                (row) =>
                                  row.name?.toLowerCase() ===
                                  String(value).toLowerCase(),
                              ).length > 1
                            ? Promise.reject(new Error(`${headerLabel}名称不能重复`))
                            : Promise.resolve();
                    },
                  },
                ]}
              >
                <Input
                  placeholder="X-Custom"
                  ref={(input) => {
                    if (input) rowNames.current.set(field.key, input);
                    else rowNames.current.delete(field.key);
                  }}
                />
              </AppField>
              <AppField
                name={[field.name, "value"]}
                label={`${headerLabel}值`}
                rules={rawTCP ? [{ pattern: /^[^\r]*$/, message: "请使用换行分隔候选值" }] : [
                  { pattern: /^[^\r\n]*$/, message: `${headerLabel}值不能包含换行` },
                ]}
              >
                {rawTCP ? <Textarea rows={2} /> : <Input />}
              </AppField>
              <Button
                type="button"
                variant="ghost"
                size="icon"
                className="mt-6"
                aria-label={`移除${headerLabel} ${field.name + 1}`}
                onClick={(event) => {
                  // Move focus before deletion: remaining keyed rows keep their DOM
                  // identity, with no deferred callback that can steal newer focus.
                  if (
                    event.currentTarget
                      .closest("[data-header-row]")
                      ?.contains(document.activeElement)
                  ) {
                    const neighbor = fields[index + 1] || fields[index - 1];
                    const target = neighbor
                      ? rowNames.current.get(neighbor.key)
                      : addButton.current;
                    target?.focus();
                  }
                  remove(field.name);
                }}
              >
                <Trash2 aria-hidden="true" />
              </Button>
            </div>
          ))}
          <Button
            type="button"
            variant="outline"
            size="sm"
            disabled={fields.length >= (masque ? 64 : 32)}
            ref={addButton}
            onClick={() => add({ name: "", value: "" })}
          >
            <Plus aria-hidden="true" />
            添加{headerLabel}
          </Button>
        </div>
      )}
    </FormList>
  );
}

function SecurityModePicker({
  checked,
  onCheckedChange,
  protocol,
  realityDisabled = false,
  reality,
  onRealityChange,
  ...aria
}: {
  checked?: boolean;
  onCheckedChange?: (value: boolean) => void;
  protocol: string;
  realityDisabled?: boolean;
  reality?: NonNullable<Connection["tls"]>["reality"];
  onRealityChange: (value: NonNullable<Connection["tls"]>["reality"]) => void;
  id?: string;
  "aria-describedby"?: string;
  "aria-invalid"?: boolean;
}) {
  const mode = checked ? (reality ? "reality" : "tls") : "none";
  const pillClass =
    "inline-flex min-w-[6.5rem] cursor-pointer items-center gap-2.5 rounded-lg border bg-background px-3.5 py-2 text-sm font-medium transition-colors hover:bg-muted/40 has-[[data-state=checked]]:border-primary has-[[data-state=checked]]:bg-primary/[0.06] has-[[data-state=checked]]:text-foreground has-[[data-disabled]]:cursor-not-allowed has-[[data-disabled]]:opacity-50";
  return (
    <RadioGroup
      {...aria}
      value={mode}
      className="flex flex-wrap gap-2.5"
      onValueChange={(value) => {
        onCheckedChange?.(value !== "none");
        onRealityChange(
          value === "reality"
            ? reality || { publicKey: "", shortId: "" }
            : undefined,
        );
      }}
    >
      <label className={pillClass}>
        <RadioGroupItem value="none" disabled={["trojan", "hysteria", "hysteria2", "anytls", "tuic", "masque", "naive", "shadowtls"].includes(protocol)} />无
      </label>
      <label className={pillClass}>
        <RadioGroupItem value="tls" />
        TLS
      </label>
      {!["hysteria", "hysteria2", "anytls", "tuic"].includes(protocol) && (protocol === "vless" || reality) && (
        <label className={pillClass}>
          <RadioGroupItem
            value="reality"
            disabled={realityDisabled}
          />
          REALITY
        </label>
      )}
    </RadioGroup>
  );
}

function ClearValueButton({
  onClear,
  children,
}: {
  value?: unknown;
  onClear?: (value: undefined) => void;
  children: React.ReactNode;
}) {
  return (
    <Button
      type="button"
      variant="outline"
      onClick={() => onClear?.(undefined)}
    >
      {children}
    </Button>
  );
}

function UnsupportedListenerHeaders({
  value,
  onChange,
}: {
  value?: Record<string, string>;
  onChange?: (value: undefined) => void;
}) {
  if (!value || !Object.keys(value).length) return null;
  return (
    <Notice tone="warning" title="监听端不支持自定义请求头">
      <p>
        这些参数仅用于客户端出站请求，不会转换成服务端响应头。已有参数仍保留，请明确移除后保存。
      </p>
      <p className="mt-2 break-words text-xs">
        已有请求头：{Object.keys(value).join("、")}（值已隐藏）
      </p>
      <Button
        type="button"
        variant="outline"
        className="mt-3"
        onClick={() => onChange?.(undefined)}
      >
        移除不支持的请求头
      </Button>
    </Notice>
  );
}
