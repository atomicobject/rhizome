---
type: EffortNote
id: "EFF-2026-12-11-17-48"
aliases: ["EFF-2026-12-11-17-48"]
name: "Simplify Rhizome code and tests"
created-at: "2026-12-11T22:48:30Z"
status: complete
summary: "Remove unused paths, consolidate repeated logic and retire redundant tests while preserving behavior."
governing-specs: ["[[docs/specs/technical/engine-performance-and-quality|SPEC-0089]]"]
closed-at: "2026-12-11T23:43:22Z"
pull-requests: ["#243"]
---

# Simplify Rhizome code and tests

## Scope

Simplify first-party code and tests across Rhizome. Keep supported commands, API and data formats, search results, input checks, cancellation, failure recovery and user-visible flows intact. Exclude dependencies, generated copies, historical evidence, release changes and migrations.

## Spec Set (Frozen)

- [[docs/specs/technical/engine-performance-and-quality|SPEC-0089]] (2026-09-05), maintenance and coverage requirements 1–3 and 7–8.

## Stories In Scope (Frozen)

The selected requirements specify maintenance work directly.

## Spec Coverage Checklist

- Inventory all first-party areas and trace callers before removing code. Check dynamic dispatch, other platforms and integration fixtures.
- Keep one implementation for repeated decisions. Verify the same behavior before and after, including failure cases.
- Explain which tests still catch regressions or why the path they exercised is gone.

## Plan

1. Four Astra surveys cover commands and application code, core packages, web and desktop clients, and services and tooling. Cross-check findings against Go reachability with and without tests.
2. Revisit each area in isolated worktrees. Remove unused paths, reuse existing implementations and simplify tests. Check each batch with affected package or fixture tests. Omit any change that needs a product or compatibility decision.
3. Integrate the verified commits. Check current documentation, compare the built CLI against the base, run the repository gates and review the complete diff. Run sol-loop with Neon, then Greptile and CI. Leave the PR open.

## Plan Approval

Revision 1, 2026-12-11. The request authorizes this plan under the full stop policy. The local current user is unconfigured.

> The rhizome codebase is huge. Old areas of code that aren't really needed, paranoid checks that aren't really needed, poor factoring, bloated test suites that check a lot of things that don't provide value. Use a team of Astra subagents to take multiple passes across the entire codebase to rationalize and simplify. $full-stop (Neon instead of sol for sol-loop)

## Original Intended Delivery

One reviewed pull request with simpler code and tests, ready for human merge.

## Actual Delivered

- Removed two search implementations that no query plan selected, their weighting helpers and their dedicated tests. Explicit seeds still reach graph, ontology and reference retrieval. Historical scoring labels remain readable.
- Shared code reference transactions, call-edge workers, note embedding plans, field lookup, file-context links, CLI selectors, version probes and provider request handling. The standalone symbol writer still prunes orphan targets in its transaction.
- Reused the note renderer, group rows and test fixtures. Removed unused browser helpers, styles, command setup and test doubles. The command inventory now checks every executable agent command. The evaluation fixture checks an unexpected file independently of an unrelated edit.

## Execution Notes

