import { Fragment, useState, useEffect, useMemo } from "react";
import {
  api,
  Banner,
  Toolbar,
  Copy,
  Btn,
  describe,
  Icon,
  useAction,
} from "./common.tsx";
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
export function AuditPage({
  hosts,
  initialDirection = "",
}: {
  hosts: Host[];
  initialDirection?: string;
}) {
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
    [error, fail] = useState("");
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
    return (
      hosts.find((h) => h.node_id === id)?.alias || "已移除 · " + id.slice(0, 8)
    );
  }
  function route(row: Audit) {
    if (row.direction === "inbound")
      return name(row.source.replace(/^remote:/, "")) + " → 本机";
    if (row.direction === "outbound")
      return row.source.toUpperCase() + " → " + name(row.host);
    return row.source.toUpperCase() + " → 本机";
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
          <label>
            <input
              type="checkbox"
              checked={only}
              onChange={(e) => failures(e.target.checked)}
            />{" "}
            仅看失败
          </label>
          <label>
            <input
              type="checkbox"
              checked={hide}
              onChange={(e) => probes(e.target.checked)}
            />{" "}
            隐藏探测
          </label>
          <small>{loading ? "查询中" : "匹配 " + rows.length + " 条"}</small>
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
        <Toolbar>
          {" "}
          <Btn
            icon="refresh"
            title="刷新日志"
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
                导出 {f.toUpperCase()}
              </Btn>
            ))}
          </div>
        </Toolbar>{" "}
      </div>
      {message && (
        <Banner close={() => notify("")}>
          已保存至 {message} <Copy label="复制文件路径" value={message} />
        </Banner>
      )}
      {error && (
        <Banner alert close={() => fail("")}>
          {error}
        </Banner>
      )}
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
                        {labels[r.direction]}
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
                          ? "成功"
                          : "失败" + (r.error_code ? " · " + r.error_code : "")}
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
          <div className="empty">{loading ? "正在查询…" : "暂无记录"}</div>
        )}
      </div>
      {rows.length >= 2000 && <p>仅显示和导出最近 2,000 条记录</p>}
    </>
  );
}

function Detail({ row: r, route }: { row: Audit; route: string }) {
  const [raw, toggle] = useState(false);
  const json = JSON.stringify(r, null, 2);
  const target =
    r.direction === "inbound" ? r.source.replace(/^remote:/, "") : r.host;
  const values = [
    ["本地时间", new Date(r.ts).toLocaleString()],
    ["耗时", r.duration_ms + " ms"],
    ["来源与目标", route],
    ["节点指纹", target === "local" ? "本机" : target.slice(0, 12)],
    ["操作", r.action + " · " + r.summary],
    [
      "结果",
      r.status === "ok" ? "成功" : "失败 · " + describe(Error(r.error_code)),
    ],
  ];
  return (
    <div className="result audit-detail">
      <div className="between">
        <button className="outline" type="button" onClick={() => toggle(!raw)}>
          {raw ? "查看摘要" : "查看原始 JSON"}
        </button>
        <Copy
          label="复制"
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
