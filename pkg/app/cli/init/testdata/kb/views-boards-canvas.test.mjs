import test from "node:test";
import assert from "node:assert/strict";
import {
  areaSlots,
  cardPicks,
  chainOrder,
  claimTimeline,
  conceptSlots,
  clampCam,
  connectors,
  fitCam,
  informative,
  ledger,
  links,
  pack,
  packToFit,
  readableCols,
  relationLabel,
  sharedKinds,
  sourceBins,
  findingProse,
  stickyText,
  tagTitle,
  topOf,
  zoomAt,
} from "../../templates/starters/kb/module/views/knowledge/boards/layout.ts";
import { claimBody } from "../../templates/starters/kb/module/views/knowledge/lib/decisions.ts";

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

test("zooming keeps the point under the pointer fixed", () => {
  const c = { k: 1, x: 10, y: 20 };
  const z = zoomAt(c, 110, 70, 3);
  assert.equal((110 - z.x) / z.k, (110 - c.x) / c.k);
  assert.equal((70 - z.y) / z.k, (70 - c.y) / c.k);

});

test("a fitted board only pans vertically when its contents are tall", () => {
  const fit = fitCam(800, 1600, 824, 652, 12, 52);
  const clamp = (cam) => clampCam(cam, 800, 1600, 824, 652, fit, 12, 52);
  assert.deepEqual(clamp({ ...fit, x: -5000, y: 5000 }), { k: 1, x: 12, y: 52 });
  assert.deepEqual(clamp({ ...fit, x: 5000, y: -5000 }), { k: 1, x: 12, y: -960 });

  const whole = fitCam(700, 600, 900, 664, 12, 52);
  assert.equal(whole.k, 1);
  assert.deepEqual(
    clampCam({ ...whole, x: 5000, y: -5000 }, 700, 600, 900, 664, whole, 12, 52),
    whole,
  );
});

