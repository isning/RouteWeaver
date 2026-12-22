import { useState } from "react";
import { Textarea } from "@/components/ui/textarea";
import { ChoiceSelect } from "@/ui-patterns/choice-select";
import { Notice } from "@/ui-patterns/notice";
import { Badge } from "@/components/ui/badge";
import { ActionButton } from "@/ui-patterns/actions";
import { useConfirm } from "@/ui-patterns/confirmations";
import { cn } from "@/lib/utils";
import {
  isTextOverrideAdapter,
  overrideClientTargets,
} from "./client-targets";
import type {
  NativeClientOverride,
  NativeOverrideReview,
  Profile,
} from "./types";

function starterContentForAdapter(adapterId: string): string {
  switch (adapterId) {
    case "quanx":
      return "[general]\n\n[filter_local]\n# host-suffix, example.com, direct\n";
    case "surge":
    case "shadowrocket":
    case "loon":
      return "[General]\n\n[Rule]\n# DOMAIN-SUFFIX,example.com,DIRECT\n";
    default:
      return "{}";
  }
}

export function NativeOverrideEditor({
  value,
  target,
  mode,
  clientLabel,
  ignoreTargetMismatch = false,
  onChange,
  useFullMode,
}: {
  value?: NativeClientOverride;
  target: Profile["target"];
  mode?: string;
  clientLabel?: string;
  ignoreTargetMismatch?: boolean;
  onChange: (value: NativeClientOverride | undefined) => void;
  useFullMode: () => void;
}) {
  const confirm = useConfirm();
  if (!value && target.adapterId === "xray") {
    return (
      <p className="text-sm text-muted-foreground">Xray 暂不支持原生覆盖</p>
    );
  }
  const isTextTarget = isTextOverrideAdapter(target.adapterId);
  if (!value)
    return (
      <div className="space-y-3 rounded-lg border border-dashed bg-muted/20 p-4">
        <p className="muted text-sm text-muted-foreground">
          {clientLabel
            ? `尚未为 ${clientLabel} 配置专属覆盖。添加后仅在 ${clientLabel} 拉取订阅时合并生效，不影响其他客户端。`
            : "用目标客户端的原生字段补充 DNS、分流或客户端专属功能（如 MITM、Rewrite、Script）。"}
        </p>
        <ActionButton
          onClick={() =>
            onChange({
              schemaVersion: "1",
              namespace: "routeweaver/native-client",
              target: { ...target },
              format: isTextTarget ? "text" : "json",
              ruleMode: "prepend",
              content: starterContentForAdapter(target.adapterId),
            })
          }
          variant="outline"
        >
          {clientLabel ? `添加 ${clientLabel} 覆盖` : "添加原生覆盖"}
        </ActionButton>
      </div>
    );
  const boundTarget = value.target ?? target;
  const mismatched =
    !ignoreTargetMismatch &&
    (boundTarget.adapterId !== target.adapterId ||
      boundTarget.version !== target.version);
  const isSingBoxTarget =
    target.adapterId === "sing-box" ||
    target.adapterId === "routeweaver/managed-sing-box" ||
    boundTarget.adapterId === "sing-box" ||
    boundTarget.adapterId === "routeweaver/managed-sing-box";
  const isV2 = value.schemaVersion === "2";
  const update = (patch: Partial<NativeClientOverride>) =>
    onChange({ ...value, target: boundTarget, ...patch });
  return (
    <div className="native-override-editor space-y-4">
      <div className="section-heading mb-4 flex flex-wrap items-center justify-between gap-3 [&>h3]:font-semibold">
        <div className="flex flex-wrap items-center gap-2">
          <Badge variant="secondary">
            {clientLabel || `${boundTarget.adapterId} ${boundTarget.version}`}
          </Badge>
          {isTextTarget && (
            <Badge variant="outline" className="font-normal">
              INI 配置段 / 规则行
            </Badge>
          )}
        </div>
        <ActionButton
          onClick={() =>
            confirm({
              title: clientLabel
                ? `移除 ${clientLabel} 的专属覆盖？`
                : "移除这段原生覆盖？",
              description: "只从当前草稿移除，已发布订阅保留原版本。",
              confirmLabel: "移除覆盖",
              cancelLabel: "保留",
              destructive: true,
              onConfirm: () => onChange(undefined),
            })
          }
          variant="destructive"
          size="sm"
        >
          移除覆盖
        </ActionButton>
      </div>
      {mismatched && (
        <Notice tone="warning" title="原生覆盖与当前客户端版本不一致">
          <>
            <p>
              文本仍绑定 {boundTarget.adapterId} {boundTarget.version}。请按{" "}
              {target.adapterId} {target.version}{" "}
              的格式调整内容，再确认改绑；编辑区已保留原文便于修改。
            </p>
            <ActionButton
              onClick={() =>
                confirm({
                  title: "将原生覆盖绑定到当前客户端？",
                  description:
                    "此操作仅更新目标声明，原文保持原样。请自行调整语法，重新预览检查后再发布。",
                  confirmLabel: "确认改绑",
                  cancelLabel: "继续编辑",
                  onConfirm: () => update({ target: { ...target } }),
                })
              }
              variant="outline"
            >
              改绑到当前客户端
            </ActionButton>
          </>
        </Notice>
      )}
      {mode === "nodes-only" && (
        <Notice tone="warning" title="原生覆盖仅在完整配置模式下生效">
          <ActionButton onClick={useFullMode} variant="outline">
            改用完整配置
          </ActionButton>
        </Notice>
      )}
      <div
        className={`form-grid grid gap-4 ${
          isSingBoxTarget
            ? "sm:grid-cols-3"
            : isTextTarget
              ? "sm:grid-cols-1 max-w-sm"
              : "sm:grid-cols-2"
        } [&>label]:grid [&>label]:gap-2 [&>label]:text-sm`}
      >
        {isSingBoxTarget && (
          <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
            原生扩展模式
            <ChoiceSelect
              aria-label="原生扩展模式"
              value={value.schemaVersion}
              options={[
                { value: "1", label: "策略覆盖（v1）" },
                { value: "2", label: "完整原生扩展（v2）" },
              ]}
              onValueChange={(schemaVersion) => {
                if (schemaVersion === undefined) return;
                return update({ schemaVersion });
              }}
            />
          </label>
        )}
        {!isTextTarget && (
          <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
            文本格式
            <ChoiceSelect
              aria-label="原生覆盖文本格式"
              value={value.format === "yaml" ? "yaml" : "json"}
              options={[
                { value: "json", label: "JSON" },
                { value: "yaml", label: "YAML" },
              ]}
              onValueChange={(format) => {
                if (format === undefined) return;
                return update({ format });
              }}
            />
          </label>
        )}
        <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
          原生规则合并方式
          <ChoiceSelect
            aria-label="原生规则合并方式"
            value={value.ruleMode}
            options={[
              { value: "prepend", label: "放在结构化规则之前" },
              { value: "append", label: "放在结构化规则之后" },
              { value: "replace", label: "替换结构化规则" },
            ]}
            onValueChange={(ruleMode) => {
              if (ruleMode === undefined) return;
              return update({ ruleMode });
            }}
          />
        </label>
      </div>
      {value.ruleMode === "replace" && (
        <p className="inline-note space-y-2 rounded-lg border bg-muted/30 p-4 text-sm text-muted-foreground">
          启用后将直接输出下方原生规则并保留默认兜底出口，原有结构化规则仅作为草稿暂存。
        </p>
      )}
      <label className="standalone-label grid min-w-0 gap-2 text-sm font-medium">
        原生配置文本
        <Textarea
          aria-label="原生配置文本"
          className="json-editor min-h-48 font-mono text-xs"
          value={value.content}
          onChange={(e) => update({ content: e.target.value })}
          rows={14}
          spellCheck={false}
          autoComplete="off"
        />
      </label>
      <div className="muted max-w-prose space-y-1 text-sm leading-relaxed text-muted-foreground">
        {isTextTarget ? (
          <p>
            支持编写{" "}
            <code className="rounded bg-muted px-1 py-0.5 text-xs">
              {target.adapterId === "quanx"
                ? "[general]、[dns]、[filter_local]、[rewrite_local]、[mitm]"
                : "[General]、[Rule]、[Host]、[Rewrite]、[Script]、[MITM]"}
            </code>{" "}
            等客户端专属配置段；节点与策略组段由上方结构化配置自动生成。
          </p>
        ) : isV2 ? (
          <p>
            完整原生扩展（v2）按上游 sing-box JSON Schema 校验，可配置
            inbounds、outbounds、endpoints、services、route、dns、ntp、certificate、experimental
            与 log。
          </p>
        ) : null}
        <p>
          代理凭证、订阅入口身份和规则文件仍由上方配置统一生成；在原生规则中引用已有节点或策略组时，请填写生成预览里的实际标识名称。
        </p>
      </div>
    </div>
  );
}

