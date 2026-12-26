---
type: ExperienceSpec
id: SPEC-0143
aliases: [SPEC-0143]
summary: "The Agentic Engineering starter's Delivery experience and skill place every spec, story, and effort by evidence from the index and from Git, organize the site by who must act next, and give agents and people the same actions for reading work in flight and settling the record."
spec-status: active
last-updated: 2026-12-21
---

# Agentic Engineering delivery

## Summary

[[agentic-engineering-delivery-experience|SPEC-0137]] organized Delivery around authored status buckets: Shaping, Ready, Planned, Active, and History. In practice those buckets are empty or wrong. Teams that use agents open and close an effort on a feature branch, so the default branch only ever sees finished efforts, and nobody flips a story to `satisfied` after it ships. In this repository 85 of 87 efforts are complete, and only 33 of 163 stories frozen into complete efforts are marked satisfied.

This contract replaces the buckets with two rules. **Evidence places the record**: each effort gets a derived position and each story a derived delivery state, computed from typed links and from Git, shown beside the authored status, and any disagreement becomes a row with a fix. **The site is organized by who must act next**: Home is the lead's desk, and behind it sit the bodies of record (Work, Specs, Decisions) and one Upkeep area. The companion skill becomes a short router over module actions that read the same evidence, so the views, agents, and the command line share one model.

## Goals

- A lead opens Delivery and sees what needs them now: changes ready to merge, decisions waiting, checks they owe, and work that has gone quiet, each with the evidence behind it.
- Work in flight on branches, worktrees, and pull requests is visible without being merged first.
- Every spec shows how much of its contract has been delivered, by which efforts, and which stories are delivered but not yet settled.
- Decisions are findable where they were made, with who decided, when, and why.
- An agent resumes, closes, and settles work through actions that refuse unsafe edits and preview every change, instead of hand-editing frontmatter.
- The site works on a team's first day, in a small team, and at this repository's scale, and degrades honestly when Git, `gh`, or trust is unavailable.

## Non-Goals

- Running a team's tools (review bots, CI, agent harnesses) from actions or views. Teams name their tools in policy tables the agent reads.
- Approving plans, choosing scope, accepting deviations, or merging from the UI or an action.
- Retyping or collapsing the five spec types, removing `EffortWorkspace`, or any migration that rewrites existing notes. Every ontology change is additive.
- A live agent console, lane registry, or Gantt-style planning.
- Writing records directly from views in this version. Views preview write actions and hand the change to an agent.

## User Stories

### US1 - See what needs me now

- id:: ^SPEC-0143-US1
- summary:: A lead opens Delivery Home to find checks that need a person, efforts still marked active and stories awaiting review.
- status:: satisfied

#### Acceptance Criteria

- Home lists checks that need a person with their owners, links to the work behind them and names efforts still marked active.
- A lead can open the stories to settle (US12) and see which sources the view read, and why any was not. A failed read stays distinct from an empty result.
- A first-day repository shows one start card and the unsettled setup placeholders by name instead of empty sections.

### US2 - Follow work in flight across branches

- id:: ^SPEC-0143-US2
- summary:: Work › In flight lists every effort that exists on a branch, worktree, or open pull request but not yet on the default branch, with its derived position and gate track, and opens a branch-only effort read straight from Git.
- status:: satisfied

#### Acceptance Criteria

- Positions are exclusive and derived in this order: In review, On a branch (quiet after seven days without a commit), Landed and still open, Landed with checks owed, Landed to settle, Done. Each shows its reason. An effort still planned on the default branch with no branch at work on it reads Planned, and is never asked to close.
- Comparison with the default branch is path-based, so squash merges do not leave phantom branches.
- The stage track shows frozen scope, plan approval recorded, closed on the branch, pull request, checks, review, landed, and owed checks as filled, hollow, or unreadable marks with text labels, and names the one stage that is next.
- An effort that exists only on a branch opens on a page labelled with the ref and commit it was read from, not the index.
- Without Git, trust, or Node the page says once that it shows the default branch only. Without `gh` it says pull requests were not read. A list keeps the open record in place while a slower read lands.

### US3 - Owe and ship

- id:: ^SPEC-0143-US3
- summary:: Work › Owed checks lists the open human checks carried by efforts, and Work › Shipped shows landed efforts by week with release boundaries.
- status:: satisfied

#### Acceptance Criteria

- Owed checks are open action items inside effort notes, grouped by the effort that left them, each with its kind (a bold prefix, default "check"), assignee, and due date, with a way to show only mine when a current user resolves.
- Shipped shows a timeline of efforts per landing week with release-tag rules, once three efforts have landed, and a list grouped by week or by release beneath it. Landing dates come from Git, and an authored date is marked as such.

