import { useState, useEffect } from "react";
import {
  api,
  Banner,
  Btn,
  Copy,
  describe,
  Icon,
  Modal,
  Toolbar,
  useAction,
} from "./common.tsx";
import { Connection, Capacity } from "./home.tsx";
import {
  checkSetup,
  parse,
  toolGroups,
  type Integration,
  type Host,
} from "./bridge/schema.ts";

type Client = Integration["clients"][number];
function installed(label: string, value: boolean) {
  return (
    <span className={value ? "yes" : "muted"}>
      {label} {value ? "已安装" : "未安装"}
    </span>
  );
}
export function IntegrationPage() {
  const [info, set] = useState<Integration>(),
    [remove, ask] = useState<Client>(),
    [message, notify] = useState("");
  const { busy, run, error } = useAction();
  async function load() {
    set(await api("integration_status"));
  }
  useEffect(() => {
    void run(load);
  }, []);

  const eligible = info?.clients.filter((c) => c.detected && !c.error) ?? [];
  const [expanded, expand] = useState("");
  function change(clients: Client[], install: boolean) {
    notify("");
    void run(async () => {
      const feedback: string[] = [];
      try {
        for (const client of clients) {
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
            feedback.push(
              client.name +
                (install
                  ? " · 写入 " + r.skills_written + " 个技能"
                  : " · 已移除") +
                (r.backup_path ? " · 备份 " + r.backup_path : ""),
            );
          } catch (e) {
            feedback.push(client.name + " · 失败 " + describe(e));
          }
        }
        notify(feedback.join("\n") + "\n请重载客户端使已写入的配置生效。");
        await load();
      } finally {
        ask(undefined);
      }
    });
  }
  return (
    <>
      <Toolbar>
        <Btn
          title="重新检测"
          icon="refresh"
          disabled={busy}
          onClick={() => run(load)}
        />
        <Btn
          className="primary"
          icon="plus"
          disabled={busy || !eligible.length}
          onClick={() => change(eligible, true)}
        >
          全部一键接入
        </Btn>
      </Toolbar>
      <div className="between">
        <h2>客户端接入</h2>
        <small>批量接入仅包含已检测且配置可用的客户端</small>
      </div>
      <small>
        一键安装默认包含 MCP 和 Skills。仅使用标准 stdio MCP
        时，在「快速接入」复制适合客户端的 JSON 或 TOML 配置。Skills
        是控制端的可选指南。
      </small>
      {error}
      {message && (
        <Banner alert={message.includes("失败")} close={() => notify("")}>
          {message}
        </Banner>
      )}
      {info && (
        <>
          <div className="panel clients">
            {!info.clients.length && (
              <div className="empty">当前版本未提供客户端检测信息</div>
            )}
            {info.clients.map((c) => {
              const active = c.mcp_installed || c.skills_installed,
                full = c.mcp_installed && c.skills_installed,
                mcpOnly = c.mcp_installed && !c.skills_installed,
                shared = info.clients.some(
                  (o) => o.id !== c.id && o.skills_dir === c.skills_dir,
                );
              return (
                <div className="client" key={c.id}>
                  <button
                    className="client-name"
                    aria-expanded={expanded === c.id}
                    title="查看配置路径"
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
                    {c.detected ? "已检测" : "未检测"}
                  </small>
                  {installed("MCP", c.mcp_installed)}
                  <span>
                    {mcpOnly ? (
                      <span className="muted">Skills 可选</span>
                    ) : (
                      installed("Skills", c.skills_installed)
                    )}
                    {shared && <small className="shared">共享技能目录</small>}
                  </span>
                  <div className="row">
                    <button
                      className={c.mcp_installed ? "outline" : "primary"}
                      disabled={busy || !c.detected || !!c.error}
                      onClick={() => change([c], true)}
                    >
                      {full
                        ? "更新"
                        : mcpOnly
                          ? "选装 Skills"
                          : active
                            ? "补全安装"
                            : "一键安装"}
                    </button>
                    {active && (
                      <button
                        className="delete"
                        disabled={busy}
                        onClick={() => ask(c)}
                      >
                        移除
                      </button>
                    )}
                  </div>
                  {(c.error || !c.detected) && (
                    <div className="paths">
                      <small className={c.error ? "bad" : ""}>
                        {c.error || "未检测到客户端，可手动配置。"}
                      </small>
                      <button
                        onClick={() =>
                          document.getElementById("quick")?.focus()
                        }
                      >
                        前往快速接入
                      </button>
                    </div>
                  )}
                  {expanded === c.id && (
                    <div className="paths">
                      {[
                        ["配置路径", c.config_path],
                        ["技能目录", c.skills_dir],
                      ].map(([k, v]) => (
                        <div key={k} className="between">
                          <code>{v}</code>
                          <Copy label={"复制" + k} value={v} />
                        </div>
                      ))}
                    </div>
                  )}
                </div>
              );
            })}
          </div>
          {remove && (
            <Modal title="移除接入" busy={busy} close={() => ask(undefined)}>
              <p>移除 {remove.name} 中的 Octact MCP 配置与 Skills？</p>
              {info.clients.some(
                (c) => c.id !== remove.id && c.skills_dir === remove.skills_dir,
              ) && (
                <p>
                  共享技能目录受保护。若另一客户端仍接入 Octact
                  MCP，将保留其中的技能。
                </p>
              )}
              <div className="actions">
                <button
                  disabled={busy}
                  className="outline"
                  onClick={() => ask(undefined)}
                >
                  取消
                </button>
                <button
                  disabled={busy}
                  className="danger"
                  onClick={() => change([remove], false)}
                >
                  确认移除
                </button>
              </div>
            </Modal>
          )}
          <Quick data={info} />
          <Catalog data={info} />
        </>
      )}
    </>
  );
}
function Quick({ data }: { data: Integration }) {
  const [tab, select] = useState(0);
  const labels = ["AI 安装提示词", "MCP JSON", "MCP TOML"];
  const text = [
    data.ai_install_prompt,
    data.mcp_json_snippet,
    data.mcp_toml_snippet,
  ][tab];
  return (
    <section className="panel quick" id="quick" tabIndex={-1}>
      <div className="between">
        <h2>快速接入</h2>
        <small>
          标准输入输出 · stdio　<code>octact mcp</code>
        </small>
      </div>
      <div className="between">
        <div className="segment">
          {labels.map((l, i) => (
            <button key={l} aria-pressed={tab === i} onClick={() => select(i)}>
              {l}
            </button>
          ))}
        </div>
        <Copy primary label={"复制 " + labels[tab]} value={text} />
      </div>
      <pre>{text || "当前版本未提供此配置"}</pre>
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
  const [tab, select] = useState(0),
    [preview, open] = useState<{
      title: string;
      text: string;
      hosts?: Host[];
      summary?: string;
    }>(),
    [raw, toggle] = useState(false),
    [tool, inspect] = useState("");
  const { run, busy, error } = useAction();
  const groups = toolGroups(data);
  const selected = data.tools.find(
    (t) => typeof t !== "string" && t.name === tool,
  );
  return (
    <>
      <div className="between browser">
        <div className="tabs">
          {[
            "MCP Tools · " + groups.flatMap((g) => g.tools).length,
            "Resources & Prompts",
            "内置 Skills",
          ].map((name, i) => (
            <button
              key={name}
              aria-pressed={tab === i}
              onClick={() => select(i)}
            >
              {name}
            </button>
          ))}
        </div>
        {tab === 0 && (
          <Btn
            icon="play"
            className="outline"
            disabled={busy}
            onClick={() =>
              run(async () => {
                const { result } = await api("mcp");
                const text = result.content[0].text;
                if (result.isError) throw Error(text);
                const json = JSON.parse(text);
                const hosts = parse("hosts_list", json);
                toggle(false);
                open({
                  hosts,
                  title: "hosts_list",
                  text: JSON.stringify(json, null, 2),
                });
              })
            }
          >
            试调 hosts_list
          </Btn>
        )}
      </div>
      {error}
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
                      "暂无说明"}
                  </span>
                  <Copy label="复制工具名" value={tool} />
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
                      {item.uri && <Copy label="复制 URI" value={item.uri} />}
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
        <div className="empty">暂无内置 Skills</div>
      )}
      {tab === 1 && !data.resources.length && !data.prompts.length && (
        <div className="empty">暂无资源或提示词</div>
      )}
      {preview && (
        <Modal wide drawer title={preview.title} close={() => open(undefined)}>
          {preview.hosts ? (
            <>
              <div className="between">
                <div className="segment">
                  {["概览", "原始 JSON"].map((l, i) => (
                    <button
                      key={l}
                      aria-pressed={!!i === raw}
                      onClick={() => toggle(!!i)}
                    >
                      {l}
                    </button>
                  ))}
                </div>
                <Copy label="复制 JSON" value={preview.text} />
              </div>
              {raw || !preview.hosts.length ? (
                <pre>{preview.text}</pre>
              ) : (
                preview.hosts.map((h) => (
                  <section key={h.node_id} className="panel result">
                    <b>{h.alias}</b>
                    <Connection h={h} />
                    <Capacity
                      name="内存"
                      total={h.status?.memory_bytes}
                      free={h.status?.available_memory_bytes}
                    />
                    <Capacity
                      name="磁盘"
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
                <Copy label="复制原文" value={preview.text} />
              </div>
              <Markdown text={preview.text} summary={preview.summary} />
            </>
          )}
        </Modal>
      )}
    </>
  );
}
