// Atlas layout and lens (SPEC-0145 US6) on synthetic outlines with generic names.
import assert from "node:assert/strict";
import test from "node:test";
import {
  activity,
  arcs,
  cityScale,
  dateOf,
  focusOf,
  glyphOf,
  highways,
  holds,
  isOpen,
  onlyFor,
  placeClaims,
} from "../../templates/starters/kb/module/views/knowledge/atlas/claims.ts";
import {
  centroid,
  inside,
  polyArea,
  shareWeights,
  spaceHits,
  voronoi,
} from "../../templates/starters/kb/module/views/knowledge/atlas/geometry.ts";
import {
  PLAN,
  SHEET,
  UNMAPPED,
  buildAtlas,
  displayHome,
  planRings,
  sheetFor,
} from "../../templates/starters/kb/module/views/knowledge/atlas/layout.ts";
import {
  badge,
  fadeOf,
  ground,
  placeLabels,
  quarters,
  windowShare,
} from "../../templates/starters/kb/module/views/knowledge/atlas/lens.ts";
import {
  SAMPLE_MARKS,
  isSample,
  perFor,
  pick,
  sampleClaims,
  wildOf,
} from "../../templates/starters/kb/module/views/knowledge/atlas/sample.ts";
import {
  ZMIN,
  altitudeName,
  fitK,
  focusTrail,
  lerpXf,
  panXfBy,
  revealPoint,
  stepOutTarget,
  targetFor,
  worldCenter,
  zoomXfAt,
} from "../../templates/starters/kb/module/views/knowledge/atlas/camera.ts";
import {
  FINDING_WITHHELD,
  RETIRED,
  UNASSIGNED,
  WITHHELD,
  lensFor,
  membersOf,
  nbView,
  splitOf,
} from "../../templates/starters/kb/module/views/knowledge/atlas/neighborhoods.ts";
import * as nbCore from "../../templates/starters/kb/module/views/knowledge/lib/neighborhoods-core.mjs";

const stats = (members, extra = {}) => ({
  members,
  byKind: { fact: members },
  byConfidence: { validated: members },
  perMonth: [],
  openRisks: 0,
  decisions: 0,
  restricted: 0,
  newSince: 0,
  changedCitations: 0,
  newSources: 0,
  ...extra,
});

function area(id, parentId, conceptIds, extra = {}) {
  return {
    id: `areas/${id}.md`,
    title: `Area ${id}`,
    parentId: parentId && `areas/${parentId}.md`,
    depth: 0,
    childIds: [],
    conceptIds: conceptIds.map((c) => `concepts/${c}.md`),
    domains: [],
    products: [],
    summary: null,
    summarizedAt: null,
    findings: [],
    stats: stats(10),
    related: [],
    tooBig: false,
    ...extra,
  };
}

const concept = (id, members, areaIds = [], extra = {}) => ({
  id: `concepts/${id}.md`,
  title: `Concept ${id}`,
  headline: null,
  members,
  byKind: { fact: members },
  byConfidence: { validated: members },
  areaIds: areaIds.map((a) => `areas/${a}.md`),
  ...extra,
});

/** Five regions, eleven sub-areas, `n` concepts spread over them, a few unmapped. */
function outline(n = 60, members = (i) => (i * 37) % 300) {
  const tops = ["north", "east", "south", "west", "centre"];
  const kids = { north: 3, east: 2, south: 0, west: 4, centre: 2 };
  const areas = [];
  const leaves = [];
  for (const t of tops) {
    areas.push(area(t, null, []));
    if (!kids[t]) leaves.push(t);
    for (let k = 0; k < kids[t]; k++) {
      areas.push(area(`${t}-${k}`, t, []));
      leaves.push(`${t}-${k}`);
    }
  }
  const concepts = [];
  for (let i = 0; i < n; i++) {
    const id = `c${String(i).padStart(3, "0")}`;
    const homes = i % 13 === 12 ? [] : [leaves[i % leaves.length]];
    if (i % 7 === 0 && homes.length) homes.push(tops[(i + 2) % tops.length]);
    concepts.push(concept(id, members(i), homes));
    for (const h of homes)
      areas.find((a) => a.id === `areas/${h}.md`).conceptIds.push(`concepts/${id}.md`);
  }
  return {
    areas,
    concepts,
    sources: [],
    total: 0,
    unfiled: 0,
    byKind: {},
    byConfidence: {},
    months: [],
    products: [],
    product: "",
  };
}

const positions = (atlas) =>
  JSON.stringify({
    t: atlas.territories.map((t) => [t.id, t.label, t.coast?.path ?? null]),
    c: atlas.cities.map((c) => [c.id, c.x, c.y]),
  });

test("voronoi cells partition the sheet and hold their sites", () => {
  const sheet = [
    [0, 0],
    [100, 0],
    [100, 60],
    [0, 60],
  ];
  const sites = [
    [10, 10],
    [80, 20],
    [50, 50],
    [30, 40],
  ];
  const cells = voronoi(sites, sheet);
  const total = cells.reduce((s, c) => s + polyArea(c), 0);
  assert.ok(Math.abs(total - 6000) < 1e-6);
  cells.forEach((c, i) => assert.ok(inside(c, sites[i])));
});

/** Each region's island still covers the spot it held: claims move borders, not places. */
const stayPut = (before, after) => {
  for (const t of before.territories.filter((x) => x.depth === 0 && x.id !== UNMAPPED))
    assert.ok(inside(after.byId.get(t.id).coast.pts, t.label), `${t.id} left its spot`);
};

test("layout is deterministic and more claims only move borders", () => {
  const a = buildAtlas(outline());
  const b = buildAtlas(outline());
  assert.equal(positions(a), positions(b));
  stayPut(a, buildAtlas(outline(60, (i) => ((i * 37) % 300) * 5 + 40)));
});

test("adding a concept leaves every region in its spot", () => {
  const before = buildAtlas(outline(60));
  const o = outline(60);
  o.concepts.push(concept("zz-new", 50, ["south"]));
  o.areas.find((x) => x.id === "areas/south.md").conceptIds.push("concepts/zz-new.md");
  stayPut(before, buildAtlas(o));
});

test("power weights pull each site toward its share of the ground, never off its own cell", () => {
  const box = [
    [0, 0],
    [100, 0],
    [100, 60],
    [0, 60],
  ];
  const share = [1, 2, 3, 4];
  const off = (cells) =>
    cells.reduce((s, c, i) => s + Math.abs(polyArea(c) - (share[i] / 10) * 6000), 0);
  for (const sites of [
    [
      [15, 15],
      [80, 15],
      [80, 48],
      [20, 45],
    ],
    [
      [20, 15],
      [75, 20],
      [55, 45],
      [25, 45],
    ],
  ]) {
    const cells = voronoi(sites, box, shareWeights(sites, share, box));
    cells.forEach((c, i) => assert.ok(inside(c, sites[i]), `site ${i} keeps its cell`));
    assert.ok(off(cells) < 0.5 * off(voronoi(sites, box)), `${off(cells)} off its shares`);
  }
});

