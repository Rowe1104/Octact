import {
  useState,
  useRef,
  useEffect,
  type ReactNode,
  type ButtonHTMLAttributes,
} from "react";
import { createPortal } from "react-dom";
import { demo } from "./bridge/demo.ts";
import { connect } from "./bridge/native.ts";
export const native = import.meta.env.MODE === "native";
export const api = native ? connect(window) : demo;
const paths = {
  hosts: "M3 4h18v12H3zM12 16v4m-5 0h10",
  mcp: "M8 3v5m8-5v5M5 8h14v3a7 7 0 0 1-14 0zM12 18v4",
  audit: "M6 3h12a2 2 0 0 1 2 2v16H4V5a2 2 0 0 1 2-2ZM8 8h8m-8 4h8m-8 4h5",
  settings:
    "M10 2h4l1 3 2 1 3-.3 2 3.5-2 2.3v2l2 2.3-2 3.5-3-.6-2 1-1 2.3h-4l-1-2.3-2-1-3 .6-2-3.5 2-2.3v-2L2 9l2-3.5L7 6l2-1zM15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 0 1 7 0",
  plus: "M12 4v16M4 12h16",
  close: "M5 5l14 14M5 19 19 5",
  copy: "M9 9h12v12H9zM15 5V3H3v12h2",
  check: "M4 13l5 5L20 6",
  refresh: "M20 11a8 8 0 1 0-2 6M20 4v7h-7",
  key: "M14 14a6 6 0 1 0-4-4l-8 8v4h5v-3h3zM16 7h1",
  trash: "M3 6h18M6 6l1 15h10l1-15M9 6V3h6v3m-5 4v7m4-7v7",
  ping: "M2 13h5l3-9 4 16 3-10 2 3h3",
  sun: "M17 12a5 5 0 1 1-10 0 5 5 0 0 1 10 0M12 1v2m0 18v2M1 12h2m18 0h2M4 4l2 2m12 12 2 2M4 20l2-2M18 6l2-2",
  moon: "M21 14A9 9 0 0 1 10 3a9.2 9.2 0 1 0 11 11Z",
  lan: "M8 3h8v6H8zM2 16h7v5H2zm13 0h7v5h-7zM12 9v4m-7 3v-3h14v3",
  mesh: "M22 12a10 10 0 1 1-20 0 10 10 0 1 1 20 0M2 12h20M12 2q-9 10 0 20 9-10 0-20",
  play: "M6 4v16l13-8z",
  download: "M12 3v12m-5-5 5 5 5-5M4 16v5h16v-5",
  arrow: "m9 5 7 7-7 7",
  linux: "M5 6l6 6-6 6m8 0h7",
  windows: "M3 5l18-3v20L3 19zM12 4v16M3 12h18",
  spark: "M12 2Q12 12 2 12q10 0 10 10 0-10 10-10Q12 12 12 2Z",
  code: "m7 6-6 6 6 6m10-12 6 6-6 6M14 3l-4 18",
  book: "M12 6Q8 3 2 4v15q6-1 10 2 4-3 10-2V4q-6-1-10 2v15",
};
export type IconName = keyof typeof paths;
export function Icon({ name, size = 16 }: { name: IconName; size?: number }) {
  return (
    <svg
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinejoin="round"
      strokeLinecap="round"
      aria-hidden
    >
      <path d={paths[name]} />
    </svg>
  );
}
export function Brand() {
  return (
    <svg
      aria-hidden
      width="36"
      height="36"
      viewBox="15 15 98 98"
      fill="none"
      strokeLinecap="round"
    >
      <path
        d="M102 64A38 38 0 1 1 64 26"
        stroke="var(--outer)"
        strokeWidth="11"
      />
      <path
        d="M84 64A20 20 0 1 1 64 44"
        stroke="var(--inner)"
        strokeWidth="9"
      />
      <g fill="var(--dot)">
        <circle cx="64" cy="64" r="6.5" />
        <circle cx="92" cy="36" r="10.5" />
      </g>
    </svg>
  );
}
export function Btn({
  icon,
  children,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & { icon: IconName }) {
  return (
    <button
      type="button"
      aria-label={children ? undefined : props.title}
      {...props}
    >
      <Icon name={icon} />
      {children}
    </button>
  );
}
export function Modal({
  title,
  children,
  close,
  drawer = false,
  busy = false,
  wide = false,
}: {
  title: string;
  children: ReactNode;
  close: () => void;
  drawer?: boolean;
  busy?: boolean;
  wide?: boolean;
}) {
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const el = ref.current!;
    el.showModal();
    return () => el.close();
  }, []);
  return (
    <dialog
      aria-label={title}
      ref={ref}
      className={drawer ? "drawer" + (wide ? " wide" : "") : ""}
      onClick={(e) => {
        if (e.target !== e.currentTarget || busy) return;
        const r = e.currentTarget.getBoundingClientRect();
        if (
          e.clientX < r.left ||
          e.clientX >= r.right ||
          e.clientY < r.top ||
          e.clientY >= r.bottom
        )
          close();
      }}
      onCancel={(e) => {
        e.preventDefault();
        if (!busy) close();
      }}
    >
      <div className="between">
        <h2>{title}</h2>
        <Btn title="关闭" disabled={busy} icon="close" onClick={close} />
      </div>
      {children}
    </dialog>
  );
}
export function describe(err: unknown) {
  const code = err instanceof Error ? err.message : "ERR_LOCAL_API";
  const labels: Record<string, string> = {
    ERR_AUTH: "访问密钥无效",
    ERR_INVALID_PARAMS: "请检查输入",
    ERR_INVALID_CONFIG: "配置无效或名称重复",
    ERR_NODE_UNREACHABLE: "无法连接主机",
    ERR_TIMEOUT: "请求超时，请刷新确认结果",
    ERR_UNAVAILABLE: "服务不可用",
  };
  return labels[code] ? labels[code] + " · " + code : code;
}
export function Copy({
  label,
  value,
  primary = false,
}: {
  label: string;
  value?: string | (() => Promise<string>);
  primary?: boolean;
}) {
  const [state, set] = useState(""),
    [manual, show] = useState("");
  async function copy() {
    set("复制中");
    try {
      const text = typeof value === "function" ? await value() : value!;
      try {
        if (native && document.documentElement.dataset.shell === "linux")
          await api("clipboard_write", { text });
        else await navigator.clipboard.writeText(text);
        set("已复制");
        setTimeout(() => set(""), 1800);
      } catch {
        show(text);
        set("");
      }
    } catch (e) {
      set("");
      toast(describe(e));
    }
  }
  return (
    <>
      <Btn
        aria-label={state || label}
        disabled={!value || !!state}
        onClick={copy}
        className={primary ? "primary" : "outline"}
        icon={state === "已复制" ? "check" : "copy"}
      >
        <span role="status">{state || label}</span>
      </Btn>
      {manual && (
        <Modal title="剪贴板不可用，请手动复制" close={() => show("")}>
          <textarea
            aria-label={label}
            readOnly
            rows={6}
            onFocus={(e) => e.target.select()}
            value={manual}
          />
        </Modal>
      )}
    </>
  );
}
export function useAction() {
  const [busy, set] = useState(false),
    [error, fail] = useState("");
  async function run(action: () => Promise<void>) {
    if (busy) return;
    set(true);
    fail("");
    try {
      await action();
    } catch (e) {
      fail(describe(e));
    } finally {
      set(false);
    }
  }
  return {
    busy,
    run,
    clear: () => fail(""),
    error: error && (
      <Banner alert close={() => fail("")}>
        {error}
      </Banner>
    ),
  };
}

