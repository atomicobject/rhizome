# Inquire Across the Knowledge Graph

Use this reference to answer questions spanning primary evidence (`Source`, `Assertion`, `Concept`, `Artifact`) and structured YAML model records (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`, plus any Tier 2 `KbGraphRecord` types).

## 1. Compose Your Own Query (Inline Code Mode First)

Use deterministic scripts (`thin-ice.js`, `workflow-audit.js`, `behavior-audit.js`, `invariant-coverage.js`, `kb-graph.mjs`) for repeatable audits and validated writes; for bespoke cross-layer questions, compose one short inline `rzm agent code execute <<'JS'` program so narrow retrieval, 1-hop hydration, and Markdown body reads finish in a single round-trip:

```bash
rzm agent code execute --session-id <id> <<'JS'
const q = `{
  claims: kbClaim(semantic: ["failed intake silent drop"], filters: [{ field: "status", op: neq, value: "superseded" }], first: 20) {
    aoId kind headline statement status provenanceSource passageLocator provenanceQuoteHash notePath
    subjects { __typename ... on KbEndpoint { aoId } ... on Node { title ref { notePath } } }
    neighborhood(direction: BOTH, first: 15) { truncated edges { direction relation target { notePath typeName } } }
  }
  assertions: assertion(semantic: ["failed intake silent drop"], first: 15) { aoId headline path provenanceSource }
  sources: source(semantic: ["intake failure handling"], first: 10) { aoId headline path recordedDate }
}`;
const res = await rzm.ontologyQuery({ query: q }); // or rzm.queryRecipe({ op: "run", id: "..." }); inspect fields via rzm.ontologyQuerySchema()
if (!res.ok || res.payload?.errors?.length) return res;
const d = res.payload.data ?? {};
const topPaths = [...new Set([...(d.assertions ?? []), ...(d.sources ?? [])].map(r => r.path).filter(Boolean))].slice(0, 6);
const files = topPaths.length ? await rzm.files({ inputs: topPaths, includeContent: true, dedupe: false, budgetChars: 12000 }) : null;
const prose = Object.fromEntries((files?.payload?.files ?? []).map(f => [f.path, (f.content ?? "").slice(0, 800)]));
const meta = res.payload.extensions?.typedRoots ?? {};
return {
  answerRows: { claims: d.claims ?? [], assertions: (d.assertions ?? []).map(a => ({ ...a, snippet: prose[a.path] ?? null })), sources: d.sources ?? [] },
  coverage: Object.fromEntries(Object.entries(meta).map(([k, v]) => [k, { status: v?.status, count: (d[k] ?? []).length }])),
  truncated: Object.values(meta).some(m => m?.hasMore || m?.nextOffset > 0 || m?.status === 'unknown_candidate_bound') || (d.claims ?? []).some(c => c.neighborhood?.truncated),
};
JS
```

Swap `neighborhood(...)` for `localGraph(nodeLimit: 40, edgeLimit: 80)` when you need multi-hop topology (noting that `localGraph` uses its own selection shape—`nodes { ... } edges { source target relation }` with scalar IDs rather than nested `target { notePath }`, see §3 below), and slice Markdown claim bodies in JS rather than issuing N sequential `read_file` calls.

**Three runtime facts agents trip on:**
- **GraphQL cannot return Markdown note bodies.** `assertion` and `source` expose only `headline` and `abstract`; batch-read bodies for the top 5–8 candidate paths with `rzm.files(...)`.
- **`rzm.files` deduplicates per session by default.** If an earlier script projected away a body you now need, pass `dedupe: false` so `contentOmittedReason: "deduped"` is not mistaken for an empty file.
- **Batch fan-out and project compactly.** Keep concurrent calls bounded (~6 at a time) and return tight projected objects (`answerRows`, `coverage`, `truncated`) well under the 1 MiB transport ceiling.

## 2. Quick Surveys, Recipes, and Standalone Fallback

1. **Quick cross-layer survey (`inquire.js`):** Defaults to **semantic-first** (pass `"semantic": false` to opt out to lexical), returns compact deduplicated `hits` (with optional `"includeBody": true`), explicit `recallMode`, and `truncated` flags. Best for a fast cross-root survey rather than bespoke deep dives:
   ```bash
   rzm agent code execute --session-id <id> \
     --input '{"query":"failed intake silent drop","aoProducts":null,"limit":25}' \
     < .rhizome/modules/ao-kb/scripts/reads/inquire.js
   ```
2. **Focused structural recipes:** Use `ao-kb-workflow-trace`, `ao-kb-hypothesis-lineage`, `ao-kb-component-checks`, `ao-kb-behavior-trace`, `ao-kb-invariant-coverage`, or `ao-kb-thin-ice`.
3. **Custom GraphQL queries:** Compose typed queries below. Always hydrate `KbEndpoint` relations with inline fragments (`... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } }`) and use lowercase `FieldFilterOperator` values (`eq`, `in`, `contains`, `neq`, `exists`).
4. **Zero-Rhizome standalone Node fallback:** When `rzm` is absent or unavailable, query and traverse `model/**/*.yaml` and Markdown spine files directly:
   ```bash
   node .rhizome/modules/ao-kb/scripts/kb-graph.mjs query --text "silent drop" --type KbClaim
   node .rhizome/modules/ao-kb/scripts/kb-graph.mjs traverse --id=FIN-R01 --hops 2 --direction both
   ```
   Disclose that semantic retrieval and Rhizome index validation were skipped in standalone mode.

## 3. Validated Cross-Layer GraphQL Queries

> **Warning:** `text:` performs exact lexical matching and misses paraphrases or synonyms. Prefer `semantic:` for conceptual recall, and use `filters:` (e.g., `{ field: "aoId", op: eq, value: "..." }`) for exact ID or enum lookups.

### Hybrid `semantic:` + `text:` search across YAML `RECORD`s and Markdown `KbEvidence`

```graphql
query CrossLayerInquiry {
  semanticClaims: kbClaim(semantic: ["failed intake silently dropped"], first: 25) {
    aoId kind subkind headline statement predicate status confidence severity products notePath
    provenanceSource passageLocator provenanceQuoteHash
    subjects { __typename ... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } } }
    objects { __typename ... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } } }
    evidence { __typename ... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } } }
  }
  exactClaims: kbClaim(text: "silent drop", first: 25) {
    aoId kind headline status provenanceSource passageLocator notePath
  }
  rules: kbRule(semantic: ["failed intake dead letter invariant"], first: 20) {
    aoId ruleKind title severity condition action appliesToSurfaceKinds products notePath
    appliesTo { __typename ... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } } }
  }
  items: kbItem(text: "intake", first: 20) {
    aoId kind subkind name summary surfaceKind status actor order codeRefs products notePath
    enforces { aoId title severity }
  }
  spine: kbEvidence(semantic: ["failed intake handling"], first: 20) {
    __typename
    ... on KbEvidence { aoId headline products }
    ... on NoteNode { path title resolvedType ref { notePath } }
  }
}
```

### One-hop graph neighborhood & `localGraph` on a structured `RECORD`

```graphql
query RecordNeighborhood {
  kbClaim(filters: [{ field: "aoId", op: eq, value: "clm-intake-gap" }], first: 1) {
    aoId headline predicate status
    neighborhood(direction: BOTH, first: 50) {
      truncated
      nodes {
        __typename
        ... on KbEndpoint { aoId }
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
    aoId name dataType cardinality keyRole nullable sourceSystems sourceColumns
    owner { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    referencesEntity { __typename ... on KbEndpoint { aoId } ... on Node { title } }
  }
  transitions: kbTransition(first: 50) {
    aoId transitionKind name guard effect
    behavior { aoId name }
    fromState { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    event { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    toState { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    enforces { aoId title severity }
  }
  checks: kbCheck(filters: [{ field: "evalStatus", op: neq, value: "passing" }], first: 50) {
    aoId checkKind title evalStatus latestRun verifiedCommit formalSpecRef codeRefs
    subjects { __typename ... on KbEndpoint { aoId } ... on Node { title } }
    verifies { __typename ... on KbEndpoint { aoId } ... on Node { title } }
  }
}
```

## 4. Answering Discipline (`SPEC-0135 R1`)

- **Open primary sources before asserting details.** GraphQL search results are candidate pointers; inspect the referenced raw passage (`sources/_raw/...`) or source note for any load-bearing quote.
- **Label every layer explicitly:**
  - *Authored records:* cite exact `aoId` and `notePath`, plus `provenanceSource` + `passageLocator` + `quote_hash` status.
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

Include a **Scope & Coverage** block (product scope, recall mode, truncation state), separate **Authored Evidence** from **Computed Checks** and **Open Gaps**, and cite exact `aoId`s and verified `passageLocator`s.
