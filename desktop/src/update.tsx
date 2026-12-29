import { useEffect, useState } from "react";
import { api, Btn, Copy, Icon, Modal, describe, useI18n } from "./common.tsx";
import { onUpdate } from "./bridge/native.ts";
import type { UpdateAction, UpdateStatus } from "./bridge/schema.ts";
import { describeUpdateError, type Locale } from "./i18n.ts";

function formatUpdateFailure(err: unknown, locale: Locale) {
  return err instanceof Error && err.message.startsWith("ERR_UPDATE_")
    ? describeUpdateError(err.message, locale)
    : describe(err, locale);
}

function size(bytes: number) {
  if (bytes < 1024) return bytes + " B";
  if (bytes < 1048576) return (bytes / 1024).toFixed(1) + " KB";
  return (bytes / 1048576).toFixed(1) + " MB";
}

// Keep one subscription across page changes. An action reply can arrive
// after a newer progress event from the worker.
export function useUpdater() {
  const [status, set] = useState<UpdateStatus>();
  const [pending, busy] = useState(false),
    [failure, fail] = useState<{ raw: unknown }>();
  function accept(next: UpdateStatus) {
    set((old) => (old && old.revision > next.revision ? old : next));
  }
  useEffect(() => {
    const off = onUpdate(accept);
    void api("update_status")
      .then((next) => {
        fail(undefined);
        accept(next);
      })
      .catch((e) => fail({ raw: e }));
    return off;
  }, []);
  async function act(action: UpdateAction) {
    if (pending) return;
    busy(true);
    fail(undefined);
    try {
      accept(await api(action));
    } catch (e) {
      fail({ raw: e });
    } finally {
      busy(false);
    }
  }
  return { status, pending, failure, act };
}
export type Updater = ReturnType<typeof useUpdater>;

