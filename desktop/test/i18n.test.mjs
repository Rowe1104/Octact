import { test } from "node:test";
import assert from "node:assert/strict";
import { createElement } from "react";
import { renderToStaticMarkup } from "react-dom/server";
import {
  LOCALE_STORAGE_KEY,
  applyDocumentLocale,
  describeError,
  describeUpdateError,
  formatMessage,
  getLocale,
  getLocalePreference,
  messages,
  readLocalePreference,
  resolveLocale,
  setLocalePreference,
  subscribeLocale,
  writeLocalePreference,
} from "../src/i18n.ts";
import { useI18n } from "../src/use-i18n.ts";
import { parse, toolGroups } from "../src/bridge/schema.ts";
import { relays } from "../src/validation.ts";

test("system locale resolution maps zh* to zh-CN and all others to en-US", () => {
  assert.equal(resolveLocale("zh-CN", { language: "en-US" }), "zh-CN");
  assert.equal(resolveLocale("en-US", { language: "zh-CN" }), "en-US");
  assert.equal(
    resolveLocale("system", { languages: ["zh-CN", "en-US"] }),
    "zh-CN",
  );
  assert.equal(resolveLocale("system", { languages: ["zh-TW"] }), "zh-CN");
  assert.equal(resolveLocale("system", { languages: ["zh-Hans-SG"] }), "zh-CN");
  assert.equal(resolveLocale("system", { languages: ["zh"] }), "zh-CN");
  assert.equal(resolveLocale("system", { languages: ["zh_CN"] }), "zh-CN");
  assert.equal(
    resolveLocale("system", { languages: ["en-US", "zh-CN"] }),
    "en-US",
  );
  assert.equal(resolveLocale("system", { languages: ["ja-JP"] }), "en-US");
  assert.equal(resolveLocale("system", { languages: ["fr-FR"] }), "en-US");
  assert.equal(
    resolveLocale("system", { languages: [], language: "zh-HK" }),
    "zh-CN",
  );
  assert.equal(
    resolveLocale("system", { languages: [], language: "en-GB" }),
    "en-US",
  );
  assert.equal(resolveLocale("system", {}), "en-US");
});

test("locale persistence handles storage read, write, invalid values and failures", () => {
  const store = new Map();
  const storage = {
    getItem: (key) => store.get(key) ?? null,
    setItem: (key, value) => store.set(key, value),
  };
  assert.equal(readLocalePreference(storage), "system");
  assert.equal(writeLocalePreference("en-US", storage), true);
  assert.equal(store.get(LOCALE_STORAGE_KEY), "en-US");
  assert.equal(readLocalePreference(storage), "en-US");
  assert.equal(writeLocalePreference("zh-CN", storage), true);
  assert.equal(readLocalePreference(storage), "zh-CN");

  store.set(LOCALE_STORAGE_KEY, "invalid-locale");
  assert.equal(readLocalePreference(storage), "system");

  const broken = {
    getItem() {
      throw new Error("denied");
    },
    setItem() {
      throw new Error("quota");
    },
  };
  assert.equal(readLocalePreference(broken), "system");
  assert.equal(writeLocalePreference("en-US", broken), false);
  assert.equal(writeLocalePreference("en-US", null), false);
});

test("zh-CN and en-US dictionaries have identical keys, non-empty text and matching placeholders", () => {
  const zhKeys = Object.keys(messages["zh-CN"]).sort();
  const enKeys = Object.keys(messages["en-US"]).sort();
  assert.deepEqual(enKeys, zhKeys);
  assert.ok(zhKeys.length > 100);

  const placeholders = (text) =>
    Array.from(text.matchAll(/\{(\w+)\}/g), (m) => m[1]).sort();
  const forbidden =
    /<\/script|DEMO-|Studio-PC|演示模式|模拟|离线原型|macOS|急停|策略|darwin/i;

  for (const key of zhKeys) {
    const zh = messages["zh-CN"][key];
    const en = messages["en-US"][key];
    assert.equal(typeof zh, "string", key);
    assert.equal(typeof en, "string", key);
    assert.ok(zh.trim().length > 0, "empty zh-CN value: " + key);
    assert.ok(en.trim().length > 0, "empty en-US value: " + key);
    assert.deepEqual(
      placeholders(en),
      placeholders(zh),
      "placeholder mismatch for key: " + key,
    );
    assert.doesNotMatch(zh, forbidden, "forbidden zh-CN text: " + key);
    assert.doesNotMatch(en, forbidden, "forbidden en-US text: " + key);
  }
});

