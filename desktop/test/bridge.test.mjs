import { test } from "node:test";
import assert from "node:assert/strict";
import { connect, onUpdate, onPreferences } from "../src/bridge/native.ts";
import { checkSetup, toolGroups, parse } from "../src/bridge/schema.ts";
import { demo, createDemo } from "../src/bridge/demo.ts";
import { getLocalePreference, setLocalePreference } from "../src/i18n.ts";

const origin = "https://octact.invalid";
function fixture() {
  const handlers = {},
    sent = [];
  const win = {
    location: { origin },
    addEventListener: (name, f) => (handlers[name] = f),
  };
  win.top = win;
  const runtime = {
    addr: "127.0.0.1:42321",
    token: "x".repeat(43),
    nonce: "n".repeat(43),
    origin,
    postMessage: (text) => sent.push(JSON.parse(text)),
  };
  const reply = (payload, source = win) =>
    handlers.message({
      origin,
      source,
      data: JSON.stringify({ v: 1, id: "1", nonce: runtime.nonce, ...payload }),
    });
  return { runtime, win, reply, sent, handlers };
}
test("one authenticated request per call, exact origin, nonce and request identity", async () => {
  const { win, runtime, sent, reply } = fixture();
  const call = connect(win, runtime);
  const pending = call("host_status", { host: "local" });
  assert.deepEqual(sent, [
    {
      v: 1,
      id: "1",
      nonce: runtime.nonce,
      url: "http://127.0.0.1:42321/v2/host_status",
      authorization: "Bearer " + runtime.token,
      args: { host: "local" },
    },
  ]);
  reply({ error: { code: "forged" } }, {});
  reply({ nonce: "wrong", error: { code: "forged" } });
  reply({ id: "2", error: { code: "forged" } });
  reply({
    result: { name: "host", version: "dev", os: "windows", arch: "amd64" },
  });
  assert.equal((await pending).name, "host");
});
test("rejects non-loopback addresses, invalid credentials and subframes", () => {
  const { win, runtime } = fixture();
  for (const addr of [
    "localhost:12",
    "127.0.0.1:1/",
    "127.0.0.1:65536",
    "192.168.1.1:80",
  ])
    assert.throws(() => connect(win, { ...runtime, addr }), /ERR_AUTH/);
  assert.throws(() => connect(win, { ...runtime, token: "" }), /ERR_AUTH/);
  assert.throws(() => connect({ ...win }, runtime), /ERR_AUTH/);
});
test("mutation timeouts do not retry, page close rejects pending work", async () => {
  const { win, runtime, sent, handlers } = fixture();
  const call = connect(win, runtime, 10);
  await assert.rejects(call("reset_token"), /ERR_TIMEOUT/);
  assert.equal(sent.length, 1);
  const pending = call("settings");
  handlers.pagehide();
  await assert.rejects(pending, /ERR_CANCELLED/);
  await assert.rejects(call("settings"), /ERR_INVALID_REQUEST/);
});
test("errors, unexpected routes, oversize requests and invalid responses fail closed", async () => {
  const { win, runtime, sent, reply } = fixture();
  const call = connect(win, runtime);
  await assert.rejects(call("../exec"), /ERR_INVALID_REQUEST/);
  await assert.rejects(
    call("hosts_add", { code: "密".repeat(32000) }),
    /ERR_LIMIT/,
  );
  assert.equal(sent.length, 0);
  const p = call("hosts_list");
  reply({ id: sent.at(-1).id, result: {} });
  await assert.rejects(p, /ERR_LOCAL_API/);
  const q = call("setup_apply", { agent: "orca" });
  reply({ id: sent.at(-1).id, error: { code: "ERR_SETUP" } });
  await assert.rejects(q, /ERR_SETUP/);
});
test("legacy inventory excludes management methods, accepts missing clients", () => {
  const old = parse("integration_status", {
    mcp_tools: [
      "hosts_list",
      "hosts_delete",
      "reset_token",
      "setup_apply",
      "settings",
    ],
  });
  assert.deepEqual(old.clients, []);
  assert.deepEqual(toolGroups(old), [{ label: "主机", tools: ["hosts_list"] }]);
});
test("catalog covers nine groups and 23 tools, five clients, skills and five prompt lines", async () => {
  const data = await demo("integration_status");
  const grouped = toolGroups(data);
  assert.equal(grouped.length, 9);
  assert.equal(new Set(grouped.flatMap((g) => g.tools)).size, 23);
  assert.equal(data.clients.length, 5);
  assert.equal(data.ai_install_prompt.split("\n").length, 5);
  assert.equal(data.skills.length, 5);
  assert.equal(data.resources.length, 4);
  assert.equal(data.prompts.length, 4);
  assert.ok(data.resources.some((r) => r.uri === "octact://computer-use"));
  assert.ok(data.prompts.some((p) => p.name === "computer_use"));
  assert.ok(data.skills.some((s) => s.name === "octact-computer-use"));
  assert.ok(data.skills.every((s) => s.content.startsWith("---")));
  const response = parse("integration_status", {
    ...data,
    tools: [{ name: "exec", category: "command", description: "run" }],
  });
  assert.deepEqual(toolGroups(response), [{ label: "命令", tools: ["exec"] }]);
});
test("host lifecycle, offline probe, key rotation, settings and filtered audit export", async () => {
  const before = await demo("connection_code");
  await demo("reset_token");
  assert.notEqual((await demo("connection_code")).code, before.code);
  for (const request of [
    { code: "demo" },
    { addr: "127.0.0.1:7681", token: "demo" },
  ]) {
    const { node_id } = await demo("hosts_add", request);
    assert.equal(
      (await demo("host_status", { host: node_id })).name,
      "New-Host",
    );
    await demo("hosts_delete", { node_id });
    await assert.rejects(
      demo("host_status", { host: node_id }),
      /ERR_NODE_UNREACHABLE/,
    );
  }
  const cfg = await demo("settings_update", {
    mesh_secret: "private",
    theme: "light",
  });
  assert.equal(cfg.theme, "light");
  assert.ok(!("mesh_secret" in cfg));
  const args = { direction: "outbound", query: "exec" };
  const rows = await demo("audit_query", args);
  assert.equal(rows.length, 1);
  assert.deepEqual(
    JSON.parse(
      (await demo("audit_export", { ...args, format: "jsonl" })).content,
    ),
    rows[0],
  );
});
test("client install and removal update both statuses", async () => {
  const agent = "cursor";
  for (const install of [true, false]) {
    await demo(install ? "setup_apply" : "setup_remove", {
      agent,
      install_mcp: install,
      install_skills: install,
    });
    const client = (await demo("integration_status")).clients.find(
      (c) => c.id === agent,
    );
    assert.equal(client.mcp_installed, install);
    assert.equal(client.skills_installed, install);
  }
});

