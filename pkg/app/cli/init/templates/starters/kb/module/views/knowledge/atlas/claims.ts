// The Atlas at street level (SPEC-0145 US6 and the fidelity requirement): when the scope holds
// few enough claims (`useClaimDots` complete), every claim is a mark. A claim with a concept
// stands on its home city's rings, in the sector of its kind; one without stands in its home
// area's countryside, in a seeded slot within its footing's band, so the ground under it reads
// as terrain. Claims that name two concepts are the roads between their cities, and areas that
// share members are the highways between regions. Pure and kit-free so `node --test` can
// import it.
import type { ClaimDotVM, Counts, VaultOutline } from "../vault/model.ts";
import {
  TAU,
  boxOf,
  centroid,
  clamp,
  hash,
  inside,
  polyArea,
  scaleAbout,
  type Pt,
} from "./geometry.ts";
import { PLAN, UNMAPPED, type Atlas, type City, type Territory } from "./layout.ts";
import { QUARTERS, quarterOf } from "./lens.ts";
import type { Glyph } from "./symbols.tsx";

/** A claim's map symbol, by kind: works for what is known, forts for rules, flags for
 * decisions, prospects for what people want, a diamond for beliefs, a hazard for each risk,
 * crossroads for open questions. */
export type { Glyph };

const GLYPH: Record<string, Glyph> = {
  fact: "works",
  observation: "works",
  component: "works",
  "tribal-knowledge": "works",
  rule: "fort",
  principle: "fort",
  constraint: "fort",
  decision: "flag",
  "trade-off": "flag",
  check: "flag",
  need: "prospect",
  goal: "prospect",
  preference: "prospect",
  "customer-voice": "prospect",
  hypothesis: "belief",
  assumption: "belief",
  risk: "hazard",
  question: "crossroads",
};

export const glyphOf = (kind: string | null): Glyph => GLYPH[kind ?? ""] ?? "other";

import { isOpen } from "../lib/kinds.ts";

export { isOpen };

export type ClaimMark = {
  dot: ClaimDotVM;
  glyph: Glyph;
  x: number;
  y: number;
  /** The city it stands in, or null in the countryside. */
  cityId: string | null;
  /** The territory it stands in. */
  areaId: string;
  regionId: string;
  /** When it was heard: its source's date, else when it was filed. */
  when: string | null;
};

/** A road: claims naming both concepts, `w` of them. */
export type Road = { a: string; b: string; w: number };

export type Street = {
  marks: ClaimMark[];
  byPath: Map<string, ClaimMark>;
  byCity: Map<string, ClaimMark[]>;
  /** What stands in each city by kind: the one partition its plan, street names and quarters
   * share. A claim naming several concepts stands in only one of them. */
  kinds: Map<string, Counts>;
  /** Soft ground, marsh and fog under the countryside's claims. */
  patches: Patch[];
  roads: Road[];
  /** Set when only one place's claims are loaded (past the cap): the cities and areas whose
   * claims are all here. Everything else draws grouped. */
  only?: Only;
};

export type Only = { cities: Set<string>; areas: Set<string> };

/** Whether the street holds every claim standing in a city. */
export const holds = (street: Street | null, cityId: string) =>
  !!street && (!street.only || street.only.cities.has(cityId));

/** The places a scoped read holds whole: a concept's city, or an area's subtree with the
 * cities homed in it (every claim standing there names one of the area's concepts). */
export function onlyFor(atlas: Atlas, scope: { conceptId: string } | { areaId: string }): Only {
  if ("conceptId" in scope) return { cities: new Set([scope.conceptId]), areas: new Set() };
  const areas = new Set<string>();
  const walk = (id: string) => {
    const t = atlas.byId.get(id);

    if (!t || areas.has(id)) return;
    areas.add(id);
    t.childIds.forEach(walk);
  };

  walk(scope.areaId);

  return {
    cities: new Set(atlas.cities.filter((c) => areas.has(c.homeId)).map((c) => c.id)),
    areas,
  };
}

type DateOf = (d: ClaimDotVM) => string | null;

/** A claim's date for the time lens: its source's date when known, else when it was filed. */
export function dateOf(outline: Pick<VaultOutline, "sources">): DateOf {
  const day = new Map(outline.sources.map((s) => [s.id, s.date]));

  return (d) => (d.sourceId ? day.get(d.sourceId) : null) ?? d.createdAt;
}

