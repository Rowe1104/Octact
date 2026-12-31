// Regression suite for click responsiveness, slow waits, errors, timeouts,
// rapid double-clicks, concurrency isolation, stale-result rejection,
// close/reopen recovery, animation liveness, reduced motion, and dual-theme
// bilingual time-series screenshots.
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import assert from "node:assert/strict";
import { chromium } from "playwright-core";
import { verifyFeedbackBoundaries } from "./feedback-boundaries.mjs";

const address = "https://octact.invalid/index.html";
const evidence = process.env.OCTACT_EVIDENCE || "";
const shotDir = evidence ? join(evidence, "screenshots") : "";
if (shotDir) mkdirSync(shotDir, { recursive: true });

const html = readFileSync("dist/workbench.html", "utf8")
  .replaceAll("OCTACT_DOCUMENT_TOKEN", "n".repeat(43))
  .replace(
    "OCTACT_RUNTIME_CONFIG",
    JSON.stringify({ addr: "127.0.0.1:23456", token: "t".repeat(43) }),
  );

const browser = await chromium.launch({
  executablePath:
    process.env.CHROME_PATH ??
    "C:\\Program Files\\Google\\Chrome\\Application\\chrome.exe",
  headless: true,
  args: [
    "--disable-background-networking",
    "--disable-component-update",
    // Use software compositing for reproducible RAF sampling on headless hosts.
    "--disable-gpu",
    "--disable-sync",
    "--no-first-run",
    "--disable-crash-reporter",
  ],
});

const summary = {
  passed: [],
  animations: [],
  screenshots: [],
};

async function measureAnimation(page, selector, label) {
  const result = await page.evaluate(async (sel) => {
    const el = document.querySelector(sel);
    if (!el) return { found: false };
    const first = getComputedStyle(el).transform;
    const animName = getComputedStyle(el).animationName;
    let frames = 0;
    let maxGap = 0;
    let last = performance.now();
    const start = last;
    await new Promise((resolve) => {
      function tick(now) {
        frames++;
        maxGap = Math.max(maxGap, now - last);
        last = now;
        if (now - start >= 260) resolve();
        else requestAnimationFrame(tick);
      }
      requestAnimationFrame(tick);
    });
    const second = getComputedStyle(el).transform;
    return {
      found: true,
      animName,
      first,
      second,
      changed: first !== second,
      frames,
      maxGap: Math.round(maxGap),
    };
  }, selector);
  assert.equal(result.found, true, `spinner not found for ${label}`);
  assert.notEqual(
    result.animName,
    "none",
    `animation disabled unexpectedly for ${label}`,
  );
  assert.equal(
    result.changed,
    true,
    `spinner transform did not rotate for ${label}: ${result.first}`,
  );
  assert.ok(
    result.frames >= 5,
    `main thread stalled (only ${result.frames} RAF frames) for ${label}`,
  );
  summary.animations.push({ label, ...result });
  return result;
}

async function capture(page, name) {
  if (!shotDir) return;
  await page.evaluate(() => document.fonts.ready);
  const path = join(shotDir, name + ".png");
  // Keep animations active so time-series shots capture real spinner state.
  await page.screenshot({ path, animations: "allow" });
  summary.screenshots.push(name + ".png");
}

