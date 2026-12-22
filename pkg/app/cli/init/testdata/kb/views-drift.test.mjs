import assert from "node:assert/strict";
import test from "node:test";
import { observations } from "../../templates/starters/kb/module/views/knowledge/lib/knowledge.ts";
import {
  DRIFT_SECTIONS,
  DRIFT_QUERY,
  sectionRefs,
  driftKnowledge,
} from "../../templates/starters/kb/module/views/knowledge/lib/drift.ts";
import {
  openQuestion,
  questionRows,
} from "../../templates/starters/kb/module/views/knowledge/lib/decisions.ts";
import { plainNote } from "../../templates/starters/kb/module/views/knowledge/lib/labels.ts";

const ref = (notePath, typeName) => ({ notePath, kind: "NOTE", typeName });
const cited = [{ recordedLink: "[[s]]", sources: [{ path: "sources/s.md" }] }];
const bullets = (fields) => ({ workspace: { fields } });

// The whole-KB evidence read: every claim and source with its body, concepts and registry.
const claims = [
  {
    path: "assertions/current.md",
    kbId: "a-1",
    updatedAt: "2026-12-10",
    sourcesSection: { citations: cited },
    connectionsSection: bullets([
      { name: "supersedes", values: ["a-2"] },
      { name: "supports", values: ["rule-42", "a-missing"] },
    ]),
  },
  {
    path: "assertions/replaced.md",
    kbId: "a-2",
    updatedAt: "2026-01-01",
    sourcesSection: { citations: cited },
  },
  {
    path: "assertions/expired.md",
    kbId: "a-3",
    validUntil: "2026-01-01",
    sourcesSection: { citations: cited },
  },
  {
    path: "assertions/archived.md",
    kbId: "a-4",
    status: "archived",
    sourcesSection: { citations: cited },
  },
  {
    path: "assertions/unsourced.md",
    kbId: "a-5",
    provenanceSource: "s-1",
    sourcesSection: { citations: [] },
  },
  {
    path: "assertions/lost-source.md",
    kbId: "a-6",
    sourcesSection: { citations: [{ recordedLink: "[[gone]]", sources: [] }] },
    frontmatterResolves: ["a-nowhere"],
  },
  { path: "assertions/undated.md", kbId: "a-7", sourcesSection: { citations: cited } },
].map((claim) => ({
  title: claim.path,
  headline: `Headline of ${claim.kbId}`,
  ref: ref(claim.path, "Assertion"),
  content: `---\nid: ${claim.kbId}\n---\nA long claim body.\n`,
  kind: "constraint",
  concepts: [{ path: "concepts/c.md" }],
  ...claim,
}));
const artifact = (path, extra) => ({
  path,
  kbId: path,
  title: path,
  name: path,
  ref: ref(path, "Artifact"),
  supportedBy: [],
  additionalAssertionReferences: [],
  conceptReferences: [{ path: "concepts/c.md" }],
  sourceReferences: [],
  artifactReferences: [],
  ...extra,
});
const whole = {
  assertion: claims,
  source: [
    {
      path: "sources/s.md",
      kbId: "s-1",
      title: "s",
      ref: ref("sources/s.md", "Source"),
      content: "A long source body.",
      extractedAssertionIds: ["a-1"],
    },
  ],
  concept: [
    { path: "concepts/c.md", kbId: "c-1", title: "c", ref: ref("concepts/c.md", "Concept") },
  ],
  artifact: [
    artifact("artifacts/stale.md", {
      graphSyncedAt: "2026-06-01",
      supportedBy: [{ path: "assertions/current.md" }],
    }),
    artifact("artifacts/never-synced.md", {
      additionalAssertionReferences: [{ path: "assertions/replaced.md" }],
    }),
    artifact("artifacts/cites-undated.md", {
      graphSyncedAt: "2026-06-01",
      supportedBy: [{ path: "assertions/undated.md" }],
    }),
    artifact("artifacts/in-step.md", {
      graphSyncedAt: "2026-06-01",
      supportedBy: [{ path: "assertions/replaced.md" }],
    }),
  ],
  conflictRegistry: [],
};

// What DRIFT_QUERY returns for the same KB, and what DRIFT_SECTIONS returns for its refs.
const read = {
  assertion: claims.map(({ content, kind, concepts, connectionsSection, sourcesSection, ...claim }) => ({
    ...claim,
    sources: sourcesSection ? { notePath: claim.path } : null,
    connections: connectionsSection ? { notePath: claim.path } : null,
  })),
  source: whole.source.map(({ path, kbId }) => ({ path, kbId })),
  concept: whole.concept.map(({ path, kbId }) => ({ path, kbId })),
  artifact: whole.artifact,
};
const sections = claims
  .filter((claim) => claim.connectionsSection || claim.sourcesSection)
  .map(({ path, connectionsSection, sourcesSection }) => ({ path, connectionsSection, sourcesSection }));

