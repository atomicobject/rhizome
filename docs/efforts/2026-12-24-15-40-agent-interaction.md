---
type: EffortNote
id: "EFF-2026-12-24-15-40"
aliases: ["EFF-2026-12-24-15-40"]
name: "Discover graph relationships as needed"
created-at: "2026-12-24T20:40:28Z"
status: complete
summary: "Make live schema discovery and graph exploration selective while preserving projected evidence."
governing-specs: ["[[docs/specs/technical/agent-compact-discovery-and-evidence|SPEC-0093]]","[[docs/specs/technical/managed-agent-code-execution|SPEC-0094]]"]
closed-at: "2026-12-24T22:09:28Z"
pull-requests: ["#362"]
---

# Discover graph relationships as needed

## Scope

Make ordinary reads stay narrow. Offer structural discovery from the live contracts, opt-in summaries of the actual graph, and compact presentation with bounded evidence of incomplete reads and writes. The approved [interaction proposal](2026-12-24-14-48-agent-interaction/materials/proposal.md) and the subsequent discussion of lazy exploration govern this slice. Exclude a new language, a second operation registry, automatic per-row audits, speculative edits, changed authority, stored results, publishing and changes to live vaults.

## Spec Set (Frozen)

- [[docs/specs/technical/agent-compact-discovery-and-evidence|SPEC-0093]] at 19aa85729 plus the lazy discovery requirements in this effort.
- [[docs/specs/technical/managed-agent-code-execution|SPEC-0094]] at 19aa85729 plus the projected evidence requirements in this effort.

## Stories In Scope (Frozen)

These are requirements-only specs. Select discovery, evidence projection and managed execution outcomes.

## Spec Coverage Checklist

- SPEC-0093. Same compiled definitions, filtered before detail. Verify add/remove drift, reverse edges, executable examples, bounds, partial pages, records sharing a file, unchanged direct reads and no unsolicited aggregation.
- SPEC-0094. Keep typed JSON for programs, show compact rows on request, and retain failures and write outcomes without leaking arguments. Exercise both script and operation failure, truncation and spill.

## Plan

1. Add a bounded map option to executable schema discovery shared by CLI, code mode and existing MCP. Expose real types, keys, relationships, selectors and examples. Use existing planner metadata for explain. No record scans for structure.
2. Project groups only on explicitly requested neighborhoods. Count returned edges by direction, relation and type. Keep truncation distinct from exhaustion. Use the existing graph query and batching path.
3. Preserve bounded operation evidence independently of JavaScript result projection. Offer compact representation for homogeneous rows with no silent cell loss. Preserve compatibility and current access checks.
4. Exercise the installed workflow on synthetic records with two or more model families. Document reads, exploration and explain, including follow-ups that compose within a single execution. Regenerate managed guidance. Review the implementation and run local checks.
5. Compare the same inquiry tasks against the previous native CLI and AO KB, following the [matched protocol](2026-12-24-14-48-agent-interaction/materials/evaluation.md) requested in chat. Inspect per-question regressions.
6. Test the broader goal clarified in chat. Have a consultant use an unfamiliar graph to advise a team, write a linked assessment, and hand off a reproducible calculation. Change the ontology and the client’s constraints. Ask a fresh consultant to reassess the work without the transcript.

## Plan Approval

Approved in chat on 2026-12-24 for the revised design with lazy opt-in exploration. The worktree has no configured current user.

> Great. Work with the council models I mentioned above and get this implmenented Varify across models. Neon high workers for the bulk fo the work

## Original Intended Delivery

An agent can learn the graph without a manual, expand only what matters, understand what a query will do and retain material qualifications when returning a short answer.

## Actual Delivered

The existing JavaScript and GraphQL surfaces now support selective discovery of registered operations and graph types, generated key lookups and bounded relation summaries. Map entries distinguish query fields from indexed edges, show declared storage and link back to the authoring contract. Installed guidance and a fresh-install test cover reopening a prior conclusion after a new kind of evidence appears.

Code mode preserves bounded observations of incomplete reads, operation failures and known write outcomes when scripts return projections. The CLI can present homogeneous rows as a table. The KB starter provides scoped follow-ups on responses that are themselves superseded. No new write authority or model call runs as part of a normal query.

[Evaluation and repeatable fixtures](2026-12-24-14-48-agent-interaction/materials/evaluation.md) cover the consultant handoff, 225 inquiry answers, two shipment readers and paired command runs.

## Execution Notes

