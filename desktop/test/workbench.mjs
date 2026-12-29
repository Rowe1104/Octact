// Exercise both native bindings without touching the user's clipboard or clients.
import { join } from "node:path";
import { readFileSync } from "node:fs";
import { chromium } from "playwright-core";
import assert from "node:assert/strict";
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
          if (shell === "linux" && m.url === "window:clipboard") {
            if (
              raw[0] !== "A" ||
              m.authorization !== "Bearer " + "t".repeat(43) ||
              ![
                "[]",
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
              Object.keys(m.args).length
            )
              throw Error("update auth");
            events.push([m.url, m.args]);
            if (m.url === "window:update-check")
              window.sendUpdate({ state: "checking" });
            if (m.url === "window:update-download")
              window.sendUpdate({ state: "downloading" });
            if (m.url === "window:update-cancel")
              window.sendUpdate({
                state: "error",
                error_code: "ERR_CANCELLED",
              });
            if (m.url === "window:update-install")
              window.sendUpdate({ state: "installing" });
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
            audit_query: [],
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
          if (shell === "windows") receive({ data });
          else window.postMessage(data, location.origin);
        },
      };
      if (shell === "windows") window.chrome.webview = runtime;
      else window.octactFrame = runtime;
    }, shell);
    await page.goto(address, { timeout: 30000 });
    await page.getByText("本机服务运行中").waitFor();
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
    assert.equal(await page.locator("main .prefs section.panel").count(), 3);
    const save = page.getByText("保存设置");
    assert.ok(await save.isDisabled());
    await page.getByRole("button", { name: "English", exact: true }).click();
    await page.locator('html[lang="en-US"]').waitFor();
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
    await panel.getByText("检查更新").click();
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
      await panel.getByText(/正在启动安装程序/).waitFor();
      assert.equal(
        await page.evaluate(
          () =>
            window.events.filter(([op]) => op === "window:update-install")
              .length,
        ),
        1,
      );
    }
    await page.setViewportSize({ width: 960, height: 640 });
    await page.getByTitle("MCP & Skills").click();
    await page.getByText("当前版本未提供客户端检测信息").waitFor();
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
    await page.getByRole("button", { name: "一键安装", exact: true }).click();
    await page.getByText("ERR_CONFIG_WRITE").waitFor();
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
    console.log(
      "PASS",
      shell,
      "single-channel workbench, legacy fallback, setup failure, window controls",
    );
  }
} finally {
  await browser.close();
}
