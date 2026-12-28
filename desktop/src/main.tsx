import { useEffect, useState, useRef } from "react";
import { createRoot } from "react-dom/client";
import {
  api,
  Brand,
  Btn,
  describe,
  Modal,
  native,
  useAction,
} from "./common.tsx";
import type { Host, Settings } from "./bridge/schema.ts";
import { Home } from "./home.tsx";
import { IntegrationPage } from "./integration.tsx";
import { AuditPage } from "./audit.tsx";
import "./styles.css";
const pages = {
  hosts: "主机",
  mcp: "MCP & Skills",
  audit: "审计日志",
} as const;
type Page = keyof typeof pages;
function App() {
  const [page, go] = useState<Page>("hosts"),
    [settings, edit] = useState(false);
  const [cfg, save] = useState<Settings>(),
    [hosts, list] = useState<Host[]>([]);
  const [error, fail] = useState(""),
    [probing, busy] = useState(false),
    [notice, notify] = useState("");
  const [theme, preview] = useState("dark"),
    [changing, toggle] = useState(false);
  const epoch = useRef(0),
    revision = useRef(0);
  async function refresh() {
    const id = ++epoch.current;
    busy(true);
    try {
      const data = await api("hosts_list", { ping: true });
      if (id === epoch.current) {
        list(data);
        notify("");
      }
    } catch (e) {
      if (id === epoch.current) notify(describe(e));
    } finally {
      if (id === epoch.current) busy(false);
    }
  }
  useEffect(() => {
    let closed = false;
    async function poll() {
      const id = revision.current;
      try {
        const data = await api("settings");
        if (!closed && id === revision.current) {
          save(data);
          fail("");
        }
      } catch (e) {
        if (!closed) fail(describe(e));
      }
    }
    void poll();
    void refresh();
    const timer = setInterval(() => {
      if (!document.hidden) void poll();
    }, 15000);
    return () => {
      closed = true;
      clearInterval(timer);
    };
  }, []);
  useEffect(() => {
    if (!settings) preview(cfg?.theme === "light" ? "light" : "dark");
  }, [settings, cfg]);
  useEffect(() => {
    document.documentElement.classList.toggle("light", theme === "light");
  }, [theme]);
  const local = hosts.find((h) => h.connection === "local");
  async function update(patch: Record<string, unknown>) {
    revision.current++;
    const next = await api("settings_update", patch);
    revision.current++;
    save(next);
    fail("");
    edit(false);
  }
  const mode = theme === "light" ? "dark" : "light";
  return (
    <>
      <aside>
        <div className="brand">
          <Brand />
          Octact
        </div>
        <nav>
          {(Object.keys(pages) as Page[]).map((p) => (
            <Btn
              icon={p}
              key={p}
              title={pages[p]}
              aria-current={page === p ? "page" : undefined}
              onClick={() => go(p)}
            >
              <span>{pages[p]}</span>
            </Btn>
          ))}
        </nav>
        <footer>
          <Btn
            icon="settings"
            title="设置"
            disabled={!cfg || changing}
            onClick={() => edit(true)}
          >
            <span>设置</span>
          </Btn>
          <Btn
            title={theme === "light" ? "切换深色" : "切换浅色"}
            icon={theme === "light" ? "moon" : "sun"}
            disabled={!cfg || changing}
            onClick={() => {
              toggle(true);
              void update({ theme: mode })
                .catch((e) => notify(describe(e)))
                .finally(() => toggle(false));
            }}
          />
        </footer>
      </aside>
      <main>
        <header>
          <h1>{pages[page]}</h1>
          {!native ? (
            <small className="demo">演示模式</small>
          ) : (
            <div className="controls">
              <button title="最小化" data-window="minimize">
                ─
              </button>
              <button title="最大化" data-window="maximize">
                □
              </button>
              <button title="还原" data-window="restore">
                ❐
              </button>
              <button title="关闭窗口" data-window="close">
                ×
              </button>
            </div>
          )}
        </header>
        <div key={page} className="scroll">
          <div className="content">
            {(error || notice) && (
              <div role="alert" className="between">
                {error || notice}
                <Btn
                  icon="refresh"
                  onClick={() => {
                    void refresh();
                    if (error)
                      api("settings")
                        .then((s) => {
                          save(s);
                          fail("");
                        })
                        .catch((e) => fail(describe(e)));
                  }}
                >
                  刷新
                </Btn>
              </div>
            )}
            {page === "hosts" ? (
              <Home
                cfg={cfg}
                hosts={hosts.filter((h) => h !== local)}
                online={!error && !!cfg}
                refresh={refresh}
                probing={probing}
              />
            ) : page === "mcp" ? (
              <IntegrationPage />
            ) : (
              <AuditPage hosts={hosts} />
            )}
          </div>
        </div>
      </main>
      {settings && cfg && (
        <Preferences
          cfg={cfg}
          version={local?.status?.version}
          theme={theme}
          preview={preview}
          close={() => edit(false)}
          update={update}
        />
      )}
    </>
  );
}
function Preferences({
  cfg,
  theme,
  version,
  preview,
  close,
  update,
}: {
  cfg: Settings;
  theme: string;
  version?: string;
  preview: (s: string) => void;
  close: () => void;
  update: (patch: Record<string, unknown>) => Promise<void>;
}) {
  const [mesh, enable] = useState(cfg.easytier_enabled),
    [message, show] = useState("");
  const { busy, run, error } = useAction();
  return (
    <Modal title="设置" drawer close={close}>
      <form
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          const field = (k: string) => String(data.get(k) || "").trim();
          const secret = field("secret");
          void run(() =>
            update({
              theme,
              name: field("name"),
              listen_addr: field("listen"),
              easytier_enabled: mesh,
              ...(mesh && {
                mesh_name: field("mesh"),
                ...(secret && { mesh_secret: secret }),
                relay_peers: field("relay").split(/\s+/).filter(Boolean),
              }),
            }),
          );
        }}
      >
        <div className="between">
          <b>外观</b>
          <div className="segment">
            {["dark", "light"].map((t) => (
              <Btn
                icon={t === "dark" ? "moon" : "sun"}
                key={t}
                aria-pressed={theme === t}
                onClick={() => preview(t)}
              >
                {t === "dark" ? "深色" : "浅色"}
              </Btn>
            ))}
          </div>
        </div>
        <label>
          本机别名
          <input name="name" required defaultValue={cfg.name} />
        </label>
        <label>
          监听地址与端口 <small>重启生效</small>
          <input name="listen" required defaultValue={cfg.configured_listen} />
        </label>
        <section className="mesh">
          <label className="between">
            EasyTier 跨网
            <input
              type="checkbox"
              role="switch"
              checked={mesh}
              onChange={(e) => enable(e.target.checked)}
            />
          </label>
          <div hidden={!mesh}>
            <label>
              网络名称
              <input name="mesh" required={mesh} defaultValue={cfg.mesh_name} />
            </label>
            <label>
              同网密钥
              <input
                name="secret"
                autoComplete="new-password"
                type="password"
                placeholder={
                  cfg.mesh_secret_set
                    ? "已设置，留空保留原密钥"
                    : "输入同网密钥"
                }
              />
            </label>
            <label>
              自定义中继
              <textarea
                rows={2}
                name="relay"
                placeholder="每行一个中继地址"
                defaultValue={cfg.relay_peers?.join("\n")}
              />
            </label>
          </div>
        </section>
        <div className="between">
          <b>Octact {version || "—"}</b>
          <Btn
            icon="refresh"
            className="outline"
            disabled={busy}
            onClick={() => run(async () => show(await api("check_update")))}
          >
            检查更新
          </Btn>
        </div>
        {message && <small role="status">{message}</small>}
        {error}
        <div className="actions">
          <button type="button" onClick={close}>
            取消
          </button>
          <button className="primary" disabled={busy}>
            保存设置
          </button>
        </div>
      </form>
    </Modal>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
