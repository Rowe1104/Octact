import {
  useState,
  useRef,
  useEffect,
  useLayoutEffect,
  type ReactNode,
  type ButtonHTMLAttributes,
} from "react";
import { createPortal } from "react-dom";
import { demo } from "./bridge/demo.ts";
import { connect } from "./bridge/native.ts";
import { BusyLabel, Spinner, useDelayedFlag } from "./feedback.tsx";
import { describeError, type Locale } from "./i18n.ts";
import { useI18n } from "./use-i18n.ts";
export const native = import.meta.env.MODE === "native";
export const api = native ? connect(window) : demo;
export { useI18n };
const paths = {
  hosts:
    "M5 4h14a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2ZM12 16v4m-4 0h8",
  mcp: "M8 3v5m8-5v5M5 8h14v3a7 7 0 0 1-14 0zM12 18v4",
  audit:
    "M6 3h12a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2ZM8 8h8m-8 4h8m-8 4h4",
  settings:
    "M10 2h4l1 3 2 1 3-.3 2 3.5-2 2.3v2l2 2.3-2 3.5-3-.6-2 1-1 2.3h-4l-1-2.3-2-1-3 .6-2-3.5 2-2.3v-2L2 9l2-3.5L7 6l2-1zM15.5 12a3.5 3.5 0 1 1-7 0 3.5 3.5 0 0 1 7 0",
  plus: "M12 4v16M4 12h16",
  close: "M5 5l14 14M5 19 19 5",
  copy: "M11 9h8a2 2 0 0 1 2 2v8a2 2 0 0 1-2 2h-8a2 2 0 0 1-2-2v-8a2 2 0 0 1 2-2ZM15 5a2 2 0 0 0-2-2H5a2 2 0 0 0-2 2v8a2 2 0 0 0 2 2",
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
  down: "m6 9 6 6 6-6",
  warning:
    "M10.3 4a2 2 0 0 1 3.4 0l8 14a2 2 0 0 1-1.7 3H4a2 2 0 0 1-1.7-3zM12 9v4m0 4h.01",
  code: "m7 6-6 6 6 6m10-12 6 6-6 6M14 3l-4 18",
  book: "M12 6Q8 3 2 4v15q6-1 10 2 4-3 10-2V4q-6-1-10 2v15",
  bolt: "M13 2 4 14h7l-1 8 9-12h-7l1-8z",
  spinner: "M12 3a9 9 0 1 0 9 9",
  star: "m12 2 3 6.5 7 .9-5.2 5 1.3 7-6.1-3.5-6.1 3.5 1.3-7-5.2-5 7-.9z",
  external:
    "M14 4h6v6m0-6L10 14m0-9H5a1 1 0 0 0-1 1v13a1 1 0 0 0 1 1h13a1 1 0 0 0 1-1v-5",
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
      strokeWidth="1.65"
      strokeLinejoin="round"
      strokeLinecap="round"
      focusable="false"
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
      focusable="false"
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
  leading,
}: {
  title: string;
  children: ReactNode;
  close: () => void;
  drawer?: boolean;
  busy?: boolean;
  wide?: boolean;
  leading?: ReactNode;
}) {
  const { t } = useI18n();
  const ref = useRef<HTMLDialogElement>(null);
  useEffect(() => {
    const previous =
      document.activeElement instanceof HTMLElement
        ? document.activeElement
        : null;
    const el = ref.current!;
    el.showModal();
    return () => {
      el.close();
      if (previous && previous.isConnected) {
        previous.focus({ preventScroll: true });
      }
    };
  }, []);
  return (
    <dialog
      aria-label={title}
      aria-busy={busy || undefined}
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
        <h2>
          {leading}
          {title}
        </h2>
        <Btn
          title={t("common.close")}
          disabled={busy}
          icon="close"
          onClick={close}
        />
      </div>
      {children}
    </dialog>
  );
}
export function describe(err: unknown, locale?: Locale) {
  return describeError(err, locale);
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
  const { t } = useI18n();
  const [state, set] = useState<"" | "copying" | "copied">(""),
    [manual, show] = useState("");
  const busyRef = useRef(false);
  const mountedRef = useRef(true);
  const timerRef = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const showSpinner = useDelayedFlag(state === "copying");

  useLayoutEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
      if (timerRef.current !== undefined) clearTimeout(timerRef.current);
    };
  }, []);

  async function copy() {
    if (!value || busyRef.current) return;
    busyRef.current = true;
    if (timerRef.current !== undefined) {
      clearTimeout(timerRef.current);
      timerRef.current = undefined;
    }
    set("copying");
    try {
      const text = typeof value === "function" ? await value() : value;
      if (!mountedRef.current) return;
      try {
        if (native && document.documentElement.dataset.shell === "linux")
          await api("clipboard_write", { text });
        else await navigator.clipboard.writeText(text);
        if (!mountedRef.current) return;
        set("copied");
        timerRef.current = setTimeout(() => {
          timerRef.current = undefined;
          if (mountedRef.current) set("");
        }, 1800);
      } catch {
        if (!mountedRef.current) return;
        show(text);
        set("");
      }
    } catch (e) {
      if (mountedRef.current) {
        set("");
        toast({ raw: e });
      }
    } finally {
      busyRef.current = false;
    }
  }
  const active = state === "copied" || (state === "copying" && showSpinner);
  const statusLabel =
    state === "copying"
      ? t("common.copying")
      : state === "copied"
        ? t("common.copied")
        : "";
  return (
    <>
      <button
        type="button"
        aria-label={statusLabel || label}
        aria-busy={state === "copying" || undefined}
        data-pending={state === "copying" || undefined}
        data-loading={showSpinner || undefined}
        disabled={!value || !!state}
        onClick={copy}
        className={primary ? "primary" : "outline"}
      >
        <BusyLabel
          active={active}
          busy={
            <>
              {state === "copied" ? (
                <Icon name="check" />
              ) : (
                <Spinner size={16} />
              )}
              <span role="status">{statusLabel}</span>
            </>
          }
        >
          <Icon name="copy" />
          <span>{label}</span>
        </BusyLabel>
      </button>
      {manual && (
        <Modal title={t("common.clipboardManualTitle")} close={() => show("")}>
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
  const { locale } = useI18n();
  const [busy, set] = useState(false),
    [error, fail] = useState<{ raw: unknown }>();
  const busyRef = useRef(false);
  const mountedRef = useRef(true);
  const loading = useDelayedFlag(busy);

  useEffect(() => {
    mountedRef.current = true;
    return () => {
      mountedRef.current = false;
    };
  }, []);

  async function run(action: () => Promise<void>) {
    if (busyRef.current) return;
    busyRef.current = true;
    set(true);
    fail(undefined);
    try {
      await action();
    } catch (e) {
      if (mountedRef.current) fail({ raw: e });
    } finally {
      busyRef.current = false;
      if (mountedRef.current) set(false);
    }
  }
  return {
    busy,
    isBusy: () => busyRef.current,
    loading,
    run,
    clear: () => fail(undefined),
    error: error && (
      <Banner alert close={() => fail(undefined)}>
        {describe(error.raw, locale)}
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
  close?: () => void;
}) {
  const { t } = useI18n();
  return (
    <div className="banner between" role={alert ? "alert" : "status"}>
      <div>{children}</div>
      {close && (
        <Btn icon="close" title={t("common.dismiss")} onClick={close} />
      )}
    </div>
  );
}
type ToastPayload = string | { raw: unknown };
export function toast(message: ToastPayload) {
  window.dispatchEvent(
    new CustomEvent<ToastPayload>("notice", { detail: message }),
  );
}
export function Toast() {
  const { locale } = useI18n();
  const [payload, set] = useState<ToastPayload>();
  useEffect(() => {
    let timer: number;
    const listener = (e: Event) => {
      set((e as CustomEvent<ToastPayload>).detail);
      clearTimeout(timer);
      timer = window.setTimeout(() => set(undefined), 4000);
    };
    window.addEventListener("notice", listener);
    return () => {
      window.removeEventListener("notice", listener);
      clearTimeout(timer);
    };
  }, []);
  const text =
    payload === undefined
      ? ""
      : typeof payload === "string"
        ? payload
        : describe(payload.raw, locale);
  return payload !== undefined
    ? createPortal(
        <div className="toast">
          <Banner alert close={() => set(undefined)}>
            {text}
          </Banner>
        </div>,
        document.querySelector("dialog[open]:last-of-type") ?? document.body,
      )
    : null;
}
