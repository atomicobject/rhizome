import assert from "node:assert/strict";
import test from "node:test";
import {
  chainClaims,
  comparisonRows,
  laterThan,
  monthOf,
  pairFor,
  pairParams,
  passageName,
  readDecisionChain,
  replacements,
  replacementsOf,
  sharedEvidence,
  shortDate,
  supersedesEdges,
  unreadEnds,
} from "../../templates/starters/kb/module/views/knowledge/lib/replacements.ts";
import {
  logEntryKey,
  loggedReplacement,
  nameMatches,
  nameSearchParams,
  parseLog,
} from "../../templates/starters/kb/module/views/knowledge/lib/decisions.ts";
import {
  showsChip,
  termStart,
  termStep,
} from "../../templates/starters/kb/module/views/knowledge/lib/term-field.ts";
import {
  chosenTopic,
  directory,
  filterDirectory,
  placeOf,
  topicAlias,
  topicQuestions,
  topicTitle,
} from "../../templates/starters/kb/module/views/knowledge/lib/directory.ts";

const claim = (path, validFrom) => ({ path, validFrom, title: path });

test("replacements read supersedes edges newest first, once each", () => {
  const a = claim("a.md", "2026-10-15"),
    b = claim("b.md", "2026-11-13"),
    c = claim("c.md", "2026-12-01"),
    d = claim("d.md", "2026-09-01");
  const edges = [
    { from: "b.md", to: "a.md", rel: "supersedes" },
    { from: "b.md", to: "a.md", rel: "supersedes" },
    { from: "c.md", to: "d.md", rel: "supersedes" },
    { from: "c.md", to: "b.md", rel: "relates-to" },
    { from: "x.md", to: "a.md", rel: "supersedes" },
  ];
  const all = replacements([a, b, c, d], edges);
  assert.deepEqual(
    all.map((r) => [r.current.path, r.replaced.path]),
    [
      ["c.md", "d.md"],
      ["b.md", "a.md"],
    ],
  );
  assert.equal(replacementsOf("a.md", all).length, 1);
  // A filtered list explains the pair it holds; `compare` names one outright.
  assert.equal(pairFor(all, [a, b]).current.path, "b.md");
  assert.equal(pairFor(all, [a, c]), undefined);
  assert.equal(pairFor(all, [], "d.md").current.path, "c.md");
  assert.equal(pairFor(all, [a, b], "missing.md"), undefined);
});

test("shared evidence compares origins and recorded hashes without verifying them", () => {
  const source = { path: "sources/research.md" };
  const loc = "Research > 4. Agreed > 4.1 Steps 1 and 2 UI";
  const same = sharedEvidence(
    { origin: { source, locator: loc }, hash: "sha256:1" },
    { origin: { source, locator: loc }, hash: "sha256:1" },
  );
  assert.deepEqual(same, { sameSource: true, samePassage: true, hash: "same" });
  const other = sharedEvidence(
    { origin: { source, locator: loc }, hash: "sha256:1" },
    { origin: { source: { path: "sources/other.md" }, locator: loc } },
  );
  assert.deepEqual(other, { sameSource: false, samePassage: false, hash: "missing" });
  assert.equal(passageName(loc), "4.1 Steps 1 and 2 UI");
  assert.equal(passageName(undefined), undefined);
  assert.equal(monthOf("2026-11-13"), "November");
  assert.equal(shortDate("2026-10-15"), "Oct 15");
  assert.equal(shortDate("someday"), undefined);
});

