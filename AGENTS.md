# Rhizome

Keep changes within the requested scope. Preserve existing behavior outside it. Run checks that exercise the change. Get authorization before publishing, deploying, or changing a live vault.

Follow the [engineering policy](docs/engineering/README.md) and the affected [subsystem contract](docs/reference/subsystems/README.md). Use Rhizome's link-safe commands for note moves and linked heading renames. Keep local credential values out of agent context. Edit the source templates for shipped skills and regenerate with `rzm init`. Test installed examples against realistic evidence and missing data. When designing or editing Rhizome skills, recipes, or starters, reserve canned scripts for deterministic, repeatable operations (fixed audits, validated mutations, bounded packets, strict access filtering) and teach dynamic inline `rzm agent code execute <<'JS'` composition with tight output budgets for bespoke retrieval. In shipped skills and starters, use harness-neutral skill phrasing ("use the `<name>` skill", not `$name`, `/name`, or `.agents/skills/...`), put only real `rzm` commands and flags in backticks (`TestShippedGuidanceNamesRealCommandsAndFlags` parses every backticked `rzm` literal), separate fast read-only inquiry from mutation/audit gates, and follow the [starter authoring rules](pkg/app/cli/init/templates/starters/README.md).

For changes to reads, indexing or rendering, check [what work grows with the vault](docs/engineering/architecture.md#work-proportional-to-the-request). Use the `rhizome-performance` skill for performance investigations.

<!-- BEGIN RZM INIT RHIZOME BLOCK -->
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

- Config: `.rhizome/config.yml`, ignore: `.rhizome/ignore`. Notes: Markdown/HTML. Code: whole repository (anchors enabled; disabled anchors: `python`, `cs`).
<!-- END RZM INIT RHIZOME BLOCK -->

<!-- BEGIN RZM INIT TEMPLATE BLOCK: core -->
## Core Identity

- `Person` notes identify accountable humans. Resolve the local user with `rzm agent current-user validate` (`current-user set "<Person title>"` to configure; `current-user show` to inspect); never infer from chat, OS, Git, or vault names.
<!-- END RZM INIT TEMPLATE BLOCK: core -->

<!-- BEGIN RZM INIT TEMPLATE BLOCK: agentic-engineering -->
## Agentic Engineering

- Load `agentic-engineering` for spec, effort, plan, review, close, settle, decision, `foundation-review`, or `ingest-transcript` work, and for new behavior, contract/schema/cross-cutting changes, or effort-scoped work ([docs/engineering/review-and-approval.md](docs/engineering/review-and-approval.md)). Precedence: user request, [docs/engineering/](docs/engineering/README.md), skill defaults.
- Clear, bounded local fixes stay local—no effort or status check required.
- Approved plans authorize covered steps and review fixes; stop only for out-of-plan decisions, scope changes, or destructive actions.
<!-- END RZM INIT TEMPLATE BLOCK: agentic-engineering -->

<!-- BEGIN RZM INIT TEMPLATE BLOCK: action-items -->
## Action Items

- Load `action-items` to create, query, or update `#action-item` checkboxes (`assignee::`, optional ISO `due:: YYYY-MM-DD`, direct `ActionItem` recipes, `rzm agent current-user validate` before "my action items").
<!-- END RZM INIT TEMPLATE BLOCK: action-items -->

<!-- BEGIN RZM INIT TEMPLATE BLOCK: compounding -->
## Compounding

- Load `compounding` to mine sessions, review proposals, or edit shards/findings (`docs/memory/`, via `shards.mjs`).
- Before editing or running commands in an unfamiliar area, check `node .rhizome/modules/compounding/scripts/lookup.mjs --files|--command|--task ...`.
- State non-obvious repository facts in one reply sentence so session mining captures them.
<!-- END RZM INIT TEMPLATE BLOCK: compounding -->
