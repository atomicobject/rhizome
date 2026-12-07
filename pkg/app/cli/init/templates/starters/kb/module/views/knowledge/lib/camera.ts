// Shared canvas camera controller for KB spatial views (Atlas, Boards, Strata, Structure).
// Framework-free so Node tests import it directly; each view keeps its own transform model and
// only receives normalised zoom, pan, fit, stepOut and click intents.

/** Pointer movement below this distance (px) counts as a click rather than a pan drag. */
export const DRAG_THRESHOLD = 4;

/** Wheel deltaMode conversions to CSS pixels. */
export const WHEEL_LINE_PX = 16;

export const WHEEL_PAGE_PX = 400;

/** Zoom sensitivity per pixel of wheel delta; pinch (ctrlKey) zooms faster than plain scroll. */
export const WHEEL_SCROLL_RATE = 0.0022;

export const WHEEL_PINCH_RATE = 0.01;

/** Discrete zoom factor for + / = / − keys and zoom-control buttons. */
export const ZOOM_STEP = 1.4;

/** Discrete pan distance (px) for arrow keys. */
export const PAN_STEP = 80;

/** Shared animation duration (ms) for camera zooms, pans, fits and crumb flights. */
export const ANIM_DURATION = 250;

export type CameraSource = "pointer" | "wheel" | "key";

export type CameraHandlers = {
  zoomAt: (x: number, y: number, factor: number, source?: CameraSource) => void;
  panBy: (dx: number, dy: number, source?: CameraSource) => void;
  fit: () => void;
  /** Return false when nothing was cleared or stepped out so Escape can bubble. */
  stepOut?: () => boolean | void;
  click?: (event: MouseEvent) => void;
};

export type WheelInput = {
  deltaX?: number;
  deltaY: number;
  deltaMode?: number;
  ctrlKey?: boolean;
  metaKey?: boolean;
  shiftKey?: boolean;
};

export type WheelAction =
  | { type: "pan"; dx: number; dy: number }
  | { type: "zoom"; factor: number };

export type KeyInput = {
  key: string;
  ctrlKey?: boolean;
  metaKey?: boolean;
  altKey?: boolean;
};

export type CameraKeyAction =
  | { type: "zoom"; factor: number }
  | { type: "pan"; dx: number; dy: number }
  | { type: "fit" }
  | { type: "stepOut" };

function normalizeAxisDelta(value: number | undefined, deltaMode?: number): number {
  if (value === undefined || !Number.isFinite(value)) return 0;

  if (deltaMode === 1) return value * WHEEL_LINE_PX;

  if (deltaMode === 2) return value * WHEEL_PAGE_PX;

  return value;
}

/** Convert a wheel event's deltaY into CSS pixels, normalising line and page delta modes. */
export function normalizeWheelDelta(event: Pick<WheelInput, "deltaY" | "deltaMode">): number {
  return normalizeAxisDelta(event.deltaY, event.deltaMode);
}

/** Zoom factor (> 1 zooms in, < 1 zooms out) for a pinch or modified wheel event. */
export function wheelZoomFactor(event: WheelInput): number {
  const dy = normalizeAxisDelta(event.deltaY, event.deltaMode);
  const dx = normalizeAxisDelta(event.deltaX, event.deltaMode);
  // macOS converts Shift+vertical scroll into deltaX with deltaY === 0; pick the dominant axis.
  const delta = event.shiftKey && !event.ctrlKey && Math.abs(dx) > Math.abs(dy) ? dx : dy;

  if (delta === 0) return 1;
  const rate = event.ctrlKey ? WHEEL_PINCH_RATE : WHEEL_SCROLL_RATE;
  const exponent = Math.max(-1.5, Math.min(1.5, -delta * rate));

  return Math.exp(exponent);
}

/**
 * Map a wheel or trackpad gesture to a camera intent:
 * - Pinch (`ctrlKey`), Cmd+scroll (`metaKey`), or Shift+scroll (`shiftKey`) zooms.
 * - Plain scroll pans (negating deltas so content tracks natural two-finger scroll).
 */
export function mapWheelAction(event: WheelInput): WheelAction | null {
  if (event.ctrlKey || event.metaKey || event.shiftKey) {
    const factor = wheelZoomFactor(event);

    return factor === 1 ? null : { type: "zoom", factor };
  }

  const dx = normalizeAxisDelta(event.deltaX, event.deltaMode);
  const dy = normalizeAxisDelta(event.deltaY, event.deltaMode);

  if (dx === 0 && dy === 0) return null;

  return { type: "pan", dx: dx === 0 ? 0 : -dx, dy: dy === 0 ? 0 : -dy };
}

