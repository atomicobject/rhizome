---
type: EffortNote
id: "EFF-2026-12-13-19-02"
aliases: ["EFF-2026-12-13-19-02"]
name: "Bound Knowledge Base record, list and script reads"
created-at: "2026-12-14T00:02:58Z"
status: complete
summary: "Reduce unnecessary reads before showing evidence or returning KB answers while preserving coverage, links and access rules."
governing-specs: ["[[docs/specs/experience/ao-kb-knowledge-site|SPEC-0135]]","[[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]]"]
closed-at: "2026-12-14T01:21:03Z"
pull-requests: ["#257"]
---

# Bound Knowledge Base record, list and script reads

## Scope

Reduce work before a reader sees a claim or citation, and before a script returns a bounded answer. Preserve the starter's UI, acceptance rules, caller-facing data and access filtering. Scope covers the affected read paths in the frozen stories. No schema, query engine, live vault or release changes.

## Spec Set (Frozen)

- [[docs/specs/experience/ao-kb-knowledge-site|SPEC-0135]] (last updated 2026-12-13)
- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]] (last updated 2026-12-13)

## Stories In Scope (Frozen)

- [[docs/specs/experience/ao-kb-knowledge-site#^SPEC-0135-US3|SPEC-0135-US3]]: Read an assertion with its kind, confidence, concepts, and sources inline, and open each source at the precision the KB actually records.
- [[docs/specs/experience/ao-kb-knowledge-site#^SPEC-0135-US4|SPEC-0135-US4]]: Pick a topic and a kind of assertion in the matrix and get the list of exactly those assertions, in a list that says what it holds.
- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry#^SPEC-0144-US4|SPEC-0144-US4]]: Give AI agents atomic schema-checked YAML graph maintenance tools, deterministic cross-layer audits, 6 modeling + 5 spine GraphQL recipes, 5 code-mode scripts, and an outcome-driven multi-agent `kb` router skill proven via live Neon + Sol evals and efficiency benchmarks.
- [[docs/specs/experience/ao-kb-knowledge-site#^SPEC-0135-US2|SPEC-0135-US2]]: Open a concept, source, or artifact and see it placed on the same topic map and time axis as the KB overview, with its own content first in reading order.
- [[docs/specs/experience/ao-kb-knowledge-site#^SPEC-0135-US5|SPEC-0135-US5]]: See the KB's live gaps, submissions and findings, curation documents, and stored confidence on one page, and hand each to the AO KB skill that acts on it.

## Spec Coverage Checklist

- SPEC-0135 US2 and US3. Keep the selected note and passage independent of unrelated records. Check locator fidelity, attribution and the browser’s first readable evidence.
- SPEC-0135 US4 and US5. Keep filtered counts, ordering, comparisons and partial states accurate. Test scoped coverage and the existing view workflows.
- SPEC-0144 US4. Check exact and degraded inquiry, targeted audits, inventory and script scope. Preserve client restrictions, unresolved references and coverage.

## Plan

1. Keep the current Kit and graph APIs. Separate indexed selection from detail in record views. Load the selected evidence first and preserve authored IDs, direction and ambiguity. Compare repeated browser opens and verify visible evidence.
2. Keep list coverage exact for the selected set. Deduplicate repeated source work, limit simultaneous reads, and keep hidden panels off the critical path. Check both sorting by coverage and ordinary list rendering.
3. Remove redundant reads in the related dashboards and scripts. Reuse known scope and indexed selectors where equivalent. Test fixtures with no matches, mixed products, missing evidence, disabled semantic search and restricted sources.
4. Combine the independently tested slices. Run the starter checks, disposable-vault measurements, content gates, full local check, Neon review and CI. Record any limitations before merging.

## Plan Approval

The user requested “Fix the issues and similar across the other scripts” and “Get it all merged $full-send” on 2026-12-13. No current user is configured in this checkout.

## Original Intended Delivery

Show the selected evidence without waiting on unrelated bodies. Make the amount of script work reflect the question while preserving complete results where required.

## Actual Delivered

Assertion pages now load claim text, topic membership and the cited passage independently of the full relationship graph. Source, list, comparison, decision, delivery and curation views limit detail reads to the records they display. Inquiry and inventory use compact selections and indexed counts where they preserve the answer. Audits narrow section reads and keep complete coverage accounting, product ownership and client redaction. Quote verification reuses checked evidence within a run.

## Execution Notes
- 2026-12-14T00:02:58Z. Opened after tracing the native KB starter with 3,958 synthetic assertions. The shared query returned 9.33 MB. Across six warm opens the median claim appeared at 282 ms and the citation at 1,012 ms. Omitting assertion content alone still took 902 ms for the citation. A targeted workflow audit transferred 2.25 MB across 13 internal calls.
- 2026-12-14T00:26:03Z. Checked filtered lists, coverage sort, comparison and trace in Chromium. In a 3,958-assertion vault each comparison read two claim bodies. On a separate fixture, Tensions and Decision log read no unrelated claim text, opening a draft read one decision, and Open questions read the five listed questions. The six focused KB Playwright tests passed. The installed client query suppressed a mixed-case restricted source ID that internal inquiry returned. Grouped inventory returned two groups in 391 bytes after schema discovery. Single-concept hygiene followed one member. A 35-citation verification read its selected file once, down from 70 raw file reads. A separate test replaces the file during verification and checks the new text. The remaining checks cover integrated records and audits.
- 2026-12-14T00:34:36Z. The initial `make GO_TEST_PACKAGES=3 CHECK_JOBS=2 check` failed on two spacing findings in a browser test. Fixed both and reran successfully, including cached Go packages and 2,732 passing web tests with four expected failures. The branch rebased onto the KB ingestion change without conflicts. A disposable 152-record legacy model produced identical full reports and focused answers, including duplicate links. Focused response bytes across the code-mode calls fell from 148,059 to 43,629.
- 2026-12-14T00:53:08Z. Integrated the record reader, fixed a missing import in the Source page, and added a browser test that holds back the orientation query until both the claim and Origin citation are visible. Added a slug search for raw declarations. A Chromium run found all three incoming declarations written as a bare slug, bracketed slug and KB ID. Opening the source showed the citing claim beside lines 470–473. Reading the member concepts on the selected note eliminated a measured 24 px shift as the map arrived.
- In six alternating Chromium opens per version on matched disposable vaults with 3,958 assertions, the median first visible transcript line fell from 980 ms to 245 ms. Median time to the claim itself was 230 ms before and 237 ms after. These are local browser measurements, not timings from a client vault. The earlier baseline measured the citation label without a raw transcript.
- 2026-12-14T00:59:26Z. After integrating the record changes, all 27 KB browser tests passed with `RHIZOME_E2E_SKIP_WEB_BUILD=1 npm --prefix web run test:e2e:kb` after `make build`. Both `./scripts/rzm init --json` and `./scripts/rzm init --check --json` succeeded. `make GO_TEST_PACKAGES=3 CHECK_JOBS=2 check` passed. An extra standalone TypeScript check of the starter found 16 existing diagnostics, down from 18 with no new ones. Verified speaker text and timestamps on both record pages with sample dialogue.
- 2026-12-14T01:01:44Z. Matched original and revised outputs on both disposable vaults for eight script invocations plus all four audits in internal, client and client-with-forced-truncation modes. The targeted workflow audit transferred 1,216,283 bytes instead of 2,254,214 and the full thin-ice audit 1,901,079 instead of 2,431,685. Counts include internal code-mode responses. The installed CLI reports disabled embeddings through stderr before GraphQL can respond. Verified in the scratch vault that recognizing this additional diagnostic cuts default inquiry from 22 to 13 calls while preserving the answer. The 52 audit and KB graph tests passed after removing unused Source fields.
- 2026-12-14T01:20:52Z. Neon approved the recheck. S1 keeps focus while searching claim bodies. S2 discards cancelled evidence reads. S3 handles missing concept metadata. S4 keeps navigation available while question text loads. The new search and cancellation tests failed before the fixes and passed afterward. Rebuilt and reran both initialization checks, all 27 KB browser tests and make check successfully. The final eight script comparisons and twelve audit comparisons had no differing fields.

## Deviations

The legacy model link report still reads link occurrences across kinds. The graph can collapse repeated targets, so the focused path reads a smaller selection from each kind and the complete focused record. Delivery reads product membership on tabs without model detail to preserve the product filter. Curation uses the shared snapshot’s 5,000-row limit and reports incomplete roots. These choices preserve the requested behavior and access rules.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

The browser tests now check GraphQL selections and displayed values together. Closure drift listed five stories awaiting settlement from earlier efforts. This maintenance slice leaves their broader acceptance decisions unchanged. Deferred an optional prefilter for inactive or question assertions. They can use an extra citation slot in an audit batch, but duplicating the private grounding rules would risk divergence. The report still uses the shared rules.

## Status

Implementation, review and local verification complete.
