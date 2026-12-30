export const DEFAULT_SPINNER_DELAY_MS = 150;

export type TaskEntry = {
  pending: boolean;
  loading: boolean;
  group?: string;
};

export type TaskSnapshot = {
  tasks: Readonly<Record<string, TaskEntry>>;
  errors: Readonly<Record<string, { raw: unknown }>>;
};

export type RunOptions = {
  group?: string;
  delayMs?: number;
  errorKey?: string;
  clearError?: boolean;
};

type ActiveTask = {
  id: number;
  group?: string;
  loading: boolean;
  timer?: ReturnType<typeof setTimeout>;
};

export type TaskController = {
  getSnapshot: () => TaskSnapshot;
  subscribe: (listener: () => void) => () => void;
  isPending: (key: string) => boolean;
  isLoading: (key: string) => boolean;
  isGroupBusy: (group: string) => boolean;
  hasAnyPending: () => boolean;
  getError: (key: string) => { raw: unknown } | undefined;
  clearError: (key?: string) => void;
  run: <T>(
    key: string,
    action: (ctx: { isCurrent: () => boolean }) => Promise<T>,
    options?: RunOptions,
  ) => Promise<{ ran: boolean; value?: T; error?: unknown }>;
  activate: () => void;
  dispose: () => void;
};

/**
 * Pure per-action concurrency controller:
 * - Synchronous per-key and optional group deduplication (blocks double-clicks in the same tick).
 * - Delayed spinner activation (default 150ms) to avoid flashing on fast operations.
 * - Guaranteed state/timer release on success, failure, timeout, cancellation, or dispose.
 * - Preserves raw error objects so UI can re-translate on locale change without re-sending.
 */
export function createTaskController(
  defaultDelayMs = DEFAULT_SPINNER_DELAY_MS,
): TaskController {
  const active = new Map<string, ActiveTask>();
  const errors = new Map<string, { raw: unknown }>();
  const listeners = new Set<() => void>();
  let seq = 0;
  let disposed = false;
  let snapshot: TaskSnapshot = { tasks: {}, errors: {} };

  function emit() {
    if (disposed) return;
    const tasks: Record<string, TaskEntry> = {};
    for (const [k, v] of active) {
      tasks[k] = { pending: true, loading: v.loading, group: v.group };
    }
    const errObj: Record<string, { raw: unknown }> = {};
    for (const [k, v] of errors) {
      errObj[k] = v;
    }
    snapshot = { tasks, errors: errObj };
    for (const listener of listeners) listener();
  }

  function isGroupBusy(group: string) {
    for (const task of active.values()) {
      if (task.group === group) return true;
    }
    return false;
  }

  function clearError(key?: string) {
    if (key === undefined) {
      if (!errors.size) return;
      errors.clear();
    } else if (!errors.delete(key)) {
      return;
    }
    emit();
  }

  async function run<T>(
    key: string,
    action: (ctx: { isCurrent: () => boolean }) => Promise<T>,
    options: RunOptions = {},
  ): Promise<{ ran: boolean; value?: T; error?: unknown }> {
    const { group, delayMs = defaultDelayMs, errorKey = key } = options;
    if (disposed || active.has(key) || (group && isGroupBusy(group))) {
      return { ran: false };
    }
    const id = ++seq;
    const entry: ActiveTask = { id, group, loading: delayMs <= 0 };
    if (options.clearError !== false) {
      errors.delete(errorKey);
    }
    if (delayMs > 0) {
      entry.timer = setTimeout(() => {
        const current = active.get(key);
        if (!disposed && current && current.id === id && !current.loading) {
          current.loading = true;
          emit();
        }
      }, delayMs);
    }
    active.set(key, entry);
    emit();

    const isCurrent = () => !disposed && active.get(key)?.id === id;

    try {
      const value = await action({ isCurrent });
      return { ran: true, value };
    } catch (error) {
      if (!disposed) {
        errors.set(errorKey, { raw: error });
      }
      return { ran: true, error };
    } finally {
      const current = active.get(key);
      if (current && current.id === id) {
        if (current.timer !== undefined) clearTimeout(current.timer);
        active.delete(key);
      }
      emit();
    }
  }

  function activate() {
    disposed = false;
  }

  function dispose() {
    disposed = true;
    for (const task of active.values()) {
      if (task.timer !== undefined) clearTimeout(task.timer);
    }
    active.clear();
    listeners.clear();
  }

  return {
    getSnapshot: () => snapshot,
    subscribe(listener) {
      listeners.add(listener);
      return () => {
        listeners.delete(listener);
      };
    },
    isPending: (key) => active.has(key),
    isLoading: (key) => active.get(key)?.loading === true,
    isGroupBusy,
    hasAnyPending: () => active.size > 0,
    getError: (key) => errors.get(key),
    clearError,
    run,
    activate,
    dispose,
  };
}

/**
 * Monotonic request gate preventing stale async responses from overwriting newer state.
 */
export function createRequestGate() {
  let epoch = 0;
  return {
    next() {
      const token = ++epoch;
      return {
        token,
        isCurrent: () => token === epoch,
      };
    },
    invalidate() {
      epoch++;
    },
    current: () => epoch,
  };
}
