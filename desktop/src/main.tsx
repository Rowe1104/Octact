import { useEffect, useState, useRef } from "react";
import { createRoot } from "react-dom/client";
import {
  api,
  Brand,
  Btn,
  describe,
  Banner,
  Toast,
  native,
  useI18n,
} from "./common.tsx";
import { onInbound } from "./bridge/native.ts";
import type { Settings, InboundStatus } from "./bridge/schema.ts";
import { applyDocumentLocale, type MessageKey } from "./i18n.ts";
import { useUpdater } from "./update.tsx";
import { SettingsPage } from "./preferences.tsx";
import { Home } from "./home.tsx";
import {
  HostProbeTracker,
  PROBE_WAIT_DELAY_MS,
  type Host,
  type HostProbeMap,
} from "./host-probe.ts";
import { IntegrationPage } from "./integration.tsx";
import { AuditPage } from "./audit.tsx";
import "./styles.css";

const pageKeys: Record<"hosts" | "mcp" | "audit" | "settings", MessageKey> = {
  hosts: "page.hosts",
  mcp: "page.mcp",
  audit: "page.audit",
  settings: "page.settings",
};
type Page = keyof typeof pageKeys;
function App() {
  const { locale, t } = useI18n();
  const updater = useUpdater();
  const [page, go] = useState<Page>("hosts"),
    [auditDirection, filterAudit] = useState(""),
    [section, selectSection] = useState<"general" | "mesh">("general");
  const [cfg, save] = useState<Settings>(),
    [hosts, list] = useState<Host[]>([]),
    [probes, setProbes] = useState<HostProbeMap>({});
  const hostsRef = useRef<Host[]>([]),
    probesRef = useRef<HostProbeMap>({}),
    tracker = useRef(new HostProbeTracker()),
    waitTimers = useRef<Map<string, { seq: number; timer: number }>>(new Map());
  function clearWaitTimer(nodeId: string, seq?: number) {
    const entry = waitTimers.current.get(nodeId);
    if (!entry || (seq !== undefined && entry.seq !== seq)) return;
    window.clearTimeout(entry.timer);
    waitTimers.current.delete(nodeId);
  }
  const [error, fail] = useState<{ raw: unknown }>(),
    [probing, busy] = useState(false),
    [notice, notify] = useState<{ raw: unknown }>();
  const [updatedAt, stamp] = useState<number>(),
    [systemLight, match] = useState(
      () => matchMedia("(prefers-color-scheme: light)").matches,
    );
  const theme = cfg?.theme ?? window.octact?.theme ?? "system",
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
    const refreshSeq = tracker.current.beginRefresh();
    if (!quiet) busy(true);
    try {
      const data = await api("hosts_list", { ping: true });
      if (id === epoch.current) {
        const merged = tracker.current.completeRefresh(
          refreshSeq,
          hostsRef.current,
          data,
          probesRef.current,
        );
        for (const id of merged.prunedIds) clearWaitTimer(id);
        hostsRef.current = merged.hosts;
        probesRef.current = merged.probes;
        list(merged.hosts);
        setProbes(merged.probes);
        stamp(Date.now());
        notify(undefined);
      }
    } catch (e) {
      if (id === epoch.current) notify({ raw: e });
    } finally {
      if (id === epoch.current) busy(false);
    }
  }
  async function testHost(nodeId: string) {
    if (!hostsRef.current.some((h) => h.node_id === nodeId)) return;
    const seq = tracker.current.beginProbe(nodeId);
    if (seq === null) return;
    clearWaitTimer(nodeId);
    const starting: HostProbeMap = {
      ...probesRef.current,
      [nodeId]: { testing: true, waiting: false, seq },
    };
    probesRef.current = starting;
    setProbes(starting);
    const timer = window.setTimeout(() => {
      clearWaitTimer(nodeId, seq);
      const next = tracker.current.markProbeWaiting(
        nodeId,
        seq,
        probesRef.current,
      );
      if (next !== probesRef.current) {
        probesRef.current = next;
        setProbes(next);
      }
    }, PROBE_WAIT_DELAY_MS);
    waitTimers.current.set(nodeId, { seq, timer });
    try {
      const res = await api("host_status", { host: nodeId });
      clearWaitTimer(nodeId, seq);
      const next = tracker.current.finishProbeSuccess(
        nodeId,
        seq,
        res,
        hostsRef.current,
        probesRef.current,
      );
      hostsRef.current = next.hosts;
      probesRef.current = next.probes;
      list(next.hosts);
      setProbes(next.probes);
    } catch (e) {
      clearWaitTimer(nodeId, seq);
      const next = tracker.current.finishProbeFailure(
        nodeId,
        seq,
        e,
        hostsRef.current,
        probesRef.current,
      );
      hostsRef.current = next.hosts;
      probesRef.current = next.probes;
      list(next.hosts);
      setProbes(next.probes);
    }
  }
  function clearProbeFeedback(nodeId: string) {
    const current = probesRef.current[nodeId];
    if (!current || current.testing) return;
    const next = { ...probesRef.current };
    delete next[nodeId];
    probesRef.current = next;
    setProbes(next);
  }
  function replaceHost(nodeId: string, alias: string) {
    clearWaitTimer(nodeId);
    const next = tracker.current.replaceHost(
      nodeId,
      alias,
      hostsRef.current,
      probesRef.current,
    );
    hostsRef.current = next.hosts;
    probesRef.current = next.probes;
    list(next.hosts);
    setProbes(next.probes);
  }
  function forgetHost(nodeId: string) {
    clearWaitTimer(nodeId);
    const nextProbes = tracker.current.forgetHost(nodeId, probesRef.current);
    probesRef.current = nextProbes;
    setProbes(nextProbes);
    const nextHosts = hostsRef.current.filter((h) => h.node_id !== nodeId);
    hostsRef.current = nextHosts;
    list(nextHosts);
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
          fail(undefined);
        }
      } catch (e) {
        if (!closed) fail({ raw: e });
      }
    }
    const unsubscribe = onInbound((status) => {
      pushed.current = status;
      save((current) => current && { ...current, ...status });
    });
    // Linux can gain or lose a StatusNotifier host during this session.
    function trayChanged(event: MessageEvent) {
      if (
        event.origin !== location.origin ||
        event.source !== window ||
        !["window:tray:on", "window:tray:off"].includes(event.data)
      )
        return;
      void poll();
    }
    window.addEventListener("message", trayChanged);
    void poll();
    void refresh();
    const timer = setInterval(() => {
      if (!document.hidden) void poll();
    }, 15000);
    return () => {
      closed = true;
      unsubscribe();
      window.removeEventListener("message", trayChanged);
      clearInterval(timer);
      for (const entry of waitTimers.current.values())
        window.clearTimeout(entry.timer);
      waitTimers.current.clear();
    };
  }, []);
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
    if (native) window.octact!.setLocale(locale);
  }, [locale]);
  const pageTitle = t(pageKeys[page]);
  useEffect(() => {
    applyDocumentLocale(locale, pageTitle);
  }, [locale, pageTitle]);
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
    toggle(true);
    revision.current++;
    const previous = pushed.current;
    try {
      const next = await api("settings_update", patch);
      acceptSettings(next, previous);
      fail(undefined);
      if (!patch.theme) void refresh(true);
    } finally {
      revision.current++;
      toggle(false);
    }
  }
  function changeTheme(theme: string) {
    void update({ theme }).catch((e) => notify({ raw: e }));
  }
  function settings(section: "general" | "mesh") {
    selectSection(section);
    go("settings");
  }
  const inbound = cfg?.inbound_peers.length ?? 0;
  const inboundLabel = t(
    inbound === 1 ? "nav.inboundLabelOne" : "nav.inboundLabelMany",
    { count: inbound },
  );
  const updated = updatedAt
    ? new Date(updatedAt).toLocaleTimeString(locale)
    : "";
  const mode = light ? "dark" : "light";
  return (
    <>
      <aside>
        <div className="brand">
          <Brand />
          Octact
        </div>
        <nav>
          {(["hosts", "mcp", "audit"] as const).map((p) => {
            const label = t(pageKeys[p]);
            return (
              <Btn
                icon={p}
                key={p}
                title={label}
                aria-current={page === p ? "page" : undefined}
                aria-label={label}
                onClick={() => {
                  filterAudit("");
                  go(p);
                }}
              >
                <span>{label}</span>
                {p === "hosts" && inbound > 0 && (
                  <small
                    className="nav-inbound"
                    title={inboundLabel}
                    aria-label={inboundLabel}
                  >
                    <i />
                    <span>{t("nav.inboundBadge")}</span>
                    {inbound}
                  </small>
                )}
                {p === "hosts" && (
                  <small className="count" aria-hidden>
                    {hosts.filter((h) => h !== local && h.online).length}
                  </small>
                )}
              </Btn>
            );
          })}
        </nav>
        <small className="version">{local?.status?.version}</small>
        <footer>
          <Btn
            icon="settings"
            title={t("page.settings")}
            aria-label={t("page.settings")}
            aria-current={page === "settings" ? "page" : undefined}
            disabled={!cfg}
            onClick={() => settings("general")}
          >
            <span>{t("page.settings")}</span>
            {(updater.status?.state === "available" ||
              updater.status?.state === "ready") && (
              <i className="update-dot" title={t("nav.updateAvailable")} />
            )}
          </Btn>
          <Btn
            title={light ? t("nav.switchDark") : t("nav.switchLight")}
            icon={light ? "moon" : "sun"}
            disabled={!cfg || changing}
            onClick={() => changeTheme(mode)}
          />
        </footer>
      </aside>
      <main>
        <header>
          <h1>{pageTitle}</h1>
          <div className="toolbar row" />
          {!native ? (
            <small className="demo">
              {locale === "zh-CN" ? "演示模式" : "Demo"}
            </small>
          ) : (
            <div className="controls">
              <button
                title={t("window.minimize")}
                aria-label={t("window.minimize")}
                data-window="minimize"
              >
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
              <button
                title={t("window.maximize")}
                aria-label={t("window.maximize")}
                data-window="maximize"
              >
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
              <button
                title={t("window.restore")}
                aria-label={t("window.restore")}
                data-window="restore"
              >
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
              <button
                title={t("window.close")}
                aria-label={t("window.close")}
                data-window="close"
              >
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
        <div
          key={page}
          className={page === "settings" ? "scroll settings-scroll" : "scroll"}
        >
          <div className="content">
            {(error || notice) && (
              <Banner
                alert
                close={() => {
                  fail(undefined);
                  notify(undefined);
                }}
              >
                {describe((error ?? notice)!.raw, locale)}
                <Btn
                  icon="refresh"
                  onClick={() => {
                    void refresh();
                    if (error)
                      api("settings")
                        .then((s) => {
                          save(s);
                          fail(undefined);
                        })
                        .catch((e) => fail({ raw: e }));
                  }}
                >
                  {t("common.refresh")}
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
                openMesh={() => settings("mesh")}
                cfg={cfg}
                hosts={hosts.filter((h) => h !== local)}
                probes={probes}
                testHost={testHost}
                clearProbeFeedback={clearProbeFeedback}
                forgetHost={forgetHost}
                replaceHost={replaceHost}
                online={!error && !!cfg}
                refresh={refresh}
                probing={probing}
              />
            ) : page === "mcp" ? (
              <IntegrationPage />
            ) : page === "audit" ? (
              <AuditPage hosts={hosts} initialDirection={auditDirection} />
            ) : (
              cfg && (
                <SettingsPage
                  updater={updater}
                  cfg={cfg}
                  section={section}
                  version={local?.status?.version}
                  arch={local?.status?.arch ?? local?.arch}
                  changeTheme={changeTheme}
                  changing={changing}
                  update={update}
                />
              )
            )}
          </div>
        </div>
      </main>
      <Toast />
    </>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
