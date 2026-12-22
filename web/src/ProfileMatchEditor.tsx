import { useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { MoreVertical, Plus } from "lucide-react";
import { Badge } from "@/components/ui/badge";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSub, DropdownMenuSubContent, DropdownMenuSubTrigger, DropdownMenuTrigger } from "@/components/ui/dropdown-menu";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { useConfirm } from "@/ui-patterns/confirmations";
import type { MatchExpression, RuleResource } from "./types";

export function MatchEditor({
  value,
  onChange,
  resources,
  nested = false,
  depth = 0,
  onRemove,
  onEnableSniff,
  targetAdapterID,
  tunEnabled,
  customInboundOptions,
}: {
  value: MatchExpression;
  onChange: (m: MatchExpression, selectedResource?: RuleResource) => void;
  resources: RuleResource[];
  nested?: boolean;
  depth?: number;
  onRemove?: () => void;
  onEnableSniff?: () => void;
  targetAdapterID: string;
  tunEnabled: boolean;
  customInboundOptions?: Array<{ value: string; label: string }>;
}) {
  const confirm = useConfirm();
  const [menuOpen, setMenuOpen] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const latest = useRef({ value, onChange });
  const pending = useRef<{
    value: MatchExpression;
    destroy: () => void;
  } | null>(null);
  const focusFrame = useRef<number | null>(null);
  useLayoutEffect(() => {
    latest.current = { value, onChange };
    if (pending.current && pending.current.value !== value) {
      pending.current.destroy();
      pending.current = null;
    }
  });
  useLayoutEffect(
    () => () => {
      pending.current?.destroy();
      pending.current = null;
      if (focusFrame.current !== null) cancelAnimationFrame(focusFrame.current);
    },
    [],
  );
  const focusValue = (last = false) => {
    if (focusFrame.current !== null) cancelAnimationFrame(focusFrame.current);
    focusFrame.current = requestAnimationFrame(() => {
      const fields = root.current?.querySelectorAll<HTMLElement>(
        '[aria-label="规则匹配值"], [aria-label="匹配规则文件"]',
      );
      const field = fields?.[last ? fields.length - 1 : 0];
      (
        field ||
        root.current?.querySelector<HTMLElement>('[aria-label="条件操作"]')
      )?.focus();
    });
  };
  const confirmReplacement = (next: MatchExpression, description: string) => {
    if (pending.current) return;
    const captured = value;
    const active = document.activeElement as HTMLElement | null;
    const trigger =
      active?.getAttribute("role") === "combobox"
        ? active
        : active?.closest('[data-slot="popover-content"]')
          ? root.current?.querySelector<HTMLElement>(
              '[aria-label="规则匹配方式"]',
            )
          : root.current?.querySelector<HTMLElement>('[aria-label="条件操作"]');
    let confirmed = false;
    const dialog = confirm({
      title: "替换当前匹配条件？",
      description: description,
      confirmLabel: "替换条件",
      cancelLabel: "保留原条件",
      destructive: true,
      onConfirm: () => {
        if (
          !pending.current ||
          pending.current.value !== captured ||
          latest.current.value !== captured
        )
          return;
        confirmed = true;
        pending.current = null;
        latest.current.onChange(next);
      },
      onCancel: () => {
        pending.current = null;
      },
      onClosed: () => {
        if (!root.current) return;
        if (confirmed) focusValue();
        else if (latest.current.value === captured && trigger?.isConnected)
          trigger.focus();
      },
    });
    pending.current = { value: captured, destroy: dialog.close };
  };
  // Raw JSON is retained in the draft. Only interpret shapes the form can
  // actually represent; use the same depth bound as domain validation.
  const readable =
    !!value &&
    typeof value === "object" &&
    !Array.isArray(value) &&
    typeof value.op === "string" &&
    depth <= 128;
  const operator = readable ? value.op : "";
  const boolean = ["and", "or", "not"].includes(operator);
  const readableChildren =
    Array.isArray(value?.children) &&
    value.children.every(
      (child) =>
        !!child &&
        typeof child === "object" &&
        !Array.isArray(child) &&
        typeof child.op === "string",
    );
  const composite =
    boolean &&
    readableChildren &&
    (operator !== "not" || value.children!.length === 1) &&
    (value.value === undefined || value.value === "");
  const group = composite && (operator === "and" || operator === "or");
  const protocolSniffSupported = ["xray", "sing-box"].includes(targetAdapterID);
  const ipVersionSupported = targetAdapterID === "sing-box";
  const interfaceAddressSupported = targetAdapterID === "sing-box";
  const inboundSupported = targetAdapterID === "sing-box";
  const isXray = targetAdapterID === "xray";
  // Mihomo and sing-box receive the same category as a MetaCubeX rule-set
  // file that the client downloads; Xray uses its own geoip/geosite data.
  const geodataDescription = targetAdapterID === "mihomo"
      ? "客户端从 GitHub 下载 MetaCubeX MRS 规则集"
      : targetAdapterID === "sing-box"
        ? "客户端从 GitHub 下载 MetaCubeX SRS 规则集"
        : undefined;
  const acceptsResource = (resource: RuleResource) =>
    !isXray || (resource.formats || []).some((f) => f.location === "local" && !!f.acceptedVersion &&
      (f.format === "sing-box-source" ||
        (["domain", "ipcidr", "classical"].includes(f.behavior ?? "") &&
          ["mihomo-text", "mihomo-yaml"].includes(f.format))));
  const leafOptions = [
    { value: "domain", label: "完整域名" },
    { value: "domain-suffix", label: "域名后缀" },
    { value: "domain-keyword", label: "域名包含关键字" },
    { value: "domain-regex", label: "域名正则表达式" },
    { value: "ip-cidr", label: "IP 网段" },
    { value: "geoip", label: "GeoIP 分类", description: geodataDescription },
    { value: "geosite", label: "GeoSite 分类", description: geodataDescription },
    { value: "source-ip-cidr", label: "来源 IP 网段" },
    { value: "source-ip-private", label: "来源 IP 为非公网地址",
      disabled: targetAdapterID !== "sing-box",
      description: targetAdapterID === "sing-box" ? undefined : "仅支持 sing-box" },
    { value: "destination-ip-private", label: "目标 IP 为非公网地址",
      disabled: targetAdapterID !== "sing-box",
      description: targetAdapterID === "sing-box" ? undefined : "仅支持 sing-box" },
    { value: "interface-address", label: "网卡地址",
      disabled: !interfaceAddressSupported,
      description: interfaceAddressSupported ? undefined : "仅支持 sing-box" },
    { value: "inbound", label: "入口",
      disabled: !inboundSupported,
      description: inboundSupported ? undefined : "仅支持 sing-box" },
    { value: "ip-version", label: "目标 IP 版本",
      disabled: !ipVersionSupported,
      description: ipVersionSupported ? undefined : "仅支持 sing-box" },
    { value: "destination-port", label: "目标端口" },
    { value: "source-port", label: "来源端口" },
    { value: "network", label: "传输协议" },
    { value: "network-icmp", label: "ICMP 网络",
      disabled: targetAdapterID !== "sing-box",
      description: targetAdapterID === "sing-box" ? "适用于 TUN、WireGuard 和 Tailscale 等入口" : "仅支持 sing-box 客户端配置" },
    { value: "application-protocol", label: "识别到的协议",
      disabled: !protocolSniffSupported,
      description: protocolSniffSupported ? undefined : "仅支持 Xray 和 sing-box" },
    { value: "http-header", label: "HTTP 请求属性",
      disabled: !isXray,
      description: isXray ? undefined : "仅支持 Xray" },
    {
      value: "resource",
      label: "规则文件",
      description: isXray ? "支持已保存的 Mihomo 文本、YAML 和 sing-box 源码规则" : undefined,
    },
  ];
  const knownLeaf =
    readable &&
    leafOptions.some((option) => option.value === operator) &&
    (value.value === undefined || typeof value.value === "string") &&
    (value.name === undefined || typeof value.name === "string");
  // A scalar polarity control is only a view of a lossless NOT wrapper.
  // Opaque wrappers and structural children keep the explicit tree view.
  const scalarShape = (candidate: MatchExpression) =>
    !!candidate &&
    typeof candidate === "object" &&
    !Array.isArray(candidate) &&
    leafOptions.some((option) => option.value === candidate.op) &&
    (candidate.value === undefined || typeof candidate.value === "string") &&
    (candidate.name === undefined || typeof candidate.name === "string") &&
    (candidate.children === undefined ||
      (Array.isArray(candidate.children) && candidate.children.length === 0));
  const projectedNegative =
    composite &&
    operator === "not" &&
    depth < 128 &&
    Object.keys(value).every((key) => key === "op" || key === "children") &&
    scalarShape(value.children![0]);
  const scalar = knownLeaf
    ? value
    : projectedNegative
      ? value.children![0]
      : null;
  const scalarPolarity = !!scalar && scalarShape(scalar);
  const updateScalar = (
    next: MatchExpression,
    selectedResource?: RuleResource,
  ) =>
    onChange(
      projectedNegative ? { ...value, children: [next] } : next,
      selectedResource,
    );
  const add = () => {
    const blank = { op: "domain-suffix", value: "" };
    onChange(
      group
        ? { ...value, children: [...(value.children || []), blank] }
        : { op: "and", children: [value, blank] },
    );
    focusValue(true);
  };
  const replace = (op: string) => {
    const blank = ["source-ip-private", "destination-ip-private", "network-icmp"].includes(op) ? { op } : op === "http-header" ? { op, name: "", value: "" } : { op, value: "" };
    const next = projectedNegative ? { ...value, children: [blank] } : blank;
    const emptyLeaf =
      !!scalar &&
      !scalar.value &&
      Object.keys(scalar).every((key) => key === "op" || key === "value" || key === "name");
    if (emptyLeaf) {
      onChange(next);
      if (!["source-ip-private", "destination-ip-private", "network-icmp"].includes(op)) focusValue();
    } else {
      const label = leafOptions.find((option) => option.value === op)!.label;
      confirmReplacement(
        next,
        projectedNegative
          ? `原有条件将被替换为“${label}”的空白条件，并保留不匹配关系。`
          : `当前条件及子条件将被清空，并替换为“${label}”。`,
      );
    }
  };
  const unwrap = () => {
    const child = value.children![0];
    if (Object.keys(value).some((key) => key !== "op" && key !== "children")) {
      confirmReplacement(
        child,
        "取消取反后会保留内部条件，仅移除外层取反包装及附加设置。",
      );
    } else {
      onChange(child);
      focusValue();
    }
  };
  const menu = [
    ...(readable && nested && !group
      ? [{ key: "add", label: "添加条件", onClick: add }]
      : []),
    ...(readable && !scalarPolarity
      ? [
          {
            key: "negate",
            label: composite ? "不匹配此组" : "不匹配此条件",
            onClick: () => {
              onChange({ op: "not", children: [value] });
              focusValue();
            },
          },
        ]
      : []),
    ...(composite && operator === "not" && !projectedNegative
      ? [{ key: "unwrap", label: "取消不匹配", onClick: unwrap }]
      : []),
    {
      key: "replace",
      label: "替换为",
      children: leafOptions.map((option) => ({
        key: option.value,
        label: option.label,
        disabled: option.disabled,
        onClick: () => replace(option.value),
      })),
    },
    ...(onRemove
      ? [
          {
            key: "remove",
            label: "移除匹配条件",
            danger: true,
            onClick: onRemove,
          },
        ]
      : []),
  ];
  return (
    <div
      ref={root}
      className={`match-editor space-y-3 ${composite ? "composite" : ""}`}
    >
      <div
        className={`match-line flex flex-wrap items-center gap-2 ${scalar ? "match-leaf-line" : ""} ${scalarPolarity ? "match-scalar-line" : ""}`}
      >
        {composite && operator === "not" && !projectedNegative ? (
          <strong className="match-relation text-xs font-medium text-muted-foreground">
            不匹配以下条件
          </strong>
        ) : group || scalar ? (
          <ChoiceSelect
            aria-label="规则匹配方式"
            value={scalar?.op || value.op}
            options={
              group
                ? [
                    { value: "and", label: "全部满足（AND）" },
                    { value: "or", label: "任一满足（OR）" },
                  ]
                : leafOptions
            }
            onValueChange={(op) => {
              if (op === undefined) return;
              if (group) onChange({ ...value, op });
              else if (
                scalar &&
                ["domain", "domain-suffix", "domain-keyword", "domain-regex"].includes(scalar.op) &&
                ["domain", "domain-suffix", "domain-keyword", "domain-regex"].includes(op)
              )
                updateScalar({ ...scalar, op });
              else replace(op);
            }}
          />
        ) : (
          <span className="match-relation text-xs font-medium text-muted-foreground">
            {readable &&
            !boolean &&
            !leafOptions.some((option) => option.value === operator)
              ? `未支持的匹配方式：${operator}`
              : "条件结构暂不支持，原内容已保留"}
          </span>
        )}
        {scalar && ["source-ip-private", "destination-ip-private"].includes(scalar.op) && targetAdapterID !== "sing-box" && (
          <span className="text-xs text-destructive" role="status">
            此条件仅支持 sing-box；当前目标无法按此条件生成配置
          </span>
        )}
        {scalarPolarity && (
          <ChoiceSelect
            className="match-polarity text-xs font-medium"
            aria-label="条件匹配关系"
            value={projectedNegative ? "negative" : "positive"}
            options={[
              { value: "positive", label: "匹配" },
              {
                value: "negative",
                label: "不匹配",
                disabled: isXray && scalar?.op === "geosite",
                description: isXray && scalar?.op === "geosite" ? "Xray 不支持 GeoSite 取反" : undefined,
              },
            ]}
            onValueChange={(polarity) => {
              if (polarity === undefined) return;
              return onChange(
                polarity === "negative"
                  ? { op: "not", children: [scalar!] }
                  : scalar!,
              );
            }}
          />
        )}
        {projectedNegative && isXray && scalar?.op === "geosite" && (
          <span className="text-xs text-destructive" role="status">
            Xray 不支持 GeoSite 取反；请改用受支持的正向条件
          </span>
        )}
        {scalar &&
          (scalar.op === "resource" ? (
            <ChoiceSelect
              className="match-value"
              value={scalar.value}
              aria-label="匹配规则文件"
              options={resources
                .map((r) => ({
                  value: r.id,
                  disabled: !acceptsResource(r),
                  description: acceptsResource(r) ? undefined : "此文件格式无法用于 Xray",
                  label: (
                    <span className="inline-flex min-w-0 max-w-full items-center gap-1.5">
                      <span className="truncate font-medium text-foreground">{r.name || r.id}</span>
                      <Badge variant="secondary" className="h-5 shrink-0 px-1.5 py-0 text-[11px] font-normal">
                        {(r.formats || []).some((f) => !!f.acceptedVersion) ? "本地" : "远程"}
                      </Badge>
                      {(r.formats || []).map((f) => (
                        <Badge
                          key={f.format}
                          variant="outline"
                          className="h-5 shrink-0 px-1.5 py-0 font-mono text-[11px] uppercase"
                        >
                          {f.format}
                        </Badge>
                      ))}
                      {(r.formats || []).some((f) => !!f.acceptedVersion && f.location === "local") && (
                        <Badge variant="outline" className="h-5 shrink-0 px-1.5 py-0 text-[11px] font-normal text-muted-foreground">
                          {isXray ? "内联" : "随配置打包"}
                        </Badge>
                      )}
                      {(r.formats || []).some((f) => !!f.acceptedVersion) && r.refreshStatus === "failed" && (
                        <Badge variant="destructive" className="h-5 shrink-0 px-1.5 py-0 text-[11px]">
                          刷新失败
                        </Badge>
                      )}
                    </span>
                  ),
                  searchText: `${r.name || r.id} ${(r.formats || []).map((f) => f.format).join(" ")}`,
                }))}
              onValueChange={(v) => {
                if (v === undefined) return;
                return updateScalar(
                  { ...scalar, value: v },
                  resources.find((resource) => resource.id === v),
                );
              }}
            />
          ) : ["source-ip-private", "destination-ip-private", "network-icmp"].includes(scalar.op) ? (
            <span className="match-value inline-flex min-h-9 items-center rounded-md border px-3 text-sm text-muted-foreground">
              {scalar.op === "source-ip-private" ? "来源地址属于非公网 IP" : scalar.op === "destination-ip-private" ? "目标地址属于非公网 IP" : "ICMP 网络"}
            </span>
          ) : scalar.op === "interface-address" ? (
            <Input
              className="match-value wrap-anywhere font-mono text-xs"
              value={scalar.value}
              aria-label="规则匹配值"
              placeholder="eth0=192.0.2.0/24"
              onChange={(e) => updateScalar({ ...scalar, value: e.target.value })}
            />
          ) : scalar.op === "http-header" ? (
            <div className="flex min-w-0 flex-1 flex-wrap gap-2">
              <Input
                className="match-value min-w-32 flex-1 font-mono text-xs"
                value={scalar.name || ""}
                aria-label="HTTP 属性名称"
                placeholder=":method、:path 或 accept"
                onChange={(e) => updateScalar({ ...scalar, name: e.target.value })}
              />
              <Input
                className="match-value min-w-32 flex-1"
                value={scalar.value || ""}
                aria-label="HTTP 属性包含文本"
                placeholder="包含的文本"
                onChange={(e) => updateScalar({ ...scalar, value: e.target.value })}
              />
            </div>
          ) : ["network", "application-protocol", "ip-version", "inbound"].includes(scalar.op) ? (
            <ChoiceSelect
              aria-label="规则匹配值"
              value={scalar.value}
              placeholder={scalar.op === "ip-version" ? "选择 IP 版本" : scalar.op === "inbound" ? "选择入口" : "选择协议"}
              options={scalar.op === "ip-version"
                ? [{ value: "4", label: "IPv4" }, { value: "6", label: "IPv6" }]
                : scalar.op === "inbound"
                  ? [
                      { value: "mixed", label: "本地代理端口" },
                      { value: "tun", label: "TUN 接管", disabled: !tunEnabled, description: tunEnabled ? undefined : "启用 TUN 后可选" },
                      ...(customInboundOptions || []),
                    ]
                  : (scalar.op === "network" ? ["tcp", "udp"] : ["http", "tls", "quic"]).map(value => ({ value, label: value.toUpperCase() }))}
              onValueChange={(protocol) => {
                if (protocol) updateScalar({ ...scalar, value: protocol });
              }}
            />
          ) : (
            <Input
              className="match-value wrap-anywhere font-mono text-xs"
              value={scalar.value}
              aria-label="规则匹配值"
              placeholder={
                ["ip-cidr", "source-ip-cidr"].includes(scalar.op) ? "192.168.0.0/16"
                  : scalar.op === "geoip" ? "private、cn 或 !cn"
                  : scalar.op === "geosite" ? "google、cn 或 google@cn"
                  : ["destination-port", "source-port"].includes(scalar.op) ? "443,8000-8080" : "example.com"
              }
              onChange={(e) =>
                updateScalar({ ...scalar, value: e.target.value })
              }
            />
          ))}
        <DropdownMenu open={menuOpen} onOpenChange={setMenuOpen}>
          <DropdownMenuTrigger asChild>
            <ActionButton
              className="match-actions flex flex-wrap gap-2"
              aria-label="条件操作"
              leadingIcon={<MoreVertical aria-hidden="true" />}
              variant="ghost"
            />
          </DropdownMenuTrigger>
          <DropdownMenuContent
            align="end"
            onCloseAutoFocus={(event) => {
              if (
                document.activeElement?.closest(
                  '[role="dialog"],[role="alertdialog"]',
                )
              )
                event.preventDefault();
            }}
          >
            <MatchActionItems items={menu} close={() => setMenuOpen(false)} />
          </DropdownMenuContent>
        </DropdownMenu>
      </div>
      {scalar?.op === "ip-version" && !ipVersionSupported && (
        <p className="text-sm text-muted-foreground">仅 sing-box 客户端配置支持此条件</p>
      )}
      {scalar?.op === "interface-address" && !interfaceAddressSupported && (
        <p role="status" className="text-sm text-destructive">此条件仅支持 sing-box；当前目标无法按网卡地址匹配</p>
      )}
      {scalar?.op === "interface-address" && interfaceAddressSupported && (
        <p className="text-xs text-muted-foreground">填写网卡名称和该网卡上的地址范围，例如 eth0=192.0.2.0/24</p>
      )}
        {scalar?.op === "inbound" && !inboundSupported && (
          <p role="status" className="text-sm text-destructive">此条件仅支持 sing-box；当前目标无法按入口区分流量</p>
        )}
        {scalar?.op === "inbound" && scalar.value === "tun" && !tunEnabled && (
          <p role="status" className="text-sm text-destructive">先启用 TUN 才能使用此入口条件</p>
        )}
      {scalar?.op === "application-protocol" && !protocolSniffSupported && (
        <p className="text-sm text-muted-foreground">此规则需要 Xray 或 sing-box，并启用流量嗅探</p>
      )}
      {scalar?.op === "http-header" && !isXray && (
        <p role="status" className="text-sm text-destructive">此条件仅支持 Xray；当前目标无法按 HTTP 请求属性分流</p>
      )}
      {scalar?.op === "http-header" && isXray && (
        <div className="flex flex-wrap items-center gap-2">
          <p className="text-sm text-muted-foreground">按请求头或 :method、:path 包含指定文本匹配，需先开启流量嗅探</p>
          {onEnableSniff && <ActionButton type="button" variant="outline" size="sm" onClick={onEnableSniff}>启用流量嗅探</ActionButton>}
        </div>
      )}
      {scalar?.op === "application-protocol" && protocolSniffSupported && onEnableSniff && (
        <div className="flex flex-wrap items-center gap-2">
          <p className="text-sm text-muted-foreground">按识别到的协议分流需要启用流量嗅探</p>
          <ActionButton type="button" variant="outline" size="sm" onClick={onEnableSniff}>
            启用流量嗅探
          </ActionButton>
        </div>
      )}
      {scalar?.op === "resource" && !isXray &&
        resources.some(
          (resource) =>
            resource.id === scalar.value &&
            (resource.formats || []).some((f) => f.location === "local" && !!f.acceptedVersion),
        ) && (
          <p className="profile-resource-delivery space-y-2">
            用于完整配置时，需下载配置与规则文件包。
          </p>
        )}
      {composite && !projectedNegative && (
        <div className="match-children ml-3 space-y-3 border-l pl-3">
          {value.children?.map((child, index) => (
            <div className="match-child space-y-2" key={index}>
              <MatchEditor
                value={child}
                resources={resources}
                onEnableSniff={onEnableSniff}
                targetAdapterID={targetAdapterID}
                tunEnabled={tunEnabled}
                customInboundOptions={customInboundOptions}
                nested
                depth={depth + 1}
                onChange={(next, selectedResource) =>
                  onChange(
                    {
                      ...value,
                      children: value.children!.map((c, i) =>
                        i === index ? next : c,
                      ),
                    },
                    selectedResource,
                  )
                }
                onRemove={
                  value.children!.length > 1
                    ? () =>
                        onChange({
                          ...value,
                          children: value.children!.filter(
                            (_, i) => i !== index,
                          ),
                        })
                    : undefined
                }
              />
            </div>
          ))}
        </div>
      )}
      {readable && (group || !nested) && (
        <ActionButton
          className="match-add mt-3"
          leadingIcon={<Plus aria-hidden="true" />}
          onClick={add}
          variant="outline"
          size="sm"
        >
          添加条件
        </ActionButton>
      )}
    </div>
  );
}


interface MatchCommand {
  key: string;
  label: ReactNode;
  children?: MatchCommand[];
  danger?: boolean;
  disabled?: boolean;
  onClick?: () => void;
}
function MatchActionItems({
  items,
  close,
}: {
  items: MatchCommand[];
  close: () => void;
}) {
  return (
    <>
      {items.map((item) =>
        item.children ? (
          <DropdownMenuSub key={item.key}>
            <DropdownMenuSubTrigger>{item.label}</DropdownMenuSubTrigger>
            <DropdownMenuSubContent>
              <MatchActionItems items={item.children} close={close} />
            </DropdownMenuSubContent>
          </DropdownMenuSub>
        ) : (
          <DropdownMenuItem
            key={item.key}
            disabled={item.disabled}
            variant={item.danger ? "destructive" : "default"}
            onSelect={() => {
              close();
              queueMicrotask(() => item.onClick?.());
            }}
          >
            {item.label}
          </DropdownMenuItem>
        ),
      )}
    </>
  );
}



