// The Atlas's places (SPEC-0145 US6). Top-level areas are islands on a sheet shaped to the frame,
// child areas subdivide their parent's ground, and concepts are cities in their display-home
// area. Every anchor comes from ids (and a top-level `pin`) plus the area tree and its concept
// links, which only a person changes: claims never move a region's site. Claim counts size
// things: an island's share of the sheet, a sub-region's share of its island, a city's walls,
// and the capes a coast throws out to keep its cities on land. Pure and kit-free so
// `node --test` can import it.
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
  shareWeights,
  voronoi,
  type Box,
  type Poly,
  type Pt,
} from "./geometry.ts";

/** The landscape sheet; `sheetFor` picks this or an equal-area squarer or portrait one. */
export const SHEET = { w: 1600, h: 1000 };

const SHEETS = [SHEET, { w: 1340, h: 1194 }, { w: 1120, h: 1428 }, { w: 1000, h: 1600 }];

/** The sheet whose shape is nearest the frame's free aspect (width / height). */
export function sheetFor(aspect = SHEET.w / SHEET.h) {
  const a = Math.log(clamp(aspect || 1.6, 0.3, 4));

  return SHEETS.reduce((best, s) =>
    Math.abs(Math.log(s.w / s.h) - a) < Math.abs(Math.log(best.w / best.h) - a) ? s : best,
  );
}

/** The id of the uncharted island that holds concepts and claims no area takes in. */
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

/** A city's plan: claims stand on rings `r0 + j·dr`, `ds` apart, in world units. */
export const PLAN = { r0: 9, dr: 8, ds: 8 };

/** Rings a city needs for `n` claims, with room for kinds to keep their own sectors. */
export function planRings(n: number) {
  let rings = 0;

  for (let cap = 0; cap < n * 1.3 + 2; rings++)
    cap += Math.max(1, Math.floor((TAU * (PLAN.r0 + rings * PLAN.dr)) / PLAN.ds));

  return { rings, R: PLAN.r0 + (Math.max(1, rings) - 1) * PLAN.dr + 7 };
}

export type Territory = {
  id: string;
  /** null for the uncharted island. */
  area: AreaVM | null;
  depth: number;
  parentId: string | null;
  childIds: string[];
  /** Its top-level ancestor (itself at the top). */
  regionId: string;
  /** Convex ground: a cell of its parent (an island's subdivision bound at the top). */
  cell: Poly;
  /** Where its own cities and claims stand: its cell, or its capital district when it has
   * children (empty when it has no cities of its own). */
  own: Poly;
  label: Pt;
  /** Where its collapsed hazard symbol sits. */
  hazard: Pt;
  tint: number;
  /** Top-level only: the drawn coastline. */
  coast: { pts: Poly; path: string } | null;
  /** Not written yet: an area with no summary. */
  unwritten: boolean;
};

