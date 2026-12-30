import assert from "node:assert/strict";

// The bridge fixture is reloaded after the normal suite so all mutations here
// are isolated. Exercise transitions, not only the initial number of buttons.
export async function verifyTransitions(page, locale, shot) {
  const en = locale === "en-US";
  const button = (name) => page.getByRole("button", { name, exact: true });
  const row = (name) => page.locator(".client").filter({ hasText: name });
  const batch = page.getByRole("button", { name: /^(批量配置|Batch setup) / });
  const quick = page.locator(".quick");
  const modal = page.getByRole("dialog");
  const refresh = button(en ? "Refresh" : "刷新");
  const advanced = en ? "Advanced" : "高级配置";
  const wait = async () => {
    await page.locator('section[aria-busy="false"] .client').first().waitFor();
  };
  async function read() {
    await refresh.click();
    await wait();
  }
  await page.reload();
  await page.evaluate(() => {
    window.clients[2].detected = false;
  });
  await page.locator("nav button").nth(1).click();
  await wait();
  assert.equal(await batch.count(), 0);
  await page.evaluate(() => {
    window.clients[2].detected = true;
  });
  await read();
  assert.equal(await batch.count(), 1);
  await page.evaluate(() => {
    window.clients[2].detected = false;
  });
  await read();
  assert.equal(await batch.count(), 0);
  await shot("one");
  await page.locator(".disclosure").first().click();
  for (const [client, expected, other, path] of [
    ["Cursor", "MCP JSON", "MCP TOML", "~/.cursor/mcp.json"],
    ["Codex", "MCP TOML", "MCP JSON", "~/.codex/config.toml"],
  ]) {
    const open = () =>
      row(client).getByRole("button", { name: advanced, exact: true }).click();
    await open();
    assert.equal(await quick.locator("code").first().textContent(), path);
    assert.equal(await button(expected).getAttribute("aria-pressed"), "true");
    await button(other).click();
    assert.ok(!(await quick.innerText()).includes(path));
    await shot(client + "-mismatch");
    await button(expected).click();
    assert.ok((await quick.innerText()).includes(path));
    await shot(client + "-match");
    await quick.getByTitle(en ? "Dismiss" : "关闭提示").click();
    assert.equal(await button(expected).getAttribute("aria-pressed"), "true");
    await button(other).click();
    await button(expected).click();
    assert.ok(!(await quick.innerText()).includes(path));
    await open();
    assert.ok((await quick.innerText()).includes(path));
  }
  await page.evaluate(() => {
    window.holdStatus = true;
  });
  await refresh.click();
  await page.waitForFunction(() => !!window.failStatus);
  assert.equal(await quick.count(), 0);
  await page.evaluate(() => window.failStatus());
  await page
    .getByText(/ERR_UNAVAILABLE/)
    .first()
    .waitFor();
  assert.equal(await quick.count(), 0);
  assert.equal(
    await button(en ? "Copy prompt" : "复制提示词").isDisabled(),
    true,
  );
  assert.doesNotMatch(
    await page.locator("main").innerText(),
    /config\.toml|mcp_servers|mcpServers/,
  );
  await shot("unavailable");
  await page.evaluate(() => {
    window.clients[2].config_path = "~/新目录 & β/config.toml";
  });
  await read();
  await quick.getByText("~/新目录 & β/config.toml").waitFor();
  await page.locator(".disclosure").last().click();
  await row("Antigravity")
    .getByRole("button", { name: en ? "Try repair" : "尝试修复" })
    .click();
  await modal.locator(".technical").waitFor();
  await page.evaluate(() => {
    window.clients[3].detected = false;
    window.clients[3].error = "";
  });
  await button(en ? "Check again" : "重新检查").click();
  await modal
    .getByText(
      en
        ? "Client not detected. Configure manually."
        : "未检测到客户端，可手动配置。",
    )
    .waitFor();
  assert.equal(await modal.locator(".config-row").count(), 0);
  await shot("disappeared");
  await page.evaluate(() => {
    window.clients.splice(3, 1);
  });
  await button(en ? "Check again" : "重新检查").click();
  await modal
    .getByText(
      en
        ? "Client not detected. Configure manually."
        : "未检测到客户端，可手动配置。",
    )
    .waitFor();
  assert.equal(await modal.locator(".config-row").count(), 0);
  await page.keyboard.press("Escape");
  await page.evaluate(() => {
    window.clients[2].detected = true;
    window.clients[0].config_path =
      "E:/" + "工作目录-long/".repeat(30) + "mcp.json";
    window.clients[0].skills_dir = window.clients[3].skills_dir =
      "E:/" + "共享目录-beta/".repeat(40) + "skills";
    window.rejectCodex = true;
  });
  await read();
  await page.setViewportSize({ width: 720, height: 480 });
  const manage = () =>
    row("Orca")
      .getByRole("button", { name: en ? "Manage" : "管理" })
      .click();
  await manage();
  await modal
    .getByText(en ? "Copy paths" : "复制路径", { exact: true })
    .click();
  await modal
    .getByRole("button", { name: en ? "Copy config path" : "复制配置路径" })
    .waitFor();
  const remove = button(en ? "Remove setup" : "移除配置");
  await remove.click();
  const cancel = button(en ? "Cancel" : "取消");
  const confirm = button(en ? "Remove" : "确认移除");
  const visible = async (b) =>
    assert.ok(
      await b.evaluate((el) => {
        const r = el.getBoundingClientRect();
        return (
          r.y >= 4 &&
          r.bottom <= innerHeight - 4 &&
          r.left >= 4 &&
          r.right <= innerWidth - 4 &&
          document.elementFromPoint(r.x + r.width / 2, r.bottom - 1) === el
        );
      }),
    );
  await visible(cancel);
  await visible(confirm);
  assert.ok(await cancel.evaluate((el) => document.activeElement === el));
  await page.keyboard.press("Tab");
  assert.ok(
    await confirm.evaluate(
      (el) =>
        document.activeElement === el &&
        getComputedStyle(el).outlineStyle !== "none",
    ),
  );
  await shot("long-confirm-start");
  await modal.locator(".remove-note").evaluate((el) => {
    el.scrollTop = el.scrollHeight;
  });
  await visible(cancel);
  await visible(confirm);
  await shot("long-confirm");
  await cancel.click();
  await modal.locator(".disconnect button:focus").waitFor();
  await page.keyboard.press("Escape");
  assert.deepEqual(await page.evaluate(() => window.changes), []);
  await page.setViewportSize({ width: 1194, height: 659 });
  await batch.click();
  await page.getByText(/ERR_SETUP_IO/).waitFor();
  await wait();
  assert.equal(await batch.count(), 0);
  await shot("partial-one");
  await page.evaluate(() => {
    window.rejectCodex = false;
  });
  await row("Codex")
    .getByRole("button", { name: en ? "Configure" : "一键配置", exact: true })
    .click();
  await wait();
  assert.equal(await batch.count(), 0);
  await read();
  assert.equal(await batch.count(), 0);
  await page.evaluate(() => {
    window.failCleanup = true;
  });
  await manage();
  await remove.click();
  await confirm.click();
  await wait();
  await page.getByText(/ERR_SETUP_IO/).waitFor();
  await read();
  await shot("cleanup-retry");
  await manage();
  await remove.click();
  await confirm.click();
  await wait();
  await row("Orca")
    .getByRole("button", { name: en ? "Manage" : "管理" })
    .waitFor({ state: "hidden" });
  assert.equal(
    await page.evaluate(
      () => window.changes.filter((c) => c.agent === "orca").length,
    ),
    2,
  );
  assert.equal(await batch.count(), 0);
  await read();
  assert.equal(await batch.count(), 0);
  await page.evaluate(() => {
    window.clients[1].mcp_installed = false;
  });
  await read();
  assert.equal(await batch.count(), 1);
  console.log(
    "PASS",
    locale,
    "format, stale status, missing target, focus, batch 2/1/0/1/2",
  );
}
