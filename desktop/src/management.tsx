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
  const {
    client,
    self,
    revision,
    locked,
    busy,
    open,
    simulate,
    refresh,
    submit,
  } = useConsole();
  const peers = useRead(
    () => client.call("listPeers", { direction: "inbound" }),
    String(revision),
  );
  const pending = self?.application;
  const maximum = self?.maximum;
  useEffect(() => {
    if (!pending || locked || self?.paused) return;
    const frame = window.requestAnimationFrame(() => {
      void client.call("applicationShown", { id: pending.id }).catch(() => {});
    });
    return () => window.cancelAnimationFrame(frame);
  }, [client, locked, self?.paused, pending?.id]);
  const ready =
    !locked &&
    self?.valid === true &&
    self.audit === true &&
    self.indicator === true &&
    !!maximum;
  const [, setNow] = useState(Date.now);
  const now = Date.now();
  useEffect(() => {
    if (!pending) return;
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, [pending?.id]);
  const [mode, choose] = useState<"lan" | "cross">("lan");
  const [advanced, setAdvanced] = useState(false);
  const managed = self?.network === "lan" || self?.network === "cross";
  const enabled = self?.configured ?? self?.enabled;
  const blocked = !ready || !self?.enabled;
  const toggle = enabled ? "关闭入站" : "开启入站";
  return (
    <>
      <section className="card">
        {(!enabled || managed) && !self?.paused && (
          <div className="section">
            <Heading title={managed ? "更换邀请" : "分享本机"}>
              <button
                className="primary"
                disabled={
                  busy || !ready || !!pending || !maximum?.includes("readonly")
                }
                onClick={() =>
                  void submit({ op: "requestInvite", args: { mode } })
                }
              >
                {managed ? "重新生成邀请" : "生成邀请"}
              </button>
            </Heading>
            <div className="tabs" role="group" aria-label="连接方式">
              <button
                aria-pressed={mode === "lan"}
                onClick={() => choose("lan")}
              >
                局域网
              </button>
              <button
                aria-pressed={mode === "cross"}
                onClick={() => {
                  choose("cross");
                  if (!busy && ready && mode !== "cross")
                    void client.call("prepareCross", {}).catch(() => {});
                }}
              >
                跨网
              </button>
            </div>
            <p className="meta">
              {mode === "lan"
                ? "自动选择本机有线或无线网卡 · 仅本轮只读 · 5 分钟有效"
                : "使用第三方 EasyTier 共享节点，可能经中继 · 仅本轮只读"}
            </p>
          </div>
        )}
        {!enabled && !self?.paused && (
          <button
            className="flat"
            aria-expanded={advanced}
            onClick={() => setAdvanced(!advanced)}
          >
            高级设置
          </button>
        )}
        {managed && (
          <p className="meta">重新生成会结束现有分享。请在下方核对申请。</p>
        )}
        {!self?.paused && (enabled || advanced) && (
          <>
            <Heading
              title={
                !enabled
                  ? "手动设置"
                  : managed
                    ? self.network === "cross"
                      ? "跨网分享"
                      : "局域网分享"
                    : "允许远端访问本机"
              }
            >
              <button
                className={enabled ? "bad" : "primary"}
                disabled={
                  busy ||
                  !self ||
                  (!enabled && (locked || self.indicator === false))
                }
                onClick={() =>
                  managed
                    ? void submit({
                        op: "requestServe",
                        args: { enabled: false },
                      })
                    : open({
                        title: toggle,
                        danger: !!enabled,
                        body: enabled
                          ? "清除邀请和待批申请，结束入站会话与租约。"
                          : "在原生面板确认私网监听地址，允许已授权设备访问本机。",
                        request: {
                          op: "requestServe",
                          args: { enabled: !enabled },
                        },
                      })
                }
              >
                {managed ? "结束分享" : toggle}
              </button>
            </Heading>
            {!managed && (
              <Rows
                rows={[
                  [
                    "访问方向",
                    <>
                      对端　<span className="accent">→</span>　本机 　
                      <span className="chip neutral">仅入站</span>
                    </>,
                  ],
                  [
                    "私网监听端点",
                    <code>
                      {!self
                        ? "未知"
                        : self.paused ||
                            !self.enabled ||
                            self.indicator === false
                          ? "未监听"
                          : (self.listen ?? "未知")}
                    </code>,
                  ],
                  [
                    "本机策略入站权限上限",
                    maximum ? <Chips items={maximum} /> : "未知",
                    "full",
                  ],
                ]}
              />
            )}
          </>
        )}
        {locked && (
          <p className="note warn">
            {self?.paused ? "ERR_REMOTE_PAUSED · 本机已急停" : "安全状态待确认"}
          </p>
        )}
        {self?.indicator === false && (!self.paused || self.restricted) && (
          <ErrorNote message="ERR_UNAVAILABLE · 缺少独立急停条，不能开启入站" />
        )}
        {!locked && !self?.paused && !ready && self?.indicator !== false && (
          <div role="alert">
            无法确认入站权限，正在重试。<button onClick={refresh}>重试</button>
          </div>
        )}
        {ready && !maximum?.includes("readonly") && (
          <ErrorNote message="策略未允许只读访问" />
        )}
      </section>
      <section className="card">
        <div className="title">
          <div className="grow">
            <h3>
              一次性配对邀请与待批申请 ·{" "}
              {locked && !self?.paused ? "读取中" : pending ? 1 : 0}
            </h3>
            <small>
              {self?.paused
                ? "已急停，邀请已失效"
                : !enabled
                  ? "生成邀请后，在这里核对并批准申请"
                  : simulate
                    ? "模拟匹配即消费，拒绝或关闭入站均不退码"
                    : "仅在原生面板显示"}
            </small>
          </div>
          {enabled && !managed && !self?.paused && (
            <button
              className="primary"
              disabled={busy || blocked || !maximum || !!pending}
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
          )}
        </div>
        <div className="section">
          {locked && !self?.paused ? (
            <small>正在读取入站权限…</small>
          ) : !pending ? (
            <small>暂无申请</small>
          ) : (
            [pending].map((p) => {
              const remaining = Math.max(
                0,
                Math.ceil((Date.parse(p.expires_at) - now) / 1000),
              );
              return (
                <div key={p.id} className="row pending">
                  <div className="grow">
                    <strong>对端 {p.name} → 本机</strong>
                    　<Chips items={p.scopes} />
                    <small>
                      {remaining
                        ? "剩余 " + remaining + " 秒"
                        : "已过期 · ERR_PAIR_EXPIRED"}
                    </small>
                  </div>
                  <button
                    className="primary"
                    disabled={
                      busy ||
                      !remaining ||
                      blocked ||
                      !pending.scopes.every((s) => maximum?.includes(s))
                    }
                    onClick={() =>
                      void submit({ op: "requestApprove", args: { id: p.id } })
                    }
                  >
                    核对申请
                  </button>
                  <button
                    className="bad"
                    disabled={busy || !remaining || blocked}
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
      </section>
      <section className="card">
        <h3>已授权入站设备 · {peers.data?.length ?? "—"}</h3>
        {peers.error ? (
          <>
            <ErrorNote message={peers.error} />
            <button onClick={refresh}>重试设备列表</button>
          </>
        ) : peers.data?.length === 0 ? (
          <small>暂无设备</small>
        ) : (
          peers.data?.map((p) => (
            <div
              key={p.id}
              className="row peer"
              data-active={self?.active?.source === p.name}
            >
              <span
                className={
                  "dot " + (self?.active?.source === p.name ? "pulse" : "meta")
                }
              />
              <div className="grow">
                <strong>对端 {p.name} → 本机</strong>
                {self?.active?.source === p.name && (
                  <span className="chip bad">受控中</span>
                )}
                　
                <span className="chip neutral">
                  {p.generation >= 2 ** 52
                    ? "本轮只读"
                    : "世代 " + p.generation}
                </span>
                　
                <Chips items={p.scopes} />
                <small className="mono">{p.fingerprint}</small>
              </div>
              <div className="actions">
                {simulate && (
                  <button
                    className={self?.active?.source === p.name ? "bad" : ""}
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
                  disabled={
                    busy ||
                    locked ||
                    !ready ||
                    p.generation >= 2 ** 52 ||
                    self?.indicator === false ||
                    !maximum
                  }
                  onClick={() =>
                    open({
                      title: "编辑授权 · " + p.name,
                      body: (
                        <>
                          <p>
                            对端 {p.name} → 本机　世代 {p.generation}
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
      </section>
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
      <section className="card">
        <Heading title="本机硬安全策略">
          {(["check", "apply"] as const).map((action) => {
            const name = action === "check" ? "检查策略" : "重载策略";
            return (
              <button
                key={action}
                className={action === "apply" ? "primary" : ""}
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
        {p && (
          <Rows
            rows={[
              ["固定策略路径", <code>{p.path}</code>],
              [
                "当前策略世代",
                <>
                  Generation {p.generation}　
                  <span className="chip neutral">只读预览</span>
                </>,
              ],
            ]}
          />
        )}
      </section>
      {error ? (
        <ErrorNote message={error} />
      ) : p ? (
        <>
          <section className="card">
            <h3 className="flex">
              访问边界<small className="right">出站与入站独立授权</small>
            </h3>
            <Rows
              rows={[
                [
                  "出站放行目标（" + p.targets.length + "）",
                  <Chips tone="ok" items={p.targets} />,
                ],
                ["入站权限上限", <Chips items={p.maximum} />],
              ]}
            />
          </section>
          <section className="card">
            <h3>文件目录与程序护栏</h3>
            <Rows
              rows={[
                ["允许读取根", <Chips tone="neutral" items={p.read} />],
                ["允许写入根", <Chips tone="warn" items={p.write} />],
                [
                  "强制保护通配符 · protected_globs · ERR_PATH_PROTECTED",
                  <Chips tone="bad" items={p.protected} />,
                  "full",
                ],
                [
                  "允许执行程序",
                  <Chips tone="neutral" items={p.programs} />,
                  "full",
                ],
              ]}
            />
            <small>写入根不授予 sync 权限。程序权限由隔离执行账号限定。</small>
          </section>
        </>
      ) : (
        <small>正在读取</small>
      )}
    </>
  );
}
