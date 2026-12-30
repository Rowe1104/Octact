import { useLayoutEffect, useRef, type RefObject } from "react";
import { Icon, useI18n } from "./common.tsx";
import {
  formatHostConnectionLabels,
  type Host,
  type HostProbeState,
} from "./host-probe.ts";

export function HostConnection({
  h,
  probe,
  onTest,
}: {
  h: Host;
  probe?: HostProbeState;
  onTest?: () => void;
}) {
  const { locale, t } = useI18n();
  const view = formatHostConnectionLabels(h, probe, locale);
  const { summary, testing, waiting } = view;
  const showLatency = summary.kind === "remote" || summary.kind === "local";
  const localError = probe?.outcome === "local-error";
  const hidePrevious = localError && !probe.refreshed;

  return (
    <div className="stats host-stats">
      <span className="host-facts">
        <span className="host-state">
          <i className={h.online ? "online" : ""} />
          {view.statusLabel}
        </span>
        {summary.kind === "local" && (
          <small className="tag local">{t("common.local")}</small>
        )}
        {summary.kind === "remote" && !hidePrevious && (
          <>
            <small
              className={"tag scope-" + summary.scope}
              title={view.scopeTitle}
            >
              {view.scopeLabel}
            </small>
            {summary.protocol && (
              <small
                className={"tag proto-" + summary.protocol}
                title={view.protocolTitle}
              >
                {view.protocolLabel}
              </small>
            )}
            {view.routeLabel && (
              <small className="tag route-path" title={view.routeTitle}>
                {view.routeLabel}
              </small>
            )}
          </>
        )}
        {summary.kind === "offline" && !hidePrevious && (
          <small
            className="bad host-error"
            role={probe?.outcome === "error" ? "alert" : undefined}
            title={view.offlineTitle}
          >
            {view.offlineText}
          </small>
        )}
      </span>
      <span className="host-metrics">
        <span
          className="host-readout"
          data-wait-sizer={view.waitingText}
          data-latency-sizer={
            showLatency && !hidePrevious ? view.latencyText : undefined
          }
        >
          {waiting ? (
            <span className="host-waiting" role="status" aria-live="polite">
              <span className="host-waiting-dot" aria-hidden="true" />
              {view.waitingText}
            </span>
          ) : (
            showLatency &&
            !hidePrevious && (
              <small
                className={"host-latency " + summary.latencyTone}
                title={view.latencyTitle}
                aria-label={
                  summary.latencyMs === undefined
                    ? view.latencyTitle
                    : undefined
                }
              >
                {view.latencyText}
              </small>
            )
          )}
        </span>
        {onTest && (
          <button
            type="button"
            className={
              "host-probe" +
              (testing ? " testing" : "") +
              (waiting ? " waiting" : "")
            }
            aria-disabled={testing || undefined}
            aria-busy={testing || undefined}
            title={view.probeTooltip}
            aria-label={view.probeAria}
            onClick={(e) => {
              e.stopPropagation();
              if (!testing) onTest();
            }}
          >
            {waiting ? (
              <span className="probe-spinner" aria-hidden="true">
                <Icon name="spinner" size={14} />
              </span>
            ) : (
              <Icon name="bolt" size={14} />
            )}
          </button>
        )}
      </span>
      {localError && (
        <small className="bad host-error local-probe-error" role="alert">
          {probe.refreshed && t("hosts.listObservation") + " · "}
          {probe.errorRaw instanceof Error &&
          probe.errorRaw.message === "ERR_BUSY"
            ? t("hosts.localBusy")
            : t("hosts.localFailure")}
        </small>
      )}
    </div>
  );
}

export function HostCard({
  h,
  statusFilter,
  probe,
  open,
  onTest,
}: {
  h: Host;
  statusFilter: RefObject<HTMLSelectElement | null>;
  probe?: HostProbeState;
  open: () => void;
  onTest: (nodeId: string) => void;
}) {
  const { t } = useI18n();
  const testing = !!probe?.testing;
  const card = useRef<HTMLElement>(null);
  useLayoutEffect(() => {
    const el = card.current;
    return () => {
      // React still has the focused element attached during layout cleanup.
      if (el?.contains(document.activeElement)) statusFilter.current?.focus();
    };
  }, [statusFilter]);
  return (
    <article
      ref={card}
      onClick={(e) => {
        if ((e.target as Element).closest("button")) return;
        e.currentTarget.querySelector<HTMLButtonElement>(".host-open")?.focus();
        open();
      }}
      className={"panel host" + (testing ? " host-testing" : "")}
      data-host-id={h.node_id}
    >
      <button
        type="button"
        className="host-open"
        onClick={open}
        aria-label={t("hosts.cardAria", { alias: h.alias })}
      >
        <span className="row host-head">
          <span className={"tile " + (h.os ?? "")}>
            <Icon
              name={
                h.os === "linux"
                  ? "linux"
                  : h.os === "windows"
                    ? "windows"
                    : "hosts"
              }
              size={21}
            />
          </span>
          <span className="identity">
            <b title={h.alias}>{h.alias}</b>
            <small>
              {h.os === "windows"
                ? "Windows"
                : h.os === "linux"
                  ? "Linux"
                  : t("hosts.osUnknown")}
              {h.arch && " · " + h.arch}
            </small>
          </span>
          {h.online && (h.status?.has_display ?? h.has_display) === false && (
            <small className="tag">{t("hosts.headless")}</small>
          )}
          <Icon name="arrow" />
        </span>
      </button>
      <HostConnection h={h} probe={probe} onTest={() => onTest(h.node_id)} />
    </article>
  );
}

export function HostTestButton({
  busy,
  testing,
  waiting,
  onTest,
}: {
  busy: boolean;
  testing: boolean;
  waiting: boolean;
  onTest: () => void;
}) {
  const { t } = useI18n();
  const idleLabel = t("hosts.testConnection");
  const waitingLabel = t("hosts.testing");
  return (
    <button
      type="button"
      className={
        "primary host-test-btn" +
        (testing ? " is-testing" : "") +
        (waiting ? " test-busy" : "")
      }
      disabled={busy || testing}
      aria-busy={testing || undefined}
      onClick={onTest}
    >
      <span className="host-test-icon" aria-hidden="true">
        <Icon name={waiting ? "spinner" : "ping"} />
      </span>
      <span
        className="host-test-label"
        data-sizer={waiting ? idleLabel : waitingLabel}
      >
        <span>{waiting ? waitingLabel : idleLabel}</span>
      </span>
    </button>
  );
}
