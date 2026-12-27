import assert from "node:assert/strict";
import test from "node:test";
import { systemName } from "../src/system.ts";

test("OS labels only translate native identifiers", () => {
  assert.equal(systemName("darwin"), "macOS");
  assert.equal(systemName("windows"), "Windows");
  assert.equal(systemName("linux"), "Linux");
  for (const value of [
    "未知",
    "Linux · arm64",
    "Windows 11 · amd64",
    "other",
  ]) {
    assert.equal(systemName(value), value);
  }
});
