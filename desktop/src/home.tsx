import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  api,
  Banner,
  Toolbar,
  Btn,
  Copy,
  describe,
  Icon,
  Modal,
  useAction,
  useI18n,
} from "./common.tsx";
import {
  BusyLabel,
  BusyStatus,
  createRequestGate,
  Spinner,
  useDelayedFlag,
} from "./feedback.tsx";
import type { MessageKey } from "./i18n.ts";
import { previewCode } from "./validation.ts";
import type { Settings, InboundPeer } from "./bridge/schema.ts";
import { HostCard, HostConnection, HostTestButton } from "./host-card.tsx";
import {
  formatHiddenProbeResult,
  type Host,
  type HostProbeMap,
  type HostProbeState,
} from "./host-probe.ts";

export { HostConnection as Connection };
function Network() {
  return (
    <svg className="network" viewBox="0 0 360 200" fill="none" aria-hidden>
      <g stroke="currentColor">
        {[50, 82, 116, 152].map((r, i) => (
          <circle
            key={r}
            cx="196"
            cy="102"
            r={r}
            opacity={0.5 - i * 0.1}
            strokeDasharray={i === 1 ? "3 5" : undefined}
          />
        ))}
        <path
          opacity=".65"
          d="M42 160l60-60h94l54-54h99M196 102l52 52h45l30 30M63 24h50l36 36h47v42"
        />
        {[
          [102, 100],
          [250, 46],
          [293, 154],
          [149, 60],
        ].map(([x, y]) => (
          <g key={x}>
            <circle cx={x} cy={y} r="11" fill="currentColor" opacity=".12" />
            <circle cx={x} cy={y} r="4" fill="currentColor" />
          </g>
        ))}
      </g>
      <g transform="translate(164 70) scale(.5)" strokeLinecap="round">
        <path
          d="M102 64A38 38 0 1 1 64 26"
          stroke="var(--outer)"
          strokeWidth="11"
        />
        <path
          d="M84 64A20 20 0 1 1 64 44"
          stroke="var(--inner)"
          strokeWidth="9"
        />
        <g fill="var(--dot)">
          <circle cx="64" cy="64" r="6.5" />
          <circle cx="92" cy="36" r="10.5" />
        </g>
      </g>
    </svg>
  );
}

