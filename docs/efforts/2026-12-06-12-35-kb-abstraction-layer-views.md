---
type: EffortNote
id: "EFF-2026-12-06-12-35"
aliases: ["EFF-2026-12-06-12-35"]
name: "KB abstraction layer and vault views"
created-at: "2026-12-06T17:35:41Z"
status: complete
plan-approved-by: "Drew Colthorp"
summary: "Area notes, groupCounts engine read, citation checker, weekly maintenance task, and Atlas, Boards, Strata and Structure views for the kb starter, proven on SalesBridge and a 50k-claim copy"
governing-specs: ["[[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]]"]
closed-at: "2026-12-06T22:59:57Z"
pull-requests: ["#223"]
---

# KB abstraction layer and vault views

## Scope

Deliver SPEC-0145 in the kb starter and the engine: region Area notes, live outline (membership, rollups, since-summary delta computed on read), the `groupCounts` engine read, the citation checker with audience filtering, the weekly scored maintenance task, and Atlas, Boards, Strata and Structure on one outline read. Then set up salesbridge-kb on a local branch with real area data, and prove it in running Rhizome on the real KB and on a generated 50,000-claim copy.

Excluded (SPEC-0145 Non-Goals): platform Area interface, membership rule DSL, fingerprints, cached rollups, stored positions, automatic split/merge, embedding clustering, Tours, Orbits, migrating the existing KB views off `ORIENTATION_QUERY`. Client data (SalesBridge content, comps, the synthetic copy) stays out of the repository.

## Plan Approval

- Drew Colthorp, 2026-12-06, "full stop" (docs/engineering/review-and-approval.md, Authorization modes): "deliver this, then get it set up, data created etc so I can use these in rhizome in salesbridge-kb? I want to be able to use these to see how it all comes together in actual rhizome running on a real kb before merging." Covers plan revision 1 below. Merging stays with Drew.

## Spec Set (Frozen)

- [[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]] (last updated 2026-12-06)

## Stories In Scope (Frozen)

- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US1|SPEC-0145-US1]]: A view or script asks the engine for counts of a type's records grouped by field values and gets them from the index in one bounded request.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US2|SPEC-0145-US2]]: A KB maintainer describes about 5 to 6 regions as Area notes that link concepts and name domain tags, and Rhizome validates them.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US3|SPEC-0145-US3]]: Every area shows live counts, recent activity and a "since this summary" delta computed on read, so numbers never wait for a maintenance run.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US4|SPEC-0145-US4]]: A script verifies that every finding cites current, non-superseded, audience-appropriate member claims, and views show findings that fail.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US5|SPEC-0145-US5]]: A weekly scheduled task scores every area with a model-free check, and its prompt refreshes only the top few areas from bounded packets.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US6|SPEC-0145-US6]]: A person sees the KB as a map: areas are regions, concepts are cities, confidence is terrain, and the map stays recognizable as the KB grows.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US7|SPEC-0145-US7]]: A person zooms from the top board of areas into an area board whose items render in typed lenses, and from there into concepts and claims.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US8|SPEC-0145-US8]]: A person sees how understanding formed over time: a river of themes with source pins, a hover card, and click to zoom.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US9|SPEC-0145-US9]]: A person sees the KB's structure as a circle pack: areas contain child areas and concepts, sized by live counts.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US10|SPEC-0145-US10]]: The layer and views are measured on the real SalesBridge KB and on a generated 50,000-claim copy, and stay usable on both.

## Spec Coverage Checklist

- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US1|SPEC-0145-US1]] (`groupCounts` engine read): implemented in `pkg/ontology/query/roots_group_counts.go`, `roots_group_reads.go`, and `pkg/store/ontology_group_counts.go` with `EACH`/`SET`, `DAY`/`WEEK`/`MONTH`/`QUARTER`, `also`, `classes`, `firstClass`, `required`, `distinct`, and shared per-request reads; documented in `pkg/ontology/query/CONTEXT.md` and `docs/specs/technical/ontology-graphql-query-contract.md`; verified by Go unit tests, 50k benchmark, and 10,591/10,591 exact count checks on x40.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US2|SPEC-0145-US2]] (Area notes in `kb` starter): `Area` type on `areas/**/*.md` with `PARENT` role, `citedAssertions` excluded from membership, empty states, kb skill Areas reference; verified by starter Go tests and `rzm init --restore kb` on `salesbridge-kb` with 8 real Area notes.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US3|SPEC-0145-US3]] (Live rollups & since-summary delta): shared pure `areas-core.mjs`, `lib/outline.ts`, shared `isOpen` rule in `lib/kinds.ts`, `tooBig` flag, and `reads/areas.js` code-mode read; verified by 290 Node tests and exact 50k recount.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US4|SPEC-0145-US4]] (Citation verification & audience filtering): `areas.mjs verify`, action `kb/areas-verify`, `team-only`/`leadership` filtering for `client` areas, inline failing-finding markers in views; verified by unit tests and `areas.mjs verify` exit 0 on `salesbridge-kb`.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US5|SPEC-0145-US5]] (Weekly scored maintenance task): `module/tasks/areas.yml`, `areas.mjs check` / `packet` / `apply`, and `kb-graph.mjs apply` touched-area reporting; verified by unit tests and real `salesbridge-kb` packet runs.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US6|SPEC-0145-US6]] (Atlas): cartographic map, deterministic Voronoi regions, world scaling at 50k (`0.17` vs `1.0` real), sampled marks past cap, real claims on arrival, screen-size labels, terrain & time lens, and shared camera/chrome; verified by Node tests, Playwright, and real + 50k screenshots (desktop light/dark, zoomed, phone).
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US7|SPEC-0145-US7]] (Boards): nested boards, typed lenses (risk matrix, decision timeline, kind breakdown), sticky-note citation links, and shared camera/chrome (no depth slider); verified by Node tests, Playwright, and screenshots.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US8|SPEC-0145-US8]] (Strata): source-dated time river, source pins with hover card, band/period zoom, synced minimap, and shared camera/chrome; verified by Node tests, Playwright, and screenshots.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US9|SPEC-0145-US9]] (Structure): circle pack with health-colored claim dots, exact batch-dot rendering at 50k (49,640 total), free pan/zoom and shared camera/chrome, clean finding prose; verified by Node tests, Playwright, and real + 50k screenshots.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US10|SPEC-0145-US10]] (50k proof — partial): synthetic 50k vault built outside the repo (`salesbridge-kb-x40`, 49,640 claims), all four views proven with exact counts and no capped notice; running-server uncached outline is 1.5 s and warm is 0.2–0.35 s, while fresh-server first open is 2.4–3.2 s due to Rhizome's ~3 s startup readiness gate floor (above the 2 s cold target; logged as a general capability gap, so US10 remains `ready`).
- Deviation scope addition — [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US11|SPEC-0145-US11]] (Full window & responsive phone layout): full-window toggle across custom views with URL/reload persistence and responsive phone drawers/sheets across all four views.

## Plan

Revision 1, 2026-12-06.

### Current gap

The kb starter has no level above Concept, and its views load every assertion in one `first: 5000` query (`views/knowledge/lib/queries.ts` `ORIENTATION_QUERY`), which caps around month 6 at SalesBridge's rate. The engine has no read that returns totals without rows. Comps for the four views exist outside the repo (`~/Developer/rhizome-prototypes/fractal-comps`) and use d3-free vanilla JS that must be ported into React views with no new imports.

### Contracts fixed by this plan

- `groupCounts(type, by, filters, first)` exactly as SPEC-0145 US1.
- Area note shape exactly as SPEC-0145 Key entities; ontology type `Area` on `areas/**/*.md`; `Assertion.concepts` `@neighbors(direction: BOTH, type: "Concept")` if the engine lane needs a groupable field.
- One pure shared module (`views/knowledge/lib/areas-core.mjs`, copied to `scripts/lib/` like `locators-core.mjs`) owns membership, rollups, since-summary, scoring, display home and deterministic layout seeds; `lib/outline.ts` owns the view-side reads; `scripts/areas.mjs` and `scripts/reads/areas.js` use the same core.

### Lanes and batches