test("regions take ground by what they hold, and a capital district keeps the region's own", () => {
  const big = area("big", null, [], { stats: stats(600) }),
    small = area("small", null, [], { stats: stats(150) }),
    other = area("other", null, [], { stats: stats(150) });
  const sized = buildAtlas({ ...outline(0), areas: [big, small, other], concepts: [] });
  const cell = (id) => polyArea(sized.byId.get(`areas/${id}.md`).cell);
  assert.ok(cell("big") > 2.5 * cell("small"), `${cell("big")} vs ${cell("small")}`);

  // 240 claims filed in the parent alone, 60 in a child that all stand in its one city.
  const parent = area("parent", null, [], { stats: stats(300), childIds: ["areas/child.md"] });
  const child = area("child", "parent", ["k"], { depth: 1, stats: stats(60) });
  const split = buildAtlas({
    ...outline(0),
    areas: [parent, child],
    concepts: [concept("k", 60, ["child"])],
  });
  const own = polyArea(split.byId.get("areas/parent.md").own);
  const kid = polyArea(split.byId.get("areas/child.md").cell);
  assert.ok(own > 2 * kid, `capital ${own} vs child ${kid}`);
});

test("the sheet follows the frame's shape and keeps its area", () => {
  assert.deepEqual(sheetFor(1.6), SHEET);
  for (const a of [0.3, 0.62, 0.8, 1.1, 1.6, 4]) {
    const s = sheetFor(a);
    assert.ok(Math.abs(s.w * s.h - SHEET.w * SHEET.h) < SHEET.w * SHEET.h * 0.01, `aspect ${a}`);
  }
  assert.ok(sheetFor(0.55).h > sheetFor(0.55).w, "a phone gets an upright sheet");
  const tall = buildAtlas(outline(), 0.6);
  assert.ok(tall.sheet.h > tall.sheet.w);
  assert.ok(tall.bounds.y1 - tall.bounds.y0 > tall.bounds.x1 - tall.bounds.x0);
});

test("a city's rings hold its claims, and more claims never shrink it", () => {
  let last = 0;
  for (const n of [0, 1, 5, 40, 200, 1000]) {
    const { rings, R } = planRings(n);
    let cap = 0;
    for (let j = 0; j < rings; j++)
      cap += Math.floor((2 * Math.PI * (PLAN.r0 + j * PLAN.dr)) / PLAN.ds);
    assert.ok(cap >= n, `${n} claims fit in ${rings} rings`);
    assert.ok(R >= last, `R grows with n`);
    last = R;
  }
});

const dot = (path, extra = {}) => ({
  path,
  title: path,
  kind: "fact",
  confidence: "validated",
  createdAt: "2026-10-01",
  sensitivity: null,
  status: null,
  sourceId: null,
  conceptIds: [],
  tags: [],
  products: [],
  areaIds: [],
  homeId: null,
  ...extra,
});

/** For each city, claims that name it; for each leaf, claims out in its countryside. */
function dotsFor(atlas, perCity = 6, perLeaf = 9) {
  const out = [];
  for (const c of atlas.cities)
    for (let i = 0; i < perCity; i++)
      out.push(
        dot(`claims/${c.id}-${i}.md`, {
          kind: ["fact", "risk", "decision", "question", "need", "rule"][i % 6],
          conceptIds: [c.id],
          homeId: c.homeId,
        }),
      );
  for (const t of atlas.territories.filter((x) => x.id !== UNMAPPED && !x.childIds.length))
    for (let i = 0; i < perLeaf; i++)
      out.push(dot(`claims/${t.id}-land-${i}.md`, { kind: i % 2 ? "risk" : "fact", homeId: t.id }));
  return out;
}

test("every claim is one mark, in its city's rings or on its area's land", () => {
  const atlas = buildAtlas(outline(40));
  const dots = dotsFor(atlas);
  const street = placeClaims(atlas, dots);
  assert.equal(street.marks.length, dots.length);
  assert.equal(new Set(street.marks.map((m) => m.dot.path)).size, dots.length);
  for (const m of street.marks) {
    if (m.cityId) {
      const c = atlas.cityById.get(m.cityId);
      assert.ok(Math.hypot(m.x - c.x, m.y - c.y) <= c.R, `${m.dot.path} inside ${c.id}`);
      continue;
    }
    const t = atlas.byId.get(m.areaId);
    assert.ok(
      inside(t.own.length >= 3 ? t.own : t.cell, [m.x, m.y]),
      `${m.dot.path} on its ground`,
    );
    assert.ok(inside(atlas.byId.get(t.regionId).coast.pts, [m.x, m.y]), `${m.dot.path} on land`);
  }
  const at = new Set(street.marks.map((m) => `${Math.round(m.x)},${Math.round(m.y)}`));
  assert.ok(at.size > dots.length * 0.95, "marks do not pile up");

  // A new claim out in the country rarely moves anyone else.
  const leaf = atlas.territories.find((t) => t.id !== UNMAPPED && !t.childIds.length);
  const more = placeClaims(atlas, [...dots, dot("claims/zz-new.md", { homeId: leaf.id })]);
  const was = new Map(street.marks.map((m) => [m.dot.path, `${m.x},${m.y}`]));
  const moved = more.marks.filter(
    (m) => was.has(m.dot.path) && was.get(m.dot.path) !== `${m.x},${m.y}`,
  );
  assert.ok(moved.length <= 2, `${moved.length} claims moved`);

  // A claim naming two cities is a road between them.
  const [p, q] = atlas.cities;
  const both = placeClaims(atlas, [dot("claims/both.md", { conceptIds: [p.id, q.id] })]);
  assert.equal(both.marks.length, 1);
  assert.deepEqual(
    both.roads.map((r) => [r.a, r.b, r.w]),
    [[p.id, q.id].sort().concat([1])].map(([a, b, w]) => [a, b, w]),
  );
});

const FOOTING = ["validated", "hypothesis", "guess"];

/** Countryside claims of mixed footing on one leaf. */
const mixed = (leaf, n, from = 0) =>
  Array.from({ length: n }, (_, i) =>
    dot(`claims/mix-${String(from + i).padStart(3, "0")}.md`, {
      homeId: leaf.id,
      confidence: FOOTING[(from + i) % 3],
      kind: (from + i) % 5 === 0 ? "question" : "fact",
    }),
  );

test("one partition of each city's claims drives its plan, street names and quarters", () => {
  const atlas = buildAtlas(outline(40));
  const street = placeClaims(atlas, dotsFor(atlas));
  for (const [id, list] of street.byCity) {
    const kinds = street.kinds.get(id);
    assert.equal(
      Object.values(kinds).reduce((s, v) => s + v, 0),
      list.length,
      `${id} counts what stands there`,
    );
    for (const m of list) assert.ok(kinds[m.dot.kind] > 0);
  }
});

test("countryside claims cluster by footing, with ground under them, and stay put", () => {
  const atlas = buildAtlas(outline(40));
  const leaf = atlas.territories.find((t) => t.id !== UNMAPPED && !t.childIds.length);
  const dots = mixed(leaf, 60);
  const street = placeClaims(atlas, dots);
  const coast = atlas.byId.get(leaf.regionId).coast.pts;
  const c = centroid(coast);
  const far = (conf) => {
    const ms = street.marks.filter((m) => m.dot.confidence === conf);
    return ms.reduce((s, m) => s + Math.hypot(m.x - c[0], m.y - c[1]), 0) / ms.length;
  };
  assert.ok(far("validated") < far("guess"), "validated inland of guesses");

  // Soft ground under hypotheses, marsh under guesses, fog over open questions only.
  const kinds = (k) => street.patches.filter((p) => p.kind === k).length;
  assert.equal(kinds("soft"), 20);
  assert.equal(kinds("marsh"), 20);
  assert.equal(kinds("fog"), dots.filter((d) => d.kind === "question").length);
  const closed = placeClaims(atlas, [{ ...dots[0], status: "answered" }]);
  assert.equal(closed.patches.filter((p) => p.kind === "fog").length, 0);

  // One more claim moves at most a few of its neighbours.
  const more = placeClaims(atlas, [...dots, ...mixed(leaf, 1, 60)]);
  const was = new Map(street.marks.map((m) => [m.dot.path, `${m.x},${m.y}`]));
  const moved = more.marks.filter(
    (m) => was.has(m.dot.path) && was.get(m.dot.path) !== `${m.x},${m.y}`,
  );
  assert.ok(moved.length <= 4, `${moved.length} claims moved`);
});

