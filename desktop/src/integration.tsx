import { useEffect, useState, useRef } from "react";
import {
  api,
  Banner,
  Btn,
  Copy,
  describe,
  Icon,
  Modal,
  useAction,
  useI18n,
} from "./common.tsx";
import {
  BusyButton,
  BusyStatus,
  Spinner,
  useDelayedFlag,
} from "./feedback.tsx";
import type { Locale } from "./i18n.ts";
import type { Integration } from "./bridge/schema.ts";
import { Catalog } from "./catalog.tsx";
import { SegmentedControl } from "./segmented.tsx";
import {
  configure,
  eligible,
  verify,
  type Outcome,
  type Client,
  type Operation,
} from "./connect.ts";
import orca from "./clients/orca.png?inline";
import claude from "./clients/claude-code.png?inline";
import codex from "./clients/codex.png?inline";
import antigravity from "./clients/antigravity.png?inline";
import cursor from "./clients/cursor.png?inline";

const icons = new Map(
  Object.entries({ orca, "claude-code": claude, codex, antigravity, cursor }),
);
function Logo({ id }: { id: string }) {
  const src = icons.get(id);
  return src ? (
    <img
      className="client-logo"
      data-product={id}
      src={src}
      alt=""
      width="32"
      height="32"
    />
  ) : null;
}
function Disclosure({
  label,
  open,
  toggle,
}: {
  label: string;
  open: boolean;
  toggle: () => void;
}) {
  return (
    <Btn
      icon="down"
      className="disclosure"
      aria-expanded={open}
      onClick={toggle}
    >
      {label}
    </Btn>
  );
}

function Advanced({
  info,
  context,
  toml,
  select,
  clear,
}: {
  info: Integration;
  context?: Client;
  toml: boolean;
  select: (toml: boolean) => void;
  clear: () => void;
}) {
  const { t } = useI18n();
  const matches = context && toml === (context.id === "codex");
  const snippet = toml ? info.mcp_toml_snippet : info.mcp_json_snippet;
  const label = t(toml ? "integration.tabToml" : "integration.tabJson");
  return (
    <section className="quick stack" tabIndex={-1}>
      {matches && context.config_path && snippet && (
        <div className="between">
          <small>
            {t(context.error ? "connect.fixFirst" : "connect.merge", {
              name: context.name,
              format: toml ? "TOML" : "JSON",
            })}{" "}
            <code>{context.config_path}</code>
          </small>
          <Btn title={t("common.dismiss")} icon="close" onClick={clear} />
        </div>
      )}
      <div className="between">
        <div className="row">
          <SegmentedControl
            size="compact"
            ariaLabel={t("connect.advanced")}
            value={toml ? "toml" : "json"}
            options={[
              { value: "json", label: t("integration.tabJson") },
              { value: "toml", label: t("integration.tabToml") },
            ]}
            onChange={(format) => select(format === "toml")}
          />
          <small>{t("integration.quickStdio")}</small>
        </div>
        <Copy
          key={label}
          label={t("integration.copySnippet", { label })}
          value={snippet}
        />
      </div>
      <pre>{snippet || t("integration.snippetUnavailable")}</pre>
      <small>
        {t("connect.advancedHint")} {t("integration.mcpOptionalNote")}
      </small>
      <Catalog data={info} />
    </section>
  );
}

