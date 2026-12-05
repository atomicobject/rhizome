---
name: ao-kb-setup
description: Install, initialize (standalone Rhizome-native or existing AO KB toolkit vault), check, refresh bindings, or recover the Rhizome AO KB workspace.
---

# AO KB setup

Execute these setup, upgrade, binding-refresh, and indexing commands **for the user** via your shell tool—users should never need to drop to a command line to initialize, upgrade, or refresh an AO KB. Pause for human action only when `rzm trust` is needed (trust is interactive; guide the user to approve the trust prompt in Rhizome Desktop or run `rzm trust` once).

Use the repository's Rhizome launcher for every command below. Run from the vault root (the KB root, or the account root for a multi-product KB). This skill handles **two setup paths**:
- **Standalone Rhizome-native KB (`--native true`)**: No `.kb/config/vault.md`, `_model/*.yaml`, `uv`, or `kb-site` required. Uses the 4-type Markdown spine (`sources/`, `concepts/`, `artifacts/`, optional `assertions/`) plus AI-maintained YAML `RECORD` graphs under `model/**/*.yaml`.
- **Existing AO KB toolkit vault (`--single true` or `--product <slug>`)**: Connects an existing `atomic-ai-prompt-toolkit/plugins/ao-kb` repository (schemaVersion 8, or 4–7 single-product knowledge-only), keeping AO knowledge/model authoring with `/ao-kb:process`, `/ao-kb:curate`, and `/ao-kb:suggest`. Never run AO ingestion, curation, generation, or publishing during setup.

## Standalone Native Setup (Quick Path)

For a fresh or standalone Rhizome-native Knowledge Base without `.kb/config/vault.md`:

1. **Install:** Run `rzm init --add-addon ao-kb` (or `rzm init --addons ao-kb` on first init).
2. **Trust:** If `rzm ao-kb check` reports the repository is untrusted, ask the user to accept the trust prompt in Rhizome Desktop (or run `rzm trust` once; never run it for them). Until then, `node .rhizome/modules/ao-kb/scripts/check.mjs` runs read-only checks.
3. **Refresh native bindings:**
   ```bash
   rzm ao-kb refresh-bindings --native true
   ```
   This persists `{ "formatVersion": 1, "mode": "native", "accountRoot": ".", "product": null }` in `.rhizome/modules/ao-kb/bindings/selection.json`, withdraws any stale `ao-model.generated.graphql`, skips `uv`/`kb-site`, and automatically appends `model/**/*.yaml` to `notes.includes` (starting with `**/*.md` if `notes.includes` was absent). `--native` cannot be combined with `--product`, `--single`, or `--toolkit`.
4. **Index and verify:**
   ```bash
   node .rhizome/modules/ao-kb/bindings/cli.mjs index
   rzm ao-kb check
   ```
   Prove the projection with `rzm agent ontology-query --query '{ kbItem(first: 1) { aoId } }'` (or `source(first: 1) { title }`), then hand off modeling/inquiry/ingestion to the `ao-kb` skill.

## Upgrading an Existing Toolkit Vault to the Graph Model

When a user opens an existing toolkit KB and wants the new YAML graph model (`model/**/*.yaml`), skills, and unified Desktop views without using the CLI:

1. **Refresh managed starter assets:** Run `rzm init --add-addon ao-kb` so the vault receives the latest views, scripts, and skills (`ao-kb`, `ao-kb-setup`).
2. **Pick the binding mode with the user (one question if not already stated):**
   - **Native mode (lean Desktop views, `ao-kb` skill prompts, no `uv`/`kb-site`):** Run `rzm ao-kb refresh-bindings --native true`. Keeps all Markdown notes (`sources/`, `assertions/`, `concepts/`, `artifacts/`, `.kb/curation/_conflicts.md`) intact, includes `model/**/*.yaml`, and retires `ao-model.generated.graphql` (`_model/*.yaml`).
   - **Hybrid mode (keep existing `_model/*.yaml` beside `model/**/*.yaml`):** Run `rzm ao-kb refresh-bindings --single true` (or `--product <slug>` for multi-product vaults). When the first `model/*.yaml` file is created later, rerun `rzm ao-kb refresh-bindings` automatically before indexing so `model/**/*.yaml` is appended to `notes.includes`.
3. **Index and verify:** Run `node .rhizome/modules/ao-kb/bindings/cli.mjs index` and `rzm ao-kb check`, then continue directly with the `ao-kb` skill.

## Full Setup & Toolkit Vault Steps