export function ClientOverridesEditor({
  overrides,
  legacyOverride,
  mode,
  selectedAdapterId,
  onSelectAdapter,
  onChange,
  useFullMode,
}: {
  overrides?: Record<string, NativeClientOverride>;
  legacyOverride?: NativeClientOverride;
  mode?: string;
  selectedAdapterId?: string;
  onSelectAdapter?: (adapterId: string) => void;
  onChange: (next: {
    nativeOverrides?: Record<string, NativeClientOverride>;
    nativeOverride?: undefined;
  }) => void;
  useFullMode: () => void;
}) {
  const effectiveMap: Record<string, NativeClientOverride> = {
    ...(overrides ?? {}),
  };
  if (legacyOverride) {
    const legacyKey = legacyOverride.target?.adapterId || "mihomo";
    if (!effectiveMap[legacyKey]) {
      effectiveMap[legacyKey] = legacyOverride;
    }
  }

  const initialTab =
    selectedAdapterId &&
    overrideClientTargets.some((item) => item.adapterId === selectedAdapterId)
      ? selectedAdapterId
      : Object.keys(effectiveMap)[0] || "mihomo";
  const [internalTab, setInternalTab] = useState<string>(initialTab);
  const activeId =
    selectedAdapterId &&
    overrideClientTargets.some((item) => item.adapterId === selectedAdapterId)
      ? selectedAdapterId
      : internalTab;

  const activeClient =
    overrideClientTargets.find((item) => item.adapterId === activeId) ??
    overrideClientTargets[0];

  const handleSelect = (adapterId: string) => {
    setInternalTab(adapterId);
    onSelectAdapter?.(adapterId);
  };

  const handleClientOverrideChange = (
    adapterId: string,
    nextValue: NativeClientOverride | undefined,
  ) => {
    const nextMap: Record<string, NativeClientOverride> = { ...effectiveMap };
    if (nextValue) {
      nextMap[adapterId] = nextValue;
    } else {
      delete nextMap[adapterId];
    }
    onChange({
      nativeOverrides: Object.keys(nextMap).length > 0 ? nextMap : undefined,
      nativeOverride: undefined,
    });
  };

  return (
    <div className="space-y-4">
      <p className="text-xs leading-relaxed text-muted-foreground">
        可为不同目标客户端分别设置专属覆盖（如 Surge / Loon / Quantumult X 的
        MITM、Rewrite、Script，或 Mihomo / sing-box 的自定义 DNS 与规则）。仅在对应客户端拉取订阅时合并生效，不会阻断其他客户端自动识别格式。
      </p>
      <div
        role="tablist"
        aria-label="客户端专属覆盖目标"
        className="flex flex-wrap gap-1.5"
      >
        {overrideClientTargets.map((item) => {
          const configured = Boolean(effectiveMap[item.adapterId]);
          const active = item.adapterId === activeClient.adapterId;
          return (
            <button
              key={item.adapterId}
              type="button"
              role="tab"
              aria-selected={active}
              onClick={() => handleSelect(item.adapterId)}
              className={cn(
                "inline-flex min-h-8 items-center gap-1.5 rounded-md border px-2.5 py-1 text-xs font-medium transition-colors focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring",
                active
                  ? "border-primary bg-primary/10 text-foreground"
                  : "border-border bg-card text-muted-foreground hover:bg-muted/60 hover:text-foreground",
              )}
            >
              <span>{item.label}</span>
              {configured && (
                <span
                  aria-label="已配置"
                  className="size-1.5 rounded-full bg-primary"
                />
              )}
            </button>
          );
        })}
      </div>
      <NativeOverrideEditor
        value={effectiveMap[activeClient.adapterId]}
        target={{
          adapterId: activeClient.adapterId,
          version: activeClient.version,
        }}
        clientLabel={activeClient.label}
        ignoreTargetMismatch
        mode={mode}
        onChange={(next) =>
          handleClientOverrideChange(activeClient.adapterId, next)
        }
        useFullMode={useFullMode}
      />
    </div>
  );
}