try {
  const page = await browser.newPage({
    reducedMotion: "no-preference",
    viewport: { width: 1280, height: 860 },
  });
  const failures = [];
  page.setDefaultTimeout(8000);
  page.on("pageerror", (e) => failures.push("pageerror: " + e.message));
  page.on("console", (e) => {
    if (e.type() === "error") failures.push("console: " + e.text());
  });
  await page.route("**/*", (route) => {
    if (route.request().url() !== address) {
      failures.push("external: " + route.request().url());
      return route.abort();
    }
    return route.fulfill({
      contentType: "text/html; charset=utf-8",
      body: html,
    });
  });

  await page.addInitScript(() => {
    localStorage.setItem("octact.locale", "zh-CN");
    window.clipboardValue = "octact://connect?invalid";
    window.clipboardFailOnce = false;
    window.copyCount = 0;
    Object.defineProperty(navigator, "clipboard", {
      value: {
        writeText: async (text) => {
          window.copyCount++;
          window.copiedText = text;
        },
        readText: async () => {
          const fail = !!window.clipboardFailOnce;
          const val = String(window.clipboardValue ?? "");
          window.clipboardFailOnce = false;
          await new Promise((resolve) => {
            window.held.paste = resolve;
          });
          if (fail) throw new Error("clipboard denied");
          return val;
        },
      },
    });
    const events = (window.events = []);
    window.held = {};
    const failOnce = (window.failOnce = {});
    const nextResponses = (window.nextResponses = {});
    let receive;
    const settings = {
      name: "Workstation-A",
      listen_addr: "192.168.10.5:7680",
      configured_listen: "0.0.0.0:7680",
      easytier_enabled: true,
      easytier_connected: true,
      mesh_ip: "10.79.67.2",
      mesh_name: "lab-net",
      mesh_secret_set: true,
      relay_peers: ["tcp://relay.example:11010"],
      default_relays: ["tcp://relay.example:11010"],
      theme: "dark",
      close_behavior: "tray",
      tray_supported: true,
      inbound_peers: [],
      active_sessions: 0,
    };
    let savedKey = "redacted-mock-secret-value";
    window.externalMesh = (name) => {
      settings.mesh_name = name;
      savedKey = "external-fixture";
      window.postMessage("window:tray:on", location.origin);
    };
    const hosts = [
      {
        node_id: "0".repeat(64),
        alias: "local",
        online: true,
        connection: "local",
        latency_ms: 0,
        os: "windows",
        arch: "amd64",
        status: {
          name: settings.name,
          os: "windows",
          arch: "amd64",
          version: "v0.4.0",
          has_display: true,
          default_shell: "cmd.exe",
          cpu_count: 8,
          memory_bytes: 16e9,
          available_memory_bytes: 9e9,
          disk_bytes: 512e9,
          disk_free_bytes: 240e9,
        },
      },
      {
        node_id: "a".repeat(64),
        alias: "Node-Alpha",
        online: true,
        connection: "lan",
        latency_ms: 4,
        lan_addr: "192.168.10.20:7680",
        mesh_ip: "10.79.67.12",
        os: "linux",
        arch: "amd64",
        status: {
          name: "Node-Alpha",
          os: "linux",
          arch: "amd64",
          version: "v0.4.0",
          has_display: false,
          default_shell: "/bin/bash",
          cpu_count: 4,
          memory_bytes: 8e9,
          available_memory_bytes: 5e9,
          disk_bytes: 256e9,
          disk_free_bytes: 120e9,
        },
      },
    ];
    const clients = [
      {
        id: "orca",
        name: "Orca",
        config_path: "/mock/orca/mcp.json",
        skills_dir: "/mock/shared/skills",
        detected: true,
        mcp_installed: false,
        skills_installed: false,
      },
      {
        id: "codex",
        name: "Codex",
        config_path: "/mock/codex/config.toml",
        skills_dir: "/mock/codex/skills",
        detected: true,
        mcp_installed: false,
        skills_installed: false,
      },
    ];
    let update = {
      revision: 1,
      current: "v0.4.0",
      state: "idle",
      immutable_unverified: false,
      installer_started: false,
      downloaded_bytes: 0,
      total_bytes: 0,
      percent: 0,
      bytes_per_sec: 0,
    };
    window.pushUpdate = (patch) => {
      update = { ...update, ...patch, revision: update.revision + 1 };
      window.postMessage(
        JSON.stringify({
          v: 1,
          nonce: "n".repeat(43),
          event: "window:update",
          result: update,
        }),
        location.origin,
      );
    };
    window.pushRawUpdate = (raw) => {
      window.postMessage(
        JSON.stringify({
          v: 1,
          nonce: "n".repeat(43),
          event: "window:update",
          result: { ...update, ...raw },
        }),
        location.origin,
      );
    };
    window.getUpdateRevision = () => update.revision;
    let auditCounter = 0;
    const runtime = {
      addEventListener(_, listener) {
        receive = listener;
      },
      postMessage(raw) {
        const m = JSON.parse(raw.slice(1));
        if (raw[0] === "W") return;
        const op = m.url.startsWith("window:") ? m.url : m.url.split("/").pop();
        events.push({
          op,
          fields: Object.keys(m.args).sort(),
          at: performance.now(),
        });
        const queued = (
          window.bootResponses?.[op] ?? nextResponses[op]
        )?.shift();
        const startHostsSnapshot =
          op === "hosts_list" && queued?.snapshotAtStart
            ? structuredClone(hosts)
            : undefined;
        const credentials =
          op === "mesh_credentials"
            ? {
                mesh_name: queued?.network ?? settings.mesh_name,
                mesh_secret: queued?.key ?? savedKey,
              }
            : undefined;
        const send = (payload) => {
          const data = JSON.stringify({
            v: 1,
            id: m.id,
            nonce: m.nonce,
            ...payload,
          });
          receive({ data });
        };
        const respond = () => {
          if (queued?.fail) {
            send({ error: { code: queued.fail } });
            return;
          }
          if (failOnce[op]) {
            const code = failOnce[op];
            delete failOnce[op];
            send({ error: { code } });
            return;
          }
          if (op === "window:preferences-status") {
            send({
              result: {
                revision: 0,
                autostart: false,
                autostart_access: "ok",
                auto_check: true,
                activity: "idle",
                update_prompt: false,
                auto_check_prompt: false,
                star_prompt: false,
              },
            });
            return;
          }
          if (op === "window:update-status") {
            send({ result: update });
            return;
          }
          if (op === "window:update-check") {
            window.pushUpdate({ state: "checking" });
            send({ result: update });
            return;
          }
          if (op === "window:update-download") {
            window.pushUpdate({
              state: "downloading",
              downloaded_bytes: 8 * 1048576,
              total_bytes: 40 * 1048576,
              percent: 20,
              bytes_per_sec: 2 * 1048576,
            });
            send({ result: update });
            return;
          }
          if (op === "window:update-cancel") {
            // Mirror real Go manager: reply returns still-downloading immediately,
            // then cancellation completes asynchronously later.
            send({ result: update });
            window.held.cancelDone = () => {
              window.pushUpdate({
                state: "error",
                error_code: "ERR_CANCELLED",
                bytes_per_sec: 0,
              });
            };
            return;
          }
          if (op === "window:update-open-dir" || op === "window:open-release") {
            send({ result: update });
            return;
          }
          switch (op) {
            case "settings":
              send({ result: { ...settings, ...queued?.settings } });
              return;
            case "settings_update": {
              const { mesh_secret, ...patch } = m.args;
              if (mesh_secret) savedKey = mesh_secret;
              const staleResult = queued?.staleName
                ? { ...settings, ...patch, name: queued.staleName }
                : undefined;
              Object.assign(settings, patch);
              if (m.args.listen_addr)
                settings.configured_listen = m.args.listen_addr;
              send({ result: staleResult ?? { ...settings } });
              return;
            }
            case "mesh_credentials":
              send({ result: credentials });
              return;
            case "connection_code":
              send({
                result: { code: "octact://connect?v=2&mock=sanitized" },
              });
              return;
            case "hosts_list":
              send({ result: startHostsSnapshot ?? structuredClone(hosts) });
              return;
            case "hosts_add": {
              const alias = m.args.alias || "Node-Beta";
              const added = {
                ...hosts[1],
                node_id: "b".repeat(64),
                alias,
              };
              hosts.push(added);
              send({ result: { node_id: added.node_id, alias } });
              return;
            }
            case "hosts_update": {
              const h = hosts.find((x) => x.node_id === m.args.node_id);
              if (h && m.args.alias) h.alias = m.args.alias;
              send({ result: { ok: true } });
              return;
            }
            case "hosts_delete": {
              const idx = hosts.findIndex((x) => x.node_id === m.args.node_id);
              if (idx >= 0) hosts.splice(idx, 1);
              send({ result: { ok: true } });
              return;
            }
            case "reset_token":
              send({ result: { ok: true } });
              return;
            case "integration_status":
              send({
                result: {
                  binary_path: "/mock/octact",
                  mcp_command: ["/mock/octact", "mcp"],
                  ai_install_prompt: "mock prompt",
                  mcp_json_snippet: '{"mcpServers":{"octact":{}}}',
                  mcp_toml_snippet: "[mcp_servers.octact]",
                  clients: clients.map((c, i) => ({
                    ...c,
                    name: queued?.clientNames?.[i] ?? c.name,
                  })),
                  tools: [
                    {
                      name: "hosts_list",
                      category: "hosts",
                      description: "List hosts",
                    },
                  ],
                  resources: [
                    {
                      name: "hosts",
                      uri: "octact://hosts",
                      description: "Host directory",
                    },
                  ],
                  prompts: [],
                  skills: [
                    {
                      name: "octact-setup",
                      description: "Setup guide",
                      content: "# Setup",
                    },
                  ],
                },
              });
              return;
            case "setup_apply":
            case "setup_remove": {
              const install = op === "setup_apply";
              const c = clients.find((x) => x.id === m.args.agent);
              if (c) {
                c.mcp_installed = install;
                c.skills_installed = install;
              }
              send({
                result: {
                  results: [
                    {
                      id: m.args.agent,
                      agent: m.args.agent,
                      installed: install,
                      backup_path: "",
                      skills_written: install ? 5 : 0,
                      error: "",
                    },
                  ],
                },
              });
              return;
            }
            case "mcp":
              send({
                result: {
                  jsonrpc: "2.0",
                  id: 1,
                  result: {
                    isError: false,
                    content: [{ type: "text", text: JSON.stringify(hosts) }],
                  },
                },
              });
              return;
            case "audit_query": {
              auditCounter++;
              const rows = [
                {
                  id: "evt-" + auditCounter,
                  ts: new Date(Date.now() - 10000).toISOString(),
                  direction: "outbound",
                  source: "mcp",
                  host: "a".repeat(64),
                  action: m.args.only_failures ? "log_tail" : "exec",
                  summary: m.args.only_failures
                    ? "Tail failed"
                    : "Run command #" + auditCounter,
                  duration_ms: 35,
                  status: m.args.only_failures ? "error" : "ok",
                  error_code: m.args.only_failures ? "ERR_TIMEOUT" : "",
                },
              ];
              send({ result: rows });
              return;
            }
            case "audit_export":
              send({ result: { path: "/mock/audit." + m.args.format } });
              return;
            default:
              send({ error: { code: "ERR_UNKNOWN" } });
          }
        };
        if (queued?.hold) window.held[queued.hold] = respond;
        else setTimeout(respond, queued?.delay ?? 0);
      },
    };
    window.chrome = { webview: runtime };
  });

  await page.goto(address, { timeout: 30000 });
  await page.getByText("本机服务运行中").waitFor();
  await page.getByText("Node-Alpha").waitFor();

  // Keep the bridge pending until screenshots and real RAF samples finish.
  // Screenshot time varies under CI load and must not race the simulated reply.
  async function hold(op, ...keys) {
    await page.evaluate(
      ({ op, keys }) => {
        window.nextResponses[op] = keys.map((key) => ({ hold: key }));
      },
      { op, keys: keys.length ? keys : [op] },
    );
  }
  async function release(key) {
    await page.waitForFunction((k) => !!window.held[k], key);
    await page.evaluate((k) => {
      window.held[k]();
      delete window.held[k];
    }, key);
    // Let the channel's window.postMessage and React commit before asserting.
    await page.evaluate(
      () =>
        new Promise((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(() => resolve())),
        ),
    );
  }

  // 1. Copy button zero-jitter + slow spinner + rapid double-click dedup
  await hold("connection_code");
  const copyBtn = page.locator(".hero button.primary");
  const resetBtn = page.getByRole("button", {
    name: "重置连接密钥",
    exact: true,
  });
  await page
    .getByRole("button", { name: "复制本机连接码", exact: true })
    .waitFor();
  const beforeResetX = (await resetBtn.boundingBox()).x;
  const beforeCopyW = (await copyBtn.boundingBox()).width;
  await page.evaluate(() => {
    const btns = Array.from(document.querySelectorAll("button"));
    const target = btns.find((b) => b.textContent?.includes("复制本机连接码"));
    target.click();
    target.click();
  });
  await page.locator(".hero .oct-spinner").waitFor();
  const duringResetX = (await resetBtn.boundingBox()).x;
  const duringCopyW = (await copyBtn.boundingBox()).width;
  assert.ok(
    Math.abs(duringResetX - beforeResetX) < 0.5,
    `neighbor shifted during copying: ${beforeResetX} -> ${duringResetX}`,
  );
  assert.ok(
    Math.abs(duringCopyW - beforeCopyW) < 0.5,
    `copy button width shifted: ${beforeCopyW} -> ${duringCopyW}`,
  );
  await measureAnimation(page, ".hero .oct-spinner", "hosts-copy-code");
  await release("connection_code");
  await page.getByText("已复制").waitFor();
  const copiedResetX = (await resetBtn.boundingBox()).x;
  assert.ok(
    Math.abs(copiedResetX - beforeResetX) < 0.5,
    `neighbor shifted in copied state: ${beforeResetX} -> ${copiedResetX}`,
  );
  assert.equal(
    await page.evaluate(
      () => window.events.filter((e) => e.op === "connection_code").length,
    ),
    1,
    "double-click sent duplicate connection_code",
  );
  summary.passed.push("hosts-copy-zero-jitter-and-dedup");

  // 2. Keyboard modal open + Escape focus restoration
  const addTrigger = page.getByRole("button", {
    name: "添加主机",
    exact: true,
  });
  await addTrigger.focus();
  await page.keyboard.press("Enter");
  await page.locator("dialog[open]").waitFor();
  await page.keyboard.press("Escape");
  await page.locator("dialog[open]").waitFor({ state: "detached" });
  const focusRestored = await addTrigger.evaluate(
    (el) => document.activeElement === el,
  );
  assert.equal(focusRestored, true, "Modal Escape did not restore focus");
  summary.passed.push("modal-keyboard-focus-restoration");

  // 3. Slow manual host add: time-series shots, live spinner rotation, dedup,
  // timeout release without auto-retry, close/reopen recovery
  await capture(page, "ts-01-hosts-zh-dark-idle");
  await addTrigger.click();
  await page.getByRole("button", { name: "手动地址", exact: true }).click();
  await page.locator('input[name="addr"]').fill("192.0.2.50:7680");
  await page.locator('input[name="token"]').fill("MockTokenValueForTest0000");
  await page.locator('input[name="alias"]').fill("Node-Beta");
  await page.evaluate(() => {
    window.nextResponses.hosts_add = [
      { hold: "hosts_add", fail: "ERR_TIMEOUT" },
    ];
  });
  await page.evaluate(() => {
    const submit = document.querySelector("dialog[open] button.primary");
    submit.click();
    submit.click();
  });
  await page.getByText("正在连接并验证主机…").waitFor();
  await capture(page, "ts-02-hosts-zh-dark-waiting-t1");
  await measureAnimation(
    page,
    "dialog[open] button.primary .oct-spinner",
    "hosts-add-manual",
  );
  await capture(page, "ts-03-hosts-zh-dark-waiting-t2");
  await release("hosts_add");
  await page.getByText("请求超时，请刷新确认结果 · ERR_TIMEOUT").waitFor();
  await capture(page, "ts-04-hosts-zh-dark-error");
  assert.equal(
    await page.evaluate(
      () => window.events.filter((e) => e.op === "hosts_add").length,
    ),
    1,
    "rapid click or timeout auto-retried hosts_add",
  );
  assert.equal(
    await page.locator("dialog[open] button.primary").isEnabled(),
    true,
    "submit button remained locked after ERR_TIMEOUT",
  );
  await page.keyboard.press("Escape");
  await page.locator("dialog[open]").waitFor({ state: "detached" });
  await addTrigger.click();
  assert.equal(
    await page.locator("dialog[open] [role='alert']").count(),
    0,
    "reopened add dialog kept stale error",
  );
  await page.keyboard.press("Escape");
  summary.passed.push("hosts-add-slow-timeout-dedup-reopen");

  // 4. Hosts refresh slow spin, manual click dedup, post-delete forced refresh
  // (never suppressed by manual click deduplication), and stale snapshot anti-resurrection
  await hold("hosts_list");
  const beforeManualRefresh = await page.evaluate(
    () => window.events.filter((e) => e.op === "hosts_list").length,
  );
  await page.evaluate(() => {
    const btn = document.querySelector('header button[title="刷新探测"]');
    btn.click();
    btn.click();
  });
  await page
    .locator('header button[title="刷新探测"][aria-busy="true"]')
    .waitFor();
  await page
    .locator('header button[title="刷新探测"][data-loading="true"]')
    .waitFor();
  await measureAnimation(
    page,
    'header button[title="刷新探测"] svg',
    "hosts-toolbar-refresh",
  );
  assert.equal(
    await addTrigger.isEnabled(),
    true,
    "hosts refresh locked Add Host button",
  );
  await release("hosts_list");
  await page
    .locator('header button[title="刷新探测"]:not([aria-busy="true"])')
    .waitFor();
  assert.equal(
    (await page.evaluate(
      () => window.events.filter((e) => e.op === "hosts_list").length,
    )) - beforeManualRefresh,
    1,
    "rapid toolbar refresh clicks sent duplicate hosts_list",
  );
  summary.passed.push("hosts-refresh-spin-and-isolation");

  // Hold old snapshots until each mutation and its required refresh settle.
  async function holdProbe() {
    await page.evaluate(() => {
      window.nextResponses.hosts_list = [
        { hold: "old", snapshotAtStart: true },
      ];
    });
    await page.getByTitle("刷新探测").click();
    await page.waitForFunction(() => !!window.held.old);
  }
  await holdProbe();
  await addTrigger.click();
  await page.getByRole("button", { name: "手动地址", exact: true }).click();
  await page.locator('input[name="addr"]').fill("192.0.2.55:7680");
  await page.locator('input[name="token"]').fill("MockTokenValueForTest0000");
  await page.locator('input[name="alias"]').fill("Node-Ephemeral");
  await page.getByRole("button", { name: "添加", exact: true }).click();
  await page.getByRole("button", { name: "主机详情 Node-Ephemeral" }).waitFor();

  await release("old");
  await page.getByRole("button", { name: "主机详情 Node-Ephemeral" }).waitFor();
  const beforeDeleteCycle = await page.evaluate(
    () => window.events.filter((e) => e.op === "hosts_list").length,
  );
  await holdProbe();
  await page.getByRole("button", { name: "主机详情 Node-Ephemeral" }).click();
  await page.getByRole("button", { name: "移除主机", exact: true }).click();
  await page.getByRole("button", { name: "确认删除", exact: true }).click();
  await page.getByText("已删除 Node-Ephemeral").waitFor();
  await page
    .getByRole("button", { name: "主机详情 Node-Ephemeral" })
    .waitFor({ state: "detached" });
  const duringDeleteCycle = await page.evaluate(
    () => window.events.filter((e) => e.op === "hosts_list").length,
  );
  assert.equal(
    duringDeleteCycle - beforeDeleteCycle,
    2,
    "post-delete refresh was suppressed by an older probe",
  );
  await release("old");
  assert.equal(
    await page.getByRole("button", { name: "主机详情 Node-Ephemeral" }).count(),
    0,
    "stale pre-delete hosts_list snapshot resurrected deleted host",
  );
  summary.passed.push("hosts-post-delete-force-refresh-no-resurrection");

  // 4c. CodeField.paste slow clipboard read must NOT overwrite newer user typing,
  // show stale error after typing, or overwrite a submitted draft.
  await addTrigger.click();
  await page.evaluate(() => {
    window.clipboardValue = "octact://connect?stale-clipboard-value";
  });
  await page.getByRole("button", { name: "从剪贴板粘贴", exact: true }).click();
  await page.locator("#code").fill("octact://connect?user-fresh-typing");
  await release("paste");
  assert.equal(
    await page.locator("#code").inputValue(),
    "octact://connect?user-fresh-typing",
    "slow CodeField.paste overwrote newer user typing",
  );
  // Also verify slow failing clipboard read after user types does not display stale hint.
  await page.evaluate(() => {
    window.clipboardFailOnce = true;
  });
  await page.getByRole("button", { name: "从剪贴板粘贴", exact: true }).click();
  await page.locator("#code").fill("octact://connect?user-typed-2");
  await release("paste");
  assert.equal(
    await page
      .locator("dialog[open]")
      .getByText("无法读取剪贴板，请手动粘贴")
      .count(),
    0,
    "stale clipboard read failure rendered hint after user typed",
  );
  await page.keyboard.press("Escape");
  await page.locator("dialog[open]").waitFor({ state: "detached" });

  // Verify slow paste started right before submitting a valid code does NOT overwrite submitted draft.
  const validAlphaCode =
    "octact://connect?v=2&id=" +
    "a".repeat(64) +
    "&name=Node-Alpha&lan=192.0.2.20:7680&tok=" +
    "A".repeat(43);
  await page.getByRole("button", { name: "主机详情 Node-Alpha" }).click();
  await page.getByRole("button", { name: "更新连接码", exact: true }).click();
  await page.locator("#code").fill(validAlphaCode);
  await page.evaluate(() => {
    window.clipboardValue = "octact://connect?late-overwrite";
    window.failOnce.hosts_update = "ERR_UNAVAILABLE";
  });
  await page.getByRole("button", { name: "从剪贴板粘贴", exact: true }).click();
  await page.getByRole("button", { name: "保存更改", exact: true }).click();
  await page.locator("dialog[open] [role='alert']").waitFor();
  await release("paste");
  assert.equal(
    await page.locator("#code").inputValue(),
    validAlphaCode,
    "slow CodeField.paste overwrote already-submitted draft",
  );
  await page.keyboard.press("Escape");
  await page.locator("dialog[open]").waitFor({ state: "detached" });
  summary.passed.push("codefield-slow-paste-preserves-typing-and-submitted");

  // 5. HostDetails Rename slow wait + draft reset on cancel/reopen
  await holdProbe();
  await page.getByRole("button", { name: "主机详情 Node-Alpha" }).click();
  await page.getByRole("button", { name: "修改别名", exact: true }).click();
  await page.locator("dialog[open] input").fill("Abandoned-Draft");
  await page.getByRole("button", { name: "取消", exact: true }).click();
  await page.getByRole("button", { name: "修改别名", exact: true }).click();
  assert.equal(
    await page.locator("dialog[open] input").inputValue(),
    "Node-Alpha",
    "rename input did not reset abandoned draft on reopen",
  );
  await page.locator("dialog[open] input").fill("Node-Alpha-2");
  await hold("hosts_update");
  await page.getByRole("button", { name: "保存更改", exact: true }).click();
  await page.locator("dialog[open] .oct-spinner").waitFor();
  await measureAnimation(page, "dialog[open] .oct-spinner", "host-rename");
  await release("hosts_update");
  await page.locator("dialog[open]").waitFor({ state: "detached" });
  await page.getByText("已更新别名").waitFor();
  await page.getByRole("button", { name: "主机详情 Node-Alpha-2" }).waitFor();
  await release("old");
  await page.getByRole("button", { name: "主机详情 Node-Alpha-2" }).waitFor();
  summary.passed.push("host-rename-wait-and-draft-reset");

  // 6. Connect AI: initial loading panel, batch step progress, concurrency isolation,
  // and stale probe modal suppression on tab switch
  await hold("integration_status");
  await page.getByTitle("连接 AI", { exact: true }).click();
  await page.getByText("正在检测客户端与接入状态…").waitFor();
  await measureAnimation(page, ".oct-panel-loading .oct-spinner", "mcp-init");
  await release("integration_status");
  await page.getByText("Orca").waitFor();
  await page.getByRole("button", { name: "高级配置", exact: true }).click();
  await hold("setup_apply", "firstClient", "secondClient");
  await page.getByRole("button", { name: "批量配置 (2)", exact: true }).click();
  await page.getByText("安装中 1/2 · Orca").waitFor();
  await capture(page, "ts-05-mcp-zh-dark-batch-1of2");
  // While batch setup runs, Advanced configuration and Catalog tabs remain interactive!
  await page.getByRole("button", { name: "MCP JSON", exact: true }).click();
  assert.equal(
    await page
      .getByRole("button", { name: "MCP JSON", exact: true })
      .getAttribute("aria-pressed"),
    "true",
  );
  await release("firstClient");
  await page.getByText("安装中 2/2 · Codex").waitFor();
  await capture(page, "ts-06-mcp-zh-dark-batch-2of2");
  await release("secondClient");
  await page.getByText(/请重载客户端/).waitFor();
  await hold("mcp");
  // Stale probe guard: start probe then switch to Resources & Prompts tab
  await page
    .getByRole("button", { name: "试调 hosts_list", exact: true })
    .click();
  await page.getByText("试调中…").waitFor();
  await page
    .getByRole("button", { name: "Resources & Prompts", exact: true })
    .click();
  await release("mcp");
  assert.equal(
    await page.locator("dialog[open]").count(),
    0,
    "stale MCP probe popped modal after switching tabs",
  );
  summary.passed.push("mcp-init-batch-progress-isolation-and-stale-guard");

  // 7. Audit page: slow refresh dedup, top progress hairline, error retry,
  // independent per-format export while rows stay expandable, stale query guard
  await page.getByTitle("审计日志", { exact: true }).click();
  await page.getByText("Run command #1").waitFor();
  await page.evaluate(() => {
    window.nextResponses.audit_query = [{ hold: "audit_query" }];
    window.nextResponses.audit_export = [{ hold: "audit_export" }];
  });
  // Export JSONL while keeping rows clickable & CSV button independent
  await page.getByRole("button", { name: "导出 JSONL", exact: true }).click();
  await page
    .locator("header button[data-loading='true'] .oct-spinner")
    .waitFor();
  await page.getByText("Run command #1").click();
  await page.getByText("查看原始 JSON").waitFor();
  await capture(page, "ts-08-audit-zh-dark-loading-export");
  await release("audit_export");
  await page.getByText("已保存至 /mock/audit.jsonl").waitFor();
  // Slow refresh + rapid double-click dedup + progress hairline
  const beforeAuditCalls = await page.evaluate(
    () => window.events.filter((e) => e.op === "audit_query").length,
  );
  await page.evaluate(() => {
    const btn = document.querySelector('header button[title="刷新日志"]');
    btn.click();
    btn.click();
  });
  await page.locator(".oct-progress-line").waitFor();
  await measureAnimation(
    page,
    'header button[title="刷新日志"] svg',
    "audit-toolbar-refresh",
  );
  await release("audit_query");
  await page.locator(".oct-progress-line").waitFor({ state: "detached" });
  const afterAuditCalls = await page.evaluate(
    () => window.events.filter((e) => e.op === "audit_query").length,
  );
  assert.equal(
    afterAuditCalls - beforeAuditCalls,
    1,
    "double-click refresh sent duplicate audit_query",
  );
  // Error retry button on audit_query failure
  await page.evaluate(() => {
    window.failOnce.audit_query = "ERR_TIMEOUT";
  });
  await page.getByTitle("刷新日志").click();
  await page.getByText("请求超时，请刷新确认结果 · ERR_TIMEOUT").waitFor();
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await page.locator("tbody tr").first().waitFor();
  summary.passed.push("audit-refresh-dedup-export-isolation-and-retry");

  // 8. Settings page: slow mesh save keeps Language & UpdatePanel unlocked,
  // secret reveal stale-response protection, update cancelling wait state
  await page.getByTitle("设置", { exact: true }).click();
  await page.getByLabel("本机别名").waitFor();
  // Stale secret reveal: click Show Secret, then immediately click Generate Key
  await hold("mesh_credentials");
  await page.getByRole("button", { name: "显示同网密钥", exact: true }).click();
  await page.getByText("读取中…").waitFor();
  await page
    .getByRole("button", { name: "生成新随机密钥", exact: true })
    .click();
  await release("mesh_credentials");
  assert.equal(
    await page
      .locator('.mesh input[autocomplete="new-password"]')
      .getAttribute("type"),
    "password",
    "late mesh_credentials response re-revealed generated secret",
  );

  // Slow mesh save: verifies saving status, live spinner, unlocked Language & UpdatePanel
  await page.getByLabel("本机别名").fill("Workstation-B");
  await hold("settings_update");
  await page.evaluate(() => {
    const save = document.querySelector(".save button.primary");
    save.click();
    save.click();
  });
  await page.getByText("正在保存并应用组网设置…").waitFor();
  await capture(page, "ts-10-settings-zh-dark-saving-mesh");
  await measureAnimation(page, ".save .oct-spinner", "settings-save-mesh");
  // Language & UpdatePanel stay usable while settings save is in flight!
  assert.equal(
    await page
      .getByRole("button", { name: "English", exact: true })
      .isEnabled(),
    true,
    "Language switch locked during settings save",
  );
  assert.equal(
    await page
      .locator("#settings-update")
      .getByRole("button", { name: "检查更新", exact: true })
      .isEnabled(),
    true,
    "UpdatePanel locked during settings save",
  );
  await release("settings_update");
  await page.getByText("设置已同步").waitFor();
  assert.equal(
    await page.evaluate(
      () => window.events.filter((e) => e.op === "settings_update").length,
    ),
    1,
    "double-click sent duplicate settings_update",
  );

  // 8b. Settings save + theme toggle overlap: earlier save succeeds, later theme fails ->
  // must resync via pollSettings and converge to saved alias while preserving theme error.
  const settingsPollsBeforeOverlap = await page.evaluate(
    () => window.events.filter((e) => e.op === "settings").length,
  );
  await page.getByLabel("本机别名").fill("Workstation-Overlap");
  await page.evaluate(() => {
    window.nextResponses.settings_update = [
      { hold: "save" },
      { hold: "theme", fail: "ERR_UNAVAILABLE" },
    ];
  });
  await page.getByRole("button", { name: "保存设置", exact: true }).click();
  await page.getByRole("button", { name: "浅色", exact: true }).click();
  await release("save");
  await release("theme");
  // Wait for both writes + convergence resync poll.
  await page.locator('.content > .banner[role="alert"]').waitFor();
  await page.waitForFunction(
    () => {
      const label = Array.from(document.querySelectorAll("label")).find((el) =>
        el.textContent?.includes("本机别名"),
      );
      const input = label?.querySelector("input");
      return input && !input.disabled && input.value === "Workstation-Overlap";
    },
    null,
    { timeout: 3000 },
  );
  assert.equal(
    await page.locator("html").evaluate((el) => el.classList.contains("light")),
    false,
    "failed theme write unexpectedly flipped theme to light",
  );
  assert.ok(
    (await page.evaluate(
      () => window.events.filter((e) => e.op === "settings").length,
    )) > settingsPollsBeforeOverlap,
    "overlapping earlier-success / later-fail did not trigger pollSettings resync",
  );
  await page
    .locator('.content > .banner[role="alert"]')
    .getByTitle("关闭提示", { exact: true })
    .click();

  // Also verify earlier-success + later-success returning stale alias converges to both.
  await page.getByLabel("本机别名").fill("Workstation-Both");
  await page.evaluate(() => {
    window.nextResponses.settings_update = [
      { hold: "save" },
      { hold: "theme", staleName: "Workstation-Overlap" },
    ];
  });
  await page.getByRole("button", { name: "保存设置", exact: true }).click();
  await page.getByRole("button", { name: "浅色", exact: true }).click();
  await release("save");
  await release("theme");
  await page.locator("html.light").waitFor();
  await page.waitForFunction(
    () => {
      const label = Array.from(document.querySelectorAll("label")).find((el) =>
        el.textContent?.includes("本机别名"),
      );
      const input = label?.querySelector("input");
      return input && !input.disabled && input.value === "Workstation-Both";
    },
    null,
    { timeout: 3000 },
  );
  await page.getByRole("button", { name: "深色", exact: true }).click();
  await page.locator("html:not(.light)").waitFor();

  // 8c. Late pollSettings() failure must NOT overwrite newer successful save or show stale banner.
  await page.evaluate(() => {
    window.nextResponses.settings = [
      { hold: "stalePoll", fail: "ERR_UNAVAILABLE" },
    ];
    window.postMessage("window:tray:on", location.origin);
  });
  await page.waitForFunction(() => !!window.held.stalePoll);
  await page.getByLabel("本机别名").fill("Workstation-Fresh");
  await page.getByRole("button", { name: "保存设置", exact: true }).click();
  await page.getByText("设置已同步").waitFor();
  await release("stalePoll");
  assert.equal(
    await page.locator('.content > .banner[role="alert"]').count(),
    0,
    "late pollSettings failure overwrote newer save with error banner",
  );
  assert.equal(
    await page.getByLabel("本机别名").inputValue(),
    "Workstation-Fresh",
    "late pollSettings failure corrupted saved alias",
  );
  summary.passed.push("settings-overlap-convergence-and-late-poll-guard");

  // UpdatePanel: checking spinner, cancel failure release, stale lower-revision event ignored
  // during cancelling, and async cancel completion.
  const panel = page.locator("#settings-update");
  await panel.getByRole("button", { name: "检查更新", exact: true }).click();
  await panel.getByText("正在检查更新…").waitFor();
  await measureAnimation(
    page,
    "#settings-update .update-status-inline .oct-spinner",
    "update-checking",
  );
  await page.evaluate(() => {
    window.pushUpdate({
      state: "available",
      latest: "v0.5.0",
      asset_name: "Octact-desktop-v0.5.0-windows-amd64-Setup.exe",
      total_bytes: 40 * 1048576,
      sha256: "e".repeat(64),
    });
  });
  await panel.getByRole("button", { name: "下载更新", exact: true }).click();
  await panel.getByText("正在下载 v0.5.0").waitFor();

  // First: cancel RPC fails with ERR_TIMEOUT -> must release cancelling and allow retry.
  await page.evaluate(() => {
    window.failOnce["window:update-cancel"] = "ERR_TIMEOUT";
  });
  await panel.getByRole("button", { name: "取消下载", exact: true }).click();
  await panel.getByText("请求超时，请刷新确认结果 · ERR_TIMEOUT").waitFor();
  assert.equal(
    await panel
      .getByRole("button", { name: "取消下载", exact: true })
      .isEnabled(),
    true,
    "cancel button remained stuck after update_cancel failure",
  );

  // Second: cancel RPC succeeds, inject stale lower-revision event -> cancelling MUST stay active!
  await panel.getByRole("button", { name: "取消下载", exact: true }).click();
  await panel.getByText("取消中…").waitFor();
  await page.evaluate(() => {
    const rev = window.getUpdateRevision();
    window.pushRawUpdate({
      revision: Math.max(0, rev - 2),
      state: "available",
      latest: "v0.5.0",
    });
  });
  await page.waitForTimeout(100);
  assert.equal(
    await panel.getByText("取消中…").count(),
    1,
    "stale lower-revision update event prematurely cleared cancelling state",
  );
  assert.equal(
    await panel
      .locator('button[aria-busy="true"][data-loading="true"]')
      .isDisabled(),
    true,
    "cancel button became re-enabled after stale lower-revision event",
  );
  await capture(page, "ts-12-update-zh-dark-cancelling");
  await release("cancelDone");
  await panel.getByText("已取消下载。").waitFor();
  assert.equal(
    await page.evaluate(
      () => window.events.filter((e) => e.op === "window:update-cancel").length,
    ),
    2,
    "expected exactly 2 update_cancel attempts (1 failed + 1 retry)",
  );
  summary.passed.push("settings-save-isolation-stale-secret-and-update-cancel");

  // 9. Switch to English + Light theme and verify bilingual & light-theme waiting evidence
  await page.getByRole("button", { name: "English", exact: true }).click();
  await page.locator('html[lang="en-US"]').waitFor();
  await page.getByRole("button", { name: "Light", exact: true }).click();
  await page.locator("html.light").waitFor();

  await page.getByLabel("Local alias").fill("Workstation-EN");
  await hold("settings_update");
  await page
    .getByRole("button", { name: "Save settings", exact: true })
    .click();
  await page.getByText("Saving and applying mesh settings…").waitFor();
  await capture(page, "ts-11-settings-en-light-saving-mesh");
  await release("settings_update");
  await page.getByText("All changes saved").waitFor();

  // Light + English MCP probe waiting shot
  await page.getByTitle("Connect AI", { exact: true }).click();
  await page
    .getByRole("button", { name: "Advanced configuration", exact: true })
    .click();
  await page.getByText("MCP Tools · 1").waitFor();
  await hold("mcp");
  await page
    .getByRole("button", { name: "Test hosts_list", exact: true })
    .click();
  await page.getByText("Testing…").waitFor();
  await capture(page, "ts-07-mcp-en-light-probing");
  await release("mcp");
  await page.locator("dialog[open]").waitFor();
  await page.keyboard.press("Escape");

  // Light + English Audit loading/export shot
  await page.getByTitle("Audit", { exact: true }).click();
  await page.locator("tbody tr").first().waitFor();
  await hold("audit_export");
  await page.getByRole("button", { name: "Export CSV", exact: true }).click();
  await page.getByText("Exporting…").waitFor();
  await capture(page, "ts-09-audit-en-light-loading-export");
  await release("audit_export");
  await page.getByText("Saved to /mock/audit.csv").waitFor();
  summary.passed.push("bilingual-en-us-and-light-theme-waiting-states");

  // 10. prefers-reduced-motion: reduce disables spinning while keeping clear busy UI
  await page.emulateMedia({ reducedMotion: "reduce" });
  await page.getByTitle("Switch to dark theme").click();
  await page.locator("html:not(.light)").waitFor();
  await page.getByTitle("Hosts", { exact: true }).click();
  await page.getByRole("button", { name: "Add host", exact: true }).click();
  await page
    .getByRole("button", { name: "Manual address", exact: true })
    .click();
  await page.locator('input[name="addr"]').fill("192.0.2.99:7680");
  await page.locator('input[name="token"]').fill("MockTokenValueForTest0000");
  await hold("hosts_add");
  await page.getByRole("button", { name: "Add", exact: true }).click();
  await page.getByText("Connecting and verifying host…").waitFor();
  const reduced = await page.evaluate(() => {
    const spinner = document.querySelector("dialog[open] .oct-spinner");
    const submit = document.querySelector("dialog[open] button.primary");
    return {
      animName: spinner ? getComputedStyle(spinner).animationName : "",
      ariaBusy: submit?.getAttribute("aria-busy"),
      dataLoading: submit?.getAttribute("data-loading"),
    };
  });
  assert.equal(reduced.animName, "none");
  assert.equal(reduced.ariaBusy, "true");
  assert.equal(reduced.dataLoading, "true");
  await capture(page, "ts-13-reduced-motion-en-dark");
  await release("hosts_add");
  await page.locator("dialog[open]").waitFor({ state: "detached" });
  summary.passed.push("prefers-reduced-motion-static-feedback");

  // 11. Isolated clock check: stalled async cancel never stays stuck forever;
  // reconciliation timer queries read-only update_status and releases cancelling with ERR_TIMEOUT.
  const cancelPage = await browser.newPage({
    viewport: { width: 1280, height: 860 },
  });
  cancelPage.setDefaultTimeout(8000);
  cancelPage.on("pageerror", (e) => failures.push("cancelPage: " + e.message));
  await cancelPage.route("**/*", (route) => {
    if (route.request().url() !== address) return route.abort();
    return route.fulfill({
      contentType: "text/html; charset=utf-8",
      body: html,
    });
  });
  await cancelPage.addInitScript(() => {
    localStorage.setItem("octact.locale", "zh-CN");
    const calls = (window.cancelCalls = []);
    let receive;
    const settings = {
      name: "Workstation-C",
      listen_addr: "192.168.10.5:7680",
      configured_listen: "0.0.0.0:7680",
      easytier_enabled: false,
      easytier_connected: false,
      mesh_ip: "",
      mesh_name: "",
      mesh_secret_set: false,
      relay_peers: [],
      default_relays: [],
      theme: "dark",
      close_behavior: "tray",
      tray_supported: true,
      inbound_peers: [],
      active_sessions: 0,
    };
    const status = {
      revision: 4,
      current: "v0.4.0",
      latest: "v0.5.0",
      state: "downloading",
      asset_name: "Octact-desktop-v0.5.0-windows-amd64-Setup.exe",
      downloaded_bytes: 4 * 1048576,
      total_bytes: 40 * 1048576,
      percent: 10,
      bytes_per_sec: 1048576,
      immutable_unverified: false,
      installer_started: false,
    };
    window.finishDownload = () => {
      status.revision++;
      status.state = "error";
      status.error_code = "ERR_CANCELLED";
      receive({
        data: JSON.stringify({
          v: 1,
          nonce: "n".repeat(43),
          event: "window:update",
          result: status,
        }),
      });
    };
    window.chrome = {
      webview: {
        addEventListener(_, listener) {
          receive = listener;
        },
        postMessage(raw) {
          if (raw[0] === "W") return;
          const m = JSON.parse(raw.slice(1));
          const op = m.url.startsWith("window:")
            ? m.url
            : m.url.split("/").pop();
          calls.push(op);
          const reply = (result) =>
            queueMicrotask(() =>
              receive({
                data: JSON.stringify({
                  v: 1,
                  id: m.id,
                  nonce: m.nonce,
                  result,
                }),
              }),
            );
          if (op === "settings") reply(settings);
          else if (op === "hosts_list") reply([]);
          else if (op === "window:update-status") {
            if (window.stallStatus) return;
            reply(
              window.staleStatus
                ? { ...status, revision: 1, state: "available" }
                : status,
            );
          } else if (op === "window:update-cancel") {
            if (window.holdCancel) {
              window.rejectCancel = () =>
                receive({
                  data: JSON.stringify({
                    v: 1,
                    id: m.id,
                    nonce: m.nonce,
                    error: { code: "ERR_UNAVAILABLE" },
                  }),
                });
              return;
            }
            // The RPC succeeds, but the backend sends no terminal event.
            reply(status);
          }
        },
      },
    };
  });
  await cancelPage.clock.install();
  await cancelPage.goto(address, { timeout: 30000 });
  await cancelPage.getByTitle("设置", { exact: true }).click();
  const cPanel = cancelPage.locator("#settings-update");
  await cPanel.getByText("正在下载 v0.5.0").waitFor();
  await cPanel.getByRole("button", { name: "取消下载", exact: true }).click();
  await cPanel.getByText("取消中…").waitFor();
  await cancelPage.clock.runFor(10500);
  await cPanel.getByText("请求超时，请刷新确认结果 · ERR_TIMEOUT").waitFor();
  assert.equal(
    await cPanel
      .getByRole("button", { name: "取消下载", exact: true })
      .isEnabled(),
    true,
    "stalled cancel did not release cancelling button after reconciliation timeout",
  );
  const cancelOps = await cancelPage.evaluate(() => window.cancelCalls);
  assert.equal(
    cancelOps.filter((x) => x === "window:update-cancel").length,
    1,
    "stalled cancel timeout must not blindly replay update-cancel",
  );
  assert.ok(
    cancelOps.filter((x) => x === "window:update-status").length >= 2,
    "stalled cancel timeout did not reconcile via read-only update-status",
  );
  const cancelButton = cPanel.getByRole("button", {
    name: "取消下载",
    exact: true,
  });
  const timeout = cPanel.getByText("请求超时，请刷新确认结果 · ERR_TIMEOUT");
  for (const scenario of ["staleStatus", "stallStatus", "holdCancel"]) {
    await cancelPage.evaluate((flag) => {
      window.staleStatus = window.stallStatus = window.holdCancel = false;
      window[flag] = true;
    }, scenario);
    await cancelButton.click();
    await cPanel.getByText("取消中…").waitFor();
    await cancelPage.clock.runFor(10500);
    await timeout.waitFor();
    assert.ok(
      await cancelButton.isEnabled(),
      scenario + " left cancellation locked",
    );
    await cPanel.getByText("正在下载 v0.5.0").waitFor();
  }
  // A previous request fails after an explicit retry. The accepted terminal
  // event then wins over the retry's own delayed failure.
  await cancelPage.evaluate(() => {
    window.rejectOld = window.rejectCancel;
  });
  await cancelButton.click();
  await cPanel.getByText("取消中…").waitFor();
  await cancelPage.evaluate(() => window.rejectOld());
  await cancelPage.clock.runFor(100);
  assert.equal(await cPanel.getByText("取消中…").count(), 1);
  await cancelPage.evaluate(() => window.finishDownload());
  await cPanel.getByText("已取消下载。").waitFor();
  await cancelPage.evaluate(() => window.rejectCancel());
  await cancelPage.clock.runFor(11000);
  assert.equal(await cPanel.locator('[role="alert"]').count(), 0);
  assert.equal(await cPanel.getByText("取消中…").count(), 0);
  assert.ok(
    await cPanel.getByRole("button", { name: "重试", exact: true }).isEnabled(),
  );
  const allCalls = await cancelPage.evaluate(() => window.cancelCalls);
  assert.equal(allCalls.filter((x) => x === "window:update-cancel").length, 5);
  assert.equal(allCalls.filter((x) => x === "window:update-status").length, 5);
  await cancelPage.close();
  summary.passed.push("updater-stalled-cancel-reconciles-without-blind-replay");

  await verifyFeedbackBoundaries({ page, address, hold, release, capture });
  assert.deepEqual(failures, [], "unexpected console/page/network errors");
  console.log(JSON.stringify(summary, null, 2));
  console.log("PASS feedback-regression");
} finally {
  await browser.close();
}
