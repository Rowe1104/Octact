import assert from "node:assert/strict";

// Use the native suite's origin-checked mock bridge. Hold replies rather than
// racing screenshots or user actions against network delays.
export async function verifyFeedbackBoundaries({
  page,
  address,
  hold,
  release,
  capture,
}) {
  const button = (name) => page.getByRole("button", { name, exact: true });
  const tab = (name) => page.getByTitle(name, { exact: true }).click();
  const count = (op) =>
    page.evaluate(
      (key) => window.events.filter((e) => e.op === key).length,
      op,
    );
  const fresh = async (name) => {
    await page.goto(address);
    await page.getByText("本机服务运行中").waitFor();
    if (name) await tab(name);
  };
  const twice = (locator) =>
    locator.evaluate((el) => {
      el.click();
      el.click();
    });
  const queue = (op, ...responses) =>
    page.evaluate(
      ([key, values]) => {
        window.nextResponses[key] = values;
      },
      [op, responses],
    );
  const failures = [];
  async function check(label, test) {
    try {
      await test();
      console.log("PASS", label);
    } catch (e) {
      failures.push(e);
      console.log("FAIL", label, e.message);
    }
  }
  const alias = page.getByLabel("本机别名");
  const network = page.getByLabel("网络名称", { exact: true });
  const secret = page.locator('.mesh input[autocomplete="new-password"]');
  const save = button("保存设置");
  const submitTwice = () =>
    page.locator("form.prefs").evaluate((el) => {
      el.requestSubmit();
      el.requestSubmit();
    });
  const state = page.locator(".save");
  const copy = button("复制组网凭据");

  await check("1a. saved credentials belong to one snapshot", async () => {
    await fresh("设置");
    await button("显示同网密钥").click();
    await page.locator('.mesh input[type="text"][autocomplete]').waitFor();
    await queue("mesh_credentials", {
      network: "NewServerName",
      key: "changed-fixture",
    });
    await copy.click();
    await page.waitForFunction(() => !!window.copiedText);
    assert.ok(
      await page.evaluate(
        () =>
          window.copiedText ===
          "网络名称 NewServerName\n同网密钥 changed-fixture",
      ),
      "mixed an old name or revealed secret with new credentials",
    );
    await network.fill("DraftName");
    await secret.fill("draft-fixture");
    await copy.click();
    await page.waitForFunction(
      () => window.copiedText === "网络名称 DraftName\n同网密钥 draft-fixture",
    );
    await secret.fill("");
    await hold("mesh_credentials", "stale-copy");
    await copy.click();
    await network.fill("AnotherDraft");
    await release("stale-copy");
    assert.ok(
      await page.evaluate(
        () =>
          window.copiedText === "网络名称 DraftName\n同网密钥 draft-fixture",
      ),
      "invalidated clipboard request was still applied",
    );
  });

  await check(
    "1b. save + theme overlap, failed readback, read-only recovery",
    async () => {
      await fresh("设置");
      await alias.fill("NewAlias");
      await network.fill("NewNetwork");
      await hold("settings_update", "save", "theme");
      await save.click();
      await button("浅色").click();
      await release("save");
      await copy.click();
      await page.waitForFunction(() => !!window.copiedText);
      assert.ok(
        await page.evaluate(
          () =>
            window.copiedText ===
            "网络名称 NewNetwork\n同网密钥 redacted-mock-secret-value",
        ),
        "copied credentials do not match the saved network",
      );
      assert.equal(await alias.inputValue(), "NewAlias");
      assert.ok(await alias.isDisabled());
      assert.doesNotMatch(await state.innerText(), /设置已同步/);
      await queue(
        "settings",
        { hold: "verify", fail: "ERR_TIMEOUT" },
        { hold: "retry" },
      );
      await release("theme");
      await release("verify");
      await state.getByText("设置尚未核对").waitFor();
      await capture(page, "repair-01-verification-failed");
      await tab("主机");
      await tab("设置");
      assert.equal(await network.inputValue(), "NewNetwork");
      assert.equal(await alias.inputValue(), "NewAlias");
      assert.ok(await save.isDisabled());
      assert.doesNotMatch(await state.innerText(), /设置已同步/);
      await submitTwice();
      const reads = await count("settings");
      await twice(button("重新读取设置"));
      await release("retry");
      await state.getByText("设置已同步").waitFor();
      assert.equal(await count("settings"), reads + 1);
      assert.equal(await count("settings_update"), 2);
      assert.equal(await network.inputValue(), "NewNetwork");
      assert.ok(await alias.isEnabled());
    },
  );

  await check(
    "1c. contradictory readback cannot erase a submitted draft",
    async () => {
      await fresh("设置");
      await alias.fill("KeepMyAlias");
      await hold("settings_update", "save", "theme");
      await save.click();
      await button("浅色").click();
      await release("save");
      await queue("settings", {
        hold: "conflict",
        settings: { name: "DifferentAlias" },
      });
      await release("theme");
      await release("conflict");
      assert.equal(await alias.inputValue(), "KeepMyAlias");
      assert.doesNotMatch(await state.innerText(), /设置已同步/);
      assert.ok(await save.isEnabled());
      await button("撤销更改").click();
      assert.equal(await alias.inputValue(), "DifferentAlias");
      assert.equal(await count("settings_update"), 2);
    },
  );

  await check(
    "2. save mutex, timeout and draft survive navigation",
    async () => {
      await fresh("设置");
      await alias.fill("FirstSave");
      await queue("settings_update", { hold: "save", fail: "ERR_TIMEOUT" });
      await queue("settings", { hold: "recheck" });
      await twice(save);
      await tab("主机");
      await tab("设置");
      assert.ok(await alias.isDisabled(), "remount released the save lock");
      assert.equal(await alias.inputValue(), "FirstSave");
      await submitTwice();
      assert.ok(await button("English").isEnabled());
      assert.ok(await button("检查更新").isEnabled());
      await capture(page, "repair-02-remounted-save");
      await release("save");
      await page.waitForFunction(() => !!window.held.recheck);
      await submitTwice();
      assert.equal(await count("settings_update"), 1);
      await release("recheck");
      await state.getByText(/ERR_TIMEOUT/).waitFor();
      await tab("主机");
      await tab("设置");
      assert.ok(await alias.isEnabled());
      assert.equal(await alias.inputValue(), "FirstSave");
      await state.getByText(/ERR_TIMEOUT/).waitFor();
      await alias.fill("SecondSave");
      await twice(save);
      await state.getByText("设置已同步").waitFor();
      assert.equal(await count("settings_update"), 2);
      assert.equal(await alias.inputValue(), "SecondSave");
    },
  );

  // Record field names and comparison results only, never credential values.
  const writes = () =>
    page.evaluate(() =>
      window.events
        .filter((e) => e.op === "settings_update")
        .map((e) => e.fields),
    );
  const reenter = async () => {
    await tab("主机");
    await tab("设置");
  };
  const switchNetwork = async (name) => {
    await hold("settings", "external");
    await page.evaluate((n) => window.externalMesh(n), name);
    await release("external");
  };
  const copyMatches = async (name, key) => {
    const n = await page.evaluate(() => window.copyCount);
    await copy.click();
    await page.waitForFunction((prev) => window.copyCount > prev, n);
    const correct = await page.evaluate(
      ([name, key]) =>
        window.copiedText === "网络名称 " + name + "\n同网密钥 " + key,
      [name, key],
    );
    assert.ok(correct, "clipboard did not contain the intended pair");
  };

  for (const failed of [false, true]) {
    await check(
      "C. theme timeout preserves explicit draft during " +
        (failed ? "failed" : "pending") +
        " readback",
      async () => {
        await fresh("设置");
        await network.fill("DraftOnly");
        await secret.fill("draft-fixture");
        await queue("settings_update", { hold: "theme", fail: "ERR_TIMEOUT" });
        await queue("settings", {
          hold: "read",
          fail: failed ? "ERR_TIMEOUT" : undefined,
        });
        await button("浅色").click();
        await release("theme");
        await page.waitForFunction(() => !!window.held.read);
        if (failed) await release("read");
        await copyMatches("DraftOnly", "draft-fixture");
        if (!failed) await release("read");
        assert.deepEqual(await writes(), [["theme"]]);
        assert.equal(await count("mesh_credentials"), 0);
        assert.equal(await network.inputValue(), "DraftOnly");
        assert.ok(await alias.isEnabled());
        await capture(
          page,
          failed ? "repair-theme-read-error" : "repair-theme-read-success",
        );
      },
    );
  }

  for (const rename of [true, false]) {
    await check(
      "B. pending credentials block stale copies, " +
        (rename ? "rename and rotate" : "rotate only"),
      async () => {
        await fresh("设置");
        if (rename) await network.fill("NewNetwork");
        await secret.fill("draft-fixture");
        await hold("settings_update", "save");
        await hold("mesh_credentials", "old");
        await save.click();
        assert.ok(await button("检查更新").isEnabled());
        await copy.evaluate((el) => el.click());
        const readStarted = await count("mesh_credentials");
        if (readStarted && rename) await release("old");
        await release("save");
        if (readStarted && !rename) await release("old");
        await state.getByText("设置已同步").waitFor();
        assert.equal(
          await page.evaluate(() => window.copyCount),
          0,
          "old clipboard write",
        );
        assert.equal(await button("已复制").count(), 0);
        assert.equal(readStarted, 0);
        await queue("mesh_credentials");
        await copyMatches(rename ? "NewNetwork" : "lab-net", "draft-fixture");
        assert.deepEqual(await writes(), [
          rename ? ["mesh_name", "mesh_secret"] : ["mesh_secret"],
        ]);
      },
    );
  }

  await check(
    "B. key-only success unlocks copy before theme, late readback invalidates earlier copy",
    async () => {
      await fresh("设置");
      await secret.fill("draft-fixture");
      await hold("settings_update", "save", "theme");
      await save.click();
      await button("浅色").click();
      await release("save");
      await hold("mesh_credentials", "copy");
      await copy.click();
      await hold("settings", "verify");
      await release("theme");
      await release("verify");
      await release("copy");
      assert.equal(
        await page.evaluate(() => window.copyCount),
        0,
        "copy crossed credential verification",
      );
      await copyMatches("lab-net", "draft-fixture");
      assert.deepEqual(await writes(), [["mesh_secret"], ["theme"]]);
      await switchNetwork("Replacement");
      assert.equal(await button("已复制").count(), 0);
      await copyMatches("Replacement", "external-fixture");
    },
  );

  await check(
    "B. ordinary save allows copy, external change invalidates reads and late errors",
    async () => {
      await fresh("设置");
      await alias.fill("LocalEdit");
      await hold("settings_update", "ordinary");
      await save.click();
      await copyMatches("lab-net", "redacted-mock-secret-value");
      await release("ordinary");
      assert.deepEqual(await writes(), [["name"]]);
      await switchNetwork("Other");
      assert.equal(
        await button("已复制").count(),
        0,
        "stale copy confirmation",
      );
      await queue(
        "mesh_credentials",
        { hold: "copy" },
        { hold: "reveal", fail: "ERR_TIMEOUT" },
      );
      await copy.click();
      await button("显示同网密钥").click();
      await switchNetwork("Current");
      await release("copy");
      await release("reveal");
      assert.equal(
        await page.evaluate(() => window.copyCount),
        1,
        "late read copied old credentials",
      );
      assert.equal(await page.locator('[role="alert"]').count(), 0);
      await copyMatches("Current", "external-fixture");
    },
  );

  await check(
    "B. timed out key write stays isolated until a successful read",
    async () => {
      await fresh("设置");
      await secret.fill("draft-fixture");
      await queue("settings_update", { fail: "ERR_TIMEOUT" });
      await queue("settings", { fail: "ERR_UNAVAILABLE" }, { hold: "retry" });
      await save.click();
      await state.getByText("设置尚未核对").waitFor();
      await reenter();
      assert.ok(await copy.isDisabled());
      await twice(button("重新读取设置"));
      assert.ok(await copy.isDisabled());
      await release("retry");
      await copyMatches("lab-net", "draft-fixture");
      assert.deepEqual(await writes(), [["mesh_secret"]]);
      assert.ok(await save.isEnabled());
    },
  );

  for (const generate of [false, true]) {
    await check(
      "A. navigation drops unsubmitted " +
        (generate ? "generated" : "typed") +
        " secret and unrelated edits",
      async () => {
        await fresh("设置");
        if (generate) await button("生成新随机密钥").click();
        else await secret.fill("draft-fixture");
        await reenter();
        const retained = await secret.evaluate((el) => !!el.value);
        if (generate) await button("直接退出 Octact").click();
        else await alias.fill("OnlyAlias");
        await save.click();
        await state.getByText("设置已同步").waitFor();
        assert.deepEqual(await writes(), [
          generate ? ["close_behavior"] : ["name"],
        ]);
        assert.equal(retained, false);
        assert.equal(await network.inputValue(), "lab-net");
      },
    );
  }

  await check(
    "A. ordinary edits are local, failed submissions survive",
    async () => {
      await fresh("设置");
      await alias.fill("Abandoned");
      await network.fill("Unused");
      await button("直接退出 Octact").click();
      await reenter();
      assert.equal(await alias.inputValue(), "Workstation-A");
      assert.equal(await network.inputValue(), "lab-net");
      assert.ok(await save.isDisabled());
      await alias.fill("Submitted");
      await queue("settings_update", { fail: "ERR_INVALID_CONFIG" });
      await save.click();
      await state.getByText(/ERR_INVALID_CONFIG/).waitFor();
      await secret.fill("draft-fixture");
      await reenter();
      assert.ok(await secret.evaluate((el) => !el.value));
      assert.equal(await alias.inputValue(), "Submitted");
      await state.getByText(/ERR_INVALID_CONFIG/).waitFor();
      await save.click();
      await state.getByText("设置已同步").waitFor();
      assert.deepEqual(await writes(), [["name"], ["name"]]);
    },
  );

  await check(
    "A. hidden, unsubmitted mesh edits do not reappear after disabling mesh",
    async () => {
      await fresh("设置");
      await secret.fill("draft-fixture");
      await page.locator("#settings-mesh").getByRole("switch").click();
      await queue("settings_update", {
        hold: "toggle",
        fail: "ERR_INVALID_CONFIG",
      });
      await save.click();
      await reenter();
      await release("toggle");
      await page.locator("#settings-mesh").getByRole("switch").click();
      assert.ok(await secret.evaluate((el) => !el.value));
      assert.deepEqual(await writes(), [["easytier_enabled"]]);
    },
  );

  for (const mode of ["typed", "generated", "explicit"]) {
    await check(
      "G. clearing " +
        mode +
        " secret tracks external name and exact write fields",
      async () => {
        await fresh("设置");
        const explicit = mode === "explicit";
        if (explicit) await network.fill("Chosen");
        if (mode === "generated") await button("生成新随机密钥").click();
        else await secret.fill("draft-fixture");
        await secret.fill("");
        await switchNetwork("ServerNew");
        const after = await network.inputValue();
        const wasDirty = await save.isEnabled();
        await button("直接退出 Octact").click();
        await save.click();
        await state.getByText("设置已同步").waitFor();
        assert.deepEqual(await writes(), [
          explicit ? ["close_behavior", "mesh_name"] : ["close_behavior"],
        ]);
        assert.equal(after, explicit ? "Chosen" : "ServerNew");
        assert.equal(wasDirty, explicit);
        await copyMatches(after, "external-fixture");
      },
    );
  }

  await check(
    "G. network changes while key draft is present require explicit intent",
    async () => {
      await fresh("设置");
      await secret.fill("draft-fixture");
      await switchNetwork("ServerNew");
      await copyMatches("lab-net", "draft-fixture");
      await submitTwice();
      assert.deepEqual(await writes(), []);
      await secret.fill("");
      assert.equal(await network.inputValue(), "ServerNew");
      assert.ok(await save.isDisabled());
    },
  );

  // A failed write is recoverable until explicitly withdrawn, even when
  // the error banner has already been dismissed. Never log the key.
  const clearKey = async () => {
    await secret.press("Control+a");
    await secret.press("Backspace");
    assert.ok(await secret.evaluate((el) => !el.value));
  };
  const rejectSave = async (fail) => {
    await queue("settings_update", { hold: "reject", fail });
    if (fail === "ERR_TIMEOUT") await hold("settings", "readback");
    await twice(save);
    await release("reject");
    if (fail === "ERR_TIMEOUT") {
      assert.ok(await secret.isDisabled());
      await release("readback");
    }
    await state.getByText(new RegExp(fail)).waitFor();
    assert.ok(await secret.isEnabled());
  };
  for (const failure of ["ERR_BUSY", "ERR_INVALID_CONFIG", "ERR_TIMEOUT"]) {
    for (const discard of [false, true]) {
      await check(
        "J. " +
          failure +
          " " +
          (discard ? "discard" : "keyboard clear") +
          " after failed key submission",
        async () => {
          await fresh("设置");
          await secret.fill("draft-fixture");
          await rejectSave(failure);
          if (discard) await button("撤销更改").click();
          else {
            if (failure !== "ERR_BUSY")
              await state.getByTitle("关闭提示").click();
            await clearKey();
          }
          await state.getByText("设置已同步").waitFor();
          await copyMatches("lab-net", "redacted-mock-secret-value");
          // More edits after withdrawal remain local to this page.
          if (failure === "ERR_INVALID_CONFIG")
            await button("生成新随机密钥").click();
          if (failure === "ERR_TIMEOUT")
            await secret.fill("unsubmitted-fixture");
          await reenter();
          const returned = await secret.evaluate((el) => !!el.value);
          await copy.click();
          await page.waitForFunction(() => window.copyCount === 2);
          const matchesSaved = await page.evaluate(
            () =>
              window.copiedText ===
              "网络名称 lab-net\n同网密钥 redacted-mock-secret-value",
          );
          assert.deepEqual(await writes(), [["mesh_secret"]]);
          const changeAlias = failure === "ERR_BUSY";
          if (changeAlias) await alias.fill("OnlyAlias");
          else await button("直接退出 Octact").click();
          await save.click();
          await state.getByText("设置已同步").waitFor();
          const fields = await writes();
          console.log("withdrawal", {
            failure,
            discard,
            returned,
            matchesSaved,
            fields,
          });
          assert.deepEqual(fields, [
            ["mesh_secret"],
            [changeAlias ? "name" : "close_behavior"],
          ]);
          assert.ok(!returned && matchesSaved);
        },
      );
    }
  }

  await check(
    "H. clearing a rejected secret also removes its old network binding",
    async () => {
      await fresh("设置");
      await secret.fill("draft-fixture");
      await rejectSave("ERR_INVALID_CONFIG");
      await switchNetwork("ServerNew");
      await clearKey();
      await reenter();
      assert.equal(await network.inputValue(), "ServerNew");
      assert.ok(await secret.evaluate((el) => !el.value));
      await copyMatches("ServerNew", "external-fixture");
      await button("直接退出 Octact").click();
      await save.click();
      await state.getByText("设置已同步").waitFor();
      assert.deepEqual(await writes(), [["mesh_secret"], ["close_behavior"]]);
    },
  );

  await check(
    "H. restore fields individually, keeping explicit name and other failed edits",
    async () => {
      await fresh("设置");
      const listen = page.getByLabel(/监听地址与端口/);
      await alias.fill("KeepAlias");
      await network.fill("Chosen");
      await secret.fill("draft-fixture");
      await listen.fill("0.0.0.0:7900");
      await page.locator(".mesh textarea").fill("tcp://changed.example:11010");
      await button("直接退出 Octact").click();
      await rejectSave("ERR_BUSY");
      await clearKey();
      await listen.fill("0.0.0.0:7680");
      await button("恢复默认公共节点").click();
      await button("最小化到系统托盘").click();
      await reenter();
      assert.ok(await secret.evaluate((el) => !el.value));
      assert.equal(await network.inputValue(), "Chosen");
      assert.equal(await alias.inputValue(), "KeepAlias");
      await copyMatches("Chosen", "redacted-mock-secret-value");
      await capture(page, "withdrawal-partial-recovery");
      await save.click();
      await state.getByText("设置已同步").waitFor();
      assert.deepEqual(await writes(), [
        [
          "close_behavior",
          "listen_addr",
          "mesh_name",
          "mesh_secret",
          "name",
          "relay_peers",
        ],
        ["mesh_name", "name"],
      ]);
    },
  );

  await check(
    "H. reverting failed alias and explicit network preserves an unwithdrawn secret",
    async () => {
      await fresh("设置");
      await alias.fill("Retract");
      await network.fill("RetractNetwork");
      await secret.fill("draft-fixture");
      await rejectSave("ERR_INVALID_CONFIG");
      await alias.fill("Workstation-A");
      await network.fill("lab-net");
      await alias.fill("Transient");
      await reenter();
      assert.equal(await alias.inputValue(), "Workstation-A");
      assert.equal(await network.inputValue(), "lab-net");
      await copyMatches("lab-net", "draft-fixture");
      await clearKey();
      await switchNetwork("ServerNew");
      await reenter();
      assert.equal(await network.inputValue(), "ServerNew");
      assert.ok(await save.isDisabled());
      assert.deepEqual(await writes(), [["mesh_name", "mesh_secret", "name"]]);
    },
  );

  await check(
    "H. restored mesh switch remains restored across navigation",
    async () => {
      await fresh("设置");
      const toggle = page.locator("#settings-mesh").getByRole("switch");
      await toggle.click();
      await queue("settings_update", { fail: "ERR_BUSY" });
      await save.click();
      await state.getByText(/ERR_BUSY/).waitFor();
      await toggle.click();
      await reenter();
      assert.ok(await toggle.isChecked());
      assert.ok(await save.isDisabled());
      assert.deepEqual(await writes(), [["easytier_enabled"]]);
    },
  );

  for (const mode of ["修改别名", "更新连接码"]) {
    await check("4. probe cannot interrupt " + mode, async () => {
      await fresh();
      await button("主机详情 Node-Alpha").click();
      await button(mode).click();
      const rename = mode === "修改别名";
      const input = page.locator(rename ? "dialog input" : "dialog #code");
      const value = rename
        ? "DraftAlias"
        : "octact://connect?v=2&id=" +
          "a".repeat(64) +
          "&name=Sample&lan=192.0.2.20:7680&tok=" +
          "A".repeat(43);
      await input.fill(value);
      await queue("hosts_update", { hold: "save", fail: "ERR_TIMEOUT" });
      await page.locator("dialog form").evaluate((el) => {
        el.requestSubmit();
        el.closest("dialog").querySelector(".compact button.primary").click();
      });
      const probe = button("测试连通");
      assert.ok(await probe.isDisabled(), "probe enabled while editing");
      await twice(probe);
      await release("save");
      await page
        .locator('dialog [role="alert"]')
        .getByText(/ERR_TIMEOUT/)
        .waitFor();
      assert.ok((await input.inputValue()) === value, "lost submitted draft");
      assert.equal(await count("host_status"), 0);
      assert.ok(await probe.isEnabled());
      if (rename) await capture(page, "repair-04-host-edit-timeout");
    });
  }

  const exportButton = (f) => button("导出 " + f);
  const result = (f) =>
    page
      .locator(".banner")
      .filter({ has: page.locator("strong", { hasText: f }) });
  await check(
    "5a. both export paths copy and dismiss independently in either order",
    async () => {
      await fresh("审计日志");
      await page.locator("tbody tr").first().waitFor();
      for (const first of ["CSV", "JSONL"]) {
        const last = first === "CSV" ? "JSONL" : "CSV";
        await hold("audit_export", "JSONL", "CSV");
        await twice(exportButton("JSONL"));
        await twice(exportButton("CSV"));
        await release(first);
        await release(last);
        assert.equal(
          await page.locator('.banner[role="status"]').count(),
          2,
          "lost an export path",
        );
        await capture(page, "repair-05-exports-" + first);
        for (const f of [first, last]) {
          const path = "/mock/audit." + f.toLowerCase();
          assert.ok((await result(f).innerText()).includes(path));
          await result(f)
            .getByRole("button", { name: /复制文件路径/ })
            .click();
          await page.waitForFunction((p) => window.copiedText === p, path);
          await result(f).getByTitle("关闭提示").click();
          assert.equal(await result(f).count(), 0);
        }
      }
      assert.equal(await count("audit_export"), 4);
    },
  );
  await check(
    "5b. mixed export outcomes, separate errors and retry",
    async () => {
      await fresh("审计日志");
      await page.locator("tbody tr").first().waitFor();
      await queue(
        "audit_export",
        { hold: "json", fail: "ERR_TIMEOUT" },
        { hold: "csv" },
        { fail: "ERR_BUSY" },
      );
      await exportButton("JSONL").click();
      await exportButton("CSV").click();
      await release("csv");
      await release("json");
      assert.equal(
        await result("JSONL").count(),
        1,
        "missing format for failed export",
      );
      await result("JSONL")
        .getByText(/ERR_TIMEOUT/)
        .waitFor();
      await result("CSV")
        .getByText(/audit.csv/)
        .waitFor();
      await exportButton("CSV").click();
      await result("CSV")
        .getByText(/ERR_BUSY/)
        .waitFor();
      await result("JSONL")
        .getByText(/ERR_TIMEOUT/)
        .waitFor();
      await result("CSV").getByTitle("关闭提示").click();
      await result("JSONL")
        .getByText(/ERR_TIMEOUT/)
        .waitFor();
      await exportButton("CSV").click();
      await result("CSV")
        .getByText(/audit.csv/)
        .waitFor();
      await result("JSONL")
        .getByText(/ERR_TIMEOUT/)
        .waitFor();
    },
  );
  await check(
    "6. invalidated secret failures stay hidden, current errors translate",
    async () => {
      for (const edit of ["generate", "type", "toggle", "discard"]) {
        await fresh("设置");
        if (edit === "discard") await alias.fill("Temporary");
        await queue("mesh_credentials", { hold: "read", fail: "ERR_TIMEOUT" });
        await button("显示同网密钥").click();
        if (edit === "generate") await button("生成新随机密钥").click();
        if (edit === "type") await secret.fill("new-fixture");
        if (edit === "toggle") {
          const toggle = page.locator("#settings-mesh").getByRole("switch");
          await toggle.click();
          await toggle.click();
        }
        if (edit === "discard") await button("撤销更改").click();
        await release("read");
        assert.equal(
          await page.locator('.mesh [role="alert"]').count(),
          0,
          "late failure after " + edit,
        );
        assert.equal(await secret.getAttribute("type"), "password");
      }
      await queue("mesh_credentials", { fail: "ERR_TIMEOUT" });
      await button("显示同网密钥").click();
      await page
        .locator(".mesh")
        .getByText(/请求超时/)
        .waitFor();
      await button("English").click();
      await page
        .locator(".mesh")
        .getByText(/Request timed out/)
        .waitFor();
      assert.equal(await count("mesh_credentials"), 2);
    },
  );

  await check("7. audit pseudo-element respects reduced motion", async () => {
    await fresh("审计日志");
    await page.locator("tbody tr").first().waitFor();
    await page.emulateMedia({ reducedMotion: "reduce" });
    await hold("audit_query");
    await tab("刷新日志");
    const line = page.locator(".oct-progress-line");
    await line.waitFor();
    const motion = () =>
      line.evaluate((el) => {
        const css = getComputedStyle(el, "::after");
        return [css.animationName, css.transform];
      });
    const a = await motion();
    await page.waitForTimeout(310);
    const b = await motion();
    await capture(page, "repair-07-reduced-audit");
    await release("audit_query");
    await page.emulateMedia({ reducedMotion: "no-preference" });
    assert.deepEqual(a, ["none", "none"]);
    assert.deepEqual(b, a);
  });

  for (const en of [false, true]) {
    await check(
      "8. stable batch layout " + (en ? "en-light" : "zh-dark"),
      async () => {
        await page.setViewportSize(
          en ? { width: 720, height: 480 } : { width: 1280, height: 860 },
        );
        await fresh("设置");
        if (en) {
          await button("English").click();
          await button("Light").click();
          await page.locator("html.light").waitFor();
        }
        const long = "Code Assistant with a very long display name";
        await queue("integration_status", { clientNames: ["A", long] });
        await tab(en ? "Connect AI" : "连接 AI");
        await page.locator(".client").first().waitFor();
        const refresh = page.locator(".setup-heading button[title]");
        const x = async () => (await refresh.boundingBox()).x;
        const before = await x();
        await hold("setup_apply", "first", "second");
        await button(en ? "Batch setup (2)" : "批量配置 (2)").click();
        await page.getByText(/1\/2 · A/).waitFor();
        const during = await x();
        await release("first");
        await page.getByText(/2\/2 · Code Assistant/).waitFor();
        await capture(page, en ? "repair-08-compact-en" : "repair-08-wide-zh");
        const next = await x();
        const fits = await page
          .locator("header,.setup-heading,.client,.oct-batch-status")
          .evaluateAll((els) =>
            els.every((el) => el.scrollWidth <= el.clientWidth),
          );
        await release("second");
        await page.locator(".setup-heading button[title]:enabled").waitFor();
        assert.equal(
          await page
            .getByRole("button", { name: /^(批量配置|Batch setup)/ })
            .count(),
          0,
        );
        const after = await x();
        console.log("batch refresh x", { before, during, next, after });
        assert.ok(
          fits &&
            [during, next, after].every((n) => Math.abs(n - before) < 0.5),
          "batch layout moved",
        );
      },
    );
  }
  await page.setViewportSize({ width: 1280, height: 860 });
  await check(
    "8b. navigation during setup keeps one batch and rechecks the final result",
    async () => {
      await fresh("连接 AI");
      const batch = button("批量配置 (2)");
      await hold("setup_apply", "one", "two");
      await twice(batch);
      await page.getByText("安装中 1/2 · Orca").waitFor();
      await tab("设置");
      await button("English").click();
      await tab("Connect AI");
      await page.getByText("Installing 1/2 · Orca").waitFor();
      const pending = button("Batch setup (2)");
      await pending.waitFor();
      assert.ok(await pending.isDisabled());
      await twice(pending);
      assert.equal(await count("setup_apply"), 1);
      await release("one");
      await page.getByText("Installing 2/2 · Codex").waitFor();
      assert.equal(
        await page.locator(".banner button").count(),
        0,
        "intermediate progress can be dismissed",
      );
      await tab("Hosts");
      await release("two");
      await tab("Connect AI");
      await page
        .locator(".banner")
        .getByText(/Codex.*Configured/)
        .waitFor();
      assert.equal(await count("setup_apply"), 2);
      assert.equal(await pending.count(), 0);
    },
  );
  // Use a paused browser clock; directly dispatch clicks so Playwright does
  // not need requestAnimationFrame while time is frozen.
  const now = Date.UTC(2026, 0, 1);
  await page.clock.install({ time: now });
  await page.clock.pauseAt(now + 1000);
  const click = (locator) => locator.evaluate((el) => el.click());
  const tick = (ms) => page.clock.runFor(ms);
  const settle = async (key) => {
    await page.evaluate((k) => {
      window.held[k]();
      delete window.held[k];
    }, key);
    await tick(10);
  };
  await check(
    "9. no early detection or audit spinner at 50 ms, visible at 300 ms",
    async () => {
      await page.goto(address);
      await tick(25);
      for (const op of ["integration_status", "audit_query"]) {
        const mcp = op === "integration_status";
        const spinner = page.locator(
          mcp
            ? ".oct-panel-loading .oct-spinner"
            : ".ledger .empty .oct-spinner",
        );
        const refresh = page
          .locator(
            mcp
              ? ".setup-heading button[title]"
              : "header .toolbar button[title]",
          )
          .first();
        for (const ms of [50, 300]) {
          await click(page.getByTitle("主机", { exact: true }));
          await hold(op, "load", "refresh");
          await click(
            page.getByTitle(mcp ? "连接 AI" : "审计日志", { exact: true }),
          );
          await tick(ms);
          assert.ok(await page.evaluate(() => !!window.held.load));
          assert.equal(
            await spinner.count(),
            ms === 300 ? 1 : 0,
            op + " first load at " + ms,
          );
          if (mcp)
            assert.equal(await refresh.getAttribute("aria-busy"), "true");
          await settle("load");
          await page
            .locator(mcp ? ".client" : "tbody tr")
            .first()
            .waitFor();
          assert.equal(await spinner.count(), 0);
          await click(refresh);
          await tick(ms);
          assert.ok(await refresh.isDisabled());
          assert.equal(await refresh.getAttribute("aria-busy"), "true");
          assert.equal(
            await refresh.evaluate((el) => el.classList.contains("spin")),
            ms === 300,
          );
          if (!mcp)
            assert.equal(
              await page.locator(".oct-progress-line").count(),
              ms === 300 ? 1 : 0,
            );
          await settle("refresh");
          await page
            .locator(
              mcp
                ? ".setup-heading button[title]:enabled"
                : "header .toolbar button[title]:enabled",
            )
            .first()
            .waitFor();
        }
      }
    },
  );

  await check(
    "3. slow settings reads settle, errors recover, writes supersede stale polls",
    async () => {
      await page.addInitScript(() => {
        window.bootResponses = {
          settings: [
            { delay: 16000 },
            { delay: 16000, fail: "ERR_TIMEOUT" },
            { delay: 16000, fail: "ERR_UNAVAILABLE" },
            { delay: 16000, settings: { name: "Recovered" } },
            { hold: "old", settings: { name: "Obsolete" } },
            { hold: "after" },
          ],
        };
      });
      await page.goto(address);
      await tick(16100);
      assert.equal(
        await count("settings"),
        1,
        "timer invalidated an active read",
      );
      const settings = page.getByTitle("设置", { exact: true });
      assert.ok(await settings.isEnabled());
      await click(settings);
      assert.equal(await alias.inputValue(), "Workstation-A");
      for (const code of ["ERR_TIMEOUT", "ERR_UNAVAILABLE"]) {
        await tick(30000);
        await page
          .locator('.content > .banner[role="alert"]')
          .getByText(new RegExp(code))
          .waitFor();
      }
      await tick(30000);
      assert.equal(await alias.inputValue(), "Recovered");
      assert.equal(
        await page.locator('.content > .banner[role="alert"]').count(),
        0,
      );
      await tick(15000);
      assert.ok(await page.evaluate(() => !!window.held.old));
      await hold("settings_update", "save", "theme");
      await alias.fill("Latest");
      await click(save);
      await click(button("浅色"));
      await settle("theme");
      assert.ok(
        await button("浅色").isDisabled(),
        "unverified theme presented as writable",
      );
      await settle("save");
      assert.ok(
        await page.evaluate(() => !!window.held.after),
        "write verification blocked by old read",
      );
      await settle("after");
      await settle("old");
      assert.equal(await alias.inputValue(), "Latest");
      assert.ok(await alias.isEnabled());
      assert.equal(await count("settings_update"), 2);
      await state.getByText("设置已同步").waitFor();
    },
  );
  if (failures.length)
    throw new AggregateError(failures, "feedback boundary failures");
}
