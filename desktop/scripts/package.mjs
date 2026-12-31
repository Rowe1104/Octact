import { createHash } from "node:crypto";
import {
  readFileSync,
  writeFileSync,
  readdirSync,
  realpathSync,
} from "node:fs";
import { join, dirname } from "node:path";
import assert from "node:assert/strict";

const read = (path) => readFileSync(path, "utf8");
const sha = (file) =>
  createHash("sha256").update(readFileSync(file)).digest("hex");
const names = ["react", "react-dom", "scheduler", "valibot"];
const licenses = names.map((name) => {
  const dir =
    name === "scheduler"
      ? join(dirname(realpathSync("node_modules/react-dom")), name)
      : join("node_modules", name);
  const pkg = JSON.parse(read(join(dir, "package.json")));
  assert.equal(pkg.license, "MIT");
  return (
    name +
    " " +
    pkg.version +
    "\n" +
    read(join(dir, name === "valibot" ? "LICENSE.md" : "LICENSE"))
  );
});
writeFileSync("dist/LICENSE.txt", read("../LICENSE"));
licenses.push(read("client-icons.md"));
writeFileSync("dist/THIRD-PARTY.txt", licenses.join("\n\n"));
const html = read("dist/index.html");
const policy =
  "default-src 'none'; script-src 'self'; style-src 'self'; img-src 'self' data:; font-src 'self'; connect-src 'none'; base-uri 'none'; form-action 'none'";
assert.ok(
  html
    .replace(/\s+/g, " ")
    .includes('http-equiv="Content-Security-Policy" content="' + policy + '"'),
);
assert.equal((html.match(/<script\b/gi) ?? []).length, 1);
assert.match(
  html,
  /<script type="module"[^>]* src="\.\/assets\/[\w.-]+\.js"><\/script>/,
);
assert.doesNotMatch(
  html,
  /<(?:style|iframe|object|embed)\b|\s(?:on\w+|style)\s*=|(?:src|href)="(?!\.\/)/i,
);
const hashes = {};
for (const path of readdirSync("dist", {
  recursive: true,
  withFileTypes: true,
})) {
  if (!path.isFile()) continue;
  const file = join(path.parentPath, path.name);
  const key = file.slice(5).replaceAll("\\", "/");
  assert.match(
    key,
    /^(?:assets\/[\w.-]+\.(?:js|css)|index\.html|octact-mark\.svg|LICENSE\.txt|THIRD-PARTY\.txt)$/,
  );
  const content = read(file);
  if (key.endsWith(".js")) {
    assert.doesNotMatch(
      content,
      /\b(?:eval|fetch|WebSocket|XMLHttpRequest|EventSource|sendBeacon|Function)\s*\(/,
    );
    // React literals, native origin, loopback, demo endpoint and copy-only project URL.
    for (const [url] of content.matchAll(/https?:\/\/[^"'\x60\s]*/g)) {
      if (url === "https://github.com/Rowe1104/Octact") continue;
      assert.match(
        url,
        /^(?:http:\/\/www\.w3\.org\/(?:1999\/xlink|1999\/xhtml|2000\/svg|1998\/Math\/MathML|XML\/1998\/namespace)|https:\/\/react\.dev\/errors\/|https:\/\/octact\.invalid|http:\/\/(?:127\.0\.0\.1:17680\/v2\/mcp)?)$/,
      );
    }
  } else if (/\.(?:html|css)$/.test(key))
    assert.doesNotMatch(content, /https?:|@import|url\(/i);
  if (key.endsWith(".svg"))
    assert.doesNotMatch(content, /<script|href=|<foreignObject/i);
  hashes[key] = sha(file);
  console.log(key, hashes[key]);
}
writeFileSync(
  "dist/dist-manifest.json",
  JSON.stringify({ version: 1, files: hashes }, null, 2) + "\n",
);
hashes["dist-manifest.json"] = sha("dist/dist-manifest.json");
writeFileSync(
  "dist/SHA256SUMS.txt",
  Object.entries(hashes)
    .map(([key, h]) => h + "  " + key + "\n")
    .join(""),
);
console.log(
  "PASS CSP, local assets, no inline scripts or network APIs. pnpm-lock.yaml SHA256",
  sha("pnpm-lock.yaml"),
);
