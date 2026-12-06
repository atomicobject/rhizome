import test from "node:test";
import assert from "node:assert/strict";
import {
  areaSlots,
  clampCam,
  connectors,
  fitCam,
  ledger,
  links,
  pack,
  packToFit,
  relationLabel,
  sharedKinds,
  sourceBins,
  stickyText,
  tagTitle,
  topOf,
  zoomAt,
} from "../../templates/starters/kb/module/views/knowledge/boards/layout.ts";

const S = { colW: 100, colGap: 20, rowGap: 10, margin: 5 };

const stats = (over = {}) => ({
  members: 0,
  byKind: {},
  byConfidence: {},
  perMonth: [],
  openRisks: 0,
  decisions: 0,
  restricted: 0,
  newSince: 0,
  changedCitations: 0,
  newSources: 0,
  ...over,
});
const area = (id, over = {}) => ({
  id,
  title: id,
  parentId: null,
  depth: 0,
  childIds: [],
  conceptIds: [],
  domains: [],
  products: [],
  summary: null,
  summarizedAt: null,
  findings: [],
  stats: stats(),
  related: [],
  tooBig: false,
  ...over,
});
const concept = (id, over = {}) => ({
  id,
  title: id,
  headline: null,
  members: 0,
  byKind: {},
  byConfidence: {},
  areaIds: [],
  ...over,
});
const dot = (path, over = {}) => ({
  path,
  title: path,
  kind: "fact",
  confidence: null,
  createdAt: null,
  sensitivity: null,
  sourceId: null,
  conceptIds: [],
  tags: [],
  products: [],
  areaIds: [],
  homeId: null,
  ...over,
});
const source = (id, date, over = {}) => ({
  id,
  title: id,
  headline: null,
  kind: null,
  date,
  claims: 1,
  byArea: {},
  decisions: 0,
  risks: 0,
  ...over,
});

test("the fit shows the whole world centred, or its width from the top when that would be too small", () => {
  const whole = fitCam(200, 100, 412, 312, 6);
  assert.equal(whole.k, 2 * 0.625);
  assert.equal(whole.x, (412 - 200 * whole.k) / 2);
  assert.equal(whole.y, (312 - 100 * whole.k) / 2);

  const tall = fitCam(100, 2000, 412, 412, 6);
  assert.equal(tall.k, 1.25, "a narrow tall world fits its width, capped at 1.25×");
  assert.equal(tall.y, 6, "from the top");

  const inset = fitCam(100, 100, 224, 300, 12, 52);
  assert.equal(inset.k, 1.25);
  assert.ok(inset.y >= 52, "the top inset stays clear for the path");
});

test("zooming keeps the point under the pointer fixed, and clamping keeps the world in view", () => {
  const c = { k: 1, x: 10, y: 20 };
  const z = zoomAt(c, 110, 70, 3);
  assert.equal((110 - z.x) / z.k, (110 - c.x) / c.k);
  assert.equal((70 - z.y) / z.k, (70 - c.y) / c.k);

  const lost = clampCam({ k: 1, x: 5000, y: -5000 }, 400, 300, 800, 600, 80);
  assert.equal(lost.x, 800 - 80);
  assert.equal(lost.y, 80 - 300);
  assert.deepEqual(clampCam({ k: 1, x: 10, y: 10 }, 400, 300, 800, 600), { k: 1, x: 10, y: 10 });
});

test("masonry puts each item into the shortest column, ties to the left, below the head", () => {
  const p = pack([50, 30, 10, 10], 2, S, 40);
  assert.deepEqual(p.cols, [0, 1, 1, 0]);
  assert.deepEqual(
    p.rects.map((r) => [r.x, r.y]),
    [
      [5, 45],
      [125, 45],
      [125, 85],
      [5, 105],
    ],
  );
  assert.equal(p.W, 5 * 2 + 2 * 100 + 20);
  assert.equal(p.H, 105 + 10 + 5);
  assert.deepEqual(pack([50, 30, 10, 10], 2, S, 40), p, "the same heights give the same places");
});

test("a spanning item takes the shortest run of columns and the full width of them", () => {
  const p = pack([30, 10, 20], 3, S, 0, [1, 1, 2]);
  assert.equal(p.cols[2], 1, "columns 1 and 2 are the lower pair");
  assert.equal(p.rects[2].y, 5 + 10 + 10);
  assert.equal(p.rects[2].w, 2 * 100 + 20);
  assert.equal(pack([10], 2, S, 0, [5]).rects[0].w, 220, "a span never exceeds the columns");
});

