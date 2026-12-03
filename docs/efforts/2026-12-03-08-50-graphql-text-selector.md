---
type: EffortNote
id: EFF-2026-12-03-08-50
aliases: [EFF-2026-12-03-08-50]
name: GraphQL text selector
created-at: 2026-12-03T13:50:00Z
status: active
summary: Let typed GraphQL roots find records by the words they contain, combined with field filters and sort, so starter skills can discover records without embeddings or code-mode joins.
governing-specs:
  - "[[ontology-graphql-query-contract]]"
---

# GraphQL text selector

## Scope

Add a `text:` selector to generated note and note-interface roots. It reads the existing lexical FTS index, narrows to the root's concrete types inside the index query, then runs the root's `filters` and `sort` over the bounded candidate window. Relation fields, embedded-node roots, `notes(...)`, and FTS query syntax are out of scope.

The need comes from two starters. The AO KB skill told agents to fall back to `find:`, which matches only titles and paths, when embeddings are off. The Matters skill in Drew's vault loads up to 5,000 meetings and filters them in JavaScript, and its channel sweep searches a matter page for an existing action before adding one. Both need "records of this type, with these field values, that mention these words" in one bounded query.

## Spec Set (Frozen)

[[ontology-graphql-query-contract|SPEC-0042]], amended in this change with the Text Root Selection requirements and US10.

## Stories In Scope (Frozen)

- [[ontology-graphql-query-contract#^SPEC-0042-US10|Find typed notes by the words they contain, with filters and sort]]

## Spec Coverage Checklist

- Every word must appear; the type narrows inside the index query; filters and sort see the whole candidate window; relevance surfaces as `score`.
- Blank text is rejected, wordless text matches nothing, and `text` is exclusive with other selectors.
- The generation-keyed read cache bypasses `text` reads.

## Plan

1. Add an all-words FTS5 query builder and `Store.SearchNotePathsByText`, which groups FTS hits by note path and ranks by the best BM25 row.
2. Add `text: String` to typed note roots and wire it through prepare validation, schema discovery, the selector window in `execute.go`, and `textTypedNotes`.
3. Cover the contract with query-layer tests, then prove it against a real indexed vault through the CLI.
4. Update SPEC-0042, the subsystem note, `CONTEXT.md`, the ontology query guide, the core rhizome skill references, the AO KB skill, and the changelog.

## Plan Approval

Drew asked on December 3, 2026 for the text selector to be planned and implemented through to a merge-ready pull request ("full stop"). This checkout has no configured current user.

## Original Intended Delivery

`<typeRoot>(text: "...", filters: [...], sort: [...])` on note and note-interface roots, with docs and starter guidance updated.

## Execution Notes

- SQLite rejects `bm25()` once the grouping CTE is flattened into the aggregate, so the CTE is `MATERIALIZED`.
- Sol review round 1 and Greptile found that dropping stopwords and one-character words broke "every word" (`SOC 2` matched `SOC` alone) and that an unscoped `MATCH` let internal columns match (`doc section` hit every Markdown section through `item_type`; reproduced in SQLite). The query now keeps every word and is scoped to `{title body}`. Sol also found that reusing `UsesSearch` made `rzm ontology query` start the semantic runtime; `text` now sets its own `UsesLexical` flag.
- Sol rounds 2 and 3 found that splitting words in Go diverged from SQLite's unicode61 tokenizer (`H₂O`, decomposed accents). The query now splits only on whitespace and passes each word as a quoted FTS5 string, so the index tokenizer sets word boundaries.
- Matching requires every word in one indexed row (a doc section, provider region, or embedded record), which is FTS5's natural unit. A note whose words are split across two sections does not match.

## Actual Delivered

Pending.

## Deviations

None yet.

## Closure Checklist

- [ ] Query-layer tests for all-words matching, type narrowing, filters, sort, paging coverage, interface roots, and non-widening.
- [ ] CLI proof against a real indexed vault.
- [ ] Quality gates and documentation validation.
- [ ] Independent review and Greptile.

## Compounding Follow-ups

None yet.

## Status

Active.
