---
type: EffortNote
id: "EFF-2026-12-27-16-42"
aliases: ["EFF-2026-12-27-16-42"]
name: "Include declared links in GraphQL note traversal"
created-at: "2026-12-27T21:42:10Z"
status: complete
summary: "Return every resolved note target once and make backlinks the reverse of outgoing links."
governing-specs: ["[[docs/specs/technical/ontology-graphql-query-contract|SPEC-0042]]"]
closed-at: "2026-12-27T22:23:15Z"
pull-requests: ["#427"]
---

# Include declared links in GraphQL note traversal

## Scope

Change the three GraphQL note lists. Preserve named relations, embedded node identity and the stored index.

## Spec Set (Frozen)

- [[docs/specs/technical/ontology-graphql-query-contract|SPEC-0042]] (last updated 2026-12-27)

## Stories In Scope (Frozen)

No stories selected.

## Spec Coverage Checklist

Exercise both directions and the union against a synthetic vault. Check type filters, duplicates, limits, nested reads, cache freshness and shipped consumers.

## Plan

1. Reproduce the missing declared owner in the GraphQL executor and update the relation requirements in SPEC-0042.
2. Use one directed set of indexed note pairs for all three built-ins. Filter and deduplicate before paging and hydration. Keep named fields on their existing paths.
3. Run focused tests, the changed-surface gate, documentation validation and independent review. Check the shipped recipes and views for overlap.

## Plan Approval

The user approved this plan in chat on 2026-12-27 with “OK. Fix it. $full-send”. The temporary home has no configured current user.

## Original Intended Delivery

A note that names a person as its owner should find that person through linked. The person should find the note through backlinked. Both should see each other through connected.

## Actual Delivered

The three lists read the same indexed note pairs. They filter by type, rank distinct paths and report truncation. A declared path counts when it resolves to a valid target. Named relations retain their prior behavior.

The original owner regression passed. The installed decisions-touching recipe returned the same spec through both fields. On the 250-reviewer fixture the first three contacts were distinct, including two reciprocal links. A cache hit refreshed after only the referring note changed.

## Execution Notes

- 2026-12-27T21:40:31Z The regression test failed on main. The owner and both backlinks resolved, but linked returned an empty list.
- 2026-12-27T21:49:58Z The unmodified CLI returned the governing spec through the named field and an empty specs list through the decisions-touching recipe. The agentic-engineering skill and KB area view already deduplicate the two sources by path. Keep recipe limits and membership rules unchanged.
- 2026-12-27T21:51:00Z The pre-fix CLI returned no linked contacts for a note with 250 declared reviewers, including repeated body links and two reciprocal links. Both `./scripts/rzm validate` and `./scripts/rzm validate frozen-scope-drift --max-issues 1000` passed on the revised requirements.
- 2026-12-27T22:18:31Z `make check` passed. The full gate covered the changed packages, content checks, static analysis and web tests.
- 2026-12-27T22:22:42Z After rebasing onto 2f84fd84a, `go test -tags fts5 -count=1 ./pkg/ontology/query ./pkg/store ./pkg/app/web ./pkg/app/cli/init -run 'TestNoteLinks|TestExecuteNoteLinks|TestOntologyNeighborhoodNoteLinks|TestExecute_ResolvesStructuralAndAmbientFields|TestGraphQLReadCache|TestComplexDomainRecipesExecutePopulatedTraceabilityFixture'` passed. The store test checks index seeks in both directions. A three-note page hydrated three targets and read one extra row for truncation.
- 2026-12-27T22:22:57Z With the rebuilt CLI as `RZM_TEST_BINARY`, `go test -mod=vendor -tags 'fts5 integration' -count=1 -run 'TestInstalledGraphExploration|TestOntologyEditSession_ReindexesAndUpdatesGraphQLQuery' ./tests/integration/agent_code_progressive ./tests/integration/python` passed. So did `rzm validate`, `rzm validate frozen-scope-drift --max-issues 1000` and a fresh `rzm init` followed by `rzm init --check`.

## Review Ledger

| Round | Reviewer | Verdict | Findings | Revision |
| --- | --- | --- | --- | --- |
| sol-loop 1 | Opus 5.6 High, as requested | Approved | Clarified and tested plain paths with a mismatched field type. | Working diff against 16bd92fa5 |

## Deviations

The query uses resolved document links plus declared note edges. Ambient rows alone would omit links involving untyped notes. The store ranks paths instead of ordering by relation name. The changelog calls out the effect on the first page.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

The regression fixture checks the two directions together.

## Status

Local verification and independent review complete. The pull request carries CI and Greptile evidence.
