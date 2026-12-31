import * as v from "valibot";
import { toolCategoryLabel, type Locale } from "../i18n.ts";
const str = v.string(),
  bool = v.boolean(),
  num = v.number();
const networkScope = v.picklist(["lan", "wan", "unknown"]);
const transportProtocol = v.picklist(["quic", "tcp", "unknown"]);
export type NetworkScope = v.InferOutput<typeof networkScope>;
export type TransportProtocol = v.InferOutput<typeof transportProtocol>;
const status = v.looseObject({
  name: str,
  os: str,
  arch: str,
  version: str,
  has_display: v.optional(bool),
  default_shell: v.optional(str),
  mesh_ip: v.optional(str),
  cpu_count: v.optional(num),
  memory_bytes: v.optional(num),
  available_memory_bytes: v.optional(num),
  disk_bytes: v.optional(num),
  disk_free_bytes: v.optional(num),
  active_sessions: v.optional(num),
  connection: v.optional(str),
  latency_ms: v.optional(num),
  network_scope: v.optional(networkScope),
  transport_protocol: v.optional(transportProtocol),
});
const host = v.looseObject({
  node_id: str,
  alias: str,
  has_display: v.optional(bool),
  lan_addr: v.optional(str),
  mesh_ip: v.optional(str),
  online: bool,
  connection: v.optional(str, ""),
  latency_ms: v.optional(num),
  network_scope: v.optional(networkScope),
  transport_protocol: v.optional(transportProtocol),
  os: v.optional(str),
  arch: v.optional(str),
  status: v.optional(status),
  error_code: v.optional(str),
});
const count = v.pipe(num, v.integer(), v.minValue(0));
const inboundPeer = v.object({
  peer_id: str,
  alias: str,
  transport: v.picklist([
    "lan",
    "quic",
    "easytier",
    "easytier-p2p",
    "easytier-relay",
  ]),
  remote_addr: str,
  connected_at: v.pipe(str, v.isoTimestamp()),
  last_active_at: v.pipe(str, v.isoTimestamp()),
  last_action: str,
  active_conns: count,
  active_tunnels: count,
  active_transfers: count,
});
export const inboundStatus = v.object({
  inbound_peers: v.array(inboundPeer),
  active_sessions: count,
});
export type InboundStatus = v.InferOutput<typeof inboundStatus>;
export type InboundPeer = v.InferOutput<typeof inboundPeer>;
const settings = v.object({
  inbound_peers: v.optional(v.array(inboundPeer), []),
  name: str,
  listen_addr: str,
  configured_listen: str,
  easytier_enabled: bool,
  easytier_connected: bool,
  mesh_name: str,
  mesh_secret_set: bool,
  relay_peers: v.nullable(v.array(str)),
  close_behavior: v.optional(v.picklist(["tray", "exit"]), "tray"),
  tray_supported: v.optional(bool, false),
  theme: v.picklist(["system", "dark", "light"]),
  node_id: v.optional(str),
  mesh_ip: v.optional(str),
  active_sessions: v.optional(num),
  restart_required: v.optional(bool),
  default_relays: v.optional(v.array(str)),
});
const event = v.looseObject({
  id: str,
  ts: str,
  direction: v.picklist(["inbound", "outbound", "local"]),
  host: str,
  source: str,
  action: str,
  summary: str,
  duration_ms: num,
  status: str,
  error_code: str,
});
const entry = v.union([
  str,
  v.looseObject({
    name: str,
    title: v.optional(str),
    category: v.optional(str),
    arguments: v.nullish(
      v.array(v.object({ name: str, required: v.optional(bool) })),
    ),
    description: v.optional(str),
    uri: v.optional(str),
    content: v.optional(str),
  }),
]);
const entries = v.nullish(v.array(entry), []);
const integration = v.object({
  binary_path: v.optional(str),
  mcp_command: v.optional(v.union([str, v.array(str)])),
  mcp_http_url: v.optional(str),
  ai_install_prompt: v.optional(str),
  mcp_json_snippet: v.optional(str),
  mcp_toml_snippet: v.optional(str),
  tools: entries,
  resources: entries,
  prompts: entries,
  skills: entries,
  mcp_tools: v.nullish(v.array(str), []),
  clients: v.nullish(
    v.array(
      v.looseObject({
        id: str,
        name: str,
        error: v.optional(str),
        error_line: v.optional(v.pipe(num, v.integer(), v.minValue(1))),
        config_path: str,
        skills_dir: str,
        detected: bool,
        mcp_installed: bool,
        skills_installed: bool,
        can_remove_skills: v.optional(bool),
      }),
    ),
    [],
  ),
});
const ok = v.object({ ok: v.literal(true) });
const setup = v.object({
  results: v.pipe(
    v.array(
      v.object({
        id: str,
        agent: str,
        installed: bool,
        backup_path: str,
        skills_written: num,
        error: str,
      }),
    ),
    v.minLength(1),
  ),
});
export function checkSetup(
  response: v.InferOutput<typeof setup>,
  agent: string,
  install: boolean,
) {
  const failures = response.results.filter(
    (r) => r.error || r.installed !== install || r.id !== r.agent,
  );
  if (failures.length)
    throw Error(
      failures
        .map((r) => r.agent + " · " + (r.error || "ERR_SETUP"))
        .join(" / "),
    );
  const ids = new Set(response.results.map((r) => r.agent));
  const expected =
    agent === "all"
      ? ["orca", "claude-code", "codex", "cursor", "antigravity"]
      : [agent];
  if (
    response.results.length !== expected.length ||
    expected.some((id) => !ids.has(id))
  )
    throw Error("ERR_SETUP");
}
export const updateStatus = v.object({
  revision: count,
  state: v.picklist([
    "idle",
    "checking",
    "up_to_date",
    "ahead",
    "available",
    "downloading",
    "ready",
    "waiting",
    "installing",
    "error",
  ]),
  current: str,
  latest: v.optional(str),
  release_notes: v.optional(str),
  asset_name: v.optional(str),
  sha256: v.optional(v.pipe(str, v.regex(/^[a-f0-9]{64}$/))),
  immutable_unverified: bool,
  installer_started: bool,
  auto_checking: v.optional(bool),
  rate_limit_reset: v.optional(count),
  downloaded_bytes: count,
  total_bytes: count,
  percent: v.pipe(count, v.maxValue(100)),
  bytes_per_sec: count,
  path: v.optional(str),
  directory: v.optional(str),
  command: v.optional(str),
  error_code: v.optional(str),
  message: v.optional(str),
});
export type UpdateStatus = v.InferOutput<typeof updateStatus>;
export const updateActions = {
  update_status: "window:update-status",
  update_check: "window:update-check",
  update_download: "window:update-download",
  update_cancel: "window:update-cancel",
  update_install: "window:update-install",
  update_open_dir: "window:update-open-dir",
  open_release: "window:open-release",
} as const;
export type UpdateAction = keyof typeof updateActions;
export const preferences = v.object({
  revision: count,
  autostart: bool,
  autostart_access: v.picklist(["ok", "unsupported", "denied", "unknown"]),
  auto_check: bool,
  activity: v.picklist(["idle", "busy", "unknown"]),
  update_prompt: bool,
  auto_check_prompt: bool,
  storage_error: v.optional(
    v.picklist(["ERR_PREFERENCES", "ERR_PREFERENCES_WRITE"]),
  ),
  star_prompt: bool,
});
export type Preferences = v.InferOutput<typeof preferences>;
export const preferenceActions = {
  preferences_status: "window:preferences-status",
  set_autostart: "window:set-autostart",
  set_auto_check: "window:set-auto-check",
  snooze_update: "window:snooze-update",
  claim_prompt: "window:claim-prompt",
  open_github: "window:open-github",
} as const;
export type PreferenceAction = keyof typeof preferenceActions;
const enabled = v.strictObject({ enabled: bool });
const noArgs = v.strictObject({});
const preferenceArgs = {
  preferences_status: noArgs,
  set_autostart: enabled,
  set_auto_check: enabled,
  snooze_update: v.strictObject({
    version: v.pipe(str, v.regex(/^v\d+\.\d+\.\d+$/)),
  }),
  claim_prompt: v.strictObject({ kind: v.picklist(["star", "auto_check"]) }),
  open_github: noArgs,
};
export function preferenceRoute(op: PreferenceAction, args: Args) {
  if (!v.safeParse(preferenceArgs[op], args).success)
    throw Error("ERR_INVALID_REQUEST");
  return preferenceActions[op];
}
export const results = {
  mcp: v.object({
    jsonrpc: v.literal("2.0"),
    id: v.literal(1),
    result: v.object({
      isError: bool,
      content: v.tuple([v.object({ type: v.literal("text"), text: str })]),
    }),
  }),
  hosts_list: v.array(host),
  host_status: status,
  hosts_add: v.object({ alias: str, node_id: str }),
  hosts_delete: ok,
  hosts_update: ok,
  clipboard_write: ok,
  mesh_credentials: v.object({ mesh_name: str, mesh_secret: str }),
  connection_code: v.object({ code: str }),
  reset_token: ok,
  settings,
  settings_update: settings,
  integration_status: integration,
  setup_apply: setup,
  setup_remove: setup,
  audit_query: v.array(event),
  audit_export: v.union([v.object({ path: str }), v.object({ content: str })]),
  shutdown: ok,
  update_status: updateStatus,
  update_check: updateStatus,
  update_download: updateStatus,
  update_cancel: updateStatus,
  update_install: updateStatus,
  update_open_dir: updateStatus,
  open_release: updateStatus,
  preferences_status: preferences,
  set_autostart: preferences,
  set_auto_check: preferences,
  snooze_update: preferences,
  claim_prompt: preferences,
  open_github: preferences,
};
export type Op = keyof typeof results;
export type Result<K extends Op> = v.InferOutput<(typeof results)[K]>;
export type Settings = Result<"settings">;
export type Host = Result<"hosts_list">[number];
export type HostStatus = Result<"host_status">;
export type Audit = Result<"audit_query">[number];
export type Integration = Result<"integration_status">;
export type Args = Record<string, unknown>;
export type Call = <K extends Op>(
  op: K,
  args?: K extends "integration_status" ? { locale?: Locale } : Args,
) => Promise<Result<K>>;
export function parse<K extends Op>(op: K, input: unknown): Result<K> {
  const parsed = v.safeParse(results[op], input);
  if (!parsed.success) throw Error("ERR_LOCAL_API");
  return parsed.output as Result<K>;
}