export type PerMonth = { month: string; count: number }[];

/** Claims per month, dated by `when`: the KB's months, and each place's series keyed by area
 * id (a claim counts in every area it belongs to) and by `c:` concept id. */
export function activity(dots: ClaimDotVM[], when: DateOf) {
  const months = new Set<string>();
  const by = new Map<string, Map<string, number>>();

  const add = (key: string, m: string) => {
    const x = by.get(key) ?? by.set(key, new Map()).get(key)!;
    x.set(m, (x.get(m) ?? 0) + 1);
  };

  for (const d of dots) {
    const iso = when(d);

    if (!iso || !/^\d{4}-\d{2}/.test(iso)) continue;
    const m = iso.slice(0, 7);
    months.add(m);

    for (const a of d.areaIds) add(a, m);

    for (const c of d.conceptIds) add(`c:${c}`, m);
  }

  const series = (x: Map<string, number>): PerMonth =>
    [...x].sort((a, b) => cmp(a[0], b[0])).map(([month, count]) => ({ month, count }));

  return {
    months: [...months].sort(),
    perMonth: new Map([...by].map(([k, x]) => [k, series(x)])),
  };
}

const cmp = (a: string, b: string) => (a < b ? -1 : a > b ? 1 : 0);

const CONF = (c: string | null) =>
  c === "validated" ? 0 : c === "hypothesis" ? 1 : c === "guess" ? 2 : 3;

/** The city a claim stands in: the concept homed in its own area first, else the one with the
 * most members, ties to the lowest id. */
function homeCity(atlas: Atlas, d: ClaimDotVM): City | null {
  let best: City | null = null;

  for (const id of d.conceptIds) {
    const c = atlas.cityById.get(id);

    if (!c) continue;

    const score = (x: City) => [x.homeId === d.homeId ? 1 : 0, x.concept.members];

    if (!best) best = c;
    else {
      const [a1, a2] = score(c),
        [b1, b2] = score(best);

      if (a1 > b1 || (a1 === b1 && (a2 > b2 || (a2 === b2 && c.id < best.id)))) best = c;
    }
  }

  return best;
}

/** Claims on a city's rings: kinds take sectors in a fixed order, a sector's share follows its
 * count, and within a sector validated claims stand nearest the centre, newest first. */
function ringUp(c: City, list: ClaimDotVM[]): Map<string, Pt> {
  const out = new Map<string, Pt>();
  const groups = QUARTERS.map((q) => ({ id: q.id, list: [] as ClaimDotVM[] }));

  for (const d of list) groups.find((g) => g.id === quarterOf(d.kind))!.list.push(d);
  const live = groups.filter((g) => g.list.length);
  const n = list.length || 1;
  const shares = live.map((g) => Math.max(g.list.length / n, live.length > 1 ? 0.07 : 1));
  const tot = shares.reduce((s, v) => s + v, 0) || 1;
  let a = (hash(c.id) % 628) / 100;

  live.forEach((g, gi) => {
    g.list.sort(
      (x, y) =>
        CONF(x.confidence) - CONF(y.confidence) ||
        cmp(y.createdAt ?? "", x.createdAt ?? "") ||
        cmp(x.path, y.path),
    );
    const span = (shares[gi] / tot) * TAU,
      pad = live.length > 1 ? Math.min(0.12, span * 0.15) : 0;

    for (let i = 0, j = 0; i < g.list.length; j++) {
      const r = PLAN.r0 + j * PLAN.dr;
      const take = Math.min(
        Math.max(1, Math.floor(((span - pad) * r) / PLAN.ds)),
        g.list.length - i,
      );

      for (let t = 0; t < take; t++) {
        const ang = a + pad / 2 + ((t + 0.5) / take) * (span - pad);
        out.set(g.list[i++].path, [c.x + Math.cos(ang) * r, c.y + Math.sin(ang) * r]);
      }
    }

    a += span;
  });

  return out;
}

