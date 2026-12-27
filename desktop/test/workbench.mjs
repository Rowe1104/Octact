// Exercise the packaged document against a closed test host. Clipboard writes
// go to a page-local sink. No system clipboard reads or network connections.
import assert from "node:assert/strict";
import { readFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";
import { chromium } from "playwright-core";
const address = "https://octact.invalid/index.html";
const html = readFileSync("dist/workbench.html", "utf8").replaceAll(
  "OCTACT_DOCUMENT_TOKEN",
  "workbench-test-document-01",
);
const out = process.env.OCTACT_EVIDENCE;
if (out) mkdirSync(join(out, "workbench"), { recursive: true });
const browser = await chromium.launch({
  channel: "chrome",
  executablePath: process.env.CHROME_PATH,
  args: ["--disable-background-networking", "--disable-sync"],
});
try {
  const page = await browser.newPage({
    viewport: { width: 1280, height: 800 },
  });
  page.setDefaultTimeout(6000);
  const failures = [];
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
  await page.addInitScript(() => {
    const host = {
      phase: "idle",
      path: "relay",
      messages: [],
      copy: "",
      deny: false,
    };
    window.fixture = host;
    Object.defineProperty(navigator, "clipboard", {
      value: {
        writeText: async (value) => {
          if (host.deny) throw Error();
          host.copy = value;
        },
      },
    });
    window.chrome.webview = {
      addEventListener() {},
      postMessage(raw) {
        const { nonce, id, op, args } = JSON.parse(raw.slice(1));
        if (raw[0] === "W") return;
        host.messages.push({ op, args, channel: raw[0] });
        const send = (result) =>
          window.postMessage(
            JSON.stringify({ nonce, id, v: 1, result }),
            location.origin,
          );
        const fail = (code, error_code) =>
          window.postMessage(
            JSON.stringify({
              nonce,
              id,
              v: 1,
              error: {
                code,
                message: "failure",
                data: { error_code, retryable: false },
              },
            }),
            location.origin,
          );
        const phase = host.phase;
        const inbound = ["pending", "sharing", "waiting"].includes(phase);
        const paired = ["paired", "hold"].includes(phase);
        const pending = phase === "pending";
        const mode = host.mode ?? "cross";
        const expires_at = new Date(Date.now() + 90000).toISOString();
        switch (op) {
          case "readIdentity":
            return send({
              name: "local-pc",
              os: "windows",
              valid: true,
              audit: true,
              maximum: ["readonly"],
              indicator: phase !== "restricted",
              restricted: phase === "restricted",
              enabled: inbound,
              paused: phase === "paused",
              listen: null,
              active: null,
              network: inbound
                ? mode
                : paired
                  ? "paired"
                  : ["offering", "joining", "approval"].includes(phase)
                    ? phase
                    : "",
              pending: pending ? "apply-01" : "",
              application: pending
                ? {
                    id: "apply-01",
                    name: "visitor",
                    scopes: ["readonly"],
                    expires_at,
                  }
                : null,
              session: paired
                ? { peer: "host", mode, connected: true }
                : phase === "sharing"
                  ? { peer: "visitor", mode, connected: true, path: host.path }
                  : inbound
                    ? { expires_at }
                    : null,
            });
          case "listNodes":
            return send(
              !paired
                ? []
                : [
                    {
                      name: "host",
                      os: "linux",
                      endpoint: "private",
                      allowed: true,
                      temporary: true,
                      latency: null,
                      state: "OK",
                      subject: "sub_0000000000000001",
                      scopes: ["readonly"],
                    },
                  ],
            );
          case "readAudit":
            if (host.auditError) return fail(-32032, "ERR_AUDIT");
            if (host.holdAudit && !host.lateAudit) {
              host.lateAudit = () => fail(-32032, "ERR_AUDIT");
              return;
            }
            return send({
              items: host.history
                ? [
                    {
                      direction: args.direction,
                      method: "node.status",
                      subject: "sub_0000000000000001",
                      request_id: "",
                      seq: args.direction === "inbound" ? 1 : 2,
                      duration: 42,
                      utc: new Date().toISOString(),
                      result: "OK",
                    },
                  ]
                : [],
              next_cursor: null,
            });
          case "requestInvite":
            if (host.rejectNetwork) return fail(-32002, "ERR_TIMEOUT");
            host.mode = args.mode;
            host.phase = "waiting";
            return send({ panel: "closed" });
          case "requestPair":
            if (host.holdPair) {
              host.phase = "approval";
              host.latePair = () => send({ panel: "closed", target: "host" });
              return;
            }
            if (host.fault) return fail(...host.fault);
            host.phase = "paired";
            return send({ panel: "closed", target: "host" });
          case "applicationShown":
            return send(true);
          case "waitApplication":
            return setTimeout(() => send(false), 1900);
          case "requestApprove":
            host.phase = "sharing";
            return send({ panel: "closed" });
          case "requestServe":
          case "requestReject":
          case "requestCancelConnect":
          case "requestResume":
            host.phase = "idle";
            return send({ panel: "closed" });
          case "pause":
            host.phase = "paused";
            return send({ paused: true });
          case "readStatus": {
            const reply = () =>
              send({
                state: "OK",
                os: "linux",
                path: host.path,
                history: [42],
              });
            if (phase === "hold") {
              host.late = reply;
              return;
            }
            return reply();
          }
          case "runDoctor":
            return send({ state: "OK", tcp: "skipped", freeGiB: 12 });
          default:
            throw Error("unexpected " + op);
        }
      },
    };
  });
  await page.goto(address);
  const button = (name) =>
    page.getByRole("button", { name, exact: true }).first();
  const click = (name) => button(name).click();
  const wait = (text) =>
    page.getByText(text, { exact: false }).first().waitFor();
  const state = async (v) => {
    await page.evaluate((v) => Object.assign(window.fixture, v), v);
    await click("回查状态");
  };
  const messages = () => page.evaluate(() => window.fixture.messages);
  const shot = async (name) => {
    await page.evaluate(() => document.fonts.ready);
    const excess = await page.evaluate(() =>
      [
        ...document.querySelectorAll(
          "body,#app,main,header,aside,footer,.pane,.direction,.sessionFoot,.switch,.ops,.histName,button",
        ),
      ]
        .filter((x) => x.clientWidth && x.scrollWidth > x.clientWidth + 1)
        .map((x) => [x.className, x.scrollWidth, x.clientWidth]),
    );
    assert.deepEqual(excess, [], name + " " + JSON.stringify(excess));
    assert.equal(
      await page.locator("header .stop,header .primary").evaluate((x) => {
        const b = x.getBoundingClientRect();
        return (
          b.bottom <= innerHeight &&
          x.contains(
            document.elementFromPoint(b.x + b.width / 2, b.y + b.height / 2),
          )
        );
      }),
      true,
    );
    if (out)
      await page.screenshot({ path: join(out, "workbench", name + ".png") });
  };
  await wait("暂无连接记录");
  assert.equal(await button("局域网").getAttribute("aria-pressed"), "true");
  await click("复制 AI 安装提示词");
  await wait("已复制");
  const copy = await page.evaluate(() => window.fixture.copy);
  for (const word of [
    "SHA256SUMS",
    "--preview",
    "--apply",
    "--instance-dir",
    "host_status",
    "tools/list",
    "local",
  ])
    assert.ok(copy.includes(word));
  await page.evaluate(() => (window.fixture.deny = true));
  await click("复制 AI 安装提示词");
  await wait("复制失败");
  for (const light of [false, true]) {
    await page.evaluate(
      (value) => document.documentElement.classList.toggle("light", value),
      light,
    );
    const stop = page.locator("dialog .stop");
    assert.equal(await stop.isEnabled(), true);
    assert.equal(
      await stop.evaluate((el) => getComputedStyle(el).backgroundColor),
      "rgb(190, 18, 60)",
    );
  }
  await page.evaluate(() => document.documentElement.classList.remove("light"));
  assert.equal(await page.locator("textarea").inputValue(), copy);
  assert.equal(
    await page
      .locator("textarea")
      .evaluate(
        (t) =>
          t === document.activeElement && t.selectionEnd === t.value.length,
      ),
    true,
  );
  await page.keyboard.press("Escape");
  await click("跨网");
  assert.ok(
    !(await messages()).some(
      (r) => r.op.startsWith("request") || r.op === "prepareCross",
    ),
  );
  await page.evaluate(() => (window.fixture.rejectNetwork = true));
  await click("生成邀请");
  await wait("ERR_TIMEOUT");
  assert.equal(await button("跨网").getAttribute("aria-pressed"), "true");
  await shot("cross-error");
  await page.evaluate(() => (window.fixture.rejectNetwork = false));
  await click("生成邀请");
  await wait("跨网邀请已生成");
  assert.deepEqual(
    (await messages())
      .filter((m) => m.op === "requestInvite")
      .map((m) => m.args),
    [{ mode: "cross" }, { mode: "cross" }],
  );
  await click("取消邀请");
  await wait("分享方式");
  for (const fault of [
    [-32018, "ERR_PAIR_EXPIRED"],
    [-32016, "ERR_AUTH_FAILED"],
  ]) {
    await page.evaluate((v) => (window.fixture.fault = v), fault);
    await page.locator(".connect .mainBtn").click();
    await wait(fault[1]);
    await shot(fault[1]);
  }
  await page.evaluate(() => (window.fixture.fault = null));
  await page.locator(".connect .mainBtn").click();
  await wait("已连接主机");
  await click("体检");
  await wait("12 GiB");
  await page.keyboard.press("Escape");
  await click("断开");
  await wait("分享方式");
  await state({ phase: "pending" });
  await click("拒绝");
  await wait("分享方式");
  await state({ phase: "pending" });
  await click("核对指纹");
  await wait("正在分享本机");
  assert.equal(
    await page.locator(".endpoint b").first().innerText(),
    "visitor",
  );
  assert.equal(await page.locator(".cd").count(), 0);
  await click("结束分享");
  await wait("分享方式");
  for (const theme of ["dark", "light"]) {
    if (theme === "light") await click("切换主题");
    for (const [width, height] of [
      [1280, 800],
      [960, 640],
      [720, 460],
      [480, 640],
      [360, 540],
    ]) {
      await page.setViewportSize({ width, height });
      for (const [i, phase, text, path = "relay"] of [
        [1, "idle", "暂无连接记录"],
        [0, "idle", "我连接的主机"],
        [2, "paired", "EasyTier 中继"],
        [3, "pending", "收到访问申请"],
        [6, "restricted", "本机分享不可用"],
        [7, "paired", "UDP 直连", "udp"],
        [8, "paired", "路径未知", "unknown"],
        [9, "sharing", "正在分享本机"],
      ]) {
        await state({ phase, path, history: i !== 1 });
        await wait(text);
        if (phase === "paired") {
          await wait("状态调用耗时 42 ms");
          assert.equal(
            await page.locator(".endpoint b").first().innerText(),
            "local-pc",
          );
        }
        if (phase === "restricted")
          assert.equal(await button("本机分享不可用").isDisabled(), true);
        if (phase === "pending")
          assert.match(
            await page.locator(".cd").innerText(),
            /^01:[12][0-9]|01:30/,
          );
        await shot(theme + "-" + width + "-" + i);
      }
      if (width === 1280 || width === 480) {
        for (const [phase, label, hint] of [
          ["offering", "请核对双方指纹", "请在原生窗口确认身份"],
          ["joining", "正在建立跨网连接", "连接建立后将申请只读访问"],
          ["approval", "等待对方批准", "对方批准后仅本轮只读"],
        ]) {
          await state({ phase });
          const progress = page.locator(".connect .field[role=status]");
          await progress.filter({ hasText: label }).waitFor();
          assert.equal(await progress.innerText(), label);
          assert.equal(await page.locator(".connect .hint").innerText(), hint);
          assert.equal(await button("取消连接").isEnabled(), true);
          assert.equal(await button("急停").isEnabled(), true);
          await shot(theme + "-" + width + "-" + phase);
        }
        await click("取消连接");
        await wait("粘贴对方发来的邀请");
        const queries = async () =>
          (await messages()).filter((m) => m.op === "readAudit").length;
        await wait("我连接的主机");
        const before = await queries();
        await click("急停");
        await wait("急停期间暂停查询");
        await wait("ERR_REMOTE_PAUSED");
        await click("回查状态");
        await page.locator("#feedback").filter({ hasText: "已急停" }).waitFor();
        const recent = page.locator('section[aria-label="最近连接"]');
        await recent.scrollIntoViewIfNeeded();
        await shot(theme + "-" + width + "-paused");
        assert.equal(
          await page.getByText("记录读取失败", { exact: false }).count(),
          0,
        );
        await click("全部记录");
        await wait("急停期间暂停查询");
        await click("工作台");
        await wait("急停期间暂停查询");
        assert.equal(await queries(), before);
        await click("本机恢复");
        await click("申请恢复");
        await wait("我连接的主机");
        assert.ok((await queries()) > before);
        assert.equal(await page.locator(".sessionPane").count(), 0);
        await recent.scrollIntoViewIfNeeded();
        await shot(theme + "-" + width + "-recovered");
        await page.locator("main").evaluate((e) => (e.scrollTop = 0));
      }
      console.log("PASS", theme, width, height);
    }
  }
  await state({ phase: "idle", auditError: true });
  await page
    .locator(".desk [role=alert]")
    .filter({ hasText: "记录读取失败 · ERR_AUDIT" })
    .waitFor();
  await page.locator(".desk [role=alert]").scrollIntoViewIfNeeded();
  await shot("audit-error");
  await state({ auditError: false, holdPair: true });
  await wait("我连接的主机");
  await click("粘贴邀请并连接");
  await click("回查状态");
  await wait("等待对方批准");
  await click("取消连接");
  await wait("粘贴对方发来的邀请");
  await page.evaluate(() => window.fixture.latePair());
  await page.waitForTimeout(100);
  assert.equal(await page.locator(".sessionPane").count(), 0);
  await state({ holdAudit: true });
  await page.waitForFunction(() => !!window.fixture.lateAudit);
  await state({ phase: "paused" });
  await wait("急停期间暂停查询");
  await page.evaluate(() => {
    window.fixture.holdAudit = false;
    window.fixture.holdPair = false;
    window.fixture.lateAudit();
  });
  await click("本机恢复");
  await click("申请恢复");
  await wait("我连接的主机");
  assert.equal(await page.locator(".desk [role=alert]").count(), 0);
  console.log(
    "PASS phase copy, paused audit suppression and recovery, live audit error, stale pairing and audit",
  );
  await state({ phase: "hold" });
  await page.waitForFunction(() => !!window.fixture.late);
  await click("急停");
  await wait("连接已暂停");
  assert.equal((await messages()).find((m) => m.op === "pause").channel, "S");
  await page.evaluate(() => window.fixture.late());
  await click("本机恢复");
  await click("申请恢复");
  await wait("分享方式");
  assert.equal(await page.locator(".sessionPane").count(), 0);
  assert.deepEqual(failures, []);
  console.log(
    "PASS mock native bridge, restricted state, explicit mode, timeouts, fingerprint refusal, expiry, request/deny/approve/end, routes, clipboard stub, late status and stop",
  );
} finally {
  await browser.close();
}