/** True once pointer travel reaches the drag threshold; anything strictly under is a click. */
export function isDrag(dx: number, dy: number, threshold = DRAG_THRESHOLD): boolean {
  return Math.hypot(dx, dy) >= threshold;
}

/** Map a canvas key press to a camera intent, ignoring modified shortcuts. */
export function mapCameraKey(event: KeyInput): CameraKeyAction | null {
  if (event.ctrlKey || event.metaKey || event.altKey) return null;

  switch (event.key) {
    case "+":
    case "=":
      return { type: "zoom", factor: ZOOM_STEP };
    case "-":
      return { type: "zoom", factor: 1 / ZOOM_STEP };
    case "0":
      return { type: "fit" };
    case "ArrowLeft":
      return { type: "pan", dx: PAN_STEP, dy: 0 };
    case "ArrowRight":
      return { type: "pan", dx: -PAN_STEP, dy: 0 };
    case "ArrowUp":
      return { type: "pan", dx: 0, dy: PAN_STEP };
    case "ArrowDown":
      return { type: "pan", dx: 0, dy: -PAN_STEP };
    case "Escape":
      return { type: "stepOut" };
    default:
      return null;
  }
}

/** Shared ease-out cubic curve matching the kit's motion feel. */
export function easeOutCubic(t: number): number {
  const u = Math.max(0, Math.min(1, t));

  return 1 - (1 - u) ** 3;
}

/** Whether the user prefers reduced motion; safe outside a browser. */
export function prefersReducedMotion(): boolean {
  return (
    typeof window !== "undefined" &&
    !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches
  );
}

/**
 * Animate a camera transition with the shared duration and easing. Under prefers-reduced-motion
 * (or outside a browser), settles immediately with `eased = 1`. Returns a cancel function.
 */
export function animateCamera(
  onFrame: (eased: number) => void,
  onDone?: () => void,
  duration = ANIM_DURATION,
): () => void {
  if (prefersReducedMotion() || duration <= 0 || typeof requestAnimationFrame === "undefined") {
    onFrame(1);
    onDone?.();

    return () => {};
  }

  let raf = 0;
  let stopped = false;
  const start = performance.now();

  const tick = (now: number) => {
    if (stopped) return;
    const t = Math.min(1, (now - start) / duration);
    onFrame(t < 1 ? easeOutCubic(t) : 1);

    if (t < 1) raf = requestAnimationFrame(tick);
    else {
      raf = 0;
      onDone?.();
    }
  };

  raf = requestAnimationFrame(tick);

  return () => {
    stopped = true;

    if (raf) cancelAnimationFrame(raf);
    raf = 0;
  };
}

function isEditable(target: EventTarget | null): boolean {
  return (
    target instanceof Element && !!target.closest("input, textarea, select, [contenteditable]")
  );
}

/**
 * Elements marked `data-camera-ignore` opt out of camera gestures:
 * - `data-camera-ignore="pointer"` ignores pointer drags and canvas click (for floating chrome
 *   and minimaps, while wheel over them still zooms instead of scrolling the page);
 * - `data-camera-ignore` (any other value) ignores pointer, wheel and pan/zoom keys (for
 *   scrollable detail panels).
 */
function ignoreMode(target: EventTarget | null): "all" | "pointer" | null {
  if (!(target instanceof Element)) return null;
  const host = target.closest("[data-camera-ignore]");

  if (!host) return null;

  return host.getAttribute("data-camera-ignore") === "pointer" ? "pointer" : "all";
}

type Pt = { x: number; y: number };
type GestureEvt = Event & { scale?: number; clientX?: number; clientY?: number };

