# Hypothesize, Compare Options, and Decide Without Premature Commitment

Use this reference when architectural, migration, or product questions have multiple plausible answers and evidence is incomplete or contested. For framing project/delivery risks, opportunities, or choosing a cheaper definition strategy (`Guided Increment`, `Ship and Refine`, `Show-and-React`, `Research-First Shaping`, `High-Precision Spec`), load `references/steer.md`.

## 1. Model Competing Options Explicitly

Group competing candidates under a shared `optionGroup` so `kb-hypothesis-lineage` and `buildHypothesisArena` weigh them side by side:

1. **Options (`KbItem` with `kind: "option"`):** Represent each candidate direction (`opt-unified-crm`, `opt-federated-crm`).
2. **Hypotheses (`KbClaim` with `kind: "hypothesis"`):** State each falsifiable hypothesis about an option with `optionGroup`, `subjects: [<option-id>]`, `confidence`, and grounded `evidence`.
3. **Mutual exclusion & argumentation (`KbClaim` with `kind: "relation"`):**
   - `predicate: competes_with` linking mutually exclusive options (`subjects: [opt-a]`, `objects: [opt-b]`).
   - `predicate: supports`, `challenges`, `contradicts`, or `falsifies` linking evidence, specimens, or claims to hypotheses (or to other claims).
4. **Falsifier probes (`KbCheck` with `checkKind: "falsifier"` or `KbClaim` with `kind: "falsifier"`):** Define the concrete experiment, SQL query, benchmark, or interview question that would disprove a favored hypothesis.
5. **Tensions (`KbClaim` with `kind: "tension"`):** Record unresolved schedule, compliance, data-integrity, or stakeholder conflicts with explicit `severity` (`critical`, `high`, `medium`, `low`) and `status: open`.

```yaml
items:
  - id: opt-unified-crm
    kind: option
    name: Unified CRM
    optionGroup: crm-unification
    status: proposed
    products: [core]
  - id: opt-federated-crm
    kind: option
    name: Federated CRM
    optionGroup: crm-unification
    status: proposed
    products: [core]

claims:
  - id: clm-hyp-unified-dedup
    kind: hypothesis
    optionGroup: crm-unification
    headline: Unified CRM eliminates duplicate customer records
    status: open
    confidence: medium
    subjects: [opt-unified-crm]
    evidence: [intake-interview]
    provenance:
      source: intake-interview
      locator: L20-L28
      quote_hash: "sha256:..."
    products: [core]
  - id: clm-crm-compete
    kind: relation
    optionGroup: crm-unification
    headline: Unified and Federated CRM are mutually exclusive
    predicate: competes_with
    subjects: [opt-unified-crm]
    objects: [opt-federated-crm]
    products: [core]
  - id: clm-tension-q3-cutoff
    kind: tension
    optionGroup: crm-unification
    headline: Unified migration schedule conflicts with Q3 compliance cutoff
    severity: high
    status: open
    subjects: [opt-unified-crm]
    objects: [opt-federated-crm]
    evidence: [compliance-review]
    products: [core]

checks:
  - id: chk-falsify-unified-dedup
    checkKind: falsifier
    title: Residual duplicate and false-merge rate after unified identity resolution
    method: Run unified matching rules on 500 sampled multi-system customer accounts and audit residual duplicates and false merges
    targetBar: "< 1% residual duplicates and 0% false merges"
    evalStatus: pending
    subjects: [opt-unified-crm]
    verifies: [clm-hyp-unified-dedup]
    products: [core]
```

## 2. Guard Against Three Classic Failure Modes

1. **Duplicate-Origin Inflation (`DUPLICATE_ORIGIN_INFLATION`):** Multiple claims citing the same `provenanceSource` count as **one** independent origin. Before calling an option "strongly supported," inspect distinct `provenanceSource` values across supporting claims.
2. **Single-Speaker Concentration (`SINGLE_SPEAKER_CONCENTRATION`):** One speaker repeating the same preference across multiple meetings establishes persistence, not independent corroboration. Inspect `distinctSpeakerCount` and `provenanceSpeakerRole` so `N=1` founder or stakeholder repetition is never mistaken for broad consensus.
3. **Premature Commitment (`PREMATURE_COMMITMENT`):** Never record `KbClaim(kind: "decision", predicate: "chooses")` while a `high` or `critical` `KbClaim(kind: "tension")` in the same `optionGroup` remains `open`, unless an accountable human explicitly accepts the risk and records a `reopeningCondition` + `deciders`.

## 3. Query the Option Arena

Run recipe `kb-hypothesis-lineage` (`rzm agent query-recipe run --id kb-hypothesis-lineage --input group=<optionGroup>`, or in code mode `rzm.queryRecipe({ op: "run", id: "kb-hypothesis-lineage", inputs: { group: "<optionGroup>" } })`—plural `inputs`; returns both `options` and `kbClaim`), run `kb-graph.mjs audit --verify-quotes --packet --focus <optionGroup>` in standalone mode, compose a bespoke inline `rzm agent code execute <<'JS'` query when you also need cross-layer Markdown bodies or speaker counts (`references/inquire.md`), or query directly:

```graphql
query OptionArena {
  claims: kbClaim(filters: [{ field: "optionGroup", op: eq, value: "crm-unification" }], first: 100) {
    kbId kind predicate headline status confidence severity optionGroup
    decidedOn deciders reopeningCondition provenanceSource passageLocator provenanceQuoteHash
    subjects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    objects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    evidence { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
  falsifiers: kbCheck(filters: [{ field: "checkKind", op: eq, value: "falsifier" }], first: 50) {
    kbId title method targetBar observed evalStatus latestRun
    subjects { __typename ... on KbEndpoint { kbId } ... on Node { title } }
    verifies { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
}
```

## 4. Graduate Cleanly to a Decision

Require evidence that an authorized person actually chose the option. Passing checks or resolving tensions alone cannot make that choice. Once falsifier checks have run and high/critical tensions are resolved (via `predicate: resolves`) or explicitly accepted by humans:

1. Record a `KbClaim` with `kind: "decision"`, `predicate: "chooses"`, `optionGroup`, `subjects: [<chosen-option>]`, `evidence` citing the decisive sources and passing `KbCheck`s. Include rejected options in `objects` only if ruled out. Supply `decidedOn`, `deciders` and `reopeningCondition` only as supported. Disclose missing decision metadata as in `references/ingest.md` §2.
2. Optionally record `predicate: "rejects"` claims for ruled-out options with their falsifying evidence so future readers do not re-litigate closed paths.
3. Update the chosen `KbItem(kind: "option")` `status` from `proposed` to `chosen` (and rejected options to `rejected`) via `kb-graph.mjs apply`.
