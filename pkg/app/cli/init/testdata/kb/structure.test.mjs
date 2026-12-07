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
  batchUnit,
  buildTree,
  claimBox,
  clampView,
  countLabel,
  displayHome,
  dotScope,
  drawnClasses,
  drawnCount,
  drawnHome,
  drawnTallies,
  drawnTree,
  extraConfidence,
  findNodes,
  findingProse,
  frame,
  graftDots,
  healthOf,
  holdsDots,
  label,
  lerpView,
  marks,
  mergedAreas,
  panViewBy,
  pinchTarget,
  placePills,
  placeTexts,
  shortTitle,
  tierOf,
  unsure,
  viewBounds,
  viewFocus,
  zoomViewAt,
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
    domains = [],
  } = {},
) => ({
  id,
  title,
  parentId,
  depth,
  childIds,
  conceptIds: [],
  domains,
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

const tally = (t = {}) => ({ risk: 0, contested: 0, hypothesis: 0, validated: 0, guess: 0, ...t });
/** Past the cap: health tallies by where claims are drawn, and the claims a full dot stands for. */
const batches = (byHome, unit = 1) => ({
  tallies: new Map(Object.entries(byHome).map(([home, t]) => [home, tally(t)])),
  unit,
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

test("circles nest areas and concepts, with an Unfiled circle, each holding its tally as batch dots", () => {
  const areas = [
    area("areas/a.md", { childIds: ["areas/a1.md"] }),
    area("areas/a1.md", { parentId: "areas/a.md", depth: 1 }),
    area("areas/own.md", { members: 4 }),
    area("areas/empty.md"),
  ];
  const { root, nodes } = buildTree(
    outline(
      areas,
      [concept("concepts/x.md", ["areas/a1.md"]), concept("concepts/loose.md", [])],
      7,
    ),
    null,
    batches(
      {
        "concepts/x.md": { risk: 2, validated: 3 },
        "areas/own.md": { guess: 4 },
        "": { hypothesis: 7 },
      },
      2,
    ),
  );
  // Largest first, by the claims drawn inside (an empty circle stands in at four dots).
  assert.deepEqual(
    root.children.map((n) => n.id),
    [UNFILED, "areas/empty.md", "areas/a.md", "areas/own.md"],
  );
  assert.deepEqual(
    nodes.get("areas/a.md").children.map((n) => n.id),
    ["areas/a1.md"],
  );
  // A full dot for every two claims of a health, and a smaller one for the claim left over.
  const x = nodes.get("concepts/x.md");
  assert.deepEqual(
    x.children.map((n) => [n.kind, n.health, n.count]),
    [
      ["batch", "risk", 2],
      ["batch", "validated", 2],
      ["batch", "validated", 1],
    ],
  );
  near(x.children[2].r ** 2 / x.children[1].r ** 2, 1 / 2, "a dot's area follows its claims");
  assert.deepEqual(x.tally, tally({ risk: 2, validated: 3 }));
  assert.equal(x.health, "validated");
  // An area with no circle inside holds its own claims' dots, with no Other claims circle.
  assert.deepEqual(
    nodes.get("areas/own.md").children.map((n) => n.kind),
    ["batch", "batch"],
  );
  assert.equal(nodes.get("areas/own.md#rest"), undefined);
  assert.deepEqual(nodes.get("areas/empty.md").children, []);
  const unfiled = nodes.get(UNFILED);
  assert.equal(unfiled.count, 7);
  assert.equal(drawnCount(unfiled), 7);
  assert.equal(unfiled.children[0].id, "concepts/loose.md");
  // Every claim is counted once, and every full dot is one size.
  assert.deepEqual(root.tally, tally({ risk: 2, validated: 3, guess: 4, hypothesis: 7 }));
  const full = [...nodes.values()].filter((n) => n.kind === "batch" && n.count === 2);
  for (const n of full) near(n.r, full[0].r, n.id);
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

const near = (a, b, what) => assert.ok(Math.abs(a / b - 1) < 0.01, `${what}: ${a} vs ${b}`);

test("a circle's size follows the claims drawn in it, and claims no concept holds get their own circle", () => {
  const areas = [
    // Mostly domain-tag claims: 270 of its own beside one 30-claim concept.
    area("areas/tagged.md", { members: 300 }),
    // Concepts account for every claim.
    area("areas/covered.md", { members: 100 }),
    area("areas/parent.md", { members: 200, childIds: ["areas/big.md", "areas/small.md"] }),
    area("areas/big.md", { parentId: "areas/parent.md", depth: 1, members: 80 }),
    area("areas/small.md", { parentId: "areas/parent.md", depth: 1, members: 20 }),
  ];
  const { nodes } = buildTree(
    outline(areas, [
      concept("concepts/t.md", ["areas/tagged.md"], { fact: 30 }),
      concept("concepts/c1.md", ["areas/covered.md"], { fact: 60 }),
      concept("concepts/c2.md", ["areas/covered.md"], { fact: 40 }),
      concept("concepts/b.md", ["areas/big.md"], { fact: 5 }),
      concept("concepts/s.md", ["areas/small.md"], { fact: 15 }),
    ]),
    null,
    batches({
      "areas/tagged.md": { validated: 270 },
      "concepts/t.md": { validated: 30 },
      "concepts/c1.md": { validated: 60 },
      "concepts/c2.md": { hypothesis: 40 },
      "areas/big.md": { guess: 75 },
      "concepts/b.md": { validated: 5 },
      "concepts/s.md": { validated: 15 },
    }),
  );
  const at = (id) => nodes.get(id);
  assert.deepEqual(
    at("areas/tagged.md").children.map((n) => [n.id, n.kind, n.count]),
    [
      ["areas/tagged.md#rest", "rest", 270],
      ["concepts/t.md", "concept", 30],
    ],
  );
  assert.equal(at("areas/covered.md#rest"), undefined);
  assert.equal(at("areas/big.md#rest").count, 75);
  assert.equal(drawnCount(at("areas/parent.md")), 95);
  // More claims, a larger circle, whatever the member counts say.
  assert.ok(at("areas/tagged.md").r > at("areas/covered.md").r);
  assert.ok(at("areas/big.md").r > at("areas/small.md").r);
  assert.ok(at("concepts/c1.md").r > at("concepts/c2.md").r);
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
    null,
    batches({ "areas/p.md": { validated: 40 } }),
  );
  const p = nodes.get("areas/p.md");
  const p1 = nodes.get("areas/p1.md");
  assert.deepEqual(label(p, 90, root), {
    arc: true,
    title: "Delivery and engagement",
    count: " · 40",
    size: 11,
  });
  assert.deepEqual(label(p, 60, root), {
    arc: true,
    title: "Delivery and…",
    count: " · 40",
    size: 11,
  });
  // A pill carries the whole name; the stage clamps it to two lines.
  assert.deepEqual(label(p, 32, root), { arc: false, title: "Delivery and engagement" });
  assert.equal(label(p, 10, root), null);
  // A child area two levels below the focus is labelled; a concept there is not.
  assert.equal(label(p1, 60, root).title, "MCP connector");
  assert.deepEqual(label(p1, 24, root), { arc: false, title: "MCP connector" });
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
  { concepts = [], areas = [], tags = [], kind = "fact", confidence = "validated", ...rest } = {},
) => ({
  path,
  title: `Claim ${path}`,
  kind,
  confidence,
  createdAt: "2026-11-01T00:00:00Z",
  sensitivity: null,
  sourceId: null,
  conceptIds: concepts,
  tags,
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
  // Past the cap, the figure is the claims its batches stand for.
  const counted = buildTree(
    dotOutline(),
    null,
    batches({ "c/x.md": { validated: 60 }, "areas/a.md": { guess: 30 } }, 25),
  ).nodes.get("areas/a.md");
  assert.equal(drawnCount(counted), 90);
  assert.equal(countLabel(counted), " · 90");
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

test("uncertain containers are dashed, by the health most of their claims have", () => {
  const { nodes } = buildTree(dotOutline(), dotSet());
  assert.equal(unsure(nodes.get("c/y.md")), true); // its one dot is a hypothesis
  assert.equal(unsure(nodes.get("c/x.md")), false); // a risk and a validated: ties to the risk
  assert.equal(unsure(nodes.get("areas/a.md")), false); // areas stay solid
  const counted = buildTree(
    outline(
      [area("areas/a.md")],
      [concept("c/h.md", ["areas/a.md"]), concept("c/v.md", ["areas/a.md"])],
    ),
    null,
    batches({ "c/h.md": { hypothesis: 3, validated: 1 }, "c/v.md": { validated: 3 } }),
  );
  assert.equal(unsure(counted.nodes.get("c/h.md")), true);
  assert.equal(unsure(counted.nodes.get("c/v.md")), false);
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
  const subs = [1, 2, 3, 4].map((i) => `areas/a${i}.md`);
  const areas = [
    area("areas/a.md", { childIds: subs }),
    ...subs.map((id) => area(id, { parentId: "areas/a.md", depth: 1 })),
    area("areas/b.md"),
  ];
  const concepts = Array.from({ length: 24 }, (_, i) =>
    concept(`concepts/c${String(i).padStart(2, "0")}.md`, [subs[i % 4]]),
  );
  const { root, nodes } = buildTree(
    outline(areas, concepts),
    null,
    batches(Object.fromEntries(concepts.map((c, i) => [c.id, { validated: 5 + i }]))),
  );
  const drawn = marks(root, 12);
  assert.equal(drawn.length, 12);
  // The concepts are the level that overflows: the drawn ones are the largest.
  const all = [...nodes.values()].filter((n) => n.kind === "concept");
  const shown = drawn.filter((n) => n.kind === "concept");
  assert.equal(shown.length, 5);
  const smallest = Math.min(...shown.map((n) => n.r));
  for (const n of all) if (!shown.includes(n)) assert.ok(n.r <= smallest + 1e-9, n.id);
  // Dots are drawn apart from circles and never take the budget.
  assert.ok(drawn.every((n) => n.kind !== "batch"));
  // At an area, its sibling still draws.
  assert.ok(marks(nodes.get("areas/a.md"), 12).includes(nodes.get("areas/b.md")));
});

test("a claim is drawn in the concept drawn deepest, then the smallest, then by its deepest area's tags", () => {
  const o = outline(
    [
      area("areas/a.md", { childIds: ["areas/a1.md"], domains: ["d/a"] }),
      area("areas/a1.md", { parentId: "areas/a.md", depth: 1, domains: ["d/a1"] }),
      area("areas/b.md"),
    ],
    [
      concept("c/tie.md", ["areas/a.md"]),
      concept("c/big.md", ["areas/a1.md", "areas/a.md"], { fact: 40 }),
      concept("c/small.md", ["areas/a.md"]),
    ],
  );
  const classes = drawnClasses(o);
  // Concepts first (drawn deepest, then the smallest, ties by id), then areas by their tags, deepest first.
  assert.deepEqual(
    classes.map((c) => c.label),
    ["c/big.md", "c/small.md", "c/tie.md", "areas/a1.md", "areas/a.md"],
  );
  assert.deepEqual(classes[3].values, ["d/a1", "#d/a1"]);
  const home = drawnHome(classes);
  assert.equal(home(["c/small.md", "c/big.md"], ["d/a"]), "c/big.md");
  assert.equal(home(["c/tie.md", "c/small.md"], []), "c/small.md");
  assert.equal(home([], ["d/a", "#d/a1"]), "areas/a1.md");
  assert.equal(home(["c/gone.md"], ["d/elsewhere"]), "");
});

test("past the cap, health tallies come from grouped counts, corrected for contradicts links", () => {
  const classes = [
    { label: "c/big.md", values: ["c/big.md"] },
    { label: "areas/a.md", values: ["d/a", "#d/a"] },
  ];
  const row = (home, count, { kind = "", status = "", confidence = "" } = {}) => ({
    home,
    kind,
    status,
    confidence,
    count,
  });
  const tallies = drawnTallies(classes, {
    rows: [
      row("c/big.md", 3, { kind: "risk", confidence: "validated" }),
      row("c/big.md", 2, { kind: "risk", status: "mitigated", confidence: "validated" }),
      row("c/big.md", 10, { confidence: "hypothesis" }),
      row("areas/a.md", 6),
      row("", 4, { kind: "question" }),
    ],
    contested: [
      // A hypothesis in a contradicts link is contested; an open risk stays a risk.
      { kind: "fact", confidence: "hypothesis", status: null, conceptIds: ["c/big.md"], tags: [] },
      { kind: "risk", confidence: null, status: null, conceptIds: ["c/big.md"], tags: [] },
      { kind: "fact", confidence: null, status: null, conceptIds: [], tags: ["#d/a"] },
    ],
    truncated: false,
  });
  assert.deepEqual(
    tallies.get("c/big.md"),
    tally({ risk: 3, validated: 2, hypothesis: 9, contested: 1 }),
  );
  assert.deepEqual(tallies.get("areas/a.md"), tally({ guess: 5, contested: 1 }));
  assert.deepEqual(tallies.get(""), tally({ contested: 4 }));
});

test("a full batch dot stands for a round number of claims, so a scope draws at most 2,500", () => {
  assert.deepEqual(
    [1241, 2500, 2501, 49_640, 10_000_000, 1e12].map(batchUnit),
    [1, 1, 2, 25, 5000, 25_000],
  );
});

const dotOutline = () =>
  outline(
    [
      area("areas/a.md", { childIds: ["areas/a1.md"], members: 6, domains: ["d/a"] }),
      area("areas/a1.md", { parentId: "areas/a.md", depth: 1, members: 3, domains: ["d/a1"] }),
      area("areas/b.md", { members: 2, domains: ["d/b"] }),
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
  dot("as/4.md", { areas: ["areas/a.md"], tags: ["#d/a"] }),
  dot("as/5.md", { areas: ["areas/b.md"], tags: ["d/b"], kind: "question" }),
  dot("as/6.md", { areas: ["areas/b.md"], tags: ["d/b"] }),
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
    dotSet().filter((d) => d.tags.includes("d/b")),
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

test("past the cap, a small area holds all its claims as dots until the focus enters its top-level area", () => {
  const o = outline(
    [
      area("areas/big.md", { childIds: ["areas/sub.md"], members: 25_075, domains: ["d/big"] }),
      area("areas/sub.md", {
        parentId: "areas/big.md",
        depth: 1,
        members: 75,
        domains: ["d/sub"],
        title: "Area areas/big.md · Sub",
      }),
      area("areas/other.md", { members: 40_000, domains: ["d/other"] }),
    ],
    [concept("c/s.md", ["areas/sub.md"], { fact: 50 })],
  );
  const b = batches(
    {
      "areas/big.md": { validated: 25_000 },
      "areas/sub.md": { guess: 25 },
      "c/s.md": { validated: 50 },
      "areas/other.md": { hypothesis: 40_000 },
    },
    50,
  );
  const merged = mergedAreas(buildTree(o, null, b));
  assert.deepEqual([...merged], [["areas/sub.md", tally({ validated: 50, guess: 25 })]]);

  // From the root, the sub-area is one circle of dots, named by a pill without its parent's name.
  const far = drawnTree(o, b);
  const sub = far.nodes.get("areas/sub.md");
  assert.equal(far.unit, 50);
  assert.ok(holdsDots(sub));
  assert.equal(far.nodes.get("c/s.md"), undefined);
  assert.equal(drawnCount(sub), 75);
  assert.deepEqual(far.root.tally, tally({ validated: 25_050, guess: 25, hypothesis: 40_000 }));
  assert.deepEqual(label(sub, 20, far.root), { arc: false, title: "Sub" });
  assert.equal(label(sub, 12, far.root), null);
  // A circle of batches keeps its pill at any size: its thin rim has no room for an arc.
  assert.equal(label(sub, 200, far.root).arc, false);

  // Inside its top-level area, that area is drawn in full in the circle it has, at a finer unit.
  const open = drawnTree(o, b, "areas/big.md");
  assert.equal(open.unit, 25);
  for (const id of ["areas/big.md", "areas/other.md"]) {
    const [was, is] = [far.nodes.get(id), open.nodes.get(id)];
    assert.deepEqual([is.x, is.y, is.r], [was.x, was.y, was.r], id);
  }
  const big = open.nodes.get("areas/big.md");
  assert.equal(open.nodes.get("c/s.md").parent.id, "areas/sub.md");
  assert.deepEqual(big.tally, tally({ validated: 25_050, guess: 25 }));
  assert.ok(open.nodes.get("areas/big.md#rest").children.every((n) => n.count === 25));
  assert.ok(open.nodes.get("areas/other.md").children.every((n) => n.count === 50));
  const within = (n) => n.children.forEach((c) => (assert.ok(inside(c, n), c.id), within(c)));
  within(big);

  // And an area or concept under the cap draws its claims there.
  const scoped = drawnTree(o, b, "areas/big.md", {
    id: "areas/sub.md",
    dots: [dot("as/1.md", { concepts: ["c/s.md"] }), dot("as/2.md", { tags: ["d/sub"] })],
  });
  assert.equal(scoped.nodes.get("as/1.md").parent.id, "c/s.md");
  assert.equal(scoped.nodes.get("as/2.md").parent.id, "areas/sub.md#rest");
  within(scoped.nodes.get("areas/big.md"));
});

test("a circle's name on the canvas drops its parent's name", () => {
  const at = (title, parent = null) => ({ title, parent });
  const intake = at("Intake", at("All areas"));
  const core = at("Intake · Core", intake);
  assert.equal(shortTitle(core), "Core");
  assert.equal(shortTitle(at("Intake: Routing rules", intake)), "Routing rules");
  assert.equal(shortTitle(at("Routing (Core)", core)), "Routing");
  assert.equal(shortTitle(at("Routing (Intake · Core)", core)), "Routing");
  // Only a whole leading name with a separator, or a whole trailing parenthetical, is dropped.
  for (const title of ["Intakes", "Intake", "Intake ·", "(Intake)", "Routing (Core team)"])
    assert.equal(shortTitle(at(title, intake)), title);
  assert.equal(shortTitle(intake), "Intake");
});

test("a pill that would cover its circle of batches hangs on the rim instead", () => {
  const at = (r, rim) => placePills([{ x: 100, y: 100, r, title: "Air Force", rim }])[0];
  assert.equal(at(20, true).y, 120);
  assert.equal(at(20, false).y, 100);
  assert.equal(at(100, true).y, 100);
  // Below is taken: above, then the centre.
  const below = { l: 0, r: 200, t: 115, b: 125 };
  assert.equal(
    placePills([{ x: 100, y: 100, r: 20, title: "Air Force", rim: true }], 12, [below])[0].y,
    80,
  );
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
    (n) => (n === rimmed ? 2 : 0),
  );
  // Same size box, so the rim shows as smaller children relative to the circle.
  assert.ok(rimmed.children[0].r < plain.children[0].r);
  // The rim is in leaf units: two radii of these leaves, each of value 1.
  for (const c of rimmed.children)
    near(rimmed.r - (Math.hypot(c.x - rimmed.x, c.y - rimmed.y) + c.r), 2 * c.r, "rim");
});

test("free pan/zoom keeps the pointer world point fixed, clamps to the pack, and lerps smoothly", () => {
  const { root, nodes } = buildTree(dotOutline(), dotSet());
  const { minW, maxW } = viewBounds(root, nodes.values(), root);
  const start = frame(root);
  const vp = { width: 800, cy: 320, fit: 500 };

  assert.ok(minW > 0 && minW < start[2]);
  assert.ok(maxW > start[2]);

  // Zooming about an off-centre pointer keeps that world point under the pointer.
  const mx = 620,
    my = 210;

  const k0 = vp.fit / start[2];
  const wx0 = start[0] + (mx - vp.width / 2) / k0;
  const wy0 = start[1] + (my - vp.cy) / k0;
  const zoomed = zoomViewAt(start, 2, mx, my, vp, root, minW, maxW);
  const k1 = vp.fit / zoomed[2];
  const wx1 = zoomed[0] + (mx - vp.width / 2) / k1;
  const wy1 = zoomed[1] + (my - vp.cy) / k1;
  assert.ok(Math.abs(wx1 - wx0) < 1e-6, `wx drifted: ${wx0} -> ${wx1}`);
  assert.ok(Math.abs(wy1 - wy0) < 1e-6, `wy drifted: ${wy0} -> ${wy1}`);

  // Every intermediate frame of lerpView keeps the same zoom anchor fixed under the pointer.
  for (const e of [0, 0.25, 0.5, 0.75, 1]) {
    const mid = lerpView(start, zoomed, e);
    const km = vp.fit / mid[2];
    const sx = vp.width / 2 + (wx0 - mid[0]) * km;
    const sy = vp.cy + (wy0 - mid[1]) * km;
    assert.ok(Math.abs(sx - mx) < 1e-6, `anchor x drifted at e=${e}: ${sx} vs ${mx}`);
    assert.ok(Math.abs(sy - my) < 1e-6, `anchor y drifted at e=${e}: ${sy} vs ${my}`);
  }

  // Panning shifts screen points 1:1 and clamps inside the root pack so it stays reachable.
  const panned = panViewBy(zoomed, 50, -30, vp.fit, root, minW, maxW);
  assert.ok(Math.abs(panned[0] - (zoomed[0] - (50 * zoomed[2]) / vp.fit)) < 1e-6);
  assert.ok(Math.abs(panned[1] - (zoomed[1] + (30 * zoomed[2]) / vp.fit)) < 1e-6);

  const far = panViewBy(zoomed, 1e6, 1e6, vp.fit, root, minW, maxW);
  assert.ok(Math.hypot(far[0] - root.x, far[1] - root.y) <= root.r + 1e-6);

  // Zoom bounds prevent zooming past minW or maxW.
  assert.equal(clampView([root.x, root.y, 0.00001], root, minW, maxW)[2], minW);
  assert.equal(clampView([root.x, root.y, 1e9], root, minW, maxW)[2], maxW);
});

test("findingProse strips raw wikilink citations while keeping aliased labels", () => {
  assert.equal(
    findingProse("See [[areas/delivery|Delivery]] for details [[claims/c1]]."),
    "See Delivery for details.",
  );
  assert.equal(
    findingProse("Latency spikes ([[claims/a]], [[claims/b]]) hurt retention."),
    "Latency spikes hurt retention.",
  );
  assert.equal(findingProse("Single cite [[claims/x]]"), "Single cite");
  assert.equal(findingProse("Plain text without links."), "Plain text without links.");
});

test("focusing a nested area, concept, or claim keeps sibling top-level areas and their children in marks", () => {
  const areas = [
    area("areas/platform.md", {
      childIds: ["areas/mcp.md", "areas/scrapers.md"],
      title: "Platform",
    }),
    area("areas/mcp.md", {
      parentId: "areas/platform.md",
      depth: 1,
      title: "MCP connector",
    }),
    area("areas/scrapers.md", {
      parentId: "areas/platform.md",
      depth: 1,
      title: "Scrapers",
    }),
    area("areas/delivery.md", {
      childIds: ["areas/onboarding.md"],
      title: "Delivery",
    }),
    area("areas/onboarding.md", {
      parentId: "areas/delivery.md",
      depth: 1,
      title: "Onboarding",
    }),
    area("areas/strategy.md", { title: "Strategy" }),
  ];
  const concepts = [
    concept("c/mcp-auth.md", ["areas/mcp.md"], { fact: 6 }),
    concept("c/scrap-parse.md", ["areas/scrapers.md"], { fact: 5 }),
    concept("c/onb-flow.md", ["areas/onboarding.md"], { fact: 8 }),
    concept("c/pricing.md", ["areas/strategy.md"], { fact: 7 }),
  ];
  const dots = [
    dot("as/m1.md", { concepts: ["c/mcp-auth.md"], areas: ["areas/platform.md", "areas/mcp.md"] }),
    dot("as/s1.md", {
      concepts: ["c/scrap-parse.md"],
      areas: ["areas/platform.md", "areas/scrapers.md"],
    }),
    dot("as/d1.md", {
      concepts: ["c/onb-flow.md"],
      areas: ["areas/delivery.md", "areas/onboarding.md"],
    }),
    dot("as/p1.md", { concepts: ["c/pricing.md"], areas: ["areas/strategy.md"] }),
  ];
  const { root, nodes } = buildTree(outline(areas, concepts), dots);

  // Focus a nested sub-area (depth 2), a concept inside it (depth 3), and a claim dot (depth 4).
  for (const focusId of ["areas/mcp.md", "c/mcp-auth.md", "as/m1.md"]) {
    const focus = nodes.get(focusId);
    const drawn = marks(focus);
    const ids = new Set(drawn.map((n) => n.id));
    assert.equal(ids.size, drawn.length, `no duplicate marks at ${focusId}`);
    assert.ok(ids.has(root.id), `root present at ${focusId}`);
    // Sibling sub-areas AND sibling top-level areas AND their nested children must all remain drawn.
    for (const expected of [
      "areas/platform.md",
      "areas/mcp.md",
      "areas/scrapers.md",
      "areas/delivery.md",
      "areas/onboarding.md",
      "areas/strategy.md",
      "c/onb-flow.md",
      "c/pricing.md",
      "c/scrap-parse.md",
    ])
      assert.ok(ids.has(expected), `${expected} missing from marks(${focusId})`);
  }
});

test("viewFocus tracks zooming out from a nested circle, panning across areas, and single-area roots", () => {
  const areas = [
    area("areas/platform.md", {
      childIds: ["areas/mcp.md", "areas/scrapers.md"],
      title: "Platform",
    }),
    area("areas/mcp.md", { parentId: "areas/platform.md", depth: 1, title: "MCP connector" }),
    area("areas/scrapers.md", { parentId: "areas/platform.md", depth: 1, title: "Scrapers" }),
    area("areas/delivery.md", { title: "Delivery" }),
    area("areas/strategy.md", { title: "Strategy" }),
  ];
  const concepts = [
    concept("c/mcp.md", ["areas/mcp.md"], { fact: 6 }),
    concept("c/scrapers.md", ["areas/scrapers.md"], { fact: 10 }),
    concept("c/delivery.md", ["areas/delivery.md"], { fact: 14 }),
    concept("c/strategy.md", ["areas/strategy.md"], { fact: 12 }),
  ];
  const { root, nodes } = buildTree(
    outline(areas, concepts),
    null,
    batches({
      "c/mcp.md": { validated: 6 },
      "c/scrapers.md": { validated: 10 },
      "c/delivery.md": { validated: 14 },
      "c/strategy.md": { validated: 12 },
    }),
  );
  const platform = nodes.get("areas/platform.md");
  const mcp = nodes.get("areas/mcp.md");
  const delivery = nodes.get("areas/delivery.md");
  const { minW, maxW } = viewBounds(root, nodes.values(), mcp);
  const vp = { width: 800, cy: 320, fit: 500 };

  // Framed on MCP connector: stays on MCP connector.
  const atMcp = frame(mcp);
  assert.equal(viewFocus(mcp, atMcp), mcp);

  // Zoomed out to Platform scale: steps up to Platform so MCP connector can carry a label.
  assert.equal(viewFocus(mcp, [mcp.x, mcp.y, frame(platform)[2]]), platform);

  // Zoomed out via zoomViewAt past root (e.g. 0.7x): steps up to root so Platform and all sibling
  // top-level areas are rendered and labelled identically to the root view.
  const rootW = frame(root)[2];
  const zoomOutFactor = atMcp[2] / (rootW / 0.7);
  const zoomedOut = zoomViewAt(atMcp, zoomOutFactor, vp.width / 2, vp.cy, vp, root, minW, maxW);
  assert.equal(viewFocus(mcp, zoomedOut), root);
  assert.ok(label(platform, 70, root), "Platform carries a label once zoomed out to root");
  assert.ok(label(delivery, 70, root), "Sibling area Delivery carries a label");

  // Panning over to Delivery at Delivery's scale moves viewFocus to Delivery.
  assert.equal(viewFocus(mcp, frame(delivery)), delivery);

  // Zooming in from root over Platform descends to Platform without mutating focus.
  assert.equal(viewFocus(root, frame(platform)), platform);

  // Single-area KB: root view stays on root, and zooming out from the lone area returns to root.
  const single = buildTree(
    outline([area("areas/only.md", { title: "Only" })], [concept("c/o.md", ["areas/only.md"])]),
    null,
    batches({ "c/o.md": { validated: 10 } }),
  );
  const only = single.nodes.get("areas/only.md");
  assert.equal(viewFocus(single.root, frame(single.root)), single.root);
  assert.equal(viewFocus(only, frame(only)), only);
  assert.equal(viewFocus(only, [only.x, only.y, frame(only)[2] * 1.4]), single.root);
});
