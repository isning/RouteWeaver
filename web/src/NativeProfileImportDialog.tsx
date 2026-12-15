import { useState } from "react";
import { Input } from "@/components/ui/input";
import { Textarea } from "@/components/ui/textarea";
import { ActionButton } from "@/ui-patterns/actions";
import { TaskDialog } from "@/ui-patterns/task-overlays";
import { Notice } from "@/ui-patterns/notice";
import { ErrorNotice } from "./components";
import { request } from "./api";
import { useUnsavedChanges } from "./navigation";
import { useDiscardConfirmation } from "./useDiscardConfirmation";
import { Select, SelectContent, SelectItem, SelectTrigger, SelectValue } from "@/components/ui/select";
import type { Profile } from "./types";

type ImportWarning = { message: string; sections?: string[] };
type ResourceRequirement = {
  name: string; type: string; behavior?: string; format: string;
  url?: string; path?: string; intervalSeconds?: number; available: { id: string; name: string }[];
};
type ImportResult = { profile?: Profile; warnings: ImportWarning[]; resourceRequirements?: ResourceRequirement[] };

export function NativeProfileImportDialog({
  open,
  onOpenChange,
  onImported,
  format = "mihomo",
}: {
  open: boolean;
  onOpenChange(open: boolean): void;
  onImported(profile: Profile): void;
  format?: "mihomo" | "sing-box" | "xray";
}) {
  const [name, setName] = useState("");
  const [content, setContent] = useState("");
  const [result, setResult] = useState<ImportResult | null>(null);
  const [error, setError] = useState<Error | null>(null);
  const [pending, setPending] = useState(false);
  const [resourceMap, setResourceMap] = useState<Record<string, string>>({});
  const dirty = open && (Boolean(name.trim()) || Boolean(content.trim()) || result !== null);
  const { confirm, confirming } = useDiscardConfirmation(`native-profile-import:${format}`);
  useUnsavedChanges(dirty || pending);

  const resetAndClose = () => {
    setName("");
    setContent("");
    setResult(null);
    setResourceMap({});
    setError(null);
    onOpenChange(false);
  };
  const requestClose = () => {
    if (pending || confirming) return;
    if (dirty) {
      confirm(
        {
          title: "放弃导入内容？",
          description: "关闭后将清除当前已填写的配置名称、内容与预检结果。",
          confirmLabel: "放弃导入",
          cancelLabel: "继续导入",
        },
        resetAndClose,
      );
      return;
    }
    resetAndClose();
  };

  const updateContent = (next: string) => {
    setContent(next);
    setResult(null);
    setResourceMap({});
    setError(null);
  };
  const readFile = async (file?: File) => {
    if (!file) return;
    if (file.size > 16 * 1024 * 1024) {
      setError(new Error("配置文件不能超过 16 MiB"));
      return;
    }
    try {
      setName((current) => current || file.name.replace(/\.(ya?ml|json)$/i, ""));
      updateContent(await file.text());
    } catch {
      setError(new Error("无法读取文件，请重新选择"));
    }
  };
  const inspect = async () => {
    if (pending) return;
    if (!name.trim() || !content.trim()) {
      setError(new Error("请填写配置名称并选择文件或粘贴配置内容"));
      return;
    }
    if (new TextEncoder().encode(content).byteLength > 16 * 1024 * 1024) {
      setError(new Error("配置内容不能超过 16 MiB"));
      return;
    }
    setPending(true);
    setError(null);
    setResult(null);
    try {
      const imported = await request<ImportResult>(`/me/profiles/import/${format}`, {
        method: "POST",
        body: JSON.stringify({
          name: name.trim(), content,
          ...(Object.keys(resourceMap).length ? { resources: resourceMap } : {}),
        }),
      });
      setResult(imported);
    } catch (cause) {
      setError(cause instanceof Error ? cause : new Error("配置导入失败"));
    } finally {
      setPending(false);
    }
  };

  return (
    <TaskDialog
      open={open}
      onOpenChange={(next) => {
        if (!next) requestClose();
      }}
      title={`导入 ${format === "mihomo" ? "Mihomo" : format === "sing-box" ? "sing-box" : "Xray"} 配置`}
      description="包含无法识别规则的配置会被拦截，其他未转换的附加设置会在预检后列出。"
      size="xl"
      scrollMode="auto"
      pending={pending || confirming}
      footer={
        <div className="flex flex-wrap justify-end gap-2">
          <ActionButton variant="outline" disabled={pending || confirming} onClick={requestClose}>
            取消
          </ActionButton>
          {result?.profile ? (
            <ActionButton
              pending={pending}
              disabled={confirming}
              onClick={() => {
                if (!result.profile) return;
                const imported = result.profile;
                setName("");
                setContent("");
                setResult(null);
                setResourceMap({});
                setError(null);
                onImported(imported);
              }}
            >
              在编辑器中查看
            </ActionButton>
          ) : (
            <ActionButton
              pending={pending}
              disabled={!!result?.resourceRequirements?.some((item) => !resourceMap[item.name])}
              onClick={inspect}
            >
              {result?.resourceRequirements?.length ? "继续导入" : "检查配置"}
            </ActionButton>
          )}
        </div>
      }
    >
      <div className="grid min-w-0 gap-4">
        <ErrorNotice error={error} />
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          配置名称
          <Input value={name} onChange={(event) => { setName(event.target.value); setResult(null); }} maxLength={160} />
        </label>
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          选择配置文件
          <Input
            type="file"
          accept={format === "mihomo" ? ".yaml,.yml,.json,application/yaml,application/json,text/yaml" : ".json,application/json"}
            onChange={(event) => void readFile(event.target.files?.[0])}
          />
        </label>
        <label className="grid min-w-0 gap-2 text-sm font-medium">
          或粘贴配置内容
          <Textarea
            value={content}
            onChange={(event) => updateContent(event.target.value)}
            rows={14}
            spellCheck={false}
            className="min-h-64 font-mono text-xs"
          />
        </label>
        {result?.resourceRequirements?.length ? (
          <section className="grid gap-3 rounded-lg border p-4" aria-label="映射规则集">
            <h3 className="text-sm font-medium">为规则集选择规则资源</h3>
            {result.resourceRequirements.map((item) => (
              <label key={item.name} className="grid min-w-0 gap-2 text-sm">
                <span className="flex flex-wrap items-center gap-x-2">
                  <span>{item.name}</span>
                  <span className="flex flex-wrap items-center gap-x-2 text-muted-foreground">
                    <span>{item.format}</span>
                    {item.behavior ? <span>{item.behavior}</span> : null}
                    {item.intervalSeconds ? <span>{item.intervalSeconds} 秒更新间隔</span> : null}
                  </span>
                </span>
                {item.url ? <span className="break-all text-xs text-muted-foreground">{item.url}</span> : null}
                <Select
                  value={resourceMap[item.name] ?? ""}
                  onValueChange={(value) => setResourceMap((current) => ({ ...current, [item.name]: value }))}
                >
                  <SelectTrigger aria-label={`规则集 ${item.name}`}>
                    <SelectValue placeholder={item.available.length ? "选择匹配的规则资源" : "没有匹配的规则资源"} />
                  </SelectTrigger>
                  <SelectContent>
                    {item.available.map((resource) => <SelectItem key={resource.id} value={resource.id}>{resource.name}</SelectItem>)}
                  </SelectContent>
                </Select>
              </label>
            ))}
            <p className="text-sm text-muted-foreground">
              {result.resourceRequirements.some((item) => !item.available.length)
                ? "如缺少匹配项，请先前往「规则资源」添加后再绑定。"
                : null}
              远程规则由客户端按更新间隔自动拉取；本地上传的规则更新后需重新同步并发布配置。
            </p>
          </section>
        ) : null}
        {result?.profile && (
          result.warnings.length ? result.warnings.map((warning, index) => (
            <Notice key={`${warning.message}:${index}`} tone="warning" title={warning.message}>
              {warning.sections?.length ? `未导入：${warning.sections.join("、")}` : null}
            </Notice>
          )) : (
            <Notice title="配置检查通过">代理、策略组和规则已转换。请在编辑器中检查并保存。</Notice>
          )
        )}
      </div>
    </TaskDialog>
  );
}

