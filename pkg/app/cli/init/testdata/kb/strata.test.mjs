import assert from "node:assert/strict";
import test from "node:test";
import {
  OTHER,
  addMonths,
  added,
  bandIndex,
  areaPath,
  bandColors,
  buildBands,
  claimEvents,
  clampWindow,
  curveAt,
  dataDays,
  datedSources,
  dayOf,
  isoOf,
  kbSpan,
  labelSpot,
  lerpWindow,
  linePath,
  panWindowBy,
  parseWindow,
  slices,
  stackWindow,
  yScale,
  zoomWindowAt,
} from "../../templates/starters/kb/module/views/knowledge/strata/layout.ts";
import {
  binStart,
  dodge,
  fit,
  glyph,
  kindName,
  periodName,
  periodOf,
  periods,
  layoutPins,
  pinSet,
  shortName,
  sourceKind,
  spanLabel,
  ticks,
} from "../../templates/starters/kb/module/views/knowledge/strata/pins.ts";

const MONTHS = ["2026-01", "2026-02", "2026-03", "2026-04", "2026-05", "2026-06"];

function area(id, members, perMonth, extra = {}) {
  return {
    id,
    title: id.replace("areas/", "Area "),
    parentId: null,
    depth: 0,
    childIds: [],
    conceptIds: [],
    domains: [],
    products: [],
    summary: null,
    summarizedAt: null,
    findings: [],
    stats: {
      members,
      byKind: {},
      byConfidence: {},
      perMonth: perMonth.map(([month, count]) => ({ month, count })),
      openRisks: 0,
      decisions: 0,
      restricted: 0,
      newSince: 0,
      changedCitations: 0,
      newSources: 0,
    },
    related: [],
    tooBig: false,
    ...extra,
  };
}

function source(id, date, claims, byArea = {}, kind = "meeting") {
  return {
    id,
    title: `Source ${id}`,
    headline: `Headline ${id}`,
    kind,
    date,
    claims,
    byArea,
    decisions: 1,
    risks: 0,
  };
}

function outline(areas, sources = [], months = MONTHS) {
  return {
    areas,
    concepts: [],
    sources,
    total: 0,
    unfiled: 0,
    byKind: {},
    byConfidence: {},
    months,
    products: [],
    product: "",
  };
}

const sum = (a) => a.reduce((s, v) => s + v, 0);

test("days are UTC day numbers and spans are whole months widened to dated sources", () => {
  assert.equal(isoOf(dayOf("2026-11-04")), "2026-11-04");
  assert.equal(isoOf(addMonths(dayOf("2026-11-04"), 0)), "2026-11-01");
  assert.equal(isoOf(addMonths(dayOf("2026-12-31"), 1)), "2027-01-01");
  assert.ok(Number.isNaN(dayOf("not a date")));

  const sources = datedSources([
    source("s2", "2026-07-09", 3),
    source("s1", null, 3),
    source("s0", "2025-12-30", 2),
  ]);
  assert.deepEqual(
    sources.map((s) => s.id),
    ["s0", "s2"],
  );
  const span = kbSpan(outline([], sources), sources);
  assert.equal(isoOf(span.start), "2025-12-27", "a few days before the first source");
  assert.equal(isoOf(span.end), "2026-07-13", "a few days after the last source");
  const one = datedSources([source("s9", "2026-03-10", 1)]),
    quiet = kbSpan(outline([], one), one);
  assert.equal(isoOf(quiet.start), "2026-01-01", "months without sources keep their edges");
  assert.equal(isoOf(quiet.end), "2026-07-01");
  assert.equal(kbSpan(outline([], [], []), []), null);

  const year = { start: dayOf("2026-01-01"), end: dayOf("2027-01-01") };
  assert.deepEqual(parseWindow("2026-03-01", "2026-04-01", year), {
    start: dayOf("2026-03-01"),
    end: dayOf("2026-04-01"),
  });
  assert.deepEqual(parseWindow("2025-06-01", "2026-02-01", year), {
    start: year.start,
    end: dayOf("2026-02-01"),
  });
  assert.deepEqual(parseWindow("2026-03-01", undefined, year), year);
  assert.deepEqual(parseWindow("2026-04-01", "2026-03-01", year), year);
  assert.deepEqual(parseWindow("junk", "2026-03-01", year), year);
});

