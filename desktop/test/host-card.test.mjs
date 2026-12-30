import { test } from "node:test";
import assert from "node:assert/strict";
import { parse } from "../src/bridge/schema.ts";
import { createDemo } from "../src/bridge/demo.ts";
import {
  HostProbeTracker,
  PROBE_WAIT_DELAY_MS,
  applyHostProbeFailure,
  applyHostProbeSuccess,
  formatHiddenProbeResult,
  formatHostConnectionLabels,
  summarizeHostConnection,
} from "../src/host-probe.ts";

function sampleHost(overrides = {}) {
  return {
    node_id: "node-a",
    alias: "Build-01",
    online: true,
    connection: "lan",
    latency_ms: 12,
    os: "linux",
    arch: "amd64",
    lan_addr: "192.168.1.40:7680",
    mesh_ip: "10.79.67.5",
    status: {
      name: "Build-01",
      os: "linux",
      arch: "amd64",
      version: "v0.4.0",
      has_display: false,
    },
    ...overrides,
  };
}

test("schema parses PR A network_scope, transport_protocol, zero latency and legacy payloads", () => {
  const list = parse("hosts_list", [
    {
      node_id: "n1",
      alias: "LanNode",
      online: true,
      connection: "lan",
      latency_ms: 0,
      network_scope: "lan",
      transport_protocol: "tcp",
    },
    {
      node_id: "n2",
      alias: "WanRelay",
      online: true,
      connection: "easytier-relay",
      latency_ms: 164,
      network_scope: "wan",
      transport_protocol: "tcp",
    },
    {
      node_id: "n3",
      alias: "LegacyNode",
      online: true,
      connection: "quic",
    },
  ]);
  assert.equal(list[0].latency_ms, 0);
  assert.equal(list[0].network_scope, "lan");
  assert.equal(list[0].transport_protocol, "tcp");
  assert.equal(list[1].connection, "easytier-relay");
  assert.equal(list[2].latency_ms, undefined);
  assert.equal(list[2].network_scope, undefined);

  const stNew = parse("host_status", {
    name: "LanNode",
    os: "linux",
    arch: "amd64",
    version: "v0.4.0",
    connection: "easytier-p2p",
    latency_ms: 0,
    network_scope: "wan",
    transport_protocol: "quic",
  });
  assert.equal(stNew.connection, "easytier-p2p");
  assert.equal(stNew.latency_ms, 0);
  assert.equal(stNew.network_scope, "wan");
  assert.equal(stNew.transport_protocol, "quic");

  const stLegacy = parse("host_status", {
    name: "LegacyNode",
    os: "windows",
    arch: "amd64",
    version: "v0.3.0",
  });
  assert.equal(stLegacy.connection, undefined);
  assert.equal(stLegacy.latency_ms, undefined);
  assert.equal(stLegacy.network_scope, undefined);
  assert.equal(stLegacy.transport_protocol, undefined);

  assert.throws(
    () =>
      parse("hosts_list", [
        {
          node_id: "bad",
          alias: "Bad",
          online: true,
          connection: "lan",
          network_scope: "mesh",
        },
      ]),
    /ERR_LOCAL_API/,
  );
  assert.throws(
    () =>
      parse("host_status", {
        name: "Bad",
        os: "linux",
        arch: "amd64",
        version: "v0.4.0",
        transport_protocol: "udp",
      }),
    /ERR_LOCAL_API/,
  );
});

