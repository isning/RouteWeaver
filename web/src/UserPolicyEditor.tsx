import { NumericInput } from "@/ui-patterns/numeric-input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { ScrollableTabsList } from "@/ui-patterns/scrollable-tabs-list";
import { Tabs, TabsContent, TabsTrigger } from "@/components/ui/tabs";
import { DataTable } from "./DataTable";
import { Accordion, AccordionItem, AccordionTrigger, AccordionContent } from "@/components/ui/accordion";
import { TaskSheet, useTaskReturnFocus } from "@/ui-patterns/task-overlays";
import { Textarea } from "@/components/ui/textarea";
import { toast } from "sonner";
import { Checkbox } from "@/components/ui/checkbox";
import { Switch } from "@/components/ui/switch";
import { Notice } from "@/ui-patterns/notice";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { ActionButton } from "@/ui-patterns/actions";
import { useConfirm, type ConfirmationHandle } from "@/ui-patterns/confirmations";
import { useForm, AppField, AppForm, type AppFormSubmitHandle } from "@/ui-patterns/form";
import { useEffect, useId, useLayoutEffect, useRef, useState, type KeyboardEvent } from "react";
import { flushSync } from "react-dom";
import { ByteQuantityInput } from "./ByteQuantityInput";
import { PolicyDateInput } from "./PolicyDateInput";
import { isPolicyTimestamp } from "./policy-date-model";
import { useQuery, useQueryClient } from "@tanstack/react-query";
import { post, request } from "./api";
import { dateLabel } from "./model";
import type { Entitlement, Service, UserRecord } from "./types";
import type { EntitlementPolicyEditContext, NamedRecord } from "./access-policy-model";
import { loadEntitlementPolicyEditContext } from "./service-policy-edit";
import { revealFocusedDrawerControl, revealFocusedDrawerControlAfterAccordionOpen, revealFocusedUsageResetControl } from "./drawer-control-visibility";
import { PolicySummary, usePolicyChange } from "./AccessPolicy";
import { ErrorNotice, QueryState, Section, KeyValue } from "./components";
import { CycleFields, wholeNumberRules, byteQuantityRules } from "./PolicyFields";
import { useUnsavedChanges } from "./navigation";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
// Go's zero time represents an implicit start, not a date chosen by the user.
const zeroStart = "0001-01-01T00:00:00Z";
const overrideFields = [
    { key: "quotaOverride", label: "周期额度（GiB）", unit: "GiB" },
    {
        key: "onlineIpLimitOverride",
        label: "在线 IP 上限",
        unit: undefined,
    },
    {
        key: "connectionLimitOverride",
        label: "并发连接上限",
        unit: undefined,
    },
    { key: "entryRateBpsOverride", label: "单入口限速 (Mbps)", unit: "Mbps" },
] as const;
// Enabled inputs must contain a number. Only disabling an override means
// inheritance; a cleared field must not become a null override on submission.
const hasInvalidEnabledOverride = (values: Record<string, any>) => overrideFields.some(field =>
    values[`${field.key}Enabled`] && (!Number.isSafeInteger(values[field.key]) || values[field.key] < 0));
