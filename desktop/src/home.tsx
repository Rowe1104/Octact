import { useEffect, useLayoutEffect, useRef, useState } from "react";
import {
  api,
  Banner,
  Toolbar,
  Btn,
  Copy,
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
import type { Host, Settings, InboundPeer } from "./bridge/schema.ts";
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
  online: boolean;
  probing: boolean;
  refresh: (mode?: "manual" | "force", removedId?: string) => Promise<void>;
  updated: string;
  openMesh: () => void;
};
export function Home({
  cfg,
  local,
  hosts,
  online,
  probing,
  refresh,
  updated,
  openMesh,
  openInboundLog,
}: Props) {
  const { t } = useI18n();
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
          (!state || h.online === (state === "online")) &&
          h.alias.toLowerCase().includes(query.trim().toLowerCase()),
      );
  const current = hosts.find((h) => h.node_id === dialog);
  const close = () => show(undefined);
  function done(msg: string, removedId?: string) {
    notify(msg);
    close();
    void refresh("force", removedId);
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
      <div className="cards">
        {shown.map((h) => (
          <HostCard key={h.node_id} h={h} open={() => show(h.node_id)} />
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
          h={current}
          version={local?.status?.version}
          close={close}
          done={done}
          refresh={refresh}
        />
      )}
      {(dialog === "add" || dialog === "reset") && (
        <HostDialog dialog={dialog} close={close} done={done} />
      )}
    </>
  );
}
export function Connection({ h }: { h: Host }) {
  const { t } = useI18n();
  const mode = h.connection,
    ms = h.latency_ms;
  const reasonKey = (
    {
      ERR_AUTH: "hosts.reasonAuth",
      ERR_NODE_UNREACHABLE: "hosts.reasonUnreachable",
      ERR_TIMEOUT: "hosts.reasonTimeout",
    } as Record<string, MessageKey>
  )[h.error_code ?? ""];
  return (
    <span className="row stats">
      <i className={h.online ? "online" : ""} />
      {h.online ? t("hosts.statusOnline") : t("hosts.statusOffline")}
      {h.online ? (
        <>
          {mode && (
            <small
              className={
                "tag " +
                (mode === "lan"
                  ? "inbound"
                  : mode === "easytier"
                    ? "outbound"
                    : "")
              }
            >
              {mode === "lan"
                ? "LAN"
                : mode === "easytier"
                  ? "EasyTier"
                  : mode === "local"
                    ? t("common.local")
                    : mode}
            </small>
          )}
          <small className={ms < 30 ? "yes" : ms <= 150 ? "medium" : "bad"}>
            {ms} ms
          </small>
        </>
      ) : (
        <small className="bad" title={h.error_code}>
          {reasonKey ? t(reasonKey) : t("hosts.reasonFailed")}
          {h.error_code &&
            h.error_code !== "ERR_NODE_UNREACHABLE" &&
            " · " + h.error_code}
        </small>
      )}
    </span>
  );
}
function HostCard({ h, open }: { h: Host; open: () => void }) {
  const { t } = useI18n();
  return (
    <button
      className="panel host"
      onClick={open}
      aria-label={t("hosts.cardAria", { alias: h.alias })}
    >
      <span className="row">
        <span className={"tile " + h.os}>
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
      <Connection h={h} />
    </button>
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
  version,
  close,
  done,
  refresh,
}: {
  h: Host;
  version?: string;
  close: () => void;
  done: (msg: string, removedId?: string) => void;
  refresh: () => Promise<void>;
}) {
  const { t } = useI18n();
  // Testing changes the active editor too. Serialize both actions even
  // before the disabled state has reached the DOM.
  const edit = useAction();
  const [mode, set] = useState(""),
    [alias, rename] = useState(h.alias),
    [code, change] = useState(""),
    [tested, result] = useState("");
  const s = h.status,
    display = s?.has_display ?? (h.online ? h.has_display : undefined);
  function select(m: string) {
    edit.clear();
    if (m === "alias") rename(h.alias);
    if (m === "code") change("");
    set(m);
    result("");
  }
  return (
    <Modal drawer title={h.alias} close={close} busy={edit.busy}>
      <div className="stack">
        <Connection h={h} />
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
          <Btn
            className="primary"
            disabled={edit.busy}
            icon="ping"
            onClick={() =>
              edit.run(async () => {
                select("");
                const start = performance.now();
                try {
                  await api("host_status", { host: h.node_id });
                  result(
                    t("hosts.testSuccess", {
                      ms: Math.round(performance.now() - start),
                    }),
                  );
                } finally {
                  await refresh();
                }
              })
            }
          >
            {t("hosts.testConnection")}
          </Btn>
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
        {mode === "delete" && (
          <HostDialog dialog={h} close={() => select("")} done={done} />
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
}: {
  dialog: Dialog;
  close: () => void;
  done: (msg: string, removedId?: string) => void;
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
              done(t("hosts.hostAdded", { alias: result.alias }));
            } else if (reset) {
              await api("reset_token");
              done(t("hosts.keyResetDone"));
            } else {
              await api("hosts_delete", { node_id: dialog.node_id });
              done(
                t("hosts.hostDeleted", { alias: dialog.alias }),
                dialog.node_id,
              );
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
