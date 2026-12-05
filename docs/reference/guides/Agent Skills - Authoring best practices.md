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
- embed a compact 4-line Runtime Quick-Facts box (ESM-only / no `require()`, no `--session-id` for 1–2 stateless reads, ~10 KB stdout ceiling + temp-file spill) in domain skills that use code mode so routine inquiries skip multi-hop skill-doc chains
- explicitly separate fast 1–2 call read-only inquiry from mutation and full-vault validation/audit gates so ordinary Q&A never triggers heavy validation scripts
- use harness-neutral skill phrasing ("use the `<name>` skill", not `$name`, `/name`, or `.agents/skills/...`) and put only real `rzm` commands and flags in backticks
- test on the models or runtimes the skill will actually target
