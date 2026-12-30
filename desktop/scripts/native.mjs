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
assert.doesNotMatch(js, /<\/script|DEMO-|Studio-PC|演示模式|模拟|离线原型/i);
assert.doesNotMatch(css, /<\/style/i);
const init = `(()=>{
 const origin="https://octact.invalid";
 if(window!==top||location.origin!==origin)throw Error("ERR_AUTH_FAILED");
 const channel=window.chrome?.webview??window.octactFrame;
 if(!channel)throw Error("ERR_UNAVAILABLE");
 const shell=window.chrome?.webview?"windows":"linux";
 document.documentElement.dataset.shell=shell;
 let seq=0;
 const command=action=>channel.postMessage("W"+JSON.stringify({v:1,nonce:"OCTACT_DOCUMENT_TOKEN",id:String(++seq),action}));

  document.addEventListener("click",e=>{
   const button=e.target.closest("button[data-window]");
   if(e.isTrusted&&button)command(button.dataset.window);
  });
  window.addEventListener("message",e=>{
   if(e.source!==window||e.origin!==origin)return;
   const state=document.documentElement.dataset;
   if(["window:normal","window:maximized"].includes(e.data))state.maximized=String(e.data==="window:maximized");
   if(["window:rounded:css","window:rounded:gtk","window:rounded:none"].includes(e.data))state.rounded=e.data.split(":")[2];
  });
  new MutationObserver(()=>command(document.documentElement.classList.contains("light")?"light":"dark")).observe(document.documentElement,{attributes:true,attributeFilter:["class"]});
 const runtime=OCTACT_RUNTIME_CONFIG;
 document.documentElement.classList.toggle("light",runtime.theme==="light" || (runtime.theme==="system" && matchMedia("(prefers-color-scheme: light)").matches));
 if(shell==="linux"){
   command(document.documentElement.classList.contains("light")?"light":"dark");
   let last="";
   const sync=()=>{
     const bar=document.querySelector("header"),actions=bar?.querySelector(".toolbar");
     const bounds=actions?.getBoundingClientRect();
     const region=bar&&bounds&&!document.querySelector("dialog[open]")?"drag:"+Math.floor(bounds.left)+":"+Math.floor(bar.getBoundingClientRect().bottom):"drag:0:0";
     if(region!==last){command(region);last=region}
   };
   const observer=new ResizeObserver(sync);
   new MutationObserver(()=>{
     const actions=document.querySelector("header .toolbar");
     if(actions)observer.observe(actions);
     sync();
   }).observe(document.body,{childList:true,subtree:true,attributes:true,attributeFilter:["open"]});
   addEventListener("resize",sync);
 }
 Object.defineProperty(window,"octact",{value:Object.freeze({origin,nonce:"OCTACT_DOCUMENT_TOKEN",...runtime,setLocale:locale=>command("locale:"+locale),postMessage:data=>channel.postMessage("A"+data)})});
 window.chrome?.webview?.addEventListener("message",event=>window.postMessage(event.data,origin));
})();`;
writeFileSync(
  "dist/workbench.html",
  `<!doctype html><html lang="zh-CN"><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; script-src 'nonce-OCTACT_DOCUMENT_TOKEN'; style-src 'nonce-OCTACT_DOCUMENT_TOKEN'; img-src data:; base-uri 'none'; form-action 'none'; frame-src 'none'; object-src 'none'">
<meta name="viewport" content="width=device-width,initial-scale=1">
<meta name="color-scheme" content="dark light"><title>Octact</title>
<style nonce="OCTACT_DOCUMENT_TOKEN">${css}</style></head>
<body><div id="root">Octact · ERR_UNAVAILABLE</div><script type="module" nonce="OCTACT_DOCUMENT_TOKEN">${init}\n${js}\n</script></body></html>`,
);
