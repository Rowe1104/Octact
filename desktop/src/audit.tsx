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
  useAction,
  useI18n,
} from "./common.tsx";
import type { Audit, Host } from "./bridge/schema.ts";
import type { MessageKey } from "./i18n.ts";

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
    [message, notify] = useState(""),
    [error, fail] = useState<{ raw: unknown }>();
  const { busy, run, error: exportError } = useAction();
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
    appliedRef.current = applied;
    const seq = ++querySeq.current;
    let ignore = false;
    load(true);
    open("");
    fail(undefined);
    notify("");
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
            if (!ignore && seq === querySeq.current) load(false);
          });
      },
      applied.query ? 300 : 0,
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
  async function download(format: string) {
    const report = await api("audit_export", {
      ...applied,
      format,
    });
    if ("path" in report) {
      notify(report.path);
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
  return (
    <>
      <div className="between">
        <div className="segment">
          {periodKeys.map((key, i) => (
            <button
              key={key}
              aria-pressed={i === period}
              onClick={() => choose(i)}
            >
              {t(key)}
            </button>
          ))}
        </div>
        <div className="row">
          <label>
            <input
              type="checkbox"
              checked={only}
              onChange={(e) => failures(e.target.checked)}
            />{" "}
            {t("audit.onlyFailures")}
          </label>
          <label>
            <input
              type="checkbox"
              checked={hide}
              onChange={(e) => probes(e.target.checked)}
            />{" "}
            {t("audit.hideProbes")}
          </label>
          <small>
            {loading
              ? t("audit.querying")
              : t(
                  rows.length === 1
                    ? "audit.matchCountOne"
                    : "audit.matchCountMany",
                  { count: rows.length },
                )}
          </small>
        </div>
      </div>
      <div className="row filters">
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
            Object.entries(directionKeys) as [Audit["direction"], MessageKey][]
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
            onClick={() => refresh(revision + 1)}
          />
          <div className="row">
            {["jsonl", "csv"].map((f) => (
              <Btn
                key={f}
                className="outline"
                icon="download"
                disabled={busy || loading || !!error}
                onClick={() => run(() => download(f))}
              >
                {t("audit.export", { format: f.toUpperCase() })}
              </Btn>
            ))}
          </div>
        </Toolbar>{" "}
      </div>
      {message && (
        <Banner close={() => notify("")}>
          {t("audit.savedTo", { path: message })}{" "}
          <Copy label={t("audit.copyPath")} value={message} />
        </Banner>
      )}
      {error && (
        <Banner alert close={() => fail(undefined)}>
          {describe(error.raw, locale)}
        </Banner>
      )}
      {exportError}
      <div className="panel ledger" aria-busy={loading}>
        <table>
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
            {loading ? t("audit.loadingEmpty") : t("audit.noRecords")}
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
