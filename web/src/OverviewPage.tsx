import { ChoiceSelect } from "./ui-patterns/choice-select";
import { DailyUsageChart, RouteUsageChart } from "./OverviewCharts";
import { OverviewActions } from "./OverviewActions";
import { SubscriptionFetchDetails, hasRecentNewFetchSource } from "./SubscriptionFetchDetails";
import type { FetchHistory } from "./SubscriptionFetchAlerts";
import { Metadata, MetadataItem } from "@/ui-patterns/metadata";
import {
  Table,
  TableHeader,
  TableBody,
  TableRow,
  TableHead,
  TableCell,
} from "@/components/ui/table";
import { useContext, useEffect, useState } from "react";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowRight, ChevronRight, Database, FileSpreadsheet, Layers, Link2, RefreshCw } from "lucide-react";
import type { RuleResource, Source } from "./types";
import { request, list } from "./api";
import { policyStatus, policyStatusLabel } from "./access-policy-model";
import { quotaForecastText } from "./quota-forecast";
import type { Overview, Output } from "./types";
import { bitrateLabel, bytesLabel, dateLabel } from "./model";
import { InlineEmpty, PageHeader, QueryState } from "./components";
import { WorkspaceHistoryContext } from "./SubscriptionContext";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
  CardDescription,
  CardAction,
} from "@/components/ui/card";
import { ActionButton } from "@/ui-patterns/actions";
import { Progress } from "@/components/ui/progress";
import { Badge } from "@/components/ui/badge";
export interface PersonalInsights {
  availableWindowDays?: number;
  asOf: string;
  timezone: string;
  daily: { date: string; rawBytes: number; weightedBytes: number; hasData?: boolean }[];
  routes: { routeId: string; rawBytes: number; weightedBytes: number }[];
  admission: {
    available: boolean;
    asOf: string;
    maxLeaseSeconds: number;
    onlineIps: string[];
    connections?: {
      ip: string;
      outputId?: string;
      activeStreams: number;
      lastConfirmedAt?: string;
    }[];
    activeStreams: number;
  };
  ipMetadata?: {
    available: boolean;
    sources: { kind: string; databaseType: string; builtAt: string; attribution?: string; attributionURL?: string }[];
    items: {
      ip: string;
      status: "available" | "not-found" | "non-public" | "unavailable";
      countryCode?: string;
      asn?: number;
      organization?: string;
    }[];
    truncated: boolean;
  };
  limits: {
    onlineIpLimit: number;
    connectionLimit: number;
    entryRateBps: number;
  };
}
export function OverviewPage() {
  const [usageDays, setUsageDays] = useState(14);
  const [clockTick, setNow] = useState(Date.now);
  // Query updates can arrive between minute ticks; compare with render time.
  const now = Math.max(clockTick, Date.now());
  useEffect(() => {
    const timer = setInterval(() => setNow(Date.now()), 60_000);
    return () => clearInterval(timer);
  }, []);
  const queryClient = useQueryClient();
  const history = useContext(WorkspaceHistoryContext);
  const go = (hash: string) =>
    history?.current ? history.current.navigate(hash) : (location.hash = hash);
  const overview = useQuery({
    queryKey: ["overview"],
    queryFn: () => request<Overview>("/me/overview"),
    refetchInterval: query => query.state.data?.quotaForecast?.available === true ? 60_000 : false,
  });
  const outputs = useQuery({
    queryKey: ["outputs"],
    queryFn: () => list<Output>("/me/outputs"),
  });
  const insights = useQuery({
    queryKey: ["personal-insights"],
    queryFn: async () => ({
      ...(await request<PersonalInsights>("/me/insights?days=30")),
      availableWindowDays: 30,
    }),
    staleTime: 30_000,
  });
  const fetches = useQuery({
    queryKey: ["subscription-fetches"],
    queryFn: () => request<FetchHistory>("/me/subscription-fetches"),
    staleTime: 30_000,
  });
  const usage = useQuery({
    queryKey: ["output-usage"],
    queryFn: () =>
      request<{
        asOf: string;
        period: "current-cycle";
        windowStart: string;
        windowEnd: string;
        complete: boolean;
        outputs: {
          outputId: string;
          rawBytes: number;
          weightedBytes: number;
        }[];
        unattributedRawBytes: number;
        unattributedWeightedBytes: number;
      }>("/me/output-usage"),
    staleTime: 30_000,
  });
  const data = overview.data,
    detail = insights.data;
  const used = data?.accountingPending ? undefined : data?.usage?.weightedBytes;
  const remaining =
    data && used !== undefined
      ? Math.max(0, data.quotaBytes - used)
      : undefined;
  const forecastText = data && overview.isSuccess && !overview.isFetching && !overview.isPaused
    ? quotaForecastText(data, Date.now()) : null;
  const names = new Map((data?.routes ?? []).map((r) => [r.id, r.name]));
  const daily = detail?.daily?.slice(-usageDays) ?? [];
  const observed = daily.filter(day => day.hasData === true || (day.hasData === undefined && (day.rawBytes > 0 || day.weightedBytes > 0)));
  const showDaily = (detail?.daily?.filter(day => day.hasData === true || (day.hasData === undefined && (day.rawBytes > 0 || day.weightedBytes > 0))).length ?? 0) >= 3;
  const average = observed.length ? observed.reduce((sum, day) => sum + day.weightedBytes, 0) / observed.length : undefined;
  const outputNames = new Map(outputs.data?.map((output) => [output.id, output.name]));
  const connectionsByIP = new Map<string, NonNullable<PersonalInsights["admission"]["connections"]>>();
  for (const row of detail?.admission?.connections ?? []) {
    const rows = connectionsByIP.get(row.ip) ?? [];
    rows.push(row);
    connectionsByIP.set(row.ip, rows);
  }
  const online = detail?.admission?.available === true;
  const onlineSnapshotStale = insights.isError || insights.isPaused;
  const count = online ? (detail?.admission?.onlineIps?.length ?? 0) : 0;
  const limit = detail?.limits?.onlineIpLimit ?? 0;
  const palette = [
    "bg-primary",
    "bg-primary/75",
    "bg-primary/50",
    "bg-primary/30",
    "bg-muted-foreground/35",
  ];
  const usageReady =
    usage.isSuccess &&
    usage.data.complete === true &&
    usage.data.period === "current-cycle";
  const measured = new Map(
    usageReady
      ? (usage.data.outputs ?? []).map((row) => [row.outputId, row.rawBytes])
      : [],
  );
  const outputRows = (outputs.data ?? []).map((output) => ({
    ...output,
    historical: false,
    rawBytes: usageReady
      ? (measured.get(output.id) ??
        (output.trafficAttribution === "independent-managed" ? 0 : undefined))
      : undefined,
  }));
  if (usageReady && outputs.isSuccess) {
    for (const row of usage.data.outputs ?? [])
      if (!outputs.data.some((output) => output.id === row.outputId))
        outputRows.push({
          id: row.outputId,
          name: `已停用订阅（${row.outputId.slice(-8)}）`,
          profileId: "",
          target: { adapterId: "", version: "" },
          mode: "full",
          status: "revoked",
          historical: true,
          rawBytes: row.rawBytes,
        });
    outputRows.sort((a, b) => (b.rawBytes ?? -1) - (a.rawBytes ?? -1));
  }
  const visibleOutputRows = outputRows.slice(0, 6);
  const largestOutputUsage = Math.max(0, ...outputRows.map((output) => output.rawBytes ?? 0));
  return (
    <div className="@container/overview w-full space-y-6" data-testid="personal-overview">
      <PageHeader
        title="概览"
        action={
          <ActionButton variant="outline" onClick={() => go("#subscriptions")}>
            管理全部订阅
          </ActionButton>
        }
      />
      <OverviewActions go={go} overview={overview.isSuccess && !overview.isFetching && !overview.isPaused ? data : undefined} now={now} />
      {(() => {
        const cachedSources = queryClient.getQueryData<Source[]>(["sources"]);
        const cachedResources = queryClient.getQueryData<RuleResource[]>(["resources"]);
        const quickLinks = [
          {
            label: "我的订阅",
            href: "#subscriptions",
            icon: Link2,
            count: outputs.isSuccess ? outputs.data.length : undefined,
          },
          {
            label: "订阅来源",
            href: "#sources",
            icon: Database,
            count: cachedSources ? cachedSources.length : undefined,
          },
          {
            label: "规则资源",
            href: "#resources",
            icon: FileSpreadsheet,
            count: cachedResources ? cachedResources.length : undefined,
          },
          {
            label: "模板与预设",
            href: "#templates",
            icon: Layers,
            count: undefined,
          },
        ];
        return (
          <nav
            aria-label="常用资源快捷入口"
            className="grid overflow-hidden rounded-lg border border-border/80 bg-card divide-y sm:grid-cols-2 sm:divide-y-0 lg:grid-cols-4 lg:divide-x"
          >
            {quickLinks.map((item, idx) => {
              const Icon = item.icon;
              return (
                <button
                  key={item.href}
                  type="button"
                  onClick={() => go(item.href)}
                  className={`flex min-h-12 items-center justify-between gap-3 px-4 py-3 text-left text-sm transition-colors hover:bg-muted/45 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-ring ${idx >= 2 ? "sm:border-t lg:border-t-0" : ""} ${idx % 2 === 1 ? "sm:border-l lg:border-l-0" : ""}`}
                >
                  <span className="flex min-w-0 items-center gap-2.5">
                    <Icon aria-hidden="true" className="size-4 shrink-0 text-primary" />
                    <span className="truncate font-medium text-foreground">{item.label}</span>
                    {item.count !== undefined && (
                      <span className="rounded-full bg-muted px-2 py-0.5 text-xs font-normal tabular-nums text-muted-foreground">
                        {item.count}
                      </span>
                    )}
                  </span>
                  <ChevronRight aria-hidden="true" className="size-4 shrink-0 text-muted-foreground" />
                </button>
              );
            })}
          </nav>
        );
      })()}
      <div
        className="grid gap-6 @min-[52rem]/overview:grid-cols-3"
        data-testid="overview-primary-grid"
        id="overview-account-details"
        tabIndex={-1}
      >
        <Card className="min-w-0 rounded-lg shadow-none @min-[52rem]/overview:col-span-2">
          <QueryState
            loading={overview.isPending}
            paused={overview.isPaused}
            error={overview.error}
            retry={() => overview.refetch()}
            loadingLayout="summary"
          >
            {data && (
              <>
                <CardHeader>
                  <CardTitle
                    role="heading"
                    aria-level={2}
                    className="text-sm font-medium text-muted-foreground"
                  >
                    本周期剩余额度
                  </CardTitle>
                  {(data.entitlement?.serviceName || data.service?.name) && (
                    <CardDescription>
                      {data.entitlement?.serviceName || data.service?.name}
                    </CardDescription>
                  )}
                  {data.status !== "active" && <CardAction>
                    {Object.hasOwn(policyStatus, data.status) ? (
                      <Badge variant="secondary">
                        {policyStatus[data.status]}
                      </Badge>
                    ) : <Badge variant="secondary">{policyStatusLabel(data.status)}</Badge>}
                  </CardAction>}
                </CardHeader>
                <CardContent className="flex flex-1 flex-col justify-between gap-6">
                  <div className={showDaily ? "mb-6" : "flex flex-1 flex-col justify-between gap-6"}>
                    <div>
                      <div className="mb-3 flex flex-wrap items-end justify-between gap-4">
                        <p className="text-5xl leading-none font-semibold tracking-tight tabular-nums">
                          {data.quotaBytes === 0
                            ? "不限额"
                            : bytesLabel(remaining)}
                        </p>
                        {used !== undefined && data.quotaBytes > 0 && (() => {
                          const usedPct = Math.min(100, Math.round((used / data.quotaBytes) * 100));
                          return (
                            <Badge
                              variant="secondary"
                              className={
                                usedPct >= 85
                                  ? "border-warning/30 bg-warning/10 text-warning"
                                  : undefined
                              }
                            >
                              本周期已用 {usedPct}%
                            </Badge>
                          );
                        })()}
                      </div>
                      {data.quotaBytes > 0 && used !== undefined && (
                        <Progress
                          className="mb-3 h-2.5"
                          value={Math.min(100, (used / data.quotaBytes) * 100)}
                          aria-label="本周期已用额度比例"
                        />
                      )}
                      {forecastText && <p aria-label="额度使用预测" className="text-xs text-muted-foreground">{forecastText}</p>}
                    </div>
                    <div>
                      <dl className={showDaily ? "grid grid-cols-2 gap-4 pt-2 sm:grid-cols-4" : "grid grid-cols-2 gap-4 border-t pt-4 sm:grid-cols-4"}>
                        <div>
                          <dt className="text-xs text-muted-foreground">
                            已用（按倍率）
                          </dt>
                          <dd className="mt-1 text-lg font-semibold tracking-tight tabular-nums">
                            {bytesLabel(used)}
                          </dd>
                          <dd className="text-xs text-muted-foreground">
                            {data.quotaBytes
                              ? `共 ${bytesLabel(data.quotaBytes)}`
                              : "总额度不限"}
                          </dd>
                        </div>
                        <div>
                          <dt className="text-xs text-muted-foreground">
                            实际流量
                          </dt>
                          <dd className="mt-1 text-lg font-semibold tracking-tight tabular-nums">
                            {bytesLabel(data.usage?.rawBytes)}
                          </dd>
                        </div>
                        <div>
                          <dt className="text-xs text-muted-foreground">
                            下次重置
                          </dt>
                          <dd className="mt-1 text-lg font-semibold tracking-tight tabular-nums">
                            {data.cycle?.nextReset
                              ? resetCountdown(data.cycle.nextReset)
                              : data.cycle
                                ? "不自动重置"
                                : "尚未设置"}
                          </dd>
                          {data.cycle?.nextReset && (
                            <dd className="text-xs text-muted-foreground">
                              {dateLabel(
                                data.cycle.nextReset,
                                data.cycle.timezone,
                              )}{" "}
                              <span>
                                {data.cycle.timezone === "Asia/Shanghai"
                                  ? "UTC+8"
                                  : data.cycle.timezone}
                              </span>
                            </dd>
                          )}
                        </div>
                        <div>
                          <dt className="text-xs text-muted-foreground">
                            服务到期
                          </dt>
                          <dd className="mt-1 text-lg font-semibold tracking-tight tabular-nums">
                            {dateLabel(
                              data.entitlement?.expiresAt || data.user?.expiresAt,
                            )}
                          </dd>
                        </div>
                      </dl>
                      {data.accountingPending && (
                        <p
                          role="status"
                          className="mt-3 text-sm text-muted-foreground"
                        >
                          额度正在同步，稍后更新。
                        </p>
                      )}
                    </div>
                  </div>
                  {showDaily && <section
                    aria-labelledby="home-daily"
                    className="border-t pt-5"
                  >
                    <div className="flex flex-wrap items-center justify-between gap-3">
                      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
                        <h3 id="home-daily" className="text-sm font-medium">
                          近 {usageDays} 天每日用量
                        </h3>
                        <p className="text-xs tabular-nums text-muted-foreground">
                          {average !== undefined
                            ? `有记录日均 ${bytesLabel(average)}`
                            : "日均用量暂不可用"}
                        </p>
                      </div>
                      <div className="w-32"><ChoiceSelect aria-label="每日用量时间跨度" value={usageDays} onValueChange={value => setUsageDays(value ?? 14)} options={[{value:7,label:"近 7 天"},{value:14,label:"近 14 天"},{value:30,label:"近 30 天",disabled:detail?.availableWindowDays === 14}]} /></div>
                    </div>
                    <QueryState
                      loading={insights.isPending}
                      paused={insights.isPaused}
                      error={insights.error}
                      retry={() => insights.refetch()}
                      loadingLayout="summary"
                    >
                      {detail && (
                        <>
                          {observed.length ? <DailyUsageChart daily={observed} timezone={detail.timezone} /> : <p className="py-6 text-sm text-muted-foreground">所选时段暂无用量记录</p>}
                        </>
                      )}
                    </QueryState>
                  </section>}
                </CardContent>
              </>
            )}
          </QueryState>
        </Card>
        <Card className="min-w-0 rounded-lg shadow-none">
          <CardHeader>
            <CardTitle
              role="heading"
              aria-level={2}
              className="text-sm font-medium text-muted-foreground"
            >
              在线设备
            </CardTitle>
            <CardDescription>
              按在线 IP 计
              {online && (() => { const tz = detail!.timezone || "UTC+8"; return <>，截至 <time dateTime={detail!.admission.asOf} title={`${dateLabel(detail!.admission.asOf, tz)} ${tz}`}>{relativeTime(detail!.admission.asOf)}</time></>; })()}
            </CardDescription>
            <CardAction className="self-center">
              <ActionButton
                size="icon"
                variant="ghost"
                aria-label="刷新在线情况"
                pending={insights.isFetching}
                leadingIcon={<RefreshCw className="size-4" aria-hidden="true" />}
                onClick={() => insights.refetch()}
              />
            </CardAction>
          </CardHeader>
          <CardContent className="flex flex-1 flex-col justify-between gap-4">
            {online && detail ? (
              <>
                <div className="space-y-4">
                  {onlineSnapshotStale && <p role="status" className="text-sm text-muted-foreground">{insights.isPaused ? "网络已断开，以下为上次读取的在线情况。" : "刷新失败，以下为上次读取的在线情况。"}</p>}
                  <div>
                    <p className="mb-2 flex items-baseline gap-2">
                      <span className="text-4xl font-semibold tabular-nums">
                        {count}
                      </span>
                      <span className="text-sm text-muted-foreground">
                        / {limit || "不限"} 个 IP
                      </span>
                    </p>
                    {limit > 0 && (limit <= 20 ? (
                      <div aria-hidden="true" className="mb-2 flex gap-1">
                        {Array.from({ length: limit }, (_, i) => (
                          <span
                            key={i}
                            className={`h-2 flex-1 rounded-full ${i < count ? "bg-primary" : "bg-muted"}`}
                          />
                        ))}
                      </div>
                    ) : (
                      <Progress
                        className="mb-2 h-2"
                        value={Math.min(100, (count / limit) * 100)}
                        aria-label="在线 IP 使用比例"
                      />
                    ))}
                    {!onlineSnapshotStale && <p className="text-xs text-muted-foreground">
                      {limit
                        ? count >= limit
                          ? "已达到在线 IP 上限，新的 IP 暂时无法接入。"
                          : `再有 ${limit - count} 个新 IP 接入后，后来的设备将无法连接。`
                        : "当前服务不限制在线 IP 数量。"}
                    </p>}
                  </div>
                  {count > 0 ? (
                    <ul className="max-h-52 divide-y overflow-y-auto rounded-lg border">
                      {detail.admission.onlineIps.map((ip) => {
                        const metadata = detail.ipMetadata?.available === true
                          ? detail.ipMetadata.items.find((item) => item.ip === ip) : undefined;
                        const connections = connectionsByIP.get(ip) ?? [];
                        return (
                        <li
                          key={ip}
                          className="flex min-w-0 items-center gap-3 px-3 py-2.5 text-sm"
                        >
                          <span
                            aria-hidden="true"
                            className={`size-2 shrink-0 rounded-full ${onlineSnapshotStale ? "bg-muted-foreground" : "bg-success"}`}
                          />
                          <div className="min-w-0 flex-1">
                            <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
                              <span className="font-mono wrap-anywhere">{ip}</span>
                              {metadata?.status === "non-public" && <IPDetails item={metadata} />}
                            </div>
                            {connections.map((row, index) => (
                              <div key={row.outputId ? `output:${row.outputId}` : "shared"} className="mt-1 grid min-w-0 grid-cols-[minmax(0,1fr)_auto] items-baseline gap-x-3 text-xs text-muted-foreground">
                                <div className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
                                {index === 0 && detail.ipMetadata?.available === true && metadata?.status !== "non-public" && <IPDetails item={metadata} />}
                                <span className="min-w-0 wrap-anywhere">
                                  {row.outputId
                                    ? outputNames.get(row.outputId) || "未知订阅"
                                    : "未关联订阅"}
                                </span>
                                <span className="shrink-0 tabular-nums">{row.activeStreams} 个连接</span>
                                </div>
                                {row.lastConfirmedAt && (() => {
                                  const tz = detail.timezone || "UTC+8";
                                  const formatted = `最近确认：${dateLabel(row.lastConfirmedAt, tz)} ${tz}`;
                                  return (
                                    <time
                                      dateTime={row.lastConfirmedAt}
                                      title={formatted}
                                      aria-label={formatted}
                                      className="text-right whitespace-nowrap tabular-nums"
                                    >
                                      {connectionTime(row.lastConfirmedAt)}
                                    </time>
                                  );
                                })()}
                              </div>
                            ))}
                            {!connections.length && detail.ipMetadata?.available === true && metadata?.status !== "non-public" && (
                              <div className="mt-1"><IPDetails item={metadata} /></div>
                            )}
                          </div>
                        </li>
                      ); })}
                    </ul>
                  ) : (
                    <InlineEmpty className="py-3.5">暂无活跃 IP</InlineEmpty>
                  )}
                </div>
                <div className="space-y-3">
                  <dl className="grid grid-cols-2 gap-4 border-t pt-4">
                    <div>
                      <dt className="text-xs text-muted-foreground">并发连接</dt>
                      <dd className="mt-1 text-lg font-semibold tracking-tight tabular-nums">
                        {detail.admission.activeStreams} /{" "}
                        {detail.limits.connectionLimit || "不限"}
                      </dd>
                    </div>
                    <div>
                      <dt className="text-xs text-muted-foreground">速率上限</dt>
                      <dd className="mt-1 text-lg font-semibold tracking-tight tabular-nums">
                        {detail.limits.entryRateBps
                          ? bitrateLabel(detail.limits.entryRateBps)
                          : "不限"}
                      </dd>
                    </div>
                  </dl>
                  {(detail.ipMetadata?.sources ?? []).some((source) => source.attributionURL === "https://db-ip.com") && (
                    <p className="flex flex-wrap gap-x-3 gap-y-1 text-xs text-muted-foreground"><a href="https://db-ip.com" target="_blank" rel="noreferrer" className="underline underline-offset-2">IP Geolocation by DB-IP</a><a href="https://creativecommons.org/licenses/by/4.0/" target="_blank" rel="noreferrer" className="underline underline-offset-2">CC BY 4.0</a></p>
                  )}
                </div>
              </>
            ) : (
              <>
                <p role="status" className="text-sm text-muted-foreground">
                  {insights.isPending
                    ? "正在获取在线情况…"
                    : "在线情况暂不可用，请稍后刷新。"}
                </p>
                {insights.error && (
                  <ActionButton
                    className="mt-3"
                    variant="outline"
                    onClick={() => insights.refetch()}
                  >
                    重试
                  </ActionButton>
                )}
              </>
            )}
          </CardContent>
        </Card>
      </div>
      <div
        className="grid gap-6 @min-[52rem]/overview:grid-cols-3"
        data-testid="overview-secondary-grid"
      >
        <Card className="min-w-0 rounded-lg shadow-none @min-[52rem]/overview:col-span-2">
          <CardHeader className="grid-cols-[minmax(0,1fr)_auto] grid-rows-[auto_auto]">
            <CardTitle
              role="heading"
              aria-level={2}
              className="col-start-1 row-start-1 self-center text-base font-semibold"
            >
              用量最多的订阅
            </CardTitle>
            {!usageReady && outputRows.length > 0 && (
              <CardDescription className="col-span-2 col-start-1 row-start-2 flex flex-wrap items-center gap-2 sm:col-span-1">
                <span>用量暂不可用，以下不按用量排序。</span>
                {usage.isError && (
                  <ActionButton
                    size="sm"
                    variant="link"
                    className="h-auto p-0 text-xs"
                    aria-label="重试加载订阅用量"
                    onClick={() => usage.refetch()}
                  >
                    重试
                  </ActionButton>
                )}
              </CardDescription>
            )}
            <CardAction className="row-span-1 self-center sm:row-span-2 sm:self-start">
              <ActionButton
                variant="link"
                className="px-0"
                onClick={() => go("#subscriptions")}
              >
                {outputs.isSuccess
                  ? `全部 ${outputs.data.length} 个订阅`
                  : "全部订阅"}{" "}
                <ArrowRight aria-hidden="true" className="size-4" />
              </ActionButton>
            </CardAction>
          </CardHeader>
          <CardContent className="px-0">
            <QueryState
              loading={outputs.isPending}
              paused={outputs.isPaused}
              error={outputs.error}
              retry={() => outputs.refetch()}
              loadingLayout="table"
            >
              {!outputRows.length ? (
                <InlineEmpty className="mx-6">
                  <p className="text-sm font-medium text-foreground">
                    尚无客户端订阅
                  </p>
                  <p className="mt-1 text-sm text-muted-foreground">
                    创建订阅后，可按本周期流量查看各订阅的使用情况。
                  </p>
                  <div className="mt-4 flex flex-wrap items-center gap-2">
                    <ActionButton
                      size="sm"
                      variant="default"
                      onClick={() => go("#subscriptions")}
                    >
                      创建首个订阅
                    </ActionButton>
                    <ActionButton
                      size="sm"
                      variant="outline"
                      onClick={() => go("#sources")}
                    >
                      导入订阅来源
                    </ActionButton>
                  </div>
                </InlineEmpty>
              ) : (
                <Table
                  aria-label="订阅用量与最近拉取"
                  className="w-full table-fixed"
                  data-testid="top-subscriptions-table"
                >
                  <TableHeader className="border-y bg-muted/30">
                    <TableRow className="hover:bg-transparent">
                      <TableHead className="h-auto w-[32%] py-2 pl-4 text-xs text-muted-foreground">
                        订阅
                      </TableHead>
                      <TableHead className="h-auto w-[28%] py-2 text-xs text-muted-foreground">
                        本周期用量
                      </TableHead>
                      <TableHead className="hidden h-auto py-2 text-xs text-muted-foreground sm:table-cell">
                        最近拉取
                      </TableHead>
                      <TableHead className="h-auto w-[10.5rem] py-2 pr-4 text-right">
                        <span className="sr-only">操作</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {visibleOutputRows.map((output) => {
                      const last = fetches.data?.items?.find(
                        (item) => item.outputId === output.id,
                      );
                      return (
                        <TableRow key={output.id}>
                          <TableCell className="py-3 pl-4 whitespace-normal">
                            <p className="truncate text-sm font-medium" title={output.name}>
                              {output.name}
                            </p>
                            <p className="text-xs text-muted-foreground">
                              {output.status === "published" ? (
                                <span className="font-mono text-[11px]">{output.target.adapterId}</span>
                              ) : output.status === "draft" ? (
                                "草稿"
                              ) : (
                                "未发布"
                              )}
                            </p>
                          </TableCell>
                          <TableCell className="py-3 whitespace-normal">
                            {output.rawBytes !== undefined ? (
                              <div className="flex items-center gap-3" title={`本周期实际流量：${bytesLabel(output.rawBytes)}`}>
                                <div className="h-2 min-w-0 flex-1 overflow-hidden rounded-full bg-muted" aria-hidden="true">
                                  <div
                                    className="h-full rounded-full bg-primary"
                                    style={{ width: `${largestOutputUsage > 0 ? Math.max(0, output.rawBytes) / largestOutputUsage * 100 : 0}%` }}
                                  />
                                </div>
                                <span className="w-16 shrink-0 text-right text-xs tabular-nums">{bytesLabel(output.rawBytes)}</span>
                              </div>
                            ) : (
                              <p className="text-xs text-muted-foreground">{!usageReady ? "暂不可用" : "未单独计量"}</p>
                            )}
                          </TableCell>
                          <TableCell className="hidden py-3 whitespace-normal sm:table-cell">
                            {fetches.isPaused ? (
                              <p className="text-xs text-muted-foreground">等待网络恢复后读取</p>
                            ) : fetches.isError ? (
                              <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
                                暂不可用
                                <ActionButton
                                  size="sm"
                                  variant="link"
                                  className="h-auto p-0 text-xs"
                                  aria-label="重试加载拉取记录"
                                  onClick={() => fetches.refetch()}
                                >
                                  重试
                                </ActionButton>
                              </span>
                            ) : last ? (
                              <>
                                <p className="flex flex-wrap items-center gap-1.5 text-xs" title={dateLabel(last.at)}>
                                  {relativeTime(last.at)}
                                  {fetches.data && hasRecentNewFetchSource(fetches.data, output.id, now) && <Badge variant="outline" className="border-warning/30 bg-warning/10 px-1.5 text-xs text-warning" title="近 24 小时检测到的新拉取 IP">新 IP</Badge>}
                                </p>
                                {fetches.data && <SubscriptionFetchDetails history={fetches.data} outputId={output.id} now={now} />}
                              </>
                            ) : (
                              <p className="text-xs text-muted-foreground">
                                {fetches.isPending ? "正在读取…" : "暂无拉取记录"}
                              </p>
                            )}
                          </TableCell>
                          <TableCell className="py-3 pr-4 text-right">
                            <div className="inline-flex items-center justify-end gap-1.5">
                              {output.status === "published" && !output.historical && (
                                <ActionButton
                                  size="sm"
                                  variant="outline"
                                  aria-label={`获取订阅 ${output.name}`}
                                  onClick={() =>
                                    go(
                                      `#subscriptions?access=${encodeURIComponent(output.id)}`,
                                    )
                                  }
                                >
                                  获取订阅
                                </ActionButton>
                              )}
                              {!output.historical && (
                                <ActionButton
                                  size="sm"
                                  variant="ghost"
                                  onClick={() =>
                                    go(
                                      `#subscriptions?output=${encodeURIComponent(output.id)}`,
                                    )
                                  }
                                >
                                  查看
                                </ActionButton>
                              )}
                            </div>
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              )}
              {usageReady && usage.data.unattributedRawBytes > 0 && (
                <p className="px-4 pt-3 text-xs text-muted-foreground">
                  另有 {bytesLabel(usage.data.unattributedRawBytes)}{" "}
                  未关联到具体订阅的流量。
                </p>
              )}

            </QueryState>
          </CardContent>
        </Card>
        <Card className="min-w-0 rounded-lg shadow-none">
          <CardHeader>
            <CardTitle
              role="heading"
              aria-level={2}
              className="text-base font-semibold"
            >
              线路用量
            </CardTitle>
            <CardDescription>展示本周期各线路的实际传输流量，扣减周期额度时将按线路倍率折算。</CardDescription>
          </CardHeader>
          <CardContent>
            <QueryState
              loading={insights.isPending}
              paused={insights.isPaused}
              error={insights.error}
              retry={() => insights.refetch()}
              loadingLayout="summary"
            >
              {detail && (
                <>
                  {detail.routes?.length ? (
                    <>
                      <RouteUsageChart routes={detail.routes} names={names} palette={palette} fallbackName={overview.isSuccess ? "历史线路" : "线路名称暂不可用"} />
                      <Table aria-label="线路用量" className="table-fixed">
                        <colgroup>
                          <col />
                          <col className="w-14" />
                          <col className="w-20" />
                        </colgroup>
                        <TableHeader className="sr-only">
                          <TableRow>
                            <TableHead>线路</TableHead>
                            <TableHead>倍率</TableHead>
                            <TableHead>实际流量</TableHead>
                          </TableRow>
                        </TableHeader>
                        <TableBody>
                          {detail.routes.map((r, i) => {
                            const route = data?.routes?.find(
                              (route) => route.id === r.routeId,
                            );
                            return (
                              <TableRow
                                key={r.routeId}
                                className="border-0 hover:bg-transparent"
                              >
                                <TableCell className="py-1.5 pl-0 whitespace-normal">
                                  <div className="flex min-w-0 items-center gap-3">
                                    <span
                                      aria-hidden="true"
                                      className={`size-2.5 shrink-0 rounded-md ${palette[i % palette.length]}`}
                                    />
                                    <span
                                      className="truncate"
                                      title={route?.name}
                                    >
                                      {route?.name ||
                                        (overview.isSuccess
                                          ? "历史线路"
                                          : "线路名称暂不可用")}
                                    </span>
                                  </div>
                                </TableCell>
                                <TableCell className="w-14 px-0 py-1.5 text-right text-xs text-muted-foreground">
                                  {route?.rateMicros !== undefined
                                    ? <Badge variant="secondary" className="rounded-md tabular-nums">{route.rateMicros / 1_000_000}×</Badge>
                                    : "—"}
                                </TableCell>
                                <TableCell
                                  className="w-20 py-1.5 pr-0 text-right text-sm tabular-nums"
                                  title={`扣除额度 ${bytesLabel(r.weightedBytes)}`}
                                >
                                  {bytesLabel(r.rawBytes)}
                                </TableCell>
                              </TableRow>
                            );
                          })}
                        </TableBody>
                      </Table>
                    </>
                  ) : (
                    <InlineEmpty>本周期暂无线路用量记录</InlineEmpty>
                  )}
                </>
              )}
            </QueryState>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

function resetCountdown(at: string) {
  const hours = Math.ceil((Date.parse(at) - Date.now()) / 3_600_000);
  if (!Number.isFinite(hours)) return "暂不可用";
  if (hours <= 0) return "等待重置";
  return `${Math.floor(hours / 24)} 天 ${hours % 24} 小时`;
}
function connectionTime(at: string) {
  const days = Math.floor((Date.now() - Date.parse(at)) / 86_400_000);
  return Number.isFinite(days) && days >= 1 ? `${days} 天前` : relativeTime(at);
}
function relativeTime(at: string) {
  const minutes = Math.floor((Date.now() - Date.parse(at)) / 60000);
  if (!Number.isFinite(minutes) || minutes < 0) return dateLabel(at);
  if (minutes < 1) return "刚刚";
  if (minutes < 60) return `${minutes} 分钟前`;
  if (minutes < 1440) return `${Math.floor(minutes / 60)} 小时前`;
  return dateLabel(at);
}

function IPDetails({
  item,
}: {
  item?: NonNullable<PersonalInsights["ipMetadata"]>["items"][number];
}) {
  if (!item || item.status === "unavailable")
    return (
      <p className="truncate text-xs text-muted-foreground">归属查询暂不可用</p>
    );
  if (item.status === "non-public")
    return (
      <Badge variant="secondary" className="shrink-0">
        {isPrivateIP(item.ip) ? "私有 IP" : "非公网 IP"}
      </Badge>
    );
  if (item.status !== "available")
    return <p className="truncate text-xs text-muted-foreground">归属未知</p>;
  const labels = [
    item.countryCode ? countryName(item.countryCode) : "国家/地区未知",
    item.organization || "网络组织未知",
    item.asn ? `AS${item.asn}` : "",
  ].filter(Boolean);
  return (
    <Metadata className="text-xs text-muted-foreground" title={labels.join("，")} >
      {labels.map(label => <MetadataItem key={label}>{label}</MetadataItem>)}
    </Metadata>
  );
}

// The API returns canonical, unmapped addresses. Only RFC 1918 and IPv6 ULA
// are private; loopback, link-local and other special ranges remain non-public.
function isPrivateIP(ip: string) {
  if (ip.includes(":")) return /^f[cd][0-9a-f]{2}:/i.test(ip);
  const octets = ip.split(".").map(Number);
  if (octets.length !== 4 || octets.some(n => !Number.isInteger(n) || n < 0 || n > 255)) return false;
  const [first, second] = octets;
  return first === 10 || (first === 172 && second >= 16 && second <= 31) || (first === 192 && second === 168);
}

function countryName(code: string) {
  try {
    const name = new Intl.DisplayNames(["zh-CN"], { type: "region" }).of(code);
    return name && name !== code ? `${name} (${code})` : code;
  } catch {
    return code;
  }
}
