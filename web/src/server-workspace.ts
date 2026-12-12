export type ServerWorkspaceSection = "overview" | "cores" | "records" | "diagnostics" | "network-monitor";
const sections: readonly string[] = ["overview", "cores", "records", "diagnostics", "network-monitor"];
const returnHashPattern = /^#(servers|routes|published-routes|fleet)(\?[A-Za-z0-9_=&%.-]*)?$/;

/** URL state carries identity and view only, never credentials or edits. */
export function serverWorkspaceHash(hostId: string, instanceId?: string, section: ServerWorkspaceSection = instanceId ? "cores" : "overview") {
  const query = new URLSearchParams({ host: hostId });
  if (instanceId) query.set("instance", instanceId);
  if (section !== (instanceId ? "cores" : "overview")) query.set("section", section);
  return `#servers?${query}`;
}

export function coreWorkspaceHash(hostId: string, instanceId: string, returnTo?: string) {
  const query = new URLSearchParams({ host: hostId, instance: instanceId });
  if (returnTo && returnHashPattern.test(returnTo)) query.set("returnTo", returnTo);
  return `#servers?${query}`;
}

export function readServerWorkspace(hash: string): { hostId: string | null; instanceId: string | null; section: ServerWorkspaceSection; returnTo: string | null } | null {
  if (hash.split("?")[0] !== "#servers") return null;
  const query = new URLSearchParams(hash.split("?")[1] || "");
  if (["host", "instance", "section", "returnTo"].some((key) => query.getAll(key).length > 1)) return null;
  const hostId = query.get("host");
  const instanceId = query.get("instance");
  const returnTo = query.get("returnTo");
  if ((!hostId && (query.has("host") || query.has("instance") || query.has("section") || query.has("returnTo"))) || (query.has("instance") && !instanceId)) return null;
  if (query.has("returnTo") && (!instanceId || !returnTo || !returnHashPattern.test(returnTo))) return null;
  const section = query.get("section") || (instanceId ? "cores" : "overview");
  if (!sections.includes(section)) return null;
  return { hostId, instanceId, section: section as ServerWorkspaceSection, returnTo };
}
