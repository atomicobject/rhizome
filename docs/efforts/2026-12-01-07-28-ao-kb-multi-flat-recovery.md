---
type: EffortNote
id: EFF-2026-12-01-07-28
name: AO KB shared knowledge and setup recovery
created-at: 2026-12-01T12:29:50Z
status: complete
summary: Open markerless multi-flat knowledge bases, test their pinned engines in scratch state, and offer an editable Chat repair draft from setup.
aliases: [EFF-2026-12-01-07-28]
governing-specs:
  - "[[ao-kb-knowledge-site]]"
  - "[[starter-readiness]]"
  - "[[in-app-chat]]"
---

# AO KB shared knowledge and setup recovery

## Scope

Support schemaVersion 8 markerless multi-flat accounts with one shared graph. Keep marked product sites, authored inputs, repository pins, and existing trust rules. This effort owns the starter work. Desktop executable recovery ships separately in PR #172.

## Spec Set (Frozen)

- [[ao-kb-knowledge-site|SPEC-0135]] R2a and R2b, shared layout and tag filtering.
- [[starter-readiness|SPEC-0138]] US1 and US2, independent Markdown readiness, a scratch engine check, and an actionable setup state.
- [[in-app-chat|SPEC-0140]], opening the existing Chat pane with an editable recovery prompt.

## Stories In Scope (Frozen)

- [[starter-readiness#^SPEC-0138-US1]]
- [[starter-readiness#^SPEC-0138-US2]]

## Spec Coverage Checklist

- [x] Open and verify the shared Markdown graph while model setup is blocked.
- [x] Check the pinned engine and report exact dependency or compatibility failures.
- [x] Open an editable recovery prompt in Chat and preserve the existing draft.

## Plan

1. Discover the shared layout from schema, mode, and product markers. Verify the Markdown index even if model setup is pending. Read assertion filter options in registry order.
2. Resolve the pinned kb-site revision, export its effective model, and verify a typed index in scratch state. Prepare the exact dependency on request. Cover the baseline and 3.158.0 with synthetic AO fixtures.
3. Offer compatibility and Chat recovery through the trusted starter setup notice. Verify that the prompt stays editable and preserves a draft.
4. Run the affected checks, exercise a disposable vault in Rhizome, and merge after independent review and CI.

## Plan Approval

Drew authorized these acceptance criteria and full-send delivery on December 1, 2026, in the desktop pin recovery thread. The scope check kept standalone CLI pin recovery out of this effort unless a starter workflow required it. The checkout has no configured current user.

## Original Intended Delivery

- Shared Markdown Knowledge opens and filters by the account's registered product tags.
- The exact engine can be checked and prepared without changing the pin, generated project files, or live index.
- The setup notice can draft a Chat repair message with diagnostic evidence and managed instructions.

## Actual Delivered

- Verified in Chromium against a disposable four-product account: Rhizome certified the shared Markdown index while model setup was blocked, listed the registered tags, and filtered the assertion list. The fixture engine pin and authored assertions stayed byte-identical.
- Verified in the same runtime: Repair with chat opened the existing pane, kept the previous draft, accepted edits, and sent no message.
- kb-site 3.137.0 at `e9dce951ab4cd6aa9ccc734df96590bde25ccde9` and 3.158.0 at `e0686bcc64e471600bf450e6dfec31d1503558ec` each verified 10 records, 10 authored list-record IDs, 10 links between those records, and 44 Markdown notes against the shared account fixture. The marked alpha product fixture matched the existing AO inventory with three model records and 22 Markdown notes.
- The installed starter passed `rzm init --check`. From its setup notice, Check engine reported an empty dependency cache. Prepare pinned engine fetched and verified 3.158.0 while the live configuration, bindings, and receipt stayed intact. Retry completed ordinary model indexing and reached Ready.
- A prepared engine reached Ready on a fresh install. A deliberate failure to publish model schema left shared Knowledge usable with a verified Markdown receipt.
- After rebuilding a fixture index without curation notes, readiness requested indexing again even though the old receipt still matched. Both supported engines also verified the full fixture model with a declared source file outside the usual folders.
- Reloading the assertion list during a registry read failure kept the selected tag active and reported the read failure. Clearing the filter restored the full list.

## Deviations

- None recorded.

## Closure Checklist

- [x] Verify starter installation, shared Knowledge, and a model blocker against a disposable repository.
- [x] Verify the supported engine revisions and the repair draft.
- [x] Resolve the independent review findings.
- [x] Record the delivery PR.

## Status

Scope delivered and independently reviewed in [PR #173](https://github.com/atomicobject/rhizome/pull/173), which records CI and merge status.

## Execution Notes

- The initial starter regression reproduced the markerless account error. The starter index action now issues a Markdown receipt when model setup is pending. Repository actions use the running executable directly, so the desktop and starter flows do not need a CLI delegation change.
- Independent review identified two proof gaps. The shared setup check now verifies the live Markdown index, and the scratch check adds model files outside the usual folders when the metamodel declares them.

## Compounding Follow-ups

- The starter install regression checks the real module action parser, which rejected an input name before the readiness worker could run it.
