// The Atlas's places (SPEC-0145 US6). Top-level areas are islands on a fixed sheet, child areas
// subdivide their parent's ground, and concepts are cities in their display-home area. Every
// position comes from ids (and a top-level `pin`) plus the area tree and its concept links,
// which only a person changes. Claim counts size things; they never move them. Pure and
// kit-free so `node --test` can import it.
import type { AreaVM, ConceptVM, VaultOutline } from "../vault/model.ts";
import {
  TAU,
  boxOf,
  centroid,
  clamp,
  coastline,
  hash,
  inside,
  polar,
  polyArea,
  reach,
  relax,
  rng,
  scaleAbout,
  separate,
  voronoi,
  type Box,
  type Poly,
  type Pt,
} from "./geometry.ts";

/** The sheet the top-level territories divide, in world units. */
export const SHEET = { w: 1600, h: 1000 };

/** The id of the uncharted island that holds concepts no area links. */
export const UNMAPPED = "~unmapped";

/** Political washes for the islands, like an old atlas. */
export const TINTS: [number, number, number][] = [
  [196, 138, 62],
  [150, 104, 150],
  [84, 134, 150],
  [108, 140, 88],
  [178, 96, 72],
  [92, 128, 120],
  [140, 130, 70],
  [160, 110, 120],
];

export type Territory = {
  id: string;
  /** null for the uncharted island. */
  area: AreaVM | null;
  depth: number;
  parentId: string | null;
  childIds: string[];
  /** Its top-level ancestor (itself at the top). */
  regionId: string;
  /** Convex ground: a Voronoi cell of its parent (an island's subdivision bound at the top). */
  cell: Poly;
  /** Where its own cities stand: its cell, or its capital district when it has children. */
  own: Poly;
  label: Pt;
  /** Where its collapsed hazard symbol sits. */
  hazard: Pt;
  tint: number;
  /** Top-level only: the drawn coastline. */
  coast: { pts: Poly; path: string } | null;
};

export type City = {
  id: string;
  concept: ConceptVM;
  /** The display home: the deepest area linking it, ties to the lowest id; UNMAPPED when none. */
  homeId: string;
  regionId: string;
  x: number;
  y: number;
  /** World radius of its city plan. */
  R: number;
  /** 1 capital, 2 city, 3 town, 4 village: by member rank. */
  cls: 1 | 2 | 3 | 4;
  /** Every area that links it. */
  areaIds: string[];
};

/** A concept's subtle mark in an area that links it but is not its display home. */
export type LinkMark = { conceptId: string; areaId: string; x: number; y: number };

export type Atlas = {
  territories: Territory[];
  byId: Map<string, Territory>;
  cities: City[];
  cityById: Map<string, City>;
  links: LinkMark[];
  bounds: Box;
};

const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

/** The deepest of these areas, ties broken by the lowest id; null when none is known. */
export function displayHome(areaIds: string[], depthOf: (id: string) => number | undefined) {
  let best: string | null = null;

  for (const id of areaIds) {
    const d = depthOf(id);

    if (d === undefined) continue;
    const bd = best === null ? -1 : (depthOf(best) ?? -1);

    if (best === null || d > bd || (d === bd && id < best)) best = id;
  }

  return best;
}

/** Areas as a forest: parents first, children in id order. An area whose parent is unknown or
 * sits in a cycle is drawn at the top, so a broken tree still draws. */
function forest(areas: AreaVM[]) {
  const byId = new Map(areas.map((a) => [a.id, a]));
  const kids = new Map<string, AreaVM[]>();

  for (const a of [...areas].sort((x, y) => cmp(x.id, y.id)))
    if (a.parentId && byId.has(a.parentId) && a.parentId !== a.id)
      kids.set(a.parentId, [...(kids.get(a.parentId) ?? []), a]);
  const depth = new Map<string, number>();
  const parent = new Map<string, string | null>();

  const visit = (a: AreaVM, d: number, p: string | null) => {
    depth.set(a.id, d);
    parent.set(a.id, p);

    for (const k of kids.get(a.id) ?? []) if (!depth.has(k.id)) visit(k, d + 1, a.id);
  };

  const sorted = [...areas].sort((x, y) => cmp(x.id, y.id));

  for (const a of sorted) if (!a.parentId || !byId.has(a.parentId)) visit(a, 0, null);

  for (const a of sorted) if (!depth.has(a.id)) visit(a, 0, null);
  const children = (id: string) => (kids.get(id) ?? []).filter((k) => parent.get(k.id) === id);

  return { depth, parent, children, tops: sorted.filter((a) => parent.get(a.id) === null) };
}

