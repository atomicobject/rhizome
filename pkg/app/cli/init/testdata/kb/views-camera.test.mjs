import assert from "node:assert/strict";
import test from "node:test";
import {
  DRAG_THRESHOLD,
  PAN_STEP,
  WHEEL_LINE_PX,
  WHEEL_PAGE_PX,
  ZOOM_STEP,
  animateCamera,
  easeOutCubic,
  isDrag,
  mapCameraKey,
  mapWheelAction,
  normalizeWheelDelta,
  wheelZoomFactor,
} from "../../templates/starters/kb/module/views/knowledge/lib/camera.ts";

test("wheel normalisation converts line and page deltas to pixels and scales pinch faster than scroll", () => {
  assert.equal(normalizeWheelDelta({ deltaY: 120, deltaMode: 0 }), 120);
  assert.equal(normalizeWheelDelta({ deltaY: -40 }), -40);
  assert.equal(normalizeWheelDelta({ deltaY: 3, deltaMode: 1 }), 3 * WHEEL_LINE_PX);
  assert.equal(normalizeWheelDelta({ deltaY: -1, deltaMode: 2 }), -WHEEL_PAGE_PX);
  assert.equal(normalizeWheelDelta({ deltaY: Number.NaN }), 0);

  assert.equal(wheelZoomFactor({ deltaY: 0 }), 1);
  assert.equal(wheelZoomFactor({ deltaY: 0, ctrlKey: true }), 1);

  const scrollIn = wheelZoomFactor({ deltaY: -100, deltaMode: 0, ctrlKey: false });
  const scrollOut = wheelZoomFactor({ deltaY: 100, deltaMode: 0, ctrlKey: false });
  assert.ok(scrollIn > 1, "scrolling up zooms in");
  assert.ok(scrollOut < 1 && scrollOut > 0, "scrolling down zooms out");
  assert.ok(Math.abs(scrollIn * scrollOut - 1) < 1e-12, "equal opposite deltas invert");

  // Line mode produces the same factor as the equivalent pixel delta.
  assert.equal(
    wheelZoomFactor({ deltaY: -3, deltaMode: 1, ctrlKey: false }),
    wheelZoomFactor({ deltaY: -3 * WHEEL_LINE_PX, deltaMode: 0, ctrlKey: false }),
  );

  // Pinch (ctrlKey) zooms faster than plain scroll for the same delta in both directions.
  const pinchIn = wheelZoomFactor({ deltaY: -30, deltaMode: 0, ctrlKey: true });
  const plainIn = wheelZoomFactor({ deltaY: -30, deltaMode: 0, ctrlKey: false });
  assert.ok(pinchIn > plainIn, `pinch ${pinchIn} should exceed plain scroll ${plainIn}`);

  const pinchOut = wheelZoomFactor({ deltaY: 30, deltaMode: 0, ctrlKey: true });
  const plainOut = wheelZoomFactor({ deltaY: 30, deltaMode: 0, ctrlKey: false });
  assert.ok(pinchOut < plainOut, `pinch out ${pinchOut} should shrink faster than ${plainOut}`);

  // Extreme deltas stay clamped to sensible bounds.
  const huge = wheelZoomFactor({ deltaY: -1e6, ctrlKey: true });
  assert.ok(Number.isFinite(huge) && huge <= Math.exp(1.5) + 1e-12);
});

