import { useRef, useState } from "react";
import { period } from "./bridge/audit.ts";
import { type Machine, errorText } from "./bridge/schema.ts";
import {
  Chips,
  ErrorNote,
  Icon,
  Rows,
  Tool,
  useConsole,
  useRead,
} from "./common.tsx";

const labels: Record<string, string> = {
  OK: "桌面可用",
  ERR_DESKTOP_LOCKED: "锁屏",
  ERR_HEADLESS_DISPLAY: "无桌面",
  ERR_OS_PERMISSION_REQUIRED: "未授予系统权限",
  ERR_NODE_UNREACHABLE: "离线",
  ERR_TARGET_DENIED: "未授权",
  ERR_REMOTE_PAUSED: "已暂停",
};
function device(n: Machine) {
  return n.os.includes("Linux")
    ? "server"
    : n.os.includes("macOS")
      ? "laptop"
      : "nodes";
}
function State({ code }: { code: string }) {
  return code === "OK" ? (
    <span className="ok">桌面可用</span>
  ) : (
    <span className="warn">
      {labels[code] ?? "受限"}　<code>{code}</code>
    </span>
  );
}
export function Nodes({
  items,
  error,
  pick,
}: {
  items?: Machine[];
  error?: string;
  pick: string;
}) {
  const { locked, busy, open, revision } = useConsole();
  const [query, setQuery] = useState("");
  const [selected, select] = useState(pick);
  const composing = useRef(false);
  const matches = (q: string) =>
    items?.filter((n) =>
      [n.name, n.os, n.endpoint].some((s) =>
        s.toLowerCase().includes(q.trim().toLowerCase()),
      ),
    ) ?? [];
  const found = matches(query);
  const current = found.find((n) => n.name === selected) ?? found[0];
  function search(q: string) {
    setQuery(q);
    const list = matches(q);
    select(
      list.find((n) => n.name === current?.name)?.name ?? list[0]?.name ?? "",
    );
  }
  return (
    <div className="split">
      <div className="list">
        <div className="toolbar">
          <label className="search">
            <Icon id="search" />
            <input
              type="search"
              id="search"
              aria-label="搜索节点或地址"
              placeholder="搜索节点或地址"
              onCompositionStart={() => (composing.current = true)}
              onCompositionEnd={(e) => {
                composing.current = false;
                search(e.currentTarget.value);
              }}
              onInput={(e) => {
                if (
                  !composing.current &&
                  !(e.nativeEvent as InputEvent).isComposing
                )
                  search(e.currentTarget.value);
              }}
            />
          </label>
          <Tool
            id="plus"
            title="配对远端"
            disabled={locked || busy}
            onClick={() =>
              open({
                title: "配对远端 · 仅出站",
                body: "在原生面板输入邀请并核对完整指纹。配对后仍需单独放行出站目标。",
                request: { op: "requestPair", args: {} },
              })
            }
          />
        </div>
        <div className="caption">已配对　/　仅出站</div>
        {found.map((n) => (
          <button
            key={n.name}
            className="machine"
            aria-pressed={n === current}
            onClick={() => {
              select(n.name);
              if (innerWidth <= 760)
                document.getElementById("detail")?.scrollIntoView();
            }}
          >
            <Icon id={device(n)} />
            <span className="grow">
              <strong>{n.name}</strong>
              <small className="mono">{n.endpoint}</small>
            </span>
            <span className="meta">
              {!n.allowed
                ? "待放行"
                : n.latency !== null
                  ? n.latency + " ms"
                  : (labels[n.state] ?? "未知")}
            </span>
            <span
              className={
                "dot " +
                (!n.allowed ? "warn" : n.latency !== null ? "ok" : "meta")
              }
            />
          </button>
        ))}
        {error ? (
          <ErrorNote message={error} />
        ) : (
          !current && (
            <p className="empty">{items ? "无匹配节点" : "正在读取"}</p>
          )
        )}
      </div>
      {current && <Detail key={current.name + ":" + revision} node={current} />}
    </div>
  );
}
function Detail({ node: n }: { node: Machine }) {
  const { self, client, locked, busy, open } = useConsole();
  const [tab, setTab] = useState(0);
  const [checking, setChecking] = useState(false);
  const mounted = useRef<HTMLDivElement>(null);
  const canRead = n.allowed && !locked && n.state !== "ERR_TARGET_DENIED";
  const args = { target: n.name };
  const status = useRead(
    async () => (canRead ? client.call("readStatus", args) : null),
    String(canRead),
  );
  const state = !n.allowed
    ? "ERR_TARGET_DENIED"
    : (status.error ?? status.data?.state ?? n.state);
  const enabled =
    canRead &&
    ![
      "ERR_TARGET_DENIED",
      "ERR_AUTH_REVOKED",
      "ERR_REMOTE_PAUSED",
      "ERR_AUTH_FAILED",
    ].includes(state);
  const history = status.data?.history;
  async function doctor() {
    setChecking(true);
    try {
      const result = await client.call("runDoctor", args);
      if (mounted.current)
        open({
          title: n.name + " · 体检",
          body: (
            <Rows
              rows={[
                [
                  "端点探测",
                  result.tcp === "skipped" ? "未指定端点" : result.tcp,
                ],
                ["磁盘可用", result.freeGiB + " GiB"],
                ["桌面", <State code={result.state} />],
              ]}
            />
          ),
        });
    } catch (e) {
      if (mounted.current)
        open({
          title: n.name + " · 体检",
          body: <ErrorNote message={errorText(e)} />,
        });
    } finally {
      setChecking(false);
    }
  }
  return (
    <div ref={mounted} id="detail" className="sheet">
      <div className="title">
        <div className="device">
          <Icon id={device(n)} />
        </div>
        <div className="grow">
          <h2>{n.name}</h2>
          <small>{n.os}</small>
        </div>
        <button disabled={!enabled || checking} onClick={doctor}>
          <Icon id="check" />
          {checking ? "体检中" : "体检"}
        </button>
        <button
          className="flat"
          disabled={busy}
          onClick={() =>
            open({
              title: "忘记 " + n.name,
              body: "移除出站记录和目标放行项，结束该方向的会话。入站授权保持不变。",
              request: { op: "requestForget", args },
              danger: true,
            })
          }
        >
          忘记
        </button>
      </div>
      <div className="tabs">
        {["连接详情", "命令与接入", "近期事件"].map((s, i) => (
          <button
            key={s}
            disabled={i === 1 && !enabled}
            aria-pressed={tab === i}
            onClick={() => setTab(i)}
          >
            {s}
          </button>
        ))}
      </div>
      {locked && (
        <p className="note warn">
          {self?.paused ? "ERR_REMOTE_PAUSED · 本机已急停" : "安全状态待确认"} ·
          仅显示缓存
        </p>
      )}
      {!n.allowed && (
        <p className="note warn">
          未授权 · ERR_TARGET_DENIED · 请在本机策略放行目标
        </p>
      )}
      {tab === 2 ? (
        <Events node={n} />
      ) : tab === 1 && enabled ? (
        <Commands node={n} />
      ) : (
        <>
          <div className="section">
            <Rows
              rows={[
                [
                  "方向",
                  <>
                    {self?.name}　<span className="accent">→</span>　{n.name}　
                    <span className="meta direction-label">仅出站</span>
                  </>,
                ],
                ["私网端点", <code>{n.endpoint}</code>],
                [
                  "连接",
                  n.latency !== null && enabled && !status.error ? (
                    <>
                      <span className="ok">在线</span>　{n.latency} ms
                    </>
                  ) : locked ? (
                    "已阻止"
                  ) : (
                    (labels[state] ?? "未知")
                  ),
                ],
                ["桌面", <State code={state} />],
                ["远端授予", n.scopes ? <Chips items={n.scopes} /> : "未知"],
              ]}
            />
          </div>
          {enabled && history?.length ? (
            <div className="section">
              <h3>
                往返延迟{" "}
                <span className="meta">　最近 {history.length} 次 · ms</span>
              </h3>
              <svg
                className="chart"
                viewBox="0 0 600 44"
                preserveAspectRatio="none"
                role="img"
                aria-label="往返延迟"
              >
                <title>{history.join(", ")} ms</title>
                {history.map((t, i) => {
                  const height = Math.max(
                    1,
                    (t * 40) / Math.max(...history, 1),
                  );
                  return (
                    <rect
                      key={i}
                      x={20 * i}
                      y={44 - height}
                      width="16"
                      height={height}
                      rx="2"
                    />
                  );
                })}
              </svg>
            </div>
          ) : null}
          {enabled && (
            <div className="section">
              <h3>命令预览</h3>
              <code>octact status --target {n.name} --json</code>
            </div>
          )}
        </>
      )}
    </div>
  );
}
function Commands({ node }: { node: Machine }) {
  const { notify } = useConsole();
  const ref = useRef<HTMLDivElement>(null);
  return (
    <div className="section">
      <div ref={ref}>
        <h3>CLI</h3>
        <pre>
          {["status", "doctor"]
            .map((c) => "octact " + c + " --target " + node.name + " --json")
            .join("\n")}
        </pre>
        <h3>MCP · stdio</h3>
        <pre>
          {JSON.stringify(
            { mcpServers: { octact: { command: "octact", args: ["mcp"] } } },
            null,
            2,
          )}
        </pre>
        <pre>
          {JSON.stringify(
            {
              name: "host_status",
              arguments: { host: node.name, payload: {} },
            },
            null,
            2,
          )}
        </pre>
      </div>
      <button
        onClick={() => {
          if (ref.current) {
            window.getSelection()?.selectAllChildren(ref.current);
            notify("已选中文本 · 未执行");
          }
        }}
      >
        选中文本
      </button>
    </div>
  );
}
function Events({ node }: { node: Machine }) {
  const { client } = useConsole();
  const { data, error } = useRead(
    () =>
      client.call("readAudit", {
        ...period(),
        direction: "outbound",
        subject: node.subject,
      }),
    node.subject,
  );
  if (error) return <ErrorNote message={error} />;
  return data && "items" in data && data.items.length ? (
    data.items.slice(0, 12).map((e) => (
      <div key={e.seq} className="row">
        <code>{e.utc.slice(0, 19).replace("T", " ")} UTC</code>
        {e.method}
        <code className={"right " + (e.result === "OK" ? "ok" : "warn")}>
          {e.result}
        </code>
      </div>
    ))
  ) : (
    <p className="empty">{data ? "暂无事件" : "正在读取"}</p>
  );
}
