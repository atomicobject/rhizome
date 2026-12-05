# Architecture

Consulted when placing code, crossing a boundary, or reusing or adding a pattern. Used during planning and implementation.

## Defaults

Reuse an established pattern before proposing an abstraction. Keep a change inside the module that owns the behavior; when it must cross a boundary, name the boundary and the contract it depends on in the plan.

Treat a new schema, public contract, ownership boundary, or reusable pattern as a decision to surface, with its tension and a recommendation, rather than something to introduce quietly inside an implementation.

## Team extensions

Load the owning subsystem note when a change touches behavior, contracts, or invariants, or when ownership is unclear; a mechanical edit needs no preflight. The constraints in those notes are normative, and a change that moves an invariant updates the note in the same change set and bumps `last-verified`. Map: [subsystems overview](../reference/subsystems/overview.md), folder to note table: [subsystems README](../reference/subsystems/README.md). No backward-compatibility shims: simplify and delete, and provide migration paths instead. The typed query layer, stores single-writer rule, and init template sources of truth (`docs/rhizome-md-templates/*`, `pkg/app/cli/init/templates/**`) are the boundaries most often crossed by accident.

A bundled starter (`pkg/app/cli/init/templates/starters/<id>/`) follows the experience rules in the shipped [`rhizome` skill](../../pkg/app/cli/init/templates/skills/markdown/rhizome/references/custom-views/experiences.md#change-an-experience-as-one-unit). An engine change that alters what a starter reads or can do updates that starter's views, scripts, skills, fixtures, and end-to-end tests in the same change. When a starter needs indexing, parsing, or refresh behavior the engine lacks, change the engine instead of adding a starter-side compiler, parser, mode file, or command users must run.
