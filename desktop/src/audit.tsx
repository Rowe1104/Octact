import { useState } from "react";
import { safeParse } from "valibot";
import { period } from "./bridge/audit.ts";
import {
  codes,
  filters,
  errorText,
  type Args,
  type AuditEntry,
  type AuditPage,
} from "./bridge/schema.ts";
import { ErrorNote, Heading, Rows, useConsole, useRead } from "./common.tsx";

const directions = { local: "• 本机", inbound: "← 入站", outbound: "→ 出站" };
const labels = {
  from: "起始 UTC（含）",
  to: "结束 UTC（不含）",
  direction: "方向",
  subject: "匿名主体",
  method: "方法名",
  request_id: "request_id",
  result: "结果",
};
type Field = keyof typeof labels;
const fields = Object.keys(labels) as Field[];
function EventRow({ row }: { row: AuditEntry }) {
  const { open } = useConsole();
  const direction = (
    <span
      className={
        row.direction === "local"
          ? "meta"
          : row.direction === "outbound"
            ? "accent"
            : "warn"
      }
    >
      {directions[row.direction]}
    </span>
  );
  const result = (
    <code className={"chip " + (row.result === "OK" ? "ok" : "bad")}>
      {row.result}
    </code>
  );
  return (
    <button
      className="audit mono"
      onClick={() =>
        open({
          title: "审计详情 · " + row.seq,
          body: (
            <Rows
              rows={[
                ["时间 UTC", <code>{row.utc}</code>],
                ["方向", direction],
                ["方法", row.method],
                ["耗时", row.duration + " ms"],
                ["结果", result, "full"],
                ["匿名主体", <code>{row.subject}</code>, "full"],
                ["request_id", <code>{row.request_id || "—"}</code>, "full"],
              ]}
            />
          ),
        })
      }
    >
      <span>
        {row.utc.slice(0, 10)}
        <small>{row.utc.slice(11, -1)}</small>
      </span>
      {direction}
      <span>{row.subject}</span>
      <span>{row.method}</span>
      <span>{result}</span>
      <span>{row.duration} ms</span>
    </button>
  );
}
export function Audit() {
  const { client, revision, notify, simulate } = useConsole();
  const [query, setQuery] = useState<Args<"readAudit">>(() => period());
  const [cursors, move] = useState<string[]>([]);
  // Keep the first page tied to its snapshot when navigating back without a cursor.
  const [first, saveFirst] = useState<{ revision: number; page: AuditPage }>();
  const [serial, rerun] = useState(0);
  const [dirty, setDirty] = useState(false);
  const [exporting, setExporting] = useState(false);
  const [invalid, setInvalid] = useState<{ field: Field; why: string }>();
  const { data, error } = useRead(
    () =>
      !cursors.length && first?.revision === revision
        ? Promise.resolve(first.page)
        : client.call(
            "readAudit",
            cursors.length ? { ...query, cursor: cursors.at(-1) } : query,
          ),
    JSON.stringify([query, cursors, serial, revision]),
  );
  const page = data && "items" in data ? data : null;
  function submit(form: HTMLFormElement) {
    const values = new FormData(form);
    const q: Record<string, string> = {};
    function reject(field: Field, why: string) {
      setInvalid({ field, why });
      form.querySelector<HTMLElement>("[name=" + field + "]")?.focus();
    }
    for (const key of fields) {
      const value = String(values.get(key) ?? "").trim();
      if (value || key === "from" || key === "to") {
        if (!safeParse(filters[key], value).success)
          return reject(
            key,
            key === "from" || key === "to"
              ? "使用 UTC 毫秒格式，如 2026-01-01T00:00:00.000Z"
              : key === "subject"
                ? "使用 sub_ 加 16 位小写十六进制数"
                : key === "request_id"
                  ? "请输入 UUIDv7 或审计关联号"
                  : "字段格式无效",
          );
        q[key] = value;
      }
    }
    if (q.from >= q.to) return reject("to", "结束时间须晚于起始时间");
    setDirty(false);
    setInvalid(undefined);
    move([]);
    saveFirst(undefined);
    setQuery({ ...q, from: q.from, to: q.to });
    rerun((n) => n + 1);
  }
  async function requestExport() {
    setExporting(true);
    try {
      const r = await client.call("readAudit", { ...query, export: true });
      if ("panel" in r)
        notify(
          r.panel === "cancelled"
            ? "导出已取消"
            : import.meta.env.MODE !== "native" && simulate
              ? "模拟脱敏导出申请 · 未写入文件"
              : "导出申请已处理 · 请在原生面板核对",
        );
    } catch (e) {
      notify(errorText(e) + " · 导出结果待回查");
    } finally {
      setExporting(false);
    }
  }
  return (
    <>
      <section className="card">
        <Heading title="本机审计日志">
          <button
            disabled={dirty || !page || exporting}
            title={dirty ? "请先检索当前条件" : "按已检索条件申请导出"}
            onClick={requestExport}
          >
            申请脱敏导出
          </button>
        </Heading>
        <form
          className="filters"
          onChange={() => setDirty(true)}
          autoComplete="off"
          onSubmit={(e) => {
            e.preventDefault();
            submit(e.currentTarget);
          }}
        >
          {fields.map((key) => (
            <label key={key}>
              {labels[key]}
              {key === "direction" || key === "result" ? (
                <select name={key}>
                  <option value="">全部</option>
                  {key === "direction"
                    ? Object.entries(directions).map(([v, k]) => (
                        <option key={v} value={v}>
                          {k}
                        </option>
                      ))
                    : ["OK", ...Object.keys(codes)].map((k) => (
                        <option key={k}>{k}</option>
                      ))}
                </select>
              ) : (
                <input
                  className="mono"
                  name={key}
                  defaultValue={query[key]}
                  aria-invalid={invalid?.field === key}
                />
              )}
              {invalid?.field === key && (
                <small role="alert" className="bad">
                  {invalid.why}
                </small>
              )}
            </label>
          ))}
          <button className="primary" disabled={!data && !error}>
            检索
          </button>
        </form>
      </section>
      <div className="actions">
        <small className="grow">
          第 {cursors.length + 1} 页　·　{page?.items.length ?? 0} 条　·　UTC
          倒序
        </small>
        <button
          disabled={!cursors.length || (!data && !error)}
          onClick={() => move(cursors.slice(0, -1))}
        >
          上一页
        </button>
        <button
          disabled={!page?.next_cursor}
          onClick={() => {
            if (!page?.next_cursor) return;
            if (!cursors.length) saveFirst({ revision, page });
            move([...cursors, page.next_cursor]);
          }}
        >
          下一页
        </button>
      </div>
      <section className="table">
        <div className="audit meta">
          {["时间 UTC", "方向", "匿名主体", "方法", "结果", "耗时"].map((k) => (
            <span key={k}>{k}</span>
          ))}
        </div>
        {error ? (
          <ErrorNote message={error} />
        ) : page?.items.length ? (
          page.items.map((row) => <EventRow key={row.seq} row={row} />)
        ) : (
          <p className="empty">{page ? "暂无匹配记录" : "正在读取"}</p>
        )}
      </section>
    </>
  );
}
