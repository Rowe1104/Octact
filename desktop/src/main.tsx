import { useEffect, useState, useRef } from "react";
import { createRoot } from "react-dom/client";
import {
  api,
  Brand,
  Btn,
  describe,
  Banner,
  Icon,
  Toast,
  native,
  useI18n,
} from "./common.tsx";
import { onInbound } from "./bridge/native.ts";
import type { Settings, InboundStatus } from "./bridge/schema.ts";
import { BusyLabel, Spinner, useDelayedFlag } from "./feedback.tsx";
import { applyDocumentLocale, type MessageKey } from "./i18n.ts";
import { useUpdater } from "./update.tsx";
import { useDesktopOptions } from "./desktop-options.tsx";
import { DesktopPrompt } from "./prompts.tsx";
import { SettingsPage, useSettingsForm } from "./preferences.tsx";
import { Home } from "./home.tsx";
import {
  HostProbeTracker,
  PROBE_WAIT_DELAY_MS,
  type Host,
  type HostProbeMap,
} from "./host-probe.ts";
import { IntegrationPage, useSetup } from "./integration.tsx";
import { AuditPage } from "./audit.tsx";
import "./styles.css";
import "./connect.css";

type RefreshMode = "manual" | "quiet" | "force";
const pageKeys: Record<"hosts" | "mcp" | "audit" | "settings", MessageKey> = {
  hosts: "page.hosts",
  mcp: "page.mcp",
  audit: "page.audit",
  settings: "page.settings",
};
type Page = keyof typeof pageKeys;

// A read after an acknowledged save can still disagree with the patch
// (for example, another writer changed the alias). Preserve such edits.
function matchesSave(cfg: Settings, patch: Record<string, unknown>) {
  return Object.entries(patch).every(([key, value]) => {
    switch (key) {
      case "listen_addr":
        return cfg.configured_listen === value;
      case "mesh_secret":
        // Only a successful write can acknowledge a secret. Settings never
        // returns the secret itself.
        return cfg.mesh_secret_set;
      case "relay_peers":
        return JSON.stringify(cfg.relay_peers ?? []) === JSON.stringify(value);
      default:
        return cfg[key as keyof Settings] === value;
    }
  });
}

