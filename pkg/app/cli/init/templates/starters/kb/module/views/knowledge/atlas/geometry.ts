// Plane geometry for the Atlas (SPEC-0145 US6): seeded noise, convex clipping, Voronoi cells,
// Lloyd relaxation and closed B-spline coastlines. Pure and kit-free so `node --test` can
// import it; nothing here knows about areas or concepts.

export type Pt = [number, number];

export type Poly = Pt[];

export const TAU = Math.PI * 2;

export const clamp = (v: number, lo: number, hi: number) => Math.max(lo, Math.min(hi, v));

/** FNV-1a: a stable 32-bit seed from an id. */
export function hash(s: string) {
  let h = 2166136261;

  for (let i = 0; i < s.length; i++) h = Math.imul(h ^ s.charCodeAt(i), 16777619);

  return h >>> 0;
}

/** A small LCG: the same seed always yields the same sequence in [0, 1). */
export function rng(seed: number) {
  let s = seed >>> 0;

  return () => (s = (Math.imul(s, 1664525) + 1013904223) >>> 0) / 4294967296;
}

/** Keep the part of a convex polygon where ax·x + ay·y <= c. */
function clipHalf(poly: Poly, ax: number, ay: number, c: number): Poly {
  const out: Poly = [];

  for (let i = 0; i < poly.length; i++) {
    const p = poly[i],
      q = poly[(i + 1) % poly.length];

    const fp = ax * p[0] + ay * p[1] - c,
      fq = ax * q[0] + ay * q[1] - c;

    if (fp <= 0) out.push(p);

    if ((fp < 0 && fq > 0) || (fp > 0 && fq < 0)) {
      const t = fp / (fp - fq);
      out.push([p[0] + t * (q[0] - p[0]), p[1] + t * (q[1] - p[1])]);
    }
  }

  return out;
}

/** The Voronoi cell of each site inside the convex `bound`, in site order. */
export function voronoi(sites: Pt[], bound: Poly): Poly[] {
  return sites.map((p, i) => {
    let cell = bound;

    for (let j = 0; j < sites.length && cell.length; j++) {
      const q = sites[j];

      if (j === i || (q[0] === p[0] && q[1] === p[1])) continue;
      cell = clipHalf(
        cell,
        q[0] - p[0],
        q[1] - p[1],
        (q[0] ** 2 + q[1] ** 2 - p[0] ** 2 - p[1] ** 2) / 2,
      );
    }

    return cell;
  });
}

export function polyArea(poly: Poly) {
  let a = 0;

  for (let i = 0; i < poly.length; i++) {
    const p = poly[i],
      q = poly[(i + 1) % poly.length];

    a += p[0] * q[1] - q[0] * p[1];
  }

  return Math.abs(a) / 2;
}

export function centroid(poly: Poly): Pt {
  let a = 0,
    x = 0,
    y = 0;

  for (let i = 0; i < poly.length; i++) {
    const p = poly[i],
      q = poly[(i + 1) % poly.length];

    const cr = p[0] * q[1] - q[0] * p[1];
    a += cr;
    x += (p[0] + q[0]) * cr;
    y += (p[1] + q[1]) * cr;
  }

  if (Math.abs(a) > 1e-9) return [x / (3 * a), y / (3 * a)];
  const n = poly.length || 1;

  return [poly.reduce((s, p) => s + p[0], 0) / n, poly.reduce((s, p) => s + p[1], 0) / n];
}

/** Even-odd point in polygon; works for the non-convex coastlines too. */
export function inside(poly: Poly, [x, y]: Pt) {
  let hit = false;

  for (let i = 0, j = poly.length - 1; i < poly.length; j = i++) {
    const [xi, yi] = poly[i],
      [xj, yj] = poly[j];

    if (yi > y !== yj > y && x < ((xj - xi) * (y - yi)) / (yj - yi) + xi) hit = !hit;
  }

  return hit;
}

/** Distance from `c` (inside) along angle `th` to the boundary of a convex polygon. */
export function reach(poly: Poly, c: Pt, th: number) {
  const dx = Math.cos(th),
    dy = Math.sin(th);

  let best = Infinity;

  for (let i = 0; i < poly.length; i++) {
    const p = poly[i],
      q = poly[(i + 1) % poly.length];

    const ex = q[0] - p[0],
      ey = q[1] - p[1];

    const den = dx * ey - dy * ex;

    if (Math.abs(den) < 1e-12) continue;

    const wx = p[0] - c[0],
      wy = p[1] - c[1];

    const t = (wx * ey - wy * ex) / den,
      s = (wx * dy - wy * dx) / den;

    if (t > 0 && s >= -1e-9 && s <= 1 + 1e-9) best = Math.min(best, t);
  }

  return best === Infinity ? 0 : best;
}

