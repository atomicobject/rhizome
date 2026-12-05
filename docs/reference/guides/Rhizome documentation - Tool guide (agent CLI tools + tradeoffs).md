---
type: ReferenceDoc
summary: "What each `rzm agent` retrieval surface is best at, where it is weak, and how to combine the tools into a predictable reading workflow."
reference-kind: guide
derived-from:
  - docs/reference-notes/Rhizome documentation - Tool guide (agent CLI tools + tradeoffs).md
last-verified: 2026-12-05
status: active
---

# Rhizome documentation - Tool guide (agent CLI tools + tradeoffs)

## Summary

Rhizome's agent surfaces are complementary. `vault-context` orients, `semantic-query` and semantic `ontology-query` discover, `files` reads deterministically, and `file-context` supplies contract-heavy connective tissue. Single simple calls stay on the CLI; bespoke multi-step retrieval belongs in one inline `rzm agent code execute <<'JS'` call.

## Recommended pattern

For a single focused lookup, run the CLI command directly:

1. orient with `vault-context`
2. discover likely entrypoints with `semantic-query` or metadata-only `files`
3. read selected files with `files --include-content`
4. contextualize the files or directories you will change with `file-context`

For bespoke, open-ended, or cross-layer retrieval (combining `queryRecipe`, semantic/filtered `ontologyQuery`, 1-hop `neighborhood`/`localGraph`, and reading the top Markdown note bodies), compose those calls in **one inline `rzm agent code execute <<'JS'` script** (1–2 stateless read-only calls need no `--session-id`; reserve `rzm agent start --intent "<task>"` for multi-turn workflows or cross-call dedupe): collect top paths, hydrate bodies in one batched `rzm.files({ inputs: topPaths, includeContent: true, budgetChars })`, and filter/project only the needed fields (plus coverage, truncation, and warning flags) inside JavaScript. Return ≤ ~8–10 KB directly on stdout (1 turn total); when rich multi-record context legitimately exceeds ~10 KB (for example 15–45 KB), format clean Markdown (or JSONL) to a temp file and return `{ outPath, bytes, lines, counts, truncated }` so one `read_file` loads it without shell stdout truncation.

## Core tradeoff

`file-context` is optimized for constraints and linked docs, not for full code-body reading. Pair it with `files` (directly or inside code mode) whenever you need deterministic source review. Reserve saved scripts for deterministic, repeatable operations; use dynamic inline code mode for bespoke questions.
