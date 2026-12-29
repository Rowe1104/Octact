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
      const events = (window.events = []);
      let receive;
      let legacy = true;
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
              m.args.text !== "[]"
            )
              throw Error("clipboard");
            events.push(["clipboard_write"]);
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
            raw[0] !== "A" ||
            m.authorization !== "Bearer " + "t".repeat(43) ||
            !m.url.startsWith("http://127.0.0.1:23456/v2/")
          )
            throw Error("invalid request");
          const op = m.url.split("/").pop();
          events.push([op, m.args]);
          const settings = {
            name: "Local",
            listen_addr: "127.0.0.1:7680",
            configured_listen: "0.0.0.0:7680",
            easytier_enabled: false,
            easytier_connected: false,
            mesh_name: "dev",
            mesh_secret_set: true,
            relay_peers: null,
            theme: "dark",
          };
          const results = {
            hosts_list: [],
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
    await page.getByText("被连接 2", { exact: true }).waitFor();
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
          return (
            badge.getBoundingClientRect().right <=
            el.getBoundingClientRect().right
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
    await page.getByText("被连接 2", { exact: true }).click();
    await page.getByTitle("切换浅色").click();
    await page.getByTitle("切换深色").waitFor();
    await push("n".repeat(43), 2);
    await page.getByText("已被 2 台设备连接").waitFor();
    await compact("light");
    await push("n".repeat(43), 0);
    await page.getByText("暂无设备连入").waitFor();
    assert.equal(await page.locator(".inbound-peer,.nav-inbound").count(), 0);
    await page.getByTitle("设置").click();
    await page.getByText("保存设置").click();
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
    await page.getByText("一键安装").click();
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
