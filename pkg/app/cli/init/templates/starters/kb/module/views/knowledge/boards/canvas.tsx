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
  FITTED,
  camOf,
  clampCam,
  fitK,
  pack,
  settle,
  viewOf,
  zoomAt,
  type Cam,
  type Packed,
  type Spacing,
  type View,
} from "./layout.ts";

type Size = { w: number; h: number };

const Frame = createContext({ w: 0 });

const World = createContext<(s: Size) => void>(() => {});

/** The width, in screen pixels, of the frame the board is laid out for. */
export const useFrame = () => useContext(Frame);

/** Below this frame width the board is a phone's scrolling column. */
export const PHONE = 640;

/** On screen, a column of boards is at least this wide when the board fits its frame's width. */
export const READABLE = 280;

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

/** Tells the canvas the board's world size. */
export function useWorld(W: number, H: number) {
  const set = useContext(World);
  useLayoutEffect(() => {
    if (W > 0 && H > 0) set({ w: W, h: H });
  }, [W, H, set]);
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
 * Masonry over measured items, in `cols` columns or as many as they fill: render each with
 * `ref(key)`, absolutely placed at `at(key)`.
 * Until every item has a height the board stays hidden, so nothing jumps into place.
 */
export function useMasonry(
  keys: string[],
  s: Spacing,
  { top = 0, cols = 1, spans = [] }: { top?: number; cols?: number; spans?: number[] } = {},
) {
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
  const fill = keys.reduce((n, _, i) => n + (spans[i] ?? 1), 0);
  const count = Math.max(1, Math.min(cols, fill));
  const sig = `${hs.join(",")}|${spans.join(",")}|${s.colW}|${top}|${count}`;

  const packed: Packed = useMemo(
    () => pack(hs, count, s, top, spans),
    // `sig` carries every input.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
    [sig],
  );

  const at = new Map(keys.map((k, i) => [k, { ...packed.rects[i], col: packed.cols[i] }]));

  return { ref, at, packed, ready };
}

/**
 * The canvas. It keeps the reader's `View` and works the camera out from it, so a resize or a
 * board that changes size needs no correction. `resetKey` goes back to the fit when it changes.
 */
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
  const scroll = useRef<HTMLDivElement>(null);
  const [frame, setFrame] = useState<Size>({ w: 0, h: 0 });
  const [world, setWorld] = useState<Size>({ w: 0, h: 0 });
  const [view, setView] = useState<View>(FITTED);
  const native = frame.w > 0 && frame.w < PHONE;
  const shown = frame.w > 0 && world.w > 0;
  const cam = shown && !native ? camOf(view, world, frame) : null;
  const settled = shown && !native ? settle(view, world.w, frame.w) : view;
  const laidW = native ? frame.w : (settled.held ?? frame.w);
  const laid = useMemo(() => ({ w: laidW }), [laidW]);
  const live = useRef({ view, frame, world });
  live.current = { view, frame, world };
  /** Where an animation is heading; the view itself when none is running. */
  const goal = useRef(view);
  const cancelAnim = useRef<(() => void) | null>(null);

  const stopAnim = useCallback(() => {
    cancelAnim.current?.();
    cancelAnim.current = null;
  }, []);

  const show = useCallback(
    (next: View) => {
      stopAnim();
      goal.current = next;
      live.current.view = next;
      setView(next);
    },
    [stopAnim],
  );

  const animateTo = useCallback(
    (next: View) => {
      stopAnim();
      const { view: v, frame: f, world: w } = live.current;
      const from = camOf(v, w, f);
      const to = camOf(next, w, f);
      const laidW = settle(v, w.w, f.w).held ?? f.w;
      goal.current = next;
      cancelAnim.current = animateCamera(
        (e) => {
          const step = viewOf(lerpCam(from, to, e), w, f, laidW, true);
          live.current.view = step;
          setView(step);
        },
        () => show(next),
      );
    },
    [show, stopAnim],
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

  useLayoutEffect(() => show(FITTED), [resetKey, show]);

  // A phone's column has no zoom to come back to, and an animation aimed at another width lands now.
  useLayoutEffect(() => {
    if (native) return show(FITTED);
    const { scale, ...at } = goal.current;
    if (scroll.current) scroll.current.scrollTop = 0;

    if (scale && world.w && scale.W !== world.w)
      show({ ...at, zoom: scale.k / fitK(world.w, frame.w) });
    else if (scale || cancelAnim.current) show(at);
  }, [native, frame.w, world.w, show]);

  // Once a held board fits its frame, narrowing the frame again must not bring its columns back.
  useLayoutEffect(() => {
    if (view.held !== null && settled.held === null && !native && shown) show(settled);
  });

  const fit = useCallback(() => {
    if (live.current.world.w) animateTo(FITTED);
  }, [animateTo]);

  /** Move the camera from where it is, or from where it is heading unless a pointer drives it. */
  const move = useCallback(
    (to: (c: Cam, world: Size, frame: Size) => Cam, source?: CameraSource) => {
      const { view: v, frame: f, world: w } = live.current;

      if (!w.w) return;
      const base = source === "pointer" ? v : goal.current;
      const next = viewOf(
        clampCam(to(camOf(base, w, f), w, f), w, f),
        w,
        f,
        settle(v, w.w, f.w).held ?? f.w,
      );

      if (source === "pointer") show(next);
      else animateTo(next);
    },
    [animateTo, show],
  );

  /**
   * Zoom by `factor` about a frame point, within 0.5× to 8× of the fit. A resize can leave the
   * scale outside that range; zooming then never moves it the other way.
   */
  const zoomBy = useCallback(
    (factor: number, px?: number, py?: number, source?: CameraSource) =>
      move((c, w, f) => {
        const k0 = fitK(w.w, f.w);
        const k = Math.min(
          Math.max(k0 * 8, 3, c.k),
          Math.max(Math.min(k0 * 0.5, c.k), c.k * factor),
        );

        return zoomAt(c, px ?? f.w / 2, py ?? f.h / 2, k);
      }, source),
    [move],
  );

  const panBy = useCallback(
    (dx: number, dy: number, source?: CameraSource) =>
      move((c) => ({ ...c, x: c.x + dx, y: c.y + dy }), source),
    [move],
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

  const k0 = shown ? fitK(world.w, frame.w) : 1;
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
      <Frame.Provider value={laid}>
        <World.Provider value={setWorld}>
          <div ref={scroll} className="kbb-scroll">
            <div
              className="kbb-world"
              data-near={(cam && cam.k >= NEAR) || undefined}
              style={{
                width: world.w || undefined,
                transform: cam ? `translate(${cam.x}px, ${cam.y}px) scale(${cam.k})` : undefined,
                visibility: shown ? "visible" : "hidden",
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
