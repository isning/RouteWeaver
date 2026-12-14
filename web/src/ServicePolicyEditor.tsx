import { serviceCountInteger, serviceQuotaBytes, serviceRateBytes } from "./service-quota-input";
import { operationalInteger } from "./OperationalIntegerInput";
import { NumericInput } from "@/ui-patterns/numeric-input";
import { Accordion, AccordionItem, AccordionTrigger, AccordionContent } from "@/components/ui/accordion";
import { TaskPage, useTaskReturnFocus } from "@/ui-patterns/task-overlays";
import { MultiChoice } from "@/ui-patterns/choice-select";
import { Input } from "@/components/ui/input";
import { FieldLegend, FieldSet } from "@/components/ui/field";
import { useForm, AppField, AppForm } from "@/ui-patterns/form";
import { ActionButton } from "@/ui-patterns/actions";
import { useEffect, useRef, useState } from "react";
import { flushSync } from "react-dom";
import { APIError } from "./api";
import { ErrorNotice, QueryState } from "./components";
import { newID } from "./model";
import type { Service, UserRecord } from "./types";
import type { NamedRecord, ServicePolicyEditContext } from "./access-policy-model";
import { usePolicyChange } from "./AccessPolicy";
import { CycleFields, LimitFields } from "./PolicyFields";
import { loadServicePolicyEditContext } from "./service-policy-edit";
import { revealFocusedDrawerControl, revealFocusedDrawerControlAfterAccordionOpen } from "./drawer-control-visibility";
const countFields = ["onlineIpLimit", "connectionLimit"] as const;
type CountField = typeof countFields[number];
type CountText = Partial<Record<CountField, string>>;
const countLabels: Record<CountField, string> = { onlineIpLimit: "在线 IP 上限", connectionLimit: "并发逻辑流上限" };
type Props = {
    initial: Service | null;
    users: UserRecord[];
    services: Service[];
    routes: NamedRecord[];
    onClose: () => void;
    returnFocus?: HTMLElement | null;
    returnFocusFallback?: () => HTMLElement | null;
};
function newPlan(id: string): Service {
    return { id, name: "", quotaBytes: 100 * 1024 ** 3, routeIds: [], onlineIpLimit: 0, connectionLimit: 0, entryRateBps: 0,
        cycle: { mode: "monthly", day: 1, timezone: "UTC+8", anchor: new Date().toISOString() } };
}
export function ServicePolicyEditor(props: Props) {
    const returnFocus = useTaskReturnFocus(props.returnFocus);
    const [creationId, setCreationId] = useState(() => newID("service"));
    const id = props.initial?.id || creationId;
    return <ServiceEditSession key={`${props.initial ? "edit" : "create"}:${id}`} {...props} returnFocus={returnFocus} id={id} restartCreation={() => setCreationId(newID("service"))}/>;
}
function ServiceEditSession({ id, restartCreation, ...props }: Props & {
    id: string;
    restartCreation: () => void;
}) {
    const [context, setContext] = useState<ServicePolicyEditContext | null>(null);
    const [error, setError] = useState<Error | null>(null);
    const [attempt, setAttempt] = useState(0);
    useEffect(() => {
        let current = true;
        const controller = new AbortController();
        setError(null);
        loadServicePolicyEditContext(id, controller.signal).then((loaded) => {
            if (!current)
                return;
            if (!!props.initial !== loaded.precondition.exists) {
                setError(new APIError(props.initial ? "此方案已不存在，不能将旧编辑内容当作新方案保存。" : "此方案标识已存在，请使用新标识重新新建。", 409));
                return;
            }
            setContext(loaded);
        }, (failure: Error) => {
            if (current)
                setError(failure);
        });
        return () => { current = false; controller.abort(); };
    }, [id, attempt]);
    if (!context)
        return <TaskPage returnFocus={props.returnFocus} returnFocusFallback={props.returnFocusFallback} title={props.initial ? `编辑 ${props.initial.name}` : "新建服务方案"} open onOpenChange={open => {
                if (!open)
                    props.onClose();
            }} size="lg" bodyProps={{ className: "space-y-6" }}>
    <QueryState loading={!error} error={error} retry={() => setAttempt((value) => value + 1)}><></></QueryState>
    {!props.initial && error instanceof APIError && error.status === 409 && <ActionButton onClick={() => restartCreation()} variant="outline">使用新标识重新新建</ActionButton>}
  </TaskPage>;
    return <ServicePolicyDraft {...props} context={context}/>;
}
function ServicePolicyDraft({ context, ...props }: Props & {
    context: ServicePolicyEditContext;
}) {
    const [form] = useForm();
    const [value] = useState<Service>(() => structuredClone(context.record?.service || newPlan(context.target.id)));
    const acceptedQuota = useRef(value.quotaBytes);
    const pendingQuota = useRef<string | null>(null);
    const [unfinishedQuota, setUnfinishedQuota] = useState<string | null>(null);
    const [quotaKey, setQuotaKey] = useState(0);
    const acceptedRate = useRef(value.entryRateBps ?? 0);
    const rawRateText = useRef<string | undefined>(undefined);
    const pendingRate = useRef<string | null>(null);
    const [unfinishedRate, setUnfinishedRate] = useState<string | null>(null);
    const [rateKey, setRateKey] = useState(0);
    const acceptedCounts = useRef({ onlineIpLimit: value.onlineIpLimit ?? 0, connectionLimit: value.connectionLimit ?? 0 });
    const countText = useRef<CountText>({});
    const [rawCounts, setRawCounts] = useState(countText.current);
    const [countKeys, setCountKeys] = useState({ onlineIpLimit: 0, connectionLimit: 0 });
    const acceptedCycle = useRef({ day: value.cycle.day, days: value.cycle.days });
    const cycleText = useRef<Partial<Record<"day" | "days", string>>>({});
    const [rawCycle, setRawCycle] = useState(cycleText.current);
    const [limitSections, setLimitSections] = useState<string[]>([]);
    const policy = usePolicyChange({ mode: "guarded-service", users: props.users, services: props.services, routes: props.routes, onApplied: props.onClose });
    const draft = (): Service => {
        const { quotaGiB, ...values } = form.getFieldsValue(true);
        return { ...value, ...values, ...acceptedCounts.current, id: value.id, cycle: { ...value.cycle, ...values.cycle, ...acceptedCycle.current }, quotaBytes: acceptedQuota.current, entryRateBps: acceptedRate.current };
    };
    const inputQuota = (text: string) => {
        policy.clearError();
        const bytes = serviceQuotaBytes(text);
        if (bytes !== undefined) acceptedQuota.current = bytes;
        pendingQuota.current = bytes === undefined ? text : null;
        setUnfinishedQuota(pendingQuota.current);
    };
    const discardQuota = () => {
        pendingQuota.current = null;
        setUnfinishedQuota(null);
        form.setFieldValue("quotaGiB", acceptedQuota.current / 1024 ** 3);
        setQuotaKey((key) => key + 1);
        policy.clearError();
    };
    const rateReady = () => pendingRate.current === null && Number.isSafeInteger(acceptedRate.current) && acceptedRate.current >= 0;
    const inputRate = (text: string) => {
        rawRateText.current = text;
        policy.clearError();
        const bytes = serviceRateBytes(text);
        if (bytes !== undefined) acceptedRate.current = bytes;
        pendingRate.current = bytes === undefined ? text : null;
        setUnfinishedRate(pendingRate.current);
    };
    const discardRate = () => {
        rawRateText.current = undefined;
        pendingRate.current = null;
        setUnfinishedRate(null);
        form.setFieldValue("entryRateBps", acceptedRate.current);
        setRateKey((key) => key + 1);
        policy.clearError();
    };
    const countReady = (field: CountField) => {
        const raw = countText.current[field];
        return raw === undefined
            ? Number.isSafeInteger(acceptedCounts.current[field]) && acceptedCounts.current[field] >= 0
            : serviceCountInteger(raw) !== undefined;
    };
    const countsReady = () => countFields.every(countReady);
    const inputCount = (field: CountField, text: string) => {
        countText.current = { ...countText.current, [field]: text };
        setRawCounts(countText.current);
        const count = serviceCountInteger(text);
        if (count !== undefined) acceptedCounts.current[field] = count;
        policy.clearError();
    };
    const discardCount = (field: CountField) => {
        const remaining = { ...countText.current };
        delete remaining[field];
        countText.current = remaining;
        setRawCounts(remaining);
        form.setFieldValue(field, acceptedCounts.current[field]);
        setCountKeys((keys) => ({ ...keys, [field]: keys[field] + 1 }));
        policy.clearError();
    };
    const cycleValue = (field: "day" | "days") => {
        const text = cycleText.current[field];
        return operationalInteger(text ?? acceptedCycle.current[field] ?? "", 1, field === "day" ? 31 : 3660);
    };
    const cycleReady = () => {
        const mode = form.getFieldValue(["cycle", "mode"]);
        return mode === "monthly" ? cycleValue("day") !== undefined
            : mode === "fixed-days" ? cycleValue("days") !== undefined : true;
    };
    const inputCycle = (field: "day" | "days", text: string) => {
        cycleText.current = { ...cycleText.current, [field]: text };
        setRawCycle(cycleText.current);
        const count = cycleValue(field);
        if (count !== undefined) acceptedCycle.current[field] = count;
        policy.clearError();
    };
    return <TaskPage bodySurface="plain" returnFocus={props.returnFocus} returnFocusFallback={props.returnFocusFallback} title={context.precondition.exists ? `编辑 ${value.name}` : "新建服务方案"} open onOpenChange={open => {
            if (!open)
                (policy.requestClose)();
        }} pending={!(!policy.closingBlocked)} size="lg" bodyProps={{ className: "space-y-5" }}>
    <AppForm form={form} submitErrorFocusOwner={value} onFocusCapture={revealFocusedDrawerControl} onSubmitCapture={() => {
        // Remount the invalid field before Form validates, so its ordinary
        // submit-error owner can reveal and focus the actual editable control.
        if ((!rateReady() || !countsReady()) && !limitSections.includes("limits"))
            flushSync(() => setLimitSections(["limits"]));
    }} initialValues={{ ...value, onlineIpLimit: value.onlineIpLimit || 0, connectionLimit: value.connectionLimit || 0, entryRateBps: value.entryRateBps || 0, quotaGiB: value.quotaBytes / 1024 ** 3 }} onValuesChange={() => { policy.clearError(); }} onFinish={() => { if (!policy.closingBlocked && pendingQuota.current === null && rateReady() && countsReady() && cycleReady()) policy.propose({ service: draft() }, context.precondition); }}>
      <ErrorNotice error={policy.error} focusRef={policy.errorFocusRef}/>
        <div className="rounded-lg border bg-card p-5 sm:p-6">
          <AppField name="name" label="服务方案名称" rules={[{ required: true, whitespace: true }]}>
            <Input />
          </AppField>
        </div>
        <div className="policy-field-group rounded-lg border bg-card p-5 sm:p-6">
        <FieldSet className="min-w-0 gap-4">
          <FieldLegend className="mb-0 w-full border-b pb-3 text-base font-semibold tracking-tight text-foreground">流量与重置</FieldLegend>
          <AppField name="quotaGiB" label="周期额度（GiB，0 为不限额）" rules={[
            { required: true },
            {
                validator: () => pendingQuota.current === null && Number.isSafeInteger(acceptedQuota.current) && acceptedQuota.current >= 0
                    ? Promise.resolve()
                    : Promise.reject(new Error("额度必须能表示为安全范围内的整数字节")),
            },
        ]} trigger="onValueChange" validateTrigger="onInputText">
            <NumericInput min={0} max={Number.MAX_SAFE_INTEGER / 1024 ** 3} resetKey={quotaKey} onInputText={inputQuota}/>
          </AppField>
          {unfinishedQuota !== null && <div role="status" className="space-y-2">
            <p>输入「{unfinishedQuota}」无法换算为有效字节数，请修改后再保存；当前额度为 {acceptedQuota.current} 字节。</p>
            <ActionButton onClick={discardQuota} variant="outline">放弃未完成输入，保留当前额度</ActionButton>
          </div>}
          <CycleFields planDefaults numericControls={{
              day: { onInput: text => inputCycle("day", text), valid: () => cycleValue("day") !== undefined, initialInputText: rawCycle.day },
              days: { onInput: text => inputCycle("days", text), valid: () => cycleValue("days") !== undefined, initialInputText: rawCycle.days },
          }}/>
          <p className="muted text-sm text-muted-foreground">
            用户组首次设置账号周期时使用；已有周期和用量继续保留，方案额度按优先级选用一份，个人覆盖优先。
          </p>
        </FieldSet>
        </div>
        <div className="policy-field-group rounded-lg border bg-card p-5 sm:p-6">
        <FieldSet className="min-w-0 gap-4">
          <FieldLegend className="mb-0 w-full border-b pb-3 text-base font-semibold tracking-tight text-foreground">线路权限</FieldLegend>
          <AppField name="routeIds" label="方案授权线路" trigger="onValueChange">
            <MultiChoice options={props.routes.map((r) => ({ value: r.id, label: r.name }))}/>
          </AppField>
        </FieldSet>
        </div>
        <div className="rounded-lg border bg-card px-5 py-2 sm:px-6">
        <Accordion type="multiple" value={limitSections} onValueChange={setLimitSections}>{([
            {
                key: "limits",
                label: "\u5728\u7EBF\u3001\u5E76\u53D1\u4E0E\u901F\u7387\u9650\u5236",
                children: <LimitFields rateInput={{ onInput: inputRate, valid: rateReady, resetKey: rateKey, initialInputText: rawRateText.current }} countInputs={Object.fromEntries(countFields.map(field => [field, {
                    onInput: (text: string) => inputCount(field, text), valid: () => countReady(field), resetKey: countKeys[field], initialInputText: rawCounts[field],
                }]))}/>,
            },
        ]).map(section => <AccordionItem key={section.key} value={String(section.key)} className="border-b-0"><AccordionTrigger>{section.label}</AccordionTrigger><AccordionContent className="space-y-4 px-1" onAnimationEnd={revealFocusedDrawerControlAfterAccordionOpen}>{section.children}</AccordionContent></AccordionItem>)}</Accordion>
        </div>
        {unfinishedRate !== null && <div role="status" className="space-y-2">
          <p>限速输入「{unfinishedRate}」暂不可用。请修正 Mbps 数值，或保留上一个有效限速。</p>
          <ActionButton onClick={discardRate} variant="outline">放弃本次输入，保留上一个有效限速</ActionButton>
        </div>}
        {countFields.filter(field => rawCounts[field] !== undefined && !countReady(field)).map(field => <div key={field} role="status" className="space-y-2">
          <p>{countLabels[field]}「{rawCounts[field]}」格式无效，请填写大于或等于 0 的整数，或保留原有上限。</p>
          <ActionButton onClick={() => discardCount(field)} variant="outline">{field === "onlineIpLimit" ? "放弃输入，保留 IP 上限" : "放弃输入，保留并发上限"}</ActionButton>
        </div>)}

      <div className="form-footer flex flex-wrap items-center justify-end gap-2 rounded-lg border bg-card px-5 py-3.5">
        <ActionButton disabled={policy.closingBlocked} onClick={policy.requestClose} variant="outline">取消</ActionButton>
        <ActionButton type="submit" aria-label="预览影响" aria-busy={policy.pending} keepFocusableWhilePending pending={policy.pending} variant="default">预览影响</ActionButton>
      </div>
    </AppForm>
    {policy.dialog}
  </TaskPage>;
}