test("a crowded patch of land still places every claim, whatever its footing", () => {
  // Nearly all validated with one guess puts the guess band's edge on the last slot.
  const atlas = buildAtlas(outline(40));
  const leaves = atlas.territories.filter((t) => t.id !== UNMAPPED && !t.childIds.length);
  for (const leaf of leaves.slice(0, 4))
    for (let n = 2; n <= 160; n += 3) {
      const dots = Array.from({ length: n }, (_, i) =>
        dot(`claims/crowd-${String(i).padStart(3, "0")}.md`, {
          homeId: leaf.id,
          confidence: i === n - 1 ? "guess" : "validated",
        }),
      );
      const street = placeClaims(atlas, dots);
      assert.equal(street.marks.length, n);
      for (const m of street.marks) assert.ok(Number.isFinite(m.x + m.y), `${leaf.id} at ${n}`);
    }
});

test("a place loaded on its own draws only what it holds whole", () => {
  const atlas = buildAtlas(outline(40));
  const dots = dotsFor(atlas);
  const [city] = atlas.cities;
  const own = placeClaims(atlas, dots, undefined, onlyFor(atlas, { conceptId: city.id }));
  assert.ok(own.marks.length > 0);
  assert.ok(own.marks.every((m) => m.cityId === city.id));
  assert.ok(
    holds(own, city.id) &&
      !holds(own, atlas.cities[1].id) &&
      holds(placeClaims(atlas, dots), atlas.cities[1].id),
  );

  const region = atlas.territories.find((t) => t.depth === 0 && t.childIds.length);
  const only = onlyFor(atlas, { areaId: region.id });
  assert.ok(region.childIds.every((id) => only.areas.has(id)));
  const there = placeClaims(atlas, dots, undefined, only);
  assert.ok(there.marks.length > 0);
  assert.ok(there.marks.every((m) => only.areas.has(m.areaId)));
});

test("claims are dated by their source, else when filed, and count in every place", () => {
  const when = dateOf({ sources: [{ id: "sources/a.md", date: "2026-03-04" }] });
  const a = dot("claims/a.md", {
    sourceId: "sources/a.md",
    createdAt: "2026-11-30",
    areaIds: ["areas/north.md", "areas/north-0.md"],
    conceptIds: ["concepts/c1.md"],
  });
  const b = dot("claims/b.md", { createdAt: "2026-11-30", areaIds: ["areas/north.md"] });
  assert.equal(when(a), "2026-03-04");
  assert.equal(when(b), "2026-11-30");
  const { months, perMonth } = activity([a, b], when);
  assert.deepEqual(months, ["2026-03", "2026-11"]);
  assert.deepEqual(perMonth.get("areas/north.md"), [
    { month: "2026-03", count: 1 },
    { month: "2026-11", count: 1 },
  ]);
  assert.deepEqual(perMonth.get("areas/north-0.md"), [{ month: "2026-03", count: 1 }]);
  assert.deepEqual(perMonth.get("c:concepts/c1.md"), [{ month: "2026-03", count: 1 }]);
});

test("claims take their kind's symbol, and a risk counts whether or not it is open", () => {
  assert.equal(glyphOf("fact"), "works");
  assert.equal(glyphOf("component"), "works");
  assert.equal(glyphOf("rule"), "fort");
  assert.equal(glyphOf("question"), "crossroads");
  assert.equal(glyphOf("goal"), "prospect");
  assert.equal(glyphOf("risk"), "hazard");
  assert.equal(glyphOf("something-new"), "other");
  assert.equal(glyphOf(null), "other");
  assert.ok(isOpen({ status: null }));
  assert.ok(isOpen({ status: "open" }));
  assert.ok(!isOpen({ status: "Mitigated" }));
  assert.ok(!isOpen({ status: "resolved" }));
});

test("highways join regions that share members, strongest first and a few per region", () => {
  const o = outline(60);
  const rel = (from, to, shared) =>
    o.areas.find((a) => a.id === `areas/${from}.md`).related.push({ id: `areas/${to}.md`, shared });
  rel("north", "east", 40);
  rel("north-0", "west", 35);
  rel("centre", "west", 30);
  rel("north-1", "centre", 20);
  rel("north-2", "south", 18);
  rel("south", "east", 5);
  const atlas = buildAtlas(o);
  const ways = highways(atlas, o);
  const key = (w) =>
    `${w.a.replace(/areas\/|\.md/g, "")}-${w.b.replace(/areas\/|\.md/g, "")}:${w.w}`;
  // South–east is under a quarter of the strongest; north–south finds north at its three.
  assert.deepEqual(ways.map(key), [
    "east-north:40",
    "north-west:35",
    "centre-west:30",
    "centre-north:20",
  ]);
  assert.equal(highways(atlas, o, 2).length, 2);
  const capital = atlas.cities
    .filter((c) => c.regionId === "areas/east.md")
    .sort((x, y) => y.concept.members - x.concept.members)[0];
  assert.deepEqual(ways[0].from, [capital.x, capital.y]);
});

test("an area with no summary is not written yet; unfiled claims get the uncharted island", () => {
  const o = outline(12);
  o.areas[0].summary = "Written.";
  const atlas = buildAtlas(o);
  assert.equal(atlas.byId.get(o.areas[0].id).unwritten, false);
  assert.equal(atlas.byId.get(o.areas[1].id).unwritten, true);
  assert.ok(!atlas.byId.has(UNMAPPED), "every concept here has an area");
  assert.ok(buildAtlas({ ...o, unfiled: 5 }).byId.has(UNMAPPED));
});

test("a top-level pin is honoured and a child pin is not", () => {
  const o = outline();
  o.areas.find((x) => x.id === "areas/north.md").pin = { x: 0.1, y: 0.1 };
  o.areas.find((x) => x.id === "areas/north-0.md").pin = { x: 0.9, y: 0.9 };
  const atlas = buildAtlas(o);
  const north = atlas.byId.get("areas/north.md");
  assert.ok(
    inside(north.coast.pts, [0.1 * SHEET.w, 0.1 * SHEET.h]),
    "pinned island covers its pin",
  );
  const child = atlas.byId.get("areas/north-0.md");
  assert.ok(
    inside(north.coast.pts, centroid(child.cell)) || inside(north.cell, centroid(child.cell)),
    "child stays inside its parent",
  );
});

