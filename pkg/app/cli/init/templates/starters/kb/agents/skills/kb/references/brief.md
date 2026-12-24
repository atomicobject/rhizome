# Write Grounded Briefs, Decision Memos, and Architecture Specs

Use this reference to synthesize the YAML graph and Markdown evidence spine into human-readable Markdown `Artifact` documents (`artifacts/<category>/<slug>.md`) that stakeholders can read without touching YAML.

## 1. Gather Complete, Verified Inputs First

1. **Read the relevant graph slice:** For bespoke cross-layer evidence reads (joining YAML records with batched Markdown bodies), compose an inline `rzm agent code execute <<'JS'` query (`references/inquire.md`); otherwise use recipes (`kb-workflow-trace`, `kb-hypothesis-lineage`, `kb-invariant-coverage`, `kb-behavior-trace`, `kb-component-checks`), `inquire.js`, or standalone `kb-graph.mjs query` / `traverse`.
2. **Check thin ice before writing prose:** Run `thin-ice.js` (or `kb-graph.mjs audit`) and `verify-quotes.mjs` over the target scope so you know which claims are solidly grounded, which are single-origin or unverified, and which invariants or checks are failing.
3. **Inspect primary passages** for every headline quote or compliance/architecture claim you will present to stakeholders.

### Validated GraphQL Query for Brief Grounding

```graphql
query BriefGrounding {
  items: kbItem(filters: [{ field: "kbId", op: in, values: ["wf-intake", "comp-order-mcp"] }], first: 50) {
    kbId kind subkind name summary surfaceKind status actor sensitivity codeRefs formalSpecRefs notePath
    enforces { kbId title severity sensitivity condition action }
  }
  claims: kbClaim(filters: [{ field: "subjectIds", op: in, values: ["wf-intake", "comp-order-mcp"] }], first: 100) {
    kbId kind predicate headline statement status confidence severity sensitivity
    provenanceSource passageLocator provenanceQuoteHash provenanceSpeaker provenanceSpeakerRole
    evidence { __typename ... on KbEndpoint { kbId } ... on Node { title ref { notePath } } }
  }
  checks: kbCheck(filters: [{ field: "subjectIds", op: in, values: ["wf-intake", "comp-order-mcp"] }], first: 50) {
    kbId checkKind title evalStatus latestRun verifiedCommit sensitivity formalSpecRef codeRefs
    verifies { __typename ... on KbEndpoint { kbId } ... on Node { title } }
  }
}
```

## 2. Structure Every Brief Around `SPEC-0135 R1` Honesty

Write the brief as a Markdown `Artifact` under `artifacts/` (e.g., `artifacts/briefs/<slug>.md` or `artifacts/specs/<slug>.md`):

```yaml
---
id: art-brief-<slug>
name: "<Brief title>"
headline: "<One-sentence executive conclusion>"
artifactType: brief # brief | decision-memo | migration-spec | architecture-spec | inquiry
status: draft
sensitivity: internal # internal | client-ready | team-only
products: [core]
---
```

Include these sections in order:

1. **Executive Summary:** Direct recommendation or current state in plain prose, citing the decisive `kbId`s.
2. **Scope, Freshness & Limitations:** Selected product scope, whether Rhizome index or standalone fallback was used, quote verification summary, and explicit disclosure of any `TRUNCATED_READ` or missing evidence.
3. **Grounded Findings (Authored Truth):** Group by workflow, logical data model, component/MCP/agent boundary, or option group. Every load-bearing point cites:
   - Record ID (`kbId`) and source file (`provenanceSource` + `passageLocator`, noting whether `quote_hash` verified).
   - Relevant `codeRefs` and `formalSpecRefs` for engineering traceability.
4. **Verification & Risk Surface (Deterministic Checks & Judge Findings):**
   - Keep computed checks separate from authored truth: list uncovered surfaces (`UNCOVERED_INVARIANT`), violated rules (`VIOLATED_INVARIANT`), failing/stale checks (`STALE_PROOF`, `FAILING_OR_UNRUN_CHECK`), and single-origin caveats (`DUPLICATE_ORIGIN_INFLATION`).
   - Explicitly surface open `high`/`critical` tensions and active falsifier probes—never hide thin ice to make a brief sound smoother.
5. **Recommended Next Actions:** Concrete owners, falsifiers to run, or decisions awaiting human approval.

Before sharing, check the draft against the evidence (`references/investigate.md` §6). A reader acting on the executive summary alone should reach the same decision, under the same conditions, as one reading the full brief.

## 3. Audience & Sensitivity Check

Before sharing outside the internal team (`sensitivity: client-ready`), **explicitly pass `audience: "client"`** on every retrieval/audit call (`kb-graph.mjs audit --packet --audience client`, `thin-ice.js`, or `inquire.js`) and inspect the `sensitivity` field on **both** cited Markdown `Source` notes **and** every YAML `RECORD` (`KbItem`, `KbClaim`, `KbRule`, `KbAttribute`, `KbTransition`, `KbCheck`). **Verify zero restricted citations remain** in the draft—strip any record marked `internal`, `team-only`, `restricted`, `confidential`, or `leadership` (such as internal risk notes, team-only meeting prep, or unverified guesses). Keep escalation memos human-curated (`references/steer.md`), and rephrase uncertainty disclosures cleanly as open verification items.