const unitSeed = (id: string): Pt => {
  const next = rng(hash(id));

  return [0.1 + 0.8 * next(), 0.1 + 0.8 * next()];
};

/** Place points for `ids` inside convex `own` (and inside `land`), seeded from each id and
 * pushed apart. Ghosts (link marks) keep half the spacing. Order-free: ids are sorted first. */
function settle(
  ids: { id: string; ghost: boolean }[],
  own: Poly,
  land: Poly | null,
): Map<string, Pt> {
  const out = new Map<string, Pt>();

  if (!ids.length || own.length < 3) return out;
  const c = centroid(own);
  const inner = scaleAbout(own, c, 0.86);
  const ok = (p: Pt) => inside(inner, p) && (!land || inside(land, p));
  const items = [...ids].sort((a, b) => cmp(a.id, b.id));

  const pts: Pt[] = items.map(({ id }) => {
    const next = rng(hash(id) ^ 0x51ed270b);
    const th = next() * TAU;

    return polar(c, th, reach(inner, c, th) * (0.15 + 0.7 * Math.sqrt(next())));
  });

  const gap = clamp(0.85 * Math.sqrt(polyArea(own) / items.length), 14, 80);

  for (let round = 0; round < 40; round++) {
    for (let i = 0; i < pts.length; i++)
      for (let j = i + 1; j < pts.length; j++) {
        const want = gap * (items[i].ghost || items[j].ghost ? 0.5 : 1);

        let dx = pts[j][0] - pts[i][0],
          dy = pts[j][1] - pts[i][1];

        let d = Math.hypot(dx, dy);

        if (d >= want) continue;

        if (d < 1e-6) {
          const th = ((hash(items[j].id) % 360) * Math.PI) / 180;
          dx = Math.cos(th);
          dy = Math.sin(th);
          d = 1;
        }

        const push = (want - d) / 2;
        pts[i] = [pts[i][0] - (dx / d) * push, pts[i][1] - (dy / d) * push];
        pts[j] = [pts[j][0] + (dx / d) * push, pts[j][1] + (dy / d) * push];
      }

    for (let i = 0; i < pts.length; i++)
      for (let step = 0; step < 12 && !ok(pts[i]); step++)
        pts[i] = [pts[i][0] + (c[0] - pts[i][0]) * 0.25, pts[i][1] + (c[1] - pts[i][1]) * 0.25];
  }

  items.forEach(({ id }, i) => out.set(id, pts[i]));

  return out;
}

/** Concepts an area links, read from both sides (area.conceptIds and concept.areaIds). */
function conceptAreas(outline: VaultOutline, known: (id: string) => boolean) {
  const of = new Map<string, Set<string>>();

  const add = (c: string, a: string) => {
    if (!known(a)) return;

    if (!of.has(c)) of.set(c, new Set());
    of.get(c)!.add(a);
  };

  for (const a of outline.areas) for (const c of a.conceptIds) add(c, a.id);

  for (const c of outline.concepts) for (const a of c.areaIds) add(c.id, a);

  return of;
}

/** Member rank classes: the top 5% are capitals, the next 15% cities, the next 30% towns. */
function classes(concepts: ConceptVM[]) {
  const ranked = [...concepts].sort((a, b) => b.members - a.members || cmp(a.id, b.id));
  const n = ranked.length;
  const cls = new Map<string, 1 | 2 | 3 | 4>();
  ranked.forEach((c, i) => {
    const q = (i + 1) / n;
    cls.set(c.id, c.members <= 0 ? 4 : i === 0 || q <= 0.05 ? 1 : q <= 0.2 ? 2 : q <= 0.5 ? 3 : 4);
  });

  return cls;
}