1. **Engine lane** (worktree, Opus 5.5 xhigh): `groupCounts` in `pkg/ontology/query` with tests, a 50k benchmark, and docs. Exit: tests green, benchmark under the US1 budgets.
2. **Scale lane** (outside repo, Opus 5.5): `make_scaled_vault.py` and `~/Developer/rhizome-prototypes/salesbridge-kb-x40` (about 50k claims, area notes). Exit: vault indexes with the branch build.
3. **Starter lane** (worktree, Opus 5.5 xhigh): Area ontology, `areas-core.mjs`, `lib/outline.ts`, `areas.mjs` (`check`, `packet`, `verify`, `apply`), actions, `tasks/areas.yml`, code-mode read, `kb-graph.mjs apply` touched areas, skill reference, tests. Exit: starter tests green, `rzm init --restore kb` works on a scratch copy.
4. **Views lanes** (two worktrees after lanes 1 and 3 merge): Atlas + Structure; Boards + Strata. Ported layouts, one outline read, empty states. Exit: web typecheck/lint/tests green; screenshots on the real KB.
5. **Integration** (this checkout): merge lanes, full gate (`make check`, web checks), install the branch build for Rhizome Dev, set up salesbridge-kb on branch `rhizome-areas` (`rzm init --restore kb`, write area notes from packets), measure on real and 50k, screenshots.
6. **Review**: sol-loop, Greptile to 5/5, CI green, PR with council table, left open and unmerged.

### Validation

Go tests for `groupCounts`; node tests for `areas-core.mjs` and `areas.mjs`; web typecheck, lint and view tests; `make check`; measurements and screenshots recorded in Execution Notes.

## Original Intended Delivery

Deliver SPEC-0145 (US1–US10): the `groupCounts` engine read, region Area notes in the `kb` starter with live read-time rollups and since-summary deltas, the citation checker and audience filtering, the weekly scored maintenance task, and four views (Atlas, Boards, Strata, Structure) on one outline read — installed on a local branch of `salesbridge-kb` with real area data and proven on both `salesbridge-kb` and a 50,000-claim synthetic copy outside the repository, left open as an unmerged PR.

## Actual Delivered

- **Engine `groupCounts` read (US1):** implemented in `pkg/ontology/query/roots_group_counts.go`, `pkg/ontology/query/roots_group_reads.go`, and `pkg/store/ontology_group_counts.go` with `EACH`/`SET`, date bucketing, `also`, `classes`, `firstClass`, `required`, `distinct`, and per-request shared reads (`groupReads`). Updated `pkg/ontology/query/CONTEXT.md` and `SPEC-0042` (acknowledged in `EFF-2026-12-05-10-15`). Also fixed SQLite's 32,766 bound-variable limit in `GraphDocNoteEdgesForPaths` and ownership discovery, plus CLI per-call read freshness walks.
- **`kb` starter abstraction layer (US2–US5):** `Area` ontology type (`areas/**/*.md`, `PARENT` role, `citedAssertions` excluded from membership), shared pure `areas-core.mjs`, `lib/outline.ts`, shared `isOpen` rule (`lib/kinds.ts`), `areas.mjs` (`check`, `packet`, `verify`, `apply`), `kb/areas-verify` action, `tasks/areas.yml`, `reads/areas.js`, `kb-graph.mjs apply` touched-area reporting, and the kb skill Areas reference.
- **Four unified views + full-window mode (US6–US9, US11):** Atlas, Boards, Strata, and Structure ported without d3 onto one outline read and one shared camera/chrome module (`lib/camera.ts`, `lib/use-camera.ts`, `lib/canvas-chrome.tsx`, `lib/canvas-chrome.css`), with full-window mode across custom views and responsive phone layouts. All four views pass `rzm validate views` (27 views, 0 issues), 290 Node unit tests, `make web-typecheck web-typecheck-node`, `python3 scripts/quality/file_size.py`, and Go starter/query tests.
- **Real KB & 50k proof (US10 — partial):** Installed on `salesbridge-kb` (local branch `rhizome-areas`, 1,241 claims, 8 real Area notes, `areas.mjs verify` exit 0, served on port 7871 over Tailscale for interactive review) and proven on the synthetic 49,640-claim copy (`salesbridge-kb-x40`, outside the repo) with exact counts (10,591/10,591 checks), scaled Atlas world + sampled marks, and health-colored Structure batch dots. Running-server uncached outline is 1.5 s (warm 0.2–0.35 s); fresh-server first open is 2.4–3.2 s because Rhizome's startup readiness gate alone takes ~3 s at 50k, so US10 is kept `ready` (partial) rather than `satisfied`.
- **Two out-of-scope runtime bugs discovered during testing were spun off into separate unmerged PRs from `main`:** PR #221 (`fix/loopback-origin`, Greptile 5/5) and PR #222 (`fix/record-binding-invalidation`, Sol approved in 2 rounds).

## Execution Notes

Append timestamped UTC second-precision entries for decisions, surprises, learnings, validation, blockers, handoffs, and resumes.

