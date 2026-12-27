import { useEffect, useRef, useState } from "react";
import { period } from "./bridge/audit.ts";
import { systemName } from "./system.ts";
import { type Machine, errorText } from "./bridge/schema.ts";
import {
  Chips,
  ErrorNote,
  Icon,
  Mark,
  Rows,
  Tool,
  useConsole,
  AuditBoundary,
  useRead,
} from "./common.tsx";

const labels: Record<string, string> = {
  OK: "桌面可用 · 权限另计",
  ERR_BUSY: "桌面忙碌",
  ERR_DESKTOP_LOCKED: "锁屏",
  ERR_HEADLESS_DISPLAY: "无桌面",
  ERR_OS_PERMISSION_REQUIRED: "未授予系统权限",
  ERR_NODE_UNREACHABLE: "离线",
  ERR_SESSION_UNAVAILABLE: "待检测",
  ERR_TARGET_DENIED: "未授权",
  ERR_REMOTE_PAUSED: "已暂停",
};
function device(n: Machine) {
  const os = systemName(n.os);
  return os.includes("Linux")
    ? "server"
    : os.includes("macOS")
      ? "laptop"
      : "nodes";
}
function State({ code }: { code: string }) {
  return code === "OK" ? (
    <span className="chip ok">桌面可用 · 权限另计</span>
  ) : (
    <span className="chip warn">
      {labels[code] ?? "受限"}　<code>{code}</code>
    </span>
  );
}
export function Nodes({
  items,
  error,
  pick,
  inbound,
}: {
  inbound: () => void;
  items?: Machine[];
  error?: string;
  pick: string;
}) {
  const { locked, busy, submit, revision } = useConsole();
  const [query, setQuery] = useState("");
  const [selected, select] = useState(pick);
  const composing = useRef(false);
  const matches = (q: string) =>
    items?.filter((n) =>
      [n.name, n.os, systemName(n.os), n.endpoint].some((s) =>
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
  function addPeer() {
    void submit({ op: "requestPair", args: {} });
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
            <kbd>/</kbd>
          </label>
          <Tool
            id="plus"
            title="粘贴邀请"
            disabled={locked || busy}
            onClick={addPeer}
          />
        </div>
        {items && items.length > 0 && (
          <div className="flex">
            <button
              onClick={inbound}
              disabled={busy || !!items?.some((n) => n.temporary)}
            >
              分享本机
            </button>
            <button
              className="primary"
              disabled={busy || locked}
              onClick={addPeer}
            >
              连接主机
            </button>
          </div>
        )}
        <div className="caption">已配对　/　仅出站（{found.length}）</div>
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
            <span className="tile">
              <Icon id={device(n)} />
            </span>
            <span className="grow">
              <span className="flex">
                <strong className="grow">{n.name}</strong>
                <span
                  className={
                    "flex latency " +
                    (!n.allowed ? "warn" : n.latency !== null ? "ok" : "meta")
                  }
                >
                  <span className="dot" />
                  {!n.allowed
                    ? "待放行"
                    : n.latency !== null
                      ? n.latency + " ms"
                      : (labels[n.state] ?? "未知")}
                </span>
              </span>
              <small className="mono">{n.endpoint}</small>
            </span>
          </button>
        ))}
        {error ? (
          <ErrorNote message={error} />
        ) : (
          !current && (
            <p className="empty">
              {items ? (items.length ? "无匹配节点" : "尚未配对") : "正在读取"}
            </p>
          )
        )}
      </div>
      {!error && items?.length === 0 && (
        <section className="first-run">
          <Mark />
          <h2>连接第一台设备</h2>
          <p className="meta">粘贴一次性邀请，核对双方指纹。</p>
          <div className="flex">
            <button
              className="primary"
              disabled={locked || busy}
              onClick={addPeer}
            >
              <Icon id="plus" />
              连接主机
            </button>
            <button onClick={inbound}>
              <Icon id="inbound" />
              分享本机
            </button>
          </div>
        </section>
      )}
      {current && <Detail key={current.name + ":" + revision} node={current} />}
    </div>
  );
}
function Detail({ node: n }: { node: Machine }) {
  const { self, client, locked, busy, open, sample, submit } = useConsole();
  const [tab, setTab] = useState(0);
  const [checking, setChecking] = useState(false);
  const mounted = useRef<HTMLDivElement>(null);
  const canRead = n.allowed && !locked && n.state !== "ERR_TARGET_DENIED";
  const args = { target: n.name };
  const [probe, nextProbe] = useState(0);
  const retries = useRef(0);
  const status = useRead(
    async () => (canRead ? client.call("readStatus", args) : null),
    String(canRead) + ":" + probe,
  );
  // Schedule only after settlement. A slow status must never overlap its
  // own poll, and an old target must not schedule work for a new grant.
  useEffect(() => {
    if (!canRead || (!status.data && !status.error)) return;
    const busy = (status.error ?? status.data?.state) === "ERR_BUSY";
    if (!busy) retries.current = 0;
    const fast = busy && retries.current < 3;
    if (!fast && !n.temporary) return;
    const timer = window.setTimeout(
      () => {
        if (fast) retries.current++;
        nextProbe((i) => i + 1);
      },
      fast ? 700 * 2 ** retries.current : 15000,
    );
    return () => window.clearTimeout(timer);
  }, [canRead, n.temporary, status.data, status.error]);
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
      "ERR_NODE_UNREACHABLE",
    ].includes(state);
  const live = enabled && !status.error && !!status.data;
  const history = status.data?.history;
  const latest = live ? (history?.at(-1) ?? null) : null;
  useEffect(() => {
    sample(n.name, latest);
  }, [sample, n.name, latest]);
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
      <section className="card">
        <div className="title">
          <div className="device">
            <Icon id={device(n)} />
          </div>
          <div className="grow">
            <h2>{n.name}</h2>
            <small>
              {live && <span className="ok">已连接 · </span>}
              {live && status.data?.os
                ? systemName(status.data.os)
                : n.os === "未知"
                  ? "系统待识别"
                  : systemName(n.os)}{" "}
              · <code>{n.subject}</code>
            </small>
          </div>
          <button
            className="primary"
            disabled={!enabled || checking}
            onClick={doctor}
          >
            <Icon id="check" />
            {checking ? "体检中" : "体检"}
          </button>
          {n.temporary ? (
            <button
              disabled={busy || locked}
              onClick={() =>
                void submit({ op: "requestCancelConnect", args: {} })
              }
            >
              断开连接
            </button>
          ) : (
            self?.indicator !== undefined && (
              <button
                className="flat"
                disabled={busy || locked}
                onClick={() =>
                  open({
                    title: n.allowed ? "取消出站放行" : "放行出站目标",
                    body: n.name + " · 仅改变本机出站策略，不授予入站权限。",
                    request: {
                      op: "requestRoute",
                      args: { ...args, enabled: !n.allowed },
                    },
                  })
                }
              >
                {n.allowed ? "取消放行" : "放行"}
              </button>
            )
          )}
          {!n.temporary && (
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
          )}
        </div>
        <div className={"topology " + (live ? "accent" : "warn")}>
          <span className="flex mono">
            <span className={"dot " + (locked ? "warn" : "ok")} />
            {self?.name ?? "本机"}
          </span>
          <span className="route">
            <span className={"chip " + (live ? "accent" : "warn")}>
              {live ? "已连接 · 仅出站" : "出站受限"}
            </span>
          </span>
          <span className="flex mono">
            <span className={"dot " + (live ? "ok" : "warn")} />
            {n.name}
          </span>
        </div>
      </section>
      <div className="tabs">
        {["连接详情", "命令与接入", "近期事件"].map((s, i) => (
          <button
            key={s}
            disabled={i === 1 && !enabled}
            aria-pressed={(tab === 1 && !enabled ? 0 : tab) === i}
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
        <section className="card">
          <h3>近期出站事件</h3>
          <AuditBoundary>
            <Events node={n} />
          </AuditBoundary>
        </section>
      ) : tab === 1 && enabled ? (
        <Commands node={n} />
      ) : (
        <>
          <Rows
            rows={[
              [
                "私网端点",
                <code>
                  {n.endpoint}
                  {live &&
                    status.data?.path &&
                    " · " +
                      (
                        {
                          udp: "UDP 直连",
                          relay: "中继",
                          unknown: "路径未知",
                        } as const
                      )[status.data.path]}
                </code>,
              ],
              [
                "连通状态",
                live ? (
                  <>
                    <span className="dot ok" /> <strong>在线</strong>　
                    {latest === null ? "" : latest + " ms"}
                  </>
                ) : locked ? (
                  "已阻止"
                ) : state === "OK" ? (
                  "待确认"
                ) : (
                  (labels[state] ?? "未知")
                ),
              ],
              ["桌面能力", <State code={state} />],
              [
                "远端授予作用域",
                n.scopes && n.allowed ? (
                  n.scopes.length === 1 && n.scopes[0] === "readonly" ? (
                    "只读"
                  ) : (
                    <Chips items={n.scopes} />
                  )
                ) : (
                  "未确认"
                ),
              ],
            ]}
          />
          {enabled && history?.length ? (
            <div className="card">
              <h3 className="flex">
                状态调用耗时{" "}
                <span className="right meta">
                  最近 {history.length} 次 · ms
                </span>
              </h3>
              <svg
                className="chart"
                viewBox={"0 0 " + history.length * 20 + " 44"}
                preserveAspectRatio="none"
                role="img"
                aria-label="状态调用耗时"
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
              <div className="stats mono meta">
                <span>最新 {history.at(-1)} ms</span>
                <span>最小 {Math.min(...history)} ms</span>
                <span>
                  均值{" "}
                  {Math.round(
                    history.reduce((sum, t) => sum + t, 0) / history.length,
                  )}{" "}
                  ms
                </span>
                <span>峰值 {Math.max(...history)} ms</span>
              </div>
            </div>
          ) : null}
          {enabled && (
            <div className="card">
              <h3 className="flex">
                快速探活命令
                <small className="right">只读预览 · 不自动执行</small>
              </h3>
              <pre>octact status --target {n.name} --json</pre>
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
    <>
      <div className="flex">
        <small>仅选中文本 · 不自动执行</small>
        <button
          className="right"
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
      <div className="stack" ref={ref}>
        <section className="card">
          <h3>CLI 命令</h3>
          <pre>
            {["status", "doctor"]
              .map((c) => "octact " + c + " --target " + node.name + " --json")
              .join("\n")}
          </pre>
        </section>
        <section className="card">
          <h3>MCP · stdio 配置</h3>
          <pre>
            {JSON.stringify(
              { mcpServers: { octact: { command: "octact", args: ["mcp"] } } },
              null,
              2,
            )}
          </pre>
          <h3>Agent 工具调用示例</h3>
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
        </section>
      </div>
    </>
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
        <code className={"right chip " + (e.result === "OK" ? "ok" : "bad")}>
          {e.result}
        </code>
        <small>{e.duration} ms</small>
      </div>
    ))
  ) : (
    <p className="empty">{data ? "暂无事件" : "正在读取"}</p>
  );
}
