import { publishUpdate } from "./native.ts";
import {
  groups,
  parse,
  type Args,
  type Audit,
  type Call,
  type Host,
  type Op,
  type Settings,
  type UpdateStatus,
} from "./schema.ts";
function createDemo(): Call {
  const idle: UpdateStatus = {
    revision: 0,
    current: "v0.3.0",
    state: "idle",
    installer_started: false,
    immutable_unverified: false,
    percent: 0,
    downloaded_bytes: 0,
    total_bytes: 0,
    bytes_per_sec: 0,
  };
  let status = idle;
  function push(change: Partial<UpdateStatus>) {
    status = { ...status, ...change, revision: status.revision + 1 };
    publishUpdate(status);
    return status;
  }
  function advance() {
    if (status.state !== "downloading") return;
    const percent = Math.min(100, status.percent + 5);
    push({
      percent,
      state: percent === 100 ? "ready" : "downloading",
      downloaded_bytes: Math.round((status.total_bytes * percent) / 100),
      bytes_per_sec: percent === 100 ? 0 : 4 * 1048576,
    });
    if (percent < 100) setTimeout(advance, 250);
  }

  const clients = ["Orca", "Claude Code", "Codex", "Cursor", "Antigravity"].map(
    (name, i) => ({
      name,
      id: name.toLowerCase().replace(" ", "-"),
      config_path: "/demo/" + name + "/mcp.json",
      skills_dir:
        i === 0 || i === 4
          ? "/demo/shared/skills"
          : "/demo/" + name + "/skills",
      detected: i !== 4,
      mcp_installed: i < 3,
      skills_installed: i < 2 || i === 4,
    }),
  );
  const skills = [
    [
      "octact-multi-host-dev",
      "主机发现与连通性检查",
      "hosts_list",
      "host_status",
    ],
    ["octact-file-transfer", "跨主机文件传输", "fs_list", "fs_transfer"],
    [
      "octact-computer-use",
      "跨主机桌面操作与验证",
      "gui_windows",
      "gui_snapshot",
    ],
    ["octact-setup", "客户端安装与验证", "hosts_list", "host_status"],
    ["octact-remote-ops", "进程与日志排查", "process_list", "log_tail"],
  ].map(([name, description, list, detail]) => ({
    name,
    title: description,
    description,
    content: [
      "---",
      "name: " + name,
      "description: " + description,
      "---",
      "",
      "# " + description,
      "",
      "## 操作步骤",
      "",
      "1. 用 hosts_list 获取主机列表，核对目标别名。",
      "2. 调用 " + list + "，检查返回的对象与当前状态。",
      "3. 对已选目标执行 " + detail + "，保留原始返回值。",
      "",
      "## 结果",
      "",
      "列出主机、操作与结果。遇到错误时保留 error_code，检查连接后再继续。",
    ].join("\n"),
  }));
  const integration = {
    binary_path: "/opt/octact/octact",
    mcp_command: ["/opt/octact/octact", "mcp"],
    mcp_http_url: "http://127.0.0.1:17680/v2/mcp",
    ai_install_prompt: [
      "按用户指定的客户端和范围接入 Octact。标准 stdio MCP 可单独使用，Skills 是控制端可选指南。",
      "使用可执行文件 /opt/octact/octact，运行 setup --list 核对客户端和配置路径。",
      '只接入 MCP 时，按客户端格式合入 JSON 或 TOML，command 用上述路径，args 为 ["mcp"]，保留已有配置。',
      "仅在用户要求同时安装 Skills 时运行 setup --agent <ID>，一键安装默认合装 MCP 与 Skills。",
      "重载客户端后调用 hosts_list 核对别名，用中文汇总结果。",
    ].join("\n"),
    mcp_json_snippet: JSON.stringify(
      {
        mcpServers: {
          octact: { command: "/opt/octact/octact", args: ["mcp"] },
        },
      },
      null,
      2,
    ),
    mcp_toml_snippet:
      '[mcp_servers.octact]\ncommand = "/opt/octact/octact"\nargs = ["mcp"]',
    skills,
    clients,
    tools: groups.flatMap((g, i) =>
      g.slice(1).map((name) => ({
        name,
        category: [
          "hosts",
          "command",
          "files",
          "logs",
          "process",
          "terminal",
          "tunnels",
          "desktop",
          "audit",
        ][i],
        description:
          name === "hosts_list"
            ? "列举主机并可探测在线状态。"
            : g[0] + "工具 · " + name,
      })),
    ),
    resources: [
      {
        name: "computer_use",
        uri: "octact://computer-use",
        description: "桌面操作与核验示例",
      },
      { name: "hosts", uri: "octact://hosts", description: "主机目录" },
      {
        name: "host_info",
        uri: "octact://host/{alias}/info",
        description: "主机信息",
      },
      {
        name: "recent_audit",
        uri: "octact://audit/recent",
        description: "近期审计",
      },
    ],
    prompts: [
      { name: "multi_host_health_check", description: "检查主机状态" },
      {
        name: "remote_debug_service",
        description: "排查进程异常",
        arguments: [{ name: "host" }, { name: "service_or_log" }],
      },
      { name: "cross_host_deploy", description: "跨主机部署" },
      {
        name: "computer_use",
        description: "定位窗口并验证操作结果",
        arguments: [{ name: "host" }, { name: "window" }, { name: "goal" }],
      },
    ],
  };
  const settings: Settings = {
    name: "Studio-PC",
    listen_addr: "192.168.1.36:7680",
    configured_listen: "0.0.0.0:7680",
    theme: "dark",
    close_behavior: "tray",
    tray_supported: true,
    mesh_ip: "10.79.67.2",
    node_id: "demo-0",
    active_sessions: 2,
    inbound_peers: [
      {
        peer_id: "45bc2fe1".repeat(8),
        alias: "Build-01",
        transport: "quic",
        remote_addr: "192.0.2.42",
        connected_at: new Date(Date.now() - 754000).toISOString(),
        last_active_at: new Date().toISOString(),
        last_action: "fs_transfer",
        active_conns: 1,
        active_tunnels: 0,
        active_transfers: 1,
      },
      {
        peer_id: "a31d09b4".repeat(8),
        alias: "Vision-Lab",
        transport: "easytier-relay",
        remote_addr: "10.79.67.4",
        connected_at: new Date(Date.now() - 183000).toISOString(),
        last_active_at: new Date().toISOString(),
        last_action: "gui_capture",
        active_conns: 1,
        active_tunnels: 1,
        active_transfers: 0,
      },
    ],
    default_relays: ["tcp://relay.example:11010"],
    easytier_enabled: true,
    easytier_connected: true,
    mesh_name: "studio",
    mesh_secret_set: true,
    relay_peers: ["tcp://relay.example:11010"],
  };
  const names = [
    "local",
    "Build-01",
    "Vision-Lab",
    "Edge-Box",
    "Design-PC",
    "Lab-Server",
    "Test-Rig",
  ];
  const hosts: Host[] = names.map((alias, i) => {
    const os = i === 0 || i % 2 === 0 ? "windows" : "linux",
      arch = i === 3 ? "arm64" : "amd64";
    return {
      alias,
      node_id: "demo-" + i,
      online: i !== 6,
      error_code: i === 6 ? "ERR_AUTH" : undefined,
      lan_addr: "192.168.1." + (36 + i) + ":7680",
      mesh_ip: "10.79.67." + (2 + i),
      os,
      arch,
      latency_ms: [0, 3, 6, 42, 2, 182, 0][i],
      connection: i === 0 ? "local" : [3, 5].includes(i) ? "easytier" : "lan",
      status:
        i === 6
          ? undefined
          : {
              name: i ? alias : settings.name,
              os,
              arch,
              version: i === 1 ? "v0.2.9" : "v0.3.0",
              has_display: i !== 1 && i !== 3,
              default_shell: os === "windows" ? "cmd.exe" : "/bin/bash",
              cpu_count: 12,
              memory_bytes: 32000000000,
              available_memory_bytes: 18500000000,
              disk_bytes: 512000000000,
              disk_free_bytes: 194000000000,
            },
    };
  });
  const actions = [
    "列出主机",
    "执行命令",
    "列出目录",
    "查看主机状态",
    "跨机文件传输",
    "查看日志尾部",
    "列出进程",
    "获取窗口控件树",
    "截取窗口画面",
    "建立端口转发",
    "打开交互终端",
    "写入文件",
  ];
  const events: Audit[] = actions.map((summary, i) => {
    const direction = (["local", "outbound", "inbound", "outbound"] as const)[
      i % 4
    ];
    const peer = hosts[(i % 6) + 1].node_id;
    return {
      summary,
      id: String(i),
      ts: new Date(Date.now() - i * i * 57000 - 18000).toISOString(),
      direction,
      source:
        direction === "inbound"
          ? "remote:" + peer
          : i === 3
            ? "cli"
            : i === 7
              ? "ui"
              : i % 2
                ? "mcp"
                : "ui",
      host:
        direction === "outbound" ? (i === 9 ? "8ab12e5ef6" : peer) : "local",
      action: [
        "hosts_list",
        "exec",
        "fs_list",
        "host_status",
        "fs_transfer",
        "log_tail",
        "process_list",
        "gui_snapshot",
        "gui_capture",
        "tunnel_open",
        "pty_open",
        "fs_write",
      ][i],
      duration_ms: [2, 128, 8, 5, 423, 12, 47, 79, 16, 31, 8, 2][i],
      status: i === 5 ? "error" : "ok",
      error_code: i === 5 ? "ERR_NODE_UNREACHABLE" : "",
    };
  });
  let generation = 1;
  function respond(op: Op, a: Args) {
    const peer = hosts.find(
      (h) => h.node_id === (a.node_id ?? a.host) || h.alias === a.host,
    );
    switch (op) {
      case "mesh_credentials":
        return { mesh_name: settings.mesh_name, mesh_secret: "example-only" };
      case "hosts_update":
        if (!peer) throw Error("ERR_UNKNOWN_HOST");
        if (a.alias) peer.alias = String(a.alias);
        return { ok: true };
      case "settings":
        return settings;
      case "settings_update": {
        const { listen_addr, mesh_secret, ...patch } = a;
        if (listen_addr) {
          settings.configured_listen = String(listen_addr);
          settings.restart_required = listen_addr !== "0.0.0.0:7680";
        }
        if (mesh_secret) settings.mesh_secret_set = true;
        Object.assign(settings, patch);
        settings.easytier_connected = settings.easytier_enabled;
        if (hosts[0].status) hosts[0].status.name = settings.name;
        return settings;
      }
      case "mcp":
        return {
          jsonrpc: "2.0",
          id: 1,
          result: {
            isError: false,
            content: [{ type: "text", text: JSON.stringify(hosts) }],
          },
        };
      case "hosts_list":
        return hosts;
      case "host_status":
        if (!peer?.online) throw Error("ERR_NODE_UNREACHABLE");
        return peer.status;
      case "hosts_delete":
        if (!peer || peer.alias === "local") throw Error("ERR_UNKNOWN_HOST");
        hosts.splice(hosts.indexOf(peer), 1);
        return { ok: true };
      case "hosts_add": {
        if (!a.code && !(a.addr && a.token)) throw Error("ERR_INVALID_PARAMS");
        const alias = String(a.alias || "New-Host");
        if (hosts.some((h) => h.alias === alias))
          throw Error("ERR_INVALID_PARAMS");
        const h = {
          ...hosts[0],
          alias,
          node_id: "new-" + alias,
          connection: "lan",
          latency_ms: 4,
          status: { ...hosts[0].status!, name: alias },
        };
        hosts.push(h);
        return h;
      }
      case "connection_code":
        return { code: "octact://connect?demo=" + generation };
      case "reset_token":
        settings.inbound_peers = [];
        settings.active_sessions = 0;
        generation++;
        return { ok: true };
      case "integration_status":
        return integration;
      case "setup_apply":
      case "setup_remove": {
        const selected = clients.filter(
          (c) => a.agent === "all" || c.id === a.agent,
        );
        if (!selected.length) throw Error("ERR_INVALID_PARAMS");
        return {
          results: selected.map((client) => {
            const install = op === "setup_apply";
            client.mcp_installed =
              install && (!!a.install_mcp || client.mcp_installed);
            client.skills_installed =
              install && (!!a.install_skills || client.skills_installed);
            return {
              id: client.id,
              agent: client.id,
              installed: install,
              backup_path: "",
              skills_written: install && a.install_skills ? skills.length : 0,
              error: "",
            };
          }),
        };
      }
      case "audit_query":
      case "audit_export": {
        const rows = events.filter(
          (e) =>
            (!a.only_failures || e.status !== "ok") &&
            (!a.hide_probes ||
              !["host_status", "hosts_list"].includes(e.action)) &&
            (!a.since || e.ts >= String(a.since)) &&
            (!a.until || e.ts <= String(a.until)) &&
            (!a.host || e.host === a.host) &&
            (!a.direction || a.direction === e.direction) &&
            JSON.stringify(e)
              .toLowerCase()
              .includes(String(a.query || "").toLowerCase()),
        );
        if (op === "audit_query") return rows;
        return {
          content:
            a.format === "jsonl"
              ? rows.map((r) => JSON.stringify(r)).join("\n")
              : [Object.keys(events[0]), ...rows.map(Object.values)]
                  .map((row) => row.join(","))
                  .join("\n"),
        };
      }
      case "update_status":
        return status;
      case "update_check": {
        const start = push({ ...idle, state: "checking" });
        setTimeout(() => {
          if (status === start)
            push({
              state: "available",
              latest: "v0.4.0",
              asset_name: "Octact-desktop-v0.4.0-windows-amd64-Setup.exe",
              total_bytes: 20 * 1048576,
              sha256: "34bc907e".repeat(8),
              release_notes: "改进桌面工作台与连接状态显示。",
            });
        }, 550);
        return start;
      }
      case "update_download":
        setTimeout(advance, 250);
        return push({ state: "downloading" });
      case "update_cancel":
        return push({ state: "error", error_code: "ERR_CANCELLED" });
      case "update_install":
      case "update_open_dir":
      case "open_release":
        throw Error("演示模式不会启动外部程序");
      case "shutdown":
        throw Error("ERR_UNAVAILABLE");
    }
  }
  return async (op, args = {}) => parse(op, respond(op, args));
}
export const demo = /* @__PURE__ */ createDemo();
