import { useState, useEffect } from "react";
import { api, Btn, Copy, Icon, Modal, useAction } from "./common.tsx";
import { toolGroups, type Integration } from "./bridge/schema.ts";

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
  function change(client: Client, install: boolean) {
    const agent = client.id;
    ask(undefined);
    notify("");
    void run(async () => {
      const response = install
        ? await api("setup_apply", {
            agent,
            install_mcp: true,
            install_skills: true,
          })
        : await api("setup_remove", { agent });
      await load();
      if ("results" in response) {
        const result = response.results.find((r) => r.agent === agent);
        if (!result || result.error || result.installed !== install)
          throw Error(result?.error || "ERR_SETUP");
      }
      notify(client.name + (install ? " 已完成安装" : " 已移除"));
    });
  }
  return (
    <>
      <div className="between">
        <h2>客户端接入</h2>
        <Btn
          title="重新检测"
          icon="refresh"
          disabled={busy}
          onClick={() => run(load)}
        />
      </div>
      {error}
      {message && <p role="status">{message}</p>}
      {info && (
        <>
          <div className="panel clients">
            {!info.clients.length && (
              <div className="empty">当前版本未提供客户端检测信息</div>
            )}
            {info.clients.map((c) => {
              const active = c.mcp_installed || c.skills_installed;
              return (
                <div className="client" key={c.id}>
                  <b>
                    <span aria-hidden className={"mark " + c.id}>
                      {c.name[0]}
                    </span>
                    {c.name}
                  </b>
                  <small className="row">
                    <i className={c.detected ? "online" : ""} />
                    {c.detected ? "已检测" : "未检测"}
                  </small>
                  {installed("MCP", c.mcp_installed)}
                  {installed("Skills", c.skills_installed)}
                  <div className="row">
                    <button
                      className={active ? "outline" : "primary"}
                      disabled={busy || !c.detected || !!c.error}
                      onClick={() => change(c, true)}
                    >
                      {active ? "更新" : "一键安装"}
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
                  {c.error && <small role="alert">{c.error}</small>}
                </div>
              );
            })}
          </div>
          {remove && (
            <Modal title="移除接入" close={() => ask(undefined)}>
              <p>移除 {remove.name} 中的 Octact MCP 配置与 Skills？</p>
              <div className="actions">
                <button onClick={() => ask(undefined)}>取消</button>
                <button
                  className="danger"
                  onClick={() => change(remove, false)}
                >
                  确认移除
                </button>
              </div>
            </Modal>
          )}
          <section className="panel quick">
            <div className="between">
              <h2>快速接入</h2>
              <small>
                Streamable HTTP　<code>{info.mcp_http_url || "暂不可用"}</code>
              </small>
            </div>
            <div className="row">
              <Copy
                label="复制 AI 安装提示词"
                value={
                  info.ai_install_prompt?.trim().split("\n").length === 4
                    ? info.ai_install_prompt.trim() + "\n请用中文汇总安装结果。"
                    : info.ai_install_prompt
                }
                primary
              />
              <Copy label="复制 MCP JSON" value={info.mcp_json_snippet} />
              <Copy label="复制 MCP TOML" value={info.mcp_toml_snippet} />
            </div>
          </section>
          <Catalog data={info} />
        </>
      )}
    </>
  );
}
function Catalog({ data }: { data: Integration }) {
  const [tab, select] = useState(0),
    [preview, open] = useState<{ title: string; text: string }>();
  const { run, busy, error } = useAction();
  const groups = toolGroups(data);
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
                const result = await api("hosts_list", { ping: true });
                open({
                  title: "hosts_list",
                  text: JSON.stringify(result, null, 2),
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
                <code key={name}>{name}</code>
              ))}
            </div>
          ))}
        </div>
      ) : tab === 1 ? (
        <div className="tools">
          {[data.resources, data.prompts].map((items, i) => (
            <section key={i}>
              <h3>{i ? "Prompts" : "Resources"}</h3>
              {items.map((item) =>
                typeof item === "string" ? (
                  <p key={item}>{item}</p>
                ) : (
                  <p key={item.name}>
                    <code>{item.uri || item.name}</code>　{item.description}
                  </p>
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
                  open({ title: entry.name, text: entry.content! })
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
        <Modal drawer title={preview.title} close={() => open(undefined)}>
          <small>{tab === 2 ? "SKILL.md" : "JSON"}</small>
          <pre>{preview.text}</pre>
        </Modal>
      )}
    </>
  );
}
