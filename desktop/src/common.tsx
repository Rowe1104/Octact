import {
  createContext,
  useContext,
  useEffect,
  useState,
  type ReactNode,
} from "react";
import {
  errorText,
  type Client,
  type Management,
  type Result,
} from "./bridge/schema.ts";

const paths = {
  updates: "M12 3v12m-5-5 5 5 5-5M4 15v5h16v-5",
  refresh: "M20 10a8 8 0 1 0 0 5 M20 4v6h-6",
  moon: "M20 15A9 9 0 0 1 9 4a9 9 0 1 0 11 11Z",
  nodes: "M3 4h18v12H3z M8 20h8 M12 16v4",
  inbound: "M14 4h6v16h-6 M3 12h12 M10 7l5 5-5 5",
  policy: "M12 2l8 3v6q0 7-8 11-8-4-8-11V5z M8 11l3 3 5-5",
  tools: "M3 5h18v14H3z M6 9l3 3-3 3 M12 15h5",
  audit: "M3 12a9 9 0 1 0 2-6L3 8 M3 3v5h5 M12 7v5l4 2",
  server: "M3 3h18v7H3z M3 14h18v7H3z M7 6v1 M7 17v1",
  sun: "M17 12a5 5 0 1 0-10 0 5 5 0 1 0 10 0 M12 1v3 M12 20v3 M1 12h3 M20 12h3 M4 4l2 2 M18 18l2 2 M4 20l2-2 M18 6l2-2",
  tray: "M5 4h14l3 13v3H2v-3z M3 14h6v2h6v-2h6",
  plus: "M12 4v16 M4 12h16",
  search: "M17 10a7 7 0 1 1-14 0 7 7 0 1 1 14 0 M15 15l6 6",
  close: "M5 5l14 14 M5 19L19 5",
  stop: "M5 5h14v14H5z",
  check: "M3 12h4l3-8 4 16 3-8h4",
  laptop: "M5 5h14v12H5z M2 19h20",
};

export type Glyph = keyof typeof paths;
export function Icon({ id }: { id: Glyph }) {
  return (
    <svg
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="1.7"
      strokeLinecap="round"
      strokeLinejoin="round"
      aria-hidden
    >
      <path d={paths[id]} />
    </svg>
  );
}
export function Mark({
  tray = false,
  active = false,
  paused = false,
}: {
  tray?: boolean;
  active?: boolean;
  paused?: boolean;
}) {
  return (
    <svg
      className={tray ? "tray-mark" : "mark"}
      viewBox="0 0 128 128"
      aria-hidden="true"
      fill={
        tray ? (active ? "var(--reach)" : "currentColor") : "var(--mark-dot)"
      }
      strokeLinecap="round"
    >
      <path
        d="M 102 64 A 38 38 0 1 1 64 26"
        fill="none"
        stroke={tray ? "currentColor" : "var(--mark-main)"}
        strokeWidth={tray ? 14 : 13}
      />
      {!tray && (
        <path
          d="M 84 64 A 20 20 0 1 1 64 44"
          fill="none"
          stroke="var(--mark-sub)"
          strokeWidth="10.5"
        />
      )}
      <circle cx="64" cy="64" r={tray ? 11 : 7.5} />
      <circle
        cx={tray ? 93 : 92}
        cy={tray ? 35 : 36}
        r={tray ? 13 : 11.5}
        fill={paused ? "var(--warn)" : undefined}
      />
      {tray && (active || paused) && (
        <circle
          cx="106"
          cy="106"
          r="19"
          fill={paused ? "var(--warn)" : "var(--pulse)"}
        />
      )}
    </svg>
  );
}
export function Tool({
  id,
  title,
  onClick,
  pressed,
  disabled,
}: {
  id: Glyph;
  title: string;
  onClick: () => void;
  pressed?: boolean;
  disabled?: boolean;
}) {
  return (
    <button
      title={title}
      aria-label={title}
      aria-pressed={pressed}
      className="flat"
      disabled={disabled}
      onClick={onClick}
    >
      <Icon id={id} />
    </button>
  );
}
export function Rows({ rows }: { rows: [string, ReactNode, "full"?][] }) {
  return (
    <dl>
      {rows.map(([k, value, size]) => (
        <div className={size} key={k}>
          <dt>{k}</dt>
          <dd>{value}</dd>
        </div>
      ))}
    </dl>
  );
}
export function Chips({
  items,
  tone = "accent",
}: {
  items: string[];
  tone?: "accent" | "ok" | "bad" | "warn" | "neutral";
}) {
  return items.length ? (
    items.map((item) => (
      <code key={item} className={"chip " + tone}>
        {item}
      </code>
    ))
  ) : (
    <small>无</small>
  );
}
export function Heading({
  title,
  children,
}: {
  title: string;
  children?: ReactNode;
}) {
  return (
    <div className="title">
      <h2 className="grow">{title}</h2>
      {children}
    </div>
  );
}
export function ErrorNote({ message }: { message: string }) {
  return (
    <p role="alert" className="note warn">
      {message} · 请回查
    </p>
  );
}

export type ModalData = {
  title: string;
  body: ReactNode;
  action?: string;
  request?: Management;
  danger?: boolean;
  tray?: boolean;
  edit?: {
    peer: Result<"listPeers">[number];
    maximum: Result<"previewPolicy">["maximum"];
  };
};
type ContextData = {
  client: Client;
  self: Result<"readIdentity"> | null;
  revision: number;
  sample: (target: string, ms: number | null) => void;
  locked: boolean;
  busy: boolean;
  simulate?: (id: string) => void;
  open: (modal: ModalData) => void;
  submit: (request: Management) => Promise<void>;
  notify: (message: string) => void;
  refresh: () => void;
};
export const ConsoleContext = createContext<ContextData | null>(null);
export function useConsole() {
  const ctx = useContext(ConsoleContext);
  if (!ctx) throw Error("ERR_UNAVAILABLE");
  return ctx;
}
export function useRead<T>(
  load: () => Promise<T>,
  key: string,
): { data?: T; error?: string } {
  const [record, set] = useState<{ key: string; data?: T; error?: string }>();
  useEffect(() => {
    let live = true;
    load().then(
      (data) => {
        if (live) set({ key, data });
      },
      (e) => {
        if (live) set({ key, error: errorText(e) });
      },
    );
    return () => {
      live = false;
    };
  }, [key]);
  return record?.key === key ? record : {};
}
