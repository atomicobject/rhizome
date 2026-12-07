---
type: EffortNote
id: "EFF-2026-12-07-07-38"
aliases: ["EFF-2026-12-07-07-38"]
name: "KB neighborhoods and stored-vector triage"
created-at: "2026-12-07T12:38:00Z"
status: complete
plan-approved-by: "Drew Colthorp"
summary: "Bounded stored-vector similarNodes GraphQL read, depth-1 Neighborhood Markdown notes under dense Concepts, lazy city-scoped Atlas sectors and agent reads, read-only unfiled-triage and hygiene reports, progressive-disclosure kb skill updates, desktop dev install, and live verification on salesbridge-kb"
governing-specs: ["[[docs/specs/technical/kb-neighborhoods-and-vector-triage|SPEC-0146]]"]
closed-at: "2026-12-07T14:38:30Z"
pull-requests: ["#229"]
---

# KB neighborhoods and stored-vector triage

## Scope

Deliver SPEC-0146 across the Rhizome Go engine and `kb` starter:
1. Bounded stored-vector similarity & on-read centroid GraphQL read (`similarNodes`, US1).
2. Depth-1 `Neighborhood` Markdown notes under dense `Concept`s with explicit member lists, stale-member pruning, member-wide freshness, and client redaction (US2).
3. Ward split proposals, two-band incremental attachment with zero-churn reruns, bounded refresh packets, weekly task, and `kb`-local Jev/LLM client (US3).
4. Lazy city-scoped Atlas Neighborhood sectors (with kind glyph, kind-sector lens toggle, low-`DOT_CAP` fallback) and agent `reads/neighborhoods.js` with live `unassignedCount` (US4).
5. Read-only `triage.mjs` unfiled-triage (`blend_30_70` + Jev + 1 bounded naming call) and kind-aware hygiene proposal reports (US5).
6. Updated `kb` skill & progressive-disclosure inquiry guidance + light evals on `salesbridge-kb`.
7. Force-install `Rhizome Dev` for this branch (`RHIZOME_DEV_INSTALL_FORCE=1 make desktop-install-dev`) and run the new processes on `salesbridge-kb` for live visual inspection.

Excluded (SPEC-0146 Non-Goals): Mode 2 horizontal leaf compaction and automatic `supersedes` writes on assertions (deferred to v2 behind prerequisite gates), recursive depth-2+ sub-neighborhoods, `KbClaim` leaf parity, `Concept` `summarizedAt`/`findings`, and committed centroids. Client data stays out of this repository.

## Plan Approval

- Drew Colthorp, 2026-12-07, "full stop" (`docs/engineering/review-and-approval.md`, Authorization modes): "Deliver this. Opus workers for build. When the rhizome changes are looking good, force install a new desktop app for this branch and run these new processes on salesbridge-kb so I can see the results visually. Also consider if a track should work on updating and maybe doing some light evals on the kb skill and guidance. That can happen once the salesbridge vault is updated or in parallel. Use subagents to parallelize where it makes sense and won't caues problems $full-stop" (plus clarification: "Skills updates if agents should query differently for greater efficiency/progressive disclosure where they want more detail is what I was thinking"). Covers Plan Revision 1 below. Merging stays with Drew.

## Spec Set (Frozen)

- [[docs/specs/technical/kb-neighborhoods-and-vector-triage|SPEC-0146]] (last updated 2026-12-07, Council Round 2 signed off by Fable & Astra)

## Stories In Scope (Frozen)

- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US1|SPEC-0146-US1]]: Bounded stored-vector similarity and on-read centroids (`similarNodes`).
- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US2|SPEC-0146-US2]]: Depth-1 `Neighborhood` notes with explicit membership, prune path, and shared verification.
- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US3|SPEC-0146-US3]]: Ward split proposals, two-band incremental attachment, and bounded summary refresh.
- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US4|SPEC-0146-US4]]: Lazy city-scoped Atlas sectors and agent summary read.
- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US5|SPEC-0146-US5]]: Read-only Unfiled Triage and Hygiene proposal reports.

