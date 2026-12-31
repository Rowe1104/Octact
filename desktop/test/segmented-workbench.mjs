// Exercise the shared matte SegmentedControl and Audit layout stability in the
// strict-CSP native workbench across Settings and Audit: first-mount stability,
// alignment, click/keyboard/drag/cancel semantics, rapid reversals, disabled
// slots, Audit scrollbar/column stability, resize/DPI/locale/theme sync, and
// reduced motion.
import { mkdirSync, readFileSync } from "node:fs";
import { join } from "node:path";
import assert from "node:assert/strict";
import { chromium } from "playwright-core";

const address = "https://octact.invalid/index.html";
const out = process.env.OCTACT_EVIDENCE || "";
if (out) mkdirSync(join(out, "segmented"), { recursive: true });

const html = readFileSync("dist/workbench.html", "utf8")
  .replaceAll("OCTACT_DOCUMENT_TOKEN", "n".repeat(43))
  .replace(
    "OCTACT_RUNTIME_CONFIG",
    JSON.stringify({ addr: "127.0.0.1:23456", token: "t".repeat(43) }),
  );

const browser = await chromium.launch({
  channel: "chrome",
  executablePath: process.env.CHROME_PATH,
  args: ["--disable-background-networking", "--disable-sync"],
});

async function thumbMatchesActive(groupLocator, label, tolerance = 1.5) {
  const result = await groupLocator.evaluate((el) => {
    const thumb = el.querySelector(".segment-thumb");
    const active = el.querySelector('button[aria-pressed="true"]');
    if (!thumb || !active) return { ok: false, reason: "missing nodes" };
    const trackRect = el.getBoundingClientRect();
    const activeRect = active.getBoundingClientRect();
    const thumbRect = thumb.getBoundingClientRect();
    const cs = getComputedStyle(thumb);
    return {
      ok: true,
      ready: el.dataset.ready,
      motion: el.dataset.motion,
      expectedLeft: activeRect.left - trackRect.left - el.clientLeft,
      expectedWidth: activeRect.width,
      actualLeft: thumbRect.left - trackRect.left - el.clientLeft,
      actualWidth: thumbRect.width,
      varX: thumb.style.getPropertyValue("--seg-x"),
      varW: thumb.style.getPropertyValue("--seg-w"),
      opacity: cs.opacity,
    };
  });
  assert.equal(result.ok, true, `${label}: missing thumb or active button`);
  assert.equal(result.ready, "true", `${label}: track not marked ready`);
  assert.equal(result.opacity, "1", `${label}: thumb not visible`);
  assert.ok(
    Math.abs(result.actualLeft - result.expectedLeft) <= tolerance,
    `${label}: thumb left ${result.actualLeft} vs active ${result.expectedLeft}`,
  );
  assert.ok(
    Math.abs(result.actualWidth - result.expectedWidth) <= tolerance,
    `${label}: thumb width ${result.actualWidth} vs active ${result.expectedWidth}`,
  );
  return result;
}