export function buildAtlas(outline: VaultOutline): Atlas {
  const { depth, parent, children, tops } = forest(outline.areas);
  const territories: Territory[] = [];
  const byId = new Map<string, Territory>();

  const sheet: Poly = [
    [0, 0],
    [SHEET.w, 0],
    [SHEET.w, SHEET.h],
    [0, SHEET.h],
  ];

  const areasOf = conceptAreas(outline, (id) => depth.has(id));
  const homeOf = new Map<string, string>();

  for (const c of outline.concepts)
    homeOf.set(
      c.id,
      displayHome([...(areasOf.get(c.id) ?? [])], (id) => depth.get(id)) ?? UNMAPPED,
    );
  const homed = new Map<string, string[]>();

  for (const [c, h] of homeOf) homed.set(h, [...(homed.get(h) ?? []), c]);

  // Island size follows how many concepts its areas link: structure, never claim counts.
  const linked = (a: AreaVM): Set<string> =>
    new Set([...a.conceptIds, ...children(a.id).flatMap((k) => [...linked(k)])]);

  const weight = new Map(tops.map((a) => [a.id, linked(a).size]));
  const heaviest = Math.max(1, ...weight.values());

  const used = new Set<number>();

  const tintOf = (id: string) => {
    let t = hash(id) % TINTS.length;

    while (used.has(t) && used.size < TINTS.length) t = (t + 1) % TINTS.length;
    used.add(t);

    return t;
  };

  const seeds = separate(
    tops
      .map((a) =>
        a.pin ? [clamp(a.pin.x, 0.04, 0.96), clamp(a.pin.y, 0.04, 0.96)] : unitSeed(a.id),
      )
      .map(([u, v]): Pt => [u * SHEET.w, v * SHEET.h]),
  );

  const sites = relax(
    seeds,
    tops.map((a) => !!a.pin),
    sheet,
    4,
  );

  const cells = voronoi(sites, sheet);

  const add = (t: Territory) => {
    territories.push(t);
    byId.set(t.id, t);
  };

  const hazardAt = (id: string, own: Poly): Pt => {
    const c = centroid(own),
      th = ((hash(`${id}#hazard`) % 360) * Math.PI) / 180;

    return polar(c, th, reach(own, c, th) * 0.55);
  };

  // Children split the parent's ground. A parent that is the home of cities of its own keeps a
  // capital district at its centre for them.
  const subdivide = (t: Territory, bound: Poly) => {
    const kids = children(t.id);

    if (!kids.length) {
      t.own = bound;

      return;
    }

    const capital = (homed.get(t.id) ?? []).length > 0;
    const c = centroid(bound);
    const ids = [...(capital ? [t.id] : []), ...kids.map((k) => k.id)];

    const start = separate(
      ids.map((id, i) => {
        if (capital && i === 0) return c;
        const next = rng(hash(id));
        const th = next() * TAU;

        return polar(c, th, reach(bound, c, th) * (0.3 + 0.5 * Math.sqrt(next())));
      }),
    );

    const own = voronoi(
      relax(
        start,
        ids.map((_, i) => capital && i === 0),
        bound,
        3,
      ),
      bound,
    );

    t.own = capital ? own[0] : [];
    kids.forEach((k, i) => {
      const cell = own[i + (capital ? 1 : 0)];

      const kt: Territory = {
        id: k.id,
        area: k,
        depth: depth.get(k.id) ?? t.depth + 1,
        parentId: t.id,
        childIds: children(k.id).map((x) => x.id),
        regionId: t.regionId,
        cell,
        own: cell,
        label: centroid(cell),
        hazard: [0, 0],
        tint: t.tint,
        coast: null,
      };

      add(kt);
      subdivide(kt, cell);
      kt.hazard = hazardAt(kt.id, kt.own.length >= 3 ? kt.own : cell);
    });
  };

  tops.forEach((a, i) => {
    const fill = 0.58 + 0.26 * Math.sqrt((weight.get(a.id) ?? 0) / heaviest);
    const coast = coastline(a.id, cells[i], fill);
    const bound = scaleAbout(cells[i], coast.center, Math.min(0.97, fill * 1.15));

    const t: Territory = {
      id: a.id,
      area: a,
      depth: 0,
      parentId: null,
      childIds: children(a.id).map((k) => k.id),
      regionId: a.id,
      cell: bound,
      own: bound,
      label: coast.center,
      hazard: [0, 0],
      tint: tintOf(a.id),
      coast: { pts: coast.pts, path: coast.path },
    };

    add(t);
    subdivide(t, bound);
    t.hazard = hazardAt(t.id, t.own.length >= 3 ? t.own : bound);
  });

  if (homed.has(UNMAPPED)) {
    // Concepts no area links sit on an uncharted island off the west coast.
    const cell: Poly = [
      [-440, 260],
      [-60, 260],
      [-60, 740],
      [-440, 740],
    ];

    const coast = coastline(UNMAPPED, cell, 0.8);
    add({
      id: UNMAPPED,
      area: null,
      depth: 0,
      parentId: null,
      childIds: [],
      regionId: UNMAPPED,
      cell,
      own: scaleAbout(cell, coast.center, 0.8),
      label: coast.center,
      hazard: coast.center,
      tint: -1,
      coast: { pts: coast.pts, path: coast.path },
    });
  }

  // Cities and link marks, area by area.
  const ancestors = (id: string) => {
    const out = new Set<string>();

    for (let p = parent.get(id) ?? null; p && !out.has(p); p = parent.get(p) ?? null) out.add(p);

    return out;
  };

  const conceptById = new Map(outline.concepts.map((c) => [c.id, c]));
  const ghostsIn = new Map<string, string[]>();

  for (const [cid, set] of areasOf) {
    const home = homeOf.get(cid);

    if (!home || !conceptById.has(cid)) continue;
    const up = ancestors(home);

    for (const a of set)
      if (a !== home && !up.has(a)) ghostsIn.set(a, [...(ghostsIn.get(a) ?? []), cid]);
  }

  const cls = classes(outline.concepts);
  const cities: City[] = [];
  const links: LinkMark[] = [];

  for (const t of territories) {
    const own = t.own.length >= 3 ? t.own : t.cell;
    const regionCoast = byId.get(t.regionId)?.coast;
    const land = regionCoast ? scaleAbout(regionCoast.pts, centroid(regionCoast.pts), 0.9) : null;
    const homes = homed.get(t.id) ?? [];
    const ghosts = ghostsIn.get(t.id) ?? [];

    const at = settle(
      [
        ...homes.map((id) => ({ id, ghost: false })),
        ...ghosts.map((id) => ({ id: `${id}@${t.id}`, ghost: true })),
      ],
      own,
      land,
    );

    for (const id of homes) {
      const concept = conceptById.get(id)!;
      const [x, y] = at.get(id) ?? centroid(own);
      cities.push({
        id,
        concept,
        homeId: t.id,
        regionId: t.regionId,
        x,
        y,
        R: 0,
        cls: cls.get(id) ?? 4,
        areaIds: [...(areasOf.get(id) ?? [])].sort(cmp),
      });
    }

    for (const id of ghosts) {
      const [x, y] = at.get(`${id}@${t.id}`) ?? centroid(own);
      links.push({ conceptId: id, areaId: t.id, x, y });
    }
  }

  // A plan never reaches a neighbour: at most 42% of the way to the nearest city.
  for (const c of cities) {
    let nn = Infinity;

    for (const o of cities) if (o !== c) nn = Math.min(nn, Math.hypot(o.x - c.x, o.y - c.y));
    c.R = clamp(Math.min(nn * 0.42, 8 + 1.6 * Math.sqrt(Math.max(0, c.concept.members))), 5, 60);
  }

  cities.sort((a, b) => cmp(a.id, b.id));

  const coasts = territories.flatMap((t) => (t.coast ? [t.coast.pts] : []));
  const b = coasts.length ? boxOf(coasts) : { x0: 0, y0: 0, x1: SHEET.w, y1: SHEET.h };

  return {
    territories,
    byId,
    cities,
    cityById: new Map(cities.map((c) => [c.id, c])),
    links,
    bounds: { x0: b.x0 - 50, y0: b.y0 - 90, x1: b.x1 + 50, y1: b.y1 + 40 },
  };
}
