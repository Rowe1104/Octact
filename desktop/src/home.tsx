import { useState } from "react";
import { api, Btn, Copy, Icon, Modal, useAction } from "./common.tsx";
import type { Host, Settings } from "./bridge/schema.ts";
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
          stroke="currentColor"
          strokeWidth="11"
        />
        <path
          opacity=".65"
          d="M84 64A20 20 0 1 1 64 44"
          stroke="currentColor"
          strokeWidth="9"
        />
        <g fill="#22D3EE">
          <circle cx="64" cy="64" r="6.5" />
          <circle cx="92" cy="36" r="10.5" />
        </g>
      </g>
    </svg>
  );
}
type Dialog = "add" | "reset" | Host;
type Props = {
  cfg?: Settings;
  hosts: Host[];
  online: boolean;
  probing: boolean;
  refresh: () => Promise<void>;
};
export function Home({ cfg, hosts, online, probing, refresh }: Props) {
  const [dialog, show] = useState<Dialog>(),
    [note, notify] = useState("");
  const mesh =
    !cfg || !online
      ? "—"
      : !cfg.easytier_enabled
        ? "已关闭"
        : cfg.easytier_connected
          ? "在线"
          : "重连中";
  return (
    <>
      <section className="hero">
        <Network />
        <div className="row">
          <i className={online ? "online" : ""} />
          {online ? "本机服务运行中" : cfg ? "本机服务不可用" : "正在连接本机"}
        </div>
        <h2>{cfg?.name || "—"}</h2>
        <div className="facts">
          <span>
            <Icon name="lan" />
            {cfg?.listen_addr || "—"}
          </span>
          <span>
            <Icon name="mesh" />
            EasyTier {mesh}
          </span>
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
            disabled={!online}
            className="outline"
            icon="key"
            onClick={() => show("reset")}
          >
            重置连接密钥
          </Btn>
        </div>
      </section>
      <div className="between heading">
        <h2>
          远程主机 <small>{hosts.length}</small>
        </h2>
        <div className="row">
          <Btn
            title="刷新探测"
            icon="refresh"
            className={probing ? "spin" : ""}
            disabled={probing}
            onClick={refresh}
          />
          <Btn icon="plus" className="primary" onClick={() => show("add")}>
            添加主机
          </Btn>
        </div>
      </div>
      {note && (
        <div role="status" className="between">
          {note}
          <Btn title="关闭提示" icon="close" onClick={() => notify("")} />
        </div>
      )}
      <div className="cards">
        {hosts.map((h) => (
          <HostCard
            key={h.node_id + String(probing)}
            h={h}
            remove={() => show(h)}
          />
        ))}
      </div>
      {!hosts.length && (
        <div className="empty">
          {probing ? "正在探测主机…" : "暂无远程主机"}
        </div>
      )}
      {dialog && (
        <HostDialog
          dialog={dialog}
          close={() => show(undefined)}
          done={(msg) => {
            notify(msg);
            show(undefined);
            void refresh();
          }}
        />
      )}
    </>
  );
}
function HostCard({ h, remove }: { h: Host; remove: () => void }) {
  const { busy, run, error } = useAction();
  const [result, set] = useState<{
    ms: number;
    os: string;
    arch: string;
  } | null>();
  const online = result === undefined ? h.online : !!result;
  const os = result?.os || h.os,
    arch = result?.arch || h.arch;
  return (
    <section className="panel host">
      <div className="row">
        <div className={"tile " + os}>
          <Icon
            name={
              os === "linux" ? "linux" : os === "windows" ? "windows" : "hosts"
            }
            size={21}
          />
        </div>
        <div>
          <h3>{h.alias}</h3>
          <small>
            {os ? (os === "windows" ? "Windows" : "Linux") : "系统未知"}{" "}
            {arch && " · " + arch}
          </small>
        </div>
        <Btn
          icon="trash"
          title={"删除 " + h.alias}
          className="delete"
          onClick={remove}
        />
      </div>
      <div className="row stats">
        <i className={online ? "online" : ""} />
        {online ? "在线" : "离线"}
        {h.connection && (
          <small className="tag">
            {h.connection === "lan" ? "LAN" : "EasyTier"}
          </small>
        )}
        <small>{online ? (result?.ms ?? h.latency_ms) + " ms" : "—"}</small>
        <Btn
          title={"测试连通 " + h.alias}
          icon="ping"
          disabled={busy}
          className={busy ? "spin" : ""}
          onClick={() =>
            run(async () => {
              const start = performance.now();
              try {
                const info = await api("host_status", { host: h.node_id });
                set({
                  ms: Math.round(performance.now() - start),
                  os: info.os,
                  arch: info.arch,
                });
              } catch (e) {
                set(null);
                throw e;
              }
            })
          }
        />
      </div>
      {error}
    </section>
  );
}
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
  const { busy, error, run } = useAction();
  const add = dialog === "add",
    reset = dialog === "reset";
  return (
    <Modal
      title={add ? "添加主机" : reset ? "重置连接密钥" : "删除主机"}
      close={() => {
        if (!busy) close();
      }}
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
                  onClick={() => switchTo(!!i)}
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
                    type="password"
                    autoComplete="new-password"
                    name="token"
                  />
                </label>
              </>
            ) : (
              <label>
                连接码
                <textarea
                  required
                  rows={4}
                  maxLength={4096}
                  name="code"
                  placeholder="octact://connect?…"
                />
              </label>
            )}
            <label>
              主机别名 {!manual && <small>可选</small>}
              <input name="alias" required={manual} />
            </label>
          </>
        ) : (
          <p>
            {reset
              ? "现有连接将断开，旧连接码和密钥将失效。"
              : "从主机列表中移除 " + dialog.alias + "？"}
          </p>
        )}
        {error}
        <div className="actions">
          <button type="button" disabled={busy} onClick={close}>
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
