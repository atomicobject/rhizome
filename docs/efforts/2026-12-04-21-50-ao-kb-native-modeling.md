---
type: EffortNote
id: EFF-2026-12-04-21-50
name: Standalone kb starter — graph-first native modeling, cross-layer assertions, and multi-agent inquiry
created-at: 2026-12-04T21:50:00Z
status: complete
summary: 'Shipped the standalone `kb` starter (`pkg/app/cli/init/templates/starters/kb/`) as a graph-first, AI-maintained hybrid knowledge engine (4 Markdown spine types + 6 YAML RECORD types anchored by generalized cross-layer KbClaim with `kbId` and `space: "kb"`) while restoring legacy `ao-kb` untouched as the toolkit companion; shipped strictly-general Rhizome Go engine upgrades (localGraph RECORD edges, text:/semantic: on RECORD GraphQL roots, homogeneous RECORD interface roots, automatic YAML RECORD discovery), deterministic `kb-graph.mjs`, `verify-quotes.mjs`, and `migrate-from-ao-kb.mjs` CLIs, 6 modeling + 5 spine recipes, 5 code-mode scripts, the `kb` router skill + 11 references (`migrate.md`, `steer.md`, etc.; 22/22 Neon + Sol evals), Opus-approved live Invariant coverage tab in Curation, and polished Neon interactive HTML comps (`docs/design/kb/native-modeling-comps.html`).'
aliases:
  - EFF-2026-12-04-21-50
governing-specs:
  - "[[ao-kb-native-modeling-and-inquiry]]"
  - "[[ao-kb-knowledge-site]]"
  - "[[format-neutral-embedded-nodes-and-ao-kb-adoption]]"
---

# Standalone `kb` starter: graph-first native modeling, cross-layer assertions, and multi-agent inquiry

## Scope

