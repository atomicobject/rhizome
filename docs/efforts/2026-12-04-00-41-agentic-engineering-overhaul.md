---
type: EffortNote
id: EFF-2026-12-04-00-41
aliases: [EFF-2026-12-04-00-41]
name: Agentic Engineering overhaul
created-at: 2026-12-04T05:41:00Z
status: complete
summary: Rebuild the Agentic Engineering starter's Delivery experience, skill, actions, and additive ontology around evidence-derived positions and who must act next, and keep the explored alternatives in a static directions site.
governing-specs:
  - "[[agentic-engineering-delivery|SPEC-0143]]"
closed-at: "2026-12-04T11:31:29Z"
pull-requests: ["#201"]
---

# Agentic Engineering overhaul

## Scope

Overhaul the bundled Agentic Engineering starter top to bottom: the Delivery experience (views, panel, visuals), the companion skill and AGENTS block, module actions and scripts, query recipes, repository templates, and additive ontology changes. Keep prototypes of the directions explored and publish a static mini-site in this effort's materials folder that walks through them and where each could go.

The request came from Drew on December 4, 2026: make the starter as rich and elegant as the AO KB and Matters experiences, rethink the views and the organization paradigm, mine workflows from this repository, run a council of Astra, Neon, and Fable for conceptual and technical planning and Opus, Fable, and Neon for UI exploration, and deliver the overhaul to a merge-ready pull request without merging ("full stop").

## Spec Set (Frozen)

- [[agentic-engineering-delivery|SPEC-0143]]

## Stories In Scope (Frozen)

