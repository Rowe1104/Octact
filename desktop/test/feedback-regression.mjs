// Regression suite for click responsiveness, slow waits, errors, timeouts,
// rapid double-clicks, concurrency isolation, stale-result rejection,
// close/reopen recovery, animation liveness, reduced motion, and dual-theme
// bilingual time-series screenshots.
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import assert from "node:assert/strict";
import { chromium } from "playwright-core";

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
    Object.defineProperty(navigator, "clipboard", {
      value: {
        writeText: async (text) => {
          window.copiedText = text;
        },
        readText: async () => "octact://connect?invalid",
      },
    });
    const events = (window.events = []);
    const delays = (window.delays = {});
    const failOnce = (window.failOnce = {});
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
    let auditCounter = 0;
    const runtime = {
      addEventListener(_, listener) {
        receive = listener;
      },
      postMessage(raw) {
        const m = JSON.parse(raw.slice(1));
        if (raw[0] === "W") return;
        const op = m.url.startsWith("window:") ? m.url : m.url.split("/").pop();
        events.push({ op, args: m.args, at: performance.now() });
        const delay = Number(delays[op] ?? 0);
        const send = (payload) => {
          const data = JSON.stringify({
            v: 1,
            id: m.id,
            nonce: m.nonce,
            ...payload,
          });
          receive({ data });
        };
        setTimeout(() => {
          if (failOnce[op]) {
            const code = failOnce[op];
            delete failOnce[op];
            send({ error: { code } });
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
            setTimeout(() => {
              window.pushUpdate({
                state: "error",
                error_code: "ERR_CANCELLED",
                bytes_per_sec: 0,
              });
            }, 500);
            return;
          }
          if (op === "window:update-open-dir" || op === "window:open-release") {
            send({ result: update });
            return;
          }
          switch (op) {
            case "settings":
              send({ result: { ...settings } });
              return;
            case "settings_update":
              Object.assign(settings, m.args);
              if (m.args.listen_addr)
                settings.configured_listen = m.args.listen_addr;
              send({ result: { ...settings } });
              return;
            case "mesh_credentials":
              send({
                result: {
                  mesh_name: settings.mesh_name,
                  mesh_secret: "redacted-mock-secret-value",
                },
              });
              return;
            case "connection_code":
              send({
                result: { code: "octact://connect?v=2&mock=sanitized" },
              });
              return;
            case "hosts_list":
              send({ result: structuredClone(hosts) });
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
                  clients: structuredClone(clients),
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
        }, delay);
      },
    };
    window.chrome = { webview: runtime };
  });

  await page.goto(address, { timeout: 30000 });
  await page.getByText("本机服务运行中").waitFor();
  await page.getByText("Node-Alpha").waitFor();

  // 1. Copy button zero-jitter + slow spinner + rapid double-click dedup
  await page.evaluate(() => {
    window.delays.connection_code = 1100;
  });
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
  await page.evaluate(() => {
    window.delays.connection_code = 0;
  });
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
    window.delays.hosts_add = 1200;
    window.failOnce.hosts_add = "ERR_TIMEOUT";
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
  await page.evaluate(() => {
    window.delays.hosts_add = 0;
  });
  summary.passed.push("hosts-add-slow-timeout-dedup-reopen");

  // 4. Hosts refresh slow spin + concurrency isolation (Add Host remains clickable)
  await page.evaluate(() => {
    window.delays.hosts_list = 1100;
  });
  await page.getByTitle("刷新探测").click();
  await page
    .locator('header button[title="刷新探测"][aria-busy="true"]')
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
  await page
    .locator('header button[title="刷新探测"]:not([aria-busy="true"])')
    .waitFor();
  await page.evaluate(() => {
    window.delays.hosts_list = 0;
  });
  summary.passed.push("hosts-refresh-spin-and-isolation");

  // 5. HostDetails Rename slow wait + draft reset on cancel/reopen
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
  await page.evaluate(() => {
    window.delays.hosts_update = 1000;
  });
  await page.getByRole("button", { name: "保存更改", exact: true }).click();
  await page.locator("dialog[open] .oct-spinner").waitFor();
  await measureAnimation(page, "dialog[open] .oct-spinner", "host-rename");
  await page.locator("dialog[open]").waitFor({ state: "detached" });
  await page.getByText("已更新别名").waitFor();
  await page.evaluate(() => {
    window.delays.hosts_update = 0;
  });
  summary.passed.push("host-rename-wait-and-draft-reset");

  // 6. MCP & Skills: initial loading panel, batch step progress, concurrency isolation,
  // and stale probe modal suppression on tab switch
  await page.evaluate(() => {
    window.delays.integration_status = 1000;
  });
  await page.getByTitle("MCP & Skills", { exact: true }).click();
  await page.getByText("正在检测客户端与接入状态…").waitFor();
  await measureAnimation(page, ".oct-panel-loading .oct-spinner", "mcp-init");
  await page.getByText("Orca").waitFor();
  await page.evaluate(() => {
    window.delays.integration_status = 0;
    window.delays.setup_apply = 650;
  });
  await page.getByRole("button", { name: "全部一键接入", exact: true }).click();
  await page.getByText("安装中 1/2 · Orca").waitFor();
  await capture(page, "ts-05-mcp-zh-dark-batch-1of2");
  // While batch setup runs, Quick Setup tabs and Catalog tabs remain interactive!
  await page.getByRole("button", { name: "MCP JSON", exact: true }).click();
  assert.equal(
    await page
      .getByRole("button", { name: "MCP JSON", exact: true })
      .getAttribute("aria-pressed"),
    "true",
  );
  await page.getByText("安装中 2/2 · Codex").waitFor();
  await capture(page, "ts-06-mcp-zh-dark-batch-2of2");
  await page.getByText(/请重载客户端/).waitFor();
  await page.evaluate(() => {
    window.delays.setup_apply = 0;
    window.delays.mcp = 700;
  });
  // Stale probe guard: start probe then switch to Resources & Prompts tab
  await page
    .getByRole("button", { name: "试调 hosts_list", exact: true })
    .click();
  await page.getByText("试调中…").waitFor();
  await page
    .getByRole("button", { name: "Resources & Prompts", exact: true })
    .click();
  await page.waitForTimeout(850);
  assert.equal(
    await page.locator("dialog[open]").count(),
    0,
    "stale MCP probe popped modal after switching tabs",
  );
  summary.passed.push("mcp-init-batch-progress-isolation-and-stale-guard");

  // 7. Audit page: slow refresh dedup, top progress hairline, error retry,
  // independent per-format export while rows stay expandable, stale query guard
  await page.evaluate(() => {
    window.delays.audit_query = 0;
  });
  await page.getByTitle("审计日志", { exact: true }).click();
  await page.getByText("Run command #1").waitFor();
  await page.evaluate(() => {
    window.delays.audit_query = 1000;
    window.delays.audit_export = 900;
  });
  // Export JSONL while keeping rows clickable & CSV button independent
  await page.getByRole("button", { name: "导出 JSONL", exact: true }).click();
  await page
    .locator("header button[data-loading='true'] .oct-spinner")
    .waitFor();
  await page.getByText("Run command #1").click();
  await page.getByText("查看原始 JSON").waitFor();
  await capture(page, "ts-08-audit-zh-dark-loading-export");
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
    window.delays.audit_query = 0;
    window.failOnce.audit_query = "ERR_TIMEOUT";
  });
  await page.getByTitle("刷新日志").click();
  await page.getByText("请求超时，请刷新确认结果 · ERR_TIMEOUT").waitFor();
  await page.getByRole("button", { name: "重试", exact: true }).click();
  await page.locator("tbody tr").first().waitFor();
  await page.evaluate(() => {
    window.delays.audit_export = 0;
  });
  summary.passed.push("audit-refresh-dedup-export-isolation-and-retry");

  // 8. Settings page: slow mesh save keeps Language & UpdatePanel unlocked,
  // secret reveal stale-response protection, update cancelling wait state
  await page.getByTitle("设置", { exact: true }).click();
  await page.getByLabel("本机别名").waitFor();
  // Stale secret reveal: click Show Secret (slow 600ms), then immediately click Generate Key
  await page.evaluate(() => {
    window.delays.mesh_credentials = 600;
  });
  await page.getByRole("button", { name: "显示同网密钥", exact: true }).click();
  await page.getByText("读取中…").waitFor();
  await page
    .getByRole("button", { name: "生成新随机密钥", exact: true })
    .click();
  await page.waitForTimeout(750);
  assert.equal(
    await page
      .locator('.mesh input[autocomplete="new-password"]')
      .getAttribute("type"),
    "password",
    "late mesh_credentials response re-revealed generated secret",
  );
  await page.evaluate(() => {
    window.delays.mesh_credentials = 0;
  });

  // Slow mesh save (1200ms): verifies saving status, live spinner, unlocked Language & UpdatePanel
  await page.getByLabel("本机别名").fill("Workstation-B");
  await page.evaluate(() => {
    window.delays.settings_update = 1200;
  });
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
  await page.getByText("设置已同步").waitFor();
  assert.equal(
    await page.evaluate(
      () => window.events.filter((e) => e.op === "settings_update").length,
    ),
    1,
    "double-click sent duplicate settings_update",
  );
  await page.evaluate(() => {
    window.delays.settings_update = 0;
  });

  // UpdatePanel: checking spinner + download cancel stays in "取消中…" until async cancel finishes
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
  await panel.getByRole("button", { name: "取消下载", exact: true }).click();
  await panel.getByText("取消中…").waitFor();
  await capture(page, "ts-12-update-zh-dark-cancelling");
  await panel.getByText("已取消下载。").waitFor();
  assert.equal(
    await page.evaluate(
      () => window.events.filter((e) => e.op === "window:update-cancel").length,
    ),
    1,
    "update_cancel sent more than once",
  );
  summary.passed.push("settings-save-isolation-stale-secret-and-update-cancel");

  // 9. Switch to English + Light theme and verify bilingual & light-theme waiting evidence
  await page.getByRole("button", { name: "English", exact: true }).click();
  await page.locator('html[lang="en-US"]').waitFor();
  await page.getByRole("button", { name: "Light", exact: true }).click();
  await page.locator("html.light").waitFor();

  await page.getByLabel("Local alias").fill("Workstation-EN");
  await page.evaluate(() => {
    window.delays.settings_update = 900;
  });
  await page
    .getByRole("button", { name: "Save settings", exact: true })
    .click();
  await page.getByText("Saving and applying mesh settings…").waitFor();
  await capture(page, "ts-11-settings-en-light-saving-mesh");
  await page.getByText("All changes saved").waitFor();
  await page.evaluate(() => {
    window.delays.settings_update = 0;
  });

  // Light + English MCP probe waiting shot
  await page.getByTitle("MCP & Skills", { exact: true }).click();
  await page.getByText("MCP Tools · 1").waitFor();
  await page.evaluate(() => {
    window.delays.mcp = 900;
  });
  await page
    .getByRole("button", { name: "Test hosts_list", exact: true })
    .click();
  await page.getByText("Testing…").waitFor();
  await capture(page, "ts-07-mcp-en-light-probing");
  await page.locator("dialog[open]").waitFor();
  await page.keyboard.press("Escape");
  await page.evaluate(() => {
    window.delays.mcp = 0;
  });

  // Light + English Audit loading/export shot
  await page.getByTitle("Audit", { exact: true }).click();
  await page.locator("tbody tr").first().waitFor();
  await page.evaluate(() => {
    window.delays.audit_export = 900;
  });
  await page.getByRole("button", { name: "Export CSV", exact: true }).click();
  await page.getByText("Exporting…").waitFor();
  await capture(page, "ts-09-audit-en-light-loading-export");
  await page.getByText("Saved to /mock/audit.csv").waitFor();
  await page.evaluate(() => {
    window.delays.audit_export = 0;
  });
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
  await page.evaluate(() => {
    window.delays.hosts_add = 900;
  });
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
  await page.locator("dialog[open]").waitFor({ state: "detached" });
  summary.passed.push("prefers-reduced-motion-static-feedback");

  assert.deepEqual(failures, [], "unexpected console/page/network errors");
  console.log(JSON.stringify(summary, null, 2));
  console.log("PASS feedback-regression");
} finally {
  await browser.close();
}