test("islands never overlap and cities stand on their home ground", () => {
  const atlas = buildAtlas(outline(120));
  const islands = atlas.territories.filter((t) => t.coast);
  for (const p of islands)
    for (const q of islands)
      if (p !== q)
        assert.ok(!q.coast.pts.some((pt) => inside(p.coast.pts, pt)), `${p.id} / ${q.id}`);
  for (const c of atlas.cities) {
    const home = atlas.byId.get(c.homeId);
    const region = atlas.byId.get(c.regionId);
    assert.ok(inside(region.coast.pts, [c.x, c.y]), `${c.id} on land`);
    assert.ok(
      inside(home.own.length >= 3 ? home.own : home.cell, [c.x, c.y]),
      `${c.id} in ${c.homeId}`,
    );
  }
});

test("a concept in several areas draws once in its display home, with link marks elsewhere", () => {
  assert.equal(
    displayHome(["b", "a", "c"], (id) => ({ a: 1, b: 1, c: 0 })[id]),
    "a",
  );
  assert.equal(
    displayHome([], () => 0),
    null,
  );
  const atlas = buildAtlas(outline());
  const shared = atlas.cities.find((c) => c.areaIds.length > 1);
  assert.ok(shared, "fixture has a shared concept");
  assert.equal(atlas.cities.filter((c) => c.id === shared.id).length, 1);
  assert.equal(
    shared.homeId,
    displayHome(shared.areaIds, (id) => atlas.byId.get(id)?.depth),
  );
  assert.ok(atlas.links.some((l) => l.conceptId === shared.id && l.areaId !== shared.homeId));
  assert.ok(atlas.byId.has(UNMAPPED), "unlinked concepts get the uncharted island");
  assert.ok(atlas.cities.some((c) => c.homeId === UNMAPPED));
});

test("labels never repeat a name and never overlap", () => {
  const at = (key, text, x, rank) => ({
    key,
    lines: [text],
    x,
    y: 50,
    size: 13,
    rank,
    anchors: [{ dx: 0, dy: 0, h: "c", v: "m" }],
  });
  const placed = placeLabels([
    at("a", "Concept twin", 100, 2),
    at("b", "Concept twin", 400, 1),
    at("c", "Other", 410, 3),
  ]);
  assert.deepEqual(
    placed.map((p) => p.key),
    ["b"],
  );

  // A later pass that shares the names never repeats one.
  const names = new Set();
  placeLabels([at("a", "Concept twin", 100, 1)], [], undefined, undefined, names);
  assert.deepEqual(
    placeLabels([at("b", "Concept twin", 400, 1)], [], undefined, undefined, names),
    [],
  );
});

test("a forced name takes the spot that covers least", () => {
  const anchors = [
    { dx: 0, dy: 0, h: "c", v: "m" },
    { dx: 0, dy: 30, h: "c", v: "m" },
  ];
  const [placed] = placeLabels(
    [{ key: "a", lines: ["Forced"], x: 100, y: 50, size: 13, rank: 0, force: true, anchors }],
    [
      { x0: 0, y0: 30, x1: 200, y1: 70 },
      { x0: 0, y0: 85, x1: 90, y1: 95 },
    ],
  );
  assert.ok(placed.y0 > 70, `placed at ${placed.y0}`);
});

test("quarters, ground, time lens and badge", () => {
  assert.deepEqual(
    quarters({ fact: 3, observation: 2, risk: 4, question: 1, custom: 2 }).map((q) => [
      q.id,
      q.count,
    ]),
    [
      ["known", 5],
      ["risks", 4],
      ["open", 1],
      ["other", 2],
    ],
  );
  const g = ground({ validated: 2, hypothesis: 4, guess: 4 });
  assert.equal(g.n, 10);
  assert.ok(g.marsh > 0.5);
  const pm = [
    { month: "2026-01", count: 10 },
    { month: "2026-02", count: 30 },
  ];
  assert.equal(windowShare(pm, { from: null, to: null }), null);
  assert.equal(windowShare(pm, { from: "2026-02", to: null }), 0.75);
  assert.equal(fadeOf(null), 1);
  assert.ok(fadeOf(0) < fadeOf(0.1));
  const now = new Date(2026, 11, 6);
  const a = area("x", null, [], {
    summary: "Text.",
    summarizedAt: "2026-12-06T09:00:00Z",
    stats: stats(10, { newSince: 214 }),
  });
  assert.equal(badge(a, now).text, "Summarized Dec 6, 214 newer claims");
  assert.equal(
    badge({ ...a, summarizedAt: "2025-03-02" }, now).text,
    "Summarized Mar 2, 2025, 214 newer claims",
  );
  assert.equal(badge({ ...a, summary: null }, now).text, "Not summarized yet");
});

// ---- past the cap: a smaller scale, sampled marks, and places loaded on their own

/** An outline whose concepts hold `per` claims each, with the areas' own counts to match. */
function sized(n, per) {
  const o = outline(n, () => per);
  const under = (id) => [
    id,
    ...o.areas.filter((a) => a.parentId === id).flatMap((a) => under(a.id)),
  ];
  for (const a of o.areas) {
    const ids = new Set(under(a.id).flatMap((id) => o.areas.find((x) => x.id === id).conceptIds));
    const members = [...ids].reduce((s, id) => s + o.concepts.find((c) => c.id === id).members, 0);
    a.stats = stats(members, { byKind: { fact: members, risk: 0 } });
  }
  o.total = n * per;
  return o;
}

const apart = (atlas) =>
  atlas.cities.every((a, i) =>
    atlas.cities.every((b, j) => j <= i || Math.hypot(a.x - b.x, a.y - b.y) >= a.R + b.R - 1e-6),
  );

test("a KB that fits the sheet keeps full scale; a larger one shrinks its world and deepens the zoom", () => {
  const small = buildAtlas(sized(20, 30));
  assert.equal(small.s, 1);
  assert.deepEqual(
    small.levels.map((l) => l.z),
    [1, 2.4, 7, 20],
  );
  assert.equal(small.zmax, 40);

  const o = sized(200, 250);
  const big = buildAtlas(o);
  assert.ok(big.s < 0.5, `scale ${big.s}`);
  // A city's wall is its claims' rings at the atlas's scale.
  const c = big.cities.find((x) => x.concept.members === 250);
  assert.ok(Math.abs(c.R - big.s * planRings(250).R) < 1e-9);
  assert.ok(apart(big), "no two city walls overlap");
  assert.ok(Math.abs(big.levels[3].z - 20 / big.s) < 1e-9);
  assert.ok(big.levels[2].z > 7 && big.levels[2].z <= big.levels[3].z / 2);
  assert.equal(big.zmax, 2 * big.levels[3].z);
  // More claims never grow the world: the scale only falls.
  assert.ok(buildAtlas(sized(200, 500)).s < big.s);
});

test("each region's two largest cities lead it, and each area's largest leads that area", () => {
  const atlas = buildAtlas(outline(60));
  for (const region of atlas.territories.filter((t) => t.depth === 0)) {
    const here = atlas.cities
      .filter((c) => c.regionId === region.id && c.concept.members > 0)
      .sort((a, b) => b.concept.members - a.concept.members);
    if (!here.length) continue;
    assert.equal(here.filter((c) => c.lead === 0).length, 1);
    assert.equal(here[0].lead, 0);
    assert.ok(here.filter((c) => c.lead === 1).length <= 1);
  }
  for (const c of atlas.cities.filter((x) => x.lead === 2))
    assert.ok(
      atlas.cities.every(
        (o) => o.homeId !== c.homeId || o === c || o.concept.members <= c.concept.members,
      ),
    );
});

