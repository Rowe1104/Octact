// The packaged UI talks only to this in-memory A-channel fixture. No real
// clipboard, system preferences, installer, browser launch or GitHub traffic.
import { chromium } from "playwright-core";
import assert from "node:assert/strict";
import { readFileSync, mkdirSync } from "node:fs";
import { join } from "node:path";

const url = "https://octact.invalid/index.html";
const html = readFileSync("dist/workbench.html", "utf8")
  .replaceAll("OCTACT_DOCUMENT_TOKEN", "n".repeat(43))
  .replace(
    "OCTACT_RUNTIME_CONFIG",
    JSON.stringify({ addr: "127.0.0.1:23456", token: "t".repeat(43) }),
  );
const output = process.env.OCTACT_EVIDENCE;
if (output) mkdirSync(join(output, "preferences"), { recursive: true });
const browser = await chromium.launch({
  channel: "chrome",
  executablePath: process.env.CHROME_PATH,
  args: [
    "--disable-sync",
    "--disable-background-networking",
    "--disable-component-update",
  ],
});
const errors = [];
async function load({
  shell = "windows",
  locale = "zh-CN",
  theme = "dark",
  scale = 1,
  width = 1000,
  height = 700,
  prefs = {},
  hostCount = 0,
} = {}) {
  const page = await browser.newPage({
    viewport: { width, height },
    deviceScaleFactor: scale,
    reducedMotion: "reduce",
  });
  page.setDefaultTimeout(4500);
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (e) => {
    if (e.type() === "error") errors.push(e.text());
  });
  await page.route("**/*", (r) => {
    if (r.request().url() !== url) {
      errors.push("external request");
      return r.abort();
    }
    return r.fulfill({ contentType: "text/html; charset=utf-8", body: html });
  });
  await page.clock.install();
  await page.addInitScript(
    ({ shell, theme, locale, prefs, hostCount }) => {
      localStorage.setItem("octact.locale", locale);
      const cfg = {
        name: "Lab",
        theme,
        configured_listen: "127.0.0.1:0",
        listen_addr: "127.0.0.1:0",
        mesh_name: "test",
        mesh_secret_set: false,
        easytier_enabled: false,
        easytier_connected: false,
        tray_supported: true,
        relay_peers: [],
      };
      const state = {
        revision: 1,
        autostart: false,
        autostart_access: "ok",
        auto_check: true,
        activity: "idle",
        update_prompt: false,
        star_prompt: false,
        auto_check_prompt: false,
        ...prefs,
      };
      const update = {
        revision: 1,
        state: "idle",
        current: "v0.5.0",
        immutable_unverified: false,
        installer_started: false,
        downloaded_bytes: 0,
        total_bytes: 0,
        bytes_per_sec: 0,
        percent: 0,
      };
      const seen = (window.seen = []);
      const wait = (window.hold = {});
      const once = (window.fail = {});
      const reply = (window.reply = {});
      Object.defineProperty(navigator, "clipboard", {
        value: {
          writeText: async (text) => {
            window.copied = text;
          },
        },
      });
      let hidden = false;
      Object.defineProperty(document, "hidden", { get: () => hidden });
      window.hide = (value) => {
        hidden = value;
        document.dispatchEvent(new Event("visibilitychange"));
      };
      let receive;
      function emit(packet) {
        const data = JSON.stringify({ v: 1, nonce: "n".repeat(43), ...packet });
        if (shell === "windows") receive({ data });
        else window.postMessage(data, location.origin);
      }
      window.push = (fields) => {
        Object.assign(state, fields, { revision: state.revision + 1 });
        emit({ event: "window:preferences", result: state });
      };
      window.stale = () =>
        emit({
          event: "window:preferences",
          result: {
            ...state,
            revision: 0,
            activity: "busy",
            autostart: false,
            auto_check: true,
          },
        });
      window.update = (fields) => {
        Object.assign(update, fields, { revision: update.revision + 1 });
        emit({ event: "window:update", result: update });
      };
      const channel = {
        addEventListener(_, fn) {
          receive = fn;
        },
        postMessage(raw) {
          if (raw.startsWith("W")) return;
          const { id, nonce, authorization, url, args } = JSON.parse(
            raw.slice(1),
          );
          if (
            raw[0] !== "A" ||
            nonce !== "n".repeat(43) ||
            authorization !== "Bearer " + "t".repeat(43)
          )
            throw Error("unexpected envelope");
          const op = url.split("/").pop();
          seen.push([op, args]);
          const respond = () => {
            const send = (result) => emit({ id, result });
            if (once[op]) {
              emit({ id, error: { code: once[op] } });
              delete once[op];
              return;
            }
            switch (op) {
              case "settings":
                return send(cfg);
              case "hosts_list":
                return send([
                  {
                    node_id: "local",
                    alias: "Lab",
                    online: true,
                    connection: "local",
                    status: {
                      name: "Lab",
                      os: shell,
                      arch: "amd64",
                      version: "v0.5.0",
                    },
                  },
                  ...Array.from({ length: hostCount }, (_, i) => ({
                    node_id: String(i + 1).repeat(64),
                    alias: "Lab-" + (i + 1),
                    online: true,
                    os: "linux",
                    arch: "amd64",
                    connection: "quic",
                    network_scope: "lan",
                    transport_protocol: "quic",
                    latency_ms: 3,
                  })),
                ]);
              case "window:preferences-status":
                return send(state);
              case "window:set-autostart":
                window.push({ autostart: args.enabled });
                return send(state);
              case "window:set-auto-check":
                window.push({
                  auto_check: args.enabled,
                  auto_check_prompt: false,
                  update_prompt: false,
                });
                return send(state);
              case "window:open-github":
                window.push({ star_prompt: false });
                return send(state);
              case "window:clipboard":
                window.copied = args.text;
                return send({ ok: true });
              case "window:snooze-update":
                window.push({ update_prompt: false });
                return send(state);
              case "window:claim-prompt":
                window.push({ [args.kind + "_prompt"]: false });
                return send(state);
              case "window:update-status":
              case "window:open-release":
                return send(update);
              case "window:update-check":
                window.update({ state: "checking", auto_checking: false });
                return send(update);
              case "window:update-download":
                window.update({ state: "downloading" });
                return send(update);
              case "window:update-cancel":
                window.update({ state: "error", error_code: "ERR_CANCELLED" });
                return send(update);
              case "window:update-install":
                window.update({ state: "installing" });
                return send(update);
              default:
                throw Error("unexpected action " + op);
            }
          };
          if (wait[op]) {
            delete wait[op];
            reply[op] = respond;
          } else respond();
        },
      };
      if (shell === "windows") window.chrome.webview = channel;
      else window.octactFrame = channel;
    },
    { shell, locale, theme, prefs, hostCount },
  );
  await page.goto(url, { timeout: 30000 });
  await page.locator("footer button:first-child:enabled").waitFor();
  return page;
}
const calls = (page, key) =>
  page.evaluate(
    (op) => window.seen.filter(([k]) => k === op).map(([, args]) => args),
    key,
  );
