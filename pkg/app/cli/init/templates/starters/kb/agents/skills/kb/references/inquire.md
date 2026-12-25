# Inquire Across the Knowledge Graph

Use this reference to answer questions spanning primary evidence (`Source`, `Assertion`, `Concept`, `Artifact`) and structured YAML model records (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`, plus any Tier 2 `KbGraphRecord` types).

Establish the product, audience and time period. For a client, use the audience-filtered reads with `"audience":"client"` and the selected product, without `"verbose"`. If filtering is incomplete, withhold uncertain material including IDs, excerpts and diagnostics. The inline examples below assume an authorized internal, single-product scope.

With a product selected, client results from `inquire.js` omit raw note bodies. Citations can point to an unrestricted Source in scope even when it did not match the query. Other links are limited to visible hits, so a missing link may have fallen outside the search or page. Check the target with the same audience and product before drawing a conclusion.

**When you select one product in a KB with several**, use `survey.js`, `trace.js` and `passages.js`, or the functions behind them, with `"kbProducts":["<slug>"]`. They keep to that product and to shared records, original files included.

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

Check incoming `challenges`, `contradicts`, `resolves` and `supersedes` edges, dates and original passages. Check each replacement’s status, effective dates and source as of the question. Follow another hop only if a challenge, stale record or superseded replacement could change the conclusion. For “is it fixed?”, check `latestRun` and `verifiedCommit` in `checks`. A proposed fix cannot establish current behavior. Stop when the evidence answers the question. Otherwise name the missing observation.

For a count by status, add `groupCounts(type:"KbClaim", by:[{field:"status"}], filters:[{field:"subjectIds",op:eq,value:$step}], first:8) { total groups { values count } truncated }` to an inline query. Check the grouping and truncation. For a larger join, page narrow fields, deduplicate IDs, compute before sampling and retain examples of counterevidence. `kb-workflow-trace` caps steps and claims at 200 each. Join by parent and subject before counting.

**Semantic inquiry signal-to-noise & `hasMore`:**
- **Exclude `kind: "relation"` during semantic `kbClaim` search** unless specifically tracing edges: `kind: "relation"` records reify graph edges (typically without `provenanceSource`) and crowd out substantive claims in top-K semantic results.
- A ranked tail permits a supported example. To prove absence or completeness, query exact membership. Read `extensions.typedRoots` per alias. Follow `nextOffset` for capped pages, probe `unknown_page_bound`, and narrow `unknown_candidate_bound`. Check nested truncation separately. Disclose incomplete coverage and abstain from unsupported totals. On unavailable semantics, label lexical fallback and its limits.
- **Phrase the question two or three ways** in each `semantic:` array, including one specific phrasing in the words the source likely used ("renewal budget packages due after the award letter", not only "biggest pain points"). A broad phrasing alone can miss the one record that answers it.
- **Names, acronyms, and quoted phrases need exact lanes.** `semantic:` is weak for a person or an acronym. Query the actor (`kbItem(text: "<name>", filters: [{ field: "kind", op: in, values: ["actor"] }])`), the claims that mention it (`kbClaim(text: "<name>")`) and the ones the person said (a `provenanceSpeaker` filter), and `assertion(text: "<name>")`. `assertion(text:)` can miss a note's headline and opening text, so grep `assertions/` for the name too.
- **Lists from a meeting.** For "what were the N things X said", read the cited raw passage and what surrounds it. A summary or a semantic hit can drop an item.

### Resolve a remaining citation gap

- **Verify a specific claim or resolve a citation:** run `node .rhizome/modules/kb/scripts/kb-graph.mjs cite --source <provenanceSource> --locator <passageLocator>` (or `rzm kb kb-graph --command cite --source <provenanceSource> --locator <passageLocator>`). When one product is selected, use `passages.js` with the record's ID, or call `passages` with `[{ source, at, quoteHash }]`. It returns the text with its path and lines, and a `warning` if the text no longer matches the hash. Without a hash it cannot tell. From `cite`, inspect the returned path, range, excerpt and `quote_hash` even on success. A missing raw path can yield an empty excerpt from the Source note. For multi-file locators such as `2::L108`, verify which file supplied the passage.
- A raw text path can be absent from `rzm.files` even when its Source note is indexed. `passages.js` reads it from disk. For line ranges verify the whole window and preserve original line numbers. Carry through missing or unreadable files as gaps.

Add `neighborhood(direction: BOTH, first: 15) { truncated edges { direction relation target { notePath typeName } } }` or `localGraph(nodeLimit: 40, edgeLimit: 80)` when you need graph topology (noting that `localGraph` uses its own selection shape—`nodes { ... } edges { source target relation }` with scalar IDs rather than nested `target { notePath }`, see §3 below).

**File-reading pitfalls to remember:**
- **Use the matched evidence.** For YAML claims, follow typed `evidence` endpoints and resolve the separate `provenanceSource` string with `passageLocator`. The `kb-claim-to-source` recipe starts at a Markdown assertion path. Select `content` for one small Source note or batch selected note paths with `rzm.files`. A Source note's `path` differs from its raw `sourcePaths`. Check the resolved file, range, nonempty excerpt and surrounding context. A computed hash without an expected hash does not verify a quote.
- **`rzm.files` deduplicates per session by default.** When running inside a session where an earlier script projected away a body you now need, pass `dedupe: false` so `contentOmittedReason: "deduped"` is not mistaken for an empty file.
- **Omissions are silent.** Compare requested and returned paths even when remaining is zero. Check every file's `contentOmittedReason` and `contentTruncated`, and the payload's `remaining`, before answering; a withheld or truncated body is not an empty one. A spilled result lists them under `preserved.fileOmissions`.
- **Do not re-hydrate raw transcripts in a loop.** Repeated stateless reads of the same 200–300 KB `sources/_raw/` transcripts spend context without new evidence. Use one call that returns a digest (spilled if large), a session (`--session-id <id>`) so repeats dedupe, or, once `rzm.ontologyQuery` gives exact paths and `passageLocator` line ranges, read those lines directly with the harness's file read.

## 2. Quick Surveys, Recipes, and Standalone Fallback

1. **Quick cross-layer survey (`inquire.js`):** Defaults to **semantic-first** (pass `"semantic": false` to opt out to lexical) and returns a **compact ~14 KB** deduplicated `hits` payload (above the 6 KiB stdout limit, so it arrives as a spill summary whose `outputFile` you read) with explicit `recallMode` and `truncated` flags (pass `"verbose": true` for full raw records, or `"includeBody": true` to attach bounded note bodies). Best for a fast cross-root survey rather than bespoke deep dives:
   ```bash
   rzm agent code execute \
     --input '{"query":"failed intake silent drop","kbProducts":null,"limit":25}' \
     < .rhizome/modules/kb/scripts/reads/inquire.js
   ```
2. **Audit read scripts (`workflow-audit.js`, `thin-ice.js`, `behavior-audit.js`, `invariant-coverage.js`):** `workflow-audit.js` defaults to **compact step summaries** (pass `"verbose": true` for full embedded claim/item blobs), keeping output below the harness stdout ceiling while preserving full step order, handoffs, and rule/flag coverage.
3. **Focused structural recipes:** Use `kb-workflow-trace`, `kb-hypothesis-lineage`, `kb-component-checks`, `kb-behavior-trace`, `kb-invariant-coverage`, or `kb-thin-ice` via `rzm agent query-recipe run --id <id> --input <k>=<v>` or in code mode `rzm.queryRecipe({ op: "run", id: "<id>", inputs: { <k>: "<v>" } })` (plural `inputs`).
4. **Custom GraphQL queries:** Compose typed queries below. Select needed `KbEndpoint` fields with inline fragments (`... on KbEndpoint { kbId } ... on Node { title ref { ref notePath } }`) and use lowercase `FieldFilterOperator` values (`eq`, `in`, `contains`, `neq`, `exists`).
5. **Zero-Rhizome standalone Node fallback:** When `rzm` is absent or unavailable, query and traverse `model/**/*.yaml` and Markdown spine files directly:
   ```bash
   node .rhizome/modules/kb/scripts/kb-graph.mjs query --text "silent drop" --type KbClaim
   node .rhizome/modules/kb/scripts/kb-graph.mjs traverse --id=FIN-R01 --hops 2 --direction both
   ```
   Disclose that semantic retrieval and Rhizome index validation were skipped in standalone mode.

## 3. Validated Cross-Layer GraphQL Queries

> **Warning:** `text:` performs exact lexical matching and misses paraphrases or synonyms. Prefer `semantic:` for conceptual recall, and use `filters:` (e.g., `{ field: "kbId", op: eq, value: "..." }`) for exact ID or enum lookups.

### Discover an unfamiliar topic across the model and Markdown

For “what happens when intake fails?”, search the model and the Markdown spine by meaning. Keep an independent search for a known term so a semantic failure cannot erase it. Adapt the terms and roots. Include `kbRule` for invariants or filter by actor for attribution. Use this for discovery only.

```bash
rzm agent code execute <<'JS'
const queries = {
  exact: `{ items: kbItem(text:"intake", first:5) { kbId name kind notePath }
            claims: kbClaim(text:"alert", first:5) { kbId headline subjectIds notePath } }`,
  topic: `{ claims: kbClaim(semantic:["failed intake","missing alert"], first:5) {
              kbId headline subjectIds notePath }
            spine: kbEvidence(semantic:["intake failure","records dropped"], first:4) {
              __typename kbId headline ... on NoteNode { path } } }`
};
const reads = await Promise.allSettled(Object.values(queries).map(query => rzm.ontologyQuery({query})));
return reads.map((x, i) => {
  const mode = Object.keys(queries)[i];
  if (x.status === "rejected") return { mode, ok:false, reason:String(x.reason) };
  const r = x.value, p = r.payload ?? {};
  return { mode, ok:r.ok && !p.errors?.length, rows:p.data, coverage:p.extensions,
    warnings:p.extensions?.warnings, errors:p.errors, failure:r.ok ? undefined : [r.diagnostic, r.stderr] };
});
JS
```

To continue within the script, join claim `subjectIds` to item `kbId` values. Trace the matching steps (§1). Do not discard unmatched leads when a synonym or disconnected edge could explain the gap. Preserve failed reads and label lexical-only recall.

### One-hop graph neighborhood & `localGraph` on a structured `RECORD`

```graphql
query RecordNeighborhood {
  kbClaim(filters: [{ field: "kbId", op: eq, value: "clm-intake-gap" }], first: 1) {
    kbId headline predicate status
    neighborhood(direction: BOTH, first: 50) {
      truncated
      nodes {
        __typename
        ... on KbEndpoint { kbId }
        ... on Node { title ref { ref notePath } }
      }
      edges {
        direction
        relation
        source { notePath typeName }
        target { notePath typeName }
      }
    }
    localGraph(nodeLimit: 40, edgeLimit: 80) {
      truncated
      nodes { id nodeKind typeName notePath title }
      edges { source target kind relation }
    }
  }
}
```

### Logical data model, transitions, and verification checks together

```graphql
query DataBehaviorChecks {
  attributes: kbAttribute(filters: [{ field: "ownerIds", op: in, values: ["order", "customer"] }], first: 50) {
    kbId name dataType cardinality keyRole nullable sourceSystems sourceColumns
    owner { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    referencesEntity { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
  transitions: kbTransition(first: 50) {
    kbId transitionKind name guard effect
    behavior { kbId name }
    fromState { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    event { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    toState { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    enforces { kbId title severity }
  }
  checks: kbCheck(filters: [{ field: "evalStatus", op: neq, value: "passing" }], first: 50) {
    kbId checkKind title evalStatus latestRun verifiedCommit formalSpecRef codeRefs
    subjects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    verifies { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
}
```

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

Answer in chat by default. When authorized to save synthesis, store it as a Markdown `Artifact` under `artifacts/inquiries/<slug>.md`:

```yaml
---
id: art-inq-<slug>
name: "<Descriptive title>"
headline: "<One-line takeaway>"
artifactType: inquiry
status: draft
products: [<slug-or-star>]
---
```

Include a **Scope & Coverage** block (product scope, recall mode, truncation state), separate **Authored Evidence** from **Computed Checks** and **Open Gaps**, and cite exact `kbId`s and verified `passageLocator`s. Use `references/model.md` for a new sourced claim and `references/curate.md` for supersession. Validate the changed records and repeat the inquiry to check the evidence path.

## 6. Who Owes What: Open and Overdue Follow-ups

For "what's owed", "what's overdue", "what does Sam owe", or meeting prep, read `KbClaim` records of kind `follow-up` (shape in `references/model.md`). `KbClaim` exposes `owner` (with each owner's `organization`), `due`, `when`, `status`, and `closedOn`, so one query answers it. Overdue is computed here (the owed date before today, `status: open`, where "today" and "this-week" promises are owed that day and that week's Friday); no record stores it. Optional inputs: `owner` (actor ID), `product` (slug), `today` (ISO date).

```bash
rzm agent code execute --input '{"owner":"act-sam-lee"}' <<'JS'
const args = input?.input ?? input ?? {};
const today = args.today ?? new Date().toLocaleDateString("en-CA"); // local YYYY-MM-DD
const owner = args.owner ? `, {field: "ownerIds", op: eq, value: ${JSON.stringify(args.owner)}}` : "";
const r = await rzm.ontologyQuery({ query: `{
  kbClaim(first: 50, filters: [{field:"kind", op:eq, value:"follow-up"}, {field:"status", op:eq, value:"open"}${owner}]) {
    kbId headline status due when validFrom ownerIds subjectIds products provenanceSource passageLocator ref { notePath }
    owner { name organization { name } }
  }
}` });
if (!r.ok || r.payload?.errors?.length) throw new Error(r.payload?.errors?.[0]?.message ?? r.stderr ?? "query failed");
const coverage = r.payload.extensions?.typedRoots?.kbClaim;
const warnings = r.payload.extensions?.warnings;
const gap = coverage?.status === "complete" ? undefined : "Page or narrow before listing all follow-ups";
// A record under products/<slug>/model/ belongs to that product; "today" and "this-week" are owed
// that day and that week's Friday.
const scope = (c) => { const m = /^products\/([^/]+)\/model\//.exec(c.ref?.notePath ?? ""); return m ? [m[1]] : (c.products ?? []); };
const friday = (iso) => { const d = new Date(`${iso}T12:00:00`), day = d.getDay(); d.setDate(d.getDate() + (day === 6 ? 6 : day === 0 ? 5 : 5 - day)); return d.toLocaleDateString("en-CA"); };
const owed = (c) => c.due ?? (c.validFrom && c.when === "today" ? c.validFrom : c.validFrom && c.when === "this-week" ? friday(c.validFrom) : undefined);
const open = r.payload.data.kbClaim
  .filter((c) => !args.product || scope(c).some((p) => p === "*" || p === args.product))
  .map((c) => ({ ...c, owedBy: owed(c) }));
const row = (c) => ({ id: c.kbId, path: c.ref.notePath, status: c.status, validFrom: c.validFrom, headline: c.headline, owner: (c.owner ?? []).map((o) => [o.name, o.organization?.name].filter(Boolean).join(", ")), owedBy: c.owedBy ?? c.when ?? "unspecified", inferred: !c.due && !!c.owedBy, subjects: c.subjectIds, source: c.provenanceSource, locator: c.passageLocator });
return {
  today, coverage, warnings, gap,
  overdue: open.filter((c) => c.owedBy && c.owedBy < today).map(row),
  upcoming: open.filter((c) => c.owedBy && c.owedBy >= today).sort((a, b) => a.owedBy.localeCompare(b.owedBy)).map(row),
  undated: open.filter((c) => !c.owedBy).map(row),
};
JS
```

For a long Source, keep dated passages about the exact item, including earlier unresolved prerequisites and citations alongside later updates. A newer paragraph about another task cannot resolve this one. For a register, report "open in the KB" as of the selected date. For "should we send this again?", narrow to the relevant owner and deliverable. Before returning, trace each distinct follow-up ID (§1). A `direct` claim in `incoming` with the predicate `resolves` names what closed it. Read that passage. Check later Sources for the same deliverable and recipient if the link is missing or stale. A plan or draft proves intent. A dated sent message can establish dispatch even while the follow-up is open. Report receipt separately. If the decisive source is inaccessible, leave delivery unknown. A read never closes a record or sends a message.

## 7. Area and Neighborhood reads

Broad or dense-Concept questions should not start with dozens of raw assertions. Climb down only as far as the question needs; each rung is one fast read-only call. These reads cover every product, so use §1 instead when one is selected. All three reads below are inquiry only: never run `areas.mjs`, `neighborhoods.mjs`, `triage.mjs`, `assertions.mjs`, or `verify-quotes.mjs` to answer a question.

| Altitude | When | One call |
| --- | --- | --- |
| **1. Regions (`Area`)** | Whole-KB orientation, "what do we know about…", multi-domain questions | `rzm agent code execute --input '{}' < .rhizome/modules/kb/scripts/reads/areas.js` (regions, live counts, summaries, staleness; `references/areas.md`) |
| **2. Dense cities (`Neighborhood`)** | The question centers on one `Concept` with many assertions, or a search hit lands in `neighborhoods/` | `rzm agent code execute --input '{"concept": "concepts/<slug>.md"}' < .rhizome/modules/kb/scripts/reads/neighborhoods.js` |
| **3. Targeted leaves** | Delta claims, unassigned claims, exact numbers, quotes, stakeholder briefs | Inline drill-down below, then [investigate](investigate.md) for anything outside the Concept |

`reads/neighborhoods.js` returns, for the Concept, `split`, `eligibleCount`, the live `unassignedCount` (with `unassigned` headlines when 30 or fewer), and per neighborhood its `title`, cross-kind `summary` (facts, decisions, risks, and open questions together), compact `findings` (`text`, `ok`, `citationCount` by default so small cities stay inline under 6 KiB; pass `"includeCitations": true` for full per-finding `citations` objects), `summarizedAt`, `membershipUpdatedAt`, `membershipStale`, `memberCount`, `newSince`, `editedMembers`, `retiredMembers`, `newlyRestrictedMembers`, `failingFindings`, `restrictedCount`, `tooBig`, `clientWithheld`, and `fresh`. Pass `"audience": "client"` for client-facing answers. When `split` is `false` the Concept has no neighborhoods: go to Altitude 3 or §1 directly. To find which neighborhood covers a topic across the KB, query `neighborhood(semantic: ["<topic>"], first: 10) { path title concept { path } }`.

**Decide from the freshness flags:**

- **Answer from summaries** when the relevant neighborhoods have `fresh === true`, the Concept's `unassignedCount === 0`, and `clientWithheld === false`: for orientation or synthesis questions, answer from the summaries and cite the findings' verified member links directly. Skip extra Markdown bodies if the graph check agrees.
- **Fetch only the delta** when a relevant neighborhood is stale (`newSince > 0`, `editedMembers > 0`, `retiredMembers > 0`, `failingFindings > 0`, or `membershipStale` is `true`), when `unassignedCount > 0`, or when `clientWithheld` is `true`: read the new, edited, and unassigned claims with the drill-down below, and treat the stale summary as context, not evidence.
- **Always drill into leaves** for load-bearing numbers, verbatim quotes, and stakeholder briefs: read the one or two matching neighborhoods' members and open each cited claim's `provenanceSource` / `passageLocator` passage with `passages.js`.

**Altitude 3 drill-down (one call):** the read scripts share `neighborhoods-core.mjs`, so an inline script can load the same live city and return only the leaves you need, with selected passages. Adapt the Concept, neighborhood titles and paragraph terms to the question. Leave `want` empty for stale neighborhoods only.

```bash
rzm agent code execute <<'JS'
const { pathToFileURL } = await import("node:url");
const core = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/lib/neighborhoods-core.mjs`).href);
const gql = async (query) => {
  const r = await rzm.ontologyQuery({ query });
  if (!r.ok || r.payload?.errors?.length) throw new Error(r.payload?.errors?.[0]?.message ?? r.stderr ?? "query failed");
  return r.payload.data;
};
const concept = "concepts/clm.md", audience = "internal";
const want = new Set();
const city = await core.readConceptNeighborhoods(gql, concept, { audience });
const byPath = new Map(city.rows.map((r) => [r.path, r]));
const later = (t, s) => t && (!s || Date.parse(t) > Date.parse(s));
const pick = [];
for (const n of city.neighborhoods) {
  const zoom = want.size ? want.has(n.title) : !n.fresh;
  if (!zoom) continue;
  for (const p of n.memberPaths) {
    const r = byPath.get(p);
    if (!r) continue;
    if (want.size || n.membershipStale || n.failingFindings > 0 || n.clientWithheld || later(r.createdAt, n.summarizedAt) || later(r.updatedAt, n.summarizedAt)) {
      pick.push({ neighborhood: n.title, ...r });
    }
  }
}
for (const r of city.unassigned) pick.push({ neighborhood: null, ...r });
const eligible = pick.filter(r => audience !== "client" || !core.isRestricted(r));
const shown = [...new Map(eligible.map(r => [r.path, r])).values()].slice(0, 12);
const files = shown.length ? await rzm.files({ inputs: shown.map((r) => r.path), includeContent: true, dedupe: false, budgetChars: 9000 }) : null;
if (files && !files.ok) return files;
const entries = files?.payload?.files ?? [];
const body = new Map(entries.map(f => {
  const parts = f.content?.replace(/^---[\s\S]*?---\n/, "").trimEnd().split(/\r?\n\s*\r?\n/);
  const excerpts = parts?.filter((p, i) => i === 0 || i === parts.length - 1 || /intake|alert|pending|blocked|supersed|contradict/i.test(p));
  return [f.path, { excerpts, clipped: excerpts?.length < parts?.length }];
}));
return {
  concept, unassignedCount: city.unassignedCount,
  leaves: shown.map((r) => ({ neighborhood: r.neighborhood, kbId: r.kbId, path: r.path, kind: r.kind, confidence: r.confidence, headline: r.headline, ...body.get(r.path) })),
  omitted: pick.length - shown.length,
  missing: shown.map(r => r.path).filter(path => !body.has(path)),
  warnings: files?.payload?.warnings, remaining: files?.payload?.remaining,
  omissions: entries.filter(f => f.contentTruncated || f.contentOmittedReason || f.content == null)
    .map(({ path, contentTruncated, contentOmittedReason }) => ({ path, contentTruncated, contentOmittedReason })),
  truncatedFiles: (files?.payload?.remaining ?? 0) + (files?.payload?.files ?? []).filter((f) => f.contentTruncated || f.contentOmittedReason).length,
};
JS
```

Disclose missing paths, omissions, `omitted` (withheld, repeated or beyond the 12-leaf cap) and `truncatedFiles`. A summary is Agent-written text verified only for its citations: label it as a neighborhood summary, not authored truth, and never quote a `clientWithheld` summary to a client.