- 2026-12-24T20:41:00Z — Baseline 19aa85729. The previous design and fixture probes informed the plan. Keep existing GraphQL, JS and registered operations as the only execution paths. No generalized planner or new commit authority.

- 2026-12-24 — The first map search produced 32 KB for a KB term. Name-only directory entries and previews for the strongest two matches reduced the packet before exact selection. A managed execution now observes write outcomes at dispatch instead of copying the response stream. The CLI compacts tables using the standard JSON decoder.
- 2026-12-24 — An Opus consultant recorded a new proposal. A fresh Astra consultant revised it after a policy change and a loss of access. An additional hold changed the computed plan without a model call. No client or live vault was involved.

- 2026-12-24 — The first full integration run exposed an obsolete GraphQL snapshot and an assertion that incorrectly required a silent outer envelope for link checks with known unresolved targets. Updated the snapshot and kept the empty mismatch list mandatory while allowing only the named missing-target diagnostic. The next full verification passed. The same-filename continuation fix also passed an independent fresh installation test.

- 2026-12-25 — After integrating #375, graph edges and group samples use the same reference resolver. A query with repeated, aliased fields returned the same reference for a sample and the corresponding edge. Integrating #366 exposed a loss of evidence when table output spilled to disk. The new test reproduced it. Rows marked `metadataStatus: "differs_from_live"` now keep their keys so the summary can identify the affected files.

## Review Ledger

| Review | Finding and resolution |
| --- | --- |
| council · Claude Opus 5.6 Extra High | 7.5, 8.5, 9.0. Repaired noisy map matches, unindexed and renamed links, canonical lookup, derived edges and crowded pages. Added plural and interface handling after the last review. |
| council · Gemini 4 Neon Extra High | 7.5, 8.0, 8.5, 9.5. Tightened query matching, operation spellings, incomplete continuation reporting and identity. The last issue involved two same-named assertions in different directories. An installed test now follows the full path. |
| council · GPT-6.3 Astra Extra High | 8.0, 8.5, 9.5. Preserved repair execution facts, failed-result serialization evidence, semantic tails, unresolved references and distinct clipped paths. Its separate architecture pass led to carrying observed nested clipping through the read plan. |
| sol-loop · Gemini 4 Neon High, round 1 | Drew selected Neon High in place of Sol. Requested changes. F1 found reversed RECORD reference directions and missing indexed containment. F2 found a path which passed preflight but could not fit diagnostics after execution. Both regression tests failed on the reviewed code. |
| sol-loop · Gemini 4 Neon High, round 2 | Approved. F1 now derives names and neighborhood directions from both record bindings, including differing interface implementations. The test follows each reported direction at both endpoints against real indexed records. F2 reserves room for both protected diagnostics before the script runs. The longest accepted path passes the spill test. The reviewer also checked regenerated guidance. |
| greptile · #362 · 6152cf1b0 | 4/5. Reproduced a caught deadline losing the action status and an authored field being advertised as a generated counter. Shared outcome handling and count generation now cover both cases. Updated the README, CLI guide and MCP reference for the new options. |
| greptile · #362 · 6e7a06721 | 5/5 with the three initial findings resolved. This score predates the rebase. |
| Gemini 4 Neon High · d6cc16942 | Passed independent CLI verification against cbf0e055a. Confirmed row parity, grouped links, reference aliases and the warning for an unmatched input. |
| Greptile · #362 · 6cece7752 | 4/5. Reproduced both findings with the CLI. A map for a concrete note now follows links to its interfaces, with specific routes first. The host retains bounded read evidence if the script later times out. |
| Gemini 4 Neon High · follow-up | Approved both fixes. The reviewer also identified a stale lookup key after merging and evicting partial recipe results. A regression test reproduced the resulting double count of a single write. Eviction now removes the original key by position. |
| Greptile · #362 · 39c94848d and Gemini 4 Neon High | Greptile scored 5/5 and flagged late writes. With the managed runner and server, both setting the current user and ejecting a view now preserve the deadline failure alongside the confirmed commit, including on abrupt exit. Neon caught an oversized repair reply losing its uncertainty in the first fix and approved the narrower rule. The deadline and oversized-reply regression tests passed with race detection. |
| Greptile · #362 · 73557bc16 | 5/5. Reproduced the loss of late read details with a capped query, a partial recipe and a file read. Normal and abrupt exits now keep the returned details alongside the deadline. An oversized failed read reports its transport error once. `go test -mod=vendor -race -tags fts5 -count=1 ./pkg/app/agentcode` passed. |
| Greptile · #362 · 71a22b283 | 5/5. Returning just the groups hid a clipped page. The resolver now reports the response alias in `extensions.truncated`. CLI checks covered projections, recipes, multiple aliases and abrupt exit. Complete pages and requests for only the record total produced no warning. |

