---
name: complex-domain
description: Use when routing domain modeling, requirements ingestion, requirements curation, spec-from-domain, traceability review, or domain backport work in a complex-domain Rhizome project.
---

# Complex Domain

Use this as the router for work that depends on domain concepts, processes, workflows, sources, or traceable requirements. Specs remain the delivery contract; complex-domain notes explain the upstream evidence and constraints.

## Route

| Route | When | Load |
| --- | --- | --- |
| `requirements-ingest` | Turn source material into atomic candidate requirements | `references/requirements-ingest.md` |
| `requirements-curation` | Review, deduplicate, refresh, or decide candidate lifecycles | `references/requirements-curation.md` |
| `domain-modeling` | Feature areas, bounded contexts, vocabulary, or domain types | `references/domain-modeling.md` |
| `workflow-mapping` | Domain processes, actor workflows, steps, exceptions, or variants | `references/workflow-mapping.md` |
| `spec-from-domain` | Ground a spec in domain/requirement context before `agentic-engineering specify` | `references/spec-from-domain.md` |
| `traceability-review` | Check coverage or drift across requirements, specs, stories, and delivery evidence | `references/traceability-review.md` |
| `domain-backport` | Reconcile evidenced delivery changes back into domain notes or requirements | `references/domain-backport.md` |

Load [retrieval and evidence](references/retrieval-and-evidence.md) when the task needs domain retrieval or a completeness claim. Compose with the installed `rhizome` skill for session, live schema, authoring, mutation, and validation mechanics. Compose with Agentic Engineering for spec, effort, approved-plan, alignment, reconciliation, and completion authority.

## Domain Decisions

- Keep one `Requirement` per obligation and keep `candidate` distinct from `accepted`.
- Treat source provenance, structural links, and semantic similarity as evidence, not authorization for acceptance or lifecycle changes.
- Keep `DomainProcess` for business or system operation and `UserWorkflow` for actor-facing tasks and variants.
- Preserve prior source versions and cited evidence when a source changes. Unknown earlier content stays an evidence gap.
- Use `ActionItem` for an unresolved accountable decision; do not invent an assignee.

Validate mutations through the Rhizome route in proportion to the changed content. Read-only review needs no blanket validation suite.
