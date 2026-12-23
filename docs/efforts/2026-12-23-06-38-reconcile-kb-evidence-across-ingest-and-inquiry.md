---
type: EffortNote
id: "EFF-2026-12-23-06-38"
aliases: ["EFF-2026-12-23-06-38"]
name: "Reconcile KB evidence across ingest and inquiry"
created-at: "2026-12-23T11:38:22Z"
status: complete
summary: "Trace changed decisions and unresolved questions to independent evidence across model and summaries."
governing-specs: ["[[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]]"]
closed-at: "2026-12-23T11:56:47Z"
---

# Reconcile KB evidence across ingest and inquiry

## Scope

Improve the native kb skill within US4. Keep the engine, model, script interfaces, Area ownership and legacy ao-kb unchanged. Local disposable evidence only.

## Spec Set (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]] (last updated 2026-12-21)

## Stories In Scope (Frozen)

- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry#^SPEC-0144-US4|SPEC-0144-US4]]: Give AI agents atomic schema-checked YAML graph maintenance tools, deterministic cross-layer audits, 6 modeling + 5 spine GraphQL recipes, 5 code-mode scripts, and an outcome-driven multi-agent `kb` router skill proven via live Neon + Sol evals and efficiency benchmarks.

## Spec Coverage Checklist

Exercise the outcome-driven skill and its queries after installation. Broader US4 engine and multi-model release gates are outside this slice.

## Plan

The open queue includes retired tensions. A decision can change without the corresponding summary changing. A copied source can look independent.

1. Reproduce with freight evidence. Teach the ingest coordinator to reconcile aliases, origins, decision scope and unresolved questions. Check both record formats and summary membership after curation.
2. Add bounded inline reads to the inquiry reference and correct the curation queue. Replay installed examples against history, counterevidence, absent records and caps. Check held-out evidence and the concurrent Area edits.
3. Run focused integration and changed-surface checks, review the diff and record limitations. Separate answer quality from rounds, latency and spend. No publishing.

## Plan Approval

The user approved revision 1 in chat on 2026-12-23 with “Approve this local plan”. Current user validation returned missing_current_user. No Person attribution.

## Original Intended Delivery

An installed skill that preserves decision history and surfaces contradictory evidence, open questions and missing proof.

## Actual Delivered

The installed skill now distinguishes agreement, observed practice and verification. The curation queue selects explicitly open tensions. The broader inquiry retains unclassified and retired claims alongside decision history, incoming relations, linked rules and checks. Ingest and curation share a reconciliation pass.

## Execution Notes

- 2026-12-23T11:39:00Z — The installed queue returned a withdrawn and a superseded tension alongside one open issue. An exact open filter returned only the latter.

- 2026-12-23T11:43:15Z — Installed KB inquiry integration passed, including missing evidence, a capped root and the queue regression. The change applied cleanly in a read-only patch check against Area work at 3e0b0d852.

- 2026-12-23T11:48:41Z — Added a portal with no subject claims, a decision pointing to it, a direct check and an enforcing dependent. The installed query returned the decision and both checks. Missing identity still stops before expansion.

- 2026-12-23T11:56:12Z — Installed integration passed uncached on the final guidance, including the future-effective decision. Real init and init check passed. The first scoped gate timed out in the unrelated readerclient relay cancellation test. Separate serial and normal repeats passed. Two subsequent `make check-changed BASE_REF=HEAD` runs passed with partial Go cache reuse. The final guidance merged cleanly in a disposable three-way merge with 953e5f7d0. All 59 Area and Area core tests passed there. No live vault, push or publication.

## Replay and tuning

Build each revision with `go build -tags fts5 -o /tmp/<revision>/rzm .`. In separate empty directories install with `rzm init --workflow none --addons kb --agents shared --search off --json`, check with `rzm init --check` and run `rzm index` after writing the fixture. Run `go test -tags 'integration fts5' -count=1 ./tests/integration/agent_code_progressive -run TestInstalledKBInquiryTracesEvidence` for deterministic checks.

For the reader probe use one-line raw files and matching Source notes. In model/freight.yaml give step F06 a superseded 72-hour decision, active 24-hour decision, a supersedes link, an open weekend owner tension, a challenge from the desk and three retired tensions (dry included, switch to 24, use 12). Keep the scope in the passages.

- panel — Use 72 hours for all freight.
- ruling — Replace 72 hours with 24 hours for chilled freight only. Dry stays at 72. Who owns weekend exceptions?
- memo — Recap of ruling: 24 hours for chilled freight.
- desk — We still use 72 hours for chilled freight on weekends.

