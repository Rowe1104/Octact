import { test } from "node:test";
import assert from "node:assert/strict";
import { configure, eligible, verify } from "../src/connect.ts";
const client = {
  id: "cursor",
  detected: true,
  mcp_installed: false,
  skills_installed: false,
  config_path: "配置",
  skills_dir: "本地 & β",
};
test("batch skips missing, conflicting and MCP-only clients", () => {
  assert.equal(eligible(client), true);
  for (const changes of [
    { detected: false },
    { error: "ERR_INVALID_CONFIG" },
    { mcp_installed: true },
  ])
    assert.equal(eligible({ ...client, ...changes }), false);
});
test("setup result requires a matching readback", () => {
  const complete = { ...client, mcp_installed: true, skills_installed: true };
  assert.ok(verify(client, "configure", { clients: [complete] }));
  for (const changes of [
    { mcp_installed: false },
    { skills_installed: false },
    { error: "ERR_INVALID_CONFIG" },
    { config_path: "other" },
    { skills_dir: "other" },
  ])
    assert.equal(
      verify(client, "configure", { clients: [{ ...complete, ...changes }] }),
      false,
    );
  assert.equal(verify(client, "configure"), false);
  assert.equal(
    verify(complete, "remove", {
      clients: [{ ...client, skills_installed: true }],
    }),
    true,
  );
});
test("removal needs a clean readback even after MCP has gone", () => {
  assert.equal(
    verify(client, "remove", {
      clients: [{ ...client, can_remove_skills: true }],
    }),
    false,
  );
});
for (const [scenario, respond] of [
  [
    "timeout",
    async () => {
      throw Error("ERR_TIMEOUT");
    },
  ],
  [
    "wrong client",
    async () => ({
      results: [{ id: "other", agent: "other", installed: true, error: "" }],
    }),
  ],
]) {
  test("no replay or subsequent write after " + scenario, async () => {
    const calls = [];
    const results = await configure(
      [client, { ...client, id: "codex" }],
      "configure",
      async (target) => {
        calls.push(target.id);
        return respond();
      },
      () => {},
    );
    assert.deepEqual(calls, ["cursor"]);
    assert.equal(results.length, 1);
    assert.equal(results[0].unknown, true);
  });
}
