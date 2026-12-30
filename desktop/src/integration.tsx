import { useState, useEffect, useRef } from "react";
import {
  api,
  Banner,
  Btn,
  Copy,
  describe,
  Icon,
  Modal,
  Toolbar,
  useI18n,
} from "./common.tsx";
import type { Locale } from "./i18n.ts";
import {
  BusyLabel,
  BusyStatus,
  createRequestGate,
  Spinner,
  useTaskRunner,
  useDelayedFlag,
} from "./feedback.tsx";
import { Connection, Capacity } from "./home.tsx";
import {
  checkSetup,
  parse,
  toolGroups,
  type Integration,
  type Host,
} from "./bridge/schema.ts";

type Client = Integration["clients"][number];
function Installed({ label, value }: { label: string; value: boolean }) {
  const { t } = useI18n();
  return (
    <span className={value ? "yes" : "muted"}>
      {t(value ? "integration.installed" : "integration.notInstalled", {
        label,
      })}
    </span>
  );
}
type FeedbackItem =
  | {
      kind: "installed";
      name: string;
      skillsWritten: number;
      backupPath: string;
    }
  | { kind: "removed"; name: string; backupPath: string }
  | { kind: "failed"; name: string; error: unknown };

export function IntegrationPage() {
  const { locale, t } = useI18n();
  const [snapshot, set] = useState<{ locale: Locale; info: Integration }>(),
    [revision, refresh] = useState(0),
    [loadPending, pending] = useState(true),
    [readError, fail] = useState<{ raw: unknown; dismissed?: boolean }>(),
    [remove, ask] = useState<Client>(),
    [feedback, notify] = useState<FeedbackItem[]>(),
    [batchProgress, setBatchProgress] = useState<{
      current: number;
      total: number;
      name: string;
    } | null>(null);
  const tasks = useTaskRunner();
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  function load() {
    pending(true);
    refresh((n) => n + 1);
  }
  const info = snapshot?.info;
  useEffect(() => {
    let ignore = false;
    pending(true);
    fail(undefined);
    void api("integration_status", { locale })
      .then((info) => {
        if (!ignore) set({ locale, info });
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
  }, [locale, revision]);

  const eligible = info?.clients.filter((c) => c.detected && !c.error) ?? [];
  const [expanded, expand] = useState("");
  const loadLoading = useDelayedFlag(loadPending);
  const setupBusy = tasks.groupBusy("setup");
  const installAllPending = tasks.pending("install:all");
  const installAllLoading = tasks.loading("install:all");
  const removeKey = remove ? "remove:" + remove.id : "";
  const removing = !!removeKey && tasks.pending(removeKey);
  const removeLoading = !!removeKey && tasks.loading(removeKey);

  function change(clients: Client[], install: boolean, actionKey: string) {
    notify(undefined);
    void tasks.run(
      actionKey,
      async () => {
        const items: FeedbackItem[] = [];
        try {
          for (let i = 0; i < clients.length; i++) {
            const client = clients[i];
            if (mountedRef.current && clients.length > 1) {
              setBatchProgress({
                current: i + 1,
                total: clients.length,
                name: client.name,
              });
            }
            const agent = client.id;
            try {
              const response = install
                ? await api("setup_apply", {
                    agent,
                    install_mcp: true,
                    install_skills: true,
                  })
                : await api("setup_remove", { agent });
              checkSetup(response, agent, install);
              const r = response.results[0];
              items.push(
                install
                  ? {
                      kind: "installed",
                      name: client.name,
                      skillsWritten: r.skills_written,
                      backupPath: r.backup_path,
                    }
                  : {
                      kind: "removed",
                      name: client.name,
                      backupPath: r.backup_path,
                    },
              );
            } catch (e) {
              items.push({ kind: "failed", name: client.name, error: e });
            }
          }
          if (mountedRef.current) {
            notify(items);
            load();
          }
        } finally {
          if (mountedRef.current) {
            setBatchProgress(null);
            ask(undefined);
          }
        }
      },
      { group: "setup", errorKey: "setup" },
    );
  }
  const loadError = readError && !readError.dismissed ? readError : undefined;
  const activeError = loadError ?? tasks.error("setup");
  function dismissError() {
    if (loadError) fail({ ...loadError, dismissed: true });
    else tasks.clearError("setup");
  }
  const message = feedback && {
    alert: feedback.some((item) => item.kind === "failed"),
    text:
      feedback
        .map((item) =>
          item.kind === "failed"
            ? t("integration.failed", {
                name: item.name,
                error: describe(item.error, locale),
              })
            : (item.kind === "installed"
                ? t(
                    item.skillsWritten === 1
                      ? "integration.skillsWrittenOne"
                      : "integration.skillsWrittenMany",
                    { name: item.name, count: item.skillsWritten },
                  )
                : t("integration.removed", { name: item.name })) +
              (item.backupPath
                ? t("integration.backup", { path: item.backupPath })
                : ""),
        )
        .join("\n") +
      "\n" +
      t("integration.reloadHint"),
  };
  return (
    <>
      <Toolbar>
        <Btn
          title={t("integration.redetect")}
          icon="refresh"
          className={loadPending ? "spin" : ""}
          aria-busy={loadPending || undefined}
          data-pending={loadPending || undefined}
          data-loading={loadLoading || undefined}
          disabled={loadPending || setupBusy}
          onClick={load}
        />
        <button
          type="button"
          className="primary"
          disabled={loadPending || setupBusy || !eligible.length}
          aria-busy={installAllPending || undefined}
          data-pending={installAllPending || undefined}
          data-loading={installAllLoading || undefined}
          onClick={() => change(eligible, true, "install:all")}
        >
          <BusyLabel
            active={installAllLoading}
            busy={
              <>
                <Spinner size={14} />
                <span>
                  {batchProgress
                    ? t("integration.installProgress", batchProgress)
                    : t("integration.installing")}
                </span>
              </>
            }
          >
            <Icon name="plus" />
            <span>{t("integration.installAll")}</span>
          </BusyLabel>
        </button>
      </Toolbar>
      <div className="between">
        <h2>{t("integration.clientsHeading")}</h2>
        <small>{t("integration.clientsHint")}</small>
      </div>
      <small>{t("integration.mcpOptionalNote")}</small>
      {activeError && (
        <Banner alert close={dismissError}>
          {describe(activeError.raw, locale)}{" "}
          {!setupBusy && (
            <Btn
              icon="refresh"
              disabled={loadPending}
              onClick={load}
            >
              {t("common.retry")}
            </Btn>
          )}
        </Banner>
      )}
      {message && (
        <Banner alert={message.alert} close={() => notify(undefined)}>
          {message.text}
        </Banner>
      )}
      {!info && loadPending && (
        <div className="panel oct-panel-loading">
          <BusyStatus label={t("integration.loading")} />
        </div>
      )}
      {info && (
        <>
          <div className="panel clients" aria-busy={loadPending || undefined}>
            {!info.clients.length && (
              <div className="empty">{t("integration.noClients")}</div>
            )}
            {info.clients.map((c) => {
              const active = c.mcp_installed || c.skills_installed,
                full = c.mcp_installed && c.skills_installed,
                mcpOnly = c.mcp_installed && !c.skills_installed,
                shared = info.clients.some(
                  (o) => o.id !== c.id && o.skills_dir === c.skills_dir,
                );
              const rowKey = "install:" + c.id;
              const rowPending = tasks.pending(rowKey);
              const rowLoading = tasks.loading(rowKey);
              return (
                <div className="client" key={c.id}>
                  <button
                    className="client-name"
                    aria-expanded={expanded === c.id}
                    title={t("integration.showPaths")}
                    onClick={() => expand(expanded === c.id ? "" : c.id)}
                  >
                    <span aria-hidden className={"mark " + c.id}>
                      <Icon
                        name={
                          c.id === "orca"
                            ? "mesh"
                            : c.id === "claude-code"
                              ? "sun"
                              : c.id === "codex"
                                ? "code"
                                : c.id === "cursor"
                                  ? "linux"
                                  : "spark"
                        }
                      />
                    </span>
                    {c.name}
                    <Icon name="arrow" size={12} />
                  </button>
                  <small className="row">
                    <i className={c.detected ? "online" : ""} />
                    {c.detected
                      ? t("integration.detected")
                      : t("integration.notDetected")}
                  </small>
                  <Installed label="MCP" value={c.mcp_installed} />
                  <span>
                    {mcpOnly ? (
                      <span className="muted">
                        {t("integration.skillsOptional")}
                      </span>
                    ) : (
                      <Installed label="Skills" value={c.skills_installed} />
                    )}
                    {shared && (
                      <small className="shared">
                        {t("integration.sharedSkillsDir")}
                      </small>
                    )}
                  </span>
                  <div className="row">
                    <button
                      type="button"
                      className={c.mcp_installed ? "outline" : "primary"}
                      disabled={
                        loadPending || setupBusy || !c.detected || !!c.error
                      }
                      aria-busy={rowPending || undefined}
                      data-pending={rowPending || undefined}
                      data-loading={rowLoading || undefined}
                      onClick={() => change([c], true, rowKey)}
                    >
                      <BusyLabel
                        active={rowLoading}
                        busy={
                          <>
                            <Spinner size={14} />
                            <span>
                              {full
                                ? t("integration.updating")
                                : t("integration.installing")}
                            </span>
                          </>
                        }
                      >
                        {full
                          ? t("integration.actionUpdate")
                          : mcpOnly
                            ? t("integration.actionAddSkills")
                            : active
                              ? t("integration.actionComplete")
                              : t("integration.actionInstall")}
                      </BusyLabel>
                    </button>
                    {active && (
                      <button
                        type="button"
                        className="delete"
                        disabled={loadPending || setupBusy}
                        onClick={() => ask(c)}
                      >
                        {t("integration.actionRemove")}
                      </button>
                    )}
                  </div>
                  {(c.error || !c.detected) && (
                    <div className="paths">
                      <small className={c.error ? "bad" : ""}>
                        {c.error || t("integration.notDetectedHint")}
                      </small>
                      <button
                        type="button"
                        onClick={() => {
                          const el = document.getElementById("quick");
                          el?.scrollIntoView({
                            block: "nearest",
                            behavior: matchMedia(
                              "(prefers-reduced-motion: reduce)",
                            ).matches
                              ? "instant"
                              : "smooth",
                          });
                          el?.focus({ preventScroll: true });
                        }}
                      >
                        {t("integration.gotoQuick")}
                      </button>
                    </div>
                  )}
                  {expanded === c.id && (
                    <div className="paths">
                      {[
                        [
                          t("integration.configPath"),
                          t("integration.copyConfigPath"),
                          c.config_path,
                        ],
                        [
                          t("integration.skillsDir"),
                          t("integration.copySkillsDir"),
                          c.skills_dir,
                        ],
                      ].map(([k, copyLabel, v]) => (
                        <div key={k} className="between">
                          <code>{v}</code>
                          <Copy label={copyLabel} value={v} />
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
          {remove && (
            <Modal
              title={t("integration.removeModalTitle")}
              busy={removing}
              close={() => ask(undefined)}
            >
              <p>{t("integration.removeModalBody", { name: remove.name })}</p>
              {info.clients.some(
                (c) => c.id !== remove.id && c.skills_dir === remove.skills_dir,
              ) && <p>{t("integration.removeModalShared")}</p>}
              <div className="actions">
                <button
                  type="button"
                  disabled={removing}
                  className="outline"
                  onClick={() => ask(undefined)}
                >
                  {t("common.cancel")}
                </button>
                <button
                  type="button"
                  disabled={removing || setupBusy}
                  aria-busy={removing || undefined}
                  data-pending={removing || undefined}
                  data-loading={removeLoading || undefined}
                  className="danger"
                  onClick={() => change([remove], false, removeKey)}
                >
                  <BusyLabel
                    active={removeLoading}
                    busy={
                      <>
                        <Spinner size={14} />
                        <span>{t("integration.removing")}</span>
                      </>
                    }
                  >
                    {t("integration.confirmRemove")}
                  </BusyLabel>
                </button>
              </div>
            </Modal>
          )}
          <Quick
            data={info}
            prompt={
              snapshot?.locale === locale ? info.ai_install_prompt : undefined
            }
            translating={snapshot?.locale !== locale && !readError}
          />
          <Catalog data={info} />
        </>
      )}
    </>
  );
}
function Quick({
  data,
  prompt,
  translating,
}: {
  data: Integration;
  prompt?: string;
  translating: boolean;
}) {
  const { locale, t } = useI18n();
  const [tab, select] = useState(0);
  const labels = [
    t("integration.tabPrompt"),
    t("integration.tabJson"),
    t("integration.tabToml"),
  ];
  const text = [prompt, data.mcp_json_snippet, data.mcp_toml_snippet][tab];
  return (
    <section className="panel quick" id="quick" tabIndex={-1}>
      <div className="between">
        <h2>{t("integration.quickHeading")}</h2>
        <small>
          {t("integration.quickStdio")} · <code>octact mcp</code>
        </small>
      </div>
      <div className="between">
        <div className="segment">
          {labels.map((l, i) => (
            <button key={i} aria-pressed={tab === i} onClick={() => select(i)}>
              {l}
            </button>
          ))}
        </div>
        <Copy
          key={tab === 0 ? locale : tab}
          primary
          label={t("integration.copySnippet", { label: labels[tab] })}
          value={text}
        />
      </div>
      <pre>
        {text ||
          t(
            tab === 0 && translating
              ? "integration.loadingPrompt"
              : "integration.snippetUnavailable",
          )}
      </pre>
    </section>
  );
}
function Markdown({ text, summary }: { text: string; summary?: string }) {
  const lines = text
    .replace(/\r/g, "")
    .replace(/^---\n[\s\S]*?\n---\n/, "")
    .split("\n");
  const title = lines
    .find((line) => line.trim())
    ?.match(/^#\s+(.+)$/)?.[1]
    .trim();
  const blocks = [];
  const inline = (line: string) =>
    line
      .split(/(\x60[^\x60]+\x60)/)
      .map((s, i) => (i % 2 ? <code key={i}>{s.slice(1, -1)}</code> : s));
  for (let i = 0; i < lines.length;) {
    const line = lines[i++];
    if (!line.trim()) continue;
    if (/^\x60{3}/.test(line)) {
      const code = [];
      while (i < lines.length && !/^\x60{3}/.test(lines[i]))
        code.push(lines[i++]);
      blocks.push(<pre key={i++}>{code.join("\n")}</pre>);
    } else if (/^#{1,6}\s/.test(line)) {
      blocks.push(<h3 key={i}>{inline(line.replace(/^#+\s+/, ""))}</h3>);
    } else if (/^(\d+\.|[-*+])\s/.test(line)) {
      const ordered = /^\d/.test(line),
        List = ordered ? "ol" : "ul",
        pattern = ordered ? /^\d+\.\s+/ : /^[-*+]\s+/;
      const items = [line];
      while (i < lines.length && pattern.test(lines[i])) items.push(lines[i++]);
      blocks.push(
        <List key={i}>
          {items.map((t, j) => (
            <li key={j}>{inline(t.replace(pattern, ""))}</li>
          ))}
        </List>,
      );
    } else blocks.push(<p key={i}>{inline(line)}</p>);
  }
  return (
    <>
      {summary && summary.trim() !== title && (
        <p className="muted">{summary}</p>
      )}
      <article>{blocks}</article>
    </>
  );
}
function Catalog({ data }: { data: Integration }) {
  const { locale, t } = useI18n();
  const [tab, select] = useState(0),
    [preview, open] = useState<{
      title: string;
      text: string;
      hosts?: Host[];
      summary?: string;
    }>(),
    [raw, toggle] = useState(false),
    [tool, inspect] = useState("");
  const probeTasks = useTaskRunner();
  const probeGate = useRef(createRequestGate());
  const mountedRef = useRef(true);
  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);
  const probePending = probeTasks.pending("probe");
  const probeLoading = probeTasks.loading("probe");
  const probeError = probeTasks.error("probe");
  const groups = toolGroups(data, locale);
  const selected = data.tools.find(
    (item) => typeof item !== "string" && item.name === tool,
  );
  return (
    <>
      <div className="between browser">
        <div className="tabs">
          {[
            t("integration.tabTools", {
              count: groups.flatMap((g) => g.tools).length,
            }),
            t("integration.tabResourcesPrompts"),
            t("integration.tabSkills"),
          ].map((name, i) => (
            <button
              key={i}
              aria-pressed={tab === i}
              onClick={() => {
                if (i !== 0) probeGate.current.invalidate();
                select(i);
              }}
            >
              {name}
            </button>
          ))}
        </div>
        {tab === 0 && (
          <button
            type="button"
            className="outline"
            disabled={probePending}
            aria-busy={probePending || undefined}
            data-pending={probePending || undefined}
            data-loading={probeLoading || undefined}
            onClick={() => {
              const ticket = probeGate.current.next();
              void probeTasks.run("probe", async () => {
                const { result } = await api("mcp");
                const text = result.content[0].text;
                if (result.isError) throw Error(text);
                const json = JSON.parse(text);
                const hosts = parse("hosts_list", json);
                if (!mountedRef.current || !ticket.isCurrent()) return;
                toggle(false);
                open({
                  hosts,
                  title: "hosts_list",
                  text: JSON.stringify(json, null, 2),
                });
              });
            }}
          >
            <BusyLabel
              active={probeLoading}
              busy={
                <>
                  <Spinner size={16} />
                  <span>{t("integration.probingHosts")}</span>
                </>
              }
            >
              <Icon name="play" />
              <span>{t("integration.probeHosts")}</span>
            </BusyLabel>
          </button>
        )}
      </div>
      {probeError && (
        <Banner alert close={() => probeTasks.clearError("probe")}>
          {describe(probeError.raw, locale)}
        </Banner>
      )}
      {tab === 0 ? (
        <div className="tools">
          {groups.map((g) => (
            <div key={g.label}>
              <b>{g.label}</b>
              {g.tools.map((name) => (
                <button
                  key={name}
                  aria-pressed={tool === name}
                  onClick={() => inspect(tool === name ? "" : name)}
                >
                  <code>{name}</code>
                </button>
              ))}
              {g.tools.includes(tool) && (
                <section className="between paths">
                  <span>
                    {(typeof selected === "object" && selected.description) ||
                      t("integration.noDescription")}
                  </span>
                  <Copy label={t("integration.copyToolName")} value={tool} />
                </section>
              )}
            </div>
          ))}
        </div>
      ) : tab === 1 ? (
        <div className="catalog">
          {[data.resources, data.prompts].map((items, i) => (
            <section key={i}>
              <h3>{i ? "Prompts" : "Resources"}</h3>
              {items.map((item) =>
                typeof item === "string" ? (
                  <p key={item}>{item}</p>
                ) : (
                  <div className="panel result" key={item.name}>
                    <div className="between">
                      <code>{item.uri || item.name}</code>
                      {item.uri && (
                        <Copy
                          label={t("integration.copyUri")}
                          value={item.uri}
                        />
                      )}
                    </div>
                    <p>{item.description}</p>
                    <div className="row">
                      {item.arguments?.map((a) => (
                        <span className="tag" key={a.name}>
                          {a.name}
                          {a.required ? " *" : ""}
                        </span>
                      ))}
                    </div>
                  </div>
                ),
              )}
            </section>
          ))}
        </div>
      ) : (
        <div className="skills">
          {data.skills.map((item) => {
            const entry = typeof item === "string" ? { name: item } : item;
            return (
              <button
                key={entry.name}
                disabled={!entry.content}
                onClick={() =>
                  open({
                    title: entry.name,
                    text: entry.content!,
                    summary: entry.description,
                  })
                }
              >
                <Icon name="book" />
                <div>
                  <b>{entry.name}</b>
                  <small>{entry.description}</small>
                </div>
                <Icon name="arrow" />
              </button>
            );
          })}
        </div>
      )}
      {tab === 2 && !data.skills.length && (
        <div className="empty">{t("integration.noSkills")}</div>
      )}
      {tab === 1 && !data.resources.length && !data.prompts.length && (
        <div className="empty">{t("integration.noResources")}</div>
      )}
      {preview && (
        <Modal wide drawer title={preview.title} close={() => open(undefined)}>
          {preview.hosts ? (
            <>
              <div className="between">
                <div className="segment">
                  {[
                    t("integration.previewOverview"),
                    t("integration.previewRawJson"),
                  ].map((l, i) => (
                    <button
                      key={i}
                      aria-pressed={!!i === raw}
                      onClick={() => toggle(!!i)}
                    >
                      {l}
                    </button>
                  ))}
                </div>
                <Copy label={t("integration.copyJson")} value={preview.text} />
              </div>
              {raw || !preview.hosts.length ? (
                <pre>{preview.text}</pre>
              ) : (
                preview.hosts.map((h) => (
                  <section key={h.node_id} className="panel result">
                    <b>{h.alias}</b>
                    <Connection h={h} />
                    <Capacity
                      name={t("hosts.memory")}
                      total={h.status?.memory_bytes}
                      free={h.status?.available_memory_bytes}
                    />
                    <Capacity
                      name={t("hosts.disk")}
                      total={h.status?.disk_bytes}
                      free={h.status?.disk_free_bytes}
                    />
                  </section>
                ))
              )}
            </>
          ) : (
            <>
              <div className="between">
                <small>SKILL.md</small>
                <Copy
                  label={t("integration.copyMarkdown")}
                  value={preview.text}
                />
              </div>
              <Markdown text={preview.text} summary={preview.summary} />
            </>
          )}
        </Modal>
      )}
    </>
  );
}
