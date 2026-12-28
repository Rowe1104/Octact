import * as v from "valibot";
const str = v.string(),
  bool = v.boolean(),
  num = v.number();
const status = v.looseObject({ name: str, os: str, arch: str, version: str });
const host = v.looseObject({
  node_id: str,
  alias: str,
  online: bool,
  connection: str,
  latency_ms: num,
  os: v.optional(str),
  arch: v.optional(str),
  status: v.optional(status),
  error_code: v.optional(str),
});
const settings = v.object({
  name: str,
  listen_addr: str,
  configured_listen: str,
  easytier_enabled: bool,
  easytier_connected: bool,
  mesh_name: str,
  mesh_secret_set: bool,
  relay_peers: v.nullable(v.array(str)),
  theme: str,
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
        config_path: str,
        skills_dir: str,
        detected: bool,
        mcp_installed: bool,
        skills_installed: bool,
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
  check_update: str,
};
export type Op = keyof typeof results;
export type Result<K extends Op> = v.InferOutput<(typeof results)[K]>;
export type Settings = Result<"settings">;
export type Host = Result<"hosts_list">[number];
export type Audit = Result<"audit_query">[number];
export type Integration = Result<"integration_status">;
export type Args = Record<string, unknown>;
export type Call = <K extends Op>(op: K, args?: Args) => Promise<Result<K>>;
export function parse<K extends Op>(op: K, input: unknown): Result<K> {
  const parsed = v.safeParse(results[op], input);
  if (!parsed.success) throw Error("ERR_LOCAL_API");
  return parsed.output as Result<K>;
}

export const groups = [
  ["主机", "hosts_list", "host_status"],
  ["命令", "exec"],
  ["文件", "fs_list", "fs_read", "fs_write", "fs_transfer"],
  ["日志", "log_tail"],
  ["进程", "process_list", "process_start", "process_kill"],
  ["终端", "pty_open", "pty_io", "pty_close"],
  ["转发", "tunnel_open", "tunnel_list", "tunnel_close"],
  ["桌面", "gui_windows", "gui_snapshot", "gui_capture", "gui_act"],
  ["审计", "audit_query"],
];
export function toolGroups(data: Integration) {
  const names = data.tools.length
    ? data.tools.map((t) => (typeof t === "string" ? t : t.name))
    : data.mcp_tools;
  return groups
    .map(([label, ...tools]) => ({
      label,
      tools: tools.filter((t) => names.includes(t)),
    }))
    .filter((g) => g.tools.length);
}
