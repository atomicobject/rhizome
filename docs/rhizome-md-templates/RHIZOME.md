# Rhizome integration

Managed by `rzm init`—keep repo-specific guidance outside these fences.

## Route through the Rhizome skill

- Load the `rhizome` skill for explicit Rhizome commands (search, ontology/GraphQL, validation, sessions, setup, or `rzm agent code execute`), link-safe Markdown note/attachment moves and linked heading renames, or cross-note rationale/specs that source code and tests do not answer.
- Skip it for ordinary code edits and bug fixes whose scope is clear from source and tests. Workflow skills own their deliverables and call `rhizome` for mechanics.
- For skill authoring, follow the harness's own guidance first; Rhizome enablement is opt-in.

## Integration failures

- If `rzm` is missing, unbuilt, or broken, proceed with ordinary coding work using normal codebase tools and note the gap only if it affects the result.
- Stop only for explicit Rhizome operations, structured-note mutations, or link-sensitive Markdown moves/renames; name the failed layer and never imply Rhizome was used. Repair with `rzm init --agents <agents>` (or see `rhizome`'s `references/installation-and-integration.md`).

### Repo configuration

{{REPO_CONFIG}}
