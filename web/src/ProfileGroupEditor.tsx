import { useEffect, useLayoutEffect, useState, type ReactNode } from "react";
import {
  ArrowDown,
  ArrowUp,
  ChevronUp,
  Globe,
  Layers,
  Plus,
  Trash2,
  X,
} from "lucide-react";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { DraftIntegerInput, exactDraftInteger } from "./draft-integer";
import { FilterFields } from "./Pipeline";
import {
  ActionReferenceDetails,
  type ActionOption,
} from "./ProfileActionReferences";
import { cleanMemberDisplay } from "./ProfileGroupManager";
import { actionValue, moveItem, parseAction } from "./model";
import type { ActionRef, Group, Source } from "./types";

export function hasDynamicConditions(dynamic: Group["dynamic"]) {
  return Object.values(dynamic || {}).some((condition) =>
    Array.isArray(condition) ? condition.length > 0 : !!condition,
  );
}

export function GroupEditor({
  onIntervalFocused,
  onIntervalReset,
  intervalRaw,
  onIntervalInput,
  intervalFocus,
  value,
  onChange,
  onRemove,
  onCollapse,
  onMoveUp,
  onMoveDown,
  actions,
  sources,
  actionControlID,
  usage,
  targetAdapterID,
  embedded = false,
}: {
  onIntervalFocused: () => void;
  onIntervalReset: () => void;
  intervalRaw?: string;
  onIntervalInput: (raw: string) => void;
  intervalFocus: number;
  value: Group;
  actionControlID: string;
  onChange: (g: Group, chosenMembers?: ActionRef[]) => void;
  onRemove?: () => void;
  onCollapse?: () => void;
  onMoveUp?: () => void;
  onMoveDown?: () => void;
  actions: ActionOption[];
  sources: Source[];
  usage?: ReactNode;
  targetAdapterID: string;
  embedded?: boolean;
}) {
  const [testSections, setTestSections] = useState<string[]>([]);
  const [baselineText, setBaselineText] = useState(
    (value.xrayLeastLoad?.baselinesMs ?? []).join(", "),
  );
  useEffect(
    () => setBaselineText((value.xrayLeastLoad?.baselinesMs ?? []).join(", ")),
    [value.id],
  );
  useLayoutEffect(() => {
    if (intervalFocus)
      setTestSections((previous) =>
        previous.includes("policy") ? previous : [...previous, "policy"],
      );
  }, [intervalFocus]);

  const dynamicEnabled = value.dynamic != null;
  const hasConditions = hasDynamicConditions(value.dynamic);
  const balancingStrategies =
    targetAdapterID === "xray"
      ? [
          { value: "round-robin", label: "轮询" },
          { value: "least-load", label: "按稳定性优选（Xray）" },
        ]
      : targetAdapterID === "mihomo"
        ? [
            { value: "consistent-hashing", label: "一致性哈希" },
            { value: "round-robin", label: "轮询" },
            { value: "sticky-sessions", label: "会话保持" },
          ]
        : [];
  const selectedStrategy =
    value.strategy ||
    (targetAdapterID === "xray" ? "round-robin" : "consistent-hashing");
  const strategyUnavailable =
    value.kind === "load-balance" &&
    !balancingStrategies.some((strategy) => strategy.value === selectedStrategy);
  const supportedGroupKinds =
    targetAdapterID === "mihomo"
      ? ["manual", "url-test", "fallback", "load-balance"]
      : targetAdapterID === "xray"
        ? ["manual", "url-test", "load-balance"]
        : ["manual", "url-test"];
  const groupKindLabels: Record<string, string> = {
    manual: "手动选择",
    "url-test": "延迟优选",
    fallback: "故障切换",
    "load-balance": "负载均衡",
  };
  const groupKindUnavailable = !supportedGroupKinds.includes(value.kind);
  const xrayFallbackOptions = actions.filter(
    (action) =>
      action.value.startsWith("endpoint:") &&
      !(value.members ?? []).some((member) => action.value === actionValue(member)),
  );
  if (
    value.xrayFallbackEndpointId &&
    !xrayFallbackOptions.some(
      (option) => option.value === `endpoint:${value.xrayFallbackEndpointId}`,
    )
  ) {
    xrayFallbackOptions.unshift({
      value: `endpoint:${value.xrayFallbackEndpointId}`,
      label: "当前备用连接不可用",
      referenceID: value.xrayFallbackEndpointId,
    });
  }

  const updateDynamic = (dynamic: NonNullable<Group["dynamic"]>) =>
    onChange({
      ...value,
      dynamic: Object.fromEntries(
        Object.entries(dynamic).filter(([, condition]) =>
          Array.isArray(condition)
            ? condition.length > 0
            : condition !== undefined && condition !== "",
        ),
      ),
    });

  const selectableNodeValues = actions
    .filter(
      (a) =>
        (a.value.startsWith("endpoint:") || a.value.startsWith("node:")) &&
        !a.disabled,
    )
    .map((a) => a.value);

  const memberOptions = actions
    .filter((a) => a.value !== `group:${value.id}`)
    .map((option) => ({
      ...option,
      description: option.referenceID || option.detail,
    }));

  const actionByValue = new Map(actions.map((a) => [a.value, a]));

  return (
    <div
      className={
        embedded
          ? "group-card space-y-4"
          : "group-card mb-4 space-y-4 rounded-lg border bg-card p-4"
      }
      role="group"
      aria-label={`策略组「${value.name || "未命名"}」`}
    >
      {/* Step 1: Identity & Strategy Header */}
      <div className="form-grid grid gap-3 sm:grid-cols-[minmax(0,1fr)_220px] [&>label]:grid [&>label]:gap-1.5 [&>label]:text-xs [&>label]:font-medium [&>label]:text-muted-foreground">
        <label>
          策略组名称
          <Input
            value={value.name}
            className="scroll-mb-1 bg-background font-medium text-foreground"
            aria-label="策略组名称"
            onChange={(e) => onChange({ ...value, name: e.target.value })}
          />
        </label>
        <label>
          选择策略
          <ChoiceSelect
            className="bg-background [&>span]:truncate [&>span]:whitespace-nowrap text-foreground"
            value={value.kind}
            options={[
              ...supportedGroupKinds.map((kind) => ({
                value: kind,
                label: groupKindLabels[kind],
              })),
              ...(groupKindUnavailable
                ? [
                    {
                      value: value.kind,
                      label: `${groupKindLabels[value.kind] || value.kind}（当前目标不支持）`,
                      disabled: true,
                    },
                  ]
                : []),
            ]}
            onValueChange={(kind) => {
              if (kind === undefined) return;
              if (kind === "manual") onIntervalReset();
              return onChange({
                ...value,
                kind,
                testUrl:
                  kind === "manual"
                    ? undefined
                    : value.testUrl || "https://www.gstatic.com/generate_204",
                intervalSeconds:
                  kind === "manual" ? undefined : value.intervalSeconds || 300,
                strategy:
                  kind === "load-balance"
                    ? value.strategy ||
                      (targetAdapterID === "xray"
                        ? "round-robin"
                        : "consistent-hashing")
                    : undefined,
                xrayLeastLoad:
                  kind === "load-balance" && value.strategy === "least-load"
                    ? value.xrayLeastLoad
                    : undefined,
                xrayFallbackEndpointId:
                  kind === "url-test" || kind === "load-balance"
                    ? value.xrayFallbackEndpointId
                    : undefined,
                toleranceMs:
                  kind === "url-test" ? (value.toleranceMs ?? 50) : undefined,
              });
            }}
          />
          {groupKindUnavailable && (
            <span className="text-xs font-normal text-destructive" role="status">
              当前策略组类型不能用于所选客户端，请改用可用类型后再导出
            </span>
          )}
        </label>
      </div>

      {/* Step 2: Two-Column Split (Hairline divider only — zero nested cards) */}
      <div
        className={
          embedded
            ? "grid gap-6 border-t border-border/60 pt-4 lg:grid-cols-[minmax(0,1.25fr)_minmax(0,1fr)] lg:items-start"
            : "space-y-4"
        }
      >
        {/* Left Column: Fixed Members Priority List */}
        <div className="space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex items-center gap-2">
              <span className="text-sm font-semibold text-foreground">
                固定成员
              </span>
              <span className="inline-flex h-5 min-w-5 items-center justify-center rounded-full bg-muted px-1.5 text-[11px] font-medium tabular-nums text-muted-foreground">
                {value.members.length}
              </span>
            </div>
            {selectableNodeValues.length > 0 && (
              <div className="flex items-center gap-1">
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="h-7 px-2 text-xs whitespace-nowrap text-muted-foreground hover:text-foreground"
                  onClick={() => {
                    const merged = Array.from(
                      new Set([
                        ...value.members.map(actionValue),
                        ...selectableNodeValues,
                      ]),
                    );
                    const chosen = merged.map(parseAction);
                    onChange({ ...value, members: chosen }, chosen);
                  }}
                >
                  <Plus aria-hidden="true" className="mr-1 size-3" />
                  加入全部节点
                </Button>
                {value.members.length > 0 && (
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    className="h-7 px-2 text-xs whitespace-nowrap text-muted-foreground hover:text-destructive"
                    onClick={() => onChange({ ...value, members: [] }, [])}
                  >
                    清空
                  </Button>
                )}
              </div>
            )}
          </div>

          <label
            className="standalone-label grid min-w-0 gap-2 text-sm font-medium"
            id={actionControlID}
          >
            <span className="sr-only">固定成员</span>
            <MultiChoice
              hideSelectedTags
              className="bg-background"
              aria-label={`策略组「${value.name}」的固定成员`}
              aria-describedby={
                actions.some(
                  (option) =>
                    option.referenceID &&
                    value.members.some(
                      (reference) => actionValue(reference) === option.value,
                    ),
                )
                  ? `${actionControlID}-references`
                  : undefined
              }
              value={value.members.map(actionValue)}
              onValueChange={(members) => {
                const chosen = members.map(parseAction);
                onChange({ ...value, members: chosen }, chosen);
              }}
              searchable
              placeholder="搜索并添加节点、策略组或直连…"
              options={memberOptions}
            />

            {/* Ordered Priority Member List (flat rows, hairline dividers, zero inner box) */}
            {value.members.length > 0 ? (
              <div
                className="divide-y divide-border/50 font-normal"
                aria-label="已选固定成员顺序"
              >
                {value.members.map((member, idx) => {
                  const rawVal = actionValue(member);
                  const opt = actionByValue.get(rawVal);
                  const rawLabel =
                    (typeof opt?.label === "string" ? opt.label : "") || rawVal;
                  const display = cleanMemberDisplay(member, rawLabel);
                  const isUnknown = !!opt?.referenceID;
                  const shownName = isUnknown ? rawLabel : display.name;
                  return (
                    <div
                      key={`${rawVal}-${idx}`}
                      className="group/item flex items-center gap-2 rounded-md px-1.5 py-1.5 text-xs transition-colors hover:bg-background/80"
                    >
                      <span
                        aria-hidden="true"
                        className="w-5 shrink-0 font-mono text-[11px] tabular-nums text-muted-foreground/65"
                      >
                        {String(idx + 1).padStart(2, "0")}
                      </span>
                      {display.tone === "group" ? (
                        <Layers
                          aria-hidden="true"
                          className="size-3.5 shrink-0 text-primary/70"
                        />
                      ) : display.tone === "node" ? (
                        <Globe
                          aria-hidden="true"
                          className="size-3.5 shrink-0 text-muted-foreground/75"
                        />
                      ) : (
                        <span
                          aria-hidden="true"
                          className={`size-2 shrink-0 rounded-full ${
                            display.tone === "direct"
                              ? "bg-success"
                              : "bg-destructive"
                          }`}
                        />
                      )}
                      <span
                        className={`min-w-0 flex-1 truncate font-medium ${
                          isUnknown ? "text-destructive" : "text-foreground"
                        }`}
                      >
                        {shownName}
                      </span>
                      <span className="hidden shrink-0 text-[10px] text-muted-foreground/75 sm:inline">
                        {display.kindTag}
                      </span>
                      <div className="flex shrink-0 items-center gap-0.5">
                        <button
                          type="button"
                          aria-label={`上移成员 ${shownName}`}
                          disabled={idx === 0}
                          onClick={(e) => {
                            e.preventDefault();
                            const reordered = moveItem(value.members, idx, idx - 1);
                            onChange({ ...value, members: reordered }, reordered);
                          }}
                          className="inline-flex size-6 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:pointer-events-none disabled:opacity-30 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        >
                          <ArrowUp className="size-3.5" aria-hidden="true" />
                        </button>
                        <button
                          type="button"
                          aria-label={`下移成员 ${shownName}`}
                          disabled={idx === value.members.length - 1}
                          onClick={(e) => {
                            e.preventDefault();
                            const reordered = moveItem(value.members, idx, idx + 1);
                            onChange({ ...value, members: reordered }, reordered);
                          }}
                          className="inline-flex size-6 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-muted hover:text-foreground disabled:pointer-events-none disabled:opacity-30 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        >
                          <ArrowDown className="size-3.5" aria-hidden="true" />
                        </button>
                        <button
                          type="button"
                          aria-label={`移除 ${rawLabel}`}
                          onClick={(e) => {
                            e.preventDefault();
                            const next = value.members.filter((_, i) => i !== idx);
                            onChange({ ...value, members: next }, next);
                          }}
                          className="inline-flex size-6 items-center justify-center rounded-md text-muted-foreground transition-colors hover:bg-destructive/10 hover:text-destructive focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
                        >
                          <X className="size-3.5" aria-hidden="true" />
                        </button>
                      </div>
                    </div>
                  );
                })}
              </div>
            ) : (
              <p className="py-3 text-xs font-normal text-muted-foreground">
                {dynamicEnabled
                  ? "未添加固定成员；将按右侧规则自动包含节点。"
                  : "从上方搜索并添加成员，排列顺序即优先顺序。"}
              </p>
            )}
          </label>

          <ActionReferenceDetails
            controlID={actionControlID}
            location={`策略组「${value.name}」成员`}
            references={value.members}
            actions={actions}
          />
        </div>

        {/* Right Column: Auto-Join & Health Check (flat sections with hairline dividers) */}
        <div
          className={
            embedded
              ? "space-y-4 border-t border-border/60 pt-4 lg:border-t-0 lg:border-l lg:pt-0 lg:pl-6"
              : "space-y-4 border-t border-border/60 pt-4"
          }
        >
          {/* Section A: Automatic Membership */}
          <div className="group-automatic-members space-y-2.5">
            <div className="group-automatic-heading flex items-center justify-between gap-3">
              <div className="min-w-0 space-y-0.5">
                <div className="flex flex-wrap items-center gap-2">
                  <label
                    htmlFor={`${actionControlID}-automatic`}
                    className="text-sm font-semibold text-foreground"
                  >
                    自动加入连接
                  </label>
                  <Badge
                    id={`${actionControlID}-automatic-state`}
                    variant={dynamicEnabled ? "secondary" : "outline"}
                    className="group-automatic-state h-5 px-1.5 py-0 text-[11px] font-normal text-muted-foreground"
                    aria-live="polite"
                  >
                    {!dynamicEnabled
                      ? "仅固定成员"
                      : hasConditions
                        ? "按条件自动加入"
                        : "当前配置中的全部连接"}
                  </Badge>
                </div>
                {hasConditions && (
                  <small
                    id={`${actionControlID}-automatic-clear`}
                    className="block text-[11px] text-muted-foreground"
                  >
                    关闭将清除筛选条件
                  </small>
                )}
              </div>
              <Switch
                id={`${actionControlID}-automatic`}
                aria-label="自动加入连接"
                aria-describedby={`${actionControlID}-automatic-state${hasConditions ? ` ${actionControlID}-automatic-clear` : ""}`}
                checked={dynamicEnabled}
                onCheckedChange={(enabled) =>
                  onChange({ ...value, dynamic: enabled ? {} : undefined })
                }
              />
            </div>

            {dynamicEnabled && (
              <Accordion type="multiple">
                {[
                  {
                    key: "dynamic",
                    label: "筛选条件",
                    children: (
                      <div className="space-y-3 pt-1">
                        <FilterFields
                          value={value.dynamic || {}}
                          onChange={updateDynamic}
                        />
                        <label className="standalone-label grid min-w-0 gap-1.5 text-xs font-medium text-muted-foreground">
                          限定来源
                          <ChoiceSelect
                            clearable
                            className="bg-background"
                            value={value.dynamic?.sourceId}
                            aria-label="限定来源"
                            placeholder="不限来源"
                            options={sources.map((s) => ({
                              value: s.id,
                              label: s.name,
                            }))}
                            onValueChange={(sourceId) =>
                              updateDynamic({ ...value.dynamic, sourceId })
                            }
                          />
                        </label>
                      </div>
                    ),
                  },
                ].map((section) => (
                  <AccordionItem
                    key={section.key}
                    value={String(section.key)}
                    className="border-b-0"
                  >
                    <AccordionTrigger className="py-1.5 text-xs font-medium text-muted-foreground hover:text-foreground">
                      {section.label}
                    </AccordionTrigger>
                    <AccordionContent
                      forceMount
                      className="pb-1 data-[state=closed]:hidden"
                    >
                      {section.children}
                    </AccordionContent>
                  </AccordionItem>
                ))}
              </Accordion>
            )}
          </div>

          {/* Section B: Health Check & Balancing Params */}
          {value.kind !== "manual" && (
            <div className="border-t border-border/60 pt-3">
              <Accordion
                type="multiple"
                value={testSections}
                onValueChange={setTestSections}
              >
                {[
                  {
                    key: "policy",
                    label: "策略参数",
                    children: (
                      <div className="space-y-3 pt-1">
                        <div className="form-grid grid gap-3 sm:grid-cols-2 [&>label]:grid [&>label]:gap-1.5 [&>label]:text-xs [&>label]:font-medium [&>label]:text-muted-foreground">
                          <label>
                            测试地址
                            <Input
                              className="text-foreground"
                              value={value.testUrl}
                              placeholder="https://www.gstatic.com/generate_204"
                              onChange={(e) =>
                                onChange({ ...value, testUrl: e.target.value })
                              }
                            />
                          </label>
                          <label>
                            测试间隔（秒）
                            <DraftIntegerInput
                              value={value.intervalSeconds}
                              raw={intervalRaw}
                              focusRequest={intervalFocus}
                              onFocusHandled={onIntervalFocused}
                              onInput={(raw) => {
                                onIntervalInput(raw);
                                const interval =
                                  raw === "" ? 300 : exactDraftInteger(raw);
                                if (interval !== undefined)
                                  onChange({
                                    ...value,
                                    intervalSeconds: interval,
                                  });
                              }}
                            />
                          </label>
                        </div>
                        {value.kind === "load-balance" && (
                          <label className="standalone-label grid min-w-0 gap-1.5 text-xs font-medium text-muted-foreground">
                            均衡方式
                            <ChoiceSelect
                              className="text-foreground"
                              value={selectedStrategy}
                              options={[
                                ...balancingStrategies,
                                ...(strategyUnavailable
                                  ? [
                                      {
                                        value: value.strategy!,
                                        label: `${value.strategy}（当前目标不支持）`,
                                        disabled: true,
                                      },
                                    ]
                                  : []),
                              ]}
                              onValueChange={(strategy) => {
                                if (strategy === undefined) return;
                                return onChange({
                                  ...value,
                                  strategy,
                                  xrayLeastLoad:
                                    strategy === "least-load"
                                      ? value.xrayLeastLoad
                                      : undefined,
                                });
                              }}
                            />
                            {strategyUnavailable && (
                              <span
                                className="text-xs font-normal text-destructive"
                                role="status"
                              >
                                当前均衡方式不能用于所选客户端，请选择受支持的方式后再导出
                              </span>
                            )}
                          </label>
                        )}
                        {targetAdapterID === "xray" &&
                          value.kind === "load-balance" &&
                          selectedStrategy === "least-load" && (
                            <div className="form-grid grid gap-3 sm:grid-cols-2">
                              <label className="grid gap-1.5 text-xs font-medium text-muted-foreground">
                                优选线路数
                                <Input
                                  className="text-foreground"
                                  aria-label="优选线路数"
                                  type="number"
                                  min={0}
                                  max={100}
                                  value={value.xrayLeastLoad?.expected ?? ""}
                                  onChange={(event) =>
                                    onChange({
                                      ...value,
                                      xrayLeastLoad: {
                                        ...value.xrayLeastLoad,
                                        expected:
                                          event.target.value === ""
                                            ? undefined
                                            : Number(event.target.value),
                                      },
                                    })
                                  }
                                />
                              </label>
                              <label className="grid gap-1.5 text-xs font-medium text-muted-foreground">
                                RTT 上限（毫秒）
                                <Input
                                  className="text-foreground"
                                  aria-label="RTT 上限（毫秒）"
                                  type="number"
                                  min={0}
                                  max={600000}
                                  placeholder="留空不限制"
                                  value={value.xrayLeastLoad?.maxRttMs ?? ""}
                                  onChange={(event) =>
                                    onChange({
                                      ...value,
                                      xrayLeastLoad: {
                                        ...value.xrayLeastLoad,
                                        maxRttMs:
                                          event.target.value === ""
                                            ? undefined
                                            : Number(event.target.value),
                                      },
                                    })
                                  }
                                />
                              </label>
                              <label className="grid gap-1.5 text-xs font-medium text-muted-foreground">
                                探测失败率上限（%）
                                <Input
                                  className="text-foreground"
                                  aria-label="探测失败率上限（%）"
                                  type="number"
                                  min={0}
                                  max={100}
                                  step={0.1}
                                  value={
                                    value.xrayLeastLoad?.failureTolerance == null
                                      ? ""
                                      : value.xrayLeastLoad.failureTolerance * 100
                                  }
                                  onChange={(event) =>
                                    onChange({
                                      ...value,
                                      xrayLeastLoad: {
                                        ...value.xrayLeastLoad,
                                        failureTolerance:
                                          event.target.value === ""
                                            ? undefined
                                            : Number(event.target.value) / 100,
                                      },
                                    })
                                  }
                                />
                              </label>
                              <label className="grid gap-1.5 text-xs font-medium text-muted-foreground">
                                稳定性基线（毫秒）
                                <Input
                                  className="text-foreground"
                                  aria-label="稳定性基线（毫秒）"
                                  value={baselineText}
                                  placeholder="例如 100, 250"
                                  onChange={(event) => {
                                    const raw = event.target.value;
                                    setBaselineText(raw);
                                    const values = raw
                                      .split(",")
                                      .map((part) => part.trim())
                                      .filter(Boolean)
                                      .map(Number);
                                    if (values.every(Number.isFinite))
                                      onChange({
                                        ...value,
                                        xrayLeastLoad: {
                                          ...value.xrayLeastLoad,
                                          baselinesMs: values.length
                                            ? values
                                            : undefined,
                                        },
                                      });
                                  }}
                                />
                              </label>
                              <fieldset className="grid min-w-0 gap-2.5 sm:col-span-2">
                                <legend className="text-xs font-medium text-foreground">
                                  线路权重
                                </legend>
                                <p className="text-xs text-muted-foreground">
                                  按线路标签匹配；权重越高，被选中的概率越低
                                </p>
                                {(value.xrayLeastLoad?.costs ?? []).map(
                                  (cost, index) => (
                                    <div
                                      className="grid gap-2.5 rounded-lg border p-2.5 md:grid-cols-[minmax(0,1fr)_auto_7rem_auto] md:items-end"
                                      key={index}
                                    >
                                      <label className="grid gap-1.5 text-xs">
                                        线路标签匹配
                                        <Input
                                          aria-label={`线路权重匹配 ${index + 1}`}
                                          value={cost.match}
                                          onChange={(event) => {
                                            const costs = [
                                              ...(value.xrayLeastLoad?.costs ??
                                                []),
                                            ];
                                            costs[index] = {
                                              ...cost,
                                              match: event.target.value,
                                            };
                                            onChange({
                                              ...value,
                                              xrayLeastLoad: {
                                                ...value.xrayLeastLoad,
                                                costs,
                                              },
                                            });
                                          }}
                                        />
                                      </label>
                                      <label className="flex h-9 items-center gap-2 text-xs">
                                        <Checkbox
                                          aria-label={`线路权重正则 ${index + 1}`}
                                          checked={cost.regexp ?? false}
                                          onCheckedChange={(checked) => {
                                            const costs = [
                                              ...(value.xrayLeastLoad?.costs ??
                                                []),
                                            ];
                                            costs[index] = {
                                              ...cost,
                                              regexp: checked === true,
                                            };
                                            onChange({
                                              ...value,
                                              xrayLeastLoad: {
                                                ...value.xrayLeastLoad,
                                                costs,
                                              },
                                            });
                                          }}
                                        />
                                        正则
                                      </label>
                                      <label className="grid gap-1.5 text-xs">
                                        权重
                                        <Input
                                          aria-label={`线路权重值 ${index + 1}`}
                                          type="number"
                                          min={0.001}
                                          max={1000}
                                          step={0.1}
                                          value={cost.value}
                                          onChange={(event) => {
                                            const costs = [
                                              ...(value.xrayLeastLoad?.costs ??
                                                []),
                                            ];
                                            costs[index] = {
                                              ...cost,
                                              value: Number(event.target.value),
                                            };
                                            onChange({
                                              ...value,
                                              xrayLeastLoad: {
                                                ...value.xrayLeastLoad,
                                                costs,
                                              },
                                            });
                                          }}
                                        />
                                      </label>
                                      <ActionButton
                                        type="button"
                                        variant="ghost"
                                        size="sm"
                                        className="self-end justify-self-end"
                                        aria-label={`移除线路权重 ${index + 1}`}
                                        onClick={() =>
                                          onChange({
                                            ...value,
                                            xrayLeastLoad: {
                                              ...value.xrayLeastLoad,
                                              costs: (
                                                value.xrayLeastLoad?.costs ?? []
                                              ).filter(
                                                (_, itemIndex) =>
                                                  itemIndex !== index,
                                              ),
                                            },
                                          })
                                        }
                                      >
                                        <Trash2 aria-hidden="true" />
                                      </ActionButton>
                                    </div>
                                  ),
                                )}
                                <ActionButton
                                  type="button"
                                  variant="outline"
                                  size="sm"
                                  onClick={() =>
                                    onChange({
                                      ...value,
                                      xrayLeastLoad: {
                                        ...value.xrayLeastLoad,
                                        costs: [
                                          ...(value.xrayLeastLoad?.costs ?? []),
                                          { match: "", value: 1 },
                                        ],
                                      },
                                    })
                                  }
                                >
                                  <Plus aria-hidden="true" />
                                  添加线路权重
                                </ActionButton>
                              </fieldset>
                            </div>
                          )}
                        {targetAdapterID === "xray" &&
                          (value.kind === "url-test" ||
                            value.kind === "load-balance") &&
                          !dynamicEnabled && (
                            <label className="grid min-w-0 gap-1.5 text-xs font-medium text-muted-foreground">
                              探测全部失败时备用连接
                              <ChoiceSelect
                                clearable
                                className="text-foreground"
                                value={
                                  value.xrayFallbackEndpointId
                                    ? `endpoint:${value.xrayFallbackEndpointId}`
                                    : undefined
                                }
                                placeholder="不设置"
                                aria-label="探测全部失败时备用连接"
                                options={[
                                  ...xrayFallbackOptions.map((option) => ({
                                    value: option.value,
                                    label: option.label,
                                  })),
                                ]}
                                onValueChange={(selected) => {
                                  const fallback = selected
                                    ? parseAction(selected)
                                    : undefined;
                                  onChange(
                                    {
                                      ...value,
                                      xrayFallbackEndpointId:
                                        fallback?.kind === "endpoint"
                                          ? fallback.ref
                                          : undefined,
                                    },
                                    fallback?.kind === "endpoint"
                                      ? [fallback]
                                      : undefined,
                                  );
                                }}
                              />
                              <span className="text-[11px] font-normal text-muted-foreground">
                                仅当组内全部节点探测不可用时，Xray 才会切换到此兜底连接。
                              </span>
                            </label>
                          )}
                      </div>
                    ),
                  },
                ].map((section) => (
                  <AccordionItem
                    key={section.key}
                    value={String(section.key)}
                    className="border-b-0"
                  >
                    <AccordionTrigger className="py-2 text-sm font-semibold text-foreground">
                      {section.label}
                    </AccordionTrigger>
                    <AccordionContent
                      forceMount
                      className="pb-2 data-[state=closed]:hidden"
                    >
                      {section.children}
                    </AccordionContent>
                  </AccordionItem>
                ))}
              </Accordion>
            </div>
          )}
        </div>
      </div>

      {/* Step 3: Quiet Usage Reference Strip */}
      {usage}

      {/* Step 4: Unified Restrained Footer Bar */}
      {(onRemove || onCollapse || onMoveUp || onMoveDown) && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border/60 pt-3">
          <div className="flex flex-wrap items-center gap-1.5">
            {onRemove && (
              <ActionButton
                className="remove-inline min-h-8 whitespace-nowrap text-destructive hover:bg-destructive/10 hover:text-destructive"
                onClick={onRemove}
                leadingIcon={<Trash2 aria-hidden="true" className="size-3.5" />}
                variant="ghost"
                size="sm"
              >
                移除策略组
              </ActionButton>
            )}
            {(onMoveUp || onMoveDown) && (
              <div className="flex items-center gap-0.5 pl-1">
                {onMoveUp && (
                  <ActionButton
                    className="h-8 w-8 min-h-8 min-w-8 p-0 text-muted-foreground"
                    aria-label={`上移策略组「${value.name}」`}
                    leadingIcon={<ArrowUp aria-hidden="true" className="size-3.5" />}
                    variant="ghost"
                    size="sm"
                    onClick={onMoveUp}
                  />
                )}
                {onMoveDown && (
                  <ActionButton
                    className="h-8 w-8 min-h-8 min-w-8 p-0 text-muted-foreground"
                    aria-label={`下移策略组「${value.name}」`}
                    leadingIcon={<ArrowDown aria-hidden="true" className="size-3.5" />}
                    variant="ghost"
                    size="sm"
                    onClick={onMoveDown}
                  />
                )}
              </div>
            )}
          </div>
          {onCollapse && (
            <ActionButton
              className="min-h-8 whitespace-nowrap"
              leadingIcon={<ChevronUp aria-hidden="true" className="size-3.5" />}
              variant="outline"
              size="sm"
              onClick={onCollapse}
            >
              收起
            </ActionButton>
          )}
        </div>
      )}
    </div>
  );
}
