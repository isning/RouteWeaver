import { useMemo, useState, type ReactNode } from "react";
import {
  ChevronRight,
  ChevronsDownUp,
  ChevronsUpDown,
  Globe,
  Layers,
  Link2,
  Plus,
  Scale,
  Search,
  ShieldCheck,
  SlidersHorizontal,
  Sparkles,
  X,
  Zap,
} from "lucide-react";
import { Button } from "@/components/ui/button";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import type { ActionOption } from "./ProfileActionReferences";
import { actionValue } from "./model";
import type { ActionRef, Group, Source } from "./types";

export const GROUP_KIND_META: Record<
  string,
  {
    label: string;
    tileClass: string;
    Icon: typeof SlidersHorizontal;
  }
> = {
  manual: {
    label: "手动选择",
    tileClass: "border-primary/20 bg-primary/[0.07] text-primary",
    Icon: SlidersHorizontal,
  },
  "url-test": {
    label: "延迟优选",
    tileClass: "border-border bg-muted/60 text-foreground/70",
    Icon: Zap,
  },
  fallback: {
    label: "故障切换",
    tileClass: "border-border bg-muted/60 text-foreground/70",
    Icon: ShieldCheck,
  },
  "load-balance": {
    label: "负载均衡",
    tileClass: "border-border bg-muted/60 text-foreground/70",
    Icon: Scale,
  },
};

export function cleanMemberDisplay(
  member: ActionRef,
  rawLabel: string,
): { name: string; kindTag: string; tone: "group" | "node" | "direct" | "reject" } {
  if (member.kind === "direct") {
    return { name: "直连", kindTag: "内置", tone: "direct" };
  }
  if (member.kind === "reject") {
    return { name: "拒绝", kindTag: "内置", tone: "reject" };
  }
  if (member.kind === "group") {
    return {
      name: rawLabel.replace(/^策略组[\s：:]+/, "") || rawLabel,
      kindTag: "策略组",
      tone: "group",
    };
  }
  return {
    name: rawLabel.replace(/^(平台入口|平台线路|托管线路)[\s：:]+/, "") || rawLabel,
    kindTag: "节点",
    tone: "node",
  };
}

export interface GroupUsageItem {
  key: string;
  label: string;
}

export interface ProfileGroupManagerProps {
  groups: Group[];
  expandedGroups: string[];
  actions: ActionOption[];
  sources: Source[];
  automaticSummary: (group: Group) => string;
  getGroupUses: (groupID: string) => GroupUsageItem[];
  onToggleGroup: (groupID: string, open: boolean) => void;
  onSetExpandedGroups: (ids: string[]) => void;
  onAddGroup: () => void;
  renderGroupEditor: (group: Group, index: number, collapse: () => void) => ReactNode;
}

function dynamicConditionTokens(
  group: Group,
  sources: Source[],
): string[] {
  const filter = group.dynamic;
  if (filter == null) return [];
  const tokens: string[] = [];
  if (filter.sourceId) {
    const name = sources.find((s) => s.id === filter.sourceId)?.name;
    tokens.push(`来源：${name || "指定来源"}`);
  }
  if (filter.namePattern) tokens.push(`名称：${filter.namePattern}`);
  if (filter.protocol) tokens.push(`协议：${filter.protocol}`);
  if (filter.region) tokens.push(`地区：${filter.region}`);
  if (filter.tags?.length) tokens.push(`标签：${filter.tags.join("、")}`);
  if (!tokens.length) tokens.push("全部可用节点");
  return tokens;
}

