import test from "node:test";
import assert from "node:assert/strict";
import { connect, bounded, native } from "../src/bridge/native.ts";
import { operations, validate, panelError } from "../src/bridge/schema.ts";
import { demo } from "../src/bridge/demo.ts";
import { reader, period } from "../src/bridge/audit.ts";

const origin = "https://octact.invalid";
const nonce = "this-is-a-test-document-nonce";
function fixture() {
  const listeners = new Map(),
    sent = [],
    stops = [];
  const win = {
    location: { origin },
    addEventListener: (k, f) => listeners.set(k, f),
    removeEventListener: (k, f) => {
      if (listeners.get(k) === f) listeners.delete(k);
    },
  };
  win.top = win;
  const binding = {
    nonce,
    origin,
    api: { postMessage: (s) => sent.push(JSON.parse(s)) },
    stop: { postMessage: (s) => stops.push(JSON.parse(s)) },
  };
  const emit = (fields, override = {}) =>
    listeners.get("message")?.({
      origin,
      source: win,
      data: JSON.stringify({ id: "1", nonce, v: 1, ...fields }),
      ...override,
    });
  return { win, binding, listeners, emit, sent, stops };
}
test("exact source and frame, no demo fallback for partial host", () => {
  const { win, binding } = fixture();
  for (const fake of [
    "null",
    origin + ".evil",
    origin + ":443",
    "http://localhost",
  ])
    assert.throws(() => connect(win, { ...binding, origin: fake }));
  assert.throws(() => connect(win, { ...binding, nonce: "" }));
  win.location.origin = "http://127.0.0.1";
  assert.equal(native(win), null);
  win.chrome = { webview: {} };
  assert.throws(() => native(win));
  win.octact = binding;
  assert.throws(() => native(win));
  win.top = {};
  assert.throws(() => native(win));
});
test("nonce/version/source/id, closed envelope, byte bound, duplicate and stale replies", async () => {
  const { win, binding, emit, sent } = fixture();
  const bridge = connect(win, binding);
  const result = bridge.call("listNodes", {});
  assert.deepEqual(sent, [{ id: "1", v: 1, op: "listNodes", args: {}, nonce }]);
  assert.ok(bounded("x".repeat(65536)));
  assert.ok(!bounded("中".repeat(21846)));
  for (const override of [
    { origin: origin + ".evil" },
    { source: {} },
    { data: "{" },
    {
      data:
        " ".repeat(65536) +
        JSON.stringify({ id: "1", nonce, v: 1, result: [] }),
    },
  ])
    emit({ result: null }, override);
  for (const fields of [
    { nonce: "wrong" },
    { v: 2 },
    { id: "2" },
    { secret: "x" },
    { error: {} },
    { id: 1 },
  ])
    emit({ result: null, ...fields });
  emit({ result: [] });
  assert.deepEqual(await result, []);
  const next = bridge.call("listNodes", {});
  emit({ result: [] });
  emit({ id: "2", result: [{ uri: "denied" }] });
  await assert.rejects(next, /ERR_INVALID_REQUEST/);
  const failure = bridge.call("requestResume", {});
  emit({
    id: "3",
    error: {
      code: -32019,
      message: "do not render",
      data: { error_code: "ERR_REQUEST_CONFLICT", retryable: false },
    },
  });
  await assert.rejects(failure, /^Error: ERR_REQUEST_CONFLICT$/);
  bridge.dispose();
});
test("25 operations, reject foreign methods, extra fields, forged grants, arbitrary endpoints and paths", async () => {
  const { win, binding, sent } = fixture();
  const b = connect(win, binding);
  assert.equal(Object.keys(operations).length, 25);
  for (const op of [
    ...Object.keys(operations),
    "__proto__",
    "constructor",
    "exec.run",
    "resume",
    "requestExport",
  ])
    await assert.rejects(b.call(op, { uri: "x" }), /ERR_INVALID_PARAMS/);
  for (const [op, args] of [
    ["requestPolicy", { action: "apply", path: "D:/" }],
    ["requestGrant", { id: "a", generation: 1, scopes: ["sync", "sync"] }],
    ["runDoctor", { target: "10.0.0.1" }],
    ["readStatus", { target: "local" }],
    ["listPeers", { direction: "outbound" }],
    ["readAudit", { ...period(), subject: "alice" }],
    ["requestPair", null],
    ["prepareCross", { host: "example.invalid" }],
    ["applicationShown", { id: "x", approve: true }],
    ["waitApplication", { timeout: 0 }],
    ["requestInvite", { mode: "external" }],
    ["requestInvite", { mode: "cross", node: "tcp://example.invalid" }],
    ["requestCancelConnect", { target: "fake" }],
    ["requestUpdate", { version: "v1.0.0" }],
    ["listNodes", []],
  ])
    assert.throws(() => validate({ op, args }));
  const huge = Object.defineProperty({}, "toJSON", {
    value: () => ({ text: "中".repeat(65536) }),
  });
  await assert.rejects(b.call("listNodes", huge), /ERR_LIMIT/);
  assert.equal(sent.length, 0);
  b.dispose();
});
test("update only opens a native panel, never simulates success", async () => {
  await assert.rejects(demo().call("requestUpdate", {}), /ERR_UNAVAILABLE/);
  const { win, binding, emit, sent } = fixture();
  const b = connect(win, binding);
  const result = b.call("requestUpdate", {});
  assert.equal(sent[0].op, "requestUpdate");
  emit({ result: { installed: true } });
  await assert.rejects(result, /ERR_INVALID_REQUEST/);
  b.dispose();
});
test("8 outstanding, independent stop preempts read, pagehide cancels and unsubscribes", async () => {
  const { win, binding, listeners, emit, stops } = fixture();
  const b = connect(win, binding);
  const reads = Array.from({ length: 8 }, () =>
    assert.rejects(b.call("listNodes", {}), /ERR_CANCELLED/),
  );
  await assert.rejects(b.call("listNodes", {}), /ERR_BUSY/);
  const stop = b.call("pause", {});
  assert.equal(stops.length, 1);
  assert.equal(stops[0].op, "pause");
  emit({ id: stops[0].id, result: { paused: true } });
  await stop;
  listeners.get("pagehide")();
  await Promise.all(reads);
  assert.equal(listeners.size, 0);
  await assert.rejects(b.call("pause", {}), /ERR_CANCELLED/);
});
test("one document binding, restrict doctor to authorized targets, reject sensitive audit fields", async () => {
  const { win, binding, emit, sent } = fixture();
  const b = connect(win, binding);
  assert.throws(() => connect(win, binding));
  const nodes = await demo().call("listNodes", {});
  const list = b.call("listNodes", {});
  emit({ result: nodes });
  await list;
  await assert.rejects(
    b.call("runDoctor", { target: "bench-b" }),
    /ERR_TARGET_DENIED/,
  );
  await assert.rejects(
    b.call("readStatus", { target: "unlisted" }),
    /ERR_TARGET_DENIED/,
  );
  const doctor = b.call("runDoctor", { target: "build-win" });
  emit({
    id: sent.at(-1).id,
    result: { state: "OK", tcp: "skipped", freeGiB: 7 },
  });
  assert.equal((await doctor).freeGiB, 7);
  const q = period();
  const page = await demo().call("readAudit", q);
  for (const invalid of [
    { ...page, items: [...page.items, page.items[0]] },
    { ...page, items: [{ ...page.items[0], command: "sensitive" }] },
    { ...page, items: [{ ...page.items[0], subject: "review-mac" }] },
    { panel: "closed" },
  ]) {
    const audit = b.call("readAudit", q);
    emit({ id: sent.at(-1).id, result: invalid });
    await assert.rejects(audit, /ERR_INVALID_REQUEST/);
  }
  const exp = b.call("readAudit", { ...q, export: true });
  emit({ id: sent.at(-1).id, result: { panel: "cancelled" } });
  assert.equal((await exp).panel, "cancelled");
  b.dispose();
  assert.throws(() => connect(win, binding));
});
test("timeout is terminal, late responses ignored, no replay", async () => {
  const { win, binding, emit, sent } = fixture();
  const b = connect(win, binding, 5);
  await assert.rejects(b.call("listNodes", {}), /ERR_TIMEOUT/);
  emit({ result: [] });
  assert.equal(sent.length, 1);
  b.dispose();
});
test("inbound generation CAS conflict and revocation leave outbound unchanged, resume does not reconnect", async () => {
  const { call, simulate } = demo();
  const peers = () => call("listPeers", { direction: "inbound" });
  const outbound = await call("listNodes", {});
  assert.equal((await call("readIdentity", {})).enabled, false);
  const [p, other] = await peers();
  const args = {
    id: p.id,
    generation: p.generation,
    scopes: ["readonly", "sync"],
  };
  await call("requestGrant", args);
  await assert.rejects(
    call("requestGrant", args),
    (e) =>
      panelError(e) === "ERR_REQUEST_CONFLICT · 授权世代已变化，请重新核对",
  );
  assert.equal((await peers())[0].generation, p.generation + 1);
  assert.deepEqual((await peers())[1], other);
  await call("requestServe", { enabled: true });
  await call("requestInvite", {});
  assert.equal((await call("listPending", {})).length, 1);
  simulate(p.id);
  assert.ok((await call("readIdentity", {})).active);
  await call("pause", {});
  await call("requestResume", {});
  assert.equal((await call("readIdentity", {})).active, null);
  assert.deepEqual(await call("listPending", {}), []);
  await call("requestRevoke", { id: p.id, generation: p.generation + 1 });
  assert.deepEqual(await call("listNodes", {}), outbound);
});
test("UTC half-open interval, rotations, same timestamp, stable snapshot and cross filters", async () => {
  const { call } = demo();
  const q = period();
  const first = await call("readAudit", q);
  const second = await call("readAudit", { ...q, cursor: first.next_cursor });
  const third = await call("readAudit", { ...q, cursor: second.next_cursor });
  const rows = [...first.items, ...second.items, ...third.items];
  assert.deepEqual(
    rows.map((r) => r.seq),
    Array.from({ length: 240 }, (_, i) => 240 - i),
  );
  assert.equal(first.items.at(-1).utc, second.items[0].utc);
  const {
    utc: from,
    method,
    request_id,
    result,
    direction,
    subject,
  } = rows[100];
  const match = await call("readAudit", {
    from,
    to: rows[90].utc,
    method,
    request_id,
    result,
    direction,
    subject,
  });
  assert.deepEqual(match.items, [rows[100]]);
  assert.equal(
    (await call("readAudit", { ...q, to: from, request_id })).items.length,
    0,
  );
  const segments = [rows.slice(0, 90), rows.slice(90)];
  const read = reader(segments);
  const cursor = read(q).next_cursor;
  segments.pop();
  assert.deepEqual(read({ ...q, cursor }).items, second.items);
  assert.throws(() => read({ ...q, cursor, result }), /ERR_REQUEST_CONFLICT/);
  assert.throws(() =>
    validate({ op: "readAudit", args: { ...q, cursor, export: true } }),
  );
});

