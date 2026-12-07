import test from "node:test";
import assert from "node:assert/strict";
import {
  MAX_CARDS,
  cardLayout,
  decisionTimeline,
  findingProblems,
  fold,
  joinPath,
  kindBreakdown,
  resolveBoard,
  riskMatrix,
  step,
  summaryBadge,
  topAreas,
} from "../../templates/starters/kb/module/views/knowledge/boards/model.ts";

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
  title: id.replace(/^areas\//, "").replace(/\.md$/, ""),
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
  title: id.replace(/^concepts\//, "").replace(/\.md$/, ""),
  headline: null,
  members: 0,
  byKind: {},
  byConfidence: {},
  areaIds: [],
  ...over,
});
const outline = (areas, concepts = []) => ({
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
});

test("the top board lists top-level areas, pinned first, then by id", () => {
  const o = outline([
    area("areas/zeta.md"),
    area("areas/alpha.md"),
    area("areas/alpha/child.md", { parentId: "areas/alpha.md" }),
    area("areas/pinned-low.md", { pin: { x: 0.1, y: 0.9 } }),
    area("areas/pinned-high.md", { pin: { x: 0.8, y: 0.1 } }),
  ]);
  assert.deepEqual(
    topAreas(o).map((a) => a.id),
    ["areas/pinned-high.md", "areas/pinned-low.md", "areas/alpha.md", "areas/zeta.md"],
  );
  const board = resolveBoard(o, "");
  assert.equal(board.view.kind, "cards");
  assert.equal(board.view.area, null);
  assert.deepEqual(board.crumbs, [{ label: "Areas", path: "" }]);
});

test("a path walks into an area, a concept and a kind; unknown steps and everything after them drop", () => {
  const o = outline(
    [
      area("areas/one.md", {
        childIds: ["areas/one/sub.md"],
        conceptIds: ["concepts/b.md", "concepts/a.md", "concepts/gone.md"],
      }),
      area("areas/one/sub.md", { parentId: "areas/one.md" }),
    ],
    [
      concept("concepts/a.md", { members: 40, byKind: { risk: 30, fact: 10 } }),
      concept("concepts/b.md"),
    ],
  );
  const areaBoard = resolveBoard(o, step.area("areas/one.md"));
  assert.equal(areaBoard.view.kind, "cards");
  assert.deepEqual(
    areaBoard.view.areas.map((a) => a.id),
    ["areas/one/sub.md"],
  );
  assert.deepEqual(
    areaBoard.view.concepts.map((c) => c.id),
    ["concepts/a.md", "concepts/b.md"],
  );

  const deep = joinPath([
    step.area("areas/one.md"),
    step.concept("concepts/a.md"),
    step.kind("risk"),
  ]);
  const claims = resolveBoard(o, deep);
  assert.equal(claims.view.kind, "claims");
  assert.equal(claims.view.count, 30);
  assert.deepEqual(
    claims.crumbs.map((c) => c.label),
    ["Areas", "one", "a", "Risk"],
  );
  assert.equal(
    claims.crumbs[2].path,
    joinPath([step.area("areas/one.md"), step.concept("concepts/a.md")]),
  );

  const broken = resolveBoard(
    o,
    joinPath([step.area("areas/one.md"), step.concept("concepts/missing.md"), step.kind("risk")]),
  );
  assert.equal(broken.path, step.area("areas/one.md"));
  assert.equal(
    resolveBoard(o, joinPath([step.area("areas/one.md"), step.kind("risk")])).path,
    step.area("areas/one.md"),
  );

  // Overview ledger and sources sub-boards resolve from top level, not inside an area.
  const ledgerBoard = resolveBoard(o, step.ledger());
  assert.equal(ledgerBoard.view.kind, "ledger");
  assert.deepEqual(
    ledgerBoard.crumbs.map((c) => c.path),
    ["", step.ledger()],
  );
  const sourcesBoard = resolveBoard(o, step.sources());
  assert.equal(sourcesBoard.view.kind, "sources");
  assert.deepEqual(
    sourcesBoard.crumbs.map((c) => c.path),
    ["", step.sources()],
  );
  assert.equal(
    resolveBoard(o, joinPath([step.area("areas/one.md"), step.ledger()])).path,
    step.area("areas/one.md"),
  );
});