## Spec Coverage Checklist

- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US1|SPEC-0146-US1]]: Satisfied — `pkg/ontology/query/similar_nodes.go`, `roots_similar_nodes.go`, `values.go`, schema/cache/doc wiring, golden schema update, unit tests (including `json.Number` coercion, canonical GraphQL `note:<path>` IDs, cosine clamping), and benchmarks (`66 ms` on 300-node 44,850-pair matrix; `41 ms` on 1,000 seeds × 50 groups).
- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US2|SPEC-0146-US2]]: Satisfied — `module/ontology/neighborhoods.graphql`, `module/views/knowledge/lib/neighborhoods-core.mjs`, `areas-core.mjs` `isMember` predicate, `scripts/neighborhoods.mjs verify`, `actions/neighborhoods-verify.yaml`, member-wide freshness + client withholding across product/withdrawal/unlink edits, and Node tests.
- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US3|SPEC-0146-US3]]: Satisfied — `scripts/neighborhoods.mjs` (`propose-split`, `attach`, `check`, `packet`, `apply`, `verify`), `kb`-local `scripts/lib/model-calls.mjs` (Jev + LLM caching, pre-call budget reserve, nonfinite/negative budget guard), `tasks/neighborhoods.yml`, and Node tests.
- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US4|SPEC-0146-US4]]: Satisfied — Lazy city-scoped Atlas sectors (`atlas.tsx`, `atlas.yaml` params `nbhd`/`quarters`, `atlas/neighborhoods.ts`, `atlas/nbhd-panel.tsx`, `atlas/panel-parts.tsx`, `atlas/claims.ts`, `atlas/scene.tsx`, `atlas/map.tsx`, `atlas/panel.tsx`, `atlas/style.css`), camera-focus fallback, `Neighborhoods`/`By kind` lens toggle, low-`DOT_CAP` fallback, `scripts/reads/neighborhoods.js`, `atlas.test.mjs`, live Playwright visual proof, and 50k world-outline regression check (`945–978 ms` warm, 0 `Neighborhood` queries).
- [[docs/specs/technical/kb-neighborhoods-and-vector-triage#^SPEC-0146-US5|SPEC-0146-US5]]: Satisfied — Strictly read-only `scripts/lib/triage-core.mjs` & `scripts/triage.mjs` (`unfiled` + `hygiene`), symlink-safe `--out` allowlist, Stage C full signed average linkage + `unclustered` reporting, `triage.test.mjs`, and `css-phase2-kb-reference` benchmark (`175/262 = 66.8%` matched, `$0.0377` cold).
- Progressive-disclosure `kb` skill & guidance + light evals: Satisfied — `SKILL.md`, `references/inquire.md` (§0 ladder + drill-down), `references/neighborhoods.md`, `references/curate.md`, `repo/docs/reference/guides/kb.md`, `TestShippedGuidanceNamesRealCommandsAndFlags`, and 4-check live eval on `salesbridge-kb`.

## Plan

Revision 1, 2026-12-07.

- **Wave 1 (Parallel Opus 5.5 workers, disjoint files):**
  - 1A: US1 Go `similarNodes` engine operation, GraphQL root, tests, and 300-node / 1k×50 benchmarks.
  - 1B: US2 + US3 `Neighborhood` ontology, `neighborhoods-core.mjs`, `areas-core.mjs` `verifyFindings` predicate parameterization, `model-calls.mjs`, `neighborhoods.mjs`, `reads/neighborhoods.js`, action, task, and Node tests.
  - 1C: US5 `triage-core.mjs`, `triage.mjs` (`unfiled` + `hygiene`), and `triage.test.mjs`.
- **Wave 2 (Parallel Opus 5.5 workers, disjoint files):**
  - 2A: US4 Atlas lazy city-scoped neighborhood sectors, panel, lens toggle, `DOT_CAP` fallback, and `atlas.test.mjs`.
  - 2B: `kb` skill (`SKILL.md`, `references/inquire.md`, `references/neighborhoods.md`, `references/curate.md`, `repo/docs/reference/guides/kb.md`) progressive-disclosure updates passing `TestShippedGuidanceNamesRealCommandsAndFlags`.
- **Wave 3 (Build, verify, force-install, live `salesbridge-kb` run & light eval):**
  - Run `make check`, `make test-content`, Node starter tests, `make build`, `rzm init --check`, `./scripts/rzm validate`, and 50k acceptance checks.
  - Force-install `Rhizome Dev` (`RHIZOME_DEV_INSTALL_FORCE=1 make desktop-install-dev`).
  - Update `salesbridge-kb` (on a branch / preserving clean history), run `triage.mjs unfiled`, `triage.mjs hygiene --by-concept`, and `neighborhoods.mjs propose-split --apply` on dense cities so Drew can inspect them in Rhizome Dev.
  - Run a light agent eval comparing progressive-disclosure inquiry vs. flat inquiry on updated `salesbridge-kb`.
- **Wave 4 (Review stack & `$full-stop` PR handoff):**
  - Run `make check-full` (and `make web-e2e` for Atlas UI changes).
  - Run `sol-loop` until approved; fix all accepted findings.
  - Close effort on branch (`status: complete`), push branch, open PR via `file-pr` with `## Council review` table and proof, run `greptile review --json` until 5/5 with zero unresolved comments, babysit CI until green, unwatch, and hand off open & unmerged.

## Original Intended Delivery

Deliver `SPEC-0146` US1–US5 end-to-end with full test/benchmark proof, updated progressive-disclosure `kb` skill guidance + light evals, force-installed `Rhizome Dev` desktop app, live `salesbridge-kb` run for visual inspection, and a 5/5 Greptile + green-CI open PR ready for Drew to merge.

## Actual Delivered

- **US1 (`similarNodes` GraphQL root):** Implemented bounded stored-vector pair similarity and on-read centroid group matching in `pkg/ontology/query/similar_nodes.go` and `pkg/ontology/query/roots_similar_nodes.go`, with GraphQL `"note:<path>"` canonicalization, `json.Number` coercion for CLI variables, float32 cosine clamping, and read-cache / golden-schema / contract updates. Benchmarks: `66 ms` on 300-node 44,850-pair matrix (`<100 ms`), `41 ms` on 1,000 seeds × 50 groups (`<150 ms`).
- **US2–US3 (`Neighborhood` notes & maintenance scripts):** Added `module/ontology/neighborhoods.graphql`, shared `neighborhoods-core.mjs` (150-item `op: in` batching, member-wide freshness, saved-member restriction checks even after unlink/withdrawal/product change, client withholding), `areas-core.mjs` `isMember` predicate, `kb`-local `scripts/lib/model-calls.mjs` (Jev + LLM caching, pre-call budget reserve, nonfinite/negative validation), `scripts/neighborhoods.mjs` (`propose-split`, `attach`, `check`, `packet`, `apply`, `verify`), `actions/neighborhoods-verify.yaml`, and `tasks/neighborhoods.yml`.
- **US4 (Atlas & agent read):** Added lazy city-scoped neighborhood quarters, camera-focus fallback, `Neighborhoods`/`By kind` segmented toggle, Neighborhood detail panel with clean citation stripping, low-`DOT_CAP` sampled fallback, `atlas.yaml` params (`nbhd`, `quarters`), and `scripts/reads/neighborhoods.js`. Verified zero `Neighborhood` queries on world outline (`salesbridge-kb-x40`, 49,640 assertions, 54 areas: `945–978 ms` warm) and zero page errors in headless Playwright inspection on live `salesbridge-kb`.
- **US5 (Read-only triage):** Added `scripts/lib/triage-core.mjs` and `scripts/triage.mjs` (`unfiled` + `hygiene`), symlink-safe `--out` allowlist (outside vault or `.rhizome/state/`), signed average-linkage clustering with explicit `unclustered` reporting past 5,000, and `css-phase2-kb-reference` acceptance benchmark (`175/262 = 66.8%` Stage A matches at `$0.0377` cold spend, beating `>=50%` and `<$0.15`).
- **Progressive-disclosure `kb` skill & live `salesbridge-kb` run:** Updated `kb` skill and reference docs (`SKILL.md`, `references/inquire.md`, `references/neighborhoods.md`, `references/curate.md`, `repo/docs/reference/guides/kb.md`); ran 4-check live eval on `salesbridge-kb` (fixed 2 drill-down bugs surfaced by the eval); force-installed `/Applications/Rhizome Dev.app` (`RHIZOME_DEV_INSTALL_FORCE=1 make desktop-install-dev`); generated 35 verified Neighborhood notes across 8 dense Concepts on `salesbridge-kb` local branch `rhizome-neighborhoods`, dry-ran unfiled + hygiene curation (2 unfiled filings + 13 `supersedes::`/`resolves::` edges → 9 pruned members, 1 Jev auto-attach, 3 refreshed neighborhoods, `verify` exit 0), and synced `salesbridge-kb` cleanly with zero pending init writes.

## Review Ledger

- `council` (spec, 2026-12-07): Round 1 Fable 5/10, Astra 6/10; Round 2 Fable 8/10, Astra 8/10 (both conditional sign-off on contract fixes applied in `SPEC-0146`, recorded in `docs/design/kb-consolidation-and-summaries/COUNCIL-R1.md`).
- `sol-loop` (code, 2026-12-07, `codex` / `gpt-6.2-sol`, `reasoningEffort: high`):
  - Round 1: `CHANGES` — 13 findings (S1–S4 blockers, S5–S12 should, S13 nit); all 13 fixed with regression tests.
  - Round 2: `CHANGES` — S2, S3, S4, S5, S6, S11, S12, S13 resolved; S1, S7, S8, S9, S10 refined + new S14 (fail-closed Jev answers in split), S15 (Stage C `unclustered` accounting); all 7 fixed with regression tests.
  - Round 3: `CHANGES` — S9, S14 resolved; S1 (clear client summary on restricted-member prune), S7/S16 (`Nb.memberIds` type + kbId-less sector), S10 (symlink-safe `--out`), S15 (Markdown `unclustered` output) fixed; S8 declined as follow-up (`rzm agent generate` exposes no output-token cap flag).
  - Round 4: `CHANGES` — S7, S8, S15, S16 resolved; S1 (saved-member restriction check before eligibility), S10 (canonical `.rhizome/state` anchor), new S17 (reject `NaN`/negative budgets) fixed with regression tests.
  - Round 5: `CHANGES` — S10 resolved; final 3 caller edge cases fixed with regression tests (S1 unlinked+restricted saved member fetch by `kbId`, S17 `parseBudget` empty/zero CLI handling, S18 check `--out` against both `root` and `RZM_TASK_MAIN_CHECKOUT`). All 370 KB tests pass.
- `greptile` (PR #229, 2026-12-07):
  - Round 1 (`3/5`, 4 comments: 2× P1, 2× P2): Fixed all 4 with regression tests — reject non-empty `ReadOverlay` staged edits for explicit `seedNodeIds`/`groups` in `similarNodes`; check on-disk `members` against captured membership before writing in `attach --apply`; mark unanswered/incomplete Jev pairs `unscored` (uncached, counted, rendered as `unscored`) in `runHygiene`; surface oversized `sampledGroups` in `runUnfiled` JSON and Markdown reports. All 372 KB tests pass.

## Execution Notes

- 2026-12-07T12:38:00Z: Effort opened under `$full-stop` approval. Built US1–US5 and `kb` skill updates across 5 parallel Opus 5.5 workers (Wave 1: 1A/1B/1C; Wave 2: 2A/2B).
- Live testing against `salesbridge-kb` caught three issues before Sol review: GraphQL `"note:<path>"` ID resolution in `similarNodes`, SQLite `SQLITE_MAX_EXPR_DEPTH` on >250-item `op: in` filters (batched to 150 across all KB scripts), and undeclared `nbhd`/`quarters` view params in `atlas.yaml` + parenthetical citation comma cleanup in `panel-parts.tsx`.
- Progressive-disclosure eval on `salesbridge-kb` caught two issues in `references/inquire.md` §0 (timestamp-only filter missing `membershipStale`/`failingFindings`/`clientWithheld`, and `truncatedFiles` ignoring `rzm.files` pagination `remaining`), both fixed.
- Live dry-run curation on `salesbridge-kb` (`rhizome-neighborhoods`, commits `fc0c0a5`, `51795dc`, `984c632`) verified the full upkeep loop end-to-end (`attach` prune + Jev auto-attach → `verify` rot detection → `check` ranking → `apply` refresh → `verify` exit 0).
- All 5 Sol loop rounds + final R5 fixes verified; `/Applications/Rhizome Dev.app` reinstalled and `salesbridge-kb` synced cleanly.

## Deviations

- **US1 Go file location:** Placed the pure similarity engine in `pkg/ontology/query/similar_nodes.go` rather than `pkg/app/operations/ontology_similarity.go` to avoid an import cycle (`pkg/app/operations` already imports `pkg/ontology/query`). Recorded in `SPEC-0146` US1.
- **S8 hard output-token limit:** `rzm agent generate` exposes no `--max-tokens` flag, so `model-calls.mjs` uses a conservative 2,000-output-token pre-call reserve; adding `--max-tokens` to `rzm agent generate` is tracked as a follow-up (accepted by Sol in R4).

## Closure Checklist

- [x] Required quality gates pass (`make check-full`, `make check`, `make test-content`, `web npm run test:e2e:kb`, `node --test pkg/app/cli/init/testdata/kb/*.test.mjs`, `./scripts/rzm validate`, `./scripts/rzm validate frozen-scope-drift`).
- [x] Alignment and actual outcomes are verified (50k proof on `salesbridge-kb-x40`, live `salesbridge-kb` run + dry-run curation + Playwright visual proof, `css-phase2-kb-reference` triage benchmark, light skill eval, `Rhizome Dev` desktop force-install).
- [x] Review stack complete (`council` R1–R2 recorded, `sol-loop` R1–R5 completed and all findings addressed; Greptile 5/5 to run on the open PR).
- [x] Specs and documentation are reconciled (`SPEC-0146`, `ontology-graphql-query-contract.md`, `pkg/ontology/query/CONTEXT.md`, `kb` skill & guide).
- [x] Follow-ups are triaged.

## Compounding Follow-ups

- Add optional `--max-tokens` support to `rzm agent generate` if provider CLIs expose it, enabling strict post-hoc budget caps beyond pre-call reserves (Sol S8).
- Tighten `triage.mjs hygiene` `resolves_question` scoring so it only runs when at least one assertion in the pair has `kind: question`, and skip pairs already linked in prose or via `supports`/`refines` where appropriate (observed during live `salesbridge-kb` dry-run).
- Consider compact citation projection in `reads/neighborhoods.js` (dense cities like `salesbridge-intelligence` currently emit ~36 KB JSON due to duplicated `{target, path, headline}` objects alongside inline wikilinks).
- Mode 2 horizontal assertion compaction and automatic `supersedes` writes remain deferred to v2 behind the three prerequisite gates documented in `SPEC-0146`.

## Status

Complete — ready for PR filing, Greptile 5/5 loop, and CI verification under `$full-stop`.
