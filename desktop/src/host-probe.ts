import type {
  Host as WireHost,
  HostStatus,
  NetworkScope,
  TransportProtocol,
} from "./bridge/schema.ts";
import {
  describeError,
  formatMessage,
  type Locale,
  type MessageKey,
} from "./i18n.ts";

export const PROBE_WAIT_DELAY_MS = 150;
export type Host = WireHost & { unverified?: boolean };

export type ResolvedProtocol = "quic" | "tcp";

export type HostRouteBadge =
  | {
      kind: "known";
      key:
        | "transport.easytier"
        | "transport.easytier-p2p"
        | "transport.easytier-relay";
    }
  | { kind: "raw"; text: string };

export type LatencyTone = "yes" | "medium" | "bad" | "missing";

export type HostConnectionSummary =
  | { kind: "unverified" }
  | {
      kind: "offline";
      errorCode?: string;
    }
  | {
      kind: "local";
      latencyMs?: number;
      latencyTone: LatencyTone;
    }
  | {
      kind: "remote";
      scope: NetworkScope;
      protocol?: ResolvedProtocol;
      route?: HostRouteBadge;
      latencyMs?: number;
      latencyTone: LatencyTone;
    };

export type HostProbeState = {
  testing: boolean;
  waiting?: boolean;
  retired?: boolean;
  // A matching list observation arrived during or after this test.
  refreshed?: boolean;
  seq: number;
  outcome?: "ok" | "error" | "local-error";
  latencyMs?: number;
  errorRaw?: unknown;
};

export type HostProbeMap = Record<string, HostProbeState>;

export type HostConnectionLabels = {
  summary: HostConnectionSummary;
  testing: boolean;
  waiting: boolean;
  statusLabel: string;
  scopeLabel: string;
  scopeTitle: string;
  protocolLabel: string;
  protocolTitle: string;
  routeLabel: string;
  routeTitle: string;
  offlineText: string;
  offlineTitle?: string;
  latencyText: string;
  latencyTitle: string;
  waitingText: string;
  probeTooltip: string;
  probeAria: string;
};

const offlineReasonKeys: Record<string, MessageKey> = {
  ERR_AUTH: "hosts.reasonAuth",
  ERR_NODE_UNREACHABLE: "hosts.reasonUnreachable",
  ERR_TIMEOUT: "hosts.reasonTimeout",
};

export function normalizeLatency(value: unknown): number | undefined {
  if (typeof value !== "number" || !Number.isFinite(value) || value < 0)
    return undefined;
  return Math.round(value);
}

export function latencyTone(ms: number | undefined): LatencyTone {
  if (ms === undefined) return "missing";
  if (ms < 30) return "yes";
  if (ms <= 150) return "medium";
  return "bad";
}

function normalizeScope(scope: NetworkScope | undefined): NetworkScope {
  if (scope === "lan" || scope === "wan") return scope;
  return "unknown";
}

function resolveProtocol(
  protocol: TransportProtocol | undefined,
  connection: string,
): ResolvedProtocol | undefined {
  if (protocol === "quic" || protocol === "tcp") return protocol;
  if (protocol === "unknown") return undefined;
  // Legacy payloads without transport_protocol may show QUIC only when path is explicitly quic.
  if (connection === "quic") return "quic";
  return undefined;
}

function resolveRoute(connection: string): HostRouteBadge | undefined {
  switch (connection) {
    case "easytier":
      return { kind: "known", key: "transport.easytier" };
    case "easytier-p2p":
      return { kind: "known", key: "transport.easytier-p2p" };
    case "easytier-relay":
      return { kind: "known", key: "transport.easytier-relay" };
    case "":
    case "lan":
    case "quic":
    case "local":
      return undefined;
    default:
      return { kind: "raw", text: connection };
  }
}