test("bands are the top 8 top-level areas by members with the rest folded into Other", () => {
  const areas = Array.from({ length: 11 }, (_, i) =>
    area(`areas/a${String(i).padStart(2, "0")}`, 100 - i, [["2026-01", 5]]),
  );
  areas.push(area("areas/child", 500, [["2026-01", 5]], { parentId: "areas/a00", depth: 1 }));
  const o = outline(areas),
    span = kbSpan(o, []);
  const bands = buildBands(o, [], span, false);
  assert.equal(bands.length, 9);
  const other = bands.find((b) => b.key === OTHER);
  assert.deepEqual(
    other.areas.map((a) => a.id),
    ["areas/a08", "areas/a09", "areas/a10"],
  );
  assert.equal(other.title, "Other areas (3)");
  assert.ok(
    !bands.some((b) => b.key === "areas/child"),
    "child areas fold into their parent's band",
  );

  assert.equal(buildBands(o, [], span, true).length, 11, "expanded shows every area");
  const nine = outline(areas.slice(0, 9));
  assert.equal(
    buildBands(nine, [], kbSpan(nine, []), false).length,
    9,
    "one leftover area is shown, not folded",
  );
});

test("claims sit on their source's date and the rest keep their creation bins' shape", () => {
  const sources = datedSources([source("s1", "2026-01-15", 4, { "areas/alpha": 4 })]);
  const o = outline([
    area("areas/alpha", 30, [
      ["2026-01", 20],
      ["2026-03", 10],
    ]),
    area("areas/beta", 12, [["2026-02", 12]]),
  ]);
  const span = kbSpan(o, sources),
    bands = buildBands(o, sources, span, false);
  const alpha = bands.find((b) => b.key === "areas/alpha"),
    beta = bands.find((b) => b.key === "areas/beta");
  const jan15 = dayOf("2026-01-15") - span.start;
  // 4 claims from the dated source land on its day; the other 26 follow the creation bins (20:10).
  const feb1 = dayOf("2026-02-01") - span.start,
    mar1 = dayOf("2026-03-01") - span.start;
  assert.ok(alpha.daily[jan15] > 4);
  assert.ok(Math.abs(sum(alpha.daily.slice(0, feb1)) - (4 + (26 * 20) / 30)) < 1e-9);
  assert.ok(Math.abs(sum(alpha.daily.slice(mar1)) - (26 * 10) / 30) < 1e-9);
  assert.ok(Math.abs(alpha.cum.at(-1) - 30) < 1e-9);
  const feb = dayOf("2026-02-01") - span.start;
  assert.ok(Math.abs(beta.daily[feb] - 12 / 28) < 1e-9, "no source: spread evenly over the month");
  assert.ok(Math.abs(beta.cum.at(-1) - 12) < 1e-9);
  assert.deepEqual(
    bands.map((b) => b.key),
    ["areas/alpha", "areas/beta"],
    "earliest-forming band is bedrock",
  );

  const weekly = outline([area("areas/alpha", 7, [["2026-01", 7]], {})]);
  weekly.areas[0].stats.perWeek = [{ week: "2026-01-12", count: 7 }];
  const weeklySpan = kbSpan(weekly, []),
    [w] = buildBands(weekly, [], weeklySpan, false);
  const mon = dayOf("2026-01-12") - weeklySpan.start;
  assert.equal(w.daily[mon], 1, "weekly counts win over monthly and spread over the week");
  assert.equal(w.daily[mon - 1], 0);
});

