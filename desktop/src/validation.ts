import { formatMessage, type Locale } from "./i18n.ts";

export function label(s: string) {
  return (
    !!s &&
    s === s.trim() &&
    new TextEncoder().encode(s).length <= 128 &&
    !/[\p{Cc}\uFFFD/?#&=]/u.test(s)
  );
}
function ipv4(s: string) {
  const parts = s.split(".");
  return (
    parts.length === 4 &&
    parts.every((n) => /^(0|[1-9]\d{0,2})$/.test(n) && +n <= 255)
  );
}
export function address(s: string, listen = false) {
  const m = /^(\[[^\]]+\]|[^\s:/?#@]+):(\d+)$/.exec(s);
  if (!m || +m[2] > 65535 || (!listen && !+m[2]) || m[1].length > 253)
    return false;
  if (m[1].startsWith("[")) {
    try {
      return new URL("http://" + m[1]).hostname.startsWith("[");
    } catch {
      return false;
    }
  }
  return !listen || ipv4(m[1]);
}
export function relays(text: string, locale: Locale = "zh-CN") {
  const lines = text.split("\n").map((x) => x.trim());
  const bad = lines.findIndex(
    (x) =>
      x &&
      (!/^(tcp|udp|wss|wg):\/\//.test(x) ||
        !address(x.split("://")[1]) ||
        x.split("://").length !== 2),
  );
  const peers = lines.filter(Boolean);
  return {
    peers,
    error:
      bad >= 0
        ? formatMessage(locale, "validation.relayLineInvalid", {
            line: bad + 1,
          })
        : peers.length > 32
          ? formatMessage(locale, "validation.relayTooMany")
          : "",
  };
}
export function previewCode(code: string) {
  if (
    !code.startsWith("octact://connect?") ||
    new TextEncoder().encode(code).length > 4096 ||
    /[#;]|%(?![\da-f]{2})/i.test(code)
  )
    return;
  const q = new URLSearchParams(code.slice(17));
  for (const k of q.keys())
    if (
      !["v", "id", "fp", "name", "lan", "mesh", "mkey", "mip", "tok"].includes(
        k,
      ) ||
      q.getAll(k).length !== 1
    )
      return;
  const get = (k: string) => q.get(k) ?? "";
  const id = get("id") || get("fp"),
    name = get("name"),
    lan = get("lan"),
    ip = get("mip");
  if (
    get("v") !== "2" ||
    !/^[a-f0-9]{64}$/.test(id) ||
    (get("fp") && get("fp") !== id) ||
    !label(name) ||
    !address(lan) ||
    !/^[\w-]{42}[AEIMQUYcgkosw048]$/.test(get("tok"))
  )
    return;
  if (
    (get("mesh") || get("mkey") || ip) &&
    (!label(get("mesh")) ||
      !label(get("mkey")) ||
      !ipv4(ip) ||
      !/^(10|192\.168|172\.(1[6-9]|2\d|3[01]))\./.test(ip))
  )
    return;
  return { id, name, lan, mesh: !!ip };
}
