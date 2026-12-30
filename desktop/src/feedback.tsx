import {
  useEffect,
  useRef,
  useState,
  useSyncExternalStore,
  type ButtonHTMLAttributes,
  type ReactNode,
} from "react";
import {
  createRequestGate,
  createTaskController,
  DEFAULT_SPINNER_DELAY_MS,
  type RunOptions,
  type TaskController,
} from "./feedback-core.ts";
import "./feedback.css";

export { createRequestGate, createTaskController, DEFAULT_SPINNER_DELAY_MS };

export function Spinner({ size = 16 }: { size?: number }) {
  return (
    <svg
      className="oct-spinner"
      width={size}
      height={size}
      viewBox="0 0 24 24"
      fill="none"
      stroke="currentColor"
      strokeWidth="2.2"
      strokeLinecap="round"
      aria-hidden="true"
    >
      <circle className="oct-spinner-track" cx="12" cy="12" r="9" />
      <path className="oct-spinner-arc" d="M12 3a9 9 0 1 1-9 9" />
    </svg>
  );
}

export function BusyLabel({
  active,
  busy,
  children,
}: {
  active: boolean;
  busy: ReactNode;
  children: ReactNode;
}) {
  return (
    <span className="oct-btn-stack">
      <span className="oct-btn-idle" aria-hidden={active || undefined}>
        {children}
      </span>
      {active && <span className="oct-btn-active">{busy}</span>}
    </span>
  );
}

export function BusyStatus({
  label,
  size = 14,
}: {
  label: string;
  size?: number;
}) {
  return (
    <span className="oct-busy-inline" role="status" aria-live="polite">
      <Spinner size={size} />
      <span>{label}</span>
    </span>
  );
}

export function useDelayedFlag(
  active: boolean,
  delayMs = DEFAULT_SPINNER_DELAY_MS,
): boolean {
  const [shown, setShown] = useState(active && delayMs <= 0);
  useEffect(() => {
    if (!active) {
      setShown(false);
      return;
    }
    if (delayMs <= 0) {
      setShown(true);
      return;
    }
    const timer = setTimeout(() => setShown(true), delayMs);
    return () => clearTimeout(timer);
  }, [active, delayMs]);
  return active && shown;
}

export function useTaskRunner(delayMs = DEFAULT_SPINNER_DELAY_MS) {
  const controllerRef = useRef<TaskController | null>(null);
  if (!controllerRef.current) {
    controllerRef.current = createTaskController(delayMs);
  }
  const controller = controllerRef.current;

  useEffect(() => {
    controller.activate();
    return () => {
      controller.dispose();
    };
  }, [controller]);

  const snap = useSyncExternalStore(
    controller.subscribe,
    controller.getSnapshot,
    controller.getSnapshot,
  );

  return {
    pending: (key: string) => !!snap.tasks[key]?.pending,
    loading: (key: string) => !!snap.tasks[key]?.loading,
    groupBusy: (group: string) =>
      Object.values(snap.tasks).some((t) => t.group === group),
    anyPending: Object.keys(snap.tasks).length > 0,
    error: (key: string) => snap.errors[key],
    clearError: (key?: string) => controller.clearError(key),
    run: <T,>(
      key: string,
      action: (ctx: { isCurrent: () => boolean }) => Promise<T>,
      options?: RunOptions,
    ) => controller.run(key, action, options),
  };
}

export function BusyButton({
  pending = false,
  loading = false,
  busyLabel,
  icon,
  children,
  disabled,
  ...props
}: ButtonHTMLAttributes<HTMLButtonElement> & {
  pending?: boolean;
  loading?: boolean;
  busyLabel?: ReactNode;
  icon?: ReactNode;
}) {
  const showBusy = loading && !!busyLabel;
  return (
    <button
      type={props.type ?? "button"}
      disabled={disabled || pending}
      aria-busy={pending || undefined}
      data-pending={pending || undefined}
      data-loading={loading || undefined}
      {...props}
    >
      {children ? (
        <BusyLabel
          active={showBusy}
          busy={
            <>
              <Spinner size={14} />
              <span>{busyLabel}</span>
            </>
          }
        >
          {loading && !busyLabel ? <Spinner size={16} /> : icon}
          <span>{children}</span>
        </BusyLabel>
      ) : loading ? (
        <Spinner size={16} />
      ) : (
        icon
      )}
    </button>
  );
}