- 2026-12-06T18:26:36Z: Entries before this one were reconstructed afterwards from commits and run logs; their times are approximate.
- 2026-12-06T13:05:00Z: Ran the plan's lanes in parallel through T3 delegate workers in worktrees (Opus 5.5): engine `groupCounts`, the starter's Area layer, and Structure, Boards, Strata and Atlas views on one view-model contract (`views/knowledge/vault/model.ts`, fed17ab96). The integrator merged each lane and wrote the adapter `vault/data.ts`.
- 2026-12-06T14:10:00Z: Decision: claims join areas through `Assertion.memberConcepts` (`@neighbors(direction: BOTH, type: "Concept")`), so a concept linked in either direction counts. It replaces the earlier per-direction pair of keys.
- 2026-12-06T14:30:00Z: Decision: added `Assertion.createdTime: DateTime @field(source: "createdAt")`. String fields cannot be range-filtered in the index, and "since this summary" needs `createdTime gt <summarizedAt>`.
- 2026-12-06T15:00:00Z: Surprise: indexing the 50,000-claim synthetic vault hit SQLite's 32,766 bound-variable limit in `GraphDocNoteEdgesForPaths` (fixed, 15c01f696) and again in full-index ownership discovery on re-index (fixed in its own lane).
- 2026-12-06T15:40:00Z: Decision: product scope is a trailing `products` SET key on every outline call. A group with an empty products set is shared and stays in every scope, so a multi-product KB needs no new read (spec Requirements, multi-product MUST).
- 2026-12-06T16:20:00Z: salesbridge-kb setup on local branch `rhizome-areas` (never main): `rzm init --restore kb` from the branch build, with `--take` for 11 installed view files that diffs showed were unmodified pre-#218 copies, not customizations. Eight Area notes were written and summarized by an agent running the task prompt; `areas.mjs verify` exits 0. The vault's `rhizome.devBinaryDir` points at this worktree's `bin` on that branch only.
- 2026-12-06T17:00:00Z: Measured on salesbridge-kb (1,241 claims, 8 areas): outline read 0.3 s, `areas.mjs check` 0.6 s, 0 unfiled claims. `groupCounts` at 50k in the benchmark: kind×confidence 201 ms, memberConcepts SET × tags SET 146 ms, month × tags filtered 194 ms.
- 2026-12-06T18:20:00Z: Surprise on real data: SalesBridge was ingested in December, weeks after its October and November meetings, so a river built on claim creation dates collapsed into one block, and briefs with only a file-name date had no pins. Strata now dates claims by their source's recorded date (or the file-name date), and only undated claims fall back to their creation week (b30054193; spec US8 updated).
- 2026-12-06T18:55:00Z: Drew compared the live views with the comps: "they aren't as rich or as nice as the original cuts." Cause: views drew only grouped counts, no relations, and no editorial layer. Added `readClaimDots`/`useClaimDots` (draw individual claims up to 5,000 per scope, counts past that; all 1,241 SalesBridge claims with concepts read in 0.54 s) and started one fidelity worker per view against its comp's screenshots.
- 2026-12-06T21:15:00Z: Merged full-window mode (US11), fidelity passes across all four views, the shared `isOpen` rule, CLI per-call discovery fix, and exact `groupCounts` outline options (`classes`, `firstClass`, `required`, `distinct`, `groupReads` — 10,591/10,591 exact counts at 50k; running-server uncached outline 1.5 s, warm 0.2 s, fresh-server 2.4–3.2 s).
- 2026-12-06T21:55:00Z: Fixed Boards sticky-note citations to render as clickable claim links and clean finding prose (`f6849c6ff`).
- 2026-12-06T22:26:00Z: Merged Fable's Atlas 50k redesign (`5125489fe`): world-scale shrinking (`0.17` at 50k, `1.0` real), sampled marks (~20 claims/mark), real claims loaded on zoom arrival, screen-size labels.
- 2026-12-06T22:34:00Z: Merged Neon's shared canvas camera and chrome (`aefc3bd41`) for Boards and Strata (`lib/camera.ts`, `lib/use-camera.ts`, `lib/canvas-chrome.tsx`), removing Boards' depth slider and Strata's custom header/hint chrome.
- 2026-12-06T22:35:00Z: Merged Fable's Structure 50k redesign (`c6faf6820`): health-colored batch dots (25 claims/dot at root, 5 inside an area, real claims <= 5,000) with exact 49,640 totals.
- 2026-12-06T22:55:00Z: Merged Neon's shared canvas interaction adoption for Atlas (`053fd70f1`) and Structure (`c0c91b067`), unifying all four views on one interaction model and chrome, and removed temporary `web/*.tmp.*` scratch files.
- 2026-12-06T22:57:00Z: Split `pkg/ontology/query/roots_group_counts.go` (586 lines -> 465 lines + `roots_group_reads.go`) to satisfy `scripts/quality/file_size.py` (500-line limit) and acknowledged `SPEC-0042` drift on `EFF-2026-12-05-10-15`.