const DRIFT_GROUPS = [
  "Knowledge updated since sync",
  "Sync date unknown",
  "Dangling declared references",
  "Missing Sources links",
  "Superseded, expired, or archived",
];
const shown = (groups) =>
  Object.fromEntries(
    DRIFT_GROUPS.map((group) => [
      group,
      groups[group].map((o) => ({
        record: o.record.path,
        related: (o.related ?? []).map((r) => r.path),
        reason: o.reason,
        basis: o.basis,
        risk: !!o.risk,
      })),
    ]),
  );
const native = (raw) => raw === "rule-42";

test("the drift read reports what the whole-KB evidence read reported", () => {
  const before = shown(observations(whole, "2026-12-13", native));
  const after = shown(observations(driftKnowledge(read, sections), "2026-12-13", native));
  assert.deepEqual(after, before);
  // The fixture has a record in every group, so an empty group cannot pass for parity.
  for (const group of DRIFT_GROUPS) assert.ok(before[group].length > 0, group);
  assert.deepEqual(
    before["Knowledge updated since sync"].map((o) => o.record),
    ["artifacts/stale.md"],
  );
  assert.deepEqual(
    before["Dangling declared references"].map((o) => o.basis.match(/: (\S+) is unresolved/)[1]),
    ["a-missing", "a-nowhere", "[[gone]]"],
  );
});

test("the drift read carries no claim or source body", () => {
  assert.doesNotMatch(DRIFT_QUERY, /\b(content|citations|workspace|frontmatter|sourcePaths|conflictRegistry)\b/);
  const data = driftKnowledge(read, sections);
  assert.ok(data.assertion.every((claim) => !("content" in claim)));
  assert.ok(data.source.every((source) => !("content" in source)));
});

test("only claims with Sources or Connections need section reads", () => {
  assert.deepEqual(sectionRefs([...read.assertion, { path: "unrelated.md" }]), claims.map(a => a.path));
  assert.deepEqual(
    sectionRefs([{ path: "assertions/unknown#bullet.md", connections: { notePath: "x" } }]),
    ['{"notePath":"assertions/unknown#bullet.md","kind":"NOTE"}'],
  );
  assert.match(
    DRIFT_SECTIONS,
    /connectionsSection \{ workspace \{ fields \{ name values \} \} \}/,
  );
});

// Home counts open questions from the claims alone; Decisions counts its Open questions rows.
test("open question claims count the same as the Decisions tab's open rows", () => {
  const claim = (slug, extra = {}) => ({
    path: `assertions/${slug}.md`,
    slug,
    headline: slug,
    kind: "question",
    confidence: "",
    products: ["*"],
    resolved: false,
    superseded: false,
    connections: [],
    resolvedBy: [],
    supersededBy: [],
    ...extra,
  });
  const standing = [
    claim("open"),
    claim("gated"),
    claim("answered", { resolved: true, resolvedBy: ["decided"] }),
    claim("replaced", { superseded: true, supersededBy: ["open"] }),
    claim("withdrawn", { status: "retracted" }),
    claim("decided", { kind: "decision" }),
  ];
  // The Decisions page adds prose, the model's questions and scope calls to the same claims.
  const detailed = standing.map((c) => ({ ...c, text: "For Dana. Alex Rivera to be asked." }));
  const questions = [{ slug: "gated", gates: ["collection:orders"], products: [], ref: null }];
  const calls = [{ id: "sq-1", settles: ["open"], products: [] }];
  const rows = questionRows(detailed, questions, calls, (name) => name);
  assert.equal(rows.filter((r) => openQuestion(r.claim)).length, 2);
  assert.equal(standing.filter(openQuestion).length, 2);
});

test("a line a script wrote reads as words: record names, days, and no field names", () => {
  const nameOf = (target) => ({ "same-day-free": "Same-day cancellation is free" })[target];
  assert.equal(
    plainNote(
      "graphSyncedAt 2026-10-21T10:00:00Z is older than [[same-day-free]] updatedAt 2026-11-03T09:00:00Z",
      nameOf,
    ),
    "synced Oct 21, before “Same-day cancellation is free” changed on Nov 3",
  );
  assert.equal(
    plainNote("one source, and [[claims/late-fee]] disputes it since 2026-11-03T09:00:00Z", nameOf),
    "one source, and “late fee” disputes it since Nov 3",
  );
  assert.equal(plainNote("tied on authority and date", nameOf), "tied on authority and date");
});