function Diagnostics({
  client,
  advanced,
  preview,
  recheck,
  disabled,
}: {
  client: Client;
  advanced: () => void;
  preview: () => void;
  recheck: () => void;
  disabled: boolean;
}) {
  const { t } = useI18n();
  const code =
    client.error?.match(/^ERR_[A-Z_]+$/)?.[0] ??
    (client.id === "orca" && client.error?.includes("OCTACT_ORCA_MCP_CONFIG")
      ? "ERR_CONFIG_PATH"
      : "ERR_INVALID_CONFIG");
  const explanation =
    code === "ERR_CONFIG_PATH"
      ? client.error
      : code === "ERR_MCP_CONFLICT"
        ? t("connect.conflict")
        : code === "ERR_INVALID_CONFIG"
          ? t("connect.badConfig")
          : t("connect.unreadable");
  return (
    <>
      <div className="issue">
        <Icon name="warning" size={19} />
        <div>
          <strong>{t("connect.safe")}</strong>
          <p>{explanation}</p>
        </div>
      </div>
      <details className="technical">
        <summary>{t("connect.details")}</summary>
        <dl className="kv">
          <div>
            <dt>{t("integration.configPath")}</dt>
            <dd>{client.config_path}</dd>
          </div>
          <div>
            <dt>{t("connect.code")}</dt>
            <dd>{code}</dd>
          </div>
          {!!client.error_line && (
            <div>
              <dt>{t("connect.line")}</dt>
              <dd>{t("connect.atLine", { line: client.error_line })}</dd>
            </div>
          )}
          <div>
            <dt>{t("connect.diagnosis")}</dt>
            <dd>
              {client.error === code || code === "ERR_CONFIG_PATH"
                ? t("connect.source")
                : client.error}
            </dd>
          </div>
        </dl>
      </details>
      <div className="row">
        <button className="outline" onClick={advanced}>
          {t("connect.advanced")}
        </button>
        <button className="outline" onClick={preview}>
          {t("connect.previewLink")}
        </button>
        <Btn disabled={disabled} icon="refresh" onClick={recheck}>
          {t("connect.recheck")}
        </Btn>
      </div>
    </>
  );
}
function Settings({
  client: c,
  info,
  disabled,
  change,
  operation,
  waiting,
}: {
  operation?: Operation;
  waiting: boolean;
  client: Client;
  info: Integration;
  disabled: boolean;
  change: (op: Operation) => void;
}) {
  const { t } = useI18n();
  const [confirm, ask] = useState(false);
  const removeButton = useRef<HTMLButtonElement>(null);
  const shared = info.clients.some(
    (other) => other.id !== c.id && other.skills_dir === c.skills_dir,
  );
  if (confirm)
    return (
      <section
        className="remove-question"
        aria-label={t("integration.removeModalTitle")}
      >
        <div className="stack remove-note" tabIndex={0}>
          <strong>{t("integration.removeModalBody", { name: c.name })}</strong>
          <p>{t("connect.removeHint")}</p>
          <code>{c.config_path}</code>
          {shared && (
            <p>
              {t("integration.removeModalShared")} <code>{c.skills_dir}</code>
            </p>
          )}
        </div>
        <div className="actions">
          <button
            className="outline"
            autoFocus
            disabled={disabled}
            onClick={() => {
              ask(false);
              requestAnimationFrame(() => removeButton.current?.focus());
            }}
          >
            {t("common.cancel")}
          </button>
          <BusyButton
            pending={operation === "remove"}
            loading={waiting && operation === "remove"}
            busyLabel={t("integration.removing")}
            className="danger"
            disabled={disabled}
            onClick={() => change("remove")}
          >
            {t("integration.confirmRemove")}
          </BusyButton>
        </div>
      </section>
    );
  return (
    <>
      <small>{t("connect.localOnly")}</small>
      <div>
        <div className="config-row">
          <div>
            <strong>{t("connect.service")}</strong>
            <code>{c.config_path}</code>
          </div>
          <span>
            {t(c.mcp_installed ? "connect.configured" : "connect.missing")}
          </span>
        </div>
        <div className="config-row">
          <div>
            <strong>{t("integration.tabSkills")}</strong>{" "}
            {shared && <small>{t("integration.sharedSkillsDir")}</small>}
            <code>{c.skills_dir}</code>
          </div>
          <span>
            {c.skills_installed
              ? info.skills.length
                ? t("connect.installed", { count: info.skills.length })
                : t("connect.configured")
              : t("connect.notComplete")}
          </span>
        </div>
      </div>
      <div className="row">
        {c.mcp_installed && (
          <BusyButton
            pending={operation === "skills"}
            loading={waiting && operation === "skills"}
            busyLabel={t("integration.updating")}
            disabled={disabled}
            className="outline"
            onClick={() => change("skills")}
          >
            {t(c.skills_installed ? "connect.update" : "connect.add")}
          </BusyButton>
        )}
        <BusyButton
          pending={operation === "configure"}
          loading={waiting && operation === "configure"}
          busyLabel={t("integration.installing")}
          disabled={disabled}
          className="outline"
          onClick={() => change("configure")}
        >
          {t(c.mcp_installed ? "connect.reconfigure" : "connect.apply")}
        </BusyButton>
      </div>
      {(c.mcp_installed || c.can_remove_skills) && (
        <section className="disconnect">
          <button
            ref={removeButton}
            className="outline bad"
            disabled={disabled}
            onClick={() => ask(true)}
          >
            {t("connect.remove")}
          </button>
        </section>
      )}
      <details className="technical">
        <summary>{t("integration.copyPaths")}</summary>
        <div className="row">
          <Copy label={t("integration.copyConfigPath")} value={c.config_path} />
          <Copy label={t("integration.copySkillsDir")} value={c.skills_dir} />
        </div>
      </details>
    </>
  );
}