const settings = (page) => page.locator("footer button:first-child").click();
const card = (page) => page.locator(".desktop-prompt");
const panel = (page) => page.locator("#settings-update");
const button = (where, name) =>
  where.getByRole("button", { name, exact: true });
async function assertReachable(page, target, label) {
  const result = await target.evaluate((el) => {
    const box = el.getBoundingClientRect();
    const scroll = document
      .querySelector("main .scroll")
      .getBoundingClientRect();
    const prompt = document
      .querySelector(".desktop-prompt")
      .getBoundingClientRect();
    const hit = document.elementFromPoint(
      box.x + box.width / 2,
      box.y + box.height / 2,
    );
    return {
      separate: scroll.bottom <= prompt.top,
      visible: box.top >= scroll.top && box.bottom <= scroll.bottom + 1,
      clickable: el.contains(hit),
      promptVisible: prompt.bottom <= innerHeight && prompt.height > 0,
    };
  });
  assert.ok(
    Object.values(result).every(Boolean),
    label + " " + JSON.stringify(result),
  );
  await target.click({ trial: true });
  await card(page).waitFor();
}

async function openHostAction(page, target, field) {
  await target.click();
  await page.getByRole("dialog").locator(field).waitFor();
  await page.keyboard.press("Escape");
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await idle(page);
  assert.equal(
    await card(page).count(),
    0,
    "the handled invitation must not reappear",
  );
}

