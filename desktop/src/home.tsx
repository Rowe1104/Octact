import { useEffect, useState } from "react";
import {
  api,
  Banner,
  Toolbar,
  Btn,
  Copy,
  Icon,
  Modal,
  useAction,
} from "./common.tsx";
import { previewCode } from "./validation.ts";
import type { Host, Settings, InboundPeer } from "./bridge/schema.ts";
function Network() {
  return (
    <svg className="network" viewBox="0 0 360 200" fill="none" aria-hidden>
      <g stroke="currentColor">
        {[50, 82, 116, 152].map((r, i) => (
          <circle
            key={r}
            cx="196"
            cy="102"
            r={r}
            opacity={0.5 - i * 0.1}
            strokeDasharray={i === 1 ? "3 5" : undefined}
          />
        ))}
        <path
          opacity=".65"
          d="M42 160l60-60h94l54-54h99M196 102l52 52h45l30 30M63 24h50l36 36h47v42"
        />
        {[
          [102, 100],
          [250, 46],
          [293, 154],
          [149, 60],
        ].map(([x, y]) => (
          <g key={x}>
            <circle cx={x} cy={y} r="11" fill="currentColor" opacity=".12" />
            <circle cx={x} cy={y} r="4" fill="currentColor" />
          </g>
        ))}
      </g>
      <g transform="translate(164 70) scale(.5)" strokeLinecap="round">
        <path
          d="M102 64A38 38 0 1 1 64 26"
          stroke="var(--outer)"
          strokeWidth="11"
        />
        <path
          d="M84 64A20 20 0 1 1 64 44"
          stroke="var(--inner)"
          strokeWidth="9"
        />
        <g fill="var(--dot)">
          <circle cx="64" cy="64" r="6.5" />
          <circle cx="92" cy="36" r="10.5" />
        </g>
      </g>
    </svg>
  );
}

