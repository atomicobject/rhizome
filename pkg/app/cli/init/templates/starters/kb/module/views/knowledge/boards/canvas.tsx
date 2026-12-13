// The Boards canvas (SPEC-0145 US7, US11): a pan-and-zoom surface that fills its pane. Camera
// gestures (wheel, drag-to-pan, pinch, keys) come from ../lib/camera.ts; this file owns the
// 2-D transform, clamping, masonry measurement and fit. Below PHONE wide it is a plain scrolling
// column instead, so a phone scrolls natively.
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type ReactNode,
} from "react";
import { animateCamera, type CameraSource } from "../lib/camera.ts";
import { useCamera } from "../lib/use-camera.ts";
import {
  clampCam,
  fitCam,
  pack,
  packToFit,
  zoomAt,
  type Cam,
  type Packed,
  type Spacing,
} from "./layout.ts";

type Size = { w: number; h: number };

/** A board's size, and the scale below which its text stops being readable. */
type WorldSize = Size & { minK?: number };

const Frame = createContext<Size>({ w: 0, h: 0 });

const World = createContext<(s: WorldSize) => void>(() => {});

/** The canvas frame's size in screen pixels. */
export const useFrame = () => useContext(Frame);

/** Below this frame width the board is a phone's scrolling column. */
export const PHONE = 640;

/** On screen, a column of boards is at least this wide when the board fits its frame's width. */
export const READABLE = 280;

/** Room the path takes at the top of the frame and the hints and zoom control take at the bottom. */
const HUD_TOP = 52,
  HUD_BOTTOM = 48;
const fitOf = (world: WorldSize, frame: Size) =>
  fitCam(world.w, world.h, frame.w, frame.h - HUD_BOTTOM, 12, HUD_TOP, world.minK);
const constrain = (cam: Cam, world: WorldSize, frame: Size, fit = fitOf(world, frame)) =>
  clampCam(cam, world.w, world.h, frame.w, frame.h - HUD_BOTTOM, fit, 12, HUD_TOP);

/** Zoomed in this far, claim chips are big enough on screen to show their titles. */
const NEAR = 4;

/** Interpolate between two cameras with log-scale zoom that keeps the focal point fixed. */
function lerpCam(from: Cam, to: Cam, e: number): Cam {
  const k = from.k * (to.k / from.k) ** e;
  const r = Math.abs(to.k - from.k) > 1e-6 ? (k - from.k) / (to.k - from.k) : e;

  return {
    k,
    x: from.x + (to.x - from.x) * r,
    y: from.y + (to.y - from.y) * r,
  };
}

/** Tells the canvas the board's world size and the scale it stays readable at. */
export function useWorld(W: number, H: number, minK = 0) {
  const set = useContext(World);
  useLayoutEffect(() => {
    if (W > 0 && H > 0) set({ w: W, h: H, minK });
  }, [W, H, minK, set]);
}

/** An element's height plus `gap`, measured; 0 until it is laid out. */
export function useHeight(gap = 0) {
  const ref = useRef<HTMLElement>(null);
  const [h, setH] = useState(0);
  useLayoutEffect(() => {
    const el = ref.current;

    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(() => setH(Math.ceil(el.offsetHeight) + gap));
    ro.observe(el);

    return () => ro.disconnect();
  }, [gap]);

  return { ref, h };
}

/**
 * Masonry over measured items: render each with `ref(key)`, absolutely placed at `at(key)`.
 * Until every item has a height the board stays hidden, so nothing jumps into place.
 */