- [[agentic-engineering-delivery#^SPEC-0143-US1|US1 - See what needs me now]]
- [[agentic-engineering-delivery#^SPEC-0143-US2|US2 - Follow work in flight across branches]]
- [[agentic-engineering-delivery#^SPEC-0143-US3|US3 - Owe and ship]]
- [[agentic-engineering-delivery#^SPEC-0143-US4|US4 - Read the contract ledger and a spec]]
- [[agentic-engineering-delivery#^SPEC-0143-US5|US5 - Find and record decisions]]
- [[agentic-engineering-delivery#^SPEC-0143-US6|US6 - Keep the record honest]]
- [[agentic-engineering-delivery#^SPEC-0143-US7|US7 - Read an effort outcome first]]
- [[agentic-engineering-delivery#^SPEC-0143-US8|US8 - Navigate with the panel and trace]]
- [[agentic-engineering-delivery#^SPEC-0143-US9|US9 - Give agents the same evidence]]
- [[agentic-engineering-delivery#^SPEC-0143-US10|US10 - Route agent work through a short skill]]
- [[agentic-engineering-delivery#^SPEC-0143-US11|US11 - Install and upgrade safely]]

## Spec Coverage Checklist

- Every SPEC-0143 story is delivered or carried as a recorded deviation.
- Existing notes in this repository and the starter fixture gain no validation findings.
- The directions mini-site ships in this effort's materials folder.

## Plan

1. **Discovery.** Audit the current starter, study the AO KB and Matters experiences, mine this repository's efforts, specs, history, and agent memory, and export a real-data snapshot for prototypes.
2. **Council round 1 (Astra, Neon, Fable)** proposes the paradigm, views, data model, skill, and writes; **UI exploration (Opus, Fable, Neon)** builds three radically different static concepts each from real data.
3. **Converge** into SPEC-0143 and a design record.
4. **Lane F**: additive ontology, the shared model module, and read actions (`status`, `in-flight`, `history`, `show`, `drift`).
5. **Lane S**: write actions (`effort-new`, `effort-close`, `settle`, `decision-record`), the skill router and references, the AGENTS block, templates, recipes, and this repository's review policy tables.
6. **Lane V**: the Delivery experience on the shared model: Home, Work, Specs, Decisions, Upkeep, spec and effort pages, trace, branch-effort, panel, visuals, CSS.
7. **Lane D**: the directions mini-site under this effort's materials folder.
8. Integrate, refresh the installed module, run gates, verify in the browser, then council and review rounds until reviewers are satisfied. Close this effort on the branch before the pull request.

## Plan Approval

Drew asked on December 4, 2026 for the overhaul to be planned and delivered to a merge-ready pull request ("full stop"), which authorizes this plan. This checkout has no configured current user.

## Original Intended Delivery

The Delivery experience, actions, skill, templates, and ontology described by SPEC-0143, plus the directions mini-site.

## Decisions

See SPEC-0143's Decisions section for the product decisions. Delivery decisions are recorded under Execution Notes as they happen.

## Execution Notes

- Discovery found that efforts in this repository are opened and closed entirely on branches (median zero days from creation to landing on `main`), so a Delivery site that reads only the default branch can only show history. This drove the two-plane design.
- Council round 1 converged without disagreement on the paradigm and on additive-only ontology changes. Fable verified that a path-based scan of 199 remote refs takes about 2.5 seconds.
- Views may import `.mjs` files from their own folder, and Node scripts can import the same file by relative path, so one model module serves both.

## Actual Delivered

- **Delivery experience (US1–US8).** Home desk (linked totals, a facts strip, Needs you capped at seven fixed-priority moves with long signals rolled into one row, Waiting on you with gate tracks, Only you can do these, Contracts at a glance, Since the last release); Work (In flight, Owed checks, Shipped river); Specs (Atlas tile grid with lenses and an effort trace rail, Ledger with a dated effort axis, Next, Areas when feature areas exist); Decisions (Waiting, Log, Open questions); Upkeep (Settle, Drift grid, Unclosed, Record gaps); one spec page for the five spec types and one effort page for both effort forms; hidden `trace` and `branch-effort` pages; a panel that finds records by id, title, or alias. Every count opens exactly the rows it counts; honesty notices say when Git, `gh`, or the graph was not read. Views never write: write actions run as dry-run previews and hand a named request to chat.
- **Shared model and actions (US9).** One kit-free `lib/model.mjs` imported by views and Node scripts derives effort positions, story delivery states, owed checks, gates, and upkeep. Read actions `status`, `in-flight`, `history`, `show`, `drift`; write actions `effort-new`, `effort-close`, `settle`, `decision-record` preview edits and apply only with the previewed plan token, refuse paths outside the record folders, and read frozen scope from what landed on the default branch.
- **Skill (US10).** A 70-line router with one reference per route (status, specify, explore, effort, plan, implement, review, close, settle, decide) plus scored rounds; the AGENTS block routes through `status`; team tables live in `docs/engineering/review-and-approval.md`, filled in here with this repository's review stack and authorization modes.
- **Install and upgrade (US11, partly).** Additive ontology (optional `pull-requests`, `closed-at`, `owner`, `follows-up`; optional effort sections; Decision items; `DecisionLog`), install, refresh and ejection tests, `rzm validate all` unchanged at the 61-issue baseline, and old stage view ids kept as hidden standalone aliases. See Deviations for the two short criteria.
- **Directions site** in this effort's `directions/` folder: nine prototypes, ten set-aside paradigms, seven ranked follow-ups, the shipped pages beside the prototypes they came from, and More like this / This too / Instead marks.
- **Verification.** `make check` passed; `make check-fast` and `make test-content` passed; `rzm init --check` up to date; `node --test` on the four agentic-engineering test files 82/82; `go test ./pkg/app/cli/init/...` passed; `rzm validate views` 33 views, 0 issues; web E2E `npm run test:e2e:agentic-engineering` 23/23; 176 browser captures per round at 1280 light and dark, 760 and 640 with zero console errors; `rzm agentic-engineering status` counts match Home.
- **Reviews.** Foundation council (Astra, Neon, Fable): round 2 scored 5 / 5.5 / 6.5, round 3 scored 7 / 8 / 7.5. Visual council (Opus, Neon, Fable): 6 / 6.5 / 6.5, then 7.5 / 8 / 7.5, then 8.5 / 8.5 / 8.3. Sol loop (GPT-6.2 Sol high): three rounds, every finding fixed or declined with a reason. Greptile on the source diff; every finding fixed or declined with a reason.

## Deviations

- **Typed frozen-scope relations (US11 criterion) deferred.** The ontology compiler cannot declare section-scoped outbound relations on `FrozenStoryScopeSection`; the model reads frozen scope from link targets and standalone ids, marks plain-text ids, and reports ranges as record gaps. Authority: full-stop plan; council round 3 accepted the deferral.
- **Old group-tab bookmarks (US11 criterion) open Home.** Standalone stage ids (`?view=agentic-engineering.stage.*`) redirect to their new tabs, but `?presentation=agentic-engineering.stage.*` falls back to Home because hidden group mounts are never a group's choices (`pkg/app/views/targets.go`). Fixing it needs a web-app change; follow-up.
- **No direct writes from views.** SPEC-0143 D7 as planned; "marks now, land later" stays the next recorded direction.
- Declined review findings, each with a reason in the pull request: branch-only efforts in panel search (feature), edits confined to a workspace material file (materials are not records), writer locking, per-signal caps.

## Closure Checklist

- [x] Every frozen story delivered or carried as a deviation
- [x] Gates, browser verification, and reviews recorded
- [x] Pull request recorded

Carried forward on 2026-12-04: Pull request recorded: the pull request opens after this closure; its number is added with effort-close --pull-requests (docs/engineering/release.md).

## Owed Checks

- [ ] **Click-through**: after merge, run `make desktop-install-dev` from the primary checkout and walk Delivery in Rhizome Dev (Home, each area tab, a spec and an effort page, the panel) #action-item
  assignee:: [[Drew Colthorp]]
- [ ] **Decision**: read the directions site and mark More like this / This too / Instead; pick the next increment #action-item
  assignee:: [[Drew Colthorp]]
- [ ] **Decision**: settle this repository's 132 delivered-but-unmarked stories with `rzm agentic-engineering settle`, or leave them #action-item
  assignee:: [[Drew Colthorp]]
- [ ] **Decision**: confirm that "full stop" and "full send" count as plan approval in `docs/engineering/review-and-approval.md`, and set the current user with `rzm agent current-user set` #action-item
  assignee:: [[Drew Colthorp]]

## Compounding Follow-ups

- `rzm init` leaves an installed file it considers locally edited untouched, so an installed copy with merge-conflict markers stays broken after a merge; resolve or check out installed copies before running init.
- Greptile refuses diffs this size; a temporary branch with only the source paths made a review possible.

## Status

Complete on branch `t3/agentic-experience-overhaul`; lands with its pull request.
