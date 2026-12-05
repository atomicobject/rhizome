# Steer Execution: Risks, Opportunities, and Definition Strategies

Use this reference when a team is deciding **how to approach work**, capturing or resolving **delivery/product risks**, framing **opportunities**, or drafting **human-curated escalations**.

The Knowledge Base stores **epistemic memory and decided approaches**—never a shadow sprint or ticket tracker. Harmonize with whatever work tracking the team uses (`agentic-engineering` specs/efforts, Linear/GitHub issues, or direct agent sessions) by citing KB record `kbId`s rather than duplicating task status into `model/*.yaml`.

## 1. Active Decided Approaches Come First

Before proposing an action plan, read the **active decided approaches** (`KbClaim(kind: "decision")`) in scope first. Once a team decides what to do about a risk or opportunity, that decided approach is the primary input for execution; the original risk or opportunity remains linked (`predicate: "resolves"` or `"chooses"`) as rationale and trigger history. For bespoke cross-layer evidence reads (joining decisions, risks, and Markdown source/assertion bodies in one round-trip), compose an inline `rzm agent code execute <<'JS'` query (`references/inquire.md`).

```graphql
query ActiveDecisionsAndSteering {
  decisions: kbClaim(filters: [
    { field: "kind", op: eq, value: "decision" },
    { field: "status", op: neq, value: "superseded" }
  ], first: 50) {
    kbId headline statement predicate status decidedOn deciders reopeningCondition sensitivity products notePath
    subjects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    objects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    evidence { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
  openRisksAndOpps: kbClaim(filters: [
    { field: "subkind", op: in, values: ["risk", "opportunity"] },
    { field: "status", op: neq, value: "resolved" }
  ], first: 50) {
    kbId kind subkind headline statement severity status reopeningCondition sensitivity products notePath
    subjects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
}
```

## 2. Capture and Resolve Risks (`impact because cause`)

A **risk** is an unmaterialized problem (once it happens, it is a problem, not a risk). Record open risks as `KbClaim(kind: "tension", subkind: "risk")` with zero extra schema fields:

1. **Require `impact because cause` in `headline`:** State the concrete consequence first, then the specific root cause (e.g., *"Q3 cutover slips 3 weeks because legacy ERP exports lack deterministic customer IDs"*). Rewrite vague category labels ("timeline risk", "vendor risk", "alignment risk") into `impact because cause` before saving.
2. **Derive altitude from `subjects`:** Attach component/workflow/rule IDs in `subjects` for local technical risks; leave `subjects` empty or link the product/initiative node for project- or org-level risks.
3. **Focus on the concrete resolution plan, not the label:** Use **Avoid** (change scope/approach so the cause cannot occur), **Contain** (isolate blast radius), **Mitigate** (reduce likelihood or impact), or **Evade** (defer or accept with a tripwire) as thinking prompts to help stakeholders pick a concrete action.
4. **Graduate the decided approach to a `decision`:** Once stakeholders agree on what to do, record a `KbClaim(kind: "decision", predicate: "resolves", objects: [<risk-id>])` stating the concrete action in `statement`, who agreed in `deciders`, and the observable materialization trigger in `reopeningCondition`. Mark the risk `status: resolved` (or `accepted` when evading with a tripwire) and attach a `KbCheck` if verification is needed—leaving a high/critical risk `status: open` while a `resolves` decision points at it triggers `DANGLING_RESOLUTION`.

## 3. Frame and Exploit Opportunities

Opportunities are the positive twin of risks—uncertain conditions that unlock an outsized **Win** at both the business level (market timing, partner integration) and the project/engineering level (reusable capability, fast domain-expert feedback, decoupling volatile rules). Record open opportunities as `KbClaim(kind: "hypothesis", subkind: "opportunity")`:

1. **Name all four parts in `headline` + `statement`:** the **Win** (desired upside), the **Opportunity** (what makes it possible now), the concrete **Exploit** action, and the **Associated Risk** (the bounded downside or cost of trying).
2. **Use thinking prompts to pick the concrete move:** **Ignore** (not worth the distraction), **Embrace** (commit directly), **Experiment** (cheap bounded probe), or **Time-box** (cap effort and decide at the deadline).
3. **Graduate the chosen move to a `decision`:** Record `KbClaim(kind: "decision", predicate: "chooses", objects: [<opportunity-id>])` with the concrete exploit plan, effort cap, and stop/double-down trigger in `reopeningCondition`.

## 4. Pick the Cheapest Effective Definition Strategy (Per Work Item)

Choose a **Definition Strategy** per feature or change—never one strategy for a whole project—using three signals from the KB: **target precision** (narrow exact spec vs. wide set of valid outcomes), **information availability & trustworthiness** (distinct verified origins and speakers, not `N=1` repetition), and **reversibility / iteration cost**.

