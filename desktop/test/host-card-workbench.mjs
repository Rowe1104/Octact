import assert from "node:assert/strict";
import { mkdirSync } from "node:fs";
import { join } from "node:path";

/**
 * Exercise PR A host card contract matrix, quick-test lightning button,
 * keyboard accessibility, reduced-motion waiting state, failure/retry,
 * legacy fallback, parallel refresh / out-of-order / delete / switch,
 * dual theme, bilingual copy and narrow viewport inside the native bundle.
 */
export async function verifyHostCardsNative(browser, html, shell, evidenceDir) {
  const address = "https://octact.invalid/index.html";
  const page = await browser.newPage({
    viewport: { width: 1280, height: 900 },
  });
  const failures = [];
  page.setDefaultTimeout(5000);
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
          network_scope: "wan",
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
          alias: "Mesh-Relay",
          online: true,
          connection: "easytier-relay",
          network_scope: "wan",
          transport_protocol: "tcp",
          latency_ms: 192,
          os: "windows",
          arch: "amd64",
          mesh_ip: "10.79.67.14",
          status: {
            name: "Mesh-Relay",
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
            emit({
              v: 1,
              id: m.id,
              nonce: m.nonce,
              result: JSON.parse(JSON.stringify(hosts)),
            });
            return;
          }
          if (op === "hosts_delete") {
            const idx = hosts.findIndex((h) => h.node_id === m.args.node_id);
            if (idx >= 0) hosts.splice(idx, 1);
            emit({ v: 1, id: m.id, nonce: m.nonce, result: { ok: true } });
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

    // 1. Structural check: zero nested buttons inside any card.
    const nestedButtons = await page.evaluate(
      () => document.querySelectorAll("button button").length,
    );
    assert.equal(nestedButtons, 0);

    // 2. Contract matrix assertions across all 7 remote cards.
    const card = (id) => page.locator(`.host[data-host-id="${id}"]`);
    assert.match(await card("1".repeat(64)).innerText(), /LAN.*TCP.*0 ms/s);
    assert.match(await card("2".repeat(64)).innerText(), /WAN.*QUIC.*28 ms/s);
    assert.match(
      await card("3".repeat(64)).innerText(),
      /WAN.*TCP.*EasyTier P2P.*46 ms/s,
    );
    assert.match(
      await card("4".repeat(64)).innerText(),
      /WAN.*TCP.*EasyTier 中继.*192 ms/s,
    );
    // Direct TCP over WAN (connection=lan + network_scope=wan + 0 ms): must show WAN + TCP without LAN.
    const wanDirectText = await card("5".repeat(64)).innerText();
    assert.match(wanDirectText, /WAN.*TCP.*0 ms/s);
    assert.doesNotMatch(wanDirectText, /\bLAN\b/);
    // Unknown scope + observed QUIC + 0 ms.
    const unknownQuicText = await card("8".repeat(64)).innerText();
    assert.match(unknownQuicText, /未知.*QUIC.*0 ms/s);
    assert.doesNotMatch(unknownQuicText, /\bLAN\b|\bWAN\b/);
    // Legacy quic: scope stays Unknown, protocol falls back to QUIC.
    assert.match(await card("9".repeat(64)).innerText(), /未知.*QUIC.*17 ms/s);
    // Legacy lan: scope stays Unknown, MUST NOT guess LAN or TCP.
    const legacyLanText = await card("6".repeat(64)).innerText();
    assert.match(legacyLanText, /未知.*9 ms/s);
    assert.doesNotMatch(legacyLanText, /\bLAN\b|\bWAN\b|\bTCP\b|\bQUIC\b/);
    // Offline card keeps error state without stale latency.
    const offlineText = await card("7".repeat(64)).innerText();
    assert.match(offlineText, /离线.*密钥失效 · ERR_AUTH/s);
    assert.doesNotMatch(offlineText, /\bms\b/);

    await assertNoOverflow("native-zh-dark-1280");
    await saveShot("native-01-cards-zh-dark");

    // 3. Slow response + same-host dedupe + other card concurrent + reduced motion waiting feedback.
    await page.emulateMedia({ reducedMotion: "reduce" });
    await page.evaluate(() => {
      window.hostStatusBehavior["1".repeat(64)] = "hold";
      window.hostStatusBehavior["2".repeat(64)] = {
        result: {
          name: "Wan-Quic-Node",
          os: "windows",
          arch: "amd64",
          version: "v0.4.0",
          has_display: true,
          connection: "easytier",
          network_scope: "wan",
          transport_protocol: "tcp",
          latency_ms: 63,
        },
      };
    });
    const listBefore = await page.evaluate(
      () => window.cardCalls.filter(([op]) => op === "hosts_list").length,
    );
    const probeBtn1 = page.getByRole("button", {
      name: "快捷测速 Lan-Tcp-Zero",
      exact: true,
    });
    assert.equal(await probeBtn1.getAttribute("title"), "快捷测速");
    await probeBtn1.focus();
    await page.keyboard.press("Enter");
    // Must NOT open detail drawer.
    assert.equal(await page.locator("dialog[open]").count(), 0);
    // Must immediately show visible waiting text (even under prefers-reduced-motion: reduce!).
    await card("1".repeat(64)).getByText("测速中…").waitFor();
    const busyBtn1 = card("1".repeat(64)).locator(".host-probe");
    assert.equal(await busyBtn1.getAttribute("aria-busy"), "true");
    assert.equal(await busyBtn1.getAttribute("aria-disabled"), "true");
    assert.equal(await busyBtn1.getAttribute("title"), "测速中…");
    // Focus stays on the lightning button and repeat Enter / mouse click are deduped without opening details.
    const activeProbeStillFocused = await page.evaluate(() =>
      document.activeElement?.classList.contains("host-probe"),
    );
    assert.equal(activeProbeStillFocused, true);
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
    await saveShot("native-02-slow-testing-reduced-motion");

    // Other card remains independently testable while Host 1 is busy.
    await page
      .getByRole("button", { name: "快捷测速 Wan-Quic-Node", exact: true })
      .click();
    await card("2".repeat(64)).getByText("63 ms").waitFor();
    assert.match(
      await card("2".repeat(64)).innerText(),
      /WAN.*TCP.*EasyTier.*63 ms/s,
    );
    assert.doesNotMatch(
      await card("2".repeat(64)).innerText(),
      /EasyTier P2P|EasyTier 中继/,
    );
    // Still ZERO full hosts_list calls triggered!
    assert.equal(
      await page.evaluate(
        () => window.cardCalls.filter(([op]) => op === "hosts_list").length,
      ),
      listBefore,
    );

    // Opening Host 1 detail drawer via keyboard Enter on card shares the exact same busy state.
    const openBtn1 = page.getByRole("button", {
      name: "主机详情 Lan-Tcp-Zero",
      exact: true,
    });
    await openBtn1.focus();
    await page.keyboard.press("Enter");
    const drawer = page.getByRole("dialog");
    await drawer
      .getByRole("button", { name: "测速中…", exact: true })
      .waitFor();
    await saveShot("native-03-drawer-shared-busy");
    await page.keyboard.press("Escape");

    // Resolve Host 1 with a legacy response missing optional fields -> clears stale path/latency!
    await page.evaluate(() => {
      window.resolvePending(0, {
        result: {
          name: "Lan-Tcp-Zero",
          os: "linux",
          arch: "amd64",
          version: "v0.3.0",
          has_display: false,
        },
      });
    });
    await card("1".repeat(64)).getByText("—").waitFor();
    const legacyUpdated = await card("1".repeat(64)).innerText();
    assert.match(legacyUpdated, /在线.*未知.*—/s);
    assert.doesNotMatch(legacyUpdated, /\bLAN\b|\bTCP\b|0 ms/);

    // 4. Failure visible + locale re-translation without extra calls + retry recovery.
    await page.emulateMedia({ reducedMotion: "no-preference" });
    await page.evaluate(() => {
      window.hostStatusBehavior["3".repeat(64)] = {
        error: { code: "ERR_TIMEOUT" },
      };
    });
    await page
      .getByRole("button", { name: "快捷测速 Mesh-P2P", exact: true })
      .click();
    await card("3".repeat(64)).getByText("超时 · ERR_TIMEOUT").waitFor();
    await saveShot("native-04-error-and-retry-zh");

    // Switch locale to en-US via storage event: error & labels re-translate with zero extra bridge calls.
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

    // Retry Host 3 and recover with updated path & latency.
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

    // 5. Parallel refresh + out-of-order protection: refresh starts BEFORE probe, finishes AFTER probe.
    await page.evaluate(() => {
      window.holdNextRefresh = true;
      window.hostStatusBehavior["4".repeat(64)] = {
        result: {
          name: "Mesh-Relay",
          os: "windows",
          arch: "amd64",
          version: "v0.4.0",
          has_display: true,
          connection: "easytier-p2p",
          network_scope: "wan",
          transport_protocol: "tcp",
          latency_ms: 33,
        },
      };
    });
    await page.getByTitle("Refresh status", { exact: true }).click();
    await page
      .getByRole("button", {
        name: "Test connectivity for Mesh-Relay",
        exact: true,
      })
      .click();
    await card("4".repeat(64)).getByText("33 ms").waitFor();
    // Now release the earlier stale refresh (which still has Mesh-Relay at 192 ms / easytier-relay).
    await page.evaluate(() => {
      const idx = window.cardPending.findIndex(
        (p) => p.op === "hosts_list" && !p.settled,
      );
      window.resolvePending(idx, {
        result: JSON.parse(JSON.stringify(window.cardHosts)),
      });
    });
    await page.waitForTimeout(120);
    // Mesh-Relay must KEEP the newer 33 ms / EasyTier P2P result!
    assert.match(
      await card("4".repeat(64)).innerText(),
      /WAN.*TCP.*EasyTier P2P.*33 ms/s,
    );

    // 6. Host detail drawer Test button (single-host update, no hosts_list) + switch to another host.
    const listBeforeDetailTest = await page.evaluate(
      () => window.cardCalls.filter(([op]) => op === "hosts_list").length,
    );
    await page
      .getByRole("button", { name: "Host details Mesh-Relay", exact: true })
      .click();
    // Mesh-Relay retained its fresher single-host probe result (33 ms) even after stale refresh completed.
    await page.getByRole("dialog").getByText("Reachable · 33 ms").waitFor();
    await page.evaluate(() => {
      window.hostStatusBehavior["4".repeat(64)] = {
        result: {
          name: "Mesh-Relay",
          os: "windows",
          arch: "amd64",
          version: "v0.4.0",
          has_display: true,
          connection: "lan",
          network_scope: "wan",
          transport_protocol: "tcp",
          latency_ms: 12,
        },
      };
    });
    await page
      .getByRole("dialog")
      .getByRole("button", { name: "Test", exact: true })
      .click();
    await page.getByRole("dialog").getByText("Reachable · 12 ms").waitFor();
    assert.equal(
      await page.evaluate(
        () => window.cardCalls.filter(([op]) => op === "hosts_list").length,
      ),
      listBeforeDetailTest,
    );
    await page.keyboard.press("Escape");
    const updatedRelayText = await card("4".repeat(64)).innerText();
    assert.match(updatedRelayText, /WAN.*TCP.*12 ms/s);
    assert.doesNotMatch(updatedRelayText, /\bLAN\b|EasyTier/);
    await page
      .getByRole("button", { name: "Host details Legacy-Lan", exact: true })
      .click();
    assert.equal(
      await page.getByRole("dialog").getByText("Reachable · 12 ms").count(),
      0,
    );
    await page.keyboard.press("Escape");

    // Start slow probe on Host 6, then delete Host 6 before probe returns.
    await page.evaluate(() => {
      window.hostStatusBehavior["6".repeat(64)] = "hold";
    });
    await page
      .getByRole("button", {
        name: "Test connectivity for Legacy-Lan",
        exact: true,
      })
      .click();
    await card("6".repeat(64)).getByText("Testing…").waitFor();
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
    // Resolve the orphaned probe: must NOT throw or resurrect the deleted card.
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

    // 7. Light theme + English + narrow viewport checks & screenshots.
    await page.getByTitle("Switch to light theme", { exact: true }).click();
    await page.locator("html.light").waitFor();
    await assertNoOverflow("native-en-light-1280");
    await saveShot("native-05-cards-en-light");

    await page.setViewportSize({ width: 720, height: 480 });
    await assertNoOverflow("native-en-light-720");
    await saveShot("native-06-cards-en-light-narrow-720");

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
    await page.getByTitle("切换深色", { exact: true }).click();
    await page.locator("html:not(.light)").waitFor();
    await assertNoOverflow("native-zh-dark-720");
    await saveShot("native-07-cards-zh-dark-narrow-720");

    await page.setViewportSize({ width: 390, height: 640 });
    await assertNoOverflow("native-zh-dark-390");

    assert.deepEqual(failures, []);
    console.log(
      "PASS",
      shell,
      "PR A host cards: scope/protocol/route matrix, quick-test, keyboard, reduced-motion, error/retry, legacy, parallel/out-of-order/delete/switch, themes & narrow",
    );
  } finally {
    await page.close();
  }
}