## Deviations

Record differences from the frozen plan and scope, with their authority.

- Scope addition, a fidelity pass so each view is as rich as its comp (per-claim detail where the scope is small, relations, an editorial layer drawn from area findings), before the PR. Authority: Drew, 2026-12-06, after the gap analysis: "So it sounds like a good plan."
- Scope addition, US11 full-window mode across custom views and responsive phone layouts (`SPEC-0145-US11`). Authority: Drew, 2026-12-06.
- Scope addition, 50k visual redesigns for Atlas (world scaling + sampled marks, US6) and Structure (health-colored batch dots, US9). Authority: Drew, 2026-12-06 ("The 50k atlas looks terrible. Maybe fable can fix it?" / "And structure is just blank circles").
- Scope addition, unified canvas interaction model and shared chrome (`lib/camera.ts`, `lib/use-camera.ts`, `lib/canvas-chrome.tsx`) across all four views (scroll/pinch zoom at pointer, drag pan, click select/zoom, selection-first `Esc`, `+`/`-`/`0`/arrows, top-left `<Crumbs>`, bottom-left `<CanvasHint>`, bottom-right `<ZoomControl>`, no sliders). Authority: Drew, 2026-12-06 ("One issue I'm running into is really inconsistent interaction models between the different views... They should all be consistent").
- Two general runtime bugs discovered while testing at 50k and over Tailscale were split into separate unmerged PRs from `main` rather than folded into this branch: PR #221 (loopback origin with `--application-origin`) and PR #222 (RECORD binding invalidation). Authority: Drew, 2026-12-06.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Owed Checks

- [ ] **Click-through**: Review Atlas, Boards, Strata, and Structure interactively on `salesbridge-kb` and decide whether to merge the pull request. #action-item
  assignee:: [[Drew Colthorp]]

## Compounding Follow-ups

Record recurring friction and the smallest durable improvement.

### General Rhizome capability gaps found by this work

Drew (2026-12-06): "Keep an eye out for areas where there are generally missing rhizome capabilities that could help in other situations." Each entry is a gap this effort worked around in starter code that other experiences would hit too.

