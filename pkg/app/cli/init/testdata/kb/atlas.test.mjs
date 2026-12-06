// Atlas layout and lens (SPEC-0145 US6) on synthetic outlines with generic names.
import assert from "node:assert/strict";
import test from "node:test";
import {
  centroid,
  inside,
  polyArea,
  voronoi,
} from "../../templates/starters/kb/module/views/knowledge/atlas/geometry.ts";
import {
  SHEET,
  UNMAPPED,
  buildAtlas,
  displayHome,
} from "../../templates/starters/kb/module/views/knowledge/atlas/layout.ts";
import {
  MAX_MARKS,
  badge,
  fadeOf,
  ground,
  marks,
  placeLabels,
  quarters,
  windowShare,
} from "../../templates/starters/kb/module/views/knowledge/atlas/lens.ts";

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

test("layout is deterministic and claim counts never move a place", () => {
  const a = buildAtlas(outline());
  const b = buildAtlas(outline());
  assert.equal(positions(a), positions(b));
  const grown = buildAtlas(outline(60, (i) => ((i * 37) % 300) * 5 + 40));
  assert.equal(positions(grown), positions(a));
});

test("adding a concept does not move any region's coast", () => {
  const before = buildAtlas(outline(60));
  const o = outline(60);
  o.concepts.push(concept("zz-new", 50, ["south"]));
  o.areas.find((x) => x.id === "areas/south.md").conceptIds.push("concepts/zz-new.md");
  const after = buildAtlas(o);
  for (const t of before.territories.filter((x) => x.depth === 0 && x.id !== UNMAPPED)) {
    assert.deepEqual(after.byId.get(t.id).label, t.label, t.id);
  }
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

test("no altitude draws more than about 100 marks", () => {
  const o = outline(300);
  o.areas.forEach((a, i) => (a.stats.openRisks = i % 3 ? 0 : 5 + i));
  const atlas = buildAtlas(o);
  const k0 = Math.min(
    1200 / (atlas.bounds.x1 - atlas.bounds.x0),
    700 / (atlas.bounds.y1 - atlas.bounds.y0),
  );
  for (const z of [1, 2, 3, 6, 12, 30]) {
    const k = k0 * z;
    for (const c of [atlas.cities[0], atlas.cities[150], null]) {
      const cx = c ? c.x : (atlas.bounds.x0 + atlas.bounds.x1) / 2,
        cy = c ? c.y : (atlas.bounds.y0 + atlas.bounds.y1) / 2;
      const m = marks(atlas, { k, k0, w: 1200, h: 700, x: 600 - cx * k, y: 350 - cy * k });
      const n = m.cities.length + m.plans.length + m.hazards.length + m.links.length;
      assert.ok(n <= MAX_MARKS, `z=${z}: ${n} marks`);
    }
  }
  const world = marks(atlas, {
    k: k0,
    k0,
    w: 1200,
    h: 700,
    x: -atlas.bounds.x0 * k0,
    y: -atlas.bounds.y0 * k0,
  });
  assert.ok(
    world.hazards.every(
      (h) => atlas.byId.get(h.id).depth === 0 || !atlas.byId.get(h.id).childIds.length,
    ),
  );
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