test("the directory files concepts under top-level areas, largest first, unfiled last", () => {
  const areas = [
    { path: "areas/shopper.md", title: "Shopper experience", parent: null, concepts: [] },
    {
      path: "areas/checkout.md",
      title: "Checkout steps",
      parent: "areas/shopper.md",
      concepts: ["c/s1.md", "c/s2.md"],
    },
    {
      path: "areas/import.md",
      title: "Catalog import",
      parent: null,
      concepts: ["c/import.md", "c/gone.md"],
    },
    { path: "areas/empty.md", title: "Empty", parent: null, concepts: [] },
  ];
  const concepts = [
    { path: "c/s1.md", title: "s1", name: "Step 1", headline: "Cart review" },
    {
      path: "c/s2.md",
      title: "s2",
      name: "Step 2",
      headline: "Shipping to saved addresses",
      aliases: ["Shipping"],
    },
    { path: "c/import.md", title: "import", name: "Import" },
    { path: "c/loose.md", title: "loose", name: "Loose" },
  ];
  const members = { "c/s1.md": 33, "c/s2.md": 20, "c/import.md": 4, "c/loose.md": 9 };
  const groups = directory(areas, concepts, (p) => members[p] ?? 0);
  assert.deepEqual(
    groups.map((g) => [g.title, g.members, g.sections.map((s) => s.title)]),
    [
      ["Shopper experience", 53, ["Checkout steps"]],
      ["Catalog import", 4, ["Catalog import"]],
      ["Other topics", 9, ["In no area"]],
    ],
  );
  // A concept an area lists but the KB does not hold is dropped.
  assert.deepEqual(groups[1].concepts, ["c/import.md"]);
  const byPath = new Map(concepts.map((c) => [c.path, c]));
  const found = filterDirectory(groups, byPath, "shipping");
  assert.deepEqual(
    found.map((g) => g.concepts),
    [["c/s2.md"]],
  );
  assert.equal(placeOf(groups, "c/s2.md").section.title, "Checkout steps");
  assert.equal(topicTitle(byPath.get("c/s2.md")), "Shipping to saved addresses");
  assert.equal(topicAlias(byPath.get("c/s2.md")), "Step 2");
  assert.equal(topicAlias(byPath.get("c/import.md")), undefined);
  // With no areas at all, every concept is one plain group.
  assert.deepEqual(
    directory([], concepts, () => 0).map((g) => g.title),
    ["Topics"],
  );
});

// A three-record chain: December 2025 was replaced in January, January in August.
const dec = claim("a/order.md", "2025-12-01"),
  jan = claim("a/s3-first.md", "2026-01-26"),
  aug = claim("a/s3-dropped.md", "2026-08-27");
const chain = replacements(
  [dec, jan, aug],
  [
    { from: "a/s3-first.md", to: "a/order.md", rel: "supersedes" },
    { from: "a/s3-dropped.md", to: "a/s3-first.md", rel: "supersedes" },
  ],
);

test("a comparison link names both records, and a chain is followed past the pair", () => {
  // From the oldest record, the pair is its own replacement, not the newest edge touching January.
  const fromDec = pairFor(chain, [], dec.path);
  assert.deepEqual([fromDec.replaced.path, fromDec.current.path], [dec.path, jan.path]);
  assert.deepEqual(pairParams(fromDec), { compare: dec.path, with: jan.path });
  // Both records named: exactly that pair, in either order.
  const named = pairFor(chain, [], jan.path, aug.path);
  assert.deepEqual([named.replaced.path, named.current.path], [jan.path, aug.path]);
  assert.equal(pairFor(chain, [], aug.path, jan.path), named);
  // A pair with no edge between its records is no comparison.
  assert.equal(pairFor(chain, [], dec.path, aug.path), undefined);
  // January replaced December but is not current: August replaced it later.
  assert.deepEqual(
    laterThan(jan.path, chain).map((r) => r.current.path),
    [aug.path],
  );
  assert.deepEqual(
    laterThan(dec.path, chain).map((r) => r.current.path),
    [jan.path, aug.path],
  );
  assert.deepEqual(laterThan(aug.path, chain), []);
  // A loop ends the walk instead of spinning.
  const loop = replacements(
    [dec, jan],
    [
      { from: jan.path, to: dec.path, rel: "supersedes" },
      { from: dec.path, to: jan.path, rel: "supersedes" },
    ],
  );
  assert.ok(laterThan(dec.path, loop).length <= 2);
});

test("supersedes edges come from declared links and frontmatter, inverses turned around", () => {
  const edges = supersedesEdges([
    { path: "a/order.md", kbId: "a-1" },
    { path: "a/s3-first.md", connectionsSection: { supersedes: [{ path: "a/order.md" }] } },
    { path: "a/s3-dropped.md", frontmatterSupersedes: ["[[s3-first]]"] },
    {
      path: "a/x.md",
      frontmatterSupersededBy: ["a-1"],
      connectionsSection: { supersedes: [{ path: "gone.md" }] },
    },
  ]);
  assert.deepEqual(edges.map((e) => `${e.from}>${e.to}`).sort(), [
    "a/order.md>a/x.md",
    "a/s3-dropped.md>a/s3-first.md",
    "a/s3-first.md>a/order.md",
  ]);
});

