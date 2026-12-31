import { useEffect, useRef, useState } from "react";
import { api, Copy, Icon, Modal, describe, useI18n } from "./common.tsx";
import { onUpdate } from "./bridge/native.ts";
import { OptionSwitch, type DesktopOptions } from "./desktop-options.tsx";
import type { UpdateAction, UpdateStatus } from "./bridge/schema.ts";
import { BusyLabel, Spinner, useDelayedFlag } from "./feedback.tsx";
import { describeUpdateError, type Locale } from "./i18n.ts";

export function formatUpdateFailure(err: unknown, locale: Locale) {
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
const CANCEL_TIMEOUT_MS = 10_000;

export function useUpdater() {
  const [status, set] = useState<UpdateStatus>();
  const [deferred, defer] = useState<number>();
  type Request = { action: UpdateAction };
  const [pending, setPending] = useState<Request | null>(null),
    [failure, fail] = useState<{ raw: unknown; cancel?: boolean }>();
  const pendingRef = useRef<Request | null>(null);
  const revisionRef = useRef(-1);
  const mountedRef = useRef(true);
  const pendingAction = pending?.action ?? null;
  const pendingLoading = useDelayedFlag(!!pending);
  function finish() {
    pendingRef.current = null;
    setPending(null);
  }
  function accept(next: UpdateStatus) {
    if (!mountedRef.current || next.revision <= revisionRef.current) return;
    revisionRef.current = next.revision;
    set(next);
    if (next.state !== "downloading" && next.state !== "waiting") {
      if (pendingRef.current?.action === "update_cancel") finish();
      fail((old) => (old?.cancel ? undefined : old));
    }
  }
  useEffect(() => {
    mountedRef.current = true;
    const off = onUpdate(accept);
    void api("update_status")
      .then(accept)
      .catch((e) => {
        if (
          mountedRef.current &&
          revisionRef.current < 0 &&
          !pendingRef.current
        )
          fail({ raw: e });
      });
    return () => {
      mountedRef.current = false;
      pendingRef.current = null;
      off();
    };
  }, []);
  useEffect(() => {
    if (pending?.action !== "update_cancel") return;
    // Bound both the RPC and the wait for its terminal event. Release before
    // reading status so a stalled or stale read cannot trap the cancel button.
    const timer = setTimeout(() => {
      if (pendingRef.current !== pending) return;
      finish();
      fail({ raw: new Error("ERR_TIMEOUT"), cancel: true });
      void api("update_status")
        .then(accept)
        .catch(() => {
          // Keep the timeout visible. Never replay the cancellation.
        });
    }, CANCEL_TIMEOUT_MS);
    return () => clearTimeout(timer);
  }, [pending]);
  async function act(
    action: UpdateAction,
    args: Record<string, unknown> = {},
  ): Promise<boolean> {
    if (pendingRef.current) return false;
    const request = { action };
    pendingRef.current = request;
    setPending(request);
    fail(undefined);
    try {
      const next = await api(action, args);
      // A newer terminal snapshot can arrive after our timeout. Only this
      // request's own completion may release a pending non-cancel action.
      accept(next);
      if (pendingRef.current === request && action !== "update_cancel")
        finish();
      return true;
    } catch (e) {
      if (mountedRef.current && pendingRef.current === request) {
        finish();
        fail({ raw: e, cancel: action === "update_cancel" });
      }
      return false;
    }
  }
  return {
    status,
    deferred: status?.revision === deferred,
    postpone: () => defer(status?.revision),
    pending: !!pending,
    pendingAction,
    pendingLoading,
    cancelling: pendingAction === "update_cancel",
    failure,
    act,
  };
}
export type Updater = ReturnType<typeof useUpdater>;

export function UpdatePanel({
  updater,
  options,
  version,
  arch,
  peers,
}: {
  updater: Updater;
  options: DesktopOptions;
  version?: string;
  arch?: string;
  peers: string[];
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
  const [confirmedRevision, ask] = useState<{
    revision: number;
    peers: string[];
    busy: boolean;
  }>();
  const state = s?.state ?? "idle",
    available = state === "available",
    ready = state === "ready",
    downloading = state === "downloading";
  const linux = document.documentElement.dataset.shell === "linux";
  const reset = s?.rate_limit_reset
    ? new Date(s.rate_limit_reset * 1000).toLocaleString(locale)
    : "";
  const waiting = state === "waiting";
  const busy =
    waiting || state === "checking" || downloading || state === "installing";
  const checkingPending = pendingAction === "update_check";
  const downloadPending = pendingAction === "update_download";
  const openReleasePending = pendingAction === "open_release";
  const openDirPending = pendingAction === "update_open_dir";
  const installPending = pendingAction === "update_install";
  const activity = options.status?.activity;
  const canInstall = activity === "idle" || activity === "busy";
  const confirm =
    ready &&
    canInstall &&
    confirmedRevision?.revision === s?.revision &&
    confirmedRevision?.busy === (activity === "busy")
      ? confirmedRevision
      : undefined;
  useEffect(() => {
    if (!confirm) ask(undefined);
  }, [confirm]);
  const canAdopt = state === "checking" && s?.auto_checking === true;
  const check = () => void act("update_check");
  async function install() {
    if (!confirm) return;
    if (!(await act("update_install", { peers: confirm.peers })))
      options.retry();
    ask(undefined);
  }
  const statusText = waiting
    ? t("update.stateWaiting")
    : ready && s?.error_code === "ERR_UPDATE_PEERS"
      ? t("update.err.ERR_UPDATE_PEERS")
      : state === "idle"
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
    <section
      className="panel"
      id="settings-update"
      tabIndex={-1}
      aria-labelledby="update-heading"
    >
      <div className="between">
        <h2 id="update-heading">
          <Icon name="download" size={19} />
          {t("update.heading")}
        </h2>
        <small>
          Octact {s?.current || version || "—"} · {linux ? "Linux" : "Windows"}{" "}
          / {arch || "—"}
        </small>
      </div>
      <OptionSwitch field="auto_check" options={options} />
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
          {((!busy && !ready) || canAdopt) && (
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
                  {state === "idle" || canAdopt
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
        {ready && !linux && (activity !== "idle" || updater.deferred) && (
          <small role="status">
            {t(
              activity === "idle"
                ? "update.deferred"
                : activity === "busy"
                  ? "update.tasksBusy"
                  : "update.tasksUnknown",
            )}
          </small>
        )}
        {(available ||
          ready ||
          downloading ||
          waiting ||
          state === "error") && (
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
            {(downloading || waiting) && (
              <button
                type="button"
                className="outline"
                disabled={pending}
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
                  <span>
                    {t(waiting ? "update.cancelWait" : "update.cancelDownload")}
                  </span>
                </BusyLabel>
              </button>
            )}
            {ready && (
              <>
                {linux ? (
                  <Copy label={t("update.copyCommand")} value={s?.command} />
                ) : (
                  <>
                    {!updater.deferred && (
                      <button
                        type="button"
                        disabled={pending}
                        onClick={updater.postpone}
                      >
                        {t("update.restartLater")}
                      </button>
                    )}
                    <button
                      type="button"
                      className="primary"
                      disabled={pending || !canInstall}
                      aria-busy={installPending || undefined}
                      data-pending={installPending || undefined}
                      data-loading={
                        (installPending && pendingLoading) || undefined
                      }
                      onClick={() =>
                        s &&
                        ask({
                          revision: s.revision,
                          peers,
                          busy: activity === "busy",
                        })
                      }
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
                  </>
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
      {confirm && (
        <Modal
          title={t("update.confirmTitle")}
          busy={installPending}
          close={() => ask(undefined)}
        >
          <p>
            {t(
              !confirm.peers.length
                ? "update.confirmBody"
                : confirm.peers.length === 1
                  ? "update.confirmBodyOne"
                  : "update.confirmBodyMany",
              {
                count: confirm.peers.length,
              },
            )}
          </p>
          {confirm.busy && <p>{t("update.tasksBusy")}</p>}
          <div className="actions">
            <button
              type="button"
              disabled={installPending}
              onClick={() => ask(undefined)}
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
