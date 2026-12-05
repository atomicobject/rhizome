---
type: TechnicalSpec
id: SPEC-0144
aliases:
  - SPEC-0144
  - ao-kb-native-modeling-and-inquiry
summary: "Evolves the ao-kb starter in place into a graph-first, AI-maintained hybrid knowledge engine: preserves the 4-type Markdown spine (Source, Assertion, Concept, Artifact) for human-read prose and toolkit vault compatibility, introduces 6 orthogonal YAML RECORD types anchored by generalized cross-layer KbClaim (node annotation + reified relationship edges across Markdown and YAML via polymorphic @references), adds two targeted general Rhizome Go engine upgrades (localGraph RECORD edges + text:/semantic: selectors on RECORD GraphQL roots), ships a deterministic kb-graph.mjs maintenance & audit CLI + quote verifier + 6 recipes + 5 code-mode inquiry/audit scripts, an outcome-driven multi-agent ao-kb router skill with parallel transcript disentanglement and progressive-disclosure UX guidance, and Opus-gated Knowledge Base view enrichment plus Neon interactive HTML comps."
spec-status: active
last-updated: 2026-12-04
---

# AO KB Graph-First Native Modeling, Cross-Layer Assertions, and Multi-Agent Inquiry

## Summary

The current `ao-kb` starter ([[format-neutral-embedded-nodes-and-ao-kb-adoption|SPEC-0133]], [[ao-kb-knowledge-site|SPEC-0135]]) treats Rhizome as a read-only companion beside `atomic-ai-prompt-toolkit/plugins/ao-kb` and `kb-site`'s 73-kind YAML `_model/`. Real engagements (CSS Phase 2, SalesBridge) and upcoming engagement shapes (data migrations, MCP servers with agent guidance, formal state-chart / TLA+ verified core protocols) exposed five structural limits:

1. **Rigid screen-centric taxonomy vs flexible cross-layer graph:** Workflows, cross-surface hard requirements & invariants, logical data models & N-way schema collisions, MCP tool surfaces (distinct from autonomous agents), data-migration sources/targets/specimens, formal state-chart / TLA+ behavioral models, and competing hypotheses do not fit `standard-metamodel@1`'s screen-oriented tables—yet multiplying dozens of narrow Markdown note types creates brittle boilerplate and traps `Assertion` in Layer 2.
2. **Human-authored Markdown friction for AI-maintained graph data:** Internal modeling graphs, cross-layer relationships, and verification records are maintained by AI agents while humans primarily read rendered Rhizome views, briefs, and primary sources. Forcing AI agents to maintain high-density relational graphs in Markdown inline `key:: value` syntax forfeits Rhizome's native structured `RECORD` capabilities (`@references(mode: STRICT)`, keyed cross-file resolution, atomic schema-validated scripts).
3. **Checklist-for-weak-models skill design:** `ao-kb-rhizome/SKILL.md` enforces a read-only ceremony instead of giving frontier models clear epistemic invariants, atomic graph maintenance tools, composable GraphQL/code-mode primitives, parallel specialist transcript disentanglement, and multi-agent refinement loops.
4. **No standalone native onboarding:** Vaults without `.kb/config/vault.md` or `_model/*.yaml` cannot initialize cleanly without `uv` and pinned `kb-site` packages.
5. **No cross-surface verification loop or progressive-disclosure UX path:** Teams lack deterministic + Agent-as-Judge checks verifying whether invariants and formal state machines constrain every surface (UI, API, MCP server, autonomous agent, migration pipeline), and lack progressive-disclosure UX patterns that surface richer views and bespoke Rhizome experiences only as domain data demands them.

Following a 3-round Technical Plan Council and a dedicated Graph-First + AI-Maintained YAML Architecture Council (empirically verified against a live compiled `rzm` binary and disposable vaults), this spec evolves `pkg/app/cli/init/templates/starters/ao-kb/` **in place** with two surgical, strictly-general Go engine upgrades:

- **Two-Tier Hybrid Storage (Zero Toolkit Regression + Maximum AI Efficiency):**
  - **Markdown Spine (Untouched, Human-Read & Toolkit-Compatible):** `sources/**/*.md` (+ `sources/_raw/*`), `assertions/**/*.md` (legacy toolkit compat), `concepts/**/*.md` (human glossary & domain prose), `artifacts/**/*.md` (stakeholder briefs, walkthroughs, saved inquiry reports), `.kb/curation/_conflicts.md`, and optional legacy `_model/*.yaml` bindings.
  - **AI-Maintained Structured YAML Graph (`model/**/*.yaml` and `products/*/model/**/*.yaml`):** **6 orthogonal YAML `RECORD` types** (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`)—down from 26 Markdown/Section types in earlier drafts—using native Rhizome `@source(shape: RECORD, space: "ao-kb", key: {field: "id"})` and polymorphic `@references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT)` that resolve and hydrate across **both** YAML `RECORD`s and Markdown spine notes in one hop.
- **Generalized Cross-Layer `KbClaim` (Universal Annotation & Reified Edges):**
  - `KbClaim` annotates ANY `KbEndpoint` node (`subjects`) AND optionally reifies an attributed, uncertain, or contested relationship (`subjects --[predicate]--> objects`) with full provenance (`source`, `passageLocator`, `quote_hash`, `speaker`, `speaker_role`), confidence, and status.
  - Because `KbClaim` itself implements `KbEndpoint`, a second `KbClaim` can support, challenge, qualify, contradict, or supersede a first relationship claim. This absorbs hypotheses/options, tensions, decisions, specimens, falsifiers, and arbitrary cross-layer relationships without type proliferation.
- **Dedicated Types Strictly Where Structure Pays Rent:**
  - `KbItem` (universal open-kind graph node for workflows, ordered steps, system components, MCP servers, autonomous agents, contracts, entities, behaviors, states, events, options)
  - `KbClaim` (generalized cross-layer assertion & reified edge)
  - `KbRule` (cross-surface invariants, hard requirements, business/review/mapping rules, guardrails, UX constraints)
  - `KbAttribute` (logical data model attribute owned by a `Concept` or entity `KbItem`, with explicit `referencesEntity` FK target and `sourceColumns`)
  - `KbTransition` (unified event-storm / statechart / TLA+ causal transition & policy)
  - `KbCheck` (first-class evals, falsifiers, reconciliations, unit/integration/property tests, and TLA+ formal proofs with `codeRefs` and `verifiedCommit`—also laying clean groundwork for future `agentic-engineering`-on-KB traceability)
- **Two Surgical, Strictly-General Rhizome Go Engine Upgrades:**
  1. **`localGraph` preserving `RECORD` endpoints and `@references` edges** (`pkg/ontology/noderead/graph.go`): fixes endpoint-scoped graph assembly so `localGraph` on a structured `RECORD` returns its authored `@references` edges instead of zero edges.
  2. **`text:` and `semantic:` selectors on `TypeRoleEmbeddedNode` (`RECORD`) GraphQL roots** (`pkg/store/note_text_search.go`, `pkg/ontology/query/schema.go`, `roots_embedded.go`, `selectors.go`): exposes the already-indexed FTS5 (`ontology_record`) and semantic vector (`ontology_node`) tables directly on every structured `RECORD` GraphQL root across all of Rhizome.
- **2-Tier Project Self-Extension (10-line Tier 2 SDL):**
  - **Tier 1 (Zero-SDL):** Open `KbItem.kind`/`subkind`, open `KbClaim.subkind`/`predicate`, `KbRule(ruleKind: "modeling_convention")`, plus arbitrary extra YAML fields automatically searchable via `recordOwnText`.
  - **Tier 2 (10-line `.rhizome/ontology/project.graphql`):** Any project-local YAML `RECORD` type implementing `KbGraphRecord & KbEndpoint` needs only `aoId: String @field(path: "id")` from the interface and immediately plugs into `KbClaim.subjects`/`objects`/`evidence`, `KbCheck.subjects`/`verifies`, `KbRule.appliesTo`, `neighborhood`, `localGraph`, `text:`/`semantic:`, and `rzm validate`.
- **Deterministic AI Maintenance CLI (`kb-graph.mjs`), Quote Verifier (`verify-quotes.mjs`), Recipes & Code-Mode Reads:**
  - Atomic validated writes (`apply`, `link`, `cite`, `supersede`, `audit`) with idempotent upserts by `id`, canonical predicate enforcement, automatic `quote_hash` computation, product-scope isolation checks, and bounded `JudgePacket` generation.
- **Outcome-Driven Multi-Agent `ao-kb` Router Skill + Progressive-Disclosure UX:**
  - Compact router + 10 focused references (`inquire`, `ingest`, `model`, `hypothesize`, `extend` [including bridging to Rhizome's `experiences` custom-view authoring for bespoke progressive-disclosure UX], `challenge`, `curate`, `brief`, `orchestration`, `toolkit-compat`), proven via frozen-rubric live behavioral evals on **Gemini 4 Neon** and **GPT-6.2 Sol** plus token/latency benchmarks.
  - Live TSX view edits gated by **Claude Opus 5.5 (High)** UX Council, accompanied by Neon interactive HTML UX comps and a multi-page interactive HTML Executive Review Report with screenshots.

## Goals

- Preserve 100% read/open/switch compatibility with existing `atomic-ai-prompt-toolkit` vaults (schemaVersion 4–8, single, multi-flat, multi-product, optional `_model/*.yaml` adapter) and all existing Go, Node, and Playwright `e2e-ao-kb` tests.
- Ship two surgical, strictly-general Go engine upgrades (`localGraph` for `RECORD`s; `text:` + `semantic:` on `RECORD` GraphQL roots) with dedicated Go tests and zero `ao-kb`-specific logic in Go.
- Support explicit standalone Rhizome-native KB setup (`rzm ao-kb refresh-bindings --native true`) with zero `.kb/config/vault.md`, `_model/*.yaml`, `uv`, or `kb-site` requirements, while automatically appending `model/**/*.yaml` to `notes.includes` via `rzm config add-note-includes`.
- Deliver the 6-type graph-first YAML `RECORD` ontology with generalized cross-layer `KbClaim`, dedicated `KbItem`/`KbRule`/`KbAttribute`/`KbTransition`/`KbCheck`, clean 3-layer `DisplayTree`, 10-line Tier 2 project self-extension, and zero collisions across all 6 Rhizome starters (`core`, `action-items`, `compounding`, `complex-domain`, `agentic-engineering`, `ao-kb`).
- Expand citable raw evidence extensions to structured text formats (`.md`, `.txt`, `.csv`, `.tsv`, `.json`, `.jsonl`, `.sql`, `.yaml`, `.yml`, `.xml`, `.tla`, `.cfg`) and selected-product `products/<slug>/sources/_raw/` with exact AO `locators.ts` + SHA-256 `quote_hash` parity.
- Ship `kb-graph.mjs`, `verify-quotes.mjs`, `modeling-core.mjs`, 6 modeling recipes (`ao-kb-modeling.yaml`), 5 code-mode inquiry/audit scripts, and the outcome-driven `ao-kb` router skill + 10 references, verified via live Neon + Sol behavioral evals and performance/efficiency benchmarks.
- Obey `SPEC-0135 R1` everywhere: distinguish authored truth, deterministic computed checks, and Agent-as-Judge findings; surface missing/truncated reads explicitly; never silently mutate authored truth.

## Non-Goals

- Building a one-way `_model/*.yaml` → `model/**/*.yaml` converter in this effort.
- Porting `kb-site`'s 73-kind YAML metamodel, prototype kit, or static-site publisher.
- Rewriting the `agentic-engineering` starter to depend on `ao-kb` in this effort (we design `codeRefs`/`KbCheck` cleanly for that future horizon and capture it as a follow-up).
- Shipping unreviewed live TSX UX views without **Claude Opus 5.5 (High)** UX approval.

## Requirements

- **Strictly-general Go engine upgrades:** `localGraph` MUST preserve `RECORD` endpoints and hydrate referenced targets in bounded SQLite batches; `text:` (BM25 over `ontology_record` FTS5) and `semantic:` (vector survey over `ontology_node`) MUST be exposed on `RECORD` roots and homogeneous `RECORD` interfaces without leaking `ao-kb`-specific logic into Go or exposing `text:`/`semantic:` on Markdown `SECTION` roots.
- **Hybrid ontology & toolkit compatibility:** Existing `Source`, `Assertion`, `Concept`, and `Artifact` Markdown spine contracts MUST remain untouched and 100% backward-compatible with `atomic-ai-prompt-toolkit` vaults while adding the 6 YAML `RECORD` types (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`), 3 interfaces (`KbEndpoint`, `KbEvidence`, `KbGraphRecord`), 10-line Tier 2 project-local `RECORD` extension path, and zero collisions across all 6 Rhizome starters.
- **Native setup & product isolation:** `rzm ao-kb refresh-bindings --native true` MUST initialize standalone vaults without `.kb/config/vault.md` or `uv`, automatically register `model/**/*.yaml` (and `products/<slug>/model/**/*.yaml` in product mode) in `notes.includes`, expand citable raw evidence extensions with exact AO SHA-256 `quote_hash` parity, and enforce selected-product isolation across reads and writes.
- **Deterministic AI maintenance & standalone fallback:** `kb-graph.mjs` MUST enforce per-file atomic locking across revision check and rename, reject unsupported YAML constructs before rewriting, validate STRICT targets (`$fileStem` before `aoId`), support zero-Rhizome `query`/`traverse`/`audit`, and emit bounded `JudgePacket` payloads alongside `verify-quotes.mjs`, 6 modeling recipes, 5 code-mode reads, and the outcome-driven `ao-kb` skill.
- **Epistemic honesty & UX governance:** Every view, read script, and report MUST preserve `SPEC-0135 R1` (authored truth vs deterministic computed checks vs Agent-as-Judge findings; explicit missing/truncated read reporting), ship live TSX UI additions only after **Claude Opus 5.5 (High)** approval, and document proof in a multi-page HTML Executive Review Report.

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