### US4 - Read every spec and one spec

- id:: ^SPEC-0143-US4
- summary:: Specs › All specs lists every spec by status with a bar of its stories' derived states, Specs › Atlas lays the same specs out by kind with their names in view, and a spec page leads with its contract: its stories by state, its open questions and rules, then the efforts that worked on it.
- status:: satisfied

#### Acceptance Criteria

- Story delivery states are Satisfied, Landed and to settle, In flight, Ready, and Draft. A satisfied story with no recorded effort reads "no effort recorded" without a warning.
- All specs sorts by last change, open stories, kind, or name, and says each spec's states in words as well as in its bar. Atlas tiles show stories, efforts, or last change, and picking an effort lights the specs it crossed.
- Specs › Ready stories lists ready stories that no effort has frozen. An Areas tab appears only when a feature area exists.
- A spec page reads its own record first, then shows stories with full criteria, delivering efforts and pull requests, decisions recorded in the spec, open questions, and its contract section by section. A spec with no stories opens on the first section that holds text. The request that changes a part sits on that part.

### US5 - Find and record decisions

- id:: ^SPEC-0143-US5
- summary:: Decisions › Waiting, Log, and Open questions show decisions recorded inside specs, efforts, and decision logs, and an agent can record a decision in the human's words.
- status:: satisfied

#### Acceptance Criteria

- A Decision is a list item in a `## Decisions` section with status `proposed`, `accepted`, or `superseded`, the date, who decided, the question, and why. Prose-only Decisions sections stay valid.
- Waiting lists proposed decisions, Log lists accepted and superseded decisions and existing decision reference docs newest first, and Open questions lists specs' open-question sections.
- A decision opens inside its owning spec or effort at that item.
- `decision-record` appends an item, previews it first, and never invents who decided.

### US6 - Keep the record honest

- id:: ^SPEC-0143-US6
- summary:: Upkeep shows where the record disagrees with the evidence, as a drift grid of authored against derived story state and lists of unclosed efforts and record gaps, each with a previewed fix an agent can apply.
- status:: satisfied

#### Acceptance Criteria

- The drift grid crosses authored story status with derived delivery state, and each cell opens its exact list.
- Unclosed lists landed efforts that are still planned or active, or complete with unchecked closure items. Record gaps lists efforts without governing specs or frozen scope, and open checks without an assignee.
- A settle preview lists every story flip with the effort and pull request behind it before any request is sent.

### US7 - Read an effort outcome first

- id:: ^SPEC-0143-US7
- summary:: An effort page leads with its position and its stage track, opens on the step that moves it on, and lists its owed checks, what it delivered, where it left the plan, its stories, reviews, and decisions before the plan, frozen scope, and execution log.
- status:: satisfied

#### Acceptance Criteria

- Both effort forms render on one page through the shared interface fields.
- A review ledger table renders as rounds with a small score line when the rounds carry numeric scores, and as plain prose otherwise.
- The stage track and the next step stay visible while the parts of the effort are read beside the list.
- The execution log is read only when opened.

### US8 - Navigate with the panel and trace

- id:: ^SPEC-0143-US8
- summary:: The panel finds any spec, story, or effort by id, title, or alias, shows context for the current record, and keeps recent visits, and a trace page follows one record across specs, stories, efforts, pull requests, and citing code.
- status:: satisfied

#### Acceptance Criteria

- The panel lists what is in hand first: efforts in flight, open decisions and, on Home, open pull requests. On a record page it then names what that record connects to. It leaves out what the sidebar or the open page shows, and highlights no row.
- Find opens from the panel's title row and starts from the records visited in this window. Upkeep takes one line at the foot, and the collapsed panel shows one number.
- Trace lists the stories, efforts, and citing code of its focus record on one page, says how many of each there are, and says when code was not read. Opened without a record, it offers the specs and efforts to pick from.

### US9 - Give agents the same evidence

- id:: ^SPEC-0143-US9
- summary:: Module actions read the desk, work in flight, landing history, files at a ref, and drift, and preview then apply effort creation, closure, settling, and decision records, through views, agents, and the command line alike.
- status:: satisfied

#### Acceptance Criteria