test("a board never shows more than a screen of cards, and its groups open as sub-boards", () => {
  const ids = Array.from({ length: 60 }, (_, i) => `concepts/c${String(i).padStart(2, "0")}.md`);
  const concepts = ids.map((id, i) => concept(id, { byKind: i % 3 ? { fact: 5 } : { risk: 5 } }));
  const big = area("areas/big.md", { conceptIds: ids });
  const o = outline([big], concepts);
  const board = resolveBoard(o, step.area(big.id));
  const layout = cardLayout(board.view);
  assert.equal(layout.concepts.items.length, 0);
  assert.ok(layout.concepts.groups.length <= MAX_CARDS);
  // No child areas, so the child keyer gives one group and the kind keyer takes over.
  assert.deepEqual(
    layout.concepts.groups.map((g) => g.label),
    ["Mostly risks and questions", "Mostly statements"],
  );

  const statements = layout.concepts.groups.find((g) => g.label === "Mostly statements");
  const sub = resolveBoard(
    o,
    joinPath([step.area(big.id), step.group("concepts", statements.key)]),
  );
  assert.equal(sub.view.kind, "cards");
  assert.equal(sub.view.group, "Mostly statements");
  assert.equal(sub.view.area.id, big.id);
  assert.equal(sub.view.concepts.length, 40);
  // 40 concepts of one kind still pass a screen: the sub-board folds into alphabetical ranges.
  const subLayout = cardLayout(sub.view);
  assert.ok(subLayout.concepts.groups.length >= 2 && subLayout.concepts.groups.length <= MAX_CARDS);
  assert.ok(subLayout.concepts.groups.every((g) => g.items.length <= MAX_CARDS));
  assert.match(subLayout.concepts.groups[0].label, /^c01 to c\d\d$/);
  const range = subLayout.concepts.groups[1];
  const leaf = resolveBoard(
    o,
    joinPath([
      step.area(big.id),
      step.group("concepts", statements.key),
      step.group("concepts", range.key),
    ]),
  );
  assert.deepEqual(
    leaf.view.concepts.map((c) => c.id),
    range.items.map((c) => c.id),
  );
});

test("concepts shared with a child area group under that child", () => {
  const ids = Array.from({ length: 30 }, (_, i) => `concepts/k${i}.md`);
  const parent = area("areas/p.md", { childIds: ["areas/p/kid.md"], conceptIds: ids });
  const kid = area("areas/p/kid.md", { parentId: parent.id, title: "Kid" });
  const concepts = ids.map((id, i) =>
    concept(id, { areaIds: i < 10 ? [parent.id, kid.id] : [parent.id] }),
  );
  const layout = cardLayout(
    resolveBoard(outline([parent, kid], concepts), step.area(parent.id)).view,
  );
  assert.deepEqual(
    layout.areas.items.map((a) => a.id),
    [kid.id],
  );
  assert.deepEqual(
    layout.concepts.groups.map((g) => [g.label, g.items.length]),
    [
      ["Only in p", 20],
      ["With Kid", 10],
    ],
  );
});

test("fold keeps a list that fits and is deterministic for the same input", () => {
  const items = Array.from({ length: 5 }, (_, i) => ({ id: `x${i}`, title: `X ${i}` }));
  assert.deepEqual(fold(items, [], 6), { items, groups: [] });
  const many = Array.from({ length: 100 }, (_, i) => ({
    id: `y${i}`,
    title: `Y ${String(i).padStart(3, "0")}`,
  }));
  const a = fold(many, [], 10),
    b = fold([...many].reverse(), [], 10);
  assert.deepEqual(
    a.groups.map((g) => g.key),
    b.groups.map((g) => g.key),
  );
  assert.deepEqual(a.groups[0].items, b.groups[0].items);
  assert.equal(
    a.groups.reduce((n, g) => n + g.items.length, 0),
    100,
  );
});

test("the risk matrix crosses risk-group kinds with confidence, weakest first, and loads cells without joint counts", () => {
  const s = stats({
    byKind: { risk: 7, question: 2, fact: 50 },
    byConfidence: { validated: 30, guess: 10, odd: 1, "": 2 },
    byKindConfidence: { risk: { guess: 4, validated: 3 }, question: { "": 2 } },
  });
  const m = riskMatrix(s);
  assert.deepEqual(m.rows, [
    { kind: "risk", total: 7 },
    { kind: "question", total: 2 },
  ]);
  assert.deepEqual(m.cols, ["guess", "validated", "odd", ""]);
  assert.deepEqual(m.cells, [
    [4, 3, 0, 0],
    [0, 0, 0, 2],
  ]);
  assert.equal(m.max, 4);
  const { byKindConfidence, ...withoutJoint } = s;
  assert.ok(
    riskMatrix(withoutJoint)
      .cells.flat()
      .every((c) => c === null),
  );
  assert.equal(riskMatrix(stats({ byKind: { fact: 3 } })), null);
});

