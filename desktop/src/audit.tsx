import { Fragment, useState, useEffect, useMemo } from "react";
import { api, Btn, describe, Icon, useAction } from "./common.tsx";
import type { Audit, Host } from "./bridge/schema.ts";

const labels = { local: "本机", inbound: "入站", outbound: "出站" };
const periods = ["1 小时", "24 小时", "7 天", "全部"];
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
export function AuditPage({ hosts }: { hosts: Host[] }) {
  const [rows, set] = useState<Audit[]>([]),
    [detail, open] = useState(""),
    [period, choose] = useState(1),
    [host, target] = useState(""),
    [direction, select] = useState(""),
    [query, search] = useState(""),
    [revision, refresh] = useState(0);
  const [loading, load] = useState(true),
    [message, notify] = useState(""),
    [error, fail] = useState("");
  const { busy, run, error: exportError } = useAction();
  // Reuse the same time bounds for export, excluding the query's own audit event.
  const applied = useMemo(
    () => filter(period, host, direction, query),
    [period, host, direction, query, revision],
  );
  useEffect(() => {
    let ignore = false;
    load(true);
    open("");
    fail("");
    notify("");
    const timer = setTimeout(
      () => {
        api("audit_query", applied)
          .then((data) => {
            if (!ignore) set(data);
          })
          .catch((e) => {
            if (!ignore) {
              set([]);
              fail(describe(e));
            }
          })
          .finally(() => {
            if (!ignore) load(false);
          });
      },
      applied.query ? 300 : 0,
    );
    return () => {
      ignore = true;
      clearTimeout(timer);
    };
  }, [applied]);
  function name(id: string) {
    if (id === "local") return "本机";
    return hosts.find((h) => h.node_id === id)?.alias || id.slice(0, 10);
  }
  function route(row: Audit) {
    if (row.direction === "inbound")
      return name(row.source.replace(/^remote:/, "")) + " → 本机";
    if (row.direction === "outbound") return "本机 → " + name(row.host);
    return row.source.toUpperCase() + " → 本机";
  }
  async function download(format: string) {
    const report = await api("audit_export", {
      ...applied,
      format,
    });
    if ("path" in report) {
      notify("已保存至 " + report.path);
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
          {periods.map((value, i) => (
            <button
              key={value}
              aria-pressed={i === period}
              onClick={() => choose(i)}
            >
              {value}
            </button>
          ))}
        </div>
        <div className="row">
          {["jsonl", "csv"].map((f) => (
            <Btn
              key={f}
              className="outline"
              icon="download"
              disabled={busy || loading || !!error}
              onClick={() => run(() => download(f))}
            >
              导出 {f.toUpperCase()}
            </Btn>
          ))}
        </div>
      </div>
      <div className="row filters">
        <select
          aria-label="主机"
          value={host}
          onChange={(e) => target(e.target.value)}
        >
          <option value="">全部主机</option>
          {hosts.map((h) => (
            <option
              key={h.node_id}
              value={h.connection === "local" ? "local" : h.node_id}
            >
              {h.connection === "local" ? "本机" : h.alias}
            </option>
          ))}
        </select>
        <select
          aria-label="方向"
          value={direction}
          onChange={(e) => select(e.target.value)}
        >
          <option value="">全部方向</option>
          {Object.entries(labels).map(([value, text]) => (
            <option key={value} value={value}>
              {text}
            </option>
          ))}
        </select>
        <input
          type="search"
          value={query}
          onChange={(e) => search(e.target.value)}
          aria-label="关键词"
          placeholder="搜索动作、摘要或错误码"
        />
        <Btn
          icon="refresh"
          title="刷新日志"
          onClick={() => refresh(revision + 1)}
        />
      </div>
      {message && <p role="status">{message}</p>}
      {error && <p role="alert">{error}</p>}
      {exportError}
      <div className="panel ledger" aria-busy={loading}>
        <table>
          <thead>
            <tr>
              {[
                "本地时间",
                "方向",
                "来源 → 目标",
                "动作",
                "摘要",
                "耗时",
                "状态",
              ].map((x) => (
                <th key={x}>{x}</th>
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
                    onClick={() => open(expanded ? "" : r.id)}
                  >
                    <td>
                      <button aria-expanded={expanded}>
                        <Icon name="arrow" size={12} />
                        {new Date(r.ts).toLocaleString("sv-SE").slice(5)}
                      </button>
                    </td>
                    <td>
                      <span className={"tag " + r.direction}>
                        {labels[r.direction]}
                      </span>
                    </td>
                    <td>{route(r)}</td>
                    <td>
                      <code>{r.action}</code>
                    </td>
                    <td>{r.summary}</td>
                    <td>{r.duration_ms} ms</td>
                    <td>
                      <span className={r.status === "ok" ? "yes" : "bad"}>
                        {r.status === "ok" ? "成功" : "失败"}
                      </span>
                    </td>
                  </tr>
                  {expanded && (
                    <tr>
                      <td colSpan={7}>
                        <pre>{JSON.stringify(r, null, 2)}</pre>
                      </td>
                    </tr>
                  )}
                </Fragment>
              );
            })}
          </tbody>
        </table>
        {!rows.length && (
          <div className="empty">{loading ? "正在查询…" : "暂无记录"}</div>
        )}
      </div>
      {rows.length >= 2000 && <p>仅显示和导出最近 2,000 条记录</p>}
    </>
  );
}
