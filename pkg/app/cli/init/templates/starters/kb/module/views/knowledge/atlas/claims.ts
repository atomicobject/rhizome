// The Atlas at street level (SPEC-0145 US6 and the fidelity requirement): when the scope holds
// few enough claims (`useClaimDots` complete), every claim is a mark. A claim with a concept
// stands on its home city's rings, in the sector of its kind; one without stands in its home
// area's countryside, in a seeded slot within its footing's band, so the ground under it reads
// as terrain. Past the cap the marks are a sample (sample.ts), placed the same way, with the
// real claims of any place loaded on its own standing in for its share of the sample. Claims
// that name two concepts are the roads between their cities, and areas that share members are
// the highways between regions. Pure and kit-free so `node --test` can import it.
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
import { PLAN, UNMAPPED, planRings, type Atlas, type City, type Territory } from "./layout.ts";
import { quarterOf, quarters } from "./lens.ts";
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
  /** Claims it stands for: 1 for a claim, more for a sampled mark. */
  n: number;
  /** Its scale: the plan it stands on (or the ground round it) is `u` times `PLAN`, and its
   * symbol is drawn to match. */
  u: number;
};

/** A road: claims naming both concepts, `w` of them. */
export type Road = { a: string; b: string; w: number };

export type Street = {
  marks: ClaimMark[];
  byPath: Map<string, ClaimMark>;
  byCity: Map<string, ClaimMark[]>;
  /** What stands in each city by kind. A claim naming several concepts stands in only one. */
  kinds: Map<string, Counts>;
  /** Each city's quarters, in order: the one partition its plan, street names, hit targets
   * and counts share. Kind quarters, or neighborhoods for a city drawn split. */
  quarters: Map<string, Part[]>;
  /** Soft ground, marsh and fog under the countryside's claims. */
  patches: Patch[];
  roads: Road[];
  /** Claims a sampled mark stands for; 1 when every mark is a claim. */
  per: number;
  /** Set when the marks are a sample (past the cap): the cities and areas whose own claims
   * are loaded and drawn one by one. Everywhere else a mark stands for `per` claims. */
  real?: Only;
};

export type Only = { cities: Set<string>; areas: Set<string> };

/** The stand-in claims of a KB too big to load, one for every `per` real ones. */
export type Sample = { dots: ClaimDotVM[]; per: number };

/** Whether the street holds every claim standing in a city, each as its own mark. */
export const holds = (street: Street | null, cityId: string) =>
  !!street && (!street.real || street.real.cities.has(cityId));

/** The scale a city's own claims stand at: what is drawn when they are loaded, else what its
 * members would take. */
export const cityScale = (street: Street | null, c: City) =>
  (holds(street, c.id) ? street!.byCity.get(c.id)?.[0]?.u : undefined) ??
  planScale(c, c.concept.members);

export type Scope = { conceptId: string } | { areaId: string };

/** The places scoped reads hold whole: a concept's city, or an area's subtree with the cities
 * homed in it (every claim standing there names one of the area's concepts). */
export function onlyFor(atlas: Atlas, ...scopes: Scope[]): Only {
  const cities = new Set<string>();
  const areas = new Set<string>();
  const walk = (id: string) => {
    const t = atlas.byId.get(id);

    if (!t || areas.has(id)) return;
    areas.add(id);
    t.childIds.forEach(walk);
  };

  for (const scope of scopes)
    if ("conceptId" in scope) cities.add(scope.conceptId);
    else walk(scope.areaId);

  for (const c of atlas.cities) if (areas.has(c.homeId)) cities.add(c.id);

  return { cities, areas };
}

/** The place a camera centred on (x, y) at scale `k` has come into, for loading its claims
 * past the cap: the largest area there that fills most of the frame (`frame` is its shorter
 * side in px), else the city whose wall does. The caller decides whether it is small enough
 * to load. */