- 2026-12-11T22:42:47Z. Four Astra surveys covered first-party source, tests, scripts, templates and clients at `9fb6db367`. Compared the Go call graph with and without tests and checked the compiled CLI. Six writers then repeated the analysis in isolated checkouts and ran matching focused tests before and after their edits.
- 2026-12-11T23:03:49Z. Kept `RankRelated` under [[docs/specs/technical/codebase-untangling|SPEC-0132]] R2. Desktop actions can still arrive by name. The accounting, recovery and migration paths carry distinct obligations. No evidence justified removing them.
- 2026-12-11T23:06:11Z. Integrated six batches. Before integration, workers compared 15 anchor command outputs, 10,640 link rewrites, 82,026 fuzzy matches, and nested note HTML and navigation in their own checkouts. They reported matching results. These were temporary probes.
- 2026-12-11T23:07:14Z. The first build caught a missing search intent declaration after a comment edit. Restored the declaration before running the complete gate.
- 2026-12-11T23:28:06Z. `GOMAXPROCS=6 make verify CHECK_JOBS=3 GO_TEST_PACKAGES=6 GO_TEST_PARALLEL=6` passed, including race tests, integration, web tests and browser suites. All 30 browser cases skipped for one configuration passed in another. Inspected temporary Playwright screenshots of Explorer, note selection, group views and Home during the run.
- 2026-12-11T23:28:12Z. Compared `rzm search --raw --json` on the same index for text, a note, a module glob, mixed seeds and a code file. All five responses matched byte for byte. A clean KB installation passed `rzm init --check`. Its verifier accepted an exact quote and rejected the same quote after an edit to the source.
- 2026-12-11T23:42:48Z. After integration, all 47 evaluation tests passed with `python3 -B -m unittest discover -s scripts/agent-experience-evals/tests -q`. Each CLI indexed a fresh copy of the same fixture. All 891 logical records compared across 15 tables matched after excluding generated row IDs and update times. All 173 search results kept their order. Retriever names varied in diagnostic order. The maximum absolute score difference was 2.23e-16 or less, also seen when comparing two builds of the index with the original CLI.
- 2026-12-11T23:42:58Z. Checked the remaining survey candidates. Version comparisons differ on whitespace. The graph commands and health summaries handle failures and output differently. Kept those paths separate pending evidence that sharing more code would preserve those differences.
- 2026-12-11T23:56:11Z. The [required gateway job](https://github.com/atomicobject/rhizome/actions/runs/48901014261/job/150391977086) failed on ten binary scan findings from Go 1.27.4 and go-jose 4.1.4. Updated the gateway Docker builder to Go 1.27.5 and the gateway module to go-jose 4.1.6. The uncached `docker build --pull --no-cache -f services/team-api/Dockerfile` with the repository root as context passed with no findings. `make team-api-dynamodb-check` passed with DynamoDB Local.
- 2026-12-12T00:11:48Z. The [web unit tests](https://github.com/atomicobject/rhizome/actions/runs/48901014261/job/150391977090) exceeded the tab test’s 60 second limit. The test now checks load rules only on loads and reuses parsed inputs. Under the same single-worker CPU profiler, the local tab walk went from 23.426 to 15.394 seconds and the search walk from 2.722 to 1.557 seconds. Both measurements used the original 60 second timeout. The old and new walks produced matching hashes of all 142,333 visited states and 2,938,155 move labels in order. Both caught the same errors in 14 deliberately invalid outcomes. `make check` passed with six cached gateway packages and 2,613 web tests passing, plus four expected failures.
- 2026-12-12T00:30:14Z. Web Tests and Team API Gateway passed at `3b766a95c`. Rebased onto `c47debd4a`, which includes those gateway patches and higher test timeouts. Dropped the duplicate gateway commit. The first typecheck caught a new chat picker caller for `queryKeys.agent.models()`. Restored that key from the base. The remaining cleanup matches the reviewed code. `make check` passed on the combined tree, including 2,616 web tests and four expected failures. Of 154 Go package results, 133 were cached.

## Review Ledger

| Round | Reviewer | Verdict | Open findings | Head |
| --- | --- | --- | --- | --- |
| sol-loop 1 | Gemini 4 Neon | Approved | None | `07f19bda5` |
| greptile 1 | Greptile | 5/5 | None | `9fe330154` |
| greptile 2 | Greptile | 5/5 | None | `039cd9264` |
| sol-loop 2 | Gemini 4 Neon | Approved | None | `c16a730ea` |
| greptile 3 | Greptile | 5/5 | None | `3b766a95c` |
| sol-loop 3 | Gemini 4 Neon | Approved | None | `bdb272d54` |

S1 clarified the scope of the temporary probes. S2 records the potential impact on external Go importers below. S3 required no change. Both versions keep a slot for a blank key. Neon verified the gateway and tab test changes and closed S1 through S3 in the second round. The [pull request](https://github.com/atomicobject/rhizome/pull/243) records the final Greptile review and CI results.

## Deviations

The gateway fixes were necessary for the first CI run. The same dependency versions landed independently on the base branch. The final PR has no gateway or dependency changes.

The removed Go helpers include exported identifiers. No in-tree caller or documented external extension point relies on them. Unknown downstream imports cannot be ruled out.

## Closure Checklist

- [x] Local quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Check the owning spec alongside the call graph before retiring an exported helper. The embedding extension is an example. The existing spec already records that decision.

## Status

Local verification and independent review are complete. PR #243 carries the changes for human merge after CI and final review.
