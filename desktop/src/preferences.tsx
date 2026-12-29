import { useEffect, useRef, useState } from "react";
import { api, Btn, Copy, describe, Icon, useAction } from "./common.tsx";
import type { Settings } from "./bridge/schema.ts";
import { address, label, relays } from "./validation.ts";

type Draft = {
  close: Settings["close_behavior"];
  name: string;
  listen: string;
  mesh: boolean;
  network: string;
  secret: string;
  relay: string;
};

export function SettingsPage({
  cfg,
  version,
  arch,
  section,
  changeTheme,
  changing,
  update,
}: {
  cfg: Settings;
  version?: string;
  arch?: string;
  section: "general" | "mesh";
  changeTheme: (theme: string) => void;
  changing: boolean;
  update: (patch: Record<string, unknown>) => Promise<void>;
}) {
  const [draft, edit] = useState<Partial<Draft>>({});
  const [visible, reveal] = useState(false),
    [stored, cache] = useState("");
  const [check, show] = useState<{ title: string; text: string }>();
  const { busy, run, error, clear } = useAction();
  const target = useRef<HTMLElement>(null);
  useEffect(() => {
    if (section !== "mesh") return;
    target.current?.focus({ preventScroll: true });
    target.current?.scrollIntoView({
      block: "start",
      behavior: matchMedia("(prefers-reduced-motion: reduce)").matches
        ? "instant"
        : "smooth",
    });
  }, [section]);

  const {
    close = cfg.close_behavior,
    name = cfg.name,
    listen = cfg.configured_listen,
    mesh = cfg.easytier_enabled,
    network = cfg.mesh_name,
    secret = "",
    relay = cfg.relay_peers?.join("\n") ?? "",
  } = draft;
  const { peers, error: invalid } = relays(relay);
  // Live status polls and immediate theme changes must not overwrite edits.
  const patch = {
    ...(close !== cfg.close_behavior &&
      (close === "exit" || cfg.tray_supported) && { close_behavior: close }),
    ...(name !== cfg.name && { name }),
    ...(listen !== cfg.configured_listen && { listen_addr: listen }),
    ...(mesh !== cfg.easytier_enabled && { easytier_enabled: mesh }),
    ...(mesh && network !== cfg.mesh_name && { mesh_name: network }),
    ...(mesh && secret && { mesh_secret: secret }),
    ...(mesh &&
      peers.join("\n") !== (cfg.relay_peers ?? []).join("\n") && {
        relay_peers: peers,
      }),
  };
  const dirty = Object.keys(patch).length > 0;
  const issue = !label(name)
    ? "本机别名无效"
    : !address(listen, true)
      ? "监听地址须为 IP:端口，如 0.0.0.0:7680"
      : mesh
        ? !label(network)
          ? "网络名称无效"
          : secret && !label(secret)
            ? "同网密钥无效"
            : invalid
        : "";
  async function key() {
    return secret || stored || (await api("mesh_credentials")).mesh_secret;
  }
  function reset() {
    edit({});
    reveal(false);
    cache("");
    clear();
  }
  const status = !cfg.easytier_enabled
    ? "已关闭"
    : cfg.easytier_connected
      ? "在线"
      : "重连中";
  return (
    <form
      className="prefs"
      onSubmit={(e) => {
        e.preventDefault();
        if (dirty && !issue && !changing)
          void run(async () => {
            await update(patch);
            reset();
          });
      }}
    >
      <fieldset disabled={busy || changing}>
        <section className="panel">
          <h2>
            <Icon name="settings" size={19} />
            常规与外观
          </h2>
          <div className="settings-options">
            <div className="between">
              <b>外观主题</b>
              <div className="segment" role="group" aria-label="外观主题">
                {["system", "dark", "light"].map((t, i) => (
                  <button
                    type="button"
                    key={t}
                    aria-pressed={cfg.theme === t}
                    onClick={() => {
                      if (cfg.theme !== t) changeTheme(t);
                    }}
                  >
                    {["跟随系统", "深色", "浅色"][i]}
                  </button>
                ))}
              </div>
            </div>
            <div className="between">
              <b>关闭窗口行为</b>
              <div className="segment" role="group" aria-label="关闭窗口行为">
                {(["tray", "exit"] as const).map((value) => (
                  <button
                    type="button"
                    key={value}
                    disabled={value === "tray" && !cfg.tray_supported}
                    aria-pressed={
                      (cfg.tray_supported ? close : "exit") === value
                    }
                    onClick={() => edit({ ...draft, close: value })}
                  >
                    {value === "tray" ? "最小化到系统托盘" : "直接退出 Octact"}
                  </button>
                ))}
              </div>
            </div>
          </div>
          {!cfg.tray_supported && (
            <small className="tray-note" role="status">
              当前桌面环境未检测到系统托盘，关闭窗口将直接退出
            </small>
          )}
          <div className="settings-pair">
            <label>
              本机别名
              <input
                required
                value={name}
                onChange={(e) => edit({ ...draft, name: e.target.value })}
              />
            </label>
            <label>
              监听地址与端口 <small>重启生效</small>
              <input
                required
                value={listen}
                onChange={(e) => edit({ ...draft, listen: e.target.value })}
              />
            </label>
          </div>
          {cfg.restart_required && (
            <small>监听地址已更新，重启 Octact 后生效</small>
          )}
        </section>
        <section
          className="panel mesh"
          id="settings-mesh"
          ref={target}
          tabIndex={-1}
          aria-labelledby="mesh-heading"
        >
          <div className="between">
            <h2 id="mesh-heading">
              <Icon name="mesh" size={19} />
              跨网组网（EasyTier）
            </h2>
            <input
              type="checkbox"
              role="switch"
              aria-label="EasyTier 跨网"
              checked={mesh}
              onChange={(e) => {
                edit({ ...draft, mesh: e.target.checked });
                reveal(false);
                cache("");
              }}
            />
          </div>
          <div className="row mesh-state">
            <span
              className={cfg.easytier_connected ? "yes" : "muted"}
              role="status"
            >
              {status}
            </span>
            {cfg.easytier_enabled && (
              <small>虚拟 IP　{cfg.mesh_ip || "—"}</small>
            )}
            {cfg.easytier_enabled !== mesh && (
              <small>保存后{mesh ? "启用" : "关闭"}</small>
            )}
          </div>
          <div className="mesh-fields" hidden={!mesh}>
            <div className="settings-pair">
              <label>
                网络名称
                <input
                  required={mesh}
                  value={network}
                  onChange={(e) => edit({ ...draft, network: e.target.value })}
                />
              </label>
              <label>
                同网密钥
                <input
                  autoComplete="new-password"
                  type={visible ? "text" : "password"}
                  value={secret || (visible ? stored : "")}
                  placeholder="已设置，留空保留原密钥"
                  onChange={(e) => {
                    edit({ ...draft, secret: e.target.value });
                    cache("");
                  }}
                />
              </label>
            </div>
            <div className="row compact">
              <button
                type="button"
                disabled={busy}
                onClick={() =>
                  run(async () => {
                    if (!visible && !secret) cache(await key());
                    else cache("");
                    reveal(!visible);
                  })
                }
              >
                {visible ? "隐藏" : "显示"}同网密钥
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => {
                  edit({
                    ...draft,
                    secret: Array.from(
                      crypto.getRandomValues(new Uint8Array(32)),
                      (b) => b.toString(16).padStart(2, "0"),
                    ).join(""),
                  });
                  cache("");
                  reveal(false);
                }}
              >
                生成新随机密钥
              </button>
              <Copy
                label="复制组网凭据"
                value={async () =>
                  "网络名称 " + network + "\n同网密钥 " + (await key())
                }
              />
              <small>
                {secret || network !== cfg.mesh_name
                  ? "复制当前草稿，保存后生效"
                  : "请仅通过可信渠道分享"}
              </small>
            </div>
            <label>
              自定义中继
              <textarea
                rows={2}
                placeholder="例如 tcp://host:11010，支持 tcp/udp/wss/wg，每行一个"
                value={relay}
                onChange={(e) => edit({ ...draft, relay: e.target.value })}
              />
            </label>
            <button
              type="button"
              className="outline"
              disabled={!cfg.default_relays}
              onClick={() =>
                edit({ ...draft, relay: cfg.default_relays!.join("\n") })
              }
            >
              恢复默认公共节点
            </button>
          </div>
        </section>
        <section className="panel" id="settings-update">
          <h2>
            <Icon name="download" size={19} />
            版本与在线更新
          </h2>
          <div className="between">
            <div>
              Octact {version || "—"}　<small>{arch || "架构未知"}</small>
            </div>
            <Btn
              icon="refresh"
              className="outline"
              disabled={busy || changing}
              onClick={() =>
                run(async () => {
                  show({ title: "正在检查", text: "" });
                  try {
                    const res = await api("check_update");
                    show({
                      title: res.includes("已是最新")
                        ? "已是最新"
                        : "发现新版本",
                      text: res,
                    });
                  } catch (e) {
                    show({
                      title: "检查失败",
                      text: describe(e) + " · 请检查网络连接",
                    });
                  }
                })
              }
            >
              检查更新
            </Btn>
          </div>
          {check && (
            <div role="status" className="result">
              <b>{check.title}</b>
              <p>{check.text}</p>
              {version && <Copy label="复制当前版本" value={version} />}
            </div>
          )}
          {/* 更新进度与安装操作由后续更新接口提供。 */}
        </section>
      </fieldset>
      <div className="save">
        {error}
        <div className="between">
          {issue ? (
            <span role="alert">{issue}</span>
          ) : (
            <small role="status">
              {dirty ? "有未保存的更改" : "设置已同步"}
            </small>
          )}
          <div className="row">
            {dirty && (
              <button type="button" disabled={busy || changing} onClick={reset}>
                撤销更改
              </button>
            )}
            <button
              className={dirty ? "primary" : "outline"}
              disabled={busy || changing || !dirty || !!issue}
            >
              保存设置
            </button>
          </div>
        </div>
      </div>
    </form>
  );
}
