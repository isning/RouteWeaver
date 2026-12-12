export const clientTargets = [
  { value: "mihomo", label: "Mihomo 1.19.32", version: "1.19.32" },
  { value: "sing-box", label: "sing-box 1.14.3", version: "1.14.3" },
  { value: "sing-box@1.14.4", label: "sing-box 1.14.4", version: "1.14.4" },
];
export const publicationClientTargets = [
  ...clientTargets,
  { value: "xray", label: "Xray 26.10.31", version: "26.10.31" },
  { value: "xray@26.3.27", label: "Xray 26.3.27", version: "26.3.27" },
];
export function clientTarget(adapterId: string) {
  const selected = publicationClientTargets.find((t) => t.value === adapterId);
  if (!selected) throw new Error("请选择受支持的客户端");
  return { adapterId: selected.value.split("@")[0], version: selected.version };
}

export function clientTargetValue(target: {adapterId: string; version: string}) {
  return publicationClientTargets.find((option) => option.version === target.version && option.value.split("@")[0] === target.adapterId)?.value ?? target.adapterId;
}
