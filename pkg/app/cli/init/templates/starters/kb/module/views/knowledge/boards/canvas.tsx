// The Boards canvas (SPEC-0145 US7, US11): a pan-and-zoom surface that fills its pane. The wheel
// or a pinch zooms about the pointer, a drag pans, 0 fits, and a drag never lands as a click.
// Below PHONE wide it is a plain scrolling column instead, so a phone scrolls natively. The board
// inside lays itself out for the frame (`useFrame`) and reports its size (`useWorld`).
import {
  createContext,
  useCallback,
  useContext,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
} from "react";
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

/** Room the path takes at the top of the frame and the hints and gauge take at the bottom. */
const HUD_TOP = 52,
  HUD_BOTTOM = 40;
const fitOf = (world: WorldSize, frame: Size) =>
  fitCam(world.w, world.h, frame.w, frame.h - HUD_BOTTOM, 12, HUD_TOP, world.minK);

/** Zoomed in this far, claim chips are big enough on screen to show their titles. */
const NEAR = 4;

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
  overlay,
  children,
}: {
  resetKey: string;
  label: string;
  onStepOut?: () => void;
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
    setCam(null);
  }, [resetKey]);

  useLayoutEffect(() => {
    if (!frame.w || !world.w) return;

    if (native) setCam({ k: 1, x: 0, y: 0 });
    else if (!touched.current || !live.current.cam) setCam(fitOf(world, frame));
  }, [frame.w, frame.h, world.w, world.h, world.minK, resetKey, native]);

  const fit = useCallback(() => {
    const { frame: f, world: w } = live.current;
    touched.current = false;

    if (f.w && w.w) setCam(fitOf(w, f));
  }, []);

  /** Zoom by `factor` about a frame point, within 0.5× to 8× of the fit. */
  const zoomBy = useCallback((factor: number, px?: number, py?: number) => {
    const { cam: c, frame: f, world: w } = live.current;

    if (!c || !w.w) return;
    touched.current = true;
    const k0 = fitOf(w, f).k;
    const k = Math.min(Math.max(k0 * 8, 3), Math.max(k0 * 0.5, c.k * factor));
    setCam(clampCam(zoomAt(c, px ?? f.w / 2, py ?? f.h / 2, k), w.w, w.h, f.w, f.h));
  }, []);

  const panBy = useCallback((dx: number, dy: number, from?: Cam) => {
    const { cam: c, frame: f, world: w } = live.current;
    const base = from ?? c;

    if (!base) return;
    touched.current = true;
    setCam(clampCam({ ...base, x: base.x + dx, y: base.y + dy }, w.w, w.h, f.w, f.h));
  }, []);

  // The wheel listener must be non-passive to keep the pane from scrolling, so it is added by hand.
  useEffect(() => {
    const el = box.current;

    if (!el) return;

    const onWheel = (e: WheelEvent) => {
      if (live.current.native || (e.target instanceof Element && e.target.closest(".kbb-detail")))
        return;
      e.preventDefault();
      const r = el.getBoundingClientRect();
      const dy = e.deltaMode === 1 ? e.deltaY * 16 : e.deltaY;
      zoomBy(Math.exp(-dy * (e.ctrlKey ? 0.01 : 0.0022)), e.clientX - r.left, e.clientY - r.top);
    };

    el.addEventListener("wheel", onWheel, { passive: false });

    return () => el.removeEventListener("wheel", onWheel);
  }, [zoomBy]);

  // One pointer pans once it moves 4px; two pointers pinch about their midpoint.
  const pointers = useRef(new Map<number, { x: number; y: number }>());
  const gesture = useRef<{
    cam: Cam;
    x: number;
    y: number;
    d: number;
    moved: boolean;
  } | null>(null);
  const suppress = useRef(false);

  const start = () => {
    const c = live.current.cam;
    const ps = [...pointers.current.values()];

    if (!c || !ps.length) return (gesture.current = null);
    const x = ps.reduce((n, p) => n + p.x, 0) / ps.length;
    const y = ps.reduce((n, p) => n + p.y, 0) / ps.length;
    const d = ps.length > 1 ? Math.hypot(ps[0].x - ps[1].x, ps[0].y - ps[1].y) : 0;
    gesture.current = { cam: c, x, y, d, moved: gesture.current?.moved ?? false };
  };

  const local = (e: { clientX: number; clientY: number }) => {
    const r = box.current!.getBoundingClientRect();

    return { x: e.clientX - r.left, y: e.clientY - r.top };
  };

  const zoom: Zoom = { cam, fit, zoomBy, k0: frame.w && world.w ? fitOf(world, frame).k : 1 };

  return (
    <div
      ref={box}
      className="kbb-stage"
      data-native={native || undefined}
      tabIndex={0}
      role="region"
      aria-roledescription="canvas"
      aria-label={label}
      onKeyDown={(e: KeyboardEvent) => {
        if (e.target !== e.currentTarget || native) return;
        const step = 80;

        if (e.key === "+" || e.key === "=") zoomBy(1.4);
        else if (e.key === "-") zoomBy(1 / 1.4);
        else if (e.key === "0") fit();
        else if (e.key === "ArrowLeft") panBy(step, 0);
        else if (e.key === "ArrowRight") panBy(-step, 0);
        else if (e.key === "ArrowUp") panBy(0, step);
        else if (e.key === "ArrowDown") panBy(0, -step);
        else return;
        e.preventDefault();
      }}
      onPointerDown={(e) => {
        suppress.current = false;

        if (
          native ||
          e.button !== 0 ||
          (e.target instanceof Element && e.target.closest(".kbb-detail, .kbb-hud"))
        )
          return;
        pointers.current.set(e.pointerId, local(e));
        start();
      }}
      onPointerMove={(e) => {
        if (!pointers.current.has(e.pointerId)) return;
        pointers.current.set(e.pointerId, local(e));
        const g = gesture.current;

        if (!g) return;
        const ps = [...pointers.current.values()];
        const x = ps.reduce((n, p) => n + p.x, 0) / ps.length;
        const y = ps.reduce((n, p) => n + p.y, 0) / ps.length;

        if (!g.moved && Math.hypot(x - g.x, y - g.y) < 4 && ps.length < 2) return;

        if (!g.moved) {
          g.moved = true;
          e.currentTarget.setPointerCapture(e.pointerId);
        }

        if (ps.length > 1 && g.d > 0) {
          const d = Math.hypot(ps[0].x - ps[1].x, ps[0].y - ps[1].y);
          const { frame: f, world: w } = live.current;
          const k0 = fitOf(w, f).k;
          const k = Math.min(Math.max(k0 * 8, 3), Math.max(k0 * 0.5, (g.cam.k * d) / g.d));
          const c = zoomAt({ ...g.cam, x: g.cam.x + x - g.x, y: g.cam.y + y - g.y }, x, y, k);
          touched.current = true;
          setCam(clampCam(c, w.w, w.h, f.w, f.h));
        } else panBy(x - g.x, y - g.y, g.cam);
      }}
      onPointerUp={(e) => {
        pointers.current.delete(e.pointerId);

        if (gesture.current?.moved) suppress.current = true;

        if (pointers.current.size) start();
        else gesture.current = null;
      }}
      onPointerCancel={(e) => {
        pointers.current.delete(e.pointerId);
        gesture.current = null;
      }}
      onClickCapture={(e) => {
        if (!suppress.current) return;
        suppress.current = false;
        e.stopPropagation();
        e.preventDefault();
      }}
      onDoubleClick={(e) => {
        if (
          native ||
          (e.target instanceof Element &&
            e.target.closest("[data-step], [data-pick], button, a, .kbb-detail, .kbb-hud"))
        )
          return;
        onStepOut?.();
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
};