const paths = {
  lan: "LAN",
  quic: "QUIC 直连",
  easytier: "EasyTier",
  "easytier-p2p": "EasyTier P2P",
  "easytier-relay": "EasyTier 中继",
};
const actions = new Map(
  Object.entries({
    host_status: "状态探测",
    exec: "执行命令",
    fs_transfer: "文件传输",
    tunnel_open: "建立隧道",
    direct: "协商直连",
    fs_list: "列出目录",
    fs_read: "读取文件",
    fs_write: "写入文件",
    log_tail: "读取日志",
    process_list: "查看进程",
    process_start: "启动进程",
    process_kill: "结束进程",
    pty_open: "打开终端",
    pty_io: "终端交互",
    pty_close: "关闭终端",
    gui_windows: "查看窗口",
    gui_capture: "截取屏幕",
    gui_snapshot: "桌面快照",
    gui_act: "桌面操作",
  }),
);
function duration(since: string, now: number) {
  const secs = Math.max(0, Math.floor((now - Date.parse(since)) / 1000));
  const minutes = Math.floor(secs / 60);
  if (minutes >= 60)
    return Math.floor(minutes / 60) + " 小时 " + (minutes % 60) + " 分";
  return minutes ? minutes + " 分 " + (secs % 60) + " 秒" : secs + " 秒";
}
function InboundList({
  peers,
  open,
}: {
  peers: InboundPeer[];
  open: () => void;
}) {
  const [now, tick] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => tick(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  return (
    <section className="inbound-list" aria-label="当前入站连接">
      <h2>当前入站连接</h2>
      {peers.map((p) => {
        const short = p.peer_id.startsWith("unknown-")
          ? "未知设备"
          : p.peer_id.slice(0, 8);
        return (
          <div className="inbound-peer" key={p.peer_id}>
            <div>
              <strong title={p.alias || short}>{p.alias || short}</strong>
              {p.alias && <small>{short}</small>}
            </div>
            <div>
              <span className="tag">{paths[p.transport]}</span>
              <small>{p.remote_addr}</small>
            </div>
            <div>
              <div className="row">
                {actions.get(p.last_action) ?? "其他请求"}
                {p.active_tunnels > 0 && (
                  <span className="tag">隧道 {p.active_tunnels}</span>
                )}
                {p.active_transfers > 0 && (
                  <span className="tag">传输 {p.active_transfers}</span>
                )}
              </div>
              <small>已连 {duration(p.connected_at, now)}</small>
            </div>
            <Btn icon="audit" onClick={open}>
              查看入站日志
            </Btn>
          </div>
        );
      })}
    </section>
  );
}
type Props = {
  openInboundLog: () => void;
  cfg?: Settings;
  local?: Host;
  hosts: Host[];
  online: boolean;
  probing: boolean;
  refresh: () => Promise<void>;
  updated: string;
  openMesh: () => void;
};
export function Home({
  cfg,
  local,
  hosts,
  online,
  probing,
  refresh,
  updated,
  openMesh,
  openInboundLog,
}: Props) {
  const [dialog, show] = useState<string>(),
    [note, notify] = useState(""),
    [query, search] = useState(""),
    [state, filter] = useState(""),
    [os, platform] = useState("");
  const mesh =
    !cfg || !online
      ? "—"
      : !cfg.easytier_enabled
        ? "已关闭"
        : cfg.easytier_connected
          ? "在线"
          : "重连中";
  const many = hosts.length >= 6;
  const shown = !many
    ? hosts
    : hosts.filter(
        (h) =>
          (!os || h.os === os) &&
          (!state || h.online === (state === "online")) &&
          h.alias.toLowerCase().includes(query.trim().toLowerCase()),
      );
  const current = hosts.find((h) => h.node_id === dialog);
  const close = () => show(undefined);
  function done(msg: string) {
    notify(msg);
    close();
    void refresh();
  }
  const peers = cfg?.inbound_peers ?? [];
  return (
    <>
      <Toolbar>
        <Btn
          title="刷新探测"
          icon="refresh"
          className={probing ? "spin" : ""}
          disabled={probing}
          onClick={() => refresh()}
        />
        <Btn icon="plus" className="primary" onClick={() => show("add")}>
          添加主机
        </Btn>
      </Toolbar>
      {cfg?.restart_required && (
        <p className="banner">监听地址已更新，重启 Octact 后生效</p>
      )}
      <section className="hero">
        <Network />
        <div className="row">
          <i className={online ? "online" : ""} />
          {online ? "本机服务运行中" : cfg ? "本机服务不可用" : "正在连接本机"}
          <small>{local?.status?.version}</small>
          {online && (
            <span
              role="status"
              className={"tag inbound" + (peers.length ? " live" : "")}
            >
              <Icon name="ping" size={14} />
              {peers.length
                ? "已被 " + peers.length + " 台设备连接"
                : "暂无设备连入"}
            </span>
          )}
        </div>
        <h2>{cfg?.name || "—"}</h2>
        <div className="facts">
          <span>
            <Icon name="lan" />
            {cfg?.listen_addr || "—"}
          </span>
          <Btn
            icon="mesh"
            className="tag meshlink"
            disabled={!cfg}
            onClick={openMesh}
          >
            EasyTier {mesh}
            <Icon name="arrow" size={12} />
          </Btn>
          {cfg?.easytier_enabled && cfg.mesh_ip && (
            <Copy label={cfg.mesh_ip} value={cfg.mesh_ip} />
          )}
        </div>
        <div className="row">
          <Copy
            label="复制本机连接码"
            value={
              online
                ? async () => (await api("connection_code")).code
                : undefined
            }
            primary
          />
          <Btn
            className="muted"
            icon="key"
            disabled={!online}
            onClick={() => show("reset")}
          >
            重置连接密钥
          </Btn>
        </div>
      </section>
      {online && peers.length > 0 && (
        <InboundList peers={peers} open={openInboundLog} />
      )}
      <div className="between heading">
        <div>
          <h2>
            远程主机{" "}
            <small>
              {shown.length}
              {many && shown.length !== hosts.length ? "/" + hosts.length : ""}
            </small>
          </h2>
          <small>
            {probing
              ? "正在探测…"
              : updated && "更新于 " + updated + " · 每 30 秒刷新"}
          </small>
        </div>
        {many && (
          <div className="row search">
            <input
              type="search"
              aria-label="搜索主机"
              placeholder="搜索主机别名"
              value={query}
              onChange={(e) => search(e.target.value)}
            />
            <select
              aria-label="状态"
              value={state}
              onChange={(e) => filter(e.target.value)}
            >
              <option value="">全部状态</option>
              <option value="online">在线</option>
              <option value="offline">离线</option>
            </select>
            <select
              aria-label="平台"
              value={os}
              onChange={(e) => platform(e.target.value)}
            >
              <option value="">全部平台</option>
              <option value="windows">Windows</option>
              <option value="linux">Linux</option>
            </select>
          </div>
        )}
      </div>
      {note && <Banner close={() => notify("")}>{note}</Banner>}
      <div className="cards">
        {shown.map((h) => (
          <HostCard key={h.node_id} h={h} open={() => show(h.node_id)} />
        ))}
      </div>
      {!shown.length &&
        (hosts.length || !updated ? (
          <div className="empty">
            {hosts.length
              ? "没有匹配的主机"
              : probing
                ? "正在探测主机…"
                : "暂无主机数据"}
          </div>
        ) : (
          <section className="empty panel">
            <h2>连接第一台远程主机</h2>
            <p>① 在另一台设备打开 Octact，复制本机连接码</p>
            <p>② 点击「添加主机」，粘贴连接码并确认</p>
            <div className="row">
              <Btn icon="plus" className="primary" onClick={() => show("add")}>
                添加第一台主机
              </Btn>
              <Btn icon="mesh" onClick={openMesh}>
                设置同密钥组网
              </Btn>
            </div>
          </section>
        ))}
      {current && (
        <HostDetails
          h={current}
          version={local?.status?.version}
          close={close}
          done={done}
          refresh={refresh}
        />
      )}
      {(dialog === "add" || dialog === "reset") && (
        <HostDialog dialog={dialog} close={close} done={done} />
      )}
    </>
  );
}
export function Connection({ h }: { h: Host }) {
  const mode = h.connection,
    ms = h.latency_ms;
  const reason = (
    {
      ERR_AUTH: "密钥失效",
      ERR_NODE_UNREACHABLE: "不可达",
      ERR_TIMEOUT: "超时",
    } as Record<string, string>
  )[h.error_code ?? ""];
  return (
    <span className="row stats">
      <i className={h.online ? "online" : ""} />
      {h.online ? "在线" : "离线"}
      {h.online ? (
        <>
          {mode && (
            <small
              className={
                "tag " +
                (mode === "lan"
                  ? "inbound"
                  : mode === "easytier"
                    ? "outbound"
                    : "")
              }
            >
              {mode === "lan"
                ? "LAN"
                : mode === "easytier"
                  ? "EasyTier"
                  : mode === "local"
                    ? "本机"
                    : mode}
            </small>
          )}
          <small className={ms < 30 ? "yes" : ms <= 150 ? "medium" : "bad"}>
            {ms} ms
          </small>
        </>
      ) : (
        <small className="bad" title={h.error_code}>
          {reason || "连接失败"}
          {h.error_code &&
            h.error_code !== "ERR_NODE_UNREACHABLE" &&
            " · " + h.error_code}
        </small>
      )}
    </span>
  );
}
function HostCard({ h, open }: { h: Host; open: () => void }) {
  return (
    <button
      className="panel host"
      onClick={open}
      aria-label={"主机详情 " + h.alias}
    >
      <span className="row">
        <span className={"tile " + h.os}>
          <Icon
            name={
              h.os === "linux"
                ? "linux"
                : h.os === "windows"
                  ? "windows"
                  : "hosts"
            }
            size={21}
          />
        </span>
        <span className="identity">
          <b title={h.alias}>{h.alias}</b>
          <small>
            {h.os === "windows"
              ? "Windows"
              : h.os === "linux"
                ? "Linux"
                : "系统未知"}
            {h.arch && " · " + h.arch}
          </small>
        </span>
        {h.online && (h.status?.has_display ?? h.has_display) === false && (
          <small className="tag">无头</small>
        )}
        <Icon name="arrow" />
      </span>
      <Connection h={h} />
    </button>
  );
}
export function Capacity({
  name,
  total,
  free,
}: {
  name: string;
  total?: number;
  free?: number;
}) {
  if (!total || free === undefined) return <p>{name}　—</p>;
  const used = Math.max(0, total - free),
    gb = (v: number) => (v / 1e9).toFixed(1);
  return (
    <div>
      <div className="between">
        <b>{name}</b>
        <small>
          {gb(used)} / {gb(total)} GB · {Math.round((100 * used) / total)}%
        </small>
      </div>
      <progress aria-label={name} value={used} max={total} />
    </div>
  );
}
function HostDetails({
  h,
  version,
  close,
  done,
  refresh,
}: {
  h: Host;
  version?: string;
  close: () => void;
  done: (msg: string) => void;
  refresh: () => Promise<void>;
}) {
  const { busy, error, run, clear } = useAction();
  const [mode, set] = useState(""),
    [alias, rename] = useState(h.alias),
    [code, change] = useState(""),
    [tested, result] = useState("");
  const s = h.status,
    display = s?.has_display ?? (h.online ? h.has_display : undefined);
  function select(m: string) {
    clear();
    set(m);
    result("");
  }
  return (
    <Modal drawer title={h.alias} close={close} busy={busy}>
      <div className="stack">
        <Connection h={h} />
        <dl className="kv">
          {[
            [
              "主机版本",
              s?.version &&
                s.version +
                  (version && s.version !== version
                    ? " · 本机 " + version
                    : ""),
            ],
            ["系统架构", [h.os, h.arch].filter(Boolean).join(" / ")],
            ["默认 Shell", s?.default_shell],
            [
              "图形会话",
              display === undefined ? "未知" : display ? "桌面" : "无头",
            ],
            ["处理器", s?.cpu_count && s.cpu_count + " 核"],
            ["LAN 地址", h.lan_addr],
            ["Mesh IP", s?.mesh_ip || h.mesh_ip],
            ["节点指纹", h.node_id],
          ].map(([k, v]) => (
            <div key={k}>
              <dt>{k}</dt>
              <dd>{v || "—"}</dd>
            </div>
          ))}
        </dl>
        <Capacity
          name="内存"
          total={s?.memory_bytes}
          free={s?.available_memory_bytes}
        />
        <Capacity name="磁盘" total={s?.disk_bytes} free={s?.disk_free_bytes} />
        <div className="row compact">
          <Btn
            className="primary"
            disabled={busy}
            icon="ping"
            onClick={() =>
              run(async () => {
                select("");
                const start = performance.now();
                try {
                  await api("host_status", { host: h.node_id });
                  result(
                    "测试成功 · " +
                      Math.round(performance.now() - start) +
                      " ms",
                  );
                } finally {
                  await refresh();
                }
              })
            }
          >
            测试连通
          </Btn>
          <button
            className="outline"
            disabled={busy}
            onClick={() => select("alias")}
          >
            修改别名
          </button>
          <button
            className="outline"
            disabled={busy}
            onClick={() => select("code")}
          >
            更新连接码
          </button>
          <button
            className="bad"
            disabled={busy}
            onClick={() => select("delete")}
          >
            移除主机
          </button>
        </div>
        {tested && <p role="status">{tested}</p>}
        {mode === "delete" && (
          <HostDialog dialog={h} close={() => select("")} done={done} />
        )}
        {(mode === "alias" || mode === "code") && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void run(async () => {
                await api("hosts_update", {
                  node_id: h.node_id,
                  ...(mode === "alias"
                    ? { alias: alias.trim() }
                    : { code: code.trim() }),
                });
                done(mode === "alias" ? "已更新别名" : "已更新连接码");
              });
            }}
          >
            {mode === "alias" ? (
              <label>
                主机别名
                <input
                  required
                  value={alias}
                  onChange={(e) => rename(e.target.value)}
                />
              </label>
            ) : (
              <CodeField value={code} set={change} expected={h.node_id} />
            )}
            <div className="actions">
              <button
                className="outline"
                type="button"
                disabled={busy}
                onClick={() => select("")}
              >
                取消
              </button>
              <button disabled={busy} className="primary">
                保存更改
              </button>
            </div>
          </form>
        )}
        {error}
      </div>
    </Modal>
  );
}
function CodeField({
  value,
  set,
  expected,
}: {
  value: string;
  set: (s: string) => void;
  expected?: string;
}) {
  const data = previewCode(value.trim());
  const issue =
    value && !data
      ? "连接码格式有误，请粘贴完整的 v2 连接码"
      : data && expected && data.id !== expected
        ? "指纹不匹配，请核对目标主机"
        : "";
  const [hint, warn] = useState("");
  return (
    <div>
      <div className="between">
        <label htmlFor="code">连接码</label>
        <button
          type="button"
          onClick={async () => {
            try {
              set(await navigator.clipboard.readText());
              warn("");
            } catch {
              warn("无法读取剪贴板，请手动粘贴");
            }
          }}
        >
          从剪贴板粘贴
        </button>
      </div>
      <textarea
        id="code"
        name="code"
        required
        maxLength={4096}
        rows={4}
        spellCheck={false}
        placeholder="octact://connect?…"
        value={value}
        ref={(el) => {
          el?.setCustomValidity(issue);
        }}
        onChange={(e) => {
          set(e.target.value);
          warn("");
        }}
      />
      {hint && <small>{hint}</small>}
      {issue ? (
        <small className="bad">{issue}</small>
      ) : (
        data && (
          <small className="yes">
            {data.name} · {data.lan} · {data.mesh ? "含跨网配置" : "仅局域网"}
          </small>
        )
      )}
    </div>
  );
}
type Dialog = "add" | "reset" | Host;
function HostDialog({
  dialog,
  close,
  done,
}: {
  dialog: Dialog;
  close: () => void;
  done: (msg: string) => void;
}) {
  const [manual, switchTo] = useState(false);
  const [visible, reveal] = useState(false),
    [code, set] = useState("");
  const { busy, error, run, clear } = useAction();
  const add = dialog === "add",
    reset = dialog === "reset";
  return (
    <Modal
      title={add ? "添加主机" : reset ? "重置连接密钥" : "删除主机"}
      busy={busy}
      close={close}
    >
      <form
        autoComplete="off"
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          const field = (name: string) => String(data.get(name) || "").trim();
          void run(async () => {
            if (add) {
              const result = await api("hosts_add", {
                alias: field("alias"),
                ...(manual
                  ? { addr: field("addr"), token: field("token") }
                  : { code: field("code") }),
              });
              done("已添加 " + result.alias);
            } else if (reset) {
              await api("reset_token");
              done("已重置密钥，请重新复制连接码");
            } else {
              await api("hosts_delete", { node_id: dialog.node_id });
              done("已删除 " + dialog.alias);
            }
          });
        }}
      >
        {add ? (
          <>
            <div className="segment">
              {["粘贴连接码", "手动地址"].map((name, i) => (
                <button
                  type="button"
                  key={name}
                  aria-pressed={manual === !!i}
                  disabled={busy}
                  onClick={() => {
                    switchTo(!!i);
                    clear();
                    reveal(false);
                  }}
                >
                  {name}
                </button>
              ))}
            </div>
            {manual ? (
              <>
                <label>
                  地址
                  <input required name="addr" placeholder="192.168.1.20:7680" />
                </label>
                <label>
                  访问密钥
                  <input
                    required
                    type={visible ? "text" : "password"}
                    autoComplete="new-password"
                    name="token"
                  />
                </label>
                <button
                  type="button"
                  className="outline"
                  onClick={() => reveal(!visible)}
                >
                  {visible ? "隐藏" : "显示"}访问密钥
                </button>
              </>
            ) : (
              <CodeField value={code} set={set} />
            )}
            <label>
              主机别名 {<small>可选</small>}
              <input name="alias" placeholder="留空自动使用远端名称" />
            </label>
          </>
        ) : (
          <p>
            {reset
              ? "现有连接将断开，旧连接码和密钥将失效。"
              : "从主机列表中移除 " +
                dialog.alias +
                "？仅清除本机保存的记录，不影响目标主机运行。"}
          </p>
        )}
        {error}
        <div className="actions">
          <button
            type="button"
            className="outline"
            disabled={busy}
            onClick={close}
          >
            取消
          </button>
          <button disabled={busy} className={add ? "primary" : "danger"}>
            {add ? "添加" : reset ? "确认重置" : "确认删除"}
          </button>
        </div>
      </form>
    </Modal>
  );
}
