---
type: EffortNote
id: EFF-2026-12-04-00-41
aliases: [EFF-2026-12-04-00-41]
name: Agentic Engineering overhaul
created-at: 2026-12-04T05:41:00Z
status: active
summary: Rebuild the Agentic Engineering starter's Delivery experience, skill, actions, and additive ontology around evidence-derived positions and who must act next, and keep the explored alternatives in a static directions site.
governing-specs:
  - "[[agentic-engineering-delivery|SPEC-0143]]"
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

Pending: recorded at closure.

## Deviations

None recorded yet.

## Closure Checklist

- [ ] Every frozen story delivered or carried as a deviation
- [ ] Gates, browser verification, and reviews recorded
- [ ] Pull request recorded

## Compounding Follow-ups

None yet.

## Status

Active on branch `t3/agentic-experience-overhaul`.