const transportKeys: Record<InboundPeer["transport"], MessageKey> = {
  lan: "transport.lan",
  quic: "transport.quic",
  easytier: "transport.easytier",
  "easytier-p2p": "transport.easytier-p2p",
  "easytier-relay": "transport.easytier-relay",
};
const actionKeys = new Map<string, MessageKey>(
  Object.entries({
    host_status: "action.host_status",
    exec: "action.exec",
    fs_transfer: "action.fs_transfer",
    tunnel_open: "action.tunnel_open",
    direct: "action.direct",
    fs_list: "action.fs_list",
    fs_read: "action.fs_read",
    fs_write: "action.fs_write",
    log_tail: "action.log_tail",
    process_list: "action.process_list",
    process_start: "action.process_start",
    process_kill: "action.process_kill",
    pty_open: "action.pty_open",
    pty_io: "action.pty_io",
    pty_close: "action.pty_close",
    gui_windows: "action.gui_windows",
    gui_capture: "action.gui_capture",
    gui_snapshot: "action.gui_snapshot",
    gui_act: "action.gui_act",
  }),
);
function InboundList({
  peers,
  open,
}: {
  peers: InboundPeer[];
  open: () => void;
}) {
  const { t } = useI18n();
  const [now, tick] = useState(Date.now);
  useEffect(() => {
    const timer = setInterval(() => tick(Date.now()), 1000);
    return () => clearInterval(timer);
  }, []);
  function duration(since: string) {
    const secs = Math.max(0, Math.floor((now - Date.parse(since)) / 1000));
    const minutes = Math.floor(secs / 60);
    if (minutes >= 60)
      return t("duration.hoursMinutes", {
        hours: Math.floor(minutes / 60),
        minutes: minutes % 60,
      });
    return minutes
      ? t("duration.minutesSeconds", { minutes, seconds: secs % 60 })
      : t("duration.seconds", { seconds: secs });
  }
  return (
    <section className="inbound-list" aria-label={t("hosts.inboundTitle")}>
      <h2>{t("hosts.inboundTitle")}</h2>
      {peers.map((p) => {
        const short = p.peer_id.startsWith("unknown-")
          ? t("hosts.unknownPeer")
          : p.peer_id.slice(0, 8);
        return (
          <div className="inbound-peer" key={p.peer_id}>
            <div>
              <strong title={p.alias || short}>{p.alias || short}</strong>
              {p.alias && <small>{short}</small>}
            </div>
            <div>
              <span className="tag">{t(transportKeys[p.transport])}</span>
              <small>{p.remote_addr}</small>
            </div>
            <div>
              <div className="row">
                {t(actionKeys.get(p.last_action) ?? "action.other")}
                {p.active_tunnels > 0 && (
                  <span className="tag">
                    {t("hosts.activeTunnels", { count: p.active_tunnels })}
                  </span>
                )}
                {p.active_transfers > 0 && (
                  <span className="tag">
                    {t("hosts.activeTransfers", { count: p.active_transfers })}
                  </span>
                )}
              </div>
              <small>
                {t("hosts.connectedFor", {
                  duration: duration(p.connected_at),
                })}
              </small>
            </div>
            <Btn icon="audit" onClick={open}>
              {t("hosts.viewInboundLog")}
            </Btn>
          </div>
        );
      })}
    </section>
  );
}
type Props = {
  openInboundLog: () => void;
  cfg?: Settings;
  local?: Host;
  hosts: Host[];
  probes: HostProbeMap;
  testHost: (nodeId: string) => Promise<void>;
  clearProbeFeedback: (nodeId: string) => void;
  forgetHost: (nodeId: string) => void;
  replaceHost: (nodeId: string, alias: string) => void;
  online: boolean;
  probing: boolean;
  refresh: (mode: "manual" | "force") => Promise<void>;
  updated: string;
  openMesh: () => void;
};
export function Home({
  cfg,
  local,
  hosts,
  probes,
  testHost,
  clearProbeFeedback,
  forgetHost,
  replaceHost,
  online,
  probing,
  refresh,
  updated,
  openMesh,
  openInboundLog,
}: Props) {
  const { t, locale } = useI18n();
  const probeLoading = useDelayedFlag(probing);
  const [dialog, show] = useState<string>(),
    [note, notify] = useState(""),
    [query, search] = useState(""),
    [state, filter] = useState(""),
    [os, platform] = useState("");
  const mesh =
    !cfg || !online
      ? "—"
      : !cfg.easytier_enabled
        ? t("hosts.meshOff")
        : cfg.easytier_connected
          ? t("hosts.meshOnline")
          : t("hosts.meshReconnecting");
  const many = hosts.length >= 6;
  const shown = !many
    ? hosts
    : hosts.filter(
        (h) =>
          (!os || h.os === os) &&
          (!state || (!h.unverified && h.online === (state === "online"))) &&
          h.alias.toLowerCase().includes(query.trim().toLowerCase()),
      );
  const statusFilter = useRef<HTMLSelectElement>(null);
  const previous = useRef({
    query,
    state,
    os,
    visible: new Map<string, HostProbeState | undefined>(),
  });
  const [hiddenRequests, setHiddenRequests] = useState(
    new Map<string, number>(),
  );
  useLayoutEffect(() => {
    const visible = new Map(shown.map((h) => [h.node_id, probes[h.node_id]]));
    const prev = previous.current;
    previous.current = { query, state, os, visible };
    const next = new Map<string, number>();
    // A user filter change ends the old view's notifications. A refresh
    // can remove a card before the matching single-host request settles.
    if (prev.query === query && prev.state === state && prev.os === os) {
      for (const [id, probe] of Object.entries(probes)) {
        if (visible.has(id) || probe.retired) continue;
        const prior = prev.visible.get(id);
        const sameRequest = prior?.seq === probe.seq;
        const moved =
          prev.visible.has(id) &&
          ((probe.refreshed && (!sameRequest || !prior.refreshed)) ||
            (probe.outcome && (!sameRequest || !prior.outcome)));
        if (moved || hiddenRequests.get(id) === probe.seq)
          next.set(id, probe.seq);
      }
    }
    if (
      next.size !== hiddenRequests.size ||
      [...next].some(([id, seq]) => hiddenRequests.get(id) !== seq)
    )
      setHiddenRequests(next);
  }, [shown, probes, hiddenRequests, query, state, os]);
  const current = hosts.find((h) => h.node_id === dialog);
  const close = () => show(undefined);
  function done(msg: string, replacement?: { node_id: string; alias: string }) {
    if (replacement) replaceHost(replacement.node_id, replacement.alias);
    notify(msg);
    close();
    void refresh("force");
  }
  const peers = cfg?.inbound_peers ?? [];
  return (
    <>
      <Toolbar>
        <Btn
          title={t("hosts.refreshProbe")}
          icon="refresh"
          className={probeLoading ? "spin" : ""}
          aria-busy={probing || undefined}
          data-pending={probing || undefined}
          data-loading={probeLoading || undefined}
          disabled={probing}
          onClick={() => void refresh("manual")}
        />
        <Btn icon="plus" className="primary" onClick={() => show("add")}>
          {t("hosts.addHost")}
        </Btn>
      </Toolbar>
      {cfg?.restart_required && (
        <p className="banner">{t("hosts.restartRequired")}</p>
      )}
      <section className="hero">
        <Network />
        <div className="row">
          <i className={online ? "online" : ""} />
          {online
            ? t("hosts.localRunning")
            : cfg
              ? t("hosts.localUnavailable")
              : t("hosts.localConnecting")}
          <small>{local?.status?.version}</small>
          {online && (
            <span
              role="status"
              className={"tag inbound" + (peers.length ? " live" : "")}
            >
              <Icon name="ping" size={14} />
              {peers.length
                ? t(
                    peers.length === 1
                      ? "nav.inboundLabelOne"
                      : "nav.inboundLabelMany",
                    { count: peers.length },
                  )
                : t("hosts.inboundNone")}
            </span>
          )}
        </div>
        <h2>{cfg?.name || "—"}</h2>
        <div className="facts">
          <span>
            <Icon name="lan" />
            {cfg?.listen_addr || "—"}
          </span>
          <Btn
            icon="mesh"
            className="tag meshlink"
            disabled={!cfg}
            onClick={openMesh}
          >
            EasyTier {mesh}
            <Icon name="arrow" size={12} />
          </Btn>
          {cfg?.easytier_enabled && cfg.mesh_ip && (
            <Copy label={cfg.mesh_ip} value={cfg.mesh_ip} />
          )}
        </div>
        <div className="row">
          <Copy
            label={t("hosts.copyConnectionCode")}
            value={
              online
                ? async () => (await api("connection_code")).code
                : undefined
            }
            primary
          />
          <Btn
            className="muted"
            icon="key"
            disabled={!online}
            onClick={() => show("reset")}
          >
            {t("hosts.resetKey")}
          </Btn>
        </div>
      </section>
      {online && peers.length > 0 && (
        <InboundList peers={peers} open={openInboundLog} />
      )}
      <div className="between heading">
        <div>
          <h2>
            {t("hosts.remoteHeading")}{" "}
            <small>
              {shown.length}
              {many && shown.length !== hosts.length ? "/" + hosts.length : ""}
            </small>
          </h2>
          <small>
            {probing
              ? t("hosts.probing")
              : updated && t("hosts.updatedAt", { time: updated })}
          </small>
        </div>
        {many && (
          <div className="row search">
            <input
              type="search"
              aria-label={t("hosts.searchLabel")}
              placeholder={t("hosts.searchPlaceholder")}
              value={query}
              onChange={(e) => search(e.target.value)}
            />
            <select
              ref={statusFilter}
              aria-label={t("hosts.statusLabel")}
              value={state}
              onChange={(e) => filter(e.target.value)}
            >
              <option value="">{t("hosts.statusAll")}</option>
              <option value="online">{t("hosts.statusOnline")}</option>
              <option value="offline">{t("hosts.statusOffline")}</option>
            </select>
            <select
              aria-label={t("hosts.platformLabel")}
              value={os}
              onChange={(e) => platform(e.target.value)}
            >
              <option value="">{t("hosts.platformAll")}</option>
              <option value="windows">Windows</option>
              <option value="linux">Linux</option>
            </select>
          </div>
        )}
      </div>
      {note && <Banner close={() => notify("")}>{note}</Banner>}
      {hosts.map((h) => {
        const result = probes[h.node_id];
        if (!result?.outcome || hiddenRequests.get(h.node_id) !== result.seq)
          return null;
        return (
          <Banner
            key={h.node_id}
            alert={result.outcome !== "ok"}
            close={() => clearProbeFeedback(h.node_id)}
          >
            {h.alias} · {formatHiddenProbeResult(h, result, locale)}
          </Banner>
        );
      })}
      <div className="cards">
        {shown.map((h) => (
          <HostCard
            key={h.node_id}
            h={h}
            statusFilter={statusFilter}
            probe={probes[h.node_id]}
            open={() => show(h.node_id)}
            onTest={(id) => void testHost(id)}
          />
        ))}
      </div>
      {!shown.length &&
        (hosts.length || !updated ? (
          <div className="empty">
            {hosts.length
              ? t("hosts.emptyFiltered")
              : probing
                ? t("hosts.emptyProbing")
                : t("hosts.emptyNoData")}
          </div>
        ) : (
          <section className="empty panel">
            <h2>{t("hosts.emptyTitle")}</h2>
            <p>{t("hosts.emptyStep1")}</p>
            <p>{t("hosts.emptyStep2")}</p>
            <div className="row">
              <Btn icon="plus" className="primary" onClick={() => show("add")}>
                {t("hosts.addFirstHost")}
              </Btn>
              <Btn icon="mesh" onClick={openMesh}>
                {t("hosts.configureMesh")}
              </Btn>
            </div>
          </section>
        ))}
      {current && (
        <HostDetails
          key={current.node_id}
          h={current}
          probe={probes[current.node_id]}
          version={local?.status?.version}
          close={close}
          done={done}
          onTest={() => void testHost(current.node_id)}
          clearProbe={() => clearProbeFeedback(current.node_id)}
          onDeleted={() => forgetHost(current.node_id)}
        />
      )}
      {(dialog === "add" || dialog === "reset") && (
        <HostDialog dialog={dialog} close={close} done={done} />
      )}
    </>
  );
}
export function Capacity({
  name,
  total,
  free,
}: {
  name: string;
  total?: number;
  free?: number;
}) {
  if (!total || free === undefined) return <p>{name} —</p>;
  const used = Math.max(0, total - free),
    gb = (v: number) => (v / 1e9).toFixed(1);
  return (
    <div>
      <div className="between">
        <b>{name}</b>
        <small>
          {gb(used)} / {gb(total)} GB · {Math.round((100 * used) / total)}%
        </small>
      </div>
      <progress aria-label={name} value={used} max={total} />
    </div>
  );
}
function HostDetails({
  h,
  probe,
  version,
  close,
  done,
  onTest,
  clearProbe,
  onDeleted,
}: {
  h: Host;
  probe?: HostProbeState;
  version?: string;
  close: () => void;
  done: (msg: string, replacement?: Pick<Host, "node_id" | "alias">) => void;
  onTest: () => void;
  clearProbe: () => void;
  onDeleted: () => void;
}) {
  const { locale, t } = useI18n();
  const edit = useAction();
  const [mode, set] = useState(""),
    [alias, rename] = useState(h.alias),
    [code, change] = useState("");
  const testing = !!probe?.testing,
    waiting = testing && !!probe?.waiting;
  const tested =
    !testing && probe?.outcome === "ok"
      ? probe.latencyMs !== undefined
        ? t("hosts.testSuccess", { ms: probe.latencyMs })
        : t("hosts.testSuccessNoLatency")
      : "";
  const probeError =
    !testing && probe?.outcome === "error" && probe.errorRaw !== undefined ? (
      <Banner alert close={clearProbe}>
        {describe(probe.errorRaw, locale)}
      </Banner>
    ) : null;
  const s = h.status,
    display = s?.has_display ?? (h.online ? h.has_display : undefined);
  function select(m: string) {
    edit.clear();
    if (m === "alias") rename(h.alias);
    if (m === "code") change("");
    clearProbe();
    set(m);
  }
  return (
    <Modal drawer title={h.alias} close={close} busy={edit.busy}>
      <div className="stack">
        <HostConnection h={h} probe={probe} />
        <dl className="kv">
          {[
            [
              t("hosts.detailVersion"),
              s?.version &&
                s.version +
                  (version && s.version !== version
                    ? t("hosts.detailLocalVersion", { version })
                    : ""),
            ],
            [
              t("hosts.detailPlatform"),
              [h.os, h.arch].filter(Boolean).join(" / "),
            ],
            [t("hosts.detailShell"), s?.default_shell],
            [
              t("hosts.detailDisplay"),
              display === undefined
                ? t("common.unknown")
                : display
                  ? t("hosts.desktop")
                  : t("hosts.headless"),
            ],
            [
              t("hosts.detailCpu"),
              s?.cpu_count && t("hosts.detailCpuCores", { count: s.cpu_count }),
            ],
            [t("hosts.detailLanAddr"), h.lan_addr],
            [t("hosts.detailMeshIp"), s?.mesh_ip || h.mesh_ip],
            [t("hosts.detailFingerprint"), h.node_id],
          ].map(([k, v]) => (
            <div key={k}>
              <dt>{k}</dt>
              <dd>{v || "—"}</dd>
            </div>
          ))}
        </dl>
        <Capacity
          name={t("hosts.memory")}
          total={s?.memory_bytes}
          free={s?.available_memory_bytes}
        />
        <Capacity
          name={t("hosts.disk")}
          total={s?.disk_bytes}
          free={s?.disk_free_bytes}
        />
        <div className="row compact">
          <HostTestButton
            busy={edit.busy}
            testing={testing}
            waiting={waiting}
            onTest={() => {
              // Submission can precede the disabled render in the same turn.
              if (!edit.isBusy()) onTest();
            }}
          />
          <button
            className="outline"
            disabled={edit.busy}
            onClick={() => select("alias")}
          >
            {t("hosts.rename")}
          </button>
          <button
            className="outline"
            disabled={edit.busy}
            onClick={() => select("code")}
          >
            {t("hosts.updateCode")}
          </button>
          <button
            className="bad"
            disabled={edit.busy}
            onClick={() => select("delete")}
          >
            {t("hosts.removeHost")}
          </button>
        </div>
        {tested && <p role="status">{tested}</p>}
        {probeError}
        {mode === "delete" && (
          <HostDialog
            dialog={h}
            close={() => select("")}
            done={done}
            onDeleted={onDeleted}
          />
        )}
        {(mode === "alias" || mode === "code") && (
          <form
            onSubmit={(e) => {
              e.preventDefault();
              void edit.run(async () => {
                await api("hosts_update", {
                  node_id: h.node_id,
                  ...(mode === "alias"
                    ? { alias: alias.trim() }
                    : { code: code.trim() }),
                });
                done(
                  mode === "alias"
                    ? t("hosts.aliasUpdated")
                    : t("hosts.codeUpdated"),
                  mode === "code" ? h : undefined,
                );
              });
            }}
          >
            <fieldset className="oct-fieldset" disabled={edit.busy}>
              {mode === "alias" ? (
                <label>
                  {t("hosts.aliasLabel")}
                  <input
                    required
                    value={alias}
                    onChange={(e) => rename(e.target.value)}
                  />
                </label>
              ) : (
                <CodeField
                  value={code}
                  set={change}
                  expected={h.node_id}
                  disabled={edit.busy}
                />
              )}
            </fieldset>
            <div className="actions">
              <button
                className="outline"
                type="button"
                disabled={edit.busy}
                onClick={() => select("")}
              >
                {t("common.cancel")}
              </button>
              <button
                disabled={edit.busy}
                aria-busy={edit.busy || undefined}
                data-pending={edit.busy || undefined}
                data-loading={edit.loading || undefined}
                className="primary"
              >
                <BusyLabel
                  active={edit.loading}
                  busy={
                    <>
                      <Spinner size={14} />
                      <span>{t("common.saving")}</span>
                    </>
                  }
                >
                  {t("common.save")}
                </BusyLabel>
              </button>
            </div>
          </form>
        )}
        {edit.error}
      </div>
    </Modal>
  );
}
function CodeField({
  value,
  set,
  expected,
  disabled = false,
}: {
  value: string;
  set: (s: string) => void;
  expected?: string;
  disabled?: boolean;
}) {
  const { t } = useI18n();
  const data = previewCode(value.trim());
  const issue =
    value && !data
      ? t("hosts.codeInvalid")
      : data && expected && data.id !== expected
        ? t("hosts.codeMismatch")
        : "";
  const [hint, warn] = useState("");
  const [pasting, setPasting] = useState(false);
  const pastingRef = useRef(false);
  const pasteGate = useRef(createRequestGate());
  const mountedRef = useRef(true);
  const pasteLoading = useDelayedFlag(pasting);
  useEffect(() => {
    mountedRef.current = true;
    const gate = pasteGate.current;
    return () => {
      mountedRef.current = false;
      gate.invalidate();
    };
  }, []);
  // Submitting a draft invalidates a pending read even if the save later
  // fails and the field is re-enabled with exactly the same value.
  useLayoutEffect(() => {
    pasteGate.current.invalidate();
  }, [disabled, value]);
  async function paste() {
    if (disabled || pastingRef.current) return;
    pastingRef.current = true;
    setPasting(true);
    const ticket = pasteGate.current.next();
    try {
      const text = await navigator.clipboard.readText();
      if (!mountedRef.current || !ticket.isCurrent()) return;
      set(text);
      warn("");
    } catch {
      if (mountedRef.current && ticket.isCurrent())
        warn(t("hosts.codeClipboardError"));
    } finally {
      pastingRef.current = false;
      if (mountedRef.current) setPasting(false);
    }
  }
  return (
    <div>
      <div className="between">
        <label htmlFor="code">{t("hosts.codeLabel")}</label>
        <button
          type="button"
          disabled={disabled || pasting}
          aria-busy={pasting || undefined}
          data-pending={pasting || undefined}
          data-loading={pasteLoading || undefined}
          onClick={() => void paste()}
        >
          <BusyLabel
            active={pasteLoading}
            busy={
              <>
                <Spinner size={12} />
                <span>{t("common.pasting")}</span>
              </>
            }
          >
            {t("hosts.codePaste")}
          </BusyLabel>
        </button>
      </div>
      <textarea
        id="code"
        name="code"
        required
        maxLength={4096}
        rows={4}
        spellCheck={false}
        placeholder="octact://connect?…"
        value={value}
        ref={(el) => {
          el?.setCustomValidity(issue);
        }}
        onChange={(e) => {
          pasteGate.current.invalidate();
          set(e.target.value);
          warn("");
        }}
      />
      {hint && <small>{hint}</small>}
      {issue ? (
        <small className="bad">{issue}</small>
      ) : (
        data && (
          <small className="yes">
            {data.name} · {data.lan} ·{" "}
            {data.mesh ? t("hosts.codePreviewMesh") : t("hosts.codePreviewLan")}
          </small>
        )
      )}
    </div>
  );
}
type Dialog = "add" | "reset" | Host;
function HostDialog({
  dialog,
  close,
  done,
  onDeleted,
}: {
  dialog: Dialog;
  close: () => void;
  done: (msg: string, replacement?: Pick<Host, "node_id" | "alias">) => void;
  onDeleted?: () => void;
}) {
  const { t } = useI18n();
  const [manual, switchTo] = useState(false);
  const [visible, reveal] = useState(false),
    [code, set] = useState("");
  const { busy, loading, error, run, clear } = useAction();
  const add = dialog === "add",
    reset = dialog === "reset";
  return (
    <Modal
      title={
        add
          ? t("hosts.dialogAddTitle")
          : reset
            ? t("hosts.dialogResetTitle")
            : t("hosts.dialogDeleteTitle")
      }
      busy={busy}
      close={close}
    >
      <form
        autoComplete="off"
        onSubmit={(e) => {
          e.preventDefault();
          const data = new FormData(e.currentTarget);
          const field = (name: string) => String(data.get(name) || "").trim();
          void run(async () => {
            if (add) {
              const result = await api("hosts_add", {
                alias: field("alias"),
                ...(manual
                  ? { addr: field("addr"), token: field("token") }
                  : { code: field("code") }),
              });
              done(t("hosts.hostAdded", { alias: result.alias }), result);
            } else if (reset) {
              await api("reset_token");
              done(t("hosts.keyResetDone"));
            } else {
              await api("hosts_delete", { node_id: dialog.node_id });
              onDeleted?.();
              done(t("hosts.hostDeleted", { alias: dialog.alias }));
            }
          });
        }}
      >
        {add ? (
          <fieldset className="oct-fieldset" disabled={busy}>
            <div className="segment">
              {[t("hosts.tabCode"), t("hosts.tabManual")].map((name, i) => (
                <button
                  type="button"
                  key={i}
                  aria-pressed={manual === !!i}
                  disabled={busy}
                  onClick={() => {
                    switchTo(!!i);
                    clear();
                    reveal(false);
                  }}
                >
                  {name}
                </button>
              ))}
            </div>
            {manual ? (
              <>
                <label>
                  {t("hosts.addressLabel")}
                  <input required name="addr" placeholder="192.168.1.20:7680" />
                </label>
                <label>
                  {t("hosts.tokenLabel")}
                  <input
                    required
                    type={visible ? "text" : "password"}
                    autoComplete="new-password"
                    name="token"
                  />
                </label>
                <button
                  type="button"
                  className="outline"
                  disabled={busy}
                  onClick={() => reveal(!visible)}
                >
                  {visible ? t("hosts.hideToken") : t("hosts.showToken")}
                </button>
              </>
            ) : (
              <CodeField value={code} set={set} disabled={busy} />
            )}
            <label>
              {t("hosts.aliasLabel")}{" "}
              {<small>{t("hosts.aliasOptional")}</small>}
              <input name="alias" placeholder={t("hosts.aliasPlaceholder")} />
            </label>
          </fieldset>
        ) : (
          <p>
            {reset
              ? t("hosts.resetConfirmBody")
              : t("hosts.deleteConfirmBody", { alias: dialog.alias })}
          </p>
        )}
        {add && manual && loading && (
          <BusyStatus label={t("hosts.addingVerify")} />
        )}
        {error}
        <div className="actions">
          <button
            type="button"
            className="outline"
            disabled={busy}
            onClick={close}
          >
            {t("common.cancel")}
          </button>
          <button
            disabled={busy}
            aria-busy={busy || undefined}
            data-pending={busy || undefined}
            data-loading={loading || undefined}
            className={add ? "primary" : "danger"}
          >
            <BusyLabel
              active={loading}
              busy={
                <>
                  <Spinner size={14} />
                  <span>
                    {add
                      ? t("hosts.adding")
                      : reset
                        ? t("hosts.resetting")
                        : t("hosts.deleting")}
                  </span>
                </>
              }
            >
              {add
                ? t("hosts.confirmAdd")
                : reset
                  ? t("hosts.confirmReset")
                  : t("hosts.confirmDelete")}
            </BusyLabel>
          </button>
        </div>
      </form>
    </Modal>
  );
}