test("with home counts each claim is drawn once, in its home area's top-level band", () => {
  // Alpha holds 10 claims, 4 of them shared with Beta; child Gamma (under Beta) is home to 3 more.
  const homed = (id, members, home, weeks, extra = {}) => {
    const a = area(id, members, [], extra);
    a.stats.home = home;
    a.stats.homePerWeek = weeks.map(([week, count]) => ({ week, count }));
    return a;
  };
  const o = outline([
    homed("areas/alpha", 10, 6, [["2026-01-05", 6]]),
    homed("areas/beta", 9, 2, [["2026-01-05", 2]], { childIds: ["areas/gamma"] }),
    homed("areas/gamma", 3, 3, [["2026-01-12", 3]], { parentId: "areas/beta", depth: 1 }),
  ]);
  const sources = datedSources(
    [
      {
        ...source("s1", "2026-01-06", 5, { "areas/alpha": 4, "areas/beta": 4 }),
        byHome: { "areas/alpha": 3, "areas/gamma": 2 },
      },
    ],
    o.areas,
  );
  assert.deepEqual(sources[0].roots, { "areas/alpha": 3, "areas/beta": 2 }, "home areas roll up");
  const span = kbSpan(o, sources),
    bands = buildBands(o, sources, span, false);
  assert.deepEqual(
    bands.map((b) => b.key).sort(),
    ["areas/alpha", "areas/beta"],
    "only top-level bands",
  );
  const total = sum(bands.map((b) => b.cum.at(-1)));
  assert.ok(Math.abs(total - 11) < 1e-9, "6 + 2 + 3 distinct claims, not 10 + 9 memberships");
  const beta = bands.find((b) => b.key === "areas/beta");
  assert.ok(Math.abs(beta.cum.at(-1) - 5) < 1e-9, "a child's home claims count in its root");
  assert.equal(beta.daily[dayOf("2026-01-06") - span.start] >= 2, true, "dated ones on the day");
});

test("data days are the first and last days the bands gain claims", () => {
  const o = outline([area("areas/alpha", 4, [["2026-01", 4]])]);
  const sources = datedSources([
    source("s1", "2026-01-10", 1, { "areas/alpha": 1 }),
    source("s2", "2026-01-20", 3, { "areas/alpha": 3 }),
  ]);
  const span = { start: dayOf("2026-01-01"), end: dayOf("2026-02-01") },
    bands = buildBands(o, sources, span, false);
  const days = dataDays(bands, span);
  assert.equal(isoOf(days.start), "2026-01-10");
  assert.equal(isoOf(days.end - 1), "2026-01-20");
});

test("band colours depend on ids only and stay distinct up to the palette size", () => {
  const ids = Array.from({ length: 12 }, (_, i) => `areas/region-${i}`);
  const a = bandColors(ids),
    b = bandColors([...ids].reverse());
  assert.deepEqual([...a].sort(), [...b].sort());
  assert.equal(new Set(a.values()).size, 12);
});

test("the stack shows claims held, or claims added since the window opened when zoomed", () => {
  const o = outline([
    area("areas/alpha", 30, [
      ["2026-01", 10],
      ["2026-03", 20],
    ]),
    area("areas/beta", 12, [["2026-02", 12]]),
  ]);
  const span = kbSpan(o, []),
    bands = buildBands(o, [], span, false);
  const full = stackWindow(bands, span, span);
  assert.equal(full.base, -1);
  assert.ok(Math.abs(full.max - 42) < 1e-9);
  assert.ok(full.days.length <= 362);
  const top = full.layers.at(-1);
  assert.ok(top.y0.every((v, i) => v <= top.y1[i]));

  const march = { start: dayOf("2026-03-01"), end: dayOf("2026-04-01") };
  const zoomed = stackWindow(bands, span, march);
  assert.equal(zoomed.base, march.start - span.start - 1);
  assert.ok(Math.abs(zoomed.max - 20) < 1e-9, "only March's 20 new claims show");
  assert.equal(zoomed.days[0], march.start - span.start - 1, "starts a day early, at zero");
  assert.ok(zoomed.layers.every((l) => l.y1[0] === l.y0[0]));
});

test("a hovered source lights what it added to each band from its date on", () => {
  const sources = datedSources([
    source("s1", "2026-01-15", 6, { "areas/alpha": 4, "areas/beta": 2, "areas/child": 9 }),
  ]);
  const o = outline([
    area("areas/alpha", 4, [["2026-01", 4]]),
    area("areas/beta", 2, [["2026-01", 2]]),
  ]);
  const span = kbSpan(o, sources),
    bands = buildBands(o, sources, span, false),
    stack = stackWindow(bands, span, span);
  const lit = slices(stack, sources, span.start, bandIndex(bands));
  assert.deepEqual(
    [...lit.keys()].sort(),
    ["areas/alpha", "areas/beta"],
    "areas without a band are skipped",
  );
  const at = stack.days.findIndex((d) => d >= dayOf("2026-01-15") - span.start);
  assert.equal(lit.get("areas/alpha")[at - 1], 0);
  assert.equal(lit.get("areas/alpha")[at], 4);
  assert.equal(lit.get("areas/beta").at(-1), 2);
});