export function summarizeHostConnection(h: Host): HostConnectionSummary {
  if (h.unverified) return { kind: "unverified" };
  if (!h.online) {
    return {
      kind: "offline",
      errorCode: h.error_code || undefined,
    };
  }
  const latencyMs = normalizeLatency(h.latency_ms);
  const tone = latencyTone(latencyMs);
  if (h.connection === "local") {
    return { kind: "local", latencyMs, latencyTone: tone };
  }
  return {
    kind: "remote",
    scope: normalizeScope(h.network_scope),
    protocol: resolveProtocol(h.transport_protocol, h.connection),
    route: resolveRoute(h.connection),
    latencyMs,
    latencyTone: tone,
  };
}

export function formatHostConnectionLabels(
  h: Host,
  probe: HostProbeState | undefined,
  locale: Locale,
): HostConnectionLabels {
  const t = (key: MessageKey, params?: Record<string, string | number>) =>
    formatMessage(locale, key, params);
  const summary = summarizeHostConnection(h);
  const testing = !!probe?.testing;
  const waiting = testing && !!probe?.waiting;
  const failed = summary.kind === "offline" || probe?.outcome === "local-error";

  let offlineText = "";
  let offlineTitle: string | undefined;
  if (summary.kind === "offline") {
    const code = summary.errorCode;
    const reasonKey = code ? offlineReasonKeys[code] : undefined;
    if (reasonKey) {
      offlineText =
        t(reasonKey) +
        (code && code !== "ERR_NODE_UNREACHABLE" ? " · " + code : "");
      offlineTitle = code;
    } else if (probe?.outcome === "error" && probe.errorRaw !== undefined) {
      offlineText = describeError(probe.errorRaw, locale);
      offlineTitle = offlineText;
    } else {
      offlineText = t("hosts.reasonFailed") + (code ? " · " + code : "");
      offlineTitle = code;
    }
  }

  let scopeLabel = "";
  let scopeTitle = "";
  let protocolLabel = "";
  let protocolTitle = "";
  let routeLabel = "";
  let routeTitle = "";
  if (summary.kind === "remote") {
    scopeLabel =
      summary.scope === "lan"
        ? t("hosts.scopeLan")
        : summary.scope === "wan"
          ? t("hosts.scopeWan")
          : t("hosts.scopeUnknown");
    scopeTitle = t("hosts.scopeTitle", { value: scopeLabel });
    if (summary.protocol) {
      protocolLabel =
        summary.protocol === "quic"
          ? t("hosts.protocolQuic")
          : t("hosts.protocolTcp");
      protocolTitle = t("hosts.protocolTitle", { value: protocolLabel });
    }
    if (summary.route) {
      routeLabel =
        summary.route.kind === "known"
          ? t(summary.route.key)
          : summary.route.text;
      routeTitle = t("hosts.routeTitle", { value: routeLabel });
    }
  }

  const latencyMs = "latencyMs" in summary ? summary.latencyMs : undefined;
  const latencyText = latencyMs !== undefined ? `${latencyMs} ms` : "—";
  const latencyTitle =
    latencyMs !== undefined
      ? t("hosts.latencyTitle", { ms: latencyMs })
      : t("hosts.latencyUnavailable");
  const waitingText = t("hosts.testing");
  const probeTooltip = probe?.retired
    ? t("hosts.previousProbe")
    : testing
      ? waitingText
      : failed
        ? t("hosts.quickTestRetry")
        : t("hosts.quickTest");
  const probeAria = probe?.retired
    ? h.alias + " · " + probeTooltip
    : testing
      ? t("hosts.quickTestBusyAria", { alias: h.alias })
      : failed
        ? t("hosts.quickTestRetryAria", { alias: h.alias })
        : t("hosts.quickTestAria", { alias: h.alias });

  return {
    summary,
    testing,
    waiting,
    statusLabel: h.unverified
      ? t("hosts.unverified")
      : h.online
        ? t("hosts.statusOnline")
        : t("hosts.statusOffline"),
    scopeLabel,
    scopeTitle,
    protocolLabel,
    protocolTitle,
    routeLabel,
    routeTitle,
    offlineText,
    offlineTitle,
    latencyText,
    latencyTitle,
    waitingText,
    probeTooltip,
    probeAria,
  };
}

