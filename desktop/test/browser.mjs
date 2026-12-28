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
  await page.addInitScript(() =>
    Object.defineProperty(navigator, "clipboard", {
      value: {
        writeText: async (text) => {
          window.copied = text;
        },
      },
    }),
  );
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
      });
  }
  await page.getByText("本机服务运行中").waitFor();
  await shot("01-hosts-dark");
  await click("切换浅色");
  await shot("02-hosts-light");
  await click("添加主机");
  await shot("03-add");
  await click("手动地址");
  await shot("04-manual");
  await page.keyboard.press("Escape");
  await click("设置");
  await shot("05-settings");
  await click("深色");
  await click("保存设置");
  await click("MCP & Skills");
  await page.getByText("Orca", { exact: false }).first().waitFor();
  await page.setViewportSize({ width: 1280, height: 1120 });
  await shot("06-mcp");
  await page.setViewportSize({ width: 1280, height: 900 });
  await click("MCP Tools · 22");
  await click("试调 hosts_list");
  await page
    .getByRole("dialog")
    .locator("pre")
    .getByText(/node_id/)
    .waitFor();
  await page.keyboard.press("Escape");
  await click("Resources & Prompts");
  await page.getByText("octact://hosts", { exact: true }).waitFor();
  await click("内置 Skills");
  await page.getByText("octact-multi-host-dev", { exact: true }).click();
  await page.getByText("SKILL.md").waitFor();
  await shot("07-skills");
  await page.keyboard.press("Escape");
  await page.setViewportSize({ width: 1280, height: 990 });
  await click("审计日志");
  await page.getByText("列出主机").waitFor();
  await shot("08-audit");
  await page.getByText("执行命令").click();
  await shot("09-detail");
  await page.getByText("执行命令", { exact: true }).click();
  await click("切换浅色");
  await shot("10-audit-light");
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
  await click("MCP & Skills");
  await page.setViewportSize({ width: 1280, height: 1120 });
  await shot("11-mcp-light");
  await click("复制 AI 安装提示词");
  assert.equal(
    (await page.evaluate(() => window.copied)).split("\n").length,
    5,
  );
  const cursor = page.locator(".client").filter({ hasText: "Cursor" });
  await cursor.getByText("一键安装").click();
  await cursor.getByText("移除").click();
  await click("确认移除");
  await cursor.getByText("一键安装").waitFor();
  await click("主机");
  await click("复制本机连接码");
  assert.match(await page.evaluate(() => window.copied), /^octact:/);
  await click("重置连接密钥");
  await click("取消");
  await click("添加主机");
  await page
    .getByLabel("连接码", { exact: true })
    .fill("octact://connect?demo");
  await click("添加");
  await click("测试连通 New-Host");
  await click("删除 New-Host");
  await click("确认删除");
  for (const width of [960, 720, 640, 390]) {
    await page.setViewportSize({ width, height: 640 });
    for (const title of ["主机", "MCP & Skills", "审计日志"]) {
      await page.getByTitle(title, { exact: true }).click();
      await shot("");
    }
  }
  assert.deepEqual([...errors, ...external, ...pageerrors], []);
  console.log(
    "PASS themes, dialogs, actions, audit downloads, layout, console and network",
  );
} finally {
  await context?.close();
  server.close();
}
