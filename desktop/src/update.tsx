import { useEffect, useState } from "react";
import { api, Btn, Copy, Icon, Modal, describe } from "./common.tsx";
import { onUpdate } from "./bridge/native.ts";
import type { UpdateAction, UpdateStatus } from "./bridge/schema.ts";

function describeUpdate(code?: string) {
  const errors: Record<string, string> = {
    ERR_LIMIT: "GitHub 请求已达限额，请稍后重试。",
    ERR_UPDATE_PROXY: "无法连接代理。请检查系统代理或 VPN 设置。",
    ERR_UNAVAILABLE: "无法连接 GitHub，请检查网络或代理设置。",
    ERR_TIMEOUT: "访问 GitHub 超时，请稍后重试。",
    ERR_UPDATE_HASH: "安装包大小或 SHA-256 校验失败。请勿安装此文件。",
    ERR_UPDATE_INVALID: "发布来源、版本或校验清单无效，已停止更新。",
    ERR_UPDATE_DISK: "无法读写安装包，请检查磁盘空间和目录权限。",
    ERR_UPDATE_LAUNCH: "安装程序未启动，Octact 将继续运行。",
    ERR_UPDATE_NOT_FOUND: "未找到可用的正式版或对应的安装包。",
    ERR_CANCELLED: "已取消下载。",
    ERR_UPDATE_OPEN: "无法打开系统文件管理器或浏览器。",
  };
  return errors[code ?? ""] ?? "更新失败 · " + (code || "未知错误");
}

function size(bytes: number) {
  if (bytes < 1024) return bytes + " B";
  if (bytes < 1048576) return (bytes / 1024).toFixed(1) + " KB";
  return (bytes / 1048576).toFixed(1) + " MB";
}

// Keep one subscription across page changes. An action reply can arrive
// after a newer progress event from the worker.
export function useUpdater() {
  const [status, set] = useState<UpdateStatus>();
  const [pending, busy] = useState(false),
    [failure, fail] = useState("");
  function accept(next: UpdateStatus) {
    set((old) => (old && old.revision > next.revision ? old : next));
  }
  useEffect(() => {
    const off = onUpdate(accept);
    void api("update_status")
      .then(accept)
      .catch((e) => fail(describe(e)));
    return off;
  }, []);
  async function act(action: UpdateAction) {
    if (pending) return;
    busy(true);
    fail("");
    try {
      accept(await api(action));
    } catch (e) {
      fail(
        e instanceof Error && e.message.startsWith("ERR_UPDATE_")
          ? describeUpdate(e.message)
          : describe(e),
      );
    } finally {
      busy(false);
    }
  }
  return { status, pending, failure, act };
}
export type Updater = ReturnType<typeof useUpdater>;

