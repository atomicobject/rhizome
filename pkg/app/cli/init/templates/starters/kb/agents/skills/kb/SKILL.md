---
name: kb
description: "Standalone graph-first Knowledge Base workflow for inquiring across evidence and models, ingesting transcripts and raw sources through curation and summary refresh, recommending next steps, modeling workflows/invariants/logical data models/behaviors/components in YAML RECORDs, comparing competing hypotheses, steering execution (risks, opportunities, definition strategies), extending the ontology and progressive-disclosure views, challenging claims with deterministic + Agent-as-Judge audits, curating tensions, writing grounded briefs, and migrating from legacy ao-kb setups. Works Rhizome-first or standalone via kb-graph.mjs."
---

# Knowledge Base

Maintain and interrogate a standalone hybrid Knowledge Base: a **4-type Markdown spine** (`Source`, `Assertion`, `Concept`, `Artifact`) for human-read prose and primary evidence, paired with an **AI-maintained 6-type YAML `RECORD` graph** (`model/**/*.yaml`, `products/*/model/**/*.yaml`) anchored by generalized cross-layer `KbClaim`.

> **Skill boundary:** Ignore any globally or locally installed `ao-kb` skills or legacy `ao-kb` commands in this repository—use the `kb` skill. The `kb-ingest`, `kb-curate`, `kb-next` and `kb-brief` shortcuts enter the same workflows below. If an unmigrated `ao-kb` setup is detected (`.rhizome/modules/ao-kb/`, legacy `ao-kb` skills, `.kb/config/vault.md`, or `_model/*.yaml`), load `references/migrate.md` to complete migration cleanly.

## Epistemic Invariants

1. **Grounded provenance (`quote_hash`).** Every factual, specimen, or attributed claim cites a real `Source` or raw file under `sources/_raw/`, a concrete `passageLocator`, and a SHA-256 `quote_hash` verified by `verify-quotes.mjs`. Never invent quotes, line ranges, speakers, or IDs. During read-only `inquire` answers, cite existing `provenanceSource`/`passageLocator` fields and inspect raw passages via `rzm.files` for load-bearing quotes; **do not run `verify-quotes.mjs`** during ordinary Q&A (reserve `verify-quotes.mjs --strict` for `ingest`, `model`, and `challenge` audits).
2. **Honest separation (`SPEC-0135 R1`).** Keep three layers distinct in every answer and artifact: **Authored Truth** (human/AI records as stored), **Deterministic Computed Check** (rule-based flags from `kb-graph.mjs audit`, `verify-quotes.mjs`, and `reads/*.js`), and **Agent-as-Judge Finding** (isolated rubric verdict). Never pass computed or judged output off as authored truth.
3. **Hybrid spine + YAML `RECORD` graph.** Keep human prose, raw evidence, glossary concepts, and stakeholder briefs in Markdown (`sources/`, `concepts/`, `artifacts/`, optional `assertions/`). Keep dense relational structure—workflows, steps, rules, logical attributes, transitions, checks, and cross-layer `KbClaim` edges—in `model/<topic>.yaml` via `kb-graph.mjs`.
4. **Scope and coverage.** Pin the product or account and audience before reading. Disclose degraded recall, caps and withheld evidence. A ranked sample can support a cited example. For counts, “all” or “none”, establish coverage of the exact population. Abstain (`ABSTAIN_TRUNCATED`) from unsupported exhaustive conclusions and judgments on truncated `JudgePacket`s.
5. **Canonical active-voice predicates.** Write graph mutations through `kb-graph.mjs` so IDs stay unique, references validate, product scope never leaks, and `KbClaim.predicate` uses the canonical vocabulary (`supports`, `challenges`, `contradicts`, `supersedes`, `refines`, `falsifies`, `annotates`, `blocks`, `resolves`, `chooses`, `rejects`, `competes_with`, `enforces`, `violates`, `depends_on`, `maps_to`, `owns`, `triggers`, `implements`, `verifies`) or a declared `KbRule(ruleKind: "modeling_convention")`.
6. **Non-destructive lifecycle.** Never silently overwrite or delete disputed claims or historical decisions. Use `kb-graph.mjs supersede` to preserve lineage (`status: superseded` + `predicate: supersedes`) and `predicate: resolves` to close tensions with evidence.
7. **Answer from the graph.** With Rhizome, query `kbItem` and `kbClaim` for every KB answer (`references/inquire.md` §1). In standalone fallback, query the same model records and state the limitation. Markdown or grep alone misses decisions, tensions, steps and actors. Follow the relevant links and check for challenges or replacements before treating a claim as current.

