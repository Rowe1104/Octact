import type { Host } from "./bridge/schema.ts";
import { Btn, Icon, useI18n } from "./common.tsx";
import {
  formatHostConnectionLabels,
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
  const { summary, testing } = view;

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
        {summary.kind === "remote" && (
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
        {summary.kind === "offline" && (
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
        {testing ? (
          <span className="host-waiting" role="status" aria-live="polite">
            <span className="host-waiting-dot" aria-hidden="true" />
            {view.waitingText}
          </span>
        ) : summary.kind !== "offline" ? (
          summary.latencyMs !== undefined ? (
            <small
              className={"host-latency " + summary.latencyTone}
              title={view.latencyTitle}
            >
              {view.latencyText}
            </small>
          ) : (
            <small
              className="host-latency missing"
              title={view.latencyTitle}
              aria-label={view.latencyTitle}
            >
              {view.latencyText}
            </small>
          )
        ) : null}
        {onTest && (
          <button
            type="button"
            className={"host-probe" + (testing ? " testing" : "")}
            aria-disabled={testing || undefined}
            aria-busy={testing || undefined}
            title={view.probeTooltip}
            aria-label={view.probeAria}
            onClick={(e) => {
              e.stopPropagation();
              if (!testing) onTest();
            }}
          >
            {testing ? (
              <span className="probe-spinner" aria-hidden="true">
                <Icon name="spinner" size={14} />
              </span>
            ) : (
              <Icon name="bolt" size={14} />
            )}
          </button>
        )}
      </span>
    </div>
  );
}

export function HostCard({
  h,
  probe,
  open,
  onTest,
}: {
  h: Host;
  probe?: HostProbeState;
  open: () => void;
  onTest: (nodeId: string) => void;
}) {
  const { t } = useI18n();
  const testing = !!probe?.testing;
  return (
    <article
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
  onTest,
}: {
  busy: boolean;
  testing: boolean;
  onTest: () => void;
}) {
  const { t } = useI18n();
  return (
    <Btn
      className={"primary" + (testing ? " test-busy" : "")}
      disabled={busy || testing}
      aria-busy={testing || undefined}
      icon={testing ? "spinner" : "ping"}
      onClick={onTest}
    >
      {testing ? t("hosts.testing") : t("hosts.testConnection")}
    </Btn>
  );
}