export function localProbeMessage(
  probe: HostProbeState,
  locale: Locale,
): string {
  const error = formatMessage(
    locale,
    extractErrorCode(probe.errorRaw) === "ERR_BUSY"
      ? "hosts.localBusy"
      : "hosts.localFailure",
  );
  return probe.refreshed
    ? formatMessage(locale, "hosts.listObservation") + " · " + error
    : error;
}

export function formatHiddenProbeResult(
  h: Host,
  probe: HostProbeState,
  locale: Locale,
): string {
  if (probe.outcome === "ok")
    return probe.latencyMs === undefined
      ? formatMessage(locale, "hosts.testSuccessNoLatency")
      : formatMessage(locale, "hosts.testSuccess", { ms: probe.latencyMs });
  if (probe.outcome !== "local-error")
    return describeError(probe.errorRaw, locale);

  const message = localProbeMessage(probe, locale);
  if (!probe.refreshed) return message;
  const view = formatHostConnectionLabels(h, probe, locale);
  const observation =
    view.summary.kind === "remote"
      ? [view.scopeLabel, view.protocolLabel, view.routeLabel, view.latencyText]
          .filter(Boolean)
          .join(" ")
      : view.offlineText;
  return [view.statusLabel, observation, message].filter(Boolean).join(" · ");
}

export function extractErrorCode(err: unknown): string | undefined {
  if (err instanceof Error && /^ERR_[A-Z0-9_]+$/.test(err.message))
    return err.message;
  return undefined;
}

export function applyHostProbeSuccess(prev: Host, res: HostStatus): Host {
  // Always replace probe-derived fields from this observation so stale values
  // cannot masquerade as results when an older backend omits optional fields.
  return {
    ...prev,
    unverified: false,
    online: true,
    error_code: undefined,
    connection: res.connection ?? "",
    latency_ms: normalizeLatency(res.latency_ms),
    network_scope: res.network_scope,
    transport_protocol: res.transport_protocol,
    os: res.os || prev.os,
    arch: res.arch || prev.arch,
    has_display: res.has_display ?? prev.has_display,
    mesh_ip: res.mesh_ip || prev.mesh_ip,
    status: res,
  };
}

function localRejection(err: unknown) {
  const code = extractErrorCode(err);
  return code === "ERR_BUSY" || code === "ERR_LOCAL_API";
}

export function applyHostProbeFailure(prev: Host, err: unknown): Host {
  if (localRejection(err)) return prev;
  return {
    ...prev,
    online: false,
    unverified: false,
    connection: "",
    latency_ms: undefined,
    network_scope: undefined,
    transport_protocol: undefined,
    status: undefined,
    error_code: extractErrorCode(err),
  };
}

export class HostProbeTracker {
  private seq = 0;
  private lastMutation = 0;
  private readonly lastApplied = new Map<string, number>();
  private readonly minValid = new Map<string, number>();
  // Tracks the real in-flight single-host host_status request for wire-level
  // mutual exclusion independently from result freshness (lastApplied).
  private readonly inFlight = new Map<string, number>();

  nextSeq(): number {
    return ++this.seq;
  }

  beginRefresh(): number {
    return this.nextSeq();
  }

  isTesting(nodeId: string): boolean {
    return this.inFlight.has(nodeId);
  }

  beginProbe(nodeId: string): number | null {
    if (this.inFlight.has(nodeId)) return null;
    const seq = this.nextSeq();
    this.inFlight.set(nodeId, seq);
    return seq;
  }

