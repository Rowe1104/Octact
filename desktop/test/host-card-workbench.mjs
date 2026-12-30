import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { join } from "node:path";

/**
 * Exercise PR A host card contract matrix, quick-test lightning button,
 * delayed waiting threshold (~150ms), real animation rotation, layout stability
 * on cards & drawer action buttons, wire-mutex vs refresh freshness, keyboard
 * accessibility, reduced-motion static hint, failure/retry, legacy fallback,
 * delete/re-add isolation, dual themes, bilingual copy and narrow scrolled cards.
 */
export async function verifyHostCardsNative(browser, html, shell, evidenceDir) {
  const address = "https://octact.invalid/index.html";
  const page = await browser.newPage({
    viewport: { width: 1280, height: 900 },
  });
  const failures = [];
  page.setDefaultTimeout(5500);
  page.on("pageerror", (e) => failures.push(e.message));
  page.on("console", (e) => {
    if (e.type() === "error") failures.push(e.text());
  });
  try {
    await page.route("**/*", (r) => {
      if (r.request().url() !== address) {
        failures.push("external request: " + r.request().url());
        return r.abort();
      }
      return r.fulfill({ contentType: "text/html; charset=utf-8", body: html });
    });
    await page.addInitScript((shell) => {
      localStorage.setItem("octact.locale", "zh-CN");
      const calls = (window.cardCalls = []);
      const pending = (window.cardPending = []);
      const hostStatusBehavior = (window.hostStatusBehavior = {});
      const settings = {
        name: "Local-Node",
        listen_addr: "127.0.0.1:7680",
        configured_listen: "0.0.0.0:7680",
        easytier_enabled: true,
        easytier_connected: true,
        mesh_ip: "10.79.67.2",
        mesh_name: "lab",
        mesh_secret_set: true,
        relay_peers: ["tcp://relay.example:11010"],
        default_relays: ["tcp://relay.example:11010"],
        theme: "dark",
        close_behavior: "tray",
        tray_supported: true,
      };
      const hosts = (window.cardHosts = [
        {
          node_id: "0".repeat(64),
          alias: "local",
          online: true,
          connection: "local",
          latency_ms: 0,
          os: shell,
          arch: "amd64",
          status: {
            name: "Local-Node",
            os: shell,
            arch: "amd64",
            version: "v0.4.0",
            has_display: true,
          },
        },
        {
          node_id: "1".repeat(64),
          alias: "Lan-Tcp-Zero",
          online: true,
          connection: "lan",
          network_scope: "lan",
          transport_protocol: "tcp",
          latency_ms: 0,
          os: "linux",
          arch: "amd64",
          lan_addr: "192.0.2.11:7680",
          status: {
            name: "Lan-Tcp-Zero",
            os: "linux",
            arch: "amd64",
            version: "v0.4.0",
            has_display: false,
            cpu_count: 8,
          },
        },
        {
          node_id: "2".repeat(64),
          alias: "Wan-Quic-Node",
          online: true,
          connection: "quic",
          network_scope: "wan",
          transport_protocol: "quic",
          latency_ms: 28,
          os: "windows",
          arch: "amd64",
          lan_addr: "192.0.2.12:7680",
          status: {
            name: "Wan-Quic-Node",
            os: "windows",
            arch: "amd64",
            version: "v0.4.0",
            has_display: true,
          },
        },
        {
          node_id: "3".repeat(64),
          alias: "Mesh-P2P",
          online: true,
          connection: "easytier-p2p",
          network_scope: "unknown",
          transport_protocol: "tcp",
          latency_ms: 46,
          os: "linux",
          arch: "arm64",
          mesh_ip: "10.79.67.13",
          status: {
            name: "Mesh-P2P",
            os: "linux",
            arch: "arm64",
            version: "v0.4.0",
            has_display: false,
          },
        },
        {
          node_id: "4".repeat(64),
          alias: "Mesh-Relay-Cluster-LongName",
          online: true,
          connection: "easytier-relay",
          network_scope: "unknown",
          transport_protocol: "tcp",
          latency_ms: 192,
          os: "windows",
          arch: "amd64",
          mesh_ip: "10.79.67.14",
          status: {
            name: "Mesh-Relay-Cluster-LongName",
            os: "windows",
            arch: "amd64",
            version: "v0.4.0",
            has_display: true,
          },
        },
        {
          node_id: "5".repeat(64),
          alias: "Wan-Direct-Tcp",
          online: true,
          connection: "lan",
          network_scope: "wan",
          transport_protocol: "tcp",
          latency_ms: 0,
          os: "linux",
          arch: "amd64",
          lan_addr: "198.51.100.15:7680",
          status: {
            name: "Wan-Direct-Tcp",
            os: "linux",
            arch: "amd64",
            version: "v0.4.0",
            has_display: true,
          },
        },
        {
          node_id: "8".repeat(64),
          alias: "Unknown-Quic",
          online: true,
          connection: "quic",
          network_scope: "unknown",
          transport_protocol: "quic",
          latency_ms: 0,
          os: "linux",
          arch: "amd64",
          lan_addr: "192.0.2.18:7680",
          status: {
            name: "Unknown-Quic",
            os: "linux",
            arch: "amd64",
            version: "v0.4.0",
            has_display: true,
          },
        },
        {
          node_id: "9".repeat(64),
          alias: "Legacy-Quic",
          online: true,
          connection: "quic",
          latency_ms: 17,
          os: "linux",
          arch: "amd64",
          lan_addr: "192.0.2.19:7680",
          status: {
            name: "Legacy-Quic",
            os: "linux",
            arch: "amd64",
            version: "v0.3.0",
            has_display: true,
          },
        },
        {
          node_id: "6".repeat(64),
          alias: "Legacy-Lan",
          online: true,
          connection: "lan",
          latency_ms: 9,
          os: "linux",
          arch: "amd64",
          lan_addr: "192.168.10.16:7680",
          status: {
            name: "Legacy-Lan",
            os: "linux",
            arch: "amd64",
            version: "v0.3.0",
            has_display: true,
          },
        },
        {
          node_id: "7".repeat(64),
          alias: "Offline-Peer",
          online: false,
          connection: "",
          latency_ms: 0,
          error_code: "ERR_AUTH",
          os: "windows",
          arch: "amd64",
          lan_addr: "192.0.2.17:7680",
        },
      ]);
      window.holdNextRefresh = false;
      window.nextRefreshOverride = null;
      let receive;
      const emit = (payload) => {
        const data = JSON.stringify(payload);
        if (shell === "windows") receive({ data });
        else window.postMessage(data, location.origin);
      };
      window.resolvePending = (index, override) => {
        const item = pending[index];
        if (!item || item.settled) return false;
        item.settled = true;
        emit({ v: 1, id: item.id, nonce: item.nonce, ...override });
        return true;
      };
      const runtime = {
        addEventListener(_, listener) {
          receive = listener;
        },
        postMessage(raw) {
          const m = JSON.parse(raw.slice(1));
          if (raw[0] === "W") return;
          if (m.url === "window:update-status") {
            emit({
              v: 1,
              id: m.id,
              nonce: m.nonce,
              result: {
                revision: 0,
                current: "v0.4.0",
                state: "idle",
                immutable_unverified: false,
                installer_started: false,
                downloaded_bytes: 0,
                total_bytes: 0,
                percent: 0,
                bytes_per_sec: 0,
              },
            });
            return;
          }
          const op = m.url.split("/").pop();
          calls.push([op, m.args]);
          if (op === "settings") {
            emit({ v: 1, id: m.id, nonce: m.nonce, result: settings });
            return;
          }
          if (op === "settings_update") {
            Object.assign(settings, m.args);
            emit({ v: 1, id: m.id, nonce: m.nonce, result: settings });
            return;
          }
          if (op === "hosts_list") {
            if (window.holdNextRefresh) {
              window.holdNextRefresh = false;
              pending.push({
                op,
                id: m.id,
                nonce: m.nonce,
                args: m.args,
                settled: false,
              });
              return;
            }
            const payload = window.nextRefreshOverride
              ? window.nextRefreshOverride
              : hosts;
            window.nextRefreshOverride = null;
            emit({
              v: 1,
              id: m.id,
              nonce: m.nonce,
              result: JSON.parse(JSON.stringify(payload)),
            });
            return;
          }
          if (op === "hosts_delete") {
            const idx = hosts.findIndex((h) => h.node_id === m.args.node_id);
            if (idx >= 0) hosts.splice(idx, 1);
            emit({ v: 1, id: m.id, nonce: m.nonce, result: { ok: true } });
            return;
          }
          if (op === "hosts_update" || op === "hosts_add") {
            if (window.holdEdit) {
              pending.push({ op, id: m.id, nonce: m.nonce, settled: false });
              return;
            }
            const result =
              op === "hosts_add"
                ? { node_id: hosts[1].node_id, alias: m.args.alias }
                : { ok: true };
            emit({ v: 1, id: m.id, nonce: m.nonce, result });
            return;
          }
          if (op === "host_status") {
            const rule = hostStatusBehavior[m.args.host];
            if (rule === "hold") {
              pending.push({
                op,
                id: m.id,
                nonce: m.nonce,
                args: m.args,
                settled: false,
              });
              return;
            }
            if (rule && typeof rule === "object") {
              emit({ v: 1, id: m.id, nonce: m.nonce, ...rule });
              return;
            }
            const target = hosts.find((h) => h.node_id === m.args.host);
            if (!target?.online || !target.status) {
              emit({
                v: 1,
                id: m.id,
                nonce: m.nonce,
                error: { code: "ERR_NODE_UNREACHABLE" },
              });
              return;
            }
            emit({
              v: 1,
              id: m.id,
              nonce: m.nonce,
              result: {
                ...target.status,
                connection: target.connection,
                latency_ms: target.latency_ms,
                network_scope: target.network_scope,
                transport_protocol: target.transport_protocol,
              },
            });
            return;
          }
          emit({
            v: 1,
            id: m.id,
            nonce: m.nonce,
            error: { code: "ERR_UNAVAILABLE" },
          });
        },
      };
      if (shell === "windows") window.chrome.webview = runtime;
      else window.octactFrame = runtime;
    }, shell);

    await page.goto(address, { timeout: 30000 });
    await page.getByText("本机服务运行中").waitFor();
    await page.getByText("Lan-Tcp-Zero").waitFor();

    const saveShot = async (name) => {
      if (!evidenceDir || shell !== "windows") return;
      mkdirSync(evidenceDir, { recursive: true });
      await page.evaluate(() => document.fonts.ready);
      await page.waitForTimeout(120);
      await page.screenshot({
        path: join(evidenceDir, name + ".png"),
        animations: "disabled",
      });
    };

    const assertNoOverflow = async (label) => {
      const bad = await page.evaluate(() =>
        Array.from(
          document.querySelectorAll(
            "main,.content,.scroll,.host,dialog[open],.hero",
          ),
        )
          .filter((el) => el.scrollWidth > el.clientWidth + 2)
          .map((el) => el.className),
      );
      assert.deepEqual(bad, [], label);
    };

    const rectOf = async (locator) =>
      locator.evaluate((el) => {
        const r = el.getBoundingClientRect();
        return { x: r.x, y: r.y, w: r.width, h: r.height };
      });

    const assertSameRect = (a, b, label) => {
      assert.ok(
        Math.abs(a.x - b.x) <= 0.5 &&
          Math.abs(a.y - b.y) <= 0.5 &&
          Math.abs(a.w - b.w) <= 0.5 &&
          Math.abs(a.h - b.h) <= 0.5,
        `${label}: moved from ${JSON.stringify(a)} to ${JSON.stringify(b)}`,
      );
    };

    // 1. Structural check: zero nested buttons inside any card.
    const nestedButtons = await page.evaluate(
      () => document.querySelectorAll("button button").length,
    );
    assert.equal(nestedButtons, 0);

    // 2. Contract matrix assertions across all 9 remote cards.
    const card = (id) => page.locator(`.host[data-host-id="${id}"]`);
    assert.match(await card("1".repeat(64)).innerText(), /LAN.*TCP.*0 ms/s);
    assert.match(await card("2".repeat(64)).innerText(), /WAN.*QUIC.*28 ms/s);
    assert.match(
      await card("3".repeat(64)).innerText(),
      /未知.*TCP.*EasyTier P2P.*46 ms/s,
    );
    assert.match(
      await card("4".repeat(64)).innerText(),
      /未知.*TCP.*EasyTier 中继.*192 ms/s,
    );
    const wanDirectText = await card("5".repeat(64)).innerText();
    assert.match(wanDirectText, /WAN.*TCP.*0 ms/s);
    assert.doesNotMatch(wanDirectText, /\bLAN\b/);
    const unknownQuicText = await card("8".repeat(64)).innerText();
    assert.match(unknownQuicText, /未知.*QUIC.*0 ms/s);
    assert.doesNotMatch(unknownQuicText, /\bLAN\b|\bWAN\b/);
    assert.match(await card("9".repeat(64)).innerText(), /未知.*QUIC.*17 ms/s);
    const legacyLanText = await card("6".repeat(64)).innerText();
    assert.match(legacyLanText, /未知.*9 ms/s);
    assert.doesNotMatch(legacyLanText, /\bLAN\b|\bWAN\b|\bTCP\b|\bQUIC\b/);
    const offlineText = await card("7".repeat(64)).innerText();
    assert.match(offlineText, /离线.*密钥失效 · ERR_AUTH/s);
    assert.doesNotMatch(offlineText, /\bms\b/);

    await assertNoOverflow("native-zh-dark-1280");
    await saveShot("native-01-cards-zh-dark");

    // 3. Short request (< 150ms): immediate local feedback & dedupe, ZERO spinner/waiting flash, stable lightning rect.
    const probeRect2Idle = await rectOf(
      card("2".repeat(64)).locator(".host-probe"),
    );
    await page.evaluate(() => {
      window.hostStatusBehavior["2".repeat(64)] = "hold";
    });
    const listBeforeShort = await page.evaluate(
      () => window.cardCalls.filter(([op]) => op === "hosts_list").length,
    );
    await page
      .getByRole("button", { name: "快捷测速 Wan-Quic-Node", exact: true })
      .click();
    // Immediately (< 150ms): aria-busy/aria-disabled set, NO spinner, NO waiting text, lightning position unchanged.
    const busyProbe2 = card("2".repeat(64)).locator(".host-probe");
    assert.equal(await busyProbe2.getAttribute("aria-busy"), "true");
    assert.equal(await busyProbe2.getAttribute("aria-disabled"), "true");
    assert.equal(
      await card("2".repeat(64)).locator(".probe-spinner").count(),
      0,
    );
    assert.equal(
      await card("2".repeat(64)).locator(".host-waiting").count(),
      0,
    );
    assertSameRect(
      probeRect2Idle,
      await rectOf(busyProbe2),
      "card-2 lightning immediate busy",
    );
    // Repeat click while in flight is deduped.
    await busyProbe2.click({ force: true });
    assert.equal(
      await page.evaluate(
        () =>
          window.cardCalls.filter(
            ([op, a]) => op === "host_status" && a.host === "2".repeat(64),
          ).length,
      ),
      1,
    );
    // Resolve quickly (~25ms < 150ms) and ensure spinner never flashed.
    await page.waitForTimeout(25);
    assert.equal(
      await card("2".repeat(64)).locator(".probe-spinner").count(),
      0,
    );
    await page.evaluate(() => {
      const idx = window.cardPending.findIndex(
        (p) =>
          p.op === "host_status" &&
          p.args.host === "2".repeat(64) &&
          !p.settled,
      );
      window.resolvePending(idx, {
        result: {
          name: "Wan-Quic-Node",
          os: "windows",
          arch: "amd64",
          version: "v0.4.0",
          has_display: true,
          connection: "easytier",
          network_scope: "unknown",
          transport_protocol: "tcp",
          latency_ms: 63,
        },
      });
    });
    await card("2".repeat(64)).getByText("63 ms").waitFor();
    assert.equal(
      await card("2".repeat(64)).locator(".probe-spinner").count(),
      0,
    );
    assertSameRect(
      probeRect2Idle,
      await rectOf(card("2".repeat(64)).locator(".host-probe")),
      "card-2 lightning after short request",
    );
    assert.match(
      await card("2".repeat(64)).innerText(),
      /未知.*TCP.*EasyTier.*63 ms/s,
    );
    assert.equal(
      await page.evaluate(
        () => window.cardCalls.filter(([op]) => op === "hosts_list").length,
      ),
      listBeforeShort,
    );

    // 4. Slow request (>= 150ms) in NORMAL motion: verify actual SVG rotation, focus retention,
    // lightning stability, AND newer hosts_list finishing BEFORE pending host_status!
    await page.emulateMedia({ reducedMotion: "no-preference" });
    const probeRect1Idle = await rectOf(
      card("1".repeat(64)).locator(".host-probe"),
    );
    await page.evaluate(() => {
      window.hostStatusBehavior["1".repeat(64)] = "hold";
    });
    const probeBtn1 = page.getByRole("button", {
      name: "快捷测速 Lan-Tcp-Zero",
      exact: true,
    });
    assert.equal(await probeBtn1.getAttribute("title"), "快捷测速");
    await probeBtn1.focus();
    await page.keyboard.press("Enter");
    assert.equal(await page.locator("dialog[open]").count(), 0);
    // Wait for delayed waiting threshold (~150ms).
    await card("1".repeat(64)).locator(".host-waiting").waitFor();
    await card("1".repeat(64)).getByText("测速中…").waitFor();
    const busyBtn1 = card("1".repeat(64)).locator(".host-probe");
    assert.equal(await busyBtn1.getAttribute("aria-busy"), "true");
    assert.equal(await busyBtn1.getAttribute("aria-disabled"), "true");
    assert.equal(await busyBtn1.getAttribute("title"), "测速中…");
    assertSameRect(
      probeRect1Idle,
      await rectOf(busyBtn1),
      "card-1 lightning waiting",
    );
    // Verify normal-motion spinner SVG actually animates and rotates across frames!
    const spinCheck = await card("1".repeat(64))
      .locator(".probe-spinner svg")
      .evaluate(async (svg) => {
        const cs = getComputedStyle(svg);
        const t1 = cs.transform;
        await new Promise((r) => setTimeout(r, 90));
        const t2 = getComputedStyle(svg).transform;
        return {
          name: cs.animationName,
          state: cs.animationPlayState,
          t1,
          t2,
        };
      });
    assert.equal(spinCheck.name, "spin");
    assert.equal(spinCheck.state, "running");
    assert.notEqual(
      spinCheck.t1,
      spinCheck.t2,
      "spinner transform must rotate in normal motion",
    );
    // Focus stays on the lightning button and repeat Enter / forced click are deduped.
    assert.equal(
      await page.evaluate(() =>
        document.activeElement?.classList.contains("host-probe"),
      ),
      true,
    );
    await page.keyboard.press("Enter");
    await busyBtn1.click({ force: true });
    assert.equal(await page.locator("dialog[open]").count(), 0);
    assert.equal(
      await page.evaluate(
        () =>
          window.cardCalls.filter(
            ([op, a]) => op === "host_status" && a.host === "1".repeat(64),
          ).length,
      ),
      1,
    );
    await saveShot("native-02-normal-motion-waiting");

    // 4b. Controlled newer hosts_list completes WHILE original host_status on Host 1 is STILL hanging!
    await page.evaluate(() => {
      const updated = JSON.parse(JSON.stringify(window.cardHosts));
      const h1 = updated.find((h) => h.node_id === "1".repeat(64));
      h1.latency_ms = 7;
      window.nextRefreshOverride = updated;
    });
    await page.getByTitle("刷新探测", { exact: true }).click();
    await page.waitForTimeout(100);
    // Host 1 MUST still be locked/testing while its original host_status is in flight!
    assert.equal(await busyBtn1.getAttribute("aria-busy"), "true");
    assert.equal(await busyBtn1.getAttribute("aria-disabled"), "true");
    // Re-clicking card lightning MUST NOT dispatch a second host_status!
    await busyBtn1.click({ force: true });
    assert.equal(
      await page.evaluate(
        () =>
          window.cardCalls.filter(
            ([op, a]) => op === "host_status" && a.host === "1".repeat(64),
          ).length,
      ),
      1,
      "card click after newer refresh must not start a duplicate host_status",
    );
    // Opening Host 1 detail drawer via keyboard Enter MUST share the exact same lock/waiting state!
    const openBtn1 = page.getByRole("button", {
      name: "主机详情 Lan-Tcp-Zero",
      exact: true,
    });
    await openBtn1.focus();
    await page.keyboard.press("Enter");
    const drawer = page.getByRole("dialog");
    const drawerBusyBtn = drawer.getByRole("button", {
      name: "测速中…",
      exact: true,
    });
    await drawerBusyBtn.waitFor();
    assert.equal(await drawerBusyBtn.isDisabled(), true);
    await drawerBusyBtn.click({ force: true });
    assert.equal(
      await page.evaluate(
        () =>
          window.cardCalls.filter(
            ([op, a]) => op === "host_status" && a.host === "1".repeat(64),
          ).length,
      ),
      1,
      "drawer Test click after newer refresh must not start a duplicate host_status",
    );
    await saveShot("native-03-drawer-shared-busy");
    await page.keyboard.press("Escape");

    // Now finish the original hanging host_status with STALE 99 ms / easytier payload:
    // newer refresh's 7 ms / LAN / TCP MUST NOT be overwritten, AND mutex MUST release!
    await page.evaluate(() => {
      const idx = window.cardPending.findIndex(
        (p) =>
          p.op === "host_status" &&
          p.args.host === "1".repeat(64) &&
          !p.settled,
      );
      window.resolvePending(idx, {
        result: {
          name: "Lan-Tcp-Zero",
          os: "linux",
          arch: "amd64",
          version: "v0.4.0",
          has_display: false,
          connection: "easytier",
          network_scope: "unknown",
          transport_protocol: "tcp",
          latency_ms: 99,
        },
      });
    });
    await page.waitForFunction(
      (id) =>
        !document
          .querySelector(`.host[data-host-id="${id}"] .host-probe`)
          ?.hasAttribute("aria-busy"),
      "1".repeat(64),
    );
    const afterStaleSettle = await card("1".repeat(64)).innerText();
    assert.match(afterStaleSettle, /在线.*LAN.*TCP.*7 ms/s);
    assert.doesNotMatch(afterStaleSettle, /99 ms|EasyTier/);

    // After the original request settled, clicking lightning again MUST dispatch a new host_status!
    // Use a legacy response omitting optional fields -> clears stale path/latency to 未知 / —!
    await page.evaluate(() => {
      window.hostStatusBehavior["1".repeat(64)] = {
        result: {
          name: "Lan-Tcp-Zero",
          os: "linux",
          arch: "amd64",
          version: "v0.3.0",
          has_display: false,
        },
      };
    });
    await page
      .getByRole("button", { name: "快捷测速 Lan-Tcp-Zero", exact: true })
      .click();
    await card("1".repeat(64)).getByText("—").waitFor();
    assert.equal(
      await page.evaluate(
        () =>
          window.cardCalls.filter(
            ([op, a]) => op === "host_status" && a.host === "1".repeat(64),
          ).length,
      ),
      2,
    );
    const legacyUpdated = await card("1".repeat(64)).innerText();
    assert.match(legacyUpdated, /在线.*未知.*—/s);
    assert.doesNotMatch(legacyUpdated, /\bLAN\b|\bTCP\b|7 ms/);

    // 5. Reduced motion static waiting hint + Detail drawer adjacent button stability (BOTH zh-CN & en-US)!
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.evaluate(() => {
      window.hostStatusBehavior["1".repeat(64)] = "hold";
    });
    await page
      .getByRole("button", { name: "快捷测速 Lan-Tcp-Zero", exact: true })
      .click();
    await card("1".repeat(64)).locator(".host-waiting").waitFor();
    const reducedAnim = await card("1".repeat(64))
      .locator(".probe-spinner svg")
      .evaluate((svg) => getComputedStyle(svg).animationName);
    assert.equal(reducedAnim, "none");
    assert.equal(
      await card("1".repeat(64)).getByText("测速中…").isVisible(),
      true,
    );
    await saveShot("native-04-reduced-motion-waiting");
    await page.evaluate(() => {
      const idx = window.cardPending.findIndex(
        (p) =>
          p.op === "host_status" &&
          p.args.host === "1".repeat(64) &&
          !p.settled,
      );
      window.resolvePending(idx, {
        result: {
          name: "Lan-Tcp-Zero",
          os: "linux",
          arch: "amd64",
          version: "v0.4.0",
          has_display: false,
          connection: "lan",
          network_scope: "lan",
          transport_protocol: "tcp",
          latency_ms: 0,
        },
      });
    });
    await card("1".repeat(64)).getByText("0 ms").waitFor();

    // Detail drawer adjacent button stability check in BOTH zh-CN and en-US (normal motion).
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page
      .getByRole("button", { name: "主机详情 Lan-Tcp-Zero", exact: true })
      .click();
    const drawerDialog = page.getByRole("dialog");
    const drawerBtnRects = async () =>
      drawerDialog.locator(".compact > button").evaluateAll((btns) =>
        btns.map((el) => {
          const r = el.getBoundingClientRect();
          return { x: r.x, y: r.y, w: r.width, h: r.height };
        }),
      );
    const zhIdleRects = await drawerBtnRects();
    assert.equal(zhIdleRects.length, 4);
    await page.evaluate(() => {
      window.hostStatusBehavior["1".repeat(64)] = "hold";
    });
    await drawerDialog
      .getByRole("button", { name: "测试连通", exact: true })
      .click();
    const zhImmediateRects = await drawerBtnRects();
    for (let i = 0; i < 4; i++)
      assertSameRect(
        zhIdleRects[i],
        zhImmediateRects[i],
        `zh drawer btn ${i} immediate`,
      );
    await drawerDialog
      .getByRole("button", { name: "测速中…", exact: true })
      .waitFor();
    const zhWaitingRects = await drawerBtnRects();
    for (let i = 0; i < 4; i++)
      assertSameRect(
        zhIdleRects[i],
        zhWaitingRects[i],
        `zh drawer btn ${i} waiting`,
      );
    // Verify drawer spinner rotates in normal motion too.
    const drawerSpin = await drawerDialog
      .locator(".test-busy .host-test-icon svg")
      .evaluate((svg) => getComputedStyle(svg).animationName);
    assert.equal(drawerSpin, "spin");
    // Switch to en-US while waiting, verify English waiting rects == English idle rects!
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
    await drawerDialog
      .getByRole("button", { name: "Testing…", exact: true })
      .waitFor();
    const enWaitingRects = await drawerBtnRects();
    await page.evaluate(() => {
      const idx = window.cardPending.findIndex(
        (p) =>
          p.op === "host_status" &&
          p.args.host === "1".repeat(64) &&
          !p.settled,
      );
      window.resolvePending(idx, {
        result: {
          name: "Lan-Tcp-Zero",
          os: "linux",
          arch: "amd64",
          version: "v0.4.0",
          has_display: false,
          connection: "lan",
          network_scope: "lan",
          transport_protocol: "tcp",
          latency_ms: 0,
        },
      });
    });
    await drawerDialog
      .getByRole("button", { name: "Test", exact: true })
      .waitFor();
    const enIdleRects = await drawerBtnRects();
    for (let i = 0; i < 4; i++)
      assertSameRect(
        enIdleRects[i],
        enWaitingRects[i],
        `en drawer btn ${i} waiting vs idle`,
      );
    await page.keyboard.press("Escape");

    // Switch back to zh-CN for failure/retry check.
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

    // 6. Failure visible + offline card lightning stability + locale re-translation + retry recovery.
    const offlineRectIdle = await rectOf(
      card("7".repeat(64)).locator(".host-probe"),
    );
    await page.evaluate(() => {
      window.hostStatusBehavior["7".repeat(64)] = "hold";
    });
    await page
      .getByRole("button", { name: "重试测速 Offline-Peer", exact: true })
      .click();
    await card("7".repeat(64)).locator(".host-waiting").waitFor();
    assertSameRect(
      offlineRectIdle,
      await rectOf(card("7".repeat(64)).locator(".host-probe")),
      "offline card lightning waiting",
    );
    await page.evaluate(() => {
      const idx = window.cardPending.findIndex(
        (p) =>
          p.op === "host_status" &&
          p.args.host === "7".repeat(64) &&
          !p.settled,
      );
      window.resolvePending(idx, { error: { code: "ERR_AUTH" } });
    });
    await page.waitForFunction(
      (id) =>
        !document
          .querySelector(`.host[data-host-id="${id}"] .host-probe`)
          ?.hasAttribute("aria-busy"),
      "7".repeat(64),
    );
    assertSameRect(
      offlineRectIdle,
      await rectOf(card("7".repeat(64)).locator(".host-probe")),
      "offline card lightning settled",
    );

    await page.evaluate(() => {
      window.hostStatusBehavior["3".repeat(64)] = {
        error: { code: "ERR_TIMEOUT" },
      };
    });
    await page
      .getByRole("button", { name: "快捷测速 Mesh-P2P", exact: true })
      .click();
    await card("3".repeat(64)).getByText("超时 · ERR_TIMEOUT").waitFor();
    await saveShot("native-05-error-and-retry-zh");

    const callsBeforeLang = await page.evaluate(() => window.cardCalls.length);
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
    await card("3".repeat(64)).getByText("Timed out · ERR_TIMEOUT").waitFor();
    await card("4".repeat(64)).getByText("EasyTier Relay").waitFor();
    assert.equal(
      await page.evaluate(() => window.cardCalls.length),
      callsBeforeLang,
    );

    await page.evaluate(() => {
      window.hostStatusBehavior["3".repeat(64)] = {
        result: {
          name: "Mesh-P2P",
          os: "linux",
          arch: "arm64",
          version: "v0.4.0",
          has_display: false,
          connection: "quic",
          network_scope: "wan",
          transport_protocol: "quic",
          latency_ms: 19,
        },
      };
    });
    await page
      .getByRole("button", {
        name: "Retry connectivity test for Mesh-P2P",
        exact: true,
      })
      .click();
    await card("3".repeat(64)).getByText("19 ms").waitFor();
    assert.match(await card("3".repeat(64)).innerText(), /WAN.*QUIC.*19 ms/s);

    // 7. Stale parallel refresh finishing AFTER newer single-host probe must not roll back probe.
    await page.evaluate(() => {
      window.holdNextRefresh = true;
      window.hostStatusBehavior["4".repeat(64)] = {
        result: {
          name: "Mesh-Relay-Cluster-LongName",
          os: "windows",
          arch: "amd64",
          version: "v0.4.0",
          has_display: true,
          connection: "easytier-p2p",
          network_scope: "unknown",
          transport_protocol: "tcp",
          latency_ms: 33,
        },
      };
    });
    await page.getByTitle("Refresh status", { exact: true }).click();
    await page
      .getByRole("button", {
        name: "Test connectivity for Mesh-Relay-Cluster-LongName",
        exact: true,
      })
      .click();
    await card("4".repeat(64)).getByText("33 ms").waitFor();
    await page.evaluate(() => {
      const idx = window.cardPending.findIndex(
        (p) => p.op === "hosts_list" && !p.settled,
      );
      window.resolvePending(idx, {
        result: JSON.parse(JSON.stringify(window.cardHosts)),
      });
    });
    await page.waitForTimeout(100);
    assert.match(
      await card("4".repeat(64)).innerText(),
      /Unknown.*TCP.*EasyTier P2P.*33 ms/s,
    );

    // 8. Delete host while slow probe is in flight + switch drawer check.
    await page.evaluate(() => {
      window.hostStatusBehavior["6".repeat(64)] = "hold";
    });
    await page
      .getByRole("button", {
        name: "Test connectivity for Legacy-Lan",
        exact: true,
      })
      .click();
    await card("6".repeat(64)).locator(".host-waiting").waitFor();
    await page
      .getByRole("button", { name: "Host details Legacy-Lan", exact: true })
      .click();
    await page.getByRole("button", { name: "Remove", exact: true }).click();
    await page
      .locator("dialog[open]")
      .last()
      .getByRole("button", { name: "Remove", exact: true })
      .click();
    await page.waitForFunction(
      (id) => !document.querySelector(`.host[data-host-id="${id}"]`),
      "6".repeat(64),
    );
    await page.evaluate(() => {
      const idx = window.cardPending.findIndex(
        (p) =>
          p.op === "host_status" &&
          p.args.host === "6".repeat(64) &&
          !p.settled,
      );
      window.resolvePending(idx, { error: { code: "ERR_TIMEOUT" } });
    });
    await page.waitForTimeout(100);
    assert.equal(await card("6".repeat(64)).count(), 0);

    // Restore Mesh-Relay-Cluster-LongName to EasyTier Relay for narrow long-tag screenshots.
    await page.evaluate(() => {
      window.hostStatusBehavior["4".repeat(64)] = {
        result: {
          name: "Mesh-Relay-Cluster-LongName",
          os: "windows",
          arch: "amd64",
          version: "v0.4.0",
          has_display: true,
          connection: "easytier-relay",
          network_scope: "unknown",
          transport_protocol: "tcp",
          latency_ms: 192,
        },
      };
    });
    await page
      .getByRole("button", {
        name: "Test connectivity for Mesh-Relay-Cluster-LongName",
        exact: true,
      })
      .click();
    await card("4".repeat(64)).getByText("EasyTier Relay").waitFor();

    // Dismiss the "Removed Legacy-Lan" banner before overview & narrow card screenshots.
    const dismiss = page.getByTitle("Dismiss", { exact: true });
    if (await dismiss.count()) await dismiss.first().click();

    // 9. Wide Light EN overview + Scrolled 720x480 narrow screenshots (EN/ZH, dark/light, long tags visible!).
    await page.getByTitle("Switch to light theme", { exact: true }).click();
    await page.locator("html.light").waitFor();
    await assertNoOverflow("native-en-light-1280");
    await saveShot("native-06-cards-en-light");

    const scrollCardsToTop = async () => {
      await page.locator(".cards").evaluate((el) => {
        el.scrollIntoView({ block: "start" });
      });
      await page.waitForTimeout(80);
    };

    await page.setViewportSize({ width: 720, height: 480 });
    await scrollCardsToTop();
    await assertNoOverflow("native-en-light-720-cards");
    await saveShot("native-07-narrow-720-en-light-cards");

    const relay = card("4".repeat(64));
    const titles = relay.locator(
      ".identity b, .host-facts [title], .host-latency, .host-probe",
    );
    assert.equal(await titles.count(), 6);
    for (const el of await titles.all()) {
      await el.hover();
      assert.ok(
        await el.evaluate((target) => {
          const r = target.getBoundingClientRect();
          return (
            target.title &&
            document
              .elementFromPoint(r.x + r.width / 2, r.y + r.height / 2)
              ?.closest("[title]") === target
          );
        }),
        "title must receive pointer hits",
      );
    }
    await relay.locator(".route-path").click();
    await page
      .getByRole("dialog", { name: "Mesh-Relay-Cluster-LongName" })
      .waitFor();
    await page.keyboard.press("Escape");
    await relay.locator(".host-open").focus();
    await page.keyboard.press("Enter");
    await page.getByRole("dialog").waitFor();
    await page.keyboard.press("Escape");
    await relay.locator(".host-probe").click();
    assert.equal(await page.locator("dialog[open]").count(), 0);

    await page.getByTitle("Switch to dark theme", { exact: true }).click();
    await page.locator("html:not(.light)").waitFor();
    await scrollCardsToTop();
    await assertNoOverflow("native-en-dark-720-cards");
    await saveShot("native-08-narrow-720-en-dark-cards");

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
    await scrollCardsToTop();
    await assertNoOverflow("native-zh-dark-720-cards");
    await saveShot("native-09-narrow-720-zh-dark-cards");

    await page.getByTitle("切换浅色", { exact: true }).click();
    await page.locator("html.light").waitFor();
    await scrollCardsToTop();
    await assertNoOverflow("native-zh-light-720-cards");
    await saveShot("native-10-narrow-720-zh-light-cards");

    await page.setViewportSize({ width: 390, height: 640 });
    await scrollCardsToTop();
    await assertNoOverflow("native-zh-light-390");

    await verifyProbeTransitions(page, address, saveShot);

    assert.deepEqual(failures, []);
    console.log(
      "PASS",
      shell,
      "PR A host cards: scope/protocol/route matrix, 150ms delay, rotation, layout stability, refresh/mutex separation, reduced-motion, error/retry, legacy, delete/switch & scrolled narrow",
    );
  } finally {
    await page.close();
  }
}

