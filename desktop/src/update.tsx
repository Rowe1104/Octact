import { useEffect, useRef, useState } from "react";
import { api, Copy, Icon, Modal, describe, useI18n } from "./common.tsx";
import { onUpdate } from "./bridge/native.ts";
import type { UpdateAction, UpdateStatus } from "./bridge/schema.ts";
import { BusyLabel, Spinner, useDelayedFlag } from "./feedback.tsx";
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
  const [pendingAction, setPendingAction] = useState<UpdateAction | null>(null),
    [cancelling, setCancelling] = useState(false),
    [failure, fail] = useState<{ raw: unknown }>();
  const pendingRef = useRef<UpdateAction | null>(null);
  const mountedRef = useRef(true);
  const pendingLoading = useDelayedFlag(!!pendingAction);
  function accept(next: UpdateStatus) {
    set((old) => (old && old.revision > next.revision ? old : next));
    if (next.state !== "downloading") {
      setCancelling(false);
    }
  }
  useEffect(() => {
    mountedRef.current = true;
    const off = onUpdate(accept);
    void api("update_status")
      .then((next) => {
        if (!mountedRef.current) return;
        fail(undefined);
        accept(next);
      })
      .catch((e) => {
        if (mountedRef.current) fail({ raw: e });
      });
    return () => {
      mountedRef.current = false;
      off();
    };
  }, []);
  async function act(action: UpdateAction): Promise<boolean> {
    if (pendingRef.current) return false;
    pendingRef.current = action;
    setPendingAction(action);
    if (action === "update_cancel") setCancelling(true);
    fail(undefined);
    try {
      const next = await api(action);
      if (mountedRef.current) accept(next);
      return true;
    } catch (e) {
      if (mountedRef.current) {
        if (action === "update_cancel") setCancelling(false);
        fail({ raw: e });
      }
      return false;
    } finally {
      pendingRef.current = null;
      if (mountedRef.current) setPendingAction(null);
    }
  }
  return {
    status,
    pending: !!pendingAction,
    pendingAction,
    pendingLoading,
    cancelling,
    failure,
    act,
  };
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
  const {
    status: s,
    pending,
    pendingAction,
    pendingLoading,
    cancelling,
    failure,
    act,
  } = updater;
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
  const checkingPending = pendingAction === "update_check";
  const downloadPending = pendingAction === "update_download";
  const openReleasePending = pendingAction === "open_release";
  const openDirPending = pendingAction === "update_open_dir";
  const installPending = pendingAction === "update_install";
  const check = () => void act("update_check");
  async function install() {
    const ok = await act("update_install");
    if (!ok) ask(false);
  }
  const statusText =
    state === "idle"
      ? t("update.stateIdle")
      : state === "checking"
        ? t("update.stateChecking")
        : state === "up_to_date"
          ? t("update.stateUpToDate")
          : state === "ahead"
            ? t("update.stateAhead", { latest: s?.latest ?? "" })
            : available
              ? t("update.stateAvailable", { latest: s?.latest ?? "" })
              : downloading
                ? t("update.stateDownloading", { latest: s?.latest ?? "" })
                : ready
                  ? t(linux ? "update.stateReadyDeb" : "update.stateReady")
                  : state === "installing"
                    ? t("update.stateInstalling")
                    : describeUpdateError(s?.error_code, locale);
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
              "update-status-inline" +
              (ready || state === "up_to_date"
                ? " yes"
                : state === "error" && s?.error_code !== "ERR_CANCELLED"
                  ? " bad"
                  : "")
            }
          >
            {busy && <Spinner size={14} />}
            <span>{statusText}</span>
          </span>
          {!busy && !available && !ready && (
            <button
              type="button"
              className="outline"
              disabled={pending}
              aria-busy={checkingPending || undefined}
              data-pending={checkingPending || undefined}
              data-loading={(checkingPending && pendingLoading) || undefined}
              onClick={check}
            >
              <BusyLabel
                active={checkingPending && pendingLoading}
                busy={
                  <>
                    <Spinner size={16} />
                    <span>{t("update.stateChecking")}</span>
                  </>
                }
              >
                <Icon name="refresh" />
                <span>
                  {state === "idle"
                    ? t("update.check")
                    : state === "error"
                      ? t("update.retry")
                      : t("update.recheck")}
                </span>
              </BusyLabel>
            </button>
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
              <button
                type="button"
                className="primary"
                disabled={pending}
                aria-busy={downloadPending || undefined}
                data-pending={downloadPending || undefined}
                data-loading={(downloadPending && pendingLoading) || undefined}
                onClick={() => void act("update_download")}
              >
                <BusyLabel
                  active={downloadPending && pendingLoading}
                  busy={
                    <>
                      <Spinner size={16} />
                      <span>{t("update.startingDownload")}</span>
                    </>
                  }
                >
                  <Icon name="download" />
                  <span>{t("update.download")}</span>
                </BusyLabel>
              </button>
            )}
            {(available || state === "error") && (
              <button
                type="button"
                className="outline"
                disabled={pending}
                aria-busy={openReleasePending || undefined}
                data-pending={openReleasePending || undefined}
                data-loading={
                  (openReleasePending && pendingLoading) || undefined
                }
                onClick={() => void act("open_release")}
              >
                <BusyLabel
                  active={openReleasePending && pendingLoading}
                  busy={
                    <>
                      <Spinner size={16} />
                      <span>{t("common.opening")}</span>
                    </>
                  }
                >
                  <Icon name="arrow" />
                  <span>{t("update.openRelease")}</span>
                </BusyLabel>
              </button>
            )}
            {downloading && (
              <button
                type="button"
                className="outline"
                disabled={pending || cancelling}
                aria-busy={cancelling || undefined}
                data-pending={cancelling || undefined}
                data-loading={cancelling || undefined}
                onClick={() => void act("update_cancel")}
              >
                <BusyLabel
                  active={cancelling}
                  busy={
                    <>
                      <Spinner size={16} />
                      <span>{t("update.cancelling")}</span>
                    </>
                  }
                >
                  <Icon name="close" />
                  <span>{t("update.cancelDownload")}</span>
                </BusyLabel>
              </button>
            )}
            {ready && (
              <>
                {linux ? (
                  <Copy label={t("update.copyCommand")} value={s?.command} />
                ) : (
                  <button
                    type="button"
                    className="primary"
                    disabled={pending}
                    aria-busy={installPending || undefined}
                    data-pending={installPending || undefined}
                    data-loading={
                      (installPending && pendingLoading) || undefined
                    }
                    onClick={() => (peers ? ask(true) : void install())}
                  >
                    <BusyLabel
                      active={installPending && pendingLoading}
                      busy={
                        <>
                          <Spinner size={16} />
                          <span>{t("update.starting")}</span>
                        </>
                      }
                    >
                      <Icon name="refresh" />
                      <span>{t("update.installRestart")}</span>
                    </BusyLabel>
                  </button>
                )}
                <button
                  type="button"
                  className="outline"
                  disabled={pending}
                  aria-busy={openDirPending || undefined}
                  data-pending={openDirPending || undefined}
                  data-loading={(openDirPending && pendingLoading) || undefined}
                  onClick={() => void act("update_open_dir")}
                >
                  <BusyLabel
                    active={openDirPending && pendingLoading}
                    busy={
                      <>
                        <Spinner size={16} />
                        <span>{t("common.opening")}</span>
                      </>
                    }
                  >
                    <Icon name="arrow" />
                    <span>{t("update.openDir")}</span>
                  </BusyLabel>
                </button>
                <button
                  type="button"
                  disabled={pending}
                  aria-busy={checkingPending || undefined}
                  data-pending={checkingPending || undefined}
                  data-loading={
                    (checkingPending && pendingLoading) || undefined
                  }
                  onClick={check}
                >
                  <BusyLabel
                    active={checkingPending && pendingLoading}
                    busy={
                      <>
                        <Spinner size={14} />
                        <span>{t("update.stateChecking")}</span>
                      </>
                    }
                  >
                    {t("update.recheck")}
                  </BusyLabel>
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
        <Modal
          title={t("update.confirmTitle")}
          busy={installPending}
          close={() => ask(false)}
        >
          <p>
            {t(
              peers === 1 ? "update.confirmBodyOne" : "update.confirmBodyMany",
              {
                count: peers,
              },
            )}
          </p>
          <div className="actions">
            <button
              type="button"
              disabled={installPending}
              onClick={() => ask(false)}
            >
              {t("common.cancel")}
            </button>
            <button
              type="button"
              className="primary"
              disabled={installPending}
              aria-busy={installPending || undefined}
              data-pending={installPending || undefined}
              data-loading={(installPending && pendingLoading) || undefined}
              onClick={() => void install()}
            >
              <BusyLabel
                active={installPending && pendingLoading}
                busy={
                  <>
                    <Spinner size={14} />
                    <span>{t("update.starting")}</span>
                  </>
                }
              >
                {t("update.confirmInstall")}
              </BusyLabel>
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}
