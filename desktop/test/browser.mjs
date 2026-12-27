import { chromium } from "playwright-core";
import { createServer } from "node:http";
import { once } from "node:events";
import { writeFileSync, readFileSync, mkdirSync, mkdtempSync } from "node:fs";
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
    viewport: { width: 1280, height: 800 },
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
  // Isolated renderer regression. Only the test page has this binding.
  const probe = await context.newPage();
  probe.setDefaultTimeout(7000);
  await probe.route("https://octact.invalid/**", (route) => {
    const name = new URL(route.request().url()).pathname.slice(1);
    assert.ok(Object.hasOwn(files, name));
    return route.fulfill({ path: join("dist", name) });
  });
  await probe.addInitScript(() => {
    const nonce = "abcdefghij0123456789abcdefghij";
    window.fixture = "loading";
    const api = {
      postMessage(raw) {
        const { op, id } = JSON.parse(raw);
        const send = (result) =>
          window.postMessage(
            JSON.stringify({ v: 1, id, nonce, result }),
            location.origin,
          );
        if (op === "readIdentity") {
          if (window.fixture === "lost") throw Error();
          const gated = window.fixture === "gated";
          const pending = window.fixture === "pending";
          const snapshot = {
            valid: true,
            audit: true,
            maximum: gated ? null : ["readonly"],
            network: pending ? "lan" : "",
            pending: pending ? "guest-test" : "",
            application: pending
              ? {
                  id: "guest-test",
                  name: "controller",
                  scopes: ["readonly"],
                  expires_at: new Date(Date.now() + 90000).toISOString(),
                }
              : null,
            name: "node-1234",
            os: "windows",
            enabled: pending,
            paused: false,
            listen: null,
            active: null,
            indicator: true,
          };
          if (window.fixture === "hold") {
            window.stale = () => send({ ...snapshot, maximum: null });
            return;
          }
          send(snapshot);
        } else if (op === "readAudit") {
          send({ items: [], next_cursor: null });
        } else if (op === "applicationShown") {
          send(true);
        } else if (op === "requestInvite") {
          window.fixture = "pending";
          send({ panel: "closed" });
        } else if (op === "requestReject") {
          window.fixture = "gated";
          send({ panel: "closed" });
        } else if (op === "listPeers") {
          send([]);
        } else if (op === "previewPolicy" || op === "listPending") {
          window.unexpectedRead = op;
        } else if (op === "listNodes") {
          if (window.fixture === "loading") return;
          send(
            window.fixture === "empty"
              ? []
              : [
                  {
                    name: "bench-test",
                    os: "windows",
                    endpoint: "127.0.0.1:7680",
                    allowed: true,
                    latency: 2,
                    state: "OK",
                    subject: "sub_0000000000000000",
                    scopes: ["readonly"],
                  },
                ],
          );
        } else if (op === "readStatus") {
          if (window.fixture === "busy") {
            window.count = (window.count ?? 0) + 1;
            send({
              state: "ERR_BUSY",
              os: "linux",
              path: "relay",
              history: [433],
            });
          } else if (window.fixture === "held-status") {
            window.lateStatus = () =>
              send({ state: "OK", os: "linux", path: "udp", history: [999] });
          } else send({ state: "OK", os: "linux", history: [433] });
        } else throw Error();
      },
    };
    window.octact = {
      nonce,
      origin: location.origin,
      api,
      stop: {
        postMessage() {
          throw Error();
        },
      },
    };
  });
  await probe.goto("https://octact.invalid/index.html");
  await probe.getByTitle("我的主机").click();
  await probe.getByText("正在读取", { exact: true }).waitFor();
  assert.equal(await probe.getByText("连接第一台设备").count(), 0);
  await probe.evaluate(() => (window.fixture = "ok"));
  await probe.getByTitle("回查状态").click();
  await probe.locator(".latency").filter({ hasText: "433 ms" }).waitFor();
  assert.match(await probe.locator(".machine").first().innerText(), /433 ms/);
  assert.match(await probe.locator("#detail").innerText(), /433 ms/);
  assert.match(await probe.locator("#detail").innerText(), /已连接 · Linux/);
  await probe.evaluate(() => (window.fixture = "busy"));
  await probe.getByTitle("回查状态").click();
  await probe.waitForFunction(() => window.count === 2);
  await probe.locator("#detail").getByText("ERR_BUSY").waitFor();
  assert.match(await probe.locator("#detail").innerText(), /中继/);
  await probe.evaluate(() => (window.fixture = "ok"));
  await probe.locator("#detail").getByText("桌面可用 · 权限另计").waitFor();
  await probe.evaluate(() => (window.fixture = "held-status"));
  await probe.getByTitle("回查状态").click();
  await probe.waitForFunction(() => !!window.lateStatus);
  await probe.evaluate(() => (window.fixture = "lost"));
  await probe.getByText("本机服务不可用", { exact: true }).waitFor();
  await probe.evaluate(() => window.lateStatus());
  assert.doesNotMatch(
    await probe.locator("body").innerText(),
    /尚未配对|连接第一台设备|bench-test|在线|433|999|UDP 直连/,
  );
  assert.ok(
    await probe.getByRole("button", { name: "急停", exact: true }).isEnabled(),
  );
  await probe.evaluate(() => (window.fixture = "empty"));
  await probe.getByText("重新连接").click();
  await probe.getByText("连接第一台设备").waitFor();
  await probe.getByTitle("工作台").click();
  const invite = probe.getByRole("button", { name: "生成邀请", exact: true });
  await invite.click();
  await probe
    .locator("#feedback")
    .filter({ hasText: "收到连接申请" })
    .waitFor();
  assert.ok(!(await probe.locator("#feedback").innerText()).includes("粘贴"));
  await probe.getByRole("button", { name: "拒绝", exact: true }).click();

  await probe.getByText("未确认只读权限").waitFor();
  assert.ok(await probe.getByText("本机分享不可用").isDisabled());
  await probe.evaluate(() => {
    window.fixture = "empty";
  });
  await probe.waitForFunction(() =>
    [...document.querySelectorAll("button")].some(
      (b) => b.textContent.trim() === "生成邀请" && !b.disabled,
    ),
  );
  // Overlap an obsolete identity read and the next revision. Never use an
  // older approval while the next snapshot is in flight.
  await probe.evaluate(() => {
    window.fixture = "hold";
  });
  await probe.getByTitle("回查状态").click();
  await probe.waitForFunction(() => !!window.stale);
  assert.ok(await invite.isDisabled());
  assert.match(await probe.locator("#feedback").innerText(), /正在读取/);
  await probe.evaluate(() => {
    window.fixture = "empty";
  });
  await probe.getByTitle("回查状态").click();
  await probe.waitForFunction(() =>
    [...document.querySelectorAll("button")].some(
      (b) => b.textContent.trim() === "生成邀请" && !b.disabled,
    ),
  );
  await probe.evaluate(() => window.stale());
  await probe.waitForTimeout(100);
  assert.ok(await invite.isEnabled());
  assert.equal(await probe.evaluate(() => window.unexpectedRead), undefined);
  console.log(
    "PASS pending status, fail closed, automatic recovery, stale snapshot ignored",
  );
  await probe.close();
  console.log(
    "PASS loading, unified RPC measurement, owner loss and fresh empty result",
  );
  const page = context.pages()[0];
  page.setDefaultTimeout(10000);
  page.setDefaultNavigationTimeout(30000);
  page.on("console", (msg) => {
    if (msg.type() === "error") errors.push(msg.text());
  });
  page.on("pageerror", (err) => pageerrors.push(err.message));
  page.on("response", (r) => {
    if (r.status() >= 400) errors.push(r.status() + " " + r.url());
  });
  const cdp = await context.newCDPSession(page);
  const $ = (s) => page.locator(s);
  const button = (name, scope = page) =>
    scope.getByRole("button", { name, exact: true }).first();
  const click = (name) => button(name).click();
  const dialog = $("dialog");
  const waitText = (selector, text) =>
    $(selector).filter({ hasText: text }).first().waitFor();
  const key = (k) => page.keyboard.press(k);
  const confirm = async () => button("申请确认", dialog).click();
  const navigate = async (name) => {
    await click(name);
    await $("nav [aria-current=page][title='" + name + "']").waitFor();
  };
  const clean = () => {
    assert.deepEqual(errors, []);
    assert.deepEqual(pageerrors, []);
    assert.deepEqual(external, []);
  };
  const load = async () => {
    await page.goto(url);
    await waitText("footer", "离线原型 · 模拟数据");
    await navigate("我的主机");
    await waitText("header", "入站关闭");
    await $(".chart").waitFor();
  };
  let expected;
  async function check(label, shot) {
    await page.evaluate(() => document.fonts.ready);
    const metrics = await page.evaluate(() => {
      const bar = document.querySelector("header").getBoundingClientRect();
      const mismatch = [
        ...document.querySelectorAll(
          "html,body,#root,.workbench,.topology,.card,dl,dd,.chip,pre,.stats,.machine,main,header,.sheet,.list,.row,.mono,dialog,.audit,.actions,.filters,footer,.bar,.tabs,.safety",
        ),
      ]
        .filter((e) => e.clientWidth && e.scrollWidth > e.clientWidth)
        .map((e) => [e.tagName, e.className, e.scrollWidth, e.clientWidth]);
      return {
        mismatch,
        width: innerWidth,
        height: innerHeight,
        dpr: devicePixelRatio,
        bar: [bar.top, bar.bottom],
        font: getComputedStyle(document.body).fontFamily,
        hasChinese:
          document.body.innerText.includes("离线原型") &&
          !document.body.innerText.includes("\uFFFD"),
        stop: [...document.querySelectorAll("header button")].some(
          (b) =>
            ["急停", "本机恢复"].includes(b.innerText.trim()) &&
            b.getBoundingClientRect().bottom <= innerHeight,
        ),
      };
    });
    assert.deepEqual(metrics.mismatch, [], label + JSON.stringify(metrics));
    assert.ok(
      metrics.hasChinese &&
        metrics.stop &&
        metrics.font.includes("Microsoft YaHei") &&
        metrics.bar[0] === 0 &&
        metrics.bar[1] < metrics.height,
    );
    clean();
    assert.deepEqual([metrics.width, metrics.height, metrics.dpr], expected);
    if (shot) {
      await page.evaluate(() =>
        Promise.all(
          document
            .getAnimations()
            .filter((a) => a instanceof CSSTransition)
            .map((a) => a.finished.catch(() => {})),
        ),
      );
      const png = Buffer.from(
        (
          await cdp.send("Page.captureScreenshot", {
            format: "png",
            fromSurface: true,
          })
        ).data,
        "base64",
      );
      assert.ok(
        Math.abs(png.readUInt32BE(16) - metrics.width * metrics.dpr) <= 1 &&
          Math.abs(png.readUInt32BE(20) - metrics.height * metrics.dpr) <= 1,
      );
      writeFileSync(join(screenshots, label + ".png"), png);
    }
    console.log("PASS", label, JSON.stringify(metrics));
  }
  await load();
  await cdp.send("DOM.enable");
  await cdp.send("CSS.enable");
  const { root } = await cdp.send("DOM.getDocument");
  const { nodeId } = await cdp.send("DOM.querySelector", {
    nodeId: root.nodeId,
    selector: "header h1",
  });
  const { fonts } = await cdp.send("CSS.getPlatformFontsForNode", { nodeId });
  console.log("Chinese fonts", fonts);
  assert.ok(fonts.some((f) => f.glyphCount >= 4 && !f.isCustomFont));
  await page.evaluate(() =>
    document.dispatchEvent(
      new KeyboardEvent("keydown", {
        isComposing: true,
        key: "/",
        bubbles: true,
      }),
    ),
  );
  assert.equal(
    await $("#search").evaluate((e) => e === document.activeElement),
    false,
  );
  await waitText(".topology", "已连接 · 仅出站");
  assert.deepEqual(await $(".stats span").allTextContents(), [
    "最新 12 ms",
    "最小 9 ms",
    "均值 13 ms",
    "峰值 24 ms",
  ]);
  await key("/");
  assert.equal(
    await $("#search").evaluate((e) => e === document.activeElement),
    true,
  );
  await $(".machine").nth(1).click();
  const search = $("#search");
  await search.fill("Linux");
  await waitText("#detail h2", "edge-arm");
  await search.evaluate((e) => {
    e.dispatchEvent(
      new CompositionEvent("compositionstart", { bubbles: true }),
    );
    e.value = "qa-win";
    e.dispatchEvent(
      new InputEvent("input", { isComposing: true, bubbles: true }),
    );
  });
  assert.equal(await $("#detail h2").innerText(), "edge-arm");
  await search.evaluate((e) =>
    e.dispatchEvent(new CompositionEvent("compositionend", { bubbles: true })),
  );
  await waitText("#detail", "ERR_DESKTOP_LOCKED");
  await search.fill("missing");
  assert.equal(await $("#detail").count(), 0);
  await search.fill("bench-b");
  assert.ok(await button("体检").isDisabled());
  assert.ok(await button("命令与接入").isDisabled());
  await waitText(".topology", "出站受限");
  await search.fill("");
  await $(".machine").first().click();
  await click("命令与接入");
  await waitText("pre", "--target build-win");
  await click("选中文本");
  assert.match(
    await page.evaluate(() => window.getSelection().toString()),
    /mcpServers/,
  );
  await waitText("#feedback", "未执行");
  await click("近期事件");
  await $("#detail .row").first().waitFor();
  const outbound = await $(".machine").allTextContents();
  await navigate("授权与策略");
  await click("编辑授权");
  assert.ok(
    await button("关闭", dialog).evaluate((e) => e === document.activeElement),
  );
  await key("Shift+Tab");
  await key("Shift+Tab");
  assert.ok(
    await button("申请确认", dialog).evaluate(
      (e) => e === document.activeElement,
    ),
  );
  await key("Tab");
  assert.ok(
    await button("急停", dialog).evaluate((e) => e === document.activeElement),
  );
  await key("Escape");
  assert.ok(
    await button("编辑授权").evaluate((e) => e === document.activeElement),
  );
  await click("编辑授权");
  await dialog.getByLabel("sync").check();
  await confirm();
  await waitText(".peer", "世代 4");
  assert.ok((await $(".peer").first().innerText()).includes("sync"));
  await navigate("我的主机");
  assert.deepEqual(await $(".machine").allTextContents(), outbound);
  await navigate("审计日志");
  await click("申请脱敏导出");
  await waitText("footer", "未写入文件");
  await $("button.audit")
    .filter({ hasText: "ERR_OS_PERMISSION_REQUIRED" })
    .first()
    .click();
  await waitText("dialog dd", "ERR_OS_PERMISSION_REQUIRED");
  await waitText("dialog dd", "→ 出站");
  await key("Escape");
  await click("下一页");
  await waitText("main", "第 2 页");
  await click("上一页");
  await $("select[name=result]").selectOption("ERR_PATH_PROTECTED");
  assert.ok(await button("申请脱敏导出").isDisabled());
  await click("检索");
  await waitText("main", "48 条");
  await $("input[name=subject]").fill("alice");
  await click("检索");
  await $("main [role=alert]").waitFor();
  assert.equal(
    await $("input[name=subject]").evaluate(
      (e) => e === document.activeElement,
    ),
    true,
  );
  console.log(
    "PASS preview, IME composition, filter selection, empty state, target denial, commands, events, inbound isolation, modal focus/Esc, audit paging and validation",
  );
  for (const [width, height] of [
    [1280, 800],
    [960, 640],
  ])
    for (const zoom of [1, 1.25, 1.5, 2])
      for (const theme of ["dark", "light"]) {
        expected = [Math.floor(width / zoom), Math.floor(height / zoom), zoom];
        await cdp.send("Emulation.setDeviceMetricsOverride", {
          width: Math.floor(width / zoom),
          height: Math.floor(height / zoom),
          deviceScaleFactor: zoom,
          mobile: false,
        });
        await load();
        if (theme === "light") await click("切换主题");
        const capture = async (name) =>
          check(
            theme + "-" + width + "x" + height + "-" + zoom * 100 + "-" + name,
            true,
          );
        await capture("nodes");
        await $(".machine").nth(3).click();
        await waitText("#detail", "ERR_DESKTOP_LOCKED");
        await key("/");
        await capture("error-focus");
        await navigate("授权与策略");
        await click("安全策略");
        await waitText("main", "policy.yaml");
        await waitText(".chip.bad", "**/*.db");
        await waitText(".chip.bad", "**/.env");
        await capture("policy");
        await navigate("审计日志");
        await $("button.audit").first().waitFor();
        await capture("audit");
        await navigate("授权与策略");
        await $(".peer").first().waitFor();
        await capture("inbound");
        await navigate("工作台");
        await capture("home");
        await navigate("设置");
        await capture("settings");
        await navigate("工作台");
        assert.equal(
          await button("局域网").getAttribute("aria-pressed"),
          "true",
        );
        await click("跨网");
        await waitText("main", "第三方公共节点");
        await waitText("main", "可能经中继");
        await navigate("授权与策略");
        if (
          (await button("高级设置").getAttribute("aria-expanded")) === "false"
        )
          await click("高级设置");
        await click("开启入站");
        await confirm();
        await waitText("header", "入站已开启");
        await click("申请邀请");
        await confirm();
        await waitText("main", "guest-11");
        assert.ok(
          await $(".pending small").evaluate(
            (e) => Number(e.innerText.match(/\d+/)?.[0]) <= 300,
          ),
        );
        await capture("pending");
        await click("编辑授权");
        await key("Tab");
        await capture("grant");
        await key("Escape");
        await click("模拟受控");
        await waitText("footer", "review-mac");
        await $(".peer[data-active=true]").waitFor();
        assert.equal(
          await $(".workbench").evaluate(
            (e) => getComputedStyle(e, "::before").height,
          ),
          "2px",
        );
        await capture("inbound-controlled");
        await navigate("本机更新");
        await waitText("main", "octact update check");
        await waitText("footer", "review-mac");
        assert.ok(await button("检查更新").isDisabled());
        await capture("updates");
        await navigate("我的主机");
        await $(".chart").waitFor();
        await capture("controlled");
        assert.equal(
          await $("footer .pulse")
            .first()
            .evaluate((e) => getComputedStyle(e).width),
          "7px",
        );
        await click("安全概览");
        await $(".tray-mark").waitFor();
        await capture("stop-dialog");
        await button("急停", dialog).click();
        await waitText("header", "已急停");
        assert.equal(await dialog.count(), 0);
        await $(".workbench[data-controlled=false]").waitFor();
        await capture("paused");
        await click("本机恢复");
        await waitText("dialog", "不会续接旧会话");
        await key("Tab");
        await capture("resume");
        await key("Escape");
        await waitText("header", "已急停");
        await click("本机恢复");
        await click("申请恢复");
        await waitText("header", "入站已开启");
        assert.equal(await $(".pulse").count(), 0);
        await navigate("授权与策略");
        await waitText("main", "暂无申请");
        await click("模拟受控");
        await waitText("footer", "review-mac");
        await click("急停");
        await waitText("header", "已急停");
        await capture("inbound-estop");
        assert.equal(await button("申请邀请").count(), 0);
        assert.equal(await button("关闭入站").count(), 0);
        await click("安全概览");
        await button("本机恢复", dialog).click();
        await waitText("dialog", "不会续接旧会话");
        await click("申请恢复");
        await waitText("header", "入站已开启");
        assert.equal(await $(".pulse").count(), 0);
      }
  await page.emulateMedia({ forcedColors: "active", reducedMotion: "reduce" });
  await navigate("授权与策略");
  await click("模拟受控");
  await $("footer .pulse").waitFor();
  assert.equal(
    await $("footer .pulse").evaluate((e) => getComputedStyle(e).animationName),
    "none",
  );
  await check("contrast-reduced-motion", true);
  await key("Alt+Shift+s");
  await waitText("header", "已急停");
  clean();
  console.log("PASS console errors=0 pageerrors=0 external requests=0");
} finally {
  console.log({ errors, pageerrors, external });
  await context?.close();
  server.close();
  await once(server, "close");
  console.log("browser and loopback server closed");
}
