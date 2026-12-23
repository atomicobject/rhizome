---
type: EffortNote
id: "EFF-2026-12-23-08-13"
aliases: ["EFF-2026-12-23-08-13"]
name: "Declared type aliases"
created-at: "2026-12-23T13:13:00Z"
status: active
summary: "Let an ontology type accept extra frontmatter type spellings, so notes that follow another naming convention validate without edits."
governing-specs: ["[[docs/specs/technical/identifier-gated-typed-note-classification|SPEC-0055]]"]
---

# Declared type aliases

## Scope

External Markdown conventions often name types in kebab-case, which GraphQL cannot. A note with `type: raw-transcript` reported `unknown_declared_type` even when the schema's selectors resolved it correctly. In a client knowledge base, 31 archived files that must not be edited reported it.

Included:
- An optional `@node(declaredTypes: [String!])` argument, its compile checks, and its effect on type resolution and diagnostics.
- The authoring guide, schema authoring docs, and the `rhizome` skill's ontology guidance.
- A check against a copy of that knowledge base.

Excluded: inferring spellings from the GraphQL name, normalizing punctuation, and any change to GraphQL names or node identity.

The work began on 2026-12-23 without an effort. This record was opened the same day, before review.

## Spec Set (Frozen)

- [[docs/specs/technical/identifier-gated-typed-note-classification|SPEC-0055]] (last updated 2026-12-23 when frozen)

## Stories In Scope (Frozen)

- [[docs/specs/technical/identifier-gated-typed-note-classification#^SPEC-0055-US4|SPEC-0055-US4 - Notes that follow another naming convention keep their type spelling]]

## Spec Coverage Checklist

- AC1 to AC5: `TestDeclaredTypeAliases` in `pkg/ontology/build_assessment_alias_test.go`, `TestDeclaredTypeAliasCompileContract` in `pkg/ontology/schema/declared_types_test.go`, and the existing `TestDeclaredTypeMatchesSelectedTypeIgnoringCase`.
- AC6: `TestAddingDeclaredTypeAliasRefreshesIndexedAssessments`, and the knowledge base copy.

## Plan

1. Compile `declaredTypes` onto `NoteType`. Reject an alias that equals another type's name, and aliases on default or embedded types.
2. In `resolveNoteAssessment`, let an alias limit resolution to the selector-matched types that accept it, then apply the existing specificity and ambiguity rules.
3. Show aliases in the authoring guide. Update the spec, subsystem contract, schema docs, and skill source, then run `rzm init`.
4. Compare validation, queries, and evidence hashes on a copy of the knowledge base before and after the schema edit.

### Plan Approval

Drew's request on 2026-12-23 set the argument, the requirements, and the verification: "Implement explicit declared-type aliases in Rhizome's ontology schema to support external Markdown conventions." There was no separate plan review, so `plan-approved-by` is not set.

## Original Intended Delivery

Declared aliases accepted beside the canonical name, with selectors still required, spelling preserved, deterministic ambiguity diagnostics, and no warnings left on the 31 archived files.

## Actual Delivered

## Execution Notes

- 2026-12-23T13:13:00Z: No `OntologyMaterializationVersion` bump. A schema without the argument produces the same assessments as before, and a schema with it did not compile before, so no saved row carries its hash.

## Review Ledger

| Round | Reviewer | Head | Verdict | Findings and resolution |
| --- | --- | --- | --- | --- |

## Deviations

- Astra reviews in place of Sol, per Drew's reviewer rule of 2026-12-22.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

None yet.

## Status

In review.
