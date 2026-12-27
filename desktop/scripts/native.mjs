// Build only after the regular dist CSP and license checks, in Vite native mode.
import { readFileSync, writeFileSync } from "node:fs";
import assert from "node:assert/strict";
import { createHash } from "node:crypto";

const read = (path) => readFileSync("dist/" + path, "utf8");
const files = JSON.parse(read("dist-manifest.json")).files;
function asset(suffix) {
  const name = Object.keys(files).find((k) => k.endsWith(suffix));
  const data = read(name);
  assert.equal(createHash("sha256").update(data).digest("hex"), files[name]);
  return data;
}
const js = asset(".js"),
  css = asset(".css");
assert.doesNotMatch(js, /<\/script|DEMO-[a-zA-Z0-9]|模拟主机/i);
assert.doesNotMatch(css, /<\/style/i);
const init = `(()=>{
 const origin="https://octact.invalid";
 if(window!==top||location.origin!==origin)throw Error("ERR_AUTH_FAILED");
 const channel=window.chrome?.webview??window.octactFrame??window.webkit?.messageHandlers?.octact;
 if(!channel)throw Error("ERR_UNAVAILABLE");
 const shell=window.chrome?.webview?"windows":window.octactFrame?"linux":"darwin";
 document.documentElement.dataset.shell=shell;
 let seq=0;
 const command=action=>channel.postMessage("W"+JSON.stringify({v:1,nonce:"OCTACT_DOCUMENT_TOKEN",id:String(++seq),action}));
 if(shell!=="darwin"){
  document.addEventListener("click",e=>{
   const button=e.target.closest("button[data-window]");
   if(e.isTrusted&&button)command(button.dataset.window);
  });
  window.addEventListener("message",e=>{
   if(e.source!==window||e.origin!==origin||!["window:normal","window:maximized"].includes(e.data))return;
   document.documentElement.dataset.maximized=String(e.data==="window:maximized");
  });
  if(shell==="windows")new MutationObserver(()=>command(document.documentElement.classList.contains("light")?"light":"dark")).observe(document.documentElement,{attributes:true,attributeFilter:["class"]});
 }
 const port=kind=>Object.freeze({postMessage:data=>channel.postMessage(kind+data)});
 Object.defineProperty(window,"octact",{value:Object.freeze({origin,nonce:"OCTACT_DOCUMENT_TOKEN",api:port("A"),stop:port("S")})});
 window.chrome?.webview?.addEventListener("message",event=>window.postMessage(event.data,origin));
})();`;
writeFileSync(
  "dist/workbench.html",
  `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'nonce-OCTACT_DOCUMENT_TOKEN'; style-src 'nonce-OCTACT_DOCUMENT_TOKEN'; img-src data:; base-uri 'none'; form-action 'none'; frame-src 'none'; object-src 'none'">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="dark light"><title>Octact · 私网工作台</title>
<style nonce="OCTACT_DOCUMENT_TOKEN">${css}</style></head>
<body><div id="root">ERR_UNAVAILABLE · 正在启动工作台</div><script type="module" nonce="OCTACT_DOCUMENT_TOKEN">${init}\n${js}\n</script></body></html>`,
);
