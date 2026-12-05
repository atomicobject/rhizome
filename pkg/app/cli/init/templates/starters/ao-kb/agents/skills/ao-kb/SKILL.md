---
name: ao-kb
description: "Graph-first Knowledge Base workflow for inquiring across evidence and models, ingesting transcripts and raw sources, modeling workflows/invariants/logical data models/behaviors/components in YAML RECORDs, comparing competing hypotheses, steering execution (risks, opportunities, definition strategies), extending the ontology and progressive-disclosure views, challenging claims with deterministic + Agent-as-Judge audits, curating tensions, and writing grounded briefs. Works Rhizome-first or standalone via kb-graph.mjs."
---

# AO KB

Maintain and interrogate a hybrid Knowledge Base: a **4-type Markdown spine** (`Source`, `Assertion`, `Concept`, `Artifact`) for human-read prose and toolkit compatibility, paired with an **AI-maintained 6-type YAML `RECORD` graph** (`model/**/*.yaml`, `products/*/model/**/*.yaml`) anchored by generalized cross-layer `KbClaim`.

## Epistemic Invariants

1. **Grounded provenance (`quote_hash`).** Every factual, specimen, or attributed claim cites a real `Source` or raw file under `sources/_raw/`, a concrete `passageLocator`, and a SHA-256 `quote_hash` verified by `verify-quotes.mjs`. Never invent quotes, line ranges, speakers, or IDs. During read-only `inquire` answers, cite existing `provenanceSource`/`passageLocator` fields and inspect raw passages via `rzm.files` for load-bearing quotes; **do not run `verify-quotes.mjs`** during ordinary Q&A (reserve `verify-quotes.mjs --strict` for `ingest`, `model`, and `challenge` audits).
2. **Honest separation (`SPEC-0135 R1`).** Keep three layers distinct in every answer and artifact: **Authored Truth** (human/AI records as stored), **Deterministic Computed Check** (rule-based flags from `kb-graph.mjs audit`, `verify-quotes.mjs`, and `reads/*.js`), and **Agent-as-Judge Finding** (isolated rubric verdict). Never pass computed or judged output off as authored truth.
3. **Hybrid spine + YAML `RECORD` graph.** Keep human prose, raw evidence, glossary concepts, and stakeholder briefs in Markdown (`sources/`, `concepts/`, `artifacts/`, legacy `assertions/`). Keep dense relational structure—workflows, steps, rules, logical attributes, transitions, checks, and cross-layer `KbClaim` edges—in `model/<topic>.yaml` via `kb-graph.mjs`.
4. **Scope honesty & truncation abstention.** Always honor the selected product scope (`products/<slug>/` or account-wide). Whenever a GraphQL root hits its page limit (`first:`), a semantic lane degrades, or a `JudgePacket` truncates, disclose it explicitly and **abstain (`ABSTAIN_TRUNCATED`)** rather than claiming complete coverage or absence.
5. **Canonical active-voice predicates.** Write graph mutations through `kb-graph.mjs` so IDs stay unique, references validate, product scope never leaks, and `KbClaim.predicate` uses the canonical vocabulary (`supports`, `challenges`, `contradicts`, `supersedes`, `refines`, `falsifies`, `annotates`, `blocks`, `resolves`, `chooses`, `rejects`, `competes_with`, `enforces`, `violates`, `depends_on`, `maps_to`, `owns`, `triggers`, `implements`, `verifies`) or a declared `KbRule(ruleKind: "modeling_convention")`.
6. **Non-destructive lifecycle.** Never silently overwrite or delete disputed claims or historical decisions. Use `kb-graph.mjs supersede` to preserve lineage (`status: superseded` + `predicate: supersedes`) and `predicate: resolves` to close tensions with evidence.

## Execution Modes: Rhizome-First vs Standalone Fallback

- **Rhizome-first (default when `rzm` is available):** For Rhizome-native `model/**/*.yaml` graphs, enabling/updating the `ao-kb` add-on is all that is needed—normal Rhizome indexing (`rzm index`) and live file watching automatically discover `model/**/*.yaml` (and `products/*/model/**/*.yaml`), and Desktop views infer native mode with no `refresh-bindings` or `selection.json` required. Execute setup or indexing commands for the user automatically—users should never need to drop to a terminal. Only load `ao-kb-setup` for initial `ao-kb` installation, legacy toolkit vaults (`.kb/config/vault.md` / `_model/*.yaml` needing `--single true` or `--product <slug>`), or retiring legacy `ao-model.generated.graphql` via `--native true` (pausing only if interactive `rzm trust` is required). Query with `rzm agent ontology-query`, `rzm agent query-recipe run`, `rzm agent code execute <<'JS'` (no `--session-id` needed for 1–2 read calls; read scripts below), and `rzm validate`. Standard inquiries need only `references/inquire.md` (skip `rhizome/SKILL.md` and `code-mode.md`); load the `rhizome` skill for multi-turn sessions, link-safe Markdown moves, and custom experiences.
- **Zero-Rhizome standalone Node fallback (no `rzm` installed or offline):** Run `node .rhizome/modules/ao-kb/scripts/kb-graph.mjs <cmd>` directly against `model/**/*.yaml` and Markdown spine files:
  - Read, traverse & verify: `kb-graph.mjs query`, `kb-graph.mjs traverse`, `kb-graph.mjs cite` (read-only hash calculation/verification), `kb-graph.mjs audit` (`--verify-quotes`, `--packet`, `--packet-only`, `--emit-judge-packet <path>`)
  - Mutate safely: `kb-graph.mjs apply` (auto-computes `quote_hash`), `kb-graph.mjs link`, `kb-graph.mjs supersede`
  - Verify quotes: `node .rhizome/modules/ao-kb/scripts/verify-quotes.mjs --strict` (or `--compute --source <src> --locator <loc>`)
  Report clearly when operating in standalone fallback (semantic search and full Rhizome index validation are unavailable).

