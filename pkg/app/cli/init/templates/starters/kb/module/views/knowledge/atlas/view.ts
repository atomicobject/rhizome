// The Atlas camera hook: wraps pure transform math from ./camera.ts with React state,
// resize/layout refitting, and shared 250 ms ease-out-cubic transitions from ../lib/camera.ts.
import { useCallback, useEffect, useLayoutEffect, useRef, useState, type RefObject } from "react";
import { animateCamera, type CameraSource } from "../lib/camera.ts";
import { clamp } from "./geometry.ts";
import type { Atlas } from "./layout.ts";
import {
  NOPAD,
  ZMIN,
  at,
  fitK,
  frameCenter,
  lerpXf,
  panXfBy,
  targetFor,
  worldCenter,
  zoomXfAt,
  type Crumb,
  type Pad,
  type Selection,
  type Xf,
} from "./camera.ts";

export { NOPAD, ZMIN, fitK, targetFor, type Crumb, type Pad, type Selection, type Xf };

export function useSize(target: HTMLElement | null | RefObject<HTMLElement | null>) {
  const [size, setSize] = useState({ w: 0, h: 0 });
  useLayoutEffect(() => {
    const el = target && "current" in target ? target.current : target;

    if (!el) return;

    const ro = new ResizeObserver(([e]) =>
      setSize({ w: Math.round(e.contentRect.width), h: Math.round(e.contentRect.height) }),
    );

    ro.observe(el);

    return () => ro.disconnect();
  }, [target]);

  return size;
}

/** The camera for one map: its transform, and ways to move it. It frames the space `pad`
 * leaves free, and refits when the atlas is laid out again for a new frame shape. */
export function useAtlasCamera(
  atlas: Atlas,
  sel: Selection,
  w: number,
  h: number,
  pad: Pad = NOPAD,
) {
  const [t, setT] = useState<Xf | null>(null);
  const tRef = useRef<Xf | null>(t);
  tRef.current = t;
  const goalRef = useRef<Xf | null>(t);
  const cancelRef = useRef<(() => void) | null>(null);
  const k0 = w && h ? fitK(atlas.bounds, w, h, pad) : 1;
  const prev = useRef({ w: 0, h: 0, pad, atlas });
  const padKey = `${pad.t},${pad.r},${pad.b},${pad.l}`;

  const stop = useCallback(() => {
    cancelRef.current?.();
    cancelRef.current = null;
  }, []);

  const setImmediate = useCallback(
    (next: Xf) => {
      stop();
      tRef.current = next;
      goalRef.current = next;
      setT(next);
    },
    [stop],
  );

  // First size, a new layout, or a change mid-flight: look at the selection (a flight under way
  // was aimed at the old frame, and a new layout moves every place). Later sizes: keep the
  // centre (of the free space) and the altitude.
  useLayoutEffect(() => {
    if (!w || !h) return;
    const p = prev.current;
    prev.current = { w, h, pad, atlas };
    const cur = tRef.current;
    // Opening a guide changes future framing, while the drawn map stays in place.
    if (cur && p.w === w && p.h === h && p.atlas === atlas) return;
    const flying = cancelRef.current !== null;
    stop();

    if (!cur || !p.w || p.atlas !== atlas || flying) {
      setImmediate(targetFor(atlas, sel, w, h, pad));

      return;
    }

    const z = cur.k / fitK(atlas.bounds, p.w, p.h, p.pad);
    const [cx, cy] = worldCenter(cur, p.w, p.h, p.pad);
    setImmediate(at(cx, cy, z * fitK(atlas.bounds, w, h, pad), w, h, pad));
    // Only a resize or a new layout moves the camera here; selection flights are explicit.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [w, h, padKey, atlas, stop, setImmediate]);

  useEffect(() => stop, [stop]);

  const fly = useCallback(
    (to: Xf) => {
      stop();
      const from = tRef.current;
      goalRef.current = to;

      if (
        !from ||
        !w ||
        (Math.abs(from.k - to.k) < 1e-6 &&
          Math.abs(from.x - to.x) < 0.2 &&
          Math.abs(from.y - to.y) < 0.2)
      ) {
        tRef.current = to;
        setT(to);

        return;
      }

      cancelRef.current = animateCamera(
        (e) => {
          const cur = lerpXf(from, to, e);
          tRef.current = cur;
          setT(cur);
        },
        () => {
          cancelRef.current = null;
          tRef.current = to;
          setT(to);
        },
      );
    },
    [stop, w],
  );

  const zoomAt = useCallback(
    (px: number, py: number, factor: number, source?: CameraSource) => {
      const cur = tRef.current;
      const base = source === "pointer" ? cur : (goalRef.current ?? cur);

      if (!base) return;
      const next = zoomXfAt(base, px, py, factor, k0 * ZMIN, k0 * atlas.zmax);

      if (source === "pointer") setImmediate(next);
      else fly(next);
    },
    [k0, atlas.zmax, fly, setImmediate],
  );

  const zoomCenter = useCallback(
    (factor: number) => {
      const [fx, fy] = frameCenter(w, h, pad);
      zoomAt(fx, fy, factor, "key");
    },
    // `padKey` covers every pad side.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
    [zoomAt, w, h, padKey],
  );

  const panBy = useCallback(
    (dx: number, dy: number, source?: CameraSource) => {
      const cur = tRef.current;
      const base = source === "pointer" ? cur : (goalRef.current ?? cur);

      if (!base) return;
      const next = panXfBy(base, dx, dy);

      if (source === "pointer") setImmediate(next);
      else fly(next);
    },
    [fly, setImmediate],
  );

  const panTo = useCallback(
    (cx: number, cy: number) => {
      const cur = tRef.current;

      if (!cur) return;
      setImmediate(at(cx, cy, cur.k, w, h, pad));
    },
    // `padKey` covers every pad side.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
    [setImmediate, w, h, padKey],
  );

  const fit = useCallback(() => {
    if (!w || !h) return;
    fly(targetFor(atlas, null, w, h, pad));
    // `padKey` covers every pad side.
    // oxlint-disable-next-line react-hooks/exhaustive-deps
  }, [atlas, w, h, padKey, fly]);

  return {
    t,
    k0,
    stop,
    fly,
    fit,
    zoomAt,
    zoomCenter,
    panBy,
    panTo,
    target: (s: Selection) => targetFor(atlas, s, w, h, pad),
    /** Fly to a world point at an altitude z (k / k0). */
    flyTo: (cx: number, cy: number, z: number) =>
      fly(at(cx, cy, clamp(z, ZMIN, atlas.zmax) * k0, w, h, pad)),
    center: () => worldCenter(tRef.current ?? { k: 1, x: 0, y: 0 }, w, h, pad),
    current: () => tRef.current,
    goal: () => goalRef.current ?? tRef.current,
  };
}
