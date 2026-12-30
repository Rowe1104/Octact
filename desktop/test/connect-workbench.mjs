// Render the native document with controlled replies, including a partial write.
// File system behavior is exercised independently in core/internal/setup.
import { verifyTransitions } from "./connect-revision.mjs";
import { chromium } from "playwright-core";
import { readFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";
const origin = "https://octact.invalid/";
const html = readFileSync("dist/workbench.html", "utf8")
  .replaceAll("OCTACT_DOCUMENT_TOKEN", "n".repeat(43))
  .replace(
    "OCTACT_RUNTIME_CONFIG",
    JSON.stringify({ addr: "127.0.0.1:23456", token: "t".repeat(43) }),
  );
const out = process.env.OCTACT_EVIDENCE;
if (out) mkdirSync(join(out, "connect"), { recursive: true });
const browser = await chromium.launch({
  executablePath: process.env.CHROME_PATH,
  channel: "chrome",
  args: ["--disable-background-networking", "--disable-sync"],
});
const failures = [];
try {
  for (const [width, height, scale, locale, theme] of [
    [1194, 659, 1, "zh-CN", "dark"],
    [1194, 659, 1, "zh-CN", "light"],
    [1194, 659, 1, "en-US", "dark"],
    [1194, 659, 1, "en-US", "light"],
    [955, 527, 1.25, "en-US", "light"],
    [796, 480, 1.5, "zh-CN", "dark"],
    [720, 480, 2, "en-US", "dark"],
    [1194, 659, 2, "zh-CN", "light"],
  ]) {
    const label = [locale, theme, width, height, scale].join("-");
    const page = await browser.newPage({
      viewport: { width, height },
      deviceScaleFactor: scale,
    });
    page.setDefaultTimeout(5000);
    page.on("pageerror", (e) => failures.push(e.message));
    await page.route("**/*", (r) => {
      if (r.request().url() !== origin) {
        failures.push("outbound");
        return r.abort();
      }
      return r.fulfill({ contentType: "text/html; charset=utf-8", body: html });
    });
    await page.addInitScript(
      ({ theme, locale }) => {
        localStorage.setItem("octact.locale", locale);
        Object.defineProperty(navigator, "clipboard", {
          value: {
            writeText: async () => {
              throw Error("denied");
            },
          },
        });
        const clients = [
          "Orca",
          "Claude Code",
          "Codex",
          "Antigravity",
          "Cursor",
        ].map((name, i) => ({
          name,
          id: name.toLowerCase().replace(" ", "-"),
          detected: i !== 4,
          mcp_installed: i === 0,
          skills_installed: i === 0 || i === 3,
          config_path: [
            "~/.orca/mcp.json",
            "~/.claude.json",
            "~/.codex/config.toml",
            "~/.gemini/config/mcp_config.json",
            "~/.cursor/mcp.json",
          ][i],
          skills_dir:
            i === 0 || i === 3
              ? "~/.gemini/config/skills"
              : "~/." + name.toLowerCase() + "/skills",
          error: i === 3 ? "ERR_INVALID_CONFIG" : "",
          error_line: i === 3 ? 3 : undefined,
        }));
        let receive;
        window.changes = [];
        window.clients = clients;
        window.chrome.webview = {
          addEventListener(_, f) {
            receive = f;
          },
          postMessage(raw) {
            if (raw.startsWith("W")) return;
            const m = JSON.parse(raw.slice(1));
            const op = m.url.split("/").pop();
            const send = (result) =>
              receive({
                data: JSON.stringify({
                  v: 1,
                  nonce: m.nonce,
                  id: m.id,
                  result,
                }),
              });
            if (op === "settings")
              return send({
                theme,
                configured_listen: "",
                listen_addr: "",
                name: "Lab",
                easytier_enabled: false,
                easytier_connected: false,
                mesh_name: "",
                mesh_secret_set: false,
                relay_peers: [],
              });
            if (op === "window:update-status")
              return send({
                state: "idle",
                current: "dev",
                revision: 0,
                immutable_unverified: false,
                installer_started: false,
                downloaded_bytes: 0,
                total_bytes: 0,
                bytes_per_sec: 0,
                percent: 0,
              });
            if (op === "hosts_list") return send([]);
            if (op === "integration_status" && window.holdStatus) {
              window.holdStatus = false;
              window.failStatus = () =>
                receive({
                  data: JSON.stringify({
                    v: 1,
                    nonce: m.nonce,
                    id: m.id,
                    error: { code: "ERR_UNAVAILABLE" },
                  }),
                });
              return;
            }
            if (op === "integration_status")
              return send({
                clients,
                skills: ["a", "b", "c", "d", "e"],
                ai_install_prompt: "测试 β · setup --list",
                mcp_json_snippet:
                  '{"mcpServers":{"octact":{"command":"octact","args":["mcp"]}}}',
                mcp_toml_snippet: "[mcp_servers.octact]",
              });
            if (!["setup_apply", "setup_remove"].includes(op)) throw Error(op);
            window.changes.push(m.args);
            const { agent } = m.args;
            const c = clients.find((c) => c.id === agent);
            const cleanupFailed =
              op === "setup_remove" && window.failCleanup === true;
            if (cleanupFailed) window.failCleanup = false;
            const failed =
              cleanupFailed ||
              (agent === "codex" &&
                m.args.install_mcp &&
                window.rejectCodex !== false);
            c.can_remove_skills = cleanupFailed;
            c.mcp_installed =
              op === "setup_apply" && !(failed && window.rejectCodex);
            c.skills_installed = c.mcp_installed && !failed;
            setTimeout(
              () =>
                send({
                  results: [
                    {
                      id: agent,
                      agent,
                      installed: !failed && c.mcp_installed,
                      skills_written: 0,
                      error: failed ? "ERR_SETUP_IO" : "",
                      backup_path: "",
                    },
                  ],
                }),
              600,
            );
          },
        };
      },
      { theme, locale },
    );
    await page.goto(origin);
    const shot = async (name) => {
      await page.mouse.move(0, 0);
      if (out)
        await page.screenshot({
          path: join(out, "connect", label + "-" + name + ".png"),
          animations: "disabled",
        });
    };
    await page.locator("nav button").nth(1).click();
    await page.locator(".disclosure").first().click();
    await page.locator(".client-logo").last().waitFor();
    const icons = await page.evaluate(async () =>
      Promise.all(
        Array.from(document.querySelectorAll(".client-logo"), async (img) => {
          await img.decode();
          const { width, height, x, y } = img.getBoundingClientRect();
          const css = getComputedStyle(img);
          const hash = await crypto.subtle.digest(
            "SHA-256",
            Uint8Array.from(atob(img.src.split(",")[1]), (c) =>
              c.charCodeAt(0),
            ),
          );
          return {
            id: img.dataset.product,
            width,
            height,
            x,
            y,
            source: img.naturalWidth,
            filter: css.filter,
            radius: css.borderRadius,
            hash: Array.from(new Uint8Array(hash), (c) =>
              c.toString(16).padStart(2, "0"),
            ).join(""),
          };
        }),
      ),
    );
    assert.deepEqual(
      icons.map((i) => i.id),
      ["orca", "claude-code", "codex", "antigravity", "cursor"],
    );
    for (const i of icons) {
      assert.equal(
        i.hash,
        createHash("sha256")
          .update(readFileSync("src/clients/" + i.id + ".png"))
          .digest("hex"),
      );
      assert.equal(i.width, 32);
      assert.equal(i.height, 32);
      assert.equal(i.filter, "none");
      assert.equal(i.radius, "0px");
      if (width === 1194) assert.ok(i.y + i.height <= height);
    }
    console.log(label, JSON.stringify(icons));
    assert.deepEqual(
      await page.evaluate(() =>
        Array.from(
          document.querySelectorAll(
            ".client,main,.content,.scroll,.setup-heading",
          ),
        )
          .filter((e) => e.scrollWidth > e.clientWidth + 1)
          .map((e) => e.className),
      ),
      [],
    );
    await shot("five");
    if (locale === "zh-CN" && theme === "dark" && width === 1194) {
      const click = (name) =>
        page.getByRole("button", { name, exact: true }).click();
      await click("复制提示词");
      assert.equal(
        await page.getByRole("dialog").locator("textarea").inputValue(),
        "测试 β · setup --list",
      );
      await shot("manual");
      await page.keyboard.press("Escape");
      await page.locator(".client").last().getByText("高级配置").click();
      await page.locator(".quick").waitFor();
      await shot("advanced");
      await page.locator(".disclosure").last().click();
      await page.locator(".disclosure").first().click();
      await click("管理");
      await shot("manage");
      await click("移除配置");
      await shot("confirm");
      await click("取消");
      await page.keyboard.press("Escape");
      await click("尝试修复");
      await page.locator(".technical summary").click();
      await page
        .getByText("ERR_INVALID_CONFIG", { exact: true })
        .first()
        .waitFor();
      await page.getByText("第 3 行").waitFor();
      await shot("repair");
      await page.keyboard.press("Escape");
      assert.deepEqual(await page.evaluate(() => window.changes), []);
      await page.getByRole("button", { name: "批量配置 (2)" }).evaluate((b) => {
        b.click();
        b.click();
      });
      await page.getByText("安装中 1/2 · Claude Code").waitFor();
      await shot("progress");
      await page.getByText(/ERR_SETUP_IO/).waitFor();
      await shot("partial");
      assert.deepEqual(
        await page.evaluate(() => window.changes.map((x) => x.agent)),
        ["claude-code", "codex"],
      );
      await click("补装 Skills");
      await page.getByText("补装 Skills").waitFor({ state: "hidden" });
      assert.deepEqual(await page.evaluate(() => window.changes[2]), {
        agent: "codex",
        install_mcp: false,
        install_skills: true,
      });
      await page.locator(".client").first().getByText("管理").click();
      await click("更新 Skills");
      await page.getByRole("dialog").waitFor({ state: "hidden" });
      assert.deepEqual(await page.evaluate(() => window.changes[3]), {
        agent: "orca",
        install_mcp: false,
        install_skills: true,
      });
      await page.locator(".client").first().getByText("管理").click();
      await click("重新配置");
      await page.getByRole("dialog").waitFor({ state: "hidden" });
      assert.deepEqual(await page.evaluate(() => window.changes[4]), {
        agent: "orca",
        install_mcp: true,
        install_skills: true,
      });
      await page.locator(".client").first().getByText("管理").click();
      await click("移除配置");
      await click("确认移除");
      await page.getByText(/已移除/).waitFor();
      assert.deepEqual(await page.evaluate(() => window.changes[5]), {
        agent: "orca",
      });
    }
    if (width === 1194 && scale === 1 && theme === "dark")
      await verifyTransitions(page, locale, shot);
    await page.close();
  }
  assert.deepEqual(failures, []);
  console.log(
    "PASS offline icon bytes, DPI, partial batch, duplicate clicks, manual copy, removal and diagnosis",
  );
} finally {
  await browser.close();
}
