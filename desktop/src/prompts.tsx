import { useEffect, useRef, useState } from "react";
import { Btn, Icon, describe, toast, useI18n } from "./common.tsx";
import type { DesktopOptions } from "./desktop-options.tsx";
import { BusyButton } from "./feedback.tsx";
import { nextPrompt, releaseSummary } from "./prompt-core.ts";
import { formatUpdateFailure, type Updater } from "./update.tsx";

const QUIET_MS = 5000;

function canShow() {
  // Tab may pass through search and form fields on the way to a visible
  // prompt. Actual input still dismisses it. Never launch while editing.
  return (
    !document.hidden &&
    document.hasFocus() &&
    !document.querySelector(
      'dialog[open], .toast, [data-editing], header [aria-busy="true"], .scroll [aria-busy="true"], aside [aria-busy="true"]',
    ) &&
    (!!document.querySelector(".desktop-prompt") ||
      !document.activeElement?.matches(
        'input:not([type="checkbox"]), textarea, select, [contenteditable="true"]',
      ))
  );
}

// Don't take focus. A visible card remains reachable as the pointer approaches
// it or Tab moves towards it. Suspend it while the user edits or leaves.
function useForegroundIdle(blocked: boolean) {
  const [idle, setIdle] = useState(false);
  useEffect(() => {
    if (blocked) {
      setIdle(false);
      return;
    }
    let timer: number | undefined;
    let shown = false;
    function reset() {
      shown = false;
      setIdle(false);
      clearTimeout(timer);
      timer = undefined;
      if (canShow())
        timer = window.setTimeout(() => {
          timer = undefined;
          if (canShow()) {
            shown = true;
            setIdle(true);
          }
        }, QUIET_MS);
    }
    function sync() {
      if (!canShow() || (!shown && !timer)) reset();
    }
    function activity(event: Event) {
      if (
        event.target instanceof Element &&
        event.target.closest(".desktop-prompt")
      )
        return;
      if (
        shown &&
        (event.type === "pointermove" ||
          event.type === "wheel" ||
          event.type === "pointerdown" ||
          (event instanceof KeyboardEvent &&
            ["Tab", "Shift"].includes(event.key)))
      )
        return;
      reset();
    }
    // Reclaim space only after click dispatch. Removing the prompt on
    // pointerdown can move a scrolled target between press and release.
    const events = [
      "pointerdown",
      "click",
      "pointermove",
      "keydown",
      "wheel",
      "input",
    ];
    const observer = new MutationObserver(sync);
    observer.observe(document.body, {
      subtree: true,
      childList: true,
      attributes: true,
      attributeFilter: ["open", "aria-busy", "data-editing"],
    });
    for (const event of events)
      document.addEventListener(event, activity, true);
    document.addEventListener("visibilitychange", reset);
    document.addEventListener("focusin", sync);
    document.addEventListener("focusout", sync);
    window.addEventListener("focus", reset);
    window.addEventListener("blur", reset);
    reset();
    return () => {
      observer.disconnect();
      clearTimeout(timer);
      for (const event of events)
        document.removeEventListener(event, activity, true);
      document.removeEventListener("visibilitychange", reset);
      document.removeEventListener("focusin", sync);
      document.removeEventListener("focusout", sync);
      window.removeEventListener("focus", reset);
      window.removeEventListener("blur", reset);
    };
  }, [blocked]);
  return idle && !blocked;
}

