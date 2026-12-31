import { chromium } from "playwright-core";
import { createServer } from "node:http";
import { once } from "node:events";
import { readFileSync, mkdirSync, mkdtempSync } from "node:fs";
import { join, extname } from "node:path";
import assert from "node:assert/strict";

const out = process.env.OCTACT_EVIDENCE;
assert.ok(
  out,
  "Set OCTACT_EVIDENCE to a temporary directory outside the repository",
);
const screenshots = join(out, "screenshots");
mkdirSync(screenshots, { recursive: true });
const profile = mkdtempSync(join(process.env.TEMP, "octact-chrome-"));
const files = JSON.parse(readFileSync("dist/dist-manifest.json", "utf8")).files;
const server = createServer((req, res) => {
  const key = req.url === "/" ? "index.html" : req.url.slice(1);
  if (!Object.hasOwn(files, key)) {
    res.writeHead(404).end();
    return;
  }
  res.setHeader(
    "Content-Type",
    {
      ".js": "text/javascript",
      ".html": "text/html",
      ".css": "text/css",
      ".svg": "image/svg+xml",
    }[extname(key)] ?? "text/plain",
  );
  res.end(readFileSync(join("dist", key)));
});
server.listen(0, "127.0.0.1");
await once(server, "listening");
const url = "http://127.0.0.1:" + server.address().port;
let context;
const errors = [],
  external = [],
  pageerrors = [];
