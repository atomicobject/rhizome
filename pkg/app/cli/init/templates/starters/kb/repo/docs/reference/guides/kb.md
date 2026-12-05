# Knowledge Base (`kb`)

The optional standalone `kb` starter gives any repository a graph-first, AI-maintained Knowledge Base directly in Rhizome—with zero `.kb/config/vault.md`, `_model/*.yaml`, `uv`, or binding-compiler ceremony.

> **Ignore legacy `ao-kb` skills in `kb` repositories:** Once a repository uses the `kb` starter, ignore any globally or locally installed `ao-kb` skills or `/ao-kb:*` commands and use ONLY the `kb` skill. If an unmigrated `ao-kb` setup is present, follow the migration section below.

## Hybrid Spine + YAML `RECORD` Architecture

Human-read prose stays in a **4-type Markdown spine**, while dense relational modeling lives in an **AI-maintained 6-type YAML `RECORD` graph** (`model/**/*.yaml`, `products/*/model/**/*.yaml`):

- **Markdown spine (`KbEvidence` / `KbEndpoint`):**
  - `Source` (`sources/**/*.md`, raw evidence archived under `sources/_raw/`)
  - `Assertion` (`assertions/**/*.md`, optional human-authored Markdown claims)
  - `Concept` (`concepts/**/*.md`, glossary and domain prose)
  - `Artifact` (`artifacts/**/*.md`, stakeholder briefs, decision memos, saved inquiry reports)
  - Plus navigation/curation documents: `ConflictRegistry`/`ConflictEntry`, `MapOfContent`, `Submission`, and `CurationDocument`.
- **YAML `RECORD` graph (`KbGraphRecord & KbEndpoint`, `space: "kb"`):**
  - `KbItem` (`items[]`): workflows, ordered steps, system components, MCP servers (`surfaceKind: mcp_server`), autonomous agents (`surfaceKind: agent`, `autonomy`, `humanGate`), contracts, entities, behaviors, states, events, options, and actors.
  - `KbClaim` (`claims[]`): generalized cross-layer assertion and reified relationship edge (`subjects --[predicate]--> objects`) with grounded provenance (`provenance.source`, `passageLocator`, `provenance.quote_hash`, speaker) and polymorphic `@references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT)`.
  - `KbRule` (`rules[]`): cross-surface invariants, hard requirements, business/review/mapping rules, guardrails, UX constraints, and `modeling_convention` extensions with `appliesToSurfaceKinds`.
  - `KbAttribute` (`attributes[]`): logical data model attributes owned by a `Concept` or entity `KbItem`, keeping explicit typed foreign keys (`referencesEntity`) separate from prose and recording physical `sourceColumns`.
  - `KbTransition` (`transitions[]`): unified Event-Storm / Statechart / TLA+ transitions connecting `behavior`, `fromState`, `event`, `toState`, `emittedBy`, `handledBy`, and `enforces`.
  - `KbCheck` (`checks[]`): first-class verification records (evals, falsifier probes, reconciliations, unit/integration/property tests, and `tla_proof` runs) with `codeRefs`, `formalSpecRef`, and `verifiedCommit`.

In GraphQL, every Markdown spine type and YAML `RECORD` type exposes its logical identifier as `kbId` (mapped from the underlying YAML/frontmatter `id` key). All 6 YAML `RECORD` roots support `text:` BM25 search, `semantic:` retrieval, `neighborhood`, and `localGraph` directly in GraphQL.

## Zero-Ceremony Setup

Run from the repository root, using the repository's Rhizome launcher in place of `rzm`:

1. Enable `kb` in Rhizome Desktop Setup, or run `rzm init --add-addon kb` (or `rzm init --addons kb` on first init).
2. Run `rzm index` (or let the running Rhizome watcher index automatically). Normal Rhizome indexing discovers `model/**/*.yaml` and `products/*/model/**/*.yaml` directly from `modeling.graphql`—no `.kb/config/vault.md`, `uv`, or binding compiler step is required.
3. Optional verification:
   - Query the graph: `rzm agent ontology-query --query '{ kbItem(first: 1) { kbId } assertion(first: 1) { kbId headline } }'`
   - Check health: `node .rhizome/modules/kb/scripts/check.mjs` (or `rzm kb check` / `rzm kb readiness` / `rzm kb index` after `rzm trust`).
4. Module actions (`rzm kb check`, `rzm kb readiness`, `rzm kb index`, `rzm kb kb-graph`, `rzm kb verify-quotes`, `rzm kb migrate-from-ao-kb`, and `rzm kb read-evidence` for gitignored raw sources) require a trusted repository (`rzm trust`). Without `rzm trust`, run the Node scripts under `.rhizome/modules/kb/scripts/` directly; raw-evidence views show gitignored files as unresolved rather than guessing, and symlinked raw sources are refused.

Supported raw evidence extensions under `sources/_raw/**` (and `products/<slug>/sources/_raw/**`) for passage display and SHA-256 `quote_hash` verification: `.md`, `.txt`, `.csv`, `.tsv`, `.json`, `.jsonl`, `.sql`, `.yaml`, `.yml`, `.xml`, `.tla`, and `.cfg`.

## `kb` Skill Routes & Built-In Tooling

The starter installs one router skill (`kb`) with 11 focused references under `agents/skills/kb/references/`:

- **`inquire.md`** — cross-layer inquiry (inline `rzm agent code execute <<'JS'` first, plus `inquire.js` and GraphQL templates)
- **`ingest.md`** — raw source archiving + parallel Map→Reduce transcript disentanglement and replay protocol
- **`model.md`** — authoring workflows, operational reality (`as_is`/`specimen`), logical data models, MCP/agents, transitions, and checks
- **`hypothesize.md`** — competing options, falsifiers, tensions, and decision graduation without premature commitment
- **`steer.md`** — active decided approaches, `impact because cause` risks, opportunities, and per-item definition strategies
- **`extend.md`** — Tier 1 zero-SDL and Tier 2 10-line `.rhizome/ontology/project.graphql` extensions + progressive-disclosure UX
- **`challenge.md`** — 2-stage deterministic audit + isolated read-only Agent-as-Judge verification (`SOUND`/`THIN_ICE`/`CONTESTED`/`ABSTAIN_TRUNCATED`)
- **`curate.md`** — tension resolution, claim supersession, product-scope isolation, and index/quote checks
- **`brief.md`** — grounded stakeholder briefs and sensitivity filtering (`audience: "client"`)
- **`orchestration.md`** — multi-agent roles, refinement loops, stop rules, and single-agent fallback
- **`migrate.md`** — detecting and migrating legacy `ao-kb` setups and `_model/*.yaml` files cleanly to `kb`

### CLI, Recipes, and Read Scripts

- **Deterministic graph CLI (`kb-graph.mjs`):** `rzm kb kb-graph` or `node .rhizome/modules/kb/scripts/kb-graph.mjs` provides atomic, schema-checked writes (`apply`, `link`, `supersede`) and zero-Rhizome standalone reads/audits (`query`, `traverse`, `cite`, `audit` with `--verify-quotes`, `--packet`, `--emit-judge-packet`).
- **Quote verifier (`verify-quotes.mjs`):** `rzm kb verify-quotes` or `node .rhizome/modules/kb/scripts/verify-quotes.mjs` verifies (`--strict`) and computes (`--compute --source <src> --locator <loc>`) SHA-256 `quote_hash` across both Markdown `Assertion`s and YAML `KbClaim`s.
- **Query recipes:** `kb-modeling.yaml` ships 6 modeling recipes (`kb-workflow-trace`, `kb-hypothesis-lineage`, `kb-component-checks`, `kb-behavior-trace`, `kb-invariant-coverage`, `kb-thin-ice`) beside 5 Markdown spine recipes in `kb.yaml` (`kb-claim-to-source`, `kb-reverse-impact`, `kb-concept-evidence`, `kb-artifact-evidence`, `kb-model-to-evidence`).
- **Code-mode read scripts (`.rhizome/modules/kb/scripts/reads/`):** `inquire.js`, `thin-ice.js`, `workflow-audit.js`, `behavior-audit.js`, and `invariant-coverage.js` accept `kbProducts` (and `products`) and report `recallMode` and truncation explicitly.

## 2-Tier Ontology Self-Extension & Knowledge Base Site

- **Tier 1 (Zero-SDL):** Use open `KbItem.kind`/`subkind`, `KbClaim.subkind`, custom predicates declared via `KbRule(ruleKind: "modeling_convention")`, and extra YAML fields (automatically searchable via `recordOwnText`).
- **Tier 2 (10-line `.rhizome/ontology/project.graphql`):** Declare project-local YAML `RECORD` types implementing `KbGraphRecord & KbEndpoint` with `@source(shape: RECORD, space: "kb", key: {field: "id"})` and `kbId: String @field(path: "id")` (keep `KbEvidence` Markdown-only).
- **Knowledge Base site (`group: Knowledge Base`):** Opens on **Home** with areas for Knowledge, Decisions, System, Definition & delivery, and Curation (including the data-gated **Invariant coverage** tab). Every view obeys `SPEC-0135 R1`: authored records, deterministic computed checks, and Agent-as-Judge findings stay separated, missing or truncated data is disclosed explicitly, views never write directly, and request buttons hand drafts to chat.

## Migrating from `ao-kb`

Repositories using the legacy `ao-kb` starter can move to standalone `kb` without losing any authored notes (`assertions/`, `sources/`, `concepts/`, `artifacts/`, `model/`, `products/`, `MOCs/`):

1. Preview migration findings without modifying files:
   ```bash
   node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --dry-run
   ```
2. Apply the migration, switch the add-on, and reindex:
   ```bash
   node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs --apply
   rzm init --remove-addon ao-kb --add-addon kb
   rzm index
   ```
3. Verify ontology health and quotes (`rzm validate ontology`, `rzm kb check`, `node .rhizome/modules/kb/scripts/verify-quotes.mjs --strict`).
4. If legacy `artifacts/_assets/_model/*.yaml` files remain, follow `kb`'s `references/migrate.md` to convert them incrementally into `model/*.yaml` via `kb-graph.mjs apply` while keeping the originals intact until verified.

## Re-init, Removal, and Ejection

- Re-run `rzm init` to receive managed updates; locally edited files are preserved for explicit reconciliation.
- `rzm init --remove-addon kb` removes unedited starter assets without touching authored Knowledge Base notes or `model/**/*.yaml`.
- `rzm init --eject kb` keeps installed files and stops managing them; `rzm init --restore kb` resumes management.