### US2 - Minimalist 6-type graph-first YAML `RECORD` ontology + untouched Markdown spine + 2-tier self-extension

- id:: ^SPEC-0144-US2
- summary:: Keep the 4 toolkit Markdown spine types untouched while adding 6 orthogonal YAML `RECORD` types anchored by generalized cross-layer `KbClaim`, 3-layer `DisplayTree`, and 10-line Tier 2 project self-extension.
- status:: ready

#### Acceptance Criteria

- Markdown spine types `Source`, `Assertion`, `Concept` implement `KbEvidence & KbEndpoint`; `Artifact` implements `KbEndpoint`; zero existing spine fields change and no interface carries `@display(role: TITLE)` (preserving `Concept.name` H1 in `areas.spec.ts:99`).
- `KbEndpoint` (`plural: "Knowledge graph"`), `KbEvidence implements KbEndpoint` (`plural: "Evidence records", parent: "KbEndpoint"`), and `KbGraphRecord implements KbEndpoint` (`plural: "Graph records", parent: "KbEndpoint"`) yield a clean 3-layer `DisplayTree` under `"Knowledge Base"` with zero empty interface folders (`"Evidence records" < "Graph records" < "Knowledge graph"`), while keeping `Query.kbEvidence(...)` intact (`TypeRoleNote`-only implementors).
- `module/ontology/modeling.graphql` defines the 6 YAML `RECORD` types (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`) with `@node(locator: EMBEDDED)` + `@source(shape: RECORD, paths: ["model/**/*.yaml", "products/*/model/**/*.yaml"], select: "<collection>[]", key: {field: "id"}, space: "ao-kb")` + `@display(group: "Knowledge Base", parent: "KbGraphRecord")`.
- All `@references` fields target `KbEndpoint` (or narrowed concrete types) with `targetKey: ["$fileStem", "aoId"]`, `mode: STRICT`, `values: ELEMENTS`, paired with mirrored raw scalar `*Ids` fields sharing the same YAML `path:` for fast SQL-pushed `filters:`.
- `KbClaim` uses `passageLocator: String @field(path: "provenance.locator")` (never colliding with built-in `Node.locator: NodeLocator!`), implements `KbEndpoint` so claims can annotate or dispute other claims, and supports cross-layer polymorphic resolution across YAML `RECORD`s and Markdown spine notes in one field.
- Combined 6-starter compilation (`core`, `action-items`, `compounding`, `complex-domain`, `agentic-engineering`, `ao-kb` + generated `expected-model.graphql`), 4-archetype populated fixture (CSS Phase 2, SalesBridge, Data Migration, MCP + TLA+), `localGraph` + `text:` + `semantic:` queries on YAML `RECORD`s, `KbAttribute` explicit `referencesEntity` FK vs ambient prose separation, and 10-line Tier 2 `.rhizome/ontology/project.graphql` `MigrationTable` integration all pass in Go tests.

### US3 - Explicit native setup mode, YAML discovery includes, multi-product isolation, and expanded locators

- id:: ^SPEC-0144-US3
- summary:: Initialize standalone Rhizome-native KBs via `rzm ao-kb refresh-bindings --native true` without `.kb/config/vault.md` or `uv`, automatically configure `model/**/*.yaml` note includes, enforce multi-product isolation, and support expanded raw-evidence extensions + AO SHA-256 `quote_hash`.
- status:: ready

#### Acceptance Criteria

- `actions/refresh-bindings.yaml` exposes `native: { kind: bool }` (invoked publicly as `rzm ao-kb refresh-bindings --native true`, while `cli.mjs` also accepts bare `--native`); `cli.mjs` enforces mutual exclusivity with `product`/`single`/`toolkit`, preserves `previous?.mode === "native"` on bare refresh `{}`, clears `mode: "native"` on `--single`/`--product`, withdraws stale `ao-model.generated.graphql` when switching to native, and persists `{ formatVersion: 1, mode: "native", accountRoot: ".", product: null }` in `selection.json`.
- `bindings/knowledge.mjs`, `bindings/publish.mjs`, `bindings/verify-index.mjs`, `scripts/check.mjs`, `scripts/readiness.mjs`, `scripts/lib/bindings-check.mjs`, `lifecycle.yml`, `reads/orient.js`, `reads/inventory.js`, `reads/lib/scope.mjs`, and `views/knowledge/lib/model.ts` + `trace.tsx` all handle native mode cleanly without requiring `.kb/config/vault.md` or `uv`, while preserving exact 15 check rows and `AO KB root: error` / `next: "blocked"` on unconfigured dirs without `.kb/config/vault.md`.
- `ensureIncludes` / `missingIncludes` append `model/**/*.yaml` (and `products/<slug>/model/**/*.yaml` in product mode) when YAML model files exist or in native mode, without clobbering `**/*.md`.
- `verifyKnowledgeIndex` exports `KNOWLEDGE_ROOTS` covering all 8 Markdown knowledge roots + all 6 YAML `RECORD` roots (14 roots total); `siteInventory` walks `model/**/*.yaml` (and `products/<slug>/model/**/*.yaml`) so YAML edits expire index receipts cleanly.
- `module/scripts/lib/locators-core.mjs` (browser-safe plain `.mjs`) extracts locator parsing & `normalizePassageText` with expanded text extensions (`.md`, `.txt`, `.csv`, `.tsv`, `.json`, `.jsonl`, `.sql`, `.yaml`, `.yml`, `.xml`, `.tla`, `.cfg`) and `products/<slug>/sources/_raw/`; `views/knowledge/lib/locators.ts` and `passage.ts` re-use it; `scripts/read-evidence.mjs` enforces server-side selected-product scope and symlink refusal.

### US4 - Deterministic AI maintenance CLI (`kb-graph.mjs`), quote verifier, recipes, code-mode reads, and outcome-driven `ao-kb` skill

- id:: ^SPEC-0144-US4
- summary:: Give AI agents atomic schema-checked YAML graph maintenance tools, deterministic cross-layer audits, 6 GraphQL recipes, 5 code-mode scripts, and an outcome-driven multi-agent router skill proven via live Neon + Sol evals and efficiency benchmarks.
- status:: ready

#### Acceptance Criteria

- `module/scripts/lib/modeling-core.mjs` (browser-safe plain `.mjs`) implements pure deterministic builders & auditors: workflow swimlanes & handoffs, behavior/event-storm/statechart graph + orphan/stale-proof detection, unified system/component/MCP/agent map, cross-surface invariant coverage matrix, hypothesis option arena, logical data model ER builder (keeping typed `referencesEntity` FKs separate from prose mentions), `inSelectedProductScope`, and Thin-Ice + bounded `JudgePacket` builder.
- `module/scripts/kb-graph.mjs` + `module/actions/kb-graph.yaml` provide atomic idempotent `apply`, `link`, `cite`, `supersede`, and `audit` subcommands with canonical predicate validation, kind-profile validation, cross-product reference refusal, automatic `quote_hash` calculation, and optimistic-concurrency `--expected-hash` guard.
- `module/scripts/verify-quotes.mjs` + `module/actions/verify-quotes.yaml` verify & compute AO SHA-256 `quote_hash` across both Markdown `Assertion`s and YAML `KbClaim`s with `realpathSync` containment and golden parity against `testdata/ao-kb/booking`.
- `module/recipes/ao-kb-modeling.yaml` ships 6 compiling GraphQL recipes (`ao-kb-workflow-trace`, `ao-kb-hypothesis-lineage`, `ao-kb-component-checks`, `ao-kb-behavior-trace`, `ao-kb-invariant-coverage`, `ao-kb-thin-ice`) while leaving `recipes/ao-kb.yaml` untouched at 5 recipes (`ao_kb_parity_test.go:64`).
- `module/scripts/reads/{inquire,thin-ice,workflow-audit,behavior-audit,invariant-coverage}.js` query the 6 YAML `RECORD` roots + 4 Markdown spine roots + discovered Tier 2 `KbGraphRecord` types, using `text:`/`semantic:` on both Markdown and YAML roots with honest `recallMode` and `truncated` reporting.
- `agents/skills/ao-kb/SKILL.md` + 10 references (`inquire`, `ingest`, `model`, `hypothesize`, `extend` [including bridging to Rhizome's `experiences` custom-view guidance], `challenge`, `curate`, `brief`, `orchestration`, `toolkit-compat`), narrowed `ao-kb-rhizome/SKILL.md`, updated `ao-kb-setup/SKILL.md`, concise `AGENTS.md` (≤8 lines), `template.yaml`, and `repo/docs/reference/guides/ao-kb.md` all validate cleanly in dual-mode `ao_kb_skill_test.go` (validating every ```` ```graphql ```` block via `ontologyquery.Prepare` and every ```` ```graphql-sdl ```` block via `schema.LoadSchema` + `BuildExecutableSchema`).
- Frozen-rubric live behavioral evals run on **Gemini 4 Neon** and **GPT-6.2 Sol** across 4 engagement archetypes, 1 `SOUND` control, 4 adversarial judge traps, 1 interrupted-worker ingest replay, and 1 held-out case, plus a token/latency efficiency benchmark comparing YAML `kb-graph.mjs` maintenance vs raw Markdown authoring.

### US5 - Tested data layer, Opus-gated progressive-disclosure UX views, Neon interactive HTML comps, and multi-page HTML Review Report

- id:: ^SPEC-0144-US5
- summary:: Deliver a tested `views/knowledge/lib/modeling.ts` data layer, self-contained Neon interactive HTML UX comps, Opus-approved progressive-disclosure live TSX views (or explicit quota-triggered deferral), and a rich multi-page interactive HTML Executive Review Report with screenshots for final PR review.
- status:: ready

#### Acceptance Criteria

- `module/views/knowledge/lib/modeling.ts` wraps `modeling-core.mjs` cleanly for browser TypeScript views and is tested against real indexed fixtures.
- `docs/design/ao-kb/native-modeling-comps.html` delivers a self-contained, zero-CDN interactive UX comp studio covering all 5 progressive-disclosure perspectives (Workflow Swimlane Studio, Cross-Surface Invariant Coverage Matrix, Behavior & TLA+ Verification Canvas, Hypothesis Option Arena, Unified Component/MCP/Agent & Logical Data Model ER Explorer) with honest `SPEC-0135 R1` provenance drawer.
- **Claude Opus 5.5 (High)** reviews the UX design before any new live TSX views ship; if Opus approves, implement data-gated progressive-disclosure TSX views (preserving 100% of existing `e2e-ao-kb` assertions including `legacy` and `legacy-webkit`) and verify with Playwright + live screenshots; if Opus hits Anthropic usage limits, defer live TSX view wiring cleanly in the Effort note while keeping all existing `e2e-ao-kb` specs green.
- Generate a rich, multi-page interactive HTML Executive Review Report under `docs/design/ao-kb/report/` (`index.html` + dedicated visual pages for Architecture & Layering, Schema Graph & Engine Upgrades, Council Synthesis & Tradeoffs, Live Eval & Efficiency Scorecards, and UX Walkthrough with real screenshots) so the reviewer can inspect everything comprehensively before merging.

---

## Architecture & Schema Contract (`modeling.graphql`)

```graphql-sdl
# Graph-first AI-maintained YAML RECORD ontology for AO KB (SPEC-0144 v5).
# Works alongside the 4 untouched Markdown spine types (Source, Assertion, Concept, Artifact).

"""Universal polymorphic endpoint implemented by the 4 Markdown spine types, the 6 built-in YAML RECORD types, and Tier 2 project-local RECORD types."""
interface KbEndpoint @display(group: "Knowledge Base", singular: "KB endpoint", plural: "Knowledge graph") {
  aoId: String
}

"""Markdown-only evidence spine interface (Source, Assertion, Concept). Kept TypeRoleNote-only so Query.kbEvidence(...) remains available."""
interface KbEvidence implements KbEndpoint @display(group: "Knowledge Base", singular: "Evidence", plural: "Evidence records", parent: "KbEndpoint") {
  aoId: String
  headline: String
  products: [String!]
}

"""Top-level AI-maintained YAML RECORD interface. Tier 2 project-local RECORD types implement KbGraphRecord & KbEndpoint."""
interface KbGraphRecord implements KbEndpoint @display(group: "Knowledge Base", singular: "Model record", plural: "Graph records", parent: "KbEndpoint") {
  aoId: String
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
    space: "ao-kb"
    logicalKind: "kb_item"
  )
  @display(group: "Knowledge Base", singular: "Model item", plural: "Model items", parent: "KbGraphRecord") {
  aoId: String @field(path: "id")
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
  concept: [Concept!] @field(path: "concept") @references(to: ["Concept"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "concept", direction: OUTBOUND})
  handledByIds: [String!] @field(path: "handledBy")
  handledBy: [KbItem!] @field(path: "handledBy") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "handledBy", direction: OUTBOUND})
  dependsOnIds: [String!] @field(path: "dependsOn")
  dependsOn: [KbEndpoint!] @field(path: "dependsOn") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "dependsOn", direction: OUTBOUND})
  enforcesIds: [String!] @field(path: "enforces")
  enforces: [KbRule!] @field(path: "enforces") @references(to: ["KbRule"], mode: STRICT, values: ELEMENTS, edge: {name: "enforces", direction: OUTBOUND})
  governedByIds: [String!] @field(path: "governedBy")
  governedBy: [KbItem!] @field(path: "governedBy") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "governedBy", direction: OUTBOUND})
  automatesIds: [String!] @field(path: "automates")
  automates: [KbItem!] @field(path: "automates") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "automates", direction: OUTBOUND})
  carriesIds: [String!] @field(path: "carries")
  carries: [KbEndpoint!] @field(path: "carries") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "carries", direction: OUTBOUND})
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
    space: "ao-kb"
    logicalKind: "kb_claim"
  )
  @display(group: "Knowledge Base", singular: "Claim", plural: "Claims", parent: "KbGraphRecord") {
  aoId: String @field(path: "id")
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
  subjects: [KbEndpoint!] @field(path: "subjects") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "subjects", direction: OUTBOUND})
  objectIds: [String!] @field(path: "objects")
  objects: [KbEndpoint!] @field(path: "objects") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "objects", direction: OUTBOUND})
  evidenceIds: [String!] @field(path: "evidence")
  evidence: [KbEndpoint!] @field(path: "evidence") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "evidence", direction: OUTBOUND})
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
    space: "ao-kb"
    logicalKind: "kb_rule"
  )
  @display(group: "Knowledge Base", singular: "Rule", plural: "Rules", parent: "KbGraphRecord") {
  aoId: String @field(path: "id")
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
  products: [String!] @field(path: "products")
  appliesToIds: [String!] @field(path: "appliesTo")
  appliesTo: [KbEndpoint!] @field(path: "appliesTo") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "appliesTo", direction: OUTBOUND})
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
    space: "ao-kb"
    logicalKind: "kb_attribute"
  )
  @display(group: "Knowledge Base", singular: "Data attribute", plural: "Data attributes", parent: "KbGraphRecord") {
  aoId: String @field(path: "id")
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
  owner: [KbEndpoint!] @field(path: "owner") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "owner", direction: OUTBOUND})
  referencesEntityIds: [String!] @field(path: "referencesEntity")
  referencesEntity: [KbEndpoint!] @field(path: "referencesEntity") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "referencesEntity", direction: OUTBOUND})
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
    space: "ao-kb"
    logicalKind: "kb_transition"
  )
  @display(group: "Knowledge Base", singular: "Transition", plural: "Transitions", parent: "KbGraphRecord") {
  aoId: String @field(path: "id")
  transitionKind: String @field(path: "transitionKind")
  name: String @field(path: "name")
  guard: String @field(path: "guard")
  effect: String @field(path: "effect")
  products: [String!] @field(path: "products")
  behaviorIds: [String!] @field(path: "behavior")
  behavior: [KbItem!] @field(path: "behavior") @references(to: ["KbItem"], mode: STRICT, values: ELEMENTS, edge: {name: "behavior", direction: OUTBOUND})
  fromStateIds: [String!] @field(path: "fromState")
  fromState: [KbEndpoint!] @field(path: "fromState") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "fromState", direction: OUTBOUND})
  eventIds: [String!] @field(path: "event")
  event: [KbEndpoint!] @field(path: "event") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "event", direction: OUTBOUND})
  toStateIds: [String!] @field(path: "toState")
  toState: [KbEndpoint!] @field(path: "toState") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "toState", direction: OUTBOUND})
  emittedByIds: [String!] @field(path: "emittedBy")
  emittedBy: [KbEndpoint!] @field(path: "emittedBy") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "emittedBy", direction: OUTBOUND})
  handledByIds: [String!] @field(path: "handledBy")
  handledBy: [KbEndpoint!] @field(path: "handledBy") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "handledBy", direction: OUTBOUND})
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
    space: "ao-kb"
    logicalKind: "kb_check"
  )
  @display(group: "Knowledge Base", singular: "Verification check", plural: "Verification checks", parent: "KbGraphRecord") {
  aoId: String @field(path: "id")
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
  products: [String!] @field(path: "products")
  subjectIds: [String!] @field(path: "subjects")
  subjects: [KbEndpoint!] @field(path: "subjects") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "subjects", direction: OUTBOUND})
  verifiesIds: [String!] @field(path: "verifies")
  verifies: [KbEndpoint!] @field(path: "verifies") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "verifies", direction: OUTBOUND})
  evidenceIds: [String!] @field(path: "evidence")
  evidence: [KbEndpoint!] @field(path: "evidence") @references(to: ["KbEndpoint"], targetKey: ["$fileStem", "aoId"], mode: STRICT, values: ELEMENTS, edge: {name: "evidence", direction: OUTBOUND})
}
```

### Canonical `KbClaim` Predicate Vocabulary

Enforced by `kb-graph.mjs` (plus project-local extensions declared via `KbRule(ruleKind: "modeling_convention")`):
- **Epistemic / Argumentation:** `supports`, `challenges`, `contradicts`, `supersedes`, `refines`, `falsifies`, `annotates`
- **Decision / Tension / Options:** `blocks`, `resolves`, `chooses`, `rejects`, `competes_with`
- **Architecture / Data / Behavior / Verification:** `enforces`, `violates`, `depends_on`, `maps_to`, `owns`, `triggers`, `implements`, `verifies`

### Batch Execution Plan

1. **Batch 1 — Go Engine Upgrades + Hybrid Graph Schema + Native Setup & Locators:**
   - Go Engine (strictly general): `pkg/ontology/noderead/graph.go` (`localGraph` for `RECORD`s), `pkg/store/note_text_search.go` (`SearchRecordNodeIDsByText`), `pkg/ontology/query/{schema.go,roots_embedded.go,selectors.go}` (`text:` + `semantic:` on `RECORD` GraphQL roots) + tests.
   - Starter Schema: `modeling.graphql` (6 YAML `RECORD` types + 3 interfaces), spine interface updates (`assertions.graphql`, `sources-concepts.graphql`, `artifacts-conflicts.graphql`), `ao_kb_starter_test.go`, `ao_kb_modeling_test.go` (6-starter combo, 4-archetype fixture, `localGraph` + `text:` + `semantic:` + `KbClaim` reified edges + Tier 2 `MigrationTable`).
   - Native Setup & Locators: `--native` across `refresh-bindings.yaml`, `cli.mjs`, `knowledge.mjs`, `publish.mjs`, `verify-index.mjs`, `check.mjs`, `readiness.mjs`, `bindings-check.mjs` (auto-adding `model/**/*.yaml` to `notes.includes`), `lifecycle.yml`, `orient.js`, `inventory.js`, `scope.mjs`, `locators-core.mjs`, `locators.ts`, `passage.ts`, `read-evidence.mjs`, `model.ts`, `trace.tsx`, and Node test suites.
2. **Batch 2 — Deterministic Core, `kb-graph.mjs` Maintenance CLI, Quote Verifier, Recipes, Code-Mode Reads & `ao-kb` Skill:**
   - `modeling-core.mjs`, `kb-graph.mjs` + `actions/kb-graph.yaml`, `verify-quotes.mjs` + `actions/verify-quotes.yaml`, `recipes/ao-kb-modeling.yaml`, 5 read scripts (`inquire`, `thin-ice`, `workflow-audit`, `behavior-audit`, `invariant-coverage`), `ao-kb/SKILL.md` + 10 references (with `extend.md` linking to Rhizome's `experiences` progressive-disclosure guidance), narrowed `ao-kb-rhizome`, updated `ao-kb-setup`, `AGENTS.md`, `template.yaml`, guide, dual-mode `ao_kb_skill_test.go`, and Node unit tests.
3. **Batch 3 — Data Layer, Neon Interactive HTML UX Comps & Opus UX Council:**
   - `views/knowledge/lib/modeling.ts` + tests; `docs/design/ao-kb/native-modeling-comps.html`; Claude Opus 5.5 (High) UX Council; implement Opus-approved progressive-disclosure TSX views (or defer cleanly if quota-limited) + verify `e2e-ao-kb` (including `legacy` and `legacy-webkit`).
4. **Batch 4 — Live Behavioral Skill Evals (Neon + Sol) & Efficiency Benchmarks:**
   - Freeze expected verdicts & acceptable citation sets; run isolated evals on Gemini 4 Neon and GPT-6.2 Sol across 4 archetypes, 1 `SOUND` control, 4 adversarial traps, 1 interrupted-worker ingest replay, and 1 held-out case; benchmark token/error/latency efficiency of `kb-graph.mjs` YAML graph authoring vs raw Markdown inline authoring.
5. **Batch 5 — `full-stop` Proof, `sol-loop`, PR, Greptile 5/5, CI Green & Multi-Page HTML Executive Review Report:**
   - Close Effort note, run full Go + Node + web checks, run `sol-loop`, rebase onto `origin/main`, open PR with `## Council review` table, run `greptile review --json` to 5/5 with zero unresolved comments, confirm CI green, generate the rich multi-page HTML Executive Review Report (`docs/design/ao-kb/report/index.html`) with live screenshots, and stop cleanly at the merge gate with PR open and unmerged.
