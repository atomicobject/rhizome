---
name: ao-kb-setup
description: Install, initialize (standalone Rhizome-native or existing AO KB toolkit vault), check, refresh bindings, or recover the Rhizome AO KB workspace.
---

# AO KB setup

Execute setup, upgrade, and indexing commands **for the user** via your shell tool—users should never need to drop to a command line to initialize, upgrade, or refresh an AO KB. Pause for human action only when `rzm trust` is needed (trust is interactive; guide the user to approve the trust prompt in Rhizome Desktop or run `rzm trust` once).

Use the repository's Rhizome launcher for every command below. Run from the vault root (the KB root, or the account root for a multi-product KB). This skill handles **two setup paths**:
- **Standalone Rhizome-native KB (default, zero ceremony)**: Just enable/update the `ao-kb` add-on (via Rhizome Desktop Setup or `rzm init --add-addon ao-kb`). **No `refresh-bindings`, no `selection.json`, no manual `notes.includes`, no `.kb/config/vault.md`, `_model/*.yaml`, `uv`, or `kb-site` required.** Normal Rhizome indexing (`rzm index`) and live file watching automatically discover and index static `RECORD` paths (`model/**/*.yaml`, `products/*/model/**/*.yaml`) declared by `modeling.graphql`, and Desktop views automatically infer native mode.
- **Existing AO KB toolkit vault (`--single true` or `--product <slug>`)**: Connects an existing `atomic-ai-prompt-toolkit/plugins/ao-kb` repository (schemaVersion 8, or 4–7 single-product knowledge-only), keeping AO knowledge/model authoring with `/ao-kb:process`, `/ao-kb:curate`, and `/ao-kb:suggest`. Never run AO ingestion, curation, generation, or publishing during setup.

## Standalone Native Setup (Quick Path — No `refresh-bindings` Needed)

For a fresh or standalone Rhizome-native Knowledge Base without `.kb/config/vault.md`:

1. **Install or update the add-on:** Enable `ao-kb` in Rhizome Desktop Setup, or run `rzm init --add-addon ao-kb` (or `rzm init --addons ao-kb` on first init).
2. **Author & index normally:** Create or update records under `model/**/*.yaml` (via `kb-graph.mjs`) and Markdown notes under `sources/`, `concepts/`, `artifacts/`, or `assertions/`. Normal `rzm index` and Rhizome's live file watcher automatically pick up `model/**/*.yaml` and `products/*/model/**/*.yaml` from the installed `modeling.graphql` `RECORD` schema—no `notes.includes` edit and no `refresh-bindings` step are needed.
3. **Verify (optional):** Prove the projection with `rzm agent ontology-query --query '{ kbItem(first: 1) { aoId } }'` (or `source(first: 1) { title }`), then hand off modeling/inquiry/ingestion to the `ao-kb` skill.

## Upgrading an Existing Toolkit Vault to the Graph Model

When a user opens an existing toolkit KB and wants the new YAML graph model (`model/**/*.yaml`), skills, and unified Desktop views without using the CLI:

1. **Refresh managed starter assets:** Enable/update `ao-kb` in Rhizome Desktop Setup or run `rzm init --add-addon ao-kb` so the vault receives the latest views, scripts, and skills (`ao-kb`, `ao-kb-setup`). Normal indexing already picks up `model/**/*.yaml` automatically.
2. **Pick how to handle legacy `_model/*.yaml` bindings (one question if not already stated):**
   - **Graduate to pure native mode (retire legacy `_model/*.yaml`, lean Desktop views, no `uv`/`kb-site`):** Run `rzm ao-kb refresh-bindings --native true` once. This optional graduation step withdraws legacy `ao-model.generated.graphql` and records `mode: "native"` in `selection.json` while keeping all Markdown notes (`sources/`, `assertions/`, `concepts/`, `artifacts/`, `.kb/curation/_conflicts.md`) and `model/**/*.yaml` intact.
   - **Hybrid mode (keep existing `_model/*.yaml` beside `model/**/*.yaml`):** Keep or refresh legacy toolkit bindings with `rzm ao-kb refresh-bindings --single true` (or `--product <slug>` for multi-product vaults). Normal Rhizome indexing automatically indexes `model/**/*.yaml` alongside the compiled `_model/*.yaml` bindings.
3. **Index and verify:** Run `rzm index` (or `node .rhizome/modules/ao-kb/bindings/cli.mjs index` + `rzm ao-kb check` when verifying legacy toolkit bindings), then continue directly with the `ao-kb` skill.

## Legacy Toolkit Vault Setup Steps

Only run the toolkit binding pipeline below when connecting an existing `atomic-ai-prompt-toolkit/plugins/ao-kb` vault (with `.kb/config/vault.md` / `_model/*.yaml`) or graduating one away from `ao-model.generated.graphql`:

1. **Install.** `rzm init --add-addon ao-kb`, or `rzm init --addons ao-kb` on first init. Init installs static assets and the binding compiler. It declares no source ownership: AO KB notes are edited through Rhizome like any other note, and AO's own skills keep editing them too. It runs no project-specific compiler. `rzm init --check` checks managed files only.
2. **Trust.** Module actions run only in a trusted repository. If `rzm ao-kb check` is refused as untrusted, ask the user to accept the trust prompt in Rhizome Desktop (or run `rzm trust` once; never run it for them). Until then, `node .rhizome/modules/ao-kb/scripts/check.mjs` prints the same check.
3. **Check.** `rzm ao-kb check` inspects `.kb/config/vault.md`, schemaVersion (8, or absent, which reads as current; single-product 4–7 reads knowledge through a legacy adapter with model `not applicable`; legacy product-mode or other versions are unsupported), product mode, toolkit stamp, note includes, source ownership, knowledge bindings, sequence-shaped frontmatter connections, and saved analysis; model checks inspect `uv` + pinned `kb-site`, model bindings, and model index. If `knowledge bindings` is `error` because local schema types collide with the starter's (e.g., lowercase `assertion`/`concept`/`source`/`artifact` in `.rhizome/ontology/`), stop and ask the user whether to retire or rename them.
4. **Includes.** Static non-hidden `RECORD` paths (`model/**/*.yaml`, `products/*/model/**/*.yaml`) are discovered automatically from `modeling.graphql` without editing `notes.includes`. Hidden directories (such as `.kb/curation/_conflicts.md` or `.kb/curation/*.md`) remain opt-in and require explicit entries in `notes.includes`; toolkit `refresh-bindings` and the index wrapper append missing curation and compiled `_model/*.yaml` entries automatically without clobbering existing lines. When `notes.includes` is a flow list or uses anchors/aliases, append any missing hidden curation entries reported by `check` by hand.
5. **Ownership.** The `source ownership` row reports what `.rhizome/source-ownership.yml` does now. An installation from before editing was enabled still carries the starter's former read-only declaration; refresh lifts exactly those former AO KB paths while keeping entries other tools declared. Never add ownership entries on the user's behalf.
6. **Refresh bindings (toolkit vaults & graduation only).** Choose the exact mode:
   - **Marked multi-product toolkit vault:** `rzm ao-kb refresh-bindings --product <slug>` (product is required and persisted; clears `mode: "native"`).
   - **Single-product or markerless multi-flat toolkit vault:** `rzm ao-kb refresh-bindings --single true` (clears `mode: "native"`).
   - **Optional graduation from legacy `_model/*.yaml` to native mode:** `rzm ao-kb refresh-bindings --native true` (withdraws stale `ao-model.generated.graphql` and persists `mode: "native"` in `selection.json`; mutually exclusive with `--product`, `--single`, and `--toolkit`).
   Later bare refreshes (`rzm ao-kb refresh-bindings`) reuse the persisted selection. Below schemaVersion 8, toolkit refresh publishes knowledge bindings only and marks the model stage `not applicable`. `--toolkit <absolute path to packages/kb-site>` selects a local AO checkout at the pinned revision. If a toolkit model stage is blocked, run `rzm ao-kb engine-compatibility` (with `--prepare true` for a missing pinned dependency) and resolve `dependency missing`, `duplicate IDs`, `stale`, or `error` before certifying the model index. Confirm `note includes` is `ok`, and if includes changed by hand rerun `rzm init` before `rzm init --check`.
7. **Index.** For standalone native vaults, plain `rzm index` (or Rhizome's live file watcher) is sufficient. For legacy toolkit vaults that require a verified compiler receipt, run `node .rhizome/modules/ao-kb/bindings/cli.mjs index` (verifies the 14 knowledge roots plus schemaVersion 8 toolkit model record counts and writes a signed receipt; if it reports `ao_index_inputs_changed`, refresh bindings and rerun). Prove the projection with `rzm agent ontology-query --query '{ kbItem(first: 1) { aoId } assertion(first: 1) { title } }'`.
8. **Knowledge site.** Once indexed, the **Knowledge Base** group opens on Home with `KbEndpoint` (`Knowledge graph`), `KbEvidence` (`Evidence records`), and `KbGraphRecord` (`Graph records`) cleanly grouped. After upgrading from older releases that used `group: Knowledge` or `group: Product model`, reindex (and rerun `rzm ao-kb refresh-bindings` for legacy toolkit vaults) and check `rzm validate views` for any kept custom views with retired groups or duplicate defaults. Use the label definitions in `docs/reference/guides/ao-kb.md`'s "The Knowledge Base site" table whenever describing counts or labels.

Report three states separately, with evidence: **starter installed** (`init --check` and `starterInstalled`), **bindings ready** (`bindingsReady` from `check`, noting native mode or legacy schemaVersion 4–7 where toolkit model is `not applicable`), and **index ready** (the check's verified receipt plus a typed query). Include source ownership, selected mode/product, and saved analysis state.

For direct CLI instructions and lifecycle behavior, read `docs/reference/guides/ao-kb.md`.
