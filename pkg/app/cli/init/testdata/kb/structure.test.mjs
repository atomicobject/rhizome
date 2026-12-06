import assert from "node:assert/strict";
import test from "node:test";
import {
  enclose,
  interpolateZoom,
  packSiblings,
} from "../../templates/starters/kb/module/views/knowledge/structure/pack.ts";
import {
  CLAIM_FRAME,
  DOT_FILL,
  MAX_CHILDREN,
  MAX_MARKS,
  TIERS,
  UNFILED,
  arcBoxes,
  buildTree,
  claimBox,
  countLabel,
  displayHome,
  dotScope,
  drawnCount,
  extraConfidence,
  findNodes,
  frame,
  graftDots,
  healthOf,
  homeConcept,
  label,
  marks,
  pinchTarget,
  placePills,
  placeTexts,
  tierOf,
  unsure,
} from "../../templates/starters/kb/module/views/knowledge/structure/tree.ts";
import { pack } from "../../templates/starters/kb/module/views/knowledge/structure/pack.ts";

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
  {
    parentId = null,
    depth = 0,
    childIds = [],
    members = 10,
    byKind = {},
    title = `Area ${id}`,
  } = {},
) => ({
  id,
  title,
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
  // Largest first (members, or what a circle encloses), as the comp packs.
  assert.deepEqual(
    root.children.map((n) => n.id),
    ["areas/a.md", UNFILED, "areas/empty.md"],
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
      ["Decision", { areaId: "areas/empty.md", kind: "decision" }],
      ["Kind not recorded", { areaId: "areas/empty.md", kind: "" }],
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

// r² per member, which every sibling area and concept shares when circle area follows members.
const density = (n) => n.r ** 2 / n.count;
const near = (a, b, what) => assert.ok(Math.abs(a / b - 1) < 0.01, `${what}: ${a} vs ${b}`);

test("an area's circle area follows its members, not the concepts drawn inside it", () => {
  const areas = [
    // Mostly domain-tag members: 300 members, one 30-claim concept.
    area("areas/tagged.md", { members: 300 }),
    // Concepts account for every member.
    area("areas/covered.md", { members: 100 }),
    // Overlapping concepts: 80 concept memberships among 50 distinct members.
    area("areas/overlap.md", { members: 50 }),
    area("areas/parent.md", { members: 200, childIds: ["areas/big.md", "areas/small.md"] }),
    area("areas/big.md", { parentId: "areas/parent.md", depth: 1, members: 80 }),
    area("areas/small.md", { parentId: "areas/parent.md", depth: 1, members: 20 }),
  ];
  const { nodes } = buildTree(
    outline(areas, [
      concept("concepts/t.md", ["areas/tagged.md"], { fact: 30 }),
      concept("concepts/c1.md", ["areas/covered.md"], { fact: 60 }),
      concept("concepts/c2.md", ["areas/covered.md"], { fact: 40 }),
      concept("concepts/o1.md", ["areas/overlap.md"], { fact: 40 }),
      concept("concepts/o2.md", ["areas/overlap.md"], { fact: 40 }),
      // Child areas whose concepts say nothing about their size.
      concept("concepts/b.md", ["areas/big.md"], { fact: 5 }),
      concept("concepts/s.md", ["areas/small.md"], { fact: 15 }),
    ]),
  );
  const at = (id) => nodes.get(id);
  for (const id of ["areas/covered.md", "areas/overlap.md", "areas/parent.md"])
    near(density(at(id)), density(at("areas/tagged.md")), id);
  near(density(at("areas/small.md")), density(at("areas/big.md")), "child areas");
  near(density(at("concepts/c2.md")), density(at("concepts/c1.md")), "sibling concepts");

  // Members no circle inside accounts for get their own circle.
  assert.deepEqual(
    at("areas/tagged.md").children.map((n) => [n.id, n.kind, n.count]),
    [
      ["areas/tagged.md#rest", "rest", 270],
      ["concepts/t.md", "concept", 30],
    ],
  );
  assert.equal(at("areas/covered.md#rest"), undefined);
  assert.equal(at("areas/overlap.md#rest"), undefined);
  assert.equal(at("areas/big.md#rest").count, 75);
  for (const n of nodes.values())
    for (const c of n.children) assert.ok(inside(c, n), `${c.id} outside ${n.id}`);
});

test("areas carry an arc label until their circles get tiny, two levels down too", () => {
  const areas = [
    area("areas/p.md", {
      childIds: ["areas/p1.md"],
      members: 100,
      title: "Delivery and engagement",
    }),
    area("areas/p1.md", { parentId: "areas/p.md", depth: 1, members: 40, title: "MCP connector" }),
  ];
  const { root, nodes } = buildTree(
    outline(areas, [
      concept("concepts/x.md", ["areas/p.md"]),
      concept("concepts/y.md", ["areas/p1.md"]),
    ]),
  );
  const p = nodes.get("areas/p.md");
  const p1 = nodes.get("areas/p1.md");
  assert.deepEqual(label(p, 90, root), {
    arc: true,
    title: "Delivery and engagement",
    count: " · 100",
    size: 11,
  });
  assert.deepEqual(label(p, 60, root), {
    arc: true,
    title: "Delivery and…",
    count: " · 100",
    size: 11,
  });
  assert.deepEqual(label(p, 32, root), { arc: false, title: "Delivery…" });
  assert.equal(label(p, 10, root), null);
  // A child area two levels below the focus is labelled; a concept there is not.
  assert.equal(label(p1, 60, root).title, "MCP connector");
  assert.deepEqual(label(p1, 24, root), { arc: false, title: "MCP…" });
  assert.equal(label(nodes.get("concepts/x.md"), 60, nodes.get("areas/p.md")).arc, false);
  assert.equal(label(nodes.get("concepts/y.md"), 60, root), null);
  // An area's other claims are labelled only once the area is the focus.
  assert.equal(label(nodes.get("areas/p.md#rest"), 40, root), null);
  assert.deepEqual(label(nodes.get("areas/p.md#rest"), 44, p), {
    arc: false,
    title: "Other claims",
  });
});

const dot = (
  path,
  { concepts = [], areas = [], kind = "fact", confidence = "validated", ...rest } = {},
) => ({
  path,
  title: `Claim ${path}`,
  kind,
  confidence,
  createdAt: "2026-11-01T00:00:00Z",
  sensitivity: null,
  sourceId: null,
  conceptIds: concepts,
  tags: [],
  products: [],
  areaIds: areas,
  homeId: areas.at(-1) ?? null,
  ...rest,
});

test("health follows kind, contradicts links, then confidence", () => {
  assert.equal(healthOf({ kind: "risk", confidence: "validated", contested: true }), "risk");
  assert.equal(healthOf({ kind: "fact", confidence: "validated", contested: true }), "contested");
  assert.equal(healthOf({ kind: "question", confidence: "guess" }), "contested");
  assert.equal(healthOf({ kind: "goal", confidence: "hypothesis" }), "hypothesis");
  assert.equal(healthOf({ kind: "fact", confidence: "validated" }), "validated");
  assert.equal(healthOf({ kind: "hypothesis", confidence: "guess" }), "guess");
  assert.equal(healthOf({ kind: null, confidence: null }), "guess");
});

test("a closed risk or question counts by its confidence; no status is open", () => {
  assert.equal(
    healthOf({ kind: "risk", confidence: "validated", status: "mitigated" }),
    "validated",
  );
  assert.equal(healthOf({ kind: "risk", confidence: "hypothesis", status: "open" }), "risk");
  assert.equal(healthOf({ kind: "risk", confidence: null, status: null }), "risk");
  assert.equal(healthOf({ kind: "question", confidence: "guess", status: "answered" }), "guess");
  assert.equal(
    healthOf({ kind: "question", confidence: "guess", status: "answered", contested: true }),
    "contested",
  );
});

test("a claim's confidence shows only where its health doesn't already say it", () => {
  assert.equal(extraConfidence({ confidence: "validated" }, "validated"), null);
  assert.equal(extraConfidence({ confidence: "hypothesis" }, "hypothesis"), null);
  assert.equal(extraConfidence({ confidence: null }, "guess"), null);
  assert.equal(extraConfidence({ confidence: "validated" }, "risk"), "validated");
  assert.equal(extraConfidence({ confidence: "guess" }, "contested"), "guess");
});

test("siblings pack largest first, ties by id, and the root frames what it holds", () => {
  const { root, nodes } = buildTree(dotOutline(), dotSet());
  // What a circle packs at: a dot each, and an empty concept's stand-in area.
  const weight = (n) =>
    n.kind === "claim" ? 1 : n.children.length ? n.children.reduce((s, c) => s + weight(c), 0) : 4;
  const sizes = (n) => n.children.filter((c) => c.kind !== "claim").map(weight);
  for (const n of nodes.values()) {
    const s = sizes(n);
    assert.deepEqual(
      s,
      [...s].sort((a, b) => b - a),
      `${n.id} children out of order`,
    );
  }
  // The root's view is the bounding circle of its children, inside its own padded rim.
  const [x, y, w] = frame(root);
  for (const c of root.children)
    assert.ok(Math.hypot(c.x - x, c.y - y) + c.r <= w / 2 + 1e-6, c.id);
  assert.ok(w < root.r * 2.06);
  // A focused claim's view shows its neighbours.
  const claim = nodes.get("as/1.md");
  assert.equal(frame(claim)[2], claim.r * CLAIM_FRAME);
});

test("with dots, a rim figure counts the claims drawn in the circle, beside its member count", () => {
  const { nodes } = buildTree(dotOutline(), dotSet());
  const a = nodes.get("areas/a.md");
  // Four claims are drawn in a (two in x inside a1, one in y, one in its Other claims), of 6 members.
  assert.equal(drawnCount(a), 4);
  assert.equal(a.count, 6);
  assert.equal(countLabel(a), " · 4");
  // Past the cap, the figure is the member count the circle is sized by.
  const counted = buildTree(dotOutline()).nodes.get("areas/a.md");
  assert.equal(drawnCount(counted), undefined);
  assert.equal(countLabel(counted), " · 6");
});

test("an area's Other claims stays unnamed until the area is the focus; concepts are named from 22 px", () => {
  const { root, nodes } = buildTree(dotOutline(), dotSet());
  const rest = nodes.get("areas/a.md#rest");
  assert.equal(label(rest, 60, root), null);
  assert.equal(label(rest, 60, nodes.get("areas/a.md")).title, "Other claims");
  // A sibling area's focus leaves it unnamed too.
  const sibling = rest.parent.parent.children.find((n) => n !== rest.parent && n.kind === "area");
  assert.ok(sibling);
  assert.equal(label(rest, 60, sibling), null);
  const empty = nodes.get("c/empty.md");
  assert.ok(label(empty, 23, root));
  assert.equal(label(empty, 20, root), null);
  // Past the cap, a concept two levels down is named too.
  const counted = buildTree(dotOutline());
  const y = counted.nodes.get("c/y.md");
  assert.equal(label(y, 30, counted.root).arc, false);
});

test("on a phone, a small area keeps a rim arc in a smaller font", () => {
  const { root, nodes } = buildTree(dotOutline(), dotSet());
  const b = nodes.get("areas/b.md");
  assert.equal(label(b, 41, root).arc, false);
  const small = label(b, 41, root, true);
  assert.equal(small.arc, true);
  assert.equal(small.size, 9);
});

test("uncertain containers are dashed: by dominant health, by kind, or by confidence", () => {
  const { nodes } = buildTree(dotOutline(), dotSet());
  assert.equal(unsure(nodes.get("c/y.md")), true); // its one dot is a hypothesis
  assert.equal(unsure(nodes.get("c/x.md")), false); // a risk and a validated: ties to the risk
  assert.equal(unsure(nodes.get("areas/a.md")), false); // areas stay solid
  const counted = buildTree(
    outline(
      [area("areas/a.md")],
      [
        { ...concept("c/h.md", ["areas/a.md"]), byConfidence: { hypothesis: 3, validated: 1 } },
        { ...concept("c/v.md", ["areas/a.md"]), byConfidence: { validated: 3 } },
      ],
    ),
  );
  assert.equal(unsure(counted.nodes.get("c/h.md")), true);
  assert.equal(unsure(counted.nodes.get("c/v.md")), false);
  assert.equal(unsure(counted.nodes.get("c/v.md#risk")), false);
  const q = buildTree(
    outline([area("areas/a.md")], [concept("c/q.md", ["areas/a.md"], { question: 2, fact: 1 })]),
  );
  assert.equal(unsure(q.nodes.get("c/q.md#question")), true);
});

test("pills keep clear of a rim arc's letters", () => {
  const arc = { title: "DELIVERY AND ENGAGEMENT", count: " · 324", size: 12 };
  const boxes = arcBoxes(200, 200, 100, arc);
  assert.ok(boxes.length > 10);
  // The letters sit along the upper rim, outside the baseline.
  for (const b of boxes) {
    const [cx, cy] = [(b.l + b.r) / 2, (b.t + b.b) / 2];
    assert.ok(cy < 200);
    assert.ok(Math.hypot(cx - 200, cy - 200) > 89);
  }
  // A pill on the arc's letters moves clear of them, or is dropped when every nudge collides.
  for (const y of [112, 124]) {
    const placed = placePills([{ x: 200, y, r: 30, title: "Beta MVP" }], 12, boxes);
    for (const p of placed) {
      const box = { l: p.x - p.width / 2, r: p.x + p.width / 2, t: p.y - 10.5, b: p.y + 10.5 };
      assert.ok(
        !boxes.some((b) => b.l < box.r && box.l < b.r && b.t < box.b && box.t < b.b),
        `pill at ${p.x},${p.y} clears the arc`,
      );
    }
  }
});

test("claim texts are placed whole where they fit; the rest stay dots", () => {
  const box = claimBox("label", 20, "A short claim");
  assert.ok(box.width >= 110 && box.height > 0);
  // A long title takes more lines, never fewer.
  assert.ok(claimBox("label", 20, "x".repeat(120)).height > box.height);
  const items = [
    { id: 1, x: 100, y: 100, ...box },
    { id: 2, x: 130, y: 105, ...box }, // overlaps the first
    { id: 3, x: 400, y: 100, ...box },
  ];
  assert.deepEqual(
    placeTexts(items).map((t) => t.id),
    [1, 3],
  );
  assert.deepEqual(
    placeTexts(items, [{ l: 0, r: 200, t: 0, b: 200 }]).map((t) => t.id),
    [3],
  );
  assert.equal(placeTexts(items, [], 1).length, 1);
});

test("a level too big for the budget draws its largest circles, keeping room for siblings", () => {
  const areas = [area("areas/a.md", { members: 400 }), area("areas/b.md", { members: 50 })];
  const concepts = Array.from({ length: 16 }, (_, i) =>
    concept(`concepts/c${String(i).padStart(2, "0")}.md`, ["areas/a.md"], {
      fact: 5 + i,
      risk: 2,
      decision: 1,
      goal: 1,
      need: 1,
      rule: 1,
    }),
  );
  const { root, nodes } = buildTree(outline(areas, concepts));
  const drawn = marks(root, 60);
  assert.ok(drawn.length <= 60);
  // The kind groups of concepts filed straight in an area are the level that overflows (area b's
  // own kinds sit a level up; a folded concept's sit a level down).
  const inLevel = (n) =>
    n.kind === "kind" && n.parent?.kind === "concept" && n.parent.parent?.kind === "area";
  const kinds = drawn.filter(inLevel);
  assert.ok(kinds.length > 0, "some kind groups draw");
  // Of the kind groups in the level (concepts not folded away), the drawn ones are the largest.
  const all = [...nodes.values()].filter((n) => inLevel(n) && drawn.includes(n.parent));
  const smallestDrawn = Math.min(...kinds.map((n) => n.r));
  for (const n of all) if (!kinds.includes(n)) assert.ok(n.r <= smallestDrawn + 1e-9, n.id);
  // At an area, its sibling still draws.
  assert.ok(marks(nodes.get("areas/a.md"), 60).includes(nodes.get("areas/b.md")));
});

test("a claim's dot sits in a concept drawn in its home area, else the smallest, ties by id", () => {
  const concepts = new Map([
    ["c/big.md", { members: 40, drawnIn: "areas/a1.md" }],
    ["c/small.md", { members: 5, drawnIn: "areas/a.md" }],
    ["c/tie.md", { members: 5, drawnIn: "areas/a.md" }],
  ]);
  assert.equal(
    homeConcept({ conceptIds: ["c/small.md", "c/big.md"], homeId: "areas/a1.md" }, concepts),
    "c/big.md",
  );
  assert.equal(
    homeConcept(
      { conceptIds: ["c/tie.md", "c/big.md", "c/small.md"], homeId: "areas/b.md" },
      concepts,
    ),
    "c/small.md",
  );
  assert.equal(homeConcept({ conceptIds: ["c/gone.md"], homeId: null }, concepts), null);
});

const dotOutline = () =>
  outline(
    [
      area("areas/a.md", { childIds: ["areas/a1.md"], members: 6 }),
      area("areas/a1.md", { parentId: "areas/a.md", depth: 1, members: 3 }),
      area("areas/b.md", { members: 2 }),
    ],
    [
      concept("c/x.md", ["areas/a1.md"]),
      concept("c/y.md", ["areas/a.md"]),
      concept("c/empty.md", ["areas/a.md"]),
    ],
    1,
  );
const dotSet = () => [
  dot("as/1.md", { concepts: ["c/x.md"], areas: ["areas/a.md", "areas/a1.md"], kind: "risk" }),
  dot("as/2.md", { concepts: ["c/x.md", "c/y.md"], areas: ["areas/a.md", "areas/a1.md"] }),
  dot("as/3.md", { concepts: ["c/y.md"], areas: ["areas/a.md"], confidence: "hypothesis" }),
  dot("as/4.md", { areas: ["areas/a.md"] }),
  dot("as/5.md", { areas: ["areas/b.md"], kind: "question" }),
  dot("as/6.md", { areas: ["areas/b.md"] }),
  dot("as/7.md", { confidence: null }),
];

test("with dots, every claim is drawn once, inside its concept, area or Unfiled, at one size", () => {
  const { root, nodes } = buildTree(dotOutline(), dotSet());
  const claims = [...nodes.values()].filter((n) => n.kind === "claim");
  assert.equal(claims.length, 7);
  const where = Object.fromEntries(claims.map((n) => [n.id, n.parent.id]));
  assert.deepEqual(where, {
    "as/1.md": "c/x.md",
    "as/2.md": "c/x.md",
    "as/3.md": "c/y.md",
    "as/4.md": "areas/a.md#rest",
    "as/5.md": "areas/b.md",
    "as/6.md": "areas/b.md",
    "as/7.md": UNFILED,
  });
  for (const n of claims) near(n.r, claims[0].r, n.id);
  // A concept with no dot of its own stays visible, larger than a dot.
  assert.ok(nodes.get("c/empty.md").r > claims[0].r);
  assert.deepEqual(root.tally, { risk: 1, contested: 1, hypothesis: 1, validated: 3, guess: 1 });
  assert.equal(nodes.get("c/x.md").health, "risk");
  for (const n of nodes.values())
    for (const c of n.children) assert.ok(inside(c, n), `${c.id} outside ${n.id}`);
});

test("dots never fold into an N more circle", () => {
  const many = Array.from({ length: 60 }, (_, i) =>
    dot(`as/${i}.md`, { concepts: ["c/x.md"], areas: ["areas/a.md"] }),
  );
  const { nodes } = buildTree(
    outline([area("areas/a.md", { members: 60 })], [concept("c/x.md", ["areas/a.md"])]),
    many,
  );
  assert.equal(nodes.get("c/x.md").children.length, 60);
  assert.equal(nodes.get("c/x.md#more"), undefined);
});

test("disclosure tiers grow with a dot's screen radius; only the focus gets the full read", () => {
  assert.deepEqual(
    [4, 15, 39, 40, 83, 84, 500].map((r) => tierOf(r)),
    ["dot", "label", "label", "headline", "headline", "card", "card"],
  );
  assert.equal(tierOf(3, true), "full");
  assert.equal(TIERS.at(-1).id, "full");
});

test("a concept of dots carries a centred title until its dots carry their own, then a rim arc", () => {
  const { root, nodes } = buildTree(dotOutline(), dotSet());
  const x = nodes.get("c/x.md");
  const at = (dotScreen) => (dotScreen / (x.children[0].r * DOT_FILL)) * x.r;
  // Two dots: a circle a little over twice a dot's size.
  assert.equal(label(x, at(12), root).arc, false);
  assert.equal(label(x, at(TIERS[1].from + 8), root).arc, true);
  assert.equal(label(x, at(4), root), null);
  assert.equal(label(x.children[0], 50, root), null);
});

test("a pinch settles on the circle nearest the pinched view", () => {
  const { root, nodes } = buildTree(dotOutline(), dotSet());
  const a1 = nodes.get("areas/a1.md");
  assert.equal(pinchTarget(root, [a1.x, a1.y, frame(a1)[2] * 1.05]), a1);
  assert.equal(pinchTarget(a1, [a1.x, a1.y, frame(root)[2]]), root);
  assert.equal(pinchTarget(a1, [a1.x, a1.y, frame(a1)[2] * 1.05]), a1);
});

test("jump search ranks title starts, then word starts, then areas before concepts and claims", () => {
  const { nodes } = buildTree(dotOutline(), dotSet());
  assert.deepEqual(
    findNodes(nodes.values(), "areas/a").map((n) => n.id),
    ["areas/a.md", "areas/a1.md"],
  );
  assert.deepEqual(
    findNodes(nodes.values(), "x").map((n) => n.id),
    ["c/x.md"],
  );
  assert.equal(findNodes(nodes.values(), "claim as/7").at(0).id, "as/7.md");
  assert.deepEqual(findNodes(nodes.values(), "  "), []);
});

test("a pill boxed in above, below and at the centre moves to the side", () => {
  const out = placePills(
    [
      { x: 100, y: 100, r: 44, title: "Delivery and engagement" },
      { x: 185, y: 100, r: 35, title: "Article intake" },
    ],
    11,
  );
  assert.equal(out.length, 2);
  assert.ok(out[1].x > 185, "nudged away from its neighbour");
});

test("pills name a shallower circle before a larger one nested deeper", () => {
  const out = placePills([
    { x: 100, y: 100, r: 50, title: "Other claims in this area", rank: 2 },
    { x: 100, y: 100, r: 30, title: "Article intake", rank: 1 },
  ]);
  assert.equal(out[0].title, "Article intake");
  assert.equal(out[0].y, 100, "the area keeps the centre");
});

test("pills keep the largest circle's place and move or drop the ones that would overlap", () => {
  const out = placePills([
    { x: 100, y: 100, r: 60, title: "Delivery and engagement" },
    { x: 110, y: 125, r: 40, title: "Other claims" },
    { x: 400, y: 100, r: 30, title: "Far away" },
  ]);
  assert.deepEqual(
    out.map((p) => p.title),
    ["Delivery and engagement", "Other claims", "Far away"],
  );
  assert.equal(out[1].y, 147, "the overlapping pill moved below centre");
  const boxes = out.map((p) => [p.x - p.width / 2, p.x + p.width / 2, p.y]);
  assert.ok(boxes[0][1] < 400 - out[2].width / 2);
});

test("past the cap, an area small enough draws its dots inside the circle it already has", () => {
  const o = dotOutline();
  const before = buildTree(o, null);
  const b = before.nodes.get("areas/b.md");
  const kept = [...before.nodes.values()]
    .filter((n) => !n.id.startsWith("areas/b.md#"))
    .map((n) => [n.id, n.x, n.y, n.r]);
  assert.equal(dotScope(before.nodes.get("areas/a1.md"), 4).id, "areas/a1.md");
  assert.equal(dotScope(before.nodes.get("areas/a1.md"), 6).id, "areas/a.md");
  assert.equal(dotScope(before.root, 6), null);
  const { nodes } = graftDots(
    before,
    o,
    "areas/b.md",
    dotSet().filter((d) => d.homeId === "areas/b.md"),
  );
  for (const [id, x, y, r] of kept)
    assert.deepEqual([nodes.get(id).x, nodes.get(id).y, nodes.get(id).r], [x, y, r], id);
  const dots = nodes.get("areas/b.md").children;
  assert.deepEqual(
    dots.map((n) => n.kind),
    ["claim", "claim"],
  );
  for (const n of dots) assert.ok(inside(n, b) && nodes.get(n.id) === n && n.parent === b);
  assert.equal(b.tally.contested, 1);
});

test("a rim keeps room between a circle's children and its edge", () => {
  const mk = () => ({
    x: 0,
    y: 0,
    r: 0,
    value: 0,
    children: [1, 1, 1].map(() => ({ x: 0, y: 0, r: 0, value: 1, children: [] })),
  });
  const plain = mk();
  const rimmed = mk();
  pack(plain, 100, () => 0);
  pack(
    rimmed,
    100,
    () => 0,
    () => false,
    (n) => (n === rimmed ? 10 : 0),
  );
  // Same size box, so the rim shows as smaller children relative to the circle.
  assert.ok(rimmed.children[0].r < plain.children[0].r);
  // Padding and rim convert at half their nominal output units (the layout's long-standing scale).
  for (const c of rimmed.children)
    assert.ok(Math.hypot(c.x - rimmed.x, c.y - rimmed.y) + c.r <= rimmed.r - 4);
});