/** Distance from a point to a polygon's edge. */
function edgeDist(poly: Pt[], [x, y]: Pt) {
  let best = Infinity;

  for (let i = 0, j = poly.length - 1; i < poly.length; j = i++) {
    const [ax, ay] = poly[j],
      [bx, by] = poly[i];
    const dx = bx - ax,
      dy = by - ay;
    const u = clamp(((x - ax) * dx + (y - ay) * dy) / (dx * dx + dy * dy || 1), 0, 1);
    best = Math.min(best, Math.hypot(x - ax - u * dx, y - ay - u * dy));
  }

  return best;
}

/** Ground under a countryside claim: soft for a hypothesis, marsh for a guess, fog over an
 * open question. Drawn as merged patches, so the land reads as terrain. */
export type Patch = { x: number; y: number; r: number; kind: "soft" | "marsh" | "fog" };

/** Seeded slots over a territory's open ground: inside its own cell and its island's coast,
 * clear of city walls. Claims cluster by footing, so ground reads as terrain: validated claims
 * stand inland, hypotheses beyond them, guesses toward the coast, each band in its share of the
 * slots. Within its band a claim takes the free slot nearest a seeded home point, and the slot
 * pitch moves in steps, so a new claim seldom moves more than a neighbour or two. */
function countryside(atlas: Atlas, t: Territory, list: ClaimDotVM[]) {
  const out = new Map<string, Pt>();
  const patches: Patch[] = [];
  const region = atlas.byId.get(t.regionId);
  const own = t.own.length >= 3 ? t.own : t.cell;
  const coast = region?.coast
    ? scaleAbout(region.coast.pts, centroid(region.coast.pts), 0.97)
    : null;

  if (!list.length || own.length < 3) return { out, patches };
  const walls = atlas.cities.filter((c) => c.regionId === t.regionId);
  const b = boxOf([own]);
  const free = (p: Pt) =>
    inside(own, p) &&
    (!coast || inside(coast, p)) &&
    walls.every((c) => Math.hypot(p[0] - c.x, p[1] - c.y) > c.R + 6);

  let slots: Pt[] = [];
  // Quarter-octave steps below 40, so one more claim rarely changes the grid.
  const fit = clamp(Math.sqrt(polyArea(own) / (1.8 * list.length)), 5, 40);
  let g = 40 * 2 ** (-Math.ceil(4 * Math.log2(40 / fit)) / 4);

  for (let tries = 0; tries < 5; tries++, g *= 0.8) {
    slots = [];

    for (let y = b.y0 + g / 2, row = 0; y < b.y1; y += g * 0.87, row++)
      for (let x = b.x0 + g / 2 + (row % 2) * (g / 2); x < b.x1; x += g) {
        const h = hash(`${t.id}:${Math.round(x)}:${Math.round(y)}`);
        const p: Pt = [
          x + (((h & 0xff) / 255 - 0.5) * g) / 2.4,
          y + ((((h >>> 8) & 0xff) / 255 - 0.5) * g) / 2.4,
        ];

        if (free(p)) slots.push(p);
      }

    if (slots.length >= list.length * 1.25) break;
  }

  if (!slots.length) slots = [centroid(own)];

  // Inland first: the slots furthest from the coast (or the cell's edge) lead, with a seeded
  // swell so the bands run in lobes, as ground does, rather than in rings.
  const edge = coast ?? own;
  const seed = hash(`${t.id}#ground`);
  const [p1, p2, p3] = [seed & 0xff, (seed >>> 8) & 0xff, (seed >>> 16) & 0xff].map(
    (v) => (v / 255) * TAU,
  );
  const reachIn = slots.reduce((m, p) => Math.max(m, edgeDist(edge, p)), 1);
  const depth = slots.map(
    (p) =>
      edgeDist(edge, p) +
      0.45 *
        reachIn *
        (Math.sin(p[0] / 41 + p1) * Math.cos(p[1] / 33 + p2) +
          0.5 * Math.sin((p[0] - p[1]) / 27 + p3)),
  );
  const order = slots.map((_, i) => i).sort((x, y) => depth[y] - depth[x] || x - y);
  slots = order.map((i) => slots[i]);

  const n = slots.length;
  const taken = new Uint8Array(n);
  const sorted = [...list].sort(
    (x, y) => CONF(x.confidence) - CONF(y.confidence) || cmp(x.path, y.path),
  );
  const share = [0, 0, 0, 0];

  for (const d of list) share[CONF(d.confidence)]++;
  // Band edges move in steps of four slots, so one more claim seldom shifts them.
  const cut = [0, 1, 2, 3, 4].map((i) =>
    i === 4
      ? n
      : Math.min(
          n,
          4 * Math.round((share.slice(0, i).reduce((s, v) => s + v, 0) / list.length) * (n / 4)),
        ),
  );

  // The free slot nearest p among [from, to), else nearest anywhere.
  const nearest = (p: Pt, from: number, to: number) => {
    let best = -1,
      bd = Infinity;

    for (const [a, z] of [
      [from, to],
      [0, n],
    ]) {
      for (let i = a; i < Math.min(z, n); i++) {
        const dd = (slots[i][0] - p[0]) ** 2 + (slots[i][1] - p[1]) ** 2;

        if (!taken[i] && dd < bd) {
          bd = dd;
          best = i;
        }
      }

      if (best >= 0) break;
    }

    return best;
  };

  sorted.forEach((d, i) => {
    if (i >= n) {
      const s = slots[hash(d.path) % n];
      const th = ((hash(`${d.path}#j`) % 360) * Math.PI) / 180;
      out.set(d.path, [s[0] + Math.cos(th) * g * 0.3, s[1] + Math.sin(th) * g * 0.3]);

      return;
    }

    const band = CONF(d.confidence);
    const h = hash(d.path),
      v = hash(`${d.path}#home`);
    const home: Pt = [
      b.x0 + ((h % 1000) / 1000) * (b.x1 - b.x0),
      b.y0 + ((v % 1000) / 1000) * (b.y1 - b.y0),
    ];
    const at = nearest(home, cut[band], Math.max(cut[band + 1], cut[band] + 1));
    taken[at] = 1;
    out.set(d.path, slots[at]);
  });

  for (const d of list) {
    const p = out.get(d.path);

    if (!p) continue;

    if (d.confidence === "guess") patches.push({ x: p[0], y: p[1], r: g * 1.2, kind: "marsh" });
    else if (d.confidence === "hypothesis")
      patches.push({ x: p[0], y: p[1], r: g * 1.2, kind: "soft" });

    if (d.kind === "question" && isOpen(d))
      patches.push({ x: p[0], y: p[1], r: g * 1.5, kind: "fog" });
  }

  return { out, patches };
}