// Only edited decimal text is checked here. Stored values must never be
// reconstructed from the rounded GiB/Mbps display when another field changes.
export function exactEditedInteger(text: string, scale: number): number | undefined {
    // A paste-size resource guard, not a quota/rate maximum. Keep oversized
    // edits pending rather than spending unbounded work on BigInt parsing.
    if (text.length > 4096)
        return undefined;
    const match = /^([+-]?)(?:(\d+)(?:\.(\d*))?|\.(\d+))(?:e([+-]?\d+))?$/i.exec(text.trim());
    if (!match)
        return undefined;
    const fraction = match[3] ?? match[4] ?? "";
    const digits = ((match[2] ?? "") + fraction).replace(/^0+/, "");
    if (!digits)
        return 0;
    if (match[1] === "-")
        return undefined;
    // Normalize and bound the exponent lexically before numeric conversion.
    // A nonzero coefficient of <=4096 digits cannot yield a safe integer with
    // an exponent outside this range. Zero was handled without conversion.
    const exponentText = (match[5] ?? "0").replace(/^([+-]?)0+/, "$1") || "0";
    if (exponentText.replace(/^[+-]/, "").length > 6)
        return undefined;
    const exponent = Number(exponentText === "+" || exponentText === "-" ? "0" : exponentText);
    try {
        const product = (BigInt(digits) * BigInt(scale)).toString();
        const significant = product.replace(/0+$/, "");
        const shift = exponent - fraction.length + product.length - significant.length;
        if (shift < 0 || significant.length + shift > 16)
            return undefined;
        const integer = BigInt(significant + "0".repeat(shift));
        return integer <= BigInt(Number.MAX_SAFE_INTEGER) ? Number(integer) : undefined;
    }
    catch {
        return undefined;
    }
}
type EditorProps = {
    user: UserRecord;
    services: Service[];
    serviceCatalog?: { pending: boolean; paused: boolean; error: boolean; retry: () => void };
    routes: NamedRecord[];
    // Display metadata only; selectable managed routes remain in routes.
    displayRoutes?: NamedRecord[];
    onClose: () => void;
    returnFocus?: HTMLElement | null;
};
export function UserPolicyEditor(props: EditorProps) {
    const returnFocus = useTaskReturnFocus(props.returnFocus);
    const [context, setContext] = useState<EntitlementPolicyEditContext | null>(null);
    const [error, setError] = useState<Error | null>(null), [attempt, setAttempt] = useState(0);
    useEffect(() => {
        let current = true;
        const controller = new AbortController();
        setError(null);
        setContext(null);
        loadEntitlementPolicyEditContext(props.user.id, controller.signal).then((value) => {
            if (current)
                setContext(value);
        }, (error) => {
            if (current)
                setError(error);
        });
        return () => { current = false; controller.abort(); };
    }, [props.user.id, attempt]);
    if (!context || context.target.id !== props.user.id)
        return <TaskSheet returnFocus={returnFocus} title={`${props.user.name} 的服务授权`} open onOpenChange={open => {
                if (!open)
                    (props.onClose)();
            }} size="xl" bodyProps={{ className: "space-y-6" }}>
    <QueryState loading={!error} error={error} retry={() => setAttempt((value) => value + 1)}><></></QueryState>
  </TaskSheet>;
    return <UserPolicyForm key={props.user.id} {...props} returnFocus={returnFocus} initial={context} drawer/>;
}
// This entry accepts a coherent context, never an effective-policy-only seed.
export function UserPolicyForm({ initial, drawer = false, ...props }: EditorProps & {
    initial: EntitlementPolicyEditContext;
    drawer?: boolean;
}) {
    const returnFocus = useTaskReturnFocus(props.returnFocus);
    const usageReset = useUsageResetTask(props.user);
    return <UserPolicyFields usageReset={drawer ? usageReset : undefined} {...props} returnFocus={returnFocus} drawer={drawer} context={initial}/>;
}
function UserPolicyFields({ user, context, services, serviceCatalog, routes, displayRoutes = routes, onClose, drawer, returnFocus, usageReset }: EditorProps & {
    drawer: boolean;
    usageReset?: ReturnType<typeof useUsageResetTask>;
    context: EntitlementPolicyEditContext;
}) {
    const [form] = useForm();
    const [activeTab, setActiveTab] = useState<"policy" | "usage">("policy");
    const [policyDirty, setPolicyDirty] = useState(false);
    const submitErrorFocusOwner = useRef({});
    const submitWithErrorFocus = useRef<AppFormSubmitHandle>(null);
    const formId = `user-policy-form-${user.id}`;
    const [snapshot] = useState(() => structuredClone(context.effective));
    const [ent] = useState(() => structuredClone(context.record?.entitlement ?? context.effective.entitlement));
    const { confirm: confirmUsageDiscard, confirming: confirmingUsageDiscard } = useDiscardConfirmation(useId());
    const policy = usePolicyChange({
        mode: "guarded-entitlement",
        users: [user],
        services,
        routes: displayRoutes,
        onApplied: onClose,
    });
    const sheetBusy = policy.closingBlocked || Boolean(usageReset?.pending);
    const requestSheetClose = () => {
        if (sheetBusy || confirmingUsageDiscard) return;
        const resetDirty = Boolean(usageReset && usageReset.reason !== "");
        if (resetDirty && !policyDirty) {
            confirmUsageDiscard(
                {
                    title: "放弃重置原因？",
                    description: "重置原因尚未提交。放弃后将无法恢复。",
                    confirmLabel: "放弃修改",
                    cancelLabel: "继续编辑",
                },
                onClose,
            );
            return;
        }
        if (resetDirty && policyDirty) {
            confirmUsageDiscard(
                {
                    title: "放弃授权修改与重置原因？",
                    description: "当前授权修改尚未保存。重置原因尚未提交。放弃后将无法恢复。",
                    confirmLabel: "放弃修改",
                    cancelLabel: "继续编辑",
                },
                onClose,
            );
            return;
        }
        policy.requestClose();
    };
    const implicitStart = ent.startsAt === zeroStart;
    const init: Record<string, unknown> = { ...ent, startsAt: implicitStart ? "" : ent.startsAt };
    for (const field of overrideFields) {
        init[`${field.key}Enabled`] = ent[field.key] != null;
        init[field.key] = ent[field.key] ?? 0;
    }
    init.serviceMode = ent.serviceId ? "custom" : "inherit";
    init.routeMode = ent.routeIdsOverride == null ? "inherit" : ent.routeIdsOverride.length ? "custom" : "deny";
    init.routeIdsOverride = ent.routeIdsOverride || [];

    const [dateOpen, setDateOpen] = useState<Record<string, boolean>>({});
    const openRef = useRef<Record<string, boolean>>({});
    const [unfinished, setUnfinished] = useState<Record<string, string>>({});
    const unfinishedRef = useRef<Record<string, string>>({});
    const [numberKeys, setNumberKeys] = useState<Record<string, number>>({});
    const [editSections, setEditSections] = useState<string[]>([]);
    const blocked = () => Object.values(openRef.current).some(Boolean) || Object.keys(unfinishedRef.current).length > 0;
    const invalidate = (dirty = true) => {
        if (dirty) setPolicyDirty(true);
        policy.clearError(dirty);
    };
    const fieldPath = (key: string) => key.startsWith("cycle.") ? key.split(".") : key;
    const inputNumber = (key: string, text: string, scale = 1) => {
        invalidate();
        const accepted = form.getFieldValue(fieldPath(key));
        const exact = exactEditedInteger(text, scale);
        const represented = text.trim() === "" ? accepted == null : exact !== undefined;
        // Controls emit Number(raw) first. Correct a representable decimal's
        // floating multiplication residue before validation/preview; invalid
        // raw text remains pending until correction or explicit discard.
        if (exact !== undefined && exact !== accepted)
            form.setFieldValue(fieldPath(key), exact);
        const next = { ...unfinishedRef.current };
        if (represented)
            delete next[key];
        else
            next[key] = text;
        unfinishedRef.current = next;
        setUnfinished(next);
    };
    const discardNumber = (key: string) => { const next = { ...unfinishedRef.current }; delete next[key]; unfinishedRef.current = next; setUnfinished(next); setNumberKeys((keys) => ({ ...keys, [key]: (keys[key] || 0) + 1 })); invalidate(); };
    const numberLabel = (key: string) => overrideFields.find((field) => field.key === key)?.label ?? (key === "cycle.day" ? "每月几号" : "每周期天数");
    const displayNumber = (key: string) => {
        const value = form.getFieldValue(fieldPath(key)), unit = overrideFields.find((field) => field.key === key)?.unit;
        return value == null ? "未填写" : String(typeof value === "number" ? value / (unit === "GiB" ? 1024 ** 3 : unit === "Mbps" ? 1000000 / 8 : 1) : value);
    };
    const unfinishedNotice = (key: string) => Object.hasOwn(unfinished, key) && <div role="status"><p>{numberLabel(key)}的输入「{unfinished[key]}」尚未完成；当前数值为 {displayNumber(key)}。</p><ActionButton onClick={() => discardNumber(key)} variant="outline">放弃未完成输入，保留当前数值</ActionButton></div>;
    const dateCallbacks = (key: string) => ({ onOpenChange: (open: boolean) => {
            openRef.current = { ...openRef.current, [key]: open };
            setDateOpen(openRef.current);
            if (open)
                invalidate(false);
        }, onPendingChange: (pending: boolean) => {
            if (pending)
                invalidate();
        } });
    // Capture eligibility before a pointer dismisses the picker. These actions
    // use aria-disabled, not native disabled, so their owned start always arrives.
    const commandStartedBlocked = useRef(false);
    const commandStart = () => { commandStartedBlocked.current = blocked() || sheetBusy; };
    const commandAllowed = () => { const staleStart = commandStartedBlocked.current; commandStartedBlocked.current = false; return !staleStart && !blocked() && !sheetBusy; };
    const commandProps = { onPointerDownCapture: commandStart, onKeyDownCapture: (event: KeyboardEvent) => {
            if (event.key === "Enter" || event.key === " ")
                commandStart();
        },
        // Match themed disabled paint without suppressing the owned start event.
        className: blocked() || sheetBusy ? "opacity-50 cursor-not-allowed" : undefined };
    const prepareOverrideValidation = () => {
        if (blocked() || sheetBusy) return;
        // Register the missing field rules before either native submit or the
        // guarded Preview command enters existing error-focus recovery.
        if (hasInvalidEnabledOverride(form.getFieldsValue(true)) && !editSections.includes("overrides"))
            flushSync(() => setEditSections(sections => [...sections, "overrides"]));
    };
    const submit = (submitted: Record<string, any>) => {
        if (blocked() || sheetBusy)
            return;
        const full = form.getFieldsValue(true);
        const values = { ...full, ...submitted, cycle: { ...ent.cycle, ...full.cycle, ...submitted.cycle } };
        if (hasInvalidEnabledOverride(values)) return;
        const entitlement: Entitlement = {
            ...ent,
            userId: user.id,
            serviceId: values.serviceMode === "custom" ? values.serviceId : "",
            startsAt: implicitStart && !values.startsAt ? ent.startsAt : values.startsAt,
            expiresAt: values.expiresAt || undefined,
            cycle: values.cycle,
            paused: values.paused || false,
            routeIdsOverride: values.routeMode === "inherit"
                ? null
                : values.routeMode === "deny"
                    ? []
                    : values.routeIdsOverride,
        };
        for (const field of overrideFields)
            entitlement[field.key] = values[`${field.key}Enabled`]
                ? values[field.key]
                : null;
        policy.propose({ entitlement }, context.precondition);
    };
    const content = (<>
      <Section title="当前生效授权" variant="plain" className="rounded-lg border bg-muted/30 p-4">
        <PolicySummary policy={snapshot} services={services} routes={displayRoutes} visibleFields={[
            "status",
            "service",
            "quotaBytes",
            "routes",
            "validity",
        ]}/>
        <Accordion type="multiple">{([
            {
                key: "effective-details",
                label: "查看限速、并发与重置周期",
                children: (<PolicySummary policy={snapshot} services={services} routes={displayRoutes} visibleFields={[
                        "onlineIpLimit",
                        "connectionLimit",
                        "entryRateBps",
                        "cycle",
                    ]}/>),
            },
        ]).map(section => <AccordionItem key={section.key} value={String(section.key)}><AccordionTrigger>{section.label}</AccordionTrigger><AccordionContent className="space-y-4">{section.children}</AccordionContent></AccordionItem>)}</Accordion>
      </Section>
      <AppForm id={formId} form={form} submitErrorFocusOwner={submitErrorFocusOwner.current} submitWithErrorFocusRef={submitWithErrorFocus} initialValues={init} onValuesChange={() => invalidate()} onFocusCapture={revealFocusedDrawerControl} onSubmitCapture={prepareOverrideValidation} onKeyDownCapture={(event) => {
            if (event.key === "Enter" && blocked()) {
                event.preventDefault();
            }
        }} onFinish={submit}>
        <ErrorNotice error={policy.error} focusRef={policy.errorFocusRef}/>
        {Object.values(dateOpen).some(Boolean) && <p role="status">请先确认或取消日期选择，再预览或重新编辑。</p>}
        <Section title="方案与线路" variant="plain">
          {serviceCatalog && (serviceCatalog.paused || serviceCatalog.pending || serviceCatalog.error) && (
            <Notice tone={serviceCatalog.error && !serviceCatalog.pending ? "warning" : "info"}
              title={serviceCatalog.paused ? "等待网络连接后读取服务方案" : serviceCatalog.pending ? "正在读取服务方案…" : "服务方案暂无法读取"}>
              <p>当前方案选择已保留。</p>
              {!serviceCatalog.pending && <ActionButton variant="outline" onClick={serviceCatalog.retry}>重新加载服务方案</ActionButton>}
            </Notice>
          )}
          <AppField name="serviceMode" label="方案来源" trigger="onValueChange">
            <RadioGroup>{([
        { value: "inherit", label: "继承用户组方案" },
        { value: "custom", label: "指定个人方案" },
    ]).map(option => <label key={option.value} className="flex items-center gap-2 text-sm"><RadioGroupItem value={option.value}/>{option.label}</label>)}</RadioGroup>
          </AppField>
          <AppField noStyle shouldUpdate={(a, b) => a.serviceMode !== b.serviceMode || a.serviceId !== b.serviceId}>
            {({ getFieldValue }) => getFieldValue("serviceMode") === "custom" ? (<><AppField name="serviceId" label="个人指定方案" rules={[
                {
                    required: true,
                    message: "请选择个人方案，或切换为继承用户组方案",
                },
            ]} trigger="onValueChange">
                  <ChoiceSelect placeholder="选择服务方案" disabled={!!serviceCatalog && (serviceCatalog.pending || serviceCatalog.paused || serviceCatalog.error)} options={services.map((s) => ({
                value: s.id,
                label: s.name,
            }))}/>
                </AppField>
                {serviceCatalog && !serviceCatalog.pending && !serviceCatalog.paused && !serviceCatalog.error && getFieldValue("serviceId") && !services.some((service) => service.id === getFieldValue("serviceId")) && (
                  <div className="space-y-2"><p className="text-sm text-muted-foreground">所选服务方案已不在当前清单中，原选择已保留。</p><ActionButton variant="outline" onClick={serviceCatalog.retry}>重新加载服务方案</ActionButton></div>
                )}</>) : (<p className="muted text-sm text-muted-foreground">
                  默认按优先级最高的所属用户组生效；未加入任何用户组时，仅使用下方个人设置与单独分配的线路。
                </p>)}
          </AppField>
          <AppField name="routeMode" label="线路授权方式" trigger="onValueChange">
            <RadioGroup>{([
        { value: "inherit", label: "继承线路授权" },
        { value: "custom", label: "指定个人线路" },
        { value: "deny", label: "禁止所有线路" },
    ]).map(option => <label key={option.value} className="flex items-center gap-2 text-sm"><RadioGroupItem value={option.value}/>{option.label}</label>)}</RadioGroup>
          </AppField>
          <AppField noStyle shouldUpdate={(a, b) => a.routeMode !== b.routeMode}>
            {({ getFieldValue }) => getFieldValue("routeMode") === "custom" ? (<AppField name="routeIdsOverride" label="个人授权线路" description="仅允许访问此处勾选的线路，不再叠加服务方案或线路页单独分配的线路。" rules={[
                {
                    required: true,
                    type: "array",
                    min: 1,
                    message: "请至少选择一条线路；如需停用线路，请选择“禁止所有线路”",
                },
            ]} trigger="onValueChange">
                  <MultiChoice placeholder="选择允许使用的线路" options={routes.map((r) => ({
                value: r.id,
                label: r.name,
            }))}/>
                </AppField>) : getFieldValue("routeMode") === "deny" ? (<Notice tone="warning" title="应用后，该用户将无法使用任何线路。"/>) : (<p className="muted text-sm text-muted-foreground">
                  合并使用当前服务方案包含的线路，以及在线路页单独分配给该用户的线路。
                </p>)}
          </AppField>
        </Section>
        <Section title="服务有效期" variant="plain" className="border-t pt-5">
          <div className="form-grid grid gap-5 sm:grid-cols-2">
            <AppField name="startsAt" label="开通时间" required={!implicitStart} description={implicitStart
            ? "留空保留现有开通时间。"
            : undefined} rules={[
            {
                validator: (_, value) => (implicitStart && !value) ||
                    (typeof value === "string" && isPolicyTimestamp(value))
                    ? Promise.resolve()
                    : Promise.reject(new Error("请填写有效的开通时间并包含时区，例如 2026-10-20T08:00:00+08:00")),
            },
        ]}>
              <PolicyDateInput {...dateCallbacks("startsAt")} allowClear={implicitStart} placeholder={implicitStart ? "未单独设置" : "选择开通时间"}/>
            </AppField>
            <AppField name="expiresAt" label="到期时间（留空为不过期）">
              <PolicyDateInput {...dateCallbacks("expiresAt")} placeholder="不过期"/>
            </AppField>
          </div>
          <AppField name="paused" label="暂停平台服务" trigger="onCheckedChange" valuePropName="checked">
            <Switch />
          </AppField>
          <p className="muted text-sm text-muted-foreground">
            延长有效期不会清零本周期已用流量；后续切换服务方案或用户组时，流量重置周期也保持不变。
          </p>
        </Section>
        <Accordion type="multiple" value={editSections} onValueChange={setEditSections}>{([
            {
                key: "overrides",
                label: "个人额度与限制",
                children: (<>
                  <p className="muted text-sm text-muted-foreground">
                    勾选后以个人数值覆盖服务方案的默认限制（填 0 表示不限制）；取消勾选则恢复使用方案默认值。
                  </p>
                  {overrideFields.map(field => (<div key={field.key} className="space-y-3 rounded-lg border p-4">
                      <AppField name={`${field.key}Enabled`} label={`覆盖${field.label}`} trigger="onCheckedChange" valuePropName="checked">
                        <Checkbox disabled={Object.hasOwn(unfinished, field.key)}/>
                      </AppField>
                      <AppField noStyle shouldUpdate={(a, b) => a[`${field.key}Enabled`] !== b[`${field.key}Enabled`]}>
                        {({ getFieldValue }) => getFieldValue(`${field.key}Enabled`) && (<AppField name={field.key} label={field.label} trigger={field.unit ? "onChange" : "onValueChange"} rules={field.unit ? byteQuantityRules : wholeNumberRules}>
                              {field.unit ? (<ByteQuantityInput unit={field.unit} inputResetKey={numberKeys[field.key]} initialInputText={unfinished[field.key]} onInput={text => inputNumber(field.key, text, field.unit === "GiB" ? 1024 ** 3 : 1000000 / 8)}/>) : (<NumericInput key={numberKeys[field.key]} initialInputText={unfinished[field.key]} onInputText={text => inputNumber(field.key, text)} min={0} max={Number.MAX_SAFE_INTEGER}/>)}
                            </AppField>)}
                      </AppField>
                      {unfinishedNotice(field.key)}
                    </div>))}
                  <div className="muted space-y-1 text-sm leading-relaxed text-muted-foreground">
                    <p>在线 IP 按全部入口去重统计不同公网 IP；并发连接统计同时建立的代理会话总数，单台设备打开网页时也可能发起多条连接，因此不等同于设备台数。</p>
                    <p>单入口限速针对单个线路入口单独生效，该入口上的上传、下载及全部并发连接共享这一速率上限。</p>
                  </div>
                </>),
            },
            {
                key: "cycle",
                label: "高级：账号流量周期",
                children: (<>
                  <CycleFields modeDisabled={Object.hasOwn(unfinished, "cycle.day") || Object.hasOwn(unfinished, "cycle.days")} numericControls={{ day: { onInput: text => inputNumber("cycle.day", text), resetKey: numberKeys["cycle.day"] }, days: { onInput: text => inputNumber("cycle.days", text), resetKey: numberKeys["cycle.days"] } }}/>
                  {unfinishedNotice("cycle.day")}{unfinishedNotice("cycle.days")}
                  <p className="muted text-sm text-muted-foreground">
                    若开通时间早于周期起点，实际服务与流量额度将从周期起点开始生效；修改周期规则可能会改变下次重置日期，提交前请在影响预览中检查。
                  </p>
                </>),
            },
        ]).map(section => <AccordionItem key={section.key} value={String(section.key)}><AccordionTrigger>{section.label}</AccordionTrigger><AccordionContent className={section.key === "overrides" ? "space-y-4 px-1" : "space-y-4"} onAnimationEnd={section.key === "overrides" ? revealFocusedDrawerControlAfterAccordionOpen : undefined}>{section.children}</AccordionContent></AccordionItem>)}</Accordion>
        {!drawer && (
          <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4">
            <ActionButton disabled={sheetBusy} onClick={policy.requestClose} variant="outline">
              取消
            </ActionButton>
            <ActionButton {...commandProps} form={formId} type="button" aria-disabled={blocked() || sheetBusy} onClick={() => {
              if (commandAllowed()) {
                  prepareOverrideValidation();
                  submitWithErrorFocus.current?.submit();
              }
            }} aria-label="预览影响" aria-busy={policy.pending} keepFocusableWhilePending pending={policy.pending} variant="default">
              预览影响
            </ActionButton>
          </div>
        )}
      </AppForm>
      {!drawer && policy.dialog}
    </>);
    const drawerFooter = (
      <div className="flex flex-wrap items-center justify-end gap-2">
        <ActionButton disabled={sheetBusy} onClick={requestSheetClose} variant="outline">
          取消
        </ActionButton>
        <ActionButton {...commandProps} form={formId} type="button" aria-disabled={blocked() || sheetBusy} onClick={() => {
          if (commandAllowed()) {
              prepareOverrideValidation();
              submitWithErrorFocus.current?.submit();
          }
        }} aria-label="预览影响" aria-busy={policy.pending} keepFocusableWhilePending pending={policy.pending} variant="default">
          预览影响
        </ActionButton>
      </div>
    );
    return drawer ? (
      <TaskSheet
        returnFocus={returnFocus}
        title={`${user.name} 的服务授权`}
        open
        onOpenChange={(open) => {
          if (!open) requestSheetClose();
        }}
        pending={sheetBusy}
        size="xl"
        bodyProps={{ className: "space-y-5" }}
        footer={drawerFooter}
      >
        <Tabs
          value={activeTab}
          onValueChange={(value) => {
            if (value === "policy" || value === "usage") setActiveTab(value);
          }}
          className="space-y-5"
        >
          <div className="border-b">
            <ScrollableTabsList aria-label="用户授权与在线状态" variant="line" className="gap-2.5 px-0 sm:gap-5">
              <TabsTrigger value="policy">授权与额度</TabsTrigger>
              <TabsTrigger value="usage">在线与用量重置</TabsTrigger>
            </ScrollableTabsList>
          </div>
          <TabsContent value="policy" forceMount hidden={activeTab !== "policy"} className="mt-0 space-y-6">
            {content}
          </TabsContent>
          <TabsContent value="usage" forceMount hidden={activeTab !== "usage"} className="mt-0 space-y-6">
            <AdmissionStatus user={user} />
            {usageReset && <UsageReset task={usageReset} blocked={sheetBusy} />}
          </TabsContent>
        </Tabs>
        {policy.dialog}
      </TaskSheet>
    ) : content;
}
type UsageResetOwner = {
    userId: string;
    active: boolean;
    reason: string;
    revision: number;
    pending: boolean;
    decision: ConfirmationHandle | null;
    cancelFocus: (() => void) | null;
};
function useUsageResetTask(user: UserRecord) {
    const confirm = useConfirm(), client = useQueryClient();
    const reasonInput = useRef<HTMLTextAreaElement>(null);
    const owner = useRef<UsageResetOwner | null>(null);
    if (!owner.current || owner.current.userId !== user.id)
        owner.current = { userId: user.id, active: false, reason: "", revision: 0, pending: false, decision: null, cancelFocus: null };
    const task = owner.current;
    const [state, setState] = useState({ task, reason: "", pending: false, error: null as Error | null });
    const current = state.task === task ? state : { task, reason: "", pending: false, error: null };
    const live = () => task.active && owner.current === task;
    const update = (patch: Partial<Omit<typeof state, "task">>) => {
        if (live()) setState(previous => ({ ...(previous.task === task ? previous : { task, reason: "", pending: false, error: null }), ...patch }));
    };
    useLayoutEffect(() => {
        task.active = true;
        return () => {
            task.active = false;
            task.cancelFocus?.();
            const decision = task.decision;
            task.decision = null;
            decision?.close();
        };
    }, [task]);
    useUnsavedChanges(current.reason !== "" || current.pending,
        current.pending ? "用量重置正在提交。离开不会取消已提交的重置；请返回后检查结果。" : undefined);
    const changeReason = (reason: string) => {
        if (!live() || task.pending || reason === task.reason) return;
        task.cancelFocus?.();
        task.reason = reason;
        task.revision++;
        const decision = task.decision;
        task.decision = null;
        decision?.close();
        update({ reason, error: null });
    };
    const requestReset = () => {
        if (!live() || task.pending || task.decision || !task.reason.trim()) return;
        task.cancelFocus?.();
        const reason = task.reason, revision = task.revision;
        let completedRevision: number | null = null, decisionContent: HTMLDivElement | null = null;
        const ownsDecision = () => live() && task.decision === decision && task.revision === revision && task.reason === reason;
        const release = () => { if (task.decision === decision) task.decision = null; };
        const decision = confirm({
            title: `重置「${user.name}」的本周期用量？`,
            description: "本周期已用流量将清零并重新累计，历史用量记录与自动重置周期保持不变。",
            confirmLabel: "确认重置", cancelLabel: "取消", destructive: true,
            onCancel: release,
            contentProps: { ref: element => { if (element) decisionContent = element; } },
            onClosed: () => {
                release();
                // Success clears the reason and disables its former reset opener.
                // Return to this task's enabled input only from released focus,
                // never over a newer control, task or inactive session workspace.
                const target = reasonInput.current;
                const ownsCompletion = () => completedRevision !== null && live() && task.revision === completedRevision;
                if (!ownsCompletion() || !target?.isConnected) return;
                const sheet = target.closest("[role='dialog']");
                const restore = () => {
                    if (!ownsCompletion() || reasonInput.current !== target || !target.isConnected ||
                        target.closest("[hidden],[inert],[aria-hidden='true']") ||
                        target.matches(":disabled,[aria-disabled='true']")) return;
                    const current = document.activeElement;
                    const released = !current || current === document.body || !current.isConnected ||
                        current === sheet || !!decisionContent?.contains(current);
                    if (!released) return;
                    const style = getComputedStyle(target);
                    if (style.display !== "none" && style.visibility !== "hidden")
                        target.focus({ preventScroll: true });
                };
                const focused = document.activeElement;
                const navigation = focused instanceof HTMLElement
                    ? focused.closest<HTMLElement>('[data-task-overlay="confirmation"]') : null;
                // Only this exact navigation decision may delay the handoff.
                // An unrelated/newer modal never schedules a later focus retry.
                const navigationReview = navigation?.querySelector("[data-workspace-navigation-review]");
                if (!navigationReview || !navigation?.parentElement) {
                    restore();
                    return;
                }
                let cancelled = false;
                const dispose = () => {
                    observer.disconnect();
                    document.removeEventListener("focusin", newerFocus, true);
                    document.removeEventListener("visibilitychange", cancel);
                    window.removeEventListener("blur", cancel);
                    if (task.cancelFocus === cancel) task.cancelFocus = null;
                };
                const cancel = () => { cancelled = true; dispose(); };
                // This temporary listener only revokes the exact pending handoff.
                const newerFocus = (event: FocusEvent) => {
                    const current = event.target;
                    if (current instanceof HTMLElement && current !== document.body && current !== sheet &&
                        !navigation.contains(current)) cancel();
                };
                const observer = new MutationObserver(() => {
                    if (navigation.isConnected) return;
                    observer.disconnect();
                    queueMicrotask(() => {
                        // A confirmed history traversal may unmount the editor later.
                        // Removal alone does not mean the user chose to keep editing.
                        if (!cancelled && navigationReview.getAttribute("data-navigation-outcome") === "stay") restore();
                        dispose();
                    });
                });
                task.cancelFocus = cancel;
                document.addEventListener("focusin", newerFocus, true);
                document.addEventListener("visibilitychange", cancel);
                window.addEventListener("blur", cancel);
                observer.observe(navigation.parentElement, { childList: true, subtree: true });
            },
            onConfirm: async () => {
                // Synchronous dispatch belongs to this live editor and exact reviewed text.
                if (!ownsDecision() || task.pending) return;
                task.pending = true;
                update({ pending: true, error: null });
                try {
                    await post(`/users/${task.userId}/reset`, { reason });
                    if (!ownsDecision()) return;
                    task.reason = "";
                    task.revision++;
                    completedRevision = task.revision;
                    update({ reason: "", error: null });
                    void client.invalidateQueries({ queryKey: ["overview"] });
                    toast.success("本周期用量已重置，历史记录与下次自动重置时间保留");
                } catch (error) {
                    if (!ownsDecision()) return;
                    update({ error: error as Error });
                    throw error;
                } finally {
                    task.pending = false;
                    if (live()) update({ pending: false });
                }
            },
        });
        task.decision = decision;
    };
    return { reason: current.reason, pending: current.pending, error: current.error, revision: task.revision, reasonInput, changeReason, requestReset };
}
function UsageReset({ task, blocked }: {
    task: ReturnType<typeof useUsageResetTask>;
    blocked: boolean;
}) {
    return (<div data-policy-usage-reset onFocusCapture={revealFocusedUsageResetControl}>
    <Section title="手动重置用量">
      <p className="muted text-sm text-muted-foreground">
        清零本周期已用额度，保留历史记录与下次自动重置时间。
      </p>
      <ErrorNotice error={task.error}/>
      <Textarea ref={task.reasonInput} aria-label="重置原因" placeholder="记录重置原因" value={task.reason} disabled={blocked} onChange={(e) => task.changeReason(e.target.value)}/>
      <ActionButton onClick={() => { if (!blocked) task.requestReset(); }} disabled={blocked || !task.reason.trim()} pending={task.pending} className="mt-3.5" variant="destructive">
        重置本周期用量
      </ActionButton>
    </Section>
    </div>);
}
function AdmissionStatus({ user }: {
    user: UserRecord;
}) {
    const query = useQuery({
        queryKey: ["admission-status", user.id],
        queryFn: () => request<{
            asOf: string;
            maxLeaseSeconds: number;
            onlineIps: string[];
            activeStreams: number;
            entries: {
                instanceId: string;
                entryId: string;
                activeStreams: number;
                latestExpiry: string;
            }[];
        }>(`/users/${user.id}/admission-status`),
        // Admission reservations expire within 30 seconds. Keep this detail
        // current while the user editor is open; the query unmounts with it.
        refetchInterval: 15_000,
        refetchIntervalInBackground: false,
    });
    return (
      <Section
        title="当前在线 IP 与并发连接"
        extra={
          <ActionButton onClick={() => query.refetch()} pending={query.isFetching} variant="outline">
            刷新在线情况
          </ActionButton>
        }
      >
        <QueryState loading={query.isPending} paused={query.isPaused} loadingLayout="summary" error={query.error} retry={() => query.refetch()}>
          {query.data && (
            <div className="space-y-4">
              <div className="space-y-1 text-sm text-muted-foreground">
                <p>截至 {dateLabel(query.data.asOf)}</p>
                <p>
                  按节点上报的活跃连接统计；已断开但核心尚未回报的连接最多保留{" "}
                  {query.data.maxLeaseSeconds} 秒。
                </p>
              </div>
              <div className="grid gap-3 sm:grid-cols-2">
                <KeyValue label="在线 IP">
                  {query.data.onlineIps.length ? query.data.onlineIps.join("、") : "无有效在线 IP"}
                </KeyValue>
                <KeyValue label="并发连接数">
                  {query.data.activeStreams} 条
                </KeyValue>
              </div>
              {query.data.entries.length > 0 && (
                <DataTable
                  rowKey={(r) => `${r.instanceId}-${r.entryId}`}
                  rows={query.data.entries}
                  columns={[
                    { title: "逻辑入口", accessor: "entryId" },
                    { title: "并发连接", accessor: "activeStreams" },
                    {
                      title: "接入有效至",
                      render: (_, r) => dateLabel(r.latestExpiry),
                    },
                  ]}
                  pageSize={0}
                  compact
                />
              )}
            </div>
          )}
        </QueryState>
      </Section>
    );
}