## Route by Goal

Load only the reference for your current goal; add another only when it names it.

| Goal | Load |
| --- | --- |
| Bootstrap or upgrade an existing KB into `model/` (workflows, components, invariants, checks, risks, decisions) | `references/toolkit-compat.md` |
| Answer cross-layer questions across evidence, workflows, data, rules, and code (inline code mode first; no `--session-id`, `rhizome/SKILL.md`, or `code-mode.md` needed) | `references/inquire.md` |
| Process raw transcripts, interviews, SQL/CSV exports, or docs into grounded records | `references/ingest.md` |
| Author or update `KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck` | `references/model.md` |
| Compare competing options, falsifiers, and open tensions before deciding | `references/hypothesize.md` |
| Steer execution ("steer our next slice"): capture/resolve risks, frame opportunities, pick a definition strategy, or draft human-curated escalations | `references/steer.md` |
| Extend the ontology (Tier 1 zero-SDL / Tier 2 10-line SDL) or progressive-disclosure UX | `references/extend.md` |
| Audit this KB: run deterministic checks + isolated Agent-as-Judge verification (`SOUND`/`THIN_ICE`/`CONTESTED`/`ABSTAIN_TRUNCATED`) | `references/challenge.md` |
| Resolve tensions, supersede stale claims, refresh indexes, audit product scope | `references/curate.md` |
| Write grounded stakeholder briefs, migration specs, or decision memos (`Artifact`) | `references/brief.md` |
| Coordinate parallel subagents, fast vs frontier model roles, and stop rules | `references/orchestration.md` |
| Coexist with or graduate from `atomic-ai-prompt-toolkit/plugins/ao-kb` vaults | `references/toolkit-compat.md` |

Installation, legacy toolkit setup (`--single` / `--product`), and optional legacy-to-native graduation (`--native true`) belong to `ao-kb-setup`. Legacy toolkit `_model/*.yaml` inspection belongs to `ao-kb-rhizome`.

## Built-In Primitives

### Recipes (`ao-kb-modeling.yaml`)

Run with `rzm agent query-recipe run --id <id> [--input <k>=<v>]` (or `rzm.queryRecipe` in code mode):

| Recipe ID | Input | Purpose |
| --- | --- | --- |
| `ao-kb-workflow-trace` | `id=<workflow aoId>` | Ordered workflow steps, swimlanes, handoffs, enforced rules, and claims |
| `ao-kb-hypothesis-lineage` | `group=<optionGroup>` | Competing options, hypotheses, tensions, falsifiers, and decisions |
| `ao-kb-component-checks` | `id=<component aoId>` | Component/MCP/agent guardrails, enforced rules, and `KbCheck` status |
| `ao-kb-behavior-trace` | `id=<behavior aoId>` | Event-storm/statechart transitions, guards, states, events, and rules |
| `ao-kb-invariant-coverage` | none | Cross-surface invariant coverage matrix across rules, surfaces, checks, transitions |
| `ao-kb-thin-ice` | none | Rapid bounded sweep of claims, rules, checks, and items for thin-ice triage |

### Code-Mode Read Scripts (`.rhizome/modules/ao-kb/scripts/reads/`)

**Scripts vs. inline code mode:** Use deterministic scripts (`thin-ice.js`, `workflow-audit.js`, `behavior-audit.js`, `invariant-coverage.js`, `kb-graph.mjs`) for repeatable audits and validated writes. Compose a short inline `rzm agent code execute <<'JS'` program (`references/inquire.md`) for bespoke cross-layer questions instead of chaining sequential reads.

Run with `rzm agent code execute [--session-id <id>] --input '<json>' < .rhizome/modules/ao-kb/scripts/reads/<name>.js` (omit `--session-id` for 1–2 read calls):

- `inquire.js` — quick cross-layer survey across the 6 YAML `RECORD` roots, 4 Markdown spine roots, and Tier 2 `KbGraphRecord` types (semantic-first by default, compact deduplicated `hits`, optional `includeBody`, explicit `recallMode` and `truncated`).
- `thin-ice.js` — deterministic thin-ice sweep + bounded `JudgePacket` builder.
- `workflow-audit.js` — ordered swimlanes, actor handoffs, ungrounded/contested steps, non-monotonic ordering.
- `behavior-audit.js` — event-storm/statechart graph, orphan nodes, unlinked guards, stale TLA+ proofs.
- `invariant-coverage.js` — cross-surface invariant coverage matrix (`covered`, `partial`, `uncovered`, `violated`).

### Maintenance Actions & CLI

- `rzm ao-kb kb-graph` / `node .rhizome/modules/ao-kb/scripts/kb-graph.mjs`: `apply`, `link`, `cite` (read-only), `supersede`, `audit` (`--verify-quotes`, `--packet`, `--packet-only`, `--emit-judge-packet <path>`), `query`, `traverse`.
- `rzm ao-kb verify-quotes` / `node .rhizome/modules/ao-kb/scripts/verify-quotes.mjs`: verify (`--strict`) and compute (`--compute --source <src> --locator <loc>`) AO SHA-256 `quote_hash` on both Markdown `Assertion`s and YAML `KbClaim`s.