try {
  const page = await browser.newPage({
    viewport: { width: 1194, height: 700 },
    reducedMotion: "no-preference",
  });
  const failures = [];
  page.setDefaultTimeout(5000);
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

  const preferences = {
    revision: 1,
    autostart: false,
    autostart_access: "ok",
    auto_check: true,
    activity: "idle",
    update_prompt: false,
    auto_check_prompt: false,
    star_prompt: false,
  };
  await page.addInitScript((preferences) => {
    localStorage.setItem("octact.locale", "zh-CN");
    const calls = (window.segCalls = []);
    const settings = {
      name: "Local Lab",
      listen_addr: "127.0.0.1:60801",
      configured_listen: "127.0.0.1:0",
      easytier_enabled: false,
      easytier_connected: false,
      mesh_name: "lab",
      mesh_secret_set: false,
      relay_peers: [],
      default_relays: ["tcp://relay.example:11010"],
      theme: "dark",
      close_behavior: "exit",
      tray_supported: true,
      inbound_peers: [],
      active_sessions: 0,
    };
    window.setTraySupport = (supported) => {
      settings.tray_supported = supported;
      window.postMessage(
        supported ? "window:tray:on" : "window:tray:off",
        location.origin,
      );
    };
    let receive;
    const now = Date.now();
    const auditRows = [
      {
        id: "a1",
        ts: new Date(now - 90_000).toISOString(),
        direction: "local",
        source: "ui",
        host: "local",
        action: "hosts_list",
        summary: "列出主机",
        duration_ms: 1,
        status: "ok",
        error_code: "",
      },
      {
        id: "a2",
        ts: new Date(now - 240_000).toISOString(),
        direction: "outbound",
        source: "mcp",
        host: "b".repeat(64),
        action: "settings_update",
        summary: "更新界面偏好设置",
        duration_ms: 42,
        status: "ok",
        error_code: "",
      },
      {
        id: "a3",
        ts: new Date(now - 600_000).toISOString(),
        direction: "inbound",
        source: "remote:" + "b".repeat(64),
        host: "local",
        action: "gui_capture",
        summary: "执行构建校验命令",
        duration_ms: 312,
        status: "error",
        error_code: "ERR_TIMEOUT",
      },
      ...Array.from({ length: 14 }, (_, idx) => ({
        id: `a-old-${idx + 1}`,
        ts: new Date(
          now - (idx < 7 ? (idx + 2) * 3_600_000 : (idx + 2) * 86_400_000),
        ).toISOString(),
        direction:
          idx % 3 === 0 ? "outbound" : idx % 3 === 1 ? "inbound" : "local",
        source:
          idx % 3 === 1
            ? "remote:" + "c".repeat(64)
            : idx % 3 === 0
              ? "mcp"
              : "cli",
        host: idx % 3 === 0 ? "d".repeat(64) : "local",
        action:
          idx === 10
            ? "settings_update"
            : idx === 11
              ? "fs_transfer"
              : "process_list",
        summary:
          idx === 11 ? "跨机传输较长路径构建产物并校验完整性" : "列出进程",
        duration_ms: 12 + idx * 17,
        status: idx === 12 ? "error" : "ok",
        error_code: idx === 12 ? "ERR_NODE_UNREACHABLE" : "",
      })),
    ];
    window.chrome = {
      webview: {
        addEventListener(_, listener) {
          receive = listener;
        },
        postMessage(raw) {
          const m = JSON.parse(raw.slice(1));
          if (raw[0] === "W") return;
          const op = m.url.startsWith("window:")
            ? m.url
            : m.url.split("/").pop();
          calls.push([op, m.args]);
          const send = (result) =>
            receive({
              data: JSON.stringify({
                v: 1,
                id: m.id,
                nonce: m.nonce,
                result,
              }),
            });
          if (op === "window:preferences-status") return send(preferences);
          if (op === "window:update-status") {
            return send({
              revision: 1,
              current: "v0.4.0",
              state: "up_to_date",
              immutable_unverified: false,
              installer_started: false,
              downloaded_bytes: 0,
              total_bytes: 0,
              percent: 0,
              bytes_per_sec: 0,
            });
          }
          if (op === "settings") return send({ ...settings });
          if (op === "settings_update") {
            Object.assign(settings, m.args);
            return send({ ...settings });
          }
          if (op === "hosts_list") {
            return send([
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
                },
              },
            ]);
          }
          if (op === "audit_query") {
            const sinceMs = m.args?.since ? Date.parse(m.args.since) : 0;
            return send(
              sinceMs
                ? auditRows.filter((r) => Date.parse(r.ts) >= sinceMs)
                : auditRows,
            );
          }
          if (op === "integration_status") {
            return send({
              clients: [],
              tools: [],
              resources: [],
              prompts: [],
              skills: [],
              ai_install_prompt: "prompt",
            });
          }
          send({ ok: true });
        },
      },
    };
  }, preferences);

  await page.goto(address, { timeout: 30000 });
  await page.getByText("本机服务运行中").waitFor();

  // 1. Navigate to Settings and verify zero fly-in on mount + exact right/left alignment of all 3 rows.
  await page.getByTitle("设置", { exact: true }).click();
  const themeGroup = page.getByRole("group", { name: "外观主题" });
  const langGroup = page.getByRole("group", { name: "语言" });
  const closeGroup = page.getByRole("group", { name: "关闭窗口行为" });
  await themeGroup.waitFor();

  for (const [label, group] of [
    ["settings-theme-mount", themeGroup],
    ["settings-lang-mount", langGroup],
    ["settings-close-mount", closeGroup],
  ]) {
    const m = await thumbMatchesActive(group, label);
    assert.equal(
      m.motion,
      "instant",
      `${label}: flew in instead of instant mount`,
    );
  }

  const aligned = await page.evaluate(() => {
    const groups = Array.from(
      document.querySelectorAll(".settings-options .segment"),
    ).map((el) => el.getBoundingClientRect());
    const listen = document
      .querySelector(".settings-pair label:nth-child(2) input")
      .getBoundingClientRect();
    return {
      lefts: groups.map((g) => g.left),
      rights: groups.map((g) => g.right),
      widths: groups.map((g) => g.width),
      listenLeft: listen.left,
      listenRight: listen.right,
    };
  });
  assert.equal(aligned.widths.length, 3);
  assert.ok(
    Math.max(...aligned.lefts) - Math.min(...aligned.lefts) <= 1,
    `left edges misaligned: ${JSON.stringify(aligned.lefts)}`,
  );
  assert.ok(
    Math.max(...aligned.rights) - Math.min(...aligned.rights) <= 1,
    `right edges misaligned: ${JSON.stringify(aligned.rights)}`,
  );
  assert.ok(
    Math.abs(aligned.rights[0] - aligned.listenRight) <= 1.5,
    `settings tracks right ${aligned.rights[0]} vs listen input right ${aligned.listenRight}`,
  );

  // Compact 720x480 zh-CN check: no truncated segment labels and accurate thumb metrics.
  await page.setViewportSize({ width: 720, height: 480 });
  await page.waitForTimeout(80);
  const clippedCompact = await page.evaluate(() =>
    Array.from(document.querySelectorAll(".settings-options .segment-label"))
      .filter((el) => el.scrollWidth > el.clientWidth + 1)
      .map((el) => el.textContent),
  );
  assert.deepEqual(
    clippedCompact,
    [],
    `compact 720x480 clipped labels: ${JSON.stringify(clippedCompact)}`,
  );
  await thumbMatchesActive(themeGroup, "settings-compact-zh-theme");
  await thumbMatchesActive(langGroup, "settings-compact-zh-lang");
  await thumbMatchesActive(closeGroup, "settings-compact-zh-close");
  await page.setViewportSize({ width: 1194, height: 700 });
  await page.waitForTimeout(80);

  // 2. Clicking already-selected theme or language fires ZERO redundant updates.
  const themeUpdatesBefore = await page.evaluate(
    () => window.segCalls.filter(([op]) => op === "settings_update").length,
  );
  await themeGroup.getByRole("button", { name: "深色", exact: true }).click();
  await page.waitForTimeout(80);
  assert.equal(
    await page.evaluate(
      () => window.segCalls.filter(([op]) => op === "settings_update").length,
    ),
    themeUpdatesBefore,
    "clicking active theme fired duplicate settings_update",
  );

  // 3. Keyboard Tab focus visibility (neutral non-blue highlight on active option,
  // zero focus outline on mouse click) + Arrow/Home/End navigation with roving tabIndex.
  const activeCloseBtn = closeGroup.locator('button[aria-pressed="true"]');
  assert.equal(await activeCloseBtn.getAttribute("tabindex"), "0");
  assert.equal(
    await closeGroup
      .locator('button[aria-pressed="false"]')
      .getAttribute("tabindex"),
    "-1",
  );
  // Click an option with mouse: must NOT show blue outline or keyboard focus fill.
  const activeLangBtn = langGroup.locator('button[aria-pressed="true"]');
  await activeLangBtn.click();
  const mouseStyle = await activeLangBtn.evaluate((el) => {
    const cs = getComputedStyle(el);
    return {
      outlineStyle: cs.outlineStyle,
      bg: cs.backgroundColor,
      shadow: cs.boxShadow,
    };
  });
  assert.equal(
    mouseStyle.outlineStyle,
    "none",
    "mouse click must have no outline",
  );
  assert.equal(
    mouseStyle.bg,
    "rgba(0, 0, 0, 0)",
    "mouse click active option stays pure matte",
  );
  assert.equal(
    mouseStyle.shadow,
    "none",
    "mouse click active option has no focus shadow",
  );

  // Startup is the next keyboard target between Language and On window close.
  await page.keyboard.press("Tab");
  assert.ok(
    await page
      .getByRole("switch", { name: "开机自启动" })
      .evaluate(
        (el) => document.activeElement === el && el.matches(":focus-visible"),
      ),
    "Tab must land focus-visible on the startup switch",
  );
  await page.keyboard.press("Tab");
  assert.equal(
    await activeCloseBtn.evaluate(
      (el) => document.activeElement === el && el.matches(":focus-visible"),
    ),
    true,
    "Tab must land focus-visible on active close behavior option",
  );
  const darkFocusStyle = await activeCloseBtn.evaluate((el) => {
    const cs = getComputedStyle(el);
    return {
      outlineStyle: cs.outlineStyle,
      bg: cs.backgroundColor,
      shadow: cs.boxShadow,
    };
  });
  assert.equal(
    darkFocusStyle.outlineStyle,
    "none",
    "keyboard focus uses neutral fill/inset, not blue outline",
  );
  assert.notEqual(
    darkFocusStyle.bg,
    "rgba(0, 0, 0, 0)",
    "active option must have visible neutral background distinction on keyboard Tab in dark mode",
  );
  assert.notEqual(
    darkFocusStyle.shadow,
    "none",
    "active option must have crisp neutral inner focus distinction on keyboard Tab in dark mode",
  );

  await page.keyboard.press("ArrowLeft");
  await closeGroup
    .locator('button[aria-pressed="true"]')
    .filter({ hasText: "最小化到系统托盘" })
    .waitFor();
  await page.waitForTimeout(380);
  await thumbMatchesActive(closeGroup, "settings-close-keyboard-left");
  await page.keyboard.press("End");
  await closeGroup
    .locator('button[aria-pressed="true"]')
    .filter({ hasText: "直接退出 Octact" })
    .waitFor();
  await page.waitForTimeout(380);
  await thumbMatchesActive(closeGroup, "settings-close-keyboard-end");

  // 4. Exit is forced while the tray is absent. Only restoration exposes the draft.
  const saveBtn = page.getByRole("button", { name: "保存设置", exact: true });
  const trayBtn = closeGroup.getByRole("button", {
    name: "最小化到系统托盘",
    exact: true,
  });
  const exitBtn = closeGroup.getByRole("button", {
    name: "直接退出 Octact",
    exact: true,
  });
  assert.equal(await exitBtn.getAttribute("aria-pressed"), "true");
  assert.equal(await saveBtn.isDisabled(), true);

  await page.evaluate(() => window.setTraySupport(false));
  await page
    .getByText("当前桌面环境未检测到系统托盘，关闭窗口将直接退出")
    .waitFor();
  await trayBtn.and(page.locator(":disabled")).waitFor();
  await exitBtn.focus();
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("Home");
  assert.equal(await exitBtn.getAttribute("aria-pressed"), "true");
  const trayRect = await trayBtn.boundingBox();
  const exitRect = await exitBtn.boundingBox();
  await page.mouse.move(
    exitRect.x + exitRect.width / 2,
    exitRect.y + exitRect.height / 2,
  );
  await page.mouse.down();
  await page.mouse.move(
    trayRect.x + trayRect.width / 2,
    trayRect.y + trayRect.height / 2,
    { steps: 8 },
  );
  assert.equal(await closeGroup.getAttribute("data-dragging"), "true");
  await page.mouse.up();
  assert.equal(await exitBtn.getAttribute("aria-pressed"), "true");

  await page.evaluate(() => window.setTraySupport(true));
  await trayBtn.and(page.locator(":enabled")).waitFor();
  assert.equal(
    await exitBtn.getAttribute("aria-pressed"),
    "true",
    "Exit must remain selected after tray support returns",
  );
  assert.equal(await trayBtn.getAttribute("aria-pressed"), "false");
  assert.equal(await saveBtn.isDisabled(), true);
  await thumbMatchesActive(closeGroup, "settings-close-after-tray-restore");
  console.log(
    "PASS disabled Tray: Exit selected and Save disabled after restore",
  );

  // 5. Audit time range: mount, rapid reversal, drag commit ONCE, vertical cancel, Escape cancel.
  await page.getByTitle("审计日志", { exact: true }).click();
  const periodGroup = page.getByRole("group", { name: "时间范围" });
  await periodGroup.waitFor();
  const auditMount = await thumbMatchesActive(
    periodGroup,
    "audit-period-mount",
  );
  assert.equal(auditMount.motion, "instant");

  // 5b. Audit filter-switch layout stability (3 rows no-scroll -> 10 rows -> 17 rows scrolling):
  // Toolbar right edge, toggle checkboxes, ledger right edge, and all 7 column bounds must not shift.
  const measureAuditLayout = () =>
    page.evaluate(() => {
      const scroll = document.querySelector(".scroll");
      const toolbar = document.querySelector(".audit-toolbar");
      const toggles = Array.from(document.querySelectorAll(".audit-check")).map(
        (el) => el.getBoundingClientRect().left,
      );
      const ledger = document.querySelector(".ledger");
      const cols = Array.from(
        document.querySelectorAll(".audit-table thead th"),
      ).map((th) => {
        const r = th.getBoundingClientRect();
        return { left: r.left, width: r.width };
      });
      return {
        rows: document.querySelectorAll(".audit-table tbody tr").length,
        hasVScroll: scroll.scrollHeight > scroll.clientHeight + 1,
        hasHOverflow: scroll.scrollWidth > scroll.clientWidth + 1,
        toolbarRight: toolbar.getBoundingClientRect().right,
        ledgerRight: ledger.getBoundingClientRect().right,
        toggles,
        cols,
      };
    });

  await periodGroup
    .getByRole("button", { name: "1 小时", exact: true })
    .click();
  await page.getByText("匹配 3 条").waitFor();
  await page.waitForTimeout(120);
  const layout1h = await measureAuditLayout();
  assert.equal(layout1h.rows, 3);
  assert.equal(
    layout1h.hasVScroll,
    false,
    "1h should fit without vertical scrollbar",
  );
  assert.equal(
    layout1h.hasHOverflow,
    false,
    "1h must not horizontally overflow .scroll",
  );

  await periodGroup.getByRole("button", { name: "全部", exact: true }).click();
  await page.getByText("匹配 17 条").waitFor();
  await page.waitForTimeout(120);
  const layoutAll = await measureAuditLayout();
  assert.equal(layoutAll.rows, 17);
  assert.equal(
    layoutAll.hasVScroll,
    true,
    "All should overflow vertically and show scrollbar",
  );
  assert.equal(
    layoutAll.hasHOverflow,
    false,
    "All must not horizontally overflow .scroll",
  );
  assert.ok(
    Math.abs(layoutAll.toolbarRight - layout1h.toolbarRight) <= 1,
    `audit toolbar right shifted: 1h=${layout1h.toolbarRight} vs all=${layoutAll.toolbarRight}`,
  );
  assert.ok(
    Math.abs(layoutAll.ledgerRight - layout1h.ledgerRight) <= 1,
    `audit ledger right shifted: 1h=${layout1h.ledgerRight} vs all=${layoutAll.ledgerRight}`,
  );
  for (let i = 0; i < layout1h.toggles.length; i++) {
    assert.ok(
      Math.abs(layoutAll.toggles[i] - layout1h.toggles[i]) <= 1,
      `audit checkbox ${i} shifted: 1h=${layout1h.toggles[i]} vs all=${layoutAll.toggles[i]}`,
    );
  }
  assert.equal(layout1h.cols.length, 7);
  for (let i = 0; i < 7; i++) {
    assert.ok(
      Math.abs(layoutAll.cols[i].left - layout1h.cols[i].left) <= 1,
      `audit col ${i} left shifted: 1h=${layout1h.cols[i].left} vs all=${layoutAll.cols[i].left}`,
    );
    assert.ok(
      Math.abs(layoutAll.cols[i].width - layout1h.cols[i].width) <= 1,
      `audit col ${i} width shifted: 1h=${layout1h.cols[i].width} vs all=${layoutAll.cols[i].width}`,
    );
  }
  // Long error text and long summary remain intact without ellipsis clipping.
  const longTextCheck = await page.evaluate(() => {
    const cells = Array.from(
      document.querySelectorAll(".audit-table tbody td"),
    );
    const clipped = cells.filter((td) => {
      const cs = getComputedStyle(td);
      return cs.textOverflow === "ellipsis" || cs.overflowX === "hidden";
    });
    return {
      clippedCount: clipped.length,
      hasLongErr: document.body.innerText.includes("ERR_NODE_UNREACHABLE"),
      hasLongSummary:
        document.body.innerText.includes(
          "跨机传输较长路径构建产物并校验完整性",
        ),
    };
  });
  assert.equal(
    longTextCheck.clippedCount,
    0,
    "audit table cells must not hard-truncate",
  );
  assert.equal(longTextCheck.hasLongErr, true);
  assert.equal(longTextCheck.hasLongSummary, true);

  // Common 8-char Chinese summaries, standard routes, actions, durations, and
  // short error statuses must stay single-line at 1194x700 while long summaries wrap.
  const lineCheckZh = await page.evaluate(() => {
    const rows = Array.from(document.querySelectorAll(".audit-table tbody tr"));
    const heights = rows.map((tr) => ({
      text: tr.innerText,
      height: tr.getBoundingClientRect().height,
    }));
    const baseline = heights.find((r) => r.text.includes("列出主机"));
    const eightChar1 = heights.find((r) => r.text.includes("更新界面偏好设置"));
    const eightChar2 = heights.find((r) => r.text.includes("执行构建校验命令"));
    const longRow = heights.find((r) =>
      r.text.includes("跨机传输较长路径构建产物并校验完整性"),
    );
    return {
      baseline: baseline?.height ?? 0,
      eightChar1: eightChar1?.height ?? 0,
      eightChar2: eightChar2?.height ?? 0,
      longRow: longRow?.height ?? 0,
    };
  });
  assert.ok(lineCheckZh.baseline > 0);
  assert.ok(
    Math.abs(lineCheckZh.eightChar1 - lineCheckZh.baseline) <= 2,
    `8-char summary '更新界面偏好设置' wrapped: ${lineCheckZh.eightChar1}px vs baseline ${lineCheckZh.baseline}px`,
  );
  assert.ok(
    Math.abs(lineCheckZh.eightChar2 - lineCheckZh.baseline) <= 2,
    `8-char summary '执行构建校验命令' + ERR_TIMEOUT wrapped: ${lineCheckZh.eightChar2}px vs baseline ${lineCheckZh.baseline}px`,
  );
  assert.ok(
    lineCheckZh.longRow > lineCheckZh.baseline + 8,
    `long summary should wrap cleanly instead of clipping: ${lineCheckZh.longRow}px vs ${lineCheckZh.baseline}px`,
  );

  // Return to 24h for subsequent drag/cancel tests.
  await periodGroup
    .getByRole("button", { name: "24 小时", exact: true })
    .click();
  await page.getByText("匹配 10 条").waitFor();
  await page.waitForTimeout(320);

  // Click active option ("24 小时") -> zero duplicate query.
  const queries0 = await page.evaluate(
    () => window.segCalls.filter(([op]) => op === "audit_query").length,
  );
  await periodGroup
    .getByRole("button", { name: "24 小时", exact: true })
    .click();
  await page.waitForTimeout(80);
  assert.equal(
    await page.evaluate(
      () => window.segCalls.filter(([op]) => op === "audit_query").length,
    ),
    queries0,
    "clicking active period fired duplicate audit_query",
  );

  // Rapid reversal: 1h -> All -> 7d -> 24h quickly; thumb must settle cleanly on 24h.
  for (const label of ["1 小时", "全部", "7 天", "24 小时"]) {
    await periodGroup.getByRole("button", { name: label, exact: true }).click();
    await page.waitForTimeout(45);
  }
  await page.waitForTimeout(320);
  const afterRapid = await thumbMatchesActive(
    periodGroup,
    "audit-rapid-reversal",
  );
  assert.equal(afterRapid.motion, "glide");

  // Drag from "24 小时" across "7 天" to "全部": ZERO queries mid-drag, EXACTLY ONE query on release.
  const queryCount = () =>
    page.evaluate(
      () => window.segCalls.filter(([op]) => op === "audit_query").length,
    );
  const queriesBeforeDrag = await queryCount();
  const b24 = await periodGroup
    .getByRole("button", { name: "24 小时", exact: true })
    .boundingBox();
  const b7d = await periodGroup
    .getByRole("button", { name: "7 天", exact: true })
    .boundingBox();
  const bAll = await periodGroup
    .getByRole("button", { name: "全部", exact: true })
    .boundingBox();
  await page.mouse.move(b24.x + b24.width / 2, b24.y + b24.height / 2);
  await page.mouse.down();
  await page.mouse.move(b7d.x + b7d.width / 2, b7d.y + b7d.height / 2, {
    steps: 6,
  });
  assert.equal(
    await page.evaluate(
      () => window.segCalls.filter(([op]) => op === "audit_query").length,
    ),
    queriesBeforeDrag,
    "audit_query fired mid-drag over 7d",
  );
  await page.mouse.move(bAll.x + bAll.width / 2, bAll.y + bAll.height / 2, {
    steps: 6,
  });
  if (out) {
    await page.screenshot({
      path: join(out, "segmented", "audit-mid-drag.png"),
      animations: "allow",
    });
  }
  assert.equal(
    await page.evaluate(
      () => window.segCalls.filter(([op]) => op === "audit_query").length,
    ),
    queriesBeforeDrag,
    "audit_query fired mid-drag over All",
  );
  await page.mouse.up();
  await periodGroup
    .locator('button[aria-pressed="true"]')
    .filter({ hasText: "全部" })
    .waitFor();
  await page.waitForTimeout(400);
  assert.equal(
    await page.evaluate(
      () => window.segCalls.filter(([op]) => op === "audit_query").length,
    ),
    queriesBeforeDrag + 1,
    "drag release did not commit exactly one audit_query",
  );
  const dragResult = await thumbMatchesActive(
    periodGroup,
    "audit-after-drag-commit",
  );
  console.log("PASS drag release", {
    ...dragResult,
    queries: (await queryCount()) - queriesBeforeDrag,
  });

  // Vertical pull-out cancel: drag from "全部" over "1 小时" then pull down 90px and release -> ZERO queries.
  const queriesBeforeCancel = await page.evaluate(
    () => window.segCalls.filter(([op]) => op === "audit_query").length,
  );
  const b1h = await periodGroup
    .getByRole("button", { name: "1 小时", exact: true })
    .boundingBox();
  await page.mouse.move(bAll.x + bAll.width / 2, bAll.y + bAll.height / 2);
  await page.mouse.down();
  await page.mouse.move(b1h.x + b1h.width / 2, b1h.y + b1h.height / 2, {
    steps: 6,
  });
  await page.mouse.move(b1h.x + b1h.width / 2, b1h.y + b1h.height / 2 + 95, {
    steps: 4,
  });
  assert.equal(await periodGroup.getAttribute("data-cancelled"), "true");
  await page.mouse.up();
  await page.waitForTimeout(400);
  assert.equal(
    await page.evaluate(
      () => window.segCalls.filter(([op]) => op === "audit_query").length,
    ),
    queriesBeforeCancel,
    "cancelled vertical drag fired audit_query",
  );
  await thumbMatchesActive(periodGroup, "audit-after-vertical-cancel");

  // Escape key cancel mid-drag -> ZERO queries.
  await page.mouse.move(bAll.x + bAll.width / 2, bAll.y + bAll.height / 2);
  await page.mouse.down();
  await page.mouse.move(b1h.x + b1h.width / 2, b1h.y + b1h.height / 2, {
    steps: 6,
  });
  await page.keyboard.press("Escape");
  await page.mouse.up();
  await page.waitForTimeout(400);
  assert.equal(
    await page.evaluate(
      () => window.segCalls.filter(([op]) => op === "audit_query").length,
    ),
    queriesBeforeCancel,
    "Escape-cancelled drag fired audit_query",
  );
  await thumbMatchesActive(periodGroup, "audit-after-escape-cancel");

  // Pre-threshold vertical exit + outside release + no-button hover return:
  // dragRef must NOT linger or move the thumb when moving back without pressing mouse button.
  const queriesBeforeLeak = await page.evaluate(
    () => window.segCalls.filter(([op]) => op === "audit_query").length,
  );
  await page.mouse.move(bAll.x + bAll.width / 2, bAll.y + bAll.height / 2);
  await page.mouse.down();
  // Move strictly vertically out of the track (never crossing horizontal drag threshold).
  await page.mouse.move(bAll.x + bAll.width / 2, bAll.y + bAll.height + 65, {
    steps: 5,
  });
  await page.mouse.up();
  // Return to track with NO mouse button pressed and sweep horizontally across options.
  await page.mouse.move(bAll.x + bAll.width / 2, bAll.y + bAll.height / 2);
  await page.mouse.move(b1h.x + b1h.width / 2, b1h.y + b1h.height / 2, {
    steps: 8,
  });
  assert.equal(
    await periodGroup.getAttribute("data-dragging"),
    null,
    "pre-threshold outside release leaked drag state on unpressed return",
  );
  await thumbMatchesActive(
    periodGroup,
    "audit-no-ghost-drag-after-outside-release",
  );
  assert.equal(
    await page.evaluate(
      () => window.segCalls.filter(([op]) => op === "audit_query").length,
    ),
    queriesBeforeLeak,
    "unpressed hover return after outside release fired audit_query",
  );

  // Unexpected lostpointercapture mid-drag (starting on an unselected button and
  // releasing back over it) must cancel cleanly with zero commit, and normal click
  // afterward must still work.
  await page.mouse.move(b1h.x + b1h.width / 2, b1h.y + b1h.height / 2);
  await page.mouse.down();
  await page.mouse.move(b24.x + b24.width / 2, b24.y + b24.height / 2, {
    steps: 6,
  });
  assert.equal(await periodGroup.getAttribute("data-dragging"), "true");
  await page.mouse.move(b1h.x + b1h.width / 2, b1h.y + b1h.height / 2, {
    steps: 4,
  });
  await periodGroup.evaluate((el) => {
    el.dispatchEvent(
      new PointerEvent("lostpointercapture", {
        bubbles: true,
        pointerId: 1,
        pointerType: "mouse",
      }),
    );
  });
  assert.equal(
    await periodGroup.getAttribute("data-dragging"),
    null,
    "lostpointercapture did not clear dragging state",
  );
  await page.mouse.up();
  await page.waitForTimeout(320);
  assert.equal(
    await page.evaluate(
      () => window.segCalls.filter(([op]) => op === "audit_query").length,
    ),
    queriesBeforeLeak,
    "lostpointercapture mid-drag committed audit_query",
  );
  await thumbMatchesActive(periodGroup, "audit-after-lostpointercapture");
  // Verify normal click still works cleanly after cancelled/lost-capture sessions.
  await periodGroup.getByRole("button", { name: "7 天", exact: true }).click();
  await periodGroup
    .locator('button[aria-pressed="true"]')
    .filter({ hasText: "7 天" })
    .waitFor();
  await page.waitForTimeout(320);
  await thumbMatchesActive(periodGroup, "audit-normal-click-after-recovery");

  // 5c. Select the off-center preview with the keyboard before releasing.
  const period = (name) =>
    periodGroup.getByRole("button", { name, exact: true });
  const drag = async (from, to, offset = 0) => {
    await page.mouse.move(from.x + from.width / 2, from.y + from.height / 2);
    await page.mouse.down();
    await page.mouse.move(to.x + to.width / 2 + offset, to.y + to.height / 2, {
      steps: 6,
    });
    assert.equal(await periodGroup.getAttribute("data-dragging"), "true");
  };
  const beforeMixed = await queryCount();
  await drag(b7d, bAll, -12);
  assert.equal(await period("全部").getAttribute("data-preview"), "true");
  assert.equal(await queryCount(), beforeMixed);
  await page.keyboard.press("ArrowRight");
  await page.getByText("匹配 17 条").waitFor();
  assert.equal(await period("全部").getAttribute("aria-pressed"), "true");
  assert.equal(await queryCount(), beforeMixed + 1);
  const offset = await periodGroup.evaluate(async (el) => {
    const thumb = el.querySelector(".segment-thumb");
    await Promise.all(thumb.getAnimations().map((a) => a.finished));
    const selected = el.querySelector('button[aria-pressed="true"]');
    return (
      thumb.getBoundingClientRect().left - selected.getBoundingClientRect().left
    );
  });
  assert.ok(Math.abs(offset) > 2, "must start visibly off-center");
  await page.mouse.up();
  await page.waitForTimeout(320);
  assert.equal(await period("全部").getAttribute("aria-pressed"), "true");
  assert.equal(await queryCount(), beforeMixed + 1);
  const alignedMixed = await thumbMatchesActive(
    periodGroup,
    "audit-mixed-release",
    0.5,
  );
  console.log("PASS mixed drag", {
    offset,
    ...alignedMixed,
    queries: (await queryCount()) - beforeMixed,
  });

  // Vertical cancellation also returns to the keyboard selection.
  await drag(bAll, b1h);
  await page.keyboard.press("ArrowLeft");
  await page.waitForFunction(
    (expected) =>
      window.segCalls.filter(([op]) => op === "audit_query").length >= expected,
    beforeMixed + 2,
  );
  await page.mouse.move(b1h.x + b1h.width / 2, b1h.y + b1h.height / 2 + 95, {
    steps: 4,
  });
  assert.equal(await periodGroup.getAttribute("data-cancelled"), "true");
  await page.mouse.up();
  await page.waitForTimeout(320);
  assert.equal(await period("7 天").getAttribute("aria-pressed"), "true");
  assert.equal(await queryCount(), beforeMixed + 2);
  await thumbMatchesActive(periodGroup, "audit-mixed-vertical-cancel");

  // 5d. Inject only cancellation. No pointerup precedes the first keyboard click.
  for (const [event, key] of [
    ["pointercancel", "Enter"],
    ["lostpointercapture", "Space"],
  ]) {
    const before = await queryCount();
    await drag(b1h, b24);
    await periodGroup.dispatchEvent(event, {
      pointerId: 1,
      pointerType: "mouse",
    });
    assert.equal(await periodGroup.getAttribute("data-dragging"), null);
    assert.equal(await period("7 天").getAttribute("aria-pressed"), "true");
    assert.equal(await queryCount(), before);
    assert.ok(
      await period("1 小时").evaluate((el) => el === document.activeElement),
    );
    await page.keyboard.press(key);
    await page.getByText("匹配 3 条").waitFor();
    assert.equal(await period("1 小时").getAttribute("aria-pressed"), "true");
    assert.equal(await queryCount(), before + 1);
    await page.mouse.up();
    await page.waitForTimeout(320);
    assert.equal(await queryCount(), before + 1);
    await thumbMatchesActive(periodGroup, "audit-" + event + "-" + key);
    await period("7 天").click();
    await page.waitForTimeout(320);
    assert.equal(await period("7 天").getAttribute("aria-pressed"), "true");
    assert.equal(await queryCount(), before + 2);
    await thumbMatchesActive(periodGroup, "audit-click-after-" + event);
    console.log(
      "PASS",
      event,
      "0 queries,",
      key,
      "1 query, next click 1 query",
    );
  }

  // 5e. Tab back onto the current page from each direction, including the
  // first sidebar button and the Settings button in the footer.
  for (const theme of ["dark", "light"]) {
    await page
      .locator(theme === "light" ? "html.light" : "html:not(.light)")
      .waitFor();
    for (const [key, title, ready] of [
      ["hosts", "主机", "本机服务运行中"],
      ["mcp", "连接 AI", "当前版本未提供客户端检测信息"],
      ["audit", "审计日志", "匹配 10 条"],
      ["settings", "设置", "关闭窗口行为"],
    ]) {
      const btn = page.locator("aside").getByTitle(title, { exact: true });
      await btn.click();
      await page.getByText(ready).waitFor();
      assert.equal(await btn.getAttribute("aria-current"), "page");
      const outline = () =>
        btn.evaluate((el) => {
          const cs = getComputedStyle(el);
          return {
            focused: el.matches(":focus-visible"),
            style: cs.outlineStyle,
            width: cs.outlineWidth,
            color: cs.outlineColor,
            shadow: cs.boxShadow,
          };
        });
      const mouse = await outline();
      assert.equal(mouse.style, "none");
      assert.equal(mouse.shadow, "none");
      for (const direction of ["Tab", "Shift+Tab"]) {
        await page.keyboard.press(direction === "Tab" ? "Shift+Tab" : "Tab");
        await page.keyboard.press(direction);
        const focus = await outline();
        const label = [theme, key, direction].join("-");
        assert.equal(focus.focused, true, label);
        assert.equal(focus.style, "solid", label);
        assert.equal(focus.width, "2px", label);
        assert.equal(
          focus.color,
          theme === "dark" ? "rgb(152, 160, 173)" : "rgb(90, 99, 114)",
          label,
        );
        if (out)
          await page.screenshot({
            path: join(out, "segmented", "nav-focus-" + label + ".png"),
            animations: "disabled",
          });
        console.log("PASS", label, focus.color);
      }
    }
    await page.locator("aside footer button:last-child").click();
  }
  await page.locator("html:not(.light)").waitFor();

  // 6. Locale switch + theme switch + window resize + compact 720x480 + DPI scaling checks.
  await page.getByTitle("设置", { exact: true }).click();
  await page.getByRole("button", { name: "English", exact: true }).click();
  await page.locator('html[lang="en-US"]').waitFor();
  await page.waitForTimeout(380);
  await thumbMatchesActive(
    page.getByRole("group", { name: "Language" }),
    "settings-en-language",
  );
  await page.getByRole("button", { name: "Light", exact: true }).click();
  await page.locator("html.light").waitFor();
  await page.waitForTimeout(380);
  const lightThemeGroup = page.getByRole("group", { name: "Theme" });
  await thumbMatchesActive(lightThemeGroup, "settings-en-light-theme");

  // Keyboard Tab focus visibility in Light mode on active option.
  const lightLangActive = page
    .getByRole("group", { name: "Language" })
    .locator('button[aria-pressed="true"]');
  await lightThemeGroup.locator('button[aria-pressed="true"]').click();
  await page.keyboard.press("Tab");
  const lightFocusStyle = await lightLangActive.evaluate((el) => {
    const cs = getComputedStyle(el);
    return {
      focused: document.activeElement === el && el.matches(":focus-visible"),
      outlineStyle: cs.outlineStyle,
      bg: cs.backgroundColor,
      shadow: cs.boxShadow,
    };
  });
  assert.equal(
    lightFocusStyle.focused,
    true,
    "Tab should focus active Language option in light mode",
  );
  assert.equal(lightFocusStyle.outlineStyle, "none");
  assert.notEqual(
    lightFocusStyle.bg,
    "rgba(0, 0, 0, 0)",
    "active option must have clear neutral focus fill in light mode",
  );
  assert.notEqual(
    lightFocusStyle.shadow,
    "none",
    "active option must have crisp neutral inner focus shadow in light mode",
  );

  for (const [width, height] of [
    [720, 480],
    [955, 527],
    [1194, 700],
  ]) {
    await page.setViewportSize({ width, height });
    await page.waitForTimeout(100);
    await thumbMatchesActive(
      page.getByRole("group", { name: "Theme" }),
      `settings-resize-${width}x${height}`,
    );
    assert.equal(
      await page
        .locator(".scroll")
        .evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
      true,
      `settings horizontal overflow at ${width}x${height}`,
    );
  }

  // Switch to Audit in English Light and verify thumb matches resized compact English labels ("All")
  // and standard English rows (Outbound / Removed · ... / settings_update / Failed · ERR_TIMEOUT) stay single-line.
  await page.getByTitle("Audit", { exact: true }).click();
  const periodEn = page.getByRole("group", { name: "Time range" });
  await periodEn.waitFor();
  await thumbMatchesActive(periodEn, "audit-en-light");
  const lineCheckEn = await page.evaluate(() => {
    const rows = Array.from(document.querySelectorAll(".audit-table tbody tr"));
    const baseline = rows
      .find((tr) => tr.innerText.includes("列出主机"))
      ?.getBoundingClientRect().height;
    const settingsRow = rows
      .find((tr) => tr.innerText.includes("settings_update"))
      ?.getBoundingClientRect().height;
    const timeoutRow = rows
      .find((tr) => tr.innerText.includes("Failed · ERR_TIMEOUT"))
      ?.getBoundingClientRect().height;
    return {
      baseline: baseline ?? 0,
      settingsRow: settingsRow ?? 0,
      timeoutRow: timeoutRow ?? 0,
    };
  });
  assert.ok(lineCheckEn.baseline > 0);
  assert.ok(
    Math.abs(lineCheckEn.settingsRow - lineCheckEn.baseline) <= 2,
    `en-US settings_update/Outbound/8-char row wrapped: ${lineCheckEn.settingsRow}px vs ${lineCheckEn.baseline}px`,
  );
  assert.ok(
    Math.abs(lineCheckEn.timeoutRow - lineCheckEn.baseline) <= 2,
    `en-US Failed · ERR_TIMEOUT row wrapped: ${lineCheckEn.timeoutRow}px vs ${lineCheckEn.baseline}px`,
  );

  // 7. Reduced motion check: instant motion with zero CSS transition duration.
  await page.emulateMedia({ reducedMotion: "reduce" });
  await periodEn.getByRole("button", { name: "1h", exact: true }).click();
  const reduced = await thumbMatchesActive(periodEn, "audit-reduced-motion");
  assert.equal(reduced.motion, "instant");
  const transitionDuration = await periodEn
    .locator(".segment-thumb")
    .evaluate((el) => getComputedStyle(el).transitionDuration);
  assert.equal(transitionDuration, "0s");

  // 8. DPI scaling check (125% and 150%) on Settings & Audit.
  for (const scale of [1.25, 1.5]) {
    const dpiPage = await browser.newPage({
      viewport: { width: 960, height: 640 },
      deviceScaleFactor: scale,
    });
    dpiPage.on("pageerror", (e) =>
      failures.push("dpi-pageerror: " + e.message),
    );
    dpiPage.on("console", (e) => {
      if (e.type() === "error") failures.push("dpi-console: " + e.text());
    });
    await dpiPage.route("**/*", (route) =>
      route.request().url() === address
        ? route.fulfill({ contentType: "text/html; charset=utf-8", body: html })
        : route.abort(),
    );
    await dpiPage.addInitScript((preferences) => {
      localStorage.setItem("octact.locale", "zh-CN");
      let receive;
      window.chrome = {
        webview: {
          addEventListener(_, l) {
            receive = l;
          },
          postMessage(raw) {
            if (raw[0] === "W") return;
            const m = JSON.parse(raw.slice(1));
            const op = m.url.startsWith("window:")
              ? m.url
              : m.url.split("/").pop();
            const send = (result) =>
              receive({
                data: JSON.stringify({
                  v: 1,
                  id: m.id,
                  nonce: m.nonce,
                  result,
                }),
              });
            if (op === "window:preferences-status") return send(preferences);
            if (op === "window:update-status")
              return send({
                revision: 0,
                current: "v0.4.0",
                state: "up_to_date",
                immutable_unverified: false,
                installer_started: false,
                downloaded_bytes: 0,
                total_bytes: 0,
                percent: 0,
                bytes_per_sec: 0,
              });
            if (op === "settings")
              return send({
                name: "Local Lab",
                listen_addr: "127.0.0.1:60801",
                configured_listen: "127.0.0.1:0",
                easytier_enabled: false,
                easytier_connected: false,
                mesh_name: "",
                mesh_secret_set: false,
                relay_peers: [],
                theme: "dark",
                close_behavior: "exit",
                tray_supported: true,
              });
            if (op === "hosts_list" || op === "audit_query") return send([]);
            send({ ok: true });
          },
        },
      };
    }, preferences);
    await dpiPage.goto(address, { timeout: 30000 });
    await dpiPage.getByTitle("设置", { exact: true }).click();
    await thumbMatchesActive(
      dpiPage.getByRole("group", { name: "外观主题" }),
      `dpi-${scale}-theme`,
    );
    await thumbMatchesActive(
      dpiPage.getByRole("group", { name: "关闭窗口行为" }),
      `dpi-${scale}-close`,
    );
    assert.equal(
      await dpiPage
        .locator(".scroll")
        .evaluate((el) => el.scrollWidth <= el.clientWidth + 1),
      true,
      `overflow at DPI ${scale}`,
    );
    await dpiPage.close();
  }

  assert.deepEqual(failures, []);
  console.log(
    "PASS matte native segmented control: mount, alignment, click, keyboard, drag/cancel, rapid reversal, disabled slot, resize/DPI/i18n/theme, reduced motion",
  );
} finally {
  await browser.close();
}
