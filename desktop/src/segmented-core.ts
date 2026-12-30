export type SegmentSlot = {
  left: number;
  top: number;
  width: number;
  height: number;
  disabled: boolean;
};

export const DRAG_THRESHOLD_PX = 6;
export const DRAG_CANCEL_Y_PX = 56;

export function clamp(value: number, min: number, max: number): number {
  if (max < min) return min;
  return Math.min(max, Math.max(min, value));
}

export function findNextEnabledIndex(
  disabledFlags: readonly boolean[],
  currentIndex: number,
  direction: -1 | 1,
): number {
  const len = disabledFlags.length;
  if (len === 0) return -1;
  const start = currentIndex >= 0 && currentIndex < len ? currentIndex : 0;
  for (let step = 1; step <= len; step++) {
    const idx = (start + direction * step + len) % len;
    if (!disabledFlags[idx]) return idx;
  }
  return -1;
}

export function findEdgeEnabledIndex(
  disabledFlags: readonly boolean[],
  edge: "first" | "last",
): number {
  if (edge === "first") {
    for (let i = 0; i < disabledFlags.length; i++) {
      if (!disabledFlags[i]) return i;
    }
    return -1;
  }
  for (let i = disabledFlags.length - 1; i >= 0; i--) {
    if (!disabledFlags[i]) return i;
  }
  return -1;
}

export function shouldStartDrag(dx: number, dy: number): boolean {
  const absX = Math.abs(dx);
  const absY = Math.abs(dy);
  return absX >= DRAG_THRESHOLD_PX && absX >= absY * 0.75;
}

export function isDragCancelled(
  pointerY: number,
  trackTop: number,
  trackHeight: number,
): boolean {
  const centerY = trackTop + trackHeight / 2;
  return Math.abs(pointerY - centerY) > trackHeight / 2 + DRAG_CANCEL_Y_PX;
}

export function hitTestEnabledSlot(
  slots: readonly SegmentSlot[],
  localX: number,
  fallbackIndex: number,
): number {
  let bestIndex = -1;
  let bestDist = Infinity;

  for (let i = 0; i < slots.length; i++) {
    const slot = slots[i];
    if (slot.disabled || slot.width <= 0) continue;
    if (localX >= slot.left && localX <= slot.left + slot.width) {
      return i;
    }
    const center = slot.left + slot.width / 2;
    const dist = Math.abs(localX - center);
    if (dist < bestDist) {
      bestDist = dist;
      bestIndex = i;
    }
  }

  if (bestIndex !== -1) return bestIndex;
  return fallbackIndex;
}

export function computeDragThumb(
  slots: readonly SegmentSlot[],
  targetIndex: number,
  localX: number,
  cancelled: boolean,
  originIndex: number,
): { left: number; top: number; width: number; height: number } {
  const origin = slots[originIndex];
  const target = slots[cancelled ? originIndex : targetIndex] ?? origin;
  if (!target) {
    return { left: 0, top: 0, width: 0, height: 0 };
  }
  if (cancelled) {
    return {
      left: target.left,
      top: target.top,
      width: target.width,
      height: target.height,
    };
  }
  const enabled = slots.filter((s) => !s.disabled && s.width > 0);
  const minLeft = enabled.length
    ? Math.min(...enabled.map((s) => s.left))
    : target.left;
  const maxRight = enabled.length
    ? Math.max(...enabled.map((s) => s.left + s.width))
    : target.left + target.width;
  const desired = localX - target.width / 2;
  const blended = target.left + (desired - target.left) * 0.35;
  const left = clamp(
    blended,
    minLeft,
    Math.max(minLeft, maxRight - target.width),
  );
  return {
    left,
    top: target.top,
    width: target.width,
    height: target.height,
  };
}
