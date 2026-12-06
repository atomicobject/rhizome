import assert from "node:assert/strict";
import test from "node:test";
import {
  enclose,
  interpolateZoom,
  packSiblings,
} from "../../templates/starters/kb/module/views/knowledge/structure/pack.ts";
import {
  MAX_CHILDREN,
  MAX_MARKS,
  UNFILED,
  buildTree,
  displayHome,
  marks,
} from "../../templates/starters/kb/module/views/knowledge/structure/tree.ts";

const stats = (members, byKind = {}) => ({
  members,
  byKind,
  byConfidence: {},
  perMonth: [],
  openRisks: 0,
  decisions: 0,
  restricted: 0,
  newSince: 0,
  changedCitations: 0,
  newSources: 0,
});
const area = (
  id,
  { parentId = null, depth = 0, childIds = [], members = 10, byKind = {} } = {},
) => ({
  id,
  title: `Area ${id}`,
  parentId,
  depth,
  childIds,
  conceptIds: [],
  domains: [],
  products: [],
  summary: null,
  summarizedAt: null,
  findings: [],
  stats: stats(members, byKind),
  related: [],
  tooBig: false,
});
const concept = (id, areaIds, byKind = { fact: 3, risk: 2 }) => ({
  id,
  title: `Concept ${id}`,
  headline: null,
  members: Object.values(byKind).reduce((s, n) => s + n, 0),
  byKind,
  byConfidence: {},
  areaIds,
});
const outline = (areas, concepts, unfiled = 0) => ({
  areas,
  concepts,
  sources: [],
  total: 100,
  unfiled,
  byKind: {},
  byConfidence: {},
  months: [],
  products: [],
  product: "",
});

const overlaps = (a, b) => Math.hypot(a.x - b.x, a.y - b.y) < a.r + b.r - 1e-6;
const inside = (child, parent) =>
  Math.hypot(child.x - parent.x, child.y - parent.y) + child.r <= parent.r + 1e-6;

test("packSiblings places circles without overlap and encloses them", () => {
  const circles = [5, 3, 8, 1, 4, 4, 2, 6, 7, 1, 9].map((r) => ({ x: 0, y: 0, r }));
  const R = packSiblings(circles);
  for (let i = 0; i < circles.length; i++) {
    assert.ok(
      Math.hypot(circles[i].x, circles[i].y) + circles[i].r <= R + 1e-6,
      `circle ${i} outside`,
    );
    for (let j = i + 1; j < circles.length; j++)
      assert.ok(!overlaps(circles[i], circles[j]), `${i} overlaps ${j}`);
  }
  const again = [5, 3, 8, 1, 4, 4, 2, 6, 7, 1, 9].map((r) => ({ x: 0, y: 0, r }));
  assert.equal(packSiblings(again), R);
  assert.deepEqual(again, circles);
});

test("enclose finds the smallest enclosing circle", () => {
  const e = enclose([
    { x: -10, y: 0, r: 1 },
    { x: 10, y: 0, r: 1 },
    { x: 0, y: 2, r: 1 },
  ]);
  assert.ok(Math.abs(e.x) < 1e-9 && Math.abs(e.y) < 1e-9);
  assert.ok(Math.abs(e.r - 11) < 1e-9);
});

test("interpolateZoom starts and ends on the given views", () => {
  const i = interpolateZoom([0, 0, 100], [50, 20, 10]);
  assert.deepEqual(
    i(0).map((v) => Math.round(v) + 0),
    [0, 0, 100],
  );
  assert.deepEqual(
    i(1).map((v) => Math.round(v) + 0),
    [50, 20, 10],
  );
  assert.ok(i.duration > 0);
});