test("summarizeHostConnection separates scope, protocol and route without fabricating unknown data", () => {
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "lan",
        network_scope: "lan",
        transport_protocol: "tcp",
        latency_ms: 0,
      }),
    ),
    {
      kind: "remote",
      scope: "lan",
      protocol: "tcp",
      route: undefined,
      latencyMs: 0,
      latencyTone: "yes",
    },
  );

  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "easytier-p2p",
        network_scope: "wan",
        transport_protocol: "tcp",
        latency_ms: 42,
      }),
    ),
    {
      kind: "remote",
      scope: "wan",
      protocol: "tcp",
      route: { kind: "known", key: "transport.easytier-p2p" },
      latencyMs: 42,
      latencyTone: "medium",
    },
  );

  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "easytier-relay",
        network_scope: "wan",
        transport_protocol: "tcp",
        latency_ms: 185,
      }),
    ),
    {
      kind: "remote",
      scope: "wan",
      protocol: "tcp",
      route: { kind: "known", key: "transport.easytier-relay" },
      latencyMs: 185,
      latencyTone: "bad",
    },
  );

  // Plain easytier stays EasyTier; never guesses P2P/Relay and never overwrites LAN scope.
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "easytier",
        network_scope: "lan",
        transport_protocol: "tcp",
        latency_ms: 9,
      }),
    ),
    {
      kind: "remote",
      scope: "lan",
      protocol: "tcp",
      route: { kind: "known", key: "transport.easytier" },
      latencyMs: 9,
      latencyTone: "yes",
    },
  );

  // Legacy data: unknown scope must NEVER be guessed from lan connection or private IP.
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "lan",
        lan_addr: "192.168.1.50:7680",
        network_scope: undefined,
        transport_protocol: undefined,
        latency_ms: 5,
      }),
    ),
    {
      kind: "remote",
      scope: "unknown",
      protocol: undefined,
      route: undefined,
      latencyMs: 5,
      latencyTone: "yes",
    },
  );

  // Legacy data: easytier path must NOT be treated as WAN or TCP evidence.
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "easytier",
        network_scope: undefined,
        transport_protocol: undefined,
        latency_ms: undefined,
      }),
    ),
    {
      kind: "remote",
      scope: "unknown",
      protocol: undefined,
      route: { kind: "known", key: "transport.easytier" },
      latencyMs: undefined,
      latencyTone: "missing",
    },
  );

  // Legacy data: explicit quic path may show QUIC protocol while scope remains unknown.
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "quic",
        network_scope: undefined,
        transport_protocol: undefined,
        latency_ms: 14,
      }),
    ),
    {
      kind: "remote",
      scope: "unknown",
      protocol: "quic",
      route: undefined,
      latencyMs: 14,
      latencyTone: "yes",
    },
  );

  // Explicit transport_protocol=unknown must not fabricate QUIC even if connection=quic.
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "quic",
        network_scope: "wan",
        transport_protocol: "unknown",
        latency_ms: 21,
      }),
    ),
    {
      kind: "remote",
      scope: "wan",
      protocol: undefined,
      route: undefined,
      latencyMs: 21,
      latencyTone: "yes",
    },
  );

  // Direct TCP path over WAN (connection=lan + network_scope=wan): must show WAN + TCP without contradictory LAN badge.
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "lan",
        network_scope: "wan",
        transport_protocol: "tcp",
        latency_ms: 0,
      }),
    ),
    {
      kind: "remote",
      scope: "wan",
      protocol: "tcp",
      route: undefined,
      latencyMs: 0,
      latencyTone: "yes",
    },
  );

  // Unknown scope with observed QUIC protocol and 0 ms (e.g. loopback / virtual / wildcard QUIC).
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "quic",
        network_scope: "unknown",
        transport_protocol: "quic",
        latency_ms: 0,
      }),
    ),
    {
      kind: "remote",
      scope: "unknown",
      protocol: "quic",
      route: undefined,
      latencyMs: 0,
      latencyTone: "yes",
    },
  );

  // Unknown scope with observed TCP over connection=lan (e.g. loopback TCP): never guesses LAN.
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        connection: "lan",
        network_scope: "unknown",
        transport_protocol: "tcp",
        latency_ms: 0,
      }),
    ),
    {
      kind: "remote",
      scope: "unknown",
      protocol: "tcp",
      route: undefined,
      latencyMs: 0,
      latencyTone: "yes",
    },
  );

  // Offline host suppresses stale path/scope/protocol/latency.
  assert.deepEqual(
    summarizeHostConnection(
      sampleHost({
        online: false,
        error_code: "ERR_AUTH",
        connection: "lan",
        network_scope: "lan",
        transport_protocol: "tcp",
        latency_ms: 4,
      }),
    ),
    {
      kind: "offline",
      errorCode: "ERR_AUTH",
    },
  );
});

