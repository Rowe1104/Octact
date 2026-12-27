import { useEffect, useState, type ReactNode } from "react";
import { Device, Illustration } from "./art.tsx";
import {
  Icon,
  Rows,
  useRead,
  useConsole,
  AuditBoundary,
  ErrorNote,
} from "./common.tsx";
import { period } from "./bridge/audit.ts";
import {
  errorText,
  type Result,
  type Machine,
  type AuditEntry,
} from "./bridge/schema.ts";
import { systemName } from "./system.ts";
import { usePrompt } from "./prompt.tsx";

type Identity = Result<"readIdentity">;
type Session = Extract<NonNullable<Identity["session"]>, { peer: string }>;
type Mode = "lan" | "cross";

function RecentRecords({ items }: { items?: Machine[] }) {
  const { client, revision, self, open } = useConsole();
  const records = useRead(
    async () => {
      const range = period();
      const pages = await Promise.all(
        (["inbound", "outbound"] as const).map((direction) =>
          client.call("readAudit", {
            ...range,
            direction,
            method: "node.status",
            result: "OK",
          }),
        ),
      );
      const rows: AuditEntry[] = [];
      for (const page of pages) {
        if (!("items" in page)) throw Error("ERR_INVALID_REQUEST");
        for (const row of page.items) {
          if (
            row.direction !== "local" &&
            row.result === "OK" &&
            row.method === "node.status" &&
            !rows.some(
              (r) => r.direction === row.direction && r.subject === row.subject,
            )
          )
            rows.push(row);
        }
      }
      return rows
        .sort((a, b) => b.utc.localeCompare(a.utc) || b.seq - a.seq)
        .slice(0, 2);
    },
    [
      revision,
      self?.network,
      self?.session && "peer" in self.session && self.session.connected,
    ].join(":"),
  );
  if (records.error)
    return <ErrorNote message={"记录读取失败 · " + records.error} />;
  return records.data?.length ? (
    records.data.map((r) => {
      const inbound = r.direction === "inbound";
      const name =
        (!inbound && items?.find((n) => n.subject === r.subject)?.name) ||
        r.subject;
      const direction = inbound ? "对方访问本机" : "我连接的主机";
      const date = new Date(r.utc);
      return (
        <button
          className="hrow"
          key={r.seq}
          onClick={() =>
            open({
              title: "连接记录",
              body: (
                <Rows
                  rows={[
                    ["方向", direction],
                    ["审计主体", r.subject],
                    ["时间", r.utc],
                    ["方法", r.method],
                    ["结果", r.result],
                    ["状态调用耗时", r.duration + " ms"],
                  ]}
                />
              ),
            })
          }
        >
          <Device local={inbound} />
          <span className="grow">
            <span className="histName">{name}</span>
            <span className="smallLine">{direction}</span>
          </span>
          <span className="histPath">状态读取成功</span>
          <time className="histTime" dateTime={r.utc}>
            {date.toLocaleString("zh-CN", {
              month: "numeric",
              day: "numeric",
              hour: "2-digit",
              minute: "2-digit",
            })}
          </time>
          <Icon id="right" />
        </button>
      );
    })
  ) : (
    <div className="empty">
      <Icon id="audit" />
      <h3>{records.data ? "暂无连接记录" : "正在读取记录"}</h3>
      <p>
        {records.data && "完成首次连接后，可在这里查看近 7 天的状态访问记录。"}
      </p>
    </div>
  );
}

function Recent({ items, audit }: { items?: Machine[]; audit: () => void }) {
  return (
    <>
      <div className="spread secTitle">
        <h2>最近连接</h2>
        <button className="minor" onClick={audit}>
          全部记录 <Icon id="right" />
        </button>
      </div>
      <section className="panel" aria-label="最近连接">
        <AuditBoundary>
          <RecentRecords items={items} />
        </AuditBoundary>
      </section>
    </>
  );
}

