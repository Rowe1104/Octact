// Only the test context supplies this binding. No OS input or remote page.
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { chromium } from "playwright-core";

const url = "https://octact.invalid/index.html";
const html = readFileSync("dist/workbench.html", "utf8").replaceAll(
  "OCTACT_DOCUMENT_TOKEN",
  "layout-test-document-000000000001",
);
const browser = await chromium.launch({
  channel: "chrome",
  executablePath: process.env.CHROME_PATH,
  headless: true,
  args: ["--disable-background-networking", "--disable-sync"],
});
const sizes = [
  [1024, 681],
  [1180, 780],
  [1121, 780],
  [1120, 780],
  [901, 681],
  [900, 681],
  [761, 600],
  [760, 600],
  [720, 460],
];
try {
  const page = await browser.newPage();
  page.setDefaultTimeout(5000);
  const errors = [];
  page.on("pageerror", (err) => errors.push(err.message));
  await page.route("**/*", (route) =>
    route.request().url() === url
      ? route.fulfill({ contentType: "text/html; charset=utf-8", body: html })
      : route.abort(),
  );
  await page.addInitScript(() => {
    let paused = false;
    window.webkit = {
      messageHandlers: {
        octact: {
          postMessage(raw) {
            const { op, id, nonce } = JSON.parse(raw.slice(1));
            let result;
            if (op === "readAudit") result = { items: [], next_cursor: null };
            else if (op === "pause" && raw.startsWith("S")) {
              paused = true;
              result = { paused };
            } else if (op === "readIdentity") {
              result = {
                name: "node-1234",
                os: "darwin",
                paused,
                enabled: !!window.controlled && !paused,
                listen: null,
                indicator: true,
                active:
                  paused || !window.controlled
                    ? null
                    : {
                        source: "example-device-with-a-long-local-alias",
                        action: "node.status",
                      },
              };
            } else if (op === "listNodes") result = [];
            else throw Error("unexpected request");
            window.postMessage(
              JSON.stringify({ v: 1, id, nonce, result }),
              location.origin,
            );
          },
        },
      },
    };
  });
  for (const light of [false, true]) {
    await page.goto(url);
    await page
      .locator("header .safety:visible,footer .compactSafety:visible")
      .filter({ hasText: "入站关闭" })
      .waitFor();
    if (light) await page.getByTitle("切换主题").click();
    for (const phase of ["ready", "controlled", "paused"]) {
      const paused = phase === "paused";
      if (phase === "controlled") {
        await page.evaluate(() => (window.controlled = true));
        await page.getByTitle("回查状态").click();
        await page.locator("footer .pulse").waitFor();
      }
      if (paused) {
        await page.locator("header .stop").click();
        await page.locator("header .primary").waitFor();
      }
      for (const [width, height] of sizes) {
        await page.setViewportSize({ width, height });
        const result = await page.evaluate(async () => {
          await document.fonts.ready;
          const get = (selector) => document.querySelector(selector);
          const box = (selector) => get(selector).getBoundingClientRect();
          const text = get(".brand .text");
          const range = document.createRange();
          range.selectNodeContents(text);
          const brand = box(".brand");
          const mark = box(".brand .mark");
          const word = range.getBoundingClientRect();
          const action = box("header > button.stop,header > button.primary");
          // AppKit's DragStrip covers x=0..320, y=4..48 in content points.
          const safe = [
            ...document.querySelectorAll("header button, header .safety"),
          ].every((el) => {
            const r = el.getBoundingClientRect();
            if (
              getComputedStyle(el).display === "none" ||
              (el.matches(".safety") && r.width <= 1)
            )
              return true;
            const hit = document.elementFromPoint(
              r.x + r.width / 2,
              r.y + r.height / 2,
            );
            return (
              r.width > 0 &&
              r.height >= 30 &&
              r.left >= 320 &&
              r.right <= innerWidth &&
              r.bottom <= innerHeight &&
              el.contains(hit)
            );
          });
          return {
            shell: document.documentElement.dataset.shell,
            light: document.documentElement.classList.contains("light"),
            label: text.textContent,
            lines: range.getClientRects().length,
            complete:
              innerWidth <= 900
                ? word.width === 0
                : word.left >= mark.right &&
                  word.right <= brand.right &&
                  word.top >= brand.top &&
                  word.bottom <= brand.bottom,
            mark:
              mark.left >= 78 && mark.width === 24 && mark.right <= brand.right,
            fits:
              get("aside").scrollWidth <= get("aside").clientWidth &&
              get("header").scrollWidth <= get("header").clientWidth,
            safe,
            actionX: action.left,
            pause: get(
              "header > button.stop,header > button.primary",
            ).innerText.trim(),
            system: get(".me small").textContent,
          };
        });
        const label = JSON.stringify({ phase, width, height, ...result });
        assert.equal(result.lines, width > 900 ? 1 : 0, label);
        assert.ok(result.complete && result.label === "Octact", label);
        assert.ok(result.mark && result.safe && result.fits, label);
        assert.equal(result.shell, "darwin", label);
        assert.equal(result.light, light, label);
        assert.equal(result.pause, paused ? "本机恢复" : "急停", label);
        assert.equal(result.system, "macOS · 本机", label);
        console.log("PASS", label);
      }
    }
  }
  assert.deepEqual(errors, []);
} finally {
  await browser.close();
}
