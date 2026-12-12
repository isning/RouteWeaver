import { useRef, useState, type ReactNode } from "react";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import type { WireGuardOptions } from "./types";

export function WireGuardConnectorFields({ initial, formId, onChange, onSubmit, children, reservedMode }: {
  initial: WireGuardOptions;
  formId: string;
  onChange: () => void;
  children?: ReactNode;
  reservedMode?: "shared" | "peer";
  onSubmit: (options: WireGuardOptions) => void;
}) {
  const sequence = useRef(initial.peers.length);
  const [privateKey, setPrivateKey] = useState(initial.privateKey);
  const [addresses, setAddresses] = useState(initial.addresses.join(", "));
  const [mtu, setMTU] = useState(initial.mtu?.toString() ?? "");
  const [peers, setPeers] = useState(() => initial.peers.map((peer, id) => ({
    ...peer, id, allowedIPs: peer.allowedIPs.join(", "),
    keepalive: peer.persistentKeepaliveSeconds?.toString() ?? "",
    reservedInput: peer.reserved?.join(", ") ?? "",
  })));
  const [sharedReserved, setSharedReserved] = useState(initial.peers[0]?.reserved?.join(", ") ?? "");
  const split = (value: string) => value.split(/[\s,]+/).filter(Boolean);
  return <form id={formId} className="space-y-4" onChange={onChange} onSubmit={(event) => {
    event.preventDefault();
    onSubmit({
      privateKey: privateKey.trim(), addresses: split(addresses), mtu: mtu ? Number(mtu) : undefined,
      peers: peers.map(({ publicKey, preSharedKey, endpoint, allowedIPs, keepalive, reservedInput }) => {
        const reserved = reservedMode === "shared" ? sharedReserved : reservedInput;
        return {
          publicKey: publicKey.trim(), preSharedKey: preSharedKey?.trim() || undefined,
          endpoint: endpoint.trim(), allowedIPs: split(allowedIPs),
          persistentKeepaliveSeconds: keepalive ? Number(keepalive) : undefined,
          ...(reservedMode && reserved ? { reserved: split(reserved).map(Number) } : {}),
        };
      }),
    });
  }}>
    {children}
    <label className="grid gap-2 text-sm">私钥<Input type="password" autoComplete="off" value={privateKey} required onChange={event => setPrivateKey(event.target.value)} /></label>
    <div className="grid gap-3 sm:grid-cols-2">
      <label className="grid gap-2 text-sm">接口地址<Input value={addresses} required placeholder="10.64.0.2/32" onChange={event => setAddresses(event.target.value)} /></label>
      <label className="grid gap-2 text-sm">MTU<Input value={mtu} type="number" min={68} max={65535} onChange={event => setMTU(event.target.value)} /></label>
    </div>
    {reservedMode === "shared" && <label className="grid gap-2 text-sm">
      保留字节（所有 Peer）
      <Input value={sharedReserved} placeholder="0, 0, 0" pattern="[0-9]{1,3}( *, *[0-9]{1,3}){2}" onChange={event => setSharedReserved(event.target.value)} />
    </label>}
    {peers.map((peer, index) => {
      const patch = (value: Partial<typeof peer>) => setPeers(current => current.map(item => item.id === peer.id ? { ...item, ...value } : item));
      return <div key={peer.id} className="rounded-lg border bg-muted/20 p-4">
      <FieldSet className="min-w-0 gap-3">
        <FieldLegend variant="label" className="mb-0 font-medium">Peer {index + 1}</FieldLegend>
        <label className="grid gap-2 text-sm">公钥<Input value={peer.publicKey} required onChange={event => patch({ publicKey: event.target.value })} /></label>
        <label className="grid gap-2 text-sm">预共享密钥<Input type="password" autoComplete="off" value={peer.preSharedKey ?? ""} onChange={event => patch({ preSharedKey: event.target.value })} /></label>
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="grid gap-2 text-sm">对端地址<Input value={peer.endpoint} required placeholder="peer.example:51820" onChange={event => patch({ endpoint: event.target.value })} /></label>
          <label className="grid gap-2 text-sm">允许网段<Input value={peer.allowedIPs} required placeholder="10.65.0.0/24" onChange={event => patch({ allowedIPs: event.target.value })} /></label>
        </div>
        <label className="grid gap-2 text-sm">Keepalive（秒）<Input value={peer.keepalive} type="number" min={0} max={65535} onChange={event => patch({ keepalive: event.target.value })} /></label>
        {reservedMode === "peer" && <label className="grid gap-2 text-sm">
          保留字节
          <Input value={peer.reservedInput} placeholder="0, 0, 0" pattern="[0-9]{1,3}( *, *[0-9]{1,3}){2}" onChange={event => patch({ reservedInput: event.target.value })} />
        </label>}
        <div><ActionButton type="button" variant="outline" aria-label={`删除 Peer ${index + 1}`} onClick={() => { onChange(); setPeers(current => current.filter(item => item.id !== peer.id)); }}>删除 Peer</ActionButton></div>
      </FieldSet>
      </div>;
    })}
    <ActionButton type="button" variant="outline" onClick={() => {
      onChange();
      const id = sequence.current++;
      setPeers(current => [...current, { id, publicKey: "", endpoint: "", allowedIPs: "", keepalive: "", reservedInput: "" }]);
    }}>添加 Peer</ActionButton>
  </form>;
}
