// Exercise both native bindings without touching the user's clipboard or clients.
import { join } from "node:path";
import { readFileSync } from "node:fs";
import { chromium } from "playwright-core";
import assert from "node:assert/strict";
import { verifyHostCardsNative } from "./host-card-workbench.mjs";
const address = "https://octact.invalid/index.html";
const html = readFileSync("dist/workbench.html", "utf8")
  .replaceAll("OCTACT_DOCUMENT_TOKEN", "n".repeat(43))
  .replace(
    "OCTACT_RUNTIME_CONFIG",
    JSON.stringify({ addr: "127.0.0.1:23456", token: "t".repeat(43) }),
  );
assert.doesNotMatch(html, /演示模式|Studio-PC|DEMO-|macOS|急停|策略|darwin/i);
const browser = await chromium.launch({
  channel: "chrome",
  executablePath: process.env.CHROME_PATH,
  args: ["--disable-background-networking", "--disable-sync"],
});
try {
  for (const shell of ["linux", "windows"]) {
    const page = await browser.newPage({
      viewport: { width: 960, height: 640 },
    });
    const failures = [];
    page.setDefaultTimeout(4000);
    page.on("pageerror", (e) => failures.push(e.message));
    page.on("console", (e) => {
      if (e.type() === "error") failures.push(e.text());
    });
    await page.route("**/*", (r) => {
      if (r.request().url() !== address) {
        failures.push("external request");
        return r.abort();
      }
      return r.fulfill({ contentType: "text/html; charset=utf-8", body: html });
    });
    await page.addInitScript((shell) => {
      if (!localStorage.getItem("octact.locale"))
        localStorage.setItem("octact.locale", "zh-CN");
      const events = (window.events = []);
      if (shell === "windows")
        Object.defineProperty(navigator, "clipboard", {
          value: {
            writeText: async (value) => {
              events.push(["clipboard_write", value]);
            },
          },
        });
      const failOnce = (window.failOnce = {});
      let receive;
      let legacy = true;
      const settings = {
        name: "Design-PC",
        listen_addr: "127.0.0.1:7680",
        configured_listen: "0.0.0.0:7680",
        easytier_enabled: true,
        easytier_connected: true,
        mesh_ip: "10.79.67.2",
        mesh_name: "studio",
        mesh_secret_set: true,
        relay_peers: ["tcp://relay.example:11010"],
        default_relays: ["tcp://relay.example:11010"],
        theme: "dark",
        close_behavior: "tray",
        tray_supported: true,
      };
      window.setTray = (supported) => {
        settings.tray_supported = supported;
        window.postMessage(
          supported ? "window:tray:on" : "window:tray:off",
          location.origin,
        );
      };
      let update = {
        revision: 0,
        current: "v0.3.0",
        state: "idle",
        immutable_unverified: false,
        installer_started: false,
        downloaded_bytes: 0,
        total_bytes: 0,
        percent: 0,
        bytes_per_sec: 0,
      };
      window.sendUpdate = (patch, nonce = "n".repeat(43)) => {
        update = { ...update, ...patch, revision: update.revision + 1 };
        window.postMessage(
          JSON.stringify({
            v: 1,
            nonce,
            event: "window:update",
            result: update,
          }),
          location.origin,
        );
      };
      const runtime = {
        addEventListener(_, listener) {
          receive = listener;
        },
        postMessage(raw) {
          const m = JSON.parse(raw.slice(1));
          if (m.nonce !== "n".repeat(43)) throw Error("nonce");
          if (raw[0] === "W") {
            events.push(m.action);
            return;
          }
          if (m.url === "window:preferences-status") {
            if (
              raw[0] !== "A" ||
              m.authorization !== "Bearer " + "t".repeat(43) ||
              Object.keys(m.args).length
            )
              throw Error("preferences auth");
            const data = JSON.stringify({
              v: 1,
              id: m.id,
              nonce: m.nonce,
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
            if (shell === "windows") receive({ data });
            else window.postMessage(data, location.origin);
            return;
          }
          if (shell === "linux" && m.url === "window:clipboard") {
            if (
              raw[0] !== "A" ||
              m.authorization !== "Bearer " + "t".repeat(43) ||
              ![
                "[]",
                "Connect Octact · hosts_list",
                "接入 Octact · hosts_list",
                "sudo apt install ./Octact-desktop-v0.4.0-linux-amd64.deb",
              ].includes(m.args.text)
            )
              throw Error("clipboard");
            events.push(["clipboard_write", m.args.text]);
            window.postMessage(
              JSON.stringify({
                v: 1,
                id: m.id,
                nonce: m.nonce,
                result: { ok: true },
              }),
              location.origin,
            );
            return;
          }
          if (
            [
              "window:update-status",
              "window:update-check",
              "window:update-download",
              "window:update-cancel",
              "window:update-install",
              "window:update-open-dir",
              "window:open-release",
            ].includes(m.url)
          ) {
            if (
              raw[0] !== "A" ||
              m.authorization !== "Bearer " + "t".repeat(43) ||
              (m.url === "window:update-install"
                ? Object.keys(m.args).join() !== "peers" ||
                  !Array.isArray(m.args.peers) ||
                  !m.args.peers.every((peer) =>
                    /^[a-f0-9]{64}@\d{4}-/.test(peer),
                  )
                : Object.keys(m.args).length !== 0)
            )
              throw Error("update auth");
            events.push([m.url, m.args]);
            if (failOnce[m.url]) {
              const code = failOnce[m.url];
              delete failOnce[m.url];
              const data = JSON.stringify({
                v: 1,
                id: m.id,
                nonce: m.nonce,
                error: { code },
              });
              if (shell === "windows") receive({ data });
              else window.postMessage(data, location.origin);
              return;
            }
            if (m.url === "window:update-check")
              window.sendUpdate({ state: "checking" });
            if (m.url === "window:update-download")
              window.sendUpdate({ state: "downloading" });
            if (m.url === "window:update-cancel")
              window.sendUpdate(
                update.state === "waiting"
                  ? { state: "ready" }
                  : {
                      state: "error",
                      error_code: "ERR_CANCELLED",
                    },
              );
            if (m.url === "window:update-install")
              window.sendUpdate({ state: "waiting" });
            const data = JSON.stringify({
              v: 1,
              id: m.id,
              nonce: m.nonce,
              result: update,
            });
            if (shell === "windows") receive({ data });
            else window.postMessage(data, location.origin);
            return;
          }
          if (
            raw[0] !== "A" ||
            m.authorization !== "Bearer " + "t".repeat(43) ||
            !m.url.startsWith("http://127.0.0.1:23456/v2/")
          )
            throw Error("invalid request");
          const op = m.url.split("/").pop();
          events.push([op, m.args]);
          if (failOnce[op]) {
            const code = failOnce[op];
            delete failOnce[op];
            const data = JSON.stringify({
              v: 1,
              id: m.id,
              nonce: m.nonce,
              error: { code },
            });
            if (shell === "windows") receive({ data });
            else window.postMessage(data, location.origin);
            return;
          }
          if (op === "settings_update") {
            Object.assign(settings, m.args);
            if (m.args.listen_addr)
              settings.configured_listen = m.args.listen_addr;
          }
          const results = {
            hosts_list: [
              {
                node_id: "a".repeat(64),
                alias: settings.name,
                online: true,
                connection: "local",
                latency_ms: 0,
                status: {
                  name: settings.name,
                  os: shell,
                  arch: "amd64",
                  version: "v0.3.0",
                },
              },
            ],
            audit_query: [
              {
                id: "evt-1",
                ts: new Date(Date.now() - 60000).toISOString(),
                direction: "outbound",
                source: "mcp",
                host: "a".repeat(64),
                action: "exec",
                summary: "build release",
                duration_ms: 42,
                status: "ok",
                error_code: "",
              },
            ],
            audit_export: { path: "/example/octact-audit." + m.args.format },
            mcp: {
              jsonrpc: "2.0",
              id: 1,
              result: {
                isError: false,
                content: [{ type: "text", text: "[]" }],
              },
            },
            settings,
            settings_update: { ...settings, ...m.args },
            integration_status: legacy
              ? { mcp_tools: ["hosts_list", "shutdown", "reset_token"] }
              : {
                  clients: [
                    {
                      id: "orca",
                      name: "Orca",
                      config_path: "/demo/mcp.json",
                      skills_dir: "/demo/skills",
                      detected: true,
                      mcp_installed: false,
                      skills_installed: false,
                    },
                  ],
                  tools: [{ name: "hosts_list" }],
                  mcp_command: ["bin", "mcp"],
                  ai_install_prompt:
                    m.args.locale === "en-US"
                      ? "Connect Octact · hosts_list"
                      : "接入 Octact · hosts_list",
                },
            setup_apply: {
              results: [
                {
                  id: "orca",
                  backup_path: "",
                  skills_written: 0,
                  agent: "orca",
                  installed: false,
                  error: "ERR_CONFIG_WRITE",
                },
              ],
            },
          };
          if (op === "integration_status") legacy = false;
          if (!(op in results)) throw Error("bad operation");
          const data = JSON.stringify({
            v: 1,
            id: m.id,
            nonce: m.nonce,
            result: results[op],
          });
          const deliver = () => {
            if (shell === "windows") receive({ data });
            else window.postMessage(data, location.origin);
          };
          if (op === "integration_status" && window.holdIntegration) {
            window.releaseIntegration = deliver;
            window.holdIntegration = false;
          } else deliver();
        },
      };
      if (shell === "windows") window.chrome.webview = runtime;
      else window.octactFrame = runtime;
    }, shell);
    await page.goto(address, { timeout: 30000 });
    await page.getByText("本机服务运行中").waitFor();
    const lastLocale = () =>
      page.evaluate(() =>
        window.events
          .filter((e) => typeof e === "string" && e.startsWith("locale:"))
          .at(-1),
      );
    assert.equal(await lastLocale(), "locale:zh-CN");
    await page.getByText("暂无设备连入").waitFor();
    const push = async (nonce, count) =>
      page.evaluate(
        ({ nonce, count }) => {
          const peers = ["Build-01", ""].slice(0, count).map((alias, i) => ({
            peer_id: (i ? "8ac310f2" : "ae19bc22").repeat(8),
            alias,
            transport: i ? "easytier-relay" : "quic",
            remote_addr: i ? "10.79.67.4" : "192.0.2.22",
            connected_at: new Date(Date.now() - 184000).toISOString(),
            last_active_at: new Date().toISOString(),
            last_action: i ? "gui_capture" : "fs_transfer",
            active_conns: 1,
            active_tunnels: i,
            active_transfers: 1 - i,
          }));
          window.postMessage(
            JSON.stringify({
              v: 1,
              nonce,
              event: "window:inbound",
              result: { inbound_peers: peers, active_sessions: count },
            }),
            location.origin,
          );
        },
        { nonce, count },
      );
    await push("x".repeat(43), 1);
    await page.evaluate(() => new Promise(requestAnimationFrame));
    assert.equal(await page.locator(".inbound-peer").count(), 0);
    await push("n".repeat(43), 2);
    await page.getByText("已被 2 台设备连接").waitFor();
    const badge = page.locator(".nav-inbound");
    await badge.waitFor();
    assert.equal(await badge.getAttribute("aria-label"), "已被 2 台设备连接");
    await page.setViewportSize({ width: 1280, height: 900 });
    assert.match(await badge.innerText(), /被连接\s*2/);
    const frame = async (value) =>
      page.evaluate(
        (value) => window.postMessage("window:" + value, location.origin),
        value,
      );
    const rounded = shell === "windows" ? "css" : "gtk";
    await frame("rounded:" + rounded);
    await frame("normal");
    await page
      .locator(`html[data-rounded="${rounded}"][data-maximized="false"]`)
      .waitFor();
    const radius = () =>
      page
        .locator("#root")
        .evaluate((el) => getComputedStyle(el).borderTopLeftRadius);
    assert.equal(await radius(), shell === "windows" ? "8px" : "11px");
    await frame("maximized");
    await page.getByTitle("还原").waitFor();
    assert.equal(await radius(), "0px");
    await frame("normal");
    await page.getByTitle("最大化").waitFor();
    assert.notEqual(await radius(), "0px");
    await frame("rounded:none");
    await page.locator('html[data-rounded="none"]').waitFor();
    assert.equal(await radius(), "0px");
    if (shell === "windows") await frame("rounded:css");
    for (const label of [
      "Build-01",
      "8ac310f2",
      "QUIC 直连",
      "EasyTier 中继",
      "文件传输",
      "截取屏幕",
      "传输 1",
      "隧道 1",
      "192.0.2.22",
    ])
      await page.locator(".inbound-peer").getByText(label).waitFor();
    async function compact(theme) {
      await page.setViewportSize({ width: 720, height: 480 });
      assert.equal(
        await page
          .locator(".scroll")
          .evaluate((el) => el.scrollWidth <= el.clientWidth),
        true,
      );
      assert.equal(
        await page.locator("aside").evaluate((el) => {
          const badge = el.querySelector(".nav-inbound");
          const rect = badge.getBoundingClientRect(),
            button = badge.closest("button").getBoundingClientRect();
          return (
            badge.innerText.trim() === "2" &&
            badge.scrollWidth <= badge.clientWidth &&
            rect.left >= button.left &&
            rect.right <= button.right &&
            rect.bottom <= button.bottom &&
            Math.abs(rect.x + rect.width / 2 - (button.x + button.width / 2)) <
              1 &&
            rect.right <= el.getBoundingClientRect().right
          );
        }),
        true,
      );
      if (shell === "windows" && process.env.OCTACT_EVIDENCE)
        await page.screenshot({
          path: join(process.env.OCTACT_EVIDENCE, "compact-" + theme + ".png"),
          animations: "disabled",
        });
      await page.setViewportSize({ width: 960, height: 640 });
    }
    await compact("dark");
    await page.getByText("查看入站日志").first().click();
    await page.waitForFunction(() =>
      window.events.some(
        ([op, args]) => op === "audit_query" && args.direction === "inbound",
      ),
    );
    assert.equal(await page.getByLabel("方向").inputValue(), "inbound");
    await page.getByText("build release").click();
    await page.getByText("查看原始 JSON").waitFor();
    await page.getByRole("button", { name: "导出 JSONL", exact: true }).click();
    await page.getByText("已保存至 /example/octact-audit.jsonl").waitFor();
    const auditBefore = await page.evaluate(() => {
      const queries = window.events.filter(
        (e) => Array.isArray(e) && e[0] === "audit_query",
      );
      const last = queries.at(-1)[1];
      return { count: queries.length, since: last.since, until: last.until };
    });
    await page.evaluate(() => {
      localStorage.setItem("octact.locale", "en-US");
      window.dispatchEvent(
        new StorageEvent("storage", {
          key: "octact.locale",
          newValue: "en-US",
        }),
      );
    });
    await page.locator('html[lang="en-US"]').waitFor();
    await page.getByText("View raw JSON").waitFor();
    await page.getByText("Saved to /example/octact-audit.jsonl").waitFor();
    assert.equal(await page.locator(".audit-detail").count(), 1);
    assert.equal(
      await page.evaluate(
        () =>
          window.events.filter(
            (e) => Array.isArray(e) && e[0] === "audit_query",
          ).length,
      ),
      auditBefore.count,
    );
    await page.getByRole("button", { name: "Export CSV", exact: true }).click();
    await page.waitForFunction(
      () =>
        window.events.filter((e) => Array.isArray(e) && e[0] === "audit_export")
          .length >= 2,
    );
    const exportedBounds = await page.evaluate(() => {
      const last = window.events
        .filter((e) => Array.isArray(e) && e[0] === "audit_export")
        .at(-1)[1];
      return { since: last.since, until: last.until };
    });
    assert.deepEqual(exportedBounds, {
      since: auditBefore.since,
      until: auditBefore.until,
    });
    await page.evaluate(() => {
      localStorage.setItem("octact.locale", "zh-CN");
      window.dispatchEvent(
        new StorageEvent("storage", {
          key: "octact.locale",
          newValue: "zh-CN",
        }),
      );
    });
    await page.locator('html[lang="zh-CN"]').waitFor();
    await page.getByText("查看原始 JSON").waitFor();
    await page.getByText("已保存至 /example/octact-audit.jsonl").waitFor();
    await page.getByText("已保存至 /example/octact-audit.csv").waitFor();
    assert.equal(
      await page.evaluate(
        () =>
          window.events.filter(
            (e) => Array.isArray(e) && e[0] === "audit_query",
          ).length,
      ),
      auditBefore.count,
    );
    await page.getByTitle("主机", { exact: true }).click();
    await page.getByTitle("切换浅色").click();
    await page.getByTitle("切换深色").waitFor();
    await push("n".repeat(43), 2);
    await page.getByText("已被 2 台设备连接").waitFor();
    await compact("light");
    await push("n".repeat(43), 0);
    await page.getByText("暂无设备连入").waitFor();
    assert.equal(await page.locator(".inbound-peer,.nav-inbound").count(), 0);
    await page.getByText("EasyTier 在线").click();
    await page.locator("main #settings-mesh:focus").waitFor();
    await page.waitForFunction(
      () =>
        document.querySelector("#settings-mesh").getBoundingClientRect().top <
        100,
    );
    assert.equal(await page.locator("dialog[open]").count(), 0);
    await page.locator('footer [aria-current="page"][title="设置"]').waitFor();
    await page.getByTitle("主机", { exact: true }).click();
    await page.getByTitle("设置").click();
    assert.equal(await page.locator("main .prefs section.panel").count(), 4);
    await page.locator("#settings-about").getByText("关于 Octact").waitFor();
    const save = page.getByText("保存设置");
    assert.ok(await save.isDisabled());
    await page.getByRole("button", { name: "English", exact: true }).click();
    await page.locator('html[lang="en-US"]').waitFor();
    assert.equal(await lastLocale(), "locale:en-US");
    assert.equal(await page.title(), "Octact · Settings");
    assert.ok(await page.getByText("Save settings").isDisabled());
    for (const [width, height] of [
      [1280, 900],
      [720, 480],
      [390, 640],
    ]) {
      await page.setViewportSize({ width, height });
      await page.locator(".scroll").evaluate((el) => {
        el.scrollTop = 0;
      });
      assert.ok(
        await page
          .locator(".scroll")
          .evaluate((el) => el.scrollWidth <= el.clientWidth),
      );
    }
    await page.setViewportSize({ width: 960, height: 640 });
    await page.getByRole("button", { name: "简体中文", exact: true }).click();
    await page.locator('html[lang="zh-CN"]').waitFor();
    assert.equal(await page.title(), "Octact · 设置");
    assert.ok(await save.isDisabled());
    for (const theme of ["light", "dark"]) {
      await page
        .getByRole("button", {
          name: theme === "dark" ? "深色" : "浅色",
          exact: true,
        })
        .click();
      await page
        .locator(theme === "dark" ? "html:not(.light)" : "html.light")
        .waitFor();
      assert.ok(await save.isDisabled());
      for (const [size, width, height] of [
        ["wide", 1280, 900],
        ["compact", 720, 480],
        ["phone", 390, 640],
      ]) {
        await page.setViewportSize({ width, height });
        await page.locator(".scroll").evaluate((el) => {
          el.scrollTop = 0;
        });
        assert.ok(
          await page
            .locator(".scroll")
            .evaluate((el) => el.scrollWidth <= el.clientWidth),
        );
        assert.ok(
          await save.evaluate(
            (el) => el.getBoundingClientRect().bottom <= innerHeight,
          ),
        );
        if (size === "compact") {
          assert.ok(
            await page
              .locator(".mesh .compact")
              .evaluate(
                (el) =>
                  el.getBoundingClientRect().bottom <=
                  document.querySelector(".save").getBoundingClientRect().top,
              ),
          );
        }
        if (size === "phone") {
          const widths = await page
            .locator("aside button[title]")
            .evaluateAll((buttons) =>
              buttons.slice(0, 4).map((b) => b.getBoundingClientRect().width),
            );
          assert.equal(widths.length, 4);
          assert.ok(Math.max(...widths) - Math.min(...widths) < 1);
        } else if (shell === "windows" && process.env.OCTACT_EVIDENCE)
          await page.screenshot({
            path: join(
              process.env.OCTACT_EVIDENCE,
              `settings-${size}-${theme}.png`,
            ),
            animations: "disabled",
          });
      }
    }
    await page.setViewportSize({ width: 960, height: 640 });
    const tray = page.getByRole("button", { name: "最小化到系统托盘" });
    const exit = page.getByRole("button", { name: "直接退出 Octact" });
    assert.equal(await tray.getAttribute("aria-pressed"), "true");
    await exit.click();
    assert.ok(await save.isEnabled());
    await save.click();
    await page.getByText("设置已同步").waitFor();
    assert.deepEqual(
      await page.evaluate(
        () => window.events.filter((e) => e[0] === "settings_update").at(-1)[1],
      ),
      { close_behavior: "exit" },
    );
    await tray.click();
    await save.click();
    await page.getByText("设置已同步").waitFor();
    await page.evaluate(() => window.setTray(false));
    await page
      .getByText("当前桌面环境未检测到系统托盘，关闭窗口将直接退出")
      .waitFor();
    assert.ok(await tray.isDisabled());
    assert.ok(await save.isDisabled());
    if (shell === "linux" && process.env.OCTACT_EVIDENCE) {
      await page.setViewportSize({ width: 1280, height: 940 });
      await page.locator(".scroll").evaluate((el) => {
        el.scrollTop = 0;
      });
      await page.screenshot({
        path: join(process.env.OCTACT_EVIDENCE, "settings-no-tray.png"),
        animations: "disabled",
      });
    }
    await page.evaluate(() => window.setTray(true));
    await page
      .locator('button[aria-pressed="true"]')
      .filter({ hasText: "最小化到系统托盘" })
      .waitFor();
    await page.setViewportSize({ width: 960, height: 640 });
    const alias = page.getByLabel("本机别名");
    await alias.fill("Lab-02");
    assert.ok(await save.isEnabled());
    await page.getByRole("button", { name: "浅色", exact: true }).click();
    await page.locator("html.light").waitFor();
    assert.equal(await alias.inputValue(), "Lab-02");
    assert.deepEqual(
      await page.evaluate(
        () => window.events.filter((e) => e[0] === "settings_update").at(-1)[1],
      ),
      { theme: "light" },
    );
    await save.click();
    await page.getByText("设置已同步").waitFor();
    assert.ok(await save.isDisabled());
    // Config save failure and update action failure must re-translate on locale switch
    // without re-invoking the backend or clearing the unsaved draft.
    await alias.fill("Draft-Keep");
    await page.evaluate(() => {
      window.failOnce.settings_update = "ERR_INVALID_CONFIG";
    });
    await save.click();
    await page.getByText("配置无效或名称重复 · ERR_INVALID_CONFIG").waitFor();
    const saveCalls = await page.evaluate(
      () =>
        window.events.filter(
          (e) => Array.isArray(e) && e[0] === "settings_update",
        ).length,
    );
    await page.getByRole("button", { name: "English", exact: true }).click();
    await page
      .getByText("Invalid configuration or duplicate name · ERR_INVALID_CONFIG")
      .waitFor();
    assert.equal(
      await page.getByLabel("Local alias").inputValue(),
      "Draft-Keep",
    );
    assert.equal(
      await page.evaluate(
        () =>
          window.events.filter(
            (e) => Array.isArray(e) && e[0] === "settings_update",
          ).length,
      ),
      saveCalls,
    );
    await page.evaluate(() => {
      window.failOnce["window:update-check"] = "ERR_UPDATE_PROXY";
    });
    await page
      .locator("#settings-update")
      .getByRole("button", { name: "Check for updates", exact: true })
      .click();
    await page
      .locator("#settings-update")
      .getByText("Cannot reach proxy. Check system proxy or VPN settings.")
      .waitFor();
    const checkCalls = await page.evaluate(
      () =>
        window.events.filter(
          (e) => Array.isArray(e) && e[0] === "window:update-check",
        ).length,
    );
    await page.getByRole("button", { name: "简体中文", exact: true }).click();
    await page
      .locator("#settings-update")
      .getByText("无法连接代理。请检查系统代理或 VPN 设置。")
      .waitFor();
    assert.equal(await alias.inputValue(), "Draft-Keep");
    assert.equal(
      await page.evaluate(
        () =>
          window.events.filter(
            (e) => Array.isArray(e) && e[0] === "window:update-check",
          ).length,
      ),
      checkCalls,
    );
    await page.evaluate(() => {
      window.failOnce["window:update-check"] = "raw backend failure: EIO";
    });
    await page
      .locator("#settings-update")
      .getByRole("button", { name: "检查更新", exact: true })
      .click();
    await page
      .locator("#settings-update")
      .getByText("raw backend failure: EIO")
      .waitFor();
    await page.getByRole("button", { name: "English", exact: true }).click();
    await page
      .locator("#settings-update")
      .getByText("raw backend failure: EIO")
      .waitFor();
    await page.getByRole("button", { name: "简体中文", exact: true }).click();
    await page.getByRole("button", { name: "撤销更改", exact: true }).click();
    const panel = page.locator("#settings-update");
    const send = async (patch) =>
      page.evaluate((p) => window.sendUpdate(p), patch);
    const shot = async (file, light = false) => {
      if (!process.env.OCTACT_EVIDENCE) return;
      const theme = light ? "切换浅色" : "切换深色";
      if (await page.getByTitle(theme).count())
        await page.getByTitle(theme).click();
      await page.locator(light ? "html.light" : "html:not(.light)").waitFor();
      await page.setViewportSize({ width: 1024, height: 680 });
      await panel.evaluate((el) => el.scrollIntoView({ block: "end" }));
      await page.mouse.move(4, 4);
      await page.screenshot({
        path: join(process.env.OCTACT_EVIDENCE, file + ".png"),
        animations: "disabled",
      });
    };
    await page.evaluate(() =>
      window.sendUpdate({ state: "ready" }, "x".repeat(43)),
    );
    await panel.getByRole("button", { name: "检查更新", exact: true }).click();
    await panel.getByText("正在检查更新…").waitFor();
    await send({ state: "up_to_date" });
    await panel.getByText("已是最新版本", { exact: true }).waitFor();
    await panel.getByText("重新检查").click();
    await send({ state: "ahead", latest: "v0.2.0" });
    await panel.getByText(/当前版本高于最新正式版 v0.2.0/).waitFor();
    const asset =
      shell === "windows"
        ? "Octact-desktop-v0.4.0-windows-amd64-Setup.exe"
        : "Octact-desktop-v0.4.0-linux-amd64.deb";
    const available = {
      state: "available",
      latest: "v0.4.0",
      asset_name: asset,
      sha256:
        "7e8f2016c3571ad40ca31bf26bf184790993b9135b10f83029487c16baf5241a",
      total_bytes: 40 * 1048576,
      immutable_unverified: true,
      rate_limit_reset: Math.floor(Date.now() / 1000) + 1800,
      release_notes:
        "改进主机连接状态显示，支持从系统托盘恢复窗口。\n修复切换网络后检查更新失败的问题。",
    };
    await send(available);
    await page.getByTitle("发现新版本").waitFor();
    await panel.getByText(/未能复核发布不可变/).waitFor();
    await panel.getByText("更新日志").click();
    assert.equal(await panel.getByText(/已通过 SHA-256 校验/).count(), 0);
    await panel.getByText("查看发布页").click();
    await page.setViewportSize({ width: 720, height: 480 });
    assert.ok(await panel.evaluate((el) => el.scrollWidth <= el.clientWidth));
    if (shell === "windows") {
      await shot("update-available-ratelimit-light", true);
      await shot("update-available-ratelimit-dark");
    }
    await panel.getByText("下载更新").click();
    await send({
      state: "downloading",
      downloaded_bytes: 16 * 1048576,
      percent: 40,
      bytes_per_sec: 3276800,
    });
    await panel.getByText("40%").waitFor();
    await page.evaluate(() =>
      window.postMessage(
        JSON.stringify({
          v: 1,
          nonce: "n".repeat(43),
          event: "window:update",
          result: {
            revision: 0,
            state: "idle",
            current: "v0.3.0",
            immutable_unverified: false,
            installer_started: false,
            downloaded_bytes: 0,
            total_bytes: 0,
            bytes_per_sec: 0,
            percent: 0,
          },
        }),
        location.origin,
      ),
    );
    await panel.getByText("3.1 MB/s").waitFor();
    if (shell === "windows") await shot("update-downloading-dark");
    await panel.getByText("取消下载").click();
    await panel.getByText(/已取消下载/).waitFor();
    for (const [error_code, message] of [
      ["ERR_LIMIT", "预计重置时间"],
      ["ERR_UPDATE_HASH", "校验失败"],
      ["ERR_UPDATE_DISK", "磁盘空间"],
      ["ERR_UPDATE_PROXY", "无法连接代理"],
    ]) {
      await send({ state: "error", error_code });
      await panel.getByText(message, { exact: false }).waitFor();
    }
    if (shell === "windows") await shot("update-error-dark");
    await panel.getByText("重试").click();
    await send({ ...available, immutable_unverified: false });
    await panel.getByText("下载更新").click();
    const command = "sudo apt install ./" + asset;
    await send({
      state: "ready",
      percent: 100,
      command: shell === "linux" ? command : undefined,
      directory: "/example/updates",
      path: "/example/updates/" + asset,
    });
    await panel.getByText(/安装包已就绪/).waitFor();
    await panel.getByText("打开所在目录").click();
    if (shell === "linux") {
      await shot("update-ready-linux-light", true);
      await panel.getByText("复制安装命令").click();
      await page.waitForFunction(
        (command) =>
          window.events.some(
            ([op, v]) => op === "clipboard_write" && v === command,
          ),
        command,
      );
    } else {
      await push("n".repeat(43), 2);
      await shot("update-ready-win-dark");
      await panel.getByText("立即安装并重启").click();
      const dialog = page.getByRole("dialog");
      await dialog.getByText(/当前有 2 台设备连接本机/).waitFor();
      await dialog.getByText("取消").click();
      assert.ok(
        await page.evaluate(
          () => !window.events.some(([op]) => op === "window:update-install"),
        ),
      );
      await panel.getByText("立即安装并重启").click();
      await dialog.getByText("确认安装并重启").click();
      await panel.getByText(/正在等待任务/).waitFor();
      const peers = await page.evaluate(
        () =>
          window.events.find(([op]) => op === "window:update-install")[1].peers,
      );
      assert.equal(peers.length, 2);
      await panel.getByText("取消等待").click();
      await panel.getByText("立即安装并重启").waitFor();
      await panel.getByText("立即安装并重启").click();
      await dialog.getByText("确认安装并重启").click();
      await panel.getByText(/正在等待任务/).waitFor();
      await page.evaluate(() => window.sendUpdate({ state: "installing" }));
      await panel.getByText(/正在启动安装程序/).waitFor();
      assert.equal(
        await page.evaluate(
          () =>
            window.events.filter(([op]) => op === "window:update-install")
              .length,
        ),
        2,
      );
    }
    await page.setViewportSize({ width: 960, height: 640 });
    await page.getByTitle("连接 AI").click();
    await page.getByText("当前版本未提供客户端检测信息").waitFor();
    await page.getByText("高级配置", { exact: true }).click();
    await page.getByText("MCP Tools · 1").waitFor();
    await page.getByText("试调 hosts_list").click();
    await page.getByRole("dialog").locator("pre").getByText("[]").waitFor();
    if (shell === "linux") {
      await page.getByText("复制 JSON").click();
      await page.getByText("已复制").waitFor();
      const actions = await page.evaluate(() => window.events);
      assert.ok(actions.some((e) => e[0] === "clipboard_write"));
      assert.equal(
        actions
          .filter((e) => typeof e === "string" && e.startsWith("drag:"))
          .at(-1),
        "drag:0:0",
      );
    }
    await page.keyboard.press("Escape");
    await page.getByTitle("重新检测").click();
    await page.getByRole("button", { name: "一键配置", exact: true }).click();
    await page.getByText(/ERR_CONFIG_WRITE/).waitFor();
    await page.getByText("预览", { exact: true }).click();
    const quick = page.getByRole("dialog");
    const switchLocale = (value) =>
      page.evaluate((newValue) => {
        localStorage.setItem("octact.locale", newValue);
        window.dispatchEvent(
          new StorageEvent("storage", { key: "octact.locale", newValue }),
        );
      }, value);
    await quick.getByText("接入 Octact · hosts_list").waitFor();

    for (const [locale, prompt, label] of [
      ["en-US", "Connect Octact · hosts_list", "Copy prompt"],
      ["zh-CN", "接入 Octact · hosts_list", "复制提示词"],
    ]) {
      await switchLocale(locale);
      await quick.getByText(prompt).waitFor();
      assert.equal(await lastLocale(), "locale:" + locale);
      assert.equal(
        await page.locator(".disclosure").last().getAttribute("aria-expanded"),
        "true",
      );
      assert.deepEqual(
        await page.evaluate(
          () =>
            window.events
              .filter((e) => e[0] === "integration_status")
              .at(-1)[1],
        ),
        { locale },
      );
      if (process.env.OCTACT_EVIDENCE)
        await quick.screenshot({
          path: join(
            process.env.OCTACT_EVIDENCE,
            shell + "-" + locale + "-prompt.png",
          ),
        });
      await quick.getByRole("button", { name: label }).click();
      await page.waitForFunction(
        (text) =>
          window.events.some(
            ([op, value]) => op === "clipboard_write" && value === text,
          ),
        prompt,
      );
    }
    // Hold an English response across another switch. Never copy or restore it.
    await page.evaluate(() => {
      window.holdIntegration = true;
    });
    await switchLocale("en-US");
    await page.waitForFunction(() => !!window.releaseIntegration);
    assert.equal(
      await quick.locator("pre").textContent(),
      "Loading install prompt…",
    );
    assert.ok(
      await quick.getByRole("button", { name: "Copy prompt" }).isDisabled(),
    );
    await switchLocale("zh-CN");
    await quick.getByText("接入 Octact · hosts_list").waitFor();
    await page.evaluate(() => window.releaseIntegration());
    await page.evaluate(() => new Promise(requestAnimationFrame));
    assert.equal(
      await quick.locator("pre").textContent(),
      "接入 Octact · hosts_list",
    );
    assert.equal(
      await page.evaluate(
        () => window.events.filter((e) => e[0] === "setup_apply").length,
      ),
      1,
    );
    await page.evaluate(() => {
      window.failOnce.integration_status = "ERR_UNAVAILABLE";
    });
    await switchLocale("en-US");
    await page
      .locator("main [role=alert]")
      .filter({ hasText: /Service unavailable · ERR_UNAVAILABLE/ })
      .waitFor({ state: "attached" });
    assert.ok(
      await quick.getByRole("button", { name: "Copy prompt" }).isDisabled(),
    );
    assert.equal(
      await quick.locator("pre").textContent(),
      "Service unavailable · ERR_UNAVAILABLE",
    );
    await page.keyboard.press("Escape");
    await page.getByTitle("Re-detect").click();
    await page.getByText("Preview", { exact: true }).click();
    await quick.getByText("Connect Octact · hosts_list").waitFor();
    await switchLocale("zh-CN");
    await quick.getByText("接入 Octact · hosts_list").waitFor();
    await page.keyboard.press("Escape");
    await page.getByTitle("最大化").click();
    await page.evaluate(() =>
      window.postMessage("window:maximized", location.origin),
    );
    await page.getByTitle("还原").click();
    await page.getByTitle("关闭窗口").click();
    const events = await page.evaluate(() => window.events);
    assert.deepEqual(events.filter((e) => typeof e === "string").slice(-3), [
      "maximize",
      "restore",
      "close",
    ]);
    assert.ok(events.includes("light"));
    assert.deepEqual(
      events.find((e) => e[0] === "mcp"),
      ["mcp", {}],
    );
    assert.deepEqual(events.find((e) => e[0] === "setup_apply")[1], {
      agent: "orca",
      install_mcp: true,
      install_skills: true,
    });
    assert.ok(
      events
        .filter((e) => e[0] === "settings_update")
        .every((e) => !("mesh_secret" in e[1])),
    );
    assert.deepEqual(failures, []);
    await page.close();
    // Verify update_status init error and top-level hosts_list error re-translate
    // on locale switch without re-issuing bridge calls.
    const initPage = await browser.newPage({
      viewport: { width: 960, height: 640 },
    });
    const initFailures = [];
    initPage.setDefaultTimeout(4000);
    initPage.on("pageerror", (e) => initFailures.push(e.message));
    initPage.on("console", (e) => {
      if (e.type() === "error") initFailures.push(e.text());
    });
    await initPage.route("**/*", (r) => {
      if (r.request().url() !== address) {
        initFailures.push("external request");
        return r.abort();
      }
      return r.fulfill({ contentType: "text/html; charset=utf-8", body: html });
    });
    await initPage.addInitScript((shell) => {
      localStorage.setItem("octact.locale", "zh-CN");
      const events = (window.events = []);
      let receive;
      const settings = {
        name: "Design-PC",
        listen_addr: "127.0.0.1:7680",
        configured_listen: "0.0.0.0:7680",
        easytier_enabled: false,
        easytier_connected: false,
        mesh_name: "studio",
        mesh_secret_set: false,
        relay_peers: [],
        theme: "dark",
        close_behavior: "tray",
        tray_supported: true,
      };
      const runtime = {
        addEventListener(_, listener) {
          receive = listener;
        },
        postMessage(raw) {
          const m = JSON.parse(raw.slice(1));
          if (raw[0] === "W") return;
          events.push(m.url);
          const send = (payload) => {
            const data = JSON.stringify({
              v: 1,
              id: m.id,
              nonce: m.nonce,
              ...payload,
            });
            if (shell === "windows") receive({ data });
            else window.postMessage(data, location.origin);
          };
          if (m.url === "window:update-status") {
            send({ error: { code: "ERR_TIMEOUT" } });
            return;
          }
          if (m.url === "window:preferences-status") {
            send({ error: { code: "ERR_PREFERENCES" } });
            return;
          }
          if (m.url.endsWith("/v2/hosts_list")) {
            send({ error: { code: "ERR_UNAVAILABLE" } });
            return;
          }
          if (m.url.endsWith("/v2/settings")) {
            send({ result: settings });
            return;
          }
          send({ error: { code: "ERR_UNAVAILABLE" } });
        },
      };
      if (shell === "windows") window.chrome.webview = runtime;
      else window.octactFrame = runtime;
    }, shell);
    await initPage.goto(address, { timeout: 30000 });
    await initPage.getByText("服务不可用 · ERR_UNAVAILABLE").waitFor();
    await initPage.getByTitle("设置", { exact: true }).click();
    await initPage
      .locator("#settings-update")
      .getByText("请求超时，请刷新确认结果 · ERR_TIMEOUT")
      .waitFor();
    const initCounts = await initPage.evaluate(() => ({
      updateStatus: window.events.filter((u) => u === "window:update-status")
        .length,
      hostsList: window.events.filter((u) => u.endsWith("/v2/hosts_list"))
        .length,
    }));
    await initPage
      .getByRole("button", { name: "English", exact: true })
      .click();
    await initPage.getByText("Service unavailable · ERR_UNAVAILABLE").waitFor();
    await initPage
      .locator("#settings-update")
      .getByText("Request timed out; refresh to verify · ERR_TIMEOUT")
      .waitFor();
    const afterCounts = await initPage.evaluate(() => ({
      updateStatus: window.events.filter((u) => u === "window:update-status")
        .length,
      hostsList: window.events.filter((u) => u.endsWith("/v2/hosts_list"))
        .length,
    }));
    assert.deepEqual(afterCounts, initCounts);
    assert.deepEqual(initFailures, []);
    await initPage.close();
    await verifyHostCardsNative(
      browser,
      html,
      shell,
      process.env.OCTACT_EVIDENCE
        ? join(process.env.OCTACT_EVIDENCE, "native-cards")
        : "",
    );
    console.log(
      "PASS",
      shell,
      "single-channel workbench, legacy fallback, setup failure, window controls, error & audit i18n regressions",
    );
  }
} finally {
  await browser.close();
}
