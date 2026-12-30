import { test } from "node:test";
import assert from "node:assert/strict";
import {
  createRequestGate,
  createTaskController,
} from "../src/feedback-core.ts";
import { feedbackEnUS, feedbackZhCN } from "../src/feedback-i18n.ts";
import { describeError } from "../src/i18n.ts";

function deferred() {
  let resolve, reject;
  const promise = new Promise((res, rej) => {
    resolve = res;
    reject = rej;
  });
  return { promise, resolve, reject };
}

test("synchronous double-click deduplicates per action without blocking unrelated keys", async () => {
  const ctrl = createTaskController(40);
  const first = deferred();
  const other = deferred();
  let saveCalls = 0;
  let secretCalls = 0;

  const p1 = ctrl.run("save", async () => {
    saveCalls++;
    return first.promise;
  });
  const p2 = ctrl.run("save", async () => {
    saveCalls++;
    return "duplicate";
  });
  const p3 = ctrl.run("secret", async () => {
    secretCalls++;
    return other.promise;
  });

  assert.equal(saveCalls, 1);
  assert.equal(secretCalls, 1);
  assert.equal(ctrl.isPending("save"), true);
  assert.equal(ctrl.isPending("secret"), true);
  assert.deepEqual(await p2, { ran: false });

  first.resolve("saved");
  other.resolve("ok");
  assert.deepEqual(await p1, { ran: true, value: "saved" });
  assert.deepEqual(await p3, { ran: true, value: "ok" });
  assert.equal(ctrl.isPending("save"), false);
  assert.equal(ctrl.isPending("secret"), false);
  ctrl.dispose();
});

test("short operations avoid spinner flicker while slow operations activate loading after delay", async () => {
  const ctrl = createTaskController(50);
  const observedLoading = [];
  const off = ctrl.subscribe(() => {
    observedLoading.push(ctrl.isLoading("fast"));
  });

  await ctrl.run("fast", async () => {
    await new Promise((r) => setTimeout(r, 10));
  });
  off();
  assert.ok(observedLoading.every((flag) => flag === false));
  assert.equal(ctrl.isPending("fast"), false);
  assert.equal(ctrl.isLoading("fast"), false);

  const slow = deferred();
  const runPromise = ctrl.run("slow", () => slow.promise);
  assert.equal(ctrl.isPending("slow"), true);
  assert.equal(ctrl.isLoading("slow"), false);

  await new Promise((r) => setTimeout(r, 75));
  assert.equal(ctrl.isLoading("slow"), true);

  slow.resolve("done");
  await runPromise;
  assert.equal(ctrl.isPending("slow"), false);
  assert.equal(ctrl.isLoading("slow"), false);
  ctrl.dispose();
});

test("conflict groups isolate conflicting mutations while keeping independent tasks active", async () => {
  const ctrl = createTaskController(0);
  const installA = deferred();
  const probe = deferred();

  const runA = ctrl.run("install:orca", () => installA.promise, {
    group: "setup",
  });
  const runB = ctrl.run("install:codex", async () => "blocked", {
    group: "setup",
  });
  const runProbe = ctrl.run("probe", () => probe.promise);

  assert.equal(ctrl.isGroupBusy("setup"), true);
  assert.equal(ctrl.isPending("install:orca"), true);
  assert.equal(ctrl.isPending("install:codex"), false);
  assert.equal(ctrl.isPending("probe"), true);
  assert.deepEqual(await runB, { ran: false });

  probe.resolve("hosts");
  assert.deepEqual(await runProbe, { ran: true, value: "hosts" });
  assert.equal(ctrl.isGroupBusy("setup"), true);

  installA.resolve("installed");
  assert.deepEqual(await runA, { ran: true, value: "installed" });
  assert.equal(ctrl.isGroupBusy("setup"), false);
  ctrl.dispose();
});

test("errors, timeouts and cancellations always release locks, preserve error for retry and do not auto-retry", async () => {
  const ctrl = createTaskController(10);
  let attempts = 0;

  for (const code of ["ERR_TIMEOUT", "ERR_CANCELLED", "ERR_UNAVAILABLE"]) {
    const res = await ctrl.run("mutate", async () => {
      attempts++;
      throw Error(code);
    });
    assert.equal(res.ran, true);
    assert.equal(ctrl.isPending("mutate"), false);
    assert.equal(ctrl.isLoading("mutate"), false);
    assert.equal(ctrl.getError("mutate")?.raw?.message, code);
  }
  assert.equal(attempts, 3);

  const retry = await ctrl.run("mutate", async () => {
    attempts++;
    return "recovered";
  });
  assert.equal(attempts, 4);
  assert.deepEqual(retry, { ran: true, value: "recovered" });
  assert.equal(ctrl.getError("mutate"), undefined);
  ctrl.dispose();
});

test("dispose cancels pending spinner timers cleanly and prevents post-unmount updates", async () => {
  const ctrl = createTaskController(30);
  const pending = deferred();
  let notifications = 0;
  ctrl.subscribe(() => {
    notifications++;
  });

  const task = ctrl.run("export", async ({ isCurrent }) => {
    await pending.promise;
    return isCurrent();
  });
  const beforeDispose = notifications;
  ctrl.dispose();
  await new Promise((r) => setTimeout(r, 50));
  pending.resolve(undefined);
  const outcome = await task;
  assert.equal(outcome.value, false);
  assert.equal(notifications, beforeDispose);
});

test("request gate rejects stale overlapping responses and invalidations", () => {
  const gate = createRequestGate();
  const first = gate.next();
  assert.equal(first.isCurrent(), true);
  const second = gate.next();
  assert.equal(first.isCurrent(), false);
  assert.equal(second.isCurrent(), true);
  gate.invalidate();
  assert.equal(second.isCurrent(), false);
});

test("feedback dictionary supplement stays balanced and localizes ERR_BUSY and ERR_CANCELLED", () => {
  assert.deepEqual(
    Object.keys(feedbackEnUS).sort(),
    Object.keys(feedbackZhCN).sort(),
  );
  assert.equal(
    describeError(Error("ERR_BUSY"), "zh-CN"),
    "系统繁忙，请稍后重试 · ERR_BUSY",
  );
  assert.equal(
    describeError(Error("ERR_BUSY"), "en-US"),
    "Busy; try again shortly · ERR_BUSY",
  );
  assert.equal(
    describeError(Error("ERR_CANCELLED"), "zh-CN"),
    "操作已取消 · ERR_CANCELLED",
  );
  assert.equal(
    describeError(Error("ERR_CANCELLED"), "en-US"),
    "Operation cancelled · ERR_CANCELLED",
  );
});
