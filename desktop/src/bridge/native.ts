import * as v from "valibot";
import {
  failure,
  operations,
  validate,
  type Args,
  type Client,
  type Op,
  type Result,
} from "./schema.ts";

type Port = { postMessage: (data: string) => void };
type Binding = { nonce: string; origin: string; api: Port; stop: Port };
type Pending = { op: Op; finish: (error?: string, result?: unknown) => void };
const origins = ["https://octact.invalid", "octact://app"];
const documents = new WeakSet<Window>();
const maxSize = 65536;
const encoder = new TextEncoder();
export function bounded(s: string) {
  return s.length <= maxSize && encoder.encode(s).length <= maxSize;
}
const header = { v: v.literal(1), nonce: v.string(), id: v.string() };
const reply = v.union([
  v.strictObject({ ...header, result: v.unknown() }),
  v.strictObject({ ...header, error: failure }),
]);

export function connect(win: Window, binding: Binding, timeout = 30000) {
  const { nonce, origin, api, stop } = binding;
  if (
    documents.has(win) ||
    win.top !== win ||
    !origins.includes(origin) ||
    origin !== win.location.origin ||
    typeof nonce !== "string" ||
    !/^[\w-]{22,128}$/.test(nonce) ||
    typeof api.postMessage !== "function" ||
    typeof stop.postMessage !== "function" ||
    stop === api
  )
    throw Error("ERR_AUTH_FAILED");
  documents.add(win);
  let version = 0;
  const authorized = new Set<string>();
  const pending = new Map<string, Pending>();
  let counter = 0,
    closed = false;
  function receive(event: MessageEvent<unknown>) {
    if (
      event.source !== win ||
      event.origin !== origin ||
      typeof event.data !== "string" ||
      !bounded(event.data)
    )
      return;
    let message: unknown;
    try {
      message = JSON.parse(event.data);
    } catch {
      return;
    }
    const parsed = v.safeParse(reply, message);
    if (!parsed.success || parsed.output.nonce !== nonce) return;
    const data = parsed.output;
    const item = pending.get(data.id);
    if (!item) return;
    if ("error" in data) item.finish(data.error.data.error_code);
    else item.finish(undefined, data.result);
  }
  function dispose() {
    closed = true;
    win.removeEventListener("message", receive);
    win.removeEventListener("pagehide", dispose);
    for (const entry of pending.values()) entry.finish("ERR_CANCELLED");
  }
  async function call<K extends Op>(op: K, args: Args<K>): Promise<Result<K>> {
    if (closed) throw Error("ERR_CANCELLED");
    validate({ op, args });
    const id = String(++counter);
    const payload = JSON.stringify({ v: 1, nonce, id, op, args });
    if (!bounded(payload)) throw Error("ERR_LIMIT");
    // Revalidate the serialized arguments: a toJSON hook must never change the contract.
    const sent: { op: Op; args: unknown } = JSON.parse(payload);
    validate(sent);
    const exporting =
      op === "readAudit" && Object.hasOwn(Object(sent.args), "export");
    if (
      (op === "runDoctor" || op === "readStatus") &&
      !authorized.has((sent.args as Args<"readStatus">).target)
    )
      throw Error("ERR_TARGET_DENIED");
    if (
      op === "listNodes" ||
      op === "pause" ||
      op === "requestPair" ||
      op === "requestCancelConnect" ||
      op === "requestPolicy" ||
      op === "requestRoute" ||
      op === "requestForget"
    ) {
      version++;
      authorized.clear();
    }
    const atVersion = version;
    if (pending.size >= 8) {
      if (op !== "pause") throw Error("ERR_BUSY");
      const victim =
        [...pending.values()].find((p) => !p.op.startsWith("request")) ??
        pending.values().next().value;
      victim?.finish("ERR_CANCELLED");
    }
    return new Promise((resolve, reject) => {
      const timer = setTimeout(
        () => finish("ERR_TIMEOUT"),
        op.startsWith("request") || exporting
          ? 300000
          : op === "readIdentity"
            ? Math.min(timeout, 5000)
            : timeout,
      );
      function finish(error?: string, value?: unknown) {
        if (!pending.delete(id)) return;
        clearTimeout(timer);
        if (error) return reject(Error(error));
        const parsed = v.safeParse(operations[op][1], value);
        if (
          !parsed.success ||
          (op === "readAudit" &&
            exporting !== Object.hasOwn(Object(parsed.output), "panel"))
        )
          return reject(Error("ERR_INVALID_REQUEST"));
        if (op === "listNodes" && atVersion === version) {
          authorized.clear();
          for (const n of parsed.output as Result<"listNodes">)
            if (n.allowed && n.state !== "ERR_TARGET_DENIED")
              authorized.add(n.name);
        }
        resolve(parsed.output as Result<K>);
      }
      pending.set(id, { op, finish });
      try {
        (op === "pause" ? stop : api).postMessage(payload);
      } catch {
        finish("ERR_UNAVAILABLE");
      }
    });
  }
  win.addEventListener("message", receive);
  win.addEventListener("pagehide", dispose);
  return { call, dispose };
}
export function native(
  win: Window & {
    octact?: Binding;
    chrome?: { webview?: unknown };
    webkit?: { messageHandlers?: unknown };
  },
): Client | null {
  if (win.top !== win) throw Error("ERR_AUTH_FAILED");
  if ("octact" in win) {
    if (!win.octact) throw Error("ERR_UNAVAILABLE");
    return connect(win, win.octact);
  }
  if (
    win.chrome?.webview ||
    win.webkit?.messageHandlers ||
    origins.includes(win.location.origin)
  )
    throw Error("ERR_UNAVAILABLE");
  return null;
}
