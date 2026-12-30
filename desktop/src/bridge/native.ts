import type { Locale } from "../i18n.ts";
import { safeParse } from "valibot";
import {
  inboundStatus,
  updateStatus,
  updateActions,
  preferences,
  preferenceActions,
  preferenceRoute,
  type Preferences,
  type PreferenceAction,
  type UpdateStatus,
  type UpdateAction,
  type InboundStatus,
  parse,
  results,
  type Call,
  type Args,
  type Op,
  type Result,
} from "./schema.ts";
type Runtime = {
  origin: string;
  nonce: string;
  addr: string;
  token: string;
  theme?: string;
  setLocale: (locale: Locale) => void;
  postMessage: (text: string) => void;
};
declare global {
  interface Window {
    octact?: Runtime;
  }
}
const subscribers = new Set<(status: InboundStatus) => void>();
export function onInbound(listener: (status: InboundStatus) => void) {
  subscribers.add(listener);
  return () => {
    subscribers.delete(listener);
  };
}
const updates = new Set<(status: UpdateStatus) => void>();
export function onUpdate(listener: (status: UpdateStatus) => void) {
  updates.add(listener);
  return () => {
    updates.delete(listener);
  };
}
export function publishUpdate(status: UpdateStatus) {
  for (const listener of updates) listener(status);
}
const preferenceListeners = new Set<(status: Preferences) => void>();
export function onPreferences(listener: (status: Preferences) => void) {
  preferenceListeners.add(listener);
  return () => {
    preferenceListeners.delete(listener);
  };
}
type Finish = (err?: string, result?: unknown) => void;
export function connect(
  win: Window,
  runtime = win.octact,
  timeout = 61000,
): Call {
  if (
    !runtime ||
    win.top !== win ||
    runtime.origin !== "https://octact.invalid" ||
    win.location.origin !== runtime.origin ||
    !/^127\.0\.0\.1:[1-9]\d{0,4}$/.test(runtime.addr) ||
    Number(runtime.addr.split(":")[1]) > 65535 ||
    ![runtime.nonce, runtime.token].every((s) => /^[\w-]{43}$/.test(s))
  )
    throw Error("ERR_AUTH");
  const { nonce, origin, token, addr } = runtime;
  const pending = new Map<string, Finish>();
  let seq = 0,
    closed = false;
  win.addEventListener("message", (e) => {
    if (
      e.source !== win ||
      e.origin !== origin ||
      typeof e.data !== "string" ||
      !e.data.startsWith("{")
    )
      return;
    let m;
    try {
      m = JSON.parse(e.data);
    } catch {
      return;
    }
    if (closed || m?.v !== 1 || m.nonce !== nonce) return;
    if (m.event === "window:preferences") {
      const status = safeParse(preferences, m.result);
      if (status.success)
        for (const listener of preferenceListeners) listener(status.output);
      return;
    }
    if (m.event === "window:update") {
      const status = safeParse(updateStatus, m.result);
      if (status.success) publishUpdate(status.output);
      return;
    }
    if (m.event === "window:inbound") {
      const status = safeParse(inboundStatus, m.result);
      if (status.success)
        for (const listener of subscribers) listener(status.output);
      return;
    }
    if (typeof m.id === "string")
      pending.get(m.id)?.(
        m.error ? m.error.code || "ERR_LOCAL_API" : undefined,
        m.result,
      );
  });
  win.addEventListener("pagehide", () => {
    closed = true;
    for (const finish of pending.values()) finish("ERR_CANCELLED");
  });
  return async function call<K extends Op>(op: K, args: Args = {}) {
    if (closed || !Object.hasOwn(results, op))
      throw Error("ERR_INVALID_REQUEST");
    const id = String(++seq);
    const url =
      op === "clipboard_write"
        ? "window:clipboard"
        : Object.hasOwn(updateActions, op)
          ? updateActions[op as UpdateAction]
          : Object.hasOwn(preferenceActions, op)
            ? preferenceRoute(op as PreferenceAction, args)
            : "http://" + addr + "/v2/" + op;
    const message = JSON.stringify({
      v: 1,
      nonce,
      id,
      url,
      authorization: "Bearer " + token,
      args,
    });
    if (new TextEncoder().encode(message).length > 65535)
      throw Error("ERR_LIMIT");
    return new Promise<Result<K>>((resolve, reject) => {
      const timer = setTimeout(
        () => pending.get(id)?.("ERR_TIMEOUT"),
        op === "clipboard_write" ? Math.min(timeout, 2500) : timeout,
      );
      pending.set(id, (err, data) => {
        clearTimeout(timer);
        pending.delete(id);
        try {
          if (err) throw Error(err);
          resolve(parse(op, data));
        } catch (e) {
          reject(e);
        }
      });
      try {
        runtime.postMessage(message);
      } catch {
        pending.get(id)?.("ERR_LOCAL_API");
      }
    });
  };
}
