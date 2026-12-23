---
type: TechnicalSpec
id: SPEC-0144
aliases:
  - SPEC-0144
  - ao-kb-native-modeling-and-inquiry
summary: "Ships the standalone `kb` starter (`pkg/app/cli/init/templates/starters/kb/`) as a graph-first, AI-maintained hybrid knowledge engine while leaving the legacy `ao-kb` starter untouched for existing `atomic-ai-prompt-toolkit` vaults: pairs the 4-type Markdown spine (Source, Assertion, Concept, Artifact) with 6 orthogonal YAML RECORD types anchored by generalized cross-layer KbClaim (`kbId`, `space: \"kb\"`, polymorphic `@references`), adds strictly-general Rhizome Go engine upgrades (localGraph RECORD edges, text:/semantic: selectors on RECORD GraphQL roots, homogeneous RECORD interface roots, automatic YAML RECORD discovery), ships deterministic `kb-graph.mjs`, `verify-quotes.mjs`, and `migrate-from-ao-kb.mjs` CLIs, 6 modeling + 5 spine recipes, 5 code-mode scripts, the `kb` router skill + 11 references (including `migrate.md` and `steer.md`), Opus-approved Curation Invariant coverage tab, and Neon interactive HTML comps (`docs/design/kb/native-modeling-comps.html`)."
spec-status: active
last-updated: 2026-12-21
---

# Standalone `kb` Starter: Graph-First Native Modeling, Cross-Layer Assertions, and Multi-Agent Inquiry

## Summary

The legacy `ao-kb` starter ([[format-neutral-embedded-nodes-and-ao-kb-adoption|SPEC-0133]], [[ao-kb-knowledge-site|SPEC-0135]]) treats Rhizome as a read-only companion beside `atomic-ai-prompt-toolkit/plugins/ao-kb` and `kb-site`'s 73-kind YAML `_model/`. Real engagements (CSS Phase 2, SalesBridge) and upcoming engagement shapes (data migrations, MCP servers with agent guidance, formal state-chart / TLA+ verified core protocols) exposed five structural limits:

1. **Rigid screen-centric taxonomy vs flexible cross-layer graph:** Workflows, cross-surface hard requirements & invariants, logical data models & N-way schema collisions, MCP tool surfaces (distinct from autonomous agents), data-migration sources/targets/specimens, formal state-chart / TLA+ behavioral models, and competing hypotheses do not fit `standard-metamodel@1`'s screen-oriented tables—yet multiplying dozens of narrow Markdown note types creates brittle boilerplate and traps `Assertion` in Layer 2.
2. **Human-authored Markdown friction for AI-maintained graph data:** Internal modeling graphs, cross-layer relationships, and verification records are maintained by AI agents while humans primarily read rendered Rhizome views, briefs, and primary sources. Forcing AI agents to maintain high-density relational graphs in Markdown inline `key:: value` syntax forfeits Rhizome's native structured `RECORD` capabilities (`@references(mode: STRICT)`, keyed cross-file resolution, atomic schema-validated scripts).
3. **Checklist-for-weak-models skill design & skill collision:** `ao-kb-rhizome/SKILL.md` enforces a read-only ceremony instead of giving frontier models clear epistemic invariants, atomic graph maintenance tools, composable GraphQL/code-mode primitives, parallel specialist transcript disentanglement, and multi-agent refinement loops—and overloading `ao-kb` risks mixing standalone native workflows with globally installed legacy `ao-kb` toolkit skills.
4. **No zero-ceremony standalone onboarding:** Vaults without `.kb/config/vault.md` or `_model/*.yaml` should initialize cleanly via `rzm init --add-addon kb` and `rzm index` without `uv`, `refresh-bindings`, or pinned `kb-site` packages.
5. **No cross-surface verification loop or progressive-disclosure UX path:** Teams lack deterministic + Agent-as-Judge checks verifying whether invariants and formal state machines constrain every surface (UI, API, MCP server, autonomous agent, migration pipeline), and lack progressive-disclosure UX patterns that surface richer views and bespoke Rhizome experiences only as domain data demands them.

Following a 3-round Technical Plan Council, a Graph-First + AI-Maintained YAML Architecture Council (empirically verified against a live compiled `rzm` binary and disposable vaults), and post-review separation from the legacy toolkit companion, this spec ships the **standalone `kb` starter** (`pkg/app/cli/init/templates/starters/kb/`) while restoring `pkg/app/cli/init/templates/starters/ao-kb/` untouched as the legacy `atomic-ai-prompt-toolkit` companion, alongside strictly-general Go engine upgrades:

- **Two-Tier Hybrid Storage (Standalone `kb` + Clean Migration from `ao-kb`):**
  - **Markdown Spine (Human-Read Prose & Primary Evidence):** `sources/**/*.md` (+ `sources/_raw/*`), `assertions/**/*.md`, `concepts/**/*.md` (human glossary & domain prose), `artifacts/**/*.md` (stakeholder briefs, walkthroughs, saved inquiry reports), `.kb/curation/_conflicts.md`, `MOCs/`, and `_improvements/`.
  - **AI-Maintained Structured YAML Graph (`model/**/*.yaml` and `products/*/model/**/*.yaml`):** **6 orthogonal YAML `RECORD` types** (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`)—down from 26 Markdown/Section types in earlier drafts—using native Rhizome `@source(shape: RECORD, space: "kb", key: {field: "id"})`, GraphQL `kbId` over YAML/frontmatter `id`, and polymorphic `@references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT)` that resolve and hydrate across **both** YAML `RECORD`s and Markdown spine notes in one hop.
  - **Clean `ao-kb` Migration (`migrate-from-ao-kb.mjs` + `references/migrate.md`):** Preserves 100% of authored notes (`assertions/`, `sources/`, `concepts/`, `artifacts/`, `model/`, `products/`, `MOCs/`), transitions starter plumbing cleanly to `kb`, guides incremental conversion of legacy `_model/*.yaml` files via `kb-graph.mjs apply`, and explicitly instructs agents in `AGENTS.md` and `kb/SKILL.md` to ignore globally or locally installed `ao-kb` skills in `kb` repositories.
- **Generalized Cross-Layer `KbClaim` (Universal Annotation & Reified Edges):**
  - `KbClaim` annotates ANY `KbEndpoint` node (`subjects`) AND optionally reifies an attributed, uncertain, or contested relationship (`subjects --[predicate]--> objects`) with full provenance (`source`, `passageLocator`, `quote_hash`, `speaker`, `speaker_role`), confidence, and status.
  - Because `KbClaim` itself implements `KbEndpoint`, a second `KbClaim` can support, challenge, qualify, contradict, or supersede a first relationship claim. This absorbs hypotheses/options, tensions, risks, opportunities, decisions, specimens, falsifiers, and arbitrary cross-layer relationships without type proliferation.
- **Dedicated Types Strictly Where Structure Pays Rent:**
  - `KbItem` (universal open-kind graph node for workflows, ordered steps, system components, MCP servers, autonomous agents, contracts, entities, behaviors, states, events, options)
  - `KbClaim` (generalized cross-layer assertion & reified edge)
  - `KbRule` (cross-surface invariants, hard requirements, business/review/mapping rules, guardrails, UX constraints)
  - `KbAttribute` (logical data model attribute owned by a `Concept` or entity `KbItem`, with explicit `referencesEntity` FK target and `sourceColumns`)
  - `KbTransition` (unified event-storm / statechart / TLA+ causal transition & policy)
  - `KbCheck` (first-class evals, falsifiers, reconciliations, unit/integration/property tests, and TLA+ formal proofs with `codeRefs` and `verifiedCommit`—also laying clean groundwork for future `agentic-engineering`-on-KB traceability)
- **Strictly-General Rhizome Go Engine Upgrades:**
  1. **`localGraph` preserving `RECORD` endpoints and `@references` edges** (`pkg/ontology/noderead/graph.go`): fixes endpoint-scoped graph assembly so `localGraph` on a structured `RECORD` returns its authored `@references` edges instead of zero edges.
  2. **`text:` and `semantic:` selectors on `TypeRoleEmbeddedNode` (`RECORD`) GraphQL roots & homogeneous `RECORD` interface roots** (`pkg/store/note_text_search.go`, `pkg/ontology/query/schema.go`, `roots_embedded.go`, `selectors.go`): exposes the already-indexed FTS5 (`ontology_record`) and semantic vector (`ontology_node`) tables directly on every structured `RECORD` GraphQL root and homogeneous `RECORD` interface root (`kbGraphRecord(...)`) across all of Rhizome.
  3. **Automatic `RECORD` path discovery:** Normal `rzm index` and live file watching discover `model/**/*.yaml` and `products/*/model/**/*.yaml` directly from `@source(shape: RECORD, paths: ...)` without requiring manual `notes.includes` edits or a binding compiler.
- **2-Tier Project Self-Extension (10-line Tier 2 SDL):**
  - **Tier 1 (Zero-SDL):** Open `KbItem.kind`/`subkind`, open `KbClaim.subkind`/`predicate`, `KbRule(ruleKind: "modeling_convention")`, plus arbitrary extra YAML fields automatically searchable via `recordOwnText`.
  - **Tier 2 (10-line `.rhizome/ontology/project.graphql`):** Any project-local YAML `RECORD` type implementing `KbGraphRecord & KbEndpoint` needs only `kbId: String @field(path: "id")` (with `space: "kb"`) from the interface and immediately plugs into `KbClaim.subjects`/`objects`/`evidence`, `KbCheck.subjects`/`verifies`, `KbRule.appliesTo`, `neighborhood`, `localGraph`, `text:`/`semantic:`, and `rzm validate`.
- **Deterministic AI Maintenance CLI (`kb-graph.mjs`), Quote Verifier (`verify-quotes.mjs`), Migration CLI (`migrate-from-ao-kb.mjs`), Recipes & Code-Mode Reads:**
  - Atomic validated writes (`apply`, `link`, `cite`, `supersede`, `audit`) with idempotent upserts by `id`, canonical predicate enforcement, automatic `quote_hash` computation, product-scope isolation checks, and bounded `JudgePacket` generation.
- **Outcome-Driven Multi-Agent `kb` Router Skill + Progressive-Disclosure UX:**
  - Compact router + 11 focused references (`inquire`, `ingest`, `model`, `hypothesize`, `steer`, `extend` [including bridging to Rhizome's `experiences` custom-view authoring for bespoke progressive-disclosure UX], `challenge`, `curate`, `brief`, `orchestration`, `migrate`), proven via frozen-rubric live behavioral evals on **Gemini 4 Neon** and **GPT-6.2 Sol** plus token/latency benchmarks.
  - Live TSX view edits gated by **Claude Opus 5.5 (High)** UX Council, accompanied by Neon interactive HTML UX comps (`docs/design/kb/native-modeling-comps.html`).

## Goals

- Keep the legacy `ao-kb` starter untouched for existing `atomic-ai-prompt-toolkit` vaults (schemaVersion 4–8, single, multi-flat, multi-product, optional `_model/*.yaml` adapter) and all existing Go, Node, and Playwright `e2e-ao-kb` tests, while shipping the new graph-first engine as the standalone `kb` starter (`pkg/app/cli/init/templates/starters/kb/`).
- Ship strictly-general Go engine upgrades (`localGraph` for `RECORD`s; `text:` + `semantic:` on `RECORD` GraphQL roots; homogeneous `RECORD` interface roots; automatic `RECORD` path discovery) with dedicated Go tests and zero `kb`/`ao-kb`-specific logic in Go.
- Support zero-ceremony standalone setup (`rzm init --add-addon kb` + `rzm index`) with zero `.kb/config/vault.md`, `_model/*.yaml`, `refresh-bindings`, `uv`, or `kb-site` requirements, plus safe automated migration from legacy `ao-kb` setups via `migrate-from-ao-kb.mjs` (`rzm kb migrate-from-ao-kb`) and `references/migrate.md`.
- Deliver the 6-type graph-first YAML `RECORD` ontology with generalized cross-layer `KbClaim`, dedicated `KbItem`/`KbRule`/`KbAttribute`/`KbTransition`/`KbCheck`, `kbId` GraphQL field, `space: "kb"`, clean 3-layer `DisplayTree`, 10-line Tier 2 project self-extension, and zero collisions across the core starters (`core`, `action-items`, `compounding`, `complex-domain`, `agentic-engineering`, `kb`).
- Expand citable raw evidence extensions to structured text formats (`.md`, `.txt`, `.csv`, `.tsv`, `.json`, `.jsonl`, `.sql`, `.yaml`, `.yml`, `.xml`, `.tla`, `.cfg`) and selected-product `products/<slug>/sources/_raw/` with exact SHA-256 `quote_hash` parity.
- Ship `kb-graph.mjs`, `verify-quotes.mjs`, `migrate-from-ao-kb.mjs`, `modeling-core.mjs`, 6 modeling recipes (`kb-modeling.yaml`) + 5 spine recipes (`kb.yaml`), 5 code-mode inquiry/audit scripts (`reads/*.js` accepting `kbProducts` and `products`), and the outcome-driven `kb` router skill + 11 references, verified via live Neon + Sol behavioral evals and performance/efficiency benchmarks.
- Obey `SPEC-0135 R1` everywhere: distinguish authored truth, deterministic computed checks, and Agent-as-Judge findings; surface missing/truncated reads explicitly; never silently mutate authored truth.

## Non-Goals

- Modifying the legacy `ao-kb` starter or breaking existing `atomic-ai-prompt-toolkit` vault compatibility.
- Porting `kb-site`'s 73-kind YAML metamodel, prototype kit, or static-site publisher into `kb`.
- Rewriting the `agentic-engineering` starter to depend on `kb` in this effort (we design `codeRefs`/`KbCheck` cleanly for that future horizon and capture it as a follow-up).
- Shipping unreviewed live TSX UX views without **Claude Opus 5.5 (High)** UX approval.

## Requirements

- **Strictly-general Go engine upgrades:** `localGraph` MUST preserve `RECORD` endpoints and hydrate referenced targets in bounded SQLite batches; `text:` (BM25 over `ontology_record` FTS5) and `semantic:` (vector survey over `ontology_node`) MUST be exposed on `RECORD` roots and homogeneous `RECORD` interfaces without leaking `kb`/`ao-kb`-specific logic into Go or exposing `text:`/`semantic:` on Markdown `SECTION` roots; normal indexing MUST discover declared `@source(shape: RECORD, paths: ...)` YAML files automatically.
- **Standalone `kb` ontology & clean `ao-kb` separation:** `ao-kb` MUST remain untouched as the legacy toolkit companion, while `kb` ships the 4-type Markdown spine + 6 YAML `RECORD` types (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`), 3 interfaces (`KbEndpoint`, `KbEvidence`, `KbGraphRecord`), `kbId` GraphQL field over YAML/frontmatter `id`, `space: "kb"`, 10-line Tier 2 project-local `RECORD` extension path, and zero collisions across combined starters.
- **Zero-ceremony setup, `ao-kb` migration & product isolation:** `rzm init --add-addon kb` + `rzm index` MUST work immediately without `.kb/config/vault.md`, `refresh-bindings`, or `uv`; `migrate-from-ao-kb.mjs` (`--dry-run` / `--apply`) MUST migrate legacy `ao-kb` starter setups cleanly while preserving 100% of authored notes; `AGENTS.md` and `kb/SKILL.md` MUST instruct agents to ignore globally or locally installed `ao-kb` skills in `kb` repos; raw evidence extensions and selected-product isolation MUST hold across reads and writes.
- **Deterministic AI maintenance & standalone fallback:** `kb-graph.mjs` MUST enforce per-file atomic locking across revision check and rename, reject unsupported YAML constructs before rewriting, validate STRICT targets (`$fileStem` before `kbId`), support zero-Rhizome `query`/`traverse`/`audit`, and emit bounded `JudgePacket` payloads alongside `verify-quotes.mjs`, 6 modeling recipes (`kb-modeling.yaml`), 5 spine recipes (`kb.yaml`), 5 code-mode reads, and the outcome-driven `kb` skill.
- **Epistemic honesty & UX governance:** Every view, read script, and report MUST preserve `SPEC-0135 R1` (authored truth vs deterministic computed checks vs Agent-as-Judge findings; explicit missing/truncated read reporting) and ship live TSX UI additions only after **Claude Opus 5.5 (High)** approval.

---

## User Stories

### US1 - Two strictly-general Rhizome Go engine upgrades for structured `RECORD` graphs

- id:: ^SPEC-0144-US1
- summary:: Make structured YAML/JSON `RECORD` nodes first-class graph and search citizens across all of Rhizome by preserving `RECORD` endpoints/edges in `localGraph` and exposing `text:` and `semantic:` selectors on `TypeRoleEmbeddedNode` GraphQL roots.
- status:: ready

#### Acceptance Criteria

- `noderead.Scope.Graph` (`pkg/ontology/noderead/graph.go`) preserves `RECORD` source and target endpoints and returns authored `@references` edges when `localGraph` is queried on a structured `RECORD` node (matching `neighborhood` edges without widening to unrelated host-file doc edges).
- `pkg/store/note_text_search.go` adds `SearchRecordNodeIDsByText(ctx, text, typeNames, limit)` querying `intel_fts` (`item_type = 'ontology_record'`) joined with `ontology_nodes`, ranked by BM25.
- `pkg/ontology/query/schema.go` and `roots_embedded.go` expose `text: String` and `semantic: [String!]` on `TypeRoleEmbeddedNode` roots (alongside `first`, `offset`, `filters`, `sort`), combining cleanly with residual filters/sort and preserving exact existing pagination/coverage semantics when `text:` and `semantic:` are omitted.
- Dedicated Go tests in `pkg/ontology/query/structured_reads_test.go` and `pkg/store/` prove `localGraph` edges, `text:` BM25 search, and `semantic:` retrieval on YAML `RECORD`s with zero regressions in existing query/store suites.

### US2 - Minimalist 6-type graph-first YAML `RECORD` ontology + Markdown spine + 2-tier self-extension in standalone `kb`

- id:: ^SPEC-0144-US2
- summary:: Ship the 4-type Markdown spine alongside 6 orthogonal YAML `RECORD` types anchored by generalized cross-layer `KbClaim` (`kbId`, `space: "kb"`), 3-layer `DisplayTree`, and 10-line Tier 2 project self-extension inside `starters/kb/`, while keeping `starters/ao-kb/` untouched.
- status:: ready

#### Acceptance Criteria

- Markdown spine types `Source`, `Assertion`, `Concept` implement `KbEvidence & KbEndpoint`; `Artifact` implements `KbEndpoint`; every spine and YAML `RECORD` type exposes `kbId` over the underlying `id` key, and no interface carries `@display(role: TITLE)`.
- `KbEndpoint` (`plural: "Knowledge graph"`), `KbEvidence implements KbEndpoint` (`plural: "Evidence records", parent: "KbEndpoint"`), and `KbGraphRecord implements KbEndpoint` (`plural: "Graph records", parent: "KbEndpoint"`) yield a clean 3-layer `DisplayTree` under `"Knowledge Base"` with zero empty interface folders (`"Evidence records" < "Graph records" < "Knowledge graph"`), while keeping `Query.kbEvidence(...)` intact (`TypeRoleNote`-only implementors).
- `starters/kb/module/ontology/modeling.graphql` defines the 6 YAML `RECORD` types (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`) with `@node(locator: EMBEDDED)` + `@source(shape: RECORD, paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"], select: "<collection>[]", key: {field: "id"}, space: "kb")` + `@display(group: "Knowledge Base", parent: "KbGraphRecord")`.
- All `@references` fields target `KbEndpoint` (or narrowed concrete types) with `targetKey: ["$fileStem", "kbId"]`, `mode: STRICT`, `values: ELEMENTS`, paired with mirrored raw scalar `*Ids` fields sharing the same YAML `path:` for fast SQL-pushed `filters:`.
- `KbClaim` uses `passageLocator: String @field(path: "provenance.locator")` (never colliding with built-in `Node.locator: NodeLocator!`), implements `KbEndpoint` so claims can annotate or dispute other claims, and supports cross-layer polymorphic resolution across YAML `RECORD`s and Markdown spine notes in one field.
- Combined 6-starter compilation (`core`, `action-items`, `compounding`, `complex-domain`, `agentic-engineering`, `kb`), 4-archetype populated fixture (CSS Phase 2, SalesBridge, Data Migration, MCP + TLA+), `localGraph` + `text:` + `semantic:` queries on YAML `RECORD`s, `KbAttribute` explicit `referencesEntity` FK vs ambient prose separation, and 10-line Tier 2 `.rhizome/ontology/project.graphql` `MigrationTable` integration all pass in Go tests.

### US3 - Zero-ceremony `kb` setup, automatic YAML discovery, `ao-kb` migration, multi-product isolation, and expanded locators

- id:: ^SPEC-0144-US3
- summary:: Initialize standalone `kb` vaults directly via `rzm init --add-addon kb` + `rzm index` without `.kb/config/vault.md`, `refresh-bindings`, or `uv`; ship `migrate-from-ao-kb.mjs` to transition legacy `ao-kb` setups cleanly; enforce multi-product isolation; and support expanded raw-evidence extensions + SHA-256 `quote_hash`.
- status:: ready

#### Acceptance Criteria

- Enabling `kb` (`rzm init --add-addon kb`) and running normal `rzm index` automatically discovers `model/**/*.yaml` and `products/*/model/**/*.yaml` from `modeling.graphql`; `scripts/readiness.mjs`, `scripts/check.mjs`, `actions/index.yaml`, `reads/*.js`, and Knowledge Base views operate directly without `.kb/config/vault.md`, `selection.json`, `refresh-bindings`, or `uv`.
- `scripts/migrate-from-ao-kb.mjs` + `actions/migrate-from-ao-kb.yaml` support `--dry-run` and `--apply` migration from legacy `ao-kb` setups (removing/reconciling legacy starter plumbing while preserving 100% of authored notes under `assertions/`, `sources/`, `concepts/`, `artifacts/`, `model/`, `products/`, `MOCs/`).
- `module/scripts/lib/locators-core.mjs` (browser-safe plain `.mjs`) extracts locator parsing & `normalizePassageText` with expanded text extensions (`.md`, `.txt`, `.csv`, `.tsv`, `.json`, `.jsonl`, `.sql`, `.yaml`, `.yml`, `.xml`, `.tla`, `.cfg`) and `products/<slug>/sources/_raw/`; `views/knowledge/lib/locators.ts` and `passage.ts` re-use it; `scripts/read-evidence.mjs` enforces server-side selected-product scope and symlink refusal.

### US4 - Deterministic AI maintenance CLI (`kb-graph.mjs`), quote verifier, recipes, code-mode reads, and outcome-driven `kb` skill

- id:: ^SPEC-0144-US4
- summary:: Give AI agents atomic schema-checked YAML graph maintenance tools, deterministic cross-layer audits, 6 modeling + 5 spine GraphQL recipes, 5 code-mode scripts, and an outcome-driven multi-agent `kb` router skill proven via live Neon + Sol evals and efficiency benchmarks.
- status:: ready

#### Acceptance Criteria

- `module/scripts/lib/modeling-core.mjs` (browser-safe plain `.mjs`) implements pure deterministic builders & auditors: workflow swimlanes & handoffs, behavior/event-storm/statechart graph + orphan/stale-proof detection, unified system/component/MCP/agent map, cross-surface invariant coverage matrix, hypothesis option arena, logical data model ER builder (keeping typed `referencesEntity` FKs separate from prose mentions), `inSelectedProductScope`, and Thin-Ice + bounded `JudgePacket` builder.
- `module/scripts/kb-graph.mjs` + `module/actions/kb-graph.yaml` provide atomic idempotent `apply`, `link`, `cite`, `supersede`, `query`, `traverse`, and `audit` subcommands with canonical predicate validation, kind-profile validation, cross-product reference refusal, automatic `quote_hash` calculation, and optimistic-concurrency `--expected-hash` guard.
- `module/scripts/verify-quotes.mjs` + `module/actions/verify-quotes.yaml` verify & compute SHA-256 `quote_hash` across both Markdown `Assertion`s and YAML `KbClaim`s with `realpathSync` containment and golden parity against `testdata/ao-kb/booking`.
- `module/recipes/kb-modeling.yaml` ships 6 compiling GraphQL recipes (`kb-workflow-trace`, `kb-hypothesis-lineage`, `kb-component-checks`, `kb-behavior-trace`, `kb-invariant-coverage`, `kb-thin-ice`) beside 5 spine recipes in `module/recipes/kb.yaml` (`kb-claim-to-source`, `kb-reverse-impact`, `kb-concept-evidence`, `kb-artifact-evidence`, `kb-model-to-evidence`).
- `module/scripts/reads/{inquire,thin-ice,workflow-audit,behavior-audit,invariant-coverage}.js` query the 6 YAML `RECORD` roots + 4 Markdown spine roots + discovered Tier 2 `KbGraphRecord` types, accepting `kbProducts` (and `products`), using `text:`/`semantic:` on both Markdown and YAML roots with honest `recallMode` and `truncated` reporting.
- `module/scripts/reads/{survey,trace,passages}.js` run fixed-shape team reads: a multi-angle search, one record's history and checks, and original passages by record ID. They keep to the selected products, refuse a client audience, mark superseded and withdrawn notes, and check passages against their recorded quote hash. A draft, proposed or rejected replacement retires nothing, and a name that fits several records is a gap. They report unfinished lists, gaps and lexical fallback. `reads/lib/evidence.mjs` exports the same functions so inline code mode can combine them.
- The `kb` skill answers questions no recipe covers. It sets depth by task, sends open work to `references/investigate.md`, and separates what people said from what the agent concluded.
- `agents/skills/kb/SKILL.md` + 11 references (`inquire`, `ingest`, `model`, `hypothesize`, `steer`, `extend` [including bridging to Rhizome's `experiences` custom-view guidance], `challenge`, `curate`, `brief`, `orchestration`, `migrate`), concise `AGENTS.md` (≤8 non-empty lines, explicitly instructing agents to ignore globally or locally installed `ao-kb` skills and route unmigrated setups to `references/migrate.md`), `template.yaml`, and `repo/docs/reference/guides/kb.md` all validate cleanly against `ontologyquery.Prepare`, `schema.LoadSchema`, and `TestShippedGuidanceNamesRealCommandsAndFlags`.
- During ingest and curation the agent checks whether new evidence changes a Concept boundary. It asks for approval before changing Concept notes. In a single-product team KB, `concept-overlaps.js` finds candidate overlaps and `evidence-reconcile.js` checks selected claims and competing accounts against their sources. `concept-snapshot.js` and `concept-verify.js` compare direct memberships and selected fields against the approved plan, disclose gaps and identify summaries to reread. A matching comparison establishes neither semantic correctness nor authorization. See the [Concept review procedure](../../../pkg/app/cli/init/templates/starters/kb/agents/skills/kb/references/concepts.md).
- Frozen-rubric live behavioral evals run on **Gemini 4 Neon** and **GPT-6.2 Sol** across 4 engagement archetypes, 1 `SOUND` control, 4 adversarial judge traps, 1 interrupted-worker ingest replay, and 1 held-out case, plus a token/latency efficiency benchmark comparing YAML `kb-graph.mjs` maintenance vs raw Markdown authoring.

### US5 - Tested data layer, Opus-gated progressive-disclosure UX views, and Neon interactive HTML comps

- id:: ^SPEC-0144-US5
- summary:: Deliver a tested `views/knowledge/lib/modeling.ts` data layer, self-contained Neon interactive HTML UX comps (`docs/design/kb/native-modeling-comps.html`), and Opus-approved progressive-disclosure live TSX views.
- status:: ready

#### Acceptance Criteria

- `module/views/knowledge/lib/modeling.ts` wraps `modeling-core.mjs` cleanly for browser TypeScript views and is tested against real indexed fixtures.
- `docs/design/kb/native-modeling-comps.html` delivers a self-contained, zero-CDN interactive UX comp studio covering all 5 progressive-disclosure perspectives (Workflow Swimlane Studio, Cross-Surface Invariant Coverage Matrix, Behavior & TLA+ Verification Canvas, Hypothesis Option Arena, Unified Component/MCP/Agent & Logical Data Model ER Explorer) with honest `SPEC-0135 R1` provenance drawer.
- **Claude Opus 5.5 (High)** reviews the UX design before any new live TSX views ship; Opus-approved data-gated progressive-disclosure TSX views (`Invariant coverage` tab in `curation.tsx` + `coverage.tsx`) pass Playwright and keep all existing `ao-kb` specs green.

### US6 - Check a decision in the standalone KB

- id:: ^SPEC-0144-US6
- summary:: Find a decision from Decision check or the topic directory, compare it with the position it replaced and trace the cited passages.
- status:: ready

#### Acceptance Criteria

- Home lists every topic under its area and subarea, with its stored headline. Choosing a topic reads it beside the list, with linked claims grouped by recorded kind. Each area opens in Boards or Atlas from its own heading, and an area menu narrows the list to one. Topics without an area have a band of their own.
- Explore is the first sidebar item under Knowledge Base. It opens on Boards and carries the selected area or topic and product between Boards, Atlas, Strata and Structure. Strata highlights the corresponding top-level band. Existing standalone links still work.
- The adjacent Decision check tab finds a decision by name or topic, lists what needs a look and links to the evidence. The Knowledge page groups the same topics by area, keeps unfiled topics visible and draws them as a map on its own tab. Returning restores the topic that was open.
- Decision check presents the matching decisions, those that hold now apart from those since replaced, and follows explicit replacement links, including longer chains. A comparison link respects the active filters.
- A comparison is one page: both positions side by side, what replaced what, any matching decision log entry and where each comes from. Two citations to one file with different line ranges do not count as a shared passage. `mode=table` shows the plain list.
- Each position opens in Trace, where the reader inspects replacement links and citations. A recorded citation alone does not establish that someone verified it.

---

## Architecture & Schema Contract (`modeling.graphql`)

```graphql-sdl
# Graph-first AI-maintained YAML RECORD ontology for standalone kb (SPEC-0144).
# Works alongside the 4 Markdown spine types (Source, Assertion, Concept, Artifact).

"""Universal polymorphic endpoint implemented by the 4 Markdown spine types, the 6 built-in YAML RECORD types, and Tier 2 project-local RECORD types."""
interface KbEndpoint @display(group: "Knowledge Base", singular: "KB endpoint", plural: "Knowledge graph") {
  kbId: String
}

"""Markdown-only evidence spine interface (Source, Assertion, Concept). Kept TypeRoleNote-only so Query.kbEvidence(...) remains available."""
interface KbEvidence implements KbEndpoint @display(group: "Knowledge Base", singular: "Evidence", plural: "Evidence records", parent: "KbEndpoint") {
  kbId: String
  headline: String
  products: [String!]
}

"""Top-level AI-maintained YAML RECORD interface. Tier 2 project-local RECORD types implement KbGraphRecord & KbEndpoint."""
interface KbGraphRecord implements KbEndpoint @display(group: "Knowledge Base", singular: "Model record", plural: "Graph records", parent: "KbEndpoint") {
  kbId: String
}

"""Open-kind identifiable graph node: workflows, ordered steps, system components, MCP servers, autonomous agents, contracts, entities, behaviors, states, events, options, actors."""
type KbItem implements KbGraphRecord & KbEndpoint
  @node(locator: EMBEDDED)
  @source(
    shape: RECORD
    paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"]
    select: "items[]"
    key: {field: "id"}
    title: ["name", "title", "id"]
    space: "kb"
    logicalKind: "kb_item"
  )
  @display(group: "Knowledge Base", singular: "Model item", plural: "Model items", parent: "KbGraphRecord") {
  kbId: String @field(path: "id")
  kind: String @field(path: "kind")
  subkind: String @field(path: "subkind")
  name: String @field(path: "name")
  summary: String @field(path: "summary")
  surfaceKind: String @field(path: "surfaceKind")
  mode: String @field(path: "mode")
  order: Int @field(path: "order")
  status: String @field(path: "status")
  maturity: String @field(path: "maturity")
  horizon: String @field(path: "horizon")
  owner: String @field(path: "owner")
  actor: String @field(path: "actor")
  protocol: String @field(path: "protocol")
  direction: String @field(path: "direction")
  authScheme: String @field(path: "authScheme")
  autonomy: String @field(path: "autonomy")
  humanGate: String @field(path: "humanGate")
  canonicalKey: String @field(path: "canonicalKey")
  lifecycleStates: [String!] @field(path: "lifecycleStates")
  formalSpecRefs: [String!] @field(path: "formalSpecRefs")
  guidanceRefs: [String!] @field(path: "guidanceRefs")
  codeRefs: [String!] @field(path: "codeRefs")
  tags: [String!] @field(path: "tags")
  sensitivity: String @field(path: "sensitivity")
  products: [String!] @field(path: "products")
  parentIds: [String!] @field(path: "parent")
  parent: [KbItem!] @field(path: "parent") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "parent", direction: OUTBOUND})
  conceptIds: [String!] @field(path: "concept")
  concept: [Concept!] @field(path: "concept") @references(to: ["Concept"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "concept", direction: OUTBOUND})
  handledByIds: [String!] @field(path: "handledBy")
  handledBy: [KbItem!] @field(path: "handledBy") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "handledBy", direction: OUTBOUND})
  dependsOnIds: [String!] @field(path: "dependsOn")
  dependsOn: [KbEndpoint!] @field(path: "dependsOn") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "dependsOn", direction: OUTBOUND})
  enforcesIds: [String!] @field(path: "enforces")
  enforces: [KbRule!] @field(path: "enforces") @references(to: ["KbRule"], mode: STRICT, values: ELEMENTS, edge: {name: "enforces", direction: OUTBOUND})
  governedByIds: [String!] @field(path: "governedBy")
  governedBy: [KbItem!] @field(path: "governedBy") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "governedBy", direction: OUTBOUND})
  automatesIds: [String!] @field(path: "automates")
  automates: [KbItem!] @field(path: "automates") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "automates", direction: OUTBOUND})
  carriesIds: [String!] @field(path: "carries")
  carries: [KbEndpoint!] @field(path: "carries") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "carries", direction: OUTBOUND})
}

"""Generalized cross-layer assertion and reified edge. Annotates any KbEndpoint node or reifies an attributed relationship (subjects --[predicate]--> objects), including claims about other claims."""
type KbClaim implements KbGraphRecord & KbEndpoint
  @node(locator: EMBEDDED)
  @source(
    shape: RECORD
    paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"]
    select: "claims[]"
    key: {field: "id"}
    title: ["headline", "statement", "id"]
    space: "kb"
    logicalKind: "kb_claim"
  )
  @display(group: "Knowledge Base", singular: "Claim", plural: "Claims", parent: "KbGraphRecord") {
  kbId: String @field(path: "id")
  kind: String @field(path: "kind")
  subkind: String @field(path: "subkind")
  headline: String @field(path: "headline")
  statement: String @field(path: "statement")
  predicate: String @field(path: "predicate")
  status: String @field(path: "status")
  confidence: String @field(path: "confidence")
  attestation: String @field(path: "attestation")
  severity: String @field(path: "severity")
  priority: String @field(path: "priority")
  horizon: String @field(path: "horizon")
  optionGroup: String @field(path: "optionGroup")
  decidedOn: String @field(path: "decidedOn")
  deciders: [String!] @field(path: "deciders")
  reopeningCondition: String @field(path: "reopeningCondition")
  observed: String @field(path: "observed")
  expected: String @field(path: "expected")
  codeRefs: [String!] @field(path: "codeRefs")
  sensitivity: String @field(path: "sensitivity")
  products: [String!] @field(path: "products")
  provenanceSource: String @field(path: "provenance.source")
  passageLocator: String @field(path: "provenance.locator")
  provenanceQuoteHash: String @field(path: "provenance.quote_hash")
  provenanceSpeaker: String @field(path: "provenance.speaker")
  provenanceSpeakerRole: String @field(path: "provenance.speaker_role")
  provenanceExtractedBy: String @field(path: "provenance.extracted_by")
  subjectIds: [String!] @field(path: "subjects")
  subjects: [KbEndpoint!] @field(path: "subjects") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "subjects", direction: OUTBOUND})
  objectIds: [String!] @field(path: "objects")
  objects: [KbEndpoint!] @field(path: "objects") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "objects", direction: OUTBOUND})
  evidenceIds: [String!] @field(path: "evidence")
  evidence: [KbEndpoint!] @field(path: "evidence") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "evidence", direction: OUTBOUND})
}

"""Cross-surface invariant, hard requirement, business/review/migration rule, guardrail, UX constraint, or project modeling convention."""
type KbRule implements KbGraphRecord & KbEndpoint
  @node(locator: EMBEDDED)
  @source(
    shape: RECORD
    paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"]
    select: "rules[]"
    key: {field: "id"}
    title: ["title", "id"]
    space: "kb"
    logicalKind: "kb_rule"
  )
  @display(group: "Knowledge Base", singular: "Rule", plural: "Rules", parent: "KbGraphRecord") {
  kbId: String @field(path: "id")
  ruleKind: String @field(path: "ruleKind")
  rulebook: String @field(path: "rulebook")
  category: String @field(path: "category")
  severity: String @field(path: "severity")
  condition: String @field(path: "condition")
  action: String @field(path: "action")
  exception: String @field(path: "exception")
  confirmationStatus: String @field(path: "confirmationStatus")
  appliesToSurfaceKinds: [String!] @field(path: "appliesToSurfaceKinds")
  sourceField: String @field(path: "sourceField")
  targetField: String @field(path: "targetField")
  codeRefs: [String!] @field(path: "codeRefs")
  sensitivity: String @field(path: "sensitivity")
  products: [String!] @field(path: "products")
  appliesToIds: [String!] @field(path: "appliesTo")
  appliesTo: [KbEndpoint!] @field(path: "appliesTo") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "appliesTo", direction: OUTBOUND})
  sourceSystemIds: [String!] @field(path: "sourceSystems")
  sourceSystems: [KbItem!] @field(path: "sourceSystems") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "sourceSystems", direction: OUTBOUND})
  targetSystemIds: [String!] @field(path: "targetSystems")
  targetSystems: [KbItem!] @field(path: "targetSystems") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "targetSystems", direction: OUTBOUND})
}

"""Logical Data Model attribute owned by a Concept or entity KbItem, with explicit typed foreign-key links and physical source column mappings."""
type KbAttribute implements KbGraphRecord & KbEndpoint
  @node(locator: EMBEDDED)
  @source(
    shape: RECORD
    paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"]
    select: "attributes[]"
    key: {field: "id"}
    title: ["name", "id"]
    space: "kb"
    logicalKind: "kb_attribute"
  )
  @display(group: "Knowledge Base", singular: "Data attribute", plural: "Data attributes", parent: "KbGraphRecord") {
  kbId: String @field(path: "id")
  name: String @field(path: "name")
  summary: String @field(path: "summary")
  dataType: String @field(path: "dataType")
  cardinality: String @field(path: "cardinality")
  keyRole: String @field(path: "keyRole")
  nullable: Boolean @field(path: "nullable")
  sensitivity: String @field(path: "sensitivity")
  sourceSystems: [String!] @field(path: "sourceSystems")
  sourceColumns: [String!] @field(path: "sourceColumns")
  products: [String!] @field(path: "products")
  ownerIds: [String!] @field(path: "owner")
  owner: [KbEndpoint!] @field(path: "owner") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "owner", direction: OUTBOUND})
  referencesEntityIds: [String!] @field(path: "referencesEntity")
  referencesEntity: [KbEndpoint!] @field(path: "referencesEntity") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "referencesEntity", direction: OUTBOUND})
}

"""Behavioral transition, event-storm policy, or formal protocol causal link tying states, events, components, and enforced rules."""
type KbTransition implements KbGraphRecord & KbEndpoint
  @node(locator: EMBEDDED)
  @source(
    shape: RECORD
    paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"]
    select: "transitions[]"
    key: {field: "id"}
    title: ["name", "id"]
    space: "kb"
    logicalKind: "kb_transition"
  )
  @display(group: "Knowledge Base", singular: "Transition", plural: "Transitions", parent: "KbGraphRecord") {
  kbId: String @field(path: "id")
  transitionKind: String @field(path: "transitionKind")
  name: String @field(path: "name")
  guard: String @field(path: "guard")
  effect: String @field(path: "effect")
  sensitivity: String @field(path: "sensitivity")
  products: [String!] @field(path: "products")
  behaviorIds: [String!] @field(path: "behavior")
  behavior: [KbItem!] @field(path: "behavior") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "behavior", direction: OUTBOUND})
  fromStateIds: [String!] @field(path: "fromState")
  fromState: [KbEndpoint!] @field(path: "fromState") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "fromState", direction: OUTBOUND})
  eventIds: [String!] @field(path: "event")
  event: [KbEndpoint!] @field(path: "event") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "event", direction: OUTBOUND})
  toStateIds: [String!] @field(path: "toState")
  toState: [KbEndpoint!] @field(path: "toState") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "toState", direction: OUTBOUND})
  emittedByIds: [String!] @field(path: "emittedBy")
  emittedBy: [KbEndpoint!] @field(path: "emittedBy") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "emittedBy", direction: OUTBOUND})
  handledByIds: [String!] @field(path: "handledBy")
  handledBy: [KbEndpoint!] @field(path: "handledBy") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "handledBy", direction: OUTBOUND})
  enforcesIds: [String!] @field(path: "enforces")
  enforces: [KbRule!] @field(path: "enforces") @references(to: ["KbRule"], mode: STRICT, values: ELEMENTS, edge: {name: "enforces", direction: OUTBOUND})
}

"""First-class verification record: AI/MCP evals, falsifier probes, data reconciliations, unit/integration/property tests, and TLA+ formal proofs."""
type KbCheck implements KbGraphRecord & KbEndpoint
  @node(locator: EMBEDDED)
  @source(
    shape: RECORD
    paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"]
    select: "checks[]"
    key: {field: "id"}
    title: ["title", "id"]
    space: "kb"
    logicalKind: "kb_check"
  )
  @display(group: "Knowledge Base", singular: "Verification check", plural: "Verification checks", parent: "KbGraphRecord") {
  kbId: String @field(path: "id")
  checkKind: String @field(path: "checkKind")
  method: String @field(path: "method")
  graderKind: String @field(path: "graderKind")
  metric: String @field(path: "metric")
  targetBar: String @field(path: "targetBar")
  observed: String @field(path: "observed")
  score: String @field(path: "score")
  evalStatus: String @field(path: "evalStatus")
  latestRun: String @field(path: "latestRun")
  verifiedCommit: String @field(path: "verifiedCommit")
  formalSpecRef: String @field(path: "formalSpecRef")
  codeRefs: [String!] @field(path: "codeRefs")
  sensitivity: String @field(path: "sensitivity")
  products: [String!] @field(path: "products")
  subjectIds: [String!] @field(path: "subjects")
  subjects: [KbEndpoint!] @field(path: "subjects") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "subjects", direction: OUTBOUND})
  verifiesIds: [String!] @field(path: "verifies")
  verifies: [KbEndpoint!] @field(path: "verifies") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "verifies", direction: OUTBOUND})
  evidenceIds: [String!] @field(path: "evidence")
  evidence: [KbEndpoint!] @field(path: "evidence") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT, values: ELEMENTS, edge: {name: "evidence", direction: OUTBOUND})
}
```

### Canonical `KbClaim` Predicate Vocabulary

Enforced by `kb-graph.mjs` (plus project-local extensions declared via `KbRule(ruleKind: "modeling_convention")`):
- **Epistemic / Argumentation:** `supports`, `challenges`, `contradicts`, `supersedes`, `refines`, `falsifies`, `annotates`
- **Decision / Tension / Options:** `blocks`, `resolves`, `chooses`, `rejects`, `competes_with`
- **Architecture / Data / Behavior / Verification:** `enforces`, `violates`, `depends_on`, `maps_to`, `owns`, `triggers`, `implements`, `verifies`

### Batch Execution Plan

1. **Batch 1 — Go Engine Upgrades + Hybrid Graph Schema + Zero-Ceremony Setup & Locators:**
   - Go Engine (strictly general): `pkg/ontology/noderead/graph.go` (`localGraph` for `RECORD`s), `pkg/store/note_text_search.go` (`SearchRecordNodeIDsByText`), `pkg/ontology/query/{schema.go,roots_embedded.go,selectors.go}` (`text:` + `semantic:` on `RECORD` GraphQL roots and homogeneous `RECORD` interfaces), and automatic `RECORD` path discovery + tests.
   - Standalone `kb` Starter Schema (`starters/kb/module/ontology/`): `modeling.graphql` (6 YAML `RECORD` types + 3 interfaces with `kbId` and `space: "kb"`), spine interface updates (`assertions.graphql`, `sources-concepts.graphql`, `artifacts-conflicts.graphql`, `documents.graphql`), `kb_modeling_test.go`, `kb_automatic_record_discovery_test.go`, and untouched `starters/ao-kb/`.
   - Setup, Migration & Locators: zero-ceremony `readiness.mjs`/`check.mjs`/`index.yaml`, `migrate-from-ao-kb.mjs` + `actions/migrate-from-ao-kb.yaml`, `locators-core.mjs`, `locators.ts`, `passage.ts`, `read-evidence.mjs`, and Node test suites.
2. **Batch 2 — Deterministic Core, `kb-graph.mjs` Maintenance CLI, Quote Verifier, Recipes, Code-Mode Reads & `kb` Skill:**
   - `modeling-core.mjs`, `kb-graph.mjs` + `actions/kb-graph.yaml`, `verify-quotes.mjs` + `actions/verify-quotes.yaml`, `recipes/kb-modeling.yaml` (6 recipes) + `recipes/kb.yaml` (5 recipes), 5 read scripts (`inquire`, `thin-ice`, `workflow-audit`, `behavior-audit`, `invariant-coverage` accepting `kbProducts`/`products`), `kb/SKILL.md` + 11 references (including `steer.md` and `migrate.md`), concise `AGENTS.md` (with explicit rule ignoring `ao-kb` skills), `template.yaml`, `repo/docs/reference/guides/kb.md`, and Go/Node tests.
3. **Batch 3 — Data Layer, Neon Interactive HTML UX Comps & Opus UX Council:**
   - `views/knowledge/lib/modeling.ts` + tests; `docs/design/kb/native-modeling-comps.html`; Claude Opus 5.5 (High) UX Council; Opus-approved data-gated `Invariant coverage` tab in `curation.tsx` + `coverage.tsx` + Playwright verification.
4. **Batch 4 — Live Behavioral Skill Evals (Neon + Sol) & Efficiency Benchmarks:**
   - Freeze expected verdicts & acceptable citation sets; run isolated evals on Gemini 4 Neon and GPT-6.2 Sol across 4 archetypes, 1 `SOUND` control, 4 adversarial traps, 1 interrupted-worker ingest replay, and 1 held-out case; benchmark token/error/latency efficiency of `kb-graph.mjs` YAML graph authoring vs raw Markdown inline authoring.
5. **Batch 5 — Clean Separation of `kb` from `ao-kb`, Hardening & PR Verification:**
   - Restore `starters/ao-kb/` untouched as the legacy toolkit companion, complete standalone `kb` starter extraction (`kbId`, `space: "kb"`, `kb` skill, `migrate-from-ao-kb.mjs`, `docs/design/kb/native-modeling-comps.html`), verify Go + Node + web + Playwright checks, Greptile review, and CI green.