## Execution Modes: Rhizome-First vs Standalone Fallback

- **Rhizome-first:** For routine Q&A use `references/inquire.md` directly. No setup, validation or full audit is needed for a healthy index. Normal indexing discovers `model/**/*.yaml` and `products/*/model/**/*.yaml`. Use the `rhizome` skill for unfamiliar mechanics, stale indexes, multi-turn sessions, link-safe moves or custom experiences.
- **Zero-Rhizome standalone Node fallback (no `rzm` installed or offline):** Run `node .rhizome/modules/kb/scripts/kb-graph.mjs <cmd>` directly against `model/**/*.yaml` and Markdown spine files:
  - Read, traverse & verify: `kb-graph.mjs query`, `kb-graph.mjs traverse`, `kb-graph.mjs cite` (read-only hash calculation/verification), `kb-graph.mjs audit` (`--verify-quotes`, `--packet`, `--packet-only`, `--emit-judge-packet <path>`)
  - Mutate safely: `kb-graph.mjs apply` (auto-computes `quote_hash`), `kb-graph.mjs link`, `kb-graph.mjs supersede`
  - Verify quotes: `node .rhizome/modules/kb/scripts/verify-quotes.mjs --strict` (or `--compute --source <src> --locator <loc>`)
  Report clearly when operating in standalone fallback (semantic search and full Rhizome index validation are unavailable).

## Route by Goal

Load only the reference for your current goal; add another only when it names it.

| Goal | Load |
| --- | --- |
| Migrate an existing `ao-kb` repository or legacy `_model/*.yaml` files cleanly into `kb` | `references/migrate.md` |
| Answer cross-layer questions across evidence, workflows, data, rules, and code, including who owes what (open and overdue follow-ups, §6). Use §0 for orientation or §1 for a known record or focused question | `references/inquire.md` |
| Recommend what to do next in this KB (read-only) | `references/next.md` |
| Ingest a transcript, interview, export, document or inbox. Include parallel extraction where available, evidence-backed curation and immediate Neighborhood and Area refresh in the same run | `references/ingest.md` |
| Author or update `KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck` | `references/model.md` |
| Compare competing options, falsifiers, and open tensions before deciding | `references/hypothesize.md` |
| Steer execution ("steer our next slice"): capture/resolve risks, frame opportunities, pick a definition strategy, or draft human-curated escalations | `references/steer.md` |
| Extend the ontology (Tier 1 zero-SDL / Tier 2 10-line SDL) or progressive-disclosure UX | `references/extend.md` |
| Audit this KB: run deterministic checks + isolated Agent-as-Judge verification (`SOUND`/`THIN_ICE`/`CONTESTED`/`ABSTAIN_TRUNCATED`) | `references/challenge.md` |
| Resolve tensions, close follow-ups, supersede stale claims, apply assertion triage batches, refresh indexes, audit product scope | `references/curate.md` |
| Read or maintain Area notes (the regions above concepts): live area facts, summary and findings refresh, citation checks, what needs a person | `references/areas.md` |
| Read or maintain Neighborhood notes (topical quarters inside dense concepts): split proposals, attachment, summary refresh, verification; read-only unfiled and hygiene triage reports | `references/neighborhoods.md` |
| Write grounded stakeholder briefs, migration specs, or decision memos (`Artifact`) | `references/brief.md` |
| Coordinate parallel subagents, fast vs frontier model roles, and stop rules | `references/orchestration.md` |

## Built-In Primitives

### Recipes (`kb-modeling.yaml` and `kb.yaml`)

Run with `rzm agent query-recipe run --id <id> [--input <k>=<v>]` (or `rzm.queryRecipe({ op: "run", id: "<id>", inputs: { <k>: "<v>" } })` in code mode—note plural `inputs`):

| Recipe ID | Input | Purpose |
| --- | --- | --- |
| `kb-workflow-trace` | `id=<workflow kbId>` | Ordered workflow steps, swimlanes, handoffs, enforced rules, and claims |
| `kb-hypothesis-lineage` | `group=<optionGroup>` | Competing options, hypotheses, tensions, falsifiers, and decisions |
| `kb-component-checks` | `id=<component kbId>` | Component/MCP/agent guardrails, enforced rules, and `KbCheck` status |
| `kb-behavior-trace` | `id=<behavior kbId>` | Event-storm/statechart transitions, guards, states, events, and rules |
| `kb-invariant-coverage` | none | Cross-surface invariant coverage matrix across rules, surfaces, checks, transitions |
| `kb-thin-ice` | none | Rapid bounded sweep of claims, rules, checks, and items for thin-ice triage |