test("trackpad-friendly wheel mapping: scroll pans, pinch/Shift+scroll/Cmd+scroll zooms", () => {
  // Plain two-finger scroll pans opposite to wheel delta (content follows fingers).
  assert.deepEqual(mapWheelAction({ deltaX: 24, deltaY: -36, deltaMode: 0 }), {
    type: "pan",
    dx: -24,
    dy: 36,
  });
  assert.deepEqual(mapWheelAction({ deltaX: 0, deltaY: 3, deltaMode: 1 }), {
    type: "pan",
    dx: 0,
    dy: -3 * WHEEL_LINE_PX,
  });
  assert.equal(mapWheelAction({ deltaX: 0, deltaY: 0 }), null);

  // Pinch (ctrlKey) zooms.
  const pinch = mapWheelAction({ deltaX: 0, deltaY: -20, ctrlKey: true });
  assert.equal(pinch?.type, "zoom");
  assert.ok(pinch.factor > 1);

  // Shift+scroll zooms (both standard deltaY and macOS-swapped deltaX).
  const shiftY = mapWheelAction({ deltaX: 0, deltaY: -80, shiftKey: true });
  assert.equal(shiftY?.type, "zoom");
  assert.ok(shiftY.factor > 1);

  const shiftMacX = mapWheelAction({ deltaX: -80, deltaY: 0, shiftKey: true });
  assert.equal(shiftMacX?.type, "zoom");
  assert.equal(
    shiftMacX.factor,
    shiftY.factor,
    "macOS Shift+vertical scroll (deltaX) zooms equally",
  );

  const shiftOut = mapWheelAction({ deltaX: 80, deltaY: 0, shiftKey: true });
  assert.equal(shiftOut?.type, "zoom");
  assert.ok(shiftOut.factor < 1 && shiftOut.factor > 0);

  // Cmd+scroll (metaKey) also zooms.
  const cmdZoom = mapWheelAction({ deltaX: 0, deltaY: -60, metaKey: true });
  assert.equal(cmdZoom?.type, "zoom");
  assert.ok(cmdZoom.factor > 1);

  // Zero delta with modifier returns null.
  assert.equal(mapWheelAction({ deltaX: 0, deltaY: 0, shiftKey: true }), null);
});

test("presses under 4 px are clicks and 4 px or more start a drag", () => {
  assert.equal(DRAG_THRESHOLD, 4);
  assert.equal(isDrag(0, 0), false);
  assert.equal(isDrag(3.9, 0), false);
  assert.equal(isDrag(0, -3.99), false);
  assert.equal(isDrag(2, 3), false, "hypot(2, 3) ≈ 3.61 < 4");

  assert.equal(isDrag(4, 0), true);
  assert.equal(isDrag(0, -4), true);
  assert.equal(isDrag(3, 3), true, "hypot(3, 3) ≈ 4.24 >= 4");
  assert.equal(isDrag(-2.9, 2.9), true);
});

test("canvas keys map to zoom, pan, fit and stepOut while ignoring modified shortcuts", () => {
  assert.deepEqual(mapCameraKey({ key: "+" }), { type: "zoom", factor: ZOOM_STEP });
  assert.deepEqual(mapCameraKey({ key: "=" }), { type: "zoom", factor: ZOOM_STEP });
  assert.deepEqual(mapCameraKey({ key: "-" }), { type: "zoom", factor: 1 / ZOOM_STEP });
  assert.deepEqual(mapCameraKey({ key: "0" }), { type: "fit" });
  assert.deepEqual(mapCameraKey({ key: "Escape" }), { type: "stepOut" });

  assert.deepEqual(mapCameraKey({ key: "ArrowLeft" }), { type: "pan", dx: PAN_STEP, dy: 0 });
  assert.deepEqual(mapCameraKey({ key: "ArrowRight" }), { type: "pan", dx: -PAN_STEP, dy: 0 });
  assert.deepEqual(mapCameraKey({ key: "ArrowUp" }), { type: "pan", dx: 0, dy: PAN_STEP });
  assert.deepEqual(mapCameraKey({ key: "ArrowDown" }), { type: "pan", dx: 0, dy: -PAN_STEP });

  // Browser zoom/navigation shortcuts with modifiers are never intercepted.
  assert.equal(mapCameraKey({ key: "+", ctrlKey: true }), null);
  assert.equal(mapCameraKey({ key: "0", metaKey: true }), null);
  assert.equal(mapCameraKey({ key: "ArrowLeft", altKey: true }), null);

  // Unrelated keys return null.
  assert.equal(mapCameraKey({ key: "a" }), null);
  assert.equal(mapCameraKey({ key: "Enter" }), null);
  assert.equal(mapCameraKey({ key: " " }), null);
});

test("camera easing starts at 0, ends at 1, and settles immediately without rAF", () => {
  assert.equal(easeOutCubic(0), 0);
  assert.equal(easeOutCubic(1), 1);
  assert.ok(easeOutCubic(0.5) > 0.5 && easeOutCubic(0.5) < 1);
  assert.equal(easeOutCubic(-1), 0);
  assert.equal(easeOutCubic(2), 1);

  const frames = [];
  let done = false;
  animateCamera(
    (v) => frames.push(v),
    () => {
      done = true;
    },
  );
  assert.deepEqual(frames, [1]);
  assert.equal(done, true);
});