## Deviations

The example short commands and automatic semantic suggestions in the exploration remain illustrations. The shipped layer exposes live contracts, executable queries, and the data to choose follow-ups. Agents use existing scoped readers and authorized writers. The test used synthetic projects and keyword-only retrieval, without the private corpora or the full semantic benchmark.

## Verification

- `make check-full CHECK_JOBS=2 GO_TEST_PACKAGES=5 GO_TEST_PARALLEL=5 VITEST_MAX_WORKERS=5` passed before the final review. I stopped an additional run when the reviewer identified F1 and F2 and ran the same command from the beginning after correcting both. It passed with fresh race-enabled tests for the changed Go packages, some cached dependencies, 3,234 passing web tests, four expected web failures, three passing model tests and fresh integration runs.
- `GOMAXPROCS=6 make check-changed BASE_REF=19aa85729` failed only in `TestProjectionLiveIncrementalWatchWithoutSync`. That filesystem watcher timed out once in five isolated runs. Its Go test dependencies, including embedded files, contain none of the changed files. No watcher code, timeouts or assertions were changed. `GOMAXPROCS=3 make check-changed BASE_REF=19aa85729` passed all seven steps with a fresh watcher run and some cached Go packages. The intermittent failure remains unexplained.
- `RZM_TEST_BINARY="$PWD/bin/darwin/rzm" go test -race -count=1 -tags 'fts5 integration' ./tests/integration/agent_code_progressive -run 'TestInstalledGraphExploration|TestInstalledKBTraceContinuation'` and `go test -tags fts5 -race -count=1 ./pkg/ontology/query -run 'TestDiscoverSchemaMap|TestMap'` passed on the revised build.
- The closure recipe reported no assessment issues. After the two initial timeouts documented in the evaluation, the unmodified drift action read the graph, Git and owed checks successfully. It reported no outstanding items.
- `make build`, regeneration and `init --check` passed. Both validation commands reported zero issues.
- Replayed all three archived consultation projects from clean copies. Each validated with zero issues. The last two produced exactly the saved JSON results with byte-identical analysis code.
- After the rebase, `GOMAXPROCS=5 make check-changed BASE_REF=e446aa81c` passed the changed packages but failed in two unrelated packages. The store test missed an intermediate progress update. The cloud reader test failed its retry assertion and hung during cleanup. Both failures also reproduced on unmodified main. The store rerun passed and the reader rerun timed out. Neither package depends on the PR's changes. No checks were weakened.
- On d6cc16942 the complete installed-agent integration package, code reference tests, content checks, generated guidance and both documentation validations passed.
- After the two further fixes, `go test -mod=vendor -race -tags fts5 -count=1` passed for both `./pkg/ontology/query` and `./pkg/app/agentcode`. With the rebuilt binary, `go test -mod=vendor -race -tags 'fts5 integration' -count=1 ./tests/integration/agent_code_progressive` passed. The installed test found a new restriction declared against any note from a concrete release map. A separate CLI run with 72 capped reads and a failure retained the same 16 events and reported 57 omissions on normal exit and timeout.
- On 7a0c15239, `GOMAXPROCS=5 make check-changed BASE_REF=bc164ea3a35e081a3f91d90c954529b0e74da7d2` passed all six steps. Three package results were cached. Both the store and cloud reader tests ran fresh and passed.
- After rebasing onto 90f449eb6, the rebuilt CLI again found the incoming link and preserved the same evidence across timeouts. Running the evaluation's `measure.py` with `--rounds 2` against the cbf0e055a baseline confirmed identical rows. Using o200k_base, the compact table took 389 tokens for 541 tokens of JSON. A group describing 18 incoming links took 56 tokens versus 511 for the individual edges. The group gives a count and sample. Inspect the edges for all 18 references. Two rounds do not establish a latency change.
- The working tree has no configured current user. The approval record above reflects the chat authorization only.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Regression fixtures now cover a new type appearing and a reverse field being removed. Preserve full paths for Markdown records without IDs. Keep the query and its decisive evidence with a consequential conclusion so it can be challenged later.

## Status

Implemented in [PR #362](https://github.com/atomicobject/rhizome/pull/362). No installation in a live vault or deployment.