export type City = {
  id: string;
  concept: ConceptVM;
  /** The display home: the deepest area linking it, ties to the lowest id; UNMAPPED when none. */
  homeId: string;
  regionId: string;
  x: number;
  y: number;
  /** World radius of its walls: room for its claims on rings. */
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
  sheet: { w: number; h: number };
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

/** World area a claim out in the countryside takes, near what the street spaces them at. */
const SLOT = 600;

/** Shares of a whole with a floor, so a small or empty place still gets ground of its own. */
const floored = (xs: number[], floor = 0.3) => {
  const mean = xs.reduce((s, v) => s + Math.max(0, v), 0) / (xs.length || 1);

  return xs.map((v) => Math.max(v, floor * mean, 1));
};

/** Place points for `ids` inside convex `own`, seeded from each id and pushed apart by their
 * radii, so city walls never meet. Order-free: ids are sorted first. */
function settle(ids: { id: string; r: number }[], own: Poly): Map<string, Pt> {
  const out = new Map<string, Pt>();

  if (!ids.length || own.length < 3) return out;
  const c = centroid(own);
  const inner = scaleAbout(own, c, 0.86);
  const items = [...ids].sort((a, b) => cmp(a.id, b.id));

  // A wall keeps inside its ground, except where the ground is too small to hold it.
  const ok = (p: Pt, r: number) =>
    inside(inner, p) &&
    [0, 1, 2, 3].every((q) =>
      inside(own, polar(p, (q * TAU) / 4, Math.min(r, 0.3 * reach(own, c, (q * TAU) / 4)))),
    );

  const pts: Pt[] = items.map(({ id }) => {
    const next = rng(hash(id) ^ 0x51ed270b);
    const th = next() * TAU;

    return polar(c, th, reach(inner, c, th) * (0.15 + 0.7 * Math.sqrt(next())));
  });

  const gap = clamp(0.5 * Math.sqrt(polyArea(own) / items.length), 16, 70);

  for (let round = 0; round < 60; round++) {
    for (let i = 0; i < pts.length; i++)
      for (let j = i + 1; j < pts.length; j++) {
        const want = items[i].r + items[j].r + gap * (items[i].r > 6 && items[j].r > 6 ? 1 : 0.3);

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
      for (let step = 0; step < 12 && !ok(pts[i], items[i].r); step++)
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

/** The atlas for an outline on the sheet nearest `aspect` (the frame's free width / height). */
export function buildAtlas(outline: VaultOutline, aspect?: number): Atlas {
  const SH = sheetFor(aspect);
  const { depth, parent, children, tops } = forest(outline.areas);
  const territories: Territory[] = [];
  const byId = new Map<string, Territory>();

  const sheet: Poly = [
    [0, 0],
    [SH.w, 0],
    [SH.w, SH.h],
    [0, SH.h],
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
  const conceptById = new Map(outline.concepts.map((c) => [c.id, c]));
  const radius = (id: string) => planRings(conceptById.get(id)?.members ?? 0).R;

  // The ground a place needs: a slot for each claim out in its countryside, plus its cities'
  // walls. Claims in cities pack tighter than claims in the open, so members alone would leave
  // a city-heavy area mostly empty.
  const homesUnder = (id: string): string[] => [
    ...(homed.get(id) ?? []),
    ...children(id).flatMap((k) => homesUnder(k.id)),
  ];

  const need = (members: number, cityIds: string[]) => {
    const inCities = cityIds.reduce((s, id) => s + (conceptById.get(id)?.members ?? 0), 0);
    const walls = cityIds.reduce((s, id) => s + Math.PI * (radius(id) + 18) ** 2, 0);

    return Math.max(0, members - inCities) + walls / SLOT;
  };

  const used = new Set<number>();

  const tintOf = (id: string) => {
    let t = hash(id) % TINTS.length;

    while (used.has(t) && used.size < TINTS.length) t = (t + 1) % TINTS.length;
    used.add(t);

    return t;
  };

  // Sites come from ids and pins only; claim counts then move the borders between them.
  const seeds = separate(
    tops
      .map((a) =>
        a.pin ? [clamp(a.pin.x, 0.04, 0.96), clamp(a.pin.y, 0.04, 0.96)] : unitSeed(a.id),
      )
      .map(([u, v]): Pt => [u * SH.w, v * SH.h]),
  );

  const sites = relax(
    seeds,
    tops.map((a) => !!a.pin),
    sheet,
    4,
  );

  const cells = voronoi(
    sites,
    sheet,
    shareWeights(sites, floored(tops.map((a) => need(a.stats.members, homesUnder(a.id)))), sheet),
  );

  const add = (t: Territory) => {
    territories.push(t);
    byId.set(t.id, t);
  };

  const hazardAt = (id: string, own: Poly): Pt => {
    const c = centroid(own),
      th = ((hash(`${id}#hazard`) % 360) * Math.PI) / 180;

    return polar(c, th, reach(own, c, th) * 0.55);
  };

  // Children split the parent's ground by the ground they need. A parent with cities or claims
  // of its own keeps a capital district at its centre for them.
  const subdivide = (t: Territory, bound: Poly) => {
    const kids = children(t.id);

    if (!kids.length) {
      t.own = bound;

      return;
    }

    const homes = homed.get(t.id) ?? [];
    // Claims filed here and in none of the children: an area's count includes its children's.
    const direct = Math.max(
      0,
      (t.area?.stats.members ?? 0) - kids.reduce((s, k) => s + k.stats.members, 0),
    );
    const capital = homes.length > 0 || direct > 0;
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

    const sitesIn = relax(
      start,
      ids.map((_, i) => capital && i === 0),
      bound,
      3,
    );

    const shares = floored([
      ...(capital ? [need(direct, homes)] : []),
      ...kids.map((k) => need(k.stats.members, homesUnder(k.id))),
    ]);

    const own = voronoi(sitesIn, bound, shareWeights(sitesIn, shares, bound, 50));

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
        unwritten: !k.summary,
      };

      add(kt);
      subdivide(kt, cell);
      kt.hazard = hazardAt(kt.id, kt.own.length >= 3 ? kt.own : cell);
    });
  };

  tops.forEach((a, i) => {
    const bound = scaleAbout(cells[i], centroid(cells[i]), 0.84);

    const t: Territory = {
      id: a.id,
      area: a,
      depth: 0,
      parentId: null,
      childIds: children(a.id).map((k) => k.id),
      regionId: a.id,
      cell: bound,
      own: bound,
      label: centroid(cells[i]),
      hazard: [0, 0],
      tint: tintOf(a.id),
      coast: null,
      unwritten: !a.summary,
    };

    add(t);
    subdivide(t, bound);
    t.hazard = hazardAt(t.id, t.own.length >= 3 ? t.own : bound);
  });

  if (homed.has(UNMAPPED) || outline.unfiled > 0) {
    // Concepts and claims no area takes in sit on an uncharted island off the west coast (the
    // south one on an upright sheet), sized by what it holds.
    const held = (homed.get(UNMAPPED) ?? []).reduce(
      (s, id) => s + (conceptById.get(id)?.members ?? 0),
      0,
    );
    const side = clamp(260 + 6 * Math.sqrt(held + outline.unfiled), 300, 520);
    const wide = SH.w >= SH.h;
    const [x0, y0] = wide ? [-side - 60, SH.h / 2 - side / 2] : [SH.w / 2 - side / 2, SH.h + 60];

    const cell: Poly = [
      [x0, y0],
      [x0 + side, y0],
      [x0 + side, y0 + side],
      [x0, y0 + side],
    ];

    add({
      id: UNMAPPED,
      area: null,
      depth: 0,
      parentId: null,
      childIds: [],
      regionId: UNMAPPED,
      cell,
      own: scaleAbout(cell, centroid(cell), 0.8),
      label: centroid(cell),
      hazard: centroid(cell),
      tint: -1,
      coast: null,
      unwritten: true,
    });
  }

  // Cities and link marks, area by area.
  const ancestors = (id: string) => {
    const out = new Set<string>();

    for (let p = parent.get(id) ?? null; p && !out.has(p); p = parent.get(p) ?? null) out.add(p);

    return out;
  };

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
    const homes = homed.get(t.id) ?? [];
    const ghosts = ghostsIn.get(t.id) ?? [];

    const at = settle(
      [
        ...homes.map((id) => ({ id, r: radius(id) })),
        ...ghosts.map((id) => ({ id: `${id}@${t.id}`, r: 4 })),
      ],
      own,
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
        R: radius(id),
        cls: cls.get(id) ?? 4,
        areaIds: [...(areasOf.get(id) ?? [])].sort(cmp),
      });
    }

    for (const id of ghosts) {
      const [x, y] = at.get(`${id}@${t.id}`) ?? centroid(own);
      links.push({ conceptId: id, areaId: t.id, x, y });
    }
  }

  // Coasts last, so each one can throw out a cape to keep its cities on land.
  for (const t of territories) {
    if (t.depth !== 0) continue;
    const mine = cities.filter((c) => c.regionId === t.id);
    const fill = t.id === UNMAPPED ? 0.8 : 0.8;
    const ground = t.id === UNMAPPED ? t.cell : cells[tops.findIndex((a) => a.id === t.id)];

    const coast = coastline(
      t.id,
      ground,
      fill,
      t.id === UNMAPPED ? 56 : 84,
      mine.map((c): [number, number, number] => [c.x, c.y, c.R + 16]),
    );

    t.coast = { pts: coast.pts, path: coast.path };
    t.label = coast.center;
  }

  cities.sort((a, b) => cmp(a.id, b.id));

  const coasts = territories.flatMap((t) => (t.coast ? [t.coast.pts] : []));
  const b = coasts.length ? boxOf(coasts) : { x0: 0, y0: 0, x1: SH.w, y1: SH.h };

  return {
    territories,
    byId,
    cities,
    cityById: new Map(cities.map((c) => [c.id, c])),
    links,
    bounds: { x0: b.x0 - 40, y0: b.y0 - 70, x1: b.x1 + 40, y1: b.y1 + 30 },
    sheet: SH,
  };
}