test("compressed heights lift small values; linear keeps them proportional", () => {
  const linear = yScale(1000, false, 0, 100),
    compressed = yScale(1000, true, 0, 100);
  assert.equal(linear(0), 100);
  assert.equal(compressed(0), 100);
  assert.ok(100 - compressed(10) > 3 * (100 - linear(10)));
  assert.ok(Math.abs(linear(1040) - 0) < 1e-9);
});

test("monotone curves pass through their points and never overshoot a step", () => {
  const xs = [0, 10, 20, 30, 40],
    ys = [100, 100, 40, 40, 40];
  const at = curveAt(xs, ys);
  xs.forEach((x, i) => assert.ok(Math.abs(at(x) - ys[i]) < 1e-9));
  for (let x = 0; x <= 40; x += 0.5) assert.ok(at(x) <= 100 + 1e-9 && at(x) >= 40 - 1e-9);
  const d = areaPath(xs, ys, [100, 100, 100, 100, 100]);
  assert.match(d, /^M0,100C.*L40,100C.*Z$/);
});

test("weeks start on Monday and periods are named", () => {
  assert.equal(isoOf(binStart(dayOf("2026-11-04"), "week")), "2026-11-02");
  assert.equal(isoOf(binStart(dayOf("2026-11-02"), "week")), "2026-11-02");
  assert.equal(isoOf(binStart(dayOf("2026-11-04"), "quarter")), "2026-10-01");
  assert.equal(periodName("quarter", dayOf("2026-10-01")), "Q4 2026");
  assert.equal(periodName("month", dayOf("2026-10-01")), "October 2026");
  assert.equal(periodName("week", dayOf("2026-11-02")), "Week of Nov 2, 2026");
  assert.equal(periodOf({ start: dayOf("2026-10-01"), end: dayOf("2026-11-01") }), "month");
  assert.equal(periodOf({ start: dayOf("2026-10-03"), end: dayOf("2026-11-01") }), null);
  assert.equal(sourceKind("Meeting"), "meeting");
  assert.equal(sourceKind("reference"), "other");
  assert.equal(sourceKind(null), "other");
});

test("pins stay individual where they fit, crowded weeks group, else months or quarters", () => {
  const few = datedSources([
    source("s1", "2026-01-05", 3),
    source("s2", "2026-01-20", 30, {}, "brief"),
  ]);
  const span = { start: dayOf("2026-01-01"), end: dayOf("2026-02-01") };
  const one = pinSet(few, span, 600);
  assert.equal(one.gran, null);
  assert.deepEqual(
    one.items.map((i) => i.key),
    ["s1", "s2"],
  );

  // One quiet week and one crowded one: only the crowded week groups.
  const mixed = datedSources([
    source("q1", "2026-01-05", 4),
    source("q2", "2026-01-07", 6),
    ...Array.from({ length: 20 }, (_, i) => source(`c${i}`, "2026-01-14", 2)),
  ]);
  const set = pinSet(mixed, span, 300);
  assert.equal(set.gran, "week");
  assert.deepEqual(
    set.items.map((i) => (i.gran ? `${i.gran}:${isoOf(i.start)}:${i.sources.length}` : i.key)),
    ["q1", "q2", "week:2026-01-12:20"],
  );

  const many = datedSources(
    Array.from({ length: 2000 }, (_, i) =>
      source(`s${i}`, isoOf(dayOf("2026-01-01") + (i % 540)), 1 + (i % 40), { "areas/alpha": 1 }),
    ),
  );
  const year = { start: dayOf("2026-01-01"), end: dayOf("2027-07-01") };
  const coarse = pinSet(many, year, 680);
  assert.ok(coarse.gran === "month" || coarse.gran === "quarter");
  assert.ok(coarse.items.length * 30 <= 680 || coarse.gran === "quarter");
  assert.ok(coarse.items.length <= 100, "never more than about 100 marks");
  assert.equal(sum(coarse.items.map((i) => i.sources.length)), 2000);
  assert.equal(coarse.items[0].byArea.get("areas/alpha"), coarse.items[0].sources.length);
  assert.equal(pinSet(many, year, 60).gran, "quarter", "quarters always, however tight");

  const august = { start: dayOf("2026-08-01"), end: dayOf("2026-09-01") },
    weeks = pinSet(many, august, 200);
  assert.equal(weeks.gran, "week");
  const edge = weeks.items[0];
  assert.equal(isoOf(edge.start), "2026-07-27", "a bin keeps its whole week for naming and zoom");
  assert.equal(
    edge.at,
    (dayOf("2026-08-01") + dayOf("2026-08-03")) / 2,
    "but pins inside the window",
  );

  const lone = pinSet(datedSources([source("l1", "2026-03-04", 5)]), year, 10);
  assert.equal(lone.items[0].gran, null, "a period of one source is that source");
});

