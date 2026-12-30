import { Fragment, useState, useEffect, useMemo, useRef } from "react";
import {
  api,
  Banner,
  Toolbar,
  Copy,
  Btn,
  describe,
  Icon,
  native,
  useI18n,
} from "./common.tsx";
import {
  BusyLabel,
  BusyStatus,
  Spinner,
  useDelayedFlag,
  useTaskRunner,
} from "./feedback.tsx";
import type { Audit, Host } from "./bridge/schema.ts";
import type { MessageKey } from "./i18n.ts";
import { SegmentedControl } from "./segmented.tsx";

const formats = ["jsonl", "csv"] as const;
type Format = (typeof formats)[number];
const directionKeys: Record<Audit["direction"], MessageKey> = {
  local: "audit.dirLocal",
  inbound: "audit.dirInbound",
  outbound: "audit.dirOutbound",
};
const periodKeys: readonly MessageKey[] = [
  "audit.period1h",
  "audit.period24h",
  "audit.period7d",
  "audit.periodAll",
];
function filter(
  period: number,
  host: string,
  direction: string,
  query: string,
) {
  const hours = [1, 24, 168, 0][period],
    now = Date.now();
  return {
    host,
    direction,
    query,
    limit: 2000,
    until: new Date(now).toISOString(),
    ...(hours && {
      since: new Date(now - hours * 3600000).toISOString(),
    }),
  };
}
export function AuditPage({
  hosts,
  initialDirection = "",
}: {
  hosts: Host[];
  initialDirection?: string;
}) {
  const { locale, t } = useI18n();
  const [only, failures] = useState(false),
    [hide, probes] = useState(false),
    [rows, set] = useState<Audit[]>([]),
    [detail, open] = useState(""),
    [period, choose] = useState(1),
    [host, target] = useState(""),
    [direction, select] = useState(initialDirection),
    [query, search] = useState(""),
    [revision, refresh] = useState(0);
  const [loading, load] = useState(true),
    [manualRefresh, setManualRefresh] = useState(false),
    [paths, setPaths] = useState<Partial<Record<Format, string>>>({}),
    [error, fail] = useState<{ raw: unknown }>();
  const exportTasks = useTaskRunner();
  const showLoading = useDelayedFlag(loading);
  const mountedRef = useRef(true);
  const prevQueryRef = useRef(query);
  // Reuse the same time bounds for export, excluding the query's own audit event.
  const applied = useMemo(
    () => ({
      ...filter(period, host, direction, query),
      only_failures: only,
      hide_probes: hide,
    }),
    [period, host, direction, query, revision, only, hide],
  );
  const appliedRef = useRef(applied);
  const querySeq = useRef(0);
  const lastLocale = useRef(locale);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);
  useEffect(() => {
    const queryChanged = prevQueryRef.current !== applied.query;
    prevQueryRef.current = applied.query;
    appliedRef.current = applied;
    const seq = ++querySeq.current;
    let ignore = false;
    load(true);
    open("");
    fail(undefined);
    const timer = setTimeout(
      () => {
        api("audit_query", applied)
          .then((data) => {
            if (!ignore && seq === querySeq.current) set(data);
          })
          .catch((e) => {
            if (!ignore && seq === querySeq.current) {
              set([]);
              fail({ raw: e });
            }
          })
          .finally(() => {
            if (!ignore && seq === querySeq.current) {
              load(false);
              setManualRefresh(false);
            }
          });
      },
      queryChanged && applied.query ? 300 : 0,
    );
    return () => {
      ignore = true;
      clearTimeout(timer);
    };
  }, [applied]);
  useEffect(() => {
    if (native || lastLocale.current === locale) return;
    lastLocale.current = locale;
    const current = appliedRef.current;
    const seq = querySeq.current;
    let ignore = false;
    void api("audit_query", current)
      .then((data) => {
        if (
          !ignore &&
          seq === querySeq.current &&
          appliedRef.current === current
        )
          set(data);
      })
      .catch(() => {});
    return () => {
      ignore = true;
    };
  }, [locale]);
  function name(id: string) {
    if (id === "local") return t("common.local");
    return (
      hosts.find((h) => h.node_id === id)?.alias ||
      t("audit.removedHost", { id: id.slice(0, 8) })
    );
  }
  function route(row: Audit) {
    const localName = t("common.local");
    if (row.direction === "inbound")
      return name(row.source.replace(/^remote:/, "")) + " → " + localName;
    if (row.direction === "outbound")
      return row.source.toUpperCase() + " → " + name(row.host);
    return row.source.toUpperCase() + " → " + localName;
  }
  function clearExport(format: Format) {
    setPaths((old) => ({ ...old, [format]: undefined }));
    exportTasks.clearError(format);
  }
  async function download(format: Format) {
    clearExport(format);
    const snapshot = appliedRef.current;
    const report = await api("audit_export", {
      ...snapshot,
      format,
    });
    if (!mountedRef.current) return;
    if ("path" in report) {
      setPaths((old) => ({ ...old, [format]: report.path }));
      return;
    }
    const a = document.createElement("a");
    a.href = URL.createObjectURL(
      new Blob([report.content], { type: "text/plain;charset=utf-8" }),
    );
    a.download = "octact-audit." + format;
    a.click();
    setTimeout(() => URL.revokeObjectURL(a.href), 1000);
  }
  function triggerRefresh() {
    if (loading && manualRefresh) return;
    load(true);
    setManualRefresh(true);
    refresh((r) => r + 1);
  }
  return (
    <>
      <section className="audit-toolbar">
        <div className="between audit-toolbar-primary">
          <SegmentedControl
            ariaLabel={t("audit.periodFilter")}
            value={period}
            options={periodKeys.map((key, i) => ({
              value: i,
              label: t(key),
            }))}
            onChange={(next) => choose(next)}
          />
          <div className="row audit-toggles">
            <label className="audit-check">
              <input
                type="checkbox"
                checked={only}
                onChange={(e) => failures(e.target.checked)}
              />
              <span>{t("audit.onlyFailures")}</span>
            </label>
            <label className="audit-check">
              <input
                type="checkbox"
                checked={hide}
                onChange={(e) => probes(e.target.checked)}
              />
              <span>{t("audit.hideProbes")}</span>
            </label>
            <small className="audit-count" role="status">
              {showLoading ? (
                <>
                  <Spinner size={12} />
                  <span>{t("audit.querying")}</span>
                </>
              ) : loading && !rows.length ? null : (
                t(
                  rows.length === 1
                    ? "audit.matchCountOne"
                    : "audit.matchCountMany",
                  { count: rows.length },
                )
              )}
            </small>
          </div>
        </div>
        <div className="row filters audit-toolbar-secondary">
          <select
            aria-label={t("audit.hostFilter")}
            value={host}
            onChange={(e) => target(e.target.value)}
          >
            <option value="">{t("audit.allHosts")}</option>
            {hosts.map((h) => (
              <option
                key={h.node_id}
                value={h.connection === "local" ? "local" : h.node_id}
              >
                {h.connection === "local" ? t("common.local") : h.alias}
              </option>
            ))}
          </select>
          <select
            aria-label={t("audit.directionFilter")}
            value={direction}
            onChange={(e) => select(e.target.value)}
          >
            <option value="">{t("audit.allDirections")}</option>
            {(
              Object.entries(directionKeys) as [
                Audit["direction"],
                MessageKey,
              ][]
            ).map(([value, key]) => (
              <option key={value} value={value}>
                {t(key)}
              </option>
            ))}
          </select>
          <input
            type="search"
            value={query}
            onChange={(e) => search(e.target.value)}
            aria-label={t("audit.keywordFilter")}
            placeholder={t("audit.keywordPlaceholder")}
          />
          <Toolbar>
            {" "}
            <Btn
              icon="refresh"
              title={t("audit.refresh")}
              className={showLoading && manualRefresh ? "spin" : ""}
              disabled={loading && manualRefresh}
              aria-busy={(loading && manualRefresh) || undefined}
              data-pending={(loading && manualRefresh) || undefined}
              data-loading={(showLoading && manualRefresh) || undefined}
              onClick={triggerRefresh}
            />
            <div className="row">
              {formats.map((f) => {
                const pending = exportTasks.pending(f);
                const exportLoading = exportTasks.loading(f);
                return (
                  <button
                    type="button"
                    key={f}
                    className="outline"
                    disabled={pending || loading || !!error}
                    aria-busy={pending || undefined}
                    data-pending={pending || undefined}
                    data-loading={exportLoading || undefined}
                    onClick={() => void exportTasks.run(f, () => download(f))}
                  >
                    <BusyLabel
                      active={exportLoading}
                      busy={
                        <>
                          <Spinner size={16} />
                          <span>{t("audit.exporting")}</span>
                        </>
                      }
                    >
                      <Icon name="download" />
                      <span>
                        {t("audit.export", { format: f.toUpperCase() })}
                      </span>
                    </BusyLabel>
                  </button>
                );
              })}
            </div>
          </Toolbar>{" "}
        </div>
      </section>
      {formats.map((format) => {
        const path = paths[format];
        const failure = exportTasks.error(format);
        if (!path && !failure) return null;
        return (
          <Banner
            key={format}
            alert={!!failure}
            close={() => clearExport(format)}
          >
            <strong>{format.toUpperCase()}</strong>{" "}
            {failure
              ? describe(failure.raw, locale)
              : path && (
                  <>
                    <span>{t("audit.savedTo", { path })}</span>{" "}
                    <Copy
                      key={path}
                      label={format.toUpperCase() + " · " + t("audit.copyPath")}
                      value={path}
                    />
                  </>
                )}
          </Banner>
        );
      })}
      {error && (
        <Banner alert close={() => fail(undefined)}>
          {describe(error.raw, locale)}{" "}
          <Btn icon="refresh" disabled={loading} onClick={triggerRefresh}>
            {t("common.retry")}
          </Btn>
        </Banner>
      )}
      <div className="panel ledger" aria-busy={loading}>
        {rows.length > 0 && showLoading && (
          <div className="oct-progress-line" aria-hidden="true" />
        )}
        <table className="audit-table">
          <colgroup>
            <col className="audit-col-time" />
            <col className="audit-col-direction" />
            <col className="audit-col-route" />
            <col className="audit-col-action" />
            <col className="audit-col-summary" />
            <col className="audit-col-duration" />
            <col className="audit-col-status" />
          </colgroup>
          <thead>
            <tr>
              {(
                [
                  "audit.colTime",
                  "audit.colDirection",
                  "audit.colRoute",
                  "audit.colAction",
                  "audit.colSummary",
                  "audit.colDuration",
                  "audit.colStatus",
                ] as const
              ).map((key) => (
                <th key={key}>{t(key)}</th>
              ))}
            </tr>
          </thead>
          <tbody>
            {rows.map((r) => {
              const expanded = detail === r.id;
              return (
                <Fragment key={r.id}>
                  <tr
                    className={expanded ? "expanded" : ""}
                    onClick={(e) => {
                      if (
                        (e.target as Element).closest("button") ||
                        window.getSelection()?.isCollapsed
                      )
                        open(expanded ? "" : r.id);
                    }}
                  >
                    <td>
                      <button type="button" aria-expanded={expanded}>
                        <Icon name="arrow" size={12} />
                        {new Date(r.ts).toLocaleString("sv-SE").slice(5)}
                      </button>
                    </td>
                    <td>
                      <span className={"tag " + r.direction}>
                        {t(directionKeys[r.direction])}
                      </span>
                    </td>
                    <td title={r.direction === "inbound" ? r.source : r.host}>
                      {route(r)}
                    </td>
                    <td>
                      <code>{r.action}</code>
                    </td>
                    <td>{r.summary}</td>
                    <td>{r.duration_ms} ms</td>
                    <td>
                      <span className={r.status === "ok" ? "yes" : "bad"}>
                        {r.status === "ok"
                          ? t("audit.statusOk")
                          : t("audit.statusFailed") +
                            (r.error_code ? " · " + r.error_code : "")}
                      </span>
                    </td>
                  </tr>
                  {expanded && (
                    <tr>
                      <td colSpan={7}>
                        <Detail row={r} route={route(r)} />
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
        {!rows.length && (
          <div className="empty">
            {showLoading ? (
              <BusyStatus label={t("audit.loadingEmpty")} />
            ) : (
              !loading && t("audit.noRecords")
            )}
          </div>
        )}
      </div>
      {rows.length >= 2000 && <p>{t("audit.limitNotice")}</p>}
    </>
  );
}

function Detail({ row: r, route }: { row: Audit; route: string }) {
  const { locale, t } = useI18n();
  const [raw, toggle] = useState(false);
  const json = JSON.stringify(r, null, 2);
  const target =
    r.direction === "inbound" ? r.source.replace(/^remote:/, "") : r.host;
  const values = [
    [t("audit.detailTime"), new Date(r.ts).toLocaleString(locale)],
    [t("audit.detailDuration"), r.duration_ms + " ms"],
    [t("audit.detailRoute"), route],
    [
      t("audit.detailFingerprint"),
      target === "local" ? t("common.local") : target.slice(0, 12),
    ],
    [t("audit.detailAction"), r.action + " · " + r.summary],
    [
      t("audit.detailResult"),
      r.status === "ok"
        ? t("audit.statusOk")
        : t("audit.statusFailed") +
          " · " +
          describe(Error(r.error_code), locale),
    ],
  ];
  return (
    <div className="result audit-detail">
      <div className="between">
        <button className="outline" type="button" onClick={() => toggle(!raw)}>
          {raw ? t("audit.viewSummary") : t("audit.viewRawJson")}
        </button>
        <Copy
          label={t("common.copy")}
          value={raw ? json : values.map((x) => x.join("  ")).join("\n")}
        />
      </div>
      {raw ? (
        <pre>{json}</pre>
      ) : (
        <dl className="kv">
          {values.map(([k, v]) => (
            <div key={k}>
              <dt>{k}</dt>
              <dd>{v}</dd>
            </div>
          ))}
        </dl>
      )}
    </div>
  );
}
