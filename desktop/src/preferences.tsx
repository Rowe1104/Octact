import { useEffect, useRef, useState } from "react";
import { api, Btn, Copy, describe, Modal, useAction } from "./common.tsx";
import type { Settings } from "./bridge/schema.ts";
import { address, label, relays } from "./validation.ts";

export function Preferences({
  cfg,
  theme,
  version,
  preview,
  close,
  update,
  meshFocus,
}: {
  cfg: Settings;
  theme: string;
  version?: string;
  preview: (s: string) => void;
  close: () => void;
  update: (patch: Record<string, unknown>) => Promise<void>;
  meshFocus: boolean;
}) {
  const [mesh, enable] = useState(cfg.easytier_enabled),
    [network, setNetwork] = useState(cfg.mesh_name),
    [secret, setSecret] = useState(""),
    [visible, reveal] = useState(false),
    [stored, cache] = useState(""),
    [relay, setRelay] = useState(cfg.relay_peers?.join("\n") ?? "");
  const [check, show] = useState<{ title: string; text: string }>();
  const { busy, run, error } = useAction();
  const [name, rename] = useState(cfg.name),
    [listen, bind] = useState(cfg.configured_listen);
  const section = useRef<HTMLInputElement>(null);
  useEffect(() => {
    if (meshFocus) section.current?.focus();
  }, [meshFocus]);
  const { peers, error: invalid } = relays(relay);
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
  return (
    <Modal title="设置" drawer close={close} busy={busy}>
      <form
        className="prefs"
        onSubmit={(e) => {
          e.preventDefault();
          if (!issue)
            void run(() =>
              update({
                theme,
                name,
                listen_addr: listen,
                easytier_enabled: mesh,
                ...(mesh && {
                  mesh_name: network,
                  ...(secret && { mesh_secret: secret }),
                  relay_peers: peers,
                }),
              }),
            );
        }}
      >
        <div className="fields">
          <div className="between">
            <b>外观</b>
            <div className="segment">
              {["system", "dark", "light"].map((t, i) => (
                <button
                  type="button"
                  key={t}
                  aria-pressed={theme === t}
                  onClick={() => preview(t)}
                >
                  {["跟随系统", "深色", "浅色"][i]}
                </button>
              ))}
            </div>
          </div>
          <label>
            本机别名
            <input
              required
              value={name}
              onChange={(e) => rename(e.target.value)}
            />
          </label>
          <label>
            监听地址与端口 <small>重启生效</small>
            <input
              required
              value={listen}
              onChange={(e) => bind(e.target.value)}
            />
          </label>
          {cfg.restart_required && (
            <small>监听地址已更新，重启 Octact 后生效</small>
          )}
          <section className="mesh">
            <label className="between">
              EasyTier 跨网
              <input
                ref={section}
                type="checkbox"
                role="switch"
                checked={mesh}
                onChange={(e) => {
                  enable(e.target.checked);
                  reveal(false);
                  cache("");
                }}
              />
            </label>
            <div hidden={!mesh}>
              <label>
                网络名称
                <input
                  required={mesh}
                  value={network}
                  onChange={(e) => setNetwork(e.target.value)}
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
                    setSecret(e.target.value);
                    cache("");
                  }}
                />
              </label>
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
                    setSecret(
                      Array.from(
                        crypto.getRandomValues(new Uint8Array(32)),
                        (b) => b.toString(16).padStart(2, "0"),
                      ).join(""),
                    );
                    cache("");
                    reveal(false);
                  }}
                >
                  生成新随机密钥
                </button>
              </div>
              <div className="row">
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
                  rows={3}
                  placeholder="例如 tcp://host:11010，支持 tcp/udp/wss/wg，每行一个"
                  value={relay}
                  onChange={(e) => setRelay(e.target.value)}
                />
              </label>
              <button
                type="button"
                className="outline"
                disabled={!cfg.default_relays}
                onClick={() => setRelay(cfg.default_relays!.join("\n"))}
              >
                恢复默认公共节点
              </button>
            </div>
          </section>
          <div className="between">
            <b>Octact {version || "—"}</b>
            <Btn
              icon="refresh"
              className="outline"
              disabled={busy}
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
            <div role="status" className="panel result">
              <b>{check.title}</b>
              <p>{check.text}</p>
              {version && <Copy label="复制当前版本" value={version} />}
            </div>
          )}
        </div>
        <div className="save">
          {issue && <p role="alert">{issue}</p>}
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
            <button className="primary" disabled={busy || !!issue}>
              保存设置
            </button>
          </div>
        </div>
      </form>
    </Modal>
  );
}
