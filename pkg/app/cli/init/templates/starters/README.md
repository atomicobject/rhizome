# Workflow starters

Each directory is one `rzm init` starter. Its assets are grouped by where they install:

| Source under `<id>/` | Installs to |
| --- | --- |
| `template.yaml` | Nothing. Resolver metadata: `requires`, `activatesByDefault`, and `optionalAddon: true` for an add-on no starter activates by default, installed only when chosen with `--addons` or `--add-addon`. Catalog text for `rzm init --check --json`: `name`, `description`, `fit` (the repository signals that suggest the starter; every starter needs one), and `cautions` (credentials, spend, data egress, and prerequisites). The report derives each entry's `types` from `module/ontology/*.graphql`, so `cautions` never lists type names. |
| `repo/**` | The same relative path in the target repository, e.g. `repo/docs/specs/README.md` → `docs/specs/README.md`. |
| `module/**` | The starter's module, `.rhizome/modules/<id>/`, e.g. `module/views/specs.yaml` → `.rhizome/modules/<id>/views/specs.yaml`. Asset kinds go in `ontology/` (`*.graphql`), `recipes/`, `views/`, `tasks/`, and `scripts/` (written once, executable). Files a script reads by a relative path, such as compounding's `models.json` and `references/`, sit beside them. |
| `agents/skills/<name>/**` | `.agents/skills/<name>/` and `.claude/skills/<name>/` |
| `agents/AGENTS.md` | The starter's managed block in `AGENTS.md` and `CLAUDE.md` |
| `agents/skill-overlays/*.yaml` | No file. Patches slots in other starters' skills before they install. |

Core skills that install regardless of starter live in `../skills/markdown/`.

Init moves a starter file it installed in a flat `.rhizome/` folder before modules into the module when the copy is unedited, and keeps an edited copy instead of installing its module copy.

Script tests and fixtures for a starter live under `../../testdata/<id>/`, outside the embedded tree, so they never install downstream.

## Skill authoring rules for starters

- **Split retrieval by shape:** Reserve saved scripts and actions for deterministic, repeatable operations (fixed audit rules, validated mutations, bounded orientation packets, strict sensitivity/audience filtering). For bespoke, open-ended, or nuanced cross-layer retrieval, teach dynamic inline `rzm agent code execute <<'JS'` composition (`queryRecipe`, semantic/filtered `ontologyQuery`, `ontologyQuerySchema`, and batched `rzm.files({ inputs, includeContent: true })` with selective, non-duplicated projections: results up to 6 KiB print inline, and `rzm agent code execute` writes a larger result to a file and prints a summary under 4 KiB (`{ ok, spilled, outputFile, outputBytes, outputLines, summary, preserved, hint }`) to read with one file read; write curated Markdown to a private temp file only for prose-heavy results) rather than shipping catch-all dump scripts or pushing multi-turn file-read loops.
- **Embed a compact 4-line Runtime Quick-Facts box (avoid multi-hop doc chains):** Domain/starter skills that use code mode should inline a 4-line Runtime Quick-Facts box so agents skip `rhizome/SKILL.md` and `references/code-mode.md` on routine inquiries:
  1. ESM-only runner: use `await import("node:fs")`, never `require()`.
  2. 1–2 stateless read-only `rzm agent code execute <<'JS'` calls need no `--session-id` (and no `rzm agent start`); reserve sessions for multi-turn workflows or cross-call dedupe.
  3. Check every operation's `ok` (the outer script returns `ok: true` even when an awaited call fails) and keep `errors`, `warnings`, and coverage with selected and spilled data. Harnesses cut stdout near 8 KB, so results over 6 KiB are written to a file and stdout carries `{ ok, spilled, outputFile, outputBytes, outputLines, summary, preserved, hint }`: read `outputFile` instead of rerunning, and check each `rzm.files` entry's `contentOmittedReason`, `contentTruncated`, and `remaining`.
  4. Load the `rhizome` skill's `references/code-mode.md` only for unfamiliar GraphQL/recipe mechanics, schema bounds, sandbox recovery, or `rzm.files` dedupe/truncation edge cases.
- **Separate read-only inquiry from write/audit gates:** Explicitly distinguish fast 1–2 call read-only inquiry routes from mutation and full-vault validation/audit gates so ordinary Q&A never triggers heavy validation scripts.
- **Use harness-neutral skill phrasing:** Route across skills with neutral wording ("use the `<name>` skill" or "load the `<name>` skill") rather than harness-specific syntax (`$name`, `/name`, or `.agents/skills/...`).
- **Put only real commands in backticks:** Never place nonexistent `rzm` subcommands or flags inside backticks (even in "do not run ..." warnings), because `TestShippedGuidanceNamesRealCommandsAndFlags` parses every backticked `rzm` literal across shipped skills and starters.
