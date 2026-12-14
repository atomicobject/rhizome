# Inquire Across the Knowledge Graph

Use this reference to answer questions spanning primary evidence (`Source`, `Assertion`, `Concept`, `Artifact`) and structured YAML model records (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`, plus any Tier 2 `KbGraphRecord` types).

Establish the product, audience and time period. For a client, use the audience-filtered reads with `"audience":"client"` and the selected product. If filtering is incomplete, withhold uncertain material including IDs, excerpts and diagnostics. The inline examples below assume an authorized internal, single-product scope.

For a known ID or focused question, go to §1. For a briefing, explain the workflow, what changed, what constrains it and the unresolved decision. Use §0 for the map and check relevant items and claims (§1) before answering.

## 0. Progressive Disclosure Ladder: Pick the Altitude First

For broad questions, use [Area and Neighborhood reads](#7-area-and-neighborhood-reads) before opening individual assertions. Skip that survey for a known step.

## 1. Compose Your Own Query (Inline Code Mode First)

> **Runtime Quick-Facts**
> 1. Use inline `rzm agent code execute <<'JS'` with top-level `await`, dynamic `import()` and a JSON return value. No `require()`.
> 2. Skip session setup for 1–2 stateless reads. Reuse a session for continuing work or deduplication.
> 3. Check every operation's `ok`, errors, warnings and coverage. For files compare requested and returned paths, per-file `contentOmittedReason` and `contentTruncated`, and batch `remaining`.
> 4. 6 KiB fits inline. Keep a larger result if it avoids a follow-up. On spill read the needed `.result` from `outputFile` once. Use the `rhizome` skill for unfamiliar mechanics.

### Call 1: What happened at step F06, and is it fixed?

Change `step` and the fields that decide the answer. This internal, single-product example assumes a trusted installed KB reader, unique source keys, Source notes in `sources/` and small raw text files. Adapt the path selector to the actual layout. It keeps both reports and checks in one execution. Omit the checks or raw reads when the question only needs graph status. For a client, use the audience-filtered route above. Never execute untrusted project code.

Use an exact ID when known. For a topic, discover likely items and claims with §3 first. Feed selected IDs into the same script when the next question is predictable. Group compatible roots. If optional semantic discovery might fail, keep it in a separate operation with `Promise.allSettled` and check each outcome. Preserve exact evidence on failure.

```bash
rzm agent code execute <<'JS'
const step = "F06";
const coverage = [];
async function read(query, variables) {
  const r = await rzm.ontologyQuery({ query, variables }).catch(e => ({ ok: false, stderr: String(e) }));
  const p = r.payload ?? {};
  const ok = r.ok && !p.errors?.length;
  coverage.push({ ...p.extensions, ok, errors: p.errors, warnings: p.warnings ?? p.extensions?.warnings,
    failure: ok ? undefined : [r.diagnostic, r.stderr] });
  return { ok, data: p.data ?? {} };
}
const first = await read(`query Trace($step: String!) {
  items: kbItem(first: 2, filters: [{field:"kbId", op:eq, value:$step}]) {
    kbId name notePath products
  }
  claims: kbClaim(first: 6, filters: [{field:"subjectIds", op:eq, value:$step}]) {
    ref { ref } kbId headline subjectIds kind status predicate validFrom validUntil notePath provenanceSpeaker
    objectIds evidenceIds provenanceSource passageLocator provenanceQuoteHash
    objects(first: 3) { __typename ... on KbEndpoint { kbId } ... on NoteNode { path } ... on KbRule { title severity } }
    evidence(first: 2) { __typename ... on KbEndpoint { kbId } ... on NoteNode { path } ... on Source { sourcePaths recordedDate headline } }
  }
}`, { step });
const { items = [], claims = [] } = first.data;
if (!first.ok || items.length !== 1)
  return { coverage, partial: first.data, gap: "Resolve step identity or query failure" };
const ids = [...new Set(claims.map(c => c.kbId).filter(Boolean))];
if (!ids.length) return { items, claims, coverage, gap: "No claim IDs to trace. Check the step directly for verification." };
const targets = [...new Set([step, ...ids, ...claims.flatMap(c => c.objectIds ?? [])])];
const next = await read(`query Responses($ids: [String!]!, $targets: [String!]!) {
  checks: kbCheck(first: 6, filters: [{field:"subjectIds", op:in, values:$targets}]) {
    kbId subjectIds latestRun verifiedCommit evalStatus notePath
  }
  verification: kbCheck(first: 6, filters: [{field:"verifiesIds", op:in, values:$targets}]) {
    kbId verifiesIds latestRun verifiedCommit evalStatus notePath
  }
  incoming: kbClaim(first: 6, filters: [{field:"objectIds", op:in, values:$ids}]) {
    kbId subjectIds objectIds headline predicate status validFrom validUntil notePath provenanceSource passageLocator
    subjects(first: 3) {
      __typename ... on Node { ref { ref } } ... on KbEndpoint { kbId }
      ... on NoteNode { path }
      ... on Source { sourcePaths recordedDate headline }
      ... on KbClaim { headline status validFrom validUntil notePath provenanceSource passageLocator provenanceSpeaker }
      ... on Assertion { headline status validFrom validUntil provenanceSource provenanceLocator provenanceSpeaker }
    }
  }
}`, { ids, targets });
const gaps = [];
const incoming = next?.data.incoming ?? [];
for (const c of [...claims, ...incoming]) {
  for (const [field, keys] of [["objects", c.objectIds], ["evidence", c.evidenceIds], ["subjects", c.subjectIds]]) {
    if (!(field in c)) continue;
    const rows = (c[field] ?? []).filter(Boolean);
    const unresolved = (keys ?? []).filter(id => rows.filter(r =>
      r.kbId === id || r.path?.split("/").pop().replace(/\.md$/, "") === id).length !== 1);
    if (unresolved.length || rows.length !== (keys?.length ?? 0))
      gaps.push({ claim: c.kbId, field, returned: rows.length, expected: keys?.length ?? 0, unresolved });
  }
}
const seen = new Set(claims.map(c => c.ref?.ref).filter(Boolean));
const linked = [];
for (const { subjects } of incoming) {
  for (const row of subjects ?? []) {
    const ref = row?.ref?.ref;
    if (row && (!ref || !seen.has(ref))) {
      linked.push(row);
      if (ref) seen.add(ref);
    }
  }
}
const evidence = [...claims.flatMap(c => c.evidence ?? []), ...linked];
const sources = new Map(evidence.filter(s => s?.__typename === "Source").map(s => [s.path, s]));
const cited = [...claims, ...linked, ...incoming].filter(c => c.provenanceSource);
const find = key => [...sources.values()].filter(s => s.kbId === key || s.path === key || s.path.split("/").pop() === key + ".md");
const missing = [...new Set(cited.map(c => c.provenanceSource).filter(key => !find(key).length))];
if (missing.length) {
  const paths = missing.map(key => key.endsWith(".md") ? key : "sources/" + key + ".md");
  const more = await read(`query Sources($ids: [String!]!, $paths: [String!]!) {
    byId: source(first: 8, filters: [{field:"kbId", op:in, values:$ids}]) { path kbId sourcePaths }
    byPath: source(first: 8, filters: [{field:"notePath", op:in, values:$paths}]) { path kbId sourcePaths }
  }`, { ids: missing, paths });
  if (more.ok) for (const s of [...more.data.byId, ...more.data.byPath]) sources.set(s.path, s);
}
const citations = cited.map(c => {
  const source = c.provenanceSource, locator = c.passageLocator ?? c.provenanceLocator;
  const matches = find(source);
  const paths = matches.length === 1 ? matches[0].sourcePaths : [];
  const line = /^L([1-9]\d*)$/.exec(locator)?.[1];
  return { claim: c.kbId, source, locator, line: Number(line) || null, path: paths?.length === 1 ? paths[0] : null };
});
const paths = [...new Set(citations.filter(c => c.line && c.path?.startsWith("sources/_raw/")).map(c => c.path))].slice(0, 3);
const { pathToFileURL } = await import("node:url");
const reader = paths.length ? await import(pathToFileURL(process.cwd() + "/.rhizome/modules/kb/scripts/read-evidence.mjs").href).catch(() => null) : null;
const raw = new Map(await Promise.all(paths.map(async path => {
  try {
    if (!reader) return [path, null];
    const { content } = await reader.readEvidence(process.cwd(), path);
    return [path, content.split(/\r?\n/)];
  } catch { return [path, null]; }
})));
const passages = citations.map(c => {
  const text = c.line && raw.get(c.path)?.[c.line - 1];
  return text?.trim() ? { ...c, text } : { ...c, gap: "Resolve the source, file and line before quoting" };
});
return { items, claims, incoming: incoming.map(({ subjects, ...edge }) => edge), linked, coverage, gaps,
  checks: next.data.checks, verification: next.data.verification, passages };
JS
```

The raw reader loads each selected file once. For large files use targeted line reads. For ambiguous sources, missing paths, complex locators or quote hash verification, use the resolver below. Cite a returned passage by its raw path and line. Cite a graph statement by note path and record ID. An omitted edge warrants another read when it could change the answer or the user needs the complete set. Avoid rereading raw files for line numbers. Compare check IDs across both aliases before counting. A failed or capped check query leaves verification unknown.

A complete root can have incomplete nested lists. Resolve any relevant `gaps` using the authored IDs or increase just that claim's nested limit. Match IDs or source file stems, never array positions. Keep relation claims for this trace. Check incoming `challenges`, `contradicts`, `resolves` and `supersedes` edges, dates and original passages. Join incoming `subjectIds` to `linked` or the original claims by unique `kbId` or file stem. A missing ID or ambiguous match needs resolution. Check each replacement’s status, effective dates and source as of the question. Follow another hop only if a challenge, stale record or superseded replacement could change the conclusion. For “is it fixed?”, also check `kbCheck` records for the step, traced claims and rules, their `latestRun` and `verifiedCommit`. A proposed fix cannot establish current behavior. Stop when the evidence answers the question. Otherwise name the missing observation.

For a count by status, add `groupCounts(type:"KbClaim", by:[{field:"status"}], filters:[{field:"subjectIds",op:eq,value:$step}], first:8) { total groups { values count } truncated }` to Trace. Check the grouping and truncation. For a larger join, page narrow fields, deduplicate IDs, compute before sampling and retain examples of counterevidence. `kb-workflow-trace` caps steps and claims at 200 each. Join by parent and subject before counting.

**Semantic inquiry signal-to-noise & `hasMore`:**
- **Exclude `kind: "relation"` during semantic `kbClaim` search** unless specifically tracing edges: `kind: "relation"` records reify graph edges (typically without `provenanceSource`) and crowd out substantive claims in top-K semantic results.
- A ranked tail permits a supported example. To prove absence or completeness, query exact membership. Read `extensions.typedRoots` per alias. Follow `nextOffset` for capped pages, probe `unknown_page_bound`, and narrow `unknown_candidate_bound`. Check nested truncation separately. Disclose incomplete coverage and abstain from unsupported totals. On unavailable semantics, label lexical fallback and its limits.
- **Phrase the question two or three ways** in each `semantic:` array, including one specific phrasing in the words the source likely used ("renewal budget packages due after the award letter", not only "biggest pain points"). A broad phrasing alone can miss the one record that answers it.
- **Names, acronyms, and quoted phrases need exact lanes.** `semantic:` is weak for a person or an acronym. Query the actor (`kbItem(text: "<name>", filters: [{ field: "kind", op: in, values: ["actor"] }])`), the claims that mention it (`kbClaim(text: "<name>")`) and the ones the person said (a `provenanceSpeaker` filter), and `assertion(text: "<name>")`. Grep assertion headlines and speakers only to add to those.
- **Lists from a meeting.** For "what were the N things X said", read the cited raw passage (Call 2). A summary or a semantic hit can drop an item.

### Call 2 (optional): Resolve a remaining citation gap

- **Verify a specific claim or resolve a citation:** run `node .rhizome/modules/kb/scripts/kb-graph.mjs cite --source <provenanceSource> --locator <passageLocator>` (or `rzm kb kb-graph --command cite --source <provenanceSource> --locator <passageLocator>`). Inspect the returned path, range, excerpt and `quote_hash` even on success. A missing raw path can yield an empty excerpt from the Source note. For multi-file locators such as `2::L108`, verify which file supplied the passage.
- A raw text path can be absent from `rzm.files` even when its Source note is indexed. For the single-line case, use the check above in the original execution. For line ranges verify the whole window and preserve original line numbers. Carry through missing or unreadable files as gaps.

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

To continue within the script, join claim `subjectIds` to item `kbId` values. Feed matching steps into §1 with an `in` filter. Do not discard unmatched leads when a synonym or disconnected edge could explain the gap. Preserve failed reads and label lexical-only recall.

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

For a long Source, keep dated passages about the exact item, including earlier unresolved prerequisites and citations alongside later updates. A newer paragraph about another task cannot resolve this one. For a register, report "open in the KB" as of the selected date. For "should we send this again?", narrow to the relevant owner and deliverable. Before returning, adapt §1's Responses query with distinct follow-up IDs as `ids`. Match `resolves` by `objectIds` and read its subject's cited passage. Check later Sources for the same deliverable and recipient if the link is missing or stale. A plan or draft proves intent. A dated sent message can establish dispatch even while the follow-up is open. Report receipt separately. If the decisive source is inaccessible, leave delivery unknown. A read never closes a record or sends a message.

## 7. Area and Neighborhood reads

Broad or dense-Concept questions should not start with dozens of raw assertions. Climb down only as far as the question needs; each rung is one fast read-only call. All three reads below are inquiry only: never run `areas.mjs`, `neighborhoods.mjs`, `triage.mjs`, `assertions.mjs`, or `verify-quotes.mjs` to answer a question.

| Altitude | When | One call |
| --- | --- | --- |
| **1. Regions (`Area`)** | Whole-KB orientation, "what do we know about…", multi-domain questions | `rzm agent code execute --input '{}' < .rhizome/modules/kb/scripts/reads/areas.js` (regions, live counts, summaries, staleness; `references/areas.md`) |
| **2. Dense cities (`Neighborhood`)** | The question centers on one `Concept` with many assertions, or a search hit lands in `neighborhoods/` | `rzm agent code execute --input '{"concept": "concepts/<slug>.md"}' < .rhizome/modules/kb/scripts/reads/neighborhoods.js` |
| **3. Targeted leaves** | Delta claims, unassigned claims, exact numbers, quotes, stakeholder briefs | Inline drill-down below, then §1's golden pattern for anything outside the Concept |

`reads/neighborhoods.js` returns, for the Concept, `split`, `eligibleCount`, the live `unassignedCount` (with `unassigned` headlines when 30 or fewer), and per neighborhood its `title`, cross-kind `summary` (facts, decisions, risks, and open questions together), compact `findings` (`text`, `ok`, `citationCount` by default so small cities stay inline under 6 KiB; pass `"includeCitations": true` for full per-finding `citations` objects), `summarizedAt`, `membershipUpdatedAt`, `membershipStale`, `memberCount`, `newSince`, `editedMembers`, `retiredMembers`, `newlyRestrictedMembers`, `failingFindings`, `restrictedCount`, `tooBig`, `clientWithheld`, and `fresh`. Pass `"audience": "client"` for client-facing answers. When `split` is `false` the Concept has no neighborhoods: go to Altitude 3 or §1 directly. To find which neighborhood covers a topic across the KB, add `neighborhood(semantic: ["<topic>"], first: 10) { path title concept { path } }` to a §1 query.

**Decide from the freshness flags:**

- **Answer from summaries** when the relevant neighborhoods have `fresh === true`, the Concept's `unassignedCount === 0`, and `clientWithheld === false`: for orientation or synthesis questions, answer from the summaries and cite the findings' verified member links directly. Skip extra Markdown bodies if the graph check agrees.
- **Fetch only the delta** when a relevant neighborhood is stale (`newSince > 0`, `editedMembers > 0`, `retiredMembers > 0`, `failingFindings > 0`, or `membershipStale` is `true`), when `unassignedCount > 0`, or when `clientWithheld` is `true`: read the new, edited, and unassigned claims with the drill-down below, and treat the stale summary as context, not evidence.
- **Always drill into leaves** for load-bearing numbers, verbatim quotes, and stakeholder briefs: read the one or two matching neighborhoods' members and open each cited claim's `provenanceSource` / `passageLocator` passage with the citation resolver (§1 Call 2).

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
