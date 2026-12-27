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
  home: "M3 5a2 2 0 0 1 2-2h4a1 1 0 0 1 1 1v6H3z M14 3h5a2 2 0 0 1 2 2v5h-7z M3 14h7v7H5a2 2 0 0 1-2-2z M14 14h7v5a2 2 0 0 1-2 2h-5z",
  devices:
    "M13 16H4a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2h14a2 2 0 0 1 2 2v2M6 20h7M9 16v4 M16 10h5a1 1 0 0 1 1 1v9a1 1 0 0 1-1 1h-5a1 1 0 0 1-1-1v-9a1 1 0 0 1 1-1M18 18h1",
  cog: "M10 2h4l.7 2.5 2 .9 2.3-1.2 2.4 3.7-1.9 1.9.3 2.4 2.1 1.4-1.4 4.2-2.7-.1-1.8 1.4-.4 2.5H9l-.6-2.5-2.1-1.5-2.4.5-1.8-4 2-1.8v-2.1L2.4 8l2.1-3.7 2.6 1 2.1-.9z M15.4 12a3.4 3.4 0 1 1-6.8 0 3.4 3.4 0 1 1 6.8 0",
  clip: "M9 5H5v16h14V5h-4M9 3h6v4H9zM9 12h6m-6 4h4",
  activity: "M2 12h5l3-8 4 16 3-8h5",
  share:
    "M6 10a2.8 2.8 0 1 0 0 5.6A2.8 2.8 0 1 0 6 10ZM18 2a2.7 2.7 0 1 0 0 5.4A2.7 2.7 0 1 0 18 2ZM18 16a2.7 2.7 0 1 0 0 5.4A2.7 2.7 0 1 0 18 16ZM8.5 11.2l7-5M8.5 14l7 3.5",
  help: "M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M9.3 9a2.8 2.8 0 1 1 4.3 2.3Q12 12 12 13.6 M12 17v.1",
  power: "M12 2v10m-5-7a9 9 0 1 0 10 0",
  spark:
    "M10 3c1.25 6.3 2.75 7.8 9 9-6.25 1.2-7.75 2.7-9 9-1.2-6.3-2.7-7.8-9-9 6.3-1.2 7.8-2.7 9-9zM19 2v6M16 5h6M19 17v4m-2-2h4",
  shield:
    "M12 2 4 5.4V11c0 5.4 3.7 9 8 11 4.3-2 8-5.6 8-11V5.4z M8.5 12l2.3 2.4 4.9-5.2",
  globe:
    "M21.5 12a9.5 9.5 0 1 1-19 0 9.5 9.5 0 1 1 19 0M2.5 12h19M12 2.5c5.5 5.1 5.5 13.9 0 19-5.5-5.1-5.5-13.9 0-19z",
  wifi: "M2 8a16 16 0 0 1 20 0M5 12a11 11 0 0 1 14 0M8 16a6 6 0 0 1 8 0m-4 3v.1",
  collapse:
    "M5 4h14a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2z M9 4v16",
  right: "m9 6 6 6-6 6",
  lock: "M5 11h14v10H5zM8 11V8a4 4 0 0 1 8 0v3M12 15v2",
  clock: "M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M12 7v5l3 2",
  link: "m10 14 4-4m-6 0-3 3a4 4 0 0 0 6 6l3-3m2-2 3-3a4 4 0 0 0-6-6l-3 3",
  down: "m6 9 6 6 6-6",
  info: "M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0M12 11v5m0-9v.5",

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
  stop: "pending" | "unknown" | "confirmed" | null;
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
// Unmount readers on stop. Their in-flight responses then cannot populate
// a paused view or a later revision after local recovery.
export function AuditBoundary({ children }: { children: ReactNode }) {
  const { self, stop } = useConsole();
  if (self?.paused || stop === "confirmed")
    return (
      <div className="empty" role="status">
        <Icon id="stop" />
        <h3>急停期间暂停查询</h3>
        <p>
          本机恢复后重新查询记录 · <code>ERR_REMOTE_PAUSED</code>
        </p>
      </div>
    );
  if (stop)
    return (
      <div className="empty" role="status">
        急停状态待确认 · 已暂停查询
      </div>
    );
  if (self?.audit === false)
    return <ErrorNote message="审计不可用 · ERR_AUDIT" />;
  return children;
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
