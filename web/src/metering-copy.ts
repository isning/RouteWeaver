const baseMeteringReasonCopy: Record<string, string> = {
  not_required: "当前线路无需按订阅单独计量。",
  not_platform_only: "外部或混合来源不支持按订阅单独计量。",
  entry_limit: "单份订阅最多支持 16 条平台线路，请减少所选线路。",
  authorization_unavailable: "线路授权暂不可用，请稍后重新检查。",
  service_inactive: "当前服务不可用，请先恢复服务后重新检查。",
  route_not_ready: "所选线路尚未准备好，请待线路配置完成后重新检查。",
  unavailable: "暂时无法确认独立计量是否可用，请重新检查。",
};

export function meteringReasonCopyForRole(
  reason: string | undefined,
  isAdmin: boolean,
): string {
  if (reason === "authorization_required") {
    return isAdmin
      ? "请先在传统转发路径配置中允许所选部署创建独立计量订阅。"
      : "请管理员先允许所选线路创建独立计量订阅。";
  }
  if (reason === "capacity_reached") {
    return isAdmin
      ? "独立订阅数量已达上限，请停用不再使用的订阅或调整配额。"
      : "独立订阅数量已达上限，请停用不再使用的订阅或联系管理员。";
  }
  if (reason && Object.prototype.hasOwnProperty.call(baseMeteringReasonCopy, reason)) {
    return baseMeteringReasonCopy[reason];
  }
  return baseMeteringReasonCopy.unavailable;
}
