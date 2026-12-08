# Inquire Across the Knowledge Graph

Use this reference to answer questions spanning primary evidence (`Source`, `Assertion`, `Concept`, `Artifact`) and structured YAML model records (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`, plus any Tier 2 `KbGraphRecord` types).

## 0. Progressive Disclosure Ladder: Pick the Altitude First

Broad or dense-Concept questions should not start with dozens of raw assertions. Climb down only as far as the question needs; each rung is one fast read-only call. All three reads below are inquiry only: never run `areas.mjs`, `neighborhoods.mjs`, `triage.mjs`, `assertions.mjs`, or `verify-quotes.mjs` to answer a question.

| Altitude | When | One call |
| --- | --- | --- |
| **1. Regions (`Area`)** | Whole-KB orientation, "what do we know about…", multi-domain questions | `rzm agent code execute --input '{}' < .rhizome/modules/kb/scripts/reads/areas.js` (regions, live counts, summaries, staleness; `references/areas.md`) |
| **2. Dense cities (`Neighborhood`)** | The question centers on one `Concept` with many assertions, or a search hit lands in `neighborhoods/` | `rzm agent code execute --input '{"concept": "concepts/<slug>.md"}' < .rhizome/modules/kb/scripts/reads/neighborhoods.js` |
| **3. Targeted leaves** | Delta claims, unassigned claims, exact numbers, quotes, stakeholder briefs | Inline drill-down below, then §1's golden pattern for anything outside the Concept |

`reads/neighborhoods.js` returns, for the Concept, `split`, `eligibleCount`, the live `unassignedCount` (with `unassigned` headlines when 30 or fewer), and per neighborhood its `title`, cross-kind `summary` (facts, decisions, risks, and open questions together), compact `findings` (`text`, `ok`, `citationCount` by default so small cities stay inline under 6 KiB; pass `"includeCitations": true` for full per-finding `citations` objects), `summarizedAt`, `membershipUpdatedAt`, `membershipStale`, `memberCount`, `newSince`, `editedMembers`, `retiredMembers`, `newlyRestrictedMembers`, `failingFindings`, `restrictedCount`, `tooBig`, `clientWithheld`, and `fresh`. Pass `"audience": "client"` for client-facing answers. When `split` is `false` the Concept has no neighborhoods: go to Altitude 3 or §1 directly. To find which neighborhood covers a topic across the KB, add `neighborhood(semantic: ["<topic>"], first: 10) { path title concept { path } }` to a §1 query.

**Decide from the freshness flags:**

- **Answer from summaries** when the relevant neighborhoods have `fresh === true`, the Concept's `unassignedCount === 0`, and `clientWithheld === false`: for orientation or synthesis questions, answer from the summaries and cite the findings' verified member links directly. No leaf fetch is needed.
- **Fetch only the delta** when a relevant neighborhood is stale (`newSince > 0`, `editedMembers > 0`, `retiredMembers > 0`, `failingFindings > 0`, or `membershipStale` is `true`), when `unassignedCount > 0`, or when `clientWithheld` is `true`: read the new, edited, and unassigned claims with the drill-down below, and treat the stale summary as context, not evidence.
- **Always drill into leaves** for load-bearing numbers, verbatim quotes, and stakeholder briefs: read the one or two matching neighborhoods' members and open each cited claim's `provenanceSource` / `passageLocator` passage via `rzm.files` (§1 Call 2).

**Altitude 3 drill-down (one call):** the read scripts share `neighborhoods-core.mjs`, so an inline script can load the same live city and return only the leaves you need, with bodies, under ~6 KB:

```bash
rzm agent code execute <<'JS'
const { pathToFileURL } = await import("node:url");
const core = await import(pathToFileURL(`${process.cwd()}/.rhizome/modules/kb/scripts/lib/neighborhoods-core.mjs`).href);
const gql = async (query) => {
  const r = await rzm.ontologyQuery({ query });
  if (!r.ok || r.payload?.errors?.length) throw new Error(r.payload?.errors?.[0]?.message ?? r.stderr ?? "query failed");
  return r.payload.data;
};
const concept = "concepts/clm.md", audience = "client";
const want = new Set([/* neighborhood titles to zoom into; empty = only stale ones */]);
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
const shown = pick.filter((r) => audience !== "client" || !core.isRestricted(r)).slice(0, 25);
const files = shown.length ? await rzm.files({ inputs: shown.map((r) => r.path), includeContent: true, dedupe: false, budgetChars: 9000 }) : null;
const body = new Map((files?.payload?.files ?? []).map((f) => [f.path, (f.content ?? "").replace(/^---[\s\S]*?---\n/, "").slice(0, 300)]));
return {
  concept, unassignedCount: city.unassignedCount,
  leaves: shown.map((r) => ({ neighborhood: r.neighborhood, kbId: r.kbId, path: r.path, kind: r.kind, confidence: r.confidence, headline: r.headline, excerpt: body.get(r.path) ?? null })),
  omitted: pick.length - shown.length,
  truncatedFiles: (files?.payload?.remaining ?? 0) + (files?.payload?.files ?? []).filter((f) => f.contentTruncated || f.contentOmittedReason).length,
};
JS
```

Disclose `omitted` (restricted leaves withheld from a client answer plus any past the 25-leaf cap) and `truncatedFiles`. A summary is Agent-written text verified only for its citations: label it as a neighborhood summary, not authored truth, and never quote a `clientWithheld` summary to a client.

## 1. Compose Your Own Query (Inline Code Mode First)

> **Runtime Quick-Facts**
> 1. **No session required for 1–2 reads:** Run `rzm agent code execute <<'JS'` directly without `--session-id`. Only start a session for multi-turn workflows using the exact command `rzm agent start --intent "<task>"`.
> 2. **Skip `rhizome/SKILL.md` and `code-mode.md` for standard inquiries** — everything needed for read-only Q&A is on this page.
> 3. **Strict ESM runtime:** `require()` is undefined inside `rzm agent code execute`; use the injected `rzm.*` methods (never `require('fs')`).
> 4. **Keep returned JSON under ~6 KB.** Harnesses cut shell stdout near 8 KB and drop its head, so `rzm agent code execute` writes a larger result to a file and prints `{ ok, spilled, outputFile, outputBytes, outputLines, summary, preserved, hint }` instead. `outputFile` holds the full execution envelope (`{ ok, result, timing, ... }`), so your script's return value lives under `.result` (for example, `jq '.result' <outputFile>`). Read `outputFile` by line range or query `.result` with `jq` rather than rerunning; `preserved` repeats `warnings`, `coverage`, `truncated`, `omitted`, `truncatedFiles`, and any `rzm.files` omissions. Pass `--inline` only when a program parses the whole result from stdout. Project compact fields (`kbId`, `headline`/`name`, `path`, `provenanceSource`, bounded excerpts) so most answers stay inline.

Use deterministic scripts (`thin-ice.js`, `workflow-audit.js`, `behavior-audit.js`, `invariant-coverage.js`, `kb-graph.mjs`) for repeatable audits and validated writes. For bespoke cross-layer questions, follow the **2-call "Query + Batch `rzm.files` → Optional Raw-Slice" golden pattern**:

### Call 1: Parallel `semantic:` query + batch `rzm.files` (no `--session-id` required)

Query `kbItem`, `kbClaim`, `assertion`, and `source` (`first: 10–15`), immediately batch-read the top 4–6 matched `sources/*.md` / `model/*.yaml` / `decisions.md` files in the **same** script via `rzm.files(...)`, and return compact projected rows + sliced prose under ~10 KB:

```bash
rzm agent code execute <<'JS'
const q = `{
  items: kbItem(semantic: ["failed intake silent drop"], first: 10) {
    kbId kind name summary status notePath
  }
  claims: kbClaim(semantic: ["failed intake silent drop"], filters: [{ field: "status", op: neq, value: "superseded" }, { field: "kind", op: neq, value: "relation" }], first: 15) {
    kbId kind headline statement status provenanceSource passageLocator notePath
  }
  assertions: assertion(semantic: ["failed intake silent drop"], first: 15) {
    kbId headline path provenanceSource provenanceLocator
  }
  sources: source(semantic: ["intake failure handling"], first: 10) {
    kbId headline path recordedDate
  }
}`;
const res = await rzm.ontologyQuery({ query: q }); // or rzm.queryRecipe({ op: "run", id: "<id>", inputs: { <k>: "<v>" } }); inspect fields via rzm.ontologyQuerySchema()
if (!res.ok || res.payload?.errors?.length) return res;
const d = res.payload.data ?? {};
const topPaths = [
  ...new Set([
    ...(d.sources ?? []).map(r => r.path),
    ...(d.assertions ?? []).map(r => r.path),
    ...(d.items ?? []).map(r => r.notePath),
    ...(d.claims ?? []).map(r => r.notePath),
    "decisions.md",
  ].filter(Boolean)),
].slice(0, 6);
const files = topPaths.length
  ? await rzm.files({ inputs: topPaths, includeContent: true, dedupe: false, budgetChars: 10000 })
  : null;
const prose = Object.fromEntries(
  (files?.payload?.files ?? []).map(f => [f.path, (f.content ?? "").slice(0, 900)]),
);
const meta = res.payload.extensions?.typedRoots ?? {};
return {
  items: (d.items ?? []).map(i => ({ kbId: i.kbId, kind: i.kind, name: i.name, status: i.status, notePath: i.notePath, summary: (i.summary ?? "").slice(0, 180) })),
  claims: (d.claims ?? []).map(c => ({ kbId: c.kbId, kind: c.kind, headline: c.headline, status: c.status, provenanceSource: c.provenanceSource, passageLocator: c.passageLocator, notePath: c.notePath })),
  assertions: (d.assertions ?? []).map(a => ({ kbId: a.kbId, headline: a.headline, path: a.path, provenanceSource: a.provenanceSource, provenanceLocator: a.provenanceLocator, excerpt: (prose[a.path] ?? "").slice(0, 400) || null })),
  sources: (d.sources ?? []).map(s => ({ kbId: s.kbId, headline: s.headline, path: s.path, recordedDate: s.recordedDate })),
  excerpts: Object.fromEntries(Object.entries(prose).filter(([p]) => !p.startsWith("assertions/"))),
  coverage: Object.fromEntries(Object.entries(meta).map(([k, v]) => [k, { status: v?.status, count: (d[k] ?? []).length }])),
  truncated: Object.values(meta).some(m => m?.hasMore || m?.nextOffset > 0 || m?.status === "unknown_candidate_bound"),
};
JS
```

**Semantic inquiry signal-to-noise & `hasMore`:**
- **Exclude `kind: "relation"` during semantic `kbClaim` search** (as above) unless specifically tracing edges: `kind: "relation"` records reify graph edges (typically without `provenanceSource`) and crowd out substantive claims in top-K semantic results.
- **Interpret `hasMore: true` on `semantic:` queries accurately:** on a ranked `semantic:` query, `hasMore: true` simply means additional lower-ranked matches exist past `first:`; it is not a failed or incomplete scan. When checking exhaustive absence or exact membership, use exact `filters:` or `text:` instead of relying on ranked `semantic:` pagination.
- **Phrase the question two or three ways** in each `semantic:` array, including one specific phrasing in the words the source likely used ("renewal budget packages due after the award letter", not only "biggest pain points"). A broad phrasing alone can miss the one record that answers it.
- **Names, acronyms, and quoted phrases need exact lanes.** `semantic:` is weak for a person or an acronym. Query the actor (`kbItem(text: "<name>", filters: [{ field: "kind", op: in, values: ["actor"] }])`), the claims that mention it (`kbClaim(text: "<name>")`) and the ones the person said (a `provenanceSpeaker` filter), and `assertion(text: "<name>")`. Grep assertion headlines and speakers only to add to those.
- **Lists from a meeting.** For "what were the N things X said", read the cited raw passage (Call 2). A summary or a semantic hit can drop an item.

### Call 2 (optional): Verify a specific claim, resolve a citation, or slice a raw transcript

- **Verify a specific claim or resolve a citation:** run `node .rhizome/modules/kb/scripts/kb-graph.mjs cite --source <provenanceSource> --locator <passageLocator>` (or `rzm kb kb-graph --command cite --source <provenanceSource> --locator <passageLocator>`). It deterministically resolves `(provenanceSource, passageLocator)`—including multi-file locators such as `2::L108`—to the exact `sources/_raw/` file path, line range, excerpt, and `quote_hash`. Do not confuse `sources/` Markdown Source metadata notes with `sources/_raw/` raw transcripts that `passageLocator` indexes into.
- **Slice a known raw file in code mode:** only run a second call when you need verbatim wording from `sources/_raw/...` referenced by Call 1; request a budget large enough to cover the target line window, slice just the exact lines so stdout stays small, and check `contentTruncated` / `contentOmittedReason` / `lines.length < end` before treating the excerpt as complete (fall back to `kb-graph.mjs cite` for oversized raw files or multi-file locators):

```bash
rzm agent code execute <<'JS'
const path = "sources/_raw/2026-03-10-intake-review.txt";
const start = 115, end = 145;
const files = await rzm.files({ inputs: [path], includeContent: true, dedupe: false, budgetChars: 120000 });
const f = files?.payload?.files?.[0];
const lines = (f?.content ?? "").split(/\r?\n/);
const contentTruncated = Boolean(f?.contentTruncated);
const contentOmittedReason = f?.contentOmittedReason ?? null;
const incomplete = !f || contentTruncated || Boolean(contentOmittedReason) || lines.length < end;
return {
  path,
  lines: lines.slice(start - 1, end).map((text, i) => `${start + i}: ${text}`),
  totalLinesRead: lines.length,
  incomplete,
  contentTruncated,
  contentOmittedReason,
};
JS
```

Add `neighborhood(direction: BOTH, first: 15) { truncated edges { direction relation target { notePath typeName } } }` or `localGraph(nodeLimit: 40, edgeLimit: 80)` when you need graph topology (noting that `localGraph` uses its own selection shape—`nodes { ... } edges { source target relation }` with scalar IDs rather than nested `target { notePath }`, see §3 below).

**File-reading pitfalls to remember:**
- **GraphQL cannot return Markdown note bodies.** `assertion` and `source` expose metadata fields (`headline`, `abstract` on `Source`/`Concept`/`Artifact`); always batch-read bodies for top candidate paths via `rzm.files(...)`.
- **`rzm.files` deduplicates per session by default.** When running inside a session where an earlier script projected away a body you now need, pass `dedupe: false` so `contentOmittedReason: "deduped"` is not mistaken for an empty file.
- **Omissions are silent.** Check every file's `contentOmittedReason` and `contentTruncated`, and the payload's `remaining`, before answering; a withheld or truncated body is not an empty one. A spilled result lists them under `preserved.fileOmissions`.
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
4. **Custom GraphQL queries:** Compose typed queries below. Always hydrate `KbEndpoint` relations with inline fragments (`... on KbEndpoint { kbId } ... on Node { title ref { ref notePath } }`) and use lowercase `FieldFilterOperator` values (`eq`, `in`, `contains`, `neq`, `exists`).
5. **Zero-Rhizome standalone Node fallback:** When `rzm` is absent or unavailable, query and traverse `model/**/*.yaml` and Markdown spine files directly:
   ```bash
   node .rhizome/modules/kb/scripts/kb-graph.mjs query --text "silent drop" --type KbClaim
   node .rhizome/modules/kb/scripts/kb-graph.mjs traverse --id=FIN-R01 --hops 2 --direction both
   ```
   Disclose that semantic retrieval and Rhizome index validation were skipped in standalone mode.

## 3. Validated Cross-Layer GraphQL Queries

> **Warning:** `text:` performs exact lexical matching and misses paraphrases or synonyms. Prefer `semantic:` for conceptual recall, and use `filters:` (e.g., `{ field: "kbId", op: eq, value: "..." }`) for exact ID or enum lookups.

### Hybrid `semantic:` + `text:` search across YAML `RECORD`s and Markdown `KbEvidence`

```graphql
query CrossLayerInquiry {
  semanticClaims: kbClaim(semantic: ["failed intake silently dropped"], first: 25) {
    kbId kind subkind headline statement predicate status confidence severity products notePath
    provenanceSource passageLocator provenanceQuoteHash
    subjects { __typename ... on KbEndpoint { kbId } ... on Node { title ref { ref notePath } } }
    objects { __typename ... on KbEndpoint { kbId } ... on Node { title ref { ref notePath } } }
    evidence { __typename ... on KbEndpoint { kbId } ... on Node { title ref { ref notePath } } }
  }
  exactClaims: kbClaim(text: "silent drop", first: 25) {
    kbId kind headline status provenanceSource passageLocator notePath
  }
  rules: kbRule(semantic: ["failed intake dead letter invariant"], first: 20) {
    kbId ruleKind title severity condition action appliesToSurfaceKinds products notePath
    appliesTo { __typename ... on KbEndpoint { kbId } ... on Node { title ref { ref notePath } } }
  }
  items: kbItem(text: "intake", first: 20) {
    kbId kind subkind name summary surfaceKind status actor order codeRefs products notePath
    enforces { kbId title severity }
  }
  spine: kbEvidence(semantic: ["failed intake handling"], first: 20) {
    __typename
    ... on KbEvidence { kbId headline products }
    ... on NoteNode { path title resolvedType ref { notePath } }
  }
}
```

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
- **Never run `verify-quotes.mjs` during read-only Q&A.** Cite existing `provenanceSource`/`passageLocator` fields and read raw passages via `rzm.files` when quoting verbatim (reserve `verify-quotes.mjs --strict` for `ingest`, `model`, and `challenge` audits).
- **Label every layer explicitly:**
  - *Authored records:* cite exact `kbId` and `notePath`, plus `provenanceSource` + `passageLocator` + `quote_hash` status.
  - *Deterministic checks:* name the script or rule code (e.g., `UNCOVERED_INVARIANT`, `DUPLICATE_ORIGIN_INFLATION`).
  - *Missing / truncated scope:* if any query returned `first` rows (`claims.length === 25`, `neighborhood.truncated === true`), state that the read was bounded and do not claim exhaustive absence.
- **Count distinct origins, not repeated claims.** Five `KbClaim`s extracted from one transcript count as **1** independent origin, not 5 corroborations.
- **Lead with active decided approaches when planning work.** When a question asks "what should we build or do next?", read active `KbClaim(kind: "decision")` records first and load `references/steer.md` to weigh risks, opportunities, and the cheapest effective definition strategy.

## 5. Saving Durable Inquiry Narratives

When an inquiry produces synthesis worth keeping (architecture investigation, risk review, migration impact report), save it as a Markdown `Artifact` under `artifacts/inquiries/<slug>.md`:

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

Include a **Scope & Coverage** block (product scope, recall mode, truncation state), separate **Authored Evidence** from **Computed Checks** and **Open Gaps**, and cite exact `kbId`s and verified `passageLocator`s.

## 6. Who Owes What: Open and Overdue Follow-ups

For "what's owed", "what's overdue", "what does Sam owe", or meeting prep, read `KbClaim(kind: "follow-up")` records (shape in `references/model.md`). `KbClaim` exposes `owner` (with each owner's `organization`), `due`, `when`, `status`, and `closedOn`, so one query answers it. Overdue is computed here (the owed date before today, `status: open`, where "today" and "this-week" promises are owed that day and that week's Friday); no record stores it. Optional inputs: `owner` (actor ID), `product` (slug), `today` (ISO date).

```bash
rzm agent code execute --input '{"owner":"act-sam-lee"}' <<'JS'
const args = input?.input ?? input ?? {};
const today = args.today ?? new Date().toLocaleDateString("en-CA"); // local YYYY-MM-DD
const r = await rzm.ontologyQuery({ query: `{
  kbClaim(first: 2000, filters: [{ field: "kind", op: in, values: ["follow-up"] }, { field: "status", op: in, values: ["open"] }]) {
    kbId headline due when validFrom ownerIds subjectIds products provenanceSource passageLocator ref { notePath }
    owner { name organization { name } }
  }
}` });
if (!r.ok || r.payload?.errors?.length) throw new Error(r.payload?.errors?.[0]?.message ?? r.stderr ?? "query failed");
if (r.payload.extensions?.typedRoots?.kbClaim?.hasMore) throw new Error("more than 2000 open follow-ups: page with offset");
// A record under products/<slug>/model/ belongs to that product; "today" and "this-week" are owed
// that day and that week's Friday.
const scope = (c) => { const m = /^products\/([^/]+)\/model\//.exec(c.ref?.notePath ?? ""); return m ? [m[1]] : (c.products ?? []); };
const friday = (iso) => { const d = new Date(`${iso}T12:00:00`), day = d.getDay(); d.setDate(d.getDate() + (day === 6 ? 6 : day === 0 ? 5 : 5 - day)); return d.toLocaleDateString("en-CA"); };
const owed = (c) => c.due ?? (c.validFrom && c.when === "today" ? c.validFrom : c.validFrom && c.when === "this-week" ? friday(c.validFrom) : undefined);
const open = r.payload.data.kbClaim
  .filter((c) => !args.owner || (c.ownerIds ?? []).includes(args.owner))
  .filter((c) => !args.product || scope(c).some((p) => p === "*" || p === args.product))
  .map((c) => ({ ...c, owedBy: owed(c) }));
const row = (c) => ({ id: c.kbId, headline: c.headline, owner: (c.owner ?? []).map((o) => [o.name, o.organization?.name].filter(Boolean).join(", ")), owedBy: c.owedBy ?? c.when ?? "unspecified", inferred: !c.due && !!c.owedBy, subjects: c.subjectIds, source: c.provenanceSource, locator: c.passageLocator });
return {
  today,
  overdue: open.filter((c) => c.owedBy && c.owedBy < today).map(row),
  upcoming: open.filter((c) => c.owedBy && c.owedBy >= today).sort((a, b) => a.owedBy.localeCompare(b.owedBy)).map(row),
  undated: open.filter((c) => !c.owedBy).map(row),
};
JS
```

Before calling one overdue in an answer, check the later Sources for evidence it was done that nobody has recorded yet, and say "open in the KB" rather than "not done". List recently closed ones with the same query filtered to `status` `done`, and follow each one's `resolves` relation to the closing passage.
