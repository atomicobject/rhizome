---
type: EffortNote
id: EFF-2026-12-03-08-50
aliases: [EFF-2026-12-03-08-50]
name: GraphQL text selector
created-at: 2026-12-03T13:50:00Z
status: complete
summary: Let typed GraphQL roots find records by the words they contain, combined with field filters and sort, so starter skills can discover records without embeddings or code-mode joins.
governing-specs:
  - "[[ontology-graphql-query-contract]]"
---

# GraphQL text selector

## Scope

Add a `text:` selector to generated note and note-interface roots. It reads the existing lexical FTS index, narrows to the root's concrete types inside the index query, then runs the root's `filters` and `sort` over the bounded candidate window. Relation fields, embedded-node roots, `notes(...)`, and FTS query syntax are out of scope.

The need comes from two starters. The AO KB skill told agents to fall back to `find:`, which matches only titles and paths, when embeddings are off. A personal Matters skill loads up to 5,000 meetings and filters them in JavaScript, and its channel sweep searches a matter page for an existing action before adding one. Both need "records of this type, with these field values, that mention these words" in one bounded query.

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

Generated note and note-interface roots accept `text:`. It requires every whitespace-separated word in the title or body of one indexed section, region, or record, with the index tokenizer splitting each word. It narrows to concrete types inside the FTS query, applies `filters` and `sort` over the bounded window before paging, and reports BM25 relevance as `score`. Blank text is a prepare error, wordless text returns nothing, and `UsesLexical` makes the GraphQL read cache bypass these reads without starting the semantic runtime.

On an embedding-free copy of a personal working vault with about 900 meetings (`rzm index --in-process` with this branch's binary; no embeddings were written), a meeting root with `text:`, a date filter, and a date sort returned dated, relevance-scored meetings, including one that discussed the queried client and topic but had no project link. `find:` on the same words returned only title matches, including an unrelated meeting.

## Deviations

None from the plan. The matching rule changed during review, from splitting on punctuation in Go to splitting on whitespace and letting the index tokenizer split each word, because hand-mirroring unicode61 missed subscripts and decomposed accents.

## Closure Checklist

- [x] Query-layer tests for all-words matching, type narrowing, filters, sort, paging coverage, interface roots, non-widening, metadata and path exclusion, and tokenizer boundaries.
- [x] CLI proof against a real indexed vault.
- [x] `make check`, the schema snapshot integration test, `./scripts/rzm validate`, and `frozen-scope-drift` passed.
- [x] Three sol-loop rounds with gpt-6.2-sol (S1–S3, S6 fixed; S4–S5 declined and accepted; S7–S8 fixed after the last round) and Greptile 5/5 on the final head.

## Compounding Follow-ups

- `text:` on relation fields and embedded-node roots (radar items, commitments) is not built. Matters' embedded records still use `contains` filters.
- The personal Matters skill can replace its 5,000-meeting JavaScript filter and its pre-add duplicate search with `text:` plus `filters`.
- Generated `.agents` and `.claude` skill copies on `main` lag their templates (custom-views experiences, companion skills). This change regenerated only the two references it edited.

## Status

Complete on the branch; the pull request number is recorded below once filed.