test("a mark stands for 1, 2, 5, 10, 20... claims: the fewest that keep the map to its budget", () => {
  assert.equal(perFor(1200, 5000), 1);
  assert.equal(perFor(1200, 0), 1);
  assert.equal(perFor(6000, 5000), 5);
  assert.equal(perFor(49640, 5000), 20);
  assert.equal(perFor(1_000_000, 5000), 500);
  for (const total of [5001, 12_000, 49_640, 333_333])
    assert.ok(total / perFor(total, 5000) <= SAMPLE_MARKS);
});

test("a sample keeps each cell's share, to within one mark, and never changes", () => {
  const counts = [0, 3, 41, 7, 0, 120, 19, 1];
  for (const per of [1, 5, 20]) {
    const picked = pick(counts, per, "seed");
    assert.deepEqual(picked, pick(counts, per, "seed"));
    const total = counts.reduce((s, n) => s + n, 0);
    assert.ok(Math.abs(picked.length - total / per) <= 1);
    counts.forEach((n, i) => {
      const got = picked.filter((x) => x === i).length;
      assert.ok(got >= Math.floor(n / per) && got <= Math.ceil(n / per), `cell ${i}: ${got}`);
    });
  }
  assert.deepEqual(pick([4, 0, 2], 1, "x"), [0, 0, 0, 0, 2, 2]);
});

test("sampled claims carry their place's kinds and footings, and its share of open risks", () => {
  const o = {
    areas: [
      area("north", null, ["a"], {
        stats: stats(1400, { byKind: { fact: 1000, risk: 400 }, openRisks: 100 }),
      }),
    ],
    concepts: [
      concept("a", 1000, ["north"], {
        byKind: { fact: 600, risk: 400 },
        byConfidence: { validated: 500, guess: 500 },
      }),
    ],
  };
  const wild = wildOf([
    { values: [["areas/north.md"], ["wild"], ["question"], ["hypothesis"]], count: 300 },
    { values: [["areas/north.md"], ["wild"], ["fact"], []], count: 100 },
    { values: [[], ["wild"], ["fact"], ["validated"]], count: 40 },
  ]);
  assert.deepEqual(wild.get("areas/north.md"), {
    question: { hypothesis: 300 },
    fact: { "": 100 },
  });

  const dots = sampleClaims(o, () => "areas/north.md", wild, 20);
  assert.ok(dots.every(isSample) && !isSample(dot("claims/x.md")));
  assert.equal(new Set(dots.map((d) => d.path)).size, dots.length);
  const city = dots.filter((d) => d.conceptIds.length);
  assert.equal(city.length, 50);
  assert.equal(city.filter((d) => d.kind === "risk").length, 20);
  assert.equal(city.filter((d) => d.confidence === "guess").length, 25);
  // A quarter of the area's risks are open, so a quarter of the sampled ones are.
  assert.equal(city.filter((d) => d.kind === "risk" && isOpen(d)).length, 5);
  const land = dots.filter((d) => !d.conceptIds.length);
  assert.equal(land.filter((d) => d.homeId === "areas/north.md").length, 20);
  assert.equal(land.filter((d) => d.kind === "question").length, 15);
  assert.equal(land.filter((d) => d.homeId === null).length, 2);
  // Without the countryside read, the cities still draw.
  assert.equal(sampleClaims(o, () => null, null, 20).length, 50);
});

test("a sampled atlas places its sample like claims, and a loaded place shows its own instead", () => {
  const o = sized(200, 250);
  const atlas = buildAtlas(o);
  const leaf = atlas.territories.find((t) => t.depth === 1 && !t.childIds.length);
  const wild = new Map([[leaf.id, { fact: { validated: 400 } }]]);
  const per = perFor(o.total, 5000);
  const sample = { dots: sampleClaims(o, (id) => atlas.cityById.get(id).homeId, wild, per), per };

  const all = placeClaims(atlas, [], undefined, undefined, sample);
  assert.equal(all.per, per);
  assert.equal(all.marks.length, sample.dots.length);
  assert.ok(all.marks.every((m) => m.n === per && isSample(m.dot)));
  assert.ok(!holds(all, atlas.cities[0].id), "no city's own claims are loaded");
  // Marks keep inside their city's wall and on their area's ground, at any scale.
  for (const m of all.marks) {
    const c = m.cityId && atlas.cityById.get(m.cityId);
    if (c) assert.ok(Math.hypot(m.x - c.x, m.y - c.y) <= c.R + 1e-6, `${m.dot.path} off its plan`);
    else assert.ok(inside(atlas.byId.get(m.areaId).cell, [m.x, m.y]));
    assert.ok(m.u > 0 && m.u <= 1);
  }
  assert.equal(all.marks.filter((m) => !m.cityId && m.areaId === leaf.id).length, 400 / per);

  // One city loaded on its own: its claims stand at the atlas's scale, each its own mark.
  const city = atlas.cities.find((c) => c.concept.members === 250);
  const own = Array.from({ length: 250 }, (_, i) =>
    dot(`claims/own-${i}.md`, { conceptIds: [city.id], homeId: city.homeId }),
  );
  const elsewhere = dot("claims/elsewhere.md", { conceptIds: [atlas.cities.at(-1).id] });
  const mixed = placeClaims(
    atlas,
    [...own, elsewhere],
    undefined,
    onlyFor(atlas, { conceptId: city.id }),
    sample,
  );
  assert.ok(holds(mixed, city.id) && !holds(mixed, atlas.cities.at(-1).id));
  const there = mixed.byCity.get(city.id);
  assert.equal(there.length, 250);
  assert.ok(there.every((m) => m.n === 1 && !isSample(m.dot)));
  assert.ok(there.every((m) => Math.hypot(m.x - city.x, m.y - city.y) <= city.R + 1e-6));
  assert.ok(Math.abs(there[0].u - atlas.s) < 1e-9);
  assert.ok(Math.abs(cityScale(mixed, city) - atlas.s) < 1e-9);
  assert.ok(
    !mixed.byPath.has("claims/elsewhere.md"),
    "a claim outside the loaded place is not drawn",
  );
  assert.equal(mixed.marks.length, all.marks.length - all.byCity.get(city.id).length + 250);
});

test("the camera's focus is the places it has come into, widest first", () => {
  const atlas = buildAtlas(sized(200, 250));
  const city = atlas.cities.find((c) => atlas.byId.get(c.homeId).depth === 1);
  assert.deepEqual(focusOf(atlas, city.x, city.y, 0.8, 800), []);

  const close = focusOf(atlas, city.x, city.y, 800 / (4 * city.R), 800);
  assert.deepEqual(close.at(-1), { conceptId: city.id });
  const home = atlas.byId.get(city.homeId);
  assert.deepEqual(close.slice(0, -1), [{ areaId: home.regionId }, { areaId: home.id }]);
});