export function useMasonry(
  keys: string[],
  s: Spacing,
  {
    top = 0,
    cols,
    spans = [],
  }: { top?: number; cols?: { min: number; max: number }; spans?: number[] } = {},
) {
  const frame = useFrame();
  const [heights, setHeights] = useState<Record<string, number>>({});
  const refs = useRef(new Map<string, (el: HTMLElement | null) => void>());
  const els = useRef(new Map<string, HTMLElement>());

  const ro = useMemo(
    () =>
      typeof ResizeObserver === "undefined"
        ? null
        : new ResizeObserver((entries) =>
            setHeights((prev) => {
              let next = prev;

              for (const e of entries) {
                const el = e.target as HTMLElement;
                const key = el.dataset.item;
                const h = Math.ceil(el.offsetHeight);

                if (key && prev[key] !== h) next = { ...next, [key]: h };
              }

              return next;
            }),
          ),
    [],
  );
  useEffect(() => () => ro?.disconnect(), [ro]);

  const ref = useCallback(
    (key: string) => {
      let r = refs.current.get(key);

      if (!r) {
        r = (el: HTMLElement | null) => {
          const old = els.current.get(key);

          if (old && old !== el) ro?.unobserve(old);

          if (el) {
            el.dataset.item = key;
            els.current.set(key, el);
            ro?.observe(el);
          } else els.current.delete(key);
        };
        refs.current.set(key, r);
      }

      return r;
    },
    [ro],
  );

  const ready = keys.every((k) => heights[k] !== undefined);
  const hs = keys.map((k) => heights[k] ?? 0);
  const aspect = frame.w && frame.h ? frame.w / Math.max(1, frame.h - HUD_TOP - HUD_BOTTOM) : 1.4;
  const sig = `${hs.join(",")}|${spans.join(",")}|${aspect.toFixed(3)}|${s.colW}|${top}|${cols?.min}-${cols?.max}`;

  const packed: Packed = useMemo(
    () => (cols ? packToFit(hs, aspect, s, top, cols, spans) : pack(hs, 1, s, top)),
    // `sig` carries every input.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
    [sig],
  );

  const at = new Map(keys.map((k, i) => [k, { ...packed.rects[i], col: packed.cols[i] }]));

  return { ref, at, packed, ready };
}

