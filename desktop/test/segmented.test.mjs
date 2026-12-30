import { test } from "node:test";
import assert from "node:assert/strict";
import {
  DRAG_CANCEL_Y_PX,
  DRAG_THRESHOLD_PX,
  computeDragThumb,
  findEdgeEnabledIndex,
  findNextEnabledIndex,
  hitTestEnabledSlot,
  isDragCancelled,
  shouldStartDrag,
} from "../src/segmented-core.ts";

test("keyboard index navigation wraps cleanly and skips disabled options", () => {
  const allEnabled = [false, false, false];
  assert.equal(findNextEnabledIndex(allEnabled, 0, 1), 1);
  assert.equal(findNextEnabledIndex(allEnabled, 2, 1), 0);
  assert.equal(findNextEnabledIndex(allEnabled, 0, -1), 2);
  assert.equal(findEdgeEnabledIndex(allEnabled, "first"), 0);
  assert.equal(findEdgeEnabledIndex(allEnabled, "last"), 2);

  const firstDisabled = [true, false, false];
  assert.equal(findNextEnabledIndex(firstDisabled, 2, 1), 1);
  assert.equal(findNextEnabledIndex(firstDisabled, 1, -1), 2);
  assert.equal(findEdgeEnabledIndex(firstDisabled, "first"), 1);
  assert.equal(findEdgeEnabledIndex(firstDisabled, "last"), 2);

  const singleEnabled = [true, false];
  assert.equal(findNextEnabledIndex(singleEnabled, 1, 1), 1);
  assert.equal(findNextEnabledIndex(singleEnabled, 1, -1), 1);

  assert.equal(findNextEnabledIndex([true, true], 0, 1), -1);
  assert.equal(findEdgeEnabledIndex([true, true], "first"), -1);
  assert.equal(findEdgeEnabledIndex([true, true], "last"), -1);
});

test("drag initiation ignores micro-jitter and vertical scroll gestures", () => {
  assert.equal(shouldStartDrag(DRAG_THRESHOLD_PX - 1, 0), false);
  assert.equal(shouldStartDrag(DRAG_THRESHOLD_PX, 0), true);
  assert.equal(shouldStartDrag(-DRAG_THRESHOLD_PX, 2), true);
  assert.equal(shouldStartDrag(DRAG_THRESHOLD_PX, 20), false);
  assert.equal(shouldStartDrag(14, 14), true);
});

test("vertical escape cancels pointer drag cleanly", () => {
  assert.equal(isDragCancelled(116, 100, 32), false);
  assert.equal(isDragCancelled(100 - DRAG_CANCEL_Y_PX, 100, 32), false);
  assert.equal(isDragCancelled(100 - DRAG_CANCEL_Y_PX - 1, 100, 32), true);
  assert.equal(isDragCancelled(132 + DRAG_CANCEL_Y_PX + 1, 100, 32), true);
});

test("slot hit-testing selects containing enabled slot and skips disabled ones", () => {
  const slots = [
    { left: 3, top: 3, width: 80, height: 28, disabled: true },
    { left: 85, top: 3, width: 90, height: 28, disabled: false },
    { left: 177, top: 3, width: 70, height: 28, disabled: false },
  ];
  assert.equal(hitTestEnabledSlot(slots, 20, 1), 1);
  assert.equal(hitTestEnabledSlot(slots, 120, 1), 1);
  assert.equal(hitTestEnabledSlot(slots, 205, 1), 2);
  assert.equal(hitTestEnabledSlot(slots, 400, 1), 2);
  assert.equal(hitTestEnabledSlot(slots, -40, 2), 1);
});

test("drag thumb geometry clamps to enabled bounds and snaps back when cancelled", () => {
  const slots = [
    { left: 3, top: 3, width: 72, height: 28, disabled: false },
    { left: 77, top: 3, width: 88, height: 28, disabled: false },
    { left: 167, top: 3, width: 64, height: 28, disabled: false },
  ];
  const dragged = computeDragThumb(slots, 2, 220, false, 0);
  assert.equal(dragged.width, 64);
  assert.ok(dragged.left >= 3 && dragged.left + dragged.width <= 231);

  const clampedLeft = computeDragThumb(slots, 0, -50, false, 1);
  assert.equal(clampedLeft.left, 3);

  const cancelled = computeDragThumb(slots, 2, 220, true, 0);
  assert.deepEqual(cancelled, {
    left: 3,
    top: 3,
    width: 72,
    height: 28,
  });
});