test("camera zoom, pan and interpolation pin the focal point and clamp to [ZMIN, atlas.zmax]", () => {
  const atlas = buildAtlas(sized(200, 250));
  const w = 1200,
    h = 800;
  const k0 = fitK(atlas.bounds, w, h);
  const start = targetFor(atlas, null, w, h);

  // Zooming about an off-center pointer keeps the world point under that pointer fixed.
  const px = 370,
    py = 240;
  const wx = (px - start.x) / start.k;
  const wy = (py - start.y) / start.k;
  const zoomed = zoomXfAt(start, px, py, 3.5, k0 * ZMIN, k0 * atlas.zmax);
  assert.ok(Math.abs((px - zoomed.x) / zoomed.k - wx) < 1e-9);
  assert.ok(Math.abs((py - zoomed.y) / zoomed.k - wy) < 1e-9);

  // Every intermediate frame of lerpXf keeps the focal point pinned too.
  for (const e of [0, 0.25, 0.5, 0.75, 1]) {
    const mid = lerpXf(start, zoomed, e);
    assert.ok(Math.abs((px - mid.x) / mid.k - wx) < 1e-9, `x drift at e=${e}`);
    assert.ok(Math.abs((py - mid.y) / mid.k - wy) < 1e-9, `y drift at e=${e}`);
  }
  assert.ok(Math.abs(lerpXf(start, zoomed, 0.5).k - Math.sqrt(start.k * zoomed.k)) < 1e-9);

  // Zoom clamps cleanly within [k0 * ZMIN, k0 * atlas.zmax], preserving deep 50k zoom.
  assert.ok(atlas.zmax > 40);
  const minZoom = zoomXfAt(start, px, py, 1e-4, k0 * ZMIN, k0 * atlas.zmax);
  const maxZoom = zoomXfAt(start, px, py, 1e6, k0 * ZMIN, k0 * atlas.zmax);
  assert.ok(Math.abs(minZoom.k - k0 * ZMIN) < 1e-9);
  assert.ok(Math.abs(maxZoom.k - k0 * atlas.zmax) < 1e-9);

  // Pure pan interpolates linearly without changing k.
  const panned = panXfBy(start, 80, -40);
  assert.equal(panned.k, start.k);
  assert.deepEqual(lerpXf(start, panned, 0.5), {
    k: start.k,
    x: start.x + 40,
    y: start.y - 20,
  });
});

test("changing guide limits never reverses a zoom gesture or snaps to the new boundary", () => {
  const base = { k: 10, x: 0, y: 0 };
  assert.equal(zoomXfAt(base, 0, 0, 1.4, 1, 5).k, 10);
  assert.equal(zoomXfAt(base, 0, 0, 0.9, 1, 5).k, 9);
  assert.equal(zoomXfAt(base, 0, 0, 0.8, 15, 30).k, 10);
  assert.equal(zoomXfAt(base, 0, 0, 1.2, 15, 30).k, 12);
});

test("opening a field guide only pans when it obscures the picked point and preserves zoom", () => {
  const close = { k: 3, x: -100, y: -140 };
  const side = { x0: 570, y0: 0, x1: 900, y1: 680 };
  const sheet = { x0: 0, y0: 440, x1: 900, y1: 680 };

  assert.deepEqual(revealPoint(close, [150, 200], side), close);
  assert.deepEqual(revealPoint(close, [230, 160], side), { k: 3, x: -136, y: -140 });
  assert.deepEqual(revealPoint(close, [150, 160], sheet), close);
  assert.deepEqual(revealPoint(close, [230, 200], sheet), { k: 3, x: -100, y: -176 });
});

test("altitudeName follows atlas.levels at any scale and respects selection override", () => {
  const small = buildAtlas(sized(20, 30));
  assert.equal(altitudeName(small.levels, 1), "World");
  assert.equal(altitudeName(small.levels, 2.4), "Region");
  assert.equal(altitudeName(small.levels, 7), "City");
  assert.equal(altitudeName(small.levels, 20), "Street");
  assert.equal(altitudeName(small.levels, 1, 2), "City");

  const big = buildAtlas(sized(200, 250));
  assert.equal(altitudeName(big.levels, big.levels[2].z), "City");
  assert.equal(altitudeName(big.levels, big.levels[3].z), "Street");
});

test("stepOutTarget walks street -> city -> area -> root monotonically and returns null at root", () => {
  const atlas = buildAtlas(outline(60));
  const w = 1200,
    h = 800;
  const root = targetFor(atlas, null, w, h);
  assert.equal(stepOutTarget(atlas, root, w, h), null, "already at root");

  // Pick a city inside a nested sub-area so the chain has city -> sub-area -> region -> root.
  const city = atlas.cities.find((c) => atlas.byId.get(c.homeId)?.depth === 1);
  assert.ok(city);
  const home = atlas.byId.get(city.homeId);
  const region = atlas.byId.get(home.regionId);

  const cityXf = targetFor(atlas, { kind: "city", id: city.id }, w, h);
  const streetXf = zoomXfAt(cityXf, w / 2, h / 2, 2.5, root.k * ZMIN, root.k * atlas.zmax);

  // Focus trail reflects the camera's enclosing places.
  const [scx, scy] = worldCenter(cityXf, w, h);
  const trail = focusTrail(atlas, focusOf(atlas, scx, scy, cityXf.k, Math.min(w, h)));
  assert.equal(trail[0].label, "The whole atlas");
  assert.equal(trail.at(-1).label, city.concept.title);

  // Repeated step-outs strictly zoom out until reaching root, then return null.
  const chain = [];
  let cur = streetXf;
  for (let i = 0; i < 6; i++) {
    const next = stepOutTarget(atlas, cur, w, h);
    if (!next) break;
    assert.ok(next.k < cur.k, `step ${i} strictly zooms out (${next.k} < ${cur.k})`);
    chain.push(next);
    cur = next;
  }
  assert.ok(chain.length >= 2, `expected multi-level step-out, got ${chain.length}`);
  assert.ok(Math.abs(cur.k / root.k - 1) < 1e-6, "final step lands on root fit");
  assert.equal(stepOutTarget(atlas, cur, w, h), null, "subsequent Escape bubbles");

  // Stepping out directly from a region lands on root.
  const regionXf = targetFor(atlas, { kind: "area", id: region.id }, w, h);
  const afterRegion = stepOutTarget(atlas, regionXf, w, h);
  assert.ok(afterRegion);
  assert.ok(Math.abs(afterRegion.k / root.k - 1) < 1e-6);
});

// ---- Neighborhood quarters (SPEC-0146 US4): the city-scoped read's result drawn on the plan.

const T0 = "2026-11-15T00:00:00Z";
const BEFORE = "2026-11-01T00:00:00Z";
const LATER = "2026-12-01T00:00:00Z";
const kbOf = (path) => path.split("/").pop().replace(/\.md$/, "");

/** A member row of the city read for a drawn claim. */
const rowOf = (d, extra = {}) => ({
  path: d.path,
  kbId: kbOf(d.path),
  headline: d.title,
  kind: d.kind,
  confidence: d.confidence,
  createdAt: BEFORE,
  updatedAt: BEFORE,
  sensitivity: d.sensitivity,
  products: [],
  tags: [],
  supersededBy: [],
  memberConcepts: d.conceptIds.map((path) => ({ path })),
  ...extra,
});

const nbNote = (concept, slug, kbId, members, body = "", extra = {}) =>
  nbCore.neighborhoodFromRow({
    path: `neighborhoods/x/${slug}.md`,
    kbId,
    title: slug[0].toUpperCase() + slug.slice(1),
    concept: { path: concept },
    members,
    content: body,
    ...extra,
  });

/** The city read's result, as `readConceptNeighborhoods` returns it. */
const cityRead = (concept, notes, rows, extra = {}) => ({
  ...nbCore.computeCity({ concept: { path: concept }, neighborhoods: notes, rows, ...extra }),
  notes,
  rows,
});