test("boards can pan at other zooms, within the frame when the board fits", () => {
  const fit = fitCam(800, 600, 824, 664, 12, 52);
  const clamp = (k, x, y) => clampCam({ k, x, y }, 800, 600, 824, 664, fit, 12, 52);
  assert.deepEqual(clamp(2, 5000, -5000), { k: 2, x: 12, y: -548 });
  assert.deepEqual(clamp(2, -5000, 5000), { k: 2, x: -788, y: 52 });
  assert.deepEqual(clamp(0.95, 5000, -5000), { k: 0.95, x: 52, y: 52 });
  assert.deepEqual(clamp(0.95, -5000, 5000), { k: 0.95, x: 12, y: 82 });
  assert.deepEqual(clamp(0.95, 30, 65), { k: 0.95, x: 30, y: 65 });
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
  assert.deepEqual(relationLabel(1042, null), ["1,042 shared", null]);
  assert.deepEqual(relationLabel(31, { decision: 3, risk: 5, fact: 20, question: 1 }), [
    "31 shared",
    "5 risks",
  ]);
  assert.deepEqual(relationLabel(4, { decision: 1, fact: 3 }), ["4 shared", "1 decision"]);
  assert.deepEqual(relationLabel(12, { fact: 8, hypothesis: 4 }), ["12 shared", "mostly facts"]);
  assert.deepEqual(relationLabel(2, { hypothesis: 2 }), ["2 shared", "mostly hypotheses"]);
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
  assert.equal(
    stickyText("Beta is gated. The team holds it until results repeat."),
    "Beta is gated.",
  );
  assert.equal(stickyText("  Short   and spaced  "), "Short and spaced");
  assert.equal(
    stickyText("Funding layout liked. [[assertions/a-funding--r18]]"),
    "Funding layout liked.",
  );
  assert.equal(stickyText("The [[concepts/beta|beta]] gate holds."), "The beta gate holds.");
  assert.equal(
    findingProse("Two sources [[a/x]] agree. The [[c/beta|beta]] gate holds [[a/y]]."),
    "Two sources agree. The beta gate holds.",
  );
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

test("a note's prose drops HTML comments but keeps one quoted in code", () => {
  const note =
    "---\nid: x\n---\n\nUse `<!-- draft -->` or ``<!-- a `b` -->`` to hide text. <!-- TODO: cite --> Done.\n\n<!-- kb:state start -->\n## Current state\n";
  assert.equal(claimBody(note).text, "Use `<!-- draft -->` or ``<!-- a `b` -->`` to hide text.  Done.");
});

test("packing nothing ends, whatever minimum column count it is given", () => {
  const p = packToFit([], 1.4, S, 0, { min: Math.max(...[]), max: 4 }, []);
  assert.deepEqual(p.rects, []);
});

test("a concept's board holds a board per kind, or per neighborhood when it is split", () => {
  const c = concept("c", { members: 4, byKind: { fact: 1, question: 3 } });
  const dots = [
    dot("f1"),
    dot("q1", { kind: "question" }),
    dot("q2", { kind: "question" }),
    dot("q3", { kind: "question" }),
  ];
  assert.deepEqual(
    conceptSlots(c, dots, null).map((s) => [s.key, s.kind, s.title, s.total]),
    [
      ["k:question", "group", "Question", 3],
      ["k:fact", "group", "Fact", 1],
    ],
    "biggest kind first; the key is the step that opens its claims",
  );

  const quarters = {
    order: [
      { id: "billing", label: "Billing" },
      { id: "empty", label: "Empty" },
      { id: "unassigned", label: "Unassigned" },
    ],
    of: (d) => (d.path === "f1" || d.path === "q1" ? "billing" : "unassigned"),
  };
  const split = conceptSlots(c, dots, quarters, new Map([["n:billing", "How invoices flow."]]));
  assert.deepEqual(
    split.map((s) => [s.key, s.title, s.note, s.dots.map((d) => d.path)]),
    [
      ["n:billing", "Billing", "How invoices flow.", ["f1", "q1"]],
      ["n:unassigned", "Unassigned", null, ["q2", "q3"]],
    ],
    "neighborhoods in their order, empty ones dropped, claims grouped by kind",
  );

  assert.deepEqual(
    conceptSlots(c, null, quarters).map((s) => [s.key, s.total, s.dots, s.byKind]),
    [
      ["k:question", 3, null, { question: 3 }],
      ["k:fact", 1, null, { fact: 1 }],
    ],
    "without claims: the concept's counts by kind",
  );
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

test("the ledger counts a claim under every top-level area that holds it, as the area boards do", () => {
  const o = {
    areas: [
      area("top"),
      area("kid", { parentId: "top", title: "Kid" }),
      area("other", { title: "Other" }),
    ],
  };
  const got = ledger(
    [
      dot("d1", { kind: "decision", homeId: "kid", areaIds: ["kid", "top"] }),
      dot("d2", { kind: "decision", homeId: "top", areaIds: ["top", "other"] }),
      dot("d3", { kind: "decision", homeId: null }),
      dot("d4", { kind: "decision", homeId: "gone", areaIds: ["gone"] }),
      dot("q1", { kind: "question", homeId: "other", areaIds: ["other"] }),
    ],
    ["decision"],
    o,
  );
  assert.deepEqual(
    got.map((g) => [g.title, g.dots.map((d) => d.path)]),
    [
      ["top", ["d1", "d2"]],
      ["Other", ["d2"]],
      ["In no area", ["d3", "d4"]],
    ],
  );
  assert.equal(topOf(new Map(o.areas.map((a) => [a.id, a])), "kid"), "top");
  assert.equal(topOf(new Map(), null), null);
});

test("columns stay readable: as many as keep a column wide enough on screen, from the frame alone", () => {
  const s = { colW: 400, colGap: 100, rowGap: 40, margin: 30 };
  // 3 columns are 1460 wide: in a 1124-wide frame (1100 after padding) a column shows 301px.
  assert.equal(readableCols(1124, s, 280, { min: 1, max: 6 }), 3);
  assert.equal(readableCols(1124, s, 310, { min: 1, max: 6 }), 2);
  assert.equal(readableCols(600, s, 280, { min: 1, max: 6 }), 1);
  assert.equal(readableCols(600, s, 280, { min: 2, max: 6 }), 2, "never fewer than min");
  assert.equal(readableCols(99999, s, 280, { min: 1, max: 4 }), 4, "never more than max");

  const tall = fitCam(1000, 3000, 1012, 812, 6);
  assert.equal(tall.k, 1, "too small to read whole: fit the width");
  const ok = fitCam(1000, 1200, 1012, 812, 6);
  assert.ok(ok.k < 1 && ok.k > 0.6, "readable whole: fit it all");
  assert.equal(fitCam(1000, 1200, 1012, 812, 6, 6, 0.9).k, 1, "below minK: fit the width");
});

test("the strongest related areas are ordered side by side", () => {
  const items = ["a", "b", "c", "d", "e"].map((id) => ({ id }));
  const got = chainOrder(items, [
    { a: "a", b: "d", shared: 75 },
    { a: "b", b: "d", shared: 50 },
    { a: "a", b: "c", shared: 31 },
    { a: "b", b: "c", shared: 10 },
  ]);
  assert.deepEqual(
    got.map((x) => x.id),
    ["c", "a", "d", "b", "e"],
    "a–d first, then b at d's end, c at a's end; e has no link and keeps its place after",
  );
  assert.deepEqual(
    chainOrder(items, []).map((x) => x.id),
    ["a", "b", "c", "d", "e"],
  );
});

test("decisions are dated by their source, else by when they were added", () => {
  const sources = [source("s1", "2026-10-06"), source("s2", "2026-10-21"), source("s3", null)];
  const t = claimTimeline(
    [
      dot("d1", { kind: "decision", sourceId: "s1", createdAt: "2026-11-30T10:00:00Z" }),
      dot("d2", { kind: "decision", sourceId: "s2", createdAt: "2026-11-30T10:00:00Z" }),
      dot("d3", { kind: "decision", sourceId: "s3", createdAt: "2026-10-08T10:00:00Z" }),
      dot("d4", { kind: "decision", sourceId: null, createdAt: null }),
      dot("f1", { kind: "fact", sourceId: "s1" }),
    ],
    sources,
    ["decision"],
  );
  assert.equal(t.unit, "week");
  assert.deepEqual(
    t.bins.map((b) => [b.key, b.count, b.paths]),
    [
      ["2026-10-05", 2, ["d1", "d3"]],
      ["2026-10-12", 0, []],
      ["2026-10-19", 1, ["d2"]],
    ],
  );
  assert.equal(t.max, 2);
  assert.deepEqual(
    [t.bySource, t.byAdded],
    [2, 1],
    "an undated source falls back to the date added",
  );

  const long = claimTimeline(
    [dot("a", { kind: "decision", sourceId: "s1" }), dot("b", { kind: "decision", sourceId: "x" })],
    [source("s1", "2026-01-15"), source("x", "2026-08-02")],
    ["decision"],
  );
  assert.equal(long.unit, "month");
  assert.deepEqual(
    long.bins.map((b) => [b.label, b.count]),
    [
      ["Jan 2026", 1],
      ["Feb", 0],
      ["Mar", 0],
      ["Apr", 0],
      ["May", 0],
      ["Jun", 0],
      ["Jul", 0],
      ["Aug", 1],
    ],
  );
  assert.equal(claimTimeline([dot("f", { kind: "fact" })], [], ["decision"]), null);
});

test("readable cards show risks, then decisions, then questions, newest first, then the rest", () => {
  const dots = [
    dot("f1", { kind: "fact", createdAt: "2026-11-02" }),
    dot("q1", { kind: "question", createdAt: "2026-11-03" }),
    dot("d-old", { kind: "decision", createdAt: "2026-10-01" }),
    dot("d-new", { kind: "decision", createdAt: "2026-11-01" }),
    dot("r1", { kind: "risk", createdAt: "2026-09-01" }),
  ];
  const { shown, rest } = cardPicks(dots, 3);
  assert.deepEqual(
    shown.map((d) => d.path),
    ["r1", "d-new", "d-old"],
  );
  assert.deepEqual(
    rest.map((d) => d.path),
    ["q1", "f1"],
  );
});

test("a lens with fewer than two non-empty cells or bins says nothing and is left off", () => {
  assert.equal(informative([0, 23, 0, null]), false);
  assert.equal(informative([3, 0, 1]), true);
  assert.equal(informative([]), false);
});
