---
type: EffortNote
id: "EFF-2026-12-23-12-30"
aliases: ["EFF-2026-12-23-12-30"]
name: "Keep KB inquiry in scope and find note headlines"
created-at: "2026-12-23T17:30:19Z"
status: planned
summary: "Check client product boundaries and lexical retrieval on installed KBs."
governing-specs: ["[[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]]","[[docs/specs/technical/ontology-graphql-query-contract|SPEC-0042]]"]
---

# Keep KB inquiry in scope and find note headlines

## Scope

Fix two issues found during installed KB checks. A client can see an out-of-product workflow through a linked step in verbose inquiry. A typed keyword query can skip a note's authored headline or introduction when the note has sections. Preserve the existing audience rules, search limits and relevance ordering. Exclude live vault edits, release publication, embedding configuration and changes to unrelated readers.

## Spec Set (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]] (last updated 2026-12-21)
- [[docs/specs/technical/ontology-graphql-query-contract|SPEC-0042]] (last updated 2026-12-07)

## Stories In Scope (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry#^SPEC-0144-US4|SPEC-0144-US4]]: Give AI agents atomic schema-checked YAML graph maintenance tools, deterministic cross-layer audits, 6 modeling + 5 spine GraphQL recipes, 5 code-mode scripts, and an outcome-driven multi-agent `kb` router skill proven via live Neon + Sol evals and efficiency benchmarks.
- [[docs/specs/technical/ontology-graphql-query-contract#^SPEC-0042-US10|SPEC-0042-US10]]: A skill or view can ask for the records of one type that mention specific words, narrowed by field filters, without embeddings and without joining two queries in code.

## Spec Coverage Checklist

- US4 covers client product scope. Exercise linked records in a two-product fixture and check the installed client output.
- US10 covers bounded text lookup. Check authored terms before the first heading, metadata exclusion and existing indexes. This slice does not settle either whole story.

## Plan

1. Exercise the shipped reader with one product selected and a related record in another. Keep unscoped team detail and prevent extra detail from bypassing client filtering. Test compact and verbose results.
2. Trace missing words to the lexical index. Keep the typed query bounded and cover note titles and lead paragraphs with synthetic regression fixtures. Check both fresh and upgraded indexes.
3. Build and install both fixes together. Replay the original cases and check the starter, Area and Concept workflows. Run the changed-surface and full gates, review with Opus and clear CI and Greptile before merge.

## Plan Approval

Approved by Drew Colthorp on 2026-12-23 for the plan above under the team's full-send policy.

> OK, let's get this dialed in. And... merged full send. Use opus for review in Astro workers for subagents.

## Original Intended Delivery

Client answers respect the product selection. Agents can find authored headlines and introductory prose by keyword without a semantic provider.

## Actual Delivered

Pending integrated verification.

## Execution Notes

- 2026-12-23T17:30:19Z — Started from e628b2b9c. In a two-product fixture, verbose client inquiry returned another product's parent name and ID. Compact inquiry omitted both. On a private snapshot, a typed keyword query returned six of nine Assertions with the term in their headline. The survey found eight through both Assertions and YAML claims.
- 2026-12-23T17:32:00Z — Four models kept rollout conditional and distinguished shared records from personal pursuits. Each omitted at least one operational condition. A synthetic ingest kept a restricted audit finding out of six refreshed Areas and the client packet. The snapshot had the same ontology diagnostics and stale Neighborhood finding before and after ingest.

## Deviations

None.

## Review Ledger

| Round | Reviewer | Verdict | Open findings | Head |
| --- | --- | --- | --- | --- |

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

Check the returned evidence as well as command exit codes. Strict quote verification skips timestamp locators. The inquiry reader opened all 1,448 cited passages without a hash warning.

## Status

Implementation in progress.