test("dodge keeps marks apart and inside the frame", () => {
  const items = [
    { x: 10, w: 20 },
    { x: 12, w: 20 },
    { x: 14, w: 20 },
    { x: 95, w: 20 },
  ];
  const px = dodge(items, 0, 100);
  for (let i = 1; i < px.length; i++) assert.ok(px[i] - px[i - 1] >= 20 - 1e-9);
  assert.ok(px[0] >= 10 && px.at(-1) <= 90);
});

const measure = (text, font) => text.length * (font === "sub" ? 5 : 6);

test("labels truncate, sit in rows when few and rotate when crowded, in a zone sized to them", () => {
  assert.equal(fit("A long label", 1000, "main", measure), "A long label");
  assert.equal(fit("A long label", 30, "main", measure), "A lo…");
  const frame = { left: 0, right: 800, labelTop: 10, maxZone: 140 };
  const few = pinSet(
    datedSources([source("s1", "2026-01-05", 3), source("s2", "2026-01-20", 9)]),
    { start: dayOf("2026-01-01"), end: dayOf("2026-02-01") },
    680,
  );
  const xOf = (d) => ((d - dayOf("2026-01-01")) / 31) * 800;
  const rows = layoutPins(few, frame, xOf, measure),
    placed = rows.place(() => 300);
  assert.equal(rows.labelBase, 42, "one row of labels takes one row's height");
  assert.ok(placed.every((p) => !p.rotated && p.lw > 0));
  assert.ok(
    placed.every((p) => p.y < 300 - p.r),
    "pins sit on the skyline",
  );
  assert.match(placed[0].stem, /^M[\d.]+,[\d.]+V50L/);

  const crowd = datedSources(
    Array.from({ length: 36 }, (_, i) => source(`c${i}`, isoOf(dayOf("2026-01-01") + i), 5)),
  );
  const rotated = layoutPins(
    pinSet(crowd, { start: dayOf("2026-01-01"), end: dayOf("2026-02-06") }, 2000),
    frame,
    (d) => ((d - dayOf("2026-01-01")) / 36) * 800,
    measure,
  );
  const placedCrowd = rotated.place(() => 300);
  assert.equal(placedCrowd.length, 36);
  assert.ok(placedCrowd.every((p) => p.rotated && p.lw === 0));
  assert.ok(rotated.labelBase > frame.labelTop && rotated.labelBase <= frame.labelTop + 140);
  const longest = Math.max(...placedCrowd.map((p) => measure(p.main, "main")));
  assert.ok(
    rotated.labelBase - frame.labelTop < (longest + 60) * Math.SQRT1_2 + 24,
    "no taller than the labels need",
  );

  const bare = layoutPins(few, { ...frame, bare: true }, xOf, measure);
  assert.equal(bare.labelBase, frame.labelTop);
  assert.ok(
    bare.place(() => 300).every((p) => !p.main && !p.stem),
    "phones list them instead",
  );
});

test("glyphs differ by kind", () => {
  const shapes = ["meeting", "doc", "deck", "other"].map((k) => glyph(k, 100));
  assert.equal(new Set(shapes).size, 4);
  assert.match(glyph("doc", 100), /^M-5,-5H5V5H-5Z$/);
});

test("source kinds come from the authored kind, else the folders the source sits in", () => {
  assert.equal(sourceKind("raw-transcript"), "meeting");
  assert.equal(sourceKind("structured-doc"), "doc");
  assert.equal(sourceKind("Slide deck"), "deck");
  assert.equal(sourceKind(null, "sources/meetings/2026-11-04-demo.md"), "meeting");
  assert.equal(sourceKind("reference", "sources/references/rfc.md"), "other");
  assert.equal(kindName("raw-transcript"), "Meeting");
  assert.equal(kindName("structured-doc"), "Document");
  assert.equal(kindName("reference", "sources/references/rfc.md"), "Reference");
  assert.equal(kindName(null), "Source");
});