/** The canvas. `resetKey` refits when it changes; so does a resize, until the reader moves. */
export function Canvas({
  resetKey,
  label,
  onStepOut,
  onBackOut,
  overlay,
  children,
}: {
  resetKey: string;
  label: string;
  onStepOut?: () => boolean | void;
  onBackOut?: () => void;
  overlay?: (zoom: Zoom) => ReactNode;
  children: ReactNode;
}) {
  const box = useRef<HTMLDivElement>(null);
  const [frame, setFrame] = useState<Size>({ w: 0, h: 0 });
  const [world, setWorld] = useState<WorldSize>({ w: 0, h: 0 });
  const [cam, setCam] = useState<Cam | null>(null);
  const touched = useRef(false);
  const native = frame.w > 0 && frame.w < PHONE;
  const live = useRef({ cam, frame, world, native });
  live.current = { cam, frame, world, native };
  const goal = useRef<Cam | null>(null);
  const cancelAnim = useRef<(() => void) | null>(null);

  const stopAnim = useCallback(() => {
    cancelAnim.current?.();
    cancelAnim.current = null;
  }, []);

  const setImmediate = useCallback(
    (next: Cam | null) => {
      stopAnim();
      goal.current = next;
      live.current.cam = next;
      setCam(next);
    },
    [stopAnim],
  );

  const animateTo = useCallback(
    (next: Cam) => {
      stopAnim();
      const from = live.current.cam;
      goal.current = next;

      if (
        !from ||
        (Math.abs(from.k - next.k) < 1e-6 &&
          Math.abs(from.x - next.x) < 0.2 &&
          Math.abs(from.y - next.y) < 0.2)
      ) {
        live.current.cam = next;
        setCam(next);

        return;
      }

      cancelAnim.current = animateCamera(
        (e) => {
          const cur = lerpCam(from, next, e);
          live.current.cam = cur;
          setCam(cur);
        },
        () => {
          cancelAnim.current = null;
          live.current.cam = next;
          setCam(next);
        },
      );
    },
    [stopAnim],
  );

  useEffect(() => stopAnim, [stopAnim]);

  useLayoutEffect(() => {
    const el = box.current;

    if (!el || typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(([e]) =>
      setFrame({ w: Math.round(e.contentRect.width), h: Math.round(e.contentRect.height) }),
    );
    ro.observe(el);

    return () => ro.disconnect();
  }, []);

  useLayoutEffect(() => {
    touched.current = false;
    setImmediate(null);
  }, [resetKey, setImmediate]);

  useLayoutEffect(() => {
    if (!frame.w || !world.w) return;

    if (native) setImmediate({ k: 1, x: 0, y: 0 });
    else if (!touched.current || !live.current.cam) setImmediate(fitOf(world, frame));
  }, [frame.w, frame.h, world.w, world.h, world.minK, resetKey, native, setImmediate]);

  const fit = useCallback(() => {
    const { frame: f, world: w } = live.current;
    touched.current = false;

    if (f.w && w.w) animateTo(fitOf(w, f));
  }, [animateTo]);

  /** Zoom by `factor` about a frame point, within 0.5× to 8× of the fit. */
  const zoomBy = useCallback(
    (factor: number, px?: number, py?: number, source?: CameraSource) => {
      const { cam: c, frame: f, world: w } = live.current;
      const base = source === "pointer" ? c : (goal.current ?? c);

      if (!base || !w.w) return;
      touched.current = true;
      const fit = fitOf(w, f);
      const k0 = fit.k;
      const k = Math.min(Math.max(k0 * 8, 3), Math.max(k0 * 0.5, base.k * factor));
      const next = constrain(zoomAt(base, px ?? f.w / 2, py ?? f.h / 2, k), w, f, fit);

      if (source === "pointer") setImmediate(next);
      else animateTo(next);
    },
    [animateTo, setImmediate],
  );

  const panBy = useCallback(
    (dx: number, dy: number, source?: CameraSource) => {
      const { cam: c, frame: f, world: w } = live.current;
      const base = source === "pointer" ? c : (goal.current ?? c);

      if (!base) return;
      const next = constrain({ ...base, x: base.x + dx, y: base.y + dy }, w, f);
      if (next.x === base.x && next.y === base.y) return;
      touched.current = true;

      if (source === "pointer") setImmediate(next);
      else animateTo(next);
    },
    [animateTo, setImmediate],
  );

  useCamera(
    box,
    {
      zoomAt: (x, y, factor, source) => zoomBy(factor, x, y, source),
      panBy,
      fit,
      stepOut: onStepOut,
    },
    !native,
  );

  const k0 = frame.w && world.w ? fitOf(world, frame).k : 1;
  const maxK = Math.max(k0 * 8, 3);
  const minK = k0 * 0.5;
  const zoom: Zoom = {
    cam,
    fit,
    zoomBy: (factor) => zoomBy(factor),
    k0,
    canZoomIn: !cam || cam.k < maxK - 1e-3,
    canZoomOut: !cam || cam.k > minK + 1e-3,
  };

  return (
    <div
      ref={box}
      className={native ? "kbb-stage" : "kbb-stage kb-canvas"}
      data-native={native || undefined}
      tabIndex={0}
      role="region"
      aria-roledescription="canvas"
      aria-label={label}
      onDoubleClick={(e) => {
        if (
          native ||
          (e.target instanceof Element &&
            e.target.closest(
              "[data-step], [data-pick], button, a, [data-camera-ignore], .kbb-detail",
            ))
        )
          return;
        onBackOut?.();
      }}
    >
      <Frame.Provider value={frame}>
        <World.Provider value={setWorld}>
          <div className="kbb-scroll">
            <div
              className="kbb-world"
              data-near={(cam && cam.k >= NEAR) || undefined}
              style={{
                width: world.w || undefined,
                transform:
                  cam && !native ? `translate(${cam.x}px, ${cam.y}px) scale(${cam.k})` : undefined,
                visibility: cam ? "visible" : "hidden",
              }}
            >
              {frame.w > 0 && children}
            </div>
          </div>
        </World.Provider>
        {overlay?.(zoom)}
      </Frame.Provider>
    </div>
  );
}

export type Zoom = {
  cam: Cam | null;
  /** The fit's scale: zoom levels read relative to it. */
  k0: number;
  fit: () => void;
  zoomBy: (factor: number) => void;
  canZoomIn: boolean;
  canZoomOut: boolean;
};
