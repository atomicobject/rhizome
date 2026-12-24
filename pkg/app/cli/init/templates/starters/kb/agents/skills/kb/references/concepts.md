# Review Concept boundaries

## Find the distinction that changes an answer

Start with a decision someone makes. Read the current definition, examples, exceptions and dated evidence in the relevant product and audience. Find the simplest account that explains them. Try it on a case the sources did not spell out. If a missing fact could change the action, lead with what remains undecided. Give conditional examples only. Never turn an assumed start event, unit or prerequisite into a rule.

- **Same thing?** Substitute the names both ways in a rule. Check keys, actors and scope. For synonyms, propose one stable ID. Keep alternate wording, unique facts, provenance and valid relationships from both records. A subset with an extra rule needs a qualified rule or subtype. A shared abbreviation alone proves neither.
- **One thing changing?** Trace the same identity over time. A role, state or changed policy can explain the difference. Keep effective dates and earlier authority. A later clarification of an old term does not supersede every claim that used it.
- **Separate things?** Look for independent lifetimes, different counts or an action that changes one while leaving the other intact. State their relationship and only the cardinality the evidence supports. Propose a Concept when a shared definition or relationship explains several claims and helps predict a new case. Keep incidental details on the claim. A large topic alone is a Neighborhood question.

Before recommending a merge or split, follow claims that refine or supersede the proposed definition to their original passages. Check whether the relationship holds for earlier records too. If the evidence stops at a headline, leave that question open.

For example, reception says “cancel the appointment.” A request survives release of its reservation. A walk-in encounter has neither. Propose separate meanings for request, reservation and encounter. If only new reservations create a linked request, say which reservations can stand alone. Releasing a reservation need not close the request or imply a visit. Keep “appointment” as ambiguous where the original speaker's intent is unknown. Ask reception which action they meant. Check the cancellation handler and visit count against those cases.

## Trace the impact before proposing edits

Use existing evidence first. For a consequential ambiguity use the independent read in `references/orchestration.md`. The reads below are for the team, in a KB that holds one product. They refuse a client audience or a shared KB. For client work follow the audience and product restrictions in `references/inquire.md`. If you cannot enforce both, withhold the results. For internal work in a shared KB use `trace.js`, `survey.js` or `passages.js` with `"kbProducts"` and report that no before and after comparison ran.

Use only the reads the decision needs. For a possible synonym, start with `concept-overlaps.js` and `{"names":["Booking request"]}`. For original words alone, batch IDs with `passages.js`. Trace competing accounts only for claims that could change the answer. Skip discovery when the targets are known.

For a proposed split or merge, name every Concept the change could touch, old and proposed. Adapt this read to your question. It checks both directions of Markdown membership and each model reference by field, so a Concept that owns attributes without a single Assertion still shows them.

```bash
rzm agent code execute <<'JS'
const { pathToFileURL } = await import("node:url");
const lib = pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/reads/lib/");
const kb = await import(new URL("stewardship.mjs", lib).href);
const concepts = ["concepts/appointment.md", "concepts/reservation.md"];
const decisive = /cancel|release/i; // Words that separate the two meanings
const { now, overlaps, claims, picked, evidence } = await kb.reviewConcepts(rzm, {
  concepts, select: r => decisive.test(r.headline ?? ""),
});
const { complete, missing, ambiguous, incomplete, gaps } = now;
return {
  coverage: { complete, missing, ambiguous, incomplete, gaps, claims: claims.length, picked: picked.length, checked: evidence.length, omitted: picked.slice(5, 10).map(r => r.id) },
  holds: Object.entries(now.concepts).map(([path, c]) => ({
    path, links: c.links.length, examples: c.links.slice(0, 3),
  })),
  overlaps: { complete: overlaps.complete, incomplete: overlaps.incomplete, meaningSearch: overlaps.meaningSearch, leads: overlaps.candidates.slice(0, 8) },
  evidence: evidence.map(({ text, ...ref }) => ({
    ...ref, text: text?.slice(0, 600), clipped: !!ref.continuesTo || text?.length > 600,
  })),
};
JS
```

`complete: false` means the picture is partial. Name what `missing`, `ambiguous`, `incomplete` and `gaps` list, or read it another way, before you rely on it. Coverage of memberships and coverage of evidence are separate. Compare `picked` with `checked`. `omitted` gives the next five IDs. Compare counts with examples. Open clipped passages and resolve gaps or warnings before relying on them. Read omitted decisive cases separately. This first pass checks wording only. To check for dissent or supersession, run `evidence-reconcile.js` with `{"ids":["clm-hold"]}` or call `kb.reconcileEvidence(rzm, { ids: ["clm-hold"] })` on the disputed IDs. In its output, `answers` holds claims that oppose, replace or refine the record, or a rule or claim it rests on. For claims without their own source, `support` shows the passages behind up to 12 distinct cited claim or Assertion IDs per call. Follow deeper chains and unresolved IDs separately. Each passage is quoted once, and later uses give only its location. `unresolved` says why a record is not settled. For overlaps, `complete` describes the bounded graph and name searches. Check `meaningSearch` separately. Pass short aliases and alternative spellings as explicit `names`. Only proposed names trigger a search for individual words longer than three characters. An overlap is a lead. A shared name, abbreviation or claim proves nothing about identity, and an empty list proves nothing about distinctness.