test("single-host probe updates clear stale path and latency on legacy responses and failures", () => {
  const prev = sampleHost({
    connection: "easytier-p2p",
    network_scope: "wan",
    transport_protocol: "tcp",
    latency_ms: 42,
    error_code: "ERR_TIMEOUT",
    online: false,
  });

  const updated = applyHostProbeSuccess(prev, {
    name: "Build-01",
    os: "linux",
    arch: "amd64",
    version: "v0.4.0",
    connection: "quic",
    latency_ms: 0,
    network_scope: "lan",
    transport_protocol: "quic",
  });
  assert.equal(updated.online, true);
  assert.equal(updated.error_code, undefined);
  assert.equal(updated.connection, "quic");
  assert.equal(updated.latency_ms, 0);
  assert.equal(updated.network_scope, "lan");
  assert.equal(updated.transport_protocol, "quic");

  // Legacy backend omits optional fields: stale path/scope/protocol/latency must NOT carry over.
  const legacy = applyHostProbeSuccess(updated, {
    name: "Build-01",
    os: "linux",
    arch: "amd64",
    version: "v0.3.0",
  });
  assert.equal(legacy.online, true);
  assert.equal(legacy.connection, "");
  assert.equal(legacy.latency_ms, undefined);
  assert.equal(legacy.network_scope, undefined);
  assert.equal(legacy.transport_protocol, undefined);

  const failed = applyHostProbeFailure(updated, Error("ERR_TIMEOUT"));
  assert.equal(failed.online, false);
  assert.equal(failed.error_code, "ERR_TIMEOUT");
  assert.equal(failed.connection, "");
  assert.equal(failed.latency_ms, undefined);
  assert.equal(failed.network_scope, undefined);
  assert.equal(failed.transport_protocol, undefined);
  assert.equal(failed.status, undefined);
  assert.equal(failed.alias, "Build-01");
  assert.equal(failed.os, "linux");
});

test("replacing credentials retires old lists, feedback and probes without opening the wire lock", () => {
  const id = "node-a";
  const original = sampleHost();
  const other = sampleHost({ node_id: "other" });
  for (const fail of [false, true]) {
    const tracker = new HostProbeTracker();
    const staleList = tracker.beginRefresh();
    const seq = tracker.beginProbe(id);
    const pending = tracker.replaceHost(id, "New alias", [original, other], {
      [id]: { seq, testing: true, waiting: true },
    });
    assert.equal(pending.hosts[1], other);
    assert.equal(pending.hosts[0].alias, "New alias");
    assert.equal(pending.hosts[0].status, undefined);
    assert.equal(pending.hosts[0].latency_ms, undefined);
    assert.equal(pending.hosts[0].lan_addr, undefined);
    assert.equal(pending.probes[id].waiting, false);
    assert.match(
      formatHostConnectionLabels(pending.hosts[0], pending.probes[id], "en-US")
        .probeAria,
      /previous request/,
    );
    assert.equal(
      tracker.markProbeWaiting(id, seq, pending.probes),
      pending.probes,
    );
    for (const incoming of [[original, other], [other]]) {
      const stale = tracker.completeRefresh(
        staleList,
        pending.hosts,
        incoming,
        pending.probes,
      );
      assert.equal(stale.hosts, pending.hosts);
      assert.equal(tracker.beginProbe(id), null);
    }
    const refresh = tracker.beginRefresh();
    const late = fail
      ? tracker.finishProbeFailure(
          id,
          seq,
          Error("ERR_AUTH"),
          pending.hosts,
          pending.probes,
        )
      : tracker.finishProbeSuccess(
          id,
          seq,
          { ...original.status, latency_ms: 700 },
          pending.hosts,
          pending.probes,
        );
    assert.equal(late.applied, false);
    assert.equal(late.probes[id], undefined);
    assert.equal(summarizeHostConnection(late.hosts[0]).kind, "unverified");
    const next = tracker.beginProbe(id);
    assert.ok(next > seq);
    const fresh = tracker.finishProbeSuccess(
      id,
      next,
      { ...original.status, latency_ms: 5 },
      late.hosts,
      late.probes,
    );
    const merged = tracker.completeRefresh(
      refresh,
      fresh.hosts,
      [original, other],
      fresh.probes,
    );
    assert.equal(merged.hosts[0].latency_ms, 5);
    assert.equal(summarizeHostConnection(merged.hosts[0]).kind, "remote");
    const replaced = tracker.replaceHost(
      id,
      "New alias",
      merged.hosts,
      merged.probes,
    );
    assert.equal(replaced.probes[id], undefined);
    assert.equal(replaced.hosts[0].latency_ms, undefined);

    const old = tracker.beginProbe(id);
    const changed = tracker.replaceHost(
      id,
      "Third",
      replaced.hosts,
      replaced.probes,
    );
    const freshList = tracker.completeRefresh(
      tracker.beginRefresh(),
      changed.hosts,
      [sampleHost({ alias: "Third", latency_ms: 18 }), other],
      changed.probes,
    );
    assert.equal(tracker.beginProbe(id), null);
    const settled = tracker.finishProbeFailure(
      id,
      old,
      Error("ERR_AUTH"),
      freshList.hosts,
      freshList.probes,
    );
    assert.equal(settled.applied, false);
    assert.equal(settled.hosts[0].latency_ms, 18);
    assert.equal(settled.probes[id], undefined);
    assert.equal(tracker.isTesting(id), false);
  }
});