/** Every claim as a mark, plus the roads between concepts that claims link. */
export function placeClaims(
  atlas: Atlas,
  dots: ClaimDotVM[],
  when: DateOf = (d) => d.createdAt,
  only?: Only,
): Street {
  const inCity = new Map<string, ClaimDotVM[]>();
  const inLand = new Map<string, ClaimDotVM[]>();
  const cityOf = new Map<string, City>();

  for (const d of dots) {
    const c = homeCity(atlas, d);

    if (c) {
      cityOf.set(d.path, c);
      inCity.set(c.id, [...(inCity.get(c.id) ?? []), d]);
      continue;
    }

    const home = d.homeId && atlas.byId.has(d.homeId) ? d.homeId : UNMAPPED;

    if (!atlas.byId.has(home)) continue;
    inLand.set(home, [...(inLand.get(home) ?? []), d]);
  }

  const marks: ClaimMark[] = [];
  const byCity = new Map<string, ClaimMark[]>();

  for (const c of atlas.cities) {
    const list = inCity.get(c.id);

    if (!list || (only && !only.cities.has(c.id))) continue;
    const at = ringUp(c, list);
    const mine = list.map((d): ClaimMark => {
      const [x, y] = at.get(d.path)!;

      return {
        dot: d,
        glyph: glyphOf(d.kind),
        x,
        y,
        cityId: c.id,
        areaId: c.homeId,
        regionId: c.regionId,
        when: when(d),
      };
    });

    byCity.set(c.id, mine);
    marks.push(...mine);
  }

  const patches: Patch[] = [];

  for (const t of atlas.territories) {
    const list = inLand.get(t.id);

    if (!list || (only && !only.areas.has(t.id))) continue;
    const { out: at, patches: mine } = countryside(atlas, t, list);
    patches.push(...mine);

    for (const d of list) {
      const p = at.get(d.path);

      if (p)
        marks.push({
          dot: d,
          glyph: glyphOf(d.kind),
          x: p[0],
          y: p[1],
          cityId: null,
          areaId: t.id,
          regionId: t.regionId,
          when: when(d),
        });
    }
  }

  const pairs = new Map<string, Road>();

  for (const d of dots) {
    const cs = [...new Set(d.conceptIds.filter((id) => atlas.cityById.has(id)))].sort(cmp);

    for (let i = 0; i < cs.length; i++)
      for (let j = i + 1; j < cs.length; j++) {
        const key = `${cs[i]}|${cs[j]}`;
        const r = pairs.get(key) ?? { a: cs[i], b: cs[j], w: 0 };
        r.w++;
        pairs.set(key, r);
      }
  }

  const kinds = new Map<string, Counts>();

  for (const [id, list] of byCity) {
    const n: Counts = {};

    for (const { dot } of list) n[dot.kind ?? ""] = (n[dot.kind ?? ""] ?? 0) + 1;
    kinds.set(id, n);
  }

  return {
    marks,
    byPath: new Map(marks.map((m) => [m.dot.path, m])),
    byCity,
    kinds,
    patches,
    ...(only ? { only } : {}),
    roads: [...pairs.values()].sort((x, y) => y.w - x.w || cmp(x.a, y.a) || cmp(x.b, y.b)),
  };
}

