import { createRoot } from "react-dom/client";
import { useState, useEffect, useRef, useCallback } from "react";
import { native } from "./bridge/native.ts";
import { demo } from "./bridge/demo.ts";
import {
  errorText,
  panelError,
  type Client,
  type Management,
  type Result,
} from "./bridge/schema.ts";
import {
  Icon,
  Tool,
  Mark,
  Heading,
  Rows,
  ConsoleContext,
  useRead,
  type ModalData,
} from "./common.tsx";
import { Modal } from "./modal.tsx";
import { Nodes } from "./nodes.tsx";
import { systemName } from "./system.ts";
import { Inbound, Policy } from "./management.tsx";
import { Audit } from "./audit.tsx";
import "./styles.css";

function WindowButtons() {
  if (
    !["windows", "linux"].includes(document.documentElement.dataset.shell ?? "")
  )
    return null;
  return (
    <div className="caption-buttons" role="group" aria-label="窗口控制">
      <button data-window="minimize" title="最小化" aria-label="最小化">
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path d="M2 8h12" />
        </svg>
      </button>
      <button data-window="maximize" title="最大化" aria-label="最大化">
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path d="M2.5 2.5h11v11h-11z" />
        </svg>
      </button>
      <button data-window="restore" title="还原" aria-label="还原">
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path d="M2.5 5.5h8v8h-8zM5.5 5V2.5h8v8H11" />
        </svg>
      </button>
      <button data-window="close" title="关闭窗口" aria-label="关闭窗口">
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path d="m3 3 10 10M13 3 3 13" />
        </svg>
      </button>
    </div>
  );
}