test("local probe rejection preserves reachability and machine details without reusing a measurement", () => {
  const tracker = new HostProbeTracker();
  for (const code of ["ERR_BUSY", "ERR_LOCAL_API"]) {
    for (const online of [true, false]) {
      const h = sampleHost({
        online,
        network_scope: "lan",
        transport_protocol: "tcp",
      });
      const seq = tracker.beginProbe(h.node_id);
      const result = tracker.finishProbeFailure(
        h.node_id,
        seq,
        Error(code),
        [h],
        {},
      );
      const probe = result.probes[h.node_id];
      assert.equal(probe.outcome, "local-error");
      assert.equal(result.hosts[0].online, online);
      assert.equal(result.hosts[0].status, h.status);
      assert.equal(result.hosts[0], h);
      assert.ok(!probe.refreshed);
      assert.equal(probe.latencyMs, undefined);
      assert.equal(tracker.isTesting(h.node_id), false);
    }
  }
  const remote = applyHostProbeFailure(
    sampleHost(),
    Error("ERR_NODE_UNREACHABLE"),
  );
  assert.equal(remote.online, false);
  assert.equal(remote.status, undefined);
});

test("a rejected local test never outranks the concurrent list observation", () => {
  const original = sampleHost();
  const id = original.node_id;
  const online = sampleHost({
    connection: "quic",
    network_scope: "wan",
    transport_protocol: "quic",
    latency_ms: 68,
  });
  const offline = sampleHost({
    online: false,
    connection: "",
    status: undefined,
    error_code: "ERR_AUTH",
    latency_ms: 99,
  });
  for (const replaced of [false, true]) {
    for (const incoming of [online, offline]) {
      for (const code of ["ERR_BUSY", "ERR_LOCAL_API"]) {
        for (const listFirst of [false, true]) {
          const tracker = new HostProbeTracker();
          let state = tracker.completeRefresh(
            tracker.beginRefresh(),
            [],
            [original],
            {},
          );
          if (replaced)
            state = tracker.replaceHost(
              id,
              original.alias,
              state.hosts,
              state.probes,
            );
          const refresh = tracker.beginRefresh();
          const seq = tracker.beginProbe(id);
          state.probes = { [id]: { testing: true, seq } };
          const list = () =>
            tracker.completeRefresh(
              refresh,
              state.hosts,
              [incoming],
              state.probes,
            );
          if (listFirst) {
            state = list();
            assert.equal(tracker.beginProbe(id), null);
          }
          state = tracker.finishProbeFailure(
            id,
            seq,
            Error(code),
            state.hosts,
            state.probes,
          );
          assert.equal(tracker.isTesting(id), false);
          if (!listFirst) state = list();
          assert.deepEqual(state.hosts, [incoming]);
          assert.equal(state.probes[id].outcome, "local-error");
          assert.equal(state.probes[id].errorRaw.message, code);
          assert.equal(state.probes[id].refreshed, true);
          assert.equal(state.probes[id].latencyMs, undefined);
        }
      }
    }
  }
});