Shipped the standalone `kb` starter (`pkg/app/cli/init/templates/starters/kb/`) around a **graph-first, AI-maintained hybrid architecture**, while restoring `pkg/app/cli/init/templates/starters/ao-kb/` untouched as the legacy `atomic-ai-prompt-toolkit` companion:
- Kept the 4 Markdown spine types (`Source`, `Assertion`, `Concept`, `Artifact`) for human-read prose, briefs, and primary evidence (using `kbId` over frontmatter `id`).
- Added **6 orthogonal YAML `RECORD` types** (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`) under `model/**/*.yaml` (`space: "kb"`) anchored by generalized cross-layer `KbClaim` (node annotation + reified relationship edges across both YAML `RECORD`s and Markdown spine notes via polymorphic `@references(to: ["KbEndpoint"], targetKey: ["$fileStem", "kbId"], mode: STRICT)`), plus 10-line Tier 2 project-local self-extension.
- Shipped **strictly-general Go engine upgrades** multiplying Rhizome's core composability: `localGraph` preserving `RECORD` endpoints & batched remote `@references` edges, `text:` + `semantic:` selectors on `RECORD` GraphQL roots, homogeneous `RECORD` interface roots (`kbGraphRecord(...)`), and automatic `@source(shape: RECORD)` YAML discovery during normal `rzm index`.
- Delivered atomic deterministic maintenance, verification, and migration CLIs (`kb-graph.mjs` with zero-Rhizome standalone `query`/`traverse`/`audit`, `verify-quotes.mjs`, `migrate-from-ao-kb.mjs`, `modeling-core.mjs`), zero-ceremony `rzm init --add-addon kb` setup, 6 modeling recipes (`kb-modeling.yaml`) + 5 spine recipes (`kb.yaml`), 5 code-mode inquiry/audit scripts (`reads/*.js`), the outcome-driven multi-agent `kb` router skill + 11 references (including `steer.md` and `migrate.md`, plus explicit `AGENTS.md` guidance to ignore globally/locally installed `ao-kb` skills), live Neon + Sol behavioral evals + efficiency benchmarks, Opus-approved live `Invariant coverage` Curation tab, and polished Neon interactive HTML UX comps (`docs/design/kb/native-modeling-comps.html`).

## Spec Set (Frozen)

- [[ao-kb-native-modeling-and-inquiry|SPEC-0144]] (v5, active) — US1 through US5.
- [[ao-kb-knowledge-site|SPEC-0135]] — R1 honest labeling, R2a/R2b product scope and legacy adapter compatibility.
- [[format-neutral-embedded-nodes-and-ao-kb-adoption|SPEC-0133]] — embedded node projection, structured `RECORD` `@references`, and binding freshness contract.

## Stories In Scope (Frozen)

- [[ao-kb-native-modeling-and-inquiry#^SPEC-0144-US1]]
- [[ao-kb-native-modeling-and-inquiry#^SPEC-0144-US2]]
- [[ao-kb-native-modeling-and-inquiry#^SPEC-0144-US3]]
- [[ao-kb-native-modeling-and-inquiry#^SPEC-0144-US4]]
- [[ao-kb-native-modeling-and-inquiry#^SPEC-0144-US5]]

## Spec Coverage Checklist

- [x] US1: Strictly-general Go engine upgrades (`localGraph` for `RECORD`s with 200-item batched SQLite hydration, `text:` + `semantic:` on `RECORD` GraphQL roots, homogeneous `RECORD` interface roots, automatic `RECORD` path discovery) — Go tests passing across `pkg/store/...` and `pkg/ontology/...`.
- [x] US2: Standalone `kb` 6-type YAML `RECORD` `modeling.graphql` (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`, `kbId`, `space: "kb"`), 4-type Markdown spine interfaces, clean 3-layer `DisplayTree`, combined 6-starter compilation, 4-archetype fixture, 10-line Tier 2 `MigrationTable` test, and `ao-kb` restored untouched.
- [x] US3: Zero-ceremony `kb` setup (`rzm init --add-addon kb` + `rzm index`), `migrate-from-ao-kb.mjs` (`--dry-run` / `--apply`), multi-product scope, browser-safe `views/knowledge/lib/locators-core.mjs` expanded raw-evidence extensions, and product-scoped `read-evidence.mjs`.
- [x] US4: `modeling-core.mjs`, atomic `kb-graph.mjs` + action (with standalone `query`/`traverse`/`audit`), `verify-quotes.mjs` + action (16/16 golden parity on `testdata/ao-kb/booking`), `kb-modeling.yaml` (6 recipes) + `kb.yaml` (5 recipes), 5 code-mode read scripts (`kbProducts`/`products`), `kb` router skill + 11 references (`migrate.md`, `steer.md`, etc.), `AGENTS.md` (`ao-kb` skill isolation rule), 22/22 Neon + Sol live evals, and efficiency benchmarks.
- [x] US5: Tested `views/knowledge/lib/modeling.ts` (persisted product selection + `useInvariantCoverage`), Opus-approved data-gated `Invariant coverage` tab in `curation.tsx` + `coverage.tsx`, and polished Neon interactive HTML UX comps (`docs/design/kb/native-modeling-comps.html`).

## Plan

No separate plan was recorded. Plan Approval records the architectural direction the work followed.

## Plan Approval

Drew authorized **`full-stop`** overnight execution on December 4, 2026 in this thread, with explicit architectural steering:
- Pivot from 26 Markdown/Section types to a **graph-first simpler schema** with generalized cross-layer assertions and dedicated types strictly where structure pays rent.
- Lean into **AI-maintained structured YAML `RECORD`s + deterministic maintenance scripts** (including zero-Rhizome standalone Node graph traversal/query/audit).
- Green-lit **targeted, strictly-general Rhizome Go engine upgrades** maximizing multiplicative combinatorics.
- Enforced **Claude Opus 5.5 (High)** UX approval before shipping any live TSX view edits, **Gemini 4 Neon** for implementation, **Neon + GPT-6.2 Sol** for live behavioral evals, and **full-stop** handoff (PR ready to merge, Greptile 5/5, CI green, left **open and unmerged** with a rich multi-page HTML Executive Review Report and live screenshots).

## Review Ledger

| Stage | Reviewer | Model / Effort | Score / Verdict | Key Outcomes |
|---|---|---|---|---|
| Architecture Exploration | Council (3-model) | Gemini 4 Neon (High), Claude Fable 5.2, GPT-6.2 Astra (High) | Synthesized SPEC-0144 v1 | Initial 3-layer ontology, 2-tier extension, Map->Reduce ingest, 2-stage Judge. |
| Plan Council R1–R4 (v1–v4) | Technical Council | GPT-6.2 Astra (9.3), Gemini 4 Neon (9.5), Gemini 4 Carbon (9.8) | Cleared v4 Markdown design | Verified starter plumbing, native mode, multi-product scoping, locators, and `DisplayTree` rules. |
| Graph-First + AI-Maintained YAML Council | Architecture Council | GPT-6.2 Astra (High, live `rzm` build test), Gemini 4 Neon (High, Go engine audit) | **Pivoted to v5 Hybrid Graph-First YAML `RECORD`s** | Empirically proved polymorphic `@references(to: ["KbEndpoint"])` across YAML+Markdown, caught `Node.locator` collision (`passageLocator`), identified 3 surgical general Go engine unlocks, collapsed 26 Markdown types to 6 YAML `RECORD` types + `kb-graph.mjs` CLI. |
| UX Council | UX Council | Claude Opus 5.5 (High, headless Chromium render at desktop + 390px) | **`APPROVED_WITH_ADJUSTMENTS`** | Approved data-gated `Invariant coverage` tab in `curation.tsx` + `coverage.tsx` + `lib/modeling.ts`; deferred other 4 perspectives to polished `native-modeling-comps.html` with 8 concrete visual/R1/scope fixes (all 8 applied). |
| Behavioral Skill Evals + Benchmarks | Cross-Model Eval | Gemini 4 Neon (High) + GPT-6.2 Sol (High, blinded Stage 2 Judge) | **22 / 22 PASS** (11/11 Neon, 11/11 Sol, 7/7 blinded Judge) | Measured 35.4% fewer tokens than v4 Markdown, 3–6 ms standalone 500-record queries; caught & fixed CLI flag drift across skill docs, 12.2× `audit` stdout bloat (3.02 MB → 198 KB / 58.6 KB), `PREMATURE_COMMITMENT` scoping, and `verifiedCommit`/`quoteStatus` in `JudgePacket`. |
| Pre-PR Code Review (`sol-loop`) | Independent Diff Review | GPT-6.2 Sol (`codex`, `gpt-6.2-sol`, `reasoningEffort: "high"`) | **5 rounds** (budget cap reached; 9/13 verified resolved by Sol, final 4 micro-edge-cases fixed & regression-tested post-R5) | Caught & hardened per-file atomic `link()` locking, YAML tag/anchor/flow-depth safety, exact `$fileStem`-before-`aoId` STRICT reference validation, full `kb-graph.yaml` action input declarations, persisted product scope across `kb-graph.mjs`/`verify-quotes.mjs`/`modeling.ts`, semantic-only fallback in `inquire.js`, 1,050-endpoint batched SQLite hydration, and `RECORD`-only search args. |

## Original Intended Delivery

- Three strictly-general Go engine upgrades (`localGraph` for `RECORD`s, `text:`/`semantic:` on `RECORD` GraphQL roots, homogeneous `RECORD` interface roots).
- 6-type graph-first YAML `RECORD` ontology + untouched 4-type Markdown spine + 10-line Tier 2 self-extension.
- Explicit `--native true` setup mode, expanded raw-evidence locators, `kb-graph.mjs` (with standalone zero-Rhizome fallback) + `verify-quotes.mjs`, 6 recipes, 5 code-mode scripts, `ao-kb` router skill + 10 references, and Neon + Sol live evals + efficiency benchmarks.
- Tested `lib/modeling.ts`, Opus-approved `Invariant coverage` Curation tab, polished Neon interactive HTML comps, and a multi-page HTML Executive Review Report with live screenshots delivered as a `full-stop` PR (open and unmerged).

## Actual Delivered

- **Go Engine Upgrades (`pkg/store/`, `pkg/ontology/`):**
  - `localGraph` preserves `RECORD` endpoints & hydrates remote referenced endpoints in bounded 200-item SQLite batches (tested with 1,050 references).
  - `SearchRecordNodeIDsByText` + `text:` (BM25 over `ontology_record` FTS5) and `semantic:` (`SurveyNodesByType` over `ontology_node`) exposed strictly on `RECORD` roots and homogeneous `RECORD` interfaces.
  - Homogeneous `RECORD` interface collection roots (`kbGraphRecord(...)`) automatically span built-in and Tier 2 project-local `RECORD` types.
  - Verified with **1,513 / 1,513** Go tests passing across `pkg/store/...` and `pkg/ontology/...`.
- **Standalone `kb` Starter Ontology, Zero-Ceremony Setup, Migration & Expanded Locators (`pkg/app/cli/init/`):**
  - `starters/kb/module/ontology/modeling.graphql` (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck` + `KbEndpoint`/`KbEvidence`/`KbGraphRecord`, `kbId`, `space: "kb"`) with 4-type Markdown spine, clean 3-layer `DisplayTree`, combined 6-starter compilation, 4-archetype fixture, and 10-line Tier 2 `MigrationTable`; `starters/ao-kb/` restored untouched as the legacy `atomic-ai-prompt-toolkit` companion.
  - Zero-ceremony `rzm init --add-addon kb` + `rzm index` setup (automatic `model/**/*.yaml` discovery without `.kb/config/vault.md`, `refresh-bindings`, or `uv`), `migrate-from-ao-kb.mjs` (`rzm kb migrate-from-ao-kb`) for safe `ao-kb` → `kb` migration preserving 100% of authored notes, expanded raw-evidence extensions (`.csv/.tsv/.json/.jsonl/.sql/.yaml/.yml/.xml/.tla/.cfg`), and product-scoped `read-evidence.mjs`.
- **Deterministic AI Maintenance & Verification Tools + `kb` Skill:**
  - `kb-graph.mjs` (`apply`, `link`, `cite`, `supersede`, standalone `query`/`traverse`/`audit`), `verify-quotes.mjs` (16/16 golden parity on `testdata/ao-kb/booking`), `modeling-core.mjs`, 6 recipes in `kb-modeling.yaml`, 5 spine recipes in `kb.yaml`, 5 code-mode scripts (`kbProducts`/`products`), `kb/SKILL.md` + 11 references (`inquire`, `ingest`, `model`, `hypothesize`, `steer`, `extend`, `challenge`, `curate`, `brief`, `orchestration`, `migrate`), concise `AGENTS.md` (with explicit rule ignoring globally/locally installed `ao-kb` skills), `template.yaml`, and `repo/docs/reference/guides/kb.md`.
  - Verified with Node tests, `pkg/app/cli/init/...` Go tests, `TestShippedGuidanceNamesRealCommandsAndFlags`, and **22 / 22** live Neon + Sol behavioral skill evals.
  - Benchmarked at **35.4% fewer bytes/tokens** than v4 Markdown, **3–6 ms** in-proc standalone traversal/audit on 500 records, and **198 KB** compact `audit --packet` (**58.6 KB** with `--emit-judge-packet`, down 12.2×–51× from 3.02 MB).
- **Opus-Approved Live UX Slice + Polished Comps:**
  - Shipped data-gated `Invariant coverage` tab (`views/knowledge/coverage.tsx`, `curation.tsx`, `lib/modeling.ts`) passing `web` typecheck, `oxlint`/`oxfmt`, and Playwright verification with zero console errors.
  - Polished all 8 Opus UX critique items in `docs/design/kb/native-modeling-comps.html` (4 deferred perspectives ready for human iteration).

## Deviations

- Upgraded from `SPEC-0144` v4 (26 Markdown/Section types) to v5 (6 YAML `RECORD` types + general Go engine upgrades + `kb-graph.mjs`) based on Drew's graph-first / AI-maintained YAML guidance and empirical Architecture Council verification.
- Extracted the new graph-first engine into its own standalone `kb` starter (`pkg/app/cli/init/templates/starters/kb/`, `kbId`, `space: "kb"`, `kb` skill, `migrate-from-ao-kb.mjs`, `docs/design/kb/native-modeling-comps.html`) and restored `pkg/app/cli/init/templates/starters/ao-kb/` untouched as the legacy toolkit companion so agents never mix standalone `kb` workflows with globally/locally installed `ao-kb` toolkit skills.
- Switched from `full-send` to **`full-stop`** per Drew's explicit instruction; PR is left open and unmerged for morning review.
- Per Claude Opus 5.5 UX Council verdict (`APPROVED_WITH_ADJUSTMENTS`), shipped `Invariant coverage` live in `curation.tsx` and deferred the other 4 perspectives (`Workflows`, `Behaviors`, `Hypotheses`, `Components & ER`) to `docs/design/kb/native-modeling-comps.html` pending human iteration.
- `sol-loop` reached its 5-round extended budget (9/13 findings explicitly verified resolved by Sol; the final 4 micro-edge-cases from Round 5 were fixed and regression-tested cleanly in `kb-graph.mjs`, `verify-quotes.mjs`, and their test suites and documented transparently in the PR).

## Closure Checklist

- [x] Go engine upgrades + starter schema + native setup + locators pass all Go & Node tests.
- [x] `kb-graph.mjs`, `verify-quotes.mjs`, recipes, code-mode reads, and `ao-kb` skill pass dual-mode tests.
- [x] UX Council decision recorded (`APPROVED_WITH_ADJUSTMENTS`), approved live slice shipped + verified across all 5 Playwright `e2e-ao-kb` projects, and all 8 comp polish fixes applied.
- [x] Neon + Sol live behavioral evals (22/22) and YAML-vs-Markdown efficiency benchmarks completed and recorded.
- [x] `sol-loop` 5-round hardening completed with all findings fixed and regression-tested.
- [x] Multi-page interactive HTML Executive Review Report with live screenshots generated under `docs/design/ao-kb/report/`.
- [ ] PR opened with `## Council review` table, Greptile 5/5 with zero unresolved comments, CI green, left **open and unmerged** (`full-stop`).

## Status

Ready for PR submission, Greptile review loop (`5/5`), and CI verification under **`full-stop`** (stopping at the merge gate with PR open and unmerged).

## Compounding Follow-ups

- **Future Horizon — `agentic-engineering` built atop this KB engine:** Drew noted that prose specs in `agentic-engineering` may be outmoded and envisions evolving `agentic-engineering` to assume this enriched KB engine as its authoritative substrate—driving core feature implementation, unit/integration tests, property-based testing, and formal verification (TLA+) directly from primary-source-backed models and decisions, bidirectionally linked to code via `codeRefs` and code anchors. Follow up on this line of thinking once `SPEC-0144` lands.
- **Future Horizon — Progressive-disclosure bespoke UX adaptation:** Explore deeper integration where `ao-kb` agents proactively inspect a project's latent graph structure and generate tailored Rhizome HTML/TSX experiences following Rhizome's `experiences` guide, and promote the 4 deferred perspectives (`Workflows`, `Behaviors`, `Hypotheses`, `Components & ER`) once `decisions.tsx` and `system.tsx` unify native YAML records with legacy toolkit records.
