import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { UpdatePanel, type Updater } from "./update.tsx";
import {
  About,
  OptionSwitch,
  type DesktopOptions,
} from "./desktop-options.tsx";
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
import { SegmentedControl } from "./segmented.tsx";
import { address, label, relays } from "./validation.ts";

type Draft = {
  close: Settings["close_behavior"];
  name: string;
  listen: string;
  mesh: boolean;
  network: string;
  secretNetwork: string;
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

// Only submitted fields and their save lifecycle survive page changes.
export function useSettingsForm() {
  const [submitted, remember] = useState<Partial<Draft>>();
  const [write, setWrite] = useState<
    "ordinary" | "credentials" | "acknowledged"
  >();
  const tasks = useTaskRunner();
  return { submitted, remember, write, setWrite, tasks };
}

export function SettingsPage({
  updater,
  options,
  cfg,
  version,
  arch,
  section,
  sectionRequest,
  changeTheme,
  changing,
  changingTheme = "",
  form,
  submit,
  verification,
  verify,
}: {
  updater: Updater;
  options: DesktopOptions;
  cfg: Settings;
  version?: string;
  arch?: string;
  section: "general" | "mesh" | "update";
  sectionRequest: number;
  changeTheme: (theme: string) => void;
  changing: boolean;
  changingTheme?: string;
  form: ReturnType<typeof useSettingsForm>;
  submit: (patch: Record<string, unknown>) => void;
  verification?: "waiting" | "failed";
  verify: () => void;
}) {
  const { locale, preference, setPreference, t } = useI18n();
  const [edits, setEdits] = useState<Partial<Draft>>();
  const draft = edits ?? form.submitted ?? {};
  const [visible, reveal] = useState(false),
    [stored, cache] = useState(""),
    [copyVersion, resetCopy] = useState(0);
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
    if (section === "general") return;
    const node =
      section === "mesh"
        ? target.current
        : document.getElementById("settings-update");
    node?.focus({ preventScroll: true });
    node?.scrollIntoView({
      block: "start",
      behavior: matchMedia("(prefers-reduced-motion: reduce)").matches
        ? "instant"
        : "smooth",
    });
  }, [section, sectionRequest]);

  const saved = {
    close: cfg.close_behavior,
    name: cfg.name,
    listen: cfg.configured_listen,
    mesh: cfg.easytier_enabled,
    network: cfg.mesh_name,
    secret: "",
    relay: cfg.relay_peers?.join("\n") ?? "",
  };
  const {
    close = saved.close,
    name = saved.name,
    listen = saved.listen,
    mesh = saved.mesh,
    network = draft.secretNetwork ?? saved.network,
    secret = saved.secret,
    relay = saved.relay,
  } = draft;
  const { peers, error: invalid } = relays(relay, locale);
  // Live status polls and immediate theme changes must not overwrite edits.
  const patch = {
    ...(close !== cfg.close_behavior &&
      (close === "exit" || cfg.tray_supported) && { close_behavior: close }),
    ...(name !== cfg.name && { name }),
    ...(listen !== cfg.configured_listen && { listen_addr: listen }),
    ...(mesh !== cfg.easytier_enabled && { easytier_enabled: mesh }),
    ...(mesh &&
      draft.network !== undefined &&
      network !== cfg.mesh_name && { mesh_name: network }),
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
            : secret && draft.network === undefined && network !== cfg.mesh_name
              ? t("settings.networkChanged")
              : invalid
        : "";
  const savePending = form.tasks.pending("save");
  const saving = savePending || !!form.write;
  const credentialWrite = form.write === "ordinary" ? undefined : form.write;
  const saveLoading = form.tasks.loading("save");
  const secretPending = tasks.pending("secret");
  const secretLoading = tasks.loading("secret");
  const saveError = form.tasks.error("save");
  const secretError = tasks.error("secret");
  const touchesMesh =
    "name" in patch ||
    "easytier_enabled" in patch ||
    "mesh_name" in patch ||
    "mesh_secret" in patch ||
    "relay_peers" in patch;
  function invalidateSecret(hide = true) {
    secretGate.current.invalidate();
    resetCopy((n) => n + 1);
    tasks.clearError("secret");
    if (hide) reveal(false);
    cache("");
  }
  useLayoutEffect(() => {
    // Changing the source also invalidates a pending read or a previous
    // copy confirmation when only the secret was rotated.
    invalidateSecret();
  }, [cfg.mesh_name, cfg.mesh_secret_set, credentialWrite]);

  function edit<K extends keyof typeof saved>(field: K, value: Draft[K]) {
    if (saving) return;
    const next = { ...draft, [field]: value };
    if (field === "secret") next.secretNetwork = value ? network : undefined;

    // Reverting a single field also retracts it from the failed submission.
    // A later, unsubmitted edit stays local and cannot revive the old value.
    const restored = value === saved[field];
    const sameRelays =
      field === "relay" &&
      relays(String(value), locale).peers.join("\n") === saved.relay;
    if (restored || sameRelays) {
      function retract(source: Partial<Draft>) {
        const rest = { ...source };
        delete rest[field];
        if (field === "secret") delete rest.secretNetwork;
        if (field === "network" && rest.secret)
          rest.secretNetwork = cfg.mesh_name;
        return rest;
      }
      form.remember((previous) => {
        if (previous?.[field] === undefined) return previous;
        const rest = retract(previous);
        return Object.values(rest).some((v) => v !== undefined)
          ? rest
          : undefined;
      });
      // Keep whitespace while the user is still typing a relay list.
      if (restored) {
        setEdits(retract(next));
        return;
      }
    }
    setEdits(next);
  }

  function reset() {
    invalidateSecret();
    form.tasks.clearError("save");
    form.remember(undefined);
    setEdits(undefined);
  }
  // Theme verification and unrelated saves do not change the source.
  // Once the credential write succeeds, read both fields from the server
  // even if a concurrent theme change still needs verification.
  const copyDraft = !credentialWrite && (!!secret || network !== cfg.mesh_name);
  const copyBlocked =
    credentialWrite === "credentials" ||
    (copyDraft && (!label(network) || (!!secret && !label(secret))));
  async function copyCredentials() {
    if (copyDraft && secret)
      return t("settings.credentialsText", { network, secret });
    const current = await api("mesh_credentials");
    // A name-only draft inherits the secret from its own saved network.
    // Do not silently combine it with another network's credentials.
    if (copyDraft && current.mesh_name !== cfg.mesh_name)
      throw new Error("ERR_INVALID_CONFIG");
    return t("settings.credentialsText", {
      network: copyDraft ? network : current.mesh_name,
      secret: current.mesh_secret,
    });
  }
  const status = !cfg.easytier_enabled
    ? t("hosts.meshOff")
    : cfg.easytier_connected
      ? t("hosts.meshOnline")
      : t("hosts.meshReconnecting");
  return (
    <form
      className="prefs"
      data-editing={dirty || visible || undefined}
      onSubmit={(e) => {
        e.preventDefault();
        if (dirty && !issue && !saving && !verification) {
          // Exclude untouched defaults and edits hidden by disabling mesh.
          form.remember({
            name: patch.name,
            listen: patch.listen_addr,
            close: patch.close_behavior,
            mesh: patch.easytier_enabled,
            network: patch.mesh_name,
            secret: patch.mesh_secret,
            secretNetwork: patch.mesh_secret ? network : undefined,
            relay: patch.relay_peers?.join("\n"),
          });
          setEdits(undefined);
          submit(patch);
        }
      }}
    >
      <div className="settings-section">
        <section className="panel settings-general">
          <h2>
            <Icon name="settings" size={19} />
            {t("settings.generalHeading")}
          </h2>
          <div className="settings-options">
            <div className="between settings-option-row">
              <b>{t("settings.themeLabel")}</b>
              <SegmentedControl
                equalWidth
                ariaLabel={t("settings.themeLabel")}
                value={cfg.theme}
                disabled={changing}
                busy={!!changingTheme}
                options={(["system", "dark", "light"] as const).map(
                  (mode, i) => ({
                    value: mode,
                    label: t(themeOptionKeys[i]),
                    pending: changingTheme === mode,
                    loading: changingTheme === mode && themeLoading,
                  }),
                )}
                onChange={(mode) => {
                  if (cfg.theme !== mode) changeTheme(mode);
                }}
              />
            </div>
            <div className="between settings-option-row">
              <b>{t("settings.languageLabel")}</b>
              <SegmentedControl
                equalWidth
                ariaLabel={t("settings.languageLabel")}
                value={preference}
                options={LOCALE_PREFERENCES.map((pref, i) => ({
                  value: pref,
                  label: t(languageOptionKeys[i]),
                }))}
                onChange={(pref) => {
                  if (preference !== pref) setPreference(pref);
                }}
              />
            </div>
            <OptionSwitch field="autostart" options={options} />
            <div className="between settings-option-row">
              <b>{t("settings.closeLabel")}</b>
              <SegmentedControl
                equalWidth
                ariaLabel={t("settings.closeLabel")}
                value={cfg.tray_supported ? close : "exit"}
                disabled={saving}
                options={(["tray", "exit"] as const).map((value) => ({
                  value,
                  label:
                    value === "tray"
                      ? t("settings.closeTray")
                      : t("settings.closeExit"),
                  disabled: value === "tray" && !cfg.tray_supported,
                }))}
                onChange={(value) => edit("close", value)}
              />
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
                onChange={(e) => edit("name", e.target.value)}
              />
            </label>
            <label>
              {t("settings.listenAddr")}{" "}
              <small>{t("settings.restartTag")}</small>
              <input
                required
                disabled={saving}
                value={listen}
                onChange={(e) => edit("listen", e.target.value)}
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
                invalidateSecret();
                edit("mesh", e.target.checked);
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
                  onChange={(e) => {
                    invalidateSecret();
                    edit("network", e.target.value);
                  }}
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
                    invalidateSecret(false);
                    edit("secret", e.target.value);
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
                    invalidateSecret();
                    return;
                  }
                  if (secret) {
                    reveal(true);
                    return;
                  }
                  const ticket = secretGate.current.next();
                  void tasks.run("secret", async () => {
                    try {
                      const value = await api("mesh_credentials");
                      if (!mountedRef.current || !ticket.isCurrent()) return;
                      cache(value.mesh_secret);
                      reveal(true);
                    } catch (e) {
                      if (mountedRef.current && ticket.isCurrent()) throw e;
                    }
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
                  invalidateSecret();
                  edit(
                    "secret",
                    Array.from(
                      crypto.getRandomValues(new Uint8Array(32)),
                      (b) => b.toString(16).padStart(2, "0"),
                    ).join(""),
                  );
                }}
              >
                {t("settings.generateKey")}
              </button>
              <Copy
                key={copyVersion}
                label={t("settings.copyCredentials")}
                value={copyBlocked ? undefined : copyCredentials}
              />
              <small>
                {copyDraft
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
                onChange={(e) => edit("relay", e.target.value)}
              />
            </label>
            <button
              type="button"
              className="outline"
              disabled={saving || !cfg.default_relays}
              onClick={() => edit("relay", cfg.default_relays!.join("\n"))}
            >
              {t("settings.restoreRelays")}
            </button>
          </div>
        </section>
      </div>
      <UpdatePanel
        updater={updater}
        options={options}
        version={version}
        arch={arch}
        peers={cfg.inbound_peers.map((p) => p.peer_id + "@" + p.connected_at)}
      />
      <About options={options} />
      <div className="save">
        {saveError && (
          <Banner alert close={() => form.tasks.clearError("save")}>
            {describe(saveError.raw, locale)}
          </Banner>
        )}
        <div className="between">
          {verification === "failed" ? (
            <div className="row">
              <small role="status">{t("settings.unverified")}</small>
              <button type="button" onClick={verify}>
                {t("settings.retryRead")}
              </button>
            </div>
          ) : issue ? (
            <span role="alert">{issue}</span>
          ) : saveLoading ? (
            <BusyStatus
              label={
                touchesMesh
                  ? t("settings.savingMeshStatus")
                  : t("settings.savingStatus")
              }
            />
          ) : verification ? (
            <BusyStatus label={t("settings.verifying")} />
          ) : (
            <small
              role="status"
              className={dirty ? "save-status dirty" : "save-status"}
            >
              {dirty
                ? t("settings.dirty")
                : options.snapshot?.storage_error === "ERR_PREFERENCES_WRITE"
                  ? t("settings.preferencesUnsaved")
                  : options.snapshot?.storage_error
                    ? t("settings.readFailed")
                    : t("settings.synced")}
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
              disabled={saving || !!verification || !dirty || !!issue}
              aria-busy={savePending || undefined}
              data-pending={savePending || undefined}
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