async function tabToPrompt(page) {
  for (let i = 0; i < 48; i++) {
    await page.keyboard.press("Tab");
    if (await card(page).locator(".prompt-heading button:focus").count())
      return;
  }
  assert.fail("Tab never reached the visible prompt");
}
async function idle(page) {
  await page.waitForTimeout(70);
  await page.clock.fastForward(5200);
  await page.waitForTimeout(90);
}
async function shot(page, name) {
  await page.evaluate(() => document.fonts.ready);
  const overflow = await page.evaluate(() =>
    Array.from(
      document.querySelectorAll(
        "main,.content,.scroll,.desktop-option,.prefs,.prefs .panel,.desktop-prompt,.project-links,.prompt-actions",
      ),
    )
      .filter((el) => el.scrollWidth > el.clientWidth + 1)
      .map((el) => el.className),
  );
  assert.deepEqual(overflow, [], name);
  assert.doesNotMatch(await page.locator("body").innerText(), /\uFFFD/);
  if (output)
    await page.screenshot({
      path: join(output, "preferences", name + ".png"),
      animations: "disabled",
    });
}
async function available(page, latest = "v0.6.0") {
  await page.evaluate((latest) => {
    window.update({
      state: "available",
      latest,
      release_notes: "## Octact\n- **Improved** updates · 改进更新体验",
      asset_name: "Octact-Setup.exe",
      sha256: "a".repeat(64),
    });
    window.push({ update_prompt: true, star_prompt: true });
  }, latest);
}
try {
  const revisit = await load({ locale: "en-US", width: 840, height: 640 });
  await available(revisit);
  await idle(revisit);
  await button(card(revisit), "Update now").click();
  await panel(revisit).locator("progress").waitFor();
  const original = await panel(revisit).elementHandle();
  assert.ok(original);
  await button(panel(revisit), "Cancel download").click();
  await button(panel(revisit), "Retry").click();
  await available(revisit);
  await revisit
    .locator(".settings-scroll")
    .evaluate((el) => (el.scrollTop = 0));
  await idle(revisit);
  await button(card(revisit), "Update now").focus();
  await revisit.keyboard.press("Enter");
  const cancel = button(panel(revisit), "Cancel download");
  await cancel.waitFor();
  await shot(revisit, "repeat-download");
  assert.ok(
    await original.evaluate(
      (el) => el.isConnected && document.activeElement === el,
    ),
    "repeat request lost panel or focus",
  );
  for (const item of [panel(revisit).locator("progress"), cancel]) {
    const visible = await item.evaluate((el) => {
      const rect = el.getBoundingClientRect(),
        clip = el.closest(".settings-scroll").getBoundingClientRect();
      return (
        rect.top >= clip.top &&
        rect.bottom <= clip.bottom &&
        el.contains(
          document.elementFromPoint(
            rect.x + rect.width / 2,
            rect.y + rect.height / 2,
          ),
        )
      );
    });
    assert.ok(visible, "download control outside scroll viewport");
  }
  const draft = revisit.getByLabel(/Local alias/);
  await draft.fill("未保存 · Draft");
  await revisit.evaluate(() =>
    window.update({ percent: 35, downloaded_bytes: 35, total_bytes: 100 }),
  );
  await cancel.focus();
  await revisit.keyboard.press("Space");
  await panel(revisit)
    .getByText(/Download cancelled/)
    .waitFor();
  assert.equal(await draft.inputValue(), "未保存 · Draft");
  assert.equal((await calls(revisit, "window:update-download")).length, 2);
  assert.deepEqual(await calls(revisit, "settings_update"), []);
  await revisit.close();
  console.log(
    "PASS second Update now restores panel focus, progress and cancellation without remounting or saving edits",
  );
  const adopt = await load({ locale: "en-US" });
  await settings(adopt);
  await adopt.evaluate(() =>
    window.update({ state: "checking", auto_checking: true }),
  );
  await button(panel(adopt), "Check for updates").click();
  await adopt.locator("#auto_check").click();
  await adopt.locator("#auto_check:enabled:not(:checked)").waitFor();
  assert.equal((await calls(adopt, "window:update-check")).length, 1);
  assert.equal(await button(panel(adopt), "Check for updates").count(), 0);
  await available(adopt);
  await button(panel(adopt), "Download update").waitFor();
  await adopt.close();
  console.log(
    "PASS manual adoption during automatic checking, then disable automatic",
  );
  const damaged = await load({
    locale: "en-US",
    prefs: { storage_error: "ERR_PREFERENCES", auto_check: false },
  });
  await settings(damaged);
  await damaged.locator("#auto_check:disabled").waitFor();
  await damaged.locator("#autostart:enabled").click();
  await damaged.locator("#autostart:checked").waitFor();
  await button(damaged, "Star on GitHub").click();
  assert.equal((await calls(damaged, "window:open-github")).length, 1);
  await damaged.evaluate(() => {
    window.push({ storage_error: undefined });
  });
  await damaged.locator("#auto_check:enabled").waitFor();
  await damaged.evaluate(() =>
    window.push({ storage_error: "ERR_PREFERENCES_WRITE", auto_check: false }),
  );
  await damaged.locator("#auto_check:disabled").waitFor();
  await damaged.getByText("ERR_PREFERENCES_WRITE", { exact: true }).waitFor();
  await damaged.getByText(/Check write access and disk space/).waitFor();
  await damaged.locator("#autostart:enabled").waitFor();
  await damaged
    .getByText("Desktop preferences not saved", { exact: true })
    .waitFor();
  assert.equal(
    await damaged.getByText("All changes saved", { exact: true }).count(),
    0,
  );
  await shot(damaged, "preferences-write-failure");
  await damaged.close();
  const page = await load();
  await settings(page);
  const startup = page.getByRole("switch", { name: "开机自启动" });
  const auto = page.getByRole("switch", { name: "自动检查更新" });
  const alias = page.getByLabel(/本机别名|Local alias/);
  assert.ok(!(await startup.isChecked()) && (await auto.isChecked()));
  await alias.fill("实验室 · Draft");
  await page.evaluate(() => {
    window.hold["window:set-autostart"] = true;
  });
  await startup.focus();
  await page.keyboard.press("Space");
  await page.locator('#autostart:disabled[aria-busy="true"]').waitFor();
  await startup.evaluate((el) => el.click());
  await page.locator(".desktop-option .oct-spinner").waitFor();
  await auto.click();
  await page.locator("#auto_check:enabled:not(:checked)").waitFor();
  await page.evaluate(() => window.reply["window:set-autostart"]());
  await page.locator("#autostart:checked:enabled").waitFor();
  await page.evaluate(() => window.stale());
  await page.waitForTimeout(70);
  assert.ok((await startup.isChecked()) && !(await auto.isChecked()));
  assert.deepEqual(await calls(page, "window:set-autostart"), [
    { enabled: true },
  ]);
  assert.deepEqual(await calls(page, "window:set-auto-check"), [
    { enabled: false },
  ]);
  assert.deepEqual(await calls(page, "settings_update"), []);
  assert.equal(await alias.inputValue(), "实验室 · Draft");
  await page.evaluate(() => {
    window.fail["window:set-auto-check"] = "ERR_PREFERENCES";
  });
  await auto.click();
  await panel(page)
    .getByText(/ERR_PREFERENCES/)
    .waitFor();
  assert.ok(!(await auto.isChecked()));
  await button(page, "English").click();
  await panel(page)
    .getByText(/Could not save desktop preferences/)
    .waitFor();
  assert.equal(await alias.inputValue(), "实验室 · Draft");
  await page.evaluate(() => window.push({ autostart_access: "denied" }));
  await page.locator("#autostart:disabled").waitFor();
  await page.evaluate(() => {
    window.push({ autostart_access: "ok" });
    window.fail["window:set-autostart"] = "ERR_AUTOSTART";
    window.fail["window:preferences-status"] = "ERR_UNAVAILABLE";
  });
  await page.locator("#autostart:enabled").click();
  await page.getByText(/ERR_AUTOSTART/).waitFor();
  await page.locator("#auto_check:disabled").waitFor();
  await shot(page, "preferences-readback-failure-en");
  await button(panel(page), "Reload settings").click();
  await page.locator("#autostart:enabled:checked").waitFor();
  assert.equal((await calls(page, "window:set-autostart")).length, 2);
  assert.deepEqual(await calls(page, "settings_update"), []);
  await button(panel(page), "Check for updates").click();
  await panel(page).getByText("Checking for updates…").waitFor();
  assert.deepEqual(await calls(page, "window:update-check"), [{}]);
  await page.evaluate(() =>
    window.push({ autostart_access: "ok", auto_check: true }),
  );
  await available(page);
  await idle(page);
  assert.equal(await card(page).count(), 0, "dirty draft");
  await button(page, "Discard").click();
  await alias.focus();
  await idle(page);
  assert.equal(await card(page).count(), 0, "editing");
  await page.locator("nav button:first-child").click();
  await page.evaluate(() => window.hide(true));
  await idle(page);
  assert.equal(await card(page).count(), 0, "hidden");
  await page.evaluate(() => {
    window.hide(false);
    window.push({ activity: "busy" });
  });
  await idle(page);
  assert.equal(await card(page).count(), 0, "active task");
  await page.evaluate(() => {
    window.push({ activity: "idle" });
    const dialog = document.createElement("dialog");
    document.body.appendChild(dialog);
    dialog.showModal();
  });
  await idle(page);
  assert.equal(await card(page).count(), 0, "other dialog");
  await page.evaluate(() => document.querySelector("dialog").remove());
  await idle(page);
  await card(page)
    .getByText(/Improved updates/)
    .waitFor();
  assert.deepEqual(await calls(page, "window:claim-prompt"), []);
  assert.deepEqual(await calls(page, "window:update-download"), []);
  await button(card(page), "Release notes").click();
  assert.deepEqual(await calls(page, "window:open-release"), [{}]);
  await button(card(page), "Remind me in 24 hours").click();
  await card(page).waitFor({ state: "hidden" });
  await page.evaluate(() => {
    window.hide(true);
    window.hide(false);
  });
  await idle(page);
  assert.equal(await card(page).count(), 0, "snoozed");
  await page.locator(".update-dot").waitFor();
  assert.deepEqual(await calls(page, "window:snooze-update"), [
    { version: "v0.6.0" },
  ]);
  await available(page, "v0.6.1");
  await idle(page);
  await button(card(page), "Update now").click();
  await button(panel(page), "Cancel download").click();
  await panel(page)
    .getByText(/Download cancelled/)
    .waitFor();
  await available(page);
  await button(panel(page), "Download update").click();
  await page.evaluate(() => window.update({ state: "ready", percent: 100 }));
  await button(page, "Restart later").click();
  assert.deepEqual(await calls(page, "window:update-install"), []);
  const install = button(panel(page), "Install & restart");
  for (const activity of ["busy", "unknown"]) {
    await page.evaluate((value) => window.push({ activity: value }), activity);
    await page.waitForFunction(
      (blocked) =>
        document.querySelector(".update-actions .primary")?.disabled ===
        blocked,
      activity === "unknown",
    );
  }
  await page.evaluate(() => window.push({ activity: "idle" }));
  await install.click();
  await shot(page, "restart-confirmation-en");
  await page.keyboard.press("Escape");
  assert.deepEqual(await calls(page, "window:update-install"), []);
  await install.click();
  await page.evaluate(() => window.push({ activity: "busy" }));
  await page.getByRole("dialog").waitFor({ state: "hidden" });
  await page.evaluate(() => window.push({ activity: "idle" }));
  await install.click();
  await button(page.getByRole("dialog"), "Install & restart").click();
  assert.deepEqual(await calls(page, "window:update-install"), [{ peers: [] }]);
  await page.close();
  console.log(
    "PASS independent saves, readback, stale push, draft, hidden/busy/modal gates, snooze, new version, download, cancel, restart confirmation",
  );

  const legacy = await load({
    prefs: { auto_check: false, auto_check_prompt: true, star_prompt: true },
  });
  await legacy.evaluate(() => window.hide(true));
  await idle(legacy);
  assert.deepEqual(await calls(legacy, "window:claim-prompt"), []);
  await legacy.evaluate(() => window.hide(false));
  await idle(legacy);
  await card(legacy).getByText("开启自动检查更新？").waitFor();
  assert.deepEqual(await calls(legacy, "window:claim-prompt"), [
    { kind: "auto_check" },
  ]);
  await shot(legacy, "legacy-opt-in-zh");
  await button(card(legacy), "开启").click();
  await card(legacy).waitFor({ state: "hidden" });
  await idle(legacy);
  assert.equal(await card(legacy).count(), 0, "do not chain Star after opt-in");
  await settings(legacy);
  await legacy.locator("#auto_check:checked").waitFor();
  assert.deepEqual(await calls(legacy, "window:set-auto-check"), [
    { enabled: true },
  ]);
  await legacy.close();

  const failed = await load({ prefs: { star_prompt: true } });
  await failed.evaluate(() => {
    window.fail["window:claim-prompt"] = "ERR_BUSY";
  });
  await idle(failed);
  await idle(failed);
  assert.equal(await card(failed).count(), 0);
  assert.deepEqual(await calls(failed, "window:claim-prompt"), [
    { kind: "star" },
  ]);
  await failed.close();

  const star = await load({
    shell: "linux",
    locale: "en-US",
    theme: "light",
    prefs: { star_prompt: true },
  });
  await star.evaluate(() => {
    window.hold["window:claim-prompt"] = true;
  });
  await idle(star);
  assert.equal(await card(star).count(), 0);
  await star.evaluate(() => {
    window.hide(true);
    window.reply["window:claim-prompt"]();
  });
  await idle(star);
  assert.equal(await card(star).count(), 0);
  await star.evaluate(() => window.hide(false));
  await idle(star);
  await card(star)
    .getByText(/If Octact has helped you/)
    .waitFor();
  assert.equal(await star.locator("dialog[open]").count(), 0);
  assert.equal(await card(star).locator(":focus").count(), 0);
  assert.equal(await button(card(star), "Copy link").count(), 0);
  await star.evaluate(() => {
    window.fail["window:open-github"] = "ERR_UPDATE_OPEN";
  });
  await button(card(star), "Go to GitHub").click();
  await star
    .locator(".toast")
    .getByText(/ERR_UPDATE_OPEN/)
    .waitFor();
  await idle(star);
  assert.equal(await card(star).count(), 0);
  await settings(star);
  const about = star.locator("#settings-about");
  await star.evaluate(() => {
    window.fail["window:clipboard"] = "ERR_UNAVAILABLE";
  });
  await button(about, "Copy link").click();
  await star.locator("dialog[open] textarea").waitFor();
  assert.equal(
    await star.locator("dialog[open] textarea").inputValue(),
    "https://github.com/Rowe1104/Octact",
  );
  await star.keyboard.press("Escape");
  await star.getByRole("dialog").waitFor({ state: "hidden" });
  await button(about, "Copy link").click();
  assert.equal(
    await star.evaluate(() => window.copied),
    "https://github.com/Rowe1104/Octact",
  );
  await button(about, "Star on GitHub").click();
  assert.deepEqual(await calls(star, "window:open-github"), [{}, {}]);
  assert.deepEqual(await calls(star, "window:claim-prompt"), [
    { kind: "star" },
  ]);
  await star.close();
  console.log(
    "PASS one-shot claims, hidden during claim, priority, no replay, clipboard and fixed GitHub retry",
  );

  for (const [scale, width, height, locale, theme] of [
    [1, 1194, 659, "zh-CN", "dark"],
    [1.25, 1000, 700, "en-US", "light"],
    [1.5, 720, 480, "zh-CN", "light"],
    [2, 720, 480, "en-US", "dark"],
    [2, 390, 640, "en-US", "light"],
  ]) {
    const p = await load({
      scale,
      width,
      height,
      locale,
      theme,
      prefs: { star_prompt: true },
    });
    const key = locale + "-" + theme + "-" + width + "-" + scale;
    const en = locale === "en-US";
    await idle(p);
    const visit = button(card(p), en ? "Go to GitHub" : "前往 GitHub");
    const decline = button(card(p), en ? "Don’t remind me again" : "不再提醒");
    await visit.waitFor();
    assert.equal(await card(p).locator(".prompt-actions button").count(), 2);
    const addFirst = p.locator(".empty .primary");
    await assertReachable(p, addFirst, key + " Star");
    await shot(p, "star-" + key);
    await tabToPrompt(p);
    await p.keyboard.press("Tab");
    assert.ok(await decline.evaluate((el) => el === document.activeElement));
    await p.keyboard.press("Tab");
    assert.ok(await visit.evaluate((el) => el === document.activeElement));
    if (width === 720) {
      await p.keyboard.press("Shift+Tab");
      await p.keyboard.press("Enter");
    } else if (width === 390) {
      await button(card(p), en ? "Close" : "关闭").click();
    } else await p.keyboard.press("Escape");
    await idle(p);
    assert.equal(await card(p).count(), 0);
    assert.deepEqual(await calls(p, "window:open-github"), []);
    await available(p);
    await idle(p);
    await card(p)
      .getByText(/v0.6.0/)
      .waitFor();
    await assertReachable(p, addFirst, key + " update");
    await shot(p, "update-" + key);
    await button(
      card(p),
      locale === "en-US" ? "Remind me later" : "稍后再说",
    ).click();
    await card(p).waitFor({ state: "hidden" });
    await settings(p);
    await p.locator("#autostart:enabled").waitFor();
    assert.deepEqual(
      await p
        .locator(".settings-options > *")
        .evaluateAll((rows) =>
          rows.map((row) => row.querySelector("input")?.id ?? "segment"),
        ),
      ["segment", "segment", "autostart", "segment"],
    );
    await shot(p, "general-" + key);
    await p.locator(".settings-scroll").evaluate((el) => {
      el.scrollTop = el.scrollHeight;
    });
    await shot(p, "about-" + key);
    assert.deepEqual(await calls(p, "window:claim-prompt"), [{ kind: "star" }]);
    await p.close();
  }
  for (const [width, height, locale, hostCount] of [
    [720, 480, "zh-CN", 0],
    [390, 640, "en-US", 0],
    [720, 480, "en-US", 6],
    [390, 640, "zh-CN", 6],
    [1194, 659, "zh-CN", 6],
  ]) {
    const p = await load({
      width,
      height,
      locale,
      hostCount,
      theme: locale === "en-US" ? "light" : "dark",
      prefs: hostCount
        ? { star_prompt: true }
        : { auto_check: false, auto_check_prompt: true },
    });
    await idle(p);
    await card(p).waitFor();
    const target = hostCount
      ? p.locator(".host-open").last()
      : p.locator(".empty .primary");
    const name =
      (hostCount ? "hosts-star-" : "empty-auto-check-") + locale + "-" + width;
    if (hostCount) {
      await p.locator(".hero button.primary").focus();
      await tabToPrompt(p);
      await p.keyboard.press("Shift+Tab");
      assert.ok(
        await p
          .locator(".host-probe")
          .last()
          .evaluate((el) => el === document.activeElement),
      );
      await target.scrollIntoViewIfNeeded();
    }
    await assertReachable(p, target, name);
    await shot(p, name);
    await openHostAction(p, target, hostCount ? "h2" : "textarea[name=code]");
    assert.deepEqual(await calls(p, "window:claim-prompt"), [
      { kind: hostCount ? "star" : "auto_check" },
    ]);
    await p.close();
  }
  console.log(
    "PASS empty and populated host actions open the intended dialogs, Tab traverses filters and reaches the prompt, no repeated claim",
  );
  console.log(
    "PASS 100/125/150/200% scaling, narrow windows, both themes, locales, keyboard and reduced motion",
  );
} finally {
  await browser.close();
}
assert.deepEqual(errors, []);
