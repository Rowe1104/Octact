import { test } from "node:test";
import assert from "node:assert/strict";
import { nextPrompt, releaseSummary } from "../src/prompt-core.ts";
import { createDemo } from "../src/bridge/demo.ts";

const demo = createDemo();
const base = {
  ...(await demo("preferences_status")),
  activity: "idle",
  star_prompt: true,
};
const idle = await demo("update_status");
const available = { ...idle, state: "available", latest: "v0.6.0" };

test("update priority, manual visibility, atomic claim consumption and fail-closed activity", () => {
  assert.equal(nextPrompt(undefined, idle), undefined);
  assert.equal(nextPrompt(base, undefined), undefined);
  assert.equal(nextPrompt(base, idle), "star");
  assert.equal(nextPrompt({ ...base, star_prompt: false }, idle), undefined);
  assert.equal(
    nextPrompt({ ...base, star_prompt: false }, idle, "star"),
    "star",
  );
  assert.equal(
    nextPrompt({ ...base, auto_check: false, auto_check_prompt: true }, idle),
    "auto_check",
  );
  assert.equal(
    nextPrompt({ ...base, auto_check: false }, idle, "auto_check"),
    "auto_check",
  );
  assert.equal(
    nextPrompt(
      { ...base, auto_check: true, star_prompt: false },
      idle,
      "auto_check",
    ),
    undefined,
  );
  assert.equal(
    nextPrompt({ ...base, update_prompt: true }, available, "star"),
    "update",
  );
  assert.equal(
    nextPrompt({ ...base, auto_check: false, update_prompt: true }, available),
    undefined,
  );
  assert.equal(nextPrompt(base, available), undefined);
  for (const state of [
    "checking",
    "downloading",
    "ready",
    "waiting",
    "installing",
  ])
    assert.equal(nextPrompt(base, { ...idle, state }, "star"), undefined);
  for (const storage_error of ["ERR_PREFERENCES", "ERR_PREFERENCES_WRITE"]) {
    assert.equal(
      nextPrompt({ ...base, storage_error }, idle, "star"),
      undefined,
    );
    assert.equal(
      nextPrompt({ ...base, storage_error, update_prompt: true }, available),
      undefined,
    );
  }
  for (const activity of ["busy", "unknown"]) {
    assert.equal(nextPrompt({ ...base, activity }, idle), undefined);
    assert.equal(
      nextPrompt({ ...base, activity, update_prompt: true }, available),
      undefined,
    );
  }
});

test("release summaries remain short plain text and preserve Chinese and Unicode", () => {
  assert.equal(
    releaseSummary(
      "# v0.6.0\n- **新增** [状态](https://example.test) ✨\n- <b>Faster</b> startup\u202e\uFFFD",
    ),
    "新增 状态 ✨ Faster startup",
  );
  assert.equal(releaseSummary(), "");
  assert.equal(releaseSummary("# Header only\nhttps://example.test"), "");
  assert.equal(releaseSummary("✨".repeat(200)), "✨".repeat(119) + "…");
});

test("preview keeps preferences separate from network edits and never launches apps", async () => {
  const settings = await demo("settings");
  const startup = await demo("set_autostart", { enabled: true });
  const auto = await demo("set_auto_check", { enabled: false });
  assert.ok(startup.autostart && auto.autostart && !auto.auto_check);
  assert.ok(auto.revision > startup.revision);
  assert.deepEqual(await demo("settings"), settings);
  assert.deepEqual(await demo("preferences_status"), auto);
  await assert.rejects(demo("open_github"), /ERR_UPDATE_OPEN/);
});
