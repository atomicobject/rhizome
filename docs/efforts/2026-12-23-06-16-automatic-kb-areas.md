---
type: EffortNote
id: "EFF-2026-12-23-06-16"
aliases: ["EFF-2026-12-23-06-16"]
name: "Create and evolve KB Areas automatically"
created-at: "2026-12-23T11:16:43Z"
status: active
summary: "Ingest, curation and the weekly task create and evolve the Area hierarchy without a person's approval, then report what changed."
governing-specs: ["[[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]]"]
---

# Create and evolve KB Areas automatically

## Scope

The native KB starter creates Areas and keeps their structure current by itself. Ingest, standalone curation and the weekly `kb/areas` task place new topics, create, split, re-parent and merge areas, refresh the affected summaries and report what changed.

Excluded: Neighborhood splits and new Concepts, which keep their approval rules. The legacy `ao-kb` starter, live vaults, and automatic layout (`pin`) or `audience` changes are also excluded.

## Spec Set (Frozen)

- [[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]] (last updated 2026-12-23)

## Stories In Scope (Frozen)

- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US2|SPEC-0145-US2]]: A KB maintainer describes about 5 to 6 regions as Area notes that link concepts and name domain tags, and Rhizome validates them.
- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US5|SPEC-0145-US5]]: A weekly scheduled task scores every area with a model-free check, and its prompt refreshes only the top few areas from bounded packets.

## Spec Coverage Checklist

- [ ] US5: `areas.mjs structure` works with and without Areas and stays bounded.
- [ ] US5: `areas.mjs evolve` creates, updates and merges, refuses invalid batches before writing, and is idempotent.
- [ ] US5: the check asks for work when established topics have no area, including on a KB with no Areas.
- [ ] US5: an ingest through the installed skill creates Areas on an empty KB, and a later ingest evolves them, without asking.
- [ ] US2: the skill, ontology, guide and views describe agent-owned structure, and no text asks a person to approve it.

## Plan

Today the skill, the ontology's confirmation policies and the weekly prompt each forbid agents to change structure, and `areas.mjs check` reports nothing to do on a KB with no Areas.

1. Add `structure` (read-only packet) and `evolve` (validated idempotent batch) to `areas.mjs`, and let the check see unplaced topics. Remove the ontology's confirmation policies on `parent`, `concepts` and `domains`. Cover each refusal, reruns and interruption in `testdata/kb/areas.test.mjs`.
2. Rewrite the skill's ingest, curate and Areas references, the weekly prompt, the guide and SPEC-0145 so one structure pass runs before summaries are refreshed.
3. Prove it with a fresh agent that ingests two transcripts through the installed skill in a disposable vault. Then run the repository gates and an independent review.

## Plan Approval

Drew Colthorp approved this work on 2026-12-23. He agreed to agent-owned Area maintenance with "Yes. It should also be automatically evolved after/as part of ingesting new content", then authorized delivery with "Can you fix these for me and deliver /full-send? Opus workers". No current user is configured, so `plan-approved-by` stays absent.

## Original Intended Delivery

A person ingests sources and finds a current map of the KB, without setting up Areas or approving them.

## Actual Delivered

Record verified delivery, including partial outcomes.

## Execution Notes

Append timestamped UTC second-precision entries for decisions, surprises, learnings, validation, blockers, handoffs, and resumes.

## Deviations

Record differences from the frozen plan and scope, with their authority.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

Record recurring friction and the smallest durable improvement.

## Status

Explain the current state, next unfinished task, and any blocker.
