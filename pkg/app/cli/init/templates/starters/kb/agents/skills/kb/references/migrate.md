# Migrate from `ao-kb` to Standalone `kb`

Use this reference when a repository still carries legacy `ao-kb` starter or toolkit artifacts and should run cleanly on the standalone `kb` starter.

> **Ignore globally or locally installed `ao-kb` skills:** Once a repository adopts `kb`, ignore any globally or locally installed `ao-kb` skills or legacy `ao-kb` commands—use ONLY the `kb` skill so standalone `kb` workflows are never mixed with legacy `ao-kb` toolkit workflows.

## 1. Detect an Unmigrated `ao-kb` Setup

Check for any of these markers at the repository root:

- `.rhizome/modules/ao-kb/` directory (legacy starter module, bindings, or `ao-model.generated.graphql`)
- `ao-kb` enabled in `.rhizome/config.yml` or `.rhizome/workflows.yml`
- Legacy skill folders `.agents/skills/ao-kb*` or `.claude/skills/ao-kb*`
- A managed `ao-kb` template block in `AGENTS.md` or `CLAUDE.md`
- Legacy toolkit metadata `.kb/config/vault.md`
- Legacy compiled model files under `artifacts/_assets/_model/*.yaml` (or `products/*/artifacts/_assets/_model/*.yaml`)

If none of these exist, no migration is needed—normal `rzm init --add-addon kb` and `rzm index` are sufficient.

## 2. Run the Automated Migration Script

**100% of authored notes are preserved untouched.** Migration never deletes or rewrites authored content under `assertions/`, `sources/`, `concepts/`, `artifacts/`, `model/`, `products/`, or `MOCs/`.

1. **Preview first (read-only, zero file changes):**
   ```bash
   node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --dry-run
   ```
   (In a trusted repository, you can also run `rzm kb migrate-from-ao-kb`.) Inspect the reported findings: legacy module paths, config entries, stale generated schemas, and any legacy `_model/*.yaml` files that need agent-guided conversion in Step 3.

2. **Apply the migration and reindex:**
   ```bash
   node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --apply
   rzm index
   ```
   `--apply` delegates starter switching, `.rhizome/config.yml` / `.rhizome/workflows.yml`, and `AGENTS.md` / `CLAUDE.md` updates to `rzm init --remove-addon ao-kb --add-addon kb` (under `repoconfig.LockLocalConfig`), removes only fingerprint-verified unedited legacy files (checked against `.rhizome/generated-files.yml`) and generated AO binding outputs, preserves any locally edited or unrecorded files for manual review, and refuses symlinked folders outside the repository. Confirm that `AGENTS.md` now carries the `kb` managed block and review any `preservedLocalEdits` reported.

3. **Verify the migrated Knowledge Base:**
   ```bash
   rzm validate ontology
   node .rhizome/modules/kb/scripts/check.mjs   # `rzm kb check` runs the same script once the repository is trusted
   node .rhizome/modules/kb/scripts/verify-quotes.mjs --strict
   ```
   Also run `rzm agent ontology-query --query '{ kbItem(first: 1) { kbId } assertion(first: 1) { kbId headline } }'` to confirm both the Markdown spine and YAML `RECORD` graph query cleanly via `kbId`. Note that the underlying YAML and frontmatter key stays `id`—no authored files need key renames.

## 3. Agent-Guided Conversion of Legacy `_model/*.yaml` Files

If the repository has legacy `artifacts/_assets/_model/*.yaml` (or `products/*/artifacts/_assets/_model/*.yaml`) files, convert their structured content into native `model/*.yaml` records incrementally rather than bulk-deleting them:

1. **Keep original `_model/*.yaml` files untouched until verified.** Read them as input sources only.
2. **Map legacy records onto the 6 `kb` YAML `RECORD` types (`references/model.md`):**
   - Screens, flows, components, integrations, actors, and options → `KbItem` (`items[]`)
   - Entities, fields, and column mappings → `Concept` + `KbAttribute` (`attributes[]`, using explicit `referencesEntity` for foreign keys)
   - Business rules, constraints, and invariants → `KbRule` (`rules[]`, declaring `appliesToSurfaceKinds` where relevant)
   - State machines, events, and causal policies → `KbTransition` (`transitions[]`)
   - Decisions, open questions, risks, tensions, and evidence links → `KbClaim` (`claims[]`, preserving `provenance.source`, `provenance.locator`, and `quote_hash`)
   - Verification checks, tests, or probes → `KbCheck` (`checks[]`)
   - Follow-ups (`_model/follow-ups.yaml`, `follow_ups[]`) → `KbClaim(kind: "follow-up")` in `model/delivery/follow-ups.yaml` (shape in `references/model.md`), one per row:

     | Legacy field | Native field |
     | --- | --- |
     | `id` | `legacyIds: [<id>]`; write a new `fu-<source code>-<slug>` id |
     | `text` | `headline` (owner, verb, object) and `statement` |
     | `owner` (a person slug) | `owner: [<actor id>]`; write the person `KbItem(kind: "actor")`, with its `organization`, first when none exists |
     | `when`, `due` | `when` or `due` (never both; a `due` date wins) |
     | `status` | `open`, `done` (also for `closed`), or `dropped`; a closed one also needs `closedOn`, the closing evidence's date, else the date `git log` shows the status changed |
     | `source`, `quote` | `provenance.source` and the `provenance.locator` of the line span that holds the quote (find it in the raw file; `kb-graph.mjs cite` checks it) |
     | `said_by`, `said_on` | `provenance.speaker` and `validFrom` |
     | `external` | `ticket` |

     Drop `triage`. When a source names the passage that closed a follow-up, link it with a `resolves` relation (`references/curate.md` §1).
3. **Write atomically through `kb-graph.mjs apply`:**
   ```bash
   node .rhizome/modules/kb/scripts/kb-graph.mjs apply \
     --file model/<topic>.yaml \
     --batch \
     --input /tmp/converted-model-<topic>.json
   ```
   Using `kb-graph.mjs apply` ensures unique `id`s, canonical `KbClaim.predicate` values, product-scope isolation, STRICT reference integrity against existing `assertions/`, `sources/`, `concepts/`, and `artifacts/`, and automatic `quote_hash` computation.
4. **Verify before retiring legacy files:**
   ```bash
   node .rhizome/modules/kb/scripts/kb-graph.mjs audit --verify-quotes
   rzm index
   rzm validate ontology
   ```
   Confirm zero broken references, zero `UNVERIFIED_QUOTE` findings, and complete coverage of the legacy records in `model/**/*.yaml`. Only archive or delete the original `_model/*.yaml` files after a human confirms the converted graph.
