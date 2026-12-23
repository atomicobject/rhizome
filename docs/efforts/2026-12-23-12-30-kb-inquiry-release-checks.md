---
type: EffortNote
id: "EFF-2026-12-23-12-30"
aliases: ["EFF-2026-12-23-12-30"]
name: "Keep KB inquiry in scope and find note headlines"
created-at: "2026-12-23T17:30:19Z"
status: complete
summary: "Check client product boundaries and lexical retrieval on installed KBs."
governing-specs: ["[[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]]","[[docs/specs/technical/ontology-graphql-query-contract|SPEC-0042]]"]
closed-at: "2026-12-23T18:18:12Z"
pull-requests: ["#355"]
---

# Keep KB inquiry in scope and find note headlines

## Scope

Fix two issues found during installed KB checks. A client can see an out-of-product workflow through a linked step in verbose inquiry. A typed keyword query can skip a note's authored headline or introduction when the note has sections. Preserve the existing audience rules, search limits and relevance ordering. Exclude live vault edits, release publication, embedding configuration and changes to unrelated readers.

## Spec Set (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]] (last updated 2026-12-21)
- [[docs/specs/technical/ontology-graphql-query-contract|SPEC-0042]] (last updated 2026-12-23)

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

Product-scoped client inquiry returns the selected records without hydrated endpoints or raw note bodies. It keeps links to visible hits and resolves citations separately against unrestricted Sources in scope. It withholds ambiguous references, files with a hidden owner and citations it cannot check. Team results retain their detail. The scope metadata still identifies the registered products.

Typed Markdown keyword queries now search the authored title and opening prose before the first heading. Catalog version 34 refreshes existing indexes. The new rows do not occupy unified search result slots. The fresh and upgraded indexes produced identical survey output on the evaluation snapshot. A single keyword found all nine matching headlines, up from six.

## Execution Notes

- 2026-12-23T17:30:19Z — Started from e628b2b9c. In a two-product fixture, verbose client inquiry returned another product's parent name and ID. Compact inquiry omitted both. On a private snapshot, a typed keyword query returned six of nine Assertions with the term in their headline. The survey found eight through both Assertions and YAML claims.
- 2026-12-23T17:32:00Z — Four models kept rollout conditional and distinguished shared records from personal pursuits. Each omitted at least one operational condition. A synthetic ingest kept a restricted audit finding out of six refreshed Areas and the client packet. The snapshot had the same ontology diagnostics and stale Neighborhood finding before and after ingest.
- 2026-12-23T17:43:00Z — Built the CLI with `make build`. On isolated copies, ran `rzm init`, `rzm init --check` and `rzm index`, then replayed typed queries and installed inquiry in both output modes. Both kept the selected step without the other product's parent. The installed survey covered nine of nine matching headlines, up from eight. Area, graph and Concept checks passed. The additional Astra run included previously omitted safeguards. A single repeat cannot establish model performance.
- 2026-12-23T17:54:30Z — The first `make check-full` exposed an additional search row in a Unicode fixture. Asserted the new row separately before comparing the original parser baseline. A stuck router concurrency test was interrupted after five minutes. That package and two harness packages with timing failures passed a focused race rerun. Added a sealing check and test for stale introduction rows.
- 2026-12-23T18:03:00Z — `make check-full CHECK_JOBS=2 GO_TEST_PACKAGES=5` passed Go race tests but the shell default Node 26 left localStorage undefined in web tests. Switched to the repository's pinned Node 22.23.1 via mise.
- 2026-12-23T18:04:10Z — `mise exec -- node --test pkg/app/cli/init/testdata/kb/*.test.mjs` passed all 544 tests. Rebuilt and reinstalled the starter. Claim-only searches kept ID, filename, relative, note and raw paths in both output modes. The reader withheld restricted and unresolved references and a locator naming a file in another product.
- 2026-12-23T18:09:00Z — With pinned tools, one of 3,194 web tests timed out waiting for Home graph retry. Running `mise exec -- npm test -- src/components/HomeTab.graph.test.tsx` in web passed all seven tests.
- 2026-12-23T18:16:17Z — `VITEST_MAX_WORKERS=5 mise exec -- make check-full CHECK_JOBS=2 GO_TEST_PACKAGES=5` passed static checks, race tests (some cached), web tests and state models. The Python fixture still expected the old keyword help in seven GraphQL fields. Updated only those seven descriptions.
- 2026-12-23T18:18:12Z — `RZM_TEST_BINARY="$PWD/bin/linux/integration-test/rzm" mise exec -- make integration-packages integration-mixed GO_TEST_PACKAGES=5` passed against the same binary, completing the remaining full-gate targets. The closure drift pack and effort drift report showed two previously delivered stories still marked ready. Both predate this effort. This work covers only part of each story and leaves their status unchanged.
- 2026-12-23T18:22:20Z — `mise exec -- ./scripts/rzm validate` and `mise exec -- ./scripts/rzm agent validate frozen-scope-drift --max-issues 1000` reported zero issues. In `mise exec -- make check-changed BASE_REF=origin/main GO_TEST_PACKAGES=5`, the sandbox shutdown timing assertion failed. The entire affected module passed with `mise exec -- go test -mod=readonly -tags fts5 -count=1 ./...` in tools/cloudproto/aws/direct.

## Deviations

The user requested Opus for review and Astra for implementation. Opus ran the review loop. Scope checks also exposed restricted raw file paths in unscoped client inquiry, so the citation fix covers that reader mode too.

## Review Ledger

| Round | Reviewer | Verdict | Open findings | Head |
| --- | --- | --- | --- | --- |
| sol-loop 1 | Claude Opus 5.6 | Changes | Retain valid citations outside the result page and check stale introduction rows at sealing. | 5df949630 plus working changes |
| sol-loop 2 | Claude Opus 5.6 | Approved | Prior findings resolved. Addressed relative names, shared files, file locators and a spec typo in the next pass. | 5df949630 plus working changes |
| sol-loop 3 | Claude Opus 5.6 | Approved | Keep ambiguous matches withheld. See follow-ups below. | 5df949630 plus final code changes |

Greptile and CI verdicts belong to the pull request and must clear before merge.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Two rare cases can hide valid citations when filenames collide. A hidden file can share a basename with a visible file, and a partial path or stem can shadow an exact path or ID. The evaluation snapshot had neither collision across all 69 Sources. Keep the conservative behavior here. A follow-up could resolve locators against a specific Source and compare exact and partial matches before selecting an owner.

Check the returned evidence as well as command exit codes. Strict quote verification skips timestamp locators. The inquiry reader opened all 1,448 cited passages without a hash warning.

## Status

Verified on the branch. No release or live vault edits.