export const groups = [
  ["hosts", "hosts_list", "host_status"],
  ["command", "exec"],
  ["files", "fs_list", "fs_read", "fs_write", "fs_transfer"],
  ["logs", "log_tail"],
  ["process", "process_list", "process_start", "process_kill"],
  ["terminal", "pty_open", "pty_io", "pty_close"],
  ["tunnels", "tunnel_open", "tunnel_list", "tunnel_close"],
  [
    "desktop",
    "gui_windows",
    "gui_snapshot",
    "gui_capture",
    "gui_act",
    "gui_wait",
  ],
  ["audit", "audit_query"],
];
export function toolGroups(data: Integration, locale: Locale = "zh-CN") {
  // Legacy name-only inventories mixed tools with privileged management methods.
  const grouped = new Map<string, string[]>();
  for (const item of data.tools.length ? data.tools : data.mcp_tools) {
    const name = typeof item === "string" ? item : item.name;
    const legacy = groups.find((g) => g.slice(1).includes(name))?.[0];
    if (!data.tools.length && !legacy) continue;
    const category =
      typeof item !== "string" && item.category ? item.category : legacy;
    const label = toolCategoryLabel(category ?? "other", locale);
    if (!grouped.has(label)) grouped.set(label, []);
    grouped.get(label)!.push(name);
  }
  return Array.from(grouped, ([label, tools]) => ({ label, tools }));
}