function Doctor({ target }: { target: string }) {
  const { client } = useConsole();
  const { data, error } = useRead(
    () => client.call("runDoctor", { target }),
    target,
  );
  return data ? (
    <Rows
      rows={[
        ["主机", target],
        ["端点探测", data.tcp === "skipped" ? "未指定端点" : data.tcp],
        ["磁盘可用", data.freeGiB + " GiB"],
        ["桌面环境", data.state === "OK" ? "可用 · 未授予远控" : data.state],
      ]}
    />
  ) : (
    <p role="status">{error ?? "正在体检"}</p>
  );
}
function SessionView({
  session,
  identity,
  node,
  details,
  end,
}: {
  session: Session;
  identity: Identity;
  node?: Machine;
  details: () => void;
  end: () => void;
}) {
  const { client, open, busy, locked, refresh } = useConsole();
  const inbound = identity.network !== "paired";
  const canRead =
    !inbound &&
    !locked &&
    node?.temporary &&
    node.allowed &&
    node.scopes?.length === 1 &&
    node.scopes[0] === "readonly";
  const [status, set] = useState<Result<"readStatus">>();
  const [error, fail] = useState("");
  useEffect(() => {
    if (!canRead) return;
    let live = true,
      timer: number;
    async function inspect() {
      try {
        const result = await client.call("readStatus", {
          target: session.peer,
        });
        if (!live) return;
        set(result);
        fail("");
      } catch (e) {
        if (!live) return;
        set(undefined);
        fail(errorText(e));
      }
      timer = window.setTimeout(inspect, 5000);
    }
    void inspect();
    return () => {
      live = false;
      clearTimeout(timer);
    };
  }, [canRead, session.peer]);
  const connected = session.connected && (inbound || (!!status && canRead));
  const path = inbound ? session.path : status?.path;
  const route = !connected
    ? "路径待确认"
    : session.mode === "lan"
      ? "局域网直连"
      : path === "udp"
        ? "跨网 · UDP 直连"
        : path === "relay"
          ? "EasyTier 中继"
          : "路径未知";
  const ms = connected ? status?.history.at(-1) : undefined;
  const host = (local: boolean) => (
    <div className="endpoint">
      <Device local={local} />
      <b>{local ? identity.name : session.peer}</b>
      <p className="dim">
        {local
          ? "本机 · " + systemName(identity.os)
          : inbound
            ? "访问方"
            : "远端" + (status?.os ? " · " + systemName(status.os) : "")}
      </p>
    </div>
  );
  return (
    <section className={"panel sessionPane " + (inbound ? "in" : "out")}>
      <div className="spread sessionHead">
        <h2 className="row">
          <i
            className={"led " + (inbound ? "red" : connected ? "" : "amber")}
          />
          {inbound
            ? "正在分享本机"
            : connected
              ? "已连接主机"
              : error
                ? "状态读取失败"
                : "正在确认连接"}
        </h2>
        <span className={"tag " + (inbound ? "down" : "up")}>
          <Icon id="lock" />
          本轮只读
        </span>
      </div>
      <div className="direction">
        {host(!inbound)}
        <div className="track">
          <div className="routeBadge">
            <Icon id={session.mode === "lan" ? "wifi" : "globe"} />
            {route}
          </div>
          <div className="trackLine" />
          <div className="dim">单向访问</div>
        </div>
        {host(inbound)}
      </div>
      <div className="sessionFoot">
        <span>
          {inbound
            ? connected
              ? "对方仅可只读访问"
              : "已批准 · 等待认证会话"
            : error ||
              (!canRead
                ? "等待核实出站授权"
                : ms != null
                  ? "状态调用耗时 " + ms + " ms · 非网络时延"
                  : "正在读取主机状态")}
        </span>
        <div className="row">
          <button className="btn soft" onClick={details}>
            {inbound ? "授权详情" : "连接详情"}
          </button>
          {!inbound &&
            (connected ? (
              <button
                className="btn blueBtn"
                disabled={busy}
                onClick={() =>
                  open({
                    title: "只读体检",
                    body: <Doctor target={session.peer} />,
                  })
                }
              >
                <Icon id="activity" />
                体检
              </button>
            ) : (
              <button className="btn soft" onClick={refresh}>
                回查状态
              </button>
            ))}
          <button
            className={"btn " + (inbound ? "danger" : "outlineRed")}
            disabled={busy}
            onClick={end}
          >
            <Icon id="power" />
            {inbound ? "结束分享" : "断开"}
          </button>
        </div>
      </div>
    </section>
  );
}

