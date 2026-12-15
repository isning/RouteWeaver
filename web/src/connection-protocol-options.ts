import type { Connection } from "./types";

// Canonicalize editable protocol values without discarding unsupported intent.
export function normalizeProtocolOptions(connection: Connection): Connection {
  const copy = { ...connection } as Connection & { naiveHeaderRows?: { name: string; value?: string }[] };
  if (copy.protocol === "naive" && copy.naiveHeaderRows) {
    if (copy.naiveHeaderRows.length > 0) {
      copy.naiveHeaders = Object.fromEntries(copy.naiveHeaderRows.map(({ name, value }) => [name, value ?? ""]));
    } else delete copy.naiveHeaders;
  }
  delete copy.naiveHeaderRows;
  if (copy.protocol !== "shadowtls") delete copy.shadowTlsVersion;
  else if (copy.shadowTlsVersion === 1) delete copy.password;
  if (copy.protocol !== "naive") {
    delete copy.naiveHeaders;
    delete copy.naiveQuic;
    delete copy.naiveConcurrency;
    delete copy.naiveReceiveWindow;
  }
  if (copy.protocol === "naive" && copy.tls?.echConfig) {
    const value = copy.tls.echConfig.trim();
    const pem = value.match(/^-----BEGIN ECH CONFIGS-----\s+([A-Za-z0-9+/=\s]+?)\s+-----END ECH CONFIGS-----$/);
    copy.tls = { ...copy.tls, echConfig: pem ? pem[1].replace(/\s/g, "") : value };
  }
  if (!copy.naiveQuic) {
    delete copy.naiveQuicCongestionControl;
    delete copy.naiveQuicSessionReceiveWindow;
  }
  if (copy.sshAlgorithms) {
    const algorithms = { ...copy.sshAlgorithms };
    for (const key of ["hostKeyAlgorithms", "ciphers", "macs", "keyExchanges"] as const) {
      const values = algorithms[key]?.map(value => value.trim()).filter(Boolean);
      if (values?.length) algorithms[key] = values;
      else delete algorithms[key];
    }
    copy.sshAlgorithms = algorithms;
  }
  if (copy.multiplex?.enabled === false) delete copy.multiplex;
  if (copy.hysteria2) {
    const h = { ...copy.hysteria2 };
    if (h.obfs) {
      h.obfs = { ...h.obfs, type: h.obfs.type || "salamander" };
      for (const key of ["minPacketSize", "maxPacketSize"] as const) {
        const raw = h.obfs[key] as unknown;
        if (raw === "" || raw == null) delete h.obfs[key];
        else if (/^\d+$/.test(String(raw))) h.obfs[key] = Number(raw);
      }
      if (!h.obfs.password && h.obfs.type === "salamander") delete h.obfs;
    }
    for (const key of ["upMbps", "downMbps", "hopIntervalSeconds", "initialPacketSize"] as const) {
      const raw = h[key] as unknown;
      if (raw === "" || raw == null) delete h[key];
      else if (/^\d+$/.test(String(raw))) h[key] = Number(raw);
    }
    if (Array.isArray(h.serverPorts) && h.serverPorts.every(value => typeof value === "string")) {
      h.serverPorts = h.serverPorts.map((s) => s.trim()).filter(Boolean);
      if (!h.serverPorts.length) delete h.serverPorts;
    }
    if (Object.values(h).every((value) => value == null)) delete copy.hysteria2;
    else copy.hysteria2 = h;
  }
  if (copy.hysteria) {
    const h = { ...copy.hysteria };
    for (const key of ["upMbps", "downMbps", "hopIntervalSeconds"] as const) {
      const raw = h[key] as unknown;
      if (raw === "" || raw == null) delete h[key];
      else if (/^\d+$/.test(String(raw))) h[key] = Number(raw);
    }
    if (Array.isArray(h.serverPorts)) {
      h.serverPorts = h.serverPorts.map(value => value.trim()).filter(Boolean);
      if (!h.serverPorts.length) delete h.serverPorts;
    }
    if (!h.obfs?.trim()) delete h.obfs;
    if (Object.values(h).every(value => value == null)) delete copy.hysteria;
    else copy.hysteria = h;
  }
  if (copy.tuic) {
    const t = { ...copy.tuic };
    if ("initialPacketSize" in t) {
      const raw = t.initialPacketSize as unknown;
      const trimmed = typeof raw === "string" ? raw.trim() : raw;
      if (trimmed === "" || trimmed == null) delete t.initialPacketSize;
      else if (/^\d+$/.test(String(trimmed))) t.initialPacketSize = Number(trimmed);
    }
    if (Object.values(t).every((value) => value == null || value === ""))
      delete copy.tuic;
    else copy.tuic = t;
  }
  const multiplex = copy.transport?.xhttpMultiplex;
  if (copy.transport && multiplex?.ranges) {
    const ranges = Object.fromEntries(Object.entries(multiplex.ranges).filter(([, range]) => range.min != null || range.max != null));
    copy.transport = { ...copy.transport, xhttpMultiplex: { ...multiplex, ranges: Object.keys(ranges).length ? ranges : undefined } };
  }
  return copy;
}