/** A highway: the strongest ties between regions, from areas that share members. */
export type Highway = { a: string; b: string; w: number; from: Pt; to: Pt };

/** The strongest region pairs by shared members (an area's ties count for its region): at most
 * `max`, three per region, none under a quarter of the strongest, drawn between each region's
 * largest cities. */
export function highways(atlas: Atlas, outline: VaultOutline, max = 8): Highway[] {
  const regionOf = (id: string) => atlas.byId.get(id)?.regionId;
  const best = new Map<string, { a: string; b: string; w: number }>();

  for (const area of outline.areas) {
    const ra = regionOf(area.id);

    if (!ra) continue;

    for (const r of area.related) {
      const rb = regionOf(r.id);

      if (!rb || rb === ra || r.shared <= 0) continue;
      const [a, b] = ra < rb ? [ra, rb] : [rb, ra];
      const key = `${a}|${b}`;

      if ((best.get(key)?.w ?? 0) < r.shared) best.set(key, { a, b, w: r.shared });
    }
  }

  const capital = (id: string): Pt => {
    const c = atlas.cities
      .filter((x) => x.regionId === id)
      .sort((x, y) => y.concept.members - x.concept.members || cmp(x.id, y.id))[0];

    return c ? [c.x, c.y] : (atlas.byId.get(id)?.label ?? [0, 0]);
  };

  const per = new Map<string, number>();
  const out: Highway[] = [];

  const ranked = [...best.values()].sort((x, y) => y.w - x.w || cmp(x.a, y.a) || cmp(x.b, y.b));
  const floor = (ranked[0]?.w ?? 0) * 0.25;

  for (const e of ranked) {
    if (e.w < floor) break;

    if ((per.get(e.a) ?? 0) >= 3 || (per.get(e.b) ?? 0) >= 3) continue;
    per.set(e.a, (per.get(e.a) ?? 0) + 1);
    per.set(e.b, (per.get(e.b) ?? 0) + 1);
    out.push({ ...e, from: capital(e.a), to: capital(e.b) });

    if (out.length >= max) break;
  }

  return out;
}

/** A gentle arc from one point toward another, stopping `ra` and `rb` short of each end: the
 * start, control and end points of a quadratic curve. */
export function arc(p: Pt, q: Pt, ra: number, rb: number, seed: string): [Pt, Pt, Pt] {
  const dx = q[0] - p[0],
    dy = q[1] - p[1],
    d = Math.hypot(dx, dy) || 1,
    ux = dx / d,
    uy = dy / d;

  const s: Pt = [p[0] + ux * ra, p[1] + uy * ra],
    e: Pt = [q[0] - ux * rb, q[1] - uy * rb];

  const bend = (hash(seed) % 2 ? 1 : -1) * 0.13 * d;

  return [s, [(s[0] + e[0]) / 2 - uy * bend, (s[1] + e[1]) / 2 + ux * bend], e];
}