const KINDS = ["fact", "risk", "decision", "question", "need", "rule"];

/** City P with two neighborhoods, two unassigned claims, a withdrawn claim drawn there, and a
 * claim naming P and Q that is drawn in Q (its own area is Q's home). */
function splitFixture(extraMembers = 0) {
  const atlas = buildAtlas(outline(40));
  const [P, Q] = [atlas.cities[0], atlas.cities.find((c) => c.homeId !== atlas.cities[0].homeId)];
  const claim = (id, extra = {}) =>
    dot(`claims/${id}.md`, { conceptIds: [P.id], homeId: P.homeId, ...extra });
  const dots = [
    ...Array.from({ length: 10 + extraMembers }, (_, i) =>
      claim(`a-${i}`, { kind: KINDS[i % 6], confidence: i % 3 ? "hypothesis" : "validated" }),
    ),
    claim("m-1", { conceptIds: [P.id, Q.id], homeId: Q.homeId }),
    claim("u-1"),
    claim("u-2", { kind: "risk" }),
    claim("w-1"),
  ];
  const rows = dots.map((d) => rowOf(d, kbOf(d.path) === "w-1" ? { withdrawnAt: BEFORE } : {}));
  const alpha = ["a-0", "a-1", "a-2", "a-3", "a-4", "m-1"];
  const beta = ["a-5", "a-6", "a-7", "a-8", "a-9", "w-1"];

  for (let i = 10; i < 10 + extraMembers; i++) alpha.push(`a-${i}`);
  const notes = [
    nbNote(P.id, "alpha", "nbhd-aaaaaaaaaaaa", alpha),
    nbNote(P.id, "beta", "nbhd-bbbbbbbbbbbb", beta),
  ];

  return { atlas, P, Q, dots, rows, notes, city: cityRead(P.id, notes, rows) };
}

/** Which part a mark's angle falls in. */
const partAt = (c, parts, m) => {
  const ang = Math.atan2(m.y - c.y, m.x - c.x);

  return arcs(c, parts).find((q) => {
    const span = q.end - q.a0;
    const off = (((ang - q.a0) % (2 * Math.PI)) + 2 * Math.PI) % (2 * Math.PI);

    return off < span;
  })?.id;
};

test("a split city stands its drawn claims in neighborhood quarters, in a fixed hash order", () => {
  const { atlas, P, Q, dots, city } = splitFixture();
  const split = splitOf(city);
  const street = placeClaims(
    atlas,
    dots,
    undefined,
    undefined,
    undefined,
    new Map([[P.id, split]]),
  );
  const parts = street.quarters.get(P.id);
  const order = nbCore.sectorOrder(city.neighborhoods).map((n) => n.id);

  // Neighborhoods in sectorOrder, then Unassigned, then the drawn claim that is no member.
  assert.deepEqual(
    parts.map((q) => q.id),
    [...order, UNASSIGNED, RETIRED],
  );
  assert.deepEqual(
    city.neighborhoods.map((n) => n.id),
    order,
    "computeCity already returns sectorOrder",
  );
  // One partition drives positions, names, hit targets and counts.
  const byCity = street.byCity.get(P.id);

  for (const m of byCity) {
    assert.equal(partAt(P, parts, m), split.of(m.dot), `${m.dot.path} stands in its quarter`);
    assert.equal(m.glyph, glyphOf(m.dot.kind), "each mark keeps its kind glyph");
  }
  assert.equal(
    parts.reduce((s, q) => s + q.count, 0),
    byCity.length,
  );
  assert.ok(parts.filter((q) => q.id !== RETIRED).every((q) => q.pick));
  assert.ok(!parts.find((q) => q.id === RETIRED).pick);

  // Display-home counts on the plan vs all eligible members in the panel: the claim naming P
  // and Q is drawn in Q, yet counts as one of Alpha's members.
  const alpha = city.neighborhoods.find((n) => n.title === "Alpha");
  const beta = city.neighborhoods.find((n) => n.title === "Beta");
  const drawn = (id) => parts.find((q) => q.id === id).count;

  assert.equal(alpha.memberCount, 6);
  assert.equal(drawn(alpha.id), 5);
  assert.ok(street.byCity.get(Q.id).some((m) => m.dot.path === "claims/m-1.md"));
  assert.equal(membersOf(city, alpha.id).length, 6, "the panel pages every eligible member");
  assert.ok(membersOf(city, alpha.id).some((r) => r.path === "claims/m-1.md"));
  // A withdrawn claim listed in Beta is no member: it counts nowhere but stands apart.
  assert.equal(beta.memberCount, 5);
  assert.equal(drawn(beta.id), 5);
  assert.equal(drawn(RETIRED), 1);
  assert.equal(
    Object.values(beta.kinds).reduce((t, v) => t + v, 0),
    5,
    "kind counts cover its eligible members",
  );

  // The Unassigned quarter counts what computeCity calls unassigned.
  assert.equal(city.unassignedCount, 2);
  assert.equal(drawn(UNASSIGNED), city.unassignedCount);
  assert.deepEqual(
    membersOf(city, UNASSIGNED).map((r) => r.kbId),
    ["u-1", "u-2"],
  );

  // More claims change spans, never the order.
  const more = splitFixture(9);
  const grown = placeClaims(
    more.atlas,
    more.dots,
    undefined,
    undefined,
    undefined,
    new Map([[more.P.id, splitOf(more.city)]]),
  ).quarters.get(more.P.id);

  assert.deepEqual(
    grown.map((q) => q.id),
    parts.map((q) => q.id),
  );
  const span = (qs, id) => {
    const q = arcs(P, qs).find((x) => x.id === id);

    return q.end - q.a0;
  };

  assert.ok(
    span(grown, alpha.id) > span(parts, alpha.id),
    "a fuller quarter takes more of the circle",
  );
});

test("the By kind lens keeps the SPEC-0145 kind quarters; a city without neighborhoods never splits", () => {
  const { atlas, P, dots, city } = splitFixture();
  const byKind = placeClaims(atlas, dots).quarters.get(P.id);

  assert.ok(byKind.length > 1);
  assert.ok(
    byKind.every((q) =>
      ["known", "decided", "wanted", "believed", "risks", "open", "other"].includes(q.id),
    ),
  );
  assert.ok(byKind.every((q) => !q.pick));
  assert.deepEqual(
    placeClaims(atlas, dots).quarters.get(P.id),
    placeClaims(atlas, dots, undefined, undefined, undefined, new Map()).quarters.get(P.id),
  );

  // Neighborhoods by default when drawn; By kind on request.
  assert.deepEqual(lensFor(city, true, ""), { toggle: true, forced: false, lens: "neighborhoods" });
  assert.deepEqual(lensFor(city, true, "kind"), { toggle: true, forced: false, lens: "kind" });
  // No neighborhoods (none written, or no Neighborhood type in the vault): no toggle, kind quarters.
  assert.equal(splitOf(null), null);
  const none = cityRead(P.id, [], city.rows);

  assert.equal(none.split, false);
  assert.equal(splitOf(none), null);
  assert.deepEqual(lensFor(null, true, ""), { toggle: false, forced: false, lens: "kind" });
  assert.deepEqual(lensFor(none, true, ""), { toggle: false, forced: false, lens: "kind" });
});