  markProbeWaiting(
    nodeId: string,
    probeSeq: number,
    prevProbes: HostProbeMap,
  ): HostProbeMap {
    if (
      this.inFlight.get(nodeId) !== probeSeq ||
      probeSeq <= (this.minValid.get(nodeId) ?? 0)
    )
      return prevProbes;
    const current = prevProbes[nodeId];
    if (
      !current ||
      !current.testing ||
      current.seq !== probeSeq ||
      current.waiting
    )
      return prevProbes;
    return {
      ...prevProbes,
      [nodeId]: { ...current, waiting: true },
    };
  }

  replaceHost(
    nodeId: string,
    alias: string,
    prevHosts: Host[],
    prevProbes: HostProbeMap,
  ) {
    // Retire old observations immediately, but keep the wire lock until settlement.
    this.lastMutation = this.nextSeq();
    this.minValid.set(nodeId, this.lastMutation);
    this.lastApplied.delete(nodeId);
    const probes = { ...prevProbes };
    const flight = this.inFlight.get(nodeId);
    if (flight === undefined) delete probes[nodeId];
    else
      probes[nodeId] = {
        testing: true,
        waiting: false,
        retired: true,
        seq: flight,
      };
    const hosts = prevHosts.slice();
    const index = hosts.findIndex((h) => h.node_id === nodeId);
    hosts[index < 0 ? hosts.length : index] = {
      node_id: nodeId,
      alias,
      online: false,
      connection: "",
      unverified: true,
    };
    return { hosts, probes };
  }

  forgetHost(nodeId: string, prevProbes: HostProbeMap): HostProbeMap {
    const cutoff = this.nextSeq();
    this.lastMutation = cutoff;
    this.minValid.set(nodeId, cutoff);
    this.lastApplied.delete(nodeId);
    this.inFlight.delete(nodeId);
    if (!(nodeId in prevProbes)) return prevProbes;
    const next = { ...prevProbes };
    delete next[nodeId];
    return next;
  }

  completeRefresh(
    refreshSeq: number,
    prevHosts: Host[],
    incoming: Host[],
    prevProbes: HostProbeMap,
  ): { hosts: Host[]; probes: HostProbeMap; prunedIds: string[] } {
    if (refreshSeq <= this.lastMutation)
      return { hosts: prevHosts, probes: prevProbes, prunedIds: [] };
    const prevById = new Map(prevHosts.map((h) => [h.node_id, h]));
    const incomingIds = new Set(incoming.map((h) => h.node_id));
    let probes = prevProbes;
    let probesChanged = false;
    const ensureMutableProbes = () => {
      if (!probesChanged) {
        probes = { ...prevProbes };
        probesChanged = true;
      }
    };

    // Prune any host removed from the list and invalidate late in-flight probes.
    const removedIds = new Set<string>();
    for (const h of prevHosts) {
      if (!incomingIds.has(h.node_id)) removedIds.add(h.node_id);
    }
    for (const id of this.inFlight.keys()) {
      if (!incomingIds.has(id)) removedIds.add(id);
    }
    for (const id of Object.keys(prevProbes)) {
      if (!incomingIds.has(id)) removedIds.add(id);
    }
    const prunedIds = Array.from(removedIds);
    for (const id of prunedIds) {
      this.minValid.set(id, Math.max(this.minValid.get(id) ?? 0, refreshSeq));
      this.lastApplied.delete(id);
      this.inFlight.delete(id);
      if (id in probes) {
        ensureMutableProbes();
        delete probes[id];
      }
    }

    const hosts = incoming.map((inc) => {
      const id = inc.node_id;
      const applied = this.lastApplied.get(id) ?? 0;
      const prev = prevById.get(id);
      if (prev && applied > refreshSeq) {
        // Keep the fresher single-host probe observation while syncing static metadata.
        return {
          ...prev,
          alias: inc.alias,
          lan_addr: inc.lan_addr ?? prev.lan_addr,
          mesh_ip: inc.mesh_ip ?? prev.mesh_ip,
          os: prev.os || inc.os,
          arch: prev.arch || inc.arch,
        };
      }

      // Apply the newer refresh result. Keep any still-pending real host_status
      // inFlight entry and testing state intact until that wire request settles,
      // preventing duplicate concurrent host_status calls on the same host.
      this.lastApplied.set(id, refreshSeq);
      const probe = probes[id];
      if (
        probe &&
        !this.inFlight.has(id) &&
        !probe.testing &&
        probe.seq < refreshSeq
      ) {
        ensureMutableProbes();
        delete probes[id];
      } else if (
        probe &&
        probe.seq > refreshSeq &&
        (probe.testing || probe.outcome === "local-error")
      ) {
        ensureMutableProbes();
        probes[id] = { ...probe, refreshed: true };
      }
      return inc;
    });

    return { hosts, probes, prunedIds };
  }