function App() {
  const { locale, t } = useI18n();
  const updater = useUpdater();
  const options = useDesktopOptions();
  const form = useSettingsForm();
  const setup = useSetup();
  const [page, go] = useState<Page>("hosts"),
    [auditDirection, filterAudit] = useState(""),
    [destination, selectSection] = useState<{
      section: "general" | "mesh" | "update";
      request: number;
    }>({ section: "general", request: 0 });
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
    [notice, notify] = useState<{ raw: unknown; source: "hosts" | "theme" }>();
  const [updatedAt, stamp] = useState<number>(),
    [systemLight, match] = useState(
      () => matchMedia("(prefers-color-scheme: light)").matches,
    );
  const theme = cfg?.theme ?? window.octact?.theme ?? "system",
    [themePending, setThemePending] = useState<string>(""),
    [bannerRefreshing, setBannerRefreshing] = useState(false);
  const themeLoading = useDelayedFlag(!!themePending);
  const bannerLoading = useDelayedFlag(bannerRefreshing || probing);
  const pushed = useRef<InboundStatus | undefined>(undefined);
  const closedRef = useRef(false);
  const hasHostsRef = useRef(false);
  const probe = useRef<RefreshMode | null>(null);
  const bannerBusyRef = useRef(false);
  const themeBusyRef = useRef(false);
  function acceptSettings(data: Settings, previous: InboundStatus | undefined) {
    // A poll already in flight must not roll back a more recent native event.
    save(previous === pushed.current ? data : { ...data, ...pushed.current });
  }
  const epoch = useRef(0),
    settingsRead = useRef<Promise<void> | null>(null),
    inFlightWrites = useRef(0),
    needsResyncRef = useRef(false),
    acknowledged = useRef<Record<string, unknown> | null>(null);
  const [verification, verify] = useState<"waiting" | "failed">();
  async function refresh(mode: RefreshMode) {
    // Mutations always supersede older lists. The tracker independently
    // orders per-host probes and retires deleted or replaced identities.
    if (closedRef.current) return;
    if (mode === "quiet" && probe.current) return;
    if (mode === "manual" && probe.current && probe.current !== "quiet") return;
    const id = ++epoch.current;
    probe.current = mode;
    const refreshSeq = tracker.current.beginRefresh();
    if (mode !== "quiet") busy(true);
    try {
      const data = await api("hosts_list", { ping: true });
      if (!closedRef.current && id === epoch.current) {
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
        hasHostsRef.current = true;
        stamp(Date.now());
        notify((cur) => (cur?.source === "hosts" ? undefined : cur));
      }
    } catch (e) {
      // Silent background probes must not pop error banners over existing data.
      if (
        !closedRef.current &&
        id === epoch.current &&
        (mode !== "quiet" || !hasHostsRef.current)
      )
        notify({ raw: e, source: "hosts" });
    } finally {
      if (id === epoch.current) {
        probe.current = null;
        if (!closedRef.current && mode !== "quiet") busy(false);
      }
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
  // A timer tick joins the current read. Only a write invalidates it, so
  // a slow but valid response can still enable the settings page.
  function pollSettings(): Promise<void> {
    if (inFlightWrites.current > 0) return Promise.resolve();
    if (settingsRead.current) return settingsRead.current;
    const previous = pushed.current;
    if (needsResyncRef.current) verify("waiting");
    const read = api("settings")
      .then((data) => {
        if (closedRef.current || settingsRead.current !== read) return;
        acceptSettings(data, previous);
        fail(undefined);
        if (acknowledged.current && matchesSave(data, acknowledged.current))
          form.remember(undefined);
        acknowledged.current = null;
        form.setWrite(undefined);
        needsResyncRef.current = false;
        verify(undefined);
      })
      .catch((e) => {
        if (closedRef.current || settingsRead.current !== read) return;
        if (needsResyncRef.current) verify("failed");
        fail({ raw: e });
      })
      .finally(() => {
        if (settingsRead.current === read) settingsRead.current = null;
      });
    settingsRead.current = read;
    return read;
  }
  useEffect(() => {
    closedRef.current = false;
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
      void pollSettings();
    }
    window.addEventListener("message", trayChanged);
    void pollSettings();
    void refresh("manual");
    const timer = setInterval(() => {
      if (!document.hidden) void pollSettings();
    }, 15000);
    return () => {
      closedRef.current = true;
      settingsRead.current = null;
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
        void refresh("quiet");
    }, 30000);
    return () => clearInterval(timer);
  }, [page, probing]);
  const local = hosts.find((h) => h.connection === "local");
  async function update(patch: Record<string, unknown>) {
    const credentials = "mesh_name" in patch || "mesh_secret" in patch;
    if (!patch.theme) form.setWrite(credentials ? "credentials" : "ordinary");
    settingsRead.current = null;
    if (inFlightWrites.current > 0) needsResyncRef.current = true;
    inFlightWrites.current++;
    const previous = pushed.current;
    try {
      const next = await api("settings_update", patch);
      if (closedRef.current) return;
      if (!needsResyncRef.current) {
        if (!patch.theme) form.setWrite(undefined);
        acceptSettings(next, previous);
        fail(undefined);
        if (!patch.theme && matchesSave(next, patch)) form.remember(undefined);
      } else if (!patch.theme) {
        // Another write's response may describe an older snapshot. Keep the
        // submitted draft until a read started after both writes succeeds.
        acknowledged.current = patch;
        if (credentials) form.setWrite("acknowledged");
      }
      if (!patch.theme) void refresh("force");
    } catch (e) {
      // The write may have taken effect. Read back once, never replay it or
      // discard an unacknowledged draft (especially a new mesh secret).
      if (e instanceof Error && e.message === "ERR_TIMEOUT")
        needsResyncRef.current = true;
      else if (!patch.theme) form.setWrite(undefined);
      throw e;
    } finally {
      inFlightWrites.current--;
      if (needsResyncRef.current && !closedRef.current) {
        if (!inFlightWrites.current) void pollSettings();
        else verify("waiting");
      }
    }
  }
  function submit(patch: Record<string, unknown>) {
    if (needsResyncRef.current) return;
    void form.tasks.run("save", () => update(patch));
  }
  function changeTheme(nextTheme: string) {
    if (themeBusyRef.current || needsResyncRef.current) return;
    themeBusyRef.current = true;
    setThemePending(nextTheme);
    void update({ theme: nextTheme })
      .then(() => {
        if (!closedRef.current)
          notify((cur) => (cur?.source === "theme" ? undefined : cur));
      })
      .catch((e) => {
        if (!closedRef.current) notify({ raw: e, source: "theme" });
      })
      .finally(() => {
        themeBusyRef.current = false;
        if (!closedRef.current) setThemePending("");
      });
  }
  async function retryBanner() {
    if (bannerBusyRef.current) return;
    bannerBusyRef.current = true;
    setBannerRefreshing(true);
    try {
      const tasks: Promise<unknown>[] = [refresh("manual")];
      if (error) tasks.push(pollSettings());
      await Promise.all(tasks);
    } finally {
      bannerBusyRef.current = false;
      if (!closedRef.current) setBannerRefreshing(false);
    }
  }
  function settings(section: "general" | "mesh" | "update") {
    selectSection(({ request }) => ({ section, request: request + 1 }));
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
  const hasUpdate =
    !!updater.status?.latest &&
    (updater.status.state === "available" || updater.status.state === "ready");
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
            aria-description={hasUpdate ? t("nav.updateAvailable") : undefined}
            aria-current={page === "settings" ? "page" : undefined}
            disabled={!cfg}
            onClick={() => settings("general")}
          >
            <span>{t("page.settings")}</span>
            {hasUpdate && (
              <i className="update-dot" title={t("nav.updateAvailable")} />
            )}
          </Btn>
          <button
            type="button"
            title={
              themePending
                ? t("settings.applyingTheme")
                : light
                  ? t("nav.switchDark")
                  : t("nav.switchLight")
            }
            aria-label={
              themePending
                ? t("settings.applyingTheme")
                : light
                  ? t("nav.switchDark")
                  : t("nav.switchLight")
            }
            aria-busy={!!themePending || undefined}
            data-pending={!!themePending || undefined}
            data-loading={themeLoading || undefined}
            disabled={!cfg || !!themePending || !!verification}
            onClick={() => changeTheme(mode)}
          >
            {themeLoading ? (
              <Spinner size={19} />
            ) : (
              <Icon name={light ? "moon" : "sun"} />
            )}
          </button>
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
                  strokeWidth="1.15"
                  focusable="false"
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
                  strokeWidth="1.15"
                  focusable="false"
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
                  strokeWidth="1.15"
                  focusable="false"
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
                  strokeWidth="1.15"
                  focusable="false"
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
                <button
                  type="button"
                  disabled={bannerRefreshing || probing}
                  aria-busy={bannerRefreshing || probing || undefined}
                  data-pending={bannerRefreshing || probing || undefined}
                  data-loading={bannerLoading || undefined}
                  onClick={() => void retryBanner()}
                >
                  <BusyLabel
                    active={bannerLoading}
                    busy={
                      <>
                        <Spinner size={16} />
                        <span>{t("common.refreshing")}</span>
                      </>
                    }
                  >
                    <Icon name="refresh" />
                    <span>{t("common.refresh")}</span>
                  </BusyLabel>
                </button>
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
              <IntegrationPage setup={setup} />
            ) : page === "audit" ? (
              <AuditPage hosts={hosts} initialDirection={auditDirection} />
            ) : (
              cfg && (
                <SettingsPage
                  updater={updater}
                  options={options}
                  cfg={cfg}
                  section={destination.section}
                  sectionRequest={destination.request}
                  version={local?.status?.version}
                  arch={local?.status?.arch ?? local?.arch}
                  changeTheme={changeTheme}
                  changing={!!themePending || !!verification}
                  changingTheme={themePending}
                  form={form}
                  submit={submit}
                  verification={verification}
                  verify={() => void pollSettings()}
                />
              )
            )}
          </div>
        </div>
        <DesktopPrompt
          updater={updater}
          options={options}
          blocked={
            !cfg ||
            !!error ||
            !!notice ||
            probing ||
            !!themePending ||
            !!verification ||
            !!form.write ||
            !!form.submitted ||
            form.tasks.anyPending ||
            setup.action.busy ||
            Object.values(probes).some((probe) => probe.testing)
          }
          showDownload={() => settings("update")}
        />
      </main>
      <Toast />
    </>
  );
}
createRoot(document.getElementById("root")!).render(<App />);
