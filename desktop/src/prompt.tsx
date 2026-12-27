import { useEffect, useRef, useState } from "react";
import { Icon, useConsole } from "./common.tsx";

export const installPrompt = `请直接在本机为当前 AI 客户端安装、注册并启用 Octact MCP Server，仅限当前用户。无法操作客户端所在电脑时说明缺少的权限，不在临时沙箱或远端代装。

1. 确认客户端、系统与架构。优先复用桌面版配套目录中的 octact（Windows 为 octact.exe）和当前实例，以绝对路径运行 octact version 核实。其次查找已有可信安装。仅在未安装时，从 https://github.com/Rowe1104/Octact/releases/latest 获取适配包和同版 SHA256SUMS，核对唯一文件名及 SHA-256 后解压到新的用户应用目录。来源、版本或校验存疑时停止。不覆盖安装与用户数据。

2. 按同版运行指南，用 octact inspect --json 和 octact status --target local --json 核对本机服务。非默认实例给这两个命令及 mcp 加 --instance-dir <实例绝对路径>。已有桌面服务直接复用。仅在确需新实例且用户同意时按指南启动用户态 octact daemon，保持入站关闭。在 macOS 和 Linux 按同版指南核实 OCTACT_KEY_FILE 指向已有的私有密钥文件，未准备好时请管理员处理。密钥内容不得进入环境变量。不改权限、配对或网络，不自动恢复急停，不输出身份、密钥、令牌、邀请或配置原文。

3. 检查并备份当前客户端配置。默认实例且客户端受支持时，执行 octact integrate --target <客户端标识> --preview --json，确认配置存在、无冲突且本机管理员已允许该适配器，经用户现场确认后改用 --apply --json。integrate 不接受 --instance-dir。若配置缺失、解析失败、授权不足或版本不支持，请停止说明，不擅自修改集成白名单。若客户端不受支持或需指定实例，按客户端官方方式注册用户级 stdio，名称 octact，command 为该程序绝对路径，args 为 ["mcp"] 或 ["mcp","--instance-dir","<实例绝对路径>"]。复用正确条目，保留无关设置。同名冲突先停止并说明，写入失败仅回滚本次修改。

4. 启用并重新加载该服务。在当前客户端验证 initialize、notifications/initialized、tools/list，确认 host_status 后用 tools/call 调用它，arguments 为 {"host":"local","payload":{}}。仅做本机只读验证，不访问远端。报告安装路径、配置、启用与实际调用结果。独立 stdio 测试不能代替客户端验证，需要重启或授权时明确“已配置、待验证”和余下操作。`;

function Preview({ select }: { select: boolean }) {
  const ref = useRef<HTMLTextAreaElement>(null);
  const [status, set] = useState(select ? "复制失败，请选中文本手动复制" : "");
  useEffect(() => {
    if (select) ref.current?.select();
  }, [select]);
  return (
    <div className="promptDialog">
      <textarea
        ref={ref}
        readOnly
        aria-label="安装提示词"
        value={installPrompt}
      />
      <div className="actions">
        <span role="status">{status}</span>
        <button
          className="primary"
          onClick={async () => {
            try {
              await navigator.clipboard.writeText(installPrompt);
              set("已复制");
            } catch {
              set("复制失败，请手动复制");
              ref.current?.select();
            }
          }}
        >
          复制安装提示词
        </button>
      </div>
    </div>
  );
}
export function usePrompt() {
  const { open } = useConsole();
  return (select = false) =>
    open({ title: "AI 安装提示词", body: <Preview select={select} /> });
}
export function Install() {
  const preview = usePrompt();
  const [copied, set] = useState(false);
  const attempt = useRef(0);
  useEffect(() => {
    return () => {
      attempt.current++;
    };
  }, []);
  useEffect(() => {
    if (copied) {
      const t = setTimeout(() => set(false), 2400);
      return () => clearTimeout(t);
    }
  }, [copied]);
  async function copy() {
    const seq = ++attempt.current;
    set(false);
    try {
      await navigator.clipboard.writeText(installPrompt);
      if (seq === attempt.current) set(true);
    } catch {
      if (seq === attempt.current) preview(true);
    }
  }
  return (
    <div className="install">
      <button
        className="ai-btn"
        onClick={copy}
        title="复制 AI 安装提示词"
        aria-label="复制 AI 安装提示词"
        aria-live="polite"
      >
        <Icon id={copied ? "check" : "spark"} />
        {copied ? (
          "已复制"
        ) : (
          <>
            <span className="aiLong">复制 AI 安装提示词</span>
            <span className="aiSmall">AI 安装提示词</span>
            <span className="aiTiny">AI 接入</span>
          </>
        )}
      </button>
      <button
        className="peek"
        title="预览安装提示词"
        aria-label="预览安装提示词"
        onClick={() => {
          attempt.current++;
          preview();
        }}
      >
        <Icon id="down" />
      </button>
    </div>
  );
}