test("the column count is the one that reads biggest in the frame", () => {
  const items = [100, 100, 100, 100];
  assert.equal(packToFit(items, 4, S).count, 4, "a wide frame takes one row");
  assert.equal(packToFit(items, 0.25, S).count, 1, "a tall frame takes one column");
  assert.equal(packToFit(items, 4, S, 0, { min: 2, max: 2 }).count, 2);
  assert.equal(
    packToFit([10], 4, S, 0, { min: 1, max: 4 }).count,
    1,
    "never more columns than items",
  );
});

test("related pairs are listed once, strongest first, among the areas given", () => {
  const got = links([
    area("a", {
      related: [
        { id: "b", shared: 4 },
        { id: "c", shared: 9 },
        { id: "x", shared: 50 },
      ],
    }),
    area("b", {
      related: [
        { id: "a", shared: 4 },
        { id: "c", shared: 0 },
      ],
    }),
    area("c", {
      related: [
        { id: "a", shared: 9 },
        { id: "c", shared: 3 },
      ],
    }),
  ]);
  assert.deepEqual(got, [
    { a: "a", b: "c", shared: 9 },
    { a: "a", b: "b", shared: 4 },
  ]);
});

test("connectors join only boards in neighbouring columns that face each other, spaced apart", () => {
  const box = (x, y, h, col) => ({ x, y, w: 100, h, col });
  const boxes = new Map([
    ["a", box(0, 0, 400, 0)],
    ["b", box(150, 0, 400, 1)],
    ["c", box(150, 450, 100, 1)],
    ["d", box(300, 0, 400, 2)],
    ["e", box(0, 900, 100, 0)],
  ]);
  const got = connectors(
    [
      { a: "a", b: "b", shared: 9 },
      { a: "b", b: "a", shared: 8 },
      { a: "a", b: "d", shared: 7 },
      { a: "c", b: "e", shared: 6 },
      { a: "b", b: "d", shared: 5 },
    ],
    boxes,
    { spacing: 64, inset: 36 },
  );
  assert.deepEqual(
    got.map((c) => `${c.a}-${c.b}`),
    ["a-b", "b-a", "b-d"],
    "a–d skips a column; c and e do not face each other",
  );
  const [ab, ba] = got;
  assert.equal(ab.x1, 100);
  assert.equal(ab.x2, 150);
  assert.equal(ab.y1, 200, "the middle of the shared span");
  assert.ok(Math.abs(ba.y1 - ab.y1) >= 64, "a second connector in the same gap moves clear");
});

test("a connector says how much two areas share and the notable kinds among it", () => {
  assert.deepEqual(relationLabel(42, null), ["shares 42 claims", null]);
  assert.deepEqual(relationLabel(1, { decision: 3, risk: 5, fact: 20, question: 1 }), [
    "shares 1 claim",
    "5 risks · 3 decisions",
  ]);
  assert.deepEqual(relationLabel(12, { fact: 8, hypothesis: 4 }), [
    "shares 12 claims",
    "mostly facts",
  ]);
  assert.deepEqual(relationLabel(2, { hypothesis: 2 }), ["shares 2 claims", "mostly hypotheses"]);
  assert.deepEqual(
    sharedKinds(
      [
        dot("1", { areaIds: ["a", "b"] }),
        dot("2", { areaIds: ["a"] }),
        dot("3", { areaIds: ["b", "a"], kind: null }),
      ],
      "a",
      "b",
    ),
    { fact: 1, "": 1 },
  );
});

test("a sticky shows a finding's first sentence, cut at a word when it is long", () => {
  assert.equal(stickyText("Beta is gated. The team holds it until results repeat."), "Beta is gated.");
  assert.equal(stickyText("  Short   and spaced  "), "Short and spaced");
  const long = stickyText(`${"word ".repeat(40)}end.`, 50);
  assert.ok(long.endsWith("…") && long.length <= 51, long);
  assert.ok(!long.includes("wor…"), "never mid-word");
  assert.equal(
    stickyText("Costs ~$4K–$6K/mo (i.e. high). Next sentence."),
    "Costs ~$4K–$6K/mo (i.e. high).",
  );
});

