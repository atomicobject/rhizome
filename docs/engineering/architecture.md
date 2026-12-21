# Architecture

Consulted when placing code, crossing a boundary, or reusing or adding a pattern. Used during planning and implementation.

## Defaults

Reuse an established pattern before proposing an abstraction. Keep a change inside the module that owns the behavior; when it must cross a boundary, name the boundary and the contract it depends on in the plan.

Treat a new schema, public contract, ownership boundary, or reusable pattern as a decision to surface, with its tension and a recommendation, rather than something to introduce quietly inside an implementation.

## Work proportional to the request

During design and review, ask what grows when unrelated notes, links or open tabs multiply. Trace a representative request or edit through its callers. Filter and page before loading details, share repeated lookups within a request, and refresh only affected readers. A small response can hide a full scan.

Explain when global work is necessary, such as a complete audit. For incremental work, identify the evidence that makes reuse safe and the fallback when it expires. Check the [testing policy](testing-policy.md#defaults) when a change affects that cost.

## Team extensions

Load the owning subsystem note when a change touches behavior, contracts, or invariants, or when ownership is unclear; a mechanical edit needs no preflight. The constraints in those notes are normative, and a change that moves an invariant updates the note in the same change set and bumps `last-verified`. Map: [subsystems overview](../reference/subsystems/overview.md), folder to note table: [subsystems README](../reference/subsystems/README.md). No backward-compatibility shims: simplify and delete, and provide migration paths instead. The typed query layer, stores single-writer rule, and init template sources of truth (`docs/rhizome-md-templates/*`, `pkg/app/cli/init/templates/**`) are the boundaries most often crossed by accident.

A bundled starter (`pkg/app/cli/init/templates/starters/<id>/`) follows the experience rules in the shipped [`rhizome` skill](../../pkg/app/cli/init/templates/skills/markdown/rhizome/references/custom-views/experiences.md#change-an-experience-as-one-unit). An engine change that alters what a starter reads or can do updates that starter's views, scripts, skills, fixtures, and end-to-end tests in the same change. When a starter needs indexing, parsing, or refresh behavior the engine lacks, change the engine instead of adding a starter-side compiler, parser, mode file, or command users must run.

Bundled starters, skills, and recipes also follow the retrieval-composition boundary in [`skill-authoring.md`](../../pkg/app/cli/init/templates/skills/markdown/rhizome/references/skill-authoring.md), [`code-mode.md`](../../pkg/app/cli/init/templates/skills/markdown/rhizome/references/code-mode.md), and [starter authoring rules](../../pkg/app/cli/init/templates/starters/README.md): reserve canned scripts (`scripts/*.js`, module actions, CLI helpers) for deterministic, repeatable operations (fixed audit rules, validated mutations, bounded orientation packets, strict sensitivity or audience filtering), and teach dynamic inline `rzm agent code execute <<'JS'` composition over clean primitives with semantic-first defaults (with honest lexical fallback) and two-tier output sizing (project selectively without duplicating keys; return ≤ ~8–10 KB directly on stdout, or spill > ~10 KB curated Markdown/JSONL to a temp file returning `{ outPath, bytes, lines, counts, truncated }` for one `read_file`) for bespoke or open-ended retrieval instead of shipping catch-all dump scripts or pushing multi-turn file-read loops. Domain/starter skills may embed a compact 4-line code-mode Runtime Quick-Facts box to avoid multi-hop doc chains, must separate fast 1–2 call read-only inquiry from mutation/audit gates, use harness-neutral skill phrasing ("use the `<name>` skill"), and put only real `rzm` subcommands and flags in backticks.