export function NativeOverrideResult({
  value,
}: {
  value: NativeOverrideReview;
}) {
  return (
    <div className="inline-note space-y-2 rounded-lg border bg-muted/30 p-4 text-sm text-muted-foreground">
      <strong>已合并目标原生覆盖</strong>
      <p className="flex flex-wrap gap-x-3 gap-y-1">
        <span>
          {value.target.adapterId} {value.target.version}
        </span>
        <span>
          {
            {
              prepend: "规则前置",
              append: "规则后置",
              replace: "替换结构化规则",
            }[value.ruleMode]
          }
        </span>
      </p>
      <details>
        <summary className="min-h-11 sm:min-h-9 cursor-pointer rounded-sm py-3 outline-none focus-visible:ring-2 focus-visible:ring-ring">
          查看合并字段
        </summary>
        {value.changedPaths.length ? (
          <ul className="list-disc space-y-1 pl-5 font-mono text-xs wrap-anywhere">
            {value.changedPaths.map((path) => (
              <li key={path}>{path}</li>
            ))}
          </ul>
        ) : (
          <p>没有新增字段。</p>
        )}
        {!!value.replacedPaths?.length && (
          <>
            <p>替换字段：</p>
            <ul className="list-disc space-y-1 pl-5 font-mono text-xs wrap-anywhere">
              {value.replacedPaths.map((path) => (
                <li key={path}>{path}</li>
              ))}
            </ul>
          </>
        )}
        <p className="muted text-sm text-muted-foreground">
          检查范围：
          {value.validation === "upstream-json-schema-and-references"
            ? "目标 JSON 结构与引用"
            : value.validation === "text-sections-and-rules"
              ? "客户端配置段与规则行（保留托管节点与策略组边界）"
              : "支持的字段结构与引用"}
          。
        </p>
      </details>
    </div>
  );
}
