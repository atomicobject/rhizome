---
type: ReferenceDoc
summary: "Practical authoring heuristics for skills: concise instructions, strong descriptions, scoped freedom, and multi-model testing."
reference-kind: guide
derived-from:
  - docs/reference-notes/Agent Skills - Authoring best practices.md
last-verified: 2026-12-05
status: active
---

# Agent Skills - Authoring best practices

## Summary

Good skills are concise, discoverable, and scoped to the level of freedom the task can safely tolerate.

## Durable heuristics

- keep `SKILL.md` short and push depth into supporting files
- write descriptions around real trigger phrases, not abstract labels
- give exact instructions only when the workflow is fragile
- reserve canned scripts for deterministic, repeatable operations (fixed audits, validated mutations, bounded packets, strict access filtering); for bespoke or open-ended retrieval, teach dynamic inline `rzm agent code execute <<'JS'` composition over clean primitives with tight, non-duplicated output budgets
- test on the models or runtimes the skill will actually target
