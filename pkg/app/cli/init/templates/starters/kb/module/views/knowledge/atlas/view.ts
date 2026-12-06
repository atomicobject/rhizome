// The Atlas camera: a pan/zoom transform (screen = world × k + (x, y)) with fitting, zoom about a
// point, and eased flights between views. Kept out of the map component so it stays readable.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { boxOf, clamp, type Box } from "./geometry.ts";
import type { Atlas } from "./layout.ts";
import { LEVELS } from "./lens.ts";

export type Xf = { k: number; x: number; y: number };

export type Selection = { kind: "area" | "city"; id: string } | null;

/** The deepest zoom, over the whole-atlas fit. */
export const ZMAX = 40;

export const fitK = (b: Box, w: number, h: number) =>
  Math.max(1e-3, Math.min((w - 24) / (b.x1 - b.x0), (h - 24) / (b.y1 - b.y0)));

const at = (cx: number, cy: number, k: number, w: number, h: number): Xf => ({
  k,
  x: w / 2 - cx * k,
  y: h / 2 - cy * k,
});

/** Where to look for a selection: an area fills the frame, a city opens its plan. */
export function targetFor(atlas: Atlas, sel: Selection, w: number, h: number): Xf {
  const k0 = fitK(atlas.bounds, w, h),
    b = atlas.bounds;

  if (sel?.kind === "city") {
    const c = atlas.cityById.get(sel.id);

    if (c) return at(c.x, c.y, clamp(230 / (2 * c.R), k0 * LEVELS[2].z, k0 * ZMAX), w, h);
  }

  if (sel?.kind === "area") {
    const t = atlas.byId.get(sel.id);

    if (t) {
      const tb = boxOf([t.coast?.pts ?? t.cell]);

      // A region keeps about 100px above its coast for its name, clear of the cartouche.
      const top = t.depth === 0 ? 100 : 40;

      const k = clamp(
        Math.min((w - 80) / (tb.x1 - tb.x0), (h - top - 40) / (tb.y1 - tb.y0)),
        k0,
        k0 * ZMAX,
      );

      return at((tb.x0 + tb.x1) / 2, (tb.y0 + tb.y1) / 2 - (top - 40) / 2 / k, k, w, h);
    }
  }

  return at((b.x0 + b.x1) / 2, (b.y0 + b.y1) / 2, k0, w, h);
}

export function useSize(ref: RefObject<HTMLElement | null>) {
  const [size, setSize] = useState({ w: 0, h: 0 });
  useLayoutEffect(() => {
    const el = ref.current;

    if (!el) return;

    const ro = new ResizeObserver(([e]) =>
      setSize({ w: Math.round(e.contentRect.width), h: Math.round(e.contentRect.height) }),
    );

    ro.observe(el);

    return () => ro.disconnect();
  }, [ref]);

  return size;
}

/** The camera for one map: its transform, and ways to move it. */
export function useCamera(atlas: Atlas, sel: Selection, w: number, h: number) {
  const [t, setT] = useState<Xf | null>(null);
  const tRef = useRef(t);
  tRef.current = t;
  const anim = useRef(0);
  const k0 = w && h ? fitK(atlas.bounds, w, h) : 1;
  const prev = useRef({ w: 0, h: 0 });

  // First size: look at the selection. Later sizes: keep the centre and altitude.
  useLayoutEffect(() => {
    if (!w || !h) return;
    const p = prev.current;
    prev.current = { w, h };
    const cur = tRef.current;

    if (!cur || !p.w) return setT(targetFor(atlas, sel, w, h));
    const z = cur.k / fitK(atlas.bounds, p.w, p.h);

    const cx = (p.w / 2 - cur.x) / cur.k,
      cy = (p.h / 2 - cur.y) / cur.k;

    setT(at(cx, cy, z * fitK(atlas.bounds, w, h), w, h));
    // Only a resize moves the camera here; selection flights are explicit.
  }, [w, h]);

  const stop = useCallback(() => cancelAnimationFrame(anim.current), []);
  useEffect(() => stop, [stop]);

  const fly = useCallback(
    (to: Xf) => {
      stop();
      const from = tRef.current;
      const still = !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

      if (!from || still || !w) return setT(to);

      const c0 = [(w / 2 - from.x) / from.k, (h / 2 - from.y) / from.k],
        c1 = [(w / 2 - to.x) / to.k, (h / 2 - to.y) / to.k];

      const start = performance.now(),
        dur = 650;

      const step = (now: number) => {
        const u = Math.min(1, (now - start) / dur),
          e = u < 0.5 ? 2 * u * u : 1 - (-2 * u + 2) ** 2 / 2;

        const k = Math.exp(Math.log(from.k) + (Math.log(to.k) - Math.log(from.k)) * e);
        setT(at(c0[0] + (c1[0] - c0[0]) * e, c0[1] + (c1[1] - c0[1]) * e, k, w, h));

        if (u < 1) anim.current = requestAnimationFrame(step);
      };

      anim.current = requestAnimationFrame(step);
    },
    [stop, w, h],
  );

  const zoomAt = useCallback(
    (px: number, py: number, k: number) => {
      const cur = tRef.current;

      if (!cur) return;
      const nk = clamp(k, k0 * 0.8, k0 * ZMAX);

      const wx = (px - cur.x) / cur.k,
        wy = (py - cur.y) / cur.k;

      setT({ k: nk, x: px - wx * nk, y: py - wy * nk });
    },
    [k0],
  );

  const center = (): [number, number] => {
    const cur = tRef.current ?? { k: 1, x: 0, y: 0 };

    return [(w / 2 - cur.x) / cur.k, (h / 2 - cur.y) / cur.k];
  };

  return {
    t,
    k0,
    setT,
    stop,
    fly,
    zoomAt,
    target: (s: Selection) => targetFor(atlas, s, w, h),
    /** Fly to a world point at an altitude z (k / k0). */
    flyTo: (cx: number, cy: number, z: number) => fly(at(cx, cy, clamp(z, 0.8, ZMAX) * k0, w, h)),
    panTo: (cx: number, cy: number) => tRef.current && setT(at(cx, cy, tRef.current.k, w, h)),
    center,
    current: () => tRef.current,
  };
}