try {
  context = await chromium.launchPersistentContext(profile, {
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
    viewport: { width: 1280, height: 900 },
  });
  console.log(context.browser()?.version(), url, profile);
  await context.route("**/*", (route) => {
    const href = route.request().url();
    if (new URL(href).origin !== url) {
      external.push(href);
      return route.abort();
    }
    return route.continue();
  });
  const page = await context.newPage();
  page.setDefaultTimeout(5500);
  page.on("pageerror", (e) => pageerrors.push(e.message));
  page.on("console", (e) => {
    if (e.type() === "error") errors.push(e.text());
  });
  await page.addInitScript(() => {
    if (!localStorage.getItem("octact.locale"))
      localStorage.setItem("octact.locale", "zh-CN");
    Object.defineProperty(navigator, "clipboard", {
      value: {
        writeText: async (text) => {
          window.copied = text;
        },
      },
    });
  });
  await page.goto(url, { timeout: 30000 });
  const button = (name) => page.getByRole("button", { name, exact: true });
  const click = (name) => button(name).click();
  async function shot(name) {
    await page.evaluate(() => document.fonts.ready);
    await page.waitForTimeout(200);
    assert.doesNotMatch(
      await page.locator("body").innerText(),
      /急停|策略|macOS|\uFFFD/i,
    );
    const overflow = await page.evaluate(() =>
      Array.from(
        document.querySelectorAll(
          "main,.content,.scroll,.host,.client,dialog[open],.quick,.hero",
        ),
      )
        .filter((e) => e.scrollWidth > e.clientWidth + 2)
        .map((e) => e.className),
    );
    assert.deepEqual(overflow, [], name);
    if (name)
      await page.screenshot({
        path: join(screenshots, name + ".png"),
        animations: "disabled",
        maskColor: "#424f64",
        mask: [
          page.locator(
            "textarea[name=code]:not(:placeholder-shown),input[autocomplete=new-password][type=text]",
          ),
        ],
      });
  }
  await page.getByText("本机服务运行中").waitFor();
  await shot("01-hosts-dark");
  await page.getByLabel("状态", { exact: true }).selectOption("offline");
  assert.equal(await page.locator(".host").count(), 1);
  await shot("32-filter");
  await page.getByLabel("状态", { exact: true }).selectOption("");
  const original = await page.locator(".host").first().elementHandle();
  await page.getByTitle("刷新探测").click();
  assert.ok(await original.evaluate((el) => el.isConnected));
  await click("EasyTier 在线");
  await page.locator("#settings-mesh").getByRole("switch").waitFor();
  await page.locator("#settings-mesh:focus").waitFor();
  await click("主机");
  await click("切换浅色");
  await shot("02-hosts-light");
  await click("主机详情 Build-01");
  await shot("12-host-detail");
  await click("测试连通");
  await page.getByText(/测试成功/).waitFor();
  await click("修改别名");
  await shot("13-rename");
  await click("更新连接码");
  await shot("14-replace-code");
  await page.keyboard.press("Escape");
  const sample =
    "octact://connect?v=2&id=" +
    "a".repeat(64) +
    "&name=New-Host&lan=192.0.2.1:7680&tok=" +
    "A".repeat(43) +
    "&mesh=example&mip=10.0.0.1&mkey=example";
  await click("添加主机");
  await page.getByLabel("连接码", { exact: true }).fill(sample);
  await page.getByText(/含跨网配置/).waitFor();
  await shot("03-add");
  await click("手动地址");
  await shot("04-manual");
  await page.keyboard.press("Escape");
  await click("设置");
  await shot("05-settings");
  await click("复制组网凭据");
  assert.match(
    await page.evaluate(() => window.copied),
    /网络名称 studio\n同网密钥 /,
  );
  await click("显示同网密钥");
  assert.equal(
    await page.locator(".mesh input[autocomplete]").inputValue(),
    "example-only",
  );
  await click("隐藏同网密钥");
  await click("生成新随机密钥");
  assert.equal(
    (await page.locator(".mesh input[autocomplete]").inputValue()).length,
    64,
  );
  await page
    .locator(".mesh textarea")
    .fill("tcp://relay.example:11010\ninvalid");
  await page.getByText(/第 2 行/).waitFor();
  await shot("15-relay");
  await click("恢复默认公共节点");
  await page.setViewportSize({ width: 760, height: 460 });
  await shot("16-short-settings");
  await page.setViewportSize({ width: 1280, height: 900 });
  await page
    .getByRole("group", { name: "外观主题" })
    .getByRole("button", { name: "跟随系统", exact: true })
    .click();
  await page.emulateMedia({ colorScheme: "dark" });
  await page.locator("html:not(.light)").waitFor();
  await page.emulateMedia({ colorScheme: "light" });
  await page.locator("html.light").waitFor();
  await click("深色");
  await click("保存设置");
  await click("连接 AI");
  await page.getByText("Orca", { exact: false }).first().waitFor();
  await page.setViewportSize({ width: 1280, height: 1120 });
  const verifyClients = async () => {
    await click("其他客户端 (1)");
    for (const [name, status, action] of [
      ["Orca", /已配置/s, "管理"],
      ["Codex", /已配置.*Skills 未完整安装/s, "补装 Skills"],
      ["Antigravity", /未检测到/s, "高级配置"],
      ["Cursor", /未配置/s, "一键配置"],
    ]) {
      const row = page.locator(".client").filter({ hasText: name });
      assert.match(await row.innerText(), status);
      await row.getByRole("button", { name: action, exact: true }).waitFor();
      if (name === "Codex") {
        assert.doesNotMatch(await row.innerText(), /补全安装|异常|失败/);
      }
    }
  };
  await verifyClients();
  await shot("06-mcp");
  await page.locator(".client-name").first().click();
  await shot("17-paths");
  await page.keyboard.press("Escape");
  await page.locator(".disclosure").last().click();
  for (const [i, label] of ["MCP JSON", "MCP TOML"].entries()) {
    await click(label);
    if (label === "MCP JSON") {
      const box = await page.locator(".quick pre").evaluate((el) => ({
        height: el.clientHeight,
        content: el.scrollHeight,
        overflow: getComputedStyle(el).overflowY,
        complete: el.textContent.trimEnd().endsWith("}"),
      }));
      assert.equal(box.overflow, "auto");
      assert.ok(box.complete && box.content <= box.height, JSON.stringify(box));
      console.log("MCP JSON", box);
    }
    await shot(18 + i + "-preview");
    await click("复制 " + label);
    assert.match(await page.evaluate(() => window.copied), /mcp/i);
  }
  await click("预览");
  await page.getByRole("dialog").waitFor();
  await page.keyboard.press("Escape");
  await page.setViewportSize({ width: 1280, height: 900 });
  await click("MCP Tools · 23");
  await click("hosts_list");
  await page.locator(".browser").evaluate((e) => e.scrollIntoView());
  await shot("20-tool");
  await click("复制工具名");
  assert.equal(await page.evaluate(() => window.copied), "hosts_list");
  await click("试调 hosts_list");
  await shot("21-probe");
  await click("原始 JSON");
  await shot("22-json");
  await page
    .getByRole("dialog")
    .locator("pre")
    .getByText(/node_id/)
    .waitFor();
  await page.keyboard.press("Escape");
  await click("Resources & Prompts");
  await page.getByText("octact://hosts", { exact: true }).waitFor();
  await page.locator(".browser").evaluate((e) => e.scrollIntoView());
  await shot("23-resources");
  await click("内置 Skills");
  await shot("24-skills-list");
  await page.getByText("octact-multi-host-dev", { exact: true }).click();
  await page.getByText("SKILL.md").waitFor();
  const skill = page.getByRole("dialog");
  const title = await skill.locator("article h3").first().innerText();
  assert.equal(await skill.getByText(title, { exact: true }).count(), 1);
  await shot("07-skills");
  await page.keyboard.press("Escape");
  await page.setViewportSize({ width: 1280, height: 990 });
  await click("审计日志");
  await page.getByText("列出主机").waitFor();
  await shot("08-audit");
  await page.getByText("执行命令").click();
  await shot("09-detail");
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
  await page.getByText("Run command", { exact: true }).waitFor();
  assert.equal(await page.locator('button[aria-expanded="true"]').count(), 1);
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
  await page.getByText("执行命令", { exact: true }).waitFor();
  assert.equal(await page.locator('button[aria-expanded="true"]').count(), 1);
  await click("查看原始 JSON");
  await shot("25-audit-json");
  await page.getByText("执行命令", { exact: true }).click();
  await click("切换浅色");
  await shot("10-audit-light");
  await page.getByLabel("隐藏探测").check();
  await page.getByText("匹配 10 条").waitFor();
  await shot("26-hide-probes");
  await page.getByLabel("仅看失败").check();
  await page.getByText("匹配 1 条").waitFor();
  await page.getByText("查看日志尾部").click();
  await shot("27-failure");
  await page.getByLabel("仅看失败").uncheck();
  await page.getByLabel("隐藏探测").uncheck();
  await page.getByRole("searchbox").fill("exec");
  await page.waitForFunction(
    () => document.querySelectorAll("tbody tr").length === 1,
  );
  for (const type of ["JSONL", "CSV"]) {
    const download = page.waitForEvent("download");
    await click("导出 " + type);
    const file = await download;
    assert.equal(
      file.suggestedFilename(),
      "octact-audit." + type.toLowerCase(),
    );
    assert.match(readFileSync(await file.path(), "utf8"), /exec/);
  }
  await click("连接 AI");
  await page.setViewportSize({ width: 1280, height: 1120 });
  await verifyClients();
  await shot("11-mcp-light");
  await click("复制提示词");
  assert.equal(
    (await page.evaluate(() => window.copied)).split("\n").length,
    5,
  );
  assert.match(await page.evaluate(() => window.copied), /MCP 可单独使用/);
  const codex = page.locator(".client").filter({ hasText: "Codex" });
  await codex.getByText("补装 Skills").click();
  await codex.getByText("补装 Skills").waitFor({ state: "hidden" });
  await codex.getByText("管理").waitFor();
  const cursor = page.locator(".client").filter({ hasText: "Cursor" });
  await cursor.getByText("一键配置").click();
  await cursor.getByText("管理").click();
  await click("移除配置");
  await click("确认移除");
  await cursor.getByText("一键配置").waitFor();
  assert.equal(await page.getByText(/批量配置/).count(), 0);
  await cursor.getByText("一键配置").click();
  await cursor.getByText("管理").waitFor();
  await page.getByText(/请重载客户端/).waitFor();
  assert.doesNotMatch(await page.locator(".banner").innerText(), /Antigravity/);
  await shot("33-install-result");
  await page.locator(".client").first().getByText("管理").click();
  await click("移除配置");
  await shot("34-shared-remove");
  await click("取消");
  await page.keyboard.press("Escape");
  await click("主机");
  await click("复制本机连接码");
  assert.match(await page.evaluate(() => window.copied), /^octact:/);
  await click("重置连接密钥");
  await shot("28-reset");
  await click("取消");
  await click("添加主机");
  await page.getByLabel("连接码", { exact: true }).fill(sample);
  await click("添加");
  await click("主机详情 New-Host");
  await click("移除主机");
  await shot("29-delete");
  await click("确认删除");
  for (const width of [960, 760, 720, 640, 390]) {
    await page.setViewportSize({ width, height: 640 });
    for (const title of ["主机", "连接 AI", "审计日志", "设置"]) {
      await page.getByTitle(title, { exact: true }).click();
      await shot(width === 760 ? "30-narrow-" + title.replace(" & ", "-") : "");
    }
  }
  await page.setViewportSize({ width: 1280, height: 900 });
  await page.getByTitle("主机", { exact: true }).click();
  for (let i = 0; i < 6; i++) {
    await page.locator(".host").first().click();
    await click("移除主机");
    await click("确认删除");
  }
  await page.getByText("连接第一台远程主机").waitFor();
  await shot("31-empty");
  await page.getByTitle("设置", { exact: true }).click();
  await click("English");
  await page.locator('html[lang="en-US"]').waitFor();
  assert.equal(await page.title(), "Octact · Settings");
  assert.equal(
    await page.evaluate(() => localStorage.getItem("octact.locale")),
    "en-US",
  );
  await page.reload({ timeout: 30000 });
  await page.getByText("Local service running").waitFor();
  await page.locator('html[lang="en-US"]').waitFor();
  assert.equal(await page.title(), "Octact · Hosts");
  for (const [label, width, height] of [
    ["en-100", 1280, 900],
    ["en-125", 1024, 720],
    ["en-150", 853, 600],
    ["en-narrow", 720, 480],
    ["en-phone", 390, 640],
  ]) {
    await page.setViewportSize({ width, height });
    for (const title of ["Hosts", "Connect AI", "Audit", "Settings"]) {
      await page.getByTitle(title, { exact: true }).click();
      if (label === "en-100" && title === "Connect AI") {
        await click("Advanced configuration");
        await page.getByText("MCP Tools · 23", { exact: true }).waitFor();
        const codexEn = page.locator(".client").filter({ hasText: "Codex" });
        assert.match(
          await codexEn.innerText(),
          /Configured.*Skills incomplete/s,
        );
        await codexEn
          .getByRole("button", { name: "Add Skills", exact: true })
          .waitFor();
      }
      await shot(
        label === "en-100"
          ? "35-" + label + "-" + title.toLowerCase().replace(" & ", "-")
          : "",
      );
    }
  }
  assert.deepEqual([...errors, ...external, ...pageerrors], []);
  console.log(
    "PASS themes, languages, dialogs, actions, audit downloads, layout, console and network",
  );
} finally {
  await context?.close();
  server.close();
}
