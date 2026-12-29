# Query patterns

AO-specific GraphQL and code-mode shapes, and the traps that cost earlier sessions hours. Read when writing a query or script beyond the starter recipes. Generic code-mode mechanics live in the `rhizome` skill's code-mode reference.

## Root arguments

- Note roots (`assertion`, `concept`, …) take one selector among `path`, `find`, `property`, `semantic`, and `text`, plus `first`, `offset`, `filters`, and `sort`.
- Model roots take `first`, `offset`, `filters`, and `sort` only. A field passed as an argument (`aOKBModel_agent_single(aoValue: "X")`) fails with `Unknown argument`; use `filters`.
- Filter operators: `eq`, `neq`, `in` (with `values`), `exists`, `gt`, `gte`, `lt`, `lte`, `contains`. There is no "missing" operator; page and filter in JavaScript.

```graphql
{
  decisions: assertion(first: 50, filters: [{field: "kind", op: eq, value: "decision"}]) {
    aoId headline confidence products validFrom
  }
  flow: aOKBModel_flow_single(first: 5, filters: [{field: "v_user", op: eq, value: "ADM"}]) {
    title aoValue ref { notePath fragment }
  }
}
```

- Look a claim up by its AO id with `filters: [{field: "aoId", op: eq, value: "a-..."}]`, never `node(ref:)`: a logical id is not a Rhizome ref.
- For a keyed model record whose file path contains no literal `#`, pass the full `<file>#record:v1:<digest>` locator to `node(ref:)` with its concrete type fragment. If the file path itself contains `#`, or the record is positional or otherwise non-keyed, filter its kind's typed root by `ref` equality using the full locator. Verify the returned type and canonical ref in both cases. For a missing keyed record, check [runtime freshness](failures-and-freshness.md) before widening the read.

## Paraphrase recall

`semantic:` ranks every record of the type with no relevance cutoff, so a result is a candidate until you open it, and a ranked list never proves a topic is absent. It errors when no embedding provider is configured; `orient.js` reports which.

```graphql
{
  assertion(first: 15, semantic: ["who reviews invoice findings"]) {
    path aoId headline kind confidence status products sensitivity
  }
}
```

## Exact words with filters

`text:` returns the root's records with one body section containing every word (stemmed, any order), ranked by relevance in `score`. It needs no embeddings, and `filters` and `sort` apply to every match before paging, so one query answers "current decisions for this product that mention SSO". `find:` matches only titles and paths. A record whose text lacks a word is not a match, so `text:` misses paraphrases; use `semantic:` for those. It works on every typed root: `source(text: ...)` finds the source summaries that use a term, and `concept(text: ...)` finds where a term is defined.

```graphql
{
  assertion(first: 20, text: "SSO login", filters: [{field: "kind", op: eq, value: "decision"}]) {
    path aoId headline kind score
  }
}
```

## Links between model records

`workspace { fields { name values links { value resolved ref { notePath fragment typeName } } } }` resolves every declared reference, with `resolved: false` for a value that matches nothing. It is the only complete view: `neighborhood` covers only references that declare an edge, and a connection's `from` and `to` both become `serves`, losing direction. `workspace` costs several times a plain field; select it only where links matter, or run `model-links.js`.

```graphql
{
  aOKBModel_flow_single(first: 2) {
    title aoValue
    workspace { fields { name values links { value resolved ref { notePath fragment typeName } } } }
  }
}
```

Build per-kind queries from introspection rather than a static list: kinds differ by KB, and a root the schema lacks fails the whole query. Alias each root and select only fields that type has.

## Coverage

- Typed-root coverage is in `extensions.typedRoots[alias]` (recipes: one level deeper, under `payload.result`). `complete` is the whole set. `capped`: page on with `nextOffset`. `unknown_page_bound` returns a `nextOffset` to probe or narrow; `unknown_candidate_bound` has none: retry after indexing if `extensions.warnings` reports `source_unavailable`, otherwise narrow the query.
- Nested relation lists have their own bounds; `neighborhood` reports `truncated`. A recipe's list may be capped even when its root is complete.
- Reverse fields (`supersededBy`, `contradictedBy`, …) miss frontmatter connections and inverse aliases. AO's `kb_query.py links` and `derived` normalize them.
- Per the starter guide, the `supports` field can fail for a whole claim when one of its targets is not a claim; other fields on that claim still answer.
- The runtime's read cache keys on the query text; a unique alias forces a fresh read while debugging.

## Recipes

| Recipe | Anchor | Returns |
| --- | --- | --- |
| `ao-kb-claim-to-source` | claim path | Ordered citations, recorded origin and locator, corroboration kept apart |
| `ao-kb-reverse-impact` | claim path | Incoming connections, citing artifacts, and model records resting on it, one hop |
| `ao-kb-concept-evidence` | concept path | The concept's member claims with their origins |
| `ao-kb-artifact-evidence` | artifact path | `supportValues`, resolved support with sources, other referenced claims |
| `ao-kb-model-to-evidence` | model record locator or claim path | A record's evidence in authored order (field links), or the records citing a claim |

Run with `--id <id> --anchor <path>`; a positional id does not work. `ao-kb-system-connectivity`, where present, is a static query that fails in KBs without the kinds it names; prefer `model-links.js`.

## Code mode

- Code mode can read files: `const fs = await import("node:fs/promises")`. Use it for AO's claim rows, `selection.json`, or the knowledge manifest.
- The client queues a bounded number of calls. Fan out a few at a time (`Promise.all` over batches of about six), or `queue_full` ends the script.
- Return compact objects; keep coverage, truncation, and errors beside the data.
