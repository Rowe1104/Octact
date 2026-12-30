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
import type { Host, Settings, InboundStatus } from "./bridge/schema.ts";
import { BusyLabel, Spinner, useDelayedFlag } from "./feedback.tsx";
import { applyDocumentLocale, type MessageKey } from "./i18n.ts";
import { useUpdater } from "./update.tsx";
import { SettingsPage } from "./preferences.tsx";
import { Home } from "./home.tsx";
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
    [hosts, list] = useState<Host[]>([]);
  const [error, fail] = useState<{ raw: unknown }>(),
    [probing, busy] = useState(false),
    [notice, notify] = useState<{ raw: unknown }>();
  const [updatedAt, stamp] = useState<number>(),
    [systemLight, match] = useState(
      () => matchMedia("(prefers-color-scheme: light)").matches,
    );
  const theme = cfg?.theme ?? window.octact?.theme ?? "system",
    [themePending, setThemePending] = useState<string>(""),
    [bannerRefreshing, setBannerRefreshing] = useState(false);
  const themeLoading = useDelayedFlag(!!themePending);
  const bannerLoading = useDelayedFlag(bannerRefreshing);
  const pushed = useRef<InboundStatus | undefined>(undefined);
  const closedRef = useRef(false);
  const hasHostsRef = useRef(false);
  const manualProbingRef = useRef(false);
  const bannerBusyRef = useRef(false);
  const themeBusyRef = useRef(false);
  function acceptSettings(data: Settings, previous: InboundStatus | undefined) {
    // A poll already in flight must not roll back a more recent native event.
    save(previous === pushed.current ? data : { ...data, ...pushed.current });
  }
  const epoch = useRef(0),
    manualEpoch = useRef(0),
    revision = useRef(0),
    writeSeq = useRef(0),
    inFlightWrites = useRef(0);
  async function refresh(quiet = false) {
    if (manualProbingRef.current) return;
    const id = ++epoch.current;
    if (!quiet) {
      manualProbingRef.current = true;
      manualEpoch.current = id;
      busy(true);
    }
    try {
      const data = await api("hosts_list", { ping: true });
      if (!closedRef.current && id === epoch.current) {
        list(data);
        hasHostsRef.current = true;
        stamp(Date.now());
        notify(undefined);
      }
    } catch (e) {
      // Silent background probes must not pop error banners over existing data.
      if (
        !closedRef.current &&
        id === epoch.current &&
        (!quiet || !hasHostsRef.current)
      )
        notify({ raw: e });
    } finally {
      if (!quiet && id === manualEpoch.current) {
        manualProbingRef.current = false;
        if (!closedRef.current) busy(false);
      }
    }
  }
  async function pollSettings() {
    if (inFlightWrites.current > 0) return;
    const id = revision.current,
      previous = pushed.current;
    try {
      const data = await api("settings");
      if (
        !closedRef.current &&
        id === revision.current &&
        inFlightWrites.current === 0
      ) {
        acceptSettings(data, previous);
        fail(undefined);
      }
    } catch (e) {
      if (!closedRef.current) fail({ raw: e });
    }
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
    void refresh();
    const timer = setInterval(() => {
      if (!document.hidden) void pollSettings();
    }, 15000);
    return () => {
      closedRef.current = true;
      unsubscribe();
      window.removeEventListener("message", trayChanged);
      clearInterval(timer);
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
    const seq = ++writeSeq.current;
    inFlightWrites.current++;
    revision.current++;
    const previous = pushed.current;
    let staleOverlap = false;
    try {
      const next = await api("settings_update", patch);
      if (!closedRef.current) {
        if (seq === writeSeq.current) {
          acceptSettings(next, previous);
          fail(undefined);
        } else {
          staleOverlap = true;
        }
      }
      if (!patch.theme) void refresh(true);
    } finally {
      inFlightWrites.current = Math.max(0, inFlightWrites.current - 1);
      revision.current++;
      if (staleOverlap && inFlightWrites.current === 0 && !closedRef.current) {
        void pollSettings();
      }
    }
  }
  function changeTheme(nextTheme: string) {
    if (themeBusyRef.current) return;
    themeBusyRef.current = true;
    setThemePending(nextTheme);
    void update({ theme: nextTheme })
      .catch((e) => {
        if (!closedRef.current) notify({ raw: e });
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
      const tasks: Promise<unknown>[] = [refresh()];
      if (error) tasks.push(pollSettings());
      await Promise.all(tasks);
    } finally {
      bannerBusyRef.current = false;
      if (!closedRef.current) setBannerRefreshing(false);
    }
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
            disabled={!cfg || !!themePending}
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
                <button
                  type="button"
                  disabled={bannerRefreshing || probing}
                  aria-busy={bannerRefreshing || probing || undefined}
                  data-pending={bannerRefreshing || probing || undefined}
                  data-loading={bannerLoading || probing || undefined}
                  onClick={() => void retryBanner()}
                >
                  <BusyLabel
                    active={bannerLoading || probing}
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
                  changing={!!themePending}
                  changingTheme={themePending}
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