test("the decision timeline bins over the data's own range", () => {
  const weekly = decisionTimeline(
    stats({
      decisionsPerWeek: [
        { week: "2026-03-02", count: 2 },
        { week: "2026-03-23", count: 5 },
      ],
    }),
  );
  assert.equal(weekly.unit, "week");
  assert.deepEqual(
    weekly.bins.map((b) => [b.key, b.count]),
    [
      ["2026-03-02", 2],
      ["2026-03-09", 0],
      ["2026-03-16", 0],
      ["2026-03-23", 5],
    ],
  );
  assert.equal(weekly.bins[0].label, "Mar 2");

  const long = decisionTimeline(
    stats({
      perMonth: [
        { month: "2025-11", count: 3 },
        { month: "2026-06", count: 9 },
      ],
      decisionsPerWeek: [
        { week: "2025-11-03", count: 1 },
        { week: "2026-06-01", count: 1 },
      ],
      decisionsPerMonth: [{ month: "2025-12", count: 4 }],
    }),
  );
  assert.equal(long.unit, "month");
  assert.equal(long.series, "decisions");
  assert.deepEqual(
    long.bins.map((b) => b.key),
    ["2025-11", "2025-12", "2026-01", "2026-02", "2026-03", "2026-04", "2026-05", "2026-06"],
  );
  assert.deepEqual(
    long.bins.map((b) => b.count),
    [0, 4, 0, 0, 0, 0, 0, 0],
  );
  assert.deepEqual(long.bins.map((b) => b.label).slice(0, 3), ["Nov 2025", "Dec", "Jan 2026"]);
  assert.equal(long.max, 4);

  const fallback = decisionTimeline(
    stats({
      perMonth: [
        { month: "2026-01", count: 2 },
        { month: "2026-02", count: 1 },
      ],
    }),
  );
  assert.equal(fallback.series, "claims");
  assert.deepEqual(
    fallback.bins.map((b) => b.count),
    [2, 1],
  );
  assert.equal(decisionTimeline(stats()), null);
});

test("kind breakdown groups member counts by kind group", () => {
  assert.deepEqual(
    kindBreakdown({ fact: 3, observation: 5, risk: 2, custom: 1, "": 4, decision: 0 }),
    [
      {
        group: "statements",
        label: "Statements",
        total: 8,
        kinds: [
          { kind: "observation", count: 5 },
          { kind: "fact", count: 3 },
        ],
      },
      {
        group: "risks",
        label: "Risks and questions",
        total: 2,
        kinds: [{ kind: "risk", count: 2 }],
      },
      {
        group: "other",
        label: "Other kinds",
        total: 5,
        kinds: [
          { kind: "", count: 4 },
          { kind: "custom", count: 1 },
        ],
      },
    ],
  );
});

test("the summary badge pairs the date with newer claims", () => {
  const now = new Date("2026-12-10T00:00:00Z");
  assert.equal(
    summaryBadge(
      area("a", {
        summary: "Text.",
        summarizedAt: "2026-12-06T09:00:00Z",
        stats: stats({ newSince: 214 }),
      }),
      now,
    ),
    "Summarized Dec 6, 214 newer claims",
  );
  assert.equal(
    summaryBadge(
      area("a", { summary: "Text.", summarizedAt: "2025-03-01", stats: stats({ newSince: 1 }) }),
      now,
    ),
    "Summarized Mar 1, 2025, 1 newer claim",
  );
  assert.equal(
    summaryBadge(area("a", { summary: "Text.", summarizedAt: "2026-12-06" }), now),
    "Summarized Dec 6",
  );
  assert.equal(summaryBadge(area("a"), now), "Not summarized yet");
});

test("finding problems name each failing citation once", () => {
  assert.deepEqual(findingProblems({ text: "t", citations: [{ path: "a", title: "A" }] }), []);
  assert.deepEqual(
    findingProblems({
      text: "t",
      citations: [
        { path: "a", title: "A", problem: "edited" },
        { path: "b", title: "B", problem: "edited" },
        { path: "c", title: "C", problem: "withdrawn" },
      ],
    }),
    ["cites an edited claim", "cites a withdrawn claim"],
  );
});

test("a chat pick stays under the host's descriptor limit and keeps a one-line label", async () => {
  const { areaCite, findingCite } =
    await import("../../templates/starters/kb/module/views/knowledge/lib/cite.ts");
  const long = (i) => `areas/${"deep/".repeat(80)}child-${i}.md`;
  const big = areaCite({
    id: "areas/a.md",
    title: "A",
    summary: "word ".repeat(4000),
    childIds: Array.from({ length: 40 }, (_, i) => long(i)),
  })["data-rhizome-cite"];
  const parsed = JSON.parse(big);

  assert.ok(big.length <= 16 * 1024, `${big.length}`);
  assert.equal(parsed.inspection.coverage, "partial");
  assert.ok(parsed.inspection.related.length > 0);
  assert.ok(parsed.inspection.values.summary.length <= 2001);
  assert.equal(parsed.inspection.lookups.length, 1);

  const finding = JSON.parse(
    findingCite(
      "areas/a.md",
      { text: "First line\nsecond [[assertions/a1|A1]]", citations: [] },
      0,
    )["data-rhizome-cite"],
  );
  assert.equal(finding.label, "First line second A1");
});
