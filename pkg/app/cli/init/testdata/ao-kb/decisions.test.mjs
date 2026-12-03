import assert from "node:assert/strict";
import test from "node:test";
import { REQUESTS } from "../../templates/starters/ao-kb/module/views/knowledge/lib/decision-requests.ts";
import {
  inProduct,
  indexClaims,
  openQuestion,
  parseTensions,
  settledBy,
  settlement,
  toConflict,
  toModelQuestion,
  toScopeCall,
} from "../../templates/starters/ao-kb/module/views/knowledge/lib/decisions.ts";

test("a person's override controls whether a conflict is blocking", () => {
  const conflict = (impact, override) => toConflict({
    title: "cf-001 Synthetic conflict",
    ref: {},
    assertions: [],
    fields: [
      { label: "Impact", value: impact },
      { label: "Impact override", value: override },
    ],
  });
  assert.equal(conflict("sideline", "blocking").blocking, true);
  assert.equal(conflict("sideline", " Blocking ").blocking, true);
  assert.equal(conflict("blocking", "sideline").blocking, false);
  assert.equal(conflict("blocking", "—").blocking, true);
  assert.equal(conflict("blocking", " ").blocking, true);
  assert.equal(conflict("blocking", "unknown").blocking, true);
});

test("a conflict keeps resolved claim paths when two files share a stem", () => {
  const paths = ["assertions/selected.md", "assertions/alpha/selected.md"];
  const claims = paths.map((path, i) => ({ path, aoId: `a-selected-${i}` }));
  const claimOf = indexClaims(claims);
  const conflict = toConflict({
    title: "cf-002 Synthetic conflict",
    ref: {},
    assertions: paths.map((path) => ({ path })),
    fields: [{ label: "Assertions", value: "[[a-selected-0]] ↔ [[assertions/alpha/selected]]" }],
  }, claimOf);
  assert.deepEqual(conflict.pair, paths);
  assert.deepEqual(conflict.claims, paths);
  assert.equal(claimOf("selected"), undefined);
  assert.equal(claimOf(conflict.pair[0]), claims[0]);
  assert.equal(claimOf(conflict.pair[1]), claims[1]);
});

test("recording a product scope call names its authored file and decision log", () => {
  const notePath = "products/alpha/artifacts/_assets/_model/scope-questions.yaml";
  const call = toScopeCall({
    title: "Synthetic scope call",
    content: JSON.stringify({ id: "SC-test", options: [{ id: "keep", t: "Keep it" }] }),
    ref: { notePath },
  });
  const request = REQUESTS.scopeRecord(call, "");
  assert.match(request, /scope call SC-test, product alpha/);
  assert.match(request, /Update products\/alpha\/artifacts\/_assets\/_model\/scope-questions\.yaml/);
  assert.match(request, /Append nothing to products\/alpha\/decisions\.md until I confirm/);
});

test("the final Open Tensions section retains all its bullets", () => {
  const last = "## Open Tensions\n- Booking: Check scope ([[synthetic-referral]])\n- Delivery: Confirm timing";
  const expected = [
    { key: "t1", title: "Booking", text: "Check scope", slugs: ["synthetic-referral"], conflicts: [] },
    { key: "t2", title: "Delivery", text: "Confirm timing", slugs: [], conflicts: [] },
  ];
  assert.deepEqual(parseTensions(last), expected);
  assert.deepEqual(parseTensions(last + "\n\n## Next\n- Ignore this"), expected);
});

test("human-readable model titles do not replace authored question keys", () => {
  const question = toModelQuestion({
    title: "A readable question",
    content: JSON.stringify({ q: "synthetic-question" }),
    ref: {},
  });
  const call = toScopeCall({
    title: "A readable call",
    content: JSON.stringify({ id: "SC-synthetic", q: "Should we add it?" }),
    ref: {},
  });
  assert.equal(question.slug, "synthetic-question");
  assert.equal(call.id, "SC-synthetic");
  assert.equal(call.q, "Should we add it?");
});

// A claim as the Decisions and System queries read it: typed Connections bullets as the workspace
// lists them, by authored key, and map-shaped frontmatter connections as raw AO ids or slugs.
const claim = (slug, aoId, bullets = {}, frontmatter = {}) => ({
  path: `assertions/${slug}.md`,
  aoId,
  connectionsSection: Object.keys(bullets).length
    ? { workspace: { fields: Object.entries(bullets).map(([name, values]) => ({ name, values })) } }
    : null,
  ...frontmatter,
});
const none = { resolved: false, superseded: false, resolvedBy: [], supersededBy: [] };