test("stop invalidates outbound authorization even if an older node list arrives late", async () => {
  const { win, binding, emit, stops } = fixture();
  const b = connect(win, binding);
  const nodes = await demo().call("listNodes", {});
  const list = b.call("listNodes", {});
  const stop = b.call("pause", {});
  emit({ id: stops[0].id, result: { paused: true } });
  await stop;
  emit({ result: nodes });
  await list;
  await assert.rejects(
    b.call("readStatus", { target: "build-win" }),
    /ERR_TARGET_DENIED/,
  );
  b.dispose();
});

test("pairing failures require fresh invitations and never label refusal as timeout", () => {
  const refused = panelError(Error("ERR_AUTH_FAILED"), "requestPair");
  assert.match(refused, /核对身份.*新邀请/);
  assert.doesNotMatch(refused, /超时/);
  assert.match(panelError(Error("ERR_TIMEOUT"), "requestPair"), /超时.*新邀请/);
  assert.match(
    panelError(Error("ERR_NODE_UNREACHABLE"), "requestInvite"),
    /重新生成邀请/,
  );
  assert.match(
    panelError(Error("ERR_PAIR_USED"), "requestPair"),
    /重新生成邀请/,
  );
  assert.doesNotMatch(
    panelError(Error("ERR_AUTH_FAILED"), "requestGrant"),
    /新邀请/,
  );
});