export function UpdatePanel({
  updater,
  version,
  arch,
  peers,
}: {
  updater: Updater;
  version?: string;
  arch?: string;
  peers: number;
}) {
  const { status: s, pending, failure, act } = updater;
  const [confirm, ask] = useState(false);
  const state = s?.state ?? "idle",
    available = state === "available",
    ready = state === "ready",
    downloading = state === "downloading";
  const linux = document.documentElement.dataset.shell === "linux";
  const reset = s?.rate_limit_reset
    ? new Date(s.rate_limit_reset * 1000).toLocaleString()
    : "";
  const busy = state === "checking" || downloading || state === "installing";
  const check = () => void act("update_check");
  const install = () => {
    ask(false);
    void act("update_install");
  };
  return (
    <section className="panel" id="settings-update">
      <div className="between">
        <h2>
          <Icon name="download" size={19} />
          版本与在线更新
        </h2>
        <small>
          Octact {s?.current || version || "—"} · {linux ? "Linux" : "Windows"}{" "}
          / {arch || "—"}
        </small>
      </div>
      <div className="update-body">
        <div className="between">
          <span
            role="status"
            className={
              ready || state === "up_to_date"
                ? "yes"
                : state === "error" && s?.error_code !== "ERR_CANCELLED"
                  ? "bad"
                  : ""
            }
          >
            {state === "idle" && "手动检查正式版"}
            {state === "checking" && "正在检查更新…"}
            {state === "up_to_date" && "已是最新版本"}
            {state === "ahead" && "当前版本高于最新正式版 " + s?.latest}
            {available && "发现新版本 " + s?.latest}
            {downloading && "正在下载 " + s?.latest}
            {ready &&
              (linux ? ".deb " : "") + "安装包已就绪并通过 SHA-256 校验"}
            {state === "installing" && "正在启动安装程序并重启 Octact…"}
            {state === "error" && describeUpdate(s?.error_code)}
          </span>
          {!busy && !available && !ready && (
            <Btn
              icon="refresh"
              className="outline"
              disabled={pending}
              onClick={check}
            >
              {state === "idle"
                ? "检查更新"
                : state === "error"
                  ? "重试"
                  : "重新检查"}
            </Btn>
          )}
        </div>
        {s && (available || downloading || ready) && (
          <>
            <div className="update-asset">
              <span>{s.asset_name}</span>
              <small>
                {s.total_bytes ? size(s.total_bytes) : "下载时获取大小"}
              </small>
            </div>
            {available && (
              <>
                <div className="update-hash">
                  SHA-256 <code>{s.sha256}</code>
                </div>
                {s.release_notes && (
                  <details>
                    <summary>更新日志</summary>
                    <pre tabIndex={0}>{s.release_notes}</pre>
                  </details>
                )}
              </>
            )}
            {s.immutable_unverified && (
              <div className="update-warning">
                {ready ? "已通过 SHA-256 校验；" : "下载完成后将校验 SHA-256。"}
                因 GitHub 接口限流，本次未能复核发布不可变（immutable）标志
                {reset && <div>预计重置时间 · {reset}</div>}
              </div>
            )}
            {downloading && (
              <div className="update-progress">
                <progress
                  aria-label="下载进度"
                  max={100}
                  value={s.total_bytes ? s.percent : undefined}
                />
                <div className="between">
                  <span>
                    {size(s.downloaded_bytes)}
                    {s.total_bytes ? " / " + size(s.total_bytes) : ""}
                  </span>
                  <span>{size(s.bytes_per_sec)}/s</span>
                  <b>{s.total_bytes ? s.percent + "%" : "总量未知"}</b>
                </div>
              </div>
            )}
            {ready && linux && (
              <>
                <small>在安装包所在目录运行以下命令</small>
                <code className="apt-command" tabIndex={0}>
                  {s.command}
                </code>
              </>
            )}
          </>
        )}
        {state === "error" && s?.error_code === "ERR_LIMIT" && reset && (
          <small>预计重置时间 · {reset}</small>
        )}
        {(available || ready || downloading || state === "error") && (
          <div className="row update-actions">
            {available && (
              <Btn
                icon="download"
                className="primary"
                disabled={pending}
                onClick={() => act("update_download")}
              >
                下载更新
              </Btn>
            )}
            {(available || state === "error") && (
              <Btn
                icon="arrow"
                className="outline"
                disabled={pending}
                onClick={() => act("open_release")}
              >
                查看发布页
              </Btn>
            )}
            {downloading && (
              <Btn
                icon="close"
                className="outline"
                disabled={pending}
                onClick={() => act("update_cancel")}
              >
                取消下载
              </Btn>
            )}
            {ready && (
              <>
                {linux ? (
                  <Copy label="复制安装命令" value={s?.command} />
                ) : (
                  <Btn
                    icon="refresh"
                    className="primary"
                    disabled={pending}
                    onClick={() => (peers ? ask(true) : install())}
                  >
                    立即安装并重启
                  </Btn>
                )}
                <Btn
                  icon="arrow"
                  className="outline"
                  disabled={pending}
                  onClick={() => act("update_open_dir")}
                >
                  打开所在目录
                </Btn>
                <button type="button" disabled={pending} onClick={check}>
                  重新检查
                </button>
              </>
            )}
          </div>
        )}
        {failure && <p role="alert">{failure}</p>}
      </div>
      {confirm && ready && (
        <Modal title="确认安装更新" close={() => ask(false)}>
          <p>
            当前有 {peers}{" "}
            台设备连接本机。升级将暂时断开连接，安装完成后自动重启 Octact。
          </p>
          <div className="actions">
            <button type="button" onClick={() => ask(false)}>
              取消
            </button>
            <button type="button" className="primary" onClick={install}>
              确认安装并重启
            </button>
          </div>
        </Modal>
      )}
    </section>
  );
}