type Feedback = {
  items: Outcome[];
  op: Operation;
  current?: Client;
  count: number;
};
function Report({
  feedback,
  latest,
  close,
}: {
  feedback: Feedback;
  latest?: Integration;
  close: () => void;
}) {
  const { t, locale } = useI18n();
  const { items, current, count, op } = feedback;
  const uncertain = items.some((item) => item.unknown);
  const failed = items.some(
    (item) => item.error || (!current && !verify(item.client, op, latest)),
  );
  return (
    <>
      {current && (
        <div className="row oct-batch-status" role="status">
          <Spinner size={16} />
          {count > 1
            ? t("integration.installProgress", {
                name: current.name,
                current: items.length + 1,
                total: count,
              })
            : t("connect.working", { name: current.name, index: 1, count })}
        </div>
      )}
      {items.length > 0 && (
        <Banner alert={failed} close={current ? undefined : close}>
          {items.map(({ client, error, backup }) => {
            const name = client.name;
            const reason = error ? describe(error, locale) : "";
            return (
              <div
                key={client.id}
                className={
                  error || (!current && !verify(client, op, latest))
                    ? "bad"
                    : "report-item"
                }
              >
                {error
                  ? t("integration.failed", { name, error: reason }) +
                    (reason === "ERR_SETUP_IO"
                      ? " · " + t("connect.failedWrite")
                      : "")
                  : current
                    ? name + " · " + t("connect.checking")
                    : !verify(client, op, latest)
                      ? name + " · " + t("connect.uncertain")
                      : t(
                          op === "remove"
                            ? "integration.removed"
                            : "connect.done",
                          { name },
                        )}
                {backup && t("integration.backup", { path: backup })}
              </div>
            );
          })}
          {uncertain
            ? t("connect.stopped")
            : !current &&
              items.some(
                (item) => !item.error && verify(item.client, op, latest),
              ) && (
                <span className="report-item">
                  {t("integration.reloadHint")}
                </span>
              )}
        </Banner>
      )}
    </>
  );
}

// Keep the write lock and the last outcome in the workbench. Visiting
// another page must neither cancel a submitted batch nor allow a replay.
export function useSetup() {
  const action = useAction();
  const [revision, refresh] = useState(0);
  const [feedback, notify] = useState<Feedback>();
  function change(list: Client[], op: Operation) {
    return action.run(async () => {
      const count = list.length;
      const items = await configure(
        list,
        op,
        ({ id: agent }) =>
          op === "remove"
            ? api("setup_remove", { agent })
            : api("setup_apply", {
                agent,
                install_mcp: op === "configure",
                install_skills: true,
              }),
        (current, _, items) => notify({ op, current, count, items }),
      );
      notify({ op, count, items });
      refresh((n) => n + 1);
    });
  }
  return {
    action,
    revision,
    feedback,
    change,
    dismiss: () => notify(undefined),
  };
}

