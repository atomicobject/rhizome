// The Atlas camera: a pan/zoom transform (screen = world × k + (x, y)) with fitting, zoom about a
// point, and eased flights between views. Kept out of the map component so it stays readable.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { boxOf, clamp, type Box } from "./geometry.ts";
import { PLAN, type Atlas } from "./layout.ts";
import { CLAIM_READ_PX } from "./lens.ts";

export type Xf = { k: number; x: number; y: number };

/** What the field guide shows. A claim carries where it stands and at what scale, once the
 * street is drawn. */
export type Selection = {
  kind: "area" | "city" | "claim";
  id: string;
  at?: [number, number];
  u?: number;
} | null;

/** Screen space the plates cover on each side; the camera frames the rest. */
export type Pad = { t: number; r: number; b: number; l: number };

export const NOPAD: Pad = { t: 0, r: 0, b: 0, l: 0 };

export const fitK = (b: Box, w: number, h: number, p: Pad = NOPAD) =>
  Math.max(
    1e-3,
    Math.min((w - p.l - p.r - 16) / (b.x1 - b.x0), (h - p.t - p.b - 16) / (b.y1 - b.y0)),
  );

const at = (cx: number, cy: number, k: number, w: number, h: number, p: Pad): Xf => ({
  k,
  x: (p.l + w - p.r) / 2 - cx * k,
  y: (p.t + h - p.b) / 2 - cy * k,
});

/** Where to look for a selection: an area fills the frame, a city opens its plan, a claim
 * comes up close enough to read. */
export function targetFor(atlas: Atlas, sel: Selection, w: number, h: number, p: Pad = NOPAD): Xf {
  const k0 = fitK(atlas.bounds, w, h, p),
    b = atlas.bounds;

  const fw = Math.max(80, w - p.l - p.r),
    fh = Math.max(80, h - p.t - p.b);

  if (sel?.kind === "claim" && sel.at)
    return at(
      sel.at[0],
      sel.at[1],
      clamp(CLAIM_READ_PX / (PLAN.ds * (sel.u ?? 1)), k0 * 6, k0 * atlas.zmax),
      w,
      h,
      p,
    );

  if (sel?.kind === "city") {
    const c = atlas.cityById.get(sel.id);

    if (c)
      return at(
        c.x,
        c.y,
        clamp(Math.min(fw, fh) / (2.6 * c.R), k0 * atlas.levels[2].z * 0.5, k0 * atlas.zmax),
        w,
        h,
        p,
      );
  }

  if (sel?.kind === "area") {
    const t = atlas.byId.get(sel.id);

    if (t) {
      const tb = boxOf([t.coast?.pts ?? t.cell]);

      // A region keeps about 60px above its coast for its name.
      const top = t.depth === 0 ? 60 : 20;

      const k = clamp(
        Math.min((fw - 40) / (tb.x1 - tb.x0), (fh - top - 20) / (tb.y1 - tb.y0)),
        k0,
        k0 * atlas.zmax,
      );

      return at((tb.x0 + tb.x1) / 2, (tb.y0 + tb.y1) / 2 - top / 2 / k, k, w, h, p);
    }
  }

  return at((b.x0 + b.x1) / 2, (b.y0 + b.y1) / 2, k0, w, h, p);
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

/** The camera for one map: its transform, and ways to move it. It frames the space `pad`
 * leaves free, and refits when the atlas is laid out again for a new frame shape. */
export function useCamera(atlas: Atlas, sel: Selection, w: number, h: number, pad: Pad = NOPAD) {
  const [t, setT] = useState<Xf | null>(null);
  const tRef = useRef(t);
  tRef.current = t;
  const anim = useRef(0);
  const k0 = w && h ? fitK(atlas.bounds, w, h, pad) : 1;
  const prev = useRef({ w: 0, h: 0, pad, atlas });
  const padKey = `${pad.t},${pad.r},${pad.b},${pad.l}`;

  // First size, a new layout, or a change mid-flight: look at the selection (a flight under way
  // was aimed at the old frame, and a new layout moves every place). Later sizes: keep the
  // centre (of the free space) and the altitude.
  useLayoutEffect(() => {
    if (!w || !h) return;
    const p = prev.current;
    prev.current = { w, h, pad, atlas };
    const cur = tRef.current;
    const flying = anim.current !== 0;
    cancelAnimationFrame(anim.current);
    anim.current = 0;

    if (!cur || !p.w || p.atlas !== atlas || flying) return setT(targetFor(atlas, sel, w, h, pad));
    const z = cur.k / fitK(atlas.bounds, p.w, p.h, p.pad);

    const cx = ((p.pad.l + p.w - p.pad.r) / 2 - cur.x) / cur.k,
      cy = ((p.pad.t + p.h - p.pad.b) / 2 - cur.y) / cur.k;

    setT(at(cx, cy, z * fitK(atlas.bounds, w, h, pad), w, h, pad));
    // Only a resize or a new layout moves the camera here; selection flights are explicit.
  }, [w, h, padKey, atlas]);

  const stop = useCallback(() => {
    cancelAnimationFrame(anim.current);
    anim.current = 0;
  }, []);
  useEffect(() => stop, [stop]);

  const mid = (x: Xf): [number, number] => [
    ((pad.l + w - pad.r) / 2 - x.x) / x.k,
    ((pad.t + h - pad.b) / 2 - x.y) / x.k,
  ];

  const fly = useCallback(
    (to: Xf) => {
      stop();
      const from = tRef.current;
      const still = !!window.matchMedia?.("(prefers-reduced-motion: reduce)").matches;

      if (!from || still || !w) return setT(to);

      const c0 = mid(from),
        c1 = mid(to);

      const start = performance.now(),
        dur = 650;

      const step = (now: number) => {
        const u = Math.min(1, (now - start) / dur),
          e = u < 0.5 ? 2 * u * u : 1 - (-2 * u + 2) ** 2 / 2;

        const k = Math.exp(Math.log(from.k) + (Math.log(to.k) - Math.log(from.k)) * e);
        setT(at(c0[0] + (c1[0] - c0[0]) * e, c0[1] + (c1[1] - c0[1]) * e, k, w, h, pad));
        anim.current = u < 1 ? requestAnimationFrame(step) : 0;
      };

      anim.current = requestAnimationFrame(step);
    },
    [stop, w, h, padKey],
  );

  const zoomAt = useCallback(
    (px: number, py: number, k: number) => {
      const cur = tRef.current;

      if (!cur) return;
      const nk = clamp(k, k0 * 0.8, k0 * atlas.zmax);

      const wx = (px - cur.x) / cur.k,
        wy = (py - cur.y) / cur.k;

      setT({ k: nk, x: px - wx * nk, y: py - wy * nk });
    },
    [k0, atlas.zmax],
  );

  return {
    t,
    k0,
    setT,
    stop,
    fly,
    zoomAt,
    target: (s: Selection) => targetFor(atlas, s, w, h, pad),
    /** Fly to a world point at an altitude z (k / k0). */
    flyTo: (cx: number, cy: number, z: number) =>
      fly(at(cx, cy, clamp(z, 0.8, atlas.zmax) * k0, w, h, pad)),
    panTo: (cx: number, cy: number) => tRef.current && setT(at(cx, cy, tRef.current.k, w, h, pad)),
    center: () => mid(tRef.current ?? { k: 1, x: 0, y: 0 }),
    current: () => tRef.current,
  };
}