async function verifyProbeTransitions(page, address, saveShot) {
  const id = "1".repeat(64);
  const card = page.locator(`.host[data-host-id="${id}"]`);
  const bolt = card.locator(".host-probe");
  const drawer = page.getByRole("dialog");
  const filter = page.locator(".search select").first();
  const button = (name) => page.getByRole("button", { name, exact: true });
  const count = () => page.locator("nav .count").innerText();
  const behavior = (value) =>
    page.evaluate((v) => {
      window.hostStatusBehavior["1".repeat(64)] = v;
    }, value);
  const reload = async () => {
    await page.goto(address);
    await bolt.waitFor();
    await page.locator(".heading").evaluate((el) => el.scrollIntoView());
  };
  const settle = async (op, response) => {
    assert.ok(
      await page.evaluate(
        ([op, response]) => {
          const index = window.cardPending.findIndex(
            (p) => p.op === op && !p.settled,
          );
          return window.resolvePending(index, response);
        },
        [op, response],
      ),
    );
  };
  const success = (ms) => ({
    result: {
      name: "lab",
      os: "linux",
      arch: "amd64",
      version: "v0.4.0",
      connection: "lan",
      transport_protocol: "tcp",
      network_scope: "lan",
      latency_ms: ms,
    },
  });
  await page.setViewportSize({ width: 960, height: 720 });
  await reload();
  for (const [response, reason] of [
    [{ error: { code: "ERR_BUSY" } }, "ERR_BUSY"],
    [{ result: { invalid: true } }, "ERR_LOCAL_API"],
  ]) {
    await behavior(response);
    await bolt.click();
    await card.getByRole("alert").filter({ hasText: reason }).waitFor();
    assert.equal(await count(), "8");
    assert.match(await card.innerText(), /在线.*重试/s);
    assert.doesNotMatch(await card.innerText(), /离线|\d+ ms|TCP/);
    await card.locator(".host-open").click();
    await drawer.getByText(new RegExp(reason)).waitFor();
    await drawer.getByText("v0.4.0", { exact: true }).waitFor();
    await page.keyboard.press("Escape");
  }
  await saveShot("native-11-local-rejection");
  await behavior(success(9));
  await bolt.click();
  await card.getByText("9 ms").waitFor();
  assert.equal(await card.getByRole("alert").count(), 0);
  await behavior({ error: { code: "ERR_NODE_UNREACHABLE" } });
  await bolt.click();
  await card.getByText("不可达").waitFor();
  assert.equal(await count(), "7");

  await reload();
  await filter.selectOption("online");
  await behavior({ error: { code: "ERR_AUTH" } });
  await bolt.focus();
  await page.keyboard.press("Enter");
  await card.waitFor({ state: "detached" });
  await page
    .getByRole("alert")
    .filter({ hasText: /Lan-Tcp-Zero.*ERR_AUTH/ })
    .waitFor();
  assert.ok(await filter.evaluate((el) => document.activeElement === el));
  await saveShot("native-12-filtered-error");
  await reload();
  await page.evaluate((response) => {
    window.hostStatusBehavior["7".repeat(64)] = response;
    localStorage.setItem("octact.locale", "en-US");
    window.dispatchEvent(
      new StorageEvent("storage", { key: "octact.locale", newValue: "en-US" }),
    );
  }, success(6));
  await filter.selectOption("offline");
  const last = page.locator(".host-probe");
  assert.equal(await last.count(), 1);
  await last.focus();
  await page.keyboard.press("Space");
  await last.waitFor({ state: "detached" });
  await page
    .getByRole("status")
    .filter({ hasText: /Offline-Peer.*Reachable.*6 ms/ })
    .waitFor();
  assert.ok(await filter.evaluate((el) => document.activeElement === el));
  await saveShot("native-13-filtered-last");
  await filter.selectOption("");
  await behavior({ error: { code: "ERR_BUSY" } });
  await bolt.click();
  await card.getByText(/Local service busy.*ERR_BUSY/).waitFor();
  assert.equal(await count(), "9");
  await button("Switch to light theme").click();
  await page.locator("html.light").waitFor();
  await saveShot("native-15-local-busy-en-light");
  await reload();
  await filter.selectOption("online");
  await behavior("hold");
  await bolt.click();
  const search = page.getByRole("searchbox");
  await search.focus();
  await settle("host_status", { error: { code: "ERR_AUTH" } });
  await card.waitFor({ state: "detached" });
  assert.ok(await search.evaluate((el) => document.activeElement === el));

  // The list may hide a card while its own request is still pending.
  const alerts = page.locator('.banner[role="alert"]');
  const filteredRace = async (offline) => {
    await reload();
    await filter.selectOption(offline ? "offline" : "online");
    const target = (offline ? "7" : "1").repeat(64);
    const rows = await page.evaluate((target) => {
      window.holdNextRefresh = true;
      window.hostStatusBehavior[target] = "hold";
      const rows = structuredClone(window.cardHosts);
      const host = rows.find((h) => h.node_id === target);
      Object.assign(
        host,
        host.online
          ? { online: false, error_code: "ERR_AUTH", latency_ms: 99 }
          : {
              online: true,
              error_code: undefined,
              connection: "quic",
              network_scope: "wan",
              transport_protocol: "quic",
              latency_ms: 68,
            },
      );
      return rows;
    }, target);
    await button("刷新探测").click();
    const trigger = page.locator(`.host[data-host-id="${target}"] .host-probe`);
    await trigger.focus();
    await page.keyboard.press("Enter");
    await trigger.locator(".probe-spinner").waitFor();
    return async () => {
      await settle("hosts_list", { result: rows });
      await trigger.waitFor({ state: "detached" });
    };
  };
  const busy = { error: { code: "ERR_BUSY" } };
  for (const offline of [false, true]) {
    for (const local of ["ERR_BUSY", "ERR_LOCAL_API"]) {
      const results = [];
      for (const listFirst of [false, true]) {
        const receive = await filteredRace(offline);
        if (listFirst) {
          await receive();
          assert.equal(await alerts.count(), 0);
        }
        await settle(
          "host_status",
          local === "ERR_BUSY" ? busy : { result: { invalid: true } },
        );
        if (!listFirst) {
          await page.locator(".local-probe-error").waitFor();
          await receive();
        }
        await alerts.waitFor();
        assert.equal(await count(), offline ? "9" : "7");
        assert.ok(await filter.evaluate((el) => document.activeElement === el));
        const zh = await alerts.innerText();
        assert.match(
          zh,
          offline
            ? /Offline-Peer.*在线.*WAN QUIC 68 ms/
            : /Lan-Tcp-Zero.*离线.*ERR_AUTH/,
        );
        assert.match(zh, /列表结果.*本次测速未完成.*重试/);
        assert.ok(zh.includes(local));
        await page.evaluate(() => {
          localStorage.setItem("octact.locale", "en-US");
          window.dispatchEvent(
            new StorageEvent("storage", {
              key: "octact.locale",
              newValue: "en-US",
            }),
          );
        });
        await alerts.getByText(/Showing list results/).waitFor();
        const en = await alerts.innerText();
        assert.match(
          en,
          offline
            ? /Offline-Peer.*Online.*WAN QUIC 68 ms/
            : /Lan-Tcp-Zero.*Offline.*ERR_AUTH/,
        );
        assert.match(en, /Test incomplete.*Retry/);
        assert.ok(en.includes(local));
        results.push([zh, en]);
        if (listFirst && local === "ERR_BUSY")
          await saveShot(
            offline
              ? "native-17-filtered-online-en"
              : "native-16-filtered-auth-en",
          );
        await alerts.getByRole("button", { name: "Dismiss" }).click();
        await alerts.waitFor({ state: "detached" });
        await filter.selectOption("");
        await filter.selectOption(offline ? "offline" : "online");
        assert.equal(await alerts.count(), 0);
      }
      assert.deepEqual(results[0], results[1]);
    }
  }
  for (const change of ["search", "filter"]) {
    const receive = await filteredRace(false);
    await receive();
    if (change === "search") await search.fill("Mesh");
    else await filter.selectOption("");
    await settle("host_status", busy);
    await filter.selectOption("online");
    await page.evaluate(
      () =>
        new Promise((resolve) =>
          requestAnimationFrame(() => requestAnimationFrame(resolve)),
        ),
    );
    assert.equal(await alerts.count(), 0);
  }
  console.log(
    "PASS filtered probe feedback: 4 bilingual arrival pairs, focus, dismissal and active filters",
  );

  const code =
    "octact://connect?v=2&id=" +
    id +
    "&name=lab&lan=192.0.2.45%3A7680&tok=" +
    "A".repeat(43);
  await reload();
  await behavior(success(14));
  await bolt.click();
  await card.getByText("14 ms").waitFor();
  await behavior("hold");
  for (const action of ["refresh", "replace", "add"]) {
    for (const online of [false, true]) {
      for (const error of ["ERR_BUSY", "ERR_LOCAL_API"]) {
        for (const listFirst of [false, true]) {
          await page.evaluate(() => {
            window.holdNextRefresh = true;
          });
          const alias = action === "add" ? "Replacement" : "Lan-Tcp-Zero";
          if (action === "refresh") {
            await button("刷新探测").click();
          } else {
            if (action === "add") {
              await button("添加主机").click();
              await drawer.locator('[name="alias"]').fill(alias);
            } else {
              await card.locator(".host-open").click();
              await button("更新连接码").click();
            }
            await drawer.locator("#code").fill(code);
            await button(action === "add" ? "添加" : "保存更改").click();
            await card.getByText("待核实").waitFor();
          }
          await bolt.click();
          const result = await page.evaluate(
            ([online, alias]) => {
              const rows = structuredClone(window.cardHosts);
              rows[1] = online
                ? {
                    ...rows[1],
                    alias,
                    connection: "quic",
                    network_scope: "wan",
                    transport_protocol: "quic",
                    latency_ms: 68,
                  }
                : {
                    node_id: rows[1].node_id,
                    alias,
                    online: false,
                    connection: "",
                    error_code: "ERR_AUTH",
                    latency_ms: 99,
                  };
              return rows;
            },
            [online, alias],
          );
          const list = () => settle("hosts_list", { result });
          if (listFirst) {
            await list();
            await page
              .locator(".toolbar button.spin")
              .waitFor({ state: "detached" });
            assert.equal(await bolt.getAttribute("aria-busy"), "true");
          }
          await settle(
            "host_status",
            error === "ERR_BUSY"
              ? { error: { code: error } }
              : { result: { invalid: true } },
          );
          await card.getByRole("alert").filter({ hasText: error }).waitFor();
          if (!listFirst) await list();
          await card.getByText(/显示列表结果/).waitFor();
          assert.equal(await count(), online ? "8" : "7");
          await card.locator(".host-open").click();
          for (const el of [card, drawer]) {
            const text = await el.innerText();
            assert.match(
              text,
              online ? /在线.*WAN.*QUIC.*68 ms/s : /离线.*ERR_AUTH/s,
            );
            assert.ok(text.includes(error));
            assert.doesNotMatch(text, /待核实|测试成功|99 ms|14 ms/);
          }
          await page.keyboard.press("Escape");
        }
      }
    }
  }
  console.log(
    "PASS 24 concurrent list/local rejection cases: refresh, replace, add, both arrival orders",
  );
  for (const add of [false, true]) {
    await reload();
    await behavior("hold");
    await page.evaluate(() => {
      window.holdNextRefresh = true;
    });
    await button("刷新探测").click();
    await bolt.click();
    await card.locator(".host-waiting").waitFor();
    if (add) {
      await button("添加主机").click();
      await drawer.locator('[name="alias"]').fill("Replacement");
    } else {
      await card.locator(".host-open").click();
      await button("更新连接码").click();
    }
    await drawer.locator("#code").fill(code);
    await page.evaluate(() => {
      window.holdNextRefresh = true;
    });
    await button(add ? "添加" : "保存更改").click();
    await card.getByText("待核实").waitFor();
    const alias = add ? "Replacement" : "Lan-Tcp-Zero";
    await card.getByText(alias).waitFor();
    await settle("hosts_list", {
      result: await page.evaluate(() => window.cardHosts),
    });
    await bolt.click({ force: true });
    await card.locator(".host-open").click();
    assert.ok(await drawer.locator(".host-test-btn").isDisabled());
    await drawer.locator(".host-test-btn").click({ force: true });
    assert.equal(
      await page.evaluate(
        () => window.cardCalls.filter(([op]) => op === "host_status").length,
      ),
      1,
    );
    assert.doesNotMatch(
      await drawer.innerText(),
      /测速中|测试成功|\d+ ms|192\.0\.2\.11/,
    );
    await settle(
      "host_status",
      add ? { error: { code: "ERR_AUTH" } } : success(700),
    );
    await card.locator(".host-probe:not([aria-busy])").waitFor();
    await settle("hosts_list", { error: { code: "ERR_LOCAL_API" } });
    await page
      .locator(".banner")
      .filter({ hasText: "ERR_LOCAL_API" })
      .waitFor();
    for (const el of [card, drawer]) {
      assert.match(await el.innerText(), /待核实/);
      assert.doesNotMatch(
        await el.innerText(),
        /测试成功|ERR_AUTH|\d+ ms|测速中/,
      );
    }
    if (!add) await saveShot("native-14-unverified");
    await button("修改别名").click();
    const draft = drawer.locator("form input");
    await draft.fill("Draft alias");
    await page.evaluate(() => {
      window.holdEdit = true;
    });
    await button("保存更改").click();
    assert.ok(await drawer.locator(".host-test-btn").isDisabled());
    await settle("hosts_update", { error: { code: "ERR_INVALID_CONFIG" } });
    await drawer.getByText(/ERR_INVALID_CONFIG/).waitFor();
    await behavior(success(11));
    await button("测试连通").click();
    await drawer.getByText("测试成功 · 11 ms").waitFor();
    assert.equal(await draft.inputValue(), "Draft alias");
    await drawer.getByText(/ERR_INVALID_CONFIG/).waitFor();
    await button("更新连接码").click();
    await drawer.locator("#code").fill(code);
    await behavior({ error: { code: "ERR_BUSY" } });
    await button("测试连通").click();
    await drawer.getByText(/ERR_BUSY/).waitFor();
    assert.equal(await drawer.locator("#code").inputValue(), code);
    await page.keyboard.press("Escape");
  }
  // A save and a probe can be dispatched before React paints disabled.
  // Once the save fails, testing the host must preserve the edit and error.
  for (const rename of [true, false]) {
    await reload();
    await card.locator(".host-open").click();
    await button(rename ? "修改别名" : "更新连接码").click();
    const field = drawer.locator(rename ? "form input" : "#code");
    const value = rename ? "Pending alias" : code;
    await field.fill(value);
    await behavior("hold");
    const counts = () =>
      page.evaluate(() =>
        ["hosts_update", "host_status", "hosts_list"].map(
          (op) => window.cardCalls.filter(([name]) => name === op).length,
        ),
      );
    await drawer.evaluate((el) => {
      window.holdEdit = true;
      el.querySelector("form").requestSubmit();
      el.querySelector(".host-test-btn").click();
    });
    const test = drawer.locator(".host-test-btn");
    await drawer.locator("form [aria-busy=true]").waitFor();
    assert.ok(await test.isDisabled());
    assert.deepEqual(await counts(), [1, 0, 1]);
    await settle("hosts_update", { error: { code: "ERR_TIMEOUT" } });
    await drawer.getByText(/ERR_TIMEOUT/).waitFor();
    await test.evaluate((el) => {
      el.click();
      el.click();
    });
    await drawer.locator(".test-busy").waitFor();
    assert.deepEqual(await counts(), [1, 1, 1]);
    await settle("host_status", success(23));
    await drawer.getByText("测试成功 · 23 ms").waitFor();
    assert.ok(
      (await field.inputValue()) === value,
      "probe replaced editor draft",
    );
    await drawer.getByText(/ERR_TIMEOUT/).waitFor();
    assert.deepEqual(
      await counts(),
      [1, 1, 1],
      "probe triggered a full refresh",
    );
  }
  console.log(
    "PASS same-turn save/probe exclusion, retry deduplication and no probe-triggered list",
  );
  console.log(
    "PASS local rejection, filtered results and focus, hit targets, replacement races and edit drafts",
  );
}