test("a concept in several areas is drawn once, in its deepest area, ties to the lowest id", () => {
  const areas = [
    area("areas/a.md", { childIds: ["areas/a1.md"] }),
    area("areas/a1.md", { parentId: "areas/a.md", depth: 1 }),
    area("areas/b.md", { childIds: ["areas/b1.md"] }),
    area("areas/b1.md", { parentId: "areas/b.md", depth: 1 }),
  ];
  const byId = new Map(areas.map((a) => [a.id, a]));
  assert.equal(displayHome(concept("c", ["areas/a.md", "areas/b1.md"]), byId).id, "areas/b1.md");
  assert.equal(displayHome(concept("c", ["areas/b1.md", "areas/a1.md"]), byId).id, "areas/a1.md");
  assert.equal(displayHome(concept("c", ["areas/gone.md"]), byId), null);

  const { nodes } = buildTree(
    outline(areas, [concept("concepts/x.md", ["areas/a.md", "areas/b1.md", "areas/a1.md"])]),
  );
  const x = nodes.get("concepts/x.md");
  assert.equal(x.parent.id, "areas/a1.md");
  assert.equal([...nodes.values()].filter((n) => n.concept?.id === "concepts/x.md").length, 1);
});

test("circles nest areas, concepts and kind groups, with an Unfiled circle", () => {
  const areas = [
    area("areas/a.md", { childIds: ["areas/a1.md"] }),
    area("areas/a1.md", { parentId: "areas/a.md", depth: 1 }),
    area("areas/empty.md", { members: 4, byKind: { decision: 3, "": 1 } }),
  ];
  const { root, nodes } = buildTree(
    outline(
      areas,
      [concept("concepts/x.md", ["areas/a1.md"]), concept("concepts/loose.md", [])],
      7,
    ),
  );
  assert.deepEqual(
    root.children.map((n) => n.id),
    ["areas/a.md", "areas/empty.md", UNFILED],
  );
  assert.deepEqual(
    nodes.get("areas/a.md").children.map((n) => n.id),
    ["areas/a1.md"],
  );
  assert.deepEqual(
    nodes.get("concepts/x.md").children.map((n) => [n.title, n.count]),
    [
      ["Fact", 3],
      ["Risk", 2],
    ],
  );
  assert.deepEqual(nodes.get("concepts/x.md#risk").scope, {
    conceptId: "concepts/x.md",
    kind: "risk",
  });
  // An area with nothing inside shows its own kind mix; a missing kind gets a name.
  assert.deepEqual(
    nodes.get("areas/empty.md").children.map((n) => [n.title, n.scope]),
    [
      ["Kind not recorded", { areaId: "areas/empty.md", kind: "" }],
      ["Decision", { areaId: "areas/empty.md", kind: "decision" }],
    ],
  );
  const unfiled = nodes.get(UNFILED);
  assert.equal(unfiled.count, 7);
  assert.deepEqual(
    unfiled.children.map((n) => n.id),
    ["concepts/loose.md"],
  );
  for (const n of nodes.values())
    for (const c of n.children) assert.ok(inside(c, n), `${c.id} outside ${n.id}`);
});

test("large levels fold into an N more circle and draw at most the mark budget", () => {
  const areas = Array.from({ length: 30 }, (_, i) =>
    area(`areas/a${String(i).padStart(2, "0")}.md`),
  );
  const concepts = Array.from({ length: 400 }, (_, i) =>
    concept(`concepts/c${String(i).padStart(3, "0")}.md`, [areas[i % 30].id], {
      fact: 1 + (i % 7),
      risk: 1 + (i % 3),
      decision: 2,
    }),
  );
  const { root, nodes } = buildTree(outline(areas, concepts, 12));
  for (const n of nodes.values())
    assert.ok(n.children.length <= MAX_CHILDREN, `${n.id} has ${n.children.length}`);
  const more = nodes.get("#more");
  assert.equal(more.kind, "more");
  assert.equal(more.count, 31 - (MAX_CHILDREN - 1));
  for (const focus of [root, nodes.get("areas/a00.md"), nodes.get("concepts/c000.md"), more]) {
    const drawn = marks(focus);
    assert.ok(drawn.length <= MAX_MARKS, `${drawn.length} marks at ${focus.id}`);
    assert.ok(drawn.includes(focus));
    assert.equal(new Set(drawn).size, drawn.length);
  }
  // Same outline, same layout.
  const again = buildTree(outline(areas, concepts, 12));
  for (const [id, n] of nodes)
    assert.deepEqual(
      [n.x, n.y, n.r],
      [again.nodes.get(id).x, again.nodes.get(id).y, again.nodes.get(id).r],
    );
});