test("document lang and title sync with active locale and page", () => {
  const doc = { documentElement: { lang: "zh-CN" }, title: "Octact" };
  applyDocumentLocale("en-US", formatMessage("en-US", "page.hosts"), doc);
  assert.equal(doc.documentElement.lang, "en-US");
  assert.equal(doc.title, "Octact · Hosts");

  applyDocumentLocale("zh-CN", formatMessage("zh-CN", "page.settings"), doc);
  assert.equal(doc.documentElement.lang, "zh-CN");
  assert.equal(doc.title, "Octact · 设置");

  applyDocumentLocale("en-US", undefined, doc);
  assert.equal(doc.title, "Octact");
});

test("error descriptions, tool categories and relay validation localize cleanly without mangling raw backend errors", () => {
  assert.equal(
    describeError(Error("ERR_AUTH"), "en-US"),
    "Invalid access key · ERR_AUTH",
  );
  assert.equal(
    describeError(Error("ERR_AUTH"), "zh-CN"),
    "访问密钥无效 · ERR_AUTH",
  );
  assert.equal(
    describeError(Error("custom backend error: EACCES"), "en-US"),
    "custom backend error: EACCES",
  );

  assert.match(describeUpdateError("ERR_UPDATE_HASH", "en-US"), /SHA-256/);
  assert.match(describeUpdateError("ERR_UPDATE_HASH", "zh-CN"), /校验失败/);
  assert.equal(
    describeUpdateError("ERR_CUSTOM", "en-US"),
    "Update failed · ERR_CUSTOM",
  );

  const inventory = parse("integration_status", {
    tools: [
      { name: "hosts_list", category: "hosts" },
      { name: "exec", category: "command" },
      { name: "gui_wait", category: "desktop" },
      { name: "custom_tool", category: "unknown_cat" },
    ],
  });
  assert.deepEqual(toolGroups(inventory, "zh-CN"), [
    { label: "主机", tools: ["hosts_list"] },
    { label: "命令", tools: ["exec"] },
    { label: "桌面", tools: ["gui_wait"] },
    { label: "其他", tools: ["custom_tool"] },
  ]);
  assert.deepEqual(toolGroups(inventory, "en-US"), [
    { label: "Hosts", tools: ["hosts_list"] },
    { label: "Command", tools: ["exec"] },
    { label: "Desktop", tools: ["gui_wait"] },
    { label: "Other", tools: ["custom_tool"] },
  ]);
  assert.equal(
    formatMessage("zh-CN", "integration.skillsOptional"),
    "Skills 可选",
  );
  assert.equal(
    formatMessage("en-US", "integration.skillsOptional"),
    "Skills optional",
  );
  assert.equal(
    formatMessage("zh-CN", "integration.actionAddSkills"),
    "选装 Skills",
  );
  assert.equal(
    formatMessage("en-US", "integration.actionAddSkills"),
    "Add Skills",
  );
  assert.match(
    formatMessage("en-US", "integration.mcpOptionalNote"),
    /standard stdio MCP only/i,
  );

  assert.match(
    relays("tcp://example:1000\nwg://invalid", "en-US").error,
    /Line 2/,
  );
  assert.match(
    relays("tcp://example:1000\nwg://invalid", "zh-CN").error,
    /第 2 行/,
  );
  const many = Array.from(
    { length: 33 },
    (_, i) => `tcp://relay-${i}.example:11010`,
  ).join("\n");
  assert.match(relays(many, "en-US").error, /32/);
  assert.match(relays(many, "zh-CN").error, /32/);
});

test("useI18n hook renders bilingual UI and notifies subscribers on language switch", () => {
  const previous = getLocalePreference();
  let notifications = 0;
  const unsubscribe = subscribeLocale(() => {
    notifications++;
  });
  function SampleView() {
    const { locale, preference, t } = useI18n();
    return createElement(
      "section",
      { "data-locale": locale, "data-pref": preference },
      createElement("h1", null, t("page.hosts")),
      createElement("button", null, t("hosts.addHost")),
      createElement("span", null, t("settings.languageLabel")),
    );
  }
  try {
    setLocalePreference("zh-CN");
    assert.equal(getLocale(), "zh-CN");
    const zhHtml = renderToStaticMarkup(createElement(SampleView));
    assert.match(zhHtml, /data-locale="zh-CN"/);
    assert.match(zhHtml, />主机</);
    assert.match(zhHtml, />添加主机</);
    assert.match(zhHtml, />语言</);

    setLocalePreference("en-US");
    assert.equal(getLocale(), "en-US");
    assert.ok(notifications >= 1);
    const enHtml = renderToStaticMarkup(createElement(SampleView));
    assert.match(enHtml, /data-locale="en-US"/);
    assert.match(enHtml, />Hosts</);
    assert.match(enHtml, />Add host</);
    assert.match(enHtml, />Language</);
  } finally {
    unsubscribe();
    setLocalePreference(previous);
  }
});
