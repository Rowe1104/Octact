import {
  useCallback,
  useEffect,
  useLayoutEffect,
  useRef,
  useState,
  type KeyboardEvent,
  type PointerEvent,
} from "react";
import { Spinner } from "./feedback.tsx";
import {
  computeDragThumb,
  findEdgeEnabledIndex,
  findNextEnabledIndex,
  hitTestEnabledSlot,
  isDragCancelled,
  shouldStartDrag,
  type SegmentSlot,
} from "./segmented-core.ts";
import "./segmented.css";

export type SegmentOption<T extends string | number> = {
  value: T;
  label: string;
  disabled?: boolean;
  pending?: boolean;
  loading?: boolean;
};

type DragSession = {
  pointerId: number;
  startX: number;
  startY: number;
  originIndex: number;
  dragging: boolean;
  previewIndex: number;
  cancelled: boolean;
};

type ThumbRect = {
  left: number;
  top: number;
  width: number;
  height: number;
};

function prefersReducedMotion(): boolean {
  return (
    typeof matchMedia === "function" &&
    matchMedia("(prefers-reduced-motion: reduce)").matches
  );
}

function sameRect(a: ThumbRect | null, b: ThumbRect): boolean {
  if (!a) return false;
  return (
    Math.abs(a.left - b.left) < 0.4 &&
    Math.abs(a.top - b.top) < 0.4 &&
    Math.abs(a.width - b.width) < 0.4 &&
    Math.abs(a.height - b.height) < 0.4
  );
}

