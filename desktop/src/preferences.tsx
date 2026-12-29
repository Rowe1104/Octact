import { useEffect, useRef, useState } from "react";
import { UpdatePanel, type Updater } from "./update.tsx";
import { api, Copy, Icon, useAction, useI18n } from "./common.tsx";
import type { Settings } from "./bridge/schema.ts";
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
  update,
}: {
  updater: Updater;
  cfg: Settings;
  version?: string;
  arch?: string;
  section: "general" | "mesh";
  changeTheme: (theme: string) => void;
  changing: boolean;
  update: (patch: Record<string, unknown>) => Promise<void>;
}) {
  const { locale, preference, setPreference, t } = useI18n();
  const [draft, edit] = useState<Partial<Draft>>({});
  const [visible, reveal] = useState(false),
    [stored, cache] = useState("");
  const { busy, run, error, clear } = useAction();
  const target = useRef<HTMLElement>(null);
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
  async function key() {
    return secret || stored || (await api("mesh_credentials")).mesh_secret;
  }
  function reset() {
    edit({});
    reveal(false);
    cache("");
    clear();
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
        if (dirty && !issue && !changing)
          void run(async () => {
            await update(patch);
            reset();
          });
      }}
    >
      <fieldset disabled={busy || changing}>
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
              >
                {["system", "dark", "light"].map((mode, i) => (
                  <button
                    type="button"
                    key={mode}
                    aria-pressed={cfg.theme === mode}
                    onClick={() => {
                      if (cfg.theme !== mode) changeTheme(mode);
                    }}
                  >
                    {t(themeOptionKeys[i])}
                  </button>
                ))}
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
                    disabled={value === "tray" && !cfg.tray_supported}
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
                value={name}
                onChange={(e) => edit({ ...draft, name: e.target.value })}
              />
            </label>
            <label>
              {t("settings.listenAddr")}{" "}
              <small>{t("settings.restartTag")}</small>
              <input
                required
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
              aria-label={t("settings.meshSwitchAria")}
              checked={mesh}
              onChange={(e) => {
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
                  value={network}
                  onChange={(e) => edit({ ...draft, network: e.target.value })}
                />
              </label>
              <label>
                {t("settings.networkSecret")}
                <input
                  autoComplete="new-password"
                  type={visible ? "text" : "password"}
                  value={secret || (visible ? stored : "")}
                  placeholder={t("settings.secretPlaceholder")}
                  onChange={(e) => {
                    edit({ ...draft, secret: e.target.value });
                    cache("");
                  }}
                />
              </label>
            </div>
            <div className="row compact">
              <button
                type="button"
                disabled={busy}
                onClick={() =>
                  run(async () => {
                    if (!visible && !secret) cache(await key());
                    else cache("");
                    reveal(!visible);
                  })
                }
              >
                {visible ? t("settings.hideSecret") : t("settings.showSecret")}
              </button>
              <button
                type="button"
                disabled={busy}
                onClick={() => {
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
            <label>
              {t("settings.customRelays")}
              <textarea
                rows={2}
                placeholder={t("settings.relaysPlaceholder")}
                value={relay}
                onChange={(e) => edit({ ...draft, relay: e.target.value })}
              />
            </label>
            <button
              type="button"
              className="outline"
              disabled={!cfg.default_relays}
              onClick={() =>
                edit({ ...draft, relay: cfg.default_relays!.join("\n") })
              }
            >
              {t("settings.restoreRelays")}
            </button>
          </div>
        </section>
        <UpdatePanel
          updater={updater}
          version={version}
          arch={arch}
          peers={cfg.inbound_peers.length}
        />
      </fieldset>
      <div className="save">
        {error}
        <div className="between">
          {issue ? (
            <span role="alert">{issue}</span>
          ) : (
            <small role="status">
              {dirty ? t("settings.dirty") : t("settings.synced")}
            </small>
          )}
          <div className="row">
            {dirty && (
              <button type="button" disabled={busy || changing} onClick={reset}>
                {t("settings.discard")}
              </button>
            )}
            <button
              className={dirty ? "primary" : "outline"}
              disabled={busy || changing || !dirty || !!issue}
            >
              {t("settings.save")}
            </button>
          </div>
        </div>
      </div>
    </form>
  );
}
