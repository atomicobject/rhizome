# Inquire Across the Knowledge Graph

Use this reference to answer questions spanning primary evidence (`Source`, `Assertion`, `Concept`, `Artifact`) and structured YAML model records (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`, plus any Tier 2 `KbGraphRecord` types).

Establish the product, audience and time period. For a client, use the audience-filtered reads with `"audience":"client"` and the selected product, without `"verbose"`. If filtering is incomplete, withhold uncertain material including IDs, excerpts and diagnostics. The inline examples below assume an authorized internal, single-product scope.

With a product selected, client results from `inquire.js` omit raw note bodies. Citations can point to an unrestricted Source in scope even when it did not match the query. Other links are limited to visible hits, so a missing link may have fallen outside the search or page. Check the target with the same audience and product before drawing a conclusion.

**When you select one product in a KB with several**, use `survey.js`, `trace.js`, `passages.js` and `follow-ups.js`, or the functions behind the first three, with `"kbProducts":["<slug>"]`. They keep to that product and to shared records, original files included.

Do not count on that from any other read, even one that takes a product. The other scripts, `kb-graph.mjs`, GraphQL, recipes and text searches can return other products' records, names or totals, and Area and Neighborhood summaries mix products. When you need one, look at each row's `products` and at any product folder in its path. Leave out what belongs to another product or cannot be placed, and do not report a total you could not check that way.

For a known ID or focused question, go to §1. For anything open-ended, including a briefing, use [investigate](investigate.md).

## 0. Progressive Disclosure Ladder: Pick the Altitude First

For broad questions over the whole KB, use [Area and Neighborhood reads](#7-area-and-neighborhood-reads) before opening individual assertions. Skip that survey for a known step.

## 1. Compose Your Own Query (Inline Code Mode First)

> **Runtime Quick-Facts**
> 1. Use inline `rzm agent code execute <<'JS'` with top-level `await`, dynamic `import()` and a JSON return value. No `require()`.
> 2. Skip session setup for 1–2 stateless reads. Reuse a session for continuing work or deduplication.
> 3. Check every operation's `ok`, errors, warnings and coverage. For files compare requested and returned paths, per-file `contentOmittedReason` and `contentTruncated`, and batch `remaining`.
> 4. 6 KiB fits inline. Keep a larger result if it avoids a follow-up. On spill read the needed `.result` from `outputFile` once. Use the `rhizome` skill for unfamiliar mechanics.

### Current decisions and open questions

For a known item, start with its scoped history. For a broad briefing or any open question, use [investigate](investigate.md) and borrow this query for the decisions that matter. Include YAML-only decisions and unfiled Assertions. Sample evidence on both sides of each consequential disagreement before spending more space on repeated support.

```bash
rzm agent code execute --inline --input '{"id":"F06"}' < .rhizome/modules/kb/scripts/reads/trace.js
```

`id` accepts an item, rule, claim or assertion ID, or an assertion's file name. Historical rows stay in the result so you can see what changed. `incoming` holds claims that point at the record (`direct`) or at the claims and rules it touches. `trace.js` lists claims that only share a target with it as one line each under `nearby`. Trace one to open it. `connections` holds the replacement, contradiction, refinement, answer and support links between Markdown assertions, whichever note declares them, and Sources that corroborate the record. `edge` reads from the record you traced. For other link types, read the note. `responses` holds what those edges put forward, such as the replacement decision. When a visible response is marked `superseded` without a superseding claim in the packet, `trace.js` adds a bounded `next` list with a scoped `input` to re-trace that response ID. Follow it before treating the response as current, and do not assume an unseen correction resolves the issue.

- **What stands?** Match `incoming` edges to their objects by ID. Trace a replacement in turn when it could itself be superseded. Follow supersession to the applicable decision as of the requested date. Stop on cycles, forks or missing evidence and name the uncertainty. Check the original passages (§1) for scope, authority and effective dates. Lead with the current agreement and surviving exceptions. Cite displaced decisions as history. Keep proposals, observed practice and verified implementation separate.
- **What remains open?** Cite the passage or decision that answers each question. Supersession is history. It proves neither an answer nor rollout. Require separate implementation evidence. Check Assertion bodies and source text too. Keep partial answers and ownerless questions visible. Report commitments separately (§6). A recent update about a different condition cannot close an earlier question. Distinguish an unanswered question from evidence you could not access.
- **What breaks?** Follow `rules` and `dependents`, and trace those that matter. Loop over new dependents in code mode, tracking visited IDs and reporting any unexplored branches. Inspect the referenced code at the relevant revision and the check result, date and verified commit before claiming coverage. Distinguish a missing link, a pending run and an observed failure. State which affected paths remain unexamined.
- **How strong is it?** Group supporting and contrary passages by underlying event or observation. A recap and its source count once. State whose account each is, what is independently confirmed and what would change the conclusion. Cite record IDs and primary locators. A hash checks passage identity, not truth.

Check `gaps` and `incomplete` before drawing conclusions. A gap is a reference that names nothing or more than one record, or a typed line whose words the read could not turn into links. Read those words yourself. Raise `first` for a list with more rows. A failed read, unresolved ID or stale summary warrants a targeted follow-up when it could reverse the answer.

### Combine the reads in code mode

Use the commands as they are for a plain lookup. Import the same functions when the next step depends on the last one, or when the answer is a count, join or comparison. One script saves a round for each step.

This example finds records that may be complaints, counts them by source, then follows the first eight at once to see what points at each. Change any part of it.

```bash
rzm agent code execute <<'JS'
const { pathToFileURL } = await import("node:url");
const { survey, trace } = await import(pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs").href);

const found = await survey(rzm, { angles: { alerts: ["nobody was told it failed", "the alert came late"], repeats: ["this happened again"] } });
const matches = found.hits.filter(hit => hit.kbId && !hit.predicate && !hit.standing);
const bySource = {};
for (const hit of matches) bySource[hit.raw] = (bySource[hit.raw] ?? 0) + 1;
const traces = await Promise.all(matches.slice(0, 8).map(hit => trace(rzm, { id: hit.kbId, first: 20 })));
return {
  bySource,
  followed: traces.map((t, i) => t.gap ? { id: matches[i].kbId, gap: t.gap, incomplete: t.incomplete } : ({
    id: matches[i].kbId, headline: matches[i].headline,
    pointsAtIt: [...t.incoming.filter(row => row.direct), ...t.connections.filter(row => row.edge.endsWith("By"))].map(row => [row.edge ?? row.predicate, row.subjectIds ?? row.notePath, row.headline]),
    passages: t.passages, gaps: t.gaps, incomplete: t.incomplete, warnings: t.warnings,
  })),
  notFollowed: matches.slice(8).map(hit => [hit.kbId, hit.headline]),
  coverage: { lane: found.lane, incomplete: found.incomplete, warnings: found.warnings },
};
JS
```

These are counts of matching records, not of complaints. One complaint can have both a claim and an assertion, some matches are about something else, and the search may miss others. Read the passages and group them by event before you give a number. A record that points at a complaint may not answer it, so read the passages before calling one open or closed.

- `survey(rzm, { angles, perAngle, kbProducts })` returns `hits` (each with its `raw` file), `unreached`, `lane`, `incomplete` and `warnings`. `standing` marks a record that is superseded or withdrawn, even when its own status still says active. A replacement that is only drafted, proposed or rejected does not count.
- `trace(rzm, { id, first, kbProducts })` returns the fields described above, or a `gap` when the ID is missing or names several records. Run at most 16 at once, or the query queue fills.
- `records(rzm, ids, { kbProducts })` reads claims and assertions by exact ID. Its `standing` covers only what each record says of itself, so use `survey` or `trace` to learn whether something replaced it.
- `passages(rzm, records, { around, maxLines, kbProducts })` opens the words behind any records that carry `source` and `at`. Each returns `text` or a `gap`. `continuesTo` is the last line of a passage that was cut at `maxLines`, so read on before you rely on it. A `warning` means the text changed, only part of the span was found, or a time fits several lines.

These are team reads of raw text. For a client use the audience-filtered route above. Never execute untrusted project code.

### Judge what a trace shows

Check incoming `challenges`, `contradicts`, `resolves` and `supersedes` edges with their dates and original passages, and each replacement’s status and effective date as of the question. Follow another hop only if a challenge, stale record or superseded replacement could change the conclusion. For “is it fixed?”, check `latestRun` and `verifiedCommit` in `checks`. A proposed fix cannot establish current behavior. Stop when the evidence answers the question. Otherwise name the missing observation.

### Write your own search

- **Counts.** For a count by status, add `groupCounts(type:"KbClaim", by:[{field:"status"}], filters:[{field:"subjectIds",op:eq,value:$step}], first:8) { total groups { values count } truncated }` to an inline query. For a larger join, page narrow fields, deduplicate IDs, compute before sampling and keep examples of counterevidence. `kb-workflow-trace` caps steps and claims at 200 each. Join by parent and subject before counting.
- **Coverage.** A ranked tail permits a supported example. To prove absence or completeness, query exact membership. Read `extensions.typedRoots` per alias. Follow `nextOffset` for capped pages, probe `unknown_page_bound`, and for `unknown_candidate_bound` retry after indexing on `source_unavailable` or narrow the query. Check nested truncation separately. Disclose incomplete coverage and abstain from unsupported totals.
- **Meaning search may be off.** `survey.js` and `inquire.js` then search by words and say so in one line. Repeat that limit in the answer, and leave `semantic:` out of your own queries. `text:` finds only records that hold every word you give it, so ask for one telling word at a time and try synonyms.
- **Phrase a `semantic:` question two or three ways**, including one in the words the source likely used ("renewal budget packages due after the award letter", not only "biggest pain points"). A broad phrasing alone can miss the one record that answers it.
- **Leave `kind: "relation"` out of semantic `kbClaim` searches** unless you are tracing edges. Those records link others, seldom have a source and crowd out the claims you want.
- **Names, acronyms, and quoted phrases need exact lanes.** `semantic:` is weak for a person or an acronym. Query the actor (`kbItem(text: "<name>", filters: [{ field: "kind", op: in, values: ["actor"] }])`), the claims that mention it (`kbClaim(text: "<name>")`) and the ones the person said (a `provenanceSpeaker` filter), and `assertion(text: "<name>")`. `assertion(text:)` can miss a note's headline and opening text, so grep `assertions/` for the name too.
- **Lists from a meeting.** For "what were the N things X said", read the cited raw passage and what surrounds it. A summary or a semantic hit can drop an item.

### Resolve a remaining citation gap

- **Verify a specific claim or resolve a citation:** run `node .rhizome/modules/kb/scripts/kb-graph.mjs cite --source <provenanceSource> --locator <passageLocator>` (or `rzm kb kb-graph --command cite --source <provenanceSource> --locator <passageLocator>`). When one product is selected, use `passages.js` with the record's ID, or call `passages` with `[{ source, at, quoteHash }]`. It returns the text with its path and lines, and a `warning` if the text no longer matches the hash. Without a hash it cannot tell. From `cite`, inspect the returned path, range, excerpt and `quote_hash` even on success. A missing raw path can yield an empty excerpt from the Source note. For multi-file locators such as `2::L108`, verify which file supplied the passage.
- A raw text path can be absent from `rzm.files` even when its Source note is indexed. `passages.js` reads it from disk. For line ranges verify the whole window and preserve original line numbers. Carry through missing or unreadable files as gaps.

**When you read files:**
- **Use the matched evidence.** For YAML claims, follow typed `evidence` endpoints and resolve the separate `provenanceSource` string with `passageLocator`. The `kb-claim-to-source` recipe starts at a Markdown assertion path. A Source note's `path` differs from its raw `sourcePaths`. Select `content` for one small Source note or batch selected note paths with `rzm.files`. Check the resolved file, range, nonempty excerpt and surrounding context. A computed hash without an expected hash does not verify a quote.
- **`rzm.files` deduplicates per session.** If an earlier script in the session dropped a body you now need, pass `dedupe: false`, or `contentOmittedReason: "deduped"` looks like an empty file.
- **Omissions are silent.** Compare requested and returned paths even when `remaining` is zero, and check every file's `contentOmittedReason` and `contentTruncated`. A withheld body is not an empty one. A spilled result lists them under `preserved.fileOmissions`.
- **Read a raw transcript once.** Repeated reads of the same 200–300 KB file spend context without new evidence. Return one digest, use a session (`--session-id <id>`), or read the exact `passageLocator` lines with the harness's file read.

## 2. Quick Surveys, Recipes, and Standalone Fallback

1. **One survey of every layer (`inquire.js`).** Returns about 14 KB of deduplicated `hits` with `recallMode` and `truncated`, so read the `outputFile` it names. `"semantic": false` searches by words, `"verbose": true` returns full raw records and `"includeBody": true` attaches bounded note bodies.
   ```bash
   rzm agent code execute \
     --input '{"query":"failed intake silent drop","kbProducts":null,"limit":25}' \
     < .rhizome/modules/kb/scripts/reads/inquire.js
   ```
2. **Audit reads.** `workflow-audit.js` (compact step summaries, or full blobs with `"verbose": true`), `thin-ice.js`, `behavior-audit.js` and `invariant-coverage.js`.
3. **Recipes.** `kb-workflow-trace`, `kb-hypothesis-lineage`, `kb-component-checks`, `kb-behavior-trace`, `kb-invariant-coverage` and `kb-thin-ice`. Run one with `rzm agent query-recipe run --id <id> --input <k>=<v>`, or in code mode `rzm.queryRecipe({ op: "run", id: "<id>", inputs: { <k>: "<v>" } })` (plural `inputs`).
4. **Your own GraphQL.** Select `KbEndpoint` fields with inline fragments (`... on KbEndpoint { kbId } ... on Node { title ref { ref notePath } }`) and use lowercase operators (`eq`, `in`, `contains`, `neq`, `exists`).
5. **Without `rzm`.** Read the same files directly, and disclose that meaning search and index validation were skipped:
   ```bash
   node .rhizome/modules/kb/scripts/kb-graph.mjs query --text "silent drop" --type KbClaim
   node .rhizome/modules/kb/scripts/kb-graph.mjs traverse --id=FIN-R01 --hops 2 --direction both
   ```

## 3. Validated Cross-Layer GraphQL Queries

> **Warning:** `text:` matches words and misses paraphrases or synonyms. Prefer `semantic:` for conceptual recall, and use `filters:` (e.g., `{ field: "kbId", op: eq, value: "..." }`) for exact ID or enum lookups.

### Discover an unfamiliar topic across the model and Markdown

For “what happens when intake fails?”, search the claims and assertions by meaning, and the rest of the model for a known term. Adapt the terms and roots. Use this for discovery only.

```bash
rzm agent code execute <<'JS'
const { pathToFileURL } = await import("node:url");
const { survey } = await import(pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/reads/lib/evidence.mjs").href);
const [topic, model] = await Promise.all([
  survey(rzm, { angles: { failed: ["failed intake", "intake failure"], silent: ["missing alert", "records dropped"] } }),
  rzm.ontologyQuery({ query: `{ items: kbItem(text:"intake", first:5) { kbId name kind notePath }
    rules: kbRule(text:"intake", first:5) { kbId title notePath }
    concepts: concept(text:"intake", first:5) { kbId name path } }` }),
]);
return {
  search: topic.fallback ?? topic.lane, incomplete: topic.incomplete, warnings: topic.warnings,
  hits: topic.hits.map(hit => [hit.kbId, hit.standing ?? hit.status, hit.headline, hit.subjectIds, hit.raw]),
  model: { ok: model.ok, errors: model.payload?.errors, coverage: model.payload?.extensions, ...model.payload?.data },
};
JS
```

To continue within the script, join claim `subjectIds` to item `kbId` values. Trace the matching steps (§1). Do not discard unmatched leads when a synonym or disconnected edge could explain the gap. Preserve failed reads and label lexical-only recall.

For data model attributes, transitions and checks, use the queries in `references/model.md` §4. For the graph around one record, see [rare recipes](inquire-recipes.md#see-the-graph-around-one-record).

## 4. Answering Discipline (`SPEC-0135 R1`)

- **Open primary sources before asserting details.** GraphQL search results are candidate pointers; inspect the referenced raw passage (`sources/_raw/...`) or source note for any load-bearing quote.
- **Never run `verify-quotes.mjs` during read-only Q&A.** Cite existing `provenanceSource`/`passageLocator` fields and use the scoped reader in §1 or a verified raw file read when quoting verbatim (reserve `verify-quotes.mjs --strict` for `ingest`, `model`, and `challenge` audits).
- **Label every layer explicitly:**
  - *Authored records:* cite exact `kbId` and `notePath`, plus `provenanceSource` + `passageLocator` + `quote_hash` status.
  - *Deterministic checks:* name the script or rule code (e.g., `UNCOVERED_INVARIANT`, `DUPLICATE_ORIGIN_INFLATION`).
  - *Missing or truncated scope:* report affected roots, omissions and unresolved checks. A full page alone does not prove truncation. Use §1 coverage.
- **Count distinct origins, not repeated claims.** Five `KbClaim`s extracted from one transcript count as **1** independent origin, not 5 corroborations.
- **Lead with active decided approaches when planning work.** When a question asks "what should we build or do next?", read active `KbClaim` records of kind `decision` first and load `references/steer.md` to weigh risks, opportunities, and the cheapest effective definition strategy.

## 5. Saving Durable Inquiry Narratives

Answer in chat by default. When authorized to save the synthesis, follow [this recipe](inquire-recipes.md#save-an-inquiry-as-an-artifact).

## 6. Who Owes What: Open and Overdue Follow-ups

For "what's owed", "what's overdue", "what does Sam owe", or meeting prep, list the open `KbClaim` records of kind `follow-up` (shape in `references/model.md`):

```bash
rzm agent code execute --inline --input '{"owner":"act-sam-lee"}' < .rhizome/modules/kb/scripts/reads/follow-ups.js
```

The optional inputs are `owner` (actor ID), `product` (slug), `today` (ISO date) and `offset` (a nonnegative integer). Each page groups follow-ups into `overdue`, `upcoming` and `undated`, with owner, organization, source and locator. A promise for "today" or "this-week" uses that day or that week's Friday and is marked `inferred`.

Each call reads up to 50 records before filtering by product. If `nextOffset` is present, repeat the same input with `"offset"` set to it, even after an empty page. If only `gap` remains, report the list as incomplete. Read all pages before closing a follow-up because closing one shifts later rows. Only `upcoming` is sorted within each page. Sort the combined dated results by `owedBy` before naming the most overdue or next due.

For a long Source, keep dated passages about the exact item, including earlier unresolved prerequisites and citations alongside later updates. A newer paragraph about another task cannot resolve this one. For a register, report "open in the KB" as of the selected date. For "should we send this again?", narrow to the relevant owner and deliverable. Before returning, trace each distinct follow-up ID (§1). A `direct` claim in `incoming` with the predicate `resolves` names what closed it. Read that passage. Check later Sources for the same deliverable and recipient if the link is missing or stale. A plan or draft proves intent. A dated sent message can establish dispatch even while the follow-up is open. Report receipt separately. If the decisive source is inaccessible, leave delivery unknown. A read never closes a record or sends a message.

## 7. Area and Neighborhood reads

Broad or dense-Concept questions should not start with dozens of raw assertions. Climb down only as far as the question needs; each rung is one fast read-only call. These reads cover every product, so use §1 instead when one is selected. All three reads below are inquiry only: never run `areas.mjs`, `neighborhoods.mjs`, `triage.mjs`, `assertions.mjs`, or `verify-quotes.mjs` to answer a question.

| Altitude | When | One call |
| --- | --- | --- |
| **1. Regions (`Area`)** | Whole-KB orientation, "what do we know about…", multi-domain questions | `rzm agent code execute --input '{}' < .rhizome/modules/kb/scripts/reads/areas.js` (regions, live counts, summaries, staleness; `references/areas.md`) |
| **2. Dense cities (`Neighborhood`)** | The question centers on one `Concept` with many assertions, or a search hit lands in `neighborhoods/` | `rzm agent code execute --input '{"concept": "concepts/<slug>.md"}' < .rhizome/modules/kb/scripts/reads/neighborhoods.js` |
| **3. Targeted leaves** | Delta claims, unassigned claims, exact numbers, quotes, stakeholder briefs | The drill-down recipe below, then [investigate](investigate.md) for anything outside the Concept |

`reads/neighborhoods.js` returns, for the Concept, `split`, the live `unassignedCount`, and per neighborhood its `summary`, `findings`, counts and freshness flags (`references/neighborhoods.md` §4 lists them). Pass `"includeCitations": true` for each finding's citations and `"audience": "client"` for client-facing answers. When `split` is `false` the Concept has no neighborhoods: go to Altitude 3 or §1 directly. To find which neighborhood covers a topic across the KB, query `neighborhood(semantic: ["<topic>"], first: 10) { path title concept { path } }`.

**Decide from the freshness flags:**

- **Answer from summaries** when the relevant neighborhoods have `fresh === true`, the Concept's `unassignedCount === 0`, and `clientWithheld === false`: for orientation or synthesis questions, answer from the summaries and cite the findings' verified member links directly. Skip extra Markdown bodies if the graph check agrees.
- **Fetch only the delta** when a relevant neighborhood is stale (`newSince > 0`, `editedMembers > 0`, `retiredMembers > 0`, `failingFindings > 0`, or `membershipStale` is `true`), when `unassignedCount > 0`, or when `clientWithheld` is `true`: read the new, edited, and unassigned claims with the drill-down recipe below, and treat the stale summary as context, not evidence.
- **Always drill into leaves** for load-bearing numbers, verbatim quotes, and stakeholder briefs: read the one or two matching neighborhoods' members and open each cited claim's `provenanceSource` / `passageLocator` passage with `passages.js`.

The [drill-down recipe](inquire-recipes.md#read-what-a-stale-neighborhood-summary-misses) returns the leaves you need, with selected passages, in one call.

A summary is Agent-written text verified only for its citations: label it as a neighborhood summary, not authored truth, and never quote a `clientWithheld` summary to a client.