export const scaleAbout = (poly: Poly, c: Pt, f: number): Poly =>
  poly.map((p) => [c[0] + (p[0] - c[0]) * f, c[1] + (p[1] - c[1]) * f]);

export const polar = (c: Pt, th: number, r: number): Pt => [
  c[0] + r * Math.cos(th),
  c[1] + r * Math.sin(th),
];

/** Lloyd relaxation: move each free site to its cell's centroid, `rounds` times. */
export function relax(sites: Pt[], fixed: boolean[], bound: Poly, rounds: number): Pt[] {
  let s = sites;

  for (let r = 0; r < rounds; r++) {
    const cells = voronoi(s, bound);
    s = s.map((p, i) => (fixed[i] || cells[i].length < 3 ? p : centroid(cells[i])));
  }

  return s;
}

/** Separate sites that coincide (two pins on one spot), so every cell keeps its own ground. */
export function separate(sites: Pt[]): Pt[] {
  return sites.map((p, i) => {
    const clash = sites.slice(0, i).some((q) => Math.hypot(q[0] - p[0], q[1] - p[1]) < 0.5);

    return clash ? [p[0] + 3 * i, p[1] + 2 * i] : p;
  });
}

const round1 = (v: number) => Math.round(v * 10) / 10;

/** A closed uniform B-spline through control points, as an SVG path. It stays inside the
 * convex hull of its control points, so a coast drawn inside a convex cell never leaves it. */
export function closedBasis(pts: Poly) {
  const n = pts.length;
  const at = (i: number) => pts[(i + n) % n];
  let d = "";

  for (let i = 0; i < n; i++) {
    const p0 = at(i - 1),
      p1 = at(i),
      p2 = at(i + 1),
      p3 = at(i + 2);

    if (i === 0)
      d += `M${round1((p0[0] + 4 * p1[0] + p2[0]) / 6)},${round1((p0[1] + 4 * p1[1] + p2[1]) / 6)}`;
    d +=
      `C${round1((2 * p1[0] + p2[0]) / 3)},${round1((2 * p1[1] + p2[1]) / 3)} ` +
      `${round1((p1[0] + 2 * p2[0]) / 3)},${round1((p1[1] + 2 * p2[1]) / 3)} ` +
      `${round1((p1[0] + 4 * p2[0] + p3[0]) / 6)},${round1((p1[1] + 4 * p2[1] + p3[1]) / 6)}`;
  }

  return n ? `${d}Z` : "";
}

export const polyPath = (poly: Poly) =>
  poly.length ? `M${poly.map((p) => `${round1(p[0])},${round1(p[1])}`).join("L")}Z` : "";

/** A coastline inside a convex cell: the cell seen from its centroid, scaled by `fill`, its
 * corners rounded, then roughened with seeded waves. Control points never pass 97% of the way
 * to the cell's edge, so neighbouring islands never touch. */
export function coastline(id: string, cell: Poly, fill: number, n = 72) {
  const c = centroid(cell);
  const full = Array.from({ length: n }, (_, i) => reach(cell, c, (i / n) * TAU));
  let r = full.map((d) => d * fill);

  for (let pass = 0; pass < 2; pass++)
    r = r.map((_, i) => {
      let s = 0;

      for (let k = -3; k <= 3; k++) s += r[(i + k + n) % n];

      return s / 7;
    });
  const next = rng(hash(id) ^ 0x9e3779b9);

  const waves = [
    [3, 0.05],
    [5, 0.035],
    [8, 0.022],
    [13, 0.012],
  ].map(([f, a]) => [f, a, next() * TAU]);

  const pts: Poly = r.map((ri, i) => {
    const th = (i / n) * TAU;
    let wave = 0;

    for (const [f, a, ph] of waves) wave += a * Math.sin(f * th + ph);

    return polar(c, th, Math.min(ri * (1 + wave), full[i] * 0.97));
  });

  return { pts, path: closedBasis(pts), center: c };
}

export type Box = { x0: number; y0: number; x1: number; y1: number };

export function boxOf(polys: Poly[]): Box {
  const b = { x0: Infinity, y0: Infinity, x1: -Infinity, y1: -Infinity };

  for (const poly of polys)
    for (const [x, y] of poly) {
      b.x0 = Math.min(b.x0, x);
      b.y0 = Math.min(b.y0, y);
      b.x1 = Math.max(b.x1, x);
      b.y1 = Math.max(b.y1, y);
    }

  return b;
}