test("an area's claims sit once each: child areas, then concepts, then domain tags, then the rest", () => {
  const top = area("top", {
    childIds: ["kid"],
    conceptIds: ["c1", "c2", "c-empty"],
    domains: ["domain/ops", "domain/sales"],
  });
  const kid = area("kid", { parentId: "top", stats: stats({ members: 2, byKind: { fact: 2 } }) });
  const areas = new Map([top, kid].map((a) => [a.id, a]));
  const concepts = new Map(
    [concept("c1", { members: 5 }), concept("c2"), concept("c-empty")].map((c) => [c.id, c]),
  );
  const dots = [
    dot("in-kid", { areaIds: ["kid", "top"], conceptIds: ["c1"] }),
    dot("in-c1", { areaIds: ["top"], conceptIds: ["c1", "c2"] }),
    dot("in-c2", { areaIds: ["top"], conceptIds: ["c2"], kind: "risk" }),
    dot("by-tag", { areaIds: ["top"], tags: ["#domain/sales"] }),
    dot("by-other-tag", { areaIds: ["top"], tags: ["domain/elsewhere"] }),
    dot("not-here", { areaIds: ["kid-only-elsewhere"] }),
  ];
  const slots = areaSlots(top, areas, concepts, dots);
  assert.deepEqual(
    slots.map((s) => [s.key, s.kind, s.title, s.dots.map((d) => d.path)]),
    [
      ["a:kid", "child", "kid", ["in-kid"]],
      ["c:c1", "concept", "c1", ["in-c1"]],
      ["c:c2", "concept", "c2", ["in-c2"]],
      ["c:c-empty", "concept", "c-empty", []],
      ["t:domain/sales", "tag", "#sales", ["by-tag"]],
      ["rest", "rest", "Elsewhere in this area", ["by-other-tag"]],
    ],
  );
  assert.deepEqual(slots[2].byKind, { risk: 1 });

  const counts = areaSlots(top, areas, concepts, null);
  assert.deepEqual(
    counts.map((s) => [s.key, s.total, s.dots]),
    [
      ["a:kid", 2, null],
      ["c:c1", 5, null],
      ["c:c2", 0, null],
      ["c:c-empty", 0, null],
    ],
    "without claims: the outline's counts, and no tag slots",
  );
  assert.equal(tagTitle("#domain/delivery"), "#delivery");
});

test("sources fall into week columns over their own range, empty weeks kept, undated last", () => {
  const bins = sourceBins([
    source("late", "2026-11-20"),
    source("first", "2026-11-02"),
    source("tuesday", "2026-11-03"),
    source("none", null),
  ]);
  assert.deepEqual(
    bins.map((b) => [b.key, b.label, b.sources.map((s) => s.id)]),
    [
      ["2026-11-02", "Nov 2", ["first", "tuesday"]],
      ["2026-11-09", "Nov 9", []],
      ["2026-11-16", "Nov 16", ["late"]],
      ["undated", "No date", ["none"]],
    ],
  );
});

test("sources over many weeks fall into months, and over many months into quarters", () => {
  const months = sourceBins([source("a", "2026-01-15"), source("b", "2026-04-02")], 8);
  assert.deepEqual(
    months.map((b) => [b.label, b.sources.length]),
    [
      ["Jan 2026", 1],
      ["Feb", 0],
      ["Mar", 0],
      ["Apr", 1],
    ],
  );
  const quarters = sourceBins([source("a", "2025-11-15"), source("b", "2026-08-02")], 4);
  assert.deepEqual(
    quarters.map((b) => [b.label, b.sources.length]),
    [
      ["Q4 2025", 1],
      ["Q1 2026", 0],
      ["Q2", 0],
      ["Q3", 1],
    ],
  );
});

test("the ledger groups decisions by the top-level area they live in, largest first", () => {
  const o = {
    areas: [
      area("top"),
      area("kid", { parentId: "top", title: "Kid" }),
      area("other", { title: "Other" }),
    ],
  };
  const got = ledger(
    [
      dot("d1", { kind: "decision", homeId: "kid" }),
      dot("d2", { kind: "decision", homeId: "top" }),
      dot("d3", { kind: "decision", homeId: null }),
      dot("q1", { kind: "question", homeId: "other" }),
    ],
    ["decision"],
    o,
  );
  assert.deepEqual(
    got.map((g) => [g.title, g.dots.map((d) => d.path)]),
    [
      ["top", ["d1", "d2"]],
      ["In no area", ["d3"]],
    ],
  );
  assert.equal(topOf(new Map(o.areas.map((a) => [a.id, a])), "kid"), "top");
  assert.equal(topOf(new Map(), null), null);
});
