import { useEffect, useRef, useState } from "react";
import { UpdatePanel, type Updater } from "./update.tsx";
import { api, Banner, Copy, describe, Icon, useI18n } from "./common.tsx";
import type { Settings } from "./bridge/schema.ts";
import {
  BusyLabel,
  BusyStatus,
  createRequestGate,
  Spinner,
  useDelayedFlag,
  useTaskRunner,
} from "./feedback.tsx";
import { LOCALE_PREFERENCES, type MessageKey } from "./i18n.ts";
import { address, label, relays } from "./validation.ts";

type Draft = {
  close: Settings["close_behavior"];
  name: string;
  listen: string;
  mesh: boolean;
  network: string;
  secret: string;
  relay: string;
};

const languageOptionKeys: readonly MessageKey[] = [
  "settings.languageSystem",
  "settings.languageZhCN",
  "settings.languageEnUS",
];
const themeOptionKeys: readonly MessageKey[] = [
  "settings.themeSystem",
  "settings.themeDark",
  "settings.themeLight",
];

export function SettingsPage({
  updater,
  cfg,
  version,
  arch,
  section,
  changeTheme,
  changing,
  changingTheme = "",
  update,
}: {
  updater: Updater;
  cfg: Settings;
  version?: string;
  arch?: string;
  section: "general" | "mesh";
  changeTheme: (theme: string) => void;
  changing: boolean;
  changingTheme?: string;
  update: (patch: Record<string, unknown>) => Promise<void>;
}) {
  const { locale, preference, setPreference, t } = useI18n();
  const [draft, edit] = useState<Partial<Draft>>({});
  const [visible, reveal] = useState(false),
    [stored, cache] = useState(""),
    [savingMesh, setSavingMesh] = useState(false);
  const tasks = useTaskRunner();
  const secretGate = useRef(createRequestGate());
  const mountedRef = useRef(true);
  const themeLoading = useDelayedFlag(changing);
  const target = useRef<HTMLElement>(null);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);
  useEffect(() => {
    if (section !== "mesh") return;
    target.current?.focus({ preventScroll: true });
    target.current?.scrollIntoView({
      block: "start",
      behavior: matchMedia("(prefers-reduced-motion: reduce)").matches
        ? "instant"
        : "smooth",
    });
  }, [section]);

  const {
    close = cfg.close_behavior,
    name = cfg.name,
    listen = cfg.configured_listen,
    mesh = cfg.easytier_enabled,
    network = cfg.mesh_name,
    secret = "",
    relay = cfg.relay_peers?.join("\n") ?? "",
  } = draft;
  const { peers, error: invalid } = relays(relay, locale);
  // Live status polls and immediate theme changes must not overwrite edits.
  const patch = {
    ...(close !== cfg.close_behavior &&
      (close === "exit" || cfg.tray_supported) && { close_behavior: close }),
    ...(name !== cfg.name && { name }),
    ...(listen !== cfg.configured_listen && { listen_addr: listen }),
    ...(mesh !== cfg.easytier_enabled && { easytier_enabled: mesh }),
    ...(mesh && network !== cfg.mesh_name && { mesh_name: network }),
    ...(mesh && secret && { mesh_secret: secret }),
    ...(mesh &&
      peers.join("\n") !== (cfg.relay_peers ?? []).join("\n") && {
        relay_peers: peers,
      }),
  };
  const dirty = Object.keys(patch).length > 0;
  const issue = !label(name)
    ? t("settings.invalidAlias")
    : !address(listen, true)
      ? t("settings.invalidListen")
      : mesh
        ? !label(network)
          ? t("settings.invalidNetwork")
          : secret && !label(secret)
            ? t("settings.invalidSecret")
            : invalid
        : "";
  const saving = tasks.pending("save");
  const saveLoading = tasks.loading("save");
  const secretPending = tasks.pending("secret");
  const secretLoading = tasks.loading("secret");
  const saveError = tasks.error("save");
  const secretError = tasks.error("secret");
  const touchesMesh =
    "name" in patch ||
    "easytier_enabled" in patch ||
    "mesh_name" in patch ||
    "mesh_secret" in patch ||
    "relay_peers" in patch;
  async function key() {
    return secret || stored || (await api("mesh_credentials")).mesh_secret;
  }
  function reset() {
    secretGate.current.invalidate();
    edit({});
    reveal(false);
    cache("");
    tasks.clearError();
  }
  const status = !cfg.easytier_enabled
    ? t("hosts.meshOff")
    : cfg.easytier_connected
      ? t("hosts.meshOnline")
      : t("hosts.meshReconnecting");
  return (
    <form
      className="prefs"
      onSubmit={(e) => {
        e.preventDefault();
        if (dirty && !issue) {
          const meshPatch = touchesMesh;
          setSavingMesh(meshPatch);
          void tasks.run("save", async () => {
            try {
              await update(patch);
              if (mountedRef.current) reset();
            } finally {
              if (mountedRef.current) setSavingMesh(false);
            }
          });
        }
      }}
    >
      <div className="settings-section">
        <section className="panel">
          <h2>
            <Icon name="settings" size={19} />
            {t("settings.generalHeading")}
          </h2>
          <div className="settings-options">
            <div className="between">
              <b>{t("settings.themeLabel")}</b>
              <div
                className="segment"
                role="group"
                aria-label={t("settings.themeLabel")}
                aria-busy={changing || undefined}
              >
                {["system", "dark", "light"].map((mode, i) => {
                  const activeMode = changingTheme === mode;
                  return (
                    <button
                      type="button"
                      key={mode}
                      disabled={changing}
                      aria-pressed={cfg.theme === mode}
                      aria-busy={activeMode || undefined}
                      data-pending={activeMode || undefined}
                      data-loading={(activeMode && themeLoading) || undefined}
                      onClick={() => {
                        if (cfg.theme !== mode) changeTheme(mode);
                      }}
                    >
                      {activeMode && themeLoading && <Spinner size={12} />}
                      {t(themeOptionKeys[i])}
                    </button>
                  );
                })}
              </div>
            </div>
            <div className="between">
              <b>{t("settings.languageLabel")}</b>
              <div
                className="segment"
                role="group"
                aria-label={t("settings.languageLabel")}
              >
                {LOCALE_PREFERENCES.map((pref, i) => (
                  <button
                    type="button"
                    key={pref}
                    aria-pressed={preference === pref}
                    onClick={() => {
                      if (preference !== pref) setPreference(pref);
                    }}
                  >
                    {t(languageOptionKeys[i])}
                  </button>
                ))}
              </div>
            </div>
            <div className="between">
              <b>{t("settings.closeLabel")}</b>
              <div
                className="segment"
                role="group"
                aria-label={t("settings.closeLabel")}
              >
                {(["tray", "exit"] as const).map((value) => (
                  <button
                    type="button"
                    key={value}
                    disabled={
                      saving || (value === "tray" && !cfg.tray_supported)
                    }
                    aria-pressed={
                      (cfg.tray_supported ? close : "exit") === value
                    }
                    onClick={() => edit({ ...draft, close: value })}
                  >
                    {value === "tray"
                      ? t("settings.closeTray")
                      : t("settings.closeExit")}
                  </button>
                ))}
              </div>
            </div>
          </div>
          {!cfg.tray_supported && (
            <small className="tray-note" role="status">
              {t("settings.noTrayNote")}
            </small>
          )}
          <div className="settings-pair">
            <label>
              {t("settings.localAlias")}
              <input
                required
                disabled={saving}
                value={name}
                onChange={(e) => edit({ ...draft, name: e.target.value })}
              />
            </label>
            <label>
              {t("settings.listenAddr")}{" "}
              <small>{t("settings.restartTag")}</small>
              <input
                required
                disabled={saving}
                value={listen}
                onChange={(e) => edit({ ...draft, listen: e.target.value })}
              />
            </label>
          </div>
          {cfg.restart_required && <small>{t("hosts.restartRequired")}</small>}
        </section>
        <section
          className="panel mesh"
          id="settings-mesh"
          ref={target}
          tabIndex={-1}
          aria-labelledby="mesh-heading"
        >
          <div className="between">
            <h2 id="mesh-heading">
              <Icon name="mesh" size={19} />
              {t("settings.meshHeading")}
            </h2>
            <input
              type="checkbox"
              role="switch"
              disabled={saving}
              aria-label={t("settings.meshSwitchAria")}
              checked={mesh}
              onChange={(e) => {
                secretGate.current.invalidate();
                edit({ ...draft, mesh: e.target.checked });
                reveal(false);
                cache("");
              }}
            />
          </div>
          <div className="row mesh-state">
            <span
              className={cfg.easytier_connected ? "yes" : "muted"}
              role="status"
            >
              {status}
            </span>
            {cfg.easytier_enabled && (
              <small>
                {t("settings.virtualIp")} {cfg.mesh_ip || "—"}
              </small>
            )}
            {cfg.easytier_enabled !== mesh && (
              <small>
                {mesh
                  ? t("settings.saveToEnable")
                  : t("settings.saveToDisable")}
              </small>
            )}
          </div>
          <div className="mesh-fields" hidden={!mesh}>
            <div className="settings-pair">
              <label>
                {t("settings.networkName")}
                <input
                  required={mesh}
                  disabled={saving}
                  value={network}
                  onChange={(e) => edit({ ...draft, network: e.target.value })}
                />
              </label>
              <label>
                {t("settings.networkSecret")}
                <input
                  autoComplete="new-password"
                  disabled={saving}
                  type={visible ? "text" : "password"}
                  value={secret || (visible ? stored : "")}
                  placeholder={t("settings.secretPlaceholder")}
                  onChange={(e) => {
                    secretGate.current.invalidate();
                    edit({ ...draft, secret: e.target.value });
                    cache("");
                  }}
                />
              </label>
            </div>
            <div className="row compact">
              <button
                type="button"
                disabled={saving || secretPending}
                aria-busy={secretPending || undefined}
                data-pending={secretPending || undefined}
                data-loading={secretLoading || undefined}
                onClick={() => {
                  if (visible) {
                    secretGate.current.invalidate();
                    cache("");
                    reveal(false);
                    tasks.clearError("secret");
                    return;
                  }
                  if (secret) {
                    reveal(true);
                    return;
                  }
                  const ticket = secretGate.current.next();
                  void tasks.run("secret", async () => {
                    const value = await key();
                    if (!mountedRef.current || !ticket.isCurrent()) return;
                    cache(value);
                    reveal(true);
                  });
                }}
              >
                <BusyLabel
                  active={secretLoading}
                  busy={
                    <>
                      <Spinner size={14} />
                      <span>{t("settings.readingSecret")}</span>
                    </>
                  }
                >
                  {visible
                    ? t("settings.hideSecret")
                    : t("settings.showSecret")}
                </BusyLabel>
              </button>
              <button
                type="button"
                disabled={saving}
                onClick={() => {
                  secretGate.current.invalidate();
                  edit({
                    ...draft,
                    secret: Array.from(
                      crypto.getRandomValues(new Uint8Array(32)),
                      (b) => b.toString(16).padStart(2, "0"),
                    ).join(""),
                  });
                  cache("");
                  reveal(false);
                }}
              >
                {t("settings.generateKey")}
              </button>
              <Copy
                label={t("settings.copyCredentials")}
                value={async () =>
                  t("settings.credentialsText", {
                    network,
                    secret: await key(),
                  })
                }
              />
              <small>
                {secret || network !== cfg.mesh_name
                  ? t("settings.copyCredentialsDraft")
                  : t("settings.copyCredentialsTrusted")}
              </small>
            </div>
            {secretError && (
              <Banner alert close={() => tasks.clearError("secret")}>
                {describe(secretError.raw, locale)}
              </Banner>
            )}
            <label>
              {t("settings.customRelays")}
              <textarea
                rows={2}
                disabled={saving}
                placeholder={t("settings.relaysPlaceholder")}
                value={relay}
                onChange={(e) => edit({ ...draft, relay: e.target.value })}
              />
            </label>
            <button
              type="button"
              className="outline"
              disabled={saving || !cfg.default_relays}
              onClick={() =>
                edit({ ...draft, relay: cfg.default_relays!.join("\n") })
              }
            >
              {t("settings.restoreRelays")}
            </button>
          </div>
        </section>
      </div>
      <UpdatePanel
        updater={updater}
        version={version}
        arch={arch}
        peers={cfg.inbound_peers.length}
      />
      <div className="save">
        {saveError && (
          <Banner alert close={() => tasks.clearError("save")}>
            {describe(saveError.raw, locale)}
          </Banner>
        )}
        <div className="between">
          {issue ? (
            <span role="alert">{issue}</span>
          ) : saveLoading ? (
            <BusyStatus
              label={
                savingMesh
                  ? t("settings.savingMeshStatus")
                  : t("settings.savingStatus")
              }
            />
          ) : (
            <small role="status">
              {dirty ? t("settings.dirty") : t("settings.synced")}
            </small>
          )}
          <div className="row">
            {dirty && (
              <button type="button" disabled={saving} onClick={reset}>
                {t("settings.discard")}
              </button>
            )}
            <button
              className={dirty ? "primary" : "outline"}
              disabled={saving || !dirty || !!issue}
              aria-busy={saving || undefined}
              data-pending={saving || undefined}
              data-loading={saveLoading || undefined}
            >
              <BusyLabel
                active={saveLoading}
                busy={
                  <>
                    <Spinner size={14} />
                    <span>{t("common.saving")}</span>
                  </>
                }
              >
                {t("settings.save")}
              </BusyLabel>
            </button>
          </div>
        </div>
      </div>
    </form>
  );
}
