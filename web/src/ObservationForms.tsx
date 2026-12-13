import { DiagnosticProviderInteger } from "./diagnostic-provider-integer";
import { exactDraftInteger } from "./draft-integer";
import { FieldSet, FieldLegend } from "@/components/ui/field";
import {
  Accordion,
  AccordionContent,
  AccordionItem,
  AccordionTrigger,
} from "@/components/ui/accordion";
import { Checkbox } from "@/components/ui/checkbox";
import { Input } from "@/components/ui/input";
import { Switch } from "@/components/ui/switch";
import { Textarea } from "@/components/ui/textarea";
import { ActionButton } from "@/ui-patterns/actions";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { AppField, AppForm, useForm, useWatch } from "@/ui-patterns/form";
import { Notice } from "@/ui-patterns/notice";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useId, useRef, useState } from "react";
import { toast } from "sonner";
import { post, request } from "./api";
import { ErrorNotice } from "./components";
import { dateLabel, newID } from "./model";
import { useUnsavedChanges } from "./navigation";
import {
  byteUnits,
  localDateInput,
  measuredBytes,
  observationPath,
  providerTimestamp,
  type NodeObservationView,
  type ObservationConfig,
} from "./observability-model";
import type { CoreInstance } from "./types";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
const units = Object.keys(byteUnits).map((value) => ({ value, label: value }));
export function ObservationConfigForm({
  initial,
  instances,
  onClose,
}: {
  initial: NodeObservationView;
  instances: CoreInstance[];
  onClose: () => void;
}) {
  const [form] = useForm();
  const formId = useId();
  const [dirty, setDirty] = useState(false);
  useUnsavedChanges(dirty);
  const providerEnabled =
    useWatch("providerEnabled", form) ?? !!initial.config.provider;
  const mode =
    useWatch(["provider", "mode"], form) ??
    initial.config.provider?.mode ??
    "limited";
  const explicitCycle =
    useWatch("providerCycleEnabled", form) ??
    !!initial.config.provider?.cycleId;
  const cycleEnabled = mode !== "unlimited" || explicitCycle;
  const client = useQueryClient(),
    message = toast;
  const { confirm: confirmDiscard } = useDiscardConfirmation(
    "ObservationForms-editor",
  );
  const { confirm: confirmPolicy, confirming: confirmingPolicy } =
    useDiscardConfirmation("provider-exhaustion-policy");
  const close = () => {
    if (save.isPending || confirmingPolicy) return;
    if (!dirty) return onClose();
    confirmDiscard(
      {
        title: "放弃未保存的采集与额度设置？",
        description: "当前输入尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => onClose(),
    );
  };
  const save = useMutation({
    mutationFn: async () => {
      const values = form.getFieldsValue(true);
      const p = values.provider;
      const allowance = exactDraftInteger(String(p.allowance ?? ""));
      if (values.providerEnabled && p.mode === "limited") {
        if (allowance === undefined)
          throw new Error("供应商额度请输入正整数，2.5 TB 可写为 2500 GB。");
        measuredBytes(String(allowance), p.unit);
      }
      const config: ObservationConfig = {
        revision: initial.config.revision,
        observerKind: "host-agent",
        observerInstanceId: "",
        billedInterfaces: values.billedInterfaces || [],
        provider: values.providerEnabled
          ? {
              name: p.name,
              mode: p.mode,
              allowance: p.mode === "limited" ? allowance! : 0,
              unit: p.unit,
              ...(p.mode !== "unlimited" || values.providerCycleEnabled
                ? {
                    cycleId: p.cycleId,
                    cycleStart: providerTimestamp(
                      p.cycleStart,
                      initial.config.provider?.cycleStart,
                    ),
                    cycleEnd: providerTimestamp(
                      p.cycleEnd,
                      initial.config.provider?.cycleEnd,
                    ),
                  }
                : {}),
              expiresAt: providerTimestamp(
                p.expiresAt,
                initial.config.provider?.expiresAt,
              ),
              notificationSource:
                p.mode === "unlimited" ? "none" : p.notificationSource,
              exhaustionAction:
                p.mode === "unlimited"
                  ? "advisory"
                  : p.exhaustionAction || "advisory",
            }
          : null,
      };
      return request<NodeObservationView>(
        `${observationPath(initial.nodeId)}/config`,
        { method: "PUT", body: JSON.stringify(config) },
      );
    },
    onSuccess: (value) => {
      client.setQueryData(["node-observation", initial.nodeId], value);
      message.success("采集与额度设置已保存");
      setDirty(false);
      onClose();
    },
  });
  return (
    <TaskDialog
      bodyProps={{ className: "space-y-5" }}
      title="采集与供应商额度"
      open
      pending={save.isPending}
      footer={
        <div className="w-full space-y-3">
          <p className="text-sm leading-relaxed text-muted-foreground">
            更换计费网卡或周期后，需要重新设置流量估算起点；更换周期会清除原周期的账单引用，保留用户流量账单。
            {providerEnabled &&
              "供应商用量单独记录，所选耗尽行为不自动更换线路。"}
          </p>
          <div className="flex flex-wrap justify-end gap-2">
            <ActionButton
              onClick={close}
              disabled={save.isPending}
              variant="outline"
            >
              取消
            </ActionButton>
            <ActionButton
              type="submit"
              form={formId}
              pending={save.isPending}
              variant="default"
            >
              保存采集与额度设置
            </ActionButton>
          </div>
        </div>
      }
      onOpenChange={(next) => {
        if (!next) close();
      }}
      size="lg"
    >
      <AppForm
        id={formId}
        form={form}
        disabled={save.isPending || confirmingPolicy}
        onValuesChange={() => setDirty(true)}
        onFinish={() => {
          if (save.isPending || confirmingPolicy) return;
          const p = form.getFieldValue("provider");
          if (
            providerEnabled &&
            mode === "limited" &&
            p?.exhaustionAction === "suspend-managed"
          ) {
            confirmPolicy(
              {
                title: `启用 ${initial.nodeId} 的托管连接暂停策略？`,
                description: (
                  <div className="space-y-2">
                    <p>该主机参与的托管线路将按以下边界执行暂停策略：</p>
                    <ul className="list-disc space-y-1 pl-4">
                      <li>额度耗尽、所选依据缺失或超过 15 分钟、周期失效时拒绝新连接及续期；现有连接按短租约结束。</li>
                      <li>手工账单记录不会自动刷新；更新有效用量或改回仅提醒可恢复后续准入。</li>
                      <li>已导出的外部代理凭据不受此策略控制，不自动切换出口。</li>
                      <li>启用后数据需支持此策略的控制平面版本；回退旧版本需启用前备份，关闭策略不会降级数据。</li>
                    </ul>
                  </div>
                ),
                confirmLabel: "确认启用并保存",
                cancelLabel: "返回修改",
              },
              () => save.mutate(),
            );
          } else save.mutate();
        }}
        initialValues={{
          ...initial.config,
          observerInstanceId: initial.config.observerInstanceId || undefined,
          providerEnabled: !!initial.config.provider,
          providerCycleEnabled: !!initial.config.provider?.cycleId,
          provider: {
            name: "",
            mode: "limited",
            unit: "GB",
            notificationSource: "none",
            exhaustionAction: "advisory",
            ...initial.config.provider,
            cycleId:
              initial.config.provider?.cycleId || newID("provider-cycle"),
            cycleStart: localDateInput(initial.config.provider?.cycleStart),
            cycleEnd: localDateInput(initial.config.provider?.cycleEnd),
            expiresAt: localDateInput(initial.config.provider?.expiresAt),
          },
        }}
      >
        <ErrorNotice error={save.error} />
        {initial.config.observerInstanceId && (
          <Notice tone="warning" title="采集方式将切换">
            保存后将改由服务器 Agent 采集，原资源历史与网卡用量基线会重新开始记录
          </Notice>
        )}
        <FieldSet className="min-w-0">
          <FieldLegend variant="label">主机采集</FieldLegend>
          <p className="text-sm text-muted-foreground">由此服务器的 Agent 统一上报资源数据</p>
          <AppField
            name="billedInterfaces"
            label="供应商计费网卡"
            description="只选择供应商统计的物理或公网网卡，不选择回环、容器或重复转发接口。"
            trigger="onValueChange"
          >
            <MultiChoice
              placeholder="选择或输入实际网卡名称"
              options={(initial.latest?.metrics.interfaces || []).map((i) => ({
                value: i.name,
                label: i.name,
              }))}
              creatable
            />
          </AppField>
        </FieldSet>
        <FieldSet className="min-w-0 border-t pt-4">
          <FieldLegend variant="label">供应商额度</FieldLegend>
          <AppField
            name="providerEnabled"
            label="记录供应商额度"
            trigger="onCheckedChange"
            valuePropName="checked"
          >
            <Switch />
          </AppField>
          {providerEnabled && (
            <>
              <AppField
                name={["provider", "name"]}
                label="供应商或服务名称"
                rules={[{ required: true }]}
              >
                <Input placeholder="例如：FRA VPS 月度流量" maxLength={160} />
              </AppField>
              <AppField
                name={["provider", "mode"]}
                label="额度类型"
                trigger="onValueChange"
              >
                <ChoiceSelect
                  options={[
                    { value: "limited", label: "有额度限制" },
                    { value: "unlimited", label: "不限量" },
                  ]}
                />
              </AppField>
              {mode !== "unlimited" && (
                <div className="form-grid grid gap-4 sm:grid-cols-2">
                  <AppField
                    name={["provider", "allowance"]}
                    label="周期额度"
                    trigger="onRawChange"
                    dependencies={[["provider", "unit"]]}
                    rules={[({ getFieldValue }) => ({
                      validator: (_, value) => {
                        const allowance = exactDraftInteger(String(value ?? ""));
                        if (allowance === undefined)
                          return Promise.reject(new Error("供应商额度请输入正整数，2.5 TB 可写为 2500 GB。"));
                        try {
                          measuredBytes(String(allowance), getFieldValue(["provider", "unit"]));
                          return Promise.resolve();
                        } catch (error) { return Promise.reject(error); }
                      },
                    })]}
                  >
                    <DiagnosticProviderInteger max={Number.MAX_SAFE_INTEGER} />
                  </AppField>
                  <AppField
                    name={["provider", "unit"]}
                    label="额度单位"
                    rules={[{ required: true }]}
                    trigger="onValueChange"
                  >
                    <ChoiceSelect options={units} />
                  </AppField>
                </div>
              )}
              {mode === "unlimited" && (
                <AppField
                  name="providerCycleEnabled"
                  trigger="onCheckedChange"
                  valuePropName="checked"
                  label={<>仍按明确周期记录用量（可选）</>}
                >
                  <Checkbox />
                </AppField>
              )}
              <div className="form-grid grid gap-4 sm:grid-cols-2">
                {cycleEnabled && (
                  <>
                    <AppField
                      name={["provider", "cycleStart"]}
                      label="周期开始（浏览器当地时间）"
                      rules={[{ required: true }]}
                    >
                      <Input type="datetime-local" />
                    </AppField>
                    <AppField
                      name={["provider", "cycleEnd"]}
                      label="周期结束（浏览器当地时间）"
                      dependencies={[["provider", "cycleStart"]]}
                      rules={[
                        { required: true },
                        ({ getFieldValue }) => ({
                          validator: (_, value) =>
                            !value ||
                            Date.parse(value) >
                              Date.parse(
                                getFieldValue(["provider", "cycleStart"]),
                              )
                              ? Promise.resolve()
                              : Promise.reject(
                                  new Error("结束时间必须晚于开始时间"),
                                ),
                        }),
                      ]}
                    >
                      <Input type="datetime-local" />
                    </AppField>
                  </>
                )}
                <AppField
                  name={["provider", "expiresAt"]}
                  label="服务到期时间（可选）"
                >
                  <Input type="datetime-local" />
                </AppField>
                {mode !== "unlimited" && (
                  <AppField
                    name={["provider", "notificationSource"]}
                    label="供应商额度提醒依据"
                    description="系统将按此处选定的数据来源判断供应商流量是否超额（若启用暂停策略也以此为准），不会自动切换统计来源。"
                    trigger="onValueChange"
                  >
                    <ChoiceSelect
                      options={[
                        { value: "none", label: "不提醒" },
                        {
                          value: "provider_statement",
                          label: "供应商账单用量",
                        },
                        {
                          value: "nic_estimate",
                          label: "按网卡流量估算（需先校准用量）",
                        },
                      ]}
                    />
                  </AppField>
                )}
              </div>
              {mode !== "unlimited" && (
                <AppField
                  name={["provider", "exhaustionAction"]}
                  label="额度耗尽行为"
                  description="暂停策略仅对受管核心（受管 Xray 与受管 sing-box）线路生效；当流量数据缺失或超时未更新时也会暂停新连接，不会将未知用量默认视作零流量放行。"
                  trigger="onValueChange"
                >
                  <ChoiceSelect
                    options={[
                      { value: "advisory", label: "仅提醒" },
                      {
                        value: "suspend-managed",
                        label: "暂停托管连接及续期",
                        disabled: !instances.some(
                          (i) =>
                            i.hostId === initial.nodeId &&
                            (i.adapterId === "routeweaver/managed-xray" ||
                              i.adapterId === "routeweaver/managed-sing-box"),
                        ),
                      },
                    ]}
                  />
                </AppField>
              )}
              <Accordion type="multiple" defaultValue={[]} className="w-full">
                {[
                  {
                    key: "cycle",
                    label:
                      "\u5468\u671F\u6807\u8BC6\u4E0E\u8BA1\u91CF\u8BF4\u660E",
                    children: (
                      <>
                        {cycleEnabled && (
                          <AppField
                            name={["provider", "cycleId"]}
                            label="周期标识"
                            rules={[{ required: true }]}
                          >
                            <Input />
                          </AppField>
                        )}
                        <p className="muted text-sm text-muted-foreground">
                          GB / TB 使用十进制，GiB / TiB 使用二进制。
                        </p>
                      </>
                    ),
                  },
                ].map((item) => (
                  <AccordionItem
                    key={String(item.key)}
                    value={String(item.key)}
                  >
                    <AccordionTrigger>{item.label}</AccordionTrigger>
                    <AccordionContent>
                      <div className="space-y-4">{item.children}</div>
                    </AccordionContent>
                  </AccordionItem>
                ))}
              </Accordion>
            </>
          )}
        </FieldSet>
      </AppForm>
    </TaskDialog>
  );
}
export function ProviderMeasurementForm({
  initial,
  kind,
  onClose,
}: {
  initial: NodeObservationView;
  kind: "statement" | "baseline";
  onClose: () => void;
}) {
  const [form] = useForm();
  const [snapshot, setSnapshot] = useState(initial);
  // A requested replacement retires the previous review before the request or
  // React render settles. Failed replacement reads never revive that consent.
  const sampleIsCurrent = useRef(true);
  const [confirmed, setConfirmed] = useState(false);
  const [dirty, setDirty] = useState(false);
  useUnsavedChanges(dirty);
  const client = useQueryClient(),
    message = toast;
  const baseline = kind === "baseline";
  const { confirm: confirmDiscard } = useDiscardConfirmation(
    "ObservationForms-editor",
  );
  const close = () => {
    if (save.isPending) return;
    if (!dirty) return onClose();
    confirmDiscard(
      {
        title: "放弃未保存的用量输入？",
        description: "当前输入尚未保存。",
        confirmLabel: "放弃修改",
        cancelLabel: "继续编辑",
      },
      () => onClose(),
    );
  };
  const refresh = useMutation({
    mutationFn: async () => {
      const value = await request<NodeObservationView>(observationPath(initial.nodeId));
      if (value.config.provider?.cycleId !== initial.config.provider?.cycleId) {
        throw new Error("供应商周期已变更，请关闭窗口，刷新服务器资源后重新检查。");
      }
      return value;
    },
    onSuccess: (value) => {
      setSnapshot(value);
      sampleIsCurrent.current = true;
      setConfirmed(false);
    },
  });
  const save = useMutation({
    mutationFn: async () => {
      const values = form.getFieldsValue(true);
      const usedBytes = measuredBytes(values.amount || "", values.unit);
      const cycleId = initial.config.provider!.cycleId;
      if (baseline && (!sampleIsCurrent.current || !snapshot.latest || !confirmed))
        throw new Error("请确认用量已检查到当前服务器数据的时间。");
      const body = baseline
        ? {
            cycleId,
            usedBytes,
            reportDigest: snapshot.latest?.digest,
            reason: values.reason,
          }
        : {
            cycleId,
            usedBytes,
            observedAt: new Date(values.observedAt).toISOString(),
            reference: values.reference,
          };
      return post<NodeObservationView>(
        `${observationPath(initial.nodeId)}/${baseline ? "baseline" : "provider-statement"}`,
        body,
      );
    },
    onSuccess: (value) => {
      client.setQueryData(["node-observation", initial.nodeId], value);
      message.success(
        baseline ? "本周期流量估算起点已保存" : "供应商用量记录已保存",
      );
      setDirty(false);
      onClose();
    },
  });
  const canReviewSample = sampleIsCurrent.current && !!snapshot.latest && !refresh.isPending && !refresh.isError;
  return (
    <TaskDialog
      bodyProps={{ className: "space-y-5" }}
      title={baseline ? "设置流量估算起点" : "录入供应商用量"}
      open
      pending={save.isPending}
      footer={null}
      onOpenChange={(next) => {
        if (!next) close();
      }}
      size="lg"
    >
      <p>
        <span className="block font-medium">
          {initial.config.provider!.name}
        </span>
        <span className="block text-muted-foreground">
          {dateLabel(initial.config.provider!.cycleStart)} 至{" "}
          {dateLabel(initial.config.provider!.cycleEnd)}
        </span>
      </p>
      <AppForm
        form={form}
        disabled={save.isPending}
        onValuesChange={() => {
          setDirty(true);
          setConfirmed(false);
        }}
        onFinish={() => {
          if (save.isPending || baseline && !canReviewSample) return;
          save.mutate();
        }}
        initialValues={{ unit: "GB" }}
      >
        <ErrorNotice error={save.error || refresh.error} />
        {baseline && (
          <Notice tone="info" title="从已检查的用量开始估算">
            {
              <>
                {!sampleIsCurrent.current ? <p>
                  尚未读取最新的服务器数据。读取成功后，请重新检查输入用量。
                </p> : !snapshot.latest ? <p>
                  尚未收到可用于检查的服务器数据。请检查服务器连接和监控设置，然后重新读取。
                </p> : <p>
                  填写截至 {dateLabel(snapshot.latest?.observedAt)}{" "}
                  本周期实际已用的流量。之后按服务器持续上报的流量继续估算；未上报期间的用量不会补算。
                </p>}
                <ActionButton
                  pending={refresh.isPending}
                  disabled={save.isPending}
                  onClick={() => {
                    if (save.isPending || refresh.isPending) return;
                    sampleIsCurrent.current = false;
                    setConfirmed(false);
                    save.reset();
                    refresh.mutate();
                  }}
                  variant="outline"
                >
                  读取最新服务器数据
                </ActionButton>
              </>
            }
          </Notice>
        )}
        <div className="form-grid grid gap-4 sm:grid-cols-2">
          <AppField
            name="amount"
            label="本周期实际已用"
            rules={[{ required: true, message: "请输入已检查的实际用量" }]}
          >
            <Input inputMode="decimal" placeholder="不自动填入网卡增量或额度" />
          </AppField>
          <AppField
            name="unit"
            label="用量单位"
            rules={[{ required: true }]}
            trigger="onValueChange"
          >
            <ChoiceSelect options={units} />
          </AppField>
        </div>
        {baseline ? (
          <AppField
            name="reason"
            label="检查依据与说明"
            rules={[{ required: true }]}
          >
            <Textarea
              rows={3}
              placeholder="说明用量来源，以及如何检查到这份服务器数据的时间"
              maxLength={1000}
            />
          </AppField>
        ) : (
          <>
            <AppField
              name="observedAt"
              label="供应商用量的统计时间（浏览器当地时间）"
              rules={[{ required: true }]}
            >
              <Input type="datetime-local" />
            </AppField>
            <AppField
              name="reference"
              label="账单或控制台记录引用"
              rules={[{ required: true }]}
            >
              <Input
                placeholder="例如：供应商控制台本周期流量记录"
                maxLength={500}
              />
            </AppField>
          </>
        )}
        {baseline && (
          <label className="flex items-start gap-2 text-sm leading-relaxed">
            <Checkbox
              disabled={save.isPending || !canReviewSample}
              checked={confirmed}
              onCheckedChange={(checked) =>
                canReviewSample && !save.isPending && setConfirmed(checked === true)
              }
            />
            已将输入用量与显示的数据更新时间检查，了解此结果仍是网卡估算。
          </label>
        )}
        <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4 mt-6">
          <ActionButton onClick={close} variant="outline">
            取消
          </ActionButton>
          <ActionButton
            type="submit"
            pending={save.isPending}
            disabled={
              baseline && (!confirmed || !canReviewSample)
            }
            variant="default"
          >
            保存检查结果
          </ActionButton>
        </div>
      </AppForm>
    </TaskDialog>
  );
}
