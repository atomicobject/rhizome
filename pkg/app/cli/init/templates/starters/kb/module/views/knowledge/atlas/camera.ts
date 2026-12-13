// Pure Atlas camera math, altitude naming, focus trail, and hierarchical step-out targets.
// Kept React-free so Node tests import and verify it directly.
import { boxOf, clamp, type Box, type Pt } from "./geometry.ts";
import { PLAN, type Atlas, type Levels } from "./layout.ts";
import { focusOf, type Scope } from "./claims.ts";
import { CLAIM_READ_PX, type Rect } from "./lens.ts";

export type Xf = { k: number; x: number; y: number };

/** Minimum zoom relative to the whole-atlas fit (`k0`). */
export const ZMIN = 0.8;

/** What the field guide shows. A claim carries where it stands and at what scale, once the
 * street is drawn. */
export type Selection = {
  kind: "area" | "city" | "claim";
  id: string;
  at?: [number, number];
  u?: number;
} | null;

export type Crumb = { label: string; sel: Selection };

/** Screen space the plates cover on each side; the camera frames the rest. */
export type Pad = { t: number; r: number; b: number; l: number };

export const NOPAD: Pad = { t: 0, r: 0, b: 0, l: 0 };

export const fitK = (b: Box, w: number, h: number, p: Pad = NOPAD) =>
  Math.max(
    1e-3,
    Math.min((w - p.l - p.r - 16) / (b.x1 - b.x0), (h - p.t - p.b - 16) / (b.y1 - b.y0)),
  );

export const at = (cx: number, cy: number, k: number, w: number, h: number, p: Pad): Xf => ({
  k,
  x: (p.l + w - p.r) / 2 - cx * k,
  y: (p.t + h - p.b) / 2 - cy * k,
});

export const frameCenter = (w: number, h: number, p: Pad = NOPAD): [number, number] => [
  (p.l + w - p.r) / 2,
  (p.t + h - p.b) / 2,
];

export const worldCenter = (t: Xf, w: number, h: number, p: Pad = NOPAD): [number, number] => {
  const [fx, fy] = frameCenter(w, h, p);

  return [(fx - t.x) / t.k, (fy - t.y) / t.k];
};

/** Zoom a camera transform about screen point `(px, py)` by `factor`, clamped to `[minK, maxK]`. */
export function zoomXfAt(
  base: Xf,
  px: number,
  py: number,
  factor: number,
  minK: number,
  maxK: number,
): Xf {
  // A guide resize can leave the current scale outside the new limits. Allow a gradual return.
  const nk = clamp(base.k * factor, Math.min(minK, base.k), Math.max(maxK, base.k));
  const wx = (px - base.x) / base.k;
  const wy = (py - base.y) / base.k;

  return { k: nk, x: px - wx * nk, y: py - wy * nk };
}

/** Translate a camera transform by screen pixels `(dx, dy)`. */
export function panXfBy(base: Xf, dx: number, dy: number): Xf {
  return { k: base.k, x: base.x + dx, y: base.y + dy };
}

/** Move a picked point just clear of a guide that covers it. */
export function revealPoint(cur: Xf, point: Pt, guide: Rect): Xf {
  const x = point[0] * cur.k + cur.x;
  const y = point[1] * cur.k + cur.y;
  if (x < guide.x0 || x > guide.x1 || y < guide.y0 || y > guide.y1) return cur;
  return guide.y0 > 0
    ? panXfBy(cur, 0, guide.y0 - y - 16)
    : panXfBy(cur, guide.x0 - x - 16, 0);
}

/** Interpolate between two transforms with log-scale zoom that keeps a zoom focal point fixed. */
export function lerpXf(from: Xf, to: Xf, e: number): Xf {
  const k = from.k * (to.k / from.k) ** e;
  const r = Math.abs(to.k - from.k) > 1e-6 ? (k - from.k) / (to.k - from.k) : e;

  return {
    k,
    x: from.x + (to.x - from.x) * r,
    y: from.y + (to.y - from.y) * r,
  };
}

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

export function altitudeLevel(levels: Levels, z: number): number {
  let on = 0;

  levels.forEach((l, i) => {
    if (z >= l.z * 0.8) on = i;
  });

  return on;
}

/** Current altitude word (World / Region / City / Street) for a zoom factor `z = k / k0`. */
export function altitudeName(levels: Levels, z: number, override?: number): string {
  if (override !== undefined && levels[override]) return levels[override].name;
  return levels[altitudeLevel(levels, z)]?.name ?? "World";
}

/** Zoom path crumbs derived from the places the camera currently sits inside. */
export function focusTrail(atlas: Atlas, scopes: Scope[]): Crumb[] {
  const out: Crumb[] = [{ label: "The whole atlas", sel: null }];

  for (const s of scopes) {
    if ("areaId" in s) {
      const t = atlas.byId.get(s.areaId);

      if (t?.area) out.push({ label: t.area.title, sel: { kind: "area", id: t.id } });
    } else {
      const c = atlas.cityById.get(s.conceptId);

      if (c) out.push({ label: c.concept.title, sel: { kind: "city", id: c.id } });
    }
  }

  return out;
}

/**
 * Next camera transform when stepping out one level from `cur` (`street -> city -> area -> root`).
 * Returns `null` when the camera is already resting at the whole-atlas fit so Escape can bubble.
 */
export function stepOutTarget(
  atlas: Atlas,
  cur: Xf,
  w: number,
  h: number,
  p: Pad = NOPAD,
): Xf | null {
  if (!w || !h) return null;
  const root = targetFor(atlas, null, w, h, p);
  const [cx, cy] = worldCenter(cur, w, h, p);
  const scopes = focusOf(atlas, cx, cy, cur.k, Math.min(w, h));

  // Build enclosing place candidates from deepest to shallowest: skip the place we are
  // already framing (except stopping at a city first when deeply zoomed to street scale).
  const candidates: Selection[] = [];
  const last = scopes[scopes.length - 1];

  if (last && "conceptId" in last) {
    const citySel: Selection = { kind: "city", id: last.conceptId };
    const cityXf = targetFor(atlas, citySel, w, h, p);

    if (cur.k > cityXf.k * 1.5) candidates.push(citySel);

    // Enclosing areas from innermost to region, falling back to the city's home chain.
    const seen = new Set<string>();

    for (let i = scopes.length - 2; i >= 0; i--) {
      const s = scopes[i];

      if ("areaId" in s && !seen.has(s.areaId)) {
        seen.add(s.areaId);
        candidates.push({ kind: "area", id: s.areaId });
      }
    }

    const city = atlas.cityById.get(last.conceptId);

    for (
      let id = city?.homeId;
      id && atlas.byId.has(id);
      id = atlas.byId.get(id)!.parentId ?? undefined
    ) {
      const t = atlas.byId.get(id)!;

      if (t.area && !seen.has(id)) {
        seen.add(id);
        candidates.push({ kind: "area", id });
      }
    }
  } else if (scopes.length > 1) {
    for (let i = scopes.length - 2; i >= 0; i--) {
      const s = scopes[i];

      if ("areaId" in s) candidates.push({ kind: "area", id: s.areaId });
    }
  }

  for (const cand of candidates) {
    const next = targetFor(atlas, cand, w, h, p);

    if (next.k < cur.k * 0.92) return next;
  }

  const atRoot =
    Math.abs(cur.k / root.k - 1) < 0.05 && Math.hypot(cur.x - root.x, cur.y - root.y) < 8;

  return atRoot ? null : root;
}
