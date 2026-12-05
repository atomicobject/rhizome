# Inquire Across the Knowledge Graph

Use this reference to answer questions spanning primary evidence (`Source`, `Assertion`, `Concept`, `Artifact`) and structured YAML model records (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`, plus any Tier 2 `KbGraphRecord` types).

## 1. Choose the Right Read Path

1. **Broad cross-layer question (Rhizome-first):** Run `inquire.js` in code mode so one call queries YAML `RECORD` roots, Markdown spine roots, and discovered Tier 2 types with explicit `recallMode` (`semantic` vs `lexical`) and `truncated` flags:
   ```bash
   rzm agent code execute --session-id <id> \
     --input '{"query":"failed intake silent drop","aoProducts":null,"limit":30}' \
     < .rhizome/modules/ao-kb/scripts/reads/inquire.js
   ```
2. **Focused structural question (Rhizome recipes):** Use `ao-kb-workflow-trace`, `ao-kb-hypothesis-lineage`, `ao-kb-component-checks`, `ao-kb-behavior-trace`, `ao-kb-invariant-coverage`, or `ao-kb-thin-ice`.
3. **Custom GraphQL query:** Compose typed queries below. Always hydrate `KbEndpoint` relations with inline fragments (`... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } }`) and use lowercase `FieldFilterOperator` values (`eq`, `in`, `contains`, `neq`, `exists`).
4. **Zero-Rhizome standalone Node fallback:** When `rzm` is absent or unavailable, query and traverse `model/**/*.yaml` and Markdown spine files directly:
   ```bash
   node .rhizome/modules/ao-kb/scripts/kb-graph.mjs query --text "silent drop" --type KbClaim
   node .rhizome/modules/ao-kb/scripts/kb-graph.mjs traverse --id=FIN-R01 --hops 2 --direction both
   ```
   Disclose that semantic retrieval and Rhizome index validation were skipped in standalone mode.

## 2. Validated Cross-Layer GraphQL Queries

### Hybrid text + semantic search across YAML `RECORD`s and Markdown `KbEvidence`

```graphql
query CrossLayerInquiry {
  claims: kbClaim(text: "silent drop", first: 25) {
    aoId kind subkind headline statement predicate status confidence severity products notePath
    provenanceSource passageLocator provenanceQuoteHash
    subjects { __typename ... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } } }
    objects { __typename ... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } } }
    evidence { __typename ... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } } }
  }
  rules: kbRule(semantic: ["failed intake dead letter invariant"], first: 20) {
    aoId ruleKind title severity condition action appliesToSurfaceKinds products notePath
    appliesTo { __typename ... on KbEndpoint { aoId } ... on Node { title ref { ref notePath } } }
  }
  items: kbItem(text: "intake", first: 20) {
    aoId kind subkind name summary surfaceKind status actor order codeRefs products notePath
    enforces { aoId title severity }
  }
  spine: kbEvidence(text: "intake", first: 20) {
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

## 3. Answering Discipline (`SPEC-0135 R1`)

- **Open primary sources before asserting details.** GraphQL search results are candidate pointers; inspect the referenced raw passage (`sources/_raw/...`) or source note for any load-bearing quote.
- **Label every layer explicitly:**
  - *Authored records:* cite exact `aoId` and `notePath`, plus `provenanceSource` + `passageLocator` + `quote_hash` status.
  - *Deterministic checks:* name the script or rule code (e.g., `UNCOVERED_INVARIANT`, `DUPLICATE_ORIGIN_INFLATION`).
  - *Missing / truncated scope:* if any query returned `first` rows (`claims.length === 25`, `neighborhood.truncated === true`), state that the read was bounded and do not claim exhaustive absence.
- **Count distinct origins, not repeated claims.** Five `KbClaim`s extracted from one transcript count as **1** independent origin, not 5 corroborations.
- **Lead with active decided approaches when planning work.** When a question asks "what should we build or do next?", read active `KbClaim(kind: "decision")` records first and load `references/steer.md` to weigh risks, opportunities, and the cheapest effective definition strategy.

## 4. Saving Durable Inquiry Narratives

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
