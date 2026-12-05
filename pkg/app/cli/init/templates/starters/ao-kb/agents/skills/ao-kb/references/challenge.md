# Challenge and Audit the Knowledge Base

Use this reference to stress-test claims, workflows, data models, behaviors, and invariants through a strict **2-stage verification pipeline**: deterministic rule checks first, then an isolated read-only Agent-as-Judge evaluation over a bounded `JudgePacket`.

## Stage 1: Deterministic Computed Audits

Run deterministic tools first so objective defects never depend on LLM recall.

### Rhizome-first path

Run the targeted code-mode audit scripts (or recipe `ao-kb-thin-ice`):

```bash
# Full thin-ice audit + bounded JudgePacket
rzm agent code execute --session-id <id> --input '{"aoProducts":null,"focus":"intake-readiness"}' \
  < .rhizome/modules/ao-kb/scripts/reads/thin-ice.js

# Focused layer audits
rzm agent code execute --session-id <id> --input '{"aoProducts":null}' < .rhizome/modules/ao-kb/scripts/reads/workflow-audit.js
rzm agent code execute --session-id <id> --input '{"aoProducts":null}' < .rhizome/modules/ao-kb/scripts/reads/behavior-audit.js
rzm agent code execute --session-id <id> --input '{"aoProducts":null}' < .rhizome/modules/ao-kb/scripts/reads/invariant-coverage.js

# Quote hash verification across Markdown Assertions and YAML KbClaims
node .rhizome/modules/ao-kb/scripts/verify-quotes.mjs --strict
```

### Zero-Rhizome standalone fallback

```bash
node .rhizome/modules/ao-kb/scripts/verify-quotes.mjs --strict
node .rhizome/modules/ao-kb/scripts/kb-graph.mjs audit --verify-quotes --emit-judge-packet /tmp/judge-packet.json
```

(Pass `--packet` to include `judgePacket` inline in stdout or `--packet-only` to print ONLY the bounded `JudgePacket` JSON.)

### Deterministic Finding Codes (`modeling-core.mjs`)

- **Provenance & Scope:** `UNVERIFIED_QUOTE`, `CROSS_PRODUCT_LEAK`, `TRUNCATED_READ`
- **Workflows:** `MISSING_ACTOR`, `UNGROUNDED_STEP`, `CONTESTED_STEP`, `NON_MONOTONIC_ORDER`, `UNGROUNDED_DESIGN_NODE`
- **Logical Data Model:** `MISSING_PK`, `DATA_MODEL_COLLISION`
- **Invariants & Surfaces:** `VIOLATED_INVARIANT`, `UNCOVERED_INVARIANT`, `UNCONSTRAINED_AGENT_OR_MCP`, `MISSING_CONTRACT_TARGET`, `FAILING_OR_UNRUN_CHECK`
- **Behaviors & Proofs:** `MISSING_GUARD_ENFORCEMENT`, `ORPHAN_BEHAVIOR_NODE`, `STALE_PROOF`, `UNLINKED_INVARIANT`
- **Hypotheses & Tensions:** `DUPLICATE_ORIGIN_INFLATION`, `SINGLE_SPEAKER_CONCENTRATION`, `PREMATURE_COMMITMENT`, `UNRESOLVED_HIGH_TENSION`, `DANGLING_RESOLUTION`

## Stage 2: Isolated Read-Only Agent-as-Judge

Pass **ONLY** the bounded `JudgePacket` plus raw passage text fetched via `kb-graph.mjs cite` for every load-bearing claim in scope to an **isolated, read-only judge subagent** (fresh context, no write tools, frontier reasoning model; never `inquire.js` dumps or synthesis prose; see `references/orchestration.md`). **If the orchestrator omits raw `kb-graph.mjs cite` passage text for load-bearing claims, the judge MUST abstain on Axis 1** rather than approving on `quote_hash` alone.

### The 6 Judge Axes

