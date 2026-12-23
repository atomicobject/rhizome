# Multi-Agent Orchestration and Refinement Loops

Use this reference when an engagement's KB work spans large raw corpora, multi-domain transcripts, or adversarial verification where splitting roles improves accuracy and speed.

## 1. Two Model Roles (Portable Across Harnesses)

Assign roles by cognitive demand, not rigid brand names:

| Role | Best For | Access |
| --- | --- | --- |
| **Fast / Broad Workday Workers** | Parallel Map specialist extraction during `ingest`, large corpus lexical/semantic sweeps, locating candidate line ranges across many raw files, drafting mechanical field inventories | **Read-only** (return structured JSON proposals; never write YAML directly) |
| **Frontier Reasoning & Judge Heavyweights** | Coordinator Reduce & ID reconciliation, resolving cross-layer contradictions, designing Tier 2 SDL extensions, writing executive briefs, and running the **isolated Agent-as-Judge** in `challenge` | Coordinator writes via `kb-graph.mjs`; Judge is strictly **read-only** with a fresh context |

## 2. Standard Coordination Patterns

0. **Always instruct delegated KB workers to use the `kb` skill:** Any subagent delegated KB research, fact-checking, or verification must be told in its brief to load and follow the `kb` skill (and the relevant reference, such as `references/inquire.md`)—never hand it only raw file paths and ad-hoc grep instructions. Workers that load the `kb` skill use typed/semantic Rhizome queries, progressive disclosure, scope honesty, and canonical `kb-graph.mjs cite` citation resolution instead of scanning raw files blindly.
1. **Map → Reduce Ingestion (`references/ingest.md`):**
   - Fan out up to 5 read-only Map specialists (Evidence & Quotes, Logical Data Model, Workflows & Rules, Components/MCP/Agents & Behaviors, Tensions & Hypotheses).
   - Only the single Coordinator reconciles canonical IDs, checks existing records for conflicts, executes `kb-graph.mjs apply --batch` (auto-computes missing `quote_hash` values; pass `--recompute-hashes` only to refresh existing ones, and `--expected-hash <sha256>` for safe replay when intervening edits matter), and runs `verify-quotes.mjs`.
   - After verification, finish the curation and targeted summary updates in `references/ingest.md` §4.
   - If any Map worker fails or times out, re-run only the missing specialist and replay `kb-graph.mjs apply --batch` idempotently (same deterministic `id`s → zero duplicates).
2. **Deterministic Audit → Isolated Judge (`references/challenge.md`):**
   - Run Stage 1 deterministic scripts (`thin-ice.js` / `kb-graph.mjs audit` + `verify-quotes.mjs`) to generate a bounded `JudgePacket`.
   - Launch a **fresh, isolated read-only Judge** carrying **ONLY** the `JudgePacket`, the 6-axis rubric, and raw cited passages from `kb-graph.mjs cite`—never `inquire.js` dumps, synthesis prose, or the authoring agent's reasoning trace, so confirmation bias cannot leak into the verdict.
3. **Iterative Refinement Loop:**
   - Fix actionable P0/P1 findings (broken `quote_hash`, missing `referencesEntity`, unlinked guard rules, cross-product leaks) via `kb-graph.mjs`, re-run Stage 1, and re-invoke a fresh Judge on the updated packet.

### When a second modeler helps

Keep routine filing with the coordinator. If plausible interpretations lead to different operational decisions, ask one independent read-only worker when available. Give it the `kb` skill, [Concept review](concepts.md), scoped definitions, decisive and contrary passages with locators, and the operational question. Withhold the preferred answer. Ask for the smallest distinction that changes the action, a cited counterexample and any missing fact that could reverse the answer. Skip a second full report.

If dependencies cross domains, assign a separate read-only impact trace in parallel. In a one-product team KB, give the tracer the Concept paths and the reads in [Concept review](concepts.md), so nobody rebuilds them. The coordinator takes the before snapshot and runs the comparison, since it owns the writes. Reuse the extraction workers' evidence and IDs. Share only authorized excerpts. Request affected IDs, reasons and gaps. Expand only where a missing link could change the recommendation. The coordinator checks the proposed action against each missing fact, resolves disagreement from sources where possible, presents one decision and owns all writes.

## 3. Operational Diminishing-Returns Stop Rule

For the challenge loop, stop iterating and present results when **any** of the following holds. Unchanged audit counts cannot resolve a disputed meaning. Carry unresolved alternatives into the decision.
- A refinement pass yields **zero new P0/P1 findings** and **flips fewer than 1 verdict** (`SOUND` / `THIN_ICE` / `CONTESTED` / `ABSTAIN_TRUNCATED`).
- Remaining open items require **human input or new primary evidence** (e.g., an unresolved stakeholder tension, missing source file, or unrun staging reconciliation).
- Two consecutive passes produce identical Stage 1 deterministic counts.

## 4. Graceful Single-Agent Degradation

For a small routine update or without delegation, cover all five lenses in one pass. Consider competing interpretations yourself. Use the same per-file batches and verification in `references/ingest.md`. Challenge your conclusions against the audit packet and cited passages. Label the self-check as such. Finish ingest §4.