test("filtered feedback distinguishes list observations from actual probe results", () => {
  const host = sampleHost({
    latency_ms: 0,
    network_scope: "unknown",
    transport_protocol: "tcp",
  });
  const local = {
    testing: false,
    seq: 5,
    outcome: "local-error",
    errorRaw: Error("ERR_BUSY"),
  };
  const hidden = (probe) => formatHiddenProbeResult(host, probe, "en-US");
  assert.doesNotMatch(hidden(local), /Showing list|TCP|0 ms/);
  assert.match(
    hidden({ ...local, refreshed: true }),
    /Online.*Unknown TCP 0 ms.*Test incomplete.*Retry.*ERR_BUSY/,
  );
  assert.equal(
    hidden({ ...local, outcome: "ok", latencyMs: 0 }),
    "Reachable · 0 ms",
  );
  assert.equal(
    hidden({ ...local, outcome: "error", errorRaw: Error("ERR_AUTH") }),
    "Invalid access key · ERR_AUTH",
  );
});

test("local rejection cannot erase the priority of a real probe over an older list", () => {
  for (const failure of [false, true]) {
    const tracker = new HostProbeTracker();
    const h = sampleHost();
    const id = h.node_id;
    const list = tracker.beginRefresh();
    const first = tracker.beginProbe(id);
    const real = failure
      ? tracker.finishProbeFailure(id, first, Error("ERR_AUTH"), [h], {})
      : tracker.finishProbeSuccess(
          id,
          first,
          { ...h.status, latency_ms: 14 },
          [h],
          {},
        );
    const retry = tracker.beginProbe(id);
    const denied = tracker.finishProbeFailure(
      id,
      retry,
      Error("ERR_BUSY"),
      real.hosts,
      { [id]: { testing: true, seq: retry } },
    );
    const merged = tracker.completeRefresh(
      list,
      denied.hosts,
      [h],
      denied.probes,
    );
    assert.deepEqual(merged.hosts, real.hosts);
    assert.ok(!merged.probes[id].refreshed);
    assert.equal(merged.probes[id].outcome, "local-error");
  }
});