test("a restricted member withholds a client neighborhood's summary and cited findings", () => {
  const { P, dots, notes } = splitFixture();
  const body = [
    "## Summary",
    "",
    "Alpha covers the intake rules.",
    "",
    "## Findings",
    "",
    "- Intake is manual ([[claims/a-0]]).",
    "- Review is weekly ([[claims/a-1]]).",
    "",
  ].join("\n");
  const summarized = {
    summarizedAt: T0,
    findingsSection: { citedAssertions: [{ path: "claims/a-0.md" }, { path: "claims/a-1.md" }] },
  };
  const alphaNote = nbNote(P.id, "alpha", "nbhd-aaaaaaaaaaaa", notes[0].members, body, summarized);
  // a-0 became team-only after the summary was written.
  const rows = dots.map((d) =>
    rowOf(
      d,
      kbOf(d.path) === "a-0"
        ? { sensitivity: "team-only", updatedAt: LATER, headline: "Secret intake" }
        : {},
    ),
  );
  const resolved = { "claims/a-0": "claims/a-0.md", "claims/a-1": "claims/a-1.md" };
  const city = cityRead(P.id, [alphaNote, notes[1]], rows, { resolved });
  const alpha = city.neighborhoods.find((n) => n.title === "Alpha");
  const v = nbView(alpha);

  assert.ok(alpha.clientWithheld);
  assert.equal(v.withheld, true);
  assert.equal(v.summary, WITHHELD);
  assert.equal(v.badge, WITHHELD);
  assert.equal(v.findings[0].text, FINDING_WITHHELD);
  assert.equal(v.findings[0].withheld, true);
  assert.equal(v.findings[0].citations[0].title, "A restricted claim");
  assert.equal(v.findings[0].citations[0].problem, "restricted");
  // The finding citing only a visible claim still reads.
  assert.equal(v.findings[1].text, "Review is weekly ([[claims/a-1]]).");
  const shown = JSON.stringify(v);

  assert.ok(
    !shown.includes("intake rules") && !shown.includes("manual") && !shown.includes("Secret"),
  );
  assert.equal(alpha.restrictedCount, 1);

  // A team neighborhood is not withheld for the same restriction.
  const team = cityRead(
    P.id,
    [
      nbNote(P.id, "alpha", "nbhd-aaaaaaaaaaaa", notes[0].members, body, {
        ...summarized,
        audience: "team",
      }),
    ],
    rows,
    { resolved },
  ).neighborhoods[0];

  assert.equal(team.clientWithheld, false);
  assert.equal(nbView(team).summary, "Alpha covers the intake rules.");
});

test("a sampled city over the cap stands its marks by kind; the panel keeps every neighborhood", () => {
  const o = sized(200, 250);
  const atlas = buildAtlas(o);
  const per = perFor(o.total, 5000);
  const sample = {
    dots: sampleClaims(o, (id) => atlas.cityById.get(id).homeId, new Map(), per),
    per,
  };
  const city = atlas.cities.find((c) => c.concept.members === 250);
  const own = Array.from({ length: 250 }, (_, i) =>
    dot(`claims/own-${String(i).padStart(3, "0")}.md`, {
      conceptIds: [city.id],
      homeId: city.homeId,
      kind: KINDS[i % 6],
    }),
  );
  const rows = own.map((d) => rowOf(d));
  const ids = rows.map((r) => r.kbId);
  const notes = [
    nbNote(city.id, "east", "nbhd-eeeeeeeeeeee", ids.slice(0, 100)),
    nbNote(city.id, "west", "nbhd-ffffffffffff", ids.slice(100, 230)),
  ];
  const read = cityRead(city.id, notes, rows);
  const split = new Map([[city.id, splitOf(read)]]);

  // Sampled (the city is over a low cap, so its own claims are not loaded).
  const sampled = placeClaims(atlas, [], undefined, undefined, sample, split);
  const kindIds = new Set(["known", "decided", "wanted", "believed", "risks", "open", "other"]);

  assert.ok(!holds(sampled, city.id));
  assert.ok(sampled.quarters.get(city.id).every((q) => kindIds.has(q.id) && !q.pick));
  assert.deepEqual(lensFor(read, holds(sampled, city.id), ""), {
    toggle: true,
    forced: true,
    lens: "kind",
  });
  // The panel still has the full list with exact eligible counts.
  assert.equal(read.eligibleCount, 250);
  assert.deepEqual(
    read.neighborhoods.map((n) => n.memberCount).sort((a, b) => a - b),
    [100, 130],
  );
  assert.equal(read.unassignedCount, 20);

  // Loaded on its own (under the cap), the same city splits into its neighborhoods.
  const loaded = placeClaims(
    atlas,
    own,
    undefined,
    onlyFor(atlas, { conceptId: city.id }),
    sample,
    split,
  );
  const parts = loaded.quarters.get(city.id);

  assert.ok(holds(loaded, city.id));
  assert.deepEqual(
    parts.map((q) => [q.id, q.count]),
    [...read.neighborhoods.map((n) => [n.id, n.memberCount]), [UNASSIGNED, 20]],
  );
  assert.deepEqual(lensFor(read, true, ""), { toggle: true, forced: false, lens: "neighborhoods" });
});

test("S7/S16: splitOf places an eligible claim without a kbId into Unassigned rather than Retired", () => {
  const conceptId = "concepts/c0.md";
  const rows = [
    { path: "assertions/a1.md", kbId: "a1", headline: "One", kind: "fact", confidence: "validated", createdAt: BEFORE, updatedAt: BEFORE, memberConcepts: [{ path: conceptId }], supersededBy: [], tags: [] },
    { path: "assertions/noid.md", kbId: null, headline: "No ID", kind: "fact", confidence: "validated", createdAt: BEFORE, updatedAt: BEFORE, memberConcepts: [{ path: conceptId }], supersededBy: [], tags: [] },
  ];
  const read = cityRead(conceptId, [nbNote(conceptId, "n1", "nbhd-111111111111", ["a1"])], rows);
  const split = splitOf(read);
  assert.equal(split.of({ path: "assertions/a1.md" }), "nbhd-111111111111");
  assert.equal(split.of({ path: "assertions/noid.md" }), UNASSIGNED);
});

test("claim hit circles never overlap, even for marks closer than their plan spacing", () => {
  // A risk and a question 3.51px apart with 4px circles: a pick at the risk's centre attached
  // the question while a click opened the risk.
  const hits = [
    { id: "question", x: 103.51, y: 50, r: 4 },
    { id: "risk", x: 100, y: 50, r: 4 },
    { id: "far", x: 140, y: 50, r: 9 },
    // A big circle past the small one's own reach (2 x 1px) still overlaps it.
    { id: "small", x: 60, y: 50, r: 1 },
    { id: "big", x: 65, y: 50, r: 9 },
  ];

  spaceHits(hits);
  const by = Object.fromEntries(hits.map((h) => [h.id, h.r]));
  const near = (a, b) => assert.ok(Math.abs(a - b) < 1e-9, `${a} != ${b}`);

  near(by.risk, 3.51 / 2);
  near(by.question, 3.51 / 2);
  near(by.small, 1);
  near(by.big, 2.5);
  near(by.far, 9);

  for (const a of hits)
    for (const b of hits)
      if (a !== b)
        assert.ok(Math.hypot(a.x - b.x, a.y - b.y) >= a.r + b.r - 1e-9, `${a.id}/${b.id}`);
});
