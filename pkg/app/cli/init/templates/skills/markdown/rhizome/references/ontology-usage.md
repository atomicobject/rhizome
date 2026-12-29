# Ontology usage

Use this route to understand, query, or diagnose the current ontology without changing its schema.

- `ontology-reference` explains live types, relations, directives, and companion guidance.
- `ontology-inspect` resolves the type and authoring context for a note or finder.
- `ontology-authoring-guide` gives the drafting/validation contract for a type.
- `query-recipe list/run/validate` exposes and checks saved, repeatable typed questions.
- `ontology-query-schema` is the authority before a one-off GraphQL query.
- `ontology-query '<query>'` executes that query. `rzm graphql '<query>'` runs it too and prints errors on stdout.

Discover only the types and relationships needed for the current decision; reuse still-current schema and recipe knowledge. Valid shape and a successful query do not prove acceptance, truth, freshness, or complete coverage. Read relevant lifecycle and provenance semantics from the configured ontology without assuming starter vocabulary.

Prefer a saved recipe when it answers the same workflow question, accepts compatible inputs, bounds output, and documents adaptation. Otherwise inspect the schema and write a narrow query.

Run a recipe ID supplied by a workflow directly; listing the catalog first is unnecessary. For unfamiliar terms, try `rzm agent ontology-query-schema --map --about "<term>"`. Request a selected type fragment for exact arguments and sorting. See [exploration and planning](code-mode.md#query-structured-records-with-graphql) for bounded incoming and outgoing links and the query plan. Preserve `extensions.typedRoots` from each query or recipe result by response alias. For exhaustive questions, continue capped roots using `nextOffset` with the same filters and stable ordering. Probe the next page for `unknown_page_bound`. For `unknown_candidate_bound`, retry after indexing if `extensions.warnings` reports `source_unavailable`; otherwise narrow the candidate set. Inspect nested truncation separately. A complete root covers that selector only. It does not cover notes whose frontmatter failed to parse: check `extensions.warnings` for `malformed_source` and report the notes it names.

For several known types, call `rzm.ontologyQuerySchema({ types: ["TypeA", "TypeB"] })`; use `type` with `depth: 1` to include directly related types instead. Inspect `includedTypes`, `referencedTypes`, and `truncated`. The [discovery limits](code-mode-details.md#schema-discovery-limits) explain a selection that stops short.

The public GraphQL layer supports typed note/relationship retrieval, a notes-only `search` root over the unified engine, `semantic:` note or node surveys, `text:` on typed roots for notes containing every word (combinable with `filters` and `sort`), 1-hop `neighborhood` and `localGraph` expansions, ontology metadata, authoring/schema metadata, and bounded known-path code/document/test evidence. It does not expose an `agent` root, does not replace broad mixed note/code `semantic-query`, and is not arbitrary code search. Use exact code tools for symbol/reference proof and `rzm agent surface` for agent-family capabilities.

For a focused count, try `groupCounts(type:…, by:…, filters:…, first:…) { total groups { values count } truncated }`. Choose the indexed grouping field and population deliberately. A residual filter fails. If needed, page narrow rows, join by stable ID, deduplicate and count in JavaScript. A selected type fragment can omit global helpers. Inspect just their signatures from the full schema inside code mode.

For bespoke questions, use inline `rzm agent code execute <<'JS'` (see `references/code-mode.md`). Follow typed relations when they answer the question. Use a bounded neighborhood for unfamiliar links. Check incoming objections and replacements as well as outgoing evidence. Inspect one small note's `content` where supported, or batch selected paths with `rzm.files`. Preserve coverage, warnings and source locators when projecting the result.

Empty or partial typed results may mean the selector was too narrow (for example, lexical-only matching when wording differs), content is untyped, the index is stale, or the ontology does not model that relationship. Diagnose those separately before falling back to broad search.
