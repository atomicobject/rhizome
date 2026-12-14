# Rhizome integration

Managed by `rzm init`—keep repo-specific guidance outside these fences.

## Route through the Rhizome skill

- Load the `rhizome` skill for explicit Rhizome operations, link-safe Markdown moves, linked heading renames or cross-note rationale that source and tests cannot explain.
- Skip it for clear local edits and routine reads covered by a domain skill. Use the `rhizome` skill’s `references/code-mode.md` for unfamiliar retrieval mechanics.
- Follow the harness's skill-authoring guidance first. Rhizome enablement is opt-in. For skills that use the vault, load the `rhizome` skill's `references/skill-authoring.md` when creating or revising them.

## Integration failures

- If `rzm` is missing, unbuilt, or broken, proceed with ordinary coding work using normal codebase tools and note the gap only if it affects the result.
- Stop only for explicit Rhizome operations, structured-note mutations, or link-sensitive Markdown moves/renames; name the failed layer and never imply Rhizome was used. Repair with `rzm init --agents <agents>` (or see `rhizome`'s `references/installation-and-integration.md`).

### Repo configuration

{{REPO_CONFIG}}