test("periods for chips are the finest that are wide enough", () => {
  const win = { start: dayOf("2026-10-19"), end: dayOf("2026-12-07") };
  const weeks = periods(win, 1100);
  assert.equal(weeks[0].gran, "week");
  assert.equal(isoOf(weeks[0].start), "2026-10-19");
  assert.equal(weeks.length, 7);
  assert.equal(periods(win, 300)[0].gran, "month");
  assert.equal(
    periods({ start: dayOf("2026-01-01"), end: dayOf("2028-01-01") }, 400)[0].gran,
    "quarter",
  );
  assert.equal(shortName("week", dayOf("2026-10-19")), "Wk Oct 19");
  assert.equal(shortName("month", dayOf("2026-10-01")), "Oct 2026");
});

test("added sums what every band gained over days, clipped to the span", () => {
  const span = { start: 0, end: 10 };
  const band = (daily) => {
    let sum = 0;
    return { cum: Float64Array.from(daily, (v) => (sum += v)) };
  };
  const bands = [band([1, 0, 2, 0, 0, 3, 0, 0, 0, 1]), band([0, 1, 0, 0, 0, 0, 0, 0, 0, 0])];
  assert.equal(added(bands, span, 0, 10), 8);
  assert.equal(added(bands, span, 2, 6), 5);
  assert.equal(added(bands, span, -5, 1), 1);
  assert.equal(added(bands, span, 9, 20), 1);
});

test("a band label sits where the band clears it, and nowhere when it is too thin", () => {
  // A band 4 px thick on the left that opens to 40 px past x = 200.
  const top = (x) => (x < 200 ? 100 : 80),
    bottom = (x) => (x < 200 ? 104 : 120);
  const spot = labelSpot(top, bottom, 60, 0, 400, 16);
  assert.ok(spot.x - 30 >= 200, `label starts inside the thick part, at ${spot.x}`);
  assert.equal(spot.y, 100);
  assert.equal(labelSpot(top, bottom, 60, 0, 190, 16), null);
  assert.equal(
    labelSpot(
      () => 0,
      () => 10,
      500,
      0,
      400,
      5,
    ),
    null,
    "wider than the frame",
  );
});

test("risks and decisions sit on their source's date in their top-level areas' bands", () => {
  const areas = [
    area("areas/a", 5, []),
    area("areas/a/child", 2, [], { parentId: "areas/a", depth: 1 }),
    area("areas/b", 5, []),
  ];
  const bandOf = new Map([
    ["areas/a", "areas/a"],
    ["areas/b", "areas/b"],
  ]);
  const sources = [{ ...source("sources/m.md", "2026-11-04", 3), day: dayOf("2026-11-04") }];
  const dot = (path, kind, extra) => ({
    path,
    title: path,
    kind,
    confidence: null,
    createdAt: "2026-12-01T10:00:00Z",
    sensitivity: null,
    sourceId: null,
    conceptIds: [],
    tags: [],
    products: [],
    areaIds: [],
    homeId: null,
    ...extra,
  });
  const events = claimEvents(
    [
      dot("d1", "decision", {
        sourceId: "sources/m.md",
        areaIds: ["areas/a/child", "areas/b"],
        homeId: "areas/b",
      }),
      dot("r1", "risk", { areaIds: ["areas/a/child"], homeId: "areas/a/child" }),
      dot("f1", "fact", { sourceId: "sources/m.md", areaIds: ["areas/a"], homeId: "areas/a" }),
      dot("u1", "risk", {}),
    ],
    sources,
    areas,
    bandOf,
  );
  assert.deepEqual(
    events.map((e) => [e.path, e.kind, isoOf(e.day), e.bands]),
    [
      ["d1", "decision", "2026-11-04", ["areas/b", "areas/a"]],
      ["r1", "risk", "2026-12-01", ["areas/a"]],
    ],
  );
});

test("line paths pass through their first and last points", () => {
  const d = linePath([0, 10, 20], [5, 5, 9]);
  assert.match(d, /^M0,5C/);
  assert.match(d, /,20,9$/);
  assert.equal(linePath([], []), "");
  const at = curveAt([0, 10, 20, 30], [0, 10, 10, 0]);
  assert.equal(at(10), 10);
  assert.equal(at(25) > 0 && at(25) < 10, true);
});

