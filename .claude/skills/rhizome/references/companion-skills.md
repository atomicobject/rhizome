# Companion skills for experiences

Use this guide when building a skill that pairs with a custom Rhizome experience (or an external domain toolkit) so human browsing in the app and agent work in the harness stay aligned. For general opt-in skill design, read `skill-authoring.md`; for view and panel design, read `custom-views.md` and `custom-views/experience-design.md`.

## Pair the experience and skill as one system

Treat the web experience and the companion skill as two surfaces over one domain model (for example, a decision register with Home, area tabs, record pages, and a companion skill):

1. **One data contract, two consumers.** Put shared cross-record reads, such as connectivity or inventory, in a saved recipe or module script. Views can execute a recipe through `POST /api/v1/query-recipes/{id}/execute` or call a registered module action. Agents can run the same recipe or action. Home counts, filtered drill-down rows, recipe output, and agent answers must agree for the same scope.
2. **Concrete view-to-agent handoffs.** Views delegate work through `SendToChatButton` (never a raw copy button), passing the canonical record locator, active scope, requested output, and write boundary. Use `mode="draft"` only when the person must finish typing details, and keep raw prompt text behind the button. Agent answers link back to records or views where helpful.
3. **One authority map up front.** State clearly in `SKILL.md` who owns writes for each record family (an external CLI writer, human editing in the app, or Rhizome mutations), who owns authoritative lists, and what Rhizome adds (joins, cross-tabs, link traversal, semantic recall, and coverage).

## Router layout and lean scripts

- Keep the authority map and task routing in `SKILL.md`. Put workflow details in the reference for that task.
- Embed a compact 4-line code-mode Runtime Quick-Facts box (ESM-only / dynamic `import()`, no `require()`; no `--session-id` for 1–2 stateless reads; check each operation's `ok` and preserve `errors`, `warnings`, and coverage in returned and spilled data; ~10 KB stdout ceiling with private temp-file spill returning `{ outPath, bytes, lines, counts, truncated, warnings, errors }`) so routine domain inquiries skip the `rhizome` skill and `code-mode.md`.
- Explicitly separate fast 1–2 call read-only inquiry routes from mutation and full-vault validation/audit gates so ordinary Q&A never triggers heavy validation scripts. Use harness-neutral skill phrasing ("use the `<name>` skill", not `$name`, `/name`, or `.agents/skills/...`), and put only real `rzm` commands and flags in backticks.
- Open every `references/*.md` file with a one-sentence "read when…" trigger so agents load only the slice a task needs.
- Ship `scripts/*.js` (`skill-scripts.md`) for deterministic, repeatable work (fixed audits, strict sensitivity or audience filtering, validated mutations, bounded orientation packets, or repeated multi-page joins). Do not write a script whose core is one GraphQL query or recipe, or a catch-all inquiry dump script for open-ended questions—teach dynamic inline `rzm agent code execute <<'JS'` composition (`code-mode.md`) over recipes, semantic/filtered `ontologyQuery`, and batched `rzm.files` with compact, non-duplicated projections instead.
- Keep repo-local or generated root names dynamic: teach agents to discover them from `ontology-query-schema` instead of freezing generated names into prose. Ship the skill with the starter whose schema it describes so both evolve together.

## Check scope, access, and freshness

"Read-only" describes a capability, not that a result is current, complete, or shareable. Apply scope and audience checks in the experience and the companion skill. Check readiness, freshness, and coverage before reporting results.

- **Repository and scope parity.** Confirm the active repository is configured and that Rhizome's indexed scope matches the project, product, or subset the caller asked about before trusting counts.
- **Lane-specific readiness.** Check readiness through one fast authoritative check, separating independent read surfaces (for example, notes versus generated model records) rather than blocking every read on one coarse flag.
- **Audience and status gates fail closed.** When an external tool enforces sensitivity ceilings, client/internal splits, or current-versus-superseded status, use that tool's authorized projection for records and relationship endpoints in both the view and the skill. Compute sidebar and Home counts from the same authorized records. Withhold a record and its links when the source cannot confirm the audience may see them. If access is clear and lifecycle status is missing, mark the status unknown.
- **Post-write freshness without loops.** After an external writer or mutation runs, account for index refresh lag once with a bounded check instead of polling forever or presenting stale counts as fresh.
- **Partial coverage stays explicit.** Files excluded by ignore rules or `notes.includes` are invisible to typed queries. Use authorized file reads when needed and state which sources were outside the query.
- **Preserve links on moves.** Respect external-writer boundaries for edits, and when a domain workflow moves or archives linked Markdown notes, prefer `rzm note move` whenever link rewriting is permitted (`markdown-mutations.md`), explicitly overriding raw `git mv` guidance that would break or drop inbound links.

## Evaluate before shipping

Verify both the skill's mechanics and its real-world harness behavior:

- **Compile examples in CI.** Run every fenced GraphQL example and bundled script against a live fixture vault in CI so schema drift fails fast. Cross-check script counts against the domain authority for an exact match.
- **Test with and without the skill across models.** Run realistic tasks, out-of-distribution questions, and negative-control tasks (unrelated work that must *not* trigger the skill) across at least two model families or harnesses (for example, Claude and Codex), each on a fresh disposable copy of the vault.
- **Include hard edge cases:** explicit slash commands, implied questions, an unavailable or missing Rhizome capability, an audience-restricted read, a stale index right after a write, and a scoped archive or move.
- **Grade outcomes independently.** Score skill activation, accuracy against the original sources, retained inbound links, and whether the agent changed only the intended files.