test("a pinned comparison never overrides the list's other filters", () => {
  const pair = chain.find((r) => r.current.path === aug.path);
  const claims = [dec, jan, aug, claim("a/other.md", "2026-02-01")];
  // Alone, the comparison lists its two records.
  let out = comparisonRows(claims, () => true, false, pair);
  assert.deepEqual(
    out.rows.map((a) => a.path),
    [jan.path, aug.path],
  );
  assert.equal(out.hidden, false);
  // A search that matches nothing shows nothing, and the comparison cannot lead.
  out = comparisonRows(claims, () => false, true, pair);
  assert.deepEqual(out.rows, []);
  assert.equal(out.hidden, true);
  // A filter that keeps one record keeps only that one.
  out = comparisonRows(claims, (a) => a.path !== aug.path, true, pair);
  assert.deepEqual(
    out.rows.map((a) => a.path),
    [dec.path, jan.path, "a/other.md"],
  );
  assert.equal(out.hidden, true);
  // A topic that holds both: its own rows, no extra.
  out = comparisonRows(claims, (a) => a.path !== dec.path, true, pair);
  assert.equal(out.rows.length, 3);
  assert.equal(out.hidden, false);
  // No comparison: the list is whatever matches.
  assert.equal(comparisonRows(claims, () => true, false).rows.length, 4);
});

test("two citations of one file share a passage only when their ranges match", () => {
  const source = { path: "sources/research.md" };
  const a = { source, locator: "Research > 4.1 Steps" },
    b = { source, locator: "Research > 4.3 Timeline" };
  // Same file, two separate line ranges.
  const apart = sharedEvidence(
    { origin: a, lines: { start: 120, end: 150 } },
    { origin: b, lines: { start: 200, end: 230 } },
  );
  assert.equal(apart.sameSource, true);
  assert.equal(apart.samePassage, false);
  // Equal locators with different resolved ranges are still two passages.
  assert.equal(
    sharedEvidence(
      { origin: a, lines: { start: 120, end: 150 } },
      { origin: a, lines: { start: 120, end: 135 } },
    ).samePassage,
    false,
  );
  assert.equal(
    sharedEvidence(
      { origin: a, lines: { start: 120, end: 150 } },
      { origin: b, lines: { start: 120, end: 150 } },
    ).samePassage,
    true,
  );
  // Unresolved ranges fall back to the recorded locators.
  assert.equal(sharedEvidence({ origin: a }, { origin: b }).samePassage, false);
  assert.equal(sharedEvidence({ origin: a }, { origin: a }).samePassage, true);
});

test("the log entry that names both records is found, with the clause that rejected the earlier", () => {
  const log = `---
headline: Decision log
---

> ## 2026-01-15 — Example in the format note

## 2026-11-20 — Step 3 dropped; Steps 1 and 2 restored

On 2026-08-27 the team dropped Step 3.
**Why:** the address form made it redundant ([[a-step-3-dropped-steps-1-2-restored]])
**Rejected:** Step 3 first (2026-01-26, [[a-step-3-first-jan-2026]])
**Revisit if:** not stated

## 2026-11-20 — Checkout tabs per layout review v2

Shipping to saved addresses only replaced the 2026-10-15 plan.
**Why:** formalizes tabs ([[a-tabs]]) ([[a-shipping-saved-only]])
**Rejected:** a summary page; Shipping to every address on file ([[a-shipping-every-address-oct-2026]])
**Revisit if:** usability tests disagree

## 2026-11-13 — Mentions only one ([[a-shipping-saved-only]])
`;
  const entries = parseLog(log);
  const paths = {
    "a-shipping-saved-only": "assertions/a-shipping-saved-only.md",
    "a-shipping-every-address-oct-2026": "assertions/a-shipping-every-address-oct-2026.md",
    "a-step-3-first-jan-2026": "assertions/a-step-3-first-jan-2026.md",
    "a-step-3-dropped-steps-1-2-restored": "assertions/a-step-3-dropped-steps-1-2-restored.md",
  };
  const resolve = (t) => paths[t];
  const found = loggedReplacement(
    entries,
    resolve,
    paths["a-shipping-saved-only"],
    paths["a-shipping-every-address-oct-2026"],
  );
  assert.equal(found.entry.title, "Checkout tabs per layout review v2");
  assert.equal(found.rejected, "Shipping to every address on file");
  assert.equal(logEntryKey(found.entry), "2026-11-20 — Checkout tabs per layout review v2");
  const steps = loggedReplacement(
    entries,
    resolve,
    paths["a-step-3-dropped-steps-1-2-restored"],
    paths["a-step-3-first-jan-2026"],
  );
  assert.equal(steps.rejected, "Step 3 first (2026-01-26)");
  // An entry that names only one record is not evidence for the pair.
  assert.equal(
    loggedReplacement(entries, resolve, paths["a-shipping-saved-only"], "assertions/none.md"),
    undefined,
  );
});