test("setup inspects all five client results and rejects partial success", async () => {
  const data = await demo("setup_apply", {
    agent: "all",
    install_mcp: true,
    install_skills: true,
  });
  assert.equal(data.results.length, 5);
  checkSetup(data, "all", true);
  assert.throws(
    () => checkSetup({ results: data.results.slice(0, 4) }, "all", true),
    /ERR_SETUP/,
  );
  data.results[1].error = "ERR_CONFIG";
  data.results[4].error = "ERR_IO";
  assert.throws(
    () => checkSetup(data, "all", true),
    /claude-code.*ERR_CONFIG.*antigravity.*ERR_IO/,
  );
  const removed = await demo("setup_remove", { agent: "all" });
  checkSetup(removed, "all", false);
  assert.throws(() => parse("setup_apply", { ok: true }), /ERR_LOCAL_API/);
});

import { previewCode, relays, address } from "../src/validation.ts";
test("connection preview validates v2 and excludes secrets", () => {
  const code =
    "octact://connect?v=2&id=" +
    "a".repeat(64) +
    "&name=Lab&lan=192.0.2.1:7680&tok=" +
    "A".repeat(43);
  assert.deepEqual(previewCode(code), {
    name: "Lab",
    id: "a".repeat(64),
    lan: "192.0.2.1:7680",
    mesh: false,
  });
  for (const suffix of ["&id=x", "&mesh=net", "&extra=x", "#", "&fp=a"])
    assert.equal(previewCode(code + suffix), undefined);
  assert.ok(address("[::1]:0", true));
  assert.ok(!address("300.1.1.1:123", true));
  assert.match(relays("tcp://example:1000\nwg://invalid").error, /第 2 行/);
});
test("new tools remain visible, unknown categories are grouped", () => {
  const data = parse("integration_status", {
    tools: [{ name: "new_tool", category: "new" }],
  });
  assert.deepEqual(toolGroups(data), [{ label: "其他", tools: ["new_tool"] }]);
});

test("desktop preferences are typed, window-only and cannot supply a URL", async () => {
  const { win, runtime, sent, reply } = fixture();
  const call = connect(win, runtime);
  const result = await createDemo()("preferences_status");
  const seen = [];
  const off = onPreferences((status) => seen.push(status));
  const event = "window:preferences";
  reply({ event, result, nonce: "wrong" });
  reply({ event, result }, {});
  for (const patch of [
    { revision: -1 },
    { autostart_access: "ok?" },
    { activity: "paused" },
    { star_prompt: undefined },
    { auto_check: 1 },
  ]) {
    reply({ event, result: { ...result, ...patch } });
    assert.throws(
      () => parse("preferences_status", { ...result, ...patch }),
      /ERR_LOCAL_API/,
    );
  }
  reply({ event, result });
  off();
  reply({ event, result });
  assert.deepEqual(seen, [result]);
  for (const [op, args] of [
    ["preferences_status", {}],
    ["set_autostart", { enabled: true }],
    ["set_auto_check", { enabled: false }],
    ["snooze_update", { version: "v0.6.0" }],
    ["claim_prompt", { kind: "star" }],
    ["claim_prompt", { kind: "auto_check" }],
    ["open_github", {}],
  ]) {
    const pending = call(op, args);
    const sentMessage = sent.at(-1);
    assert.equal(sentMessage.url, "window:" + op.replaceAll("_", "-"));
    assert.deepEqual(sentMessage.args, args);
    assert.equal(sentMessage.authorization, "Bearer " + runtime.token);
    reply({ id: sentMessage.id, result });
    assert.deepEqual(await pending, result);
  }
  const before = sent.length;
  for (const [op, args] of [
    ["set_autostart", { enabled: "false" }],
    ["set_auto_check", { enabled: true, mesh_name: "draft" }],
    ["claim_prompt", { kind: "update" }],
    ["open_github", { url: "untrusted" }],
    ["snooze_update", { version: "v0.6.0-rc.1" }],
  ])
    await assert.rejects(call(op, args), /ERR_INVALID_REQUEST/);
  assert.equal(sent.length, before);
});