Expand only where a missing link could change the decision. Use `trace.js` for one record's rules, components and checks, `survey.js` for evidence filed elsewhere, and `passages.js` for more of a clipped passage. Read the definitions and body links themselves. Follow evidence, subjects, objects, attribute owners, rules and transitions into checks, components, artifacts and summary memberships. Check implementation references against accessible code. Separate suspected impact from verified behavior.

## Ask for one reviewable decision

Show the current meaning, proposed definitions and relationship, one cited counterexample, the strongest alternative and the action that differs. Group affected records by what stays, moves, splits, needs refresh or remains unclear. Give IDs or paths so the reviewer can check each group. Avoid blanket dual filing. Include old and proposed memberships and affected ancestors.

Only an explicit user instruction for the particular edit or affirmative approval of the proposed change authorizes writing a Concept. If the wording could either grant or withhold permission, leave the notes untouched and ask about the named changes. This includes definitions, aliases, links in Concept notes, new files, merges, splits and ambiguous transfers. Return proposed definitions for approval.

Continue authorized evidence capture. File clear matches on Assertions using existing Concepts. Keep consequential ambiguities in an open record with the question and supporting passages so the next maintainer can resume without the chat. Revisit on new evidence or request. For review only, make no edits.

## Verify the approved change

Recheck the targets against the proposal. Keep original sources, dates, dissent and historical references. Preserve IDs where meaning survives. Retain a trace from former names to the approved definitions. Never bulk-redirect ambiguous uses. Follow `references/curate.md` for link-safe moves, validated writers and verification. Its §6 writer changes frontmatter only. Review residual body and reverse links individually. Preserve deliberate historical references and disclose any membership they retain.

Save a snapshot of every old and new Concept before the first write, even for a new Concept with no note yet. Keep the full result in private local state. Reuse it for impact analysis while the index is unchanged. Use a distinct filename per active review.

```bash
mkdir -p .rhizome/state
rzm agent code execute --inline --input '{"concepts":["concepts/appointment.md","concepts/reservation.md"]}' \
  < .rhizome/modules/kb/scripts/reads/concept-snapshot.js \
  > .rhizome/state/concepts-before.json
```

Save the expected changes alongside the snapshot **before writing any of the affected records**. Derive them from the approved proposal and the IDs assigned in the draft batch.

```bash
cat > .rhizome/state/concepts-plan.json <<'JSON'
{"beforeFile": ".rhizome/state/concepts-before.json", "expect": {
  "concepts": [{"path": "concepts/reservation.md", "change": "create"}],
  "moves": [{"id": "clm-release-slot", "from": "concepts/appointment.md", "to": "concepts/reservation.md", "relation": "subjects"}],
  "remove": [{"id": "a-old-label", "from": "concepts/appointment.md", "why": "Names the form, not the booking"}],
  "add": [], "change": []}}
JSON
```

Apply the approved edits. Then reindex and compare against the saved plan. If the plan was reconstructed after editing, disclose that limitation and compare the actual diff directly with the original authorization.

```bash
rzm index
rzm agent code execute --inline --input-file .rhizome/state/concepts-plan.json \
  < .rhizome/modules/kb/scripts/reads/concept-verify.js
```

A move without `relation` covers every link that record had. `change` lists records whose own fields should differ, for example `{"id":"clm-hold","fields":["headline"],"why":"Clarify the hold"}`. Name every changed field. A Concept change is `create`, `edit` or `retire`.

- `matches plan` covers direct links and selected fields on records present on both sides. For Assertions these include headline, kind, confidence, attestation, sensitivity, products, speaker, provenance, status, validity dates, reverse replacement links, the frontmatter fields `frontmatterSupersedes`, `frontmatterSupersededBy` and `frontmatterContradicts`, and a fingerprint of the Connections section (`connectionsHash`).
- Read the actual diff for Assertion body text outside Connections, other frontmatter relationships, edits inside Concept notes and detached records. Verify dissent and access restrictions explicitly. An approved unlink can also hide deletion of the underlying record.
- `differs` lists what to settle: `notDone`, `lostLinks`, `newLinks`, `changedRecords` (with `evidenceLost`) and `unplannedConcepts`. Fix the note, or ask before adding an exception to the plan. Never widen the plan to clear a surprise.
- `incomplete` or `unchanged` verifies nothing. Resolve the `reasons`, or check that the edit landed and was indexed.
- `recheck` names each Area, Neighborhood and Artifact to reread, and ancestors. `rewritten` only says its summary date moved.

Check any newer records that might replace existing claims with `trace.js`. The comparison sees direct links of the named Concepts. Run `rzm validate ontology` for references that name a deleted Concept. Verify each affected YAML reference by field and target, even if its record still links to both Concepts. Reconcile unexpected links or missing members before reporting success. Refresh affected summaries through the calling workflow. Check generated sections inside older Concept notes too. If a “Current state” block omits new evidence, report what is stale and identify its generator. Leave generated text alone unless an authorized refresh is available. Try the counterexample against each standalone YAML title and headline, then against the full condition and action, Assertion headline and body, Concept prose and summaries. Include decisive exceptions in the short text itself. For example, “Hold non-export returns two days” stays true when an inquiry omits the rule condition. Check effective dates even when citations pass. Correct authorized mismatches and repeat verification, or report the exact stale record and remaining decision.