test("topic questions list recorded questions before comparisons and keep the product", () => {
  const members = [
    { path: "a/q1.md", kind: "question", title: "q1", headline: "Which addresses appear?" },
    { path: "a/new.md", kind: "decision", title: "new", headline: "Saved only" },
    { path: "a/old.md", kind: "decision", title: "old" },
    { path: "a/q2.md", kind: "question", title: "q2" },
  ];
  const pairs = [
    {
      current: { path: "a/new.md", title: "new", headline: "Saved only" },
      replaced: { path: "a/old.md" },
    },
    { current: { path: "a/far.md", title: "far" }, replaced: { path: "a/q2.md" } },
  ];
  const { rows, questions } = topicQuestions("c/s2.md", members, pairs, "storefront");
  assert.equal(questions, 2);
  assert.deepEqual(
    rows.map((r) => [r.kind, r.title]),
    [
      ["question", "Which addresses appear?"],
      ["question", "q2"],
      ["replacement", "Saved only"],
    ],
  );
  assert.deepEqual(rows[2].params, {
    concept: "c/s2.md",
    compare: "a/old.md",
    with: "a/new.md",
    mode: "compare",
    product: "storefront",
  });
  // A pair half outside the topic opens without the topic filter, so the comparison can lead.
  const outside = topicQuestions("c/s2.md", members, pairs, "", 5).rows.at(-1);
  assert.equal(outside.params.concept, undefined);
  assert.equal(outside.params.product, undefined);
});

test("Home's search term commits only on Enter or blur, and the header opens a chip to edit", () => {
  const run = (state, events) => {
    const commits = [];
    for (const e of events) {
      const r = termStep(state, e);
      state = r.state;
      if (r.commit !== undefined) commits.push(r.commit);
    }
    return { state, commits };
  };
  // Typing "sh", pausing, then "ipping" never commits and never shows the chip mid-word.
  let { state, commits } = run(termStart(""), [
    { type: "open" },
    { type: "input", text: "sh" },
    { type: "input", text: "shipping" },
  ]);
  assert.deepEqual(commits, []);
  assert.equal(showsChip(state), false);
  assert.equal(state.draft, "shipping");
  ({ state, commits } = run(state, [{ type: "enter" }]));
  assert.deepEqual(commits, ["shipping"]);
  assert.equal(showsChip(state), true);
  // A blur after Enter (the input unmounting) writes nothing more.
  assert.equal(termStep(state, { type: "blur" }).commit, undefined);
  // Search the KB in chip mode switches to editing, keeping the term.
  ({ state, commits } = run(state, [
    { type: "open" },
    { type: "input", text: " beta " },
    { type: "blur" },
  ]));
  assert.deepEqual(commits, ["beta"]);
  assert.equal(state.find, "beta");
  // Clearing writes null; Back while closed replaces the term, while editing keeps the draft.
  assert.equal(termStep(state, { type: "clear" }).commit, null);
  assert.deepEqual(termStep(state, { type: "external", find: "ai" }).state, termStart("ai"));
  const editing = termStep(
    { find: "ai", draft: "a", editing: true },
    { type: "external", find: "" },
  );
  assert.equal(editing.state.draft, "a");
});

test("Home counts the decisions the assertion list opens: names and IDs, never claim text", () => {
  const claims = [
    { path: "a.md", title: "a-ai-roadmap", headline: "AI roadmap", kind: "decision", body: "x" },
    {
      path: "b.md",
      title: "b",
      headline: "Beta access",
      kbId: "a-AIx1",
      kind: "decision",
      body: "",
    },
    { path: "c.md", title: "c", headline: "Pricing", kind: "decision", body: "Uses AI ranking" },
    { path: "d.md", title: "d", headline: "AI question", kind: "question", body: "" },
  ];
  const home = claims.filter((a) => a.kind === "decision" && nameMatches(a, " ai "));
  const params = nameSearchParams(" ai ", "");
  assert.deepEqual(params, { find: "ai", match: "name", assertionKind: "decision" });
  // The list under those params runs the same predicate, so its count is Home's.
  const list = claims.filter(
    (a) =>
      a.kind === params.assertionKind && params.match === "name" && nameMatches(a, params.find),
  );
  assert.deepEqual(
    home.map((a) => a.path),
    ["a.md", "b.md"],
  );
  assert.deepEqual(
    list.map((a) => a.path),
    home.map((a) => a.path),
  );
  assert.deepEqual(nameSearchParams("", "c/s2.md"), {
    concept: "c/s2.md",
    assertionKind: "decision",
  });
});

