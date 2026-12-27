import * as v from "valibot";

const text = v.pipe(
  v.string(),
  v.minLength(1),
  v.maxLength(256),
  v.check((s) => !/\p{Cc}|\p{Cs}|\uFFFD|[\u202a-\u202e\u2066-\u2069]/u.test(s)),
);
const token = v.pipe(text, v.regex(/^[a-zA-Z0-9_-]{1,96}$/));
const name = v.pipe(text, v.regex(/^[a-z][a-z0-9-]{0,47}$/));
const target = v.pipe(
  name,
  v.check((x) => x !== "local"),
);
const nat = v.pipe(v.number(), v.safeInteger(), v.minValue(0));
const generation = v.pipe(nat, v.minValue(1));
const bool = v.boolean();
const object = v.strictObject;
const empty = object({});
const utc = v.pipe(
  text,
  v.check(
    (t) => Number.isFinite(Date.parse(t)) && new Date(t).toISOString() === t,
  ),
);
const uuid = v.pipe(
  text,
  v.regex(
    /^[a-f0-9]{8}-[a-f0-9]{4}-7[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$/,
  ),
);
const requestId = v.union([
  uuid,
  v.literal("pause"),
  v.pipe(text, v.regex(/^prune-f\d+-s\d+$/)),
]);
const subject = v.pipe(text, v.regex(/^sub_[0-9a-f]{16}$/));
const methods = new Set(
  "pair.complete node.status node.doctor node.request_status exec.run process.list process.launch process.kill pty.open pty.write pty.read pty.resize pty.close sync.manifest sync.apply log.tail gui.windows gui.snapshot gui.ocr gui.capture gui.wait gui.act tunnel.open tunnel.list tunnel.close admin.pause admin.resume admin.serve admin.invite admin.approve admin.reject admin.grant admin.revoke admin.forget admin.pair admin.policy admin.inspect admin.identity admin.pending admin.peers admin.audit audit.prune".split(
    " ",
  ),
);
const method = v.pipe(
  text,
  v.check((s) => methods.has(s)),
);
const direction = v.picklist(["inbound", "outbound", "local"]);
export const codes: Record<string, number> = {
  ERR_PARSE: -32700,
  ERR_INVALID_REQUEST: -32600,
  ERR_METHOD_NOT_FOUND: -32601,
  ERR_INVALID_PARAMS: -32602,
  ERR_INTERNAL: -32603,
  ERR_NODE_UNREACHABLE: -32001,
  ERR_TIMEOUT: -32002,
  ERR_AUTH_REVOKED: -32003,
  ERR_REMOTE_PAUSED: -32004,
  ERR_SCOPE_DENIED: -32005,
  ERR_POLICY_PATH_DENIED: -32006,
  ERR_PATH_PROTECTED: -32007,
  ERR_CASE_CONFLICT: -32008,
  ERR_COMMAND_DENIED: -32009,
  ERR_DESKTOP_LOCKED: -32010,
  ERR_HEADLESS_DISPLAY: -32011,
  ERR_OS_PERMISSION_REQUIRED: -32012,
  ERR_WINDOW_NOT_FOUND: -32013,
  ERR_ELEMENT_STALE: -32014,
  ERR_VERSION: -32015,
  ERR_AUTH_FAILED: -32016,
  ERR_RATE_LIMIT: -32017,
  ERR_PAIR_EXPIRED: -32018,
  ERR_REQUEST_CONFLICT: -32019,
  ERR_LIMIT: -32020,
  ERR_BUSY: -32021,
  ERR_HASH_MISMATCH: -32022,
  ERR_IO: -32023,
  ERR_ROLLBACK: -32024,
  ERR_CANCELLED: -32025,
  ERR_UNAVAILABLE: -32026,
  ERR_SESSION_UNAVAILABLE: -32027,
  ERR_CAPTURE_INVALID: -32028,
  ERR_INPUT_FAILED: -32029,
  ERR_ENCODING: -32030,
  ERR_UIPI_BLOCKED: -32031,
  ERR_AUDIT: -32032,
  ERR_TARGET_DENIED: -32033,
  ERR_STREAM: -32034,
  ERR_PAIR_USED: -32035,
};
const errorCode = v.pipe(
  text,
  v.check((x) => Object.hasOwn(codes, x)),
);
const result = v.union([errorCode, v.literal("OK")]);
export const failure = v.pipe(
  object({
    code: v.number(),
    message: text,
    data: object({
      error_code: errorCode,
      retryable: v.literal(false),
      hint: v.optional(text),
      request_id: v.optional(uuid),
    }),
  }),
  v.check((e) => codes[e.data.error_code] === e.code),
);

const scopes = v.pipe(
  v.array(
    v.picklist([
      "readonly",
      "sync",
      "exec",
      "gui.inspect",
      "gui.input",
      "tunnel",
    ]),
  ),
  v.minLength(1),
  v.check((a) => new Set(a).size === a.length),
);
const fingerprint = v.pipe(
  token,
  v.check((s) => s.startsWith("DEMO-") || s.length <= 20),
);
const peer = { id: token, name, scopes, generation, fingerprint };
const activity = object({ source: name, action: method });
const application = object({ id: token, name, scopes, expires_at: utc });
const identity = v.pipe(
  object({
    name,
    os: text,
    enabled: bool,
    paused: bool,
    listen: v.nullable(text),
    active: v.nullable(activity),
    indicator: v.optional(bool),
    restricted: v.optional(bool),
    configured: v.optional(bool),
    network: v.optional(
      v.picklist([
        "",
        "lan",
        "cross",
        "joining",
        "approval",
        "paired",
        "offering",
      ]),
    ),
    session: v.optional(
      v.nullable(
        v.union([
          object({ expires_at: utc }),
          object({
            peer: name,
            connected: bool,
            mode: v.picklist(["lan", "cross"]),
            path: v.optional(v.picklist(["udp", "relay", "unknown"])),
          }),
        ]),
      ),
    ),
    maximum: v.optional(v.nullable(scopes)),
    application: v.optional(v.nullable(application)),
    pending: v.optional(v.union([token, v.literal("")])),
    valid: v.optional(bool),
    audit: v.optional(bool),
  }),
  v.check(
    (s) =>
      !s.session ||
      (!s.paused &&
        ("expires_at" in s.session
          ? s.network === "lan" || s.network === "cross"
          : (s.network === "paired" || s.network === s.session.mode) &&
            (!s.session.path ||
              (s.session.connected && s.session.mode === "cross")))),
  ),
  v.check((s) => !s.active || (s.enabled && !s.paused)),
  v.check((s) => (s.application?.id ?? "") === (s.pending ?? "")),
);
const node = object({
  name: target,
  os: text,
  endpoint: text,
  latency: v.nullable(nat),
  temporary: v.optional(bool),
  allowed: bool,
  state: result,
  subject,
  scopes: v.nullable(scopes),
});
const policy = object({
  path: text,
  generation,
  targets: v.array(target),
  maximum: scopes,
  protected: v.array(text),
  programs: v.array(text),
  read: v.array(text),
  write: v.array(text),
});
const entry = object({
  utc,
  seq: generation,
  direction,
  subject,
  method,
  request_id: v.union([requestId, v.literal("")]),
  result,
  duration: nat,
});
export const filters = {
  from: utc,
  to: utc,
  direction: v.optional(direction),
  subject: v.optional(subject),
  method: v.optional(method),
  request_id: v.optional(requestId),
  result: v.optional(result),
};
export const auditArgs = v.pipe(
  object({
    ...filters,
    cursor: v.optional(v.pipe(v.string(), v.regex(/^[a-zA-Z0-9_.-]{1,1024}$/))),
    export: v.optional(v.literal(true)),
  }),
  v.check((q) => q.from < q.to && !(q.cursor && q.export)),
);
const page = object({
  items: v.pipe(v.array(entry), v.maxLength(100)),
  next_cursor: v.nullable(
    v.pipe(v.string(), v.regex(/^[a-zA-Z0-9_.-]{1,1024}$/)),
  ),
});
const panel = object({ panel: v.picklist(["closed", "cancelled"]) });
const byTarget = object({ target });
const byId = object({ id: token });
const byPeer = object({ id: token, generation });
export const operations = {
  listNodes: [empty, v.pipe(v.array(node), v.maxLength(64))],
  readStatus: [
    byTarget,
    object({
      state: result,
      os: v.optional(text),
      path: v.optional(v.picklist(["udp", "relay", "unknown"])),
      history: v.pipe(v.array(nat), v.maxLength(30)),
    }),
  ],
  runDoctor: [
    byTarget,
    object({
      state: result,
      tcp: v.picklist(["skipped", "reachable", "unreachable"]),
      freeGiB: nat,
    }),
  ],
  readAudit: [auditArgs, v.union([page, panel])],
  previewPolicy: [empty, policy],
  waitApplication: [empty, bool],
  applicationShown: [byId, bool],
  readIdentity: [empty, identity],
  listPending: [empty, v.pipe(v.array(application), v.maxLength(1))],
  listPeers: [
    object({ direction: v.literal("inbound") }),
    v.pipe(v.array(object(peer)), v.maxLength(64)),
  ],
  requestServe: [object({ enabled: bool }), panel],
  requestInvite: [
    object({ mode: v.optional(v.picklist(["lan", "cross"])) }),
    panel,
  ],
  requestCancelConnect: [empty, panel],
  requestPair: [
    object({ temporary: v.optional(v.literal(true)) }),
    object({
      panel: v.picklist(["closed", "cancelled"]),
      target: v.optional(target),
    }),
  ],
  requestApprove: [byId, panel],
  requestReject: [byId, panel],
  requestGrant: [object({ id: token, generation, scopes }), panel],
  requestRevoke: [byPeer, panel],
  requestForget: [byTarget, panel],
  requestFingerprint: [empty, panel],
  requestRoute: [object({ target, enabled: bool }), panel],
  requestPolicy: [object({ action: v.picklist(["check", "apply"]) }), panel],
  requestResume: [empty, panel],
  requestUpdate: [empty, panel],
  pause: [empty, object({ paused: v.literal(true) })],
} as const;
export type Op = keyof typeof operations;
export type Args<K extends Op> = v.InferOutput<(typeof operations)[K][0]>;
export type Result<K extends Op> = v.InferOutput<(typeof operations)[K][1]>;
export type Request = { [K in Op]: { op: K; args: Args<K> } }[Op];
export type Management = Extract<
  Request,
  { op: Extract<Op, `request${string}`> }
>;
export type AuditPage = v.InferOutput<typeof page>;
export type AuditEntry = v.InferOutput<typeof entry>;
export type Peer = Result<"listPeers">[number];
export type Machine = Result<"listNodes">[number];
export type Client = {
  call: <K extends Op>(op: K, args: Args<K>) => Promise<Result<K>>;
};
export function validate({ op, args }: { op: Op; args: unknown }) {
  if (
    typeof op !== "string" ||
    !args ||
    typeof args !== "object" ||
    Object.getPrototypeOf(args) !== Object.prototype ||
    !Object.hasOwn(operations, op) ||
    !v.is(operations[op][0], args)
  )
    throw Error("ERR_INVALID_PARAMS");
}
export function panelError(e: unknown, op?: Op) {
  const code = errorText(e);
  if (op === "requestPair") {
    if (code === "ERR_AUTH_FAILED")
      return code + " · 配对未通过，请核对身份后索取新邀请";
    if (code === "ERR_TIMEOUT")
      return code + " · 配对超时，请索取新邀请后再连接";
    if (code === "ERR_STREAM" || code === "ERR_NODE_UNREACHABLE")
      return code + " · 请检查连接，让主机重新生成邀请";
    if (code === "ERR_PAIR_EXPIRED" || code === "ERR_PAIR_USED")
      return code + " · 请让主机重新生成邀请";
  }
  if (
    op === "requestInvite" &&
    (code === "ERR_NODE_UNREACHABLE" || code === "ERR_TIMEOUT")
  )
    return code + " · 请检查网络后重新生成邀请";
  return (
    code +
    (code === "ERR_REQUEST_CONFLICT"
      ? " · 授权世代已变化，请重新核对"
      : " · 请回查结果")
  );
}
export function errorText(e: unknown) {
  return e instanceof Error && Object.hasOwn(codes, e.message)
    ? e.message
    : "ERR_UNAVAILABLE";
}