| Strategy | Use when | What you do |
| --- | --- | --- |
| **Guided Increment** *(default)* | Requirements are partly clear, reversal is cheap, and a domain expert or client employee can react quickly | Build a structured, constraint-backed first pass and put it in front of the domain expert for targeted follow-up; cheaper than consultant-heavy upfront discovery and surfaces tacit edge cases immediately |
| **Ship and Refine** | Wide set of valid outcomes, low stakes, and trivial reversal | Ship a real working change straight into use and refine from live behavior rather than over-specifying up front |
| **Show-and-React** | Decision flow is blocked (ambiguous UX, competing mental models, stakeholders unsure until they see it) | Run divergent, explicitly throwaway bursts/prototypes so people can react to concrete alternatives; discard prototype code once the direction settles |
| **Research-First Shaping** | Low information trustworthiness or unresolved high-consequence unknowns | Run a bounded falsifier or spike (`KbCheck(checkKind: "falsifier")`) before committing design work |
| **High-Precision Spec** | Narrow target (financial/compliance/security invariants, irreversible migrations, shared contracts) | Model explicit `KbRule`s, `KbTransition`s, and automated `KbCheck`s before building |

### Proactive Steering Habits

- **Suggest cheaper execution when the KB supports it:** When evidence shows low reversal cost, wide-enough valid outcomes, and an accessible domain expert, proactively recommend **Guided Increment**, **Ship and Refine**, or **Show-and-React** instead of more upfront research—explaining the concrete cost and tacit-knowledge tradeoff plainly like a seasoned teammate.
- **Test whether precision is negotiable:** Before defaulting to **High-Precision Spec**, ask which constraints are truly rigid invariants vs. negotiable UX/workflow details; lock the rigid core with `KbRule` + `KbCheck` and run **Guided Increment** on the rest.
- **Decouple engine from rules only when it pays:** Separating a general engine from explicit rules earns its indirection when rule volatility, observability, or automated checking justifies it—avoid premature rule engines for stable logic.
- **Call out strategy mismatches early:** Flag over-specifying a wide-target item, shipping unvalidated guesses into a high-precision/irreversible boundary, polishing a throwaway **Show-and-React** prototype into production, or treating single-speaker repetition (`SINGLE_SPEAKER_CONCENTRATION`) as broad consensus.

## 5. Conversational Capture, Sensitivity, and Escalation

- **Capture conversationally:** Risks, opportunities, and strategy calls often surface in chat or working sessions rather than formal transcripts. Record them with `attestation: "human-stated"`, `provenance.speaker`, and `provenance.source` (or link the session/decision note).
- **Default to `sensitivity: "team-only"` for sensitive items:** Tag internal people, organizational, budget, or client-politics risks with `sensitivity: "team-only"` (or `"leadership"`). Remember that git-tracked YAML remains readable by anyone with repository access; keep truly confidential notes outside shared client repos.
- **Human-curated escalations:** Draft escalation memos (`Artifact(artifactType: "brief")`) for a human to review and send; never auto-escalate or auto-promote team-only risks into client briefs. Run `kb-graph.mjs audit --packet --audience client` (or `thin-ice.js` with `"audience": "client"`) before external sharing so restricted records stay excluded.
- **Harmonize with `agentic-engineering` (when present):** If the workspace uses `agentic-engineering`, cite active KB decisions and `KbRule`s by `kbId` inside specs, efforts, and ADRs—and keep implementation plans there. Skip this handoff silently when `agentic-engineering` is not installed.

```yaml
claims:
  - id: clm-risk-erp-ids
    kind: tension
    subkind: risk
    headline: Q3 cutover slips 3 weeks because legacy ERP exports lack deterministic customer IDs
    statement: If ERP exports omit stable customer IDs during backfill, duplicate accounts will block UAT sign-off.
    severity: high
    status: resolved
    attestation: human-stated
    sensitivity: team-only
    subjects: [wf-intake]
    evidence: [ops-cutover-review]
    provenance:
      source: ops-cutover-review
      locator: L14-L20
      quote_hash: "sha256:..."
      speaker: Alex Rivera
      speaker_role: engineering-lead
    products: [core]
  - id: clm-dec-erp-shadow-key
    kind: decision
    predicate: resolves
    headline: Run a 2-day composite-key shadow export with Ops before locking migration schema
    statement: Contain ERP ID ambiguity via Research-First Shaping—run a bounded shadow export on 500 accounts with Ops to verify deterministic matching before writing migration code.
    status: active
    decidedOn: "2026-12-05"
    deciders: [Alex Rivera, Ops Lead]
    reopeningCondition: Residual collision rate exceeds 0.5% on the 500-account shadow export.
    subjects: [wf-intake]
    objects: [clm-risk-erp-ids]
    products: [core]
```