test("the directory never inspects a topic its list leaves out", () => {
  const areas = [
    { path: "areas/ux.md", title: "UX", parent: null, concepts: ["c/s1.md", "c/s2.md", "c/s3.md"] },
  ];
  const concepts = [
    { path: "c/s1.md", title: "Step 1" },
    { path: "c/s2.md", title: "Step 2" },
    { path: "c/s3.md", title: "Step 3" },
    { path: "c/search.md", title: "Storefront search" },
  ];
  const counts = { "c/s1.md": 3, "c/s2.md": 20, "c/s3.md": 5, "c/search.md": 90 };
  const members = (p) => counts[p] ?? 0;
  const groups = directory(areas, concepts, members);
  const byPath = new Map(concepts.map((c) => [c.path, c]));
  const steps = filterDirectory(groups, byPath, "step");
  // No topic chosen: the listed topic with most members, not the KB's largest topic.
  assert.equal(chosenTopic(groups, "", members), "c/search.md");
  assert.equal(chosenTopic(steps, "", members), "c/s2.md");
  assert.equal(chosenTopic(steps, "c/search.md", members), "c/s2.md");
  assert.equal(chosenTopic(steps, "c/s3.md", members), "c/s3.md");
  assert.equal(chosenTopic(filterDirectory(groups, byPath, "zzz"), "c/s2.md", members), undefined);
});

test("a trace counts every claim in the chain it lists, and a scope read follows the chain", () => {
  const a = claim("a.md", "2025-10-01"),
    b = claim("b.md", "2026-01-10"),
    c = claim("c.md", "2026-03-01");
  const all = replacements(
    [a, b, c],
    [
      { from: "b.md", to: "a.md", rel: "supersedes" },
      { from: "c.md", to: "b.md", rel: "supersedes" },
    ],
  );
  const r = all.find((x) => x.replaced.path === "a.md");
  assert.equal(chainClaims(r, laterThan(r.current.path, all)), 3);
  assert.equal(chainClaims(r, []), 2);
  // A read of `a` alone names its replacement through the incoming declaration; the next read
  // fetches `b`, whose own link names `c`.
  const universe = [
    { path: "a.md", kbId: "a-1" },
    { path: "b.md", kbId: "b-1" },
    { path: "c.md", kbId: "c-1" },
  ];
  const first = [{ path: "a.md", replacedBy: [{ ref: { notePath: "b.md" } }] }];
  assert.deepEqual(unreadEnds(first, supersedesEdges(first, universe)), ["b.md"]);
  const second = [...first, { path: "b.md", frontmatterSupersededBy: ["c-1"] }];
  assert.deepEqual(unreadEnds(second, supersedesEdges(second, universe)), ["c.md"]);
});

test("complete batches leave a decision chain incomplete when a replacement is still unread", async () => {
  for (const length of [8, 9]) {
    const chain = Array.from({ length }, (_, i) => ({
      path: `${i}.md`,
      replacedBy: i + 1 < length ? [{ ref: { notePath: `${i + 1}.md` } }] : [],
    }));
    const scope = await readDecisionChain(["0.md"], chain, async (paths) => ({
      nodes: chain.filter((record) => paths.includes(record.path)),
      complete: true,
    }));
    assert.equal(scope.records.length, 8);
    assert.equal(scope.short, length === 9);
  }
});

test("every directory question row keeps the product, questions included", () => {
  const members = [
    { path: "a/q1.md", kind: "question", title: "q1" },
    { path: "a/new.md", kind: "decision", title: "new" },
    { path: "a/old.md", kind: "decision", title: "old" },
  ];
  const pairs = [{ current: { path: "a/new.md", title: "new" }, replaced: { path: "a/old.md" } }];
  const { rows } = topicQuestions("c/s2.md", members, pairs, "storefront");
  assert.equal(rows.length, 2);
  for (const row of rows) assert.equal(row.params.product, "storefront");
  assert.deepEqual(topicQuestions("c/s2.md", members, pairs).rows[0].params, {});
});
