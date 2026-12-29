import { useEffect, useState, useRef } from "react";
import { createRoot } from "react-dom/client";
import { api, Brand, Btn, describe, Banner, Toast, native } from "./common.tsx";
import { onInbound } from "./bridge/native.ts";
import type { Host, Settings, InboundStatus } from "./bridge/schema.ts";
import { Preferences } from "./preferences.tsx";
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
    [auditDirection, filterAudit] = useState(""),
    [settings, edit] = useState<"general" | "mesh">();
  const [cfg, save] = useState<Settings>(),
    [hosts, list] = useState<Host[]>([]);
  const [error, fail] = useState(""),
    [probing, busy] = useState(false),
    [notice, notify] = useState("");
  const [updated, stamp] = useState(""),
    [systemLight, match] = useState(
      () => matchMedia("(prefers-color-scheme: light)").matches,
    );
  const [theme, preview] = useState(window.octact?.theme ?? "system"),
    [changing, toggle] = useState(false);
  const pushed = useRef<InboundStatus | undefined>(undefined);
  function acceptSettings(data: Settings, previous: InboundStatus | undefined) {
    // A poll already in flight must not roll back a more recent native event.
    save(previous === pushed.current ? data : { ...data, ...pushed.current });
  }
  const epoch = useRef(0),
    revision = useRef(0);
  async function refresh(quiet = false) {
    const id = ++epoch.current;
    if (!quiet) busy(true);
    try {
      const data = await api("hosts_list", { ping: true });
      if (id === epoch.current) {
        list(data);
        stamp(new Date().toLocaleTimeString());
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
      const id = revision.current,
        previous = pushed.current;
      try {
        const data = await api("settings");
        if (!closed && id === revision.current) {
          acceptSettings(data, previous);
          fail("");
        }
      } catch (e) {
        if (!closed) fail(describe(e));
      }
    }
    const unsubscribe = onInbound((status) => {
      pushed.current = status;
      save((current) => current && { ...current, ...status });
    });
    void poll();
    void refresh();
    const timer = setInterval(() => {
      if (!document.hidden) void poll();
    }, 15000);
    return () => {
      closed = true;
      unsubscribe();
      clearInterval(timer);
    };
  }, []);
  useEffect(() => {
    if (!settings && cfg) preview(cfg.theme);
  }, [settings, cfg]);
  const light = theme === "light" || (theme === "system" && systemLight);
  useEffect(() => {
    const media = matchMedia("(prefers-color-scheme: light)");
    const sync = () => match(media.matches);
    media.addEventListener("change", sync);
    return () => media.removeEventListener("change", sync);
  }, []);
  useEffect(() => {
    document.documentElement.classList.toggle("light", light);
  }, [light]);
  useEffect(() => {
    if (page !== "hosts" || probing) return;
    const timer = setInterval(() => {
      if (!document.hidden && !document.querySelector("dialog[open]"))
        void refresh(true);
    }, 30000);
    return () => clearInterval(timer);
  }, [page, probing]);
  const local = hosts.find((h) => h.connection === "local");
  async function update(patch: Record<string, unknown>) {
    revision.current++;
    const previous = pushed.current;
    const next = await api("settings_update", patch);
    revision.current++;
    acceptSettings(next, previous);
    fail("");
    edit(undefined);
    void refresh(true);
  }
  const inbound = cfg?.inbound_peers.length ?? 0;
  const mode = light ? "dark" : "light";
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
              aria-label={pages[p]}
              onClick={() => {
                filterAudit("");
                go(p);
              }}
            >
              <span>{pages[p]}</span>
              {p === "hosts" && inbound > 0 && (
                <small className="nav-inbound">
                  <i />
                  被连接 {inbound}
                </small>
              )}
              {p === "hosts" && (
                <small className="count" aria-hidden>
                  {hosts.filter((h) => h !== local && h.online).length}
                </small>
              )}
            </Btn>
          ))}
        </nav>
        <small className="version">{local?.status?.version}</small>
        <footer>
          <Btn
            icon="settings"
            title="设置"
            disabled={!cfg || changing}
            onClick={() => edit("general")}
          >
            <span>设置</span>
          </Btn>
          <Btn
            title={light ? "切换深色" : "切换浅色"}
            icon={light ? "moon" : "sun"}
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
          <div className="toolbar row" />
          {!native ? (
            <small className="demo">演示模式</small>
          ) : (
            <div className="controls">
              <button title="最小化" data-window="minimize">
                <svg
                  width="10"
                  height="10"
                  fill="none"
                  stroke="currentColor"
                  aria-hidden
                >
                  <path d="M0 5.5H10" />
                </svg>
              </button>
              <button title="最大化" data-window="maximize">
                <svg
                  width="10"
                  height="10"
                  fill="none"
                  stroke="currentColor"
                  aria-hidden
                >
                  <path d="M.5.5h9v9h-9z" />
                </svg>
              </button>
              <button title="还原" data-window="restore">
                <svg
                  width="10"
                  height="10"
                  fill="none"
                  stroke="currentColor"
                  aria-hidden
                >
                  <path d="M.5 2.5h7v7h-7zM2.5 2V.5h7v7H8" />
                </svg>
              </button>
              <button title="关闭窗口" data-window="close">
                <svg
                  width="10"
                  height="10"
                  fill="none"
                  stroke="currentColor"
                  aria-hidden
                >
                  <path d="M.5.5l9 9m0-9-9 9" />
                </svg>
              </button>
            </div>
          )}
        </header>
        <div key={page} className="scroll">
          <div className="content">
            {(error || notice) && (
              <Banner
                alert
                close={() => {
                  fail("");
                  notify("");
                }}
              >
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
              </Banner>
            )}
            {page === "hosts" ? (
              <Home
                updated={updated}
                openInboundLog={() => {
                  filterAudit("inbound");
                  go("audit");
                }}
                local={local}
                openMesh={() => edit("mesh")}
                cfg={cfg}
                hosts={hosts.filter((h) => h !== local)}
                online={!error && !!cfg}
                refresh={refresh}
                probing={probing}
              />
            ) : page === "mcp" ? (
              <IntegrationPage />
            ) : (
              <AuditPage hosts={hosts} initialDirection={auditDirection} />
            )}
          </div>
        </div>
      </main>
      <Toast />
      {settings && cfg && (
        <Preferences
          meshFocus={settings === "mesh"}
          cfg={cfg}
          version={local?.status?.version}
          theme={theme}
          preview={preview}
          close={() => edit(undefined)}
          update={update}
        />
      )}
    </>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