export function attachCamera(el: HTMLElement, handlers: CameraHandlers): () => void {
  const pointers = new Map<number, Pt>();
  let origin: Pt | null = null,
    lastMid: Pt | null = null,
    lastDist = 0,
    dragging = false,
    capturedId: number | null = null,
    suppressClick = false,
    suppressTimer = 0,
    gestureScale: number | null = null;

  const setDragging = (on: boolean) => {
    dragging = on;

    if (on) el.setAttribute("data-dragging", "");
    else el.removeAttribute("data-dragging");
  };

  const clearSuppress = () => {
    suppressClick = false;

    if (suppressTimer) {
      window.clearTimeout(suppressTimer);
      suppressTimer = 0;
    }
  };

  const armSuppress = () => {
    suppressClick = true;

    if (suppressTimer) window.clearTimeout(suppressTimer);
    suppressTimer = window.setTimeout(() => {
      suppressClick = false;
      suppressTimer = 0;
    }, 400);
  };

  const onWheel = (e: WheelEvent) => {
    if (ignoreMode(e.target) === "all") return;
    e.preventDefault();
    if (gestureScale !== null && e.ctrlKey) return;
    const action = mapWheelAction(e);
    if (!action) return;

    if (action.type === "pan") {
      handlers.panBy(action.dx, action.dy, e.deltaMode === 0 ? "pointer" : "wheel");
      return;
    }

    const r = el.getBoundingClientRect();
    const source: CameraSource = e.ctrlKey && e.deltaMode === 0 ? "pointer" : "wheel";
    handlers.zoomAt(e.clientX - r.left, e.clientY - r.top, action.factor, source);
  };

  const onWindowWheel = (e: WheelEvent) => {
    if (e.ctrlKey && ignoreMode(e.target) !== "all") e.preventDefault();
  };

  const onWindowGesture = (e: Event) => {
    if (ignoreMode(e.target) !== "all") e.preventDefault();
  };

  const onGestureStart = (e: GestureEvt) => {
    if (ignoreMode(e.target) === "all") return;
    e.preventDefault();
    gestureScale = Number.isFinite(e.scale) && (e.scale ?? 0) > 0 ? e.scale! : 1;
  };

  const onGestureChange = (e: GestureEvt) => {
    if (ignoreMode(e.target) === "all") return;
    e.preventDefault();
    if (!Number.isFinite(e.scale) || (e.scale ?? 0) <= 0) return;
    const prev = gestureScale ?? 1;
    gestureScale = e.scale!;
    const factor = e.scale! / prev;
    if (factor === 1 || !Number.isFinite(factor)) return;
    const r = el.getBoundingClientRect();
    const x = Number.isFinite(e.clientX) ? e.clientX! - r.left : r.width / 2;
    const y = Number.isFinite(e.clientY) ? e.clientY! - r.top : r.height / 2;
    handlers.zoomAt(x, y, factor, "pointer");
  };

  const onGestureEnd = () => {
    gestureScale = null;
  };

  const onPointerDown = (e: PointerEvent) => {
    clearSuppress();

    if (e.button !== 0 || ignoreMode(e.target) !== null) return;
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });

    if (pointers.size === 1) {
      origin = { x: e.clientX, y: e.clientY };
      lastMid = { x: e.clientX, y: e.clientY };
      lastDist = 0;
      setDragging(false);
    } else if (pointers.size >= 2) {
      const [a, b] = [...pointers.values()];
      origin = null;
      lastMid = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
      lastDist = Math.hypot(a.x - b.x, a.y - b.y);
      setDragging(true);
    }
  };

  const onPointerMove = (e: PointerEvent) => {
    if (!pointers.has(e.pointerId)) return;
    pointers.set(e.pointerId, { x: e.clientX, y: e.clientY });

    if (pointers.size >= 2) {
      const [a, b] = [...pointers.values()];
      const mid = { x: (a.x + b.x) / 2, y: (a.y + b.y) / 2 };
      const dist = Math.hypot(a.x - b.x, a.y - b.y);

      if (lastMid) {
        const dx = mid.x - lastMid.x;
        const dy = mid.y - lastMid.y;

        if (dx || dy) handlers.panBy(dx, dy, "pointer");
      }

      if (lastDist > 0 && dist > 0) {
        const factor = dist / lastDist;

        if (factor !== 1) {
          const r = el.getBoundingClientRect();
          handlers.zoomAt(mid.x - r.left, mid.y - r.top, factor, "pointer");
        }
      }

      lastMid = mid;
      lastDist = dist;

      return;
    }

    if (!origin || !lastMid) return;

    if (!dragging) {
      const totalX = e.clientX - origin.x;
      const totalY = e.clientY - origin.y;

      if (!isDrag(totalX, totalY)) return;
      setDragging(true);

      try {
        el.setPointerCapture(e.pointerId);
        capturedId = e.pointerId;
      } catch {
        // Synthetic events without an active pointer cannot be captured.
      }

      handlers.panBy(totalX, totalY, "pointer");
      lastMid = { x: e.clientX, y: e.clientY };

      return;
    }

    const dx = e.clientX - lastMid.x;
    const dy = e.clientY - lastMid.y;
    lastMid = { x: e.clientX, y: e.clientY };

    if (dx || dy) handlers.panBy(dx, dy, "pointer");
  };

  const finishPointer = (e: PointerEvent, cancelled: boolean) => {
    if (!pointers.has(e.pointerId)) return;
    pointers.delete(e.pointerId);

    if (capturedId === e.pointerId) {
      try {
        if (el.hasPointerCapture?.(e.pointerId)) el.releasePointerCapture(e.pointerId);
      } catch {
        // Ignore if capture was already released.
      }

      capturedId = null;
    }

    if (pointers.size === 0) {
      if (dragging && !cancelled) armSuppress();
      setDragging(false);
      origin = null;
      lastMid = null;
      lastDist = 0;
    } else if (pointers.size === 1) {
      const [only] = pointers.values();
      origin = { ...only };
      lastMid = { ...only };
      lastDist = 0;
    }
  };

  const onPointerUp = (e: PointerEvent) => finishPointer(e, false);
  const onPointerCancel = (e: PointerEvent) => finishPointer(e, true);

  const onClickCapture = (e: MouseEvent) => {
    if (!suppressClick) return;
    clearSuppress();
    e.stopPropagation();
    e.preventDefault();
  };

  const onClick = (e: MouseEvent) => {
    if (e.defaultPrevented || ignoreMode(e.target) !== null) return;
    handlers.click?.(e);
  };

  const onDragStart = (e: DragEvent) => {
    if (ignoreMode(e.target) === null) e.preventDefault();
  };

  const onKeyDown = (e: KeyboardEvent) => {
    if (isEditable(e.target)) return;
    const action = mapCameraKey(e);

    if (!action) return;

    if (action.type === "stepOut") {
      if (!handlers.stepOut) return;

      if (handlers.stepOut() !== false) e.preventDefault();

      return;
    }

    if (ignoreMode(e.target) === "all") return;

    if (
      e.target instanceof Element &&
      e.target.closest('[role="tab"], [role="radio"], [role="slider"], [role="listbox"]')
    )
      return;

    if (action.type === "zoom") {
      const r = el.getBoundingClientRect();
      handlers.zoomAt(r.width / 2, r.height / 2, action.factor, "key");
    } else if (action.type === "pan") {
      handlers.panBy(action.dx, action.dy, "key");
    } else if (action.type === "fit") {
      handlers.fit();
    }

    e.preventDefault();
  };

  el.addEventListener("wheel", onWheel, { capture: true, passive: false });
  el.addEventListener("gesturestart", onGestureStart, { passive: false });
  el.addEventListener("gesturechange", onGestureChange, { passive: false });
  el.addEventListener("gestureend", onGestureEnd);
  window.addEventListener("wheel", onWindowWheel, { capture: true, passive: false });
  window.addEventListener("gesturestart", onWindowGesture, { passive: false });
  window.addEventListener("gesturechange", onWindowGesture, { passive: false });
  el.addEventListener("pointerdown", onPointerDown);
  el.addEventListener("pointermove", onPointerMove);
  el.addEventListener("pointerup", onPointerUp);
  el.addEventListener("pointercancel", onPointerCancel);
  window.addEventListener("pointerup", onPointerUp);
  window.addEventListener("pointercancel", onPointerCancel);
  el.addEventListener("click", onClickCapture, true);
  el.addEventListener("click", onClick);
  el.addEventListener("dragstart", onDragStart);
  el.addEventListener("keydown", onKeyDown);

  return () => {
    clearSuppress();
    setDragging(false);
    gestureScale = null;
    el.removeEventListener("wheel", onWheel, { capture: true });
    el.removeEventListener("gesturestart", onGestureStart);
    el.removeEventListener("gesturechange", onGestureChange);
    el.removeEventListener("gestureend", onGestureEnd);
    window.removeEventListener("wheel", onWindowWheel, { capture: true });
    window.removeEventListener("gesturestart", onWindowGesture);
    window.removeEventListener("gesturechange", onWindowGesture);
    el.removeEventListener("pointerdown", onPointerDown);
    el.removeEventListener("pointermove", onPointerMove);
    el.removeEventListener("pointerup", onPointerUp);
    el.removeEventListener("pointercancel", onPointerCancel);
    window.removeEventListener("pointerup", onPointerUp);
    window.removeEventListener("pointercancel", onPointerCancel);
    el.removeEventListener("click", onClickCapture, true);
    el.removeEventListener("click", onClick);
    el.removeEventListener("dragstart", onDragStart);
    el.removeEventListener("keydown", onKeyDown);
  };
}