test("a question is settled by every authored form of resolves and supersedes", () => {
  const settled = settledBy([
    // The booking fixture's shapes: the newer question supersedes the old one in its own
    // bullets, and a decision resolves a question in its bullets.
    claim("eligibility-question-old", "a-0c"),
    claim("eligibility-question-specific", "a-0d", {
      supersedes: ["[[eligibility-question-old]]"],
    }),
    claim("same-day-video-question", "a-07"),
    claim("video-visits-approved", "a-08", { resolves: ["[[same-day-video-question]]"] }),
    // Declared inverses on the question itself.
    claim("inverse-question", "a-10", {
      "resolved-by": ["[[inverse-answer]]"],
      "superseded-by": ["[[inverse-newer]]"],
    }),
    claim("inverse-answer", "a-11"),
    claim("inverse-newer", "a-12"),
    claim("addressed-question", "a-13", { "addressed-by": ["[[inverse-answer]]"] }),
    // Frontmatter connections by AO id and by slug, in both directions; a body duplicate and the
    // question's own inverse count once.
    claim("frontmatter-question", "a-20", {}, { frontmatterResolvedBy: ["a-21"] }),
    claim(
      "frontmatter-answer",
      "a-21",
      { resolves: ["[[frontmatter-question]]"] },
      { frontmatterResolves: ["frontmatter-question"] },
    ),
    claim("frontmatter-old", "a-22"),
    claim("addressed-in-frontmatter", "a-24", {}, {
      frontmatter: { connections: { "addressed-by": ["a-21"] } },
    }),
    claim("frontmatter-newer", "a-23", {}, { frontmatterSupersedes: ["a-22"] }),
    // Self-edges and dangling targets settle nothing.
    claim(
      "self",
      "a-30",
      { resolves: ["[[self]]"], supersedes: ["[[missing-claim]]"] },
      { frontmatterResolves: ["a-404"] },
    ),
  ]);
  const of = (slug) => settlement(settled, `assertions/${slug}.md`);
  assert.deepEqual(of("eligibility-question-old"), {
    ...none,
    superseded: true,
    supersededBy: ["eligibility-question-specific"],
  });
  assert.deepEqual(of("same-day-video-question"), {
    ...none,
    resolved: true,
    resolvedBy: ["video-visits-approved"],
  });
  assert.deepEqual(of("inverse-question"), {
    resolved: true,
    superseded: true,
    resolvedBy: ["inverse-answer"],
    supersededBy: ["inverse-newer"],
  });
  assert.deepEqual(of("addressed-question").resolvedBy, ["inverse-answer"]);
  assert.deepEqual(of("frontmatter-question").resolvedBy, ["frontmatter-answer"]);
  assert.deepEqual(of("addressed-in-frontmatter").resolvedBy, ["frontmatter-answer"]);
  assert.deepEqual(of("frontmatter-old").supersededBy, ["frontmatter-newer"]);
  // A declaring claim is never settled by its own declaration.
  for (const slug of [
    "eligibility-question-specific",
    "video-visits-approved",
    "inverse-answer",
    "inverse-newer",
    "frontmatter-answer",
    "frontmatter-newer",
    "self",
  ])
    assert.deepEqual(of(slug), none, slug);
});

test("an open question is one nothing answers, replaces, or withdraws", () => {
  const question = (extra) => ({ kind: "question", resolved: false, superseded: false, ...extra });
  assert.ok(openQuestion(question({})));
  assert.ok(openQuestion(question({ status: "active" })));
  assert.ok(!openQuestion(question({ resolved: true })));
  assert.ok(!openQuestion(question({ superseded: true })));
  assert.ok(!openQuestion(question({ status: "retracted" })));
  assert.ok(!openQuestion(question({ status: "superseded" })));
  assert.ok(!openQuestion({ kind: "decision", resolved: false, superseded: false }));
});

test("only a known single-product context includes untagged rows", () => {
  assert.equal(inProduct([], "alpha"), false);
  assert.equal(inProduct([], "alpha", true), true);
  assert.equal(inProduct(undefined, "alpha", true), false);
  assert.equal(inProduct(["beta"], "alpha", true), false);
});
