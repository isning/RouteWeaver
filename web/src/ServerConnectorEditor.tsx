import { removeServerConnector } from "./server-connector-collection";
import { ActionButton } from "@/ui-patterns/actions";
import { Input } from "@/components/ui/input";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { Settings2, Trash2 } from "lucide-react";
import { connectorEditReason, connectorViaChoices, updateServerConnector, updateServerConnectorVia } from "./server-connector-editor";
import type { ServerProgram } from "./types";

const row = "grid min-w-0 gap-2 px-3 py-2.5 lg:grid-cols-[minmax(0,11rem)_minmax(0,1fr)_minmax(10rem,13rem)_4.5rem] lg:items-start lg:gap-3";

/** Controlled fields participate in the policy draft's existing review and discard flow. */
export function ServerConnectorEditor({ program, schemaVersion, label, onChange, onEditConnection, onRemove, disabled = false, include, footnote = true }: {
  program: ServerProgram;
  schemaVersion: string;
  label: string;
  onChange: (program: ServerProgram) => void;
  disabled?: boolean;
  onRemove?: (connectorId: string) => void;
  onEditConnection?: (connectorId: string, focusLabel: string) => void;
  /** Render a subset while keeping each connector's position-based label. */
  include?: (connectorId: string) => boolean;
  footnote?: boolean;
}) {
  if (!program.connectors?.length) return <p className="text-sm text-muted-foreground">
    {program.egress?.length ? "顺序出口请在完整 JSON 中编辑。" : "未添加上游代理"}
  </p>;
  return <div className="min-w-0 space-y-2">
    <div className="min-w-0 divide-y rounded-md border bg-card text-sm">
      <div aria-hidden="true" className={`${row} hidden bg-muted/40 py-2 text-xs font-medium text-muted-foreground lg:grid`}>
        <span>代理</span><span>地址</span><span>经由</span><span />
      </div>
      {program.connectors.map((connector, index) => {
        if (include && !include(connector.id)) return null;
        const reason = connectorEditReason(program, schemaVersion, connector.id);
        const prefix = `${label} 连接器 ${index + 1}`;
        const removalReason = onRemove ? removeServerConnector(program, schemaVersion, connector.id).error : undefined;
        const fields = { host: connector.connection?.host || "", port: String(connector.connection?.port ?? ""), via: connector.via || "" };
        // A temporarily incomplete address does not change topology choices.
        const options = [{ value: "", label: "直接连接" }, ...connectorViaChoices(program, connector.id)];
        const addressError = !reason && !connector.tailscale && updateServerConnector(program, schemaVersion, connector.id, fields).error;
        const kind = connector.wireGuard ? "WireGuard" : connector.openVpn ? "OpenVPN" : connector.openConnect ? "OpenConnect" : connector.tailscale ? "Tailscale" : connector.connection?.protocol || "未知";
        const detail = connector.wireGuard
          ? `${connector.wireGuard.peers?.length ?? 0} 个 Peer`
          : connector.tailscale
            ? "Tailscale 组网接入"
            : `端口 ${connector.connection?.port ?? "未设置"}`;
        return <div key={`${connector.id}:${index}`} data-connector-instance={program.instance.id} data-connector-listener={program.listener.id} data-connector-id={connector.id} className={row}>
          <div className="min-w-0 lg:pt-1.5">
            <p className="truncate font-medium" title={connector.id}>{connector.id}</p>
            <p className="text-xs text-muted-foreground"><span className="font-mono">{kind}</span> {detail}</p>
          </div>
          {reason ? <div className="min-w-0 space-y-1 lg:col-span-2 lg:pt-1.5">
            <p className="text-muted-foreground">{reason}</p>
            <p className="text-xs text-muted-foreground">经由 {connector.via || "无"}</p>
          </div> : connector.wireGuard || connector.tailscale ? <p className="text-muted-foreground lg:col-span-2 lg:pt-1.5">地址与密钥在连接参数中设置</p> : <>
            <div className="min-w-0 space-y-1">
              <Input aria-label={`${prefix} 地址`} aria-invalid={!!addressError} value={fields.host} disabled={disabled} placeholder="主机名或 IP"
                onChange={(event) => onChange({ ...program, connectors: program.connectors!.map((item, itemIndex) => itemIndex === index ? { ...item, connection: { ...item.connection, host: event.target.value } } : item) })} />
              {addressError && <p role="alert" className="text-xs text-destructive">{addressError}</p>}
            </div>
            <ChoiceSelect aria-label={`${prefix} 上游连接器`} value={fields.via} options={options} disabled={disabled}
              onValueChange={(via) => {
                if (via === undefined) return;
                // Only patch via here: retain even an incomplete address in the draft.
                const result = updateServerConnectorVia(program, schemaVersion, connector.id, via);
                if (result.program) onChange(result.program);
              }} />
          </>}
          <div className="flex items-center gap-0.5 lg:justify-end">
            {!reason && onEditConnection && <ActionButton variant="ghost" size="icon-sm" title="编辑连接参数" disabled={disabled} aria-label={`${prefix} 编辑连接参数`} onClick={() => onEditConnection(connector.id, `${prefix} 编辑连接参数`)}><Settings2 aria-hidden="true" /></ActionButton>}
            {onRemove && <ActionButton variant="ghost" size="icon-sm" title={removalReason || "删除连接器"} className="text-muted-foreground hover:text-destructive" disabled={disabled || !!removalReason} aria-label={`${prefix} 删除连接器`} aria-describedby={removalReason ? `${connector.id}-removal-${index}` : undefined} onClick={() => onRemove(connector.id)}><Trash2 aria-hidden="true" /></ActionButton>}
            {removalReason && <span id={`${connector.id}-removal-${index}`} className="sr-only">{removalReason}</span>}
          </div>
        </div>;
      })}
    </div>
    {footnote && <p className="text-xs text-muted-foreground">修改地址、经由或连接参数会影响所有引用此代理的规则。</p>}
  </div>;
}