test("authenticated update events reject wrong origin, nonce and invalid progress", async () => {
  const { win, runtime, reply, handlers, sent } = fixture();
  const call = connect(win, runtime);
  const seen = [];
  const unsubscribe = onUpdate((s) => seen.push(s));
  const result = await demo("update_status");
  const packet = { event: "window:update", result };
  handlers.message({
    origin: "https://invalid.example",
    source: win,
    data: JSON.stringify({ ...packet, v: 1, nonce: runtime.nonce }),
  });
  reply({ ...packet, nonce: "wrong" });
  reply(packet, {});
  reply({ ...packet, result: { ...result, percent: 101 } });
  reply(packet);
  unsubscribe();
  reply(packet);
  assert.deepEqual(seen, [result]);
  const status = call("update_status");
  assert.equal(sent[0].url, "window:update-status");
  reply({ result });
  assert.deepEqual(await status, result);
  handlers.pagehide();
});

test("demo audit events preserve host identity across host delete, add and locale changes", async () => {
  const prev = getLocalePreference();
  const isolated = createDemo();
  try {
    setLocalePreference("zh-CN");
    const initial = await isolated("audit_query", {});
    assert.equal(initial.length, 12);
    const snapshot = initial.map(({ id, direction, source, host }) => ({
      id,
      direction,
      source,
      host,
    }));

    // Delete a remote host so hosts shrinks from 7 to 6 entries.
    await isolated("hosts_delete", { node_id: "demo-1" });
    const afterDelete = await isolated("audit_query", {});
    assert.deepEqual(
      afterDelete.map(({ id, direction, source, host }) => ({
        id,
        direction,
        source,
        host,
      })),
      snapshot,
    );
    const jsonl = await isolated("audit_export", { format: "jsonl" });
    assert.equal(jsonl.content.split("\n").length, 12);
    const csv = await isolated("audit_export", { format: "csv" });
    assert.equal(csv.content.split("\n").length, 13);

    // Add a new host and confirm historical events keep their original peers.
    const added = await isolated("hosts_add", {
      code: "demo",
      alias: "Replacement-Host",
    });
    const afterAdd = await isolated("audit_query", {});
    assert.deepEqual(
      afterAdd.map(({ id, direction, source, host }) => ({
        id,
        direction,
        source,
        host,
      })),
      snapshot,
    );
    assert.ok(
      afterAdd.every(
        (e) =>
          e.host !== added.node_id && e.source !== "remote:" + added.node_id,
      ),
    );

    // Switching locale updates summaries without changing event identities.
    setLocalePreference("en-US");
    const english = await isolated("audit_query", {});
    assert.deepEqual(
      english.map(({ id, direction, source, host }) => ({
        id,
        direction,
        source,
        host,
      })),
      snapshot,
    );
    assert.equal(
      english.find((e) => e.action === "exec")?.summary,
      "Run command",
    );
  } finally {
    setLocalePreference(prev);
  }
});

test("integration locale is request scoped for native and demo clients", async () => {
  const { win, runtime, sent, reply } = fixture();
  const call = connect(win, runtime);
  const pending = call("integration_status", { locale: "en-US" });
  assert.deepEqual(sent[0].args, { locale: "en-US" });
  reply({ result: { ai_install_prompt: "Read hosts_list" } });
  assert.equal((await pending).ai_install_prompt, "Read hosts_list");
  for (const [locale, expected] of [
    ["en-US", "Standard stdio MCP works standalone"],
    ["zh-CN", "标准 stdio MCP 可单独使用"],
  ]) {
    const { ai_install_prompt: prompt } = await demo("integration_status", {
      locale,
    });
    for (const term of [
      expected,
      "setup --list",
      "JSON",
      "TOML",
      "setup --agent <ID>",
      "hosts_list",
    ])
      assert.ok(prompt.includes(term));
  }
  await assert.rejects(
    demo("integration_status", { locale: "system" }),
    /ERR_INVALID_PARAMS/,
  );
});