export function Toolbar({ children }: { children: ReactNode }) {
  const [el, set] = useState<Element | null>(null);
  useEffect(() => set(document.querySelector("header .toolbar")), []);
  return el ? createPortal(children, el) : null;
}
export function Banner({
  alert,
  children,
  close,
}: {
  alert?: boolean;
  children: ReactNode;
  close: () => void;
}) {
  return (
    <div className="banner between" role={alert ? "alert" : "status"}>
      <div>{children}</div>
      <Btn icon="close" title="关闭提示" onClick={close} />
    </div>
  );
}
export function toast(message: string) {
  window.dispatchEvent(new CustomEvent("notice", { detail: message }));
}
export function Toast() {
  const [text, set] = useState("");
  useEffect(() => {
    let timer: number;
    const listener = (e: Event) => {
      set((e as CustomEvent<string>).detail);
      clearTimeout(timer);
      timer = window.setTimeout(() => set(""), 4000);
    };
    window.addEventListener("notice", listener);
    return () => {
      window.removeEventListener("notice", listener);
      clearTimeout(timer);
    };
  }, []);
  return text
    ? createPortal(
        <div className="toast">
          <Banner alert close={() => set("")}>
            {text}
          </Banner>
        </div>,
        document.querySelector("dialog[open]:last-of-type") ?? document.body,
      )
    : null;
}