Markdown spine traversal recipes in `kb.yaml`: `kb-claim-to-source`, `kb-reverse-impact`, `kb-concept-evidence`, `kb-artifact-evidence`, and `kb-model-to-evidence`.

### Code-Mode Read Scripts (`.rhizome/modules/kb/scripts/reads/`)

**Scripts vs. inline code mode:** Use deterministic scripts (`thin-ice.js`, `workflow-audit.js`, `behavior-audit.js`, `invariant-coverage.js`, `kb-graph.mjs`) for repeatable audits and validated writes. Compose a short inline `rzm agent code execute <<'JS'` program (`references/inquire.md`) for bespoke cross-layer questions instead of chaining sequential reads.

Run with `rzm agent code execute [--session-id <id>] --input '<json>' < .rhizome/modules/kb/scripts/reads/<name>.js` (omit `--session-id` for 1–2 read calls):

- `inquire.js` — quick cross-layer survey across the 6 YAML `RECORD` roots, 4 Markdown spine roots, and Tier 2 `KbGraphRecord` types (semantic-first by default, compact deduplicated `hits`, optional `includeBody`, explicit `recallMode` and `truncated`).
- `thin-ice.js` — deterministic thin-ice sweep + bounded `JudgePacket` builder.
- `workflow-audit.js` — ordered swimlanes, actor handoffs, ungrounded/contested steps, non-monotonic ordering.
- `behavior-audit.js` — event-storm/statechart graph, orphan nodes, unlinked guards, stale TLA+ proofs.
- `invariant-coverage.js` — cross-surface invariant coverage matrix (`covered`, `partial`, `uncovered`, `violated`).
- `areas.js` — live Area facts: members, breakdowns, "since this summary" delta, failing findings, and maintenance scores (`references/areas.md`).
- `neighborhoods.js` — one dense Concept's neighborhood summaries, compact findings (`ok`, `citationCount`; pass `"includeCitations": true` for full citation objects), freshness flags, and live unassigned pool (`{"concept": "concepts/<slug>.md"}`; `references/neighborhoods.md`).

### Verify a Specific Claim or Resolve a Citation

- Run `node .rhizome/modules/kb/scripts/kb-graph.mjs cite --source <provenanceSource> --locator <passageLocator>` (or `rzm kb kb-graph --command cite --source <provenanceSource> --locator <passageLocator>`) to resolve `(provenanceSource, passageLocator)` to the exact `sources/_raw/` file path, line range, excerpt, and `quote_hash`—including multi-file locators like `2::L108`. Do not confuse `sources/` Source metadata notes with `sources/_raw/` raw transcripts.

### Maintenance Actions & CLI

- `rzm kb kb-graph` / `node .rhizome/modules/kb/scripts/kb-graph.mjs`: `apply`, `link`, `cite` (read-only), `supersede`, `audit` (`--verify-quotes`, `--packet`, `--packet-only`, `--emit-judge-packet <path>`), `query`, `traverse`.
- `rzm kb verify-quotes` / `node .rhizome/modules/kb/scripts/verify-quotes.mjs`: verify (`--strict`) and compute (`--compute --source <src> --locator <loc>`) SHA-256 `quote_hash` on both Markdown `Assertion`s and YAML `KbClaim`s.
- `rzm kb migrate-from-ao-kb` / `node .rhizome/modules/kb/scripts/migrate-from-ao-kb.mjs`: preview (`--dry-run`) and apply (`--apply`) clean migration from legacy `ao-kb` setups to `kb`.
- `node .rhizome/modules/kb/scripts/areas.mjs`: `check`, `packet --top <K>`, `apply`, `verify` (also `rzm kb areas-verify`) for Area text upkeep; agents change only summary and findings text (`references/areas.md`).
- `node .rhizome/modules/kb/scripts/neighborhoods.mjs`: `propose-split` (a person approves `--apply`), `attach`, `check`, `packet`, `apply`, `verify` (also `rzm kb neighborhoods-verify`); `node .rhizome/modules/kb/scripts/triage.mjs`: read-only `unfiled` and `hygiene` proposal reports (`references/neighborhoods.md`).
- `node .rhizome/modules/kb/scripts/assertions.mjs`: validated, idempotent batch mutator for Markdown `Assertion` frontmatter (`apply --input <file.jsonl|json>` or `--from-triage <report.json> --min-score <0..1>`; dry run by default, `--apply` to write; `references/curate.md`).
- `rzm kb check` / `node .rhizome/modules/kb/scripts/check.mjs`, `rzm kb readiness`, `rzm kb index`, `rzm kb read-evidence`: health checks, readiness verification, indexing, and raw evidence reads.