- `status`, `in-flight`, `history`, `show`, and `drift` return JSON with what was and was not read. `in-flight` finishes in a few seconds on a repository with hundreds of refs by skipping refs whose specs and efforts match the default branch.
- `effort-new`, `effort-close`, `settle`, and `decision-record` default to a dry run that lists every edit, apply exactly that list, and refuse with reasons. `effort-close` refuses an empty Actual Delivered, unchecked closure items without a carry-forward note, and open checks without an assignee, and flips only stories frozen into that effort. It names each frozen story it leaves unsettled.
- No action writes `plan-approved-by` or merges.
- Views and scripts import one model module for positions, delivery states, ranking, and thresholds.

### US10 - Route agent work through a short skill

- id:: ^SPEC-0143-US10
- summary:: The agentic-engineering skill is a short router that starts from the status action and routes to one reference per activity, covering specify, explore, effort, plan, implement, review, close, settle, and decide, with team tools named in policy tables.
- status:: satisfied

#### Acceptance Criteria

- Old phase arguments still route.
- One scored-rounds reference covers councils, review loops, and design hill climbs with a ledger row per round and a plateau stop rule.
- `docs/engineering/review-and-approval.md` ships placeholder tables for the review stack, authorization phrases, and owed-check kinds, and the skill reads them instead of naming tools.

### US11 - Install and upgrade safely

- id:: ^SPEC-0143-US11
- summary:: A fresh install, an upgraded repository, and an ejected starter all get the new experience, actions, and skill, and existing notes stay valid with no new validation findings.
- status:: ready

#### Acceptance Criteria

- Ontology changes are additive: optional effort fields for pull requests, close date, owner, and follow-up; optional effort sections; typed frozen-scope relations; Decision items; and a DecisionLog type.
- `rzm validate all` reports no new findings on an existing repository after upgrade.
- Old stage view ids resolve for one release as hidden aliases of the new tabs.

### US12 - Review one story against its effort

- id:: ^SPEC-0143-US12
- summary:: Carry the selected Drift set into Settle, compare sources by story ID and read the effort evidence beside the criteria.
- status:: ready

#### Acceptance Criteria

- Home lists checks filtered by owner beside the stories to settle. Each review link opens the set it counts. An empty Drift selection stays empty in Settle.
- Settle shows one story at a time, its exceptions and the proposed edit. Leaving the story as authored changes nothing. The reviewer can preview an individual change or the selected set.
- Upkeep › Compare explains differences in both directions between the review list and the default preview by story ID. A refused preview does not count as an empty list.
- Criteria shows what the effort reports beside the selected story's criteria. An unreadable report is distinct from a report that omits a criterion.

## Requirements

- MUST derive positions and delivery states in one starter-owned model module shared by views and action scripts, and MUST show the authored status beside every derived one.
- MUST compare branches with the default branch by path, bound the refs it reads, cache by ref tip, and say what was not read.
- MUST keep every count linked to exactly the records it counts, and MUST omit tabs and charts the data cannot fill rather than render them empty.
- MUST show the records behind every visual in a list or table on the same page, and MUST give it a not-enough-data state and keyboard access.
- MUST NOT write records from views in this version. Write actions MUST preview their edits and MUST NOT write `plan-approved-by`.
- MUST keep team tool names out of shipped defaults.
- SHOULD keep idle Home reads to portfolio summaries and one in-flight action call.

## Decisions

- **D1 - Evidence places records; authored status is shown beside it**
  - status:: accepted
  - decided:: 2026-12-04
  - question:: Should Delivery keep status buckets or derive positions?
  - why:: Efforts live and close on branches, so buckets on the default branch are always empty or stale. Council round 1 (Astra, Neon, Fable) converged on derived positions.
- **D2 - Views preview writes and hand off to agents in this version**
  - status:: accepted
  - decided:: 2026-12-04
  - question:: Should the UI write owed checks and story status directly?
  - why:: The app usually serves the default branch, so an in-place edit would leave uncommitted changes there. Marks with later landing are a recorded next direction.
- **D3 - Keep the five spec types and both effort forms**
  - status:: accepted
  - decided:: 2026-12-04
  - question:: Should the spec types collapse into one?
  - why:: Retyping existing notes is a migration with no reader benefit; the views treat every spec type as one noun with a kind facet.

## Open Questions

- [TODO: Confirm with user] Settle this repository's 130 delivered-but-unsettled stories in one reviewed pull request using `settle`, after reviewing its preview.
- [TODO: Confirm with user] Build "marks now, land later" (Matters-style direct marks with a scheduled landing pull request) as the next increment.

## Documentation plan

Update the starter's README and Delivery README, the skill and AGENTS block, the efforts and decisions READMEs, `docs/engineering/review-and-approval.md` placeholders, the CLI subsystem note if init behavior changes, and the changelog. Mark SPEC-0137 superseded with this spec as its successor.
