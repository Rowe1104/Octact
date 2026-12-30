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
test("unknown results stop a batch before another write", async () => {
  for (const apply of [
    async () => {
      throw Error("ERR_TIMEOUT");
    },
    async () => ({
      results: [{ id: "other", agent: "other", installed: true, error: "" }],
    }),
  ]) {
    let calls = 0;
    const results = await configure(
      [client, { ...client, id: "codex" }],
      "configure",
      apply,
      () => calls++,
    );
    assert.equal(calls, 1);
    assert.equal(results[0].unknown, true);
  }
});
