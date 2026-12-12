import { ListenerNetworkFields } from "./ListenerNetworkFields";
import { EndpointRealityFields } from "./EndpointRealityFields";
import { PlatformCertificatePicker } from "./PlatformCertificatePicker";
import { useEffect, useId, useLayoutEffect, useRef, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Switch } from "@/components/ui/switch";
import { Input } from "@/components/ui/input";
import { Badge } from "@/components/ui/badge";
import { Textarea } from "@/components/ui/textarea";
import { Accordion, AccordionContent, AccordionItem, AccordionTrigger } from "@/components/ui/accordion";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import { NumericInput } from "@/ui-patterns/numeric-input";
import { PasswordInput } from "@/ui-patterns/password-input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { AppField, AppForm, FormList, useForm, useWatch } from "@/ui-patterns/form";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog, TaskPage } from "@/ui-patterns/task-overlays";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { useSaveNotice } from "./useSaveNotice";
import { request, saveRecord } from "./api";
import { ErrorNotice } from "./components";
import { ConnectionFields, normalizeConnection } from "./ConnectionFields";
import { revealFocusedPolicyModalControl } from "./drawer-control-visibility";
import { isUnchangedEndpointDraft } from "./infrastructure-model";
import { coreName } from "./infrastructure-data";
import { formatDNSHostMappings, parseDNSHostMappings } from "./server-dns-hosts";
import { useUnsavedChanges } from "./navigation";
import { newID } from "./model";
import {
  defaultEndpointDialHost,
  endpointHasDefaultIngress,
  endpointSupportsEdgeTLS,
  endpointSupportsTransportHost,
  sanitizeEndpointIngresses,
} from "./endpoint-ingresses";
import type { CoreInstance, EndpointIngress, HostRecord, Infrastructure, ManagedEndpoint, NativeServerOverride } from "./types";

const coreVersions: Record<string, string> = {
  "routeweaver/managed-xray": "26.10.31-rw1",
  "routeweaver/managed-sing-box": "1.14.4-rw1",
};
const isSingBoxCore = (adapterId?: string) =>
  adapterId === "routeweaver/managed-sing-box";