export function IntegrationPage({
  setup,
}: {
  setup: ReturnType<typeof useSetup>;
}) {
  const { action, feedback, revision, dismiss } = setup;
  const { t, locale } = useI18n();
  const [snapshot, set] = useState<{
      locale: Locale;
      info: Integration;
      revision: number;
    }>(),
    [loading, pending] = useState(true),
    [readError, fail] = useState<{ raw: unknown }>(),
    [attempt, refresh] = useState(0),
    [selected, select] = useState<{
      id: string;
      name: string;
      repair: boolean;
    }>(),
    [preview, show] = useState(false),
    [others, expand] = useState(false),
    [advanced, open] = useState(false),
    [target, point] = useState<string>(),
    [toml, setToml] = useState(false);
  const { busy: writing, loading: showWrite, error } = action;
  const showRead = useDelayedFlag(loading);
  const listRef = useRef<HTMLElement>(null);
  const info = snapshot?.info;
  const busy = loading || writing;
  const stale =
    loading ||
    !!readError ||
    snapshot?.locale !== locale ||
    snapshot.revision !== revision;
  const prompt = !stale ? info?.ai_install_prompt : undefined;
  const order = [...icons.keys()];
  const clients = [...(info?.clients ?? [])].sort(
    (a, b) => order.indexOf(a.id) - order.indexOf(b.id),
  );
  const active = clients.find((c) => c.id === selected?.id);
  const found = clients.filter((c) => c.detected);
  const other = clients.filter((c) => !c.detected);
  const batch = found.filter(eligible);

  useEffect(() => {
    let ignore = false;
    pending(true);
    fail(undefined);
    void api("integration_status", { locale })
      .then((info) => {
        if (!ignore) {
          set({ locale, info, revision });
          point((id) =>
            info.clients.some((c) => c.id === id) ? id : undefined,
          );
        }
      })
      .catch((raw: unknown) => {
        if (!ignore) fail({ raw });
      })
      .finally(() => {
        if (!ignore) pending(false);
      });
    return () => {
      ignore = true;
    };
  }, [revision, locale, attempt]);

  function read() {
    pending(true);
    refresh((v) => v + 1);
  }
  function change(list: Client[], op: Operation) {
    if (action.isBusy() || busy || stale || !list.length) return;
    void setup.change(list, op).then(() => {
      // The operation may have completed while a different page was open.
      if (!listRef.current) return;
      select(undefined);
      listRef.current.scrollIntoView({ block: "nearest" });
    });
  }
  function goAdvanced(c: Client) {
    select(undefined);
    point(c.id);
    setToml(c.id === "codex");
    open(true);
    requestAnimationFrame(() => {
      const el = document.querySelector<HTMLElement>(".quick");
      el?.focus();
      el?.scrollIntoView({ block: "start" });
    });
  }
  const batchBusy = writing && !!feedback && feedback.count > 1;
  const showBatch = !stale && batch.length >= 2;
  function row(c: Client) {
    const current = writing && !selected && feedback?.current?.id === c.id;
    const issue = c.detected && !!c.error;
    const add = c.detected && c.mcp_installed && !c.skills_installed && !issue;
    const label = !c.detected
      ? "connect.shortAdvanced"
      : issue
        ? "connect.repair"
        : c.mcp_installed
          ? "connect.manage"
          : "connect.apply";
    const manage = () => {
      select({ id: c.id, name: c.name, repair: issue });
      if (issue) read();
    };
    return (
      <div key={c.id} className="client">
        <button
          className="client-name"
          disabled={busy || stale}
          onClick={c.detected ? manage : () => goAdvanced(c)}
        >
          <Logo id={c.id} />
          {c.name}
        </button>
        <div
          className={
            "client-status" +
            (issue ? " medium" : c.mcp_installed ? " configured" : "")
          }
        >
          <span>
            {t(
              !c.detected
                ? "connect.absent"
                : issue
                  ? "connect.issue"
                  : c.mcp_installed
                    ? "connect.configured"
                    : "connect.missing",
            )}
          </span>
          {add && <span> · {t("connect.skillsMissing")}</span>}
        </div>
        <div className="row">
          {eligible(c) && c.can_remove_skills && (
            <button
              className="outline"
              disabled={busy || stale}
              onClick={manage}
            >
              {t("connect.manage")}
            </button>
          )}
          {add && (
            <BusyButton
              pending={current}
              loading={current && showWrite}
              busyLabel={t("integration.installing")}
              className="outline"
              disabled={busy || stale}
              onClick={() => change([c], "skills")}
            >
              {t("connect.add")}
            </BusyButton>
          )}
          <BusyButton
            pending={current && !add}
            loading={current && !add && showWrite}
            busyLabel={t("integration.installing")}
            className="outline"
            disabled={busy || stale}
            onClick={
              !c.detected
                ? () => goAdvanced(c)
                : eligible(c)
                  ? () => change([c], "configure")
                  : manage
            }
          >
            {t(label)}
          </BusyButton>
        </div>
      </div>
    );
  }

  const report = feedback &&
    (feedback.current ? showWrite : !stale || readError) && (
      <Report
        feedback={feedback}
        latest={readError ? undefined : info}
        close={dismiss}
      />
    );
  return (
    <>
      <section className="setup-heading" id="quick">
        <div>
          <h2>{t("connect.assist")}</h2>
          <small>{t("connect.assistHint")}</small>
        </div>
        <div className="row">
          <button disabled={!prompt} onClick={() => show(true)}>
            {t("connect.preview")}
          </button>
          <Copy key={locale} primary value={prompt} label={t("connect.copy")} />
        </div>
      </section>
      <section ref={listRef} aria-busy={busy}>
        <div className="setup-heading">
          <div>
            <h2>{t("connect.manual")}</h2>
            <small>{t("connect.manualHint")}</small>
          </div>
          <div className="row">
            <Btn
              icon="refresh"
              title={t("integration.redetect")}
              aria-busy={loading || undefined}
              data-pending={loading || undefined}
              data-loading={showRead || undefined}
              className={showRead ? "spin" : ""}
              disabled={busy}
              onClick={() => {
                dismiss();
                read();
              }}
            >
              {t("common.refresh")}
            </Btn>
            {showBatch ? (
              <button
                className="outline"
                aria-busy={batchBusy || undefined}
                data-pending={batchBusy || undefined}
                data-loading={(batchBusy && showWrite) || undefined}
                disabled={busy || stale}
                onClick={() => change(batch, "configure")}
              >
                {t("connect.batch", { count: batch.length })}
              </button>
            ) : (
              (batch.length >= 2 || (feedback && feedback.count > 1)) && (
                <span aria-hidden className="batch-space" />
              )
            )}
          </div>
        </div>
        {error}
        {readError && (
          <div role="alert">
            {describe(readError.raw, locale)} {info && t("connect.old")}
          </div>
        )}
        {loading && !info && (
          <div className="oct-panel-loading" aria-busy="true">
            {showRead && <BusyStatus label={t("integration.loading")} />}
          </div>
        )}
        {!selected && report}
        {info && !clients.length && (
          <div className="empty">{t("integration.noClients")}</div>
        )}
        {!!found.length && <div className="clients">{found.map(row)}</div>}
        {!!other.length && (
          <div className="fold">
            <Disclosure
              label={t("connect.others", { count: other.length })}
              open={others}
              toggle={() => expand(!others)}
            />
            {others && <div>{other.map(row)}</div>}
          </div>
        )}
        {info && (
          <div className="fold">
            <Disclosure
              label={t("connect.advanced")}
              open={advanced}
              toggle={() => {
                open(!advanced);
                point(undefined);
                setToml(false);
              }}
            />
            {advanced && !stale && (
              <Advanced
                toml={toml}
                select={setToml}
                info={info}
                context={clients.find((c) => c.id === target)}
                clear={() => point(undefined)}
              />
            )}
          </div>
        )}
      </section>
      {selected && info && (
        <Modal
          drawer
          title={
            selected.repair
              ? t("connect.check", { name: selected.name })
              : selected.name
          }
          leading={<Logo id={selected.id} />}
          busy={busy}
          close={() => select(undefined)}
        >
          <div className="stack manage">
            {loading || (stale && !readError) ? (
              <div aria-busy="true">
                {showRead && (
                  <BusyStatus label={t("integration.redetecting")} />
                )}
              </div>
            ) : readError ? (
              <div role="alert">
                {describe(readError.raw, locale)}
                <Btn icon="refresh" onClick={read}>
                  {t("connect.recheck")}
                </Btn>
              </div>
            ) : !active?.detected ? (
              <div role="status">
                {t("integration.notDetectedHint")}
                <Btn disabled={busy} icon="refresh" onClick={read}>
                  {t("connect.recheck")}
                </Btn>
                {active && (
                  <button
                    className="outline"
                    onClick={() => goAdvanced(active)}
                  >
                    {t("connect.advanced")}
                  </button>
                )}
              </div>
            ) : active.error ? (
              <Diagnostics
                client={active}
                advanced={() => goAdvanced(active)}
                preview={() => show(true)}
                recheck={read}
                disabled={busy}
              />
            ) : (
              <>
                {selected.repair && <small>{t("connect.verified")}</small>}
                <Settings
                  client={active}
                  operation={writing ? feedback?.op : undefined}
                  waiting={showWrite}
                  info={info}
                  disabled={busy || stale}
                  change={(op) => change([active], op)}
                />
              </>
            )}
            {writing && report}
          </div>
          <div className="actions">
            <button
              className="outline"
              disabled={busy}
              onClick={() => select(undefined)}
            >
              {t("common.close")}
            </button>
          </div>
        </Modal>
      )}
      {preview && (
        <Modal title={t("connect.previewTitle")} close={() => show(false)}>
          <div className="stack prompt-preview">
            <small>{t("connect.copyHint")}</small>
            <pre>
              {readError
                ? describe(readError.raw, locale)
                : (prompt ??
                  t(
                    loading || snapshot?.locale !== locale
                      ? "integration.loadingPrompt"
                      : "integration.snippetUnavailable",
                  ))}
            </pre>
          </div>
          <div className="actions">
            <button className="outline" onClick={() => show(false)}>
              {t("common.close")}
            </button>
            <Copy
              key={locale}
              primary
              label={t("connect.copy")}
              value={prompt}
            />
          </div>
        </Modal>
      )}
    </>
  );
}