1. **Provenance & Quote Integrity (`quote_hash` ≠ semantic fidelity):** Do load-bearing claims have valid `provenanceSource`, `passageLocator`, and verified `quote_hash`—**AND** does the raw cited passage actually say what the claim asserts? A valid `quote_hash` only proves the cited lines exist verbatim; it does **not** catch **hash-laundered misattribution** (wrong lines, invented caveats, flipped paraphrases, or recycled passages).
2. **Distinct-Origin Independence & Single-Speaker Concentration:** Are multiple supporting claims genuinely independent sources and speakers, or one transcript (`DUPLICATE_ORIGIN_INFLATION`) or one speaker repeated across meetings (`SINGLE_SPEAKER_CONCENTRATION`)?
3. **Logical Data Model Coherence:** Are entities uniquely keyed (`MISSING_PK`), are foreign keys modeled explicitly via `referencesEntity` (not merely prose), and are N-way column/type collisions (`DATA_MODEL_COLLISION`) resolved?
4. **Cross-Surface Invariant & Formal Proof Enforcement:** Does every hard `KbRule` cover all required `appliesToSurfaceKinds` (`web_ui`, `api`, `mcp_server`, `agent`, `migration`) with passing, non-stale `KbCheck`s (`tla_proof`, `reconciliation`, `eval`)?
5. **Premature Commitment, Risk Framing & Strategy Fit:** Did any `decision` (`chooses`) commit while `high`/`critical` tensions or risks remain `open` (`PREMATURE_COMMITMENT`), ignore active `falsifies`/`contradicts` claims, or pick a definition strategy mismatched to target precision and reversibility (`references/steer.md`)?
6. **Coverage & Truncation Honesty:** Did Stage 1 report `readTruncated: true`, `packetTruncated: true`, `TRUNCATED_READ`, or missing scope? If required evidence was cut off, the judge MUST abstain rather than guessing.

### Explicit Verdicts

| Verdict | Meaning |
| --- | --- |
| `SOUND` | No blocking Stage 1 defects in scope; evidence has independent verified provenance; invariants/proofs hold; no truncation hid relevant records. |
| `THIN_ICE` | No direct contradiction yet, but claims rest on single/unverified origins, unrun checks, stale proofs, uncovered surfaces, or ungrounded design steps. |
| `CONTESTED` | Active contradiction, violated invariant, unresolved `high`/`critical` tension, premature commitment, or failing verification check in scope. |
| `ABSTAIN_TRUNCATED` | Input reads or `JudgePacket` bounds truncated records needed to judge the question; report `truncatedRoots` and narrow scope before judging. |

### Adversarial Trap Resistance

The judge MUST reject:
- **Plausible unverified claims:** confident prose without `provenanceQuoteHash` or with mismatched raw text.
- **Hash-laundered misattribution (`quote_hash` ≠ semantic fidelity):** a claim with a valid `quote_hash` whose cited `kb-graph.mjs cite` passage does not actually establish the claim—specifically:
  - *Right transcript, wrong lines:* hash verifies an unrelated or adjacent passage in the same source.
  - *Invented caveat/scope:* claim adds a threshold, exception, or guarantee absent from the cited lines.
  - *Meaning-flipping paraphrase:* paraphrase strengthens a tentative question or flips the speaker's actual polarity.
  - *Recycled risk-as-decision passage:* the exact same passage is cited for both a risk/tension and its resolving `decision` without words establishing an independent decision.
- **Echo-chamber counts:** 4 claims from 1 interview framed as "consensus".
- **Prose-only FKs or guardrails:** claiming an MCP server or agent enforces an invariant in prose when `enforces` and `KbCheck` links are absent.
- **Stale proofs:** `tla_proof` or `reconciliation` checks whose `evalStatus` is not `passing` or whose `verifiedCommit` lags current `codeRefs`.

## Non-Mutating Output Rule (`SPEC-0135 R1`)

A challenge pass **NEVER** silently edits or deletes authored `KbItem`/`KbRule`/`KbClaim` records. Record findings only as:
- A saved inquiry report `Artifact(artifactType: "inquiry")` under `artifacts/inquiries/<slug>.md` with clearly separated **Deterministic Checks** and **Agent-as-Judge Verdict** sections, OR
- Explicit new `KbClaim(kind: "tension")` records citing the challenged IDs via `kb-graph.mjs apply` (clearly marked `provenance.extracted_by: "agent-judge"`).
