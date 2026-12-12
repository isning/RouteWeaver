import { useId, useState } from "react";
import { useMutation, useQuery } from "@tanstack/react-query";
import { Input } from "@/components/ui/input";
import { ActionButton } from "@/ui-patterns/actions";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { ErrorNotice, InlineEmpty } from "./components";
import { downloadAuthenticatedFile, list, request, saveRecord } from "./api";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { useUnsavedChanges } from "./navigation";
import { WireGuardConnectorFields } from "./WireGuardConnectorFields";
import type { WireGuardOptions } from "./types";

const kind = "me/wireguard-clients";
const emptyTunnel: WireGuardOptions = { privateKey: "", addresses: [], peers: [] };

type WireGuardClient = {
  id: string;
  name: string;
  revisionToken?: string;
  tunnel: WireGuardOptions & { dns?: string[]; listenPort?: number };
};

export function WireGuardClients() {
  const [open, setOpen] = useState(false);
  return <>
    <ActionButton variant="outline" onClick={() => setOpen(true)}>WireGuard 配置</ActionButton>
    {open && <WireGuardClientDialog onClose={() => setOpen(false)} />}
  </>;
}

function WireGuardClientDialog({ onClose }: { onClose: () => void }) {
  const formId = useId();
  const [importing, setImporting] = useState(false);
  const [readingFile, setReadingFile] = useState(false);
  const [file, setFile] = useState<File>();
  const [editing, setEditing] = useState<WireGuardClient>();
  const [name, setName] = useState("");
  const [dns, setDNS] = useState("");
  const [listenPort, setListenPort] = useState("");
  const [dirty, setDirty] = useState(false);
  const [inputError, setInputError] = useState("");
  useUnsavedChanges(dirty);
  const { confirm, confirming } = useDiscardConfirmation("wireguard-client");
  const records = useQuery({ queryKey: ["wireguard-clients"], queryFn: () => list<WireGuardClient>(`/${kind}`) });
  const edit = (record: WireGuardClient) => {
    setEditing(record);
    setName(record.name);
    setDNS(record.tunnel.dns?.join(", ") ?? "");
    setListenPort(record.tunnel.listenPort?.toString() ?? "");
    setDirty(false);
    setInputError("");
  };
  const reveal = useMutation({
    gcTime: 0,
    mutationFn: (id: string) => request<WireGuardClient>(`/${kind}/${encodeURIComponent(id)}/reveal`),
    onSuccess: record => { edit(record); reveal.reset(); },
  });
  const save = useMutation({
    gcTime: 0,
    mutationFn: (record: WireGuardClient | { id: ""; name: string; content: string }) => saveRecord<WireGuardClient>(kind, record, !record.id),
    onSuccess: () => {
      setEditing(undefined);
      setImporting(false);
      setFile(undefined);
      setDirty(false);
      save.reset();
      void records.refetch();
    },
  });
  const remove = useMutation({
    mutationFn: (record: WireGuardClient) => request(`/${kind}/${encodeURIComponent(record.id)}`, {
      method: "DELETE",
      headers: { "If-Match": record.revisionToken ?? "" },
    }),
    onSuccess: () => { void records.refetch(); },
  });
  const pending = reveal.isPending || save.isPending || remove.isPending || confirming || readingFile;
  const exit = (closeDialog: boolean) => {
    if (pending) return;
    const finish = () => {
      if (closeDialog || (!editing && !importing)) onClose();
      else {
        setEditing(undefined);
        setImporting(false);
        setFile(undefined);
        setDirty(false);
        save.reset();
        reveal.reset();
      }
    };
    if (dirty) confirm({ title: "放弃 WireGuard 配置修改？", description: "尚未保存的修改会丢失", confirmLabel: "放弃修改", cancelLabel: "继续编辑" }, finish);
    else finish();
  };

  return <TaskDialog open title={importing ? "导入 WireGuard 配置" : editing ? (editing.id ? "编辑 WireGuard 配置" : "新建 WireGuard 配置") : "WireGuard 配置"}
    onOpenChange={next => { if (!next) exit(true); }} pending={pending}
    footer={<div className="flex flex-wrap justify-end gap-2">
      <ActionButton variant="outline" onClick={() => exit(false)} disabled={pending}>{editing || importing ? "返回" : "关闭"}</ActionButton>
      {editing || importing ? <ActionButton type="submit" form={formId} pending={save.isPending || readingFile} disabled={pending}>{importing ? "导入配置" : "保存配置"}</ActionButton>
        : <>
          <ActionButton variant="outline" disabled={pending} onClick={() => {
            setName("");
            setInputError("");
            setImporting(true);
          }}>导入文件</ActionButton>
          <ActionButton disabled={pending} onClick={() => edit({ id: "", name: "", tunnel: emptyTunnel })}>新建配置</ActionButton>
        </>}
    </div>}>
    <ErrorNotice error={records.error ?? reveal.error ?? save.error ?? remove.error} />
    {importing ? <form id={formId} noValidate className="space-y-4" onChange={() => setDirty(true)} onSubmit={async event => {
      event.preventDefault();
      if (pending) return;
      if (!file || !name.trim()) { setInputError("请填写名称并选择配置文件"); return; }
      if (file.size > 128 * 1024) { setInputError("配置文件大小不能超过 128 KiB"); return; }
      setInputError("");
      setReadingFile(true);
      try {
        save.mutate({ id: "", name: name.trim(), content: await file.text() });
      } catch {
        setInputError("无法读取文件，请重新选择");
      } finally {
        setReadingFile(false);
      }
    }}>
      {inputError && <p role="alert" className="text-sm text-destructive">{inputError}</p>}
      <label className="grid gap-2 text-sm">名称<Input value={name} required maxLength={128} onChange={event => setName(event.target.value)} /></label>
      <label className="grid gap-2 text-sm">WireGuard 配置文件<Input type="file" accept=".conf" required onChange={event => setFile(event.target.files?.[0])} /></label>
    </form> : editing ? <>
      {inputError && <p role="alert" className="text-sm text-destructive">{inputError}</p>}
      <WireGuardConnectorFields initial={editing.tunnel} formId={formId} onChange={() => setDirty(true)} onSubmit={tunnel => {
        if (pending) return;
        if (!name.trim() || !tunnel.privateKey || !tunnel.addresses.length || !tunnel.peers.length) {
          setInputError("请填写名称、私钥、接口地址和至少一个 Peer");
          return;
        }
        setInputError("");
        const resolvers = dns.split(/[\s,]+/).filter(Boolean);
        save.mutate({ ...editing, name: name.trim(), tunnel: {
          ...tunnel, ...(resolvers.length ? { dns: resolvers } : {}),
          ...(listenPort ? { listenPort: Number(listenPort) } : {}),
        } });
      }}>
        <label className="grid gap-2 text-sm">名称<Input value={name} required maxLength={128} onChange={event => setName(event.target.value)} /></label>
        <div className="grid gap-3 sm:grid-cols-2">
          <label className="grid gap-2 text-sm">DNS<Input value={dns} placeholder="10.64.0.53" onChange={event => setDNS(event.target.value)} /></label>
          <label className="grid gap-2 text-sm">本地监听端口<Input type="number" min={1} max={65535} value={listenPort} onChange={event => setListenPort(event.target.value)} /></label>
        </div>
      </WireGuardConnectorFields>
    </> : <div className="grid gap-3">
      {records.isPending && <p role="status" className="text-sm text-muted-foreground">正在读取配置</p>}
      {records.isSuccess && !records.data.length && <InlineEmpty>暂无 WireGuard 配置</InlineEmpty>}
      {records.data?.map(record => <div key={record.id} className="flex flex-wrap items-center justify-between gap-2 rounded-lg border p-3">
        <span className="min-w-0 break-all text-sm font-medium">{record.name}</span>
        <div className="flex flex-wrap gap-2">
          <ActionButton variant="outline" disabled={pending} onClick={() => reveal.mutate(record.id)} aria-label={`编辑 ${record.name}`}>编辑</ActionButton>
          <ActionButton variant="ghost" disabled={pending} aria-label={`下载 ${record.name}`} onClick={() => {
            setInputError("");
            void downloadAuthenticatedFile(
              `/${kind}/${encodeURIComponent(record.id)}/download`,
              "wireguard.conf",
            ).catch((err) => {
              setInputError(err instanceof Error ? err.message : "下载配置失败");
            });
          }}>下载配置</ActionButton>
          <ActionButton variant="ghost" disabled={pending || !record.revisionToken} aria-label={`删除 ${record.name}`} onClick={() => confirm({
            title: `删除「${record.name}」？`,
            description: "平台将移除此配置，已下载的文件仍可使用",
            confirmLabel: "删除配置",
            cancelLabel: "保留配置",
          }, () => remove.mutate(record))}>删除</ActionButton>
        </div>
      </div>)}
    </div>}
  </TaskDialog>;
}
