# Rhizome integration

`rzm init` manages this block. Keep local guidance outside it.

## Route through the Rhizome skill

- Load the `rhizome` skill for explicit Rhizome operations, link-safe Markdown moves, linked heading renames or cross-note rationale beyond source and tests.
- Skip it for clear local edits and routine reads covered by a domain skill. For unfamiliar queries see `rhizome`'s `references/code-mode.md`.
- Follow harness authoring guidance first. Rhizome enablement is opt-in. For vault skills use `rhizome`'s `references/skill-authoring.md`.

## Integration failures

- On `runtime_access_denied`, request host access for blocked reads (127.0.0.1, plus OS and filesystem access for startup). Carry the requirement into later commands and delegated runs. Preserve trust and write scope. Verify partial writes before retrying.
- If `rzm` is unavailable, proceed with ordinary coding work. Disclose material gaps. Stop for explicit Rhizome operations, structured-note writes or link-sensitive moves and renames. Name the failed layer. Never imply a failed read succeeded. See `references/installation-and-integration.md`.

### Repo configuration

{{REPO_CONFIG}}