1. **Install.** `rzm init --add-addon ao-kb`, or `rzm init --addons ao-kb` on first init. Init installs static assets and the binding compiler. It declares no source ownership: AO KB notes are edited through Rhizome like any other note, and AO's own skills keep editing them too. It runs no project-specific compiler. `rzm init --check` checks managed files only.
2. **Trust.** Module actions run only in a trusted repository. If `rzm ao-kb check` is refused as untrusted, ask the user to run `rzm trust` in the repository; it is interactive, so never run it for them. Until then, `node .rhizome/modules/ao-kb/scripts/check.mjs` prints the same check.
3. **Check.** `rzm ao-kb check` reports named rows. In native mode, `.kb/config/vault.md` and `uv` are not required and the toolkit model rows report `not applicable`. In an unconfigured directory without `.kb/config/vault.md` and without `--native true`, `AO KB root` reports `error` (`next: "blocked"`) until you either run `rzm ao-kb refresh-bindings --native true` or point at a toolkit vault. For toolkit vaults, knowledge checks inspect `.kb/config/vault.md`, schemaVersion (8, or absent, which reads as current; single-product 4–7 reads knowledge through a legacy adapter with model `not applicable`; legacy product-mode or other versions are unsupported), product mode, toolkit stamp, note includes, source ownership, knowledge bindings, sequence-shaped frontmatter connections, and saved analysis; model checks inspect `uv` + pinned `kb-site`, model bindings, and model index. If `knowledge bindings` is `error` because local schema types collide with the starter's (e.g., lowercase `assertion`/`concept`/`source`/`artifact` in `.rhizome/ontology/`), stop and ask the user whether to retire or rename them.
4. **Includes.** Note includes must cover `assertions/**`, `sources/**`, `concepts/**`, `artifacts/**`, and `model/**/*.yaml` (plus `products/<selected>/model/**/*.yaml` in product mode when YAML models exist). If `notes.includes` is absent, discovery covers Markdown only; a first list replaces that default, so start it with `**/*.md` because structured YAML sources (`model/**/*.yaml`) require an explicit include naming their extension. Refresh and the index wrapper append missing entries automatically—`model/**/*.yaml`, `.kb/curation/_conflicts.md` (or `.kb/curation/*.md`), `products/<selected>/.kb/curation/*.md`, and any compiled `_model/*.yaml` sources—without clobbering existing lines. When `notes.includes` is a flow list or uses anchors/aliases, append the entries reported by `check` by hand.
5. **Ownership.** The `source ownership` row reports what `.rhizome/source-ownership.yml` does now. An installation from before editing was enabled still carries the starter's former read-only declaration; refresh lifts exactly those former AO KB paths while keeping entries other tools declared. Never add ownership entries on the user's behalf.
6. **Refresh bindings.** Choose the exact mode:
   - **Standalone native:** `rzm ao-kb refresh-bindings --native true` (persists `mode: "native"`, withdraws any stale `ao-model.generated.graphql`, requires no `uv` or `.kb/config/vault.md`).
   - **Marked multi-product toolkit vault:** `rzm ao-kb refresh-bindings --product <slug>` (product is required and persisted; clears `mode: "native"`).
   - **Single-product or markerless multi-flat toolkit vault:** `rzm ao-kb refresh-bindings --single true` (clears `mode: "native"`).
   Later bare refreshes (`rzm ao-kb refresh-bindings`) reuse the persisted selection (including `mode: "native"`). Below schemaVersion 8, toolkit refresh publishes knowledge bindings only and marks the model stage `not applicable`. `--toolkit <absolute path to packages/kb-site>` selects a local AO checkout at the pinned revision. If a toolkit model stage is blocked, run `rzm ao-kb engine-compatibility` (with `--prepare true` for a missing pinned dependency) and resolve `dependency missing`, `duplicate IDs`, `stale`, or `error` before certifying the model index. Confirm `note includes` is `ok`, and if includes changed by hand rerun `rzm init` before `rzm init --check`.
7. **Index.** `node .rhizome/modules/ao-kb/bindings/cli.mjs index` runs real indexing, verifies the 14 knowledge roots (8 Markdown roots + 6 YAML `RECORD` roots) plus schemaVersion 8 toolkit model record counts where applicable, and writes a signed receipt covering Markdown spine files, `model/**/*.yaml` (and `products/<slug>/model/**/*.yaml`), curation files, and compiled model sources. If it reports `ao_index_inputs_changed`, refresh bindings and rerun the index wrapper. Then prove the projection with `rzm agent ontology-query --query '{ kbItem(first: 1) { aoId } assertion(first: 1) { title } }'`.
8. **Knowledge site.** Once index ready, the **Knowledge Base** group opens on Home with `KbEndpoint` (`Knowledge graph`), `KbEvidence` (`Evidence records`), and `KbGraphRecord` (`Graph records`) cleanly grouped. After upgrading from older releases that used `group: Knowledge` or `group: Product model`, rerun `rzm ao-kb refresh-bindings`, reindex, and check `rzm validate views` for any kept custom views with retired groups or duplicate defaults. Use the label definitions in `docs/reference/guides/ao-kb.md`'s "The Knowledge Base site" table whenever describing counts or labels.

Report three states separately, with evidence: **starter installed** (`init --check` and `starterInstalled`), **bindings ready** (`bindingsReady` from `check`, noting native mode or legacy schemaVersion 4–7 where toolkit model is `not applicable`), and **index ready** (the check's verified receipt plus a typed query). Include source ownership, selected mode/product, and saved analysis state.

For direct CLI instructions and lifecycle behavior, read `docs/reference/guides/ao-kb.md`.