export function SegmentedControl<T extends string | number>({
  value,
  options,
  onChange,
  ariaLabel,
  disabled = false,
  busy = false,
  equalWidth = false,
  size = "regular",
  className = "",
}: {
  value: T;
  options: readonly SegmentOption<T>[];
  onChange: (value: T) => void;
  ariaLabel: string;
  disabled?: boolean;
  busy?: boolean;
  equalWidth?: boolean;
  size?: "regular" | "compact";
  className?: string;
}) {
  const trackRef = useRef<HTMLDivElement>(null);
  const thumbRef = useRef<HTMLSpanElement>(null);
  const buttonRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const optionsRef = useRef(options);
  optionsRef.current = options;
  const disabledRef = useRef(disabled);
  disabledRef.current = disabled;

  const readyRef = useRef(false);
  const prevIndexRef = useRef(-1);
  const lastRectRef = useRef<ThumbRect | null>(null);
  const settleFrameRef = useRef<number | undefined>(undefined);
  // A new press starts a new gesture even when the browser reuses a pointer ID.
  const suppressedPointerRef = useRef<number | null>(null);
  const dragRef = useRef<DragSession | null>(null);
  const cleanupPointerRef = useRef<(() => void) | null>(null);

  const [dragVisual, setDragVisual] = useState<{
    previewIndex: number;
    cancelled: boolean;
  } | null>(null);

  const activeIndex = options.findIndex((o) => o.value === value);
  const activeIndexRef = useRef(activeIndex);
  activeIndexRef.current = activeIndex;

  const disabledFlags = options.map((o) => disabled || !!o.disabled);
  const focusableIndex =
    activeIndex >= 0 && !disabledFlags[activeIndex]
      ? activeIndex
      : findEdgeEnabledIndex(disabledFlags, "first");

  const layoutSignature = options
    .map(
      (o) =>
        `${String(o.value)}\u001f${o.label}\u001f${o.loading ? 1 : 0}\u001f${o.disabled ? 1 : 0}`,
    )
    .join("\u001e");

  const clearFrame = useCallback(() => {
    if (settleFrameRef.current !== undefined) {
      window.cancelAnimationFrame(settleFrameRef.current);
      settleFrameRef.current = undefined;
    }
  }, []);

  const measureSlots = useCallback((): SegmentSlot[] => {
    const track = trackRef.current;
    if (!track) return [];
    const trackRect = track.getBoundingClientRect();
    const originLeft = trackRect.left + track.clientLeft;
    const originTop = trackRect.top + track.clientTop;
    const currentOptions = optionsRef.current;
    const groupDisabled = disabledRef.current;
    return currentOptions.map((opt, i) => {
      const btn = buttonRefs.current[i];
      if (!btn) {
        return {
          left: 0,
          top: 0,
          width: 0,
          height: 0,
          disabled: groupDisabled || !!opt.disabled,
        };
      }
      const rect = btn.getBoundingClientRect();
      return {
        left: rect.left - originLeft,
        top: rect.top - originTop,
        width: rect.width,
        height: rect.height,
        disabled: groupDisabled || !!opt.disabled,
      };
    });
  }, []);

  const applyThumb = useCallback(
    (
      left: number,
      top: number,
      width: number,
      height: number,
      motion: "instant" | "glide" | "drag",
    ) => {
      const track = trackRef.current;
      const thumb = thumbRef.current;
      if (!track || !thumb) return;
      const resolvedMotion =
        motion === "glide" && prefersReducedMotion() ? "instant" : motion;
      track.dataset.motion = resolvedMotion;
      thumb.style.setProperty("--seg-x", `${left.toFixed(2)}px`);
      thumb.style.setProperty("--seg-y", `${top.toFixed(2)}px`);
      thumb.style.setProperty("--seg-w", `${width.toFixed(2)}px`);
      thumb.style.setProperty("--seg-h", `${height.toFixed(2)}px`);
    },
    [],
  );

  const syncThumb = useCallback(
    (animate: boolean, force = false) => {
      const track = trackRef.current;
      const thumb = thumbRef.current;
      if (!track || !thumb) return;
      const slots = measureSlots();
      const target = slots[activeIndexRef.current];
      if (!target || target.width <= 0 || target.height <= 0) {
        track.dataset.ready = "false";
        lastRectRef.current = null;
        return;
      }

      const nextRect: ThumbRect = {
        left: target.left,
        top: target.top,
        width: target.width,
        height: target.height,
      };

      if (
        !animate &&
        !force &&
        readyRef.current &&
        sameRect(lastRectRef.current, nextRect)
      ) {
        return;
      }

      clearFrame();
      const shouldAnimate =
        animate && readyRef.current && !prefersReducedMotion();
      applyThumb(
        target.left,
        target.top,
        target.width,
        target.height,
        shouldAnimate ? "glide" : "instant",
      );

      lastRectRef.current = nextRect;
      readyRef.current = true;
      track.dataset.ready = "true";
    },
    [applyThumb, clearFrame, measureSlots],
  );

  useLayoutEffect(() => {
    const selectionChanged =
      readyRef.current &&
      prevIndexRef.current !== -1 &&
      prevIndexRef.current !== activeIndex;
    prevIndexRef.current = activeIndex;
    if (dragRef.current?.dragging) return;
    syncThumb(selectionChanged, selectionChanged);
  }, [activeIndex, layoutSignature, syncThumb]);

  useEffect(() => {
    const track = trackRef.current;
    if (!track) return;
    const onResize = () => {
      if (dragRef.current?.dragging) return;
      syncThumb(false);
    };
    const observer = new ResizeObserver(onResize);
    observer.observe(track);
    for (const btn of buttonRefs.current) {
      if (btn) observer.observe(btn);
    }
    window.addEventListener("resize", onResize);
    let disposed = false;
    void document.fonts?.ready.then(() => {
      if (!disposed && !dragRef.current?.dragging) syncThumb(false);
    });
    return () => {
      disposed = true;
      observer.disconnect();
      window.removeEventListener("resize", onResize);
    };
  }, [options.length, syncThumb]);

  const detachPointerListeners = useCallback(() => {
    cleanupPointerRef.current?.();
    cleanupPointerRef.current = null;
  }, []);

  useEffect(() => {
    return () => {
      clearFrame();
      detachPointerListeners();
    };
  }, [clearFrame, detachPointerListeners]);

  const cancelDrag = useCallback(
    (animateBack = true) => {
      const session = dragRef.current;
      dragRef.current = null;
      detachPointerListeners();
      const track = trackRef.current;
      if (track) {
        if (session?.dragging && track.hasPointerCapture(session.pointerId)) {
          try {
            track.releasePointerCapture(session.pointerId);
          } catch {
            // Pointer may already be released by browser cancellation.
          }
        }
        delete track.dataset.dragging;
        delete track.dataset.cancelled;
      }
      setDragVisual(null);
      if (session?.dragging) {
        suppressedPointerRef.current = session.pointerId;
        syncThumb(animateBack, true);
      }
    },
    [detachPointerListeners, syncThumb],
  );

  useEffect(() => {
    if (disabled && dragRef.current) {
      cancelDrag(false);
    }
  }, [disabled, cancelDrag]);

  useEffect(() => {
    if (!dragVisual) return;
    const onKeyDown = (e: globalThis.KeyboardEvent) => {
      if (e.key === "Escape") {
        e.preventDefault();
        cancelDrag(true);
      }
    };
    const onBlur = () => cancelDrag(true);
    window.addEventListener("keydown", onKeyDown, true);
    window.addEventListener("blur", onBlur);
    return () => {
      window.removeEventListener("keydown", onKeyDown, true);
      window.removeEventListener("blur", onBlur);
    };
  }, [dragVisual, cancelDrag]);

  function commitIndex(nextIndex: number, focusButton = false) {
    const option = options[nextIndex];
    if (!option || disabled || option.disabled) return;
    if (focusButton) {
      buttonRefs.current[nextIndex]?.focus();
    }
    if (option.value !== value) {
      onChange(option.value);
    }
  }

  function handlePointerDown(e: PointerEvent<HTMLDivElement>) {
    if (disabled || e.button !== 0 || activeIndex < 0) return;
    const target = e.target as Element | null;
    if (target?.closest("button:disabled")) return;
    if (dragRef.current) cancelDrag(false);
    suppressedPointerRef.current = null;
    const pointerId = e.pointerId;
    dragRef.current = {
      pointerId,
      startX: e.clientX,
      startY: e.clientY,
      originIndex: activeIndex,
      dragging: false,
      previewIndex: activeIndex,
      cancelled: false,
    };
    // Clean up pre-threshold presses released outside the track (before capture).
    const onWindowEnd = (ev: globalThis.PointerEvent) => {
      if (dragRef.current?.pointerId === ev.pointerId) {
        cancelDrag(true);
      }
    };
    const onWindowBlur = () => {
      if (dragRef.current) cancelDrag(true);
    };
    window.addEventListener("pointerup", onWindowEnd);
    window.addEventListener("pointercancel", onWindowEnd);
    window.addEventListener("blur", onWindowBlur);
    cleanupPointerRef.current = () => {
      window.removeEventListener("pointerup", onWindowEnd);
      window.removeEventListener("pointercancel", onWindowEnd);
      window.removeEventListener("blur", onWindowBlur);
    };
  }

  function handlePointerMove(e: PointerEvent<HTMLDivElement>) {
    const session = dragRef.current;
    const track = trackRef.current;
    if (!session || session.pointerId !== e.pointerId || !track) return;

    // Guard against stale mouse sessions if release occurred outside the window.
    if (e.pointerType === "mouse" && (e.buttons & 1) === 0) {
      cancelDrag(true);
      return;
    }

    if (!session.dragging) {
      if (
        !shouldStartDrag(e.clientX - session.startX, e.clientY - session.startY)
      ) {
        return;
      }
      session.dragging = true;
      clearFrame();
      try {
        track.setPointerCapture(e.pointerId);
      } catch {
        // Synthetic pointer events in tests may not carry an active pointer id.
      }
      track.dataset.dragging = "true";
    }

    const rect = track.getBoundingClientRect();
    const localX = e.clientX - (rect.left + track.clientLeft);
    const slots = measureSlots();
    const fallbackIndex =
      activeIndexRef.current >= 0
        ? activeIndexRef.current
        : session.originIndex;
    const cancelled = isDragCancelled(e.clientY, rect.top, rect.height);
    const previewIndex = cancelled
      ? fallbackIndex
      : hitTestEnabledSlot(slots, localX, fallbackIndex);

    session.cancelled = cancelled;
    session.previewIndex = previewIndex;
    if (cancelled) track.dataset.cancelled = "true";
    else delete track.dataset.cancelled;

    const geom = computeDragThumb(
      slots,
      previewIndex,
      localX,
      cancelled,
      fallbackIndex,
    );
    applyThumb(
      geom.left,
      geom.top,
      geom.width,
      geom.height,
      cancelled ? "glide" : "drag",
    );

    setDragVisual((prev) =>
      prev && prev.previewIndex === previewIndex && prev.cancelled === cancelled
        ? prev
        : { previewIndex, cancelled },
    );
  }

  function handlePointerUp(e: PointerEvent<HTMLDivElement>) {
    const session = dragRef.current;
    const track = trackRef.current;
    if (!session || session.pointerId !== e.pointerId) return;
    dragRef.current = null;
    detachPointerListeners();

    if (track) {
      if (session.dragging && track.hasPointerCapture(e.pointerId)) {
        try {
          track.releasePointerCapture(e.pointerId);
        } catch {
          // Ignore if already released.
        }
      }
      delete track.dataset.dragging;
      delete track.dataset.cancelled;
    }

    if (!session.dragging) {
      return;
    }

    suppressedPointerRef.current = session.pointerId;
    setDragVisual(null);
    if (!session.cancelled) commitIndex(session.previewIndex);

    // Keyboard selection may have changed while layout sync was suspended.
    // A controlled update can settle in the layout effect and cancel this frame.
    settleFrameRef.current = window.requestAnimationFrame(() => {
      settleFrameRef.current = undefined;
      if (!dragRef.current?.dragging) syncThumb(true, true);
    });
  }

  function handlePointerCancel(e: PointerEvent<HTMLDivElement>) {
    const session = dragRef.current;
    if (!session || session.pointerId !== e.pointerId) return;
    cancelDrag(true);
  }

  function handleLostPointerCapture(e: PointerEvent<HTMLDivElement>) {
    const session = dragRef.current;
    if (!session || !session.dragging || session.pointerId !== e.pointerId) {
      return;
    }
    cancelDrag(true);
  }

  function handleKeyDown(e: KeyboardEvent<HTMLButtonElement>, index: number) {
    if (disabled) return;
    if (e.key === "Escape" && dragRef.current?.dragging) {
      e.preventDefault();
      cancelDrag(true);
      return;
    }
    let nextIndex = -1;
    if (e.key === "ArrowRight" || e.key === "ArrowDown") {
      nextIndex = findNextEnabledIndex(disabledFlags, index, 1);
    } else if (e.key === "ArrowLeft" || e.key === "ArrowUp") {
      nextIndex = findNextEnabledIndex(disabledFlags, index, -1);
    } else if (e.key === "Home") {
      nextIndex = findEdgeEnabledIndex(disabledFlags, "first");
    } else if (e.key === "End") {
      nextIndex = findEdgeEnabledIndex(disabledFlags, "last");
    }
    if (nextIndex !== -1) {
      e.preventDefault();
      commitIndex(nextIndex, true);
    }
  }

  const visualIndex =
    dragVisual && !dragVisual.cancelled ? dragVisual.previewIndex : activeIndex;

  return (
    <div
      ref={trackRef}
      className={[
        "segment",
        equalWidth ? "segment-equal" : "",
        size === "compact" ? "segment-compact" : "",
        className,
      ]
        .filter(Boolean)
        .join(" ")}
      role="group"
      aria-label={ariaLabel}
      aria-busy={busy || undefined}
      data-ready="false"
      data-motion="instant"
      data-disabled={disabled || undefined}
      onPointerDown={handlePointerDown}
      onPointerMove={handlePointerMove}
      onPointerUp={handlePointerUp}
      onPointerCancel={handlePointerCancel}
      onLostPointerCapture={handleLostPointerCapture}
    >
      <span ref={thumbRef} className="segment-thumb" aria-hidden="true" />
      {options.map((opt, i) => {
        const selected = opt.value === value;
        const optDisabled = disabled || !!opt.disabled;
        const previewed =
          dragVisual !== null &&
          !dragVisual.cancelled &&
          dragVisual.previewIndex === i;
        return (
          <button
            key={String(opt.value)}
            ref={(el) => {
              buttonRefs.current[i] = el;
            }}
            type="button"
            className="segment-option"
            disabled={optDisabled}
            tabIndex={optDisabled ? -1 : i === focusableIndex ? 0 : -1}
            aria-pressed={selected}
            aria-busy={opt.pending || undefined}
            data-pending={opt.pending || undefined}
            data-loading={opt.loading || undefined}
            data-active={i === visualIndex || undefined}
            data-preview={previewed || undefined}
            onKeyDown={(e) => handleKeyDown(e, i)}
            onClick={(e) => {
              // Keyboard and assistive clicks have detail 0. Keep the guard for
              // a late pointer click even if a key was pressed after capture loss.
              const pointer = suppressedPointerRef.current;
              if (
                pointer !== null &&
                e.detail > 0 &&
                (!("pointerId" in e.nativeEvent) ||
                  e.nativeEvent.pointerId === pointer)
              ) {
                suppressedPointerRef.current = null;
                return;
              }
              commitIndex(i, false);
            }}
          >
            {opt.loading && <Spinner size={12} />}
            <span className="segment-label">{opt.label}</span>
          </button>
        );
      })}
    </div>
  );
}