test("HostProbeTracker enforces per-host dedupe, ordering against parallel refresh, delete and retry", () => {
  const tracker = new HostProbeTracker();
  const hostA = sampleHost({
    node_id: "node-a",
    alias: "Host-A",
    connection: "lan",
    network_scope: "lan",
    transport_protocol: "tcp",
    latency_ms: 10,
  });
  const hostB = sampleHost({
    node_id: "node-b",
    alias: "Host-B",
    connection: "easytier",
    network_scope: "wan",
    transport_protocol: "tcp",
    latency_ms: 80,
  });

  // Initial refresh.
  const r0 = tracker.beginRefresh();
  const state = tracker.completeRefresh(r0, [], [hostA, hostB], {});
  assert.equal(state.hosts.length, 2);

  // Parallel refresh r1 starts before single-host probe pA; pA finishes first, then stale r1 finishes.
  const r1 = tracker.beginRefresh();
  const pA = tracker.beginProbe("node-a");
  assert.ok(pA !== null);
  // Same-host dedupe rejects duplicate probe while pA is in flight; hostB stays testable.
  assert.equal(tracker.beginProbe("node-a"), null);
  const pB = tracker.beginProbe("node-b");
  assert.ok(pB !== null);
  state.probes = {
    ...state.probes,
    "node-a": { testing: true, seq: pA },
    "node-b": { testing: true, seq: pB },
  };

  const afterPA = tracker.finishProbeSuccess(
    "node-a",
    pA,
    {
      name: "Host-A",
      os: "linux",
      arch: "amd64",
      version: "v0.4.0",
      connection: "quic",
      network_scope: "lan",
      transport_protocol: "quic",
      latency_ms: 2,
    },
    state.hosts,
    state.probes,
  );
  assert.equal(afterPA.applied, true);
  assert.equal(afterPA.hosts[0].latency_ms, 2);
  assert.equal(afterPA.hosts[0].transport_protocol, "quic");

  // Stale r1 arrives with older data for Host-A (latency 99) and new alias + data for Host-B (latency 65).
  const afterR1 = tracker.completeRefresh(
    r1,
    afterPA.hosts,
    [
      { ...hostA, alias: "Host-A-Renamed", latency_ms: 99, connection: "lan" },
      { ...hostB, latency_ms: 65 },
    ],
    afterPA.probes,
  );
  // Host-A keeps fresher probe observation (2 ms, quic) while syncing updated alias!
  assert.equal(afterR1.hosts[0].alias, "Host-A-Renamed");
  assert.equal(afterR1.hosts[0].latency_ms, 2);
  assert.equal(afterR1.hosts[0].transport_protocol, "quic");
  // Host-B is still testing pB (seq > r1), so testing flag remains active.
  assert.equal(afterR1.probes["node-b"]?.testing, true);

  // Now pB fails with ERR_TIMEOUT, then retries and recovers.
  const afterPBFail = tracker.finishProbeFailure(
    "node-b",
    pB,
    Error("ERR_TIMEOUT"),
    afterR1.hosts,
    afterR1.probes,
  );
  assert.equal(afterPBFail.applied, true);
  assert.equal(afterPBFail.hosts[1].online, false);
  assert.equal(afterPBFail.hosts[1].error_code, "ERR_TIMEOUT");
  assert.equal(afterPBFail.probes["node-b"]?.outcome, "error");

  const pBRetry = tracker.beginProbe("node-b");
  assert.ok(pBRetry !== null);
  const afterPBRecover = tracker.finishProbeSuccess(
    "node-b",
    pBRetry,
    {
      name: "Host-B",
      os: "linux",
      arch: "amd64",
      version: "v0.4.0",
      connection: "easytier-p2p",
      network_scope: "wan",
      transport_protocol: "tcp",
      latency_ms: 35,
    },
    afterPBFail.hosts,
    { ...afterPBFail.probes, "node-b": { testing: true, seq: pBRetry } },
  );
  assert.equal(afterPBRecover.hosts[1].online, true);
  assert.equal(afterPBRecover.hosts[1].latency_ms, 35);
  assert.equal(afterPBRecover.hosts[1].connection, "easytier-p2p");

  // Out-of-order: probe starts BEFORE newer refresh r2; r2 finishes first.
  // Newer refresh result is preserved, while real inFlight mutex and testing state
  // stay locked until pSlow actually settles (no duplicate host_status allowed).
  const pSlow = tracker.beginProbe("node-a");
  assert.ok(pSlow !== null);
  const probesWithSlow = tracker.markProbeWaiting("node-a", pSlow, {
    ...afterPBRecover.probes,
    "node-a": { testing: true, waiting: false, seq: pSlow },
  });
  assert.equal(probesWithSlow["node-a"]?.waiting, true);
  // Stale seq must not flip waiting.
  assert.equal(
    tracker.markProbeWaiting("node-a", pSlow - 1, probesWithSlow),
    probesWithSlow,
  );
  const r2 = tracker.beginRefresh();
  const afterR2 = tracker.completeRefresh(
    r2,
    afterPBRecover.hosts,
    [
      {
        ...hostA,
        latency_ms: 5,
        network_scope: "lan",
        transport_protocol: "tcp",
      },
      afterPBRecover.hosts[1],
    ],
    probesWithSlow,
  );
  assert.equal(afterR2.hosts[0].latency_ms, 5);
  assert.equal(tracker.isTesting("node-a"), true);
  assert.equal(tracker.beginProbe("node-a"), null);
  assert.equal(afterR2.probes["node-a"]?.testing, true);
  assert.equal(afterR2.probes["node-a"]?.waiting, true);

  // When old pSlow finally settles late, it must NOT overwrite r2's 5 ms result,
  // and it MUST release the mutex + testing state so a new probe can run.
  const lateRes = tracker.finishProbeFailure(
    "node-a",
    pSlow,
    Error("ERR_TIMEOUT"),
    afterR2.hosts,
    afterR2.probes,
  );
  assert.equal(lateRes.applied, false);
  assert.equal(lateRes.hosts[0].online, true);
  assert.equal(lateRes.hosts[0].latency_ms, 5);
  assert.equal(tracker.isTesting("node-a"), false);
  assert.equal(lateRes.probes["node-a"], undefined);
  const pAfterRelease = tracker.beginProbe("node-a");
  assert.ok(pAfterRelease !== null);
  const afterReleaseFinish = tracker.finishProbeSuccess(
    "node-a",
    pAfterRelease,
    {
      name: "Host-A",
      os: "linux",
      arch: "amd64",
      version: "v0.4.0",
      connection: "lan",
      network_scope: "lan",
      transport_protocol: "tcp",
      latency_ms: 4,
    },
    lateRes.hosts,
    {
      ...lateRes.probes,
      "node-a": { testing: true, waiting: false, seq: pAfterRelease },
    },
  );
  assert.equal(afterReleaseFinish.applied, true);
  assert.equal(afterReleaseFinish.hosts[0].latency_ms, 4);

  // Host deletion + re-add with same node_id while old probe pDel is still in flight
  // AND a new probe pNew is active: pDel must neither overwrite nor release pNew.
  const pDel = tracker.beginProbe("node-b");
  assert.ok(pDel !== null);
  const probesBeforeDel = {
    ...afterReleaseFinish.probes,
    "node-b": { testing: true, waiting: true, seq: pDel },
  };
  const probesAfterForget = tracker.forgetHost("node-b", probesBeforeDel);
  assert.equal(probesAfterForget["node-b"], undefined);
  const added = tracker.replaceHost(
    "node-b",
    "Host-B",
    [afterReleaseFinish.hosts[0]],
    probesAfterForget,
  );
  assert.equal(added.hosts[1].unverified, true);
  const r3 = tracker.beginRefresh();
  const afterReAdd = tracker.completeRefresh(
    r3,
    added.hosts,
    [afterReleaseFinish.hosts[0], { ...hostB, latency_ms: 50 }],
    added.probes,
  );
  const pNew = tracker.beginProbe("node-b");
  assert.ok(pNew !== null);
  const probesWithNew = {
    ...afterReAdd.probes,
    "node-b": { testing: true, waiting: false, seq: pNew },
  };
  const lateAfterDelete = tracker.finishProbeSuccess(
    "node-b",
    pDel,
    {
      name: "Host-B",
      os: "linux",
      arch: "amd64",
      version: "v0.4.0",
      connection: "lan",
      network_scope: "lan",
      transport_protocol: "quic",
      latency_ms: 1,
    },
    afterReAdd.hosts,
    probesWithNew,
  );
  assert.equal(lateAfterDelete.applied, false);
  assert.equal(lateAfterDelete.hosts[1].latency_ms, 50);
  assert.equal(tracker.isTesting("node-b"), true);
  assert.equal(lateAfterDelete.probes["node-b"]?.seq, pNew);
  assert.equal(lateAfterDelete.probes["node-b"]?.testing, true);
  const afterNewFinish = tracker.finishProbeSuccess(
    "node-b",
    pNew,
    {
      name: "Host-B",
      os: "linux",
      arch: "amd64",
      version: "v0.4.0",
      connection: "easytier",
      network_scope: "unknown",
      transport_protocol: "tcp",
      latency_ms: 31,
    },
    lateAfterDelete.hosts,
    lateAfterDelete.probes,
  );
  assert.equal(afterNewFinish.applied, true);
  assert.equal(afterNewFinish.hosts[1].latency_ms, 31);
  assert.equal(tracker.isTesting("node-b"), false);
});