export function ProfileGroupManager({
  groups,
  expandedGroups,
  actions,
  sources,
  automaticSummary,
  getGroupUses,
  onToggleGroup,
  onSetExpandedGroups,
  onAddGroup,
  renderGroupEditor,
}: ProfileGroupManagerProps) {
  const [query, setQuery] = useState("");
  const [kindFilter, setKindFilter] = useState<string>("all");

  const actionLabelByValue = useMemo(() => {
    const map = new Map<string, string>();
    for (const a of actions) {
      map.set(a.value, typeof a.label === "string" ? a.label : a.value);
    }
    return map;
  }, [actions]);

  const kindCounts = useMemo(() => {
    const counts: Record<string, number> = { all: groups.length };
    for (const g of groups) {
      counts[g.kind] = (counts[g.kind] || 0) + 1;
    }
    return counts;
  }, [groups]);

  const filteredGroups = useMemo(() => {
    const q = query.trim().toLowerCase();
    return groups
      .map((group, index) => ({ group, index }))
      .filter(({ group }) => {
        if (kindFilter !== "all" && group.kind !== kindFilter) return false;
        if (!q) return true;
        if ((group.name || "").toLowerCase().includes(q)) return true;
        const memberMatch = group.members.some((m) =>
          (actionLabelByValue.get(actionValue(m)) || "").toLowerCase().includes(q),
        );
        if (memberMatch) return true;
        return getGroupUses(group.id).some((u) => u.label.toLowerCase().includes(q));
      });
  }, [groups, query, kindFilter, actionLabelByValue, getGroupUses]);

  const allExpanded =
    groups.length > 0 && groups.every((g) => expandedGroups.includes(g.id));

  if (!groups.length) {
    return (
      <div className="profile-group-empty flex flex-col items-center justify-center gap-3 rounded-lg border border-dashed bg-muted/20 px-6 py-10 text-center">
        <p className="text-sm text-muted-foreground">暂无策略组</p>
        <ActionButton
          className="whitespace-nowrap"
          leadingIcon={<Plus aria-hidden="true" />}
          onClick={onAddGroup}
          variant="outline"
        >
          添加策略组
        </ActionButton>
      </div>
    );
  }

  return (
    <div className="space-y-3">
      {/* Top Toolbar */}
      <div className="profile-group-toolbar flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm font-medium text-muted-foreground">
          共 {groups.length} 个策略组
        </p>
        <div className="flex flex-wrap items-center gap-2">
          {groups.length > 1 && (
            <ActionButton
              className="whitespace-nowrap"
              leadingIcon={
                allExpanded ? (
                  <ChevronsDownUp aria-hidden="true" className="size-4" />
                ) : (
                  <ChevronsUpDown aria-hidden="true" className="size-4" />
                )
              }
              onClick={() =>
                onSetExpandedGroups(allExpanded ? [] : groups.map((g) => g.id))
              }
              variant="outline"
            >
              {allExpanded ? "全部收起" : "全部展开"}
            </ActionButton>
          )}
          <ActionButton
            className="whitespace-nowrap"
            leadingIcon={<Plus aria-hidden="true" />}
            onClick={onAddGroup}
            variant="outline"
          >
            添加策略组
          </ActionButton>
        </div>
      </div>

      {/* Search + Strategy Filter Bar */}
      {groups.length > 1 && (
        <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/25 p-2.5">
          <div className="relative min-w-[200px] flex-1">
            <Search
              aria-hidden="true"
              className="pointer-events-none absolute left-2.5 top-1/2 size-3.5 -translate-y-1/2 text-muted-foreground"
            />
            <Input
              aria-label="搜索策略组"
              className="min-h-9 pl-8 pr-8 text-xs"
              placeholder="搜索策略组名称、成员或引用位置…"
              value={query}
              onChange={(e) => setQuery(e.target.value)}
            />
            {query && (
              <button
                type="button"
                aria-label="清除策略组搜索"
                className="absolute right-2 top-1/2 -translate-y-1/2 text-muted-foreground hover:text-foreground"
                onClick={() => setQuery("")}
              >
                <X className="size-3.5" />
              </button>
            )}
          </div>
          <div
            className="flex flex-wrap items-center gap-1"
            role="group"
            aria-label="按策略筛选"
          >
            <Button
              type="button"
              size="sm"
              variant={kindFilter === "all" ? "secondary" : "ghost"}
              className="h-8 shrink-0 rounded-md px-3 text-xs whitespace-nowrap"
              onClick={() => setKindFilter("all")}
            >
              全部 ({kindCounts.all})
            </Button>
            {(["manual", "url-test", "fallback", "load-balance"] as const)
              .filter((k) => (kindCounts[k] || 0) > 0)
              .map((k) => (
                <Button
                  key={k}
                  type="button"
                  size="sm"
                  variant={kindFilter === k ? "secondary" : "ghost"}
                  className="h-8 shrink-0 rounded-md px-3 text-xs whitespace-nowrap"
                  onClick={() => setKindFilter(k)}
                >
                  {GROUP_KIND_META[k].label} ({kindCounts[k]})
                </Button>
              ))}
          </div>
        </div>
      )}

      {/* Calm, Scannable Group List */}
      <div className="overflow-hidden rounded-lg border bg-card">
        {filteredGroups.length === 0 ? (
          <div className="px-4 py-8 text-center text-sm text-muted-foreground">
            没有匹配的策略组
          </div>
        ) : (
          filteredGroups.map(({ group, index }) => {
            const isOpen = expandedGroups.includes(group.id);
            const meta = GROUP_KIND_META[group.kind] || {
              label: group.kind,
              tileClass: "border-border bg-muted/50 text-muted-foreground",
              Icon: SlidersHorizontal,
            };
            const StrategyIcon = meta.Icon;
            const uses = getGroupUses(group.id);
            const isDefaultTarget = uses.some((u) => u.label === "用于默认流量");
            const autoText = automaticSummary(group);
            const isDynamic = group.dynamic != null;
            const dynamicTokens = dynamicConditionTokens(group, sources);
            const members = group.members.map((m) =>
              cleanMemberDisplay(
                m,
                actionLabelByValue.get(actionValue(m)) || "候选连接暂不可用",
              ),
            );

            return (
              <details
                key={group.id}
                className="group border-t first:border-t-0 transition-colors open:bg-background"
                open={isOpen}
                onToggle={(event) => {
                  onToggleGroup(group.id, event.currentTarget.open);
                }}
              >
                <summary className="grid cursor-pointer list-none items-center gap-3 px-4 py-3.5 transition-colors hover:bg-muted/35 focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-inset focus-visible:ring-ring [&::-webkit-details-marker]:hidden lg:grid-cols-[minmax(220px,1.05fr)_minmax(0,1.5fr)_auto]">
                  {/* Zone 1: Focal Point — Strategy Icon Tile + Bold Name + Clean Short Subtitle */}
                  <div className="flex min-w-0 items-center gap-3">
                    <span
                      aria-hidden="true"
                      className={`flex size-9 shrink-0 items-center justify-center rounded-lg border ${meta.tileClass}`}
                    >
                      <StrategyIcon className="size-4" />
                    </span>
                    <div className="min-w-0 flex-1 space-y-0.5">
                      <div className="flex items-center gap-2">
                        <span className="truncate text-sm font-semibold tracking-tight text-foreground">
                          {group.name || "未命名策略组"}
                        </span>
                        {isDefaultTarget && (
                          <span className="inline-flex shrink-0 items-center rounded-md bg-primary/12 px-1.5 py-0.5 text-[11px] font-medium text-primary">
                            默认流量
                          </span>
                        )}
                      </div>
                      <Metadata className="gap-x-2.5 gap-y-0.5 text-xs text-muted-foreground">
                        <MetadataItem>
                          {meta.label}
                          <span className="sr-only">{`，${group.members.length} 个固定候选`}</span>
                        </MetadataItem>
                        {group.members.length > 0 && (
                          <MetadataItem>{group.members.length} 个固定成员</MetadataItem>
                        )}
                        {isDynamic && (
                          <MetadataItem className="text-success">
                            自动包含
                          </MetadataItem>
                        )}
                        <span className="sr-only">{autoText}</span>
                      </Metadata>
                    </div>
                  </div>

                  {/* Zone 2: Clean Member & Dynamic Filter Tokens */}
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5 pl-12 lg:pl-0">
                    {members.length > 0 && (
                      <>
                        {members.slice(0, 4).map((m, idx) => (
                          <span
                            key={`${group.id}-m-${idx}`}
                            className="inline-flex max-w-[160px] items-center gap-1.5 rounded-md bg-muted/55 px-2 py-0.5 text-xs text-foreground/85"
                          >
                            {m.tone === "group" ? (
                              <Layers
                                aria-hidden="true"
                                className="size-3 shrink-0 text-primary/70"
                              />
                            ) : m.tone === "node" ? (
                              <Globe
                                aria-hidden="true"
                                className="size-3 shrink-0 text-muted-foreground/75"
                              />
                            ) : (
                              <span
                                aria-hidden="true"
                                className={`size-1.5 shrink-0 rounded-full ${
                                  m.tone === "direct" ? "bg-success" : "bg-destructive"
                                }`}
                              />
                            )}
                            <span className="truncate">{m.name}</span>
                          </span>
                        ))}
                        {members.length > 4 && (
                          <span className="px-1 text-xs font-medium tabular-nums text-muted-foreground">
                            +{members.length - 4}
                          </span>
                        )}
                      </>
                    )}
                    {isDynamic &&
                      dynamicTokens.map((token, idx) => (
                        <span
                          key={`${group.id}-dyn-${idx}`}
                          className="inline-flex max-w-[220px] items-center gap-1 rounded-md border border-success/20 bg-success/[0.07] px-2 py-0.5 text-xs text-success"
                        >
                          <Sparkles
                            aria-hidden="true"
                            className="size-3 shrink-0 opacity-80"
                          />
                          <span className="truncate">{token}</span>
                        </span>
                      ))}
                    {members.length === 0 && !isDynamic && (
                      <span className="text-xs text-muted-foreground/70">
                        尚未选择固定成员
                      </span>
                    )}
                  </div>

                  {/* Zone 3: Quiet Impact Counter + Expand Chevron */}
                  <div className="flex shrink-0 items-center justify-between gap-3 pl-12 lg:justify-end lg:pl-0">
                    {uses.length > 0 ? (
                      <span
                        title={uses.map((u) => u.label).join("；")}
                        className="inline-flex items-center gap-1 text-xs text-muted-foreground"
                      >
                        <Link2 aria-hidden="true" className="size-3 shrink-0 opacity-70" />
                        <span className="tabular-nums">
                          {uses.length === 1 && isDefaultTarget
                            ? "默认去向"
                            : `被 ${uses.length} 处引用`}
                        </span>
                      </span>
                    ) : (
                      <span className="text-xs text-muted-foreground/55">
                        未引用
                        <span className="sr-only">（尚未用于流量分配）</span>
                      </span>
                    )}
                    <ChevronRight
                      aria-hidden="true"
                      className="size-4 shrink-0 text-muted-foreground/70 transition-transform duration-150 group-open:rotate-90"
                    />
                  </div>
                </summary>

                <div className="border-t bg-muted/15 px-4 py-4 sm:px-5">
                  {renderGroupEditor(group, index, () =>
                    onToggleGroup(group.id, false),
                  )}
                </div>
              </details>
            );
          })
        )}
      </div>
    </div>
  );
}
