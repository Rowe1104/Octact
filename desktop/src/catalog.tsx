import {
  BusyLabel,
  Spinner,
  createRequestGate,
  useTaskRunner,
} from "./feedback.tsx";
import { useState, useEffect, useRef } from "react";
import {
  api,
  Banner,
  Copy,
  describe,
  Icon,
  Modal,
  useI18n,
} from "./common.tsx";

import { Connection, Capacity } from "./home.tsx";
import { SegmentedControl } from "./segmented.tsx";
import {
  parse,
  toolGroups,
  type Integration,
  type Host,
} from "./bridge/schema.ts";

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
export function Catalog({ data }: { data: Integration }) {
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
                <SegmentedControl
                  size="compact"
                  ariaLabel={preview.title}
                  value={raw ? "raw" : "overview"}
                  options={[
                    {
                      value: "overview",
                      label: t("integration.previewOverview"),
                    },
                    { value: "raw", label: t("integration.previewRawJson") },
                  ]}
                  onChange={(mode) => toggle(mode === "raw")}
                />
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