const pages = {
  nodes: "远端节点",
  inbound: "入站授权",
  policy: "安全策略",
  audit: "审计日志",
  updates: "本机更新",
};
type Page = keyof typeof pages;
function App({
  client,
  preview,
}: {
  client: Client;
  preview?: ReturnType<typeof demo>;
}) {
  const [page, setPage] = useState<Page>("nodes");
  const [light, setLight] = useState(false);
  const [revision, bump] = useState(0);
  const [self, setSelf] = useState<Result<"readIdentity"> | null>(null);
  const [modal, open] = useState<ModalData | null>(null);
  const [busy, setBusy] = useState(false);
  const [stop, setStop] = useState<"pending" | "unknown" | "confirmed" | null>(
    null,
  );
  const [message, notify] = useState("");
  const [pick, setPick] = useState("");
  const [visit, setVisit] = useState(0);
  const epoch = useRef(0);
  const main = useRef<HTMLElement>(null);
  const sequence = useRef(0);
  const [confirmed, setConfirmed] = useState(-1);
  const refresh = useCallback(() => {
    bump(++sequence.current);
  }, []);
  const reading = confirmed !== revision;
  const locked =
    !!stop ||
    !self ||
    self.paused ||
    reading ||
    self.valid === false ||
    self.audit === false;
  const [lost, setLost] = useState("");
  const disconnected = useRef(false);
  const previousNetwork = useRef("");
  const [measurement, setMeasurement] = useState<{
    revision: number;
    target: string;
    ms: number | null;
  }>();
  const sample = useCallback(
    (target: string, ms: number | null) =>
      setMeasurement({ revision, target, ms }),
    [revision],
  );
  const snapshot = useRead(
    () => client.call("listNodes", {}),
    String(revision),
  );
  // Connection setup time is never an RPC measurement. Only the latest
  // successful read in this revision is eligible for the native lists.
  const nodes = {
    error: snapshot.error,
    data:
      self && !lost
        ? snapshot.data?.map((n) =>
            preview
              ? n
              : {
                  ...n,
                  latency:
                    !locked &&
                    measurement?.revision === revision &&
                    measurement.target === n.name
                      ? measurement.ms
                      : null,
                },
          )
        : undefined,
  };
  // Native shells expose a fixed, non-sensitive accessibility title only
  // after both authenticated reads reached the rendered document.
  useEffect(() => {
    if (preview) return;
    document.title = lost
      ? "Octact · 服务不可用"
      : !self || !snapshot.data
        ? "Octact · 正在读取"
        : self.paused
          ? "Octact · 已急停"
          : self.restricted
            ? "Octact · 仅出站"
            : "Octact · 工作台就绪";
  }, [preview, lost, self, snapshot.data]);
  useEffect(() => {
    let live = true;
    let timer: number;
    let initial = true;
    async function inspect() {
      const current = epoch.current;
      let awaiting = false;
      try {
        const next = await client.call("readIdentity", {});
        if (
          live &&
          current === epoch.current &&
          revision === sequence.current
        ) {
          if (disconnected.current) {
            disconnected.current = false;
            if (!initial) refresh();
          }
          setLost("");
          setConfirmed(revision);
          if (
            ["paired", "lan", "cross"].includes(previousNetwork.current) &&
            !next.network
          ) {
            notify(
              previousNetwork.current === "paired"
                ? "已断开 · 可粘贴新邀请"
                : "分享已结束 · 可以重新生成邀请",
            );
            if (!initial) refresh();
          }
          initial = false;
          previousNetwork.current = next.network ?? "";
          awaiting =
            next.network === "cross" &&
            !next.pending &&
            next.enabled &&
            !next.paused;
          setSelf(next);
          notify((s) => (s.endsWith("安全状态未知") ? "" : s));
          if (next.paused) {
            setStop("confirmed");
          } else setStop((s) => (s === "confirmed" ? null : s));
        }
      } catch (e) {
        if (
          live &&
          current === epoch.current &&
          revision === sequence.current
        ) {
          initial = false;
          disconnected.current = true;
          setLost(errorText(e));
          setMeasurement(undefined);
          open(null);
          setSelf(null);
          notify(errorText(e) + " · 安全状态未知");
        }
      }
      if (live && !preview) {
        let delay = 2000;
        if (awaiting) {
          try {
            await client.call("waitApplication", {});
            delay = 0;
          } catch {
            /* Keep the ordinary polling fallback on bridge failure. */
          }
        }
        if (live) timer = window.setTimeout(inspect, delay);
      }
    }
    void inspect();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [revision, client, preview]);
  const pause = useCallback(async () => {
    if (stop === "pending" || (stop === "confirmed" && self)) return;
    ++epoch.current;
    open(null);
    setStop("pending");
    setBusy(false);
    notify("正在急停 · 等待回执");
    try {
      await client.call("pause", {});
      setStop("confirmed");
      setSelf((s) => s && { ...s, active: null, paused: true });
      notify("已急停 · 旧会话已切断");
    } catch (e) {
      setStop("unknown");
      notify(errorText(e) + " · 急停未确认，请使用原生急停并回查");
    }
    refresh();
  }, [client, refresh, stop, self]);
  useEffect(() => {
    function key(e: KeyboardEvent) {
      if (e.isComposing || e.keyCode === 229 || e.repeat) return;
      if (e.altKey && e.shiftKey && e.code === "KeyS") {
        e.preventDefault();
        void pause();
      }
      if (
        !modal &&
        e.key === "/" &&
        !e.ctrlKey &&
        !e.altKey &&
        !e.metaKey &&
        !(
          e.target instanceof Element &&
          e.target.closest("input,select,textarea,[contenteditable]")
        )
      ) {
        const search = document.getElementById("search");
        if (search) {
          e.preventDefault();
          search.focus();
        }
      }
    }
    document.addEventListener("keydown", key);
    return () => document.removeEventListener("keydown", key);
  }, [modal, pause]);
  async function submit(request: Management) {
    if (busy) return;
    const current = ++epoch.current;
    if (
      locked &&
      ((request.op === "requestServe" && request.args.enabled) ||
        [
          "requestPair",
          "requestInvite",
          "requestApprove",
          "requestGrant",
        ].includes(request.op))
    ) {
      open(null);
      notify("ERR_REMOTE_PAUSED · 已阻止申请");
      return;
    }
    open(null);
    setBusy(true);
    notify(preview ? "模拟申请中" : "等待原生确认");
    try {
      const reply = await client.call(request.op, request.args);
      if (current !== epoch.current) return;
      if (reply.panel === "closed" && request.op === "requestResume") {
        const snapshot = await client.call("readIdentity", {});
        if (current !== epoch.current) return;
        if (snapshot.paused) throw Error("ERR_REMOTE_PAUSED");
        setSelf(snapshot);
        setStop(null);
      }
      if (reply.panel === "cancelled") notify("已取消");
      else if (preview) notify("模拟确认完成 · 仅本页有效");
      else if (
        request.op === "requestPair" &&
        "target" in reply &&
        reply.target
      ) {
        navigate("nodes", reply.target);
        notify("");
      } else {
        const feedback: Partial<Record<Management["op"], string>> = {
          requestInvite: "等待对端粘贴邀请 · 请核对双方指纹",
          requestApprove: "已批准本轮访问",
          requestReject: "已拒绝 · 可以重新生成邀请",
          requestRevoke: "授权已撤销",
          requestCancelConnect: "已断开 · 可粘贴新邀请",
          requestForget: "已忘记设备",
          requestServe:
            request.op === "requestServe" && request.args.enabled
              ? "已开启入站"
              : "入站已关闭",
        };
        notify(feedback[request.op] ?? "");
      }
    } catch (e) {
      if (current !== epoch.current) return;
      notify(panelError(e, request.op));
    } finally {
      if (current === epoch.current) {
        setBusy(false);
        refresh();
      }
    }
  }
  function navigate(p: Page, name = "") {
    if (p === "inbound" && page !== "inbound") refresh();
    setPage(p);
    setPick(name);
    setVisit((i) => i + 1);
    main.current?.scrollTo(0, 0);
  }
  const network = self?.network;
  const progress =
    network === "joining"
      ? "组网中"
      : network === "approval"
        ? "配对中 · 等待验证结果"
        : network === "offering"
          ? "请核对主机指纹"
          : "";
  async function cancelNetwork() {
    const current = ++epoch.current;
    try {
      await client.call("requestCancelConnect", {});
      if (current === epoch.current) notify("已取消 · 可重新连接");
    } catch (e) {
      if (current === epoch.current) notify(panelError(e));
    } finally {
      if (current === epoch.current) {
        setBusy(false);
        refresh();
      }
    }
  }
  const active = self?.active;
  const stopped = !!self && (stop === "confirmed" || self.paused);
  const status =
    stop === "pending"
      ? "急停中"
      : stop === "unknown"
        ? "急停未确认"
        : stopped
          ? "已急停"
          : !self
            ? "状态未知"
            : active
              ? "受控中 · " + active.source + " / " + active.action
              : self.restricted
                ? "仅出站 · 入站不可用"
                : self.indicator === false
                  ? "入站不可用"
                  : self.enabled
                    ? "入站已开启"
                    : "入站关闭";
  const controlled = !!active && !stopped;
  const tone = locked
    ? "warn"
    : controlled
      ? "bad"
      : self.enabled && self.indicator !== false
        ? "ok"
        : "meta";
  const safety = (inside = false) => (
    <>
      <span role="status" className={"safety flex " + tone}>
        <span
          className={
            "dot " +
            (active && !stopped
              ? "pulse"
              : self?.enabled && self.indicator !== false && !locked
                ? "ok"
                : "")
          }
        />
        {status}
      </span>
      {stopped ? (
        (!inside || modal?.tray) && (
          <button
            className="primary"
            disabled={!self || busy || self.restricted}
            onClick={() =>
              open({
                title: "本机恢复",
                body: (
                  <>
                    <p>当前已急停。请核对策略、审计和残留任务。</p>
                    <p className="note warn">
                      恢复后
                      {(self?.configured ?? self?.enabled)
                        ? "需先验证急停条再开放入站"
                        : "保持入站关闭"}
                      ，不会续接旧会话、任务或邀请。
                    </p>
                  </>
                ),
                request: { op: "requestResume", args: {} },
                action: "申请恢复",
              })
            }
          >
            本机恢复
          </button>
        )
      ) : (
        <button className="stop" disabled={stop === "pending"} onClick={pause}>
          <Icon id="stop" />
          急停
        </button>
      )}
    </>
  );
  return (
    <ConsoleContext.Provider
      value={{
        client,
        self,
        revision,
        sample,
        submit,
        locked,
        busy,
        open,
        notify,
        refresh,
        simulate: preview?.simulate,
      }}
    >
      <div className="workbench" data-controlled={controlled}>
        <aside>
          <div className="brand flex">
            <span className="tile">
              <Mark />
            </span>
            <strong className="text">Octact</strong>
            <small className="right chip accent" aria-label="界面版本 2">
              v2
            </small>
          </div>
          <nav aria-label="工作台">
            {(Object.keys(pages) as Page[]).map((p) => (
              <div key={p}>
                {p === "nodes" || p === "policy" ? (
                  <div className="caption">
                    {p === "nodes" ? "连接" : "管理"}
                  </div>
                ) : null}
                <button
                  className="flat"
                  aria-label={pages[p]}
                  title={pages[p]}
                  aria-current={p === page ? "page" : undefined}
                  onClick={() => navigate(p)}
                >
                  <Icon id={p} />
                  <span className="text">{pages[p]}</span>
                  {p === "inbound" && (
                    <small className={"right chip " + tone}>
                      {stopped
                        ? "停"
                        : locked
                          ? "?"
                          : self.indicator === false
                            ? "不可用"
                            : self.enabled
                              ? "开"
                              : "关"}
                    </small>
                  )}
                  {p === "nodes" && (
                    <small className="right">{nodes.data?.length}</small>
                  )}
                </button>
              </div>
            ))}
          </nav>
          <div id="recent">
            <div className="caption">常用节点</div>
            {nodes.data?.slice(0, 3).map((n) => (
              <button
                key={n.name}
                className="link flat"
                aria-label={n.name}
                title={n.name}
                onClick={() => navigate("nodes", n.name)}
              >
                <span
                  className={"dot " + (n.latency !== null ? "ok" : "meta")}
                />
                <span className="alias">{n.name}</span>
                <code className="right">
                  {n.latency === null ? "—" : n.latency + "ms"}
                </code>
              </button>
            ))}
          </div>
          <button
            className="me flex"
            aria-label="查看本机指纹"
            title="查看本机指纹"
            disabled={!!preview || busy || !self}
            onClick={() => void submit({ op: "requestFingerprint", args: {} })}
          >
            <Icon id="nodes" />
            <span className="text">
              {self?.name ?? "未知"}
              <small>{self ? "本机 · " + systemName(self.os) : "本机"}</small>
            </span>
          </button>
        </aside>
        <header className="bar">
          <span className="meta crumb">工作台　/</span>
          <h1>{pages[page]}</h1>
          {preview && <span className="preview">离线原型 · 模拟数据</span>}
          <div className="grow" />
          {safety()}
          <div className="flex tools">
            <Tool id="refresh" title="回查状态" onClick={refresh} />
            <Tool
              id="tray"
              title="安全概览"
              pressed={!!modal?.tray}
              onClick={() =>
                open({ title: "本机安全概览", tray: true, body: null })
              }
            />
            <Tool
              id={light ? "moon" : "sun"}
              title="切换主题"
              pressed={light}
              onClick={() => {
                document.documentElement.classList.toggle("light", !light);
                setLight(!light);
              }}
            />
          </div>
          <WindowButtons />
        </header>
        <main ref={main} tabIndex={-1}>
          {lost ? (
            <section role="alert" className="first-run">
              <h2>本机服务不可用</h2>
              <p>{lost} · 正在自动重试，请检查本机服务。</p>
              <button className="primary" onClick={refresh}>
                重新连接
              </button>
            </section>
          ) : !self ? (
            <p className="empty" role="status">
              正在读取本机状态
            </p>
          ) : page === "nodes" ? (
            <Nodes
              key={visit}
              items={nodes.data}
              error={nodes.error}
              pick={pick}
              inbound={() => navigate("inbound")}
            />
          ) : (
            <div className="sheet">
              {page === "inbound" ? (
                <Inbound />
              ) : page === "policy" ? (
                <Policy />
              ) : page === "updates" ? (
                <section className="card">
                  <Heading
                    title={preview ? "Octact 便携版" : "Octact 桌面开发版"}
                  >
                    <button
                      className="primary"
                      disabled={!!preview || busy || !self || controlled}
                      onClick={() =>
                        void submit({ op: "requestUpdate", args: {} })
                      }
                    >
                      检查更新
                    </button>
                  </Heading>
                  <Rows
                    rows={[
                      ["正式版来源", "GitHub · Rowe1104/Octact"],
                      [
                        "安装方式",
                        preview
                          ? "本机确认后下载并校验"
                          : "开发版仅检查，另行解压新版",
                      ],
                      ["检查版本", <code>octact update check</code>],
                      ["便携版更新", <code>octact update apply</code>],
                    ]}
                  />
                  {preview && (
                    <p className="note warn">
                      离线原型无法更新。请在本机终端运行上方命令。
                    </p>
                  )}
                  {controlled && (
                    <p className="note warn">受控中，请先暂停远控。</p>
                  )}
                </section>
              ) : (
                <Audit />
              )}
            </div>
          )}
        </main>
        <footer>
          <span className="accent">{self?.name ?? "本机"}</span>
          <span id="feedback" role="status">
            {stopped
              ? "已急停 · 旧会话已切断"
              : lost
                ? "无法读取安全状态 · 正在重试"
                : reading
                  ? "正在读取本机权限…"
                  : self?.pending
                    ? "收到连接申请 · 请在入站授权核对指纹"
                    : page === "inbound" && self?.maximum == null
                      ? "无法确认入站权限 · 正在重试"
                      : !preview &&
                          measurement?.ms != null &&
                          measurement.revision === revision &&
                          page === "nodes" &&
                          !busy &&
                          !message
                        ? "已连接 · " + measurement.target
                        : progress
                          ? progress
                          : self?.restricted
                            ? "ERR_UNAVAILABLE · 此会话禁止入站与恢复，请在支持独立急停条的桌面重新启动"
                            : self?.valid === false
                              ? "ERR_REMOTE_PAUSED · 请检查策略"
                              : self?.audit === false
                                ? "ERR_AUDIT · 审计不可用"
                                : message ||
                                  (self?.indicator === false && !stopped
                                    ? "ERR_UNAVAILABLE · 独立提示不可用，禁止入站"
                                    : "工作台就绪")}
          </span>
          {!stopped && progress && (
            <button className="flat" onClick={() => void cancelNetwork()}>
              取消连接
            </button>
          )}
          <span className="right extra">
            {preview ? "仅本页内存" : "本机控制台"}　/　Alt + Shift + S　急停
          </span>
        </footer>
      </div>
      {modal && (
        <Modal
          key={modal.tray ? "tray" : "modal"}
          spec={
            modal.tray
              ? {
                  ...modal,
                  body: (
                    <>
                      <div className="flex">
                        <Mark tray active={controlled} paused={stopped} />
                        <div>
                          <strong>Octact · {self?.name ?? "未知"}</strong>
                          <small>
                            {locked
                              ? status
                              : self.enabled
                                ? (self.listen ?? "端点未知")
                                : "未监听"}
                          </small>
                        </div>
                      </div>
                      <h3>常用出站节点</h3>
                      {nodes.data?.slice(0, 3).map((n) => (
                        <div key={n.name} className="row">
                          <span
                            className={
                              "dot " + (n.latency !== null ? "ok" : "meta")
                            }
                          />
                          {n.name}
                          <code className="right meta">
                            {n.latency === null ? "—" : n.latency + " ms"}
                          </code>
                        </div>
                      ))}
                      {nodes.error && (
                        <small className="warn">{nodes.error}</small>
                      )}
                    </>
                  ),
                }
              : modal
          }
          safety={safety(true)}
          close={() => open(null)}
          submit={submit}
        />
      )}
    </ConsoleContext.Provider>
  );
}
const root = createRoot(document.getElementById("root")!);
try {
  const host = native(window);
  if (host) root.render(<App client={host} />);
  else if (import.meta.env.MODE === "native") throw Error("ERR_AUTH_FAILED");
  else {
    const preview = demo();
    root.render(<App client={preview} preview={preview} />);
  }
} catch (e) {
  root.render(
    <p role="alert" className="note bad">
      {errorText(e)} · 原生桥不可用，请使用原生急停。
    </p>,
  );
}
window.addEventListener("pagehide", () => root.unmount(), { once: true });
