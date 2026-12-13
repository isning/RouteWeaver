import { useState } from "react";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { OperationalIntegerInput, operationalInteger } from "./OperationalIntegerInput";
import { post } from "./api";
import { ErrorNotice } from "./components";
import { newID } from "./model";
import type { Infrastructure, ManagedEndpoint, ServerDeployment } from "./types";
import { useMutation } from "@tanstack/react-query";

export function DeploymentCopyDialog({ source, hosts, onClose, onCopied }: {
  source: ServerDeployment;
  hosts: Infrastructure["hosts"];
  onClose: () => void;
  onCopied: (draft: ServerDeployment) => void;
}) {
  const [id] = useState(() => newID("deployment"));
  const [hostId, setHostId] = useState<string>();
  const sourceCore = source.ir.programs[0]?.instance;
  const sourceDNS = sourceCore?.dnsUpstream;
  const sourceNTP = sourceCore?.ntp;
  const [useSystemDNS, setUseSystemDNS] = useState(false);
  const [useSystemTime, setUseSystemTime] = useState(false);
  const [ntpAddress, setNTPAddress] = useState(sourceNTP?.server ?? "");
  const [ntpPort, setNTPPort] = useState(sourceNTP?.port ? String(sourceNTP.port) : "");
  const targetNTPPort = ntpPort ? operationalInteger(ntpPort, 1, 65535) : 0;
  const ntpUpstreamValid = useSystemTime || !sourceNTP?.server || (!!ntpAddress.trim() && targetNTPPort !== undefined);
  const [dnsUpstreamAddress, setDNSUpstreamAddress] = useState(sourceDNS?.address ?? "");
  const [dnsUpstreamPort, setDNSUpstreamPort] = useState(sourceDNS?.port ? String(sourceDNS.port) : "");
  const dnsResolverPort = dnsUpstreamPort ? operationalInteger(dnsUpstreamPort, 1, 65535) : 0;
  const dnsUpstreamValid = useSystemDNS || !sourceDNS?.address || (!!dnsUpstreamAddress.trim() && dnsResolverPort !== undefined);
  const [ports, setPorts] = useState<Record<string, string>>({});
  const [addresses, setAddresses] = useState<Record<string, string>>({});
  const [interfaces, setInterfaces] = useState<Record<string, string>>({});
  const listeners = source.ir.programs.map(program => program.listener);
  const portableListenIP = (ip: string) => ["0.0.0.0", "::", "::1"].includes(ip) || /^127(?:\.\d{1,3}){3}$/.test(ip);
  const copyListenIP = (listener: ManagedEndpoint) => {
    const original = listener.connection.host;
    return addresses[listener.id] ?? (hostId === sourceCore?.hostId || portableListenIP(original) ? original : "");
  };
  const addressesValid = listeners.every(listener => copyListenIP(listener).trim());
  const boundListeners = listeners.filter(listener => listener.listenInterface);
  const interfacesValid = boundListeners.every(listener => interfaces[listener.id]?.trim());
  const parsedPorts = listeners.map(listener => operationalInteger(ports[listener.id] || "", 1, 65535));
  const [upstreamEdits, setUpstreamEdits] = useState<Record<string, { host?: string; port?: string }>>({});
  const [dialBindings, setDialBindings] = useState<Record<string, { bindInterface?: string; sourceAddress?: string }>>({});
  const [reviewedUpstreams, setReviewedUpstreams] = useState(false);
  const [wireGuardEndpoints, setWireGuardEndpoints] = useState<Record<string, string>>({});
  const peerEndpointKey = (id: string, index: number) => JSON.stringify([id, index]);
  const peerEndpoint = (id: string, index: number, endpoint: string) =>
    (wireGuardEndpoints[peerEndpointKey(id, index)] ?? endpoint).trim();
  const copiedFallback = (listenerID: string, host: string, port: number) => {
    const matches = listeners.filter(listener =>
      listener.id !== listenerID && listener.connection.host === host &&
      listener.connection.port === port && host !== "0.0.0.0" && host !== "::" &&
      ["http", "socks", "mixed", "vless", "vmess", "trojan", "shadowsocks"].includes(listener.connection.protocol) &&
      !["quic", "mkcp"].includes(listener.connection.transport?.type ?? ""),
    );
    if (matches.length !== 1) return { host, port };
    const listener = matches[0];
    const newHost = copyListenIP(listener);
    return {
      host: newHost === "0.0.0.0" || newHost === "::" ? "" : newHost,
      port: ports[listener.id] ?? "",
    };
  };
  const upstreamGroups = source.ir.programs.map(program => ({
    listener: program.listener,
    egress: (program.egress || []).map((connection, index) => ({
      key: JSON.stringify([program.listener.id, "egress", index]), name: `出站 ${index + 1}`, connection, kind: "egress" as const,
    })),
    connectors: (program.connectors || []).map(connector => ({
      key: JSON.stringify([program.listener.id, "connector", connector.id]), name: connector.id, kind: "connector" as const,
      id: connector.id, connection: connector.connection, bindInterface: connector.bindInterface, sourceAddress: connector.sourceAddress, wireGuard: connector.wireGuard, tailscale: connector.tailscale,
    })),
    fallbacks: [
      ...(!program.listener.fallbackListenerId && (program.listener.fallbackHost || program.listener.fallbackPort) ? [{
        key: JSON.stringify([program.listener.id, "default-fallback"]), name: "默认回落", kind: "fallback" as const, isFallback: true,
        connection: copiedFallback(program.listener.id, program.listener.fallbackHost || "127.0.0.1", program.listener.fallbackPort || 0),
      }] : []),
      ...(program.listener.fallbacks || []).filter(fallback => !fallback.targetListenerId).map((fallback, index) => ({
        key: JSON.stringify([program.listener.id, "fallback", index]),
name: [`回落规则 ${index + 1}`, fallback.serverName, fallback.alpn, fallback.path].filter(Boolean).join("，"),
        kind: "fallback" as const, isFallback: true, connection: copiedFallback(program.listener.id, fallback.host || "127.0.0.1", fallback.port || 0),
      })),
    ],
    hasDefaultFallback: !program.listener.fallbackListenerId && !!(program.listener.fallbackHost || program.listener.fallbackPort),
  })).filter(group => group.egress.length || group.connectors.length || group.fallbacks.length);
  const itemHost = (item: { key: string; connection: { host: string } }) =>
    (upstreamEdits[item.key]?.host ?? item.connection.host).trim();
  const usesSocket = (item: { key: string; connection: { host: string }; isFallback?: boolean }) =>
    !!item.isFallback && (itemHost(item).startsWith("/") || itemHost(item).startsWith("@"));
  const upstreamValue = (item: { key: string; connection: { host: string; port: string | number }; isFallback?: boolean }) => ({
    host: itemHost(item),
    port: usesSocket(item) ? 0 : operationalInteger(upstreamEdits[item.key]?.port ?? item.connection.port, 1, 65535),
  });
  const upstreamsValid = upstreamGroups.every(group => [...group.egress, ...group.connectors, ...group.fallbacks].every(item => {
    if (item.kind === "connector" && item.wireGuard) {
      return item.wireGuard.peers.every((peer, index) => peerEndpoint(item.id, index, peer.endpoint));
    }
    if (item.kind === "connector" && item.tailscale) {
      return (!item.bindInterface || !!dialBindings[item.key]?.bindInterface?.trim()) &&
        (!item.sourceAddress || !!dialBindings[item.key]?.sourceAddress?.trim());
    }
    const value = upstreamValue(item);
    return value.host && value.port !== undefined &&
      (!("bindInterface" in item && item.bindInterface) || dialBindings[item.key]?.bindInterface?.trim()) &&
      (!("sourceAddress" in item && item.sourceAddress) || dialBindings[item.key]?.sourceAddress?.trim());
  }));
  const copy = useMutation({
    mutationFn: () => post<ServerDeployment>(`/server-deployments/${encodeURIComponent(source.id)}/copy`, {
      id, revisionToken: source.revisionToken,
      target: {
        hostId,
        listenerPorts: Object.fromEntries(listeners.map((listener, index) => [listener.id, parsedPorts[index]])),
        listenerAddresses: Object.fromEntries(Object.entries(addresses).map(([id, ip]) => [id, ip.trim()])),
        ...(boundListeners.length ? { listenerInterfaces: Object.fromEntries(boundListeners.map(listener => [listener.id, interfaces[listener.id].trim()])) } : {}),
        ...(useSystemDNS ? { useSystemDNS: true } : sourceDNS?.address ? { dnsUpstream: { host: dnsUpstreamAddress.trim(), port: dnsResolverPort } } : {}),
        ...(useSystemTime ? { useSystemTime: true } : sourceNTP?.server ? { ntpUpstream: { host: ntpAddress.trim(), port: targetNTPPort } } : {}),
        ...(upstreamGroups.length ? { upstreams: Object.fromEntries(upstreamGroups.map(group => [group.listener.id, {
          egress: group.egress.map(upstreamValue),
          connectors: Object.fromEntries(group.connectors.map(item => [item.id, item.wireGuard ? {
            wireGuardEndpoints: item.wireGuard.peers.map((peer, index) => peerEndpoint(item.id, index, peer.endpoint)),
          } : item.tailscale ? {
            ...(item.bindInterface ? { bindInterface: dialBindings[item.key]?.bindInterface?.trim() } : {}),
            ...(item.sourceAddress ? { sourceAddress: dialBindings[item.key]?.sourceAddress?.trim() } : {}),
          } : { ...upstreamValue(item),
            ...(item.bindInterface ? { bindInterface: dialBindings[item.key]?.bindInterface?.trim() } : {}),
            ...(item.sourceAddress ? { sourceAddress: dialBindings[item.key]?.sourceAddress?.trim() } : {}),
          }])),
          ...(group.hasDefaultFallback ? { defaultFallback: upstreamValue(group.fallbacks[0]) } : {}),
          ...(group.fallbacks.length ? { fallbacks: group.fallbacks.slice(group.hasDefaultFallback ? 1 : 0).map(upstreamValue) } : {}),
        }])) } : {}),
      },
    }),
    onSuccess: onCopied,
  });
  return (
    <TaskDialog open title={`复制「${source.name}」到新核心`} pending={copy.isPending}
      onOpenChange={open => { if (!open && !copy.isPending) onClose(); }}
      footer={<>
        <ActionButton variant="outline" disabled={copy.isPending} onClick={onClose}>取消</ActionButton>
        <ActionButton variant="default" pending={copy.isPending}
          disabled={!hostId || !dnsUpstreamValid || !ntpUpstreamValid || parsedPorts.some(port => port === undefined) || !addressesValid || !interfacesValid || !upstreamsValid || (upstreamGroups.length > 0 && !reviewedUpstreams)} onClick={() => copy.mutate()}>
          创建副本
        </ActionButton>
      </>}>
      <div className="grid gap-4">
        <ErrorNotice error={copy.error} />
        {source.ir.programs.some(program => program.principals?.length) && (
          <Notice tone="info">副本的用户入口需要重新授权和签发</Notice>
        )}
        <label className="grid gap-2 text-sm font-medium">
          目标服务器
          <ChoiceSelect aria-label="目标服务器" value={hostId} onValueChange={value => {
            setHostId(value);
            setAddresses(current => Object.fromEntries(Object.entries(current).filter(([, ip]) => portableListenIP(ip.trim()))));
            setInterfaces({});
            setDialBindings({});
            setWireGuardEndpoints({});
            setReviewedUpstreams(false);
          }} disabled={copy.isPending}
            options={hosts.map(host => ({ value: host.id, label: host.name, description: host.address }))} />
        </label>
        {sourceDNS?.address && (
          <fieldset className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_8rem]">
            <legend className="mb-2 text-sm font-medium">DNS 上游</legend>
            <label className="flex items-center gap-2 text-sm sm:col-span-2">
              <Checkbox checked={useSystemDNS} onCheckedChange={checked => setUseSystemDNS(checked === true)} disabled={copy.isPending} />
              使用目标服务器的系统 DNS
            </label>
            {useSystemDNS && sourceCore?.adapterId === "routeweaver/managed-xray" && (sourceCore.dnsClientSubnet || sourceCore.dnsCacheDisabled || sourceCore.dnsCacheRefresh?.enabled) && (
              <p className="text-xs text-muted-foreground sm:col-span-2">副本会清除自定义上游的 ECS 和缓存设置</p>
            )}
            {!useSystemDNS && (<>
              <label className="grid gap-2 text-sm">
                目标 DNS 上游 IP
                <Input value={dnsUpstreamAddress} disabled={copy.isPending}
                  onChange={event => setDNSUpstreamAddress(event.target.value)} />
              </label>
              <label className="grid gap-2 text-sm">
                目标 DNS 上游端口
                <Input inputMode="numeric" value={dnsUpstreamPort} disabled={copy.isPending}
                  aria-invalid={dnsResolverPort === undefined || undefined} placeholder="使用默认端口"
                  onChange={event => setDNSUpstreamPort(event.target.value)} />
              </label>
            </>)}
          </fieldset>
        )}
        {sourceNTP?.server && (
          <fieldset className="grid gap-2 sm:grid-cols-[minmax(0,1fr)_8rem]">
            <legend className="mb-2 text-sm font-medium">NTP 上游</legend>
            <label className="flex items-center gap-2 text-sm sm:col-span-2">
              <Checkbox checked={useSystemTime} onCheckedChange={checked => setUseSystemTime(checked === true)} disabled={copy.isPending} />
              使用目标服务器的系统时间
            </label>
            {!useSystemTime && (<>
              <label className="grid gap-2 text-sm">
                目标 NTP 上游地址
                <Input value={ntpAddress} disabled={copy.isPending}
                  onChange={event => setNTPAddress(event.target.value)} />
              </label>
              <label className="grid gap-2 text-sm">
                目标 NTP 上游端口
                <Input inputMode="numeric" value={ntpPort} disabled={copy.isPending}
                  aria-invalid={targetNTPPort === undefined || undefined} placeholder="使用默认端口"
                  onChange={event => setNTPPort(event.target.value)} />
              </label>
            </>)}
          </fieldset>
        )}
        {listeners.map(listener => (
          <fieldset key={listener.id} className="grid min-w-0 gap-2 sm:grid-cols-[minmax(0,1fr)_8rem]">
            <legend className="mb-2 text-sm font-medium">{listener.name}</legend>
            <label className="grid gap-2 text-sm">
              监听 IP
              <Input aria-label={`${listener.name}的监听 IP`} disabled={copy.isPending}
                value={copyListenIP(listener)}
                onChange={event => {
                  setAddresses(current => ({ ...current, [listener.id]: event.target.value }));
                  setReviewedUpstreams(false);
                }} />
            </label>
            <label className="grid gap-2 text-sm">
              新端口
              <OperationalIntegerInput aria-label={`${listener.name}的新端口`} min={1} max={65535}
                disabled={copy.isPending} placeholder={String(listener.connection.port)} value={ports[listener.id] || ""}
                onInputText={text => {
                  setPorts(current => ({ ...current, [listener.id]: text }));
                  setReviewedUpstreams(false);
                }} />
            </label>
            {listener.listenInterface && (
              <label className="grid gap-2 text-sm sm:col-span-2">
                目标网卡
                <Input aria-label={`${listener.name}的目标网卡`} disabled={copy.isPending}
                  placeholder={listener.listenInterface} value={interfaces[listener.id] ?? ""}
                  onChange={event => setInterfaces(current => ({ ...current, [listener.id]: event.target.value }))} />
              </label>
            )}
          </fieldset>
        ))}
        {upstreamGroups.map(group => (
          <div key={group.listener.id} className="grid gap-3">
            <h3 className="text-sm font-medium">{group.listener.name}的转发目标</h3>
            {[...group.egress, ...group.connectors, ...group.fallbacks].map(item => item.kind === "connector" && item.wireGuard ? (
              <fieldset key={item.key} className="grid min-w-0 gap-2">
                <legend className="mb-2 text-sm">WireGuard 连接器 {item.name}</legend>
                {item.wireGuard.peers.map((peer, index) => {
                  const key = peerEndpointKey(item.id, index);
                  return <label key={key} className="grid gap-2 text-sm">
                    Peer {index + 1} 对端地址
                    <Input aria-label={`${group.listener.name} ${item.name} Peer ${index + 1} 对端地址`}
                      disabled={copy.isPending} value={wireGuardEndpoints[key] ?? peer.endpoint}
                      onChange={event => {
                        const endpoint = event.target.value;
                        setWireGuardEndpoints(current => ({ ...current, [key]: endpoint }));
                        setReviewedUpstreams(false);
                      }} />
                  </label>;
                })}
              </fieldset>
            ) : item.kind === "connector" && item.tailscale ? (
              <fieldset key={item.key} className="grid min-w-0 gap-2">
                <legend className="mb-2 text-sm">Tailscale 连接器 {item.name}</legend>
                {!item.bindInterface && !item.sourceAddress && (
                  <p className="text-xs text-muted-foreground">使用 Tailscale 节点连接，无需修改目标地址和端口</p>
                )}
                {([
                  ["bindInterface", "目标拨号网卡"],
                  ["sourceAddress", "目标源 IP"],
                ] as const).map(([field, label]) => {
                  const original = field === "bindInterface" ? item.bindInterface : item.sourceAddress;
                  return typeof original === "string" && !!original && (
                    <label key={field} className="grid gap-2 text-sm">
                      {label}
                      <Input aria-label={`${group.listener.name} ${item.name} ${label}`} disabled={copy.isPending}
                        placeholder={original} value={dialBindings[item.key]?.[field] ?? ""}
                        onChange={event => {
                          const value = event.target.value;
                          setDialBindings(current => ({ ...current, [item.key]: { ...current[item.key], [field]: value } }));
                          setReviewedUpstreams(false);
                        }} />
                    </label>
                  );
                })}
              </fieldset>
            ) : (
              <fieldset key={item.key} className="grid min-w-0 gap-2 sm:grid-cols-[minmax(0,1fr)_8rem]">
                <legend className="mb-2 text-sm">{item.name}</legend>
                <label className="grid gap-2 text-sm">
                  地址
                  <Input aria-label={`${group.listener.name} ${item.name} 地址`} disabled={copy.isPending}
                    value={upstreamEdits[item.key]?.host ?? item.connection.host}
                    onChange={event => {
                      const host = event.target.value;
                      setUpstreamEdits(current => ({ ...current, [item.key]: { ...current[item.key], host } }));
                      setReviewedUpstreams(false);
                    }} />
                </label>
                {!usesSocket(item) && <label className="grid gap-2 text-sm">
                  端口
                  <OperationalIntegerInput aria-label={`${group.listener.name} ${item.name} 端口`} min={1} max={65535}
                    disabled={copy.isPending} value={upstreamEdits[item.key]?.port ?? item.connection.port}
                    onInputText={port => {
                      setUpstreamEdits(current => ({ ...current, [item.key]: { ...current[item.key], port } }));
                      setReviewedUpstreams(false);
                    }} />
                </label>}
                {([
                  ["bindInterface", "目标拨号网卡"],
                  ["sourceAddress", "目标源 IP"],
                ] as const).map(([field, label]) => {
                  const original = field === "bindInterface"
                    ? ("bindInterface" in item ? item.bindInterface : undefined)
                    : ("sourceAddress" in item ? item.sourceAddress : undefined);
                  return typeof original === "string" && !!original && (
                    <label key={field} className="grid gap-2 text-sm sm:col-span-2">
                      {label}
                      <Input aria-label={`${group.listener.name} ${item.name} ${label}`} disabled={copy.isPending}
                        placeholder={original} value={dialBindings[item.key]?.[field] ?? ""}
                        onChange={event => {
                          const value = event.target.value;
                          setDialBindings(current => ({ ...current, [item.key]: { ...current[item.key], [field]: value } }));
                          setReviewedUpstreams(false);
                        }} />
                    </label>
                  );
                })}
              </fieldset>
            ))}
          </div>
        ))}
        {upstreamGroups.length > 0 && <label className="flex items-center gap-2 text-sm">
          <Checkbox checked={reviewedUpstreams} onCheckedChange={value => setReviewedUpstreams(value === true)} disabled={copy.isPending} />
          {upstreamGroups.some(group => group.fallbacks.length) ? "已确认副本的转发目标" : "已确认副本的出站地址和端口"}
        </label>}

      </div>
    </TaskDialog>
  );
}