function Pane({
  share = false,
  children,
}: {
  share?: boolean;
  children: ReactNode;
}) {
  return (
    <section className={"pane " + (share ? "share" : "connect")}>
      <div className="paneHero">
        <div>
          <h2>{share ? "分享本机" : "连接主机"}</h2>
          <p>{share ? "邀请对方访问这台电脑" : "访问另一台电脑"}</p>
        </div>
        <Illustration share={share} />
      </div>
      <div className="paneBody">{children}</div>
    </section>
  );
}
function countdown(end: string) {
  const s = Math.max(0, Math.ceil((Date.parse(end) - Date.now()) / 1000));
  return [Math.floor(s / 60), s % 60]
    .map((i) => String(i).padStart(2, "0"))
    .join(":");
}
export function Home({
  identity,
  items,
  audit,
  manage,
  details,
  cancel,
  progress,
  mode,
  choose,
  message,
  operation,
}: {
  identity: Identity;
  items?: Machine[];
  audit: () => void;
  manage: () => void;
  details: (name: string) => void;
  cancel: () => void;
  progress: string;
  mode: Mode;
  choose: (mode: Mode) => void;
  message: string;
  operation?: string;
}) {
  const { client, busy, submit, open, locked, revision } = useConsole();
  const { network, session, application: pending, paused, maximum } = identity;
  const sharing = network === "lan" || network === "cross";
  const paired = network === "paired";
  const expires =
    pending?.expires_at ??
    (session && "expires_at" in session ? session.expires_at : "");
  const [, tick] = useState(0);
  useEffect(() => {
    if (!expires) return;
    const t = setInterval(() => tick((i) => i + 1), 1000);
    return () => clearInterval(t);
  }, [expires]);
  useEffect(() => {
    if (!pending || locked) return;
    const frame = requestAnimationFrame(
      () =>
        void client
          .call("applicationShown", { id: pending.id })
          .catch(() => {}),
    );
    return () => cancelAnimationFrame(frame);
  }, [pending?.id, client, locked]);
  const active = !locked && session && "peer" in session ? session : null;
  const connect = () =>
    void submit({ op: "requestPair", args: { temporary: true } });
  const end = () =>
    void submit({ op: "requestServe", args: { enabled: false } });
  const disabled =
    locked || busy || sharing || paired || !!pending || !!progress;
  const reason =
    identity.restricted || identity.indicator === false
      ? "ERR_UNAVAILABLE · 无独立受控指示器"
      : identity.valid === false
        ? "策略无效"
        : identity.audit === false
          ? "审计不可用"
          : !maximum?.includes("readonly")
            ? "未确认只读权限"
            : "";
  const waiting = operation === "requestInvite" ? "" : progress;
  const progressHint =
    network === "offering"
      ? "请在原生窗口确认身份"
      : network === "joining"
        ? "连接建立后将申请只读访问"
        : "对方批准后仅本轮只读";
  const failed = message.startsWith("ERR_");
  const invite = () => void submit({ op: "requestInvite", args: { mode } });
  const hint = (s: string) => (
    <div className="hint">
      <Icon id="shield" />
      {s}
    </div>
  );
  const expired = expires && countdown(expires) === "00:00";
  return (
    <div className="desk">
      {failed && (
        <div role="alert" className="strip pause">
          {message}
        </div>
      )}
      {paused && (
        <div className="strip pause">已急停 · 旧邀请与临时授权已失效</div>
      )}
      {active ? (
        <SessionView
          key={revision + ":" + active.peer}
          session={active}
          identity={identity}
          node={items?.find((n) => n.name === active.peer)}
          details={() => (paired ? details(active.peer) : manage())}
          end={paired ? cancel : end}
        />
      ) : (
        <div
          className="panes"
          data-offer={!!pending || sharing || operation === "requestInvite"}
        >
          <Pane>
            <div className="spread slotline">
              <h3>一次性邀请</h3>
              <button
                className="minor"
                onClick={() =>
                  open({
                    title: "如何获取邀请",
                    body: "请对方在工作台选择分享方式，生成邀请后通过可信渠道发给你。在本机原生面板粘贴，核对双方完整指纹。跨网需双方分别同意使用公共节点。手动配对请前往我的主机。",
                  })
                }
              >
                如何获取 <Icon id="help" />
              </button>
            </div>
            {waiting ? (
              <div className="field" role="status">
                <span>{waiting}</span>
                <Icon id="clock" />
              </div>
            ) : (
              <button className="field" disabled={disabled} onClick={connect}>
                <span>
                  {paused
                    ? "连接已暂停"
                    : sharing || pending
                      ? "正在处理本机分享"
                      : operation === "requestPair"
                        ? "请在原生窗口粘贴并核对"
                        : "粘贴对方发来的邀请"}
                </span>
                <Icon id={disabled ? "lock" : "clip"} />
              </button>
            )}
            {waiting ? (
              <button
                className="btn mainBtn"
                disabled={operation === "requestCancelConnect"}
                onClick={cancel}
              >
                取消连接
              </button>
            ) : (
              <button
                className="btn mainBtn"
                disabled={disabled}
                onClick={connect}
              >
                <Icon id="link" />
                {failed && message.includes("配对")
                  ? "粘贴新邀请"
                  : "粘贴邀请并连接"}
              </button>
            )}
            {hint(
              paused
                ? "请先在本机恢复"
                : sharing || pending
                  ? "结束本次分享后可连接主机"
                  : waiting
                    ? progressHint
                    : "核对双方指纹后申请只读访问",
            )}
          </Pane>
          <Pane share>
            {paused || reason ? (
              <>
                <h3 className="slotline">
                  {paused ? "分享已暂停" : "当前环境仅支持连接主机"}
                </h3>
                <div className="compactStatus err">
                  {paused ? "本机不接受访问" : reason}
                </div>
                <button className="btn mainBtn" disabled>
                  <Icon id="lock" />
                  本机分享不可用
                </button>
                <div className="hint">
                  <button className="minor" onClick={manage}>
                    查看限制原因
                  </button>
                </div>
              </>
            ) : pending ? (
              <>
                <div className="spread slotline">
                  <h3>收到访问申请</h3>
                  <span className="tag wait">
                    {sharing ? "仅本轮只读" : pending.scopes.join(" · ")}
                  </span>
                </div>
                <div className="compactStatus">
                  <Icon id="laptop" />
                  <b className="grow">{pending.name}</b>
                  <span className="cd">{expires && countdown(expires)}</span>
                </div>
                <div className="ops">
                  <button
                    className="btn greenBtn"
                    disabled={
                      busy ||
                      locked ||
                      !identity.enabled ||
                      !!expired ||
                      !pending.scopes.every((s) => maximum?.includes(s))
                    }
                    onClick={() =>
                      void submit({
                        op: "requestApprove",
                        args: { id: pending.id },
                      })
                    }
                  >
                    <Icon id="shield" />
                    核对指纹
                  </button>
                  <button
                    className="btn outlineRed"
                    disabled={busy || locked || !!expired}
                    onClick={() =>
                      void submit({
                        op: "requestReject",
                        args: { id: pending.id },
                      })
                    }
                  >
                    拒绝
                  </button>
                </div>
                {hint(
                  expired
                    ? "ERR_PAIR_EXPIRED · 请重新签发"
                    : "请在原生窗口核对后决定是否批准",
                )}
              </>
            ) : sharing ? (
              <>
                <div className="spread slotline">
                  <h3>
                    {network === "lan" ? "局域网" : "跨网"}邀请
                    {expired ? "已过期" : "已生成"}
                  </h3>
                </div>
                <div className="compactStatus normal">
                  <Icon id="clock" />
                  <span className="grow">剩余有效时间</span>
                  <span className="cd">
                    {expires ? countdown(expires) : "待回查"}
                  </span>
                </div>
                <button
                  className="btn mainBtn"
                  disabled={busy}
                  onClick={cancel}
                >
                  取消邀请
                </button>
                {hint("复制请使用原生窗口 · 等待对方申请")}
              </>
            ) : identity.configured || identity.enabled ? (
              <>
                <h3>已开启手动入站</h3>
                <div className="compactStatus">
                  关闭手动入站后可发起临时分享
                </div>
                <button className="btn mainBtn" onClick={manage}>
                  管理入站
                </button>
                {hint("保留已有配对与授权")}
              </>
            ) : (
              <>
                <div className="spread slotline">
                  <h3>分享方式</h3>
                  <button
                    className="minor"
                    onClick={() =>
                      open({
                        title: "如何选择分享方式",
                        body: "同一私网优先使用局域网。跨网需双方在原生窗口确认使用 EasyTier 第三方公共节点和 STUN 服务，可能经中继并暴露公网地址、连接时间等元数据。连接失败不会自动切换方式。",
                      })
                    }
                  >
                    如何选择 <Icon id="help" />
                  </button>
                </div>
                <div className="switch" role="group" aria-label="选择分享方式">
                  {(["lan", "cross"] as const).map((m) => (
                    <button
                      key={m}
                      aria-pressed={mode === m}
                      disabled={disabled}
                      onClick={() => choose(m)}
                    >
                      <Icon id={m === "lan" ? "wifi" : "globe"} />
                      {m === "lan" ? "局域网" : "跨网"}
                    </button>
                  ))}
                </div>
                {progress && operation === "requestInvite" ? (
                  <button className="btn mainBtn" onClick={cancel}>
                    取消分享
                  </button>
                ) : (
                  <button
                    className="btn mainBtn"
                    disabled={disabled}
                    onClick={invite}
                  >
                    <Icon id="share" />
                    {operation === "requestInvite"
                      ? "等待原生确认"
                      : message.includes("过期")
                        ? "重新生成邀请"
                        : "生成邀请"}
                  </button>
                )}
                <div className="hint">
                  <Icon id="clock" />
                  {waiting
                    ? "取消申请后可分享本机"
                    : mode === "lan"
                      ? "邀请 5 分钟有效 · 本轮只读"
                      : "第三方公共节点 · 可能经中继"}
                </div>
              </>
            )}
          </Pane>
        </div>
      )}
      <Recent items={items} audit={audit} />
    </div>
  );
}

export function Settings({
  theme,
  light,
}: {
  theme: () => void;
  light: boolean;
}) {
  const preview = usePrompt();
  const { submit, busy, simulate, self } = useConsole();
  return (
    <section className="card">
      <h2>设置</h2>
      <div className="title">
        <span className="grow">外观 · {light ? "浅色" : "深色"}</span>
        <button onClick={theme}>{light ? "切换深色" : "切换浅色"}</button>
      </div>
      <div className="title">
        <span className="grow">AI 安装提示词</span>
        <button onClick={() => preview()}>查看提示词</button>
      </div>
      <div className="title">
        <span className="grow">
          {self?.name} · {systemName(self?.os ?? "")}
        </span>
        <button
          disabled={busy || !!simulate}
          onClick={() => void submit({ op: "requestFingerprint", args: {} })}
        >
          查看本机指纹
        </button>
      </div>
      <p>
        急停快捷键　<kbd>Alt + Shift + S</kbd>
      </p>
    </section>
  );
}