- **Grouping by a derived dimension.** `groupCounts` groups by stored field values only. Grouping claims by area means grouping by the full concept-and-tag signature and folding signatures into areas on the client. At 50k that produces tens of thousands of groups, truncated results and multi-megabyte payloads. A general fix would let a query define buckets as sets of values or relation targets (for example "area = these concepts or these tags") so the engine folds and counts distinct records server-side.
- **Cold aggregation cost.** Each `groupCounts` alias took 1–5 s cold at 50k and 2 ms warm, and the cache is invalidated by any vault change. Grouping on a computed relation such as `@neighbors` probably needs a materialization kept per index generation.
- **CLI per-call cost scales with vault size.** Every `rzm` CLI read walks the whole vault before answering, about 7 s at 52k notes, even with a live runtime, so `agent code execute` and scheduled-task checks pay it on every query.
- **Date semantics for frontmatter.** String fields can't be range-filtered, so the schema needed a `createdTime: DateTime` twin field. A real KB's meaningful date is when the source was recorded, often only in the file name, not when the note was created.
- **Readiness fingerprints cap at 20,000 paths.** Module lifecycle inputs fingerprint file contents, so a module can't name a large content folder. Large KBs need structural-only inputs, or a lifecycle input kind that watches folders without hashing them.
- **Canvas primitives for views.** Atlas, Boards, Strata and Structure each built their own pan and zoom, fit-to-frame, bottom sheet, help strip and layout math (circle packing, stacking), because views can import only react, react-query, lucide, `@rhizome/ui` and `@rhizome/kit`. A small `@rhizome/ui` canvas kit (pan and zoom surface, minimap, bottom sheet, packing and stack layouts) would let any experience be immersive cheaply.
- **No loaded signal from views.** Views don't expose a standard busy or loaded state, so screenshot and performance harnesses guess from text. A kit-level `useViewBusy()` that the host reflects as `aria-busy` would serve tests, agents and accessibility.
- **Aggregation across a relation.** The engine can't count claims by a field of a related note, such as the source's date or a claim's sharing with another area broken down by kind. Boards and Strata load individual claims, up to 5,000, and join them in the browser. Past that they fall back to creation-date counts or totals only, and say so. A `groupCounts` key that follows a relation (`provenanceSource.recordedDate`) would remove both workarounds.
- **Distinct counts across a hierarchy.** When a record belongs to several overlapping groups (areas that share claims, nested areas), per-group totals double-count. Rhizome can't count each record once, either in its deepest group or as a distinct total. Strata assigns each membership signature to its home area on the client. An engine option to count distinct records, with a home-assignment rule, would make stacked charts honest by default.
- **One edit reprojects the whole vault when the schema has RECORD types (runtime bug, any vault).** At 52,351 notes, one headline edit to a note that hosts no record:
  - assessed every note and rewrote 1,318,003 field rows and 2,361,409 delta rows;
  - kept the SQLite writer busy for 502 s;
  - made the next fresh CLI read wait 648 s.

  The causes are in `pkg/ontology/sync.go:182` and `sync_record_plan.go:85,106`. The first disables the single-edit path for any schema with RECORD types; the second forces every path whenever a reference target has no path restriction. With the RECORD declarations removed, the same edit plans 1 note and forces 0. Fix: invalidate only the changed binding keys and the records that actually refer to them. A related cost: each delta write rechecks the whole stored snapshot (`pkg/store/ontology_delta.go:310` → `pkg/ontology/catalog_readiness.go:41`). Found by Astra; not fixed here.
- **Aggregates drop edited records while they are reconciled.** After a note is edited, its records disappear from `groupCounts` until the runtime's reconciliation finishes. In one test, 1,500 edited claims at 50k were missing for about 4 minutes. A count query should serve the last consistent generation, not a partial one.
- **The readiness gate sets the cold floor.** After a restart, the module readiness gate alone takes about 3 s at 50k, so no view can open in under 2 s cold until the gate scales with changes rather than vault size.
- **Aggregate inputs per index generation.** The cold `groupCounts` time at 50k is almost all SQLite scans: neighbours took 2.2 s for `members` and the `kind` field scan took 4.2 s for `byKind`, while Go grouping and JSON encoding took at most 11 ms. In a fresh process that loaded a 40 MB snapshot of the group inputs, the whole outline finished in 0.61–0.97 s. That was the only approach measured consistently under 2 s on a first open. Invalidation, publication and memory limits are not designed yet.
- **Top N per group.** Showing the newest three decisions per area means loading every claim. The engine has no "first N per group by sort" query, so past the cap Boards shows counts and pages lists on demand.
- **Init restarts the live server.** `rzm init --restore` restarts the vault's background serve with default flags, so a serve started with `--application-origin` (for remote preview) silently stops answering remote hosts until someone restarts it.
- **Trust for agents.** `rzm trust` needs an interactive terminal, so agents working in scratch copies either stall or fake a TTY. Drew is considering removing the feature.
- **No dot scope for countryside-only claims or `firstClass` row listing.** Atlas has no query for claims homed in an area that name no concept (sampled from counts via an extra `groupCounts` read in `atlas/ground.ts`), and Structure cannot page the rows behind one `firstClass` class (so over-cap "Other claims" circles stay batches).
- **`groupCounts` cannot key on `@reverse` or section relations, or compute derived keys.** Structure pages `assertionConnections` client-side to mark contested claims, and keys by kind/status/confidence classes to apply the open/closed health rule in the view; a 254-class `firstClass` count takes ~0.9 s warm at 50k (against the 300 ms target).
- **Loopback origin with `--application-origin`:** Fixed separately in PR #221 (`fix/loopback-origin`). RECORD single-edit full-vault reprojection fixed separately in PR #222 (`fix/record-binding-invalidation`).

## Status

Closed on branch `kb-abstraction-layer-views`; ready for `sol-loop` review, Greptile 5/5, CI, and opening the unmerged PR. All four views are live on `salesbridge-kb` (branch `rhizome-areas`, port 7871) for interactive click-through.
