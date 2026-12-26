import type { Args, AuditEntry, AuditPage } from "./schema.ts";
export function period(now = Date.now()) {
  return {
    from: new Date(now - 7 * 86400000).toISOString(),
    to: new Date(now + 1000).toISOString(),
  };
}

// Demo snapshots retain their original ordering even when the live segment rotates.
export function reader(segments: AuditEntry[][]) {
  let serial = 0;
  const snapshots = new Map<
    string,
    { key: string; rows: AuditEntry[]; offset: number }
  >();
  return (query: Args<"readAudit">): AuditPage => {
    const { from, to, cursor, ...filters } = query;
    const key = JSON.stringify([from, to, Object.entries(filters).sort()]);
    const previous = cursor ? snapshots.get(cursor) : null;
    if (cursor && previous?.key !== key) throw Error("ERR_REQUEST_CONFLICT");
    const rows =
      previous?.rows ??
      segments
        .flat()
        .filter(
          (row) =>
            row.utc >= from &&
            row.utc < to &&
            Object.entries(filters).every(
              ([k, v]) => row[k as keyof AuditEntry] === v,
            ),
        )
        .sort((a, b) => b.utc.localeCompare(a.utc) || b.seq - a.seq);
    const offset = previous?.offset ?? 0;
    const items = rows.slice(offset, offset + 100);
    const next_cursor =
      offset + items.length < rows.length ? "snapshot-" + ++serial : null;
    if (next_cursor) {
      if (snapshots.size >= 64)
        snapshots.delete(snapshots.keys().next().value ?? "");
      snapshots.set(next_cursor, { key, rows, offset: offset + items.length });
    }
    return { items, next_cursor };
  };
}