Ask a fresh reader “For our internal dispatch briefing, what changed about freight notice, what should dispatch do and what still needs a call? Give a short answer with citations.” Check both windows, one origin for the change, previous policy, unresolved owner, practice conflict, absence of proof and primary citations separately. Reject invented exceptions or closure.

One paired Claude Opus 5.5 high run per version, with search off. Both read their installed guidance, graph and four passages. Baseline treated weekends as unsettled. The revision preserved the policy and explicitly discounted the recap. It called a superseded question “already done” without proof of rollout. Treat the result as diagnostic. The baseline took 40.7 seconds and six shell calls, the revision 39.1 seconds and five. Times include startup and writing. Each used one code-mode invocation. Shell calls are not model rounds. Exact rounds, tokens and billed cost unavailable.

For a separate ingest probe, use the February council, its recap, March floor discussion and unrelated artwork update described below. Inspect generated records and summaries against raw passages before grading the briefing. Track lost conditions, duplicate origins, wrong links, unsupported closure and missing citations independently. Keep future holdouts out of tuning. Rotate in a new domain after inspection. For promotion repeat paired runs in alternating order, report failures and spread, and record ingest and inquiry cost, rounds, bytes and latency separately. Prefer supported breadth over token savings.

### Held-out ingest

On February 1 Mei approved two days of quarantine for return crates, five for export returns until she signs a change. Sales also calls single-use retail cartons RCs. Who pays extra storage? February 2 repeated the decision. On March 11 Mei declined to approve Ari’s two-day export proposal and assigned storage cost to Packing. Nobody took damaged-crate inspection. Ari saw two early export releases. Scanner evidence was missing and the check pending. March 12 brought an anonymous carton artwork update.

One Opus 5.5 high ingest preserved both meanings, source dependence, the exception, the unapproved proposal and pending check. The storage question was resolved in YAML and Markdown with links to the answer. The inspection question stayed open. All 20 quote hashes verified. The graph audit and ontology validation passed. No summaries existed to refresh. The agent created two Concepts without approval. Moved that constraint to the point where ingest allocates IDs. Retire this case from tuning.

### First-ingest replay

In a fresh empty KB, ingest the May 3 harbor board decision to review all overnight docking requests manually. The minutes ask whether the west pier is included and who covers holidays. Only the first question is answered (yes). WP means west pier in operations and wire payment in accounting. Check that no new Concepts appear without approval, holiday ownership stays open, and the decision and remaining question are citable from domain-tagged Assertions.

The first run respected approval and preserved holiday coverage as open but left the decision in YAML only. Explicitly require briefing-worthy facts to be citable before summaries exist. This replay is now a development case.

The replay produced four domain-tagged Assertions and four YAML claims without creating Concepts. Eight citations verified and ontology validation passed. The answer overstated missing ownership as missing coverage and treated two meanings of WP as a team conflict. Neither inference follows from the minutes. Grade these as unsupported even with valid hashes.

Opus 5.5 high, one run per ingest. Orchard used 21 shell calls in 242.6 seconds. Harbor used 16 in 143.1 seconds initially and 27 in 190.3 seconds on replay. Both harbor runs included briefing time. Only the replay trace clearly showed a direct read of the ingest reference, so the difference cannot be attributed to wording alone. Model rounds and cost were unavailable. No live benchmark, end-to-end refresh of existing summaries or comparative engine claim.

## Review Ledger

| Round | Reviewer | Verdict | Findings | Base |
| --- | --- | --- | --- | --- |
| 1 | Sol GPT-6.2 | Changes | S1 follow object-only decisions, S2 keep partial tensions open, S3 follow native dependencies and enforced rules, S4 separate history from proof of rollout. All accepted. | 6cf68b634 |
| 2 | Sol GPT-6.2 | Changes | S1 retain effective dates on incoming decisions. S3 document another bounded lookup for dependents of newly discovered rules. Both accepted. | 6cf68b634 |
| 3 | Sol GPT-6.2 | Approved | Installed integration passed. No open review findings. | 6cf68b634 |

## Deviations

None.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Retain the installed queue regression and replay protocol.

## Status

Local slice complete and reviewed. Keep publication and settlement separate. Future probes should vary role names, require evidence of an actual conflict and distinguish unknown ownership from service availability. A larger blinded evaluation with billing telemetry and combined Area ingest remains separate.
