import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import type { ManagedEndpoint } from "./types";

export type ConnectorDialOptions = {
  tcp?: ManagedEndpoint["tcp"];
  sourceAddress?: string;
  bindInterface?: string;
  connectTimeoutSeconds?: number;
  udpFragment?: boolean;
  tcpMultiPath?: boolean;
};

export function ConnectorDialOptionsFields({ value, onChange, showTcpMultiPath = true }: {
  value: ConnectorDialOptions;
  onChange: (value: ConnectorDialOptions) => void;
  showTcpMultiPath?: boolean;
}) {
  const patch = (change: Partial<ConnectorDialOptions>) => onChange({ ...value, ...change });
  const patchTCP = (change: Partial<NonNullable<ConnectorDialOptions["tcp"]>>) =>
    patch({ tcp: { ...value.tcp, ...change } });
  return <div className="rounded-lg border bg-muted/20 p-4">
  <FieldSet className="min-w-0 gap-3">
    <FieldLegend variant="label" className="mb-0 font-medium">拨号与网络</FieldLegend>
    <div className="grid gap-3 sm:grid-cols-2">
      <label className="grid gap-2 text-sm">绑定网卡<Input value={value.bindInterface || ""} placeholder="系统默认" onChange={event => patch({ bindInterface: event.target.value || undefined })} /></label>
      <label className="grid gap-2 text-sm">来源地址<Input value={value.sourceAddress || ""} placeholder="系统选择" onChange={event => patch({ sourceAddress: event.target.value || undefined })} /></label>
      <label className="grid gap-2 text-sm">连接超时（秒）<Input type="number" min={0} max={2147483647} value={value.connectTimeoutSeconds ?? ""} onChange={event => patch({ connectTimeoutSeconds: event.target.value === "" ? undefined : Number(event.target.value) })} /></label>
      <label className="grid gap-2 text-sm">TCP Fast Open<ChoiceSelect value={value.tcp?.fastOpen == null ? "" : String(value.tcp.fastOpen)} clearable placeholder="核心默认" options={[{ value: "true", label: "启用" }, { value: "false", label: "关闭" }]} onValueChange={next => patchTCP({ fastOpen: next == null ? undefined : next === "true" })} /></label>
      <label className="grid gap-2 text-sm">TCP Keepalive 空闲时间（秒）<Input type="number" min={0} max={2147483647} value={value.tcp?.keepAliveIdleSeconds ?? ""} onChange={event => patchTCP({ keepAliveIdleSeconds: event.target.value === "" ? undefined : Number(event.target.value) })} /></label>
      <label className="grid gap-2 text-sm">TCP Keepalive 探测间隔（秒）<Input type="number" min={0} max={2147483647} value={value.tcp?.keepAliveIntervalSeconds ?? ""} onChange={event => patchTCP({ keepAliveIntervalSeconds: event.target.value === "" ? undefined : Number(event.target.value) })} /></label>
    </div>
    <label className="flex items-center gap-3 text-sm"><Switch checked={!!value.tcp?.disableKeepAlive} onCheckedChange={disableKeepAlive => patchTCP({ disableKeepAlive })} />关闭 TCP Keepalive</label>
    {showTcpMultiPath && <label className="flex items-center gap-3 text-sm"><Switch checked={!!value.tcpMultiPath} onCheckedChange={tcpMultiPath => patch({ tcpMultiPath })} />启用 Multipath TCP</label>}
    <label className="grid gap-2 text-sm">UDP 分片<ChoiceSelect value={value.udpFragment == null ? "" : String(value.udpFragment)} clearable placeholder="核心默认" options={[{ value: "true", label: "启用" }, { value: "false", label: "关闭" }]} onValueChange={next => patch({ udpFragment: next == null ? undefined : next === "true" })} /></label>
  </FieldSet>
  </div>;
}