  finishProbeSuccess(
    nodeId: string,
    probeSeq: number,
    res: HostStatus,
    prevHosts: Host[],
    prevProbes: HostProbeMap,
  ): { hosts: Host[]; probes: HostProbeMap; applied: boolean } {
    if (this.inFlight.get(nodeId) === probeSeq) {
      this.inFlight.delete(nodeId);
    }
    const min = this.minValid.get(nodeId) ?? 0;
    const applied = this.lastApplied.get(nodeId) ?? 0;
    const index = prevHosts.findIndex((h) => h.node_id === nodeId);
    if (index === -1 || probeSeq <= min || probeSeq < applied) {
      return {
        hosts: prevHosts,
        probes: clearStaleTesting(prevProbes, nodeId, probeSeq),
        applied: false,
      };
    }

    this.lastApplied.set(nodeId, probeSeq);
    const updated = applyHostProbeSuccess(prevHosts[index], res);
    const hosts = prevHosts.slice();
    hosts[index] = updated;
    const probes: HostProbeMap = {
      ...prevProbes,
      [nodeId]: {
        testing: false,
        waiting: false,
        seq: probeSeq,
        outcome: "ok",
        latencyMs: updated.latency_ms,
      },
    };
    return { hosts, probes, applied: true };
  }

  finishProbeFailure(
    nodeId: string,
    probeSeq: number,
    err: unknown,
    prevHosts: Host[],
    prevProbes: HostProbeMap,
  ): { hosts: Host[]; probes: HostProbeMap; applied: boolean } {
    if (this.inFlight.get(nodeId) === probeSeq) {
      this.inFlight.delete(nodeId);
    }
    const min = this.minValid.get(nodeId) ?? 0;
    const applied = this.lastApplied.get(nodeId) ?? 0;
    const index = prevHosts.findIndex((h) => h.node_id === nodeId);
    if (index === -1 || probeSeq <= min || probeSeq < applied) {
      return {
        hosts: prevHosts,
        probes: clearStaleTesting(prevProbes, nodeId, probeSeq),
        applied: false,
      };
    }

    // Only a remote observation can supersede an earlier hosts_list.
    const local = localRejection(err);
    let hosts = prevHosts;
    if (!local) {
      this.lastApplied.set(nodeId, probeSeq);
      hosts = prevHosts.slice();
      hosts[index] = applyHostProbeFailure(prevHosts[index], err);
    }
    const probes: HostProbeMap = {
      ...prevProbes,
      [nodeId]: {
        testing: false,
        waiting: false,
        seq: probeSeq,
        outcome: local ? "local-error" : "error",
        refreshed: local && prevProbes[nodeId]?.refreshed,
        errorRaw: err,
      },
    };
    return { hosts, probes, applied: true };
  }
}

function clearStaleTesting(
  prevProbes: HostProbeMap,
  nodeId: string,
  probeSeq: number,
): HostProbeMap {
  const current = prevProbes[nodeId];
  if (!current || !current.testing || current.seq !== probeSeq)
    return prevProbes;
  const next = { ...prevProbes };
  delete next[nodeId];
  return next;
}