const coreFamilyLabel = (adapterId?: string) =>
  adapterId === "routeweaver/managed-xray"
    ? "受管 Xray"
    : adapterId === "routeweaver/managed-sing-box"
      ? "受管 sing-box"
      : (adapterId || "").replace(/^routeweaver\//, "");
const principalProtocolsFor = (instance?: CoreInstance): string[] => {
  if (!instance || instance.version !== coreVersions[instance.adapterId]) return [];
  if (instance.adapterId === "routeweaver/managed-sing-box") return ["vless", "vmess", "trojan", "hysteria", "hysteria2", "anytls", "tuic", "socks", "http", "mixed", "shadowsocks", "snell"];
  if (instance.adapterId === "routeweaver/managed-xray") return ["vless", "vmess", "trojan", "shadowsocks", "socks", "http"];
  return [];
};
export type InventoryEditTask = {
  kind: "hosts" | "core-instances" | "managed-endpoints";
  value: HostRecord | CoreInstance | ManagedEndpoint | null;
  id: string;
  hostId?: string;
  instanceId?: string;
  endpointCopy?: ManagedEndpoint;
  coreCopy?: CoreInstance;
};

export type InventoryEditorProps = {
  entity: InventoryEditTask | null;
  inventory?: Infrastructure;
  presentation?: "dialog" | "page" | "inline";
  onClose: () => void;
  onSaved?: (saved: HostRecord | CoreInstance | ManagedEndpoint) => void;
  onClosed?: () => void;
  scopeIssue?: string;
  readScopeIssue?: () => string | null;
  onHostCreated: (host: HostRecord) => void;
  onCoreCreated: (instance: CoreInstance) => void;
  onEndpointSaved: (endpoint: ManagedEndpoint) => void;
};

export function InventoryEditor({
  entity,
  inventory,
  presentation: mode = "dialog",
  onClose,
  onSaved,
  onClosed,
  scopeIssue,
  readScopeIssue,
  onHostCreated,
  onCoreCreated,
  onEndpointSaved,
}: InventoryEditorProps) {
  const owner = useRef(entity);
  owner.current = entity;
  const submittedOwner = useRef<InventoryEditTask | null>(null);
  useLayoutEffect(() => {
    // rc-form reads its latest finish callback after asynchronous validation.
    // A close/reopen must not let an old submission finish in the new session.
    submittedOwner.current = null;
  }, [entity]);
  const currentScopeIssue = useRef(scopeIssue);
  currentScopeIssue.current = scopeIssue;
  const currentScopeReader = useRef(readScopeIssue);
  currentScopeReader.current = readScopeIssue;
  const scopeAtAction = () => currentScopeReader.current?.() || currentScopeIssue.current;
  const presentation = useRef(entity);
  useLayoutEffect(() => {
    if (entity) presentation.current = entity;
  }, [entity]);
  const displayEntity = entity || presentation.current;
  const [form] = useForm();
  const formId = useId();
  const client = useQueryClient();
  const saveNotice = useSaveNotice(entity);
  const { confirm, confirming } = useDiscardConfirmation(
    entity?.id || "inventory-closed",
  );
  const [baseline, setBaseline] = useState("");
  const [initialNativeRedacted, setInitialNativeRedacted] = useState(false);
  const [nativeRedacted, setNativeRedacted] = useState(false);
  const values = useWatch([], { form, preserve: true });
  const changed =
    !!entity &&
    ((baseline !== "" && JSON.stringify(values || {}) !== baseline) ||
      nativeRedacted !== initialNativeRedacted);
  useUnsavedChanges(changed);
  const adapter = useWatch("adapterId", form);
  const disableAccessLog = useWatch("disableAccessLog", form);
  const dnsUpstreamTransport = useWatch(["dnsUpstream", "transport"], form);
  const dnsOverHTTPS = dnsUpstreamTransport === "https" || dnsUpstreamTransport === "http3";
  const encryptedDNS = dnsOverHTTPS || dnsUpstreamTransport === "tls" || dnsUpstreamTransport === "quic";
  const dnsUpstreamAddress = useWatch(["dnsUpstream", "address"], form) as string | undefined;
  const dnsRoutes = useWatch("dnsRoutes", form) as CoreInstance["dnsRoutes"] | undefined;
  const fakeIPDomain = useWatch(["fakeIP", "domainSuffix"], form) as string | undefined;
  const dnsRefreshEnabled = useWatch(["dnsCacheRefresh", "enabled"], form);
  const cacheMode = useWatch(["cache", "mode"], form);
  const ntpServer = useWatch(["ntp", "server"], form) as string | undefined;
  const endpointHostId = useWatch("endpointHostId", form);
  const endpointInstanceId = useWatch("instanceId", form);
  const authentication = useWatch("authentication", form);
  const endpointProtocol = useWatch(["connection", "protocol"], form);
  const shadowTlsEnabled = useWatch("shadowTlsEnabled", { form, preserve: true });
  const nativeOverrideContent = useWatch("nativeOverrideContent", { form, preserve: true }) as string | undefined;
  const [revealingNative, setRevealingNative] = useState(false);
  const [nativeRevealError, setNativeRevealError] = useState<Error | null>(null);
  const shadowTlsUsePrincipals = useWatch("shadowTlsUsePrincipals", { form, preserve: true });
  const shadowTlsVersion = useWatch(["shadowTls", "version"], { form, preserve: true });
  const wildcardSni = useWatch(["shadowTls", "wildcardSni"], { form, preserve: true });
  const hasDefaultHandshake = !!useWatch(["shadowTls", "handshakeHost"], { form, preserve: true })?.trim();
  const optionalHandshake = shadowTlsVersion === 3 && wildcardSni === "all";
  const tlsCertificateProviderMode = useWatch("tlsCertificateProviderMode", { form, preserve: true }) as string | undefined;
  const tlsCertificateProviderTag = useWatch("tlsCertificateProvider", { form, preserve: true }) as string | undefined;
  const tlsCertificateProviderConfig = useWatch("tlsCertificateProviderConfig", { form, preserve: true }) as ManagedEndpoint["tlsCertificateProviderConfig"];
  const usesDynamicCertProvider =
    (!!tlsCertificateProviderMode && tlsCertificateProviderMode !== "static") ||
    (!tlsCertificateProviderMode && !!(tlsCertificateProviderTag?.trim() || tlsCertificateProviderConfig?.type));
  const selectedEndpointInstance = inventory?.instances.find(
    (i) => i.id === endpointInstanceId,
  );
  const shadowTlsAvailable = endpointProtocol === "shadowsocks" &&
    selectedEndpointInstance?.adapterId === "routeweaver/managed-sing-box" &&
    selectedEndpointInstance.version === "1.14.4-rw1";
  const shadowTlsActive = shadowTlsAvailable && shadowTlsEnabled;
  const supportedPrincipalProtocols = principalProtocolsFor(selectedEndpointInstance);
  const principalMode = shadowTlsActive ? !!shadowTlsUsePrincipals : authentication === "endpoint" ? false : (authentication === "principals" ||
    (!displayEntity?.value && !displayEntity?.endpointCopy && supportedPrincipalProtocols.length > 0));

  const endpointInstances = (inventory?.instances || []).filter(
    (i) => i.hostId === endpointHostId,
  );
  const currentEndpoint =
    displayEntity?.kind === "managed-endpoints"
      ? (displayEntity.value as ManagedEndpoint | null)
      : null;
  const existingEndpointSnapshot = useRef<{
    endpoint: ManagedEndpoint;
    instance?: CoreInstance;
  } | null>(null);
  const currentEndpointInstance = inventory?.instances.find(
    (i) => i.id === currentEndpoint?.instanceId,
  );
  const allowUnchangedUnsupportedProtocol =
    !!currentEndpoint &&
    !!existingEndpointSnapshot.current &&
    isUnchangedEndpointDraft(
      existingEndpointSnapshot.current,
      {
        ...currentEndpoint,
        ...values,
        connection: normalizeConnection({
          ...currentEndpoint.connection,
          ...values?.connection,
        }),
      },
      selectedEndpointInstance,
    );
  const endpointValue = (values: Record<string, unknown>) => {
    const {
      endpointHostId: _endpointHostId,
      shadowTlsEnabled,
      shadowTlsUsePrincipals,
      tlsCertificateProviderMode: rawCertProviderMode,
      boundRoute: _boundRoute,
      boundRoutes: _boundRoutes,
      ...fields
    } = values;
    const value = { ...entity!.value, ...fields, id: entity!.id };
    if (entity!.kind === "managed-endpoints") {
      const endpoint = value as unknown as ManagedEndpoint;
      const target = inventory?.instances.find((item) => item.id === endpoint.instanceId);
      const shadowTls = shadowTlsActive && shadowTlsEnabled && endpoint.shadowTls ? {
        version: endpoint.shadowTls.version,
        serverName: endpoint.shadowTls.serverName?.trim() || undefined,
        wildcardSni: endpoint.shadowTls.version === 3 ? endpoint.shadowTls.wildcardSni : undefined,
        handshakeHost: endpoint.shadowTls.handshakeHost?.trim() || "",
        handshakePort: optionalHandshake && !hasDefaultHandshake ? 0 : endpoint.shadowTls.handshakePort,
        handshakeTargets: endpoint.shadowTls.version !== 1 ? endpoint.shadowTls.handshakeTargets?.map(target => ({
          ...target, serverName: target.serverName.trim().toLowerCase(), host: target.host.trim(),
        })) : undefined,
        password: endpoint.shadowTls.version === 1 ? undefined : endpoint.shadowTls.password,
        strict: endpoint.shadowTls.version === 3 && endpoint.shadowTls.strict || undefined,
      } : undefined;
      const usePrincipals = shadowTls ? !!shadowTlsUsePrincipals : endpoint.authentication === "endpoint" ? false : (endpoint.authentication === "principals" || (!entity!.value && !entity!.endpointCopy && principalProtocolsFor(target).length > 0));
      const connection = normalizeConnection({
        ...currentEndpoint?.connection,
        ...endpoint.connection,
        ...(usePrincipals ? { uuid: undefined, flow: undefined, username: undefined, ...(["shadowsocks", "snell"].includes(endpoint.connection.protocol) ? {} : { password: undefined, method: undefined }) } : {}),
      });
      const reality = fields.realityServer as ManagedEndpoint["realityServer"];
      const clientReality = connection.tls?.reality;
      const realityServer = clientReality && reality &&
        (reality.privateKey || reality.handshakeServer || reality.handshakePort)
        ? {
            privateKey: reality.privateKey || "",
            handshakeServer: reality.handshakeServer || "",
            handshakePort: reality.handshakePort ?? 443,
            maxTimeDifferenceMs: reality.maxTimeDifferenceMs || undefined,
            shortIds: [...new Set([clientReality.shortId || "", ...(reality.shortIds || [])])],
            serverNames: [...new Set([
              connection.tls?.serverName || "",
              ...(target?.adapterId === "routeweaver/managed-xray"
                ? reality.serverNames || []
                : []),
            ])],
          }
        : undefined;
      const tcp = form.getFieldValue("tcp") as ManagedEndpoint["tcp"];
      const udp = form.getFieldValue("udp") as ManagedEndpoint["udp"];
      const paddingScheme = (form.getFieldValue("anytlsPaddingScheme") as string[] | undefined)
        ?.map((line) => line.trim()).filter(Boolean);
      const rawHysteria2 = form.getFieldValue("hysteria2") as (ManagedEndpoint["hysteria2"] & {
        masquerade?: ManagedEndpoint["hysteria2"] extends infer H ? H extends { masquerade?: infer M } ? M & { headerRows?: { name?: string; value?: string }[] } : never : never;
      }) | undefined;
      const cleanMasquerade = (() => {
        const m = rawHysteria2?.masquerade as (NonNullable<ManagedEndpoint["hysteria2"]>["masquerade"] & { headerRows?: { name?: string; value?: string }[] }) | undefined;
        if (!m?.type) return undefined;
        if (m.type === "file") return { type: "file", directory: m.directory?.trim() || "" };
        if (m.type === "proxy") return { type: "proxy", url: m.url?.trim() || "", ...(m.rewriteHost ? { rewriteHost: true } : {}) };
        if (m.type === "string") {
          const headers = m.headerRows
            ? Object.fromEntries(m.headerRows.filter(row => row.name?.trim()).map(row => [row.name!.trim(), row.value ?? ""]))
            : m.headers;
          return {
            type: "string",
            ...(m.statusCode ? { statusCode: Number(m.statusCode) } : {}),
            ...(headers && Object.keys(headers).length ? { headers } : {}),
            ...(m.content ? { content: m.content } : {}),
          };
        }
        return undefined;
      })();
      const cleanRealm = (() => {
        const r = rawHysteria2?.realm as (NonNullable<ManagedEndpoint["hysteria2"]>["realm"] & { stunServers?: unknown }) | undefined;
        const serverUrl = r?.serverUrl?.trim();
        if (!serverUrl) return undefined;
        const stunServers = Array.isArray(r?.stunServers)
          ? r.stunServers.map(item => String(item).trim()).filter(Boolean)
          : undefined;
        const pm = r?.portMapping?.enabled
          ? {
              enabled: true,
              ...(r.portMapping.timeout?.trim() ? { timeout: r.portMapping.timeout.trim() } : {}),
              ...(r.portMapping.lifetime?.trim() ? { lifetime: r.portMapping.lifetime.trim() } : {}),
            }
          : undefined;
        const resolver = r?.stunDomainResolver?.server?.trim()
          ? {
              server: r.stunDomainResolver.server.trim(),
              ...(r.stunDomainResolver.timeout?.trim() ? { timeout: r.stunDomainResolver.timeout.trim() } : {}),
              ...(r.stunDomainResolver.strategy?.trim() ? { strategy: r.stunDomainResolver.strategy.trim() } : {}),
              ...(r.stunDomainResolver.disableCache ? { disableCache: true } : {}),
              ...(r.stunDomainResolver.rewriteTtl ? { rewriteTtl: Number(r.stunDomainResolver.rewriteTtl) } : {}),
              ...(r.stunDomainResolver.clientSubnet?.trim() ? { clientSubnet: r.stunDomainResolver.clientSubnet.trim() } : {}),
            }
          : undefined;
        return {
          serverUrl,
          ...(r?.token?.trim() ? { token: r.token.trim() } : {}),
          ...(r?.realmId?.trim() ? { realmId: r.realmId.trim() } : {}),
          ...(stunServers?.length ? { stunServers } : {}),
          ...(r?.ipVersion ? { ipVersion: Number(r.ipVersion) } : {}),
          ...(pm ? { portMapping: pm } : {}),
          ...(r?.httpClient?.trim() ? { httpClient: r.httpClient.trim() } : {}),
          ...(resolver ? { stunDomainResolver: resolver } : {}),
        };
      })();
      const hysteria2Listener =
        rawHysteria2?.ignoreClientBandwidth || rawHysteria2?.bbrProfile || rawHysteria2?.brutalDebug || cleanMasquerade || cleanRealm
          ? {
              ...(rawHysteria2?.ignoreClientBandwidth ? { ignoreClientBandwidth: true } : {}),
              ...(rawHysteria2?.bbrProfile ? { bbrProfile: rawHysteria2.bbrProfile } : {}),
              ...(rawHysteria2?.brutalDebug ? { brutalDebug: true } : {}),
              ...(cleanMasquerade ? { masquerade: cleanMasquerade } : {}),
              ...(cleanRealm ? { realm: cleanRealm } : {}),
            }
          : undefined;
      const rawCertProviderTag = (form.getFieldValue("tlsCertificateProvider") as string | undefined)?.trim();
      const rawCertProviderConfig = form.getFieldValue("tlsCertificateProviderConfig") as ManagedEndpoint["tlsCertificateProviderConfig"];
      const certMode =
        (rawCertProviderMode as string | undefined) ||
        (rawCertProviderTag ? "shared" : rawCertProviderConfig?.type || "static");
      const lines = (entries?: unknown): string[] | undefined => {
        const list = Array.isArray(entries)
          ? entries.map(item => String(item).trim()).filter(Boolean)
          : undefined;
        return list?.length ? list : undefined;
      };
      const cleanCertProviderConfig = (() => {
        if (!connection.tls?.enabled || connection.tls.reality || !rawCertProviderConfig) return undefined;
        if (certMode === "acme") {
          const eab = rawCertProviderConfig.externalAccount;
          const cleanEAB = eab && (eab.keyId?.trim() || eab.macKey?.trim())
            ? { keyId: eab.keyId?.trim() || "", macKey: eab.macKey?.trim() || "" }
            : undefined;
          const d = rawCertProviderConfig.dns01Challenge;
          const dProv = d?.provider?.trim();
          const cleanDNS01 = d && dProv
            ? {
                provider: dProv,
                ...(d.ttl?.trim() ? { ttl: d.ttl.trim() } : {}),
                ...(d.propagationDelay?.trim() ? { propagationDelay: d.propagationDelay.trim() } : {}),
                ...(d.propagationTimeout?.trim() ? { propagationTimeout: d.propagationTimeout.trim() } : {}),
                ...(lines(d.resolvers) ? { resolvers: lines(d.resolvers) } : {}),
                ...(d.overrideDomain?.trim() ? { overrideDomain: d.overrideDomain.trim() } : {}),
                ...(dProv === "alidns" ? {
                  accessKeyId: d.accessKeyId?.trim() || "",
                  accessKeySecret: d.accessKeySecret?.trim() || "",
                  ...(d.regionId?.trim() ? { regionId: d.regionId.trim() } : {}),
                  ...(d.securityToken?.trim() ? { securityToken: d.securityToken.trim() } : {}),
                } : {}),
                ...(dProv === "cloudflare" ? {
                  apiToken: d.apiToken?.trim() || "",
                  ...(d.zoneToken?.trim() ? { zoneToken: d.zoneToken.trim() } : {}),
                } : {}),
                ...(dProv === "acmedns" ? {
                  username: d.username?.trim() || "",
                  password: d.password || "",
                  subdomain: d.subdomain?.trim() || "",
                  serverUrl: d.serverUrl?.trim() || "",
                } : {}),
              }
            : undefined;
          return {
            type: "acme",
            domain: lines(rawCertProviderConfig.domain),
            ...(rawCertProviderConfig.dataDirectory?.trim() ? { dataDirectory: rawCertProviderConfig.dataDirectory.trim() } : {}),
            ...(rawCertProviderConfig.defaultServerName?.trim() ? { defaultServerName: rawCertProviderConfig.defaultServerName.trim() } : {}),
            ...(rawCertProviderConfig.email?.trim() ? { email: rawCertProviderConfig.email.trim() } : {}),
            ...(rawCertProviderConfig.provider?.trim() ? { provider: rawCertProviderConfig.provider.trim() } : {}),
            ...(rawCertProviderConfig.accountKey?.trim() ? { accountKey: rawCertProviderConfig.accountKey.trim() } : {}),
            ...(rawCertProviderConfig.disableHttpChallenge ? { disableHttpChallenge: true } : {}),
            ...(rawCertProviderConfig.disableTlsAlpnChallenge ? { disableTlsAlpnChallenge: true } : {}),
            ...(rawCertProviderConfig.alternativeHttpPort ? { alternativeHttpPort: Number(rawCertProviderConfig.alternativeHttpPort) } : {}),
            ...(rawCertProviderConfig.alternativeTlsPort ? { alternativeTlsPort: Number(rawCertProviderConfig.alternativeTlsPort) } : {}),
            ...(rawCertProviderConfig.keyType?.trim() ? { keyType: rawCertProviderConfig.keyType.trim() } : {}),
            ...(rawCertProviderConfig.profile?.trim() ? { profile: rawCertProviderConfig.profile.trim() } : {}),
            ...(rawCertProviderConfig.httpClient?.trim() ? { httpClient: rawCertProviderConfig.httpClient.trim() } : {}),
            ...(cleanEAB ? { externalAccount: cleanEAB } : {}),
            ...(cleanDNS01 ? { dns01Challenge: cleanDNS01 } : {}),
          };
        }
        if (certMode === "cloudflare-origin-ca") {
          return {
            type: "cloudflare-origin-ca",
            domain: lines(rawCertProviderConfig.domain),
            ...(rawCertProviderConfig.dataDirectory?.trim() ? { dataDirectory: rawCertProviderConfig.dataDirectory.trim() } : {}),
            ...(rawCertProviderConfig.apiToken?.trim() ? { apiToken: rawCertProviderConfig.apiToken.trim() } : {}),
            ...(rawCertProviderConfig.originCaKey?.trim() ? { originCaKey: rawCertProviderConfig.originCaKey.trim() } : {}),
            ...(rawCertProviderConfig.requestType?.trim() ? { requestType: rawCertProviderConfig.requestType.trim() } : {}),
            ...(rawCertProviderConfig.requestedValidity ? { requestedValidity: Number(rawCertProviderConfig.requestedValidity) } : {}),
            ...(rawCertProviderConfig.httpClient?.trim() ? { httpClient: rawCertProviderConfig.httpClient.trim() } : {}),
          };
        }
        if (certMode === "tailscale") {
          return {
            type: "tailscale",
            endpoint: rawCertProviderConfig.endpoint?.trim() || "",
          };
        }
        return undefined;
      })();
      const tlsCertificateProvider =
        connection.tls?.enabled && !connection.tls.reality && certMode === "shared"
          ? rawCertProviderTag || undefined
          : undefined;
      const tlsCertificateProviderConfig =
        connection.tls?.enabled && !connection.tls.reality && cleanCertProviderConfig
          ? cleanCertProviderConfig
          : undefined;
      const hasDynamicProvider = !!(tlsCertificateProvider || tlsCertificateProviderConfig);
      const clientPublicKeyPins = lines(form.getFieldValue("tlsClientPublicKeySha256"));
      const hysteriaRaw = form.getFieldValue("hysteria") as ManagedEndpoint["hysteria"];
      const hysteriaListener = hysteriaRaw ? {
        ...hysteriaRaw,
        idleTimeoutSeconds: hysteriaRaw.idleTimeoutSeconds ? Number(hysteriaRaw.idleTimeoutSeconds) : undefined,
        keepAlivePeriodSeconds: hysteriaRaw.keepAlivePeriodSeconds ? Number(hysteriaRaw.keepAlivePeriodSeconds) : undefined,
        streamReceiveWindow: hysteriaRaw.streamReceiveWindow ? Number(hysteriaRaw.streamReceiveWindow) : undefined,
        connectionReceiveWindow: hysteriaRaw.connectionReceiveWindow ? Number(hysteriaRaw.connectionReceiveWindow) : undefined,
        maxConcurrentStreams: hysteriaRaw.maxConcurrentStreams ? Number(hysteriaRaw.maxConcurrentStreams) : undefined,
        initialPacketSize: hysteriaRaw.initialPacketSize ? Number(hysteriaRaw.initialPacketSize) : undefined,
      } : undefined;
      const tuic = form.getFieldValue("tuic") as ManagedEndpoint["tuic"];
      const tuicAuthTimeout = tuic?.authTimeout?.trim();
      const tuicHeartbeat = tuic?.heartbeat?.trim();
      const tuicInitialPacketSize = tuic?.initialPacketSize ? Number(tuic.initialPacketSize) : undefined;
      Object.assign(value, {
        connection,
        realityServer,
        anytlsPaddingScheme: connection.protocol === "anytls" && paddingScheme?.length ? paddingScheme : undefined,
        hysteria2: connection.protocol === "hysteria2" ? hysteria2Listener : undefined,
        hysteria: connection.protocol === "hysteria" && hysteriaListener && Object.values(hysteriaListener).some(value => value !== undefined && value !== false && value !== 0)
          ? hysteriaListener : undefined,
        tuic: connection.protocol === "tuic" && (tuicAuthTimeout || tuicHeartbeat || tuic?.zeroRttHandshake || tuicInitialPacketSize || tuic?.disablePathMtuDiscovery)
          ? {
              authTimeout: tuicAuthTimeout || undefined, heartbeat: tuicHeartbeat || undefined,
              zeroRttHandshake: tuic?.zeroRttHandshake, initialPacketSize: tuicInitialPacketSize,
              disablePathMtuDiscovery: tuic?.disablePathMtuDiscovery,
            }
          : undefined,
        tcp: tcp && (tcp.congestion || tcp.maxSegmentSize || tcp.windowClamp || tcp.userTimeoutMillis || tcp.fastOpen != null || tcp.disableKeepAlive || tcp.keepAliveIdleSeconds || tcp.keepAliveIntervalSeconds) ? tcp : undefined,
        udp: udp && (udp.fragment != null || udp.timeoutSeconds) ? udp : undefined,
        acceptProxyProtocol: form.getFieldValue("acceptProxyProtocol") || undefined,
        sniff: form.getFieldValue("sniff") || undefined,
        sniffProtocols: form.getFieldValue("sniff") ? form.getFieldValue("sniffProtocols") : undefined,
        fallbackProxyVersion: form.getFieldValue("fallbackProxyVersion") || undefined,
        multiplex: form.getFieldValue("multiplexEnabled") ? {
          padding: form.getFieldValue(["multiplex", "padding"]) || undefined,
          brutal: form.getFieldValue("multiplexBrutal") ? form.getFieldValue(["multiplex", "brutal"]) : undefined,
        } : undefined,
        listenInterface: form.getFieldValue("listenInterface")?.trim() || undefined,
        ipv6Only: form.getFieldValue("ipv6Only") || undefined,
        tlsEchKeyPem: form.getFieldValue("tlsEchKeyPem")?.trim() || undefined,
        tlsHandshakeTimeoutSeconds: form.getFieldValue("tlsHandshakeTimeoutSeconds") || undefined,
        tlsClientAuth: form.getFieldValue("tlsClientAuth") || undefined,
        tlsClientCaPem: form.getFieldValue("tlsClientCaPem")?.trim() || undefined,
        tlsClientPublicKeySha256: clientPublicKeyPins,
        tlsKernelTx: form.getFieldValue("tlsKernelTx") || undefined,
        tlsKernelRx: form.getFieldValue("tlsKernelRx") || undefined,
        tlsCertificateProvider,
        tlsCertificateProviderConfig,
        tlsCurves: form.getFieldValue("tlsCurves"),
        tlsCipherSuites: form.getFieldValue("tlsCipherSuites"),
        tlsSessionResumption: form.getFieldValue("tlsSessionResumption") || undefined,
        tlsRejectUnknownSni: form.getFieldValue("tlsRejectUnknownSni") || undefined,
        tlsMinVersion: form.getFieldValue("tlsMinVersion") || undefined,
        tlsMaxVersion: form.getFieldValue("tlsMaxVersion") || undefined,
        fallbackHost: !form.getFieldValue("fallbackListenerId") ? form.getFieldValue("fallbackHost")?.trim() || undefined : undefined,
        fallbackPort: !form.getFieldValue("fallbackListenerId") ? form.getFieldValue("fallbackPort") || undefined : undefined,
        fallbackListenerId: form.getFieldValue("fallbackListenerId") || undefined,
        fallbacks: form.getFieldValue("fallbacks")?.length ? form.getFieldValue("fallbacks").map((fallback: NonNullable<ManagedEndpoint["fallbacks"]>[number]) => fallback.targetListenerId
          ? { ...fallback, host: undefined, port: undefined } : fallback) : undefined,
        certificateId: connection.tls?.enabled && !connection.tls.reality && !hasDynamicProvider ? fields.certificateId : undefined,
        shadowTls,
        authentication: usePrincipals ? "principals" : undefined,
        ...(() => {
          const allowEdge = endpointSupportsEdgeTLS(
            connection.protocol,
            Boolean(connection.tls?.reality || realityServer),
            Boolean(shadowTls),
          );
          const allowHostHeader = endpointSupportsTransportHost(
            connection.transport?.type,
            connection.transport?.tcpHttpHeader,
          );
          const cleanedIngresses = sanitizeEndpointIngresses(
            form.getFieldValue("ingresses") as EndpointIngress[] | undefined,
            allowEdge,
            allowHostHeader,
          );
          const disableDefault =
            Boolean(form.getFieldValue("disableDefaultIngress")) &&
            Boolean(cleanedIngresses && cleanedIngresses.length > 0);
          return {
            ingresses: cleanedIngresses,
            disableDefaultIngress: disableDefault ? true : undefined,
          };
        })(),
      });
    }
    if (entity!.kind === "core-instances") {
      const core = value as CoreInstance;
      const {
        dnsHostsText = "",
        nativeOverrideRuleMode,
        nativeOverrideContent: submittedNativeContent = "",
        ...savedCore
      } = core as CoreInstance & {
        dnsHostsText?: string;
        nativeOverrideRuleMode?: "prepend" | "append" | "replace";
        nativeOverrideContent?: string;
      };
      const dnsHosts = parseDNSHostMappings(dnsHostsText);
      const server = core.ntp?.server?.trim();
      const singBox = isSingBoxCore(core.adapterId);
      const xray = core.adapterId === "routeweaver/managed-xray";
      const cache = core.cache?.mode === "enabled" ? { ...core.cache, id: core.cache.id?.trim() || undefined } :
        core.cache?.mode === "disabled" ? { mode: "disabled" } : undefined;
      const domainSuffix = core.fakeIP?.domainSuffix?.trim();
      const fakeIP = singBox && domainSuffix ? {
        domainSuffix, ipv4Range: core.fakeIP?.ipv4Range?.trim(), ipv6Range: core.fakeIP?.ipv6Range?.trim(),
      } : undefined;
      const upstreamAddress = core.dnsUpstream?.address?.trim();
      const dnsUpstream = (singBox || xray) && upstreamAddress ? {
        ...core.dnsUpstream, address: upstreamAddress,
        addressFamily: (singBox ? ["ipv4", "ipv6", "prefer-ipv4", "prefer-ipv6"] : ["ipv4", "ipv6"]).includes(core.dnsUpstream?.addressFamily ?? "") ? core.dnsUpstream?.addressFamily : undefined,
        transport: singBox || ["", "udp", "tcp", "https", "quic"].includes(core.dnsUpstream?.transport ?? "") ? core.dnsUpstream?.transport : undefined,
        serverName: singBox && encryptedDNS ? core.dnsUpstream?.serverName?.trim() : undefined,
        path: (singBox && dnsOverHTTPS || xray && dnsUpstreamTransport === "https") ? core.dnsUpstream?.path?.trim() : undefined,
      } : undefined;
      const dnsRoutes = core.dnsRoutes?.map(route => ({ ...route, domain: route.domain.trim(), upstream: {
        ...route.upstream, address: route.upstream.address.trim(), serverName: route.upstream.serverName?.trim() || undefined,
        path: route.upstream.path?.trim() || undefined,
      } }));
      const nativeOverride: NativeServerOverride | undefined = singBox
        ? nativeRedacted
          ? {
              schemaVersion: "1",
              ruleMode: nativeOverrideRuleMode || "prepend",
              redacted: true,
              content: "",
            }
          : submittedNativeContent.trim()
            ? {
                schemaVersion: "1",
                ruleMode: nativeOverrideRuleMode || "prepend",
                content: submittedNativeContent,
              }
            : undefined
        : undefined;
      return { ...savedCore, nativeOverride, dnsRoutes: dnsRoutes?.length ? dnsRoutes : undefined, dnsHosts: dnsHosts.length ? dnsHosts : undefined, disableAccessLog: !singBox && core.disableAccessLog ? true : undefined, logDNS: !singBox && !core.disableAccessLog && core.logDNS ? true : undefined, logAddressMask: !singBox && core.logAddressMask !== "default" ? core.logAddressMask : undefined, logTimestamp: singBox && core.logTimestamp ? true : undefined, logLevel: (core.logLevel as string) !== "default" ? core.logLevel : undefined, dnsUpstream, ntp: singBox && server ? { ...core.ntp, server } : undefined, cache: singBox ? cache : undefined, fakeIP, dnsClientSubnet: singBox || (xray && dnsUpstream) ? core.dnsClientSubnet?.trim() || undefined : undefined, dnsCacheRefresh: (singBox || (xray && dnsUpstream)) && core.dnsCacheRefresh?.enabled ? core.dnsCacheRefresh : undefined, dnsCacheDisabled: (singBox || (xray && dnsUpstream)) && core.dnsCacheDisabled ? true : undefined, dnsCacheDisableExpire: singBox && core.dnsCacheDisableExpire ? true : undefined, dnsCacheCapacity: singBox ? core.dnsCacheCapacity || undefined : undefined };
    }
    return value;
  };
  const mutation = useMutation({
    mutationFn: ({
      fields,
      impact,
    }: {
      fields: Record<string, unknown>;
      impact?: string;
    }) => {
      const issue = scopeAtAction();
      if (issue) throw new Error(issue);
      const value = endpointValue(fields);
      if (entity!.endpointCopy) {
        const latest = client.getQueryData<Infrastructure>(["infrastructure"]) ?? inventory;
        const target = latest?.instances.find((instance) => instance.id === (value as ManagedEndpoint).instanceId);
        if (!target || target.hostId !== fields.endpointHostId || !latest?.hosts.some((host) => host.id === target.hostId)) {
          throw new Error("目标核心或所属服务器已变更，请重新选择");
        }
      }
      if (entity!.kind === "managed-endpoints" && entity!.value) {
        const { revisionToken, ...draft } = value as ManagedEndpoint;
        return request<ManagedEndpoint>(
          `/managed-endpoints/${encodeURIComponent(draft.id)}`,
          {
            method: "PUT",
            headers: {
              "If-Match": revisionToken || "",
              "X-Endpoint-Impact": impact || "",
            },
            body: JSON.stringify(draft),
          },
        );
      }
      return saveRecord<HostRecord | CoreInstance | ManagedEndpoint>(
        entity!.kind,
        value,
        !entity!.value,
      );
    },
    onSuccess: (saved) => {
      client.invalidateQueries({ queryKey: ["infrastructure"] });
      client.invalidateQueries({ queryKey: ["forwarding-paths"] });
      client.invalidateQueries({ queryKey: ["instance-deployments"] });
      client.invalidateQueries({ queryKey: ["instance-deployment-previews"] });
      const name = entity?.kind === "core-instances"
        ? coreName(saved as CoreInstance)
        : saved.name;
      saveNotice(`${names[entity!.kind]}「${name}」已保存`);
      if (entity?.kind === "hosts" && !entity.value)
        onHostCreated(saved as HostRecord);
      if (entity?.kind === "core-instances" && !entity.value)
        onCoreCreated(saved as CoreInstance);
      if (entity?.kind === "managed-endpoints")
        onEndpointSaved(saved as ManagedEndpoint);
      onSaved?.(saved);
      onClose();
    },
  });
  const impact = useMutation({
    mutationFn: async (fields: Record<string, unknown>) => {
      const issue = scopeAtAction();
      if (issue) throw new Error(issue);
      const task = entity;
      const { revisionToken, ...draft } = endpointValue(
        fields,
      ) as ManagedEndpoint;
      const review = await request<{
        endpoint: { id: string; name: string };
        proposed: {
          name: string;
          instanceId: string;
          instanceName: string;
          host: string;
          port: number;
          protocol: string;
        };
        changedFields: string[];
        deployments: { id: string; name: string }[];
        routes: { id: string; name: string }[];
        links: { id: string; name: string }[];
        reviewToken: string;
      }>(`/managed-endpoints/${encodeURIComponent(draft.id)}/impact`, {
        method: "POST",
        headers: { "If-Match": revisionToken || "" },
        body: JSON.stringify(draft),
      });
      return { task, fields, review };
    },
    onSuccess: ({ task, fields, review }) => {
      if (!task || owner.current !== task || scopeAtAction()) return;
      confirm(
        {
          title: `保存端点「${review.endpoint.name}」的修改？`,
          confirmLabel: "确认保存端点",
          cancelLabel: "返回编辑",
          description: (
            <div className="space-y-3">
              <p>修改项目：{review.changedFields.join("、") || "无变化"}。</p>
              <p>
                <span className="block font-medium">
                  保存为：{review.proposed.name}
                </span>
                <span className="block">
                  核心：
                  {review.proposed.instanceName || review.proposed.instanceId}
                </span>
                <span className="block">
                  {review.proposed.protocol} {review.proposed.host}:
                  {review.proposed.port}
                </span>
              </p>
              {(
                [
                  ["转发配置", review.deployments],
                  ["发布线路", review.routes],
                  ["连接关系", review.links],
                ] as const
              ).map(([label, items]) => (
                <div key={label}>
                  <p>
                    {label}：
                    {items.length ? `${items.length} 项需要重新核对` : "无引用"}
                  </p>
                  {items.length > 0 && (
                    <ul>
                      {items.map((item) => (
                        <li key={item.id}>
                          {item.name || item.id}{" "}
                          <span className="text-sm text-muted-foreground">
                            （{item.id}）
                          </span>
                        </li>
                      ))}
                    </ul>
                  )}
                </div>
              ))}
              <p>
                本次仅更新端点清单，保留已保存的转发配置、当前出口与节点配置。引用此端点的配置需另行更新、校验并确认发布。
              </p>
            </div>
          ),
        },
        (stillCurrent) => {
          if (stillCurrent() && owner.current === task && !scopeAtAction())
            mutation.mutate({ fields, impact: review.reviewToken });
        },
      );
    },
  });
  const names: Record<string, string> = {
    hosts: "服务器",
    "core-instances": "核心实例",
    "managed-endpoints": "监听端点",
  };
  useEffect(() => {
    if (!entity) {
      setBaseline("");
      setInitialNativeRedacted(false);
      setNativeRedacted(false);
      return;
    }
    form.resetFields();
    mutation.reset();
    impact.reset();
    setRevealingNative(false);
    setNativeRevealError(null);
    const hasRedactedNative =
      entity.kind === "core-instances" &&
      !entity.coreCopy &&
      !!entity.value &&
      !!(entity.value as CoreInstance).nativeOverride?.redacted;
    setInitialNativeRedacted(hasRedactedNative);
    setNativeRedacted(hasRedactedNative);
    existingEndpointSnapshot.current =
      entity.kind === "managed-endpoints" && entity.value
        ? structuredClone({
            endpoint: entity.value as ManagedEndpoint,
            instance: inventory?.instances.find(
              (i) => i.id === (entity.value as ManagedEndpoint).instanceId,
            ),
          })
        : null;
    const presetInstance = inventory?.instances.find((instance) => instance.id === entity.instanceId);
    const managedEntryPreset = principalProtocolsFor(presetInstance).length > 0;
    const hydrateEndpointFields = (ep: ManagedEndpoint) => ({
      shadowTlsEnabled: !!ep.shadowTls,
      shadowTlsUsePrincipals: ep.authentication === "principals",
      multiplexEnabled: !!ep.multiplex,
      multiplexBrutal: !!ep.multiplex?.brutal,
      tlsCertificateProviderMode: ep.tlsCertificateProvider
        ? "shared"
        : ep.tlsCertificateProviderConfig?.type || "static",
      ...(ep.hysteria2?.masquerade?.type === "string" && ep.hysteria2.masquerade.headers
        ? {
            hysteria2: {
              ...ep.hysteria2,
              masquerade: {
                ...ep.hysteria2.masquerade,
                headerRows: Object.entries(ep.hysteria2.masquerade.headers).map(([name, val]) => ({ name, value: val })),
              },
            },
          }
        : {}),
    });
    form.setFieldsValue(
      entity.endpointCopy
        ? {
            ...entity.endpointCopy,
            connection: { ...entity.endpointCopy.connection, port: undefined },
            endpointHostId: entity.hostId,
            ...hydrateEndpointFields(entity.endpointCopy),
          }
        : entity.value
        ? {
            ...entity.value,
            ...(entity.kind === "core-instances" ? {
              dnsHostsText: formatDNSHostMappings((entity.value as CoreInstance).dnsHosts),
              nativeOverrideRuleMode: (entity.value as CoreInstance).nativeOverride?.ruleMode || "prepend",
              nativeOverrideContent: (entity.value as CoreInstance).nativeOverride?.redacted ? "" : ((entity.value as CoreInstance).nativeOverride?.content ?? ""),
            } : {}),
            ...(entity.kind === "managed-endpoints"
              ? {
                  ...hydrateEndpointFields(entity.value as ManagedEndpoint),
                  endpointHostId: inventory?.instances.find(
                    (i) =>
                      i.id === (entity.value as ManagedEndpoint).instanceId,
                  )?.hostId,
                }
              : {}),
          }
        : entity.kind === "core-instances"
          ? { ...(entity.coreCopy ?? {
              adapterId: "routeweaver/managed-sing-box",
              version: coreVersions["routeweaver/managed-sing-box"],
              hostId: entity.hostId || inventory?.hosts[0]?.id,
            }), dnsHostsText: formatDNSHostMappings(entity.coreCopy?.dnsHosts), nativeOverrideRuleMode: entity.coreCopy?.nativeOverride?.ruleMode || "prepend", nativeOverrideContent: entity.coreCopy?.nativeOverride?.redacted ? "" : (entity.coreCopy?.nativeOverride?.content ?? "") }
          : entity.kind === "managed-endpoints"
            ? {
                endpointHostId: entity.hostId,
                instanceId: entity.instanceId,
                authentication: managedEntryPreset ? "principals" : undefined,
                connection: managedEntryPreset
                  ? { host: "0.0.0.0", protocol: "vless" }
                  : { host: "0.0.0.0", port: 1080, protocol: "socks" },
              }
            : {},
    );
    setBaseline(JSON.stringify(form.getFieldsValue(true)));
  }, [entity, form]);
  const close = () => {
    if (mutation.isPending || impact.isPending || confirming) return;
    if (!changed) return onClose();
    confirm(
      {
        title: "放弃尚未保存的配置修改？",
        description: "当前填写的服务器、核心或监听端点配置尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => onClose(),
    );
  };
  const dnsRefreshControls = (
    <>
      <AppField name={["dnsCacheRefresh", "enabled"]} label="后台刷新 DNS 缓存"
        description="缓存到期后，后台重新解析期间可先返回刚过期的旧记录以减少等待" valuePropName="checked" trigger="onCheckedChange"
        rules={[{ validator: async (_, enabled) => {
          if (enabled && (form.getFieldValue("dnsCacheDisabled") || form.getFieldValue("dnsCacheDisableExpire"))) {
            throw new Error("后台刷新需要启用 DNS 缓存，并允许记录到期");
          }
        } }]}>
        <Switch />
      </AppField>
      {dnsRefreshEnabled && (
        <AppField name={["dnsCacheRefresh", "staleSeconds"]} label="过期记录可用时长（秒）"
          trigger="onValueChange"
          rules={[{ type: "integer", min: 1, max: 4294967295 }]}>
          <NumericInput min={1} max={4294967295} precision={0} placeholder={adapter === "routeweaver/managed-xray" ? "不限制" : "核心默认（3 天）"} />
        </AppField>
      )}
    </>
  );
  const dnsRoutesFields = (isSingBoxCore(adapter) || adapter === "routeweaver/managed-xray") && (
    <FormList name="dnsRoutes">
      {(fields, { add, remove }) => (
        <div className="space-y-3 sm:col-span-2" aria-label="DNS 分流规则">
          {fields.map(field => {
            const match = dnsRoutes?.[field.name]?.match;
            const upstream = dnsRoutes?.[field.name]?.upstream;
            const transport = upstream?.transport || "udp";
            const encrypted = ["tls", "https", "quic", "http3"].includes(transport);
            const usesPath = transport === "https" || transport === "http3";
            return (
              <FieldSet key={field.key} className="gap-3 rounded-lg border p-3">
                <FieldLegend variant="label">DNS 规则 {field.name + 1}</FieldLegend>
                <div className="grid gap-3 sm:grid-cols-2">
                  <AppField name={[field.name, "match"]} label="匹配方式" trigger="onValueChange" rules={[{ required: true }]}>
                    <ChoiceSelect options={[
                      { value: "domain", label: "完整域名" },
                      { value: "domain-suffix", label: "域名后缀" },
                      { value: "domain-keyword", label: "包含关键字" },
                      { value: "domain-regex", label: "域名正则" },
                    ]} />
                  </AppField>
                  <AppField name={[field.name, "domain"]} label={match === "domain-regex" ? "域名正则" : "域名"} rules={[{ required: true, whitespace: true }]}>
                    <Input placeholder={match === "domain-regex" ? "^([a-z0-9-]+\\.)?corp\\.example$" : "corp.example.com"} />
                  </AppField>
                  <AppField name={[field.name, "upstream", "address"]} label="规则上游 DNS 地址" rules={[{ required: true, whitespace: true }]}>
                    <Input placeholder="例如 192.0.2.53" />
                  </AppField>
                  <AppField name={[field.name, "upstream", "transport"]} label="传输方式" trigger="onValueChange">
                    <ChoiceSelect placeholder="UDP" options={[
                      { value: "udp", label: "UDP" }, { value: "tcp", label: "TCP" },
                      { value: "tls", label: "TLS（DoT）" }, { value: "https", label: "HTTPS（DoH）" },
                      ...(isSingBoxCore(adapter) ? [{ value: "quic", label: "QUIC（DoQ）" }, { value: "http3", label: "HTTP/3（DoH）" }] : []),
                    ]} />
                  </AppField>
                  <AppField name={[field.name, "upstream", "port"]} label="端口" trigger="onValueChange" rules={[{ type: "integer", min: 1, max: 65535 }]}>
                    <NumericInput min={1} max={65535} precision={0} placeholder={transport === "https" || transport === "http3" ? "443" : encrypted ? "853" : "53"} />
                  </AppField>
                  {isSingBoxCore(adapter) && encrypted && (
                    <AppField name={[field.name, "upstream", "serverName"]} label="TLS 服务器名称">
                      <Input placeholder="留空时使用上游 IP" />
                    </AppField>
                  )}
                  {usesPath && (
                    <AppField name={[field.name, "upstream", "path"]} label="HTTPS 查询路径">
                      <Input placeholder="/dns-query" />
                    </AppField>
                  )}
                </div>
                <ActionButton type="button" variant="outline" onClick={() => remove(field.name)}>移除 DNS 规则</ActionButton>
              </FieldSet>
            );
          })}
          {fields.length < 64 && <ActionButton type="button" variant="outline" onClick={() => add({ match: "domain-suffix", upstream: { address: "", transport: "udp" } })}>添加 DNS 规则</ActionButton>}
        </div>
      )}
    </FormList>
  );

  const endpointSectioned = displayEntity?.kind === "managed-endpoints";
  const coreSectioned = displayEntity?.kind === "core-instances";
  const multiCardSurface = endpointSectioned || coreSectioned;
  const sectionCardClass = "rounded-lg border bg-card p-5 sm:p-6";
  const sectionLegendClass =
    "mb-0 w-full border-b pb-3 text-base font-semibold tracking-tight text-foreground";
  const endpointCardClass = endpointSectioned
    ? sectionCardClass
    : "border-t pt-5";
  const endpointLegendClass = endpointSectioned
    ? sectionLegendClass
    : "mb-0 font-semibold text-foreground";
  const editorTitle = `${(displayEntity?.endpointCopy || displayEntity?.coreCopy) ? "复制" : displayEntity?.value ? "编辑" : "添加"}${names[displayEntity?.kind || "hosts"]}`;
  const editorFooter = (
    <div className="flex w-full flex-wrap items-center justify-end gap-2">
      <ActionButton
        disabled={mutation.isPending || impact.isPending || confirming}
        onClick={close}
        variant="outline"
      >
        取消
      </ActionButton>
      <ActionButton
        type="submit"
        disabled={!!scopeIssue}
        form={formId}
        pending={mutation.isPending || impact.isPending}
        keepFocusableWhilePending={impact.isPending}
        variant="default"
      >
        保存
      </ActionButton>
    </div>
  );
  const editorForm = (
    <AppForm
      id={formId}
      submitErrorFocusOwner={entity}
      form={form}
      disabled={mutation.isPending || impact.isPending || confirming}
      onSubmitCapture={() => {
        submittedOwner.current = entity;
      }}
      onFinish={(v) => {
        const submitted = submittedOwner.current;
        submittedOwner.current = null;
        if (
          submitted !== entity ||
          !entity ||
          scopeAtAction() ||
          owner.current !== entity ||
          mutation.isPending ||
          impact.isPending ||
          confirming
        )
          return;
        if (entity.kind === "managed-endpoints" && entity.value)
          impact.mutate(v);
        else mutation.mutate({ fields: v });
      }}
    >
        <ErrorNotice error={mutation.error || impact.error} />
        {displayEntity?.coreCopy && <p className="text-sm text-muted-foreground">副本从空监听开始</p>}
        {displayEntity?.endpointCopy && <p className="text-sm text-muted-foreground">请填写新端口及所需的凭据</p>}
        {scopeIssue && <Notice tone="warning" title="原配置范围已变更"><p>{scopeIssue}</p><p>填写内容仍保留。请先关闭此编辑，再从当前服务器重新打开。</p></Notice>}
        {displayEntity?.kind === "hosts" ? (
          <>
            <AppField
              name="name"
              label="服务器名称"
              rules={[{ required: true }]}
            >
              <Input placeholder="例如：FRA 01" />
            </AppField>
            <AppField
              name="address"
              label="服务器连接地址"
              rules={[{ required: true, message: "请输入服务器的 IP 或域名" }]}
            >
              <Input placeholder="fra.example.com" />
            </AppField>
            <p className="muted text-sm text-muted-foreground">
              供中转服务器或默认对外线路连接此服务器时使用，不同于核心监听 IP。
            </p>
            <div className="form-grid grid gap-4 sm:grid-cols-2">
              <AppField name="group" label="服务器分组">
                <Input placeholder="例如：生产入口" maxLength={64} />
              </AppField>
              <AppField
                name="tags"
                label="标签"
                trigger="onValueChange"
                rules={[
                  { type: "array", max: 32, message: "最多添加 32 个标签" },
                ]}
              >
                <MultiChoice
                  options={[]}
                  placeholder="用于筛选批量变更范围"
                  creatable
                />
              </AppField>
            </div>
          </>
        ) : displayEntity?.kind === "core-instances" ? (
          <>
            <div className={sectionCardClass}>
              <FieldSet aria-label="基本信息与核心选择" className="min-w-0 gap-4">
                <FieldLegend className={sectionLegendClass}>
                  基本信息与核心选择
                </FieldLegend>
                <div className="grid gap-4 sm:grid-cols-2">
                  <AppField name="name" label="实例名称">
                    <Input placeholder="例如：FRA 公共入口核心" />
                  </AppField>
                  <AppField
                    name="hostId"
                    label="所属服务器"
                    rules={[{ required: true }]}
                    trigger="onValueChange"
                  >
                    <ChoiceSelect
                      options={(inventory?.hosts || []).map((h) => ({
                        value: h.id,
                        label: h.name,
                      }))}
                    />
                  </AppField>
                </div>
                <div className="grid gap-4 sm:grid-cols-2">
                  <AppField
                    name="adapterId"
                    label="核心家族"
                    rules={[{ required: true }]}
                    trigger="onValueChange"
                  >
                    <ChoiceSelect
                      options={[
                        {
                          value: "routeweaver/managed-sing-box",
                          label: "受管 sing-box",
                          "aria-label": "受管 sing-box",
                          description: "支持 VLESS、VMess、Trojan、SS2022、Hysteria、Hysteria2、AnyTLS、TUIC、Snell 等多协议的实时配额、限速与并发管控",
                        },
                        {
                          value: "routeweaver/managed-xray",
                          label: "受管 Xray",
                          "aria-label": "受管 Xray",
                          description: "支持 VLESS、VMess、Trojan、Shadowsocks 2022、SOCKS、HTTP、全传输与 REALITY 的实时扣减、在线 IP、并发连接与速率限制",
                        },
                      ]}
                      onValueChange={(v) => {
                        if (v !== adapter) {
                          form.setFieldValue("logLevel", undefined);
                          form.setFieldValue(
                            "version",
                            coreVersions[v ?? "routeweaver/managed-sing-box"],
                          );
                        }
                      }}
                    />
                  </AppField>
                  <AppField
                    name="version"
                    label="核心版本"
                    rules={[{ required: true }]}
                    trigger="onValueChange"
                  >
                    <ChoiceSelect
                      options={[
                        {
                          value: coreVersions[adapter],
                          label: coreVersions[adapter],
                        },
                      ]}
                    />
                  </AppField>
                </div>
              </FieldSet>
            </div>
            <div className={sectionCardClass}>
              <FieldSet aria-label="流量统计与运行日志" className="min-w-0 gap-4">
                <FieldLegend className={sectionLegendClass}>
                  流量统计与运行日志
                </FieldLegend>
                <AppField name="logLevel" label="核心日志级别" trigger="onValueChange">
                  <ChoiceSelect placeholder={isSingBoxCore(adapter) ? "默认（warn）" : "默认（warning）"} options={[
                    { value: "default", label: isSingBoxCore(adapter) ? "默认（warn）" : "默认（warning）" },
                    ...(isSingBoxCore(adapter)
                      ? ["trace", "debug", "info", "warn", "error", "fatal", "panic", "none"]
                      : ["debug", "info", "warning", "error", "none"]).map(level => ({ value: level, label: level === "none" ? "关闭日志" : level })),
                  ]} />
                </AppField>
                {adapter === "routeweaver/managed-xray" && (
                  <div className="grid items-end gap-4 sm:grid-cols-2">
                    <AppField name="logAddressMask" label="日志 IP 地址脱敏" trigger="onValueChange">
                      <ChoiceSelect placeholder="完整显示" options={[
                        { value: "default", label: "完整显示" },
                        { value: "half", label: "保留 IPv4 前两段、IPv6 前 32 位" },
                        { value: "quarter", label: "保留 IPv4 第一段、IPv6 前 16 位" },
                        { value: "full", label: "隐藏完整 IP 地址" },
                      ]} />
                    </AppField>
                    <AppField name="disableAccessLog" label="关闭访问日志" valuePropName="checked" trigger="onCheckedChange" description="同时关闭 DNS 查询日志">
                      <Switch />
                    </AppField>
                    {!disableAccessLog && (
                      <AppField name="logDNS" label="记录 DNS 查询" valuePropName="checked" trigger="onCheckedChange">
                        <Switch />
                      </AppField>
                    )}
                  </div>
                )}
                {isSingBoxCore(adapter) && (
                  <AppField name="logTimestamp" label="日志时间戳" valuePropName="checked" trigger="onCheckedChange">
                    <Switch />
                  </AppField>
                )}
              </FieldSet>
            </div>
            {isSingBoxCore(adapter) && (
              <div className={sectionCardClass}>
              <FieldSet aria-label="时间同步" className="min-w-0 gap-4">
                <FieldLegend className={sectionLegendClass}>时间同步</FieldLegend>
                <AppField name={["ntp", "server"]} label="NTP 服务器" description="留空时使用系统时间">
                  <Input placeholder="time.example.com" />
                </AppField>
                {ntpServer?.trim() && (
                  <div className="grid gap-4 sm:grid-cols-2">
                    <AppField name={["ntp", "port"]} label="NTP 端口" trigger="onValueChange" rules={[{ type: "integer", min: 1, max: 65535 }]}>
                      <NumericInput min={1} max={65535} precision={0} placeholder="123" />
                    </AppField>
                    <AppField name={["ntp", "intervalSeconds"]} label="同步间隔（秒）" trigger="onValueChange" rules={[{ type: "integer", min: 1, max: 86400 }]}>
                      <NumericInput min={1} max={86400} precision={0} placeholder="1800" />
                    </AppField>
                  </div>
                )}
              </FieldSet>
              </div>
            )}
            {isSingBoxCore(adapter) && (
              <div className={sectionCardClass}>
              <FieldSet aria-label="核心缓存" className="min-w-0 gap-4">
                <FieldLegend className={sectionLegendClass}>核心缓存</FieldLegend>
                <AppField name={["cache", "mode"]} label="缓存文件" trigger="onValueChange">
                  <ChoiceSelect placeholder="按规则资源自动启用" options={[
                    { value: "auto", label: "按规则资源自动启用" },
                    { value: "enabled", label: "启用" },
                    { value: "disabled", label: "关闭" },
                  ]} />
                </AppField>
                {cacheMode === "enabled" && (
                  <div className="grid gap-4 sm:grid-cols-2">
                    <AppField name={["cache", "id"]} label="缓存标识" className="sm:col-span-2">
                      <Input placeholder="默认缓存（例如 office-dns）" />
                    </AppField>
                    <AppField name={["cache", "storeDNS"]} label="保存 DNS 缓存" valuePropName="checked" trigger="onCheckedChange"
                      rules={[{ validator: async (_, enabled) => {
                        if (enabled && (form.getFieldValue("dnsCacheCapacity") || form.getFieldValue("dnsCacheDisableExpire"))) {
                          throw new Error("请关闭保存 DNS 缓存，或清除 DNS 缓存容量并关闭保留过期记录");
                        }
                      } }]}>
                      <Switch />
                    </AppField>
                    <AppField name={["cache", "storeFakeIP"]} label="保存 Fake IP 映射" valuePropName="checked" trigger="onCheckedChange">
                      <Switch />
                    </AppField>
                  </div>
                )}
              </FieldSet>
              </div>
            )}
            {isSingBoxCore(adapter) && (
              <div className={sectionCardClass}>
              <FieldSet aria-label="DNS" className="min-w-0 gap-4">
                <FieldLegend className={sectionLegendClass}>DNS</FieldLegend>
                <AppField name="dnsCacheDisabled" label="关闭 DNS 缓存"
                  valuePropName="checked" trigger="onCheckedChange" rules={[{ validator: async (_, enabled) => {
                    const cache = form.getFieldValue("cache");
                    if (enabled && (form.getFieldValue("dnsCacheCapacity") || form.getFieldValue("dnsCacheDisableExpire") ||
                      (cache?.mode === "enabled" && cache.storeDNS))) {
                      throw new Error("关闭 DNS 缓存前，请清除容量并关闭保留过期记录和保存 DNS 缓存");
                    }
                  } }]}>
                  <Switch />
                </AppField>
                <AppField name="dnsCacheCapacity" label="DNS 缓存容量"
                  description="缓存记录条数上限（至少 1024 条），留空使用核心默认值" trigger="onValueChange"
                  rules={[{ type: "integer", min: 1024, max: 4294967295 }]}>
                  <NumericInput min={1024} max={4294967295} precision={0} placeholder="核心默认" />
                </AppField>
                <AppField name="dnsCacheDisableExpire" label="保留过期 DNS 记录"
                  description="启用后，DNS 缓存不按 TTL 淘汰" valuePropName="checked" trigger="onCheckedChange">
                  <Switch />
                </AppField>
                {dnsRefreshControls}
                <AppField name="dnsClientSubnet" label="DNS 客户端子网（ECS）">
                  <Input placeholder="例如 192.0.2.0/24" />
                </AppField>
                <div className="grid gap-4 sm:grid-cols-2">
                  <AppField name={["dnsUpstream", "address"]} label="上游 DNS 地址"
                    description="仅支持 IP 地址">
                    <Input placeholder="系统默认（例如 1.1.1.1）" />
                  </AppField>
                  {dnsUpstreamAddress?.trim() && (
                    <AppField name={["dnsUpstream", "port"]} label="上游 DNS 端口" trigger="onValueChange"
                      rules={[{ type: "integer", min: 1, max: 65535 }]}>
                      <NumericInput min={1} max={65535} precision={0} placeholder={dnsOverHTTPS ? "443" : encryptedDNS ? "853" : "53"} />
                    </AppField>
                  )}
                </div>
                {dnsUpstreamAddress?.trim() && (
                  <AppField name={["dnsUpstream", "transport"]} label="上游 DNS 传输" trigger="onValueChange">
                    <ChoiceSelect placeholder="UDP" options={[
                      { value: "udp", label: "UDP" },
                      { value: "tcp", label: "TCP" },
                      { value: "tls", label: "TLS（DoT）" },
                      { value: "https", label: "HTTPS（DoH）" },
                      { value: "quic", label: "QUIC（DoQ）" },
                      { value: "http3", label: "HTTP/3（DoH）" },
                    ]} />
                  </AppField>
                )}
                {dnsUpstreamAddress?.trim() && (
                  <AppField name={["dnsUpstream", "addressFamily"]} label="解析地址族" trigger="onValueChange">
                    <ChoiceSelect placeholder="IPv4 和 IPv6" options={[
                      { value: "both", label: "IPv4 和 IPv6" },
                      { value: "prefer-ipv4", label: "优先 IPv4" },
                      { value: "prefer-ipv6", label: "优先 IPv6" },
                      { value: "ipv4", label: "仅 IPv4" },
                      { value: "ipv6", label: "仅 IPv6" },
                    ]} />
                  </AppField>
                )}
                {dnsUpstreamAddress?.trim() && encryptedDNS && (
                  <AppField name={["dnsUpstream", "serverName"]} label="TLS 服务器名称" description="留空时按上游 IP 验证证书">
                    <Input placeholder="dns.example.com" />
                  </AppField>
                )}
                {dnsUpstreamAddress?.trim() && dnsOverHTTPS && (
                  <AppField name={["dnsUpstream", "path"]} label="HTTPS 查询路径">
                    <Input placeholder="/dns-query" />
                  </AppField>
                )}
                {dnsRoutesFields}
                <AppField name={["fakeIP", "domainSuffix"]} label="域名后缀" description="匹配此后缀的域名将返回 Fake IP 虚拟地址；留空关闭 Fake IP">
                  <Input placeholder="example.com" />
                </AppField>
                {fakeIPDomain?.trim() && (
                  <div className="grid gap-4 sm:grid-cols-2">
                    <AppField name={["fakeIP", "ipv4Range"]} label="IPv4 地址范围">
                      <Input placeholder="198.18.0.0/15" />
                    </AppField>
                    <AppField name={["fakeIP", "ipv6Range"]} label="IPv6 地址范围">
                      <Input placeholder="2001:2::/48" />
                    </AppField>
                  </div>
                )}
                <AppField name="dnsHostsText" label="DNS 域名映射"
                  description="每行填写 域名=IP地址[,IP地址]，仅影响此核心的解析，例如 internal.example=192.0.2.10">
                  <Textarea rows={4} placeholder={"internal.example=192.0.2.10\ninternal-v6.example=2001:db8::10"} />
                </AppField>
              </FieldSet>
              </div>
            )}
            {isSingBoxCore(adapter) && (
              <div className={sectionCardClass}>
                <FieldSet aria-label="原生 sing-box JSON 扩展" className="min-w-0 gap-4">
                  <FieldLegend className={sectionLegendClass}>
                    原生 sing-box JSON 扩展
                  </FieldLegend>
                  <p className="text-sm leading-relaxed text-muted-foreground">
                    可追加自定义 outbounds、endpoints、services、route、dns 等原生段落，保存时按 sing-box JSON Schema 校验；受管入口 inbounds 与配额裁决仍由平台控制。
                  </p>
                  <AppField
                    name="nativeOverrideRuleMode"
                    label="原生规则合并方式"
                    trigger="onValueChange"
                  >
                    <ChoiceSelect
                      options={[
                        { value: "prepend", label: "优先于托管规则" },
                        { value: "append", label: "追加到托管规则之后" },
                        { value: "replace", label: "替换自定义路由规则" },
                      ]}
                    />
                  </AppField>
                  {nativeRedacted && displayEntity?.value ? (
                    <Notice tone="info" title="已保存的原生扩展内容已隐藏">
                      <div className="space-y-3">
                        <p>
                          为保护内嵌密钥与凭据，已保存的原生 JSON 默认隐藏。若仅调整合并方式，直接保存即可保留原内容；若需修改内容，请先显示全文。
                        </p>
                        {nativeRevealError ? (
                          <ErrorNotice error={nativeRevealError} />
                        ) : null}
                        <div className="flex flex-wrap gap-2">
                          <ActionButton
                            type="button"
                            variant="outline"
                            disabled={revealingNative}
                            onClick={async () => {
                              const currentEntity = owner.current;
                              setRevealingNative(true);
                              setNativeRevealError(null);
                              try {
                                const revealed = await request<{
                                  nativeOverride?: NativeServerOverride;
                                }>(
                                  `/core-instances/${encodeURIComponent(
                                    (displayEntity.value as CoreInstance).id,
                                  )}/reveal`,
                                );
                                if (owner.current !== currentEntity) return;
                                setNativeRedacted(false);
                                form.setFieldsValue({
                                  nativeOverrideRuleMode:
                                    revealed.nativeOverride?.ruleMode ||
                                    form.getFieldValue("nativeOverrideRuleMode") ||
                                    "prepend",
                                  nativeOverrideContent:
                                    revealed.nativeOverride?.content ?? "",
                                });
                              } catch (err) {
                                if (owner.current !== currentEntity) return;
                                setNativeRevealError(
                                  err instanceof Error ? err : new Error("读取原生配置失败"),
                                );
                              } finally {
                                if (owner.current === currentEntity) {
                                  setRevealingNative(false);
                                }
                              }
                            }}
                          >
                            {revealingNative ? "正在读取..." : "显示并编辑原生配置"}
                          </ActionButton>
                          <ActionButton
                            type="button"
                            variant="outline"
                            onClick={() => {
                              setNativeRevealError(null);
                              setNativeRedacted(false);
                              form.setFieldsValue({
                                nativeOverrideContent: "",
                              });
                            }}
                          >
                            清除原生扩展
                          </ActionButton>
                        </div>
                      </div>
                    </Notice>
                  ) : (
                    <>
                      <AppField
                        name="nativeOverrideContent"
                        label="原生 JSON 扩展配置"
                        description="填写顶级 JSON 对象（例如 route、dns、outbounds、endpoints）；留空表示不启用"
                      >
                        <Textarea
                          className="font-mono text-xs"
                          rows={8}
                          spellCheck={false}
                          autoComplete="off"
                          placeholder={'{\n  "route": {\n    "rules": []\n  }\n}'}
                        />
                      </AppField>
                      {!!nativeOverrideContent?.trim() && (
                        <div>
                          <ActionButton
                            type="button"
                            variant="outline"
                            onClick={() => {
                              setNativeRedacted(false);
                              form.setFieldsValue({
                                nativeOverrideContent: "",
                              });
                            }}
                          >
                            清除原生扩展
                          </ActionButton>
                        </div>
                      )}
                    </>
                  )}
                </FieldSet>
              </div>
            )}
            {adapter === "routeweaver/managed-xray" && (
              <div className={sectionCardClass}>
              <FieldSet aria-label="DNS" className="min-w-0 gap-4">
                <FieldLegend className={sectionLegendClass}>DNS</FieldLegend>
                <div className="grid gap-4 sm:grid-cols-2">
                  <AppField name={["dnsUpstream", "address"]} label="上游 DNS 地址"
                    description="仅支持 IP 地址；DoH/DoQ 证书需覆盖此 IP">
                    <Input placeholder="系统默认（例如 1.1.1.1）" />
                  </AppField>
                  {dnsUpstreamAddress?.trim() && (
                    <AppField name={["dnsUpstream", "port"]} label="上游 DNS 端口" trigger="onValueChange"
                      rules={[{ type: "integer", min: 1, max: 65535 }]}>
                      <NumericInput min={1} max={65535} precision={0} placeholder={dnsOverHTTPS ? "443" : encryptedDNS ? "853" : "53"} />
                    </AppField>
                  )}
                </div>
                {dnsUpstreamAddress?.trim() && (
                  <AppField name={["dnsUpstream", "transport"]} label="上游 DNS 传输" trigger="onValueChange">
                    <ChoiceSelect placeholder="UDP" options={[
                      { value: "udp", label: "UDP" },
                      { value: "tcp", label: "TCP" },
                      { value: "https", label: "HTTPS（DoH）" },
                      { value: "quic", label: "QUIC（DoQ）" },
                    ]} />
                  </AppField>
                )}
                {dnsUpstreamAddress?.trim() && dnsUpstreamTransport === "https" && (
                  <AppField name={["dnsUpstream", "path"]} label="HTTPS 查询路径">
                    <Input placeholder="/dns-query" />
                  </AppField>
                )}
                {dnsUpstreamAddress?.trim() && (
                  <AppField name="dnsCacheDisabled" label="关闭 DNS 缓存"
                    valuePropName="checked" trigger="onCheckedChange">
                    <Switch />
                  </AppField>
                )}
                {dnsUpstreamAddress?.trim() && dnsRefreshControls}
                {dnsUpstreamAddress?.trim() && (
                  <AppField name="dnsClientSubnet" label="DNS 客户端子网（ECS）"
                    description="仅支持 IPv4 /24 或 IPv6 /96">
                    <Input placeholder="例如 192.0.2.0/24" />
                  </AppField>
                )}
                {dnsRoutesFields}
                {dnsUpstreamAddress?.trim() && (
                  <AppField name={["dnsUpstream", "addressFamily"]} label="解析地址族" trigger="onValueChange">
                    <ChoiceSelect placeholder="IPv4 和 IPv6" options={[
                      { value: "both", label: "IPv4 和 IPv6" },
                      { value: "ipv4", label: "仅 IPv4" },
                      { value: "ipv6", label: "仅 IPv6" },
                    ]} />
                  </AppField>
                )}
                <AppField name="dnsHostsText" label="DNS 域名映射"
                  description="每行填写 域名=IP地址[,IP地址]，仅影响此核心的解析，例如 internal.example=192.0.2.10">
                  <Textarea rows={4} placeholder={"internal.example=192.0.2.10\ninternal-v6.example=2001:db8::10"} />
                </AppField>
              </FieldSet>
              </div>
            )}
          </>
        ) : (
          <>
            <div className={endpointSectioned ? "rounded-lg border bg-card p-5 sm:p-6" : undefined}>
              <FieldSet aria-label="基本信息与归属" className="min-w-0 gap-4">
                <FieldLegend variant={endpointSectioned ? "legend" : "label"} className={endpointLegendClass}>
                  基本信息与归属
                </FieldLegend>
                <AppField name="name" label="端点名称" rules={[{ required: true }]}>
                  <Input placeholder="例如：FRA 公共入口" />
                </AppField>
                <div className="grid gap-4 sm:grid-cols-2">
                  <AppField
                    name="endpointHostId"
                    label="所属服务器"
                    rules={[{ required: true, message: "请先选择服务器" }]}
                    trigger="onValueChange"
                  >
                    <ChoiceSelect
                      placeholder="选择服务器"
                      options={[
                        ...(inventory?.hosts || []).map((h) => ({
                          value: h.id,
                          label: h.name,
                          "aria-label": h.name,
                          description: h.address,
                        })),
                        ...(currentEndpointInstance &&
                        !inventory?.hosts.some(
                          (h) => h.id === currentEndpointInstance.hostId,
                        )
                          ? [
                              {
                                value: currentEndpointInstance.hostId,
                                label: `服务器已移除（${currentEndpointInstance.hostId}）`,
                                "aria-label": `服务器已移除（${currentEndpointInstance.hostId}）`,
                                disabled: true,
                              },
                            ]
                          : []),
                      ]}
                      onValueChange={() => {
                        form.setFieldValue("instanceId", undefined);
                        if (displayEntity?.endpointCopy) {
                          form.setFieldValue("listenInterface", undefined);
                          const listenIP = form.getFieldValue(["connection", "host"]);
                          if (listenIP && !["0.0.0.0", "::", "127.0.0.1", "::1"].includes(listenIP)) {
                            form.setFieldValue(["connection", "host"], "");
                          }
                        }
                      }}
                    />
                  </AppField>
                  <AppField
                    name="instanceId"
                    label="所属核心"
                    rules={[{ required: true, message: "请选择这台服务器上的核心" }]}
                    trigger="onValueChange"
                  >
                    <ChoiceSelect
                      disabled={!endpointHostId || !endpointInstances.length}
                      placeholder={endpointHostId ? "选择核心" : "请先选择服务器"}
                      options={[
                        ...endpointInstances.map((i) => {
                          const label = endpointInstances.filter(
                            (other) => coreName(other) === coreName(i),
                          ).length > 1
                            ? `${coreName(i)}（${i.id}）`
                            : coreName(i);
                          return {
                            value: i.id,
                            label,
                            "aria-label": label,
                            description: `${coreFamilyLabel(i.adapterId)} ${i.version}`,
                          };
                        }),
                        ...(currentEndpoint &&
                        !currentEndpointInstance &&
                        endpointInstanceId === currentEndpoint.instanceId
                          ? [
                              {
                                value: currentEndpoint.instanceId,
                                label: `核心已移除（${currentEndpoint.instanceId}）`,
                                "aria-label": `核心已移除（${currentEndpoint.instanceId}）`,
                                disabled: true,
                              },
                            ]
                          : []),
                      ]}
                    />
                  </AppField>
                </div>
                {currentEndpoint && !currentEndpointInstance && (
                  <Notice
                    tone="warning"
                    title="原核心已移除，请重新选择服务器和核心。"
                  />
                )}
                {endpointHostId && !endpointInstances.length && (
                  <p className="muted text-sm text-muted-foreground">
                    这台服务器还没有核心，请先在服务器详情中添加核心。
                  </p>
                )}
                <AppField name="authentication" hidden>
                  <Input />
                </AppField>
                {!shadowTlsActive && currentEndpoint && supportedPrincipalProtocols.includes(endpointProtocol || "") && authentication !== "principals" && (
                  <ActionButton variant="outline" onClick={() => {
                    form.setFieldValue("authentication", "principals");
                    form.setFieldsValue({ connection: { uuid: undefined, flow: undefined, username: undefined, ...(["shadowsocks", "snell"].includes(endpointProtocol || "") ? {} : { password: undefined, method: undefined }) } });
                  }}>
                    改用独立用户凭据
                  </ActionButton>
                )}
              </FieldSet>
            </div>
            <ConnectionFields
              server
              sectioned={endpointSectioned}
              authentication={principalMode ? "principals" : shadowTlsActive ? undefined : authentication}
              principalProtocols={supportedPrincipalProtocols}
              allowUnchangedUnsupportedProtocol={
                allowUnchangedUnsupportedProtocol
              }
              targetVersion={selectedEndpointInstance?.version}
              targetCore={selectedEndpointInstance?.adapterId.replace(
                /^routeweaver\//,
                "",
              )}
              serverRealityField={<EndpointRealityFields allowMultipleSNI={selectedEndpointInstance?.adapterId === "routeweaver/managed-xray"} required={!currentEndpoint || !!currentEndpoint.realityServer || !currentEndpoint.connection.tls?.reality} />}
              serverCertificateField={
                usesDynamicCertProvider ? (
                  <p className="text-sm text-muted-foreground">
                    已启用动态证书提供方（在下方高级网络设置中管理），无需选择静态平台证书。
                  </p>
                ) : (
                  <AppField
                    name="certificateId"
                    label="平台证书"
                    trigger="onValueChange"
                    rules={[{
                      required: !currentEndpoint || !!currentEndpoint.certificateId ||
                        !currentEndpoint.connection.tls?.enabled || !!currentEndpoint.connection.tls.reality,
                      message: "请选择或上传平台证书",
                    }]}
                  >
                    <PlatformCertificatePicker onUseServerName={(name) => form.setFieldValue(["connection", "tls", "serverName"], name)} />
                  </AppField>
                )
              }
            />
            {(() => {
              const selectedHost = inventory?.hosts.find((h) => h.id === endpointHostId);
              const rawListenHost = values?.connection?.host as string | undefined;
              const rawListenPort = Number(values?.connection?.port) || 0;
              const defaultDialHost = defaultEndpointDialHost(rawListenHost, selectedHost?.address);
              const hasBuiltinDefault = endpointHasDefaultIngress(
                {
                  disableDefaultIngress: Boolean(values?.disableDefaultIngress),
                  connection: {
                    protocol: endpointProtocol || "vless",
                    host: rawListenHost || "0.0.0.0",
                    port: rawListenPort,
                  },
                },
                selectedHost?.address,
              );
              const allowEdge = endpointSupportsEdgeTLS(
                endpointProtocol,
                Boolean(values?.connection?.tls?.reality),
                Boolean(shadowTlsActive),
              );
              const allowHostHeader = endpointSupportsTransportHost(
                values?.connection?.transport?.type,
                values?.connection?.transport?.tcpHttpHeader,
              );
              const currentIngresses = (values?.ingresses as EndpointIngress[] | undefined) || [];
              const originTlsEnabled = Boolean(values?.connection?.tls?.enabled);
              return (
                <div className={endpointCardClass}>
                  <FieldSet aria-label="接入入口" className="min-w-0 space-y-4">
                    <FieldLegend variant={endpointSectioned ? "legend" : "label"} className={endpointLegendClass}>
                      接入入口（对外与中转）
                    </FieldLegend>
                    <p className="text-xs leading-relaxed text-muted-foreground">
                      {hasBuiltinDefault
                        ? `默认直连入口：${defaultDialHost || "跟随所属服务器连接地址"}${rawListenPort ? `:${rawListenPort}` : ""}。当此端点存在 CDN 边缘域名、多公网 IP 或内网中转专线时，可在下方添加多个命名入口供线路按（端点，入口）二元组精确选用。`
                        : values?.disableDefaultIngress
                          ? "已禁用默认直连入口；客户端与上游中转核心仅可通过下方自定义接入入口连接此端点。"
                          : "当前监听绑定本地回环地址，已自动隐藏公网默认直连入口；请在下方添加反向代理或 CDN 接入入口。"}
                    </p>
                    <FormList name="ingresses">
                      {(fields, { add, remove }) => (
                        <div className="space-y-3">
                          {fields.map((field, index) => {
                            const item = currentIngresses[index] || { id: "" };
                            const isEdge = allowEdge && item.tlsMode === "edge";
                            const canOverrideSni = isEdge || originTlsEnabled || Boolean(shadowTlsActive);
                            return (
                              <div key={field.key} className="space-y-3 rounded-lg border bg-muted/20 p-3.5">
                                <AppField name={[field.name, "id"]} hidden>
                                  <Input />
                                </AppField>
                                <div className="flex items-center justify-between gap-2">
                                  <span className="text-xs font-medium text-foreground">
                                    自定义接入入口 #{index + 1}
                                  </span>
                                  <ActionButton
                                    type="button"
                                    variant="ghost"
                                    size="sm"
                                    onClick={() => {
                                      remove(field.name);
                                      if (fields.length <= 1) {
                                        form.setFieldValue("disableDefaultIngress", false);
                                      }
                                    }}
                                  >
                                    移除入口
                                  </ActionButton>
                                </div>
                                <div className="grid min-w-0 gap-3 sm:grid-cols-2">
                                  <AppField name={[field.name, "name"]} label="入口名称">
                                    <Input placeholder="例如 Cloudflare CDN / IPv6 直连" />
                                  </AppField>
                                  <AppField name={[field.name, "host"]} label="连接地址（域名或 IP）">
                                    <Input placeholder={defaultDialHost ? `留空跟随 ${defaultDialHost}` : "留空跟随服务器地址"} />
                                  </AppField>
                                  <AppField
                                    name={[field.name, "port"]}
                                    label="连接端口"
                                    trigger="onValueChange"
                                    rules={[{ type: "integer", min: 1, max: 65535, message: "请输入 1–65535 的端口" }]}
                                  >
                                    <NumericInput
                                      min={1}
                                      max={65535}
                                      precision={0}
                                      placeholder={rawListenPort ? `留空跟随 ${rawListenPort}` : "留空跟随监听端口"}
                                    />
                                  </AppField>
                                  {allowEdge && (
                                    <AppField name={[field.name, "tlsMode"]} label="外层 TLS 模式" trigger="onValueChange">
                                      <ChoiceSelect
                                        searchable={false}
                                        placeholder="跟随监听端点 TLS 配置"
                                        options={[
                                          { value: "inherit", label: "跟随监听端点 TLS 配置" },
                                          { value: "edge", label: "边缘反代 / CDN 终结外层 TLS" },
                                        ]}
                                      />
                                    </AppField>
                                  )}
                                  {canOverrideSni && (
                                    <AppField name={[field.name, "serverName"]} label="客户端 SNI 覆写（可选）">
                                      <Input placeholder="留空默认跟随连接域名或端点 SNI" />
                                    </AppField>
                                  )}
                                  {allowHostHeader && (
                                    <AppField name={[field.name, "transportHost"]} label="传输层 Host 头覆写（可选）">
                                      <Input placeholder="留空保持端点默认 Host" />
                                    </AppField>
                                  )}
                                </div>
                              </div>
                            );
                          })}
                          <ActionButton
                            type="button"
                            variant="outline"
                            onClick={() => add({ id: newID("ing"), tlsMode: "inherit" })}
                          >
                            添加接入入口
                          </ActionButton>
                        </div>
                      )}
                    </FormList>
                    {currentIngresses.length > 0 && (
                      <AppField
                        name="disableDefaultIngress"
                        label="禁用默认直连入口（仅允许通过上方自定义入口接入）"
                        valuePropName="checked"
                        trigger="onCheckedChange"
                      >
                        <Switch />
                      </AppField>
                    )}
                  </FieldSet>
                </div>
              );
            })()}
            {shadowTlsAvailable && (
              <div className={endpointCardClass}>
                <FieldSet aria-label="ShadowTLS" className="min-w-0">
                  <FieldLegend variant={endpointSectioned ? "legend" : "label"} className={endpointLegendClass}>ShadowTLS</FieldLegend>
                  <AppField name="shadowTlsEnabled" label="启用 ShadowTLS" valuePropName="checked" trigger="onCheckedChange">
                    <Switch onCheckedChange={checked => {
                      if (checked && !form.getFieldValue("shadowTls")) {
                        form.setFieldValue("shadowTls", { version: 3, handshakePort: 443, strict: true });
                        form.setFieldValue("shadowTlsUsePrincipals", authentication === "principals");
                      }
                    }} />
                  </AppField>
                  {shadowTlsActive && (
                    <div className="grid gap-4 sm:grid-cols-2">
                      <AppField name="shadowTlsUsePrincipals" label="独立用户凭据" valuePropName="checked" trigger="onCheckedChange"
                        description="使用 Shadowsocks 2022 为每位用户签发密钥">
                        <Switch disabled={currentEndpoint?.authentication === "principals"} />
                      </AppField>
                      <AppField name={["shadowTls", "version"]} label="ShadowTLS 版本" trigger="onValueChange" rules={[{ required: true }]}>
                        <ChoiceSelect searchable={false} options={[1, 2, 3].map(value => ({ value, label: `v${value}` }))} />
                      </AppField>
                      {shadowTlsVersion !== 1 && (
                        <AppField name={["shadowTls", "password"]} label="ShadowTLS 端点密钥" rules={[{ required: true, message: "填写端点密钥" }]}>
                          <PasswordInput autoComplete="new-password" />
                        </AppField>
                      )}
                      {shadowTlsVersion === 3 && (
                        <AppField name={["shadowTls", "wildcardSni"]} label="按客户端 SNI 选择握手目标" trigger="onValueChange"
                          description="优先匹配下方配置的固定 SNI 目标；未命中时直接向客户端发来的域名（443 端口）发起伪装握手">
                          <ChoiceSelect searchable={false} placeholder="关闭" options={[
                            { value: "off", label: "关闭" },
                            { value: "authed", label: "仅已验证的连接" },
                            { value: "all", label: "所有连接" },
                          ]} />
                        </AppField>
                      )}
                      <AppField name={["shadowTls", "handshakeHost"]} label="握手目标地址"
                        rules={[{ required: !optionalHandshake, whitespace: true, message: "填写握手目标地址" }]}>
                        <Input placeholder="example.com" />
                      </AppField>
                      <AppField name={["shadowTls", "handshakePort"]} label="握手目标端口" trigger="onValueChange"
                        rules={optionalHandshake && !hasDefaultHandshake ? [] : [{ required: true, type: "integer", min: 1, max: 65535, message: "输入 1–65535 的端口" }]}>
                        <NumericInput min={1} max={65535} precision={0} />
                      </AppField>
                      <AppField name={["shadowTls", "serverName"]} label="ShadowTLS 服务器名称（SNI）"
                        rules={[{ required: !!shadowTlsUsePrincipals && optionalHandshake && !hasDefaultHandshake, whitespace: true }]}>
                        <Input placeholder="默认使用握手目标地址" />
                      </AppField>
                      {shadowTlsVersion !== 1 && (
                        <FormList name={["shadowTls", "handshakeTargets"]}>
                          {(targets, { add, remove }) => (
                            <div className="space-y-3 sm:col-span-2">
                              {targets.map(target => (
                                <div key={target.key} className="grid gap-3 rounded-lg border p-3 sm:grid-cols-3">
                                  <AppField name={[target.name, "serverName"]} label="匹配的 SNI" rules={[{ required: true, whitespace: true }]}>
                                    <Input placeholder="cover.example" />
                                  </AppField>
                                  <AppField name={[target.name, "host"]} label="目标主机" rules={[{ required: true, whitespace: true }]}>
                                    <Input placeholder="example.com" />
                                  </AppField>
                                  <AppField name={[target.name, "port"]} label="目标端口" trigger="onValueChange"
                                    rules={[{ required: true, type: "integer", min: 1, max: 65535 }]}>
                                    <NumericInput min={1} max={65535} precision={0} />
                                  </AppField>
                                  <ActionButton type="button" variant="outline" className="w-fit" onClick={() => remove(target.name)}>
                                    移除握手目标
                                  </ActionButton>
                                </div>
                              ))}
                              <ActionButton type="button" variant="outline" onClick={() => add({ port: 443 })}>
                                添加 SNI 握手目标
                              </ActionButton>
                            </div>
                          )}
                        </FormList>
                      )}
                      {shadowTlsVersion === 3 && (
                        <AppField name={["shadowTls", "strict"]} label="严格模式" valuePropName="checked" trigger="onCheckedChange">
                          <Switch />
                        </AppField>
                      )}
                    </div>
                  )}
                </FieldSet>
              </div>
            )}
            {endpointProtocol === "anytls" && (
              <div className={endpointCardClass}>
                <FieldSet aria-label="AnyTLS 监听" className="min-w-0">
                  <FieldLegend variant={endpointSectioned ? "legend" : "label"} className={endpointLegendClass}>AnyTLS 填充</FieldLegend>
                  <AppField name="anytlsPaddingScheme" label="填充方案" description="每行一条规则"
                    getValueProps={(value) => ({ value: Array.isArray(value) ? value.join("\n") : "" })}
                    getValueFromEvent={(event) => event.target.value.split(/\r?\n/)}>
                    <Textarea className="font-mono" rows={4} placeholder={"stop=2\n0=30-30\n1=100-400"} />
                  </AppField>
                </FieldSet>
              </div>
            )}
            {endpointProtocol === "hysteria2" && (
              <div className={endpointCardClass}>
                <FieldSet aria-label="Hysteria2 监听" className="min-w-0">
                  <FieldLegend variant={endpointSectioned ? "legend" : "label"} className={endpointLegendClass}>Hysteria2 监听与拥塞控制</FieldLegend>
                  <div className="grid min-w-0 gap-4 sm:grid-cols-2">
                    <AppField name={["hysteria2", "ignoreClientBandwidth"]} label="忽略客户端带宽设置"
                      valuePropName="checked" trigger="onCheckedChange">
                      <Switch />
                    </AppField>
                    <AppField name={["hysteria2", "brutalDebug"]} label="Brutal 调试日志"
                      valuePropName="checked" trigger="onCheckedChange">
                      <Switch />
                    </AppField>
                    <AppField name={["hysteria2", "bbrProfile"]} label="BBR 配置" trigger="onValueChange">
                      <ChoiceSelect clearable placeholder="核心默认" options={[
                        { value: "standard", label: "标准" },
                        { value: "conservative", label: "保守" },
                        { value: "aggressive", label: "积极" },
                      ]} />
                    </AppField>
                    <AppField name={["hysteria2", "masquerade", "type"]} label="伪装响应（Masquerade）" trigger="onValueChange">
                      <ChoiceSelect clearable searchable={false} placeholder="关闭" options={[
                        { value: "file", label: "静态文件目录（file）" },
                        { value: "proxy", label: "反向代理（proxy）" },
                        { value: "string", label: "自定义 HTTP 响应（string）" },
                      ]} />
                    </AppField>
                  </div>
                  {values?.hysteria2?.masquerade?.type === "file" && (
                    <AppField name={["hysteria2", "masquerade", "directory"]} label="伪装静态文件目录"
                      rules={[{ required: true, whitespace: true, message: "请填写静态文件目录路径" }]}>
                      <Input placeholder="/var/www/html" />
                    </AppField>
                  )}
                  {values?.hysteria2?.masquerade?.type === "proxy" && (
                    <div className="grid min-w-0 gap-4 sm:grid-cols-2">
                      <AppField name={["hysteria2", "masquerade", "url"]} label="反向代理目标 URL"
                        rules={[{ required: true, whitespace: true, message: "请填写 HTTP 或 HTTPS 目标 URL" }]}>
                        <Input placeholder="https://example.com" />
                      </AppField>
                      <AppField name={["hysteria2", "masquerade", "rewriteHost"]} label="改写请求 Host 头"
                        valuePropName="checked" trigger="onCheckedChange">
                        <Switch />
                      </AppField>
                    </div>
                  )}
                  {values?.hysteria2?.masquerade?.type === "string" && (
                    <div className="space-y-3 rounded-lg border bg-muted/20 p-3.5">
                      <div className="grid min-w-0 gap-4 sm:grid-cols-2">
                        <AppField name={["hysteria2", "masquerade", "statusCode"]} label="HTTP 状态码" trigger="onValueChange"
                          rules={[{ type: "integer", min: 100, max: 599, message: "请输入 100–599 的状态码" }]}>
                          <NumericInput min={100} max={599} precision={0} placeholder="200" />
                        </AppField>
                      </div>
                      <AppField name={["hysteria2", "masquerade", "content"]} label="响应正文">
                        <Textarea rows={3} placeholder="Hello" />
                      </AppField>
                      <div className="space-y-2">
                        <p className="text-xs font-medium text-foreground">自定义响应头</p>
                        <FormList name={["hysteria2", "masquerade", "headerRows"]}>
                          {(rows, { add, remove }) => (
                            <div className="space-y-2">
                              {rows.map(row => (
                                <div key={row.key} className="grid min-w-0 gap-2 sm:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] sm:items-end">
                                  <AppField name={[row.name, "name"]} label="响应头名称"
                                    rules={[{ required: true, whitespace: true, message: "填写响应头名称" }]}>
                                    <Input placeholder="Content-Type" />
                                  </AppField>
                                  <AppField name={[row.name, "value"]} label="响应头值">
                                    <Input placeholder="text/plain" />
                                  </AppField>
                                  <ActionButton type="button" variant="outline" onClick={() => remove(row.name)}>移除</ActionButton>
                                </div>
                              ))}
                              {rows.length < 32 && (
                                <ActionButton type="button" variant="outline" onClick={() => add({ name: "", value: "" })}>
                                  添加伪装响应头
                                </ActionButton>
                              )}
                            </div>
                          )}
                        </FormList>
                      </div>
                    </div>
                  )}
                  <Accordion type="single" collapsible className="mt-2 rounded-lg border px-3">
                    <AccordionItem value="hysteria2-realm" className="border-0">
                      <AccordionTrigger className="py-3">Realm 联动（可选）</AccordionTrigger>
                      <AccordionContent forceMount className="space-y-4 pb-3 data-[state=closed]:hidden">
                        <div className="grid min-w-0 gap-4 sm:grid-cols-2">
                          <AppField name={["hysteria2", "realm", "serverUrl"]} label="Realm 服务 URL"
                            rules={[{ validator: (_, value?: string) => {
                              const r = values?.hysteria2?.realm;
                              const anyOther = !!(r?.token || r?.realmId || r?.stunServers?.some?.((s: string) => s?.trim()) || r?.ipVersion || r?.httpClient || r?.portMapping?.enabled || r?.stunDomainResolver?.server);
                              if (!value?.trim() && !anyOther) return Promise.resolve();
                              return /^https?:\/\/[^/\s]+/i.test(value?.trim() || "") ? Promise.resolve() : Promise.reject(new Error("请填写有效的 HTTP 或 HTTPS URL"));
                            } }]}>
                            <Input placeholder="https://realm.example" />
                          </AppField>
                          <AppField name={["hysteria2", "realm", "token"]} label="Realm 密钥（Token）">
                            <PasswordInput autoComplete="new-password" />
                          </AppField>
                          <AppField name={["hysteria2", "realm", "realmId"]} label="Realm ID">
                            <Input placeholder="可选" />
                          </AppField>
                          <AppField name={["hysteria2", "realm", "ipVersion"]} label="IP 版本限制" trigger="onValueChange">
                            <ChoiceSelect searchable={false} placeholder="自动" options={[
                              { value: 0, label: "自动" },
                              { value: 4, label: "IPv4" },
                              { value: 6, label: "IPv6" },
                            ]} />
                          </AppField>
                          <AppField name={["hysteria2", "realm", "httpClient"]} label="HTTP 客户端标签">
                            <Input placeholder="可选" />
                          </AppField>
                          <AppField name={["hysteria2", "realm", "stunServers"]} label="STUN 服务器" description="每行一个主机:端口"
                            className="sm:col-span-2"
                            getValueProps={value => ({ value: Array.isArray(value) ? value.join("\n") : "" })}
                            getValueFromEvent={event => event.target.value.split(/\r?\n/)}>
                            <Textarea rows={2} placeholder="stun.example:3478" />
                          </AppField>
                          <AppField name={["hysteria2", "realm", "portMapping", "enabled"]} label="启用端口映射" className="sm:col-span-2"
                            valuePropName="checked" trigger="onCheckedChange">
                            <Switch />
                          </AppField>
                          {values?.hysteria2?.realm?.portMapping?.enabled && (
                            <>
                              <AppField name={["hysteria2", "realm", "portMapping", "timeout"]} label="端口映射超时">
                                <Input placeholder="10s" />
                              </AppField>
                              <AppField name={["hysteria2", "realm", "portMapping", "lifetime"]} label="端口映射有效期">
                                <Input placeholder="10m" />
                              </AppField>
                            </>
                          )}
                        </div>
                        <div className="space-y-3 rounded-lg border bg-muted/20 p-3">
                          <h4 className="text-xs font-semibold text-foreground">STUN 域名解析器（可选）</h4>
                          <div className="grid min-w-0 gap-4 sm:grid-cols-2">
                            <AppField name={["hysteria2", "realm", "stunDomainResolver", "server"]} label="DNS 服务器标签">
                              <Input placeholder="留空使用默认" />
                            </AppField>
                            <AppField name={["hysteria2", "realm", "stunDomainResolver", "strategy"]} label="解析策略" trigger="onValueChange">
                              <ChoiceSelect clearable placeholder="核心默认" options={[
                                { value: "as_is", label: "保留解析顺序" },
                                { value: "prefer_ipv4", label: "优先 IPv4" },
                                { value: "prefer_ipv6", label: "优先 IPv6" },
                                { value: "ipv4_only", label: "仅 IPv4" },
                                { value: "ipv6_only", label: "仅 IPv6" },
                              ]} />
                            </AppField>
                            <AppField name={["hysteria2", "realm", "stunDomainResolver", "timeout"]} label="解析超时">
                              <Input placeholder="5s" />
                            </AppField>
                            <AppField name={["hysteria2", "realm", "stunDomainResolver", "clientSubnet"]} label="EDNS 客户端子网">
                              <Input placeholder="192.0.2.0/24" />
                            </AppField>
                            <AppField name={["hysteria2", "realm", "stunDomainResolver", "rewriteTtl"]} label="覆写 TTL（秒）" trigger="onValueChange"
                              rules={[{ type: "integer", min: 0, max: 4294967295 }]}>
                              <NumericInput min={0} max={4294967295} precision={0} placeholder="核心默认" />
                            </AppField>
                            <AppField name={["hysteria2", "realm", "stunDomainResolver", "disableCache"]} label="禁用解析缓存"
                              valuePropName="checked" trigger="onCheckedChange">
                              <Switch />
                            </AppField>
                          </div>
                        </div>
                      </AccordionContent>
                    </AccordionItem>
                  </Accordion>
                </FieldSet>
              </div>
            )}
            {endpointProtocol === "hysteria" && (
              <div className={endpointCardClass}>
                <FieldSet aria-label="Hysteria v1 监听" className="min-w-0">
                  <FieldLegend variant={endpointSectioned ? "legend" : "label"} className={endpointLegendClass}>连接与 QUIC 参数</FieldLegend>
                  <div className="grid min-w-0 gap-4 sm:grid-cols-2">
                    {(["idleTimeoutSeconds", "keepAlivePeriodSeconds"] as const).map((key) => (
                      <AppField key={key} name={["hysteria", key]} label={key === "idleTimeoutSeconds" ? "空闲超时（秒）" : "心跳间隔（秒）"}
                        rules={[{validator: (_, value) => value == null || value === "" || /^\d+$/.test(String(value)) && Number(value) <= 86400 ? Promise.resolve() : Promise.reject(new Error("填写 0–86400 的整数"))}]}>
                        <Input inputMode="numeric" />
                      </AppField>
                    ))}
                    {(["streamReceiveWindow", "connectionReceiveWindow"] as const).map((key) => (
                      <AppField key={key} name={["hysteria", key]} label={key === "streamReceiveWindow" ? "单流接收窗口（字节）" : "连接接收窗口（字节）"}
                        rules={[{validator: (_, value) => value == null || value === "" || /^\d+$/.test(String(value)) && Number(value) <= 1073741824 ? Promise.resolve() : Promise.reject(new Error("填写 0–1073741824 的整数"))}]}>
                        <Input inputMode="numeric" />
                      </AppField>
                    ))}
                    <AppField name={["hysteria", "maxConcurrentStreams"]} label="最大并发流数"
                      rules={[{validator: (_, value) => value == null || value === "" || /^\d+$/.test(String(value)) && Number(value) <= 65535 ? Promise.resolve() : Promise.reject(new Error("填写 0–65535 的整数"))}]}>
                      <Input inputMode="numeric" />
                    </AppField>
                    <AppField name={["hysteria", "initialPacketSize"]} label="QUIC 初始包长（字节）"
                      rules={[{validator: (_, value) => value == null || value === "" || /^\d+$/.test(String(value)) && Number(value) >= 1200 && Number(value) <= 1452 ? Promise.resolve() : Promise.reject(new Error("填写 1200–1452 的整数"))}]}>
                      <Input inputMode="numeric" />
                    </AppField>
                    <AppField name={["hysteria", "disablePathMtuDiscovery"]} label="关闭路径 MTU 探测" valuePropName="checked" trigger="onCheckedChange"><Switch /></AppField>
                  </div>
                </FieldSet>
              </div>
            )}
            {endpointProtocol === "tuic" && (
              <div className={endpointCardClass}>
                <FieldSet aria-label="TUIC 监听" className="min-w-0">
                  <FieldLegend variant={endpointSectioned ? "legend" : "label"} className={endpointLegendClass}>TUIC 监听</FieldLegend>
                  <div className="grid min-w-0 gap-4 sm:grid-cols-2">
                    <AppField name={["tuic", "authTimeout"]} label="认证超时">
                      <Input placeholder="3s" />
                    </AppField>
                    <AppField name={["tuic", "heartbeat"]} label="心跳间隔">
                      <Input placeholder="10s" />
                    </AppField>
                    <AppField name={["tuic", "initialPacketSize"]} label="QUIC 初始包长（字节）"
                      rules={[{validator: (_, value) => value == null || value === "" ||
                        (/^\d+$/.test(String(value)) && Number(value) >= 1200 && Number(value) <= 1452)
                        ? Promise.resolve() : Promise.reject(new Error("填写 1200–1452 的整数"))}]}>
                      <Input inputMode="numeric" placeholder="核心默认" />
                    </AppField>
                  </div>
                  <AppField name={["tuic", "zeroRttHandshake"]} label="允许 0-RTT 握手"
                    description="允许在握手完成前携带首包数据以降低连接延迟，但首包请求不具备抗重放保护"
                    valuePropName="checked" trigger="onCheckedChange">
                    <Switch />
                  </AppField>
                  <AppField name={["tuic", "disablePathMtuDiscovery"]} label="关闭 QUIC 路径 MTU 探测"
                    valuePropName="checked" trigger="onCheckedChange">
                    <Switch />
                  </AppField>
                </FieldSet>
              </div>
            )}
            <ListenerNetworkFields sectioned={endpointSectioned} adapter={selectedEndpointInstance?.adapterId} protocol={endpointProtocol} version={selectedEndpointInstance?.version} tcpOnly={!!shadowTlsActive} listenerId={displayEntity?.kind === "managed-endpoints" ? displayEntity.id : undefined} instanceId={selectedEndpointInstance?.id} listeners={inventory?.endpoints} />
          </>
        )}
        {displayEntity?.kind === "hosts" && !displayEntity.value && (
          <p className="rounded-lg border bg-muted/40 p-3 text-sm text-muted-foreground">
            将服务器信息保存到控制平面；服务器连接与配置需另行操作。
          </p>
        )}
      </AppForm>
  );

  if (mode === "inline") {
    if (!entity) return null;
    return (
      <section
        role="region"
        aria-label={editorTitle}
        className={
          multiCardSurface
            ? "max-w-4xl space-y-5"
            : "max-w-4xl space-y-5 rounded-lg border bg-card p-5 sm:p-6"
        }
      >
        <div className="space-y-5">{editorForm}</div>
        <div
          className={
            multiCardSurface
              ? "rounded-lg border bg-card px-5 py-3.5"
              : "border-t pt-4"
          }
        >
          {editorFooter}
        </div>
      </section>
    );
  }

  if (mode === "page") {
    return (
      <TaskPage
        bodySurface={multiCardSurface ? "plain" : "card"}
        bodyProps={{ className: "space-y-5" }}
        title={editorTitle}
        open={!!entity}
        onClosed={() => {
          if (!owner.current && presentation.current === displayEntity) {
            presentation.current = null;
            existingEndpointSnapshot.current = null;
            form.resetFields();
            onClosed?.();
          }
        }}
        pending={mutation.isPending || impact.isPending}
        footer={editorFooter}
        onOpenChange={(next) => {
          if (!next) close();
        }}
        size="lg"
        contentProps={{
          onFocusCapture: revealFocusedPolicyModalControl,
          inert: !entity,
        }}
      >
        {editorForm}
      </TaskPage>
    );
  }

  return (
    <TaskDialog
      bodyProps={{ className: "space-y-5" }}
      title={editorTitle}
      open={!!entity}
      onClosed={() => {
        if (!owner.current && presentation.current === displayEntity) {
          presentation.current = null;
          existingEndpointSnapshot.current = null;
          form.resetFields();
          onClosed?.();
        }
      }}
      pending={mutation.isPending || impact.isPending}
      footer={editorFooter}
      onOpenChange={(next) => {
        if (!next) close();
      }}
      size={displayEntity?.kind === "managed-endpoints" ? "xl" : "md"}
      scrollMode={displayEntity?.kind === "managed-endpoints" ? "auto" : "body"}
      contentProps={{
        onFocusCapture: revealFocusedPolicyModalControl,
        inert: !entity,
      }}
    >
      {editorForm}
    </TaskDialog>
  );
}
