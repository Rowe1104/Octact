import { useEffect, useRef, useState } from "react";
import { api, Banner, Copy, describe, Icon, useI18n } from "./common.tsx";
import { onPreferences } from "./bridge/native.ts";
import type { Preferences, PreferenceAction, Args } from "./bridge/schema.ts";
import {
  BusyButton,
  Spinner,
  useDelayedFlag,
  useTaskRunner,
} from "./feedback.tsx";

type Toggle = "autostart" | "auto_check";
const project = "https://github.com/Rowe1104/Octact";

// Native preferences have their own revision and lifetime. Neither writes nor
// readbacks go through the editable network settings form.
export function useDesktopOptions() {
  const [snapshot, set] = useState<Preferences>();
  const [readError, fail] = useState<{ raw: unknown }>();
  const [restoring, restore] = useState(true);
  const [visited, setVisited] = useState(false);
  const [choseUpdates, setChoseUpdates] = useState(false);
  const current = useRef<Preferences | undefined>(undefined);
  const mounted = useRef(true);
  const sequence = useRef(0);
  const tasks = useTaskRunner();

  function accept(next: Preferences) {
    if (
      !mounted.current ||
      (current.current && next.revision <= current.current.revision)
    )
      return;
    current.current = next;
    set(next);
    fail(undefined);
    restore(false);
  }
  async function read() {
    const id = ++sequence.current;
    const previous = current.current;
    try {
      const next = await api("preferences_status");
      accept(next);
      if (mounted.current && id === sequence.current) {
        if (
          current.current === previous &&
          next.revision !== previous?.revision
        )
          throw Error("ERR_LOCAL_API");
        fail(undefined);
        restore(false);
      }
    } catch (raw) {
      if (
        mounted.current &&
        id === sequence.current &&
        current.current === previous
      ) {
        fail({ raw });
        restore(false);
      }
    }
  }
  useEffect(() => {
    mounted.current = true;
    const off = onPreferences(accept);
    function resume() {
      if (document.hidden || !document.hasFocus()) return;
      restore(true);
      void read();
    }
    void read();
    window.addEventListener("focus", resume);
    document.addEventListener("visibilitychange", resume);
    return () => {
      mounted.current = false;
      off();
      window.removeEventListener("focus", resume);
      document.removeEventListener("visibilitychange", resume);
    };
  }, []);
  async function write(
    op: Exclude<PreferenceAction, "preferences_status">,
    args: Args = {},
  ) {
    try {
      const next = await api(op, args);
      accept(next);
      return next;
    } catch (error) {
      // Even an unsuccessful launch or timeout may have consumed a prompt.
      await read();
      throw error;
    }
  }
  function change(field: Toggle, enabled: boolean) {
    return tasks.run(field, async () => {
      const next = await write(
        field === "autostart" ? "set_autostart" : "set_auto_check",
        { enabled },
      );
      await read();
      if ((current.current ?? next)[field] !== enabled)
        throw Error("ERR_PREFERENCES");
      if (field === "auto_check") setChoseUpdates(true);
    });
  }
  return {
    snapshot,
    status: readError || restoring ? undefined : snapshot,
    readError,
    tasks,
    change,
    write,
    visited,
    choseUpdates,
    retry: () => void tasks.run("read", read),
    open: () =>
      tasks.run("github", async () => {
        try {
          return await write("open_github");
        } finally {
          setVisited(true);
        }
      }),
  };
}

export type DesktopOptions = ReturnType<typeof useDesktopOptions>;

export function OptionSwitch({
  field,
  options,
}: {
  field: Toggle;
  options: DesktopOptions;
}) {
  const { t, locale } = useI18n();
  const { tasks, status, snapshot, readError } = options;
  const startup = field === "autostart";
  const title = t(startup ? "settings.startup" : "settings.autoCheck");
  const access = startup && status?.autostart_access;
  const storageError = !startup && status?.storage_error;
  const blocked = !!storageError || (!!access && access !== "ok");
  const pending = tasks.pending(field);
  const reading = !status && !readError;
  const showReading = useDelayedFlag(reading);
  const error = tasks.error(field);
  return (
    <div className="desktop-option">
      <div
        className="desktop-switch"
        title={startup && !blocked ? t("settings.startupHint") : undefined}
      >
        <div>
          <label htmlFor={field}>{title}</label>
          <small id={field + "-hint"}>
            {storageError
              ? t(
                  storageError === "ERR_PREFERENCES_WRITE"
                    ? "settings.preferencesWriteFailed"
                    : "settings.preferencesDamaged",
                )
              : blocked
                ? t(
                    access === "unknown"
                      ? "settings.unknown"
                      : access === "denied"
                        ? "settings.denied"
                        : "settings.unsupported",
                  )
                : t(
                    startup ? "settings.startupHint" : "settings.autoCheckHint",
                  )}
          </small>
        </div>
        <div className="row">
          {(tasks.loading(field) || showReading) && (
            <span
              role="status"
              aria-label={t(reading ? "settings.verifying" : "common.saving")}
            >
              <Spinner size={14} />
            </span>
          )}
          <input
            type="checkbox"
            role="switch"
            aria-describedby={field + "-hint"}
            id={field}
            checked={!!snapshot?.[field]}
            disabled={!status || blocked || pending}
            aria-busy={pending || reading || undefined}
            onChange={(e) => void options.change(field, e.target.checked)}
          />
        </div>
      </div>
      {error && (
        <Banner alert close={() => tasks.clearError(field)}>
          {t("settings.saveFailed")} {describe(error.raw, locale)}
        </Banner>
      )}
      {((startup && access === "unknown") || readError || storageError) && (
        <div className="row">
          {storageError && <small role="alert">{storageError}</small>}
          {readError && (
            <small role="alert">
              {t("settings.readFailed")} {describe(readError.raw, locale)}
            </small>
          )}
          <BusyButton
            pending={tasks.pending("read")}
            loading={tasks.loading("read")}
            busyLabel={t("settings.verifying")}
            onClick={options.retry}
          >
            {t("settings.retryRead")}
          </BusyButton>
        </div>
      )}
    </div>
  );
}

export function About({ options }: { options: DesktopOptions }) {
  const { t, locale } = useI18n();
  const error = options.tasks.error("github");
  return (
    <section id="settings-about" className="panel">
      <h2>
        <Icon name="star" size={19} />
        {t("settings.about")}
      </h2>
      <div className="about-content">
        <p>{t("settings.starInvite")}</p>
        <div className="row project-links">
          <BusyButton
            className="outline"
            pending={options.tasks.pending("github")}
            loading={options.tasks.loading("github")}
            icon={<Icon name="external" />}
            busyLabel={t("common.opening")}
            onClick={() => void options.open()}
          >
            {t("settings.star")}
          </BusyButton>
          <Copy label={t("settings.copyLink")} value={project} />
        </div>
        {error && (
          <Banner alert close={() => options.tasks.clearError("github")}>
            {describe(error.raw, locale)}
          </Banner>
        )}
      </div>
    </section>
  );
}
