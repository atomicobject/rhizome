---
type: EffortNote
id: "EFF-2026-12-23-08-13"
aliases: ["EFF-2026-12-23-08-13"]
name: "Declared type aliases"
created-at: "2026-12-23T13:13:00Z"
status: complete
closed-at: "2026-12-23T13:44:16Z"
pull-requests: ["#351"]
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

- `@node(declaredTypes: [String!])` compiles onto `NoteType`. An alias equal to another type's name, an alias on a default or embedded type, and an alias on an extension's second `@node` fail compilation.
- An alias limits resolution to the selector-matched types that accept it. Specificity then decides, and a tie reports `type_ambiguous` naming only those types. `unknown_declared_type` and `declared_type_mismatch` still report genuinely wrong declarations.
- Assessments keep the authored spelling. GraphQL roots, resolved types, and node identity use the GraphQL name, and a note left unresolved reads as untyped.
- The authoring guide lists aliases and suggests a `type:` its selectors allow. The spec, subsystem contract, schema docs, and `rhizome` skill describe the argument.
- On a copy of the knowledge base, the 31 `unknown_declared_type` findings went to 0. The four types returned the same 27, 1, 1, and 2 notes, lexical search still found an archived transcript, and the fingerprint of the evidence files did not change.
- Not done: the same schema edit in the live knowledge base. Its installed Rhizome is v0.61.0, which rejects the argument and would then fail ontology validation and every GraphQL query.

## Execution Notes

- 2026-12-23T13:13:00Z: No `OntologyMaterializationVersion` bump. A schema without the argument produces the same assessments as before, and a schema with it did not compile before, so no saved row carries its hash.
- 2026-12-23: The knowledge base check ran on `26acd8fce`. `build_assessment.go` has not changed since.
- 2026-12-23: A mismatched alias keeps the type its selectors choose, because a mismatched GraphQL name already did. Unresolving only aliases would drop notes from queries when a schema author adds an alias to some other type.
- 2026-12-23: Review rounds 2 to 4 kept finding `type:` suggestions the schema rejected. The shared assumption was that the spelling could be inferred from the shape of a selector. The guide now tries each spelling with the real matcher.

## Review Ledger

| Round | Reviewer | Head | Verdict | Findings and resolution |
| --- | --- | --- | --- | --- |
| 1 | Astra 6.3 high | `26acd8fce` | CHANGES | 6 findings. Fixed: alias shown as a GraphQL type, alias dropped on an extension, contradictory authoring example, backslash rewriting on Windows. Declined and documented: `ClassifyLifecycleEdit` and starter scripts compare raw `type:` text. |
| 2 | Astra 6.3 high | `afacea394` | CHANGES | 2 findings. Kept the mismatch behavior and corrected the spec. Fixed the guide's suggested spelling. |
| 3 | Astra 6.3 high | `7e91a665d` | CHANGES | Agreed on the mismatch behavior. 2 guide findings fixed: `@admit` ignored, YAML quoting. |
| 4 | Astra 6.3 high | `b50b04555` | CHANGES | 3 guide findings fixed by replacing the inference. |
| 5 | Astra 6.3 high | `de4247846` | CHANGES | 2 guide findings declined and documented: an alias whose case differs from a quoted selector, and a selector and `@admit` that exclude each other by path. |
| 6 | Greptile | `28dd26129` | 4/5 | 1 finding fixed: `schemadoc` may import only the schema package and the standard library, so the guide quotes aliases without the YAML package. |
| 7 | Greptile | `a778a3a6f` | 5/5 | 1 comment fixed: the guide quotes every alias, so YAML keywords such as `null` stay text. |

## Deviations

- Astra reviews in place of Sol, per Drew's reviewer rule of 2026-12-22.
- The review stopped at the five-round limit without an approval. The two open findings affect only the guide's suggested spelling. Drew accepted that outcome on 2026-12-23.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Owed Checks

- [ ] **Live run**: Once the live knowledge base runs a Rhizome with this change, add the four aliases to its schema, then confirm the 31 warnings are gone and the four types still return their notes. #action-item assignee:: [[docs/people/Drew Colthorp|Drew Colthorp]]

## Compounding Follow-ups

- `ClassifyLifecycleEdit` compares raw `type:` text with `EffortNote`, so `type: effortnote` already skips history protection. An alias on a starter's type would do the same.

## Status

Complete. One live run is owed after the merge.