export function focusOf(atlas: Atlas, x: number, y: number, k: number, frame: number): Scope[] {
  const out: Scope[] = [];

  for (const t of [...atlas.territories].sort((a, b) => a.depth - b.depth)) {
    if (!t.area) continue;
    const pts = t.coast?.pts ?? t.cell;
    const b = boxOf([pts]);

    if (Math.max(b.x1 - b.x0, b.y1 - b.y0) * k >= 0.8 * frame && inside(pts, [x, y]))
      out.push({ areaId: t.id });
  }

  const c = atlas.cities.find(
    (c) => Math.hypot(c.x - x, c.y - y) <= c.R * 1.5 && c.R * k >= frame / 6,
  );

  return c ? [...out, { conceptId: c.id }] : out;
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

/** A plan's scale for `n` marks: full size while they fit inside the city's wall, else just
 * small enough that they do. */
export const planScale = (c: City, n: number) => Math.min(1, c.R / planRings(n).R);

/** One quarter of a city plan: a kind quarter (lens.ts), or a neighborhood when the city is
 * split (neighborhoods.ts). `pick` marks a quarter a click can select. */
export type Part = { id: string; label: string; count: number; kinds?: string[]; pick?: boolean };

/** A city split into neighborhood quarters: their fixed order, and the quarter each claim
 * stands in. */
export type Split = {
  order: { id: string; label: string; pick?: boolean }[];
  of: (d: ClaimDotVM) => string;
};

/** Quarters as sectors of the circle, in their given order from a seeded angle: each one's
 * share of what stands there, none under 7% so a small quarter still shows. */
export function arcs<P extends Part>(c: City, qs: P[]) {
  const n = qs.reduce((s, q) => s + q.count, 0) || 1;
  const shares = qs.map((q) => Math.max(q.count / n, qs.length > 1 ? 0.07 : 1));
  const tot = shares.reduce((s, v) => s + v, 0) || 1;
  let a = (hash(c.id) % 628) / 100;

  return qs.map((q, i) => {
    const a0 = a;
    a += (shares[i] / tot) * TAU;

    return { ...q, a0, end: a, mid: (a0 + a) / 2, n };
  });
}

const kindsOf = (list: ClaimDotVM[]) => {
  const n: Counts = {};

  for (const d of list) n[d.kind ?? ""] = (n[d.kind ?? ""] ?? 0) + 1;

  return n;
};

/** Claims on a city's rings, the plan drawn at scale `u`: each stands in its quarter of
 * `parts` (`of` names it), and within a quarter validated claims stand nearest the centre,
 * newest first. */
function ringUp(
  c: City,
  list: ClaimDotVM[],
  u: number,
  parts: Part[],
  of: (d: ClaimDotVM) => string,
): Map<string, Pt> {
  const out = new Map<string, Pt>();
  const live = arcs(c, parts).map((q) => ({ ...q, list: [] as ClaimDotVM[] }));

  // A claim of a quarter the counts do not know stands in the first quarter.
  for (const d of list) (live.find((g) => g.id === of(d)) ?? live[0])?.list.push(d);

  for (const g of live) {
    g.list.sort(
      (x, y) =>
        CONF(x.confidence) - CONF(y.confidence) ||
        cmp(y.createdAt ?? "", x.createdAt ?? "") ||
        cmp(x.path, y.path),
    );
    const span = g.end - g.a0,
      pad = live.length > 1 ? Math.min(0.12, span * 0.15) : 0;
    const a = g.a0;

    for (let i = 0, j = 0; i < g.list.length; j++) {
      const r = (PLAN.r0 + j * PLAN.dr) * u;
      const take = Math.min(
        Math.max(1, Math.floor(((span - pad) * r) / (PLAN.ds * u))),
        g.list.length - i,
      );

      for (let t = 0; t < take; t++) {
        const ang = a + pad / 2 + ((t + 0.5) / take) * (span - pad);
        out.set(g.list[i++].path, [c.x + Math.cos(ang) * r, c.y + Math.sin(ang) * r]);
      }
    }
  }

  return out;
}

/** A split city's quarters for the claims standing in it: its neighborhoods in their fixed
 * order, each counting the claims drawn here, the empty ones left out. */
export function splitParts(split: Split, list: ClaimDotVM[]): Part[] {
  const n = new Map<string, number>();

  for (const d of list) n.set(split.of(d), (n.get(split.of(d)) ?? 0) + 1);

  return split.order.map((o) => ({ ...o, count: n.get(o.id) ?? 0 })).filter((q) => q.count > 0);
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
    walls.every((c) => Math.hypot(p[0] - c.x, p[1] - c.y) > c.R + 6 * atlas.s);

  let slots: Pt[] = [];
  // Quarter-octave steps below 40, so one more claim rarely changes the grid.
  const fit = clamp(Math.sqrt(polyArea(own) / (1.8 * list.length)), 5 * atlas.s, 40);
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

/** Every claim as a mark, plus the roads between concepts that claims link. With `only`, the
 * claims are those of the places it names and nothing else is drawn; with `sample` as well,
 * the sample's marks stand everywhere else. A city in `split` whose own claims are drawn
 * stands them in its neighborhood quarters; a sampled one keeps its kind quarters. */
export function placeClaims(
  atlas: Atlas,
  dots: ClaimDotVM[],
  when: DateOf = (d) => d.createdAt,
  only?: Only,
  sample?: Sample,
  split?: Map<string, Split>,
): Street {
  const real = sample ? (only ?? { cities: new Set<string>(), areas: new Set<string>() }) : only;
  const inCity = new Map<string, ClaimDotVM[]>();
  const inLand = new Map<string, ClaimDotVM[]>();
  const stands = new Map<ClaimDotVM, number>();

  // A real claim stands where it belongs if that place is loaded; a sampled one, if it is not.
  const sort = (list: ClaimDotVM[], n: number, sampled: boolean) => {
    for (const d of list) {
      const c = homeCity(atlas, d);
      const home = c ? c.id : d.homeId && atlas.byId.has(d.homeId) ? d.homeId : UNMAPPED;

      if (!c && !atlas.byId.has(home)) continue;
      const loaded = !real || (c ? real.cities : real.areas).has(home);

      if (loaded === sampled) continue;
      const into = c ? inCity : inLand;
      into.set(home, [...(into.get(home) ?? []), d]);
      stands.set(d, n);
    }
  };

  sort(dots, 1, false);

  if (sample) sort(sample.dots, sample.per, true);

  const marks: ClaimMark[] = [];
  const byCity = new Map<string, ClaimMark[]>();
  const parts = new Map<string, Part[]>();
  // Sampled ground is drawn as a KB `per` times smaller would be: nearer full size.
  const landScale = (d: ClaimDotVM) => Math.min(1, atlas.s * Math.sqrt(stands.get(d) ?? 1));

  for (const c of atlas.cities) {
    const list = inCity.get(c.id);

    if (!list) continue;
    const u = planScale(c, list.length);
    // A loaded city's sectors follow the claims standing in it; a sampled one's, its counts.
    const sampled = !!real && !real.cities.has(c.id);
    const plan = sampled ? undefined : split?.get(c.id);
    const qs = plan ? splitParts(plan, list) : quarters(sampled ? c.concept.byKind : kindsOf(list));
    const at = ringUp(c, list, u, qs, plan ? plan.of : (d) => quarterOf(d.kind));
    parts.set(c.id, qs);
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
        n: stands.get(d) ?? 1,
        u,
      };
    });

    byCity.set(c.id, mine);
    marks.push(...mine);
  }

  const patches: Patch[] = [];

  for (const t of atlas.territories) {
    const list = inLand.get(t.id);

    if (!list) continue;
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
          n: stands.get(d) ?? 1,
          u: landScale(d),
        });
    }
  }

  const pairs = new Map<string, Road>();

  // Roads come from real claims only: a sampled mark names one concept.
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

  for (const [id, list] of byCity) kinds.set(id, kindsOf(list.map((m) => m.dot)));

  return {
    marks,
    byPath: new Map(marks.map((m) => [m.dot.path, m])),
    byCity,
    kinds,
    quarters: parts,
    patches,
    per: sample?.per ?? 1,
    ...(real ? { real } : {}),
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