test("closed session variants reject mixed directions, stale grants and secrets", async () => {
  const base = {
    name: "node",
    os: "linux",
    enabled: true,
    paused: false,
    active: null,
    listen: null,
    network: "lan",
  };
  const session = { peer: "peer", mode: "lan", connected: true };
  const expiry = { expires_at: "2026-12-26T00:00:00.000Z" };
  const read = (value) => {
    const f = fixture();
    const b = connect(f.win, f.binding);
    const result = b.call("readIdentity", {});
    f.emit({ result: { ...base, ...value } });
    return result.finally(() => b.dispose());
  };
  assert.deepEqual((await read({ session })).session, session);
  assert.deepEqual((await read({ session: expiry })).session, expiry);
  for (const value of [
    { session, paused: true },
    { session, network: "cross" },
    { session: { ...session, ...expiry } },
    { session: { ...session, path: "udp" } },
    { session: { ...session, uri: "invalid" } },
    { session: expiry, network: "paired" },
  ])
    await assert.rejects(read(value), /ERR_INVALID_REQUEST/);
  for (const args of [
    { temporary: false },
    { temporary: true, uri: "invalid" },
  ])
    assert.throws(() => validate({ op: "requestPair", args }));
  assert.throws(() => validate({ op: "prepareCross", args: {} }));
});
