import { NumericInput } from "@/ui-patterns/numeric-input";
import { TaskSheet, useTaskReturnFocus } from "@/ui-patterns/task-overlays";
import { ChoiceSelect, MultiChoice } from "@/ui-patterns/choice-select";
import { Input } from "@/components/ui/input";
import { useForm, AppField, AppForm } from "@/ui-patterns/form";
import { ActionButton } from "@/ui-patterns/actions";
import { useEffect, useRef, useState } from "react";
import { APIError } from "./api";
import { ErrorNotice, QueryState } from "./components";
import { newID } from "./model";
import type { Service, UserRecord } from "./types";
import type { GroupPolicyEditContext, NamedRecord, UserGroup } from "./access-policy-model";
import { usePolicyChange } from "./AccessPolicy";
import { loadGroupPolicyEditContext } from "./service-policy-edit";
import { operationalInteger } from "./OperationalIntegerInput";
type Props = {
    initial: UserGroup | null;
    users: UserRecord[];
    services: Service[];
    routes: NamedRecord[];
    onClose: () => void;
    returnFocus?: HTMLElement | null;
    returnFocusFallback?: () => HTMLElement | null;
};
const newGroup = (id: string): UserGroup => ({ id, name: "", serviceId: "", priority: 0, memberIds: [] });
const priorityError = "请输入有效的 32 位整数优先级";
// Reuse the bounded decimal-intent parser, extending its positive range to
// signed group priorities and exact zero. Never round a fractional tail away.
function groupPriority(raw: string): number | undefined {
    if (raw.length > 256) return undefined;
    const match = /^([+-]?)(?:(\d+)(?:\.(\d*))?|\.(\d+))(?:[eE]([+-]?\d+))?$/.exec(raw);
    if (!match || match[0] !== raw) return undefined;
    if (!/[1-9]/.test((match[2] ?? "") + (match[3] ?? match[4] ?? ""))) return 0;
    const negative = match[1] === "-";
    const magnitude = operationalInteger(raw.replace(/^[+-]/, ""), 1, negative ? 2147483648 : 2147483647);
    return magnitude === undefined ? undefined : negative ? -magnitude : magnitude;
}
const options = (records: NamedRecord[]) => {
    const identities = new Map<string, Set<string>>();
    const identityCaptions = new Set<string>();
    for (const record of records) {
        const ids = identities.get(record.name) ?? new Set<string>();
        ids.add(record.id);
        identities.set(record.name, ids);
        identityCaptions.add(`${record.name}，标识：${record.id}`);
    }
    return records.map((record) => {
        const showIdentity = identities.get(record.name)!.size > 1 || identityCaptions.has(record.name);
        return {
            value: record.id,
            label: showIdentity ? <span>{record.name}<span className="block text-xs text-muted-foreground [overflow-wrap:anywhere]">标识：<code>{record.id}</code></span></span> : record.name,
            "aria-label": showIdentity ? `${record.name}，标识：${record.id}` : record.name,
            searchText: `${record.name} ${record.id}`,
        };
    });
};
// Local ownership deliberately mirrors ServicePolicyEditor. The transport guard
// and preview/apply state machine are shared; no independent token/session exists.
export function GroupPolicyEditor(props: Props) {
    const returnFocus = useTaskReturnFocus(props.returnFocus);
    const [creationId, setCreationId] = useState(() => newID("group"));
    const id = props.initial?.id || creationId;
    return <GroupEditSession key={`${props.initial ? "edit" : "create"}:${id}`} {...props} returnFocus={returnFocus} id={id} restartCreation={() => setCreationId(newID("group"))}/>;
}
function GroupEditSession({ id, restartCreation, ...props }: Props & {
    id: string;
    restartCreation: () => void;
}) {
    const [context, setContext] = useState<GroupPolicyEditContext | null>(null);
    const [error, setError] = useState<Error | null>(null), [attempt, setAttempt] = useState(0);
    useEffect(() => {
        let current = true;
        const controller = new AbortController();
        setError(null);
        loadGroupPolicyEditContext(id, controller.signal).then((loaded) => {
            if (!current)
                return;
            if (!!props.initial !== loaded.precondition.exists) {
                setError(new APIError(props.initial ? "此用户组已不存在，不能将旧编辑内容当作新用户组保存。" : "此用户组标识已存在，请使用新标识重新新建。", 409));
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
        return <TaskSheet returnFocus={props.returnFocus} returnFocusFallback={props.returnFocusFallback} title={props.initial ? `编辑 ${props.initial.name}` : "新建用户组"} open onOpenChange={open => {
                if (!open)
                    props.onClose();
            }} size="lg" bodyProps={{ className: "space-y-6" }}>
    <QueryState loading={!error} error={error} retry={() => setAttempt((value) => value + 1)}><></></QueryState>
    {!props.initial && error instanceof APIError && error.status === 409 && <ActionButton onClick={() => restartCreation()} variant="outline">使用新标识重新新建</ActionButton>}
  </TaskSheet>;
    return <GroupPolicyDraft {...props} context={context}/>;
}
function GroupPolicyDraft({ context, ...props }: Props & {
    context: GroupPolicyEditContext;
}) {
    const [form] = useForm();
    const [value] = useState<UserGroup>(() => structuredClone(context.record?.group || newGroup(context.target.id)));
    const priorityText = useRef<string | undefined>(undefined);
    const [rawPriority, setRawPriority] = useState<string | undefined>(undefined);
    const policy = usePolicyChange({ mode: "guarded-group", users: props.users, services: props.services, routes: props.routes, onApplied: props.onClose });
    // The guarded group task owns this exact store-conflict response. Other
    // statuses/envelopes and latest-version read errors keep their own message.
    const stalePolicyConflict = policy.error instanceof APIError && policy.error.status === 409 &&
        policy.error.message === "resource changed; reload and retry" &&
        typeof policy.error.details === "object" && policy.error.details !== null &&
        Object.keys(policy.error.details).length === 1 && "detail" in policy.error.details &&
        policy.error.details.detail === policy.error.message;
    const draft = (): UserGroup => ({ ...value, ...form.getFieldsValue(true), id: value.id });
    const inputPriority = (text: string) => {
        priorityText.current = text;
        setRawPriority(text);
        policy.clearError();
    };
    const priorityValue = () => groupPriority(priorityText.current ?? String(form.getFieldValue("priority") ?? ""));
    return <TaskSheet returnFocus={props.returnFocus} returnFocusFallback={props.returnFocusFallback} title={context.precondition.exists ? `编辑 ${value.name}` : "新建用户组"} open onOpenChange={open => {
            if (!open)
                (policy.requestClose)();
        }} pending={!(!policy.closingBlocked)} size="lg" bodyProps={{ className: "space-y-6" }}>
    <AppForm form={form} submitErrorFocusOwner={value} initialValues={value} onValuesChange={() => { policy.clearError(); }} onFinish={() => {
        const priority = priorityValue();
        if (!policy.closingBlocked && priority !== undefined) policy.propose({ group: { ...draft(), priority } }, context.precondition);
    }}>
      <ErrorNotice error={policy.error} focusRef={policy.errorFocusRef} presentation={stalePolicyConflict ? {
          title: "操作未完成", recovery: "草稿尚未保存，请检查最新版本。", detailsLabel: "查看技术详情",
      } : undefined}/>
      <AppField name="name" label="用户组名称" rules={[{ required: true, whitespace: true, message: "请输入用户组名称" }]}><Input /></AppField>
      <AppField name="serviceId" label="组服务方案" rules={[{ required: true, message: "请选择服务方案" }]} trigger="onValueChange"><ChoiceSelect options={options(props.services)}/></AppField>
      <AppField name="memberIds" label="组成员" trigger="onValueChange"><MultiChoice options={options(props.users)} bulkActions /></AppField>
      <AppField name="priority" label="用户组优先级" description="数字越大优先级越高；若同一用户同时属于多个同优先级的用户组，这些组不能绑定不同的服务方案。" required rules={[{ validator: () => priorityValue() === undefined ? Promise.reject(new Error(priorityError)) : Promise.resolve() }]} trigger="onValueChange" validateTrigger="onInputText"><NumericInput precision={0} min={-2147483648} max={2147483647} onInputText={inputPriority} aria-invalid={rawPriority !== undefined && groupPriority(rawPriority) === undefined || undefined}/></AppField>
      <div className="form-footer flex flex-wrap items-center justify-end gap-2 border-t pt-4"><ActionButton disabled={policy.closingBlocked} onClick={policy.requestClose} variant="outline">取消</ActionButton><ActionButton type="submit" aria-label="预览影响" aria-busy={policy.pending} keepFocusableWhilePending pending={policy.pending} variant="default">预览影响</ActionButton></div>
    </AppForm>
    {policy.dialog}
  </TaskSheet>;
}