export function UpdatePanel({
  updater,
  version,
  arch,
  peers,
}: {
  updater: Updater;
  version?: string;
  arch?: string;
  peers: number;
}) {
  const { locale, t } = useI18n();
  const { status: s, pending, failure, act } = updater;
  const [confirm, ask] = useState(false);
  const state = s?.state ?? "idle",
    available = state === "available",
    ready = state === "ready",
    downloading = state === "downloading";
  const linux = document.documentElement.dataset.shell === "linux";
  const reset = s?.rate_limit_reset
    ? new Date(s.rate_limit_reset * 1000).toLocaleString(locale)
    : "";
  const busy = state === "checking" || downloading || state === "installing";
  const check = () => void act("update_check");
  const install = () => {
    ask(false);
    void act("update_install");
  };
  return (
    <section className="panel" id="settings-update">
      <div className="between">
        <h2>
          <Icon name="download" size={19} />
          {t("update.heading")}
        </h2>
        <small>
          Octact {s?.current || version || "—"} · {linux ? "Linux" : "Windows"}{" "}
          / {arch || "—"}
        </small>
      </div>
      <div className="update-body">
        <div className="between">
          <span
            role="status"
            className={
              ready || state === "up_to_date"
                ? "yes"
                : state === "error" && s?.error_code !== "ERR_CANCELLED"
                  ? "bad"
                  : ""
            }
          >
            {state === "idle" && t("update.stateIdle")}
            {state === "checking" && t("update.stateChecking")}
            {state === "up_to_date" && t("update.stateUpToDate")}
            {state === "ahead" &&
              t("update.stateAhead", { latest: s?.latest ?? "" })}
            {available &&
              t("update.stateAvailable", { latest: s?.latest ?? "" })}
            {downloading &&
              t("update.stateDownloading", { latest: s?.latest ?? "" })}
            {ready && t(linux ? "update.stateReadyDeb" : "update.stateReady")}
            {state === "installing" && t("update.stateInstalling")}
            {state === "error" && describeUpdateError(s?.error_code, locale)}
          </span>
          {!busy && !available && !ready && (
            <Btn
              icon="refresh"
              className="outline"
              disabled={pending}
              onClick={check}
            >
              {state === "idle"
                ? t("update.check")
                : state === "error"
                  ? t("update.retry")
                  : t("update.recheck")}
            </Btn>
          )}
        </div>
        {s && (available || downloading || ready) && (
          <>
            <div className="update-asset">
              <span>{s.asset_name}</span>
              <small>
                {s.total_bytes ? size(s.total_bytes) : t("update.sizePending")}
              </small>
            </div>
            {available && (
              <>
                <div className="update-hash">
                  SHA-256 <code>{s.sha256}</code>
                </div>
                {s.release_notes && (
                  <details>
                    <summary>{t("update.releaseNotes")}</summary>
                    <pre tabIndex={0}>{s.release_notes}</pre>
                  </details>
                )}
              </>
            )}
            {s.immutable_unverified && (
              <div className="update-warning">
                {t(
                  ready
                    ? "update.immutablePrefixReady"
                    : "update.immutablePrefixAvailable",
                )}
                {t("update.immutableWarning")}
                {reset && <div>{t("update.resetTime", { time: reset })}</div>}
              </div>
            )}
            {downloading && (
              <div className="update-progress">
                <progress
                  aria-label={t("update.progressAria")}
                  max={100}
                  value={s.total_bytes ? s.percent : undefined}
                />
                <div className="between">
                  <span>
                    {size(s.downloaded_bytes)}
                    {s.total_bytes ? " / " + size(s.total_bytes) : ""}
                  </span>
                  <span>{size(s.bytes_per_sec)}/s</span>
                  <b>
                    {s.total_bytes ? s.percent + "%" : t("update.unknownTotal")}
                  </b>
                </div>
              </div>
            )}
            {ready && linux && (
              <>
                <small>{t("update.aptHint")}</small>
                <code className="apt-command" tabIndex={0}>
                  {s.command}
                </code>
              </>
            )}
          </>
        )}
        {state === "error" && s?.error_code === "ERR_LIMIT" && reset && (
          <small>{t("update.resetTime", { time: reset })}</small>
        )}
        {(available || ready || downloading || state === "error") && (
          <div className="row update-actions">
            {available && (
              <Btn
                icon="download"
                className="primary"
                disabled={pending}
                onClick={() => act("update_download")}
              >
                {t("update.download")}
              </Btn>
            )}
            {(available || state === "error") && (
              <Btn
                icon="arrow"
                className="outline"
                disabled={pending}
                onClick={() => act("open_release")}
              >
                {t("update.openRelease")}
              </Btn>
            )}
            {downloading && (
              <Btn
                icon="close"
                className="outline"
                disabled={pending}
                onClick={() => act("update_cancel")}
              >
                {t("update.cancelDownload")}
              </Btn>
            )}
            {ready && (
              <>
                {linux ? (
                  <Copy label={t("update.copyCommand")} value={s?.command} />
                ) : (
                  <Btn
                    icon="refresh"
                    className="primary"
                    disabled={pending}
                    onClick={() => (peers ? ask(true) : install())}
                  >
                    {t("update.installRestart")}
                  </Btn>
                )}
                <Btn
                  icon="arrow"
                  className="outline"
                  disabled={pending}
                  onClick={() => act("update_open_dir")}
                >
                  {t("update.openDir")}
                </Btn>
                <button type="button" disabled={pending} onClick={check}>
                  {t("update.recheck")}
                </button>
              </>
            )}
          </div>
        )}
        {failure && (
          <p role="alert">{formatUpdateFailure(failure.raw, locale)}</p>
        )}
      </div>
      {confirm && ready && (
        <Modal title={t("update.confirmTitle")} close={() => ask(false)}>
          <p>
            {t(
              peers === 1 ? "update.confirmBodyOne" : "update.confirmBodyMany",
              {
                count: peers,
              },
            )}
          </p>
          <div className="actions">
            <button type="button" onClick={() => ask(false)}>
              {t("common.cancel")}
            </button>
            <button type="button" className="primary" onClick={install}>
              {t("update.confirmInstall")}
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}