test("formatHostConnectionLabels produces bilingual labels, tooltips, aria and missing-latency states", () => {
  const relayHost = sampleHost({
    alias: "Lab-Server",
    connection: "easytier-relay",
    network_scope: "wan",
    transport_protocol: "tcp",
    latency_ms: 182,
  });

  const zhIdle = formatHostConnectionLabels(relayHost, undefined, "zh-CN");
  assert.equal(zhIdle.scopeLabel, "WAN");
  assert.equal(zhIdle.protocolLabel, "TCP");
  assert.equal(zhIdle.routeLabel, "EasyTier 中继");
  assert.equal(zhIdle.latencyText, "182 ms");
  assert.equal(zhIdle.probeTooltip, "快捷测速");
  assert.equal(zhIdle.probeAria, "快捷测速 Lab-Server");

  const enIdle = formatHostConnectionLabels(relayHost, undefined, "en-US");
  assert.equal(enIdle.scopeLabel, "WAN");
  assert.equal(enIdle.protocolLabel, "TCP");
  assert.equal(enIdle.routeLabel, "EasyTier Relay");
  assert.equal(enIdle.probeTooltip, "Quick connectivity test");
  assert.equal(enIdle.probeAria, "Test connectivity for Lab-Server");

  assert.equal(PROBE_WAIT_DELAY_MS, 150);
  const zhImmediate = formatHostConnectionLabels(
    relayHost,
    { testing: true, waiting: false, seq: 1 },
    "zh-CN",
  );
  assert.equal(zhImmediate.testing, true);
  assert.equal(zhImmediate.waiting, false);
  assert.equal(zhImmediate.probeAria, "正在测速 Lab-Server");

  const zhBusy = formatHostConnectionLabels(
    relayHost,
    { testing: true, waiting: true, seq: 1 },
    "zh-CN",
  );
  assert.equal(zhBusy.testing, true);
  assert.equal(zhBusy.waiting, true);
  assert.equal(zhBusy.waitingText, "测速中…");
  assert.equal(zhBusy.probeTooltip, "测速中…");
  assert.equal(zhBusy.probeAria, "正在测速 Lab-Server");

  const enBusy = formatHostConnectionLabels(
    relayHost,
    { testing: true, waiting: true, seq: 1 },
    "en-US",
  );
  assert.equal(enBusy.waiting, true);
  assert.equal(enBusy.waitingText, "Testing…");
  assert.equal(enBusy.probeAria, "Testing connectivity for Lab-Server");

  const legacyMissing = formatHostConnectionLabels(
    sampleHost({
      alias: "Old-Node",
      connection: "",
      network_scope: undefined,
      transport_protocol: undefined,
      latency_ms: undefined,
    }),
    undefined,
    "en-US",
  );
  assert.equal(legacyMissing.scopeLabel, "Unknown");
  assert.equal(legacyMissing.protocolLabel, "");
  assert.equal(legacyMissing.routeLabel, "");
  assert.equal(legacyMissing.latencyText, "—");
  assert.equal(legacyMissing.latencyTitle, "Latency unavailable");

  const rawFail = formatHostConnectionLabels(
    sampleHost({
      alias: "Broken",
      online: false,
      error_code: undefined,
      connection: "",
      latency_ms: undefined,
    }),
    { testing: false, seq: 3, outcome: "error", errorRaw: Error("dial EIO") },
    "en-US",
  );
  assert.equal(rawFail.offlineText, "dial EIO");
  assert.equal(rawFail.probeTooltip, "Retry connectivity test");
  assert.equal(rawFail.probeAria, "Retry connectivity test for Broken");
});

test("demo bridge EasyTier hosts match production unknown network_scope and host_status contract", async () => {
  const d = createDemo();
  const list = await d("hosts_list", { ping: true });
  for (const alias of ["Edge-Box", "Lab-Server"]) {
    const item = list.find((h) => h.alias === alias);
    assert.ok(item, alias);
    assert.equal(item.connection, "easytier");
    assert.equal(item.network_scope, "unknown");
    assert.equal(item.transport_protocol, "tcp");
    const st = await d("host_status", { host: item.node_id });
    assert.equal(st.connection, "easytier");
    assert.equal(st.network_scope, "unknown");
    assert.equal(st.transport_protocol, "tcp");
    assert.equal(st.latency_ms, item.latency_ms);
  }
  const wanQuic = list.find((h) => h.alias === "Design-PC");
  assert.ok(wanQuic);
  assert.equal(wanQuic.connection, "quic");
  assert.equal(wanQuic.network_scope, "wan");
  assert.equal(wanQuic.transport_protocol, "quic");
});