test("ticks are days, Mondays, months or quarters by zoom", () => {
  const week = ticks({ start: dayOf("2026-11-02"), end: dayOf("2026-11-09") }, 800);
  assert.equal(week.length, 7);
  assert.equal(week[0].label, "Mon, Nov 2");
  const month = ticks({ start: dayOf("2026-11-01"), end: dayOf("2026-12-01") }, 800);
  assert.deepEqual(
    month.map((t) => isoOf(t.day)),
    ["2026-11-02", "2026-11-09", "2026-11-16", "2026-11-23", "2026-11-30"],
  );
  const half = ticks({ start: dayOf("2026-01-01"), end: dayOf("2026-07-01") }, 800);
  assert.deepEqual(
    half.map((t) => t.label),
    ["Jan 2026", "Feb", "Mar", "Apr", "May", "Jun"],
  );
  const years = ticks({ start: dayOf("2026-01-01"), end: dayOf("2028-01-01") }, 500);
  assert.equal(years[0].label, "Q1 2026");
  assert.ok(years.length <= 8);
});

test("narrow axes shorten day labels and skip ticks so labels never touch", () => {
  const week = ticks({ start: dayOf("2026-11-30"), end: dayOf("2026-12-07") }, 280);
  assert.equal(week[0].label, "Nov 30");
  assert.ok(week.length < 7);
  const months = ticks({ start: dayOf("2026-10-19"), end: dayOf("2026-12-07") }, 290);
  const gap = (months[1].day - months[0].day) * (290 / 49);
  assert.ok(gap >= 48, `gap ${gap}`);
});

test("time-axis zoom keeps the day under the pointer fixed and panning clamps to the span", () => {
  const span = { start: dayOf("2026-10-01"), end: dayOf("2026-12-01") };
  const ratio = 0.25;
  const pivot = span.start + ratio * (span.end - span.start);
  const zoomed = zoomWindowAt(span, span, ratio, 2);
  assert.ok(Math.abs(zoomed.start + ratio * (zoomed.end - zoomed.start) - pivot) < 1e-9);
  assert.ok(Math.abs(zoomed.end - zoomed.start - (span.end - span.start) / 2) < 1e-9);

  // Mid-animation interpolation keeps the pivot fixed too.
  const mid = lerpWindow(span, zoomed, 0.5);
  assert.ok(Math.abs(mid.start + ratio * (mid.end - mid.start) - pivot) < 1e-9);

  // Dragging right (positive dx) pulls earlier days into view; dragging left moves later.
  const centered = { start: dayOf("2026-10-20"), end: dayOf("2026-11-10") };
  const earlier = panWindowBy(centered, span, 100, 700);
  const later = panWindowBy(centered, span, -100, 700);
  assert.ok(earlier.start < centered.start);
  assert.ok(later.start > centered.start);
  assert.ok(Math.abs(earlier.end - earlier.start - (centered.end - centered.start)) < 1e-9);

  // Clamping never leaves the span or collapses below MIN_WINDOW_DAYS.
  assert.deepEqual(clampWindow({ start: span.start - 20, end: span.start - 10 }, span), {
    start: span.start,
    end: span.start + 10,
  });
  const tiny = zoomWindowAt(centered, span, 0.5, 1000);
  assert.equal(tiny.end - tiny.start, 2);
  assert.equal(binStart(dayOf("2026-11-04") + 0.6, "week"), dayOf("2026-11-02"));
});

test("spanLabel formats exact periods and date spans for the zoom control", () => {
  assert.equal(
    spanLabel({ start: dayOf("2026-10-22"), end: dayOf("2026-12-05") }),
    "Oct 22 – Dec 4",
  );
  assert.equal(spanLabel({ start: dayOf("2026-11-16"), end: dayOf("2026-11-23") }), "Wk Nov 16");
  assert.equal(spanLabel({ start: dayOf("2026-11-01"), end: dayOf("2026-12-01") }), "Nov 2026");
  assert.equal(spanLabel({ start: dayOf("2026-10-01"), end: dayOf("2027-01-01") }), "Q4 2026");
  assert.equal(
    spanLabel({ start: dayOf("2025-12-20"), end: dayOf("2026-01-11") }),
    "Dec 20, 2025 – Jan 10, 2026",
  );
});
