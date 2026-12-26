import { useEffect, useState } from "react";
import {
  Chips,
  ErrorNote,
  Heading,
  Icon,
  Rows,
  useConsole,
  useRead,
} from "./common.tsx";
export function Inbound() {
  const { client, self, revision, locked, busy, open, simulate, refresh } =
    useConsole();
  const peers = useRead(
    () => client.call("listPeers", { direction: "inbound" }),
    String(revision),
  );
  const pending = useRead(
    () => client.call("listPending", {}),
    String(revision),
  );
  const policy = useRead(
    () => client.call("previewPolicy", {}),
    String(revision),
  );
  const [, setNow] = useState(Date.now);
  const now = Date.now();
  useEffect(() => {
    if (!pending.data?.length) return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [pending.data]);
  const enabled = self?.enabled;
  const blocked = locked || !enabled;
  const toggle = enabled ? "关闭入站" : "开启入站";
  const maximum = policy.data?.maximum;
  return (
    <>
      <Heading title="允许远端访问本机">
        <button
          disabled={busy || !self || (!enabled && locked)}
          onClick={() =>
            open({
              title: toggle,
              body: enabled
                ? "清除邀请和待批申请，结束入站会话与租约。"
                : "在原生面板确认私网监听地址，允许已授权设备访问本机。",
              request: { op: "requestServe", args: { enabled: !enabled } },
            })
          }
        >
          {toggle}
        </button>
      </Heading>
      <Rows
        rows={[
          [
            "方向",
            <>
              远端　<span className="accent">→</span>　{self?.name}　仅入站
            </>,
          ],
          [
            "私网端点",
            <code>
              {!self
                ? "未知"
                : self.paused || !enabled
                  ? "未监听"
                  : self.listen}
            </code>,
          ],
          ["入站上限", maximum ? <Chips items={maximum} /> : "未知"],
        ]}
      />
      {locked && (
        <p className="note warn">
          {self?.paused ? "ERR_REMOTE_PAUSED · 本机已急停" : "安全状态待确认"}
        </p>
      )}
      {policy.error && <ErrorNote message={policy.error} />}
      <div className="row">
        <div className="grow">
          <strong>一次性邀请</strong>
          <small>
            {!enabled
              ? "请先开启入站"
              : simulate
                ? "模拟匹配后进入待批"
                : "仅在原生面板显示"}
          </small>
        </div>
        <button
          className="primary"
          disabled={
            busy ||
            blocked ||
            !maximum ||
            !pending.data ||
            pending.data.some((p) => Date.parse(p.expires_at) > now)
          }
          onClick={() =>
            open({
              title: "邀请远端访问 " + self?.name,
              body: (
                <>
                  <p>
                    最大权限　
                    <Chips items={maximum ?? []} />
                  </p>
                  <p>新邀请将使旧邀请失效。匹配后立即消费，不会退回。</p>
                </>
              ),
              request: { op: "requestInvite", args: {} },
            })
          }
        >
          <Icon id="plus" />
          申请邀请
        </button>
      </div>
      <div className="section">
        <h3>待批申请 · {pending.data?.length ?? "—"}</h3>
        {pending.error ? (
          <ErrorNote message={pending.error} />
        ) : pending.data?.length === 0 ? (
          <small>暂无申请</small>
        ) : (
          pending.data?.map((p) => {
            const remaining = Math.max(
              0,
              Math.ceil((Date.parse(p.expires_at) - now) / 1000),
            );
            return (
              <div key={p.id} className="row pending">
                <div className="grow">
                  <strong>
                    {p.name} → {self?.name}
                  </strong>
                  　<Chips items={p.scopes} />
                  <small>
                    {remaining
                      ? "剩余 " + remaining + " 秒"
                      : "已过期 · ERR_PAIR_EXPIRED"}
                  </small>
                </div>
                <button
                  disabled={busy || !remaining || blocked}
                  onClick={() =>
                    open({
                      title: "核对 " + p.name + " 的入站申请",
                      body: "仅在原生面板核对完整指纹、截止时间和授权范围。",
                      request: { op: "requestApprove", args: { id: p.id } },
                    })
                  }
                >
                  核对申请
                </button>
                <button
                  className="bad"
                  disabled={busy || !remaining}
                  onClick={() =>
                    open({
                      title: "拒绝 " + p.name,
                      body: "终止本次配对，邀请码不可复用。",
                      request: { op: "requestReject", args: { id: p.id } },
                      danger: true,
                    })
                  }
                >
                  拒绝
                </button>
              </div>
            );
          })
        )}
      </div>
      <div className="section">
        <h3>已授权设备 · {peers.data?.length ?? "—"}</h3>
        {peers.error ? (
          <ErrorNote message={peers.error} />
        ) : peers.data?.length === 0 ? (
          <small>暂无设备</small>
        ) : (
          peers.data?.map((p) => (
            <div key={p.id} className="row peer">
              <Icon id="laptop" />
              <div className="grow">
                <strong>{p.name}</strong>　
                <span className="meta">世代 {p.generation}</span>　
                <Chips items={p.scopes} />
                <small className="mono">{p.fingerprint}</small>
              </div>
              <div className="actions">
                {simulate && (
                  <button
                    disabled={
                      blocked ||
                      (!!self?.active && self.active.source !== p.name)
                    }
                    onClick={() => {
                      simulate(p.id);
                      refresh();
                    }}
                  >
                    {self?.active?.source === p.name ? "结束模拟" : "模拟受控"}
                  </button>
                )}
                <button
                  disabled={busy || locked || !maximum}
                  onClick={() =>
                    open({
                      title: "编辑授权 · " + p.name,
                      body: (
                        <>
                          <p>
                            {p.name} → {self?.name}　世代 {p.generation}
                          </p>
                          <p>
                            替换本设备的整组权限，旧会话将失效。请在原生面板核对完整指纹与差异。
                          </p>
                        </>
                      ),
                      edit: { peer: p, maximum: maximum ?? [] },
                    })
                  }
                >
                  编辑授权
                </button>
                <button
                  disabled={busy}
                  className="bad"
                  onClick={() =>
                    open({
                      title: "撤销 " + p.name + " 的入站授权",
                      body: "终止该设备的入站会话，出站授权保持不变。",
                      request: {
                        op: "requestRevoke",
                        args: { id: p.id, generation: p.generation },
                      },
                      danger: true,
                    })
                  }
                >
                  撤销
                </button>
              </div>
            </div>
          ))
        )}
      </div>
    </>
  );
}
export function Policy() {
  const { client, revision, open, busy } = useConsole();
  const { data: p, error } = useRead(
    () => client.call("previewPolicy", {}),
    String(revision),
  );
  return (
    <>
      <Heading title="本机策略">
        {(["check", "apply"] as const).map((action) => {
          const name = action === "check" ? "检查策略" : "重载策略";
          return (
            <button
              key={action}
              disabled={busy}
              onClick={() =>
                open({
                  title: name,
                  body:
                    action === "check"
                      ? "校验本机固定位置的策略文件。"
                      : "在原生面板核对差异后加载策略。权限收紧可能终止会话。",
                  request: { op: "requestPolicy", args: { action } },
                })
              }
            >
              {name}
            </button>
          );
        })}
      </Heading>
      {error ? (
        <ErrorNote message={error} />
      ) : p ? (
        <>
          <Rows
            rows={[
              ["固定路径", <code>{p.path}</code>],
              [
                "策略世代",
                <>
                  {p.generation}　<span className="meta">只读预览</span>
                </>,
              ],
            ]}
          />
          <div className="section">
            <h3>访问范围</h3>
            <Rows
              rows={[
                ["出站放行目标", <Chips items={p.targets} />],
                ["入站最大权限", <Chips items={p.maximum} />],
              ]}
            />
          </div>
          <div className="section">
            <h3>文件与程序</h3>
            <Rows
              rows={[
                ["允许读取", <Chips items={p.read} />],
                ["允许写入", <Chips items={p.write} />],
                ["受保护通配符", <Chips items={p.protected} />],
                ["允许程序", <Chips items={p.programs} />],
              ]}
            />
          </div>
          <small>写入根不授予 sync 权限。程序权限由隔离执行账号限定。</small>
        </>
      ) : (
        <small>正在读取</small>
      )}
    </>
  );
}