export function DesktopPrompt({
  updater,
  options,
  blocked,
  showDownload,
}: {
  updater: Updater;
  options: DesktopOptions;
  blocked: boolean;
  showDownload: () => void;
}) {
  const { t, locale } = useI18n();
  const { status, tasks } = options;
  const [claimed, claim] = useState<"star" | "auto_check">();
  const [dismissed, dismiss] = useState(false);
  // Do not chain invitations after another card or replay a failed claim.
  const attempted = useRef(false);
  const presented = useRef(false);
  const kind = nextPrompt(status, updater.status, claimed);
  const idle = useForegroundIdle(
    blocked ||
      tasks.pending("autostart") ||
      tasks.pending("read") ||
      (tasks.pending("auto_check") && kind !== "auto_check") ||
      (tasks.pending("github") && kind !== "star") ||
      (updater.pending && updater.pendingAction !== "open_release") ||
      (!kind && !tasks.pending("claim")) ||
      (kind === "star" && options.visited) ||
      (kind === "auto_check" && options.choseUpdates) ||
      (kind !== "update" && dismissed),
  );
  const latest = updater.status?.latest ?? "";
  const update = kind === "update";
  const star = kind === "star";
  useEffect(() => {
    if (presented.current && (!kind || !idle || kind !== claimed))
      dismiss(true);
    if (!kind || !idle || !canShow()) return;
    if (kind === "update") {
      attempted.current = true;
      return;
    }
    if (kind === claimed) presented.current = true;
    if (attempted.current || tasks.anyPending || updater.pending) return;
    attempted.current = true;
    // Only this request can earn the right to show a consumed prompt.
    // The push with its flag cleared can arrive before the reply.
    void tasks.run("claim", async ({ isCurrent }) => {
      await options.write("claim_prompt", { kind });
      if (isCurrent()) claim(kind);
    });
  }, [kind, idle, claimed, tasks.anyPending, updater.pending]);

  if (!idle || !kind || (!update && (dismissed || claimed !== kind)))
    return null;

  const pending =
    tasks.pending("snooze") ||
    tasks.pending("auto_check") ||
    tasks.pending("github") ||
    updater.pending;
  const title = update
    ? t("update.stateAvailable", { latest })
    : star
      ? t("settings.about")
      : t("settings.optIn");
  const message = update
    ? releaseSummary(updater.status?.release_notes) ||
      t("update.summaryFallback")
    : t(star ? "settings.starInvite" : "settings.autoCheckHint");
  function close() {
    if (pending) return;
    if (!update) {
      dismiss(true);
      return;
    }
    void tasks.run("snooze", () =>
      options.write("snooze_update", { version: latest }),
    );
  }
  async function open() {
    const result = await options.open();
    dismiss(true);
    if (result.error) toast({ raw: result.error });
  }
  const error = tasks.error(update ? "snooze" : "auto_check");
  return (
    <section
      className="desktop-prompt"
      aria-labelledby="prompt-heading"
      data-kind={kind}
      onKeyDown={(event) => {
        if (event.key === "Escape") close();
      }}
    >
      <div className="prompt-heading">
        <Icon name={star ? "star" : "download"} size={18} />
        <h2 id="prompt-heading" aria-live="polite">
          {title}
        </h2>
        <Btn
          icon="close"
          title={t(update ? "update.snooze" : "common.close")}
          disabled={pending}
          onClick={close}
        />
      </div>
      <p>{message}</p>
      {update && updater.status?.immutable_unverified && (
        <small className="update-warning">{t("update.immutableWarning")}</small>
      )}
      {update && updater.failure && (
        <small role="alert">
          {formatUpdateFailure(updater.failure.raw, locale)}
        </small>
      )}
      {!star && error && (
        <small role="alert">{describe(error.raw, locale)}</small>
      )}
      <div className="row prompt-actions">
        {update && (
          <BusyButton
            className="release-notes"
            disabled={pending}
            pending={updater.pendingAction === "open_release"}
            loading={
              updater.pendingLoading && updater.pendingAction === "open_release"
            }
            icon={<Icon name="external" />}
            onClick={() => void updater.act("open_release")}
          >
            {t("update.notes")}
          </BusyButton>
        )}
        <BusyButton
          disabled={pending}
          pending={tasks.pending("snooze")}
          loading={tasks.loading("snooze")}
          busyLabel={t("common.saving")}
          onClick={close}
        >
          {t(
            update
              ? "update.later"
              : star
                ? "settings.neverRemind"
                : "settings.keepManual",
          )}
        </BusyButton>
        <BusyButton
          className="primary"
          disabled={pending}
          pending={tasks.pending(star ? "github" : "auto_check")}
          loading={tasks.loading(star ? "github" : "auto_check")}
          busyLabel={t(star ? "common.opening" : "common.saving")}
          icon={star ? <Icon name="external" /> : undefined}
          onClick={() => {
            if (star) void open();
            else if (update) {
              showDownload();
              void updater.act("update_download");
            } else void options.change("auto_check", true);
          }}
        >
          {t(
            update
              ? "update.now"
              : star
                ? "settings.visitGitHub"
                : "settings.enable",
          )}
        </BusyButton>
      </div>
    </section>
  );
}
